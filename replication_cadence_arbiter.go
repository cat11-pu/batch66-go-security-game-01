package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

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

const (
	cadenceSnapshotFormat  = "gsb/batch66-go-game-dev-15/replication-cadence-arbiter"
	cadenceSnapshotVersion = 1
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

type cadenceClass struct {
	id       string
	interval int
	priority int
	tier     int
}

type cadenceEntity struct {
	id        string
	classID   string
	phase     int
	nextDue   int
	deferred  bool
	hasSwitch bool
	switchTo  string
	switchAt  int
}

// ReplicationCadenceArbiter owns the class table, the entity phases and the
// per-frame bandwidth budget.
type ReplicationCadenceArbiter struct {
	cfg CadenceConfig
	mu  sync.Mutex

	classes  map[string]*cadenceClass
	entities map[string]*cadenceEntity
	deferred map[string]struct{}

	lastFrame int
	hasFrame  bool
	stats     CadenceStats
}

type cadenceSnapshot struct {
	Format    string           `json:"format"`
	Version   int              `json:"version"`
	Config    CadenceConfig    `json:"config"`
	Classes   []snapshotClass  `json:"classes"`
	Entities  []snapshotEntity `json:"entities"`
	Pending   []string         `json:"pending"`
	LastFrame int              `json:"last_frame"`
	HasFrame  bool             `json:"has_frame"`
	Stats     CadenceStats     `json:"stats"`
}

type snapshotClass struct {
	ClassID  string `json:"class_id"`
	Interval int    `json:"interval"`
	Priority int    `json:"priority"`
	Tier     int    `json:"tier"`
}

type snapshotEntity struct {
	EntityID  string `json:"entity_id"`
	ClassID   string `json:"class_id"`
	Phase     int    `json:"phase"`
	NextDue   int    `json:"next_due"`
	Deferred  bool   `json:"deferred"`
	HasSwitch bool   `json:"has_switch"`
	SwitchTo  string `json:"switch_to,omitempty"`
	SwitchAt  int    `json:"switch_at,omitempty"`
}

// NewReplicationCadenceArbiter builds an empty arbiter with the given bounds.
func NewReplicationCadenceArbiter(cfg CadenceConfig) *ReplicationCadenceArbiter {
	return &ReplicationCadenceArbiter{
		cfg:      cfg,
		classes:  make(map[string]*cadenceClass),
		entities: make(map[string]*cadenceEntity),
		deferred: make(map[string]struct{}),
	}
}

// Config returns the bounds the arbiter was built with.
func (a *ReplicationCadenceArbiter) Config() CadenceConfig {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cfg
}

// RegisterClass adds one replication class.
func (a *ReplicationCadenceArbiter) RegisterClass(spec ClassSpec) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if !validCadenceConfig(a.cfg) {
		return a.rejectLocked(ErrInvalidConfig)
	}
	if strings.TrimSpace(spec.ClassID) == "" {
		return a.rejectLocked(ErrInvalidRequest)
	}
	if spec.Interval < a.cfg.MinInterval || spec.Interval > a.cfg.MaxInterval {
		return a.rejectLocked(ErrInvalidRequest)
	}
	if spec.Priority < 0 {
		return a.rejectLocked(ErrInvalidRequest)
	}
	if _, exists := a.classes[spec.ClassID]; exists {
		return a.rejectLocked(ErrClassExists)
	}

	a.classes[spec.ClassID] = &cadenceClass{
		id:       spec.ClassID,
		interval: spec.Interval,
		priority: spec.Priority,
	}
	return nil
}

// RegisterEntity adds one entity and derives its phase from its identifier.
func (a *ReplicationCadenceArbiter) RegisterEntity(spec EntitySpec, frame int) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if strings.TrimSpace(spec.EntityID) == "" {
		return a.rejectLocked(ErrInvalidRequest)
	}
	class, exists := a.classes[spec.ClassID]
	if !exists {
		return a.rejectLocked(ErrClassNotFound)
	}
	if frame < 0 {
		return a.rejectLocked(ErrInvalidRequest)
	}
	if _, exists := a.entities[spec.EntityID]; exists {
		return a.rejectLocked(ErrEntityExists)
	}

	interval := effectiveInterval(a.cfg, class)
	entity := &cadenceEntity{
		id:      spec.EntityID,
		classID: class.id,
		phase:   derivePhase(spec.EntityID, interval),
	}
	entity.nextDue = firstFrameAtOrAfter(frame, entity.phase, interval)
	a.entities[spec.EntityID] = entity
	return nil
}

// SwitchClass schedules a class change at the next cycle boundary.
func (a *ReplicationCadenceArbiter) SwitchClass(entityID, classID string, frame int) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if frame < 0 {
		return a.rejectLocked(ErrInvalidRequest)
	}
	entity, exists := a.entities[entityID]
	if !exists {
		return a.rejectLocked(ErrEntityNotFound)
	}
	target, exists := a.classes[classID]
	if !exists {
		return a.rejectLocked(ErrClassNotFound)
	}

	if entity.classID == target.id {
		entity.hasSwitch = false
		entity.switchTo = ""
		entity.switchAt = 0
		return nil
	}
	if entity.hasSwitch && entity.switchTo == target.id {
		return nil
	}

	current := a.classes[entity.classID]
	interval := effectiveInterval(a.cfg, current)
	entity.hasSwitch = true
	entity.switchTo = target.id
	entity.switchAt = firstFrameStrictlyAfter(frame, entity.phase, interval)
	return nil
}

// PhaseOf returns the current phase offset of one entity.
func (a *ReplicationCadenceArbiter) PhaseOf(entityID string) (int, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	entity, exists := a.entities[entityID]
	if !exists {
		return 0, ErrEntityNotFound
	}
	return entity.phase, nil
}

// NextDue returns the next frame on which one entity is due.
func (a *ReplicationCadenceArbiter) NextDue(entityID string) (int, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	entity, exists := a.entities[entityID]
	if !exists {
		return 0, ErrEntityNotFound
	}
	return entity.nextDue, nil
}

// KeyEvent sends one entity immediately and resets its phase.
func (a *ReplicationCadenceArbiter) KeyEvent(entityID string, frame int) (SyncItem, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if frame < 0 {
		return SyncItem{}, a.rejectLocked(ErrInvalidRequest)
	}
	entity, exists := a.entities[entityID]
	if !exists {
		return SyncItem{}, a.rejectLocked(ErrEntityNotFound)
	}
	if a.hasFrame && frame < a.lastFrame {
		return SyncItem{}, a.rejectLocked(ErrFrameOrder)
	}

	a.applyDueSwitchesLocked(frame)

	current := a.classes[entity.classID]
	interval := effectiveInterval(a.cfg, current)

	item := SyncItem{
		EntityID:  entity.id,
		ClassID:   current.id,
		Frame:     frame,
		Immediate: true,
	}

	entity.phase = positiveMod(frame, interval)
	entity.nextDue = firstFrameStrictlyAfter(frame, entity.phase, interval)
	entity.deferred = false
	delete(a.deferred, entity.id)

	a.lastFrame = frame
	a.hasFrame = true
	a.stats.Immediate++
	return item, nil
}

// Tick sends every entity whose phase is due within the bandwidth budget.
func (a *ReplicationCadenceArbiter) Tick(frame int) (SyncBatch, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if !validCadenceConfig(a.cfg) {
		return SyncBatch{}, a.rejectLocked(ErrInvalidConfig)
	}
	if frame < 0 {
		return SyncBatch{}, a.rejectLocked(ErrInvalidRequest)
	}
	if a.hasFrame && frame < a.lastFrame {
		return SyncBatch{}, a.rejectLocked(ErrFrameOrder)
	}

	a.applyDueSwitchesLocked(frame)

	// Deferred entities are retransmitted before freshly due entities. Their
	// retry phase is still scheduled on a later cadence boundary, so this does
	// not cause a second send in the same phase.
	retries := make([]*cadenceEntity, 0)
	fresh := make([]*cadenceEntity, 0)
	for _, entity := range a.entities {
		if entity.nextDue > frame {
			continue
		}
		if entity.deferred {
			retries = append(retries, entity)
		} else {
			fresh = append(fresh, entity)
		}
	}
	a.sortCandidatesLocked(retries)
	a.sortCandidatesLocked(fresh)

	batch := SyncBatch{
		Frame:      frame,
		Sent:       make([]SyncItem, 0, minInt(a.cfg.MaxPerFrame, len(retries)+len(fresh))),
		Deferred:   make([]string, 0),
		Downgraded: make([]string, 0),
	}

	selected := make(map[*cadenceEntity]struct{}, a.cfg.MaxPerFrame)
	if len(retries) >= a.cfg.MaxPerFrame {
		for index := 0; index < a.cfg.MaxPerFrame; index++ {
			selected[retries[index]] = struct{}{}
		}
	} else {
		for _, entity := range retries {
			selected[entity] = struct{}{}
		}
		remaining := a.cfg.MaxPerFrame - len(retries)
		for index := 0; index < remaining && index < len(fresh); index++ {
			selected[fresh[index]] = struct{}{}
		}
	}

	winners := make([]*cadenceEntity, 0, len(selected))
	for entity := range selected {
		winners = append(winners, entity)
	}
	a.sortCandidatesLocked(winners)

	excess := make([]*cadenceEntity, 0)
	for _, entity := range winners {
		class := a.classes[entity.classID]
		batch.Sent = append(batch.Sent, SyncItem{
			EntityID: entity.id,
			ClassID:  class.id,
			Frame:    frame,
		})
		entity.deferred = false
		delete(a.deferred, entity.id)
		entity.nextDue = firstFrameStrictlyAfter(frame, entity.phase, effectiveInterval(a.cfg, class))
		a.stats.Sent++
	}
	for _, entity := range retries {
		if _, ok := selected[entity]; !ok {
			excess = append(excess, entity)
		}
	}
	for _, entity := range fresh {
		if _, ok := selected[entity]; !ok {
			excess = append(excess, entity)
		}
	}

	downgradeClasses := make(map[string]struct{})
	for _, entity := range excess {
		entity.deferred = true
		a.deferred[entity.id] = struct{}{}
		downgradeClasses[entity.classID] = struct{}{}
		batch.Deferred = append(batch.Deferred, entity.id)
	}
	sort.Strings(batch.Deferred)

	classIDs := make([]string, 0, len(downgradeClasses))
	for classID := range downgradeClasses {
		classIDs = append(classIDs, classID)
	}
	sort.Strings(classIDs)

	for _, classID := range classIDs {
		class := a.classes[classID]
		changed := false
		if class.tier < a.cfg.TierCount {
			class.tier++
			changed = true
			batch.Downgraded = append(batch.Downgraded, class.id)
			a.stats.Downgrades++
		}

		if changed {
			// The whole class moves to its new cadence. Deferred entities get a
			// fresh identifier-derived phase so retries spread out instead of
			// permanently colliding. Entities that are already on a future
			// boundary keep their phase and are never pulled forward.
			for _, entity := range a.entities {
				if entity.classID != class.id {
					continue
				}
				interval := effectiveInterval(a.cfg, class)
				if entity.deferred {
					entity.phase = derivePhase(entity.id, interval)
					entity.nextDue = firstFrameStrictlyAfter(frame, entity.phase, interval)
					continue
				}
				entity.nextDue = firstFrameAtOrAfter(entity.nextDue, entity.phase, interval)
			}
			continue
		}

		// The class is already at its tier ceiling. The deferred entities still
		// have to move to their next cadence boundary rather than being retried
		// within the current phase.
		for _, entity := range excess {
			if entity.classID != class.id {
				continue
			}
			interval := effectiveInterval(a.cfg, class)
			entity.phase = derivePhase(entity.id, interval)
			entity.nextDue = firstFrameStrictlyAfter(frame, entity.phase, interval)
		}
	}

	a.lastFrame = frame
	a.hasFrame = true
	a.stats.Ticks++
	return batch, nil
}

// Pending returns the entity identifiers deferred by the latest tick.
func (a *ReplicationCadenceArbiter) Pending() []string {
	a.mu.Lock()
	defer a.mu.Unlock()

	pending := make([]string, 0, len(a.deferred))
	for entityID := range a.deferred {
		pending = append(pending, entityID)
	}
	sort.Strings(pending)
	return pending
}

// Stats reports cadence counters.
func (a *ReplicationCadenceArbiter) Stats() CadenceStats {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.statsLocked()
}

// Snapshot exports classes, entities, phases, tiers and counters.
func (a *ReplicationCadenceArbiter) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	classes := make([]snapshotClass, 0, len(a.classes))
	for _, class := range a.classes {
		classes = append(classes, snapshotClass{
			ClassID:  class.id,
			Interval: class.interval,
			Priority: class.priority,
			Tier:     class.tier,
		})
	}
	sort.Slice(classes, func(i, j int) bool { return classes[i].ClassID < classes[j].ClassID })

	entities := make([]snapshotEntity, 0, len(a.entities))
	for _, entity := range a.entities {
		entities = append(entities, snapshotEntity{
			EntityID:  entity.id,
			ClassID:   entity.classID,
			Phase:     entity.phase,
			NextDue:   entity.nextDue,
			Deferred:  entity.deferred,
			HasSwitch: entity.hasSwitch,
			SwitchTo:  entity.switchTo,
			SwitchAt:  entity.switchAt,
		})
	}
	sort.Slice(entities, func(i, j int) bool { return entities[i].EntityID < entities[j].EntityID })

	pending := make([]string, 0, len(a.deferred))
	for entityID := range a.deferred {
		pending = append(pending, entityID)
	}
	sort.Strings(pending)

	snapshot := cadenceSnapshot{
		Format:    cadenceSnapshotFormat,
		Version:   cadenceSnapshotVersion,
		Config:    a.cfg,
		Classes:   classes,
		Entities:  entities,
		Pending:   pending,
		LastFrame: a.lastFrame,
		HasFrame:  a.hasFrame,
		Stats:     a.statsLocked(),
	}
	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the whole arbiter state from a snapshot.
func (a *ReplicationCadenceArbiter) Restore(data []byte) error {
	snapshot, err := decodeCadenceSnapshot(data)
	if err != nil {
		return err
	}

	classes := make(map[string]*cadenceClass, len(snapshot.Classes))
	for _, saved := range snapshot.Classes {
		classes[saved.ClassID] = &cadenceClass{
			id:       saved.ClassID,
			interval: saved.Interval,
			priority: saved.Priority,
			tier:     saved.Tier,
		}
	}

	entities := make(map[string]*cadenceEntity, len(snapshot.Entities))
	for _, saved := range snapshot.Entities {
		entities[saved.EntityID] = &cadenceEntity{
			id:        saved.EntityID,
			classID:   saved.ClassID,
			phase:     saved.Phase,
			nextDue:   saved.NextDue,
			deferred:  saved.Deferred,
			hasSwitch: saved.HasSwitch,
			switchTo:  saved.SwitchTo,
			switchAt:  saved.SwitchAt,
		}
	}

	deferred := make(map[string]struct{}, len(snapshot.Pending))
	for _, entityID := range snapshot.Pending {
		deferred[entityID] = struct{}{}
	}

	snapshot.Stats.Deferred = len(deferred)

	a.mu.Lock()
	defer a.mu.Unlock()
	a.cfg = snapshot.Config
	a.classes = classes
	a.entities = entities
	a.deferred = deferred
	a.lastFrame = snapshot.LastFrame
	a.hasFrame = snapshot.HasFrame
	a.stats = snapshot.Stats
	return nil
}

func (a *ReplicationCadenceArbiter) applyDueSwitchesLocked(frame int) {
	for _, entity := range a.entities {
		if !entity.hasSwitch || entity.switchAt > frame {
			continue
		}
		target := a.classes[entity.switchTo]
		interval := effectiveInterval(a.cfg, target)
		boundary := entity.switchAt
		entity.classID = target.id
		entity.phase = positiveMod(boundary, interval)
		entity.nextDue = boundary
		entity.hasSwitch = false
		entity.switchTo = ""
		entity.switchAt = 0
	}
}

func (a *ReplicationCadenceArbiter) sortCandidatesLocked(entities []*cadenceEntity) {
	sort.Slice(entities, func(i, j int) bool {
		left := a.classes[entities[i].classID]
		right := a.classes[entities[j].classID]
		if left.priority != right.priority {
			return left.priority > right.priority
		}
		return entities[i].id < entities[j].id
	})
}

func (a *ReplicationCadenceArbiter) rejectLocked(err error) error {
	a.stats.Rejected++
	return err
}

func (a *ReplicationCadenceArbiter) statsLocked() CadenceStats {
	stats := a.stats
	stats.Deferred = len(a.deferred)
	return stats
}

func validCadenceConfig(cfg CadenceConfig) bool {
	return cfg.MaxPerFrame > 0 &&
		cfg.MinInterval > 0 &&
		cfg.MaxInterval > 0 &&
		cfg.TierCount > 0 &&
		cfg.MaxInterval >= cfg.MinInterval
}

func effectiveInterval(cfg CadenceConfig, class *cadenceClass) int {
	if class == nil || class.interval <= 0 {
		return 1
	}
	scaled := int64(class.interval) * int64(class.tier+1)
	if scaled > int64(cfg.MaxInterval) {
		return cfg.MaxInterval
	}
	if scaled < int64(cfg.MinInterval) {
		return cfg.MinInterval
	}
	return int(scaled)
}

func derivePhase(entityID string, interval int) int {
	if interval <= 0 {
		return 0
	}
	const (
		offset64 = uint64(14695981039346656037)
		prime64  = uint64(1099511628211)
	)
	hash := offset64
	for index := 0; index < len(entityID); index++ {
		hash ^= uint64(entityID[index])
		hash *= prime64
	}
	return int(hash % uint64(interval))
}

func firstFrameAtOrAfter(frame, phase, interval int) int {
	if interval <= 0 {
		return frame
	}
	remainder := positiveMod(frame, interval)
	delta := phase - remainder
	if delta < 0 {
		delta += interval
	}
	return frame + delta
}

func firstFrameStrictlyAfter(frame, phase, interval int) int {
	return firstFrameAtOrAfter(frame+1, phase, interval)
}

func positiveMod(value, modulus int) int {
	if modulus <= 0 {
		return 0
	}
	remainder := value % modulus
	if remainder < 0 {
		remainder += modulus
	}
	return remainder
}

func minInt(left, right int) int {
	if left < right {
		return left
	}
	return right
}

func decodeCadenceSnapshot(data []byte) (cadenceSnapshot, error) {
	var snapshot cadenceSnapshot
	if len(data) == 0 {
		return snapshot, ErrBadSnapshot
	}
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return snapshot, ErrBadSnapshot
	}
	if snapshot.Format != cadenceSnapshotFormat || snapshot.Version != cadenceSnapshotVersion {
		return snapshot, ErrBadSnapshot
	}
	if !validCadenceConfig(snapshot.Config) {
		return snapshot, ErrBadSnapshot
	}
	if snapshot.LastFrame < 0 {
		return snapshot, ErrBadSnapshot
	}

	classes := make(map[string]*cadenceClass, len(snapshot.Classes))
	for _, saved := range snapshot.Classes {
		if strings.TrimSpace(saved.ClassID) == "" {
			return snapshot, ErrBadSnapshot
		}
		if _, exists := classes[saved.ClassID]; exists {
			return snapshot, ErrBadSnapshot
		}
		if saved.Interval < snapshot.Config.MinInterval || saved.Interval > snapshot.Config.MaxInterval {
			return snapshot, ErrBadSnapshot
		}
		if saved.Priority < 0 || saved.Tier < 0 || saved.Tier > snapshot.Config.TierCount {
			return snapshot, ErrBadSnapshot
		}
		classes[saved.ClassID] = &cadenceClass{
			id:       saved.ClassID,
			interval: saved.Interval,
			priority: saved.Priority,
			tier:     saved.Tier,
		}
	}

	entities := make(map[string]*cadenceEntity, len(snapshot.Entities))
	for _, saved := range snapshot.Entities {
		if strings.TrimSpace(saved.EntityID) == "" {
			return snapshot, ErrBadSnapshot
		}
		if _, exists := entities[saved.EntityID]; exists {
			return snapshot, ErrBadSnapshot
		}
		class, ok := classes[saved.ClassID]
		if !ok {
			return snapshot, ErrBadSnapshot
		}
		interval := effectiveInterval(snapshot.Config, class)
		if saved.Phase < 0 || saved.Phase >= interval {
			return snapshot, ErrBadSnapshot
		}
		if saved.NextDue < 0 || !frameMatchesPhase(saved.NextDue, saved.Phase, interval) {
			return snapshot, ErrBadSnapshot
		}
		if saved.HasSwitch {
			target, ok := classes[saved.SwitchTo]
			if !ok || target.id == saved.ClassID {
				return snapshot, ErrBadSnapshot
			}
			if saved.SwitchAt < 0 {
				return snapshot, ErrBadSnapshot
			}
		} else if saved.SwitchTo != "" || saved.SwitchAt != 0 {
			return snapshot, ErrBadSnapshot
		}
		entities[saved.EntityID] = &cadenceEntity{
			id:        saved.EntityID,
			classID:   saved.ClassID,
			phase:     saved.Phase,
			nextDue:   saved.NextDue,
			deferred:  saved.Deferred,
			hasSwitch: saved.HasSwitch,
			switchTo:  saved.SwitchTo,
			switchAt:  saved.SwitchAt,
		}
	}

	deferred := make(map[string]struct{}, len(snapshot.Pending))
	for _, entityID := range snapshot.Pending {
		if entityID == "" {
			return snapshot, ErrBadSnapshot
		}
		if _, exists := deferred[entityID]; exists {
			return snapshot, ErrBadSnapshot
		}
		entity, ok := entities[entityID]
		if !ok || !entity.deferred {
			return snapshot, ErrBadSnapshot
		}
		deferred[entityID] = struct{}{}
	}
	for entityID, entity := range entities {
		if entity.deferred {
			if _, ok := deferred[entityID]; !ok {
				return snapshot, ErrBadSnapshot
			}
		}
	}

	stats := snapshot.Stats
	if stats.Ticks < 0 || stats.Sent < 0 || stats.Immediate < 0 ||
		stats.Deferred < 0 || stats.Downgrades < 0 || stats.Rejected < 0 {
		return snapshot, ErrBadSnapshot
	}
	if stats.Deferred != len(deferred) {
		return snapshot, ErrBadSnapshot
	}
	snapshot.Stats = stats
	return snapshot, nil
}

func frameMatchesPhase(frame, phase, interval int) bool {
	if interval <= 0 {
		return false
	}
	return positiveMod(frame, interval) == phase
}
