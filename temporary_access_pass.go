package task

import (
	"errors"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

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

// TemporaryAccessPass issues, redeems and voids temporary passes that carry an
// activation window and a single purpose.
type TemporaryAccessPass struct {
	cfg PassConfig
	now time.Time
	mu  sync.Mutex
}

// NewTemporaryAccessPass builds an empty pass store with the given bound.
func NewTemporaryAccessPass(cfg PassConfig) *TemporaryAccessPass {
	return &TemporaryAccessPass{cfg: cfg}
}

// Config returns the limits the store was built with.
func (p *TemporaryAccessPass) Config() PassConfig {
	return p.cfg
}

// SetNow moves the module clock used for window checks and timestamps.
func (p *TemporaryAccessPass) SetNow(now time.Time) {
	p.now = now
}

// Issue records one temporary pass with the requested activation window.
func (p *TemporaryAccessPass) Issue(req PassRequest) (PassRecord, error) {
	return PassRecord{}, errNotImplemented
}

// Redeem exchanges a pass for one device-bound session.
func (p *TemporaryAccessPass) Redeem(passID, deviceID, purpose string) (Redemption, error) {
	return Redemption{}, errNotImplemented
}

// EnrollStrongFactor records the strong factor of an already redeemed pass.
func (p *TemporaryAccessPass) EnrollStrongFactor(passID, method string) (PassRecord, error) {
	return PassRecord{}, errNotImplemented
}

// RequestLongTermSession returns the long-term session of a pass whose strong
// factor has been enrolled.
func (p *TemporaryAccessPass) RequestLongTermSession(passID string) (Redemption, error) {
	return Redemption{}, errNotImplemented
}

// CloseSession ends one session without changing the pass state.
func (p *TemporaryAccessPass) CloseSession(sessionID string) error {
	return errNotImplemented
}

// Void retires a pass and releases its device binding.
func (p *TemporaryAccessPass) Void(passID string) error {
	return errNotImplemented
}

// Lookup returns the stored record of one pass.
func (p *TemporaryAccessPass) Lookup(passID string) (PassRecord, bool) {
	return PassRecord{}, false
}

// Stats reports passes, sessions and devices currently retained.
func (p *TemporaryAccessPass) Stats() PassStats {
	return PassStats{}
}

// Snapshot exports passes, device bindings, sessions and counters.
func (p *TemporaryAccessPass) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole pass store from a snapshot.
func (p *TemporaryAccessPass) Restore(data []byte) error {
	return errNotImplemented
}
