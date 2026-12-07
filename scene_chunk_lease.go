package task

import "errors"

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering chunks, admitting loads, granting leases,
// unloading chunks and restoring snapshots.
var (
	ErrInvalidRequest   = errors.New("invalid request")
	ErrInvalidFrame     = errors.New("invalid frame")
	ErrFrameRegression  = errors.New("frame cannot move backwards")
	ErrChunkExists      = errors.New("chunk already registered")
	ErrChunkNotFound    = errors.New("chunk not found")
	ErrDuplicateRequest = errors.New("load request already registered")
	ErrRequestPending   = errors.New("chunk already has a pending load request")
	ErrChunkResident    = errors.New("chunk is already resident")
	ErrChunkNotResident = errors.New("chunk is not resident")
	ErrUnloadPending    = errors.New("chunk is waiting for unload")
	ErrInvalidHolder    = errors.New("invalid lease holder")
	ErrLeaseExpired     = errors.New("lease generation expired")
	ErrBadSnapshot      = errors.New("malformed scene snapshot")
)

// ChunkState is the residency state of one scene chunk.
type ChunkState string

// Chunk residency states.
const (
	ChunkNotResident        ChunkState = "not_resident"
	ChunkResidentState      ChunkState = "resident"
	ChunkUnloadPendingState ChunkState = "unload_pending"
)

// SceneConfig carries the per-frame byte budget and the per-frame chunk bound.
type SceneConfig struct {
	FrameByteBudget  int
	FrameChunkBudget int
}

// ChunkInfo is the visible state of one scene chunk.
type ChunkInfo struct {
	ChunkID    string
	SizeBytes  int
	State      ChunkState
	Generation int
	Leases     int
}

// LeaseTicket is one reference lease bound to a residency generation.
type LeaseTicket struct {
	TicketID   int64
	ChunkID    string
	Holder     string
	Generation int
}

// LoadAdmission is one load request decided in a frame.
type LoadAdmission struct {
	ChunkID    string
	RequestSeq int64
	Priority   int
	SizeBytes  int
	Generation int
}

// FrameLoadResult reports the requests admitted and skipped in one frame.
type FrameLoadResult struct {
	Frame     int
	BytesUsed int
	Admitted  []LoadAdmission
	Skipped   []LoadAdmission
}

// UnloadTicket reports one unload request and whether it completed at once.
type UnloadTicket struct {
	ChunkID    string
	Generation int
	Completed  bool
}

// SceneStats reports the current residency table occupancy.
type SceneStats struct {
	Chunks        int
	Resident      int
	UnloadPending int
	ActiveLeases  int
	PendingLoads  int
	AdmittedTotal int
}

// SceneChunkLease owns the chunk residency table, the per-generation lease
// tickets and the per-frame load admission.
type SceneChunkLease struct {
	cfg SceneConfig
}

// NewSceneChunkLease builds an empty residency table with the given budgets.
func NewSceneChunkLease(cfg SceneConfig) *SceneChunkLease {
	return &SceneChunkLease{cfg: cfg}
}

// Config returns the budgets the table was built with.
func (s *SceneChunkLease) Config() SceneConfig {
	return s.cfg
}

// SetFrame moves the deterministic frame counter. The frame cannot move
// backwards.
func (s *SceneChunkLease) SetFrame(frame int) error {
	return errNotImplemented
}

// Frame returns the current frame counter.
func (s *SceneChunkLease) Frame() int {
	return 0
}

// RegisterChunk adds one scene chunk with its byte size to the residency
// table.
func (s *SceneChunkLease) RegisterChunk(chunkID string, sizeBytes int) error {
	return errNotImplemented
}

// RequestLoad queues one load request bound to a request sequence.
func (s *SceneChunkLease) RequestLoad(chunkID string, priority int, requestSeq int64) error {
	return errNotImplemented
}

// LoadFrame admits as many pending load requests as the frame budgets allow.
func (s *SceneChunkLease) LoadFrame() (FrameLoadResult, error) {
	return FrameLoadResult{}, errNotImplemented
}

// AcquireLease grants one lease bound to the current residency generation.
func (s *SceneChunkLease) AcquireLease(chunkID, holder string) (LeaseTicket, error) {
	return LeaseTicket{}, errNotImplemented
}

// ReleaseLease releases one lease ticket.
func (s *SceneChunkLease) ReleaseLease(ticket LeaseTicket) error {
	return errNotImplemented
}

// RequestUnload registers an unload request for a resident chunk.
func (s *SceneChunkLease) RequestUnload(chunkID string) (UnloadTicket, error) {
	return UnloadTicket{}, errNotImplemented
}

// Chunk returns one chunk by identifier.
func (s *SceneChunkLease) Chunk(chunkID string) (ChunkInfo, bool) {
	return ChunkInfo{}, false
}

// LeaseCount returns the active lease count of one chunk.
func (s *SceneChunkLease) LeaseCount(chunkID string) int {
	return 0
}

// Stats reports chunk, lease and pending request counts.
func (s *SceneChunkLease) Stats() SceneStats {
	return SceneStats{}
}

// Snapshot exports frame, chunk states and generations, active tickets, pending
// requests and used request sequences.
func (s *SceneChunkLease) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole residency table state from a snapshot.
func (s *SceneChunkLease) Restore(data []byte) error {
	return errNotImplemented
}
