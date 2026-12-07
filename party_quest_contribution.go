package task

import "errors"

var errNotImplemented = errors.New("not implemented")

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

// PartyQuestContribution owns party quests, their shared progress and the
// per-player contribution records written while the party advances.
type PartyQuestContribution struct {
	cfg QuestConfig
}

// NewPartyQuestContribution builds an empty quest table with the given bounds.
func NewPartyQuestContribution(cfg QuestConfig) *PartyQuestContribution {
	return &PartyQuestContribution{cfg: cfg}
}

// Config returns the bounds the table was built with.
func (q *PartyQuestContribution) Config() QuestConfig {
	return q.cfg
}

// AcceptQuest registers one quest for a party with the required progress.
func (q *PartyQuestContribution) AcceptQuest(questID, partyID string, required int) error {
	return errNotImplemented
}

// JoinMember adds a player to the party of an active quest. A player that
// left earlier starts a new contribution segment.
func (q *PartyQuestContribution) JoinMember(questID, memberID string) error {
	return errNotImplemented
}

// LeaveMember removes a player from the party and freezes the contribution
// recorded so far.
func (q *PartyQuestContribution) LeaveMember(questID, memberID string) error {
	return errNotImplemented
}

// ReportEvent advances the shared progress by the effective amount and writes
// the same amount into the reporting player's contribution in one step.
func (q *PartyQuestContribution) ReportEvent(questID, memberID, eventID string, amount int) (QuestProgress, error) {
	return QuestProgress{}, errNotImplemented
}

// Contribution returns one player's contribution inside one quest.
func (q *PartyQuestContribution) Contribution(questID, memberID string) (MemberContribution, bool) {
	return MemberContribution{}, false
}

// State returns one quest by identifier.
func (q *PartyQuestContribution) State(questID string) (QuestState, bool) {
	return QuestState{}, false
}

// Settle closes a deliverable quest and returns every player's contribution in
// reward order.
func (q *PartyQuestContribution) Settle(questID string) ([]MemberContribution, error) {
	return nil, errNotImplemented
}

// Abandon closes an active or deliverable quest and returns every player's
// contribution in reward order.
func (q *PartyQuestContribution) Abandon(questID string) ([]MemberContribution, error) {
	return nil, errNotImplemented
}

// Stats reports quest counts, joined players, contribution segments and frozen
// players.
func (q *PartyQuestContribution) Stats() QuestStats {
	return QuestStats{}
}

// Snapshot exports config, quest states, progress, contribution segments,
// frozen flags and used event identifiers.
func (q *PartyQuestContribution) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole quest table state from a snapshot.
func (q *PartyQuestContribution) Restore(data []byte) error {
	return errNotImplemented
}
