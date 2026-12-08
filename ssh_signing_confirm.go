package task

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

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
	cfg           SigningConfig
	now           time.Time
	mu            sync.Mutex
	keys          map[string]SigningKey
	requests      map[string]PendingSignRequest
	confirmations map[string]Confirmation
	useCounts     map[string]int
	rejected      int
	confirmSeq    int
}

// NewSshSigningConfirm builds an empty signing service with the given
// configuration.
func NewSshSigningConfirm(cfg SigningConfig) *SshSigningConfirm {
	return &SshSigningConfirm{
		cfg:           cfg,
		keys:          make(map[string]SigningKey),
		requests:      make(map[string]PendingSignRequest),
		confirmations: make(map[string]Confirmation),
		useCounts:     make(map[string]int),
	}
}

// Config returns the limits the service was built with.
func (s *SshSigningConfirm) Config() SigningConfig {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg
}

// SetNow moves the module clock used for windows and expiry checks.
func (s *SshSigningConfirm) SetNow(now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.now = now
}

// RegisterKey records one signing key with its validity window and use
// budget.
func (s *SshSigningConfirm) RegisterKey(key SigningKey) error {
	if strings.TrimSpace(key.KeyID) == "" || strings.TrimSpace(key.Fingerprint) == "" ||
		key.MaxUses < 0 || key.NotAfter.Before(key.NotBefore) {
		return ErrInvalidRequest
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.keys[key.KeyID]; exists {
		return ErrKeyExists
	}
	s.keys[key.KeyID] = key
	return nil
}

// LookupKey returns one registered signing key.
func (s *SshSigningConfirm) LookupKey(keyID string) (SigningKey, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	key, ok := s.keys[keyID]
	return key, ok
}

// Submit stores one signing request and returns the pending record.
func (s *SshSigningConfirm) Submit(req SignRequest) (PendingSignRequest, error) {
	if strings.TrimSpace(req.RequestID) == "" || strings.TrimSpace(req.KeyID) == "" ||
		strings.TrimSpace(req.SessionID) == "" || !isLowerHexDigest(req.Digest) {
		return PendingSignRequest{}, ErrInvalidRequest
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	key, ok := s.keys[req.KeyID]
	if !ok {
		return PendingSignRequest{}, ErrKeyNotFound
	}
	now := s.clockLocked()
	if now.After(key.NotAfter) {
		return PendingSignRequest{}, ErrKeyExpired
	}
	if _, exists := s.requests[req.RequestID]; exists {
		return PendingSignRequest{}, ErrRequestExists
	}
	pending := PendingSignRequest{
		RequestID:   req.RequestID,
		KeyID:       req.KeyID,
		SessionID:   req.SessionID,
		Digest:      req.Digest,
		SubmittedAt: now,
	}
	s.requests[req.RequestID] = pending
	return pending, nil
}

// LookupRequest returns one pending request that has not been signed yet.
func (s *SshSigningConfirm) LookupRequest(requestID string) (PendingSignRequest, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	pending, ok := s.requests[requestID]
	if !ok || pending.Signed {
		return PendingSignRequest{}, false
	}
	return pending, true
}

// Confirm records one independent confirmation bound to the request session
// and data digest.
func (s *SshSigningConfirm) Confirm(requestID, sessionID, digest string) (Confirmation, error) {
	if strings.TrimSpace(requestID) == "" || strings.TrimSpace(sessionID) == "" ||
		strings.TrimSpace(digest) == "" {
		return Confirmation{}, ErrInvalidRequest
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	pending, ok := s.requests[requestID]
	if !ok {
		return Confirmation{}, ErrRequestNotFound
	}
	if pending.Signed {
		return Confirmation{}, ErrRequestSigned
	}
	if pending.SessionID != sessionID || pending.Digest != digest {
		return Confirmation{}, ErrConfirmBinding
	}
	now := s.clockLocked()
	s.confirmSeq++
	sum := sha256.Sum256([]byte(fmt.Sprintf(
		"%s|%s|%s|%d|%d", requestID, sessionID, digest, now.UnixNano(), s.confirmSeq)))
	confirmation := Confirmation{
		ConfirmID:   "conf_" + hex.EncodeToString(sum[:]),
		RequestID:   requestID,
		SessionID:   sessionID,
		Digest:      digest,
		ConfirmedAt: now,
	}
	s.confirmations[confirmation.ConfirmID] = confirmation
	return confirmation, nil
}

// Sign consumes one confirmation and produces one signature for the request.
func (s *SshSigningConfirm) Sign(requestID, confirmID string) (Signature, error) {
	if strings.TrimSpace(requestID) == "" || strings.TrimSpace(confirmID) == "" {
		return Signature{}, ErrInvalidRequest
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	reject := func(err error) (Signature, error) {
		s.rejected++
		return Signature{}, err
	}
	pending, ok := s.requests[requestID]
	if !ok {
		return reject(ErrRequestNotFound)
	}
	if pending.Signed {
		return reject(ErrRequestSigned)
	}
	confirmation, ok := s.confirmations[confirmID]
	if !ok {
		return reject(ErrConfirmNotFound)
	}
	if confirmation.RequestID != pending.RequestID ||
		confirmation.SessionID != pending.SessionID ||
		confirmation.Digest != pending.Digest {
		return reject(ErrConfirmBinding)
	}
	if confirmation.Consumed {
		return reject(ErrConfirmConsumed)
	}
	now := s.clockLocked()
	if s.cfg.ConfirmWindow > 0 && now.Sub(confirmation.ConfirmedAt) > s.cfg.ConfirmWindow {
		return reject(ErrConfirmExpired)
	}
	key, ok := s.keys[pending.KeyID]
	if !ok {
		return reject(ErrKeyNotFound)
	}
	if now.After(key.NotAfter) {
		return reject(ErrKeyExpired)
	}
	if limit, bounded := s.keyBudgetLocked(key); bounded && s.useCounts[key.KeyID] >= limit {
		return reject(ErrKeyBudget)
	}

	confirmation.Consumed = true
	s.confirmations[confirmID] = confirmation
	pending.Signed = true
	s.requests[requestID] = pending
	s.useCounts[key.KeyID]++
	return Signature{
		RequestID: pending.RequestID,
		KeyID:     pending.KeyID,
		SessionID: pending.SessionID,
		Digest:    pending.Digest,
		Blob:      signatureBlob(pending.KeyID, pending.SessionID, pending.Digest, pending.RequestID),
		CreatedAt: now,
	}, nil
}

// Stats reports keys, requests, signatures, confirmations and rejections.
func (s *SshSigningConfirm) Stats() SigningStats {
	s.mu.Lock()
	defer s.mu.Unlock()
	stats := SigningStats{
		Keys:          len(s.keys),
		Requests:      len(s.requests),
		Confirmations: len(s.confirmations),
		Rejected:      s.rejected,
	}
	for _, pending := range s.requests {
		if pending.Signed {
			stats.Signed++
		} else {
			stats.Pending++
		}
	}
	return stats
}

// Snapshot exports keys, requests, confirmations, use counters and stats.
func (s *SshSigningConfirm) Snapshot() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	snapshot := signingSnapshot{
		Version:       snapshotVersion,
		Config:        s.cfg,
		Keys:          make([]SigningKey, 0, len(s.keys)),
		Requests:      make([]PendingSignRequest, 0, len(s.requests)),
		Confirmations: make([]Confirmation, 0, len(s.confirmations)),
		UseCounts:     make(map[string]int, len(s.useCounts)),
		Rejected:      s.rejected,
		ConfirmSeq:    s.confirmSeq,
	}
	for _, key := range s.keys {
		snapshot.Keys = append(snapshot.Keys, key)
	}
	for _, pending := range s.requests {
		snapshot.Requests = append(snapshot.Requests, pending)
	}
	for _, confirmation := range s.confirmations {
		snapshot.Confirmations = append(snapshot.Confirmations, confirmation)
	}
	for keyID, count := range s.useCounts {
		snapshot.UseCounts[keyID] = count
	}
	return json.Marshal(snapshot)
}

// Restore replaces the whole signing service state from a snapshot.
func (s *SshSigningConfirm) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}
	var snapshot signingSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil || snapshot.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	keys := make(map[string]SigningKey, len(snapshot.Keys))
	for _, key := range snapshot.Keys {
		keys[key.KeyID] = key
	}
	requests := make(map[string]PendingSignRequest, len(snapshot.Requests))
	for _, pending := range snapshot.Requests {
		requests[pending.RequestID] = pending
	}
	confirmations := make(map[string]Confirmation, len(snapshot.Confirmations))
	for _, confirmation := range snapshot.Confirmations {
		confirmations[confirmation.ConfirmID] = confirmation
	}
	useCounts := make(map[string]int, len(snapshot.UseCounts))
	for keyID, count := range snapshot.UseCounts {
		useCounts[keyID] = count
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.cfg = snapshot.Config
	s.keys = keys
	s.requests = requests
	s.confirmations = confirmations
	s.useCounts = useCounts
	s.rejected = snapshot.Rejected
	s.confirmSeq = snapshot.ConfirmSeq
	return nil
}

const snapshotVersion = 1

type signingSnapshot struct {
	Version       int                  `json:"version"`
	Config        SigningConfig        `json:"config"`
	Keys          []SigningKey         `json:"keys"`
	Requests      []PendingSignRequest `json:"requests"`
	Confirmations []Confirmation       `json:"confirmations"`
	UseCounts     map[string]int       `json:"use_counts"`
	Rejected      int                  `json:"rejected"`
	ConfirmSeq    int                  `json:"confirm_seq"`
}

func (s *SshSigningConfirm) clockLocked() time.Time {
	if s.now.IsZero() {
		return time.Now()
	}
	return s.now
}

func (s *SshSigningConfirm) keyBudgetLocked(key SigningKey) (int, bool) {
	if key.MaxUses > 0 {
		return key.MaxUses, true
	}
	if s.cfg.MaxSignaturesPerKey > 0 {
		return s.cfg.MaxSignaturesPerKey, true
	}
	return 0, false
}

func isLowerHexDigest(digest string) bool {
	if len(digest) != 64 {
		return false
	}
	for i := 0; i < len(digest); i++ {
		c := digest[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

func signatureBlob(keyID, sessionID, digest, requestID string) string {
	h := sha256.New()
	fmt.Fprintf(h, "%s\n%s\n%s\n%s", keyID, sessionID, digest, requestID)
	return "sha256:" + hex.EncodeToString(h.Sum(nil))
}
