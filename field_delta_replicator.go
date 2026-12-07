package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering entities, writing fields, packing frames
// and acknowledging baselines.
var (
	ErrInvalidRequest = errors.New("invalid request")
	ErrEntityExists   = errors.New("entity already registered")
	ErrEntityUnknown  = errors.New("entity unknown")
	ErrFieldUnknown   = errors.New("field unknown")
	ErrFieldBudget    = errors.New("field budget exceeded")
	ErrFrameOrder     = errors.New("frame number out of order")
	ErrAckUnknown     = errors.New("acknowledgement baseline unknown")
	ErrBadSnapshot    = errors.New("malformed delta snapshot")
)

// DeltaConfig carries the per-frame byte budget, the byte cost of an entity
// header and of one field entry, and the field bound of one entity. A
// non-positive FrameBudget means no byte budget.
type DeltaConfig struct {
	FrameBudget        int
	EntityCost         int
	FieldCost          int
	MaxFieldsPerEntity int
}

// FieldValue is one field of one entity as exported by PendingFields.
type FieldValue struct {
	EntityID  string
	FieldID   string
	Value     int64
	SentFrame uint64
}

// DeltaEntity groups the fields of one entity inside one packed frame.
type DeltaEntity struct {
	EntityID string
	Priority int
	Fields   []FieldValue
}

// DeltaFrame is the outcome of one PackFrame call.
type DeltaFrame struct {
	Frame   uint64
	Entries []DeltaEntity
	Bytes   int
	Skipped int
}

// DeltaStats reports the current replicator occupancy.
type DeltaStats struct {
	Entities    int
	Fields      int
	Pending     int
	AwaitingAck int
	Destroyed   int
	Frames      int
	BytesPacked int
}

// FieldDeltaReplicator owns entity registrations, per-field pending values,
// frame packing order and acknowledgement baselines.
type FieldDeltaReplicator struct {
	cfg DeltaConfig
	mu  sync.Mutex
}

// NewFieldDeltaReplicator builds an empty replicator with the given budget.
func NewFieldDeltaReplicator(cfg DeltaConfig) *FieldDeltaReplicator {
	return &FieldDeltaReplicator{cfg: cfg}
}

// Config returns the limits the replicator was built with.
func (r *FieldDeltaReplicator) Config() DeltaConfig {
	return r.cfg
}

// RegisterEntity registers one entity with its priority and its fields in
// packing order. Repeating the same entity is rejected.
func (r *FieldDeltaReplicator) RegisterEntity(entityID string, priority int, fieldIDs []string) error {
	return errNotImplemented
}

// Write sets the latest value of one field and marks it as changed in the same
// step.
func (r *FieldDeltaReplicator) Write(entityID, fieldID string, value int64) error {
	return errNotImplemented
}

// PackFrame packs changed fields into one frame honouring the byte budget.
func (r *FieldDeltaReplicator) PackFrame(frame uint64) (DeltaFrame, error) {
	return DeltaFrame{}, errNotImplemented
}

// Acknowledge clears the changed marks confirmed by a receiver baseline.
func (r *FieldDeltaReplicator) Acknowledge(entityID string, baseline uint64) error {
	return errNotImplemented
}

// DestroyEntity removes one entity and drops all of its changed fields.
func (r *FieldDeltaReplicator) DestroyEntity(entityID string) error {
	return errNotImplemented
}

// PendingFields returns the changed fields of one entity in registration order.
func (r *FieldDeltaReplicator) PendingFields(entityID string) ([]FieldValue, error) {
	return nil, errNotImplemented
}

// Stats reports entity, field, pending and acknowledgement counters.
func (r *FieldDeltaReplicator) Stats() DeltaStats {
	return DeltaStats{}
}

// Snapshot exports registrations, field values, changed marks and baselines.
func (r *FieldDeltaReplicator) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole replicator state from a snapshot.
func (r *FieldDeltaReplicator) Restore(data []byte) error {
	return errNotImplemented
}
