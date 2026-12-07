package task

import (
	"errors"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering host keys, allow entries and checking
// host based authentication requests.
var (
	ErrInvalidRequest    = errors.New("invalid host based request")
	ErrHostKeyExists     = errors.New("host key already registered")
	ErrHostKeyNotFound   = errors.New("host key not found")
	ErrHostKeyRevoked    = errors.New("host key revoked")
	ErrHostNotFound      = errors.New("host not registered")
	ErrSignatureInvalid  = errors.New("host key signature invalid")
	ErrHostNameMismatch  = errors.New("declared host name mismatch")
	ErrSourceMismatch    = errors.New("source address mismatch")
	ErrAccountNotAllowed = errors.New("account not allowed")
	ErrSourceLocked      = errors.New("source address locked")
	ErrBadSnapshot       = errors.New("malformed hostbased snapshot")
)

// HostbasedConfig carries the number of failures one source address may
// produce before it is locked. A non-positive value means no bound.
type HostbasedConfig struct {
	MaxFailuresPerSource int
}

// HostKey is one registered host key together with the host name and source
// addresses it is allowed to claim.
type HostKey struct {
	Fingerprint string
	HostName    string
	Addresses   []string
	Revoked     bool
}

// AllowEntry is the set of remote accounts allowed for one host name.
type AllowEntry struct {
	HostName string
	Accounts []string
}

// HostbasedRequest is one host based authentication attempt.
type HostbasedRequest struct {
	Fingerprint      string
	SignatureValid   bool
	DeclaredHostName string
	SourceAddress    string
	Account          string
}

// AuthResult is returned when host based authentication succeeds. It never
// carries a fallback credential.
type AuthResult struct {
	Fingerprint     string
	HostName        string
	Account         string
	AcceptedAt      time.Time
	FallbackAllowed bool
}

// HostbasedStats reports registered host keys, allow entries and outcomes.
type HostbasedStats struct {
	HostKeys      int
	Revoked       int
	AllowEntries  int
	Accepted      int
	Rejected      int
	LockedSources int
}

// SshdHostbasedGate owns host keys, allow entries, per source failure counters
// and the host based authentication decisions.
type SshdHostbasedGate struct {
	cfg HostbasedConfig
	now time.Time
	mu  sync.Mutex
}

// NewSshdHostbasedGate builds an empty gate with the given configuration.
func NewSshdHostbasedGate(cfg HostbasedConfig) *SshdHostbasedGate {
	return &SshdHostbasedGate{cfg: cfg}
}

// Config returns the limits the gate was built with.
func (g *SshdHostbasedGate) Config() HostbasedConfig {
	return g.cfg
}

// SetNow moves the module clock used for acceptance records.
func (g *SshdHostbasedGate) SetNow(now time.Time) {
	g.now = now
}

// RegisterHostKey records one host key with its host name and addresses.
func (g *SshdHostbasedGate) RegisterHostKey(key HostKey) error {
	return errNotImplemented
}

// RevokeHostKey permanently revokes one host key.
func (g *SshdHostbasedGate) RevokeHostKey(fingerprint string) error {
	return errNotImplemented
}

// AllowAccount adds one remote account to the allow entry of a host name.
func (g *SshdHostbasedGate) AllowAccount(hostName, account string) error {
	return errNotImplemented
}

// LookupHostKey returns one registered host key.
func (g *SshdHostbasedGate) LookupHostKey(fingerprint string) (HostKey, bool) {
	return HostKey{}, false
}

// LookupAllow returns the allow entry of one host name.
func (g *SshdHostbasedGate) LookupAllow(hostName string) (AllowEntry, bool) {
	return AllowEntry{}, false
}

// Authenticate checks the host key, declared host name, source address and
// remote account, and never offers a weaker fallback on failure.
func (g *SshdHostbasedGate) Authenticate(req HostbasedRequest) (AuthResult, error) {
	return AuthResult{}, errNotImplemented
}

// Stats reports host keys, revocations, allow entries, outcomes and locked
// source addresses.
func (g *SshdHostbasedGate) Stats() HostbasedStats {
	return HostbasedStats{}
}

// Snapshot exports host keys, allow entries, failure counters and outcome
// counters.
func (g *SshdHostbasedGate) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole gate state from a snapshot.
func (g *SshdHostbasedGate) Restore(data []byte) error {
	return errNotImplemented
}
