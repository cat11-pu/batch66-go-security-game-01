package task

import (
	"errors"
	"sync"
)

// errNotImplemented marks behaviour that still has to be supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported while validating frames and while driving a reordering run.
var (
	ErrInvalidFrame  = errors.New("invalid frame")
	ErrBadRotation   = errors.New("unsupported rotation")
	ErrFrameBudget   = errors.New("frame budget exceeded")
	ErrNoActiveJob   = errors.New("no active job")
	ErrJobIncomplete = errors.New("job incomplete")
	ErrJobInUse      = errors.New("job already active")
	ErrBadSnapshot   = errors.New("malformed orientation snapshot")
)

// OrientationConfig bounds one reordering run. A non-positive MaxPixels means
// the target size is not bounded.
type OrientationConfig struct {
	MaxPixels int
}

// Plane is one image plane with explicit geometry. Pixels are stored row by
// row, and Stride is the distance between the first bytes of two rows.
type Plane struct {
	Width  int
	Height int
	Stride int
	Pixels []byte
}

// Frame is one decoded frame together with the orientation metadata carried by
// the container. Planes[0] is luma, Planes[1] and Planes[2] are chroma.
type Frame struct {
	Width    int
	Height   int
	Rotation int
	Mirror   bool
	Planes   [3]Plane
}

// OrientationStats reports what the applier has done so far.
type OrientationStats struct {
	Applied     int
	Rejected    int
	Resumed     int
	Cleared     int
	RowsWritten int
}

// FrameOrientationApplier reorders luma and chroma planes according to the
// rotation angle and mirror flag of a frame, then clears that metadata on the
// produced frame.
type FrameOrientationApplier struct {
	cfg OrientationConfig
	mu  sync.Mutex
}

// NewFrameOrientationApplier builds an applier with the given budget.
func NewFrameOrientationApplier(cfg OrientationConfig) *FrameOrientationApplier {
	return &FrameOrientationApplier{cfg: cfg}
}

// Config returns the limits the applier was built with.
func (a *FrameOrientationApplier) Config() OrientationConfig {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cfg
}

// TargetSize returns the width and height of the reordered frame for the given
// source geometry and rotation angle.
func (a *FrameOrientationApplier) TargetSize(width, height, rotation int) (int, int, error) {
	return 0, 0, errNotImplemented
}

// Validate checks the frame geometry and orientation metadata.
func (a *FrameOrientationApplier) Validate(frame *Frame) error {
	return errNotImplemented
}

// SetRotation replaces the rotation metadata of a frame.
func (a *FrameOrientationApplier) SetRotation(frame *Frame, rotation int) error {
	return errNotImplemented
}

// SetMirror replaces the horizontal mirror flag of a frame.
func (a *FrameOrientationApplier) SetMirror(frame *Frame, mirror bool) error {
	return errNotImplemented
}

// ClearMetadata zeroes the rotation angle and mirror flag of a frame.
func (a *FrameOrientationApplier) ClearMetadata(frame *Frame) error {
	return errNotImplemented
}

// Apply reorders the frame into a new frame and clears the orientation
// metadata on the result.
func (a *FrameOrientationApplier) Apply(frame *Frame) (*Frame, error) {
	return nil, errNotImplemented
}

// Begin starts a row-by-row reordering run for the frame.
func (a *FrameOrientationApplier) Begin(frame *Frame) error {
	return errNotImplemented
}

// Step moves up to rows source rows into the target of the active run and
// reports how many rows were moved.
func (a *FrameOrientationApplier) Step(rows int) (int, error) {
	return 0, errNotImplemented
}

// Progress reports the completed and total source rows of the active run.
func (a *FrameOrientationApplier) Progress() (done, total int, active bool) {
	return 0, 0, false
}

// Finish completes the active run and returns the cleared target frame.
func (a *FrameOrientationApplier) Finish() (*Frame, error) {
	return nil, errNotImplemented
}

// Abort discards the active run.
func (a *FrameOrientationApplier) Abort() error {
	return errNotImplemented
}

// Snapshot exports the configuration, statistics and any active run.
func (a *FrameOrientationApplier) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the applier state from a snapshot produced by Snapshot.
func (a *FrameOrientationApplier) Restore(data []byte) error {
	return errNotImplemented
}

// Stats reports how many frames were reordered, rejected, resumed or cleared.
func (a *FrameOrientationApplier) Stats() OrientationStats {
	return OrientationStats{}
}

// Reset drops the active run and the statistics.
func (a *FrameOrientationApplier) Reset() error {
	return errNotImplemented
}
