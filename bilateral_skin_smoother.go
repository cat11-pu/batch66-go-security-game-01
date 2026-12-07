package task

import (
	"errors"
	"sync"
)

// errNotImplemented marks behaviour that still has to be supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported while accepting frames, driving the filter and restoring
// snapshots.
var (
	ErrInvalidFrame = errors.New("invalid frame")
	ErrKernelRange  = errors.New("kernel parameter out of range")
	ErrNoFrame      = errors.New("no frame submitted")
	ErrFrameBudget  = errors.New("frame pixel budget exhausted")
	ErrBadSnapshot  = errors.New("malformed smoother snapshot")
)

// SmoothConfig carries the filter parameters applied to one frame. Radius is
// the window radius in pixels, MaxPixels is the per-frame pixel budget and
// ColorTable maps a channel difference to a weight. A non-positive MaxPixels
// means the frame is not bounded.
type SmoothConfig struct {
	Radius     int
	MaxPixels  int
	ColorTable [256]float64
}

// PixelFrame is one grayscale frame together with the skin mask. Mask entries
// are 1 for skin pixels and 0 for pixels that must stay untouched.
type PixelFrame struct {
	Width  int
	Height int
	Pixels []byte
	Mask   []byte
}

// SmoothResult is the filtered frame. Updated reports whether a pixel was
// visited by the current frame run.
type SmoothResult struct {
	Width   int
	Height  int
	Pixels  []byte
	Updated []bool
}

// SmoothStats reports the cumulative work of the smoother.
type SmoothStats struct {
	Processed  int
	MaskedOut  int
	Kept       int
	Frames     int
	Generation int
}

// BilateralSkinSmoother applies a separable bilateral filter to the skin
// pixels of grayscale frames. Pixels outside the mask keep their input value,
// and pixels beyond the frame budget keep the result of the previous frame.
type BilateralSkinSmoother struct {
	cfg SmoothConfig
	mu  sync.Mutex
}

// NewBilateralSkinSmoother builds a smoother with the given parameters.
func NewBilateralSkinSmoother(cfg SmoothConfig) *BilateralSkinSmoother {
	return &BilateralSkinSmoother{cfg: cfg}
}

// Config returns the parameters the smoother was built with.
func (s *BilateralSkinSmoother) Config() SmoothConfig {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg
}

// SetKernel replaces the window radius and the color weight table and bumps
// the kernel generation.
func (s *BilateralSkinSmoother) SetKernel(radius int, table [256]float64) error {
	return errNotImplemented
}

// KernelGeneration reports the generation of the active kernel parameters.
func (s *BilateralSkinSmoother) KernelGeneration() int {
	return 0
}

// Submit accepts one frame and its skin mask. Pixels not yet visited keep the
// result of the previous frame with the same geometry.
func (s *BilateralSkinSmoother) Submit(frame PixelFrame) error {
	return errNotImplemented
}

// Process visits up to limit pixels of the submitted frame and reports how
// many pixels were visited. A non-positive limit uses the remaining budget.
func (s *BilateralSkinSmoother) Process(limit int) (int, error) {
	return 0, errNotImplemented
}

// Done reports whether the current frame run has finished.
func (s *BilateralSkinSmoother) Done() bool {
	return false
}

// Result returns a copy of the current filtered frame.
func (s *BilateralSkinSmoother) Result() (SmoothResult, error) {
	return SmoothResult{}, errNotImplemented
}

// Pixel returns the filtered value of one pixel of the current frame.
func (s *BilateralSkinSmoother) Pixel(x, y int) (byte, bool) {
	return 0, false
}

// Updated reports whether one pixel was visited in the current frame run.
func (s *BilateralSkinSmoother) Updated(x, y int) bool {
	return false
}

// Snapshot exports the configuration, the active frame run and the previous
// result buffer.
func (s *BilateralSkinSmoother) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the smoother state from a snapshot produced by Snapshot.
func (s *BilateralSkinSmoother) Restore(data []byte) error {
	return errNotImplemented
}

// Stats reports cumulative processed, mask-out, kept and frame counts.
func (s *BilateralSkinSmoother) Stats() SmoothStats {
	return SmoothStats{}
}

// Reset drops the submitted frame and all statistics; the kernel stays.
func (s *BilateralSkinSmoother) Reset() error {
	return errNotImplemented
}
