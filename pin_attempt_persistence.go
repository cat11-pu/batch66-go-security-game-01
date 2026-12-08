package task

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sync"
)

// Errors reported while loading, verifying and resetting the PIN attempt
// record.
var (
	ErrInvalidRequest     = errors.New("invalid request")
	ErrNotOpened          = errors.New("record not loaded")
	ErrNotProvisioned     = errors.New("pin not provisioned")
	ErrBlocked            = errors.New("attempts exhausted")
	ErrBadResetCredential = errors.New("reset credential mismatch")
	ErrPersistence        = errors.New("record persistence failed")
	ErrBadSnapshot        = errors.New("malformed pin record snapshot")
)

// snapshotVersion tags the wire format shared by the durable slot and
// Snapshot/Restore so foreign payloads are rejected instead of silently
// treated as empty records.
const snapshotVersion = 1

// PinConfig carries the number of attempts granted before the PIN blocks.
type PinConfig struct {
	MaxAttempts int
}

// RecordStore is the non-volatile slot holding the attempt record. Load
// returns a nil payload when no record has been written yet. Save must have
// completed before a failed attempt is reported.
type RecordStore interface {
	Load() ([]byte, error)
	Save(data []byte) error
}

// PinRecord is the durable part of the attempt state.
type PinRecord struct {
	Remaining       int
	Failures        int
	Blocked         bool
	LastFailureTick int64
	Transport       string
	Resets          int
}

// AttemptResult reports the outcome of one PIN verification.
type AttemptResult struct {
	Allowed   bool
	Remaining int
	Failures  int
	Blocked   bool
}

// PinStats reports verify and reset counts for the loaded record.
type PinStats struct {
	Verifications int
	Failures      int
	Blocked       bool
	Resets        int
}

// recordEnvelope is the serialized form persisted to the store and exchanged
// through Snapshot/Restore. PIN and reset credential material is kept only as
// SHA-256 digests so the durable record never exposes the secrets in plain
// text.
type recordEnvelope struct {
	Version         int    `json:"version"`
	Provisioned     bool   `json:"provisioned"`
	PINHash         string `json:"pin_hash"`
	ResetHash       string `json:"reset_hash"`
	Remaining       int    `json:"remaining"`
	Failures        int    `json:"failures"`
	Blocked         bool   `json:"blocked"`
	LastFailureTick int64  `json:"last_failure_tick"`
	Transport       string `json:"transport"`
	Resets          int    `json:"resets"`
	Tick            int64  `json:"tick"`
	Verifications   int    `json:"verifications"`
	SessionFailures int    `json:"session_failures"`
	SessionResets   int    `json:"session_resets"`
}

// PinAttemptPersistence owns the PIN attempt record, its durable slot and the
// reset credential that clears a blocked state.
type PinAttemptPersistence struct {
	cfg   PinConfig
	store RecordStore

	mu      sync.Mutex
	opened  bool
	faulted bool
	tick    int64
	env     recordEnvelope
	verifs  int
	fails   int
	sresets int
}

// NewPinAttemptPersistence builds a closed attempt record around one store.
func NewPinAttemptPersistence(cfg PinConfig, store RecordStore) *PinAttemptPersistence {
	return &PinAttemptPersistence{cfg: cfg, store: store}
}

// Config returns the attempt bound the record was built with.
func (p *PinAttemptPersistence) Config() PinConfig {
	return p.cfg
}

// SetTick moves the logical clock forward. Moving it backwards is rejected.
// It is available before Open so a freshly powered device can set its clock
// before loading the durable record.
func (p *PinAttemptPersistence) SetTick(tick int64) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if tick < p.tick {
		return ErrInvalidRequest
	}
	p.tick = tick
	return nil
}

// Tick returns the current logical clock.
func (p *PinAttemptPersistence) Tick() int64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.tick
}

// Open loads the durable record into memory. An empty slot means no record
// has ever been written and initializes a fresh record at the maximum attempt
// count. Reopening after a persistence fault is the only way out of the
// fail-closed state.
func (p *PinAttemptPersistence) Open() error {
	p.mu.Lock()
	defer p.mu.Unlock()

	data, err := p.store.Load()
	if err != nil {
		p.faulted = true
		return ErrPersistence
	}

	env := recordEnvelope{Version: snapshotVersion, Remaining: p.cfg.MaxAttempts}
	if len(data) > 0 {
		env, err = decodeEnvelope(data)
		if err != nil {
			p.faulted = true
			return ErrPersistence
		}
	}

	p.env = env
	p.opened = true
	p.faulted = false
	p.verifs = 0
	p.fails = 0
	p.sresets = 0
	if env.Tick > p.tick {
		p.tick = env.Tick
	}
	return nil
}

// SetPIN provisions the first PIN and returns the initial reset credential.
func (p *PinAttemptPersistence) SetPIN(pin string) (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := p.guardLocked(); err != nil {
		return "", err
	}
	if pin == "" || p.cfg.MaxAttempts <= 0 {
		return "", ErrInvalidRequest
	}
	if p.env.Provisioned {
		return "", ErrInvalidRequest
	}

	credential, err := newCredential()
	if err != nil {
		return "", p.markFaultLocked()
	}

	p.env.Provisioned = true
	p.env.PINHash = digest(pin)
	p.env.ResetHash = digest(credential)
	p.env.Remaining = p.cfg.MaxAttempts
	p.env.Failures = 0
	p.env.Blocked = false
	p.env.LastFailureTick = 0
	if err := p.persistLocked(); err != nil {
		return "", err
	}
	return credential, nil
}

// Verify checks one PIN and reports the remaining attempts. Every outcome is
// written to the durable slot before it is returned, so a power loss cannot
// roll back a failure that the caller already observed.
func (p *PinAttemptPersistence) Verify(pin string) (AttemptResult, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := p.guardLocked(); err != nil {
		return AttemptResult{}, err
	}
	if !p.env.Provisioned {
		return AttemptResult{}, ErrNotProvisioned
	}
	if p.env.Blocked {
		return AttemptResult{}, ErrBlocked
	}

	p.verifs++
	if matchDigest(p.env.PINHash, pin) {
		p.env.Remaining = p.cfg.MaxAttempts
		p.env.Failures = 0
		p.env.LastFailureTick = 0
		if err := p.persistLocked(); err != nil {
			return AttemptResult{}, err
		}
		return AttemptResult{
			Allowed:   true,
			Remaining: p.env.Remaining,
			Failures:  p.env.Failures,
			Blocked:   p.env.Blocked,
		}, nil
	}

	p.fails++
	p.env.Remaining--
	p.env.Failures++
	p.env.LastFailureTick = p.tick
	if p.env.Remaining <= 0 {
		p.env.Remaining = 0
		p.env.Blocked = true
	}
	if err := p.persistLocked(); err != nil {
		return AttemptResult{}, err
	}
	return AttemptResult{
		Allowed:   false,
		Remaining: p.env.Remaining,
		Failures:  p.env.Failures,
		Blocked:   p.env.Blocked,
	}, nil
}

// Remaining returns the remaining attempts of the loaded record.
func (p *PinAttemptPersistence) Remaining() (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := p.guardLocked(); err != nil {
		return 0, err
	}
	return p.env.Remaining, nil
}

// Blocked reports whether the loaded record is blocked.
func (p *PinAttemptPersistence) Blocked() (bool, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := p.guardLocked(); err != nil {
		return false, err
	}
	return p.env.Blocked, nil
}

// Reset clears the record with the current reset credential, installs a new
// PIN and returns a fresh reset credential. The previous credential is
// revoked immediately and cannot be reused.
func (p *PinAttemptPersistence) Reset(resetCredential, newPIN string) (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := p.guardLocked(); err != nil {
		return "", err
	}
	if newPIN == "" {
		return "", ErrInvalidRequest
	}
	if !p.env.Provisioned || !matchDigest(p.env.ResetHash, resetCredential) {
		return "", ErrBadResetCredential
	}

	fresh, err := newCredential()
	if err != nil {
		return "", p.markFaultLocked()
	}

	p.env.PINHash = digest(newPIN)
	p.env.ResetHash = digest(fresh)
	p.env.Remaining = p.cfg.MaxAttempts
	p.env.Failures = 0
	p.env.Blocked = false
	p.env.LastFailureTick = 0
	p.env.Resets++
	p.sresets++
	if err := p.persistLocked(); err != nil {
		return "", err
	}
	return fresh, nil
}

// SetTransport records the transport layer that carried the latest attempt.
// It only changes the record field: remaining attempts and the blocked flag
// are untouched.
func (p *PinAttemptPersistence) SetTransport(name string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := p.guardLocked(); err != nil {
		return err
	}
	if name == "" {
		return ErrInvalidRequest
	}
	p.env.Transport = name
	return p.persistLocked()
}

// Record returns the durable attempt record without any PIN or reset
// credential material.
func (p *PinAttemptPersistence) Record() (PinRecord, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := p.guardLocked(); err != nil {
		return PinRecord{}, err
	}
	return PinRecord{
		Remaining:       p.env.Remaining,
		Failures:        p.env.Failures,
		Blocked:         p.env.Blocked,
		LastFailureTick: p.env.LastFailureTick,
		Transport:       p.env.Transport,
		Resets:          p.env.Resets,
	}, nil
}

// Stats reports verify and reset counts accumulated since the record was
// loaded into this instance.
func (p *PinAttemptPersistence) Stats() PinStats {
	p.mu.Lock()
	defer p.mu.Unlock()
	return PinStats{
		Verifications: p.verifs,
		Failures:      p.fails,
		Blocked:       p.env.Blocked,
		Resets:        p.sresets,
	}
}

// Snapshot exports the attempt record, PIN and reset credential digests and
// the counters so a peer instance can resume exactly where this one stopped.
func (p *PinAttemptPersistence) Snapshot() ([]byte, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := p.guardLocked(); err != nil {
		return nil, err
	}
	return p.encodeLocked()
}

// Restore loads a snapshot into memory and writes it back to the store. Empty
// or unrecognized payloads are rejected with ErrBadSnapshot and leave the
// current state untouched.
func (p *PinAttemptPersistence) Restore(data []byte) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.faulted {
		return ErrPersistence
	}

	env, err := decodeEnvelope(data)
	if err != nil {
		return ErrBadSnapshot
	}

	encoded, err := json.Marshal(env)
	if err != nil {
		return p.markFaultLocked()
	}
	if err := p.store.Save(encoded); err != nil {
		return p.markFaultLocked()
	}

	p.env = env
	p.opened = true
	p.verifs = 0
	p.fails = 0
	p.sresets = 0
	if env.Tick > p.tick {
		p.tick = env.Tick
	}
	return nil
}

// guardLocked enforces the open gate and the fail-closed fault state for
// every record-touching operation.
func (p *PinAttemptPersistence) guardLocked() error {
	if !p.opened {
		return ErrNotOpened
	}
	if p.faulted {
		return ErrPersistence
	}
	return nil
}

// persistLocked serializes the current envelope and forces it into the
// non-volatile slot before any state change is reported to the caller. A save
// failure latches the fault state.
func (p *PinAttemptPersistence) persistLocked() error {
	data, err := p.encodeLocked()
	if err != nil {
		return p.markFaultLocked()
	}
	if err := p.store.Save(data); err != nil {
		return p.markFaultLocked()
	}
	return nil
}

func (p *PinAttemptPersistence) encodeLocked() ([]byte, error) {
	env := p.env
	env.Version = snapshotVersion
	env.Tick = p.tick
	env.Verifications = p.verifs
	env.SessionFailures = p.fails
	env.SessionResets = p.sresets
	return json.Marshal(&env)
}

func (p *PinAttemptPersistence) markFaultLocked() error {
	p.faulted = true
	return ErrPersistence
}

func decodeEnvelope(data []byte) (recordEnvelope, error) {
	var env recordEnvelope
	if len(data) == 0 {
		return env, ErrBadSnapshot
	}
	if err := json.Unmarshal(data, &env); err != nil {
		return env, ErrBadSnapshot
	}
	if env.Version != snapshotVersion {
		return env, ErrBadSnapshot
	}
	if env.Provisioned {
		if env.PINHash == "" || env.ResetHash == "" {
			return env, ErrBadSnapshot
		}
		if _, err := hex.DecodeString(env.PINHash); err != nil {
			return env, ErrBadSnapshot
		}
		if _, err := hex.DecodeString(env.ResetHash); err != nil {
			return env, ErrBadSnapshot
		}
	}
	if env.Remaining < 0 || env.Failures < 0 || env.Resets < 0 {
		return env, ErrBadSnapshot
	}
	if env.Blocked && env.Remaining != 0 {
		return env, ErrBadSnapshot
	}
	return env, nil
}

func digest(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])
}

func matchDigest(hash, secret string) bool {
	want, err := hex.DecodeString(hash)
	if err != nil {
		return false
	}
	sum := sha256.Sum256([]byte(secret))
	return subtle.ConstantTimeCompare(want, sum[:]) == 1
}

func newCredential() (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw), nil
}
