package task

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"
)

// Errors reported while registering issuers, origins and accounts and while
// brokering account selections and one-time assertions.
var (
	ErrInvalidRequest  = errors.New("invalid request")
	ErrIssuerExists    = errors.New("issuer already registered")
	ErrIssuerNotFound  = errors.New("issuer not registered")
	ErrOriginExists    = errors.New("origin already registered")
	ErrAccountExists   = errors.New("account already registered")
	ErrAccountNotFound = errors.New("account not registered")
	ErrEmptyResult     = errors.New("no result")
	ErrSelectionBudget = errors.New("pending selection budget exhausted")
	ErrBadSnapshot     = errors.New("malformed assertion broker snapshot")
)

const (
	fedcmSnapshotMagic    = "gsb/batch66-go-safety-auth-05/fedcm-assertion-broker"
	fedcmSnapshotVersion  = 1
	fedcmDefaultAssertTTL = 5 * time.Minute
	fedcmChallengeLength  = 16
	fedcmIDRandomLength   = 12

	fedcmSelectionOpen     = "open"
	fedcmSelectionSelected = "selected"
	fedcmSelectionIssued   = "issued"
)

// FedcmConfig carries the pending selection bound and the assertion lifetime.
type FedcmConfig struct {
	MaxPendingSelections int
	AssertionTTL         time.Duration
}

// RequestMetadata is the requesting party metadata bound into one assertion.
type RequestMetadata struct {
	ClientID  string
	ReturnURL string
}

// Selection is one account selection dialog initiated by a registered origin.
type Selection struct {
	SelectionID string
	Origin      string
	IssuerID    string
	Challenge   []byte
	CreatedAt   time.Time
}

// AssertionRequest is the exact input the issuer is allowed to sign.
type AssertionRequest struct {
	SelectionID    string
	Origin         string
	IssuerID       string
	AccountID      string
	Challenge      []byte
	MetadataDigest []byte
}

// Assertion is the one-time identity assertion issued for one selection.
type Assertion struct {
	AssertionID string
	Origin      string
	IssuerID    string
	AccountID   string
	Challenge   []byte
	IssuedAt    time.Time
	ExpiresAt   time.Time
	Signature   []byte
}

// BrokerSession is the relying party session created from a redeemed
// assertion.
type BrokerSession struct {
	SessionID string
	Origin    string
	IssuerID  string
	AccountID string
	CreatedAt time.Time
}

// FedcmStats reports registry, selection and redemption counters.
type FedcmStats struct {
	Issuers           int
	Origins           int
	Accounts          int
	RevokedAccounts   int
	Selections        int
	PendingSelections int
	Assertions        int
	Redeemed          int
	Rejected          int
}

// selectionRecord is the broker-side state of one selection dialog.
type selectionRecord struct {
	ID             string          `json:"id"`
	Origin         string          `json:"origin"`
	IssuerID       string          `json:"issuer_id"`
	Challenge      []byte          `json:"challenge"`
	Metadata       RequestMetadata `json:"metadata"`
	MetadataDigest []byte          `json:"metadata_digest"`
	CreatedAt      time.Time       `json:"created_at"`
	Status         string          `json:"status"`
	AccountID      string          `json:"account_id,omitempty"`
	AssertionID    string          `json:"assertion_id,omitempty"`
}

// brokerSnapshot is the versioned, self-describing serialized broker state.
type brokerSnapshot struct {
	Magic      string                      `json:"magic"`
	Version    int                         `json:"version"`
	Config     FedcmConfig                 `json:"config"`
	Now        time.Time                   `json:"now"`
	Issuers    map[string][]byte           `json:"issuers"`
	Origins    map[string]string           `json:"origins"`
	Accounts   map[string]map[string]bool  `json:"accounts"`
	Revoked    map[string]map[string]bool  `json:"revoked"`
	Selections map[string]*selectionRecord `json:"selections"`
	Consumed   map[string]bool             `json:"consumed"`
	Sessions   map[string]BrokerSession    `json:"sessions"`
	Stats      FedcmStats                  `json:"stats"`
}

// FedcmAssertionBroker owns registered issuers, origins, accounts and the
// one-time assertion flow.
type FedcmAssertionBroker struct {
	cfg FedcmConfig
	now time.Time
	mu  sync.Mutex

	issuers    map[string][]byte
	origins    map[string]string
	accounts   map[string]map[string]bool
	revoked    map[string]map[string]bool
	selections map[string]*selectionRecord
	consumed   map[string]bool
	sessions   map[string]BrokerSession
	stats      FedcmStats
}

// NewFedcmAssertionBroker builds an empty broker.
func NewFedcmAssertionBroker(cfg FedcmConfig) *FedcmAssertionBroker {
	return &FedcmAssertionBroker{
		cfg:        cfg,
		issuers:    make(map[string][]byte),
		origins:    make(map[string]string),
		accounts:   make(map[string]map[string]bool),
		revoked:    make(map[string]map[string]bool),
		selections: make(map[string]*selectionRecord),
		consumed:   make(map[string]bool),
		sessions:   make(map[string]BrokerSession),
	}
}

// Config returns the limits the broker was built with.
func (f *FedcmAssertionBroker) Config() FedcmConfig {
	return f.cfg
}

// SetNow moves the module clock used for selection and assertion records.
func (f *FedcmAssertionBroker) SetNow(now time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.now = now
}

// currentTimeLocked returns the injected clock or the wall clock when none
// was set. The caller must hold f.mu.
func (f *FedcmAssertionBroker) currentTimeLocked() time.Time {
	if f.now.IsZero() {
		return time.Now().UTC()
	}
	return f.now
}

func isBlankValue(value string) bool {
	return strings.TrimSpace(value) == ""
}

// randomBytes returns cryptographically random bytes, falling back to a
// time-derived stream only if the platform random source fails.
func randomBytes(length int) []byte {
	buf := make([]byte, length)
	if _, err := rand.Read(buf); err != nil {
		seed := time.Now().UnixNano()
		for i := range buf {
			buf[i] = byte(seed>>(uint(i%8)*8)) ^ byte(i*37+11)
		}
	}
	return buf
}

func newTokenID(prefix string) string {
	return prefix + hex.EncodeToString(randomBytes(fedcmIDRandomLength))
}

// metadataDigest binds the requesting party metadata into a fixed 32-byte
// digest. The encoding is canonical for this broker and never normalized.
func metadataDigest(metadata RequestMetadata) []byte {
	hasher := sha256.New()
	hasher.Write([]byte(metadata.ClientID))
	hasher.Write([]byte{0})
	hasher.Write([]byte(metadata.ReturnURL))
	hasher.Write([]byte{0})
	return hasher.Sum(nil)
}

// signedAssertionPayload is the deterministic byte representation covered by
// the issuer signature. Every identity and timing field of the assertion is
// bound; the signature itself is excluded.
func signedAssertionPayload(assertion Assertion) []byte {
	payload := struct {
		AssertionID string    `json:"assertion_id"`
		Origin      string    `json:"origin"`
		IssuerID    string    `json:"issuer_id"`
		AccountID   string    `json:"account_id"`
		Challenge   []byte    `json:"challenge"`
		IssuedAt    time.Time `json:"issued_at"`
		ExpiresAt   time.Time `json:"expires_at"`
	}{
		AssertionID: assertion.AssertionID,
		Origin:      assertion.Origin,
		IssuerID:    assertion.IssuerID,
		AccountID:   assertion.AccountID,
		Challenge:   assertion.Challenge,
		IssuedAt:    assertion.IssuedAt,
		ExpiresAt:   assertion.ExpiresAt,
	}
	data, err := json.Marshal(payload)
	if err != nil {
		panic(err)
	}
	return data
}

func signAssertion(key []byte, assertion Assertion) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write(signedAssertionPayload(assertion))
	return mac.Sum(nil)
}

func assertionSignatureValid(key []byte, assertion Assertion) bool {
	expected := signAssertion(key, assertion)
	return hmac.Equal(expected, assertion.Signature)
}

// accountActiveLocked reports whether the account is registered under the
// issuer and has not been withdrawn. The caller must hold f.mu.
func (f *FedcmAssertionBroker) accountActiveLocked(issuerID, accountID string) bool {
	accounts, registered := f.accounts[issuerID]
	if !registered || !accounts[accountID] {
		return false
	}
	if withdrawn := f.revoked[issuerID]; withdrawn != nil && withdrawn[accountID] {
		return false
	}
	return true
}

// RegisterIssuer registers one issuer key.
func (f *FedcmAssertionBroker) RegisterIssuer(issuerID string, key []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()

	if isBlankValue(issuerID) || len(key) == 0 {
		return ErrInvalidRequest
	}
	if _, exists := f.issuers[issuerID]; exists {
		return ErrIssuerExists
	}
	f.issuers[issuerID] = append([]byte(nil), key...)
	f.stats.Issuers++
	return nil
}

// RegisterOrigin binds one full origin to one registered issuer.
func (f *FedcmAssertionBroker) RegisterOrigin(origin, issuerID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()

	if isBlankValue(origin) || isBlankValue(issuerID) {
		return ErrInvalidRequest
	}
	if _, exists := f.issuers[issuerID]; !exists {
		return ErrIssuerNotFound
	}
	if _, exists := f.origins[origin]; exists {
		return ErrOriginExists
	}
	f.origins[origin] = issuerID
	f.stats.Origins++
	return nil
}

// RegisterAccount registers one account under an issuer.
func (f *FedcmAssertionBroker) RegisterAccount(issuerID, accountID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()

	if isBlankValue(issuerID) || isBlankValue(accountID) {
		return ErrInvalidRequest
	}
	if _, exists := f.issuers[issuerID]; !exists {
		return ErrIssuerNotFound
	}
	if f.accounts[issuerID] == nil {
		f.accounts[issuerID] = make(map[string]bool)
	}
	if f.accounts[issuerID][accountID] {
		return ErrAccountExists
	}
	f.accounts[issuerID][accountID] = true
	f.stats.Accounts++
	return nil
}

// RevokeAccount withdraws one account. Repeated revocations are accepted.
func (f *FedcmAssertionBroker) RevokeAccount(issuerID, accountID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()

	accounts, registered := f.accounts[issuerID]
	if !registered || !accounts[accountID] {
		return ErrAccountNotFound
	}
	if f.revoked[issuerID] == nil {
		f.revoked[issuerID] = make(map[string]bool)
	}
	if !f.revoked[issuerID][accountID] {
		f.revoked[issuerID][accountID] = true
		f.stats.RevokedAccounts++
	}
	return nil
}

// BeginSelection opens one account selection for a registered origin.
func (f *FedcmAssertionBroker) BeginSelection(origin string, metadata RequestMetadata) (Selection, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	// Metadata is mandatory and must be bound before any origin handling.
	if isBlankValue(metadata.ClientID) || isBlankValue(metadata.ReturnURL) {
		return Selection{}, ErrEmptyResult
	}
	// Exact, verbatim origin lookup: no suffix, subdomain or case folding.
	issuerID, registered := f.origins[origin]
	if !registered {
		return Selection{}, ErrEmptyResult
	}
	if f.stats.PendingSelections >= f.cfg.MaxPendingSelections {
		return Selection{}, ErrSelectionBudget
	}

	now := f.currentTimeLocked()
	challenge := randomBytes(fedcmChallengeLength)
	record := &selectionRecord{
		ID:             newTokenID("sel-"),
		Origin:         origin,
		IssuerID:       issuerID,
		Challenge:      challenge,
		Metadata:       metadata,
		MetadataDigest: metadataDigest(metadata),
		CreatedAt:      now,
		Status:         fedcmSelectionOpen,
	}
	f.selections[record.ID] = record
	f.stats.Selections++
	f.stats.PendingSelections++

	return Selection{
		SelectionID: record.ID,
		Origin:      record.Origin,
		IssuerID:    record.IssuerID,
		Challenge:   append([]byte(nil), challenge...),
		CreatedAt:   record.CreatedAt,
	}, nil
}

// SelectAccount binds one active account to a pending selection.
func (f *FedcmAssertionBroker) SelectAccount(selectionID, accountID string) (AssertionRequest, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	selection, exists := f.selections[selectionID]
	if !exists || selection.Status != fedcmSelectionOpen {
		return AssertionRequest{}, ErrEmptyResult
	}
	if !f.accountActiveLocked(selection.IssuerID, accountID) {
		return AssertionRequest{}, ErrEmptyResult
	}

	selection.Status = fedcmSelectionSelected
	selection.AccountID = accountID

	return AssertionRequest{
		SelectionID:    selection.ID,
		Origin:         selection.Origin,
		IssuerID:       selection.IssuerID,
		AccountID:      selection.AccountID,
		Challenge:      append([]byte(nil), selection.Challenge...),
		MetadataDigest: append([]byte(nil), selection.MetadataDigest...),
	}, nil
}

// IssueAssertion signs one assertion for a selected account.
func (f *FedcmAssertionBroker) IssueAssertion(req AssertionRequest) (Assertion, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	selection, exists := f.selections[req.SelectionID]
	if !exists || selection.Status != fedcmSelectionSelected {
		return Assertion{}, ErrEmptyResult
	}
	if req.Origin != selection.Origin ||
		req.IssuerID != selection.IssuerID ||
		req.AccountID != selection.AccountID ||
		!bytes.Equal(req.Challenge, selection.Challenge) ||
		!bytes.Equal(req.MetadataDigest, selection.MetadataDigest) {
		return Assertion{}, ErrEmptyResult
	}
	// Revocation after selection must block signing as well.
	if !f.accountActiveLocked(selection.IssuerID, selection.AccountID) {
		return Assertion{}, ErrEmptyResult
	}
	key, exists := f.issuers[selection.IssuerID]
	if !exists {
		return Assertion{}, ErrEmptyResult
	}

	ttl := f.cfg.AssertionTTL
	if ttl <= 0 {
		ttl = fedcmDefaultAssertTTL
	}
	now := f.currentTimeLocked()
	assertion := Assertion{
		AssertionID: newTokenID("ast-"),
		Origin:      selection.Origin,
		IssuerID:    selection.IssuerID,
		AccountID:   selection.AccountID,
		Challenge:   append([]byte(nil), selection.Challenge...),
		IssuedAt:    now,
		ExpiresAt:   now.Add(ttl),
	}
	assertion.Signature = signAssertion(key, assertion)

	selection.Status = fedcmSelectionIssued
	selection.AssertionID = assertion.AssertionID
	f.stats.Assertions++
	if f.stats.PendingSelections > 0 {
		f.stats.PendingSelections--
	}
	return assertion, nil
}

// RedeemAssertion exchanges one assertion for a relying party session.
func (f *FedcmAssertionBroker) RedeemAssertion(assertion Assertion, origin string) (BrokerSession, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	session, err := f.redeemLocked(assertion, origin)
	if err != nil {
		f.stats.Rejected++
		return BrokerSession{}, err
	}
	f.stats.Redeemed++
	return session, nil
}

// redeemLocked performs every verification and the atomic one-time consume.
// The broker mutex is held for the whole check-and-create sequence, so
// concurrent redemptions of the same assertion produce exactly one session.
func (f *FedcmAssertionBroker) redeemLocked(assertion Assertion, origin string) (BrokerSession, error) {
	if origin != assertion.Origin {
		return BrokerSession{}, ErrEmptyResult
	}
	boundIssuer, registered := f.origins[assertion.Origin]
	if !registered || boundIssuer != assertion.IssuerID {
		return BrokerSession{}, ErrEmptyResult
	}
	key, exists := f.issuers[assertion.IssuerID]
	if !exists {
		return BrokerSession{}, ErrEmptyResult
	}
	if !assertionSignatureValid(key, assertion) {
		return BrokerSession{}, ErrEmptyResult
	}
	if f.currentTimeLocked().After(assertion.ExpiresAt) {
		return BrokerSession{}, ErrEmptyResult
	}
	if !f.accountActiveLocked(assertion.IssuerID, assertion.AccountID) {
		return BrokerSession{}, ErrEmptyResult
	}
	if assertion.AssertionID == "" || f.consumed[assertion.AssertionID] {
		return BrokerSession{}, ErrEmptyResult
	}

	session := BrokerSession{
		SessionID: newTokenID("ses-"),
		Origin:    assertion.Origin,
		IssuerID:  assertion.IssuerID,
		AccountID: assertion.AccountID,
		CreatedAt: f.currentTimeLocked(),
	}
	f.consumed[assertion.AssertionID] = true
	f.sessions[session.SessionID] = session
	return session, nil
}

// Stats reports registry, selection and redemption counters.
func (f *FedcmAssertionBroker) Stats() FedcmStats {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.stats
}

// Snapshot exports issuers, origins, accounts, selections, consumed
// assertions, sessions and counters as a versioned JSON payload.
func (f *FedcmAssertionBroker) Snapshot() ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	snapshot := brokerSnapshot{
		Magic:      fedcmSnapshotMagic,
		Version:    fedcmSnapshotVersion,
		Config:     f.cfg,
		Now:        f.now,
		Issuers:    f.issuers,
		Origins:    f.origins,
		Accounts:   f.accounts,
		Revoked:    f.revoked,
		Selections: f.selections,
		Consumed:   f.consumed,
		Sessions:   f.sessions,
		Stats:      f.stats,
	}
	return json.Marshal(snapshot)
}

// Restore replaces the whole broker state from a snapshot. A nil/empty or
// unrecognized payload returns ErrBadSnapshot and leaves the current state
// untouched.
func (f *FedcmAssertionBroker) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var snapshot brokerSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if snapshot.Magic != fedcmSnapshotMagic || snapshot.Version != fedcmSnapshotVersion {
		return ErrBadSnapshot
	}
	if snapshot.Issuers == nil {
		snapshot.Issuers = make(map[string][]byte)
	}
	if snapshot.Origins == nil {
		snapshot.Origins = make(map[string]string)
	}
	if snapshot.Accounts == nil {
		snapshot.Accounts = make(map[string]map[string]bool)
	}
	if snapshot.Revoked == nil {
		snapshot.Revoked = make(map[string]map[string]bool)
	}
	if snapshot.Selections == nil {
		snapshot.Selections = make(map[string]*selectionRecord)
	}
	if snapshot.Consumed == nil {
		snapshot.Consumed = make(map[string]bool)
	}
	if snapshot.Sessions == nil {
		snapshot.Sessions = make(map[string]BrokerSession)
	}

	f.mu.Lock()
	defer f.mu.Unlock()
	f.cfg = snapshot.Config
	f.now = snapshot.Now
	f.issuers = snapshot.Issuers
	f.origins = snapshot.Origins
	f.accounts = snapshot.Accounts
	f.revoked = snapshot.Revoked
	f.selections = snapshot.Selections
	f.consumed = snapshot.Consumed
	f.sessions = snapshot.Sessions
	f.stats = snapshot.Stats
	return nil
}
