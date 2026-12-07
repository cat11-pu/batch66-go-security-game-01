package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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
	return errNotImplemented
}

// Window returns the receive window when one has been set.
func (s *SackBlockBudget) Window() (uint64, uint64, bool) {
	return 0, 0, false
}

// Normalize sorts blocks and merges adjacent ranges.
func (s *SackBlockBudget) Normalize(blocks []SackBlock) ([]SackBlock, error) {
	return nil, errNotImplemented
}

// Parse checks blocks against the window and the budgets and returns the
// ordered unique table.
func (s *SackBlockBudget) Parse(blocks []SackBlock) ([]SackBlock, error) {
	return nil, errNotImplemented
}

// Validate reports whether a block table would be accepted.
func (s *SackBlockBudget) Validate(blocks []SackBlock) (SackVerdict, error) {
	return SackVerdict{}, errNotImplemented
}

// Accept checks a block table and publishes it when it is valid.
func (s *SackBlockBudget) Accept(blocks []SackBlock) (SackVerdict, error) {
	return SackVerdict{}, errNotImplemented
}

// Table returns the accepted block table.
func (s *SackBlockBudget) Table() SackTable {
	return SackTable{}
}

// RetransmitRanges returns the window ranges not covered by the accepted table.
func (s *SackBlockBudget) RetransmitRanges() []SackBlock {
	return nil
}

// Stats reports accepted, rejected and current table counters.
func (s *SackBlockBudget) Stats() SackStats {
	return SackStats{}
}

// Snapshot exports the window, the accepted table and counters.
func (s *SackBlockBudget) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole checker state from a snapshot.
func (s *SackBlockBudget) Restore(data []byte) error {
	return errNotImplemented
}
