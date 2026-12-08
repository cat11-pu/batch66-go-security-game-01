package task

import (
	"encoding/json"
	"errors"
	"sort"
	"sync"
)

// Errors reported while setting the receive window and while checking
// selective acknowledgement blocks.
var (
	ErrInvalidConfig    = errors.New("invalid sack config")
	ErrNoWindow         = errors.New("receive window not set")
	ErrInvalidWindow    = errors.New("invalid receive window")
	ErrInvalidBlock     = errors.New("invalid sack block")
	ErrBlockOutOfWindow = errors.New("sack block outside receive window")
	ErrOverlap          = errors.New("sack blocks overlap")
	ErrBlockBudget      = errors.New("sack block budget exceeded")
	ErrCoverBudget      = errors.New("sack covered budget exceeded")
	ErrBadSnapshot      = errors.New("malformed sack snapshot")
)

// SackConfig carries the block and covered byte budgets.
type SackConfig struct {
	MaxBlocks  int
	MaxCovered uint64
}

// SackBlock is one selective acknowledgement range. Left is inclusive and
// Right is exclusive.
type SackBlock struct {
	Left  uint64
	Right uint64
}

// SackTable is the accepted block table.
type SackTable struct {
	WindowLeft  uint64
	WindowRight uint64
	Blocks      []SackBlock
	Covered     uint64
	DSACK       int
	Revision    int
}

// SackVerdict is the outcome of one table check or acceptance.
type SackVerdict struct {
	Accepted bool
	Blocks   []SackBlock
	Covered  uint64
	DSACK    int
	Revision int
}

// SackStats reports accepted, rejected and current table counters.
type SackStats struct {
	Accepted int
	Rejected int
	Blocks   int
	Covered  uint64
}

// SackBlockBudget owns the receive window and the accepted block table.
type SackBlockBudget struct {
	cfg SackConfig
	mu  sync.Mutex

	windowSet   bool
	windowLeft  uint64
	windowRight uint64

	table    SackTable
	accepted int
	rejected int
}

// NewSackBlockBudget builds an empty checker with the given budgets.
func NewSackBlockBudget(cfg SackConfig) *SackBlockBudget {
	return &SackBlockBudget{cfg: cfg}
}

// Config returns the budgets the checker was built with.
func (s *SackBlockBudget) Config() SackConfig {
	return s.cfg
}

// SetWindow replaces the receive window and clears the accepted table.
func (s *SackBlockBudget) SetWindow(left, right uint64) error {
	if left >= right {
		return ErrInvalidWindow
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.windowSet = true
	s.windowLeft = left
	s.windowRight = right
	s.table = SackTable{}
	return nil
}

// Window returns the receive window when one has been set.
func (s *SackBlockBudget) Window() (uint64, uint64, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.windowLeft, s.windowRight, s.windowSet
}

// normalizeBlocks sorts blocks by left edge, drops exact duplicates and
// merges adjacent ranges. Overlapping blocks reject the whole table.
func normalizeBlocks(blocks []SackBlock) ([]SackBlock, int, error) {
	if len(blocks) == 0 {
		return nil, 0, nil
	}
	sorted := make([]SackBlock, len(blocks))
	copy(sorted, blocks)
	sort.Slice(sorted, func(i, j int) bool {
		if sorted[i].Left != sorted[j].Left {
			return sorted[i].Left < sorted[j].Left
		}
		return sorted[i].Right < sorted[j].Right
	})
	merged := make([]SackBlock, 0, len(sorted))
	dsack := 0
	for _, b := range sorted {
		if b.Left >= b.Right {
			return nil, 0, ErrInvalidBlock
		}
		if len(merged) == 0 {
			merged = append(merged, b)
			continue
		}
		last := &merged[len(merged)-1]
		switch {
		case b.Left == last.Left && b.Right == last.Right:
			dsack++
		case b.Left < last.Right:
			return nil, 0, ErrOverlap
		case b.Left == last.Right:
			last.Right = b.Right
		default:
			merged = append(merged, b)
		}
	}
	return merged, dsack, nil
}

// Normalize sorts blocks and merges adjacent ranges.
func (s *SackBlockBudget) Normalize(blocks []SackBlock) ([]SackBlock, error) {
	merged, _, err := normalizeBlocks(blocks)
	if err != nil {
		return nil, err
	}
	return merged, nil
}

// parseLocked validates blocks against the locked window and budgets and
// returns the ordered unique table with its duplicate count.
func (s *SackBlockBudget) parseLocked(blocks []SackBlock) ([]SackBlock, uint64, int, error) {
	if !s.windowSet {
		return nil, 0, 0, ErrNoWindow
	}
	for _, b := range blocks {
		if b.Left >= b.Right {
			return nil, 0, 0, ErrInvalidBlock
		}
		if b.Left < s.windowLeft || b.Right > s.windowRight {
			return nil, 0, 0, ErrBlockOutOfWindow
		}
	}
	merged, dsack, err := normalizeBlocks(blocks)
	if err != nil {
		return nil, 0, 0, err
	}
	if len(merged) > s.cfg.MaxBlocks {
		return nil, 0, 0, ErrBlockBudget
	}
	var covered uint64
	for _, b := range merged {
		covered += b.Right - b.Left
	}
	if covered > s.cfg.MaxCovered {
		return nil, 0, 0, ErrCoverBudget
	}
	return merged, covered, dsack, nil
}

// Parse checks blocks against the window and the budgets and returns the
// ordered unique table.
func (s *SackBlockBudget) Parse(blocks []SackBlock) ([]SackBlock, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	merged, _, _, err := s.parseLocked(blocks)
	if err != nil {
		return nil, err
	}
	return merged, nil
}

// Validate reports whether a block table would be accepted.
func (s *SackBlockBudget) Validate(blocks []SackBlock) (SackVerdict, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	merged, covered, dsack, err := s.parseLocked(blocks)
	if err != nil {
		return SackVerdict{}, err
	}
	return SackVerdict{
		Accepted: true,
		Blocks:   merged,
		Covered:  covered,
		DSACK:    dsack,
		Revision: s.table.Revision + 1,
	}, nil
}

// Accept checks a block table and publishes it when it is valid.
func (s *SackBlockBudget) Accept(blocks []SackBlock) (SackVerdict, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	merged, covered, dsack, err := s.parseLocked(blocks)
	if err != nil {
		if !errors.Is(err, ErrNoWindow) {
			s.rejected++
		}
		return SackVerdict{}, err
	}
	s.table = SackTable{
		WindowLeft:  s.windowLeft,
		WindowRight: s.windowRight,
		Blocks:      merged,
		Covered:     covered,
		DSACK:       dsack,
		Revision:    s.table.Revision + 1,
	}
	s.accepted++
	return SackVerdict{
		Accepted: true,
		Blocks:   merged,
		Covered:  covered,
		DSACK:    dsack,
		Revision: s.table.Revision,
	}, nil
}

// Table returns the accepted block table.
func (s *SackBlockBudget) Table() SackTable {
	s.mu.Lock()
	defer s.mu.Unlock()
	table := s.table
	if table.Blocks != nil {
		table.Blocks = append([]SackBlock(nil), table.Blocks...)
	}
	return table
}

// RetransmitRanges returns the window ranges not covered by the accepted table.
func (s *SackBlockBudget) RetransmitRanges() []SackBlock {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.windowSet {
		return nil
	}
	if s.table.Revision == 0 {
		return []SackBlock{{Left: s.windowLeft, Right: s.windowRight}}
	}
	if len(s.table.Blocks) == 0 {
		return nil
	}
	var gaps []SackBlock
	cursor := s.windowLeft
	for _, b := range s.table.Blocks {
		if b.Left > cursor {
			gaps = append(gaps, SackBlock{Left: cursor, Right: b.Left})
		}
		if b.Right > cursor {
			cursor = b.Right
		}
	}
	if cursor < s.windowRight {
		gaps = append(gaps, SackBlock{Left: cursor, Right: s.windowRight})
	}
	return gaps
}

// Stats reports accepted, rejected and current table counters.
func (s *SackBlockBudget) Stats() SackStats {
	s.mu.Lock()
	defer s.mu.Unlock()
	return SackStats{
		Accepted: s.accepted,
		Rejected: s.rejected,
		Blocks:   len(s.table.Blocks),
		Covered:  s.table.Covered,
	}
}

// sackSnapshot is the serialized form of the whole checker state.
type sackSnapshot struct {
	WindowSet   bool        `json:"window_set"`
	WindowLeft  uint64      `json:"window_left"`
	WindowRight uint64      `json:"window_right"`
	Blocks      []SackBlock `json:"blocks"`
	Covered     uint64      `json:"covered"`
	DSACK       int         `json:"dsack"`
	Revision    int         `json:"revision"`
	Accepted    int         `json:"accepted"`
	Rejected    int         `json:"rejected"`
}

// Snapshot exports the window, the accepted table and counters.
func (s *SackBlockBudget) Snapshot() ([]byte, error) {
	s.mu.Lock()
	snap := sackSnapshot{
		WindowSet:   s.windowSet,
		WindowLeft:  s.windowLeft,
		WindowRight: s.windowRight,
		Covered:     s.table.Covered,
		DSACK:       s.table.DSACK,
		Revision:    s.table.Revision,
		Accepted:    s.accepted,
		Rejected:    s.rejected,
	}
	if s.table.Blocks != nil {
		snap.Blocks = append([]SackBlock(nil), s.table.Blocks...)
	}
	s.mu.Unlock()
	return json.Marshal(snap)
}

// Restore replaces the whole checker state from a snapshot.
func (s *SackBlockBudget) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}
	var snap sackSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if snap.WindowSet && snap.WindowLeft >= snap.WindowRight {
		return ErrBadSnapshot
	}
	if snap.Revision < 0 || snap.DSACK < 0 || snap.Accepted < 0 || snap.Rejected < 0 {
		return ErrBadSnapshot
	}
	var covered uint64
	for i, b := range snap.Blocks {
		if b.Left >= b.Right {
			return ErrBadSnapshot
		}
		if snap.WindowSet && (b.Left < snap.WindowLeft || b.Right > snap.WindowRight) {
			return ErrBadSnapshot
		}
		if i > 0 && b.Left < snap.Blocks[i-1].Right {
			return ErrBadSnapshot
		}
		covered += b.Right - b.Left
	}
	if covered != snap.Covered {
		return ErrBadSnapshot
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.windowSet = snap.WindowSet
	s.windowLeft = snap.WindowLeft
	s.windowRight = snap.WindowRight
	s.table = SackTable{
		WindowLeft:  snap.WindowLeft,
		WindowRight: snap.WindowRight,
		Covered:     snap.Covered,
		DSACK:       snap.DSACK,
		Revision:    snap.Revision,
	}
	if snap.Blocks != nil {
		s.table.Blocks = append([]SackBlock(nil), snap.Blocks...)
	}
	s.accepted = snap.Accepted
	s.rejected = snap.Rejected
	return nil
}
