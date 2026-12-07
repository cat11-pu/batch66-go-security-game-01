package task

import "errors"

var errNotImplemented = errors.New("not implemented")

// Errors reported while adjudicating rolls, resolving hits and moving
// snapshots across wards.
var (
	ErrInvalidRequest   = errors.New("invalid request")
	ErrFrameRegression  = errors.New("frame regression")
	ErrRollBusy         = errors.New("roll already in progress")
	ErrNoStamina        = errors.New("insufficient stamina")
	ErrChainLimit       = errors.New("chain limit reached")
	ErrControlled       = errors.New("controlled")
	ErrDuplicateRequest = errors.New("duplicate request")
	ErrBadSnapshot      = errors.New("bad dodge snapshot")
)

// RollState is the phase of the current roll.
type RollState int

const (
	RollIdle RollState = iota
	RollIframe
	RollRecovery
)

// String renders the roll state for diagnostics.
func (s RollState) String() string {
	switch s {
	case RollIdle:
		return "idle"
	case RollIframe:
		return "iframe"
	case RollRecovery:
		return "recovery"
	default:
		return "unknown"
	}
}

// DodgeConfig carries the frame bounds, stamina budget and chain limits of one
// warden.
type DodgeConfig struct {
	MaxHealth        int
	MaxStamina       int
	StaminaFloor     int
	BaseCost         int
	ChainCostStep    int
	BaseIframeFrames int
	ChainIframeStep  int
	MinIframeFrames  int
	MaxChain         int
	RecoveryFrames   int
	ResetFrames      int
}

// RollRequest is one roll submission at one logical frame.
type RollRequest struct {
	RequestID string
	Frame     int
}

// IframeWindow is the half-open invincibility interval of one roll.
type IframeWindow struct {
	StartFrame int
	EndFrame   int
	Frames     int
}

// RollResult reports the outcome of an accepted roll.
type RollResult struct {
	RequestID  string
	StartFrame int
	Iframe     IframeWindow
	Cost       int
	ChainCount int
	Stamina    int
}

// HitEvent is one resolved incoming hit.
type HitEvent struct {
	HitID  string
	Frame  int
	Damage int
}

// HitOutcome reports whether a hit reached health and the remaining health.
type HitOutcome struct {
	HitID   string
	Applied bool
	Damage  int
	Health  int
}

// DodgeStats reports cumulative counters and the current occupancy.
type DodgeStats struct {
	Rolls         int
	RejectedRolls int
	ChainResets   int
	IframeHits    int
	DamageApplied int
	Health        int
	Stamina       int
	ChainCount    int
	State         RollState
}

// DodgeIframeWarden owns roll adjudication, invincibility windows, stamina and
// the consecutive-roll count.
type DodgeIframeWarden struct {
	cfg           DodgeConfig
	frame         int
	health        int
	stamina       int
	chain         int
	state         RollState
	iframe        IframeWindow
	recoveryEnd   int
	idleSince     int
	controlled    bool
	seen          map[string]bool
	hits          []HitEvent
	rolls         int
	rejectedRolls int
	chainResets   int
	iframeHits    int
	damageApplied int
}

// NewDodgeIframeWarden builds a warden with full health and stamina.
func NewDodgeIframeWarden(cfg DodgeConfig) *DodgeIframeWarden {
	return &DodgeIframeWarden{
		cfg:     cfg,
		health:  cfg.MaxHealth,
		stamina: cfg.MaxStamina,
		seen:    make(map[string]bool),
	}
}

// Config returns the bounds the warden was built with.
func (w *DodgeIframeWarden) Config() DodgeConfig {
	return w.cfg
}

// Frame returns the current logical frame.
func (w *DodgeIframeWarden) Frame() int {
	return w.frame
}

// State returns the current roll phase.
func (w *DodgeIframeWarden) State() RollState {
	return w.state
}

// CurrentIframe returns the active invincibility window when one is open.
func (w *DodgeIframeWarden) CurrentIframe() (IframeWindow, bool) {
	if w.state != RollIframe {
		return IframeWindow{}, false
	}
	return w.iframe, true
}

// Stamina returns remaining stamina.
func (w *DodgeIframeWarden) Stamina() int {
	return w.stamina
}

// Health returns remaining health.
func (w *DodgeIframeWarden) Health() int {
	return w.health
}

// ChainCount returns the current consecutive-roll count.
func (w *DodgeIframeWarden) ChainCount() int {
	return w.chain
}

// Controlled reports whether the player is currently controlled.
func (w *DodgeIframeWarden) Controlled() bool {
	return w.controlled
}

// HitLog returns the recorded incoming hits in resolution order.
func (w *DodgeIframeWarden) HitLog() []HitEvent {
	out := make([]HitEvent, len(w.hits))
	copy(out, w.hits)
	return out
}

// Stats reports cumulative counters plus current health, stamina and chain.
func (w *DodgeIframeWarden) Stats() DodgeStats {
	return DodgeStats{
		Rolls:         w.rolls,
		RejectedRolls: w.rejectedRolls,
		ChainResets:   w.chainResets,
		IframeHits:    w.iframeHits,
		DamageApplied: w.damageApplied,
		Health:        w.health,
		Stamina:       w.stamina,
		ChainCount:    w.chain,
		State:         w.state,
	}
}

// AdvanceTo moves the logical frame forward and expires windows and recovery.
func (w *DodgeIframeWarden) AdvanceTo(frame int) error {
	return errNotImplemented
}

// BeginRoll adjudicates one roll request at its submission frame.
func (w *DodgeIframeWarden) BeginRoll(req RollRequest) (RollResult, error) {
	return RollResult{}, errNotImplemented
}

// ApplyHit resolves one incoming hit at its frame.
func (w *DodgeIframeWarden) ApplyHit(hit HitEvent) (HitOutcome, error) {
	return HitOutcome{}, errNotImplemented
}

// SetControlled changes the controlled flag and interrupts an active roll.
func (w *DodgeIframeWarden) SetControlled(controlled bool) error {
	return errNotImplemented
}

// Snapshot exports the full warden state.
func (w *DodgeIframeWarden) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the full warden state from a snapshot.
func (w *DodgeIframeWarden) Restore(data []byte) error {
	return errNotImplemented
}
