package task

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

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

const (
	headerProxyAuthorization = "Proxy-Authorization"
	headerProxyAuthenticate  = "Proxy-Authenticate"
	snapshotVersion          = 1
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

type hopState struct {
	info        HopInfo
	credentials map[string]string
	challenge   *Challenge
	grant       *Grant
}

type snapshotFile struct {
	Version         int           `json:"version"`
	Config          ScopeConfig   `json:"config"`
	Now             int64         `json:"now"`
	Authentications int           `json:"authentications"`
	Hops            []snapshotHop `json:"hops"`
}

type snapshotHop struct {
	Info        HopInfo           `json:"info"`
	Credentials map[string]string `json:"credentials"`
	Challenge   *Challenge        `json:"challenge,omitempty"`
	Grant       *Grant            `json:"grant,omitempty"`
}

// ProxyCredentialScope owns the hop chain, per-hop credentials, pending
// challenges and grants.
type ProxyCredentialScope struct {
	cfg             ScopeConfig
	now             int64
	mu              sync.Mutex
	hops            []*hopState
	hopsByName      map[string]*hopState
	authentications int
}

// NewProxyCredentialScope builds an empty scope with the given limits.
func NewProxyCredentialScope(cfg ScopeConfig) *ProxyCredentialScope {
	return &ProxyCredentialScope{
		cfg:        cfg,
		hopsByName: make(map[string]*hopState),
	}
}

// Config returns the limits the scope was built with.
func (s *ProxyCredentialScope) Config() ScopeConfig {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg
}

// SetNow moves the logical clock used for challenge and grant expiry.
func (s *ProxyCredentialScope) SetNow(now int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.now = now
}

// RegisterHop appends one proxy hop or the final origin hop to the chain.
func (s *ProxyCredentialScope) RegisterHop(name string, kind HopKind, realm string) error {
	if isBlank(name) || !validHopKind(kind) || isBlank(realm) {
		return ErrInvalidRequest
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if _, exists := s.hopsByName[name]; exists {
		return ErrHopExists
	}
	if s.hasOriginLocked() {
		return ErrHopOrder
	}
	if len(s.hops) >= s.cfg.MaxHops {
		return ErrHopBudget
	}

	hop := &hopState{
		info: HopInfo{
			Name:  name,
			Kind:  kind,
			Realm: realm,
			Order: len(s.hops) + 1,
		},
		credentials: make(map[string]string),
	}
	s.hops = append(s.hops, hop)
	s.hopsByName[name] = hop
	return nil
}

// UnregisterHop removes one hop and its credentials, challenge and grant.
func (s *ProxyCredentialScope) UnregisterHop(name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	index := -1
	for i, hop := range s.hops {
		if hop.info.Name == name {
			index = i
			break
		}
	}
	if index < 0 {
		return ErrHopNotFound
	}

	s.hops = append(s.hops[:index], s.hops[index+1:]...)
	delete(s.hopsByName, name)
	for i, hop := range s.hops {
		hop.info.Order = i + 1
	}
	return nil
}

// RegisterCredential registers one peer secret bound to a single proxy hop.
func (s *ProxyCredentialScope) RegisterCredential(hop, peer, secret string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	current := s.hopsByName[hop]
	if current == nil {
		return ErrHopNotFound
	}
	if current.info.Kind == HopOrigin {
		return ErrOriginHop
	}
	if isBlank(peer) || isBlank(secret) {
		return ErrInvalidRequest
	}

	if existing, exists := current.credentials[peer]; exists {
		if existing != secret {
			return ErrCredentialExists
		}
		return nil
	}
	current.credentials[peer] = secret
	return nil
}

// IssueChallenge issues a challenge for one proxy hop and request method.
func (s *ProxyCredentialScope) IssueChallenge(hop, method string) (Challenge, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	current := s.hopsByName[hop]
	if current == nil {
		return Challenge{}, ErrHopNotFound
	}
	if current.info.Kind == HopOrigin {
		return Challenge{}, ErrOriginHop
	}
	if isBlank(method) {
		return Challenge{}, ErrInvalidRequest
	}

	nonce, err := newChallengeNonce()
	if err != nil {
		return Challenge{}, err
	}
	now := s.now
	challenge := Challenge{
		Hop:       hop,
		Method:    method,
		Nonce:     nonce,
		IssuedAt:  now,
		ExpiresAt: now + s.cfg.ChallengeTTL,
	}
	current.challenge = &challenge
	return challenge, nil
}

// Authenticate consumes the pending challenge of one hop with a peer secret.
func (s *ProxyCredentialScope) Authenticate(hop, method, peer, secret string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	current := s.hopsByName[hop]
	if current == nil {
		return ErrHopNotFound
	}

	challenge := current.challenge
	if challenge == nil {
		return ErrChallengeMissing
	}
	if challenge.Method != method {
		return ErrMethodMismatch
	}
	if isExpired(s.now, challenge.ExpiresAt) {
		return ErrChallengeExpired
	}

	storedSecret, registered := current.credentials[peer]
	if !registered {
		return ErrCredentialScope
	}
	if subtle.ConstantTimeCompare([]byte(storedSecret), []byte(secret)) != 1 {
		return ErrCredentialInvalid
	}

	current.challenge = nil
	current.grant = &Grant{
		Hop:       hop,
		Method:    challenge.Method,
		Peer:      peer,
		IssuedAt:  s.now,
		ExpiresAt: s.now + s.cfg.GrantTTL,
	}
	s.authentications++
	return nil
}

// GrantFor returns the active grant of one hop.
func (s *ProxyCredentialScope) GrantFor(hop string) (Grant, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	current := s.hopsByName[hop]
	if current == nil || current.grant == nil || isExpired(s.now, current.grant.ExpiresAt) {
		return Grant{}, false
	}
	return *current.grant, true
}

// PrepareForward strips proxy credentials from the headers sent onward.
func (s *ProxyCredentialScope) PrepareForward(hop string, headers map[string]string) (map[string]string, []string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	current := s.hopsByName[hop]
	if current == nil {
		return nil, nil, ErrHopNotFound
	}
	if current.grant == nil || isExpired(s.now, current.grant.ExpiresAt) {
		return nil, nil, ErrNoGrant
	}

	forwardHeaders := make(map[string]string, len(headers))
	stripped := make([]string, 0)
	for name, value := range headers {
		if strings.EqualFold(name, headerProxyAuthorization) {
			stripped = append(stripped, name)
			continue
		}
		forwardHeaders[name] = value
	}
	sort.Strings(stripped)
	if len(stripped) == 0 {
		stripped = nil
	}
	return forwardHeaders, stripped, nil
}

// StripReply strips proxy authentication challenges from reply headers.
func (s *ProxyCredentialScope) StripReply(hop string, headers map[string]string) (map[string]string, []string) {
	_ = hop

	replyHeaders := make(map[string]string, len(headers))
	stripped := make([]string, 0)
	for name, value := range headers {
		if strings.EqualFold(name, headerProxyAuthenticate) {
			stripped = append(stripped, name)
			continue
		}
		replyHeaders[name] = value
	}
	sort.Strings(stripped)
	if len(stripped) == 0 {
		stripped = nil
	}
	return replyHeaders, stripped
}

// Stats reports hops, credentials, pending challenges and counters.
func (s *ProxyCredentialScope) Stats() ScopeStats {
	s.mu.Lock()
	defer s.mu.Unlock()

	stats := ScopeStats{
		Hops:            len(s.hops),
		Authentications: s.authentications,
	}
	for _, hop := range s.hops {
		stats.Credentials += len(hop.credentials)
		if hop.challenge != nil && !isExpired(s.now, hop.challenge.ExpiresAt) {
			stats.PendingChallenges++
		}
		if hop.grant != nil && !isExpired(s.now, hop.grant.ExpiresAt) {
			stats.Grants++
		}
	}
	return stats
}

// Snapshot exports hops, credentials, challenges, grants and counters.
func (s *ProxyCredentialScope) Snapshot() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	snapshot := snapshotFile{
		Version:         snapshotVersion,
		Config:          s.cfg,
		Now:             s.now,
		Authentications: s.authentications,
		Hops:            make([]snapshotHop, 0, len(s.hops)),
	}
	for _, hop := range s.hops {
		item := snapshotHop{
			Info:        hop.info,
			Credentials: make(map[string]string, len(hop.credentials)),
		}
		for peer, secret := range hop.credentials {
			item.Credentials[peer] = secret
		}
		if hop.challenge != nil {
			challenge := *hop.challenge
			item.Challenge = &challenge
		}
		if hop.grant != nil {
			grant := *hop.grant
			item.Grant = &grant
		}
		snapshot.Hops = append(snapshot.Hops, item)
	}
	return json.Marshal(snapshot)
}

// Restore replaces the whole scope state from a snapshot.
func (s *ProxyCredentialScope) Restore(data []byte) error {
	if len(data) == 0 || isBlank(string(data)) {
		return ErrBadSnapshot
	}

	var snapshot snapshotFile
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if err := validateSnapshot(&snapshot); err != nil {
		return ErrBadSnapshot
	}

	hops := make([]*hopState, 0, len(snapshot.Hops))
	hopsByName := make(map[string]*hopState, len(snapshot.Hops))
	for _, item := range snapshot.Hops {
		hop := &hopState{
			info:        item.Info,
			credentials: make(map[string]string, len(item.Credentials)),
		}
		for peer, secret := range item.Credentials {
			hop.credentials[peer] = secret
		}
		if item.Challenge != nil {
			challenge := *item.Challenge
			hop.challenge = &challenge
		}
		if item.Grant != nil {
			grant := *item.Grant
			hop.grant = &grant
		}
		hops = append(hops, hop)
		hopsByName[hop.info.Name] = hop
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.cfg = snapshot.Config
	s.now = snapshot.Now
	s.hops = hops
	s.hopsByName = hopsByName
	s.authentications = snapshot.Authentications
	return nil
}

func (s *ProxyCredentialScope) hasOriginLocked() bool {
	for _, hop := range s.hops {
		if hop.info.Kind == HopOrigin {
			return true
		}
	}
	return false
}

func validateSnapshot(snapshot *snapshotFile) error {
	if snapshot == nil || snapshot.Version != snapshotVersion || snapshot.Authentications < 0 {
		return ErrBadSnapshot
	}
	if snapshot.Config.MaxHops < 0 || len(snapshot.Hops) > snapshot.Config.MaxHops {
		return ErrBadSnapshot
	}

	names := make(map[string]struct{}, len(snapshot.Hops))
	for index, item := range snapshot.Hops {
		info := item.Info
		if isBlank(info.Name) || !validHopKind(info.Kind) || isBlank(info.Realm) || info.Order != index+1 {
			return ErrBadSnapshot
		}
		if _, exists := names[info.Name]; exists {
			return ErrBadSnapshot
		}
		names[info.Name] = struct{}{}

		if info.Kind == HopOrigin {
			if index != len(snapshot.Hops)-1 || len(item.Credentials) != 0 || item.Challenge != nil || item.Grant != nil {
				return ErrBadSnapshot
			}
		}
		for peer, secret := range item.Credentials {
			if isBlank(peer) || isBlank(secret) {
				return ErrBadSnapshot
			}
		}
		if item.Challenge != nil {
			challenge := item.Challenge
			if challenge.Hop != info.Name || isBlank(challenge.Method) || challenge.Nonce == "" ||
				challenge.ExpiresAt != challenge.IssuedAt+snapshot.Config.ChallengeTTL {
				return ErrBadSnapshot
			}
		}
		if item.Grant != nil {
			grant := item.Grant
			if grant.Hop != info.Name || isBlank(grant.Method) || isBlank(grant.Peer) ||
				grant.ExpiresAt != grant.IssuedAt+snapshot.Config.GrantTTL {
				return ErrBadSnapshot
			}
		}
	}
	return nil
}

func isBlank(value string) bool {
	return strings.TrimSpace(value) == ""
}

func validHopKind(kind HopKind) bool {
	return kind == HopProxy || kind == HopOrigin
}

func isExpired(now, expiresAt int64) bool {
	return now >= expiresAt
}

func newChallengeNonce() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw[:]), nil
}
