package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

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
	mu            sync.Mutex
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
	w.mu.Lock()
	defer w.mu.Unlock()
	if frame < 0 {
		return ErrInvalidRequest
	}
	if frame < w.frame {
		return ErrFrameRegression
	}
	if frame == w.frame {
		return nil
	}
	w.advanceLocked(frame)
	return nil
}

// BeginRoll adjudicates one roll request at its submission frame.
func (w *DodgeIframeWarden) BeginRoll(req RollRequest) (RollResult, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if strings.TrimSpace(req.RequestID) == "" || req.Frame < 0 {
		w.rejectedRolls++
		return RollResult{}, ErrInvalidRequest
	}
	if req.Frame < w.frame {
		w.rejectedRolls++
		return RollResult{}, ErrFrameRegression
	}
	w.advanceLocked(req.Frame)

	// A request id only ever takes effect on its first successful roll;
	// duplicate submissions are rejected before any other adjudication so a
	// resubmission never re-enters stamina or window bookkeeping.
	if w.seen[req.RequestID] {
		w.rejectedRolls++
		return RollResult{}, ErrDuplicateRequest
	}
	if w.controlled {
		w.rejectedRolls++
		return RollResult{}, ErrControlled
	}
	if w.state != RollIdle {
		w.rejectedRolls++
		return RollResult{}, ErrRollBusy
	}
	if w.chain >= w.cfg.MaxChain {
		w.rejectedRolls++
		return RollResult{}, ErrChainLimit
	}

	cost := w.cfg.BaseCost + w.chain*w.cfg.ChainCostStep
	if w.stamina-cost < w.cfg.StaminaFloor {
		w.rejectedRolls++
		return RollResult{}, ErrNoStamina
	}

	// All checks have passed: stamina deduction and window opening commit
	// atomically below, after which no failure path remains.
	frames := w.cfg.BaseIframeFrames - w.chain*w.cfg.ChainIframeStep
	if frames < w.cfg.MinIframeFrames {
		frames = w.cfg.MinIframeFrames
	}
	window := IframeWindow{
		StartFrame: req.Frame,
		EndFrame:   req.Frame + frames,
		Frames:     frames,
	}

	w.stamina -= cost
	w.chain++
	w.state = RollIframe
	w.iframe = window
	w.recoveryEnd = window.EndFrame + w.cfg.RecoveryFrames
	w.idleSince = 0
	w.seen[req.RequestID] = true
	w.rolls++

	return RollResult{
		RequestID:  req.RequestID,
		StartFrame: req.Frame,
		Iframe:     window,
		Cost:       cost,
		ChainCount: w.chain,
		Stamina:    w.stamina,
	}, nil
}

// ApplyHit resolves one incoming hit at its frame.
func (w *DodgeIframeWarden) ApplyHit(hit HitEvent) (HitOutcome, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if strings.TrimSpace(hit.HitID) == "" || hit.Frame < 0 || hit.Damage <= 0 {
		return HitOutcome{}, ErrInvalidRequest
	}
	if hit.Frame < w.frame {
		return HitOutcome{}, ErrFrameRegression
	}
	w.advanceLocked(hit.Frame)

	// Every hit is appended in arrival order, including ones absorbed by an
	// active invincibility window.
	w.hits = append(w.hits, hit)

	outcome := HitOutcome{HitID: hit.HitID, Health: w.health}
	if w.state == RollIframe &&
		hit.Frame >= w.iframe.StartFrame && hit.Frame < w.iframe.EndFrame {
		w.iframeHits++
		return outcome, nil
	}

	outcome.Applied = true
	outcome.Damage = hit.Damage
	w.damageApplied += hit.Damage
	w.health -= hit.Damage
	if w.health < 0 {
		w.health = 0
	}
	outcome.Health = w.health
	return outcome, nil
}

// SetControlled changes the controlled flag and interrupts an active roll.
func (w *DodgeIframeWarden) SetControlled(controlled bool) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	if controlled && (w.state == RollIframe || w.state == RollRecovery) {
		// Interrupting a roll returns the warden to idle; spent stamina is
		// not refunded and the chain count is left untouched.
		w.state = RollIdle
		w.iframe = IframeWindow{}
		w.recoveryEnd = 0
		w.idleSince = w.frame
	}
	w.controlled = controlled
	return nil
}

// snapshotData is the on-wire representation of a warden.
type snapshotData struct {
	Version     int          `json:"version"`
	Frame       int          `json:"frame"`
	Health      int          `json:"health"`
	Stamina     int          `json:"stamina"`
	Chain       int          `json:"chain"`
	State       RollState    `json:"state"`
	Iframe      IframeWindow `json:"iframe"`
	RecoveryEnd int          `json:"recovery_end"`
	IdleSince   int          `json:"idle_since"`
	Controlled  bool         `json:"controlled"`
	Seen        []string     `json:"seen"`
	Hits        []HitEvent   `json:"hits"`
	Rolls       int          `json:"rolls"`
	Rejected    int          `json:"rejected_rolls"`
	ChainResets int          `json:"chain_resets"`
	IframeHits  int          `json:"iframe_hits"`
	Damage      int          `json:"damage_applied"`
}

// Snapshot exports the full warden state.
func (w *DodgeIframeWarden) Snapshot() ([]byte, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	seen := make([]string, 0, len(w.seen))
	for id := range w.seen {
		seen = append(seen, id)
	}
	sort.Strings(seen)

	data := snapshotData{
		Version:     1,
		Frame:       w.frame,
		Health:      w.health,
		Stamina:     w.stamina,
		Chain:       w.chain,
		State:       w.state,
		Iframe:      w.iframe,
		RecoveryEnd: w.recoveryEnd,
		IdleSince:   w.idleSince,
		Controlled:  w.controlled,
		Seen:        seen,
		Hits:        append([]HitEvent(nil), w.hits...),
		Rolls:       w.rolls,
		Rejected:    w.rejectedRolls,
		ChainResets: w.chainResets,
		IframeHits:  w.iframeHits,
		Damage:      w.damageApplied,
	}
	return json.Marshal(data)
}

// Restore replaces the full warden state from a snapshot.
func (w *DodgeIframeWarden) Restore(data []byte) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var loaded snapshotData
	if err := json.Unmarshal(data, &loaded); err != nil || loaded.Version != 1 {
		return ErrBadSnapshot
	}
	if loaded.Frame < 0 || loaded.Health < 0 || loaded.Stamina < 0 ||
		loaded.Chain < 0 || loaded.State < RollIdle || loaded.State > RollRecovery {
		return ErrBadSnapshot
	}

	seen := make(map[string]bool, len(loaded.Seen))
	for _, id := range loaded.Seen {
		seen[id] = true
	}

	// Only commit once the payload is fully validated, so a bad snapshot
	// leaves the live warden untouched.
	w.frame = loaded.Frame
	w.health = loaded.Health
	w.stamina = loaded.Stamina
	w.chain = loaded.Chain
	w.state = loaded.State
	w.iframe = loaded.Iframe
	w.recoveryEnd = loaded.RecoveryEnd
	w.idleSince = loaded.IdleSince
	w.controlled = loaded.Controlled
	w.seen = seen
	w.hits = append([]HitEvent(nil), loaded.Hits...)
	w.rolls = loaded.Rolls
	w.rejectedRolls = loaded.Rejected
	w.chainResets = loaded.ChainResets
	w.iframeHits = loaded.IframeHits
	w.damageApplied = loaded.Damage
	return nil
}

// advanceLocked moves time-based state to frame and performs at most one
// chain reset per idle interval. Recovery frames never count towards the
// ResetFrames idle gap.
func (w *DodgeIframeWarden) advanceLocked(frame int) {
	switch w.state {
	case RollIframe:
		if frame >= w.iframe.EndFrame {
			w.state = RollRecovery
		}
	}
	if w.state == RollRecovery && frame >= w.recoveryEnd {
		// Idle starts at the recovery end frame, not at the frame the caller
		// happens to advance to: a single jump must not shift the ResetFrames
		// interval forward.
		idleStart := w.recoveryEnd
		w.state = RollIdle
		w.iframe = IframeWindow{}
		w.recoveryEnd = 0
		w.idleSince = idleStart
	}
	if w.state == RollIdle {
		if w.idleSince == 0 {
			w.idleSince = frame
		}
		if w.chain > 0 && frame-w.idleSince >= w.cfg.ResetFrames {
			w.chain = 0
			w.chainResets++
		}
	}
	w.frame = frame
}
