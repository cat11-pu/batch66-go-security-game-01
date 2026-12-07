package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while loading frames, walking blocks and moving state
// through snapshots.
var (
	ErrInvalidRequest = errors.New("invalid request")
	ErrNoFrame        = errors.New("no frame loaded")
	ErrFrameComplete  = errors.New("frame complete")
	ErrBadSnapshot    = errors.New("malformed selector snapshot")
)

// IntraMode is one prediction mode of the fixed candidate order.
type IntraMode int

// Candidate modes in the fixed tie-break order.
const (
	ModeDC IntraMode = iota
	ModeHorizontal
	ModeVertical
	ModeDiagonalDownRight
	ModeDiagonalDownLeft
)

// IntraSelectorConfig carries the block size, mode penalty and frame budget.
type IntraSelectorConfig struct {
	BlockSize            int
	ModePenalty          int
	MaxDecisionsPerFrame int
}

// BlockDecision is the chosen prediction mode and its cost for one block.
type BlockDecision struct {
	BlockX        int
	BlockY        int
	Mode          IntraMode
	Cost          int
	Candidates    int
	BudgetSkipped bool
}

// FrameReport summarises one RunFrame call.
type FrameReport struct {
	Blocks        int
	Decided       int
	BudgetSkipped int
	Completed     bool
}

// SelectorStats reports loaded frames and decision work.
type SelectorStats struct {
	Frames        int
	Blocks        int
	Decided       int
	BudgetSkipped int
}

// IntraModeSelector owns one loaded frame, the block cursor and the decided
// modes.
type IntraModeSelector struct {
	cfg IntraSelectorConfig
	mu  sync.Mutex
}

// NewIntraModeSelector builds an empty selector with the given limits.
func NewIntraModeSelector(cfg IntraSelectorConfig) *IntraModeSelector {
	return &IntraModeSelector{cfg: cfg}
}

// Config returns the limits the selector was built with.
func (s *IntraModeSelector) Config() IntraSelectorConfig {
	return s.cfg
}

// LoadFrame loads one luma frame and its coded-block mask.
func (s *IntraModeSelector) LoadFrame(pixels []int, width, height int, coded []bool) error {
	return errNotImplemented
}

// BlockGrid returns the block grid size of the loaded frame.
func (s *IntraModeSelector) BlockGrid() (cols, rows int) {
	return 0, 0
}

// AvailableModes returns the candidate modes of one block in fixed order.
func (s *IntraModeSelector) AvailableModes(blockX, blockY int) []IntraMode {
	return nil
}

// NextBlock decides the block at the cursor and advances the cursor.
func (s *IntraModeSelector) NextBlock() (BlockDecision, error) {
	return BlockDecision{}, errNotImplemented
}

// RunFrame decides every remaining coded block within the frame budget.
func (s *IntraModeSelector) RunFrame() (FrameReport, error) {
	return FrameReport{}, errNotImplemented
}

// Decision returns the stored decision of one block.
func (s *IntraModeSelector) Decision(blockX, blockY int) (BlockDecision, bool) {
	return BlockDecision{}, false
}

// Decisions returns all stored decisions in decision order.
func (s *IntraModeSelector) Decisions() []BlockDecision {
	return nil
}

// Stats reports loaded frames, coded blocks, decided blocks and budget skips.
func (s *IntraModeSelector) Stats() SelectorStats {
	return SelectorStats{}
}

// Snapshot exports the frame, mask, cursor and decided modes.
func (s *IntraModeSelector) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole selector state from a snapshot.
func (s *IntraModeSelector) Restore(data []byte) error {
	return errNotImplemented
}
