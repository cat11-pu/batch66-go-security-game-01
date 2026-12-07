package task

import "errors"

var errNotImplemented = errors.New("not implemented")

// Errors reported while building a camera path and advancing its cursor.
var (
	ErrNoPath       = errors.New("no camera path loaded")
	ErrInvalidPath  = errors.New("invalid camera path")
	ErrPathGap      = errors.New("path segments are not joined")
	ErrInvalidParam = errors.New("invalid path parameter")
	ErrInvalidStep  = errors.New("invalid advance step")
	ErrBadSnapshot  = errors.New("malformed camera path snapshot")
)

// Vec3 is one point or direction in camera space.
type Vec3 struct {
	X float64
	Y float64
	Z float64
}

// PathSegment is one cubic Bezier span of the camera path.
type PathSegment struct {
	P0 Vec3
	P1 Vec3
	P2 Vec3
	P3 Vec3
}

// PathFollowerConfig carries the constant speed, look-ahead arc distance,
// roll gain, roll cap, per-call step cap and arc table sampling density.
type PathFollowerConfig struct {
	Speed             float64
	LookAhead         float64
	RollGain          float64
	MaxRollDeg        float64
	MaxStep           float64
	SamplesPerSegment int
}

// Pose is the camera state at one arc length.
type Pose struct {
	Pos     Vec3
	Tangent Vec3
	RollDeg float64
	Arc     float64
	Segment int
}

// PathInfo summarises the loaded path and its arc table.
type PathInfo struct {
	ID       string
	Segments int
	Skipped  int
	Length   float64
}

// PathStats reports path segments, arc table samples, cursor advances and
// end-of-path hits.
type PathStats struct {
	Segments int
	Samples  int
	Advances int
	EndHits  int
}

// RailCameraPathFollower owns one camera path, its arc length table and the
// arc cursor advanced at constant speed.
type RailCameraPathFollower struct {
	cfg PathFollowerConfig
}

// NewRailCameraPathFollower builds a follower with the given motion config.
func NewRailCameraPathFollower(cfg PathFollowerConfig) *RailCameraPathFollower {
	return &RailCameraPathFollower{cfg: cfg}
}

// Config returns the motion config the follower was built with.
func (f *RailCameraPathFollower) Config() PathFollowerConfig {
	return f.cfg
}

// BuildPath replaces the current path, samples every segment and commits the
// arc length table.
func (f *RailCameraPathFollower) BuildPath(pathID string, segments []PathSegment) (PathInfo, error) {
	return PathInfo{}, errNotImplemented
}

// CurrentPath reports the loaded path summary.
func (f *RailCameraPathFollower) CurrentPath() (PathInfo, bool) {
	return PathInfo{}, false
}

// SetSpeed changes the constant line speed used by Advance.
func (f *RailCameraPathFollower) SetSpeed(speed float64) error {
	return errNotImplemented
}

// SetLookAhead changes the arc distance used for the tangent.
func (f *RailCameraPathFollower) SetLookAhead(distance float64) error {
	return errNotImplemented
}

// SetRollGain changes the coefficient applied to the signed curvature.
func (f *RailCameraPathFollower) SetRollGain(gain float64) error {
	return errNotImplemented
}

// Seek clamps the given arc length to the path and moves the cursor there.
func (f *RailCameraPathFollower) Seek(arc float64) (Pose, error) {
	return Pose{}, errNotImplemented
}

// Advance moves the cursor by speed times dt, capped by MaxStep.
func (f *RailCameraPathFollower) Advance(dt float64) (Pose, error) {
	return Pose{}, errNotImplemented
}

// Pose returns the current pose.
func (f *RailCameraPathFollower) Pose() (Pose, bool) {
	return Pose{}, false
}

// Cursor returns the current arc length.
func (f *RailCameraPathFollower) Cursor() float64 {
	return 0
}

// TotalLength returns the arc length of the loaded path.
func (f *RailCameraPathFollower) TotalLength() float64 {
	return 0
}

// Reset returns the cursor to the path start and clears motion counters.
func (f *RailCameraPathFollower) Reset() error {
	return errNotImplemented
}

// Snapshot exports the path, arc table, cursor and counters.
func (f *RailCameraPathFollower) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole follower state from a snapshot.
func (f *RailCameraPathFollower) Restore(data []byte) error {
	return errNotImplemented
}

// Stats reports segments, samples, advances and end-of-path hits.
func (f *RailCameraPathFollower) Stats() PathStats {
	return PathStats{}
}
