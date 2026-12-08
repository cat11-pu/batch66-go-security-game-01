package task

import (
	"encoding/json"
	"errors"
	"sort"
	"sync"
)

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

const (
	snapshotFormat  = "gsb/batch66-go-game-dev-11/reward-grade-scaler"
	snapshotVersion = 1
)

type snapshotFile struct {
	Format      string             `json:"format"`
	Version     int                `json:"version"`
	Config      GradeScaleConfig   `json:"config"`
	Order       []string           `json:"order"`
	Stats       RewardStats        `json:"stats"`
	Settlements []RewardSettlement `json:"settlements"`
}

// RewardGradeScaler owns the grade gap table and the settled reward results.
type RewardGradeScaler struct {
	cfg         GradeScaleConfig
	mu          sync.Mutex
	settlements map[string]RewardSettlement
	order       []string
	stats       RewardStats
}

// NewRewardGradeScaler builds an empty scaler with the given table.
func NewRewardGradeScaler(cfg GradeScaleConfig) *RewardGradeScaler {
	return &RewardGradeScaler{
		cfg:         cloneGradeConfig(cfg),
		settlements: make(map[string]RewardSettlement),
		order:       make([]string, 0),
	}
}

// Config returns the table the scaler was built with.
func (s *RewardGradeScaler) Config() GradeScaleConfig {
	s.mu.Lock()
	defer s.mu.Unlock()
	return cloneGradeConfig(s.cfg)
}

// PercentFor returns the scaling percentage for one grade gap.
func (s *RewardGradeScaler) PercentFor(gap int) int {
	s.mu.Lock()
	cfg := s.cfg
	s.mu.Unlock()
	return percentForGradeGap(cfg, gap)
}

// Settle scales and records one reward.
func (s *RewardGradeScaler) Settle(req RewardRequest) (RewardSettlement, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !validGradeConfig(s.cfg) {
		return RewardSettlement{}, ErrInvalidConfig
	}

	if settlement, ok := s.settlements[req.RewardID]; ok {
		return cloneSettlement(settlement), nil
	}

	settlement, floorPayouts, err := planSettlement(req, s.cfg)
	if err != nil {
		s.stats.Rejected++
		return RewardSettlement{}, err
	}

	s.settlements[req.RewardID] = cloneSettlement(settlement)
	s.order = append(s.order, req.RewardID)
	s.stats.Settled++
	s.stats.Payouts += len(settlement.Payouts)
	s.stats.FloorPayouts += floorPayouts

	return cloneSettlement(settlement), nil
}

// Preview scales one reward without recording it.
func (s *RewardGradeScaler) Preview(req RewardRequest) (RewardSettlement, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !validGradeConfig(s.cfg) {
		return RewardSettlement{}, ErrInvalidConfig
	}

	settlement, _, err := planSettlement(req, s.cfg)
	if err != nil {
		return RewardSettlement{}, err
	}
	return cloneSettlement(settlement), nil
}

// Lookup returns one settled reward result.
func (s *RewardGradeScaler) Lookup(rewardID string) (RewardSettlement, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	settlement, ok := s.settlements[rewardID]
	if !ok {
		return RewardSettlement{}, false
	}
	return cloneSettlement(settlement), true
}

// TotalExp returns the total settled experience of one reward.
func (s *RewardGradeScaler) TotalExp(rewardID string) int {
	s.mu.Lock()
	defer s.mu.Unlock()

	settlement, ok := s.settlements[rewardID]
	if !ok {
		return 0
	}
	return settlement.TotalExp
}

// SettledIDs returns the settled reward identifiers in settlement order.
func (s *RewardGradeScaler) SettledIDs() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return cloneStrings(s.order)
}

// Stats reports settlement counters.
func (s *RewardGradeScaler) Stats() RewardStats {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stats
}

// Snapshot exports settled results, identifiers and counters.
func (s *RewardGradeScaler) Snapshot() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	snapshot := snapshotFile{
		Format:      snapshotFormat,
		Version:     snapshotVersion,
		Config:      cloneGradeConfig(s.cfg),
		Order:       cloneStrings(s.order),
		Stats:       s.stats,
		Settlements: make([]RewardSettlement, 0, len(s.order)),
	}
	for _, rewardID := range s.order {
		snapshot.Settlements = append(snapshot.Settlements, cloneSettlement(s.settlements[rewardID]))
	}

	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the whole scaler state from a snapshot.
func (s *RewardGradeScaler) Restore(data []byte) error {
	snapshot, err := decodeSnapshot(data)
	if err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	settlements := make(map[string]RewardSettlement, len(snapshot.Settlements))
	for _, settlement := range snapshot.Settlements {
		settlements[settlement.RewardID] = cloneSettlement(settlement)
	}

	s.cfg = cloneGradeConfig(snapshot.Config)
	s.settlements = settlements
	s.order = cloneStrings(snapshot.Order)
	s.stats = snapshot.Stats
	return nil
}

func validGradeConfig(cfg GradeScaleConfig) bool {
	if cfg.Tolerance < 0 || cfg.BandWidth <= 0 || cfg.FloorExp <= 0 || cfg.MaxMembers <= 0 {
		return false
	}
	if len(cfg.StepPercents) == 0 {
		return false
	}

	for index, percent := range cfg.StepPercents {
		if percent < 1 || percent > 100 {
			return false
		}
		if index > 0 && percent >= cfg.StepPercents[index-1] {
			return false
		}
	}
	return true
}

func validateRewardRequest(req RewardRequest, maxMembers int) error {
	if req.RewardID == "" || req.BaseExp <= 0 || req.SourceGrade < 0 {
		return ErrInvalidRequest
	}

	if len(req.Members) == 0 {
		return errors.Join(ErrInvalidRequest, ErrMemberBudget)
	}
	if len(req.Members) > maxMembers {
		return ErrMemberBudget
	}

	seenSeats := make(map[int]struct{}, len(req.Members))
	for _, member := range req.Members {
		if member.Seat <= 0 || member.Grade < 0 {
			return ErrInvalidRequest
		}
		if _, exists := seenSeats[member.Seat]; exists {
			return ErrInvalidRequest
		}
		seenSeats[member.Seat] = struct{}{}
	}
	return nil
}

func percentForGradeGap(cfg GradeScaleConfig, gap int) int {
	if cfg.BandWidth <= 0 || len(cfg.StepPercents) == 0 {
		return 0
	}
	if gap <= cfg.Tolerance {
		return 100
	}

	band := (gap - cfg.Tolerance - 1) / cfg.BandWidth
	if band < 0 || band >= len(cfg.StepPercents) {
		return 0
	}
	return cfg.StepPercents[band]
}

func planSettlement(req RewardRequest, cfg GradeScaleConfig) (RewardSettlement, int, error) {
	if err := validateRewardRequest(req, cfg.MaxMembers); err != nil {
		return RewardSettlement{}, 0, err
	}

	onlineMembers := make([]MemberGrade, 0, len(req.Members))
	gradeSum := 0
	for _, member := range req.Members {
		if !member.Online {
			continue
		}
		onlineMembers = append(onlineMembers, member)
		gradeSum += member.Grade
	}

	if len(onlineMembers) == 0 {
		return RewardSettlement{}, 0, ErrNoOnlineMembers
	}

	sort.Slice(onlineMembers, func(left, right int) bool {
		return onlineMembers[left].Seat < onlineMembers[right].Seat
	})

	teamGrade := gradeSum / len(onlineMembers)
	teamPercent := percentForGradeGap(cfg, req.SourceGrade-teamGrade)

	payouts := make([]Payout, 0, len(onlineMembers))
	floorPayouts := 0
	totalExp := 0

	for _, member := range onlineMembers {
		memberGap := req.SourceGrade - member.Grade
		if memberGap < 0 {
			memberGap = 0
		}
		memberPercent := percentForGradeGap(cfg, memberGap)

		afterTeamScale := scaleExperience(req.BaseExp, teamPercent)
		scaledExp := scaleExperience(afterTeamScale, memberPercent)

		usesFloor := teamPercent == 0 || memberPercent == 0 || scaledExp < cfg.FloorExp
		exp := scaledExp
		if usesFloor {
			exp = cfg.FloorExp
			floorPayouts++
		}

		payouts = append(payouts, Payout{
			Seat:          member.Seat,
			Grade:         member.Grade,
			TeamPercent:   teamPercent,
			MemberPercent: memberPercent,
			Exp:           exp,
		})
		totalExp += exp
	}

	settlement := RewardSettlement{
		RewardID:     req.RewardID,
		SourceGrade:  req.SourceGrade,
		TeamGrade:    teamGrade,
		TeamPercent:  teamPercent,
		TotalExp:     totalExp,
		Payouts:      payouts,
		FloorPayouts: floorPayouts,
	}
	return settlement, floorPayouts, nil
}

// scaleExperience applies one integer percentage and truncates the result.
// The decomposition keeps intermediate products safe for non-negative values
// and percentages in the configured 1..100 range.
func scaleExperience(exp, percent int) int {
	if percent <= 0 {
		return 0
	}
	if percent >= 100 {
		return exp
	}
	quotient := exp / 100
	remainder := exp % 100
	return quotient*percent + (remainder*percent)/100
}

func decodeSnapshot(data []byte) (snapshotFile, error) {
	var snapshot snapshotFile
	if len(data) == 0 {
		return snapshot, ErrBadSnapshot
	}
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return snapshot, ErrBadSnapshot
	}
	if snapshot.Format != snapshotFormat || snapshot.Version != snapshotVersion {
		return snapshot, ErrBadSnapshot
	}
	if !validGradeConfig(snapshot.Config) {
		return snapshot, ErrBadSnapshot
	}
	if len(snapshot.Order) != len(snapshot.Settlements) {
		return snapshot, ErrBadSnapshot
	}

	seenIDs := make(map[string]struct{}, len(snapshot.Order))
	totalPayouts := 0
	totalFloorPayouts := 0
	for index, rewardID := range snapshot.Order {
		if rewardID == "" {
			return snapshot, ErrBadSnapshot
		}
		if _, exists := seenIDs[rewardID]; exists {
			return snapshot, ErrBadSnapshot
		}
		seenIDs[rewardID] = struct{}{}

		settlement := snapshot.Settlements[index]
		if settlement.RewardID != rewardID || settlement.SourceGrade < 0 {
			return snapshot, ErrBadSnapshot
		}
		if len(settlement.Payouts) == 0 {
			return snapshot, ErrBadSnapshot
		}
		if settlement.FloorPayouts < 0 || settlement.FloorPayouts > len(settlement.Payouts) {
			return snapshot, ErrBadSnapshot
		}

		seatSeen := make(map[int]struct{}, len(settlement.Payouts))
		settlementExp := 0
		for payoutIndex, payout := range settlement.Payouts {
			if payout.Seat <= 0 || payout.Grade < 0 || payout.Exp < 0 {
				return snapshot, ErrBadSnapshot
			}
			if payout.TeamPercent < 0 || payout.TeamPercent > 100 || payout.MemberPercent < 0 || payout.MemberPercent > 100 {
				return snapshot, ErrBadSnapshot
			}
			if _, exists := seatSeen[payout.Seat]; exists {
				return snapshot, ErrBadSnapshot
			}
			seatSeen[payout.Seat] = struct{}{}
			if payoutIndex > 0 && payout.Seat < settlement.Payouts[payoutIndex-1].Seat {
				return snapshot, ErrBadSnapshot
			}
			settlementExp += payout.Exp
		}
		if settlement.TotalExp != settlementExp {
			return snapshot, ErrBadSnapshot
		}

		totalPayouts += len(settlement.Payouts)
		totalFloorPayouts += settlement.FloorPayouts
	}

	if snapshot.Stats.Settled != len(snapshot.Order) ||
		snapshot.Stats.Payouts != totalPayouts ||
		snapshot.Stats.FloorPayouts != totalFloorPayouts ||
		snapshot.Stats.Rejected < 0 {
		return snapshot, ErrBadSnapshot
	}
	return snapshot, nil
}

func cloneGradeConfig(cfg GradeScaleConfig) GradeScaleConfig {
	cfg.StepPercents = cloneInts(cfg.StepPercents)
	return cfg
}

func cloneInts(values []int) []int {
	return append(make([]int, 0, len(values)), values...)
}

func cloneStrings(values []string) []string {
	return append(make([]string, 0, len(values)), values...)
}

func cloneSettlement(settlement RewardSettlement) RewardSettlement {
	settlement.Payouts = append(make([]Payout, 0, len(settlement.Payouts)), settlement.Payouts...)
	return settlement
}
