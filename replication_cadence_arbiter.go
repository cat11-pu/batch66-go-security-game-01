package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering classes and entities, while switching a
// class and while ticking the replication cadence.
var (
	ErrInvalidConfig  = errors.New("invalid cadence config")
	ErrInvalidRequest = errors.New("invalid cadence request")
	ErrClassExists    = errors.New("replication class already exists")
	ErrClassNotFound  = errors.New("replication class not found")
	ErrEntityExists   = errors.New("replication entity already exists")
	ErrEntityNotFound = errors.New("replication entity not found")
	ErrFrameOrder     = errors.New("frame moved backwards")
	ErrBadSnapshot    = errors.New("malformed cadence snapshot")
)

// CadenceConfig carries the per-frame bandwidth budget, the interval bounds
// and the number of downgrade tiers.
type CadenceConfig struct {
	MaxPerFrame int
	MinInterval int
	MaxInterval int
	TierCount   int
}

// ClassSpec describes one replication class.
type ClassSpec struct {
	ClassID  string
	Interval int
	Priority int
}

// EntitySpec binds one entity to one replication class.
type EntitySpec struct {
	EntityID string
	ClassID  string
}

// SyncItem is one entity sent on one frame.
type SyncItem struct {
	EntityID  string
	ClassID   string
	Frame     int
	Immediate bool
}

// SyncBatch is the result of one cadence tick.
type SyncBatch struct {
	Frame      int
	Sent       []SyncItem
	Deferred   []string
	Downgraded []string
}

// CadenceStats reports replication cadence activity.
type CadenceStats struct {
	Ticks      int
	Sent       int
	Immediate  int
	Deferred   int
	Downgrades int
	Rejected   int
}

// ReplicationCadenceArbiter owns the class table, the entity phases and the
// per-frame bandwidth budget.
type ReplicationCadenceArbiter struct {
	cfg CadenceConfig
	mu  sync.Mutex
}

// NewReplicationCadenceArbiter builds an empty arbiter with the given bounds.
func NewReplicationCadenceArbiter(cfg CadenceConfig) *ReplicationCadenceArbiter {
	return &ReplicationCadenceArbiter{cfg: cfg}
}

// Config returns the bounds the arbiter was built with.
func (a *ReplicationCadenceArbiter) Config() CadenceConfig {
	return a.cfg
}

// RegisterClass adds one replication class.
func (a *ReplicationCadenceArbiter) RegisterClass(spec ClassSpec) error {
	return errNotImplemented
}

// RegisterEntity adds one entity and derives its phase from its identifier.
func (a *ReplicationCadenceArbiter) RegisterEntity(spec EntitySpec, frame int) error {
	return errNotImplemented
}

// SwitchClass schedules a class change at the next cycle boundary.
func (a *ReplicationCadenceArbiter) SwitchClass(entityID, classID string, frame int) error {
	return errNotImplemented
}

// PhaseOf returns the current phase offset of one entity.
func (a *ReplicationCadenceArbiter) PhaseOf(entityID string) (int, error) {
	return 0, errNotImplemented
}

// NextDue returns the next frame on which one entity is due.
func (a *ReplicationCadenceArbiter) NextDue(entityID string) (int, error) {
	return 0, errNotImplemented
}

// KeyEvent sends one entity immediately and resets its phase.
func (a *ReplicationCadenceArbiter) KeyEvent(entityID string, frame int) (SyncItem, error) {
	return SyncItem{}, errNotImplemented
}

// Tick sends every entity whose phase is due within the bandwidth budget.
func (a *ReplicationCadenceArbiter) Tick(frame int) (SyncBatch, error) {
	return SyncBatch{}, errNotImplemented
}

// Pending returns the entity identifiers deferred by the latest tick.
func (a *ReplicationCadenceArbiter) Pending() []string {
	return nil
}

// Stats reports cadence counters.
func (a *ReplicationCadenceArbiter) Stats() CadenceStats {
	return CadenceStats{}
}

// Snapshot exports classes, entities, phases, tiers and counters.
func (a *ReplicationCadenceArbiter) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole arbiter state from a snapshot.
func (a *ReplicationCadenceArbiter) Restore(data []byte) error {
	return errNotImplemented
}
