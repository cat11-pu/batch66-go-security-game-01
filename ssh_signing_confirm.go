package task

import (
	"errors"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering signing keys, submitting signing
// requests, confirming them and producing signatures.
var (
	ErrInvalidRequest  = errors.New("invalid signing request")
	ErrKeyExists       = errors.New("signing key already registered")
	ErrKeyNotFound     = errors.New("signing key not found")
	ErrKeyExpired      = errors.New("signing key expired")
	ErrKeyBudget       = errors.New("signing key use budget exhausted")
	ErrRequestExists   = errors.New("signing request already submitted")
	ErrRequestNotFound = errors.New("signing request not found")
	ErrRequestSigned   = errors.New("signing request already signed")
	ErrConfirmNotFound = errors.New("confirmation not found")
	ErrConfirmBinding  = errors.New("confirmation binding mismatch")
	ErrConfirmConsumed = errors.New("confirmation already consumed")
	ErrConfirmExpired  = errors.New("confirmation window elapsed")
	ErrBadSnapshot     = errors.New("malformed signing snapshot")
)

// SigningConfig carries the confirmation window and the default per key
// signature budget. Non-positive values disable the corresponding limit.
type SigningConfig struct {
	ConfirmWindow       time.Duration
	MaxSignaturesPerKey int
}

// SigningKey is one key the signing service may use.
type SigningKey struct {
	KeyID       string
	Fingerprint string
	NotBefore   time.Time
	NotAfter    time.Time
	MaxUses     int
}

// SignRequest is one request submitted by a client. It carries only the data
// digest, never the original data.
type SignRequest struct {
	RequestID string
	KeyID     string
	SessionID string
	Digest    string
}

// PendingSignRequest is one stored request awaiting an independent
// confirmation.
type PendingSignRequest struct {
	RequestID   string
	KeyID       string
	SessionID   string
	Digest      string
	SubmittedAt time.Time
	Signed      bool
}

// Confirmation records that the key holder approved one request session and
// one data digest.
type Confirmation struct {
	ConfirmID   string
	RequestID   string
	SessionID   string
	Digest      string
	ConfirmedAt time.Time
	Consumed    bool
}

// Signature is the result of one signing operation. It never contains the
// original request data.
type Signature struct {
	RequestID string
	KeyID     string
	SessionID string
	Digest    string
	Blob      string
	CreatedAt time.Time
}

// SigningStats reports keys, requests, signatures and rejections.
type SigningStats struct {
	Keys          int
	Requests      int
	Pending       int
	Signed        int
	Confirmations int
	Rejected      int
}

// SshSigningConfirm owns signing keys, pending requests, holder confirmations
// and per key use counters.
type SshSigningConfirm struct {
	cfg SigningConfig
	now time.Time
	mu  sync.Mutex
}

// NewSshSigningConfirm builds an empty signing service with the given
// configuration.
func NewSshSigningConfirm(cfg SigningConfig) *SshSigningConfirm {
	return &SshSigningConfirm{cfg: cfg}
}

// Config returns the limits the service was built with.
func (s *SshSigningConfirm) Config() SigningConfig {
	return s.cfg
}

// SetNow moves the module clock used for windows and expiry checks.
func (s *SshSigningConfirm) SetNow(now time.Time) {
	s.now = now
}

// RegisterKey records one signing key with its validity window and use
// budget.
func (s *SshSigningConfirm) RegisterKey(key SigningKey) error {
	return errNotImplemented
}

// LookupKey returns one registered signing key.
func (s *SshSigningConfirm) LookupKey(keyID string) (SigningKey, bool) {
	return SigningKey{}, false
}

// Submit stores one signing request and returns the pending record.
func (s *SshSigningConfirm) Submit(req SignRequest) (PendingSignRequest, error) {
	return PendingSignRequest{}, errNotImplemented
}

// LookupRequest returns one pending request that has not been signed yet.
func (s *SshSigningConfirm) LookupRequest(requestID string) (PendingSignRequest, bool) {
	return PendingSignRequest{}, false
}

// Confirm records one independent confirmation bound to the request session
// and data digest.
func (s *SshSigningConfirm) Confirm(requestID, sessionID, digest string) (Confirmation, error) {
	return Confirmation{}, errNotImplemented
}

// Sign consumes one confirmation and produces one signature for the request.
func (s *SshSigningConfirm) Sign(requestID, confirmID string) (Signature, error) {
	return Signature{}, errNotImplemented
}

// Stats reports keys, requests, signatures, confirmations and rejections.
func (s *SshSigningConfirm) Stats() SigningStats {
	return SigningStats{}
}

// Snapshot exports keys, requests, confirmations, use counters and stats.
func (s *SshSigningConfirm) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole signing service state from a snapshot.
func (s *SshSigningConfirm) Restore(data []byte) error {
	return errNotImplemented
}
