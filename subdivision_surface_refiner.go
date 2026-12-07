package task

import "errors"

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering meshes, marking creases and committing a
// subdivision level.
var (
	ErrInvalidMesh  = errors.New("invalid mesh")
	ErrMeshExists   = errors.New("mesh already registered")
	ErrMeshNotFound = errors.New("mesh not found")
	ErrEdgeNotFound = errors.New("edge not found")
	ErrDepthLimit   = errors.New("depth limit reached")
	ErrFaceBudget   = errors.New("face budget exceeded")
	ErrBadSnapshot  = errors.New("malformed refiner snapshot")
)

// Vec3 is one point in mesh space.
type Vec3 struct {
	X float64
	Y float64
	Z float64
}

// Face lists the vertex indices of one polygon in winding order.
type Face struct {
	Verts []int
}

// EdgeKey identifies an undirected edge by ascending vertex indices.
type EdgeKey struct {
	A int
	B int
}

// MeshDescriptor is one polygon mesh submitted for refinement.
type MeshDescriptor struct {
	ID       string
	Vertices []Vec3
	Faces    []Face
}

// RefinerConfig bounds subdivision depth and the faces committed per level.
// A non-positive FaceBudget means the face budget is not enforced.
type RefinerConfig struct {
	MaxDepth   int
	FaceBudget int
}

// SubdivisionResult reports one mesh after a committed level.
type SubdivisionResult struct {
	MeshID   string
	Level    int
	Vertices int
	Faces    int
}

// RefinerStats summarises registered meshes and committed work.
type RefinerStats struct {
	Meshes   int
	Creases  int
	Advances int
	Vertices int
	Faces    int
}

// SubdivisionSurfaceRefiner owns registered meshes, crease marks and the
// committed subdivision level of every mesh.
type SubdivisionSurfaceRefiner struct {
	cfg RefinerConfig
}

// NewSubdivisionSurfaceRefiner builds an empty refiner with the given limits.
func NewSubdivisionSurfaceRefiner(cfg RefinerConfig) *SubdivisionSurfaceRefiner {
	return &SubdivisionSurfaceRefiner{cfg: cfg}
}

// Config returns the limits the refiner was built with.
func (r *SubdivisionSurfaceRefiner) Config() RefinerConfig {
	return r.cfg
}

// RegisterMesh validates and stores one mesh, returning its revision number.
func (r *SubdivisionSurfaceRefiner) RegisterMesh(m MeshDescriptor) (int, error) {
	return 0, errNotImplemented
}

// SetCrease marks or unmarks one existing edge of a registered mesh.
func (r *SubdivisionSurfaceRefiner) SetCrease(meshID string, edge EdgeKey, crease bool) error {
	return errNotImplemented
}

// CreaseEdges lists the marked crease edges of a registered mesh in ascending
// edge order.
func (r *SubdivisionSurfaceRefiner) CreaseEdges(meshID string) ([]EdgeKey, error) {
	return nil, errNotImplemented
}

// SetDepth sets how many levels may be committed for one mesh.
func (r *SubdivisionSurfaceRefiner) SetDepth(meshID string, depth int) error {
	return errNotImplemented
}

// Depth returns the requested depth of one mesh.
func (r *SubdivisionSurfaceRefiner) Depth(meshID string) (int, error) {
	return 0, errNotImplemented
}

// Advance commits the next subdivision level of one mesh.
func (r *SubdivisionSurfaceRefiner) Advance(meshID string) (SubdivisionResult, error) {
	return SubdivisionResult{}, errNotImplemented
}

// Cursor returns how many levels have been committed for one mesh.
func (r *SubdivisionSurfaceRefiner) Cursor(meshID string) (int, error) {
	return 0, errNotImplemented
}

// Vertices returns the current vertex positions of one mesh.
func (r *SubdivisionSurfaceRefiner) Vertices(meshID string) ([]Vec3, error) {
	return nil, errNotImplemented
}

// Faces returns the current faces of one mesh.
func (r *SubdivisionSurfaceRefiner) Faces(meshID string) ([]Face, error) {
	return nil, errNotImplemented
}

// Reset drops the committed levels of one mesh and keeps its crease marks.
func (r *SubdivisionSurfaceRefiner) Reset(meshID string) error {
	return errNotImplemented
}

// Snapshot exports registered meshes, crease marks and committed levels.
func (r *SubdivisionSurfaceRefiner) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole refiner state from a snapshot.
func (r *SubdivisionSurfaceRefiner) Restore(data []byte) error {
	return errNotImplemented
}

// Stats reports meshes, creases, committed advances and current totals.
func (r *SubdivisionSurfaceRefiner) Stats() RefinerStats {
	return RefinerStats{}
}
