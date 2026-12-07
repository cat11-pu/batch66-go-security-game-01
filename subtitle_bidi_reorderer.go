package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while loading lines, stepping characters and moving state
// through snapshots.
var (
	ErrInvalidRequest = errors.New("invalid request")
	ErrNoLine         = errors.New("no line loaded")
	ErrLineIncomplete = errors.New("line not fully stepped")
	ErrLineTooLong    = errors.New("line exceeds the rune bound")
	ErrBadSnapshot    = errors.New("malformed bidi snapshot")
)

// Direction is the resolved base or run direction.
type Direction int

// Directions used for the base direction and resolved runs.
const (
	DirLTR Direction = iota
	DirRTL
)

// CharClass is the bidi class of one rune.
type CharClass int

// Character classes produced by ClassifyRune.
const (
	ClassLTR CharClass = iota
	ClassRTL
	ClassNeutral
	ClassDigit
	ClassControl
)

// DirectionRun is one resolved run in visual order.
type DirectionRun struct {
	Start     int
	End       int
	Direction Direction
	Depth     int
}

// StepReport describes the character consumed by one Step call.
type StepReport struct {
	Index  int
	Class  CharClass
	Depth  int
	Pushed bool
	Popped bool
	Done   bool
}

// ReorderResult is the visual order of one finished line.
type ReorderResult struct {
	Base     Direction
	Visual   string
	Runs     []DirectionRun
	Mirrored int
	MaxDepth int
	Runes    int
}

// BidiConfig carries the nesting and line length bounds.
type BidiConfig struct {
	MaxDepth        int
	MaxRunesPerLine int
}

// BidiStats reports finished lines and reordering work.
type BidiStats struct {
	Lines         int
	Runes         int
	ReorderedRuns int
	Mirrored      int
	Rejected      int
}

// SubtitleBidiReorderer owns the current line, the direction stack and the
// previous line base direction.
type SubtitleBidiReorderer struct {
	cfg BidiConfig
	mu  sync.Mutex
}

// NewSubtitleBidiReorderer builds an empty reorderer with the given limits.
func NewSubtitleBidiReorderer(cfg BidiConfig) *SubtitleBidiReorderer {
	return &SubtitleBidiReorderer{cfg: cfg}
}

// Config returns the limits the reorderer was built with.
func (r *SubtitleBidiReorderer) Config() BidiConfig {
	return r.cfg
}

// ClassifyRune returns the bidi class of one rune.
func (r *SubtitleBidiReorderer) ClassifyRune(ch rune) CharClass {
	return ClassLTR
}

// MirrorRune returns the mirrored form of a paired bracket.
func (r *SubtitleBidiReorderer) MirrorRune(ch rune) (rune, bool) {
	return 0, false
}

// LoadLine starts a new line and resets the character cursor and the stack.
func (r *SubtitleBidiReorderer) LoadLine(line string) error {
	return errNotImplemented
}

// Step consumes the rune at the cursor and advances it.
func (r *SubtitleBidiReorderer) Step() (StepReport, error) {
	return StepReport{}, errNotImplemented
}

// Finish resolves runs, mirrors brackets and returns the visual order.
func (r *SubtitleBidiReorderer) Finish() (ReorderResult, error) {
	return ReorderResult{}, errNotImplemented
}

// ReorderLine loads, steps and finishes one line in a single call.
func (r *SubtitleBidiReorderer) ReorderLine(line string) (ReorderResult, error) {
	return ReorderResult{}, errNotImplemented
}

// Runs returns the runs of the last finished line.
func (r *SubtitleBidiReorderer) Runs() []DirectionRun {
	return nil
}

// Stats reports finished lines, runs and mirrored brackets.
func (r *SubtitleBidiReorderer) Stats() BidiStats {
	return BidiStats{}
}

// Snapshot exports the previous base direction, cursor, stack and stats.
func (r *SubtitleBidiReorderer) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole reorderer state from a snapshot.
func (r *SubtitleBidiReorderer) Restore(data []byte) error {
	return errNotImplemented
}
