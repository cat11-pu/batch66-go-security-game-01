package task

import "errors"

var errNotImplemented = errors.New("not implemented")

// Errors reported while starting, advancing and settling a charge session.
var (
	ErrInvalidRequest   = errors.New("invalid request")
	ErrFrameRegression  = errors.New("frame regression")
	ErrChargeActive     = errors.New("charge already active")
	ErrNoCharge         = errors.New("no active charge")
	ErrLowEnergy        = errors.New("insufficient energy")
	ErrControlled       = errors.New("controlled")
	ErrDuplicateRequest = errors.New("duplicate request")
	ErrBadSnapshot      = errors.New("bad charge snapshot")
)

// ChargeState is the phase of the charge session.
type ChargeState int

const (
	ChargeIdle ChargeState = iota
	ChargeActive
)

// String renders the charge state for diagnostics.
func (s ChargeState) String() string {
	switch s {
	case ChargeIdle:
		return "idle"
	case ChargeActive:
		return "active"
	default:
		return "unknown"
	}
}

// ChargeConfig carries the stage thresholds, reading bounds and energy policy
// of one warden.
type ChargeConfig struct {
	Thresholds          []int
	Effects             []int
	ChargePerFrame      int
	OverchargeCap       int
	FallPerFrame        int
	MaxChargeFrames     int
	EnergyMax           int
	ReleaseCost         int
	CancelRefundPercent int
	BaseSpeed           int
	StageSpeeds         []int
}

// ChargeRequest starts one charge session at one logical frame.
type ChargeRequest struct {
	RequestID string
	Frame     int
}

// ReleaseRequest settles one charge session at one logical frame.
type ReleaseRequest struct {
	RequestID string
	Frame     int
}

// CancelRequest cancels one charge session at one logical frame.
type CancelRequest struct {
	RequestID string
	Frame     int
}

// ChargeProgress reports the current reading, stage and speed.
type ChargeProgress struct {
	RequestID     string
	Frame         int
	State         ChargeState
	Stage         int
	Reading       int
	ChargedFrames int
	LockedEffect  int
	Speed         int
	Energy        int
}

// ReleaseResult reports the stage and effect settled on release.
type ReleaseResult struct {
	RequestID     string
	Frame         int
	Stage         int
	Effect        int
	Reading       int
	ChargedFrames int
	Energy        int
}

// CancelResult reports the prorated refund of one cancellation.
type CancelResult struct {
	RequestID     string
	Frame         int
	Stage         int
	ChargedFrames int
	Refund        int
	Energy        int
}

// ChargeStats reports cumulative counters and the peak stage reached.
type ChargeStats struct {
	Started       int
	Released      int
	Cancelled     int
	Interrupted   int
	PeakStage     int
	ChargedFrames int
}

// ChargeStageWarden owns charge sessions, stage thresholds, overcharge
// fallback and the energy spent per session.
type ChargeStageWarden struct {
	cfg           ChargeConfig
	frame         int
	energy        int
	state         ChargeState
	stage         int
	reading       int
	chargedFrames int
	lockedEffect  int
	controlled    bool
	seen          map[string]bool
	started       int
	released      int
	cancelled     int
	interrupted   int
	peakStage     int
	totalFrames   int
}

// NewChargeStageWarden builds an idle warden with full energy.
func NewChargeStageWarden(cfg ChargeConfig) *ChargeStageWarden {
	return &ChargeStageWarden{
		cfg:    cfg,
		energy: cfg.EnergyMax,
		seen:   make(map[string]bool),
	}
}

// Config returns the bounds the warden was built with.
func (w *ChargeStageWarden) Config() ChargeConfig {
	return w.cfg
}

// Frame returns the current logical frame.
func (w *ChargeStageWarden) Frame() int {
	return w.frame
}

// State returns the charge phase.
func (w *ChargeStageWarden) State() ChargeState {
	return w.state
}

// Stage returns the current charge stage.
func (w *ChargeStageWarden) Stage() int {
	return w.stage
}

// Reading returns the current charge reading.
func (w *ChargeStageWarden) Reading() int {
	return w.reading
}

// ChargedFrames returns how many frames the current session has accumulated.
func (w *ChargeStageWarden) ChargedFrames() int {
	return w.chargedFrames
}

// Speed returns the movement speed for the current stage.
func (w *ChargeStageWarden) Speed() int {
	return w.cfg.BaseSpeed
}

// Energy returns remaining energy.
func (w *ChargeStageWarden) Energy() int {
	return w.energy
}

// Controlled reports whether the player is currently controlled.
func (w *ChargeStageWarden) Controlled() bool {
	return w.controlled
}

// Stats reports cumulative counters.
func (w *ChargeStageWarden) Stats() ChargeStats {
	return ChargeStats{
		Started:       w.started,
		Released:      w.released,
		Cancelled:     w.cancelled,
		Interrupted:   w.interrupted,
		PeakStage:     w.peakStage,
		ChargedFrames: w.totalFrames,
	}
}

// BeginCharge starts one charge session at its submission frame.
func (w *ChargeStageWarden) BeginCharge(req ChargeRequest) (ChargeProgress, error) {
	return ChargeProgress{}, errNotImplemented
}

// AdvanceTo moves the logical frame forward and accumulates or falls the
// reading for the elapsed frames.
func (w *ChargeStageWarden) AdvanceTo(frame int) (ChargeProgress, error) {
	return ChargeProgress{}, errNotImplemented
}

// Release settles the active charge at its submission frame.
func (w *ChargeStageWarden) Release(req ReleaseRequest) (ReleaseResult, error) {
	return ReleaseResult{}, errNotImplemented
}

// Cancel ends the active charge without producing an effect.
func (w *ChargeStageWarden) Cancel(req CancelRequest) (CancelResult, error) {
	return CancelResult{}, errNotImplemented
}

// SetControlled changes the controlled flag and interrupts an active charge.
func (w *ChargeStageWarden) SetControlled(controlled bool) error {
	return errNotImplemented
}

// Snapshot exports the full warden state.
func (w *ChargeStageWarden) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the full warden state from a snapshot.
func (w *ChargeStageWarden) Restore(data []byte) error {
	return errNotImplemented
}
