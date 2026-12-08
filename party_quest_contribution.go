package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"sync"
)

// Errors reported while accepting quests, moving players in and out of the
// party, recording events and settling contributions.
var (
	ErrInvalidRequest      = errors.New("invalid request")
	ErrQuestExists         = errors.New("quest already accepted")
	ErrQuestNotFound       = errors.New("quest not found")
	ErrQuestNotJoinable    = errors.New("quest is not joinable")
	ErrMemberNotJoined     = errors.New("player is not in the party")
	ErrSegmentBudget       = errors.New("contribution segment budget exhausted")
	ErrContributionBudget  = errors.New("player contribution budget exhausted")
	ErrQuestDeliverable    = errors.New("quest is already deliverable")
	ErrQuestSettled        = errors.New("quest is already settled")
	ErrQuestNotDeliverable = errors.New("quest is not deliverable")
	ErrBadSnapshot         = errors.New("malformed quest snapshot")
)

// QuestStatus is the lifecycle state of one party quest.
type QuestStatus string

// Quest lifecycle states.
const (
	QuestStatusActive      QuestStatus = "active"
	QuestStatusDeliverable QuestStatus = "deliverable"
	QuestStatusSettled     QuestStatus = "settled"
)

// QuestConfig carries the contribution segment bound, the per-player
// contribution bound and the reward thresholds. A non-positive bound means
// no bound.
type QuestConfig struct {
	MaxSegmentsPerMember     int
	MaxContributionPerMember int
	RewardLayers             []int
}

// QuestProgress is the shared progress of one quest.
type QuestProgress struct {
	Current  int
	Required int
}

// MemberContribution is one player's contribution inside one quest.
type MemberContribution struct {
	MemberID    string
	Total       int
	Segments    int
	Frozen      bool
	RewardLayer int
}

// QuestState is the visible state of one quest.
type QuestState struct {
	QuestID  string
	PartyID  string
	Status   QuestStatus
	Progress QuestProgress
	Joined   int
}

// QuestStats reports the current quest table composition.
type QuestStats struct {
	Quests      int
	Active      int
	Deliverable int
	Settled     int
	Joined      int
	Segments    int
	Frozen      int
}

type memberRecord struct {
	segments []int
	joined   bool
	frozen   bool
}

type questRecord struct {
	partyID  string
	required int
	progress int
	status   QuestStatus
	members  map[string]*memberRecord
}

// PartyQuestContribution owns party quests, their shared progress and the
// per-player contribution records written while the party advances.
type PartyQuestContribution struct {
	mu         sync.RWMutex
	cfg        QuestConfig
	quests     map[string]*questRecord
	usedEvents map[string]struct{}
}

// NewPartyQuestContribution builds an empty quest table with the given bounds.
func NewPartyQuestContribution(cfg QuestConfig) *PartyQuestContribution {
	return &PartyQuestContribution{
		cfg:        cloneConfig(cfg),
		quests:     make(map[string]*questRecord),
		usedEvents: make(map[string]struct{}),
	}
}

// Config returns the bounds the table was built with.
func (q *PartyQuestContribution) Config() QuestConfig {
	q.mu.RLock()
	defer q.mu.RUnlock()
	return cloneConfig(q.cfg)
}

// AcceptQuest registers one quest for a party with the required progress.
func (q *PartyQuestContribution) AcceptQuest(questID, partyID string, required int) error {
	if questID == "" || partyID == "" || required <= 0 {
		return ErrInvalidRequest
	}

	q.mu.Lock()
	defer q.mu.Unlock()

	q.ensureMaps()
	if _, exists := q.quests[questID]; exists {
		return ErrQuestExists
	}
	q.quests[questID] = &questRecord{
		partyID:  partyID,
		required: required,
		status:   QuestStatusActive,
		members:  make(map[string]*memberRecord),
	}
	return nil
}

// JoinMember adds a player to the party of an active quest. A player that
// left earlier starts a new contribution segment.
func (q *PartyQuestContribution) JoinMember(questID, memberID string) error {
	if questID == "" || memberID == "" {
		return ErrInvalidRequest
	}

	q.mu.Lock()
	defer q.mu.Unlock()

	quest, ok := q.quests[questID]
	if !ok {
		return ErrQuestNotFound
	}
	if quest.status != QuestStatusActive {
		return ErrQuestNotJoinable
	}

	member, ok := quest.members[memberID]
	if ok && member.joined {
		return nil
	}

	segmentCount := 0
	if ok {
		segmentCount = len(member.segments)
	}
	if q.cfg.MaxSegmentsPerMember > 0 && segmentCount >= q.cfg.MaxSegmentsPerMember {
		return ErrSegmentBudget
	}

	if !ok {
		member = &memberRecord{segments: make([]int, 0, 1)}
		quest.members[memberID] = member
	}
	member.segments = append(member.segments, 0)
	member.joined = true
	member.frozen = false
	return nil
}

// LeaveMember removes a player from the party and freezes the contribution
// recorded so far.
func (q *PartyQuestContribution) LeaveMember(questID, memberID string) error {
	if questID == "" || memberID == "" {
		return ErrInvalidRequest
	}

	q.mu.Lock()
	defer q.mu.Unlock()

	quest, ok := q.quests[questID]
	if !ok {
		return ErrQuestNotFound
	}
	if quest.status == QuestStatusSettled {
		return ErrQuestSettled
	}

	member, ok := quest.members[memberID]
	if !ok || !member.joined {
		return ErrMemberNotJoined
	}
	member.joined = false
	member.frozen = true
	return nil
}

// ReportEvent advances the shared progress by the effective amount and writes
// the same amount into the reporting player's contribution in one step.
func (q *PartyQuestContribution) ReportEvent(questID, memberID, eventID string, amount int) (QuestProgress, error) {
	if questID == "" || memberID == "" || eventID == "" || amount <= 0 {
		return QuestProgress{}, ErrInvalidRequest
	}

	q.mu.Lock()
	defer q.mu.Unlock()

	quest, ok := q.quests[questID]
	if !ok {
		return QuestProgress{}, ErrQuestNotFound
	}

	member, ok := quest.members[memberID]
	if !ok || !member.joined {
		return QuestProgress{}, ErrMemberNotJoined
	}

	progress := QuestProgress{Current: quest.progress, Required: quest.required}
	if _, seen := q.usedEvents[eventID]; seen {
		return progress, nil
	}
	if quest.status == QuestStatusSettled {
		return progress, ErrQuestSettled
	}
	if quest.status == QuestStatusDeliverable {
		return progress, ErrQuestDeliverable
	}

	remaining := quest.required - quest.progress
	if remaining <= 0 {
		return progress, ErrQuestDeliverable
	}
	effective := amount
	if effective > remaining {
		effective = remaining
	}

	total, overflow := sumSegments(member.segments)
	if overflow {
		return progress, ErrContributionBudget
	}
	if q.cfg.MaxContributionPerMember > 0 {
		limit := q.cfg.MaxContributionPerMember
		if total > limit || effective > limit-total {
			return progress, ErrContributionBudget
		}
	} else if effective > maxInt()-total {
		return progress, ErrContributionBudget
	}

	// The shared progress, the reporting member's open segment and the global
	// event marker are committed together while the table lock is held.
	member.segments[len(member.segments)-1] += effective
	quest.progress += effective
	q.usedEvents[eventID] = struct{}{}
	if quest.progress >= quest.required {
		quest.status = QuestStatusDeliverable
	}
	return QuestProgress{Current: quest.progress, Required: quest.required}, nil
}

// Contribution returns one player's contribution inside one quest.
func (q *PartyQuestContribution) Contribution(questID, memberID string) (MemberContribution, bool) {
	q.mu.RLock()
	defer q.mu.RUnlock()

	quest, ok := q.quests[questID]
	if !ok {
		return MemberContribution{}, false
	}
	member, ok := quest.members[memberID]
	if !ok {
		return MemberContribution{}, false
	}
	total, _ := sumSegments(member.segments)
	layer := 0
	if quest.status == QuestStatusSettled {
		layer = rewardLayer(total, q.cfg.RewardLayers)
	}
	return MemberContribution{
		MemberID:    memberID,
		Total:       total,
		Segments:    len(member.segments),
		Frozen:      member.frozen,
		RewardLayer: layer,
	}, true
}

// State returns one quest by identifier.
func (q *PartyQuestContribution) State(questID string) (QuestState, bool) {
	q.mu.RLock()
	defer q.mu.RUnlock()

	quest, ok := q.quests[questID]
	if !ok {
		return QuestState{}, false
	}
	joined := 0
	for _, member := range quest.members {
		if member.joined {
			joined++
		}
	}
	return QuestState{
		QuestID: questID,
		PartyID: quest.partyID,
		Status:  quest.status,
		Progress: QuestProgress{
			Current:  quest.progress,
			Required: quest.required,
		},
		Joined: joined,
	}, true
}

// Settle closes a deliverable quest and returns every player's contribution in
// reward order.
func (q *PartyQuestContribution) Settle(questID string) ([]MemberContribution, error) {
	if questID == "" {
		return nil, ErrInvalidRequest
	}

	q.mu.Lock()
	defer q.mu.Unlock()

	quest, ok := q.quests[questID]
	if !ok {
		return nil, ErrQuestNotFound
	}
	if quest.status == QuestStatusSettled {
		return nil, ErrQuestSettled
	}
	if quest.status != QuestStatusDeliverable {
		return nil, ErrQuestNotDeliverable
	}

	quest.status = QuestStatusSettled
	return settlement(quest, q.cfg.RewardLayers), nil
}

// Abandon closes an active or deliverable quest and returns every player's
// contribution in reward order.
func (q *PartyQuestContribution) Abandon(questID string) ([]MemberContribution, error) {
	if questID == "" {
		return nil, ErrInvalidRequest
	}

	q.mu.Lock()
	defer q.mu.Unlock()

	quest, ok := q.quests[questID]
	if !ok {
		return nil, ErrQuestNotFound
	}
	if quest.status == QuestStatusSettled {
		return nil, ErrQuestSettled
	}

	quest.status = QuestStatusSettled
	return settlement(quest, q.cfg.RewardLayers), nil
}

// Stats reports quest counts, joined players, contribution segments and frozen
// players.
func (q *PartyQuestContribution) Stats() QuestStats {
	q.mu.RLock()
	defer q.mu.RUnlock()

	stats := QuestStats{Quests: len(q.quests)}
	for _, quest := range q.quests {
		switch quest.status {
		case QuestStatusActive:
			stats.Active++
		case QuestStatusDeliverable:
			stats.Deliverable++
		case QuestStatusSettled:
			stats.Settled++
		}
		for _, member := range quest.members {
			stats.Segments += len(member.segments)
			if member.joined {
				stats.Joined++
			}
			if member.frozen {
				stats.Frozen++
			}
		}
	}
	return stats
}

const (
	snapshotMagic   = "gsb/batch66-go-game-dev-06/party-quest-contribution"
	snapshotVersion = 1
)

type questSnapshot struct {
	QuestID  string           `json:"quest_id"`
	PartyID  string           `json:"party_id"`
	Required int              `json:"required"`
	Progress int              `json:"progress"`
	Status   QuestStatus      `json:"status"`
	Members  []memberSnapshot `json:"members"`
}

type memberSnapshot struct {
	MemberID string `json:"member_id"`
	Segments []int  `json:"segments"`
	Joined   bool   `json:"joined"`
	Frozen   bool   `json:"frozen"`
}

type partyQuestSnapshot struct {
	Magic      string          `json:"magic"`
	Version    int             `json:"version"`
	Config     QuestConfig     `json:"config"`
	Quests     []questSnapshot `json:"quests"`
	UsedEvents []string        `json:"used_events"`
}

// Snapshot exports config, quest states, progress, contribution segments,
// frozen flags and used event identifiers.
func (q *PartyQuestContribution) Snapshot() ([]byte, error) {
	q.mu.RLock()
	defer q.mu.RUnlock()

	doc := partyQuestSnapshot{
		Magic:   snapshotMagic,
		Version: snapshotVersion,
		Config:  cloneConfig(q.cfg),
		Quests:  make([]questSnapshot, 0, len(q.quests)),
	}
	questIDs := make([]string, 0, len(q.quests))
	for questID := range q.quests {
		questIDs = append(questIDs, questID)
	}
	sort.Strings(questIDs)
	for _, questID := range questIDs {
		quest := q.quests[questID]
		item := questSnapshot{
			QuestID:  questID,
			PartyID:  quest.partyID,
			Required: quest.required,
			Progress: quest.progress,
			Status:   quest.status,
			Members:  make([]memberSnapshot, 0, len(quest.members)),
		}
		memberIDs := make([]string, 0, len(quest.members))
		for memberID := range quest.members {
			memberIDs = append(memberIDs, memberID)
		}
		sort.Strings(memberIDs)
		for _, memberID := range memberIDs {
			member := quest.members[memberID]
			item.Members = append(item.Members, memberSnapshot{
				MemberID: memberID,
				Segments: append([]int(nil), member.segments...),
				Joined:   member.joined,
				Frozen:   member.frozen,
			})
		}
		doc.Quests = append(doc.Quests, item)
	}
	doc.UsedEvents = make([]string, 0, len(q.usedEvents))
	for eventID := range q.usedEvents {
		doc.UsedEvents = append(doc.UsedEvents, eventID)
	}
	sort.Strings(doc.UsedEvents)

	data, err := json.Marshal(doc)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the whole quest table state from a snapshot.
func (q *PartyQuestContribution) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var doc partyQuestSnapshot
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&doc); err != nil {
		return ErrBadSnapshot
	}
	if err := ensureEOF(dec); err != nil {
		return ErrBadSnapshot
	}
	if doc.Magic != snapshotMagic || doc.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	cfg := cloneConfig(doc.Config)
	quests, usedEvents, ok := buildRestoredState(doc, cfg)
	if !ok {
		return ErrBadSnapshot
	}

	q.mu.Lock()
	defer q.mu.Unlock()
	q.cfg = cfg
	q.quests = quests
	q.usedEvents = usedEvents
	return nil
}

func (q *PartyQuestContribution) ensureMaps() {
	if q.quests == nil {
		q.quests = make(map[string]*questRecord)
	}
	if q.usedEvents == nil {
		q.usedEvents = make(map[string]struct{})
	}
}

func cloneConfig(cfg QuestConfig) QuestConfig {
	cfg.RewardLayers = append([]int(nil), cfg.RewardLayers...)
	return cfg
}

func sumSegments(segments []int) (int, bool) {
	total := 0
	for _, amount := range segments {
		if amount < 0 {
			return 0, true
		}
		if amount > maxInt()-total {
			return 0, true
		}
		total += amount
	}
	return total, false
}

func maxInt() int {
	return int(^uint(0) >> 1)
}

func rewardLayer(total int, layers []int) int {
	layer := 0
	for _, threshold := range layers {
		if total >= threshold {
			layer++
		}
	}
	return layer
}

func settlement(quest *questRecord, layers []int) []MemberContribution {
	result := make([]MemberContribution, 0, len(quest.members))
	for memberID, member := range quest.members {
		total, _ := sumSegments(member.segments)
		result = append(result, MemberContribution{
			MemberID:    memberID,
			Total:       total,
			Segments:    len(member.segments),
			Frozen:      member.frozen,
			RewardLayer: rewardLayer(total, layers),
		})
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].Total != result[j].Total {
			return result[i].Total > result[j].Total
		}
		return result[i].MemberID < result[j].MemberID
	})
	return result
}

func ensureEOF(dec *json.Decoder) error {
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return errors.New("trailing snapshot data")
		}
		return err
	}
	return nil
}

func buildRestoredState(doc partyQuestSnapshot, cfg QuestConfig) (map[string]*questRecord, map[string]struct{}, bool) {
	quests := make(map[string]*questRecord, len(doc.Quests))
	for _, item := range doc.Quests {
		if item.QuestID == "" || item.PartyID == "" || item.Required <= 0 {
			return nil, nil, false
		}
		if _, exists := quests[item.QuestID]; exists {
			return nil, nil, false
		}
		if !validQuestSnapshot(item) {
			return nil, nil, false
		}

		quest := &questRecord{
			partyID:  item.PartyID,
			required: item.Required,
			progress: item.Progress,
			status:   item.Status,
			members:  make(map[string]*memberRecord, len(item.Members)),
		}
		for _, memberItem := range item.Members {
			if memberItem.MemberID == "" || len(memberItem.Segments) == 0 {
				return nil, nil, false
			}
			if _, exists := quest.members[memberItem.MemberID]; exists {
				return nil, nil, false
			}
			if !validMemberSnapshot(memberItem, cfg) {
				return nil, nil, false
			}
			quest.members[memberItem.MemberID] = &memberRecord{
				segments: append([]int(nil), memberItem.Segments...),
				joined:   memberItem.Joined,
				frozen:   memberItem.Frozen,
			}
		}
		quests[item.QuestID] = quest
	}

	usedEvents := make(map[string]struct{}, len(doc.UsedEvents))
	for _, eventID := range doc.UsedEvents {
		if eventID == "" {
			return nil, nil, false
		}
		if _, exists := usedEvents[eventID]; exists {
			return nil, nil, false
		}
		usedEvents[eventID] = struct{}{}
	}
	return quests, usedEvents, true
}

func validQuestSnapshot(item questSnapshot) bool {
	if item.Progress < 0 || item.Progress > item.Required {
		return false
	}
	switch item.Status {
	case QuestStatusActive:
		return item.Progress < item.Required
	case QuestStatusDeliverable:
		return item.Progress == item.Required
	case QuestStatusSettled:
		return true
	default:
		return false
	}
}

func validMemberSnapshot(member memberSnapshot, cfg QuestConfig) bool {
	if member.Joined && member.Frozen {
		return false
	}
	if !member.Joined && !member.Frozen {
		return false
	}
	if cfg.MaxSegmentsPerMember > 0 && len(member.Segments) > cfg.MaxSegmentsPerMember {
		return false
	}
	total, overflow := sumSegments(member.Segments)
	if overflow {
		return false
	}
	if cfg.MaxContributionPerMember > 0 && total > cfg.MaxContributionPerMember {
		return false
	}
	return true
}
