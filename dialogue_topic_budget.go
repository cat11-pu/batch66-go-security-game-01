package task

import "errors"

var errNotImplemented = errors.New("not implemented")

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
		cfg:       cfg,
		known:     make(map[string]bool),
		pending:   make(map[string]bool),
		asked:     make(map[string]int),
		summaries: make(map[string]string),
		seen:      make(map[string]bool),
	}
}

// Config returns the quota and topic graph the budget was built with.
func (b *DialogueTopicBudget) Config() DialogueConfig {
	return b.cfg
}

// Frame returns the current logical frame.
func (b *DialogueTopicBudget) Frame() int {
	return b.frame
}

// Quota returns the remaining question quota of the active session.
func (b *DialogueTopicBudget) Quota() int {
	return b.quota
}

// Active reports whether a dialogue session is open.
func (b *DialogueTopicBudget) Active() bool {
	return b.active
}

// KnownKeywords returns the keywords already active in unlock checks.
func (b *DialogueTopicBudget) KnownKeywords() []string {
	return nil
}

// AskedTopics returns the topics already asked in the current generation.
func (b *DialogueTopicBudget) AskedTopics() []string {
	return nil
}

// TopicViewOf returns one visible topic and whether it exists in the graph.
func (b *DialogueTopicBudget) TopicViewOf(topicID string) (TopicView, bool) {
	return TopicView{}, false
}

// VisibleTopics returns the visible topics in graph order.
func (b *DialogueTopicBudget) VisibleTopics() []TopicView {
	return nil
}

// Stats reports cumulative counters.
func (b *DialogueTopicBudget) Stats() DialogueStats {
	return DialogueStats{
		Sessions:      b.sessions,
		FreshAnswers:  b.freshAnswers,
		CachedAnswers: b.cachedAnswers,
		Refusals:      b.refusals,
		QuotaSpent:    b.quotaSpent,
	}
}

// BeginSession opens a new dialogue generation and resets quota and topic
// state.
func (b *DialogueTopicBudget) BeginSession(req SessionRequest) (SessionInfo, error) {
	return SessionInfo{}, errNotImplemented
}

// EndSession closes the active session and reports its leftovers.
func (b *DialogueTopicBudget) EndSession() (DialogueExit, error) {
	return DialogueExit{}, errNotImplemented
}

// LearnKeyword registers a keyword to become active on the next frame.
func (b *DialogueTopicBudget) LearnKeyword(keyword string) error {
	return errNotImplemented
}

// AdvanceFrame moves the logical frame forward and promotes pending keywords.
func (b *DialogueTopicBudget) AdvanceFrame(frames int) (int, error) {
	return 0, errNotImplemented
}

// AskTopic answers one topic, consuming quota only on the first ask.
func (b *DialogueTopicBudget) AskTopic(req AskRequest) (Answer, error) {
	return Answer{}, errNotImplemented
}

// Snapshot exports the full dialogue state.
func (b *DialogueTopicBudget) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the full dialogue state from a snapshot.
func (b *DialogueTopicBudget) Restore(data []byte) error {
	return errNotImplemented
}
