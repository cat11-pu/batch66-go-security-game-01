package task

import "errors"

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering source cubes, planning roughness levels
// and integrating prefiltered radiance.
var (
	ErrInvalidCube      = errors.New("invalid source cube")
	ErrNoSource         = errors.New("no source cube registered")
	ErrInvalidPlan      = errors.New("invalid roughness plan")
	ErrInvalidRoughness = errors.New("roughness outside [0, 1] or out of order")
	ErrPlanLimit        = errors.New("level count above limit")
	ErrPlanNotFound     = errors.New("roughness level not planned")
	ErrInvalidDirection = errors.New("invalid sample direction")
	ErrBadSnapshot      = errors.New("malformed prefilter snapshot")
)

// Vec3 is one direction or radiance triple.
type Vec3 struct {
	X float64
	Y float64
	Z float64
}

// CubeFace is one face of the source environment cube.
type CubeFace struct {
	Index  int
	Size   int
	Pixels []Vec3
}

// SourceCube is a six face environment cube.
type SourceCube struct {
	ID    string
	Faces []CubeFace
}

// PrefilterConfig bounds level count, base sample count and the per-level
// sample budget.
type PrefilterConfig struct {
	MaxLevels       int
	SamplesPerLevel int
	LevelBudget     int
}

// RoughnessPlan is one roughness level and its sample allowance.
type RoughnessPlan struct {
	Index     int
	Roughness float64
	Samples   int
	Done      int
}

// PrefilterSample is one integrated output direction.
type PrefilterSample struct {
	Index   int
	Dir     Vec3
	Color   Vec3
	Samples int
}

// PrefilterStats reports planned levels, stored directions, consumed samples
// and the source cube generation.
type PrefilterStats struct {
	Plans      int
	Directions int
	Samples    int
	Generation int
}

// IblPrefilterIntegrator owns the source cube, roughness level plans and the
// integrated per-level result tables.
type IblPrefilterIntegrator struct {
	cfg PrefilterConfig
}

// NewIblPrefilterIntegrator builds an empty integrator with the given limits.
func NewIblPrefilterIntegrator(cfg PrefilterConfig) *IblPrefilterIntegrator {
	return &IblPrefilterIntegrator{cfg: cfg}
}

// Config returns the limits the integrator was built with.
func (i *IblPrefilterIntegrator) Config() PrefilterConfig {
	return i.cfg
}

// SetSourceCube validates and installs a six face source cube, returning its
// generation.
func (i *IblPrefilterIntegrator) SetSourceCube(cube SourceCube) (int, error) {
	return 0, errNotImplemented
}

// PlanRoughness commits one strictly ordered roughness table.
func (i *IblPrefilterIntegrator) PlanRoughness(roughness []float64) ([]RoughnessPlan, error) {
	return nil, errNotImplemented
}

// Plans returns the current level plans.
func (i *IblPrefilterIntegrator) Plans() []RoughnessPlan {
	return nil
}

// PlanCount returns the number of planned levels.
func (i *IblPrefilterIntegrator) PlanCount() int {
	return 0
}

// SetRoughness changes one planned level while keeping the table ordered.
func (i *IblPrefilterIntegrator) SetRoughness(index int, roughness float64) error {
	return errNotImplemented
}

// FaceDirection returns the normalised output direction of one cube texel.
func (i *IblPrefilterIntegrator) FaceDirection(face, x, y int) (Vec3, error) {
	return Vec3{}, errNotImplemented
}

// Integrate prefiltered radiance for one direction at one level.
func (i *IblPrefilterIntegrator) Integrate(index int, dir Vec3) (PrefilterSample, error) {
	return PrefilterSample{}, errNotImplemented
}

// IntegrateAll integrates every source texel direction of one level.
func (i *IblPrefilterIntegrator) IntegrateAll(index int) error {
	return errNotImplemented
}

// Result returns one stored level result.
func (i *IblPrefilterIntegrator) Result(index, face, x, y int) (Vec3, bool) {
	return Vec3{}, false
}

// SamplesUsed returns the samples consumed by one level so far.
func (i *IblPrefilterIntegrator) SamplesUsed(index int) int {
	return 0
}

// Reset clears level plans and results but keeps the source cube.
func (i *IblPrefilterIntegrator) Reset() error {
	return errNotImplemented
}

// Snapshot exports the source cube, plans, results and counters.
func (i *IblPrefilterIntegrator) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole integrator state from a snapshot.
func (i *IblPrefilterIntegrator) Restore(data []byte) error {
	return errNotImplemented
}

// Stats reports planned levels, stored directions, samples and generation.
func (i *IblPrefilterIntegrator) Stats() PrefilterStats {
	return PrefilterStats{}
}
