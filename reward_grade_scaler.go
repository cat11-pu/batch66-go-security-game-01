package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while validating the scaling table, while settling a reward
// and while loading a settlement snapshot.
var (
	ErrInvalidConfig   = errors.New("invalid grade scale config")
	ErrInvalidRequest  = errors.New("invalid reward request")
	ErrMemberBudget    = errors.New("reward member budget exceeded")
	ErrNoOnlineMembers = errors.New("no online members")
	ErrBadSnapshot     = errors.New("malformed reward snapshot")
)

// GradeScaleConfig carries the tolerance band, the band width, the per-band
// percentages, the floor experience and the member budget.
type GradeScaleConfig struct {
	Tolerance    int
	BandWidth    int
	StepPercents []int
	FloorExp     int
	MaxMembers   int
}

// MemberGrade describes one team member at settlement time. Members that are
// not online are skipped and do not take part in the team average.
type MemberGrade struct {
	Seat   int
	Grade  int
	Online bool
}

// RewardRequest is one reward to settle for a team.
type RewardRequest struct {
	RewardID    string
	SourceGrade int
	BaseExp     int
	Members     []MemberGrade
}

// Payout is the scaled experience of one member.
type Payout struct {
	Seat          int
	Grade         int
	TeamPercent   int
	MemberPercent int
	Exp           int
}

// RewardSettlement is the immutable result of settling one reward.
type RewardSettlement struct {
	RewardID     string
	SourceGrade  int
	TeamGrade    int
	TeamPercent  int
	TotalExp     int
	Payouts      []Payout
	FloorPayouts int
}

// RewardStats reports settlement activity.
type RewardStats struct {
	Settled      int
	Payouts      int
	FloorPayouts int
	Rejected     int
}

// RewardGradeScaler owns the grade gap table and the settled reward results.
type RewardGradeScaler struct {
	cfg GradeScaleConfig
	mu  sync.Mutex
}

// NewRewardGradeScaler builds an empty scaler with the given table.
func NewRewardGradeScaler(cfg GradeScaleConfig) *RewardGradeScaler {
	return &RewardGradeScaler{cfg: cfg}
}

// Config returns the table the scaler was built with.
func (s *RewardGradeScaler) Config() GradeScaleConfig {
	return s.cfg
}

// PercentFor returns the scaling percentage for one grade gap.
func (s *RewardGradeScaler) PercentFor(gap int) int {
	return 0
}

// Settle scales and records one reward.
func (s *RewardGradeScaler) Settle(req RewardRequest) (RewardSettlement, error) {
	return RewardSettlement{}, errNotImplemented
}

// Preview scales one reward without recording it.
func (s *RewardGradeScaler) Preview(req RewardRequest) (RewardSettlement, error) {
	return RewardSettlement{}, errNotImplemented
}

// Lookup returns one settled reward result.
func (s *RewardGradeScaler) Lookup(rewardID string) (RewardSettlement, bool) {
	return RewardSettlement{}, false
}

// TotalExp returns the total settled experience of one reward.
func (s *RewardGradeScaler) TotalExp(rewardID string) int {
	return 0
}

// SettledIDs returns the settled reward identifiers in settlement order.
func (s *RewardGradeScaler) SettledIDs() []string {
	return nil
}

// Stats reports settlement counters.
func (s *RewardGradeScaler) Stats() RewardStats {
	return RewardStats{}
}

// Snapshot exports settled results, identifiers and counters.
func (s *RewardGradeScaler) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole scaler state from a snapshot.
func (s *RewardGradeScaler) Restore(data []byte) error {
	return errNotImplemented
}
