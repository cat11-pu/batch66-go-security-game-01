package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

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
	mu sync.Mutex

	cfg           ChargeConfig
	cfgValid      bool
	frame         int
	energy        int
	state         ChargeState
	stage         int
	reading       int
	chargedFrames int
	lockedEffect  int
	overcharged   bool
	controlled    bool
	seen          map[string]bool
	started       int
	released      int
	cancelled     int
	interrupted   int
	peakStage     int
	totalFrames   int
}

const chargeSnapshotVersion = 1

type chargeSnapshot struct {
	Version       int          `json:"version"`
	Config        ChargeConfig `json:"config"`
	Frame         int          `json:"frame"`
	Energy        int          `json:"energy"`
	State         ChargeState  `json:"state"`
	Stage         int          `json:"stage"`
	Reading       int          `json:"reading"`
	ChargedFrames int          `json:"chargedFrames"`
	LockedEffect  int          `json:"lockedEffect"`
	Overcharged   bool         `json:"overcharged"`
	Controlled    bool         `json:"controlled"`
	Seen          []string     `json:"seen"`
	Started       int          `json:"started"`
	Released      int          `json:"released"`
	Cancelled     int          `json:"cancelled"`
	Interrupted   int          `json:"interrupted"`
	PeakStage     int          `json:"peakStage"`
	TotalFrames   int          `json:"totalFrames"`
}

// NewChargeStageWarden builds an idle warden with full energy.
func NewChargeStageWarden(cfg ChargeConfig) *ChargeStageWarden {
	cfg = cloneConfig(cfg)
	valid := validateConfig(cfg)
	energy := cfg.EnergyMax
	if energy < 0 {
		energy = 0
	}
	return &ChargeStageWarden{
		cfg:      cfg,
		cfgValid: valid,
		energy:   energy,
		seen:     make(map[string]bool),
	}
}

func cloneConfig(cfg ChargeConfig) ChargeConfig {
	cfg.Thresholds = append([]int(nil), cfg.Thresholds...)
	cfg.Effects = append([]int(nil), cfg.Effects...)
	cfg.StageSpeeds = append([]int(nil), cfg.StageSpeeds...)
	return cfg
}

func validateConfig(cfg ChargeConfig) bool {
	if len(cfg.Effects) < len(cfg.Thresholds) || len(cfg.StageSpeeds) < len(cfg.Thresholds) {
		return false
	}
	if cfg.ChargePerFrame < 0 || cfg.OverchargeCap < 0 || cfg.FallPerFrame < 0 ||
		cfg.MaxChargeFrames < 0 || cfg.EnergyMax < 0 || cfg.ReleaseCost < 0 ||
		cfg.CancelRefundPercent < 0 || cfg.CancelRefundPercent > 100 ||
		cfg.BaseSpeed < 0 {
		return false
	}
	last := 0
	for i, threshold := range cfg.Thresholds {
		if threshold < 0 {
			return false
		}
		if i > 0 && threshold < last {
			return false
		}
		last = threshold
	}
	for _, speed := range cfg.StageSpeeds {
		if speed < 0 {
			return false
		}
	}
	return true
}

func validRequestID(id string) bool {
	return strings.TrimSpace(id) != ""
}

// Config returns the bounds the warden was built with.
func (w *ChargeStageWarden) Config() ChargeConfig {
	w.mu.Lock()
	defer w.mu.Unlock()
	return cloneConfig(w.cfg)
}

// Frame returns the current logical frame.
func (w *ChargeStageWarden) Frame() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.frame
}

// State returns the charge phase.
func (w *ChargeStageWarden) State() ChargeState {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.state
}

// Stage returns the current charge stage.
func (w *ChargeStageWarden) Stage() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.stage
}

// Reading returns the current charge reading.
func (w *ChargeStageWarden) Reading() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.reading
}

// ChargedFrames returns how many frames the current session has accumulated.
func (w *ChargeStageWarden) ChargedFrames() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.chargedFrames
}

// Speed returns the movement speed for the current stage.
func (w *ChargeStageWarden) Speed() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.speedForStage(w.stage)
}

func (w *ChargeStageWarden) speedForStage(stage int) int {
	if stage <= 0 {
		return w.cfg.BaseSpeed
	}
	if stage <= len(w.cfg.StageSpeeds) {
		return w.cfg.StageSpeeds[stage-1]
	}
	return w.cfg.BaseSpeed
}

// Energy returns remaining energy.
func (w *ChargeStageWarden) Energy() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.energy
}

// Controlled reports whether the player is currently controlled.
func (w *ChargeStageWarden) Controlled() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.controlled
}

// Stats reports cumulative counters.
func (w *ChargeStageWarden) Stats() ChargeStats {
	w.mu.Lock()
	defer w.mu.Unlock()
	return ChargeStats{
		Started:       w.started,
		Released:      w.released,
		Cancelled:     w.cancelled,
		Interrupted:   w.interrupted,
		PeakStage:     w.peakStage,
		ChargedFrames: w.totalFrames,
	}
}

func (w *ChargeStageWarden) progress(requestID string) ChargeProgress {
	return ChargeProgress{
		RequestID:     requestID,
		Frame:         w.frame,
		State:         w.state,
		Stage:         w.stage,
		Reading:       w.reading,
		ChargedFrames: w.chargedFrames,
		LockedEffect:  w.lockedEffect,
		Speed:         w.speedForStage(w.stage),
		Energy:        w.energy,
	}
}

// stageForReading derives both the stage and its lowest effect in one step.
// The returned pair is only committed by the caller when ok is true.
func (w *ChargeStageWarden) stageForReading(reading int) (int, int, bool) {
	stage := 0
	for i, threshold := range w.cfg.Thresholds {
		if reading >= threshold {
			stage = i + 1
		}
	}
	if stage > len(w.cfg.Effects) {
		return 0, 0, false
	}
	effect := 0
	if stage > 0 {
		effect = w.cfg.Effects[stage-1]
	}
	return stage, effect, true
}

func (w *ChargeStageWarden) applyStage() bool {
	stage, effect, ok := w.stageForReading(w.reading)
	if !ok {
		return false
	}
	w.stage = stage
	w.lockedEffect = effect
	if stage > w.peakStage {
		w.peakStage = stage
	}
	return true
}

func (w *ChargeStageWarden) advanceFrames(target int) error {
	if target < w.frame {
		return ErrFrameRegression
	}
	if w.state != ChargeActive {
		w.frame = target
		return nil
	}
	for w.frame < target {
		if w.chargedFrames >= w.cfg.MaxChargeFrames {
			w.frame = target
			break
		}
		w.frame++
		if w.state == ChargeActive {
			w.stepActiveFrame()
		}
	}
	return nil
}

func (w *ChargeStageWarden) stepActiveFrame() {
	if w.chargedFrames >= w.cfg.MaxChargeFrames {
		return
	}
	w.chargedFrames++
	w.totalFrames++

	if w.overcharged {
		w.reading -= w.cfg.FallPerFrame
		if w.reading < 0 {
			w.reading = 0
		}
	} else {
		if w.reading >= w.cfg.OverchargeCap {
			w.overcharged = true
		} else if w.cfg.ChargePerFrame >= w.cfg.OverchargeCap-w.reading {
			w.reading = w.cfg.OverchargeCap
			w.overcharged = true
		} else {
			w.reading += w.cfg.ChargePerFrame
		}
	}
	if !w.applyStage() {
		return
	}
}

func (w *ChargeStageWarden) clearSession() {
	w.state = ChargeIdle
	w.stage = 0
	w.reading = 0
	w.chargedFrames = 0
	w.lockedEffect = 0
	w.overcharged = false
}

// BeginCharge starts one charge session at its submission frame.
func (w *ChargeStageWarden) BeginCharge(req ChargeRequest) (ChargeProgress, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if !validRequestID(req.RequestID) || req.Frame < 0 {
		return ChargeProgress{}, ErrInvalidRequest
	}
	if !w.cfgValid {
		return ChargeProgress{}, ErrInvalidRequest
	}
	if w.seen[req.RequestID] {
		return ChargeProgress{}, ErrDuplicateRequest
	}
	if req.Frame < w.frame {
		return ChargeProgress{}, ErrFrameRegression
	}
	if w.state == ChargeActive {
		return ChargeProgress{}, ErrChargeActive
	}
	if w.controlled {
		return ChargeProgress{}, ErrControlled
	}
	if w.energy < w.cfg.ReleaseCost {
		return ChargeProgress{}, ErrLowEnergy
	}

	if err := w.advanceFrames(req.Frame); err != nil {
		return ChargeProgress{}, err
	}
	w.energy -= w.cfg.ReleaseCost
	w.state = ChargeActive
	w.stage = 0
	w.reading = 0
	w.chargedFrames = 0
	w.lockedEffect = 0
	w.overcharged = false
	w.seen[req.RequestID] = true
	w.started++
	return w.progress(req.RequestID), nil
}

// AdvanceTo moves the logical frame forward and accumulates or falls the
// reading for the elapsed frames.
func (w *ChargeStageWarden) AdvanceTo(frame int) (ChargeProgress, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if frame < 0 {
		return ChargeProgress{}, ErrInvalidRequest
	}
	if !w.cfgValid {
		return ChargeProgress{}, ErrInvalidRequest
	}
	if frame < w.frame {
		return ChargeProgress{}, ErrFrameRegression
	}
	if err := w.advanceFrames(frame); err != nil {
		return ChargeProgress{}, err
	}
	return w.progress(""), nil
}

// Release settles the active charge at its submission frame.
func (w *ChargeStageWarden) Release(req ReleaseRequest) (ReleaseResult, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if !validRequestID(req.RequestID) || req.Frame < 0 {
		return ReleaseResult{}, ErrInvalidRequest
	}
	if !w.cfgValid {
		return ReleaseResult{}, ErrInvalidRequest
	}
	if w.seen[req.RequestID] {
		return ReleaseResult{}, ErrDuplicateRequest
	}
	if req.Frame < w.frame {
		return ReleaseResult{}, ErrFrameRegression
	}
	if w.state != ChargeActive {
		return ReleaseResult{}, ErrNoCharge
	}
	if err := w.advanceFrames(req.Frame); err != nil {
		return ReleaseResult{}, err
	}

	result := ReleaseResult{
		RequestID:     req.RequestID,
		Frame:         w.frame,
		Stage:         w.stage,
		Effect:        w.lockedEffect,
		Reading:       w.reading,
		ChargedFrames: w.chargedFrames,
		Energy:        w.energy,
	}
	w.seen[req.RequestID] = true
	w.released++
	w.clearSession()
	return result, nil
}

// Cancel ends the active charge without producing an effect.
func (w *ChargeStageWarden) Cancel(req CancelRequest) (CancelResult, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if !validRequestID(req.RequestID) || req.Frame < 0 {
		return CancelResult{}, ErrInvalidRequest
	}
	if !w.cfgValid {
		return CancelResult{}, ErrInvalidRequest
	}
	if w.seen[req.RequestID] {
		return CancelResult{}, ErrDuplicateRequest
	}
	if req.Frame < w.frame {
		return CancelResult{}, ErrFrameRegression
	}
	if w.state != ChargeActive {
		return CancelResult{}, ErrNoCharge
	}
	if err := w.advanceFrames(req.Frame); err != nil {
		return CancelResult{}, err
	}

	refund := 0
	if w.cfg.ReleaseCost > 0 && w.cfg.CancelRefundPercent > 0 && w.cfg.MaxChargeFrames > 0 {
		refund = int(int64(w.cfg.ReleaseCost) * int64(w.cfg.CancelRefundPercent) * int64(w.chargedFrames) /
			(int64(100) * int64(w.cfg.MaxChargeFrames)))
		if refund > w.cfg.ReleaseCost {
			refund = w.cfg.ReleaseCost
		}
	}
	w.energy += refund
	if w.energy > w.cfg.EnergyMax {
		w.energy = w.cfg.EnergyMax
	}

	result := CancelResult{
		RequestID:     req.RequestID,
		Frame:         w.frame,
		Stage:         w.stage,
		ChargedFrames: w.chargedFrames,
		Refund:        refund,
		Energy:        w.energy,
	}
	w.seen[req.RequestID] = true
	w.cancelled++
	w.clearSession()
	return result, nil
}

// SetControlled changes the controlled flag and interrupts an active charge.
func (w *ChargeStageWarden) SetControlled(controlled bool) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	if !w.cfgValid {
		return ErrInvalidRequest
	}
	w.controlled = controlled
	if controlled && w.state == ChargeActive {
		w.clearSession()
		w.interrupted++
	}
	return nil
}

// Snapshot exports the full warden state.
func (w *ChargeStageWarden) Snapshot() ([]byte, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if !w.cfgValid {
		return nil, ErrBadSnapshot
	}
	data, err := json.Marshal(chargeSnapshot{
		Version:       chargeSnapshotVersion,
		Config:        cloneConfig(w.cfg),
		Frame:         w.frame,
		Energy:        w.energy,
		State:         w.state,
		Stage:         w.stage,
		Reading:       w.reading,
		ChargedFrames: w.chargedFrames,
		LockedEffect:  w.lockedEffect,
		Overcharged:   w.overcharged,
		Controlled:    w.controlled,
		Seen:          w.sortedSeen(),
		Started:       w.started,
		Released:      w.released,
		Cancelled:     w.cancelled,
		Interrupted:   w.interrupted,
		PeakStage:     w.peakStage,
		TotalFrames:   w.totalFrames,
	})
	if err != nil {
		return nil, ErrBadSnapshot
	}
	return data, nil
}

func (w *ChargeStageWarden) sortedSeen() []string {
	ids := make([]string, 0, len(w.seen))
	for id := range w.seen {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// Restore replaces the full warden state from a snapshot.
func (w *ChargeStageWarden) Restore(data []byte) error {
	if len(strings.TrimSpace(string(data))) == 0 {
		return ErrBadSnapshot
	}

	var snap chargeSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if snap.Version != chargeSnapshotVersion {
		return ErrBadSnapshot
	}
	cfg := cloneConfig(snap.Config)
	if !validateConfig(cfg) {
		return ErrBadSnapshot
	}

	if snap.Frame < 0 || snap.Energy < 0 || snap.Energy > cfg.EnergyMax {
		return ErrBadSnapshot
	}
	if snap.State != ChargeIdle && snap.State != ChargeActive {
		return ErrBadSnapshot
	}
	if snap.ChargedFrames < 0 || snap.ChargedFrames > cfg.MaxChargeFrames {
		return ErrBadSnapshot
	}
	if snap.Reading < 0 || snap.Reading > cfg.OverchargeCap {
		return ErrBadSnapshot
	}
	if snap.Stage < 0 || snap.Stage > len(cfg.Thresholds) {
		return ErrBadSnapshot
	}
	stage, effect, ok := stageForReadingConfig(cfg, snap.Reading)
	if !ok || stage != snap.Stage || effect != snap.LockedEffect {
		return ErrBadSnapshot
	}
	if snap.PeakStage < 0 || snap.PeakStage > len(cfg.Thresholds) {
		return ErrBadSnapshot
	}
	if snap.PeakStage < snap.Stage {
		return ErrBadSnapshot
	}
	if snap.Started < 0 || snap.Released < 0 || snap.Cancelled < 0 ||
		snap.Interrupted < 0 || snap.TotalFrames < 0 {
		return ErrBadSnapshot
	}
	if snap.State == ChargeIdle {
		if snap.Stage != 0 || snap.Reading != 0 || snap.ChargedFrames != 0 ||
			snap.LockedEffect != 0 || snap.Overcharged {
			return ErrBadSnapshot
		}
	}
	seen := make(map[string]bool, len(snap.Seen))
	for _, id := range snap.Seen {
		if !validRequestID(id) {
			return ErrBadSnapshot
		}
		seen[id] = true
	}

	w.mu.Lock()
	defer w.mu.Unlock()
	w.cfg = cfg
	w.cfgValid = true
	w.frame = snap.Frame
	w.energy = snap.Energy
	w.state = snap.State
	w.stage = snap.Stage
	w.reading = snap.Reading
	w.chargedFrames = snap.ChargedFrames
	w.lockedEffect = snap.LockedEffect
	w.overcharged = snap.Overcharged
	w.controlled = snap.Controlled
	w.seen = seen
	w.started = snap.Started
	w.released = snap.Released
	w.cancelled = snap.Cancelled
	w.interrupted = snap.Interrupted
	w.peakStage = snap.PeakStage
	w.totalFrames = snap.TotalFrames
	return nil
}

func stageForReadingConfig(cfg ChargeConfig, reading int) (int, int, bool) {
	stage := 0
	for i, threshold := range cfg.Thresholds {
		if reading >= threshold {
			stage = i + 1
		}
	}
	if stage > len(cfg.Effects) {
		return 0, 0, false
	}
	effect := 0
	if stage > 0 {
		effect = cfg.Effects[stage-1]
	}
	return stage, effect, true
}
