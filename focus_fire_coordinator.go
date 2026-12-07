package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while joining squads, moving the focus fire token and
// settling attacks.
var (
	ErrInvalidRequest = errors.New("invalid request")
	ErrSquadUnknown   = errors.New("squad unknown")
	ErrMemberUnknown  = errors.New("squad member unknown")
	ErrMemberBudget   = errors.New("squad member budget exceeded")
	ErrNotHolder      = errors.New("focus token is held by another member")
	ErrTargetLocked   = errors.New("focus target already locked")
	ErrNoTarget       = errors.New("squad has no focus target")
	ErrSwitchCooldown = errors.New("focus switch still cooling down")
	ErrBadSnapshot    = errors.New("malformed focus snapshot")
)

// FocusConfig carries the switch cooldown in frames, the bonus stack bound and
// the member bound of one squad.
type FocusConfig struct {
	SwitchCooldownFrames int
	MaxBonusStacks       int
	MaxMembers           int
}

// FocusSnapshot is the externally visible state of one squad.
type FocusSnapshot struct {
	SquadID    string
	Holder     string
	Target     string
	Generation int
	Cooldown   int
	Stacks     int
	Members    []string
	Frame      int
}

// AttackResult is the settlement of one attack against the focus target.
type AttackResult struct {
	SquadID     string
	MemberID    string
	TargetID    string
	Focused     bool
	BonusStacks int
	Damage      int
}

// Handover describes what happened to the token when a member died.
type Handover struct {
	SquadID    string
	NewHolder  string
	Target     string
	Generation int
}

// FocusStats reports squad, member, switch and attack counters.
type FocusStats struct {
	Squads    int
	Members   int
	Locked    int
	Handovers int
	Switches  int
	Attacks   int
}

// FocusFireCoordinator owns squad membership order, the single focus fire
// token, the current target and the switch cooldown.
type FocusFireCoordinator struct {
	cfg FocusConfig
	mu  sync.Mutex
}

// NewFocusFireCoordinator builds an empty coordinator with the given bounds.
func NewFocusFireCoordinator(cfg FocusConfig) *FocusFireCoordinator {
	return &FocusFireCoordinator{cfg: cfg}
}

// Config returns the limits the coordinator was built with.
func (c *FocusFireCoordinator) Config() FocusConfig {
	return c.cfg
}

// Join adds one member to a squad and returns the 1-based join order.
// Rejoining returns the original order.
func (c *FocusFireCoordinator) Join(squadID, memberID string) (int, error) {
	return 0, errNotImplemented
}

// Leave removes one member without treating it as a death.
func (c *FocusFireCoordinator) Leave(squadID, memberID string) error {
	return errNotImplemented
}

// LockTarget locks the first focus target. Only the token holder may call it.
func (c *FocusFireCoordinator) LockTarget(squadID, memberID, targetID string) error {
	return errNotImplemented
}

// SwitchTarget moves the token generation and the target in one step. Only the
// token holder may call it.
func (c *FocusFireCoordinator) SwitchTarget(squadID, memberID, targetID string) error {
	return errNotImplemented
}

// RecordAttack settles one attack and reports whether the focus bonus applied.
func (c *FocusFireCoordinator) RecordAttack(squadID, memberID, targetID string, baseDamage int) (AttackResult, error) {
	return AttackResult{}, errNotImplemented
}

// MarkDead removes a dead member and hands the token over when needed.
func (c *FocusFireCoordinator) MarkDead(squadID, memberID string) (Handover, error) {
	return Handover{}, errNotImplemented
}

// InvalidateTarget clears the current target when the given target is the
// focus target.
func (c *FocusFireCoordinator) InvalidateTarget(squadID, targetID string) error {
	return errNotImplemented
}

// Tick advances the frame counter and lowers the switch cooldown.
func (c *FocusFireCoordinator) Tick(frames int) error {
	return errNotImplemented
}

// FocusState returns the current squad state.
func (c *FocusFireCoordinator) FocusState(squadID string) (FocusSnapshot, error) {
	return FocusSnapshot{}, errNotImplemented
}

// Stats reports squad, member, handover and attack counters.
func (c *FocusFireCoordinator) Stats() FocusStats {
	return FocusStats{}
}

// Snapshot exports squads, membership order, tokens, targets and cooldowns.
func (c *FocusFireCoordinator) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole coordinator state from a snapshot.
func (c *FocusFireCoordinator) Restore(data []byte) error {
	return errNotImplemented
}
