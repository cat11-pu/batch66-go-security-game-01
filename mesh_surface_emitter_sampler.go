package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while binding meshes, setting the emit direction, beginning
// frames, sampling surfaces and exchanging snapshots.
var (
	ErrInvalidConfig    = errors.New("invalid emitter config")
	ErrInvalidMesh      = errors.New("invalid emitter mesh")
	ErrInvalidDirection = errors.New("invalid emit direction")
	ErrInvalidFrame     = errors.New("invalid emitter frame")
	ErrNoFrame          = errors.New("emitter frame not begun")
	ErrNoMesh           = errors.New("emitter mesh missing")
	ErrNoDirection      = errors.New("emit direction missing")
	ErrNoArea           = errors.New("mesh has no positive area")
	ErrBadSnapshot      = errors.New("malformed emitter snapshot")
)

// EmitConfig carries the per-frame sample budget, per-sample redraw bound,
// maximum normal angle in degrees and deterministic seed.
type EmitConfig struct {
	MaxSamplesPerFrame  int
	MaxRetriesPerSample int
	MaxNormalAngle      float64
	Seed                uint64
}

// Vec3 is one position, direction or normal vector.
type Vec3 struct {
	X float64
	Y float64
	Z float64
}

// Triangle is one mesh triangle with its three vertex normals.
type Triangle struct {
	A  Vec3
	B  Vec3
	C  Vec3
	NA Vec3
	NB Vec3
	NC Vec3
}

// SurfaceSample is one emitted point on the mesh.
type SurfaceSample struct {
	FrameID  int
	Index    int
	Triangle int
	Bary     Vec3
	Position Vec3
	Normal   Vec3
}

// EmitStats reports begun frames, emitted samples, deferred samples, filtered
// triangles and redraw attempts.
type EmitStats struct {
	Frames   int
	Samples  int
	Deferred int
	Filtered int
	Retries  int
}

// MeshSurfaceEmitterSampler owns the bound mesh, cumulative area table, emit
// direction, frame cursor and emitted samples.
type MeshSurfaceEmitterSampler struct {
	cfg EmitConfig
	mu  sync.Mutex

	mesh          []Triangle
	direction     Vec3
	haveDirection bool

	cumulative []float64
	totalArea  float64
	generation int
	prepared   bool
	filtered   int

	begun        bool
	frameID      int
	pending      int
	emittedTotal uint64
	stats        EmitStats
	samples      []SurfaceSample
}

// NewMeshSurfaceEmitterSampler builds an empty sampler with the given limits.
func NewMeshSurfaceEmitterSampler(cfg EmitConfig) *MeshSurfaceEmitterSampler {
	return &MeshSurfaceEmitterSampler{cfg: cfg}
}

// Config returns the limits the sampler was built with.
func (s *MeshSurfaceEmitterSampler) Config() EmitConfig {
	return s.cfg
}

// SetMesh binds the triangle mesh used for surface sampling.
func (s *MeshSurfaceEmitterSampler) SetMesh(triangles []Triangle) error {
	return errNotImplemented
}

// SetDirection sets and normalizes the emit direction.
func (s *MeshSurfaceEmitterSampler) SetDirection(dir Vec3) error {
	return errNotImplemented
}

// BeginFrame opens one frame with the requested number of samples.
func (s *MeshSurfaceEmitterSampler) BeginFrame(frameID, count int) error {
	return errNotImplemented
}

// Emit takes up to the per-frame sample budget and returns the samples.
func (s *MeshSurfaceEmitterSampler) Emit() ([]SurfaceSample, error) {
	return nil, errNotImplemented
}

// Pending returns how many requested samples are still waiting.
func (s *MeshSurfaceEmitterSampler) Pending() int {
	return 0
}

// Stats reports frames, samples, deferred samples, filtered triangles and
// retries.
func (s *MeshSurfaceEmitterSampler) Stats() EmitStats {
	return EmitStats{}
}

// Snapshot exports config, mesh, direction, cumulative table, frame cursor and
// emitted samples.
func (s *MeshSurfaceEmitterSampler) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole sampler state from a snapshot.
func (s *MeshSurfaceEmitterSampler) Restore(data []byte) error {
	return errNotImplemented
}

// Reset drops the mesh, direction, frame and samples but keeps the config.
func (s *MeshSurfaceEmitterSampler) Reset() {}
