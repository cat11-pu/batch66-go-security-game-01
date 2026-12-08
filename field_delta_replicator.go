package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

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

const (
	snapshotMagic   = "gsb/batch66-go-game-dev-16/field-delta-snapshot"
	snapshotVersion = 1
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

type fieldState struct {
	id            string
	value         int64
	changed       bool
	sentFrame     uint64
	writeRevision uint64
	sentRevision  uint64
}

type entityState struct {
	id       string
	priority int
	fields   []*fieldState
	byField  map[string]*fieldState
}

type snapshotData struct {
	Magic          string           `json:"magic"`
	Version        int              `json:"version"`
	LastFrame      uint64           `json:"last_frame"`
	FramesPacked   int              `json:"frames_packed"`
	BytesPacked    int              `json:"bytes_packed"`
	DestroyedCount int              `json:"destroyed_count"`
	Entities       []entitySnapshot `json:"entities"`
}

type entitySnapshot struct {
	ID       string          `json:"id"`
	Priority int             `json:"priority"`
	Fields   []fieldSnapshot `json:"fields"`
}

type fieldSnapshot struct {
	ID            string `json:"id"`
	Value         int64  `json:"value"`
	Changed       bool   `json:"changed"`
	SentFrame     uint64 `json:"sent_frame"`
	WriteRevision uint64 `json:"write_revision"`
	SentRevision  uint64 `json:"sent_revision"`
}

// FieldDeltaReplicator owns entity registrations, per-field pending values,
// frame packing order and acknowledgement baselines.
type FieldDeltaReplicator struct {
	cfg DeltaConfig
	mu  sync.Mutex

	entities       map[string]*entityState
	entityOrder    []string
	lastFrame      uint64
	framesPacked   int
	bytesPacked    int
	destroyedCount int
}

// NewFieldDeltaReplicator builds an empty replicator with the given budget.
func NewFieldDeltaReplicator(cfg DeltaConfig) *FieldDeltaReplicator {
	return &FieldDeltaReplicator{
		cfg:      cfg,
		entities: make(map[string]*entityState),
	}
}

// Config returns the limits the replicator was built with.
func (r *FieldDeltaReplicator) Config() DeltaConfig {
	return r.cfg
}

func validIdentifier(id string) bool {
	return strings.TrimSpace(id) != ""
}

// RegisterEntity registers one entity with its priority and its fields in
// packing order. Repeating the same entity is rejected.
func (r *FieldDeltaReplicator) RegisterEntity(entityID string, priority int, fieldIDs []string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if !validIdentifier(entityID) || len(fieldIDs) == 0 {
		return ErrInvalidRequest
	}

	seenFields := make(map[string]struct{}, len(fieldIDs))
	for _, fieldID := range fieldIDs {
		if !validIdentifier(fieldID) {
			return ErrInvalidRequest
		}
		if _, exists := seenFields[fieldID]; exists {
			return ErrInvalidRequest
		}
		seenFields[fieldID] = struct{}{}
	}

	if _, exists := r.entities[entityID]; exists {
		return ErrEntityExists
	}
	if len(fieldIDs) > r.cfg.MaxFieldsPerEntity {
		return ErrFieldBudget
	}

	entity := &entityState{
		id:       entityID,
		priority: priority,
		fields:   make([]*fieldState, 0, len(fieldIDs)),
		byField:  make(map[string]*fieldState, len(fieldIDs)),
	}
	for _, fieldID := range fieldIDs {
		field := &fieldState{id: fieldID}
		entity.fields = append(entity.fields, field)
		entity.byField[fieldID] = field
	}

	r.entities[entityID] = entity
	r.entityOrder = append(r.entityOrder, entityID)
	return nil
}

// Write sets the latest value of one field and marks it as changed in the same
// locked step.
func (r *FieldDeltaReplicator) Write(entityID, fieldID string, value int64) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if !validIdentifier(entityID) || !validIdentifier(fieldID) {
		return ErrInvalidRequest
	}
	entity, exists := r.entities[entityID]
	if !exists {
		return ErrEntityUnknown
	}
	field, exists := entity.byField[fieldID]
	if !exists {
		return ErrFieldUnknown
	}

	field.value = value
	field.changed = true
	field.writeRevision++
	return nil
}

// PackFrame packs changed fields into one frame honouring the byte budget.
func (r *FieldDeltaReplicator) PackFrame(frame uint64) (DeltaFrame, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if frame <= r.lastFrame {
		return DeltaFrame{}, ErrFrameOrder
	}

	orderedEntities := make([]*entityState, 0, len(r.entities))
	for _, entity := range r.entities {
		orderedEntities = append(orderedEntities, entity)
	}
	sort.Slice(orderedEntities, func(i, j int) bool {
		left := orderedEntities[i]
		right := orderedEntities[j]
		if left.priority != right.priority {
			return left.priority < right.priority
		}
		return left.id < right.id
	})

	result := DeltaFrame{Frame: frame}
	usedBytes := 0
	budgetLimited := r.cfg.FrameBudget > 0

	for _, entity := range orderedEntities {
		changedFields := make([]*fieldState, 0, len(entity.fields))
		for _, field := range entity.fields {
			if field.changed {
				changedFields = append(changedFields, field)
			}
		}
		if len(changedFields) == 0 {
			continue
		}

		packedFields := make([]*fieldState, 0, len(changedFields))
		entityBytes := 0
		for _, field := range changedFields {
			fieldCost := r.cfg.FieldCost
			if len(packedFields) == 0 {
				fieldCost += r.cfg.EntityCost
			}
			if budgetLimited && usedBytes+entityBytes+fieldCost > r.cfg.FrameBudget {
				if len(packedFields) == 0 {
					result.Skipped++
				}
				break
			}

			packedFields = append(packedFields, field)
			entityBytes += fieldCost
		}

		if len(packedFields) == 0 {
			continue
		}

		entry := DeltaEntity{
			EntityID: entity.id,
			Priority: entity.priority,
			Fields:   make([]FieldValue, 0, len(packedFields)),
		}
		for _, field := range packedFields {
			field.sentFrame = frame
			field.sentRevision = field.writeRevision
			entry.Fields = append(entry.Fields, FieldValue{
				EntityID:  entity.id,
				FieldID:   field.id,
				Value:     field.value,
				SentFrame: frame,
			})
		}

		result.Entries = append(result.Entries, entry)
		result.Bytes += entityBytes
		usedBytes += entityBytes
	}

	r.lastFrame = frame
	r.framesPacked++
	r.bytesPacked += result.Bytes
	return result, nil
}

// Acknowledge clears the changed marks confirmed by a receiver baseline.
func (r *FieldDeltaReplicator) Acknowledge(entityID string, baseline uint64) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if !validIdentifier(entityID) {
		return ErrInvalidRequest
	}
	entity, exists := r.entities[entityID]
	if !exists {
		return ErrEntityUnknown
	}
	if baseline > r.lastFrame {
		return ErrAckUnknown
	}

	for _, field := range entity.fields {
		if !field.changed || field.sentFrame == 0 || field.sentFrame > baseline {
			continue
		}
		if field.sentRevision != field.writeRevision {
			continue
		}
		field.changed = false
	}
	return nil
}

// DestroyEntity removes one entity and drops all of its changed fields.
func (r *FieldDeltaReplicator) DestroyEntity(entityID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if !validIdentifier(entityID) {
		return ErrInvalidRequest
	}
	if _, exists := r.entities[entityID]; !exists {
		return ErrEntityUnknown
	}

	delete(r.entities, entityID)
	for index, orderedID := range r.entityOrder {
		if orderedID == entityID {
			r.entityOrder = append(r.entityOrder[:index], r.entityOrder[index+1:]...)
			break
		}
	}
	r.destroyedCount++
	return nil
}

// PendingFields returns the changed fields of one entity in registration order.
func (r *FieldDeltaReplicator) PendingFields(entityID string) ([]FieldValue, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if !validIdentifier(entityID) {
		return nil, ErrInvalidRequest
	}
	entity, exists := r.entities[entityID]
	if !exists {
		return nil, ErrEntityUnknown
	}

	pending := make([]FieldValue, 0, len(entity.fields))
	for _, field := range entity.fields {
		if !field.changed {
			continue
		}
		pending = append(pending, FieldValue{
			EntityID:  entity.id,
			FieldID:   field.id,
			Value:     field.value,
			SentFrame: field.sentFrame,
		})
	}
	return pending, nil
}

// Stats reports entity, field, pending and acknowledgement counters.
func (r *FieldDeltaReplicator) Stats() DeltaStats {
	r.mu.Lock()
	defer r.mu.Unlock()

	stats := DeltaStats{
		Entities:    len(r.entities),
		Destroyed:   r.destroyedCount,
		Frames:      r.framesPacked,
		BytesPacked: r.bytesPacked,
	}
	for _, entity := range r.entities {
		stats.Fields += len(entity.fields)
		for _, field := range entity.fields {
			if !field.changed {
				continue
			}
			stats.Pending++
			if field.sentFrame != 0 {
				stats.AwaitingAck++
			}
		}
	}
	return stats
}

// Snapshot exports registrations, field values, changed marks and send state.
func (r *FieldDeltaReplicator) Snapshot() ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	snapshot := snapshotData{
		Magic:          snapshotMagic,
		Version:        snapshotVersion,
		LastFrame:      r.lastFrame,
		FramesPacked:   r.framesPacked,
		BytesPacked:    r.bytesPacked,
		DestroyedCount: r.destroyedCount,
		Entities:       make([]entitySnapshot, 0, len(r.entityOrder)),
	}

	for _, entityID := range r.entityOrder {
		entity := r.entities[entityID]
		entitySnapshot := entitySnapshot{
			ID:       entity.id,
			Priority: entity.priority,
			Fields:   make([]fieldSnapshot, 0, len(entity.fields)),
		}
		for _, field := range entity.fields {
			entitySnapshot.Fields = append(entitySnapshot.Fields, fieldSnapshot{
				ID:            field.id,
				Value:         field.value,
				Changed:       field.changed,
				SentFrame:     field.sentFrame,
				WriteRevision: field.writeRevision,
				SentRevision:  field.sentRevision,
			})
		}
		snapshot.Entities = append(snapshot.Entities, entitySnapshot)
	}

	return json.Marshal(snapshot)
}

// Restore replaces the whole replicator state from a snapshot.
func (r *FieldDeltaReplicator) Restore(data []byte) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var snapshot snapshotData
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if snapshot.Magic != snapshotMagic || snapshot.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	if snapshot.FramesPacked < 0 || snapshot.BytesPacked < 0 || snapshot.DestroyedCount < 0 {
		return ErrBadSnapshot
	}

	entities := make(map[string]*entityState, len(snapshot.Entities))
	entityOrder := make([]string, 0, len(snapshot.Entities))
	for _, entityData := range snapshot.Entities {
		if !validIdentifier(entityData.ID) || len(entityData.Fields) == 0 {
			return ErrBadSnapshot
		}
		if _, exists := entities[entityData.ID]; exists {
			return ErrBadSnapshot
		}

		entity := &entityState{
			id:       entityData.ID,
			priority: entityData.Priority,
			fields:   make([]*fieldState, 0, len(entityData.Fields)),
			byField:  make(map[string]*fieldState, len(entityData.Fields)),
		}
		seenFields := make(map[string]struct{}, len(entityData.Fields))
		for _, fieldData := range entityData.Fields {
			if !validIdentifier(fieldData.ID) {
				return ErrBadSnapshot
			}
			if _, exists := seenFields[fieldData.ID]; exists {
				return ErrBadSnapshot
			}
			seenFields[fieldData.ID] = struct{}{}

			field := &fieldState{
				id:            fieldData.ID,
				value:         fieldData.Value,
				changed:       fieldData.Changed,
				sentFrame:     fieldData.SentFrame,
				writeRevision: fieldData.WriteRevision,
				sentRevision:  fieldData.SentRevision,
			}
			entity.fields = append(entity.fields, field)
			entity.byField[field.id] = field
		}

		entities[entity.id] = entity
		entityOrder = append(entityOrder, entity.id)
	}

	r.entities = entities
	r.entityOrder = entityOrder
	r.lastFrame = snapshot.LastFrame
	r.framesPacked = snapshot.FramesPacked
	r.bytesPacked = snapshot.BytesPacked
	r.destroyedCount = snapshot.DestroyedCount
	return nil
}
