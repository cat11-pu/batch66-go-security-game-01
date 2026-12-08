package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"
)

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

const (
	snapshotKind    = "gsb/batch66-go-safety-auth-18/sshd-hostbased-gate"
	snapshotVersion = 1
)

type sourceState struct {
	Failures int  `json:"failures"`
	Locked   bool `json:"locked"`
}

type gateSnapshot struct {
	Kind         string                 `json:"kind"`
	Version      int                    `json:"version"`
	HostKeys     []HostKey              `json:"host_keys"`
	AllowEntries []AllowEntry           `json:"allow_entries"`
	Sources      map[string]sourceState `json:"sources"`
	Accepted     int                    `json:"accepted"`
	Rejected     int                    `json:"rejected"`
}

// SshdHostbasedGate owns host keys, allow entries, per source failure counters
// and the host based authentication decisions.
type SshdHostbasedGate struct {
	cfg          HostbasedConfig
	now          time.Time
	mu           sync.Mutex
	hostKeys     map[string]HostKey
	allowEntries map[string]*AllowEntry
	sources      map[string]*sourceState
	accepted     int
	rejected     int
}

// NewSshdHostbasedGate builds an empty gate with the given configuration.
func NewSshdHostbasedGate(cfg HostbasedConfig) *SshdHostbasedGate {
	return &SshdHostbasedGate{
		cfg:          cfg,
		hostKeys:     make(map[string]HostKey),
		allowEntries: make(map[string]*AllowEntry),
		sources:      make(map[string]*sourceState),
	}
}

// Config returns the limits the gate was built with.
func (g *SshdHostbasedGate) Config() HostbasedConfig {
	return g.cfg
}

// SetNow moves the module clock used for acceptance records.
func (g *SshdHostbasedGate) SetNow(now time.Time) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.now = now
}

// RegisterHostKey records one host key with its host name and addresses.
func (g *SshdHostbasedGate) RegisterHostKey(key HostKey) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.ensureInitializedLocked()

	if !nonBlank(key.Fingerprint) || !nonBlank(key.HostName) || len(key.Addresses) == 0 {
		return ErrInvalidRequest
	}
	for _, address := range key.Addresses {
		if !nonBlank(address) {
			return ErrInvalidRequest
		}
	}
	if _, exists := g.hostKeys[key.Fingerprint]; exists {
		return ErrHostKeyExists
	}

	g.hostKeys[key.Fingerprint] = cloneHostKey(key)
	return nil
}

// RevokeHostKey permanently revokes one host key.
func (g *SshdHostbasedGate) RevokeHostKey(fingerprint string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.ensureInitializedLocked()

	key, ok := g.hostKeys[fingerprint]
	if !ok {
		return ErrHostKeyNotFound
	}
	key.Revoked = true
	g.hostKeys[fingerprint] = key
	return nil
}

// AllowAccount adds one remote account to the allow entry of a host name.
func (g *SshdHostbasedGate) AllowAccount(hostName, account string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.ensureInitializedLocked()

	if !nonBlank(hostName) || !nonBlank(account) {
		return ErrInvalidRequest
	}

	hostRegistered := false
	for _, key := range g.hostKeys {
		if key.HostName == hostName {
			hostRegistered = true
			break
		}
	}
	if !hostRegistered {
		return ErrHostNotFound
	}

	entry, ok := g.allowEntries[hostName]
	if !ok {
		entry = &AllowEntry{HostName: hostName}
		g.allowEntries[hostName] = entry
	}
	for _, existing := range entry.Accounts {
		if existing == account {
			return nil
		}
	}
	entry.Accounts = append(entry.Accounts, account)
	return nil
}

// LookupHostKey returns one registered host key.
func (g *SshdHostbasedGate) LookupHostKey(fingerprint string) (HostKey, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.ensureInitializedLocked()

	key, ok := g.hostKeys[fingerprint]
	if !ok {
		return HostKey{}, false
	}
	return cloneHostKey(key), true
}

// LookupAllow returns the allow entry of one host name.
func (g *SshdHostbasedGate) LookupAllow(hostName string) (AllowEntry, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.ensureInitializedLocked()

	entry, ok := g.allowEntries[hostName]
	if !ok {
		return AllowEntry{}, false
	}
	return cloneAllowEntry(*entry), true
}

// Authenticate checks the host key, declared host name, source address and
// remote account, and never offers a weaker fallback on failure.
func (g *SshdHostbasedGate) Authenticate(req HostbasedRequest) (AuthResult, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.ensureInitializedLocked()

	if g.isSourceLockedLocked(req.SourceAddress) {
		return AuthResult{}, ErrSourceLocked
	}

	result, err := g.evaluateLocked(req)
	if err != nil {
		g.recordSourceFailureLocked(req.SourceAddress)
		g.rejected++
		return AuthResult{}, err
	}

	g.resetSourceFailuresLocked(req.SourceAddress)
	g.accepted++
	return result, nil
}

// Stats reports host keys, revocations, allow entries, outcomes and locked
// source addresses.
func (g *SshdHostbasedGate) Stats() HostbasedStats {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.ensureInitializedLocked()

	revoked := 0
	for _, key := range g.hostKeys {
		if key.Revoked {
			revoked++
		}
	}

	lockedSources := 0
	for _, state := range g.sources {
		if state.Locked {
			lockedSources++
		}
	}

	return HostbasedStats{
		HostKeys:      len(g.hostKeys),
		Revoked:       revoked,
		AllowEntries:  len(g.allowEntries),
		Accepted:      g.accepted,
		Rejected:      g.rejected,
		LockedSources: lockedSources,
	}
}

// Snapshot exports host keys, allow entries, failure counters and outcome
// counters.
func (g *SshdHostbasedGate) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.ensureInitializedLocked()

	snapshot := gateSnapshot{
		Kind:         snapshotKind,
		Version:      snapshotVersion,
		HostKeys:     make([]HostKey, 0, len(g.hostKeys)),
		AllowEntries: make([]AllowEntry, 0, len(g.allowEntries)),
		Sources:      make(map[string]sourceState, len(g.sources)),
		Accepted:     g.accepted,
		Rejected:     g.rejected,
	}

	for _, key := range g.hostKeys {
		snapshot.HostKeys = append(snapshot.HostKeys, cloneHostKey(key))
	}
	sort.Slice(snapshot.HostKeys, func(i, j int) bool {
		return snapshot.HostKeys[i].Fingerprint < snapshot.HostKeys[j].Fingerprint
	})

	for _, entry := range g.allowEntries {
		snapshot.AllowEntries = append(snapshot.AllowEntries, cloneAllowEntry(*entry))
	}
	sort.Slice(snapshot.AllowEntries, func(i, j int) bool {
		return snapshot.AllowEntries[i].HostName < snapshot.AllowEntries[j].HostName
	})

	for address, state := range g.sources {
		snapshot.Sources[address] = *state
	}

	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the whole gate state from a snapshot.
func (g *SshdHostbasedGate) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.ensureInitializedLocked()

	var snapshot gateSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if snapshot.Kind != snapshotKind || snapshot.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	if snapshot.Accepted < 0 || snapshot.Rejected < 0 {
		return ErrBadSnapshot
	}

	hostKeys := make(map[string]HostKey, len(snapshot.HostKeys))
	for _, key := range snapshot.HostKeys {
		if !nonBlank(key.Fingerprint) || !nonBlank(key.HostName) || len(key.Addresses) == 0 {
			return ErrBadSnapshot
		}
		for _, address := range key.Addresses {
			if !nonBlank(address) {
				return ErrBadSnapshot
			}
		}
		if _, exists := hostKeys[key.Fingerprint]; exists {
			return ErrBadSnapshot
		}
		hostKeys[key.Fingerprint] = cloneHostKey(key)
	}

	allowEntries := make(map[string]*AllowEntry, len(snapshot.AllowEntries))
	for _, entry := range snapshot.AllowEntries {
		if !nonBlank(entry.HostName) || len(entry.Accounts) == 0 {
			return ErrBadSnapshot
		}
		accountSeen := make(map[string]struct{}, len(entry.Accounts))
		for _, account := range entry.Accounts {
			if !nonBlank(account) {
				return ErrBadSnapshot
			}
			if _, exists := accountSeen[account]; exists {
				return ErrBadSnapshot
			}
			accountSeen[account] = struct{}{}
		}

		hostExists := false
		for _, key := range hostKeys {
			if key.HostName == entry.HostName {
				hostExists = true
				break
			}
		}
		if !hostExists {
			return ErrBadSnapshot
		}

		if _, exists := allowEntries[entry.HostName]; exists {
			return ErrBadSnapshot
		}
		allowEntries[entry.HostName] = &AllowEntry{
			HostName: entry.HostName,
			Accounts: append([]string(nil), entry.Accounts...),
		}
	}

	sources := make(map[string]*sourceState, len(snapshot.Sources))
	for address, state := range snapshot.Sources {
		if state.Failures < 0 {
			return ErrBadSnapshot
		}
		copied := state
		sources[address] = &copied
	}

	g.hostKeys = hostKeys
	g.allowEntries = allowEntries
	g.sources = sources
	g.accepted = snapshot.Accepted
	g.rejected = snapshot.Rejected
	return nil
}

func (g *SshdHostbasedGate) evaluateLocked(req HostbasedRequest) (AuthResult, error) {
	if !req.SignatureValid {
		return AuthResult{}, ErrSignatureInvalid
	}

	key, ok := g.hostKeys[req.Fingerprint]
	if !ok {
		return AuthResult{}, ErrHostKeyNotFound
	}
	if key.Revoked {
		return AuthResult{}, ErrHostKeyRevoked
	}
	if req.DeclaredHostName != key.HostName {
		return AuthResult{}, ErrHostNameMismatch
	}
	if !containsString(key.Addresses, req.SourceAddress) {
		return AuthResult{}, ErrSourceMismatch
	}

	entry, ok := g.allowEntries[req.DeclaredHostName]
	if !ok || !containsString(entry.Accounts, req.Account) {
		return AuthResult{}, ErrAccountNotAllowed
	}

	return AuthResult{
		Fingerprint:     key.Fingerprint,
		HostName:        key.HostName,
		Account:         req.Account,
		AcceptedAt:      g.currentNowLocked(),
		FallbackAllowed: false,
	}, nil
}

func (g *SshdHostbasedGate) recordSourceFailureLocked(sourceAddress string) {
	state := g.sources[sourceAddress]
	if state == nil {
		state = &sourceState{}
		g.sources[sourceAddress] = state
	}
	state.Failures++
	if g.cfg.MaxFailuresPerSource > 0 && state.Failures >= g.cfg.MaxFailuresPerSource {
		state.Locked = true
	}
}

func (g *SshdHostbasedGate) resetSourceFailuresLocked(sourceAddress string) {
	state := g.sources[sourceAddress]
	if state == nil {
		return
	}
	state.Failures = 0
	state.Locked = false
}

func (g *SshdHostbasedGate) isSourceLockedLocked(sourceAddress string) bool {
	state := g.sources[sourceAddress]
	return state != nil && state.Locked
}

func (g *SshdHostbasedGate) ensureInitializedLocked() {
	if g.hostKeys == nil {
		g.hostKeys = make(map[string]HostKey)
	}
	if g.allowEntries == nil {
		g.allowEntries = make(map[string]*AllowEntry)
	}
	if g.sources == nil {
		g.sources = make(map[string]*sourceState)
	}
}

func (g *SshdHostbasedGate) currentNowLocked() time.Time {
	if !g.now.IsZero() {
		return g.now
	}
	return time.Now()
}

func cloneHostKey(key HostKey) HostKey {
	key.Addresses = append([]string(nil), key.Addresses...)
	return key
}

func cloneAllowEntry(entry AllowEntry) AllowEntry {
	entry.Accounts = append([]string(nil), entry.Accounts...)
	return entry
}

func containsString(values []string, wanted string) bool {
	for _, value := range values {
		if value == wanted {
			return true
		}
	}
	return false
}

func nonBlank(value string) bool {
	return strings.TrimSpace(value) != ""
}
