package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"strings"
	"sync"
)

// Errors reported while opening dialogue sessions and asking topics.
var (
	ErrInvalidRequest   = errors.New("invalid request")
	ErrNoSession        = errors.New("no active session")
	ErrSessionActive    = errors.New("session already active")
	ErrUnknownTopic     = errors.New("unknown topic")
	ErrTopicLocked      = errors.New("topic locked")
	ErrNoQuota          = errors.New("question quota exhausted")
	ErrFollowUpLimit    = errors.New("follow-up limit reached")
	ErrTopicNotVisible  = errors.New("topic not visible")
	ErrFrameRegression  = errors.New("frame regression")
	ErrDuplicateRequest = errors.New("duplicate request")
	ErrBadSnapshot      = errors.New("bad dialogue snapshot")
)

// TopicStatus is the read-only state of one topic inside a session.
type TopicStatus int

const (
	TopicLocked TopicStatus = iota
	TopicAskable
	TopicAsked
	TopicQuotaBlocked
)

// String renders the topic status for diagnostics.
func (s TopicStatus) String() string {
	switch s {
	case TopicLocked:
		return "locked"
	case TopicAskable:
		return "askable"
	case TopicAsked:
		return "asked"
	case TopicQuotaBlocked:
		return "quota-blocked"
	default:
		return "unknown"
	}
}

// TopicSpec describes one dialogue topic and the keywords that unlock it.
type TopicSpec struct {
	TopicID  string
	Title    string
	Keywords []string
	Answer   string
}

// DialogueConfig carries the quota, follow-up bound and topic graph of one
// dialogue.
type DialogueConfig struct {
	QuotaPerSession  int
	MaxFollowUps     int
	MaxVisibleTopics int
	Topics           []TopicSpec
}

// SessionRequest opens one dialogue session at one logical frame.
type SessionRequest struct {
	SessionID string
	Frame     int
}

// SessionInfo reports the opened session generation and quota.
type SessionInfo struct {
	SessionID  string
	Generation int
	Frame      int
	Quota      int
}

// TopicView is one topic as shown in the visible list.
type TopicView struct {
	TopicID   string
	Title     string
	Status    TopicStatus
	Summary   string
	FollowUps int
}

// AskRequest asks one topic at one logical frame.
type AskRequest struct {
	RequestID string
	TopicID   string
	Frame     int
}

// Answer reports one fresh or cached reply.
type Answer struct {
	RequestID  string
	TopicID    string
	Text       string
	Cached     bool
	QuotaLeft  int
	FollowUps  int
	Generation int
}

// DialogueExit reports what an ended session leaves behind.
type DialogueExit struct {
	SessionID  string
	Generation int
	Frame      int
	QuotaLeft  int
	Asked      int
}

// DialogueStats reports cumulative counters and spent quota.
type DialogueStats struct {
	Sessions      int
	FreshAnswers  int
	CachedAnswers int
	Refusals      int
	Keywords      int
	QuotaSpent    int
}

// DialogueTopicBudget owns dialogue sessions, the topic graph, known keywords
// and the per-session question quota.
type DialogueTopicBudget struct {
	mu            sync.Mutex
	cfg           DialogueConfig
	frame         int
	generation    int
	active        bool
	sessionID     string
	quota         int
	known         map[string]bool
	pending       map[string]bool
	asked         map[string]int
	summaries     map[string]string
	seen          map[string]bool
	sessions      int
	freshAnswers  int
	cachedAnswers int
	refusals      int
	quotaSpent    int
}

// NewDialogueTopicBudget builds an idle dialogue budget with the given topic
// graph.
func NewDialogueTopicBudget(cfg DialogueConfig) *DialogueTopicBudget {
	return &DialogueTopicBudget{
		cfg:       cloneDialogueConfig(cfg),
		known:     make(map[string]bool),
		pending:   make(map[string]bool),
		asked:     make(map[string]int),
		summaries: make(map[string]string),
		seen:      make(map[string]bool),
	}
}

// Config returns the quota and topic graph the budget was built with.
func (b *DialogueTopicBudget) Config() DialogueConfig {
	b.mu.Lock()
	defer b.mu.Unlock()
	return cloneDialogueConfig(b.cfg)
}

// Frame returns the current logical frame.
func (b *DialogueTopicBudget) Frame() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.frame
}

// Quota returns the remaining question quota of the active session.
func (b *DialogueTopicBudget) Quota() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.quota
}

// Active reports whether a dialogue session is open.
func (b *DialogueTopicBudget) Active() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.active
}

// KnownKeywords returns the keywords already active in unlock checks.
func (b *DialogueTopicBudget) KnownKeywords() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return sortedBoolKeys(b.known)
}

// AskedTopics returns the topics already asked in the current generation.
func (b *DialogueTopicBudget) AskedTopics() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	asked := make([]string, 0, len(b.asked))
	seen := make(map[string]bool, len(b.asked))
	for i := range b.cfg.Topics {
		topicID := b.cfg.Topics[i].TopicID
		if _, ok := b.asked[topicID]; ok && !seen[topicID] {
			asked = append(asked, topicID)
			seen[topicID] = true
		}
	}
	return asked
}

// TopicViewOf returns one visible topic and whether it exists in the graph.
func (b *DialogueTopicBudget) TopicViewOf(topicID string) (TopicView, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.active {
		return TopicView{}, false
	}
	index, topic, ok := b.topicLocked(topicID)
	if !ok || index >= b.visibleCountLocked() {
		return TopicView{}, false
	}
	return b.topicViewLocked(topic), true
}

// VisibleTopics returns the visible topics in graph order.
func (b *DialogueTopicBudget) VisibleTopics() []TopicView {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.active {
		return []TopicView{}
	}
	count := b.visibleCountLocked()
	views := make([]TopicView, 0, count)
	for i := 0; i < count; i++ {
		views = append(views, b.topicViewLocked(b.cfg.Topics[i]))
	}
	return views
}

// Stats reports cumulative counters.
func (b *DialogueTopicBudget) Stats() DialogueStats {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.statsLocked()
}

func (b *DialogueTopicBudget) statsLocked() DialogueStats {
	return DialogueStats{
		Sessions:      b.sessions,
		FreshAnswers:  b.freshAnswers,
		CachedAnswers: b.cachedAnswers,
		Refusals:      b.refusals,
		Keywords:      len(b.known),
		QuotaSpent:    b.quotaSpent,
	}
}

// BeginSession opens a new dialogue generation and resets quota and topic
// state.
func (b *DialogueTopicBudget) BeginSession(req SessionRequest) (SessionInfo, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if strings.TrimSpace(req.SessionID) == "" || req.Frame < 0 {
		return SessionInfo{}, ErrInvalidRequest
	}
	if b.active {
		return SessionInfo{}, ErrSessionActive
	}
	if req.Frame < b.frame {
		return SessionInfo{}, ErrFrameRegression
	}

	b.generation++
	b.frame = req.Frame
	b.active = true
	b.sessionID = req.SessionID
	b.quota = b.initialQuotaLocked()
	b.asked = make(map[string]int)
	b.summaries = make(map[string]string)
	b.sessions++

	return SessionInfo{
		SessionID:  b.sessionID,
		Generation: b.generation,
		Frame:      b.frame,
		Quota:      b.quota,
	}, nil
}

// EndSession closes the active session and reports its leftovers.
func (b *DialogueTopicBudget) EndSession() (DialogueExit, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if !b.active {
		return DialogueExit{}, ErrNoSession
	}
	exit := DialogueExit{
		SessionID:  b.sessionID,
		Generation: b.generation,
		Frame:      b.frame,
		QuotaLeft:  b.quota,
		Asked:      len(b.asked),
	}

	b.active = false
	b.sessionID = ""
	b.quota = b.initialQuotaLocked()
	b.asked = make(map[string]int)
	b.summaries = make(map[string]string)

	return exit, nil
}

// LearnKeyword registers a keyword to become active on the next frame.
func (b *DialogueTopicBudget) LearnKeyword(keyword string) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	if !b.active {
		return ErrNoSession
	}
	if strings.TrimSpace(keyword) == "" {
		return ErrInvalidRequest
	}
	if b.known[keyword] || b.pending[keyword] {
		return nil
	}
	b.pending[keyword] = true
	return nil
}

// AdvanceFrame moves the logical frame forward and promotes pending keywords.
func (b *DialogueTopicBudget) AdvanceFrame(frames int) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if !b.active {
		return 0, ErrNoSession
	}
	if frames < 0 {
		return b.frame, ErrInvalidRequest
	}
	if frames == 0 {
		return b.frame, nil
	}

	b.frame += frames
	for keyword := range b.pending {
		b.known[keyword] = true
	}
	if len(b.pending) > 0 {
		b.pending = make(map[string]bool)
	}
	return b.frame, nil
}

// AskTopic answers one topic, consuming quota only on the first ask.
func (b *DialogueTopicBudget) AskTopic(req AskRequest) (Answer, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if !b.active {
		b.refusals++
		return Answer{}, ErrNoSession
	}
	if strings.TrimSpace(req.RequestID) == "" || strings.TrimSpace(req.TopicID) == "" {
		b.refusals++
		return Answer{}, ErrInvalidRequest
	}
	if req.Frame < b.frame {
		b.refusals++
		return Answer{}, ErrFrameRegression
	}
	if b.seen[req.RequestID] {
		b.refusals++
		return Answer{}, ErrDuplicateRequest
	}

	index, topic, ok := b.topicLocked(req.TopicID)
	if !ok {
		b.refusals++
		return Answer{}, ErrUnknownTopic
	}
	if index >= b.visibleCountLocked() {
		b.refusals++
		return Answer{}, ErrTopicNotVisible
	}

	if followUps, asked := b.asked[topic.TopicID]; asked {
		if followUps >= b.followUpLimitLocked() {
			b.refusals++
			return Answer{}, ErrFollowUpLimit
		}
		followUps++
		b.asked[topic.TopicID] = followUps
		b.seen[req.RequestID] = true
		b.cachedAnswers++
		return Answer{
			RequestID:  req.RequestID,
			TopicID:    topic.TopicID,
			Text:       b.summaries[topic.TopicID],
			Cached:     true,
			QuotaLeft:  b.quota,
			FollowUps:  followUps,
			Generation: b.generation,
		}, nil
	}

	if !b.unlockedLocked(topic) {
		b.refusals++
		return Answer{}, ErrTopicLocked
	}
	if b.quota <= 0 {
		b.refusals++
		return Answer{}, ErrNoQuota
	}

	b.quota--
	b.asked[topic.TopicID] = 0
	b.summaries[topic.TopicID] = topic.Answer
	b.seen[req.RequestID] = true
	b.freshAnswers++
	b.quotaSpent++
	return Answer{
		RequestID:  req.RequestID,
		TopicID:    topic.TopicID,
		Text:       topic.Answer,
		Cached:     false,
		QuotaLeft:  b.quota,
		FollowUps:  0,
		Generation: b.generation,
	}, nil
}

// Snapshot exports the full dialogue state.
func (b *DialogueTopicBudget) Snapshot() ([]byte, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	snapshot := dialogueBudgetSnapshot{
		Format:     dialogueBudgetSnapshotFormat,
		Version:    dialogueBudgetSnapshotVersion,
		Frame:      b.frame,
		Generation: b.generation,
		Active:     b.active,
		SessionID:  b.sessionID,
		Quota:      b.quota,
		Known:      sortedBoolKeys(b.known),
		Pending:    sortedBoolKeys(b.pending),
		Asked:      make([]dialogueAskedSnapshot, 0, len(b.asked)),
		Seen:       sortedBoolKeys(b.seen),
		Stats:      b.statsLocked(),
	}
	askedSet := make(map[string]bool, len(b.asked))
	for i := range b.cfg.Topics {
		topicID := b.cfg.Topics[i].TopicID
		followUps, ok := b.asked[topicID]
		if !ok || askedSet[topicID] {
			continue
		}
		askedSet[topicID] = true
		snapshot.Asked = append(snapshot.Asked, dialogueAskedSnapshot{
			TopicID:   topicID,
			Summary:   b.summaries[topicID],
			FollowUps: followUps,
		})
	}
	return json.Marshal(snapshot)
}

// Restore replaces the full dialogue state from a snapshot.
func (b *DialogueTopicBudget) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var snapshot dialogueBudgetSnapshot
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&snapshot); err != nil {
		return ErrBadSnapshot
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return ErrBadSnapshot
	}
	if snapshot.Format != dialogueBudgetSnapshotFormat || snapshot.Version != dialogueBudgetSnapshotVersion {
		return ErrBadSnapshot
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	if snapshot.Frame < 0 || snapshot.Generation < 0 || snapshot.Quota < 0 {
		return ErrBadSnapshot
	}
	if snapshot.Quota > b.initialQuotaLocked() {
		return ErrBadSnapshot
	}
	if snapshot.Active && strings.TrimSpace(snapshot.SessionID) == "" {
		return ErrBadSnapshot
	}
	if snapshot.Active && snapshot.Generation < 1 {
		return ErrBadSnapshot
	}
	if !snapshot.Active && snapshot.SessionID != "" {
		return ErrBadSnapshot
	}
	if !snapshot.Active && len(snapshot.Asked) > 0 {
		return ErrBadSnapshot
	}

	known, err := boolSet(snapshot.Known)
	if err != nil {
		return ErrBadSnapshot
	}
	pending, err := boolSet(snapshot.Pending)
	if err != nil {
		return ErrBadSnapshot
	}
	seen, err := boolSet(snapshot.Seen)
	if err != nil {
		return ErrBadSnapshot
	}
	for keyword := range pending {
		if known[keyword] {
			return ErrBadSnapshot
		}
	}

	asked := make(map[string]int, len(snapshot.Asked))
	summaries := make(map[string]string, len(snapshot.Asked))
	for _, record := range snapshot.Asked {
		if strings.TrimSpace(record.TopicID) == "" {
			return ErrBadSnapshot
		}
		if _, exists := asked[record.TopicID]; exists {
			return ErrBadSnapshot
		}
		index, topic, ok := b.topicLocked(record.TopicID)
		if !ok || index >= b.visibleCountLocked() {
			return ErrBadSnapshot
		}
		if record.FollowUps < 0 || record.FollowUps > b.followUpLimitLocked() {
			return ErrBadSnapshot
		}
		asked[topic.TopicID] = record.FollowUps
		summaries[topic.TopicID] = record.Summary
	}

	stats := snapshot.Stats
	if stats.Sessions < 0 || stats.FreshAnswers < 0 || stats.CachedAnswers < 0 ||
		stats.Refusals < 0 || stats.Keywords < 0 || stats.QuotaSpent < 0 {
		return ErrBadSnapshot
	}

	b.frame = snapshot.Frame
	b.generation = snapshot.Generation
	b.active = snapshot.Active
	b.sessionID = snapshot.SessionID
	b.quota = snapshot.Quota
	b.known = known
	b.pending = pending
	b.asked = asked
	b.summaries = summaries
	b.seen = seen
	b.sessions = stats.Sessions
	b.freshAnswers = stats.FreshAnswers
	b.cachedAnswers = stats.CachedAnswers
	b.refusals = stats.Refusals
	b.quotaSpent = stats.QuotaSpent
	return nil
}

const (
	dialogueBudgetSnapshotFormat  = "dialogue-topic-budget"
	dialogueBudgetSnapshotVersion = 1
)

type dialogueBudgetSnapshot struct {
	Format     string                  `json:"format"`
	Version    int                     `json:"version"`
	Frame      int                     `json:"frame"`
	Generation int                     `json:"generation"`
	Active     bool                    `json:"active"`
	SessionID  string                  `json:"session_id"`
	Quota      int                     `json:"quota"`
	Known      []string                `json:"known_keywords"`
	Pending    []string                `json:"pending_keywords"`
	Asked      []dialogueAskedSnapshot `json:"asked_topics"`
	Seen       []string                `json:"seen_requests"`
	Stats      DialogueStats           `json:"stats"`
}

type dialogueAskedSnapshot struct {
	TopicID   string `json:"topic_id"`
	Summary   string `json:"summary"`
	FollowUps int    `json:"follow_ups"`
}

func cloneDialogueConfig(cfg DialogueConfig) DialogueConfig {
	cloned := cfg
	if cfg.Topics != nil {
		cloned.Topics = make([]TopicSpec, len(cfg.Topics))
		for i := range cfg.Topics {
			topic := cfg.Topics[i]
			if topic.Keywords != nil {
				topic.Keywords = append([]string(nil), topic.Keywords...)
			}
			cloned.Topics[i] = topic
		}
	}
	return cloned
}

func sortedBoolKeys(set map[string]bool) []string {
	keys := make([]string, 0, len(set))
	for key, enabled := range set {
		if enabled {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	return keys
}

func boolSet(values []string) (map[string]bool, error) {
	set := make(map[string]bool, len(values))
	for _, value := range values {
		if strings.TrimSpace(value) == "" {
			return nil, ErrBadSnapshot
		}
		if set[value] {
			return nil, ErrBadSnapshot
		}
		set[value] = true
	}
	return set, nil
}

func (b *DialogueTopicBudget) topicLocked(topicID string) (int, TopicSpec, bool) {
	for i := range b.cfg.Topics {
		if b.cfg.Topics[i].TopicID == topicID {
			return i, b.cfg.Topics[i], true
		}
	}
	return 0, TopicSpec{}, false
}

func (b *DialogueTopicBudget) visibleCountLocked() int {
	if b.cfg.MaxVisibleTopics <= 0 {
		return 0
	}
	if b.cfg.MaxVisibleTopics < len(b.cfg.Topics) {
		return b.cfg.MaxVisibleTopics
	}
	return len(b.cfg.Topics)
}

func (b *DialogueTopicBudget) initialQuotaLocked() int {
	if b.cfg.QuotaPerSession <= 0 {
		return 0
	}
	return b.cfg.QuotaPerSession
}

func (b *DialogueTopicBudget) followUpLimitLocked() int {
	if b.cfg.MaxFollowUps <= 0 {
		return 0
	}
	return b.cfg.MaxFollowUps
}

func (b *DialogueTopicBudget) unlockedLocked(topic TopicSpec) bool {
	for _, keyword := range topic.Keywords {
		if !b.known[keyword] {
			return false
		}
	}
	return true
}

func (b *DialogueTopicBudget) topicViewLocked(topic TopicSpec) TopicView {
	view := TopicView{
		TopicID: topic.TopicID,
		Title:   topic.Title,
	}
	if followUps, asked := b.asked[topic.TopicID]; asked {
		view.Status = TopicAsked
		view.Summary = b.summaries[topic.TopicID]
		view.FollowUps = followUps
		return view
	}
	if !b.unlockedLocked(topic) {
		view.Status = TopicLocked
		return view
	}
	if b.quota <= 0 {
		view.Status = TopicQuotaBlocked
		return view
	}
	view.Status = TopicAskable
	return view
}
