package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while admitting writes, freezing filesystems and mounting
// new filesystems.
var (
	ErrInvalidRequest   = errors.New("invalid request")
	ErrFSExists         = errors.New("filesystem already registered")
	ErrFSNotFound       = errors.New("filesystem not found")
	ErrWriteExists      = errors.New("write already registered")
	ErrWriteNotFound    = errors.New("write not found")
	ErrWriteNotAdmitted = errors.New("write is parked, not admitted")
	ErrWriteNotParked   = errors.New("write is not parked")
	ErrStaleGeneration  = errors.New("freeze generation is not outstanding")
	ErrFilesystemFrozen = errors.New("filesystem is not active")
	ErrMountExists      = errors.New("mount already present")
	ErrParkedBudget     = errors.New("parked write budget exhausted")
	ErrBadSnapshot      = errors.New("malformed freeze snapshot")
)

// FreezeConfig bounds parked writes for one filesystem. A non-positive bound
// means no limit.
type FreezeConfig struct {
	MaxParked int
}

// FreezeState is the admission state of one filesystem.
type FreezeState string

// Filesystem states.
const (
	FreezeActive   FreezeState = "active"
	FreezeFreezing FreezeState = "freezing"
	FreezeFrozen   FreezeState = "frozen"
	FreezeThawing  FreezeState = "thawing"
)

// Admission reports how one write was received.
type Admission struct {
	WriteID    string
	Admitted   bool
	Parked     bool
	Sequence   uint64
	Generation int
}

// FreezeStats reports filesystem, write and freeze counters.
type FreezeStats struct {
	Filesystems int
	FreezeCalls int
	ThawCalls   int
	Pending     int
	InFlight    int
	Released    int
	Canceled    int
	Mounts      int
}

// FsFreezeAdmission owns filesystem freeze counts, freeze generations, write
// admission sequences and mounts.
type FsFreezeAdmission struct {
	cfg FreezeConfig

	mu sync.Mutex
}

// NewFsFreezeAdmission builds an empty admission gate with the given bounds.
func NewFsFreezeAdmission(cfg FreezeConfig) *FsFreezeAdmission {
	return &FsFreezeAdmission{cfg: cfg}
}

// Config returns the bounds the gate was built with.
func (g *FsFreezeAdmission) Config() FreezeConfig {
	return g.cfg
}

// RegisterFS registers one filesystem in the active state.
func (g *FsFreezeAdmission) RegisterFS(fsID string) error {
	return errNotImplemented
}

// BeginWrite admits a write immediately when the filesystem is active and
// parks it at the entrance otherwise.
func (g *FsFreezeAdmission) BeginWrite(fsID, writeID string) (Admission, error) {
	return Admission{}, errNotImplemented
}

// FinishWrite commits one admitted write.
func (g *FsFreezeAdmission) FinishWrite(fsID, writeID string) error {
	return errNotImplemented
}

// CancelWrite cancels one parked write before it is released.
func (g *FsFreezeAdmission) CancelWrite(fsID, writeID string) error {
	return errNotImplemented
}

// Freeze records one freeze request and returns its generation.
func (g *FsFreezeAdmission) Freeze(fsID string) (int, error) {
	return 0, errNotImplemented
}

// Thaw retires one outstanding freeze generation and returns the write
// identifiers released in arrival order when the count reaches zero.
func (g *FsFreezeAdmission) Thaw(fsID string, generation int) ([]string, error) {
	return nil, errNotImplemented
}

// State returns the admission state of one filesystem.
func (g *FsFreezeAdmission) State(fsID string) (FreezeState, error) {
	return "", errNotImplemented
}

// Pending returns parked write identifiers in arrival order.
func (g *FsFreezeAdmission) Pending(fsID string) ([]string, error) {
	return nil, errNotImplemented
}

// InFlight returns admitted but unfinished write identifiers in admission
// order.
func (g *FsFreezeAdmission) InFlight(fsID string) ([]string, error) {
	return nil, errNotImplemented
}

// Mount adds a mount while the filesystem is active.
func (g *FsFreezeAdmission) Mount(fsID, mountID string) error {
	return errNotImplemented
}

// Stats reports filesystems, freeze and write counters.
func (g *FsFreezeAdmission) Stats() FreezeStats {
	return FreezeStats{}
}

// Snapshot exports counts, outstanding generations, parked order, in-flight
// writes and mounts.
func (g *FsFreezeAdmission) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole admission state from a snapshot.
func (g *FsFreezeAdmission) Restore(data []byte) error {
	return errNotImplemented
}
