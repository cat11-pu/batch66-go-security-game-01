package task

import (
	"errors"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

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

// FedcmAssertionBroker owns registered issuers, origins, accounts and the
// one-time assertion flow.
type FedcmAssertionBroker struct {
	cfg FedcmConfig
	now time.Time
	mu  sync.Mutex
}

// NewFedcmAssertionBroker builds an empty broker.
func NewFedcmAssertionBroker(cfg FedcmConfig) *FedcmAssertionBroker {
	return &FedcmAssertionBroker{cfg: cfg}
}

// Config returns the limits the broker was built with.
func (f *FedcmAssertionBroker) Config() FedcmConfig {
	return f.cfg
}

// SetNow moves the module clock used for selection and assertion records.
func (f *FedcmAssertionBroker) SetNow(now time.Time) {
	f.now = now
}

// RegisterIssuer registers one issuer key.
func (f *FedcmAssertionBroker) RegisterIssuer(issuerID string, key []byte) error {
	return errNotImplemented
}

// RegisterOrigin binds one full origin to one registered issuer.
func (f *FedcmAssertionBroker) RegisterOrigin(origin, issuerID string) error {
	return errNotImplemented
}

// RegisterAccount registers one account under an issuer.
func (f *FedcmAssertionBroker) RegisterAccount(issuerID, accountID string) error {
	return errNotImplemented
}

// RevokeAccount withdraws one account. Repeated revocations are accepted.
func (f *FedcmAssertionBroker) RevokeAccount(issuerID, accountID string) error {
	return errNotImplemented
}

// BeginSelection opens one account selection for a registered origin.
func (f *FedcmAssertionBroker) BeginSelection(origin string, metadata RequestMetadata) (Selection, error) {
	return Selection{}, errNotImplemented
}

// SelectAccount binds one active account to a pending selection.
func (f *FedcmAssertionBroker) SelectAccount(selectionID, accountID string) (AssertionRequest, error) {
	return AssertionRequest{}, errNotImplemented
}

// IssueAssertion signs one assertion for a selected account.
func (f *FedcmAssertionBroker) IssueAssertion(req AssertionRequest) (Assertion, error) {
	return Assertion{}, errNotImplemented
}

// RedeemAssertion exchanges one assertion for a relying party session.
func (f *FedcmAssertionBroker) RedeemAssertion(assertion Assertion, origin string) (BrokerSession, error) {
	return BrokerSession{}, errNotImplemented
}

// Stats reports registry, selection and redemption counters.
func (f *FedcmAssertionBroker) Stats() FedcmStats {
	return FedcmStats{}
}

// Snapshot exports issuers, origins, accounts, selections and redeemed
// assertion identifiers.
func (f *FedcmAssertionBroker) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole broker state from a snapshot.
func (f *FedcmAssertionBroker) Restore(data []byte) error {
	return errNotImplemented
}
