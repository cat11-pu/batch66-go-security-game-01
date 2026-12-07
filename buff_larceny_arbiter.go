package task

import "errors"

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering buffs and adjudicating larceny requests.
var (
	ErrInvalidRequest   = errors.New("invalid request")
	ErrFrameRegression  = errors.New("frame regression")
	ErrDuplicateRequest = errors.New("duplicate request")
	ErrNoCharges        = errors.New("no skill charges")
	ErrCooldown         = errors.New("steal cooldown")
	ErrStealImmune      = errors.New("steal immune")
	ErrBadSnapshot      = errors.New("bad larceny snapshot")
)

// BuffCategory separates buffs that may be taken from buffs anchored to their
// holder.
type BuffCategory int

const (
	BuffStealable BuffCategory = iota
	BuffAnchored
)

// String renders the buff category for diagnostics.
func (c BuffCategory) String() string {
	switch c {
	case BuffStealable:
		return "stealable"
	case BuffAnchored:
		return "anchored"
	default:
		return "unknown"
	}
}

// LarcenyConfig carries the transfer bounds, immunity policy and skill charges
// of one arbiter.
type LarcenyConfig struct {
	MaxTransfersPerRequest int
	MinInheritFrames       int
	CooldownFrames         int
	SkillCharges           int
	MaxStacksPerBuff       int
}

// BuffSpec describes one buff instance handed to AddBuff.
type BuffSpec struct {
	Key            string
	Category       BuffCategory
	SourceID       string
	DurationFrames int
	Stacks         int
}

// BuffInstance is one live buff with its current holder and source.
type BuffInstance struct {
	InstanceID      string
	Key             string
	Category        BuffCategory
	SourceID        string
	OwnerID         string
	RemainingFrames int
	Stacks          int
	ExpiresAt       int
}

// StealRequest is one larceny submission at one logical frame.
type StealRequest struct {
	RequestID string
	StealerID string
	TargetID  string
	BuffKey   string
	Frame     int
	Distance  int
}

// StealResult reports what one adjudicated request moved or expired.
type StealResult struct {
	RequestID          string
	StealerID          string
	TargetID           string
	Frame              int
	Transferred        []BuffInstance
	ExpiredImmediately []BuffInstance
	Merged             []BuffInstance
	ChargeLeft         int
}

// BatchOutcome pairs one request of a same-frame batch with its result.
type BatchOutcome struct {
	RequestID string
	TargetID  string
	Result    StealResult
	Err       error
}

// LarcenyStats reports cumulative counters and live occupancy.
type LarcenyStats struct {
	Instances int
	Steals    int
	Rejected  int
	Expired   int
	Charges   int
}

// BuffLarcenyArbiter owns buff instances, source ownership, skill charges and
// steal cooldown state.
type BuffLarcenyArbiter struct {
	cfg   LarcenyConfig
	frame int
}

// NewBuffLarcenyArbiter builds an empty arbiter with the given bounds.
func NewBuffLarcenyArbiter(cfg LarcenyConfig) *BuffLarcenyArbiter {
	return &BuffLarcenyArbiter{cfg: cfg}
}

// Config returns the bounds the arbiter was built with.
func (a *BuffLarcenyArbiter) Config() LarcenyConfig {
	return a.cfg
}

// Frame returns the current logical frame.
func (a *BuffLarcenyArbiter) Frame() int {
	return a.frame
}

// Charges returns the skill charges left for one stealer.
func (a *BuffLarcenyArbiter) Charges(stealerID string) int {
	return 0
}

// Immune reports whether one owner currently blocks larceny.
func (a *BuffLarcenyArbiter) Immune(ownerID string) bool {
	return false
}

// BuffsOf returns the live buff instances of one owner.
func (a *BuffLarcenyArbiter) BuffsOf(ownerID string) []BuffInstance {
	return nil
}

// BuffOn returns the live instance of one key owned by one holder.
func (a *BuffLarcenyArbiter) BuffOn(ownerID, key string) (BuffInstance, bool) {
	return BuffInstance{}, false
}

// Stats reports live instances and cumulative counters.
func (a *BuffLarcenyArbiter) Stats() LarcenyStats {
	return LarcenyStats{}
}

// AdvanceTo moves the logical frame forward and expires timed buffs.
func (a *BuffLarcenyArbiter) AdvanceTo(frame int) error {
	return errNotImplemented
}

// AddBuff registers one buff instance for an owner, merging an identical
// key/source pair instead of creating a second instance.
func (a *BuffLarcenyArbiter) AddBuff(ownerID string, spec BuffSpec) (BuffInstance, error) {
	return BuffInstance{}, errNotImplemented
}

// SetImmune changes whether an owner blocks larceny.
func (a *BuffLarcenyArbiter) SetImmune(ownerID string, immune bool) error {
	return errNotImplemented
}

// GrantCharges adds skill charges to one stealer.
func (a *BuffLarcenyArbiter) GrantCharges(stealerID string, n int) error {
	return errNotImplemented
}

// SweepExpired removes every buff that reached its expiry frame and returns
// how many instances were removed.
func (a *BuffLarcenyArbiter) SweepExpired() int {
	return 0
}

// Steal adjudicates one larceny request at its submission frame.
func (a *BuffLarcenyArbiter) Steal(req StealRequest) (StealResult, error) {
	return StealResult{}, errNotImplemented
}

// StealBatch adjudicates a set of same-frame requests in distance and identity
// order and reports one outcome per request.
func (a *BuffLarcenyArbiter) StealBatch(reqs []StealRequest) ([]BatchOutcome, error) {
	return nil, errNotImplemented
}

// Snapshot exports the full arbiter state.
func (a *BuffLarcenyArbiter) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the full arbiter state from a snapshot.
func (a *BuffLarcenyArbiter) Restore(data []byte) error {
	return errNotImplemented
}
