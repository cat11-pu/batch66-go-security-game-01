package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while beginning frames, submitting fragments, accumulating
// coverage and exchanging snapshots.
var (
	ErrInvalidFrame      = errors.New("invalid blend frame")
	ErrInvalidConfig     = errors.New("invalid blend config")
	ErrNoFrame           = errors.New("blend frame not begun")
	ErrInvalidBackground = errors.New("invalid blend background")
	ErrInvalidFragment   = errors.New("invalid blend fragment")
	ErrBadSnapshot       = errors.New("malformed blend snapshot")
)

// BlendConfig carries the per-frame and per-pixel fragment budgets plus the
// depth weight floor and scale.
type BlendConfig struct {
	MaxFragments         int
	MaxFragmentsPerPixel int
	DepthFloor           float64
	DepthScale           float64
}

// Color is one linear color sample.
type Color struct {
	R float64
	G float64
	B float64
}

// Fragment is one transparent fragment submitted for weighted accumulation.
type Fragment struct {
	X     int
	Y     int
	Depth float64
	Alpha float64
	Color Color
}

// BlendFrame is one resolved frame.
type BlendFrame struct {
	FrameID int
	Width   int
	Height  int
	Pixels  []Color
}

// BlendStats reports frames, submitted fragments, accepted fragments, dropped
// fragments and touched pixels.
type BlendStats struct {
	Frames        int
	Submitted     int
	Accepted      int
	Dropped       int
	PixelsTouched int
}

// WeightedBlendOitAccumulator owns the working color and coverage buffers, the
// pending fragments and the committed frame.
type WeightedBlendOitAccumulator struct {
	cfg BlendConfig
	mu  sync.Mutex

	begun   bool
	frameID int
	width   int
	height  int

	background []Color

	colorBuffer    []Color
	coverage       []float64
	pixelCount     []int
	workingTouched int

	pending []Fragment

	committed     BlendFrame
	haveCommitted bool

	accepted int
	dropped  int
	stats    BlendStats
}

// NewWeightedBlendOitAccumulator builds an empty accumulator with the given
// limits.
func NewWeightedBlendOitAccumulator(cfg BlendConfig) *WeightedBlendOitAccumulator {
	return &WeightedBlendOitAccumulator{cfg: cfg}
}

// Config returns the limits the accumulator was built with.
func (a *WeightedBlendOitAccumulator) Config() BlendConfig {
	return a.cfg
}

// BeginFrame opens one frame with its background color and clears the working
// buffers.
func (a *WeightedBlendOitAccumulator) BeginFrame(frameID, width, height int, background []Color) error {
	return errNotImplemented
}

// Submit registers transparent fragments for the current frame.
func (a *WeightedBlendOitAccumulator) Submit(fragments []Fragment) error {
	return errNotImplemented
}

// Accumulate folds all pending fragments into the working buffers and returns
// how many were accepted.
func (a *WeightedBlendOitAccumulator) Accumulate() (int, error) {
	return 0, errNotImplemented
}

// Resolve normalizes the coverage buffers, composites with the background and
// commits the frame atomically.
func (a *WeightedBlendOitAccumulator) Resolve() (BlendFrame, error) {
	return BlendFrame{}, errNotImplemented
}

// Pixel returns one pixel of the committed frame.
func (a *WeightedBlendOitAccumulator) Pixel(x, y int) (Color, bool) {
	return Color{}, false
}

// Current returns the most recently committed frame.
func (a *WeightedBlendOitAccumulator) Current() (BlendFrame, bool) {
	return BlendFrame{}, false
}

// Pending returns how many submitted fragments are not accumulated yet.
func (a *WeightedBlendOitAccumulator) Pending() int {
	return 0
}

// Stats reports frames, submitted, accepted, dropped fragments and touched
// pixels.
func (a *WeightedBlendOitAccumulator) Stats() BlendStats {
	return BlendStats{}
}

// Snapshot exports config, frame, background, working buffers, pending
// fragments, committed frame and stats.
func (a *WeightedBlendOitAccumulator) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole accumulator state from a snapshot.
func (a *WeightedBlendOitAccumulator) Restore(data []byte) error {
	return errNotImplemented
}

// Reset drops the frame, buffers, pending fragments and committed frame but
// keeps the config.
func (a *WeightedBlendOitAccumulator) Reset() {}
