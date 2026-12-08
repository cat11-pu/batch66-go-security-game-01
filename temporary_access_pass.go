package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"sync"
	"time"
)

// Errors reported while issuing, redeeming and voiding temporary passes.
var (
	ErrInvalidPassRequest  = errors.New("invalid pass request")
	ErrPassExists          = errors.New("temporary pass already issued")
	ErrPassUnknown         = errors.New("temporary pass not found")
	ErrWindowTooLong       = errors.New("activation window exceeds the configured bound")
	ErrPassNotYetActive    = errors.New("temporary pass not yet active")
	ErrPassExpired         = errors.New("temporary pass outside its activation window")
	ErrPassRedeemed        = errors.New("temporary pass already redeemed")
	ErrPassPurpose         = errors.New("temporary pass purpose mismatch")
	ErrDeviceBound         = errors.New("device already bound to another pass")
	ErrPassNotRedeemed     = errors.New("temporary pass has not been redeemed")
	ErrStrongFactorMissing = errors.New("strong factor not enrolled")
	ErrPassVoided          = errors.New("temporary pass voided")
	ErrSessionUnknown      = errors.New("session not found")
	ErrBadSnapshot         = errors.New("malformed pass snapshot")
)

// PassConfig carries the bound on the activation window a pass may request.
type PassConfig struct {
	MaxWindow time.Duration
}

// PassRequest is the administrator request that issues one temporary pass.
type PassRequest struct {
	PassID    string
	Subject   string
	Purpose   string
	NotBefore time.Time
	NotAfter  time.Time
}

// PassState is the lifecycle state of one temporary pass.
type PassState string

// Pass states.
const (
	PassIssuedState   PassState = "issued"
	PassRedeemedState PassState = "redeemed"
	PassEnrolledState PassState = "enrolled"
	PassVoidedState   PassState = "voided"
)

// PassRecord is the stored state of one temporary pass.
type PassRecord struct {
	PassID          string
	Subject         string
	Purpose         string
	NotBefore       time.Time
	NotAfter        time.Time
	State           PassState
	DeviceID        string
	SessionID       string
	RedeemedAt      time.Time
	StrongFactor    string
	StrongFactorAt  time.Time
	VoidedAt        time.Time
	RedemptionCount int
}

// Redemption is the session handed out after a pass is redeemed.
type Redemption struct {
	SessionID    string
	PassID       string
	Subject      string
	DeviceID     string
	StrongFactor bool
	IssuedAt     time.Time
}

// PassStats reports the counters kept for temporary passes.
type PassStats struct {
	Total    int
	Issued   int
	Redeemed int
	Enrolled int
	Voided   int
	Sessions int
	Devices  int
}

const snapshotVersion = 1

// sessionState is the active-session index entry. A session is created by a
// successful redemption and continues as the long-term session once the
// strong factor is enrolled and the long-term session is issued.
type sessionState struct {
	SessionID string    `json:"session_id"`
	PassID    string    `json:"pass_id"`
	DeviceID  string    `json:"device_id"`
	Strong    bool      `json:"strong"`
	IssuedAt  time.Time `json:"issued_at"`
}

// snapshotEnvelope is the portable representation of the whole store.
type snapshotEnvelope struct {
	Version  int                     `json:"version"`
	Seq      uint64                  `json:"seq"`
	Passes   []PassRecord            `json:"passes"`
	Sessions map[string]sessionState `json:"sessions"`
	Devices  map[string]string       `json:"devices"`
}

// TemporaryAccessPass issues, redeems and voids temporary passes that carry an
// activation window and a single purpose.
type TemporaryAccessPass struct {
	cfg      PassConfig
	now      time.Time
	mu       sync.Mutex
	passes   map[string]PassRecord
	sessions map[string]sessionState
	devices  map[string]string
	seq      uint64
}

// NewTemporaryAccessPass builds an empty pass store with the given bound.
func NewTemporaryAccessPass(cfg PassConfig) *TemporaryAccessPass {
	return &TemporaryAccessPass{
		cfg:      cfg,
		passes:   make(map[string]PassRecord),
		sessions: make(map[string]sessionState),
		devices:  make(map[string]string),
	}
}

// Config returns the limits the store was built with.
func (p *TemporaryAccessPass) Config() PassConfig {
	return p.cfg
}

// SetNow moves the module clock used for window checks and timestamps.
func (p *TemporaryAccessPass) SetNow(now time.Time) {
	p.mu.Lock()
	p.now = now
	p.mu.Unlock()
}

// currentTime returns the injected clock, falling back to the wall clock when
// no deterministic clock has been installed. The caller must hold p.mu.
func (p *TemporaryAccessPass) currentTime() time.Time {
	if p.now.IsZero() {
		return time.Now()
	}
	return p.now
}

// Issue records one temporary pass with the requested activation window.
func (p *TemporaryAccessPass) Issue(req PassRequest) (PassRecord, error) {
	if req.PassID == "" || req.Subject == "" || req.Purpose == "" {
		return PassRecord{}, ErrInvalidPassRequest
	}
	if req.NotBefore.IsZero() || req.NotAfter.IsZero() || !req.NotAfter.After(req.NotBefore) {
		return PassRecord{}, ErrInvalidPassRequest
	}
	if req.NotAfter.Sub(req.NotBefore) > p.cfg.MaxWindow {
		return PassRecord{}, ErrWindowTooLong
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	if _, exists := p.passes[req.PassID]; exists {
		return PassRecord{}, ErrPassExists
	}

	record := PassRecord{
		PassID:    req.PassID,
		Subject:   req.Subject,
		Purpose:   req.Purpose,
		NotBefore: req.NotBefore,
		NotAfter:  req.NotAfter,
		State:     PassIssuedState,
	}
	p.passes[req.PassID] = record
	return record, nil
}

// Redeem exchanges a pass for one device-bound session.
func (p *TemporaryAccessPass) Redeem(passID, deviceID, purpose string) (Redemption, error) {
	if passID == "" || deviceID == "" || purpose == "" {
		return Redemption{}, ErrInvalidPassRequest
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	record, ok := p.passes[passID]
	if !ok {
		return Redemption{}, ErrPassUnknown
	}

	now := p.currentTime()

	// The window is fixed at issue time and fails closed outside it. The
	// start boundary is inclusive and the end boundary is exclusive, so
	// reaching NotAfter is treated as expired.
	if now.Before(record.NotBefore) {
		return Redemption{}, ErrPassNotYetActive
	}
	if !now.Before(record.NotAfter) {
		return Redemption{}, ErrPassExpired
	}

	switch record.State {
	case PassVoidedState:
		return Redemption{}, ErrPassVoided
	case PassRedeemedState, PassEnrolledState:
		return Redemption{}, ErrPassRedeemed
	case PassIssuedState:
	default:
		return Redemption{}, ErrPassRedeemed
	}

	if purpose != record.Purpose {
		return Redemption{}, ErrPassPurpose
	}

	// The device binding is established at redemption and released only when
	// the pass is voided; closing the session leaves it occupied.
	if boundPassID, bound := p.devices[deviceID]; bound && boundPassID != passID {
		return Redemption{}, ErrDeviceBound
	}

	p.seq++
	sessionID := fmt.Sprintf("tap-session-%d", p.seq)

	record.State = PassRedeemedState
	record.DeviceID = deviceID
	record.SessionID = sessionID
	record.RedeemedAt = now
	record.RedemptionCount = 1
	p.passes[passID] = record

	p.sessions[sessionID] = sessionState{
		SessionID: sessionID,
		PassID:    passID,
		DeviceID:  deviceID,
		Strong:    false,
		IssuedAt:  now,
	}
	p.devices[deviceID] = passID

	return Redemption{
		SessionID:    sessionID,
		PassID:       passID,
		Subject:      record.Subject,
		DeviceID:     deviceID,
		StrongFactor: false,
		IssuedAt:     now,
	}, nil
}

// EnrollStrongFactor records the strong factor of an already redeemed pass.
func (p *TemporaryAccessPass) EnrollStrongFactor(passID, method string) (PassRecord, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	record, ok := p.passes[passID]
	if !ok {
		return PassRecord{}, ErrPassUnknown
	}

	switch record.State {
	case PassVoidedState:
		return PassRecord{}, ErrPassVoided
	case PassIssuedState:
		return PassRecord{}, ErrPassNotRedeemed
	case PassRedeemedState:
		record.StrongFactor = method
		record.StrongFactorAt = p.currentTime()
		record.State = PassEnrolledState
		p.passes[passID] = record
	case PassEnrolledState:
		// Repeated enrollment is idempotent and keeps the original timestamp.
	}

	return record, nil
}

// RequestLongTermSession returns the long-term session of a pass whose strong
// factor has been enrolled. The temporary pass is voided once the session is
// issued and its device binding is released.
func (p *TemporaryAccessPass) RequestLongTermSession(passID string) (Redemption, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	record, ok := p.passes[passID]
	if !ok {
		return Redemption{}, ErrPassUnknown
	}

	if record.State == PassVoidedState {
		return Redemption{}, ErrPassVoided
	}
	if record.State != PassEnrolledState {
		return Redemption{}, ErrStrongFactorMissing
	}

	now := p.currentTime()

	// The long-term session continues the single bound session, now marked
	// with a completed strong factor.
	sessionID := record.SessionID
	if sessionID == "" {
		p.seq++
		sessionID = fmt.Sprintf("tap-session-%d", p.seq)
		record.SessionID = sessionID
	}

	p.sessions[sessionID] = sessionState{
		SessionID: sessionID,
		PassID:    passID,
		DeviceID:  record.DeviceID,
		Strong:    true,
		IssuedAt:  now,
	}

	record.State = PassVoidedState
	record.VoidedAt = now
	p.passes[passID] = record

	if record.DeviceID != "" {
		delete(p.devices, record.DeviceID)
	}

	return Redemption{
		SessionID:    sessionID,
		PassID:       passID,
		Subject:      record.Subject,
		DeviceID:     record.DeviceID,
		StrongFactor: true,
		IssuedAt:     now,
	}, nil
}

// CloseSession ends one session without changing the pass state or releasing
// the device binding.
func (p *TemporaryAccessPass) CloseSession(sessionID string) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if _, ok := p.sessions[sessionID]; !ok {
		return ErrSessionUnknown
	}
	delete(p.sessions, sessionID)
	return nil
}

// Void retires a pass and ends its session and device binding. Repeated
// voiding reports ErrPassVoided.
func (p *TemporaryAccessPass) Void(passID string) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	record, ok := p.passes[passID]
	if !ok {
		return ErrPassUnknown
	}
	if record.State == PassVoidedState {
		return ErrPassVoided
	}

	record.State = PassVoidedState
	record.VoidedAt = p.currentTime()
	p.passes[passID] = record

	if record.SessionID != "" {
		delete(p.sessions, record.SessionID)
	}
	if record.DeviceID != "" {
		delete(p.devices, record.DeviceID)
	}
	return nil
}

// Lookup returns the stored record of one pass.
func (p *TemporaryAccessPass) Lookup(passID string) (PassRecord, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	record, ok := p.passes[passID]
	return record, ok
}

// Stats reports passes, sessions and devices currently retained.
func (p *TemporaryAccessPass) Stats() PassStats {
	p.mu.Lock()
	defer p.mu.Unlock()

	stats := PassStats{
		Total:    len(p.passes),
		Sessions: len(p.sessions),
		Devices:  len(p.devices),
	}
	for _, record := range p.passes {
		switch record.State {
		case PassIssuedState:
			stats.Issued++
		case PassRedeemedState:
			stats.Redeemed++
		case PassEnrolledState:
			stats.Enrolled++
		case PassVoidedState:
			stats.Voided++
		}
	}
	return stats
}

// Snapshot exports passes, device bindings, sessions and counters.
func (p *TemporaryAccessPass) Snapshot() ([]byte, error) {
	p.mu.Lock()
	envelope := snapshotEnvelope{
		Version:  snapshotVersion,
		Seq:      p.seq,
		Passes:   make([]PassRecord, 0, len(p.passes)),
		Sessions: make(map[string]sessionState, len(p.sessions)),
		Devices:  make(map[string]string, len(p.devices)),
	}
	for _, record := range p.passes {
		envelope.Passes = append(envelope.Passes, record)
	}
	for sessionID, session := range p.sessions {
		envelope.Sessions[sessionID] = session
	}
	for deviceID, passID := range p.devices {
		envelope.Devices[deviceID] = passID
	}
	p.mu.Unlock()

	sort.Slice(envelope.Passes, func(i, j int) bool {
		return envelope.Passes[i].PassID < envelope.Passes[j].PassID
	})

	data, err := json.Marshal(envelope)
	if err != nil {
		return nil, fmt.Errorf("encode temporary pass snapshot: %w", err)
	}
	return data, nil
}

// Restore replaces the whole pass store from a snapshot. Malformed snapshots
// leave the current store untouched and report ErrBadSnapshot.
func (p *TemporaryAccessPass) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var envelope snapshotEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	if envelope.Version != snapshotVersion {
		return fmt.Errorf("%w: unsupported snapshot version %d", ErrBadSnapshot, envelope.Version)
	}

	passes := make(map[string]PassRecord, len(envelope.Passes))
	for _, record := range envelope.Passes {
		if record.PassID == "" {
			return fmt.Errorf("%w: snapshot contains a pass without an id", ErrBadSnapshot)
		}
		passes[record.PassID] = record
	}
	sessions := envelope.Sessions
	if sessions == nil {
		sessions = make(map[string]sessionState)
	}
	devices := envelope.Devices
	if devices == nil {
		devices = make(map[string]string)
	}

	p.mu.Lock()
	p.passes = passes
	p.sessions = sessions
	p.devices = devices
	p.seq = envelope.Seq
	p.mu.Unlock()
	return nil
}
