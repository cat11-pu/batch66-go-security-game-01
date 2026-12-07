package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering proxy hops and checking per-hop
// credentials.
var (
	ErrInvalidRequest    = errors.New("invalid request")
	ErrHopExists         = errors.New("hop already registered")
	ErrHopNotFound       = errors.New("hop not registered")
	ErrHopOrder          = errors.New("hop order invalid")
	ErrHopBudget         = errors.New("hop count exceeds limit")
	ErrOriginHop         = errors.New("operation not allowed on origin hop")
	ErrCredentialExists  = errors.New("credential already registered")
	ErrCredentialInvalid = errors.New("credential invalid")
	ErrCredentialScope   = errors.New("credential belongs to another hop")
	ErrChallengeMissing  = errors.New("challenge not pending")
	ErrChallengeExpired  = errors.New("challenge expired")
	ErrMethodMismatch    = errors.New("challenge method mismatch")
	ErrNoGrant           = errors.New("no active grant for hop")
	ErrBadSnapshot       = errors.New("malformed proxy scope snapshot")
)

// HopKind distinguishes a proxy hop from the origin server.
type HopKind string

// Hop kinds.
const (
	HopProxy  HopKind = "proxy"
	HopOrigin HopKind = "origin"
)

// ScopeConfig carries the hop budget and the challenge and grant lifetimes.
type ScopeConfig struct {
	MaxHops      int
	ChallengeTTL int64
	GrantTTL     int64
}

// HopInfo describes one registered hop and its position in the chain.
type HopInfo struct {
	Name  string
	Kind  HopKind
	Realm string
	Order int
}

// Challenge is one pending challenge bound to a hop and a request method.
type Challenge struct {
	Hop       string
	Method    string
	Nonce     string
	IssuedAt  int64
	ExpiresAt int64
}

// Grant is one per-hop authorization produced by a successful authentication.
type Grant struct {
	Hop       string
	Method    string
	Peer      string
	IssuedAt  int64
	ExpiresAt int64
}

// ScopeStats reports hops, credentials, pending challenges and counters.
type ScopeStats struct {
	Hops              int
	Credentials       int
	PendingChallenges int
	Grants            int
	Authentications   int
}

// ProxyCredentialScope owns the hop chain, per-hop credentials, pending
// challenges and grants.
type ProxyCredentialScope struct {
	cfg ScopeConfig
	now int64
	mu  sync.Mutex
}

// NewProxyCredentialScope builds an empty scope with the given limits.
func NewProxyCredentialScope(cfg ScopeConfig) *ProxyCredentialScope {
	return &ProxyCredentialScope{cfg: cfg}
}

// Config returns the limits the scope was built with.
func (s *ProxyCredentialScope) Config() ScopeConfig {
	return s.cfg
}

// SetNow moves the logical clock used for challenge and grant expiry.
func (s *ProxyCredentialScope) SetNow(now int64) {
	s.now = now
}

// RegisterHop appends one proxy hop or the final origin hop to the chain.
func (s *ProxyCredentialScope) RegisterHop(name string, kind HopKind, realm string) error {
	return errNotImplemented
}

// UnregisterHop removes one hop and its credentials, challenge and grant.
func (s *ProxyCredentialScope) UnregisterHop(name string) error {
	return errNotImplemented
}

// RegisterCredential registers one peer secret bound to a single proxy hop.
func (s *ProxyCredentialScope) RegisterCredential(hop, peer, secret string) error {
	return errNotImplemented
}

// IssueChallenge issues a challenge for one proxy hop and request method.
func (s *ProxyCredentialScope) IssueChallenge(hop, method string) (Challenge, error) {
	return Challenge{}, errNotImplemented
}

// Authenticate consumes the pending challenge of one hop with a peer secret.
func (s *ProxyCredentialScope) Authenticate(hop, method, peer, secret string) error {
	return errNotImplemented
}

// GrantFor returns the active grant of one hop.
func (s *ProxyCredentialScope) GrantFor(hop string) (Grant, bool) {
	return Grant{}, false
}

// PrepareForward strips proxy credentials from the headers sent onward.
func (s *ProxyCredentialScope) PrepareForward(hop string, headers map[string]string) (map[string]string, []string, error) {
	return nil, nil, errNotImplemented
}

// StripReply strips proxy authentication challenges from reply headers.
func (s *ProxyCredentialScope) StripReply(hop string, headers map[string]string) (map[string]string, []string) {
	return nil, nil
}

// Stats reports hops, credentials, pending challenges and counters.
func (s *ProxyCredentialScope) Stats() ScopeStats {
	return ScopeStats{}
}

// Snapshot exports hops, credentials, challenges, grants and counters.
func (s *ProxyCredentialScope) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole scope state from a snapshot.
func (s *ProxyCredentialScope) Restore(data []byte) error {
	return errNotImplemented
}
