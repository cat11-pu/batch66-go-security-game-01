package task

import "errors"

var errNotImplemented = errors.New("not implemented")

// Errors reported while building the cube face table and planning shadow
// samples.
var (
	ErrInvalidLight     = errors.New("invalid light pose")
	ErrNoLight          = errors.New("no light registered")
	ErrInvalidDirection = errors.New("invalid shadow direction")
	ErrResolutionLimit  = errors.New("face resolution outside limits")
	ErrInvalidFace      = errors.New("invalid cube face")
	ErrInvalidEdge      = errors.New("invalid face edge")
	ErrBadSnapshot      = errors.New("malformed shadow snapshot")
)

// Vec3 is one point or direction in light space.
type Vec3 struct {
	X float64
	Y float64
	Z float64
}

// LightPose is the point light position and its radius.
type LightPose struct {
	Pos    Vec3
	Radius float64
}

// ShadowConfig carries the initial face resolution, its hard cap, the seam
// band width and the per-point sample cap.
type ShadowConfig struct {
	Resolution      int
	MaxResolution   int
	SeamBand        float64
	SamplesPerPoint int
}

// FaceTableInfo describes the current cube face table.
type FaceTableInfo struct {
	Generation int
	Resolution int
	Light      LightPose
	Faces      int
}

// SamplePlan is one receiving point mapped to a cube face, with optional seam
// blending to a neighbour.
type SamplePlan struct {
	Face     int
	U        float64
	V        float64
	Seam     bool
	Neighbor int
	Blend    float64
	Samples  int
}

// ShadowStats reports the face table generation, planned points, seam hits
// and table invalidations.
type ShadowStats struct {
	Generation  int
	Planned     int
	SeamHits    int
	Invalidated int
}

// CubeShadowFacePlanner owns the light pose, the cube face table generation
// and the per-frame receiving point cursor.
type CubeShadowFacePlanner struct {
	cfg ShadowConfig
}

// NewCubeShadowFacePlanner builds an empty planner with the given config.
func NewCubeShadowFacePlanner(cfg ShadowConfig) *CubeShadowFacePlanner {
	return &CubeShadowFacePlanner{cfg: cfg}
}

// Config returns the config the planner was built with.
func (p *CubeShadowFacePlanner) Config() ShadowConfig {
	return p.cfg
}

// SetLight validates the light pose and rebuilds the face table.
func (p *CubeShadowFacePlanner) SetLight(pose LightPose) (int, error) {
	return 0, errNotImplemented
}

// SetResolution changes the face resolution and rebuilds the face table.
func (p *CubeShadowFacePlanner) SetResolution(resolution int) error {
	return errNotImplemented
}

// FaceTable reports the current face table.
func (p *CubeShadowFacePlanner) FaceTable() (FaceTableInfo, bool) {
	return FaceTableInfo{}, false
}

// Plan maps one direction from the light to a face, in-face coordinates and
// an optional seam blend.
func (p *CubeShadowFacePlanner) Plan(dir Vec3) (SamplePlan, error) {
	return SamplePlan{}, errNotImplemented
}

// PlanBatch plans several directions atomically and advances the cursor once
// per planned point.
func (p *CubeShadowFacePlanner) PlanBatch(dirs []Vec3) ([]SamplePlan, error) {
	return nil, errNotImplemented
}

// Neighbor returns the face sharing one edge of the given face.
func (p *CubeShadowFacePlanner) Neighbor(face, edge int) (int, error) {
	return 0, errNotImplemented
}

// FaceBasis returns the right, up and forward axes of one cube face.
func (p *CubeShadowFacePlanner) FaceBasis(face int) (right, up, forward Vec3, err error) {
	return Vec3{}, Vec3{}, Vec3{}, errNotImplemented
}

// Cursor returns how many receiving points have been planned.
func (p *CubeShadowFacePlanner) Cursor() int {
	return 0
}

// Reset clears the face table and the cursor.
func (p *CubeShadowFacePlanner) Reset() error {
	return errNotImplemented
}

// Invalidate bumps the face table generation and resets the cursor.
func (p *CubeShadowFacePlanner) Invalidate() int {
	return 0
}

// Snapshot exports the light pose, resolution, face table generation and
// cursor.
func (p *CubeShadowFacePlanner) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole planner state from a snapshot.
func (p *CubeShadowFacePlanner) Restore(data []byte) error {
	return errNotImplemented
}

// Stats reports generation, planned points, seam hits and invalidations.
func (p *CubeShadowFacePlanner) Stats() ShadowStats {
	return ShadowStats{}
}
