package task

import "errors"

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

// ConsumableBatchArbiter owns consumables, effect stacks, per-consumable
// cooldowns and the settled use requests.
type ConsumableBatchArbiter struct {
	cfg ConsumableConfig
}

// NewConsumableBatchArbiter builds an empty arbiter with the given bounds.
func NewConsumableBatchArbiter(cfg ConsumableConfig) *ConsumableBatchArbiter {
	return &ConsumableBatchArbiter{cfg: cfg}
}

// Config returns the bounds the arbiter was built with.
func (a *ConsumableBatchArbiter) Config() ConsumableConfig {
	return a.cfg
}

// SetFrame moves the deterministic frame counter. The frame cannot move
// backwards.
func (a *ConsumableBatchArbiter) SetFrame(frame int) error {
	return errNotImplemented
}

// Frame returns the current frame counter.
func (a *ConsumableBatchArbiter) Frame() int {
	return 0
}

// RegisterConsumable binds one consumable to one effect.
func (a *ConsumableBatchArbiter) RegisterConsumable(consumableID, effectID string) error {
	return errNotImplemented
}

// SetImmune marks one effect as immune or clears the marker.
func (a *ConsumableBatchArbiter) SetImmune(effectID string, immune bool) error {
	return errNotImplemented
}

// Use settles one use request unit by unit in submission order.
func (a *ConsumableBatchArbiter) Use(requestID, consumableID string, count int, seq int64) (UseResult, error) {
	return UseResult{}, errNotImplemented
}

// Result returns one settled request by identifier.
func (a *ConsumableBatchArbiter) Result(requestID string) (UseResult, bool) {
	return UseResult{}, false
}

// Stacks returns the current stack count of one effect.
func (a *ConsumableBatchArbiter) Stacks(effectID string) int {
	return 0
}

// CooldownUntil returns the cooldown frame of one consumable.
func (a *ConsumableBatchArbiter) CooldownUntil(consumableID string) int {
	return 0
}

// Stats reports request, unit, replay and stack totals.
func (a *ConsumableBatchArbiter) Stats() ConsumableStats {
	return ConsumableStats{}
}

// Snapshot exports frame, effect stacks, cooldowns, immunity markers, settled
// results and the submission sequence watermark.
func (a *ConsumableBatchArbiter) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole arbiter state from a snapshot.
func (a *ConsumableBatchArbiter) Restore(data []byte) error {
	return errNotImplemented
}
