package task

import (
	"encoding/json"
	"errors"
	"math"
	"sort"
	"sync"
)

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

const (
	snapshotMagic   = "gsb/batch66-go-game-render-10:weighted-blend-oit-snapshot"
	snapshotVersion = 1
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

// snapshotEnvelope is the versioned, self-describing payload persisted by
// Snapshot and validated by Restore.
type snapshotEnvelope struct {
	Magic          string      `json:"magic"`
	Version        int         `json:"version"`
	Config         BlendConfig `json:"config"`
	Begun          bool        `json:"begun"`
	FrameID        int         `json:"frame_id"`
	Width          int         `json:"width"`
	Height         int         `json:"height"`
	Background     []Color     `json:"background"`
	ColorBuffer    []Color     `json:"color_buffer"`
	Coverage       []float64   `json:"coverage"`
	PixelCount     []int       `json:"pixel_count"`
	WorkingTouched int         `json:"working_touched"`
	Pending        []Fragment  `json:"pending"`
	HaveCommitted  bool        `json:"have_committed"`
	Committed      BlendFrame  `json:"committed"`
	FrameAccepted  int         `json:"frame_accepted"`
	FrameDropped   int         `json:"frame_dropped"`
	Stats          BlendStats  `json:"stats"`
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

func finiteFloat(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0)
}

func validConfig(cfg BlendConfig) bool {
	return cfg.MaxFragments > 0 &&
		cfg.MaxFragmentsPerPixel > 0 &&
		finiteFloat(cfg.DepthFloor) && cfg.DepthFloor >= 0 && cfg.DepthFloor <= 1 &&
		finiteFloat(cfg.DepthScale) && cfg.DepthScale >= 0
}

func validColor(color Color) bool {
	return finiteFloat(color.R) && color.R >= 0 && color.R <= 1 &&
		finiteFloat(color.G) && color.G >= 0 && color.G <= 1 &&
		finiteFloat(color.B) && color.B >= 0 && color.B <= 1
}

func validFragment(fragment Fragment, width, height int) bool {
	if fragment.X < 0 || fragment.X >= width || fragment.Y < 0 || fragment.Y >= height {
		return false
	}
	if !finiteFloat(fragment.Depth) || fragment.Depth < 0 {
		return false
	}
	if !finiteFloat(fragment.Alpha) || fragment.Alpha < 0 || fragment.Alpha > 1 {
		return false
	}
	return validColor(fragment.Color)
}

func framePixelCount(width, height int) (int, bool) {
	if width <= 0 || height <= 0 {
		return 0, false
	}
	if width > math.MaxInt/height {
		return 0, false
	}
	return width * height, true
}

// depthTerm is the depth-dependent factor of a fragment weight. It equals one
// at depth zero, decreases as depth grows and is bounded below by floor, so
// distant fragments keep a non-zero contribution.
func depthTerm(depth, floor, scale float64) float64 {
	term := 1 / (1 + scale*depth)
	if term < floor {
		return floor
	}
	return term
}

// fragmentLess defines the canonical accumulation order: depth ascending,
// then pixel coordinates, then color channels, with alpha as a total tie
// breaker so equal-keyed fragments still have a value-determined order.
func fragmentLess(left, right Fragment) bool {
	if left.Depth != right.Depth {
		return left.Depth < right.Depth
	}
	if left.X != right.X {
		return left.X < right.X
	}
	if left.Y != right.Y {
		return left.Y < right.Y
	}
	if left.Color.R != right.Color.R {
		return left.Color.R < right.Color.R
	}
	if left.Color.G != right.Color.G {
		return left.Color.G < right.Color.G
	}
	if left.Color.B != right.Color.B {
		return left.Color.B < right.Color.B
	}
	return left.Alpha < right.Alpha
}

func cloneFrame(frame BlendFrame) BlendFrame {
	cloned := frame
	if frame.Pixels != nil {
		cloned.Pixels = append(make([]Color, 0, len(frame.Pixels)), frame.Pixels...)
	}
	return cloned
}

// NewWeightedBlendOitAccumulator builds an empty accumulator with the given
// limits.
func NewWeightedBlendOitAccumulator(cfg BlendConfig) *WeightedBlendOitAccumulator {
	return &WeightedBlendOitAccumulator{cfg: cfg}
}

// Config returns the limits the accumulator was built with.
func (a *WeightedBlendOitAccumulator) Config() BlendConfig {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cfg
}

// BeginFrame opens one frame with its background color and clears the working
// buffers and pending fragments. The previously committed frame stays
// readable through Current and Pixel until Resolve commits the new frame.
func (a *WeightedBlendOitAccumulator) BeginFrame(frameID, width, height int, background []Color) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if !validConfig(a.cfg) {
		return ErrInvalidConfig
	}
	if frameID < 0 || width <= 0 || height <= 0 {
		return ErrInvalidFrame
	}
	pixelCount, ok := framePixelCount(width, height)
	if !ok || len(background) != pixelCount {
		return ErrInvalidBackground
	}
	for i := range background {
		if !validColor(background[i]) {
			return ErrInvalidBackground
		}
	}

	a.begun = true
	a.frameID = frameID
	a.width = width
	a.height = height
	a.background = append(make([]Color, 0, len(background)), background...)
	a.colorBuffer = make([]Color, pixelCount)
	a.coverage = make([]float64, pixelCount)
	a.pixelCount = make([]int, pixelCount)
	a.workingTouched = 0
	a.pending = nil
	a.accepted = 0
	a.dropped = 0
	a.stats.Frames++
	return nil
}

// Submit registers validated fragments for the current frame. Every fragment
// is checked before anything is registered, so an invalid batch is rejected
// atomically and leaves pending and statistics untouched.
func (a *WeightedBlendOitAccumulator) Submit(fragments []Fragment) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if !a.begun {
		return ErrNoFrame
	}
	for i := range fragments {
		if !validFragment(fragments[i], a.width, a.height) {
			return ErrInvalidFragment
		}
	}
	a.pending = append(a.pending, fragments...)
	a.stats.Submitted += len(fragments)
	return nil
}

// Accumulate folds all pending fragments into the working buffers in the
// canonical sorted order, enforcing the per-frame and per-pixel budgets. It
// returns the number of fragments accepted into the buffers; budget-rejected
// fragments are drained from pending and counted as dropped.
func (a *WeightedBlendOitAccumulator) Accumulate() (int, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if !a.begun {
		return 0, ErrNoFrame
	}
	if len(a.pending) == 0 {
		return 0, nil
	}

	ordered := append(make([]Fragment, 0, len(a.pending)), a.pending...)
	sort.Slice(ordered, func(i, j int) bool {
		return fragmentLess(ordered[i], ordered[j])
	})

	accepted := 0
	for _, fragment := range ordered {
		index := fragment.Y*a.width + fragment.X
		if a.accepted >= a.cfg.MaxFragments {
			a.dropped++
			a.stats.Dropped++
			continue
		}
		if a.pixelCount[index] >= a.cfg.MaxFragmentsPerPixel {
			a.dropped++
			a.stats.Dropped++
			continue
		}

		weight := fragment.Alpha * depthTerm(fragment.Depth, a.cfg.DepthFloor, a.cfg.DepthScale)
		a.colorBuffer[index].R += fragment.Color.R * weight
		a.colorBuffer[index].G += fragment.Color.G * weight
		a.colorBuffer[index].B += fragment.Color.B * weight
		a.coverage[index] += weight
		if a.pixelCount[index] == 0 {
			a.workingTouched++
			a.stats.PixelsTouched++
		}
		a.pixelCount[index]++
		a.accepted++
		a.stats.Accepted++
		accepted++
	}

	a.pending = nil
	return accepted, nil
}

// Resolve normalizes the coverage buffers, composites with the background and
// commits the complete frame in one replacement. The working buffers are fully
// resolved into a fresh frame before the committed frame is swapped, so a
// reader can never observe a half-resolved frame.
func (a *WeightedBlendOitAccumulator) Resolve() (BlendFrame, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if !a.begun {
		return BlendFrame{}, ErrNoFrame
	}

	pixelCount := a.width * a.height
	pixels := make([]Color, pixelCount)
	for i := 0; i < pixelCount; i++ {
		background := a.background[i]
		coverageSum := a.coverage[i]
		if coverageSum <= 0 {
			pixels[i] = background
			continue
		}

		normalized := Color{
			R: a.colorBuffer[i].R / coverageSum,
			G: a.colorBuffer[i].G / coverageSum,
			B: a.colorBuffer[i].B / coverageSum,
		}

		opacity := coverageSum
		if opacity > 1 {
			opacity = 1
		}
		backgroundWeight := 1 - opacity
		pixels[i] = Color{
			R: normalized.R*opacity + background.R*backgroundWeight,
			G: normalized.G*opacity + background.G*backgroundWeight,
			B: normalized.B*opacity + background.B*backgroundWeight,
		}
	}

	frame := BlendFrame{
		FrameID: a.frameID,
		Width:   a.width,
		Height:  a.height,
		Pixels:  pixels,
	}
	a.committed = cloneFrame(frame)
	a.haveCommitted = true
	return frame, nil
}

// Pixel returns one pixel of the most recently committed frame.
func (a *WeightedBlendOitAccumulator) Pixel(x, y int) (Color, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if !a.haveCommitted {
		return Color{}, false
	}
	frame := a.committed
	if x < 0 || y < 0 || x >= frame.Width || y >= frame.Height {
		return Color{}, false
	}
	return frame.Pixels[y*frame.Width+x], true
}

// Current returns the most recently committed frame.
func (a *WeightedBlendOitAccumulator) Current() (BlendFrame, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if !a.haveCommitted {
		return BlendFrame{}, false
	}
	return cloneFrame(a.committed), true
}

// Pending returns how many submitted fragments are not accumulated yet.
func (a *WeightedBlendOitAccumulator) Pending() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.pending)
}

// Stats reports frames, submitted, accepted, dropped fragments and touched
// pixels.
func (a *WeightedBlendOitAccumulator) Stats() BlendStats {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.stats
}

// Snapshot exports config, frame metadata, background, working buffers, pixel
// counts, pending fragments, committed frame and statistics as one versioned
// payload.
func (a *WeightedBlendOitAccumulator) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	snapshot := snapshotEnvelope{
		Magic:          snapshotMagic,
		Version:        snapshotVersion,
		Config:         a.cfg,
		Begun:          a.begun,
		FrameID:        a.frameID,
		Width:          a.width,
		Height:         a.height,
		Background:     a.background,
		ColorBuffer:    a.colorBuffer,
		Coverage:       a.coverage,
		PixelCount:     a.pixelCount,
		WorkingTouched: a.workingTouched,
		Pending:        a.pending,
		HaveCommitted:  a.haveCommitted,
		Committed:      a.committed,
		FrameAccepted:  a.accepted,
		FrameDropped:   a.dropped,
		Stats:          a.stats,
	}
	return json.Marshal(&snapshot)
}

// validate checks that a decoded snapshot is recognizable and internally
// consistent before the live accumulator is touched.
func (s *snapshotEnvelope) validate() error {
	if s.Magic != snapshotMagic || s.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	if !validConfig(s.Config) {
		return ErrBadSnapshot
	}
	if s.Stats.Frames < 0 || s.Stats.Submitted < 0 || s.Stats.Accepted < 0 ||
		s.Stats.Dropped < 0 || s.Stats.PixelsTouched < 0 {
		return ErrBadSnapshot
	}
	if s.Begun {
		if s.FrameID < 0 || s.Width <= 0 || s.Height <= 0 {
			return ErrBadSnapshot
		}
		pixelCount, ok := framePixelCount(s.Width, s.Height)
		if !ok || len(s.Background) != pixelCount || len(s.ColorBuffer) != pixelCount ||
			len(s.Coverage) != pixelCount || len(s.PixelCount) != pixelCount {
			return ErrBadSnapshot
		}
		for i := range s.Background {
			if !validColor(s.Background[i]) {
				return ErrBadSnapshot
			}
		}
		for i := range s.PixelCount {
			if s.PixelCount[i] < 0 {
				return ErrBadSnapshot
			}
		}
		for i := range s.Pending {
			if !validFragment(s.Pending[i], s.Width, s.Height) {
				return ErrBadSnapshot
			}
		}
		if s.WorkingTouched < 0 || s.FrameAccepted < 0 || s.FrameDropped < 0 {
			return ErrBadSnapshot
		}
	}
	if s.HaveCommitted {
		committed := s.Committed
		if committed.FrameID < 0 || committed.Width <= 0 || committed.Height <= 0 {
			return ErrBadSnapshot
		}
		pixelCount, ok := framePixelCount(committed.Width, committed.Height)
		if !ok || len(committed.Pixels) != pixelCount {
			return ErrBadSnapshot
		}
	}
	return nil
}

// Restore replaces the whole accumulator state from a snapshot. A nil/empty or
// unrecognizable/inconsistent payload returns ErrBadSnapshot and leaves the
// current state untouched.
func (a *WeightedBlendOitAccumulator) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var snapshot snapshotEnvelope
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if err := snapshot.validate(); err != nil {
		return err
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	a.cfg = snapshot.Config
	a.begun = snapshot.Begun
	a.frameID = snapshot.FrameID
	a.width = snapshot.Width
	a.height = snapshot.Height
	a.background = snapshot.Background
	a.colorBuffer = snapshot.ColorBuffer
	a.coverage = snapshot.Coverage
	a.pixelCount = snapshot.PixelCount
	a.workingTouched = snapshot.WorkingTouched
	a.pending = snapshot.Pending
	a.committed = snapshot.Committed
	a.haveCommitted = snapshot.HaveCommitted
	a.accepted = snapshot.FrameAccepted
	a.dropped = snapshot.FrameDropped
	a.stats = snapshot.Stats
	return nil
}

// Reset drops the frame, buffers, pending fragments and committed frame but
// keeps the config.
func (a *WeightedBlendOitAccumulator) Reset() {
	a.mu.Lock()
	defer a.mu.Unlock()

	a.begun = false
	a.frameID = 0
	a.width = 0
	a.height = 0
	a.background = nil
	a.colorBuffer = nil
	a.coverage = nil
	a.pixelCount = nil
	a.workingTouched = 0
	a.pending = nil
	a.committed = BlendFrame{}
	a.haveCommitted = false
	a.accepted = 0
	a.dropped = 0
	a.stats = BlendStats{}
}
