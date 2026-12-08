package task

import (
	"encoding/json"
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering consumables, settling units and restoring
// snapshots.
var (
	ErrInvalidRequest     = errors.New("invalid request")
	ErrInvalidFrame       = errors.New("invalid frame")
	ErrFrameRegression    = errors.New("frame cannot move backwards")
	ErrConsumableExists   = errors.New("consumable already registered")
	ErrConsumableNotFound = errors.New("consumable not found")
	ErrUnitBudget         = errors.New("units per use budget exhausted")
	ErrOrderViolation     = errors.New("submission sequence is out of order")
	ErrRequestConflict    = errors.New("request identifier reused with another payload")
	ErrCooling            = errors.New("consumable is still cooling")
	ErrBadSnapshot        = errors.New("malformed consumable snapshot")
)

// UnitOutcome is the settlement result of one unit inside one use request.
type UnitOutcome string

// Per-unit settlement outcomes.
const (
	UnitApplied  UnitOutcome = "applied"
	UnitRefused  UnitOutcome = "refused"
	UnitReturned UnitOutcome = "returned"
)

// ConsumableConfig carries the per-use unit bound, the effect stack bound and
// the cooldown frames advanced by every settled unit.
type ConsumableConfig struct {
	MaxUnitsPerUse        int
	MaxEffectStacks       int
	CooldownFramesPerUnit int
}

// UnitRecord is the settlement record of one unit.
type UnitRecord struct {
	Index         int
	Outcome       UnitOutcome
	StacksAfter   int
	CooldownUntil int
}

// UseResult is the immutable result of one use request.
type UseResult struct {
	RequestID    string
	ConsumableID string
	EffectID     string
	Requested    int
	Applied      int
	Returned     int
	Refused      int
	Interrupted  bool
	StacksAfter  int
	Units        []UnitRecord
}

// ConsumableStats reports the settlement totals of the arbiter.
type ConsumableStats struct {
	Requests int
	Applied  int
	Returned int
	Refused  int
	Replays  int
	Stacks   int
}

const (
	snapshotMagic   = "gsb/batch66-go-game-dev-07/consumable-batch-arbiter"
	snapshotVersion = 1
)

// ConsumableBatchArbiter owns consumables, effect stacks, per-consumable
// cooldowns and the settled use requests.
type ConsumableBatchArbiter struct {
	mu sync.Mutex

	cfg ConsumableConfig

	frame int

	consumables map[string]string // consumableID -> effectID
	stacks      map[string]int    // effectID -> current stack count
	cooldown    map[string]int    // consumableID -> cooldown deadline frame
	immune      map[string]bool   // effectID -> immune marker

	results map[string]UseResult // requestID -> immutable first adjudication

	// Sequence watermark of the most recently settled request in seqFrame.
	seqValid bool
	seqFrame int
	seqSeq   int64

	stats ConsumableStats
}

// NewConsumableBatchArbiter builds an empty arbiter with the given bounds.
func NewConsumableBatchArbiter(cfg ConsumableConfig) *ConsumableBatchArbiter {
	return &ConsumableBatchArbiter{
		cfg:         cfg,
		consumables: make(map[string]string),
		stacks:      make(map[string]int),
		cooldown:    make(map[string]int),
		immune:      make(map[string]bool),
		results:     make(map[string]UseResult),
	}
}

// Config returns the bounds the arbiter was built with.
func (a *ConsumableBatchArbiter) Config() ConsumableConfig {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cfg
}

// SetFrame moves the deterministic frame counter. The frame cannot move
// backwards.
func (a *ConsumableBatchArbiter) SetFrame(frame int) error {
	if frame < 0 {
		return ErrInvalidFrame
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if frame < a.frame {
		return ErrFrameRegression
	}
	a.frame = frame
	return nil
}

// Frame returns the current frame counter.
func (a *ConsumableBatchArbiter) Frame() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.frame
}

// RegisterConsumable binds one consumable to one effect.
func (a *ConsumableBatchArbiter) RegisterConsumable(consumableID, effectID string) error {
	if consumableID == "" || effectID == "" {
		return ErrInvalidRequest
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if _, exists := a.consumables[consumableID]; exists {
		return ErrConsumableExists
	}
	a.consumables[consumableID] = effectID
	return nil
}

// SetImmune marks one effect as immune or clears the marker.
func (a *ConsumableBatchArbiter) SetImmune(effectID string, immune bool) error {
	if effectID == "" {
		return ErrInvalidRequest
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if immune {
		a.immune[effectID] = true
	} else {
		delete(a.immune, effectID)
	}
	return nil
}

// Use settles one use request unit by unit in submission order.
func (a *ConsumableBatchArbiter) Use(requestID, consumableID string, count int, seq int64) (UseResult, error) {
	if requestID == "" || consumableID == "" {
		return UseResult{}, ErrInvalidRequest
	}
	if count <= 0 {
		return UseResult{}, ErrInvalidRequest
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	if count > a.cfg.MaxUnitsPerUse {
		return UseResult{}, ErrUnitBudget
	}

	effectID, known := a.consumables[consumableID]
	if !known {
		return UseResult{}, ErrConsumableNotFound
	}

	// A request identifier is adjudicated at most once. A matching repeat is
	// a replay of the first result; a changed payload is a conflict.
	if first, settled := a.results[requestID]; settled {
		if first.ConsumableID != consumableID || first.Requested != count {
			return UseResult{}, ErrRequestConflict
		}
		a.stats.Replays++
		return cloneUseResult(first), nil
	}

	// Sequences must be strictly increasing among settled requests of the
	// current frame; the watermark restarts when the frame changes.
	if a.seqValid && a.seqFrame == a.frame && seq <= a.seqSeq {
		return UseResult{}, ErrOrderViolation
	}

	// The deadline frame itself is open for use; only strictly earlier
	// frames are still cooling.
	if a.frame < a.cooldown[consumableID] {
		return UseResult{}, ErrCooling
	}

	result := UseResult{
		RequestID:    requestID,
		ConsumableID: consumableID,
		EffectID:     effectID,
		Requested:    count,
		Units:        make([]UnitRecord, 0, count),
	}

	// A batch chains cooldown advances from the current frame so that units
	// settled in one request push the deadline by count*perUnit frames.
	deadline := a.frame
	for position := 1; position <= count; position++ {
		if a.immune[effectID] {
			// The immunity-hit unit is rejected; it and every later unit are
			// returned untouched.
			result.Refused++
			result.Returned += count - position
			result.Interrupted = true
			break
		}
		if a.stacks[effectID] >= a.cfg.MaxEffectStacks {
			// The first unit that no longer fits and all following units are
			// returned as-is and the request is marked interrupted.
			result.Returned += count - position + 1
			result.Interrupted = true
			break
		}

		// Stack write and cooldown write happen in the same locked step, so
		// no observer can ever see a consumed unit without its layer.
		a.stacks[effectID]++
		deadline += a.cfg.CooldownFramesPerUnit
		a.cooldown[consumableID] = deadline

		result.Applied++
		result.Units = append(result.Units, UnitRecord{
			Index:         result.Applied,
			Outcome:       UnitApplied,
			StacksAfter:   a.stacks[effectID],
			CooldownUntil: deadline,
		})
	}
	result.StacksAfter = a.stacks[effectID]

	// Publish the immutable adjudication and advance the sequence watermark.
	a.results[requestID] = cloneUseResult(result)
	a.seqValid = true
	a.seqFrame = a.frame
	a.seqSeq = seq

	a.stats.Requests++
	a.stats.Applied += result.Applied
	a.stats.Returned += result.Returned
	a.stats.Refused += result.Refused
	a.stats.Stacks += result.Applied

	return cloneUseResult(result), nil
}

// Result returns one settled request by identifier.
func (a *ConsumableBatchArbiter) Result(requestID string) (UseResult, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	result, found := a.results[requestID]
	if !found {
		return UseResult{}, false
	}
	return cloneUseResult(result), true
}

// Stacks returns the current stack count of one effect.
func (a *ConsumableBatchArbiter) Stacks(effectID string) int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.stacks[effectID]
}

// CooldownUntil returns the cooldown frame of one consumable.
func (a *ConsumableBatchArbiter) CooldownUntil(consumableID string) int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cooldown[consumableID]
}

// Stats reports request, unit, replay and stack totals.
func (a *ConsumableBatchArbiter) Stats() ConsumableStats {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.stats
}

type snapshotPayload struct {
	Magic       string               `json:"magic"`
	Version     int                  `json:"version"`
	Config      ConsumableConfig     `json:"config"`
	Frame       int                  `json:"frame"`
	Consumables map[string]string    `json:"consumables"`
	Stacks      map[string]int       `json:"stacks"`
	Cooldowns   map[string]int       `json:"cooldowns"`
	Immune      map[string]bool      `json:"immune"`
	Results     map[string]UseResult `json:"results"`
	Stats       ConsumableStats      `json:"stats"`
	SeqValid    bool                 `json:"seq_valid"`
	SeqFrame    int                  `json:"seq_frame"`
	SeqSeq      int64                `json:"seq_seq"`
}

// Snapshot exports frame, effect stacks, cooldowns, immunity markers, settled
// results and the submission sequence watermark.
func (a *ConsumableBatchArbiter) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	payload := snapshotPayload{
		Magic:       snapshotMagic,
		Version:     snapshotVersion,
		Config:      a.cfg,
		Frame:       a.frame,
		Consumables: make(map[string]string, len(a.consumables)),
		Stacks:      make(map[string]int, len(a.stacks)),
		Cooldowns:   make(map[string]int, len(a.cooldown)),
		Immune:      make(map[string]bool, len(a.immune)),
		Results:     make(map[string]UseResult, len(a.results)),
		Stats:       a.stats,
		SeqValid:    a.seqValid,
		SeqFrame:    a.seqFrame,
		SeqSeq:      a.seqSeq,
	}
	for consumableID, effectID := range a.consumables {
		payload.Consumables[consumableID] = effectID
	}
	for effectID, stacks := range a.stacks {
		payload.Stacks[effectID] = stacks
	}
	for consumableID, until := range a.cooldown {
		payload.Cooldowns[consumableID] = until
	}
	for effectID, immune := range a.immune {
		payload.Immune[effectID] = immune
	}
	for requestID, result := range a.results {
		payload.Results[requestID] = cloneUseResult(result)
	}

	data, err := json.Marshal(payload)
	if err != nil {
		return nil, errNotImplemented
	}
	return data, nil
}

// Restore replaces the whole arbiter state from a snapshot. Any empty or
// unrecognized payload is rejected before the current state is touched.
func (a *ConsumableBatchArbiter) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrBadSnapshot
	}
	if payload.Magic != snapshotMagic || payload.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	if payload.Frame < 0 || payload.SeqFrame < 0 {
		return ErrBadSnapshot
	}

	if payload.Consumables == nil {
		payload.Consumables = make(map[string]string)
	}
	if payload.Stacks == nil {
		payload.Stacks = make(map[string]int)
	}
	if payload.Cooldowns == nil {
		payload.Cooldowns = make(map[string]int)
	}
	if payload.Immune == nil {
		payload.Immune = make(map[string]bool)
	}
	if payload.Results == nil {
		payload.Results = make(map[string]UseResult)
	}
	for requestID, result := range payload.Results {
		if result.RequestID == "" {
			result.RequestID = requestID
			payload.Results[requestID] = result
		}
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	a.cfg = payload.Config
	a.frame = payload.Frame
	a.consumables = payload.Consumables
	a.stacks = payload.Stacks
	a.cooldown = payload.Cooldowns
	a.immune = payload.Immune
	a.results = payload.Results
	a.stats = payload.Stats
	a.stats.Stacks = 0
	for _, stacks := range a.stacks {
		a.stats.Stacks += stacks
	}
	a.seqValid = payload.SeqValid
	a.seqFrame = payload.SeqFrame
	a.seqSeq = payload.SeqSeq

	return nil
}

// cloneUseResult returns a copy of a result with an independent unit record
// slice so stored adjudications cannot be mutated through a returned value.
func cloneUseResult(result UseResult) UseResult {
	cloned := result
	if result.Units != nil {
		cloned.Units = append(make([]UnitRecord, 0, len(result.Units)), result.Units...)
	}
	return cloned
}
