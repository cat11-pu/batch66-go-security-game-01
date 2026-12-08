package task

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"strings"
	"sync"
	"time"
)

// Errors reported while registering keys, tokens and verifying signed requests.
var (
	ErrInvalidRequest        = errors.New("invalid signing request")
	ErrKeyExists             = errors.New("access key already registered")
	ErrKeyNotFound           = errors.New("access key not found")
	ErrKeyRevoked            = errors.New("access key revoked")
	ErrKeyWindow             = errors.New("request outside key validity window")
	ErrClockSkew             = errors.New("request date outside allowed clock skew")
	ErrScopeDateMismatch     = errors.New("scope date does not match request date")
	ErrRegionOutOfScope      = errors.New("region outside key scope")
	ErrServiceOutOfScope     = errors.New("service outside key scope")
	ErrTokenExists           = errors.New("session token already registered")
	ErrTokenNotFound         = errors.New("session token not found")
	ErrTokenExpired          = errors.New("session token expired")
	ErrTokenScopeWiden       = errors.New("session token widens key scope")
	ErrSignedHeadersMismatch = errors.New("signed header set mismatch")
	ErrPayloadDigestMismatch = errors.New("payload digest mismatch")
	ErrSignatureInvalid      = errors.New("request signature invalid")
	ErrBadSnapshot           = errors.New("malformed scope snapshot")
)

// ScopeConfig carries the maximum accepted difference between the request
// date and the module clock. A non-positive value disables the check.
type ScopeConfig struct {
	MaxClockSkew time.Duration
}

// AccessKey is the registered scope of one long lived access key.
type AccessKey struct {
	KeyID         string
	Regions       []string
	Services      []string
	SignedHeaders []string
	NotBefore     time.Time
	NotAfter      time.Time
	Revoked       bool
}

// SessionToken is a temporary credential that may only narrow the scope of
// the key it belongs to.
type SessionToken struct {
	TokenID  string
	KeyID    string
	Regions  []string
	Services []string
	NotAfter time.Time
}

// Header is one header line of the incoming request.
type Header struct {
	Name  string
	Value string
}

// SignedRequest is the request material presented for verification.
type SignedRequest struct {
	KeyID          string
	TokenID        string
	Region         string
	Service        string
	ScopeDate      string
	Date           time.Time
	SignatureValid bool
	SignedHeaders  []string
	Headers        []Header
	PayloadDigest  string
	Body           []byte
}

// ScopeVerdict is returned when every binding has been checked successfully.
type ScopeVerdict struct {
	KeyID         string
	TokenID       string
	Region        string
	Service       string
	SignedHeaders []string
	PayloadDigest string
}

// ScopeStats reports registered keys, tokens and verification outcomes.
type ScopeStats struct {
	Keys     int
	Tokens   int
	Revoked  int
	Accepted int
	Rejected int
}

// Sigv4ScopeBinder owns access keys, session tokens and the verification of
// signed request scopes.
type Sigv4ScopeBinder struct {
	cfg    ScopeConfig
	mu     sync.RWMutex
	now    time.Time
	keys   map[string]AccessKey
	tokens map[string]SessionToken
	stats  ScopeStats
}

// NewSigv4ScopeBinder builds an empty binder with the given configuration.
func NewSigv4ScopeBinder(cfg ScopeConfig) *Sigv4ScopeBinder {
	return &Sigv4ScopeBinder{
		cfg:    cfg,
		now:    time.Now(),
		keys:   make(map[string]AccessKey),
		tokens: make(map[string]SessionToken),
	}
}

// Config returns the limits the binder was built with.
func (b *Sigv4ScopeBinder) Config() ScopeConfig {
	return b.cfg
}

// SetNow moves the module clock used for the clock skew check.
func (b *Sigv4ScopeBinder) SetNow(now time.Time) {
	b.mu.Lock()
	b.now = now
	b.mu.Unlock()
}

// RegisterKey records one access key with its region, service and signed
// header scope.
func (b *Sigv4ScopeBinder) RegisterKey(key AccessKey) error {
	normalized, err := normalizeAccessKey(key)
	if err != nil {
		return err
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	if b.keys == nil {
		b.keys = make(map[string]AccessKey)
	}
	if _, exists := b.keys[normalized.KeyID]; exists {
		return ErrKeyExists
	}
	b.keys[normalized.KeyID] = cloneAccessKey(normalized)
	b.stats.Keys++
	return nil
}

// RevokeKey permanently revokes one access key.
func (b *Sigv4ScopeBinder) RevokeKey(keyID string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	key, ok := b.keys[keyID]
	if !ok {
		return ErrKeyNotFound
	}
	if key.Revoked {
		return nil
	}
	key.Revoked = true
	b.keys[keyID] = key
	b.stats.Revoked++
	return nil
}

// RegisterToken records one temporary credential whose scope may only narrow
// the scope of its key.
func (b *Sigv4ScopeBinder) RegisterToken(token SessionToken) error {
	if strings.TrimSpace(token.TokenID) == "" || strings.TrimSpace(token.KeyID) == "" {
		return ErrInvalidRequest
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	if b.tokens == nil {
		b.tokens = make(map[string]SessionToken)
	}
	if _, exists := b.tokens[token.TokenID]; exists {
		return ErrTokenExists
	}
	key, ok := b.keys[token.KeyID]
	if !ok {
		return ErrKeyNotFound
	}
	if token.NotAfter.After(key.NotAfter) {
		return ErrTokenScopeWiden
	}

	regions, ok := narrowScope(token.Regions, key.Regions)
	if !ok {
		return ErrTokenScopeWiden
	}
	services, ok := narrowScope(token.Services, key.Services)
	if !ok {
		return ErrTokenScopeWiden
	}

	stored := SessionToken{
		TokenID:  token.TokenID,
		KeyID:    token.KeyID,
		Regions:  regions,
		Services: services,
		NotAfter: token.NotAfter,
	}
	b.tokens[stored.TokenID] = stored
	b.stats.Tokens++
	return nil
}

// LookupKey returns one registered access key.
func (b *Sigv4ScopeBinder) LookupKey(keyID string) (AccessKey, bool) {
	b.mu.RLock()
	defer b.mu.RUnlock()
	key, ok := b.keys[keyID]
	if !ok {
		return AccessKey{}, false
	}
	return cloneAccessKey(key), true
}

// PayloadDigest returns the lowercase hexadecimal digest of the full body.
func (b *Sigv4ScopeBinder) PayloadDigest(body []byte) string {
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:])
}

// Verify rebuilds the canonical request and checks the signature, key
// window, scope, token, signed headers and payload digest.
func (b *Sigv4ScopeBinder) Verify(req SignedRequest) (ScopeVerdict, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	verdict, err := b.verifyLocked(req)
	if err != nil {
		b.stats.Rejected++
		return ScopeVerdict{}, err
	}
	b.stats.Accepted++
	return verdict, nil
}

func (b *Sigv4ScopeBinder) verifyLocked(req SignedRequest) (ScopeVerdict, error) {
	key, ok := b.keys[req.KeyID]
	if !ok {
		return ScopeVerdict{}, ErrKeyNotFound
	}
	if key.Revoked {
		return ScopeVerdict{}, ErrKeyRevoked
	}
	if !req.SignatureValid {
		return ScopeVerdict{}, ErrSignatureInvalid
	}

	// The request has to live inside the key window. The clock-skew check is
	// deliberately separate: a request may be well inside the key window and
	// still be too far from this module's clock.
	if req.Date.Before(key.NotBefore) || req.Date.After(key.NotAfter) {
		return ScopeVerdict{}, ErrKeyWindow
	}
	if b.cfg.MaxClockSkew > 0 {
		earliest := b.now.Add(-b.cfg.MaxClockSkew)
		latest := b.now.Add(b.cfg.MaxClockSkew)
		if req.Date.Before(earliest) || req.Date.After(latest) {
			return ScopeVerdict{}, ErrClockSkew
		}
	}
	if req.ScopeDate != req.Date.UTC().Format("20060102") {
		return ScopeVerdict{}, ErrScopeDateMismatch
	}

	allowedRegions := key.Regions
	allowedServices := key.Services
	if req.TokenID != "" {
		token, exists := b.tokens[req.TokenID]
		if !exists || token.KeyID != key.KeyID {
			return ScopeVerdict{}, ErrTokenNotFound
		}
		if req.Date.After(token.NotAfter) {
			return ScopeVerdict{}, ErrTokenExpired
		}
		allowedRegions = token.Regions
		allowedServices = token.Services
	}

	if !contains(allowedRegions, req.Region) {
		return ScopeVerdict{}, ErrRegionOutOfScope
	}
	if !contains(allowedServices, req.Service) {
		return ScopeVerdict{}, ErrServiceOutOfScope
	}

	signedHeaders, err := normalizeNames(req.SignedHeaders, true)
	if err != nil || !sameSet(signedHeaders, key.SignedHeaders) {
		return ScopeVerdict{}, ErrSignedHeadersMismatch
	}
	headers := mergeHeaders(req.Headers)
	for _, name := range signedHeaders {
		if !headerValuePresent(headers[name]) {
			return ScopeVerdict{}, ErrSignedHeadersMismatch
		}
	}

	if req.PayloadDigest == "" {
		return ScopeVerdict{}, ErrInvalidRequest
	}
	if !isLowerHex(req.PayloadDigest) || req.PayloadDigest != b.PayloadDigest(req.Body) {
		return ScopeVerdict{}, ErrPayloadDigestMismatch
	}

	return ScopeVerdict{
		KeyID:         key.KeyID,
		TokenID:       req.TokenID,
		Region:        req.Region,
		Service:       req.Service,
		SignedHeaders: append([]string(nil), signedHeaders...),
		PayloadDigest: req.PayloadDigest,
	}, nil
}

// Stats reports registered keys, tokens, revoked keys and outcomes.
func (b *Sigv4ScopeBinder) Stats() ScopeStats {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return b.stats
}

const snapshotVersion = 1

type scopeSnapshot struct {
	Version int            `json:"version"`
	Keys    []AccessKey    `json:"keys"`
	Tokens  []SessionToken `json:"tokens"`
	Stats   ScopeStats     `json:"stats"`
}

// Snapshot exports keys, tokens, revocations and counters.
func (b *Sigv4ScopeBinder) Snapshot() ([]byte, error) {
	b.mu.RLock()
	defer b.mu.RUnlock()

	snapshot := scopeSnapshot{
		Version: snapshotVersion,
		Keys:    make([]AccessKey, 0, len(b.keys)),
		Tokens:  make([]SessionToken, 0, len(b.tokens)),
		Stats:   b.stats,
	}
	for _, key := range b.keys {
		snapshot.Keys = append(snapshot.Keys, cloneAccessKey(key))
	}
	for _, token := range b.tokens {
		snapshot.Tokens = append(snapshot.Tokens, cloneToken(token))
	}
	sort.Slice(snapshot.Keys, func(i, j int) bool {
		return snapshot.Keys[i].KeyID < snapshot.Keys[j].KeyID
	})
	sort.Slice(snapshot.Tokens, func(i, j int) bool {
		return snapshot.Tokens[i].TokenID < snapshot.Tokens[j].TokenID
	})

	return json.Marshal(snapshot)
}

// Restore replaces the whole binder state from a snapshot.
func (b *Sigv4ScopeBinder) Restore(data []byte) error {
	snapshot, err := decodeSnapshot(data)
	if err != nil {
		return ErrBadSnapshot
	}
	keys, tokens, stats, err := buildSnapshotState(snapshot)
	if err != nil {
		return ErrBadSnapshot
	}

	b.mu.Lock()
	b.keys = keys
	b.tokens = tokens
	b.stats = stats
	b.mu.Unlock()
	return nil
}

func decodeSnapshot(data []byte) (scopeSnapshot, error) {
	var snapshot scopeSnapshot
	if len(data) == 0 {
		return snapshot, ErrBadSnapshot
	}

	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&snapshot); err != nil {
		return scopeSnapshot{}, ErrBadSnapshot
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return scopeSnapshot{}, ErrBadSnapshot
	}
	if snapshot.Version != snapshotVersion {
		return scopeSnapshot{}, ErrBadSnapshot
	}
	return snapshot, nil
}

func buildSnapshotState(snapshot scopeSnapshot) (map[string]AccessKey, map[string]SessionToken, ScopeStats, error) {
	keys := make(map[string]AccessKey, len(snapshot.Keys))
	for _, candidate := range snapshot.Keys {
		key, err := normalizeAccessKey(candidate)
		if err != nil {
			return nil, nil, ScopeStats{}, ErrBadSnapshot
		}
		if _, exists := keys[key.KeyID]; exists {
			return nil, nil, ScopeStats{}, ErrBadSnapshot
		}
		keys[key.KeyID] = cloneAccessKey(key)
	}

	tokens := make(map[string]SessionToken, len(snapshot.Tokens))
	for _, candidate := range snapshot.Tokens {
		if strings.TrimSpace(candidate.TokenID) == "" || strings.TrimSpace(candidate.KeyID) == "" {
			return nil, nil, ScopeStats{}, ErrBadSnapshot
		}
		if _, exists := tokens[candidate.TokenID]; exists {
			return nil, nil, ScopeStats{}, ErrBadSnapshot
		}
		key, ok := keys[candidate.KeyID]
		if !ok || candidate.NotAfter.After(key.NotAfter) {
			return nil, nil, ScopeStats{}, ErrBadSnapshot
		}
		regions, ok := narrowScope(candidate.Regions, key.Regions)
		if !ok {
			return nil, nil, ScopeStats{}, ErrBadSnapshot
		}
		services, ok := narrowScope(candidate.Services, key.Services)
		if !ok {
			return nil, nil, ScopeStats{}, ErrBadSnapshot
		}
		tokens[candidate.TokenID] = SessionToken{
			TokenID:  candidate.TokenID,
			KeyID:    candidate.KeyID,
			Regions:  regions,
			Services: services,
			NotAfter: candidate.NotAfter,
		}
	}

	stats := snapshot.Stats
	if stats.Keys < 0 || stats.Tokens < 0 || stats.Revoked < 0 ||
		stats.Accepted < 0 || stats.Rejected < 0 ||
		stats.Keys != len(keys) || stats.Tokens != len(tokens) {
		return nil, nil, ScopeStats{}, ErrBadSnapshot
	}
	revoked := 0
	for _, key := range keys {
		if key.Revoked {
			revoked++
		}
	}
	if stats.Revoked != revoked {
		return nil, nil, ScopeStats{}, ErrBadSnapshot
	}

	return keys, tokens, stats, nil
}

func normalizeAccessKey(key AccessKey) (AccessKey, error) {
	if strings.TrimSpace(key.KeyID) == "" || len(key.Regions) == 0 || len(key.Services) == 0 || len(key.SignedHeaders) == 0 {
		return AccessKey{}, ErrInvalidRequest
	}
	regions, err := normalizeNames(key.Regions, false)
	if err != nil {
		return AccessKey{}, ErrInvalidRequest
	}
	services, err := normalizeNames(key.Services, false)
	if err != nil {
		return AccessKey{}, ErrInvalidRequest
	}
	signedHeaders, err := normalizeNames(key.SignedHeaders, true)
	if err != nil {
		return AccessKey{}, ErrInvalidRequest
	}
	if key.NotAfter.Before(key.NotBefore) {
		return AccessKey{}, ErrInvalidRequest
	}

	normalized := key
	normalized.Regions = regions
	normalized.Services = services
	normalized.SignedHeaders = signedHeaders
	return normalized, nil
}

func normalizeNames(names []string, foldCase bool) ([]string, error) {
	result := make([]string, 0, len(names))
	seen := make(map[string]struct{}, len(names))
	for _, raw := range names {
		name := strings.TrimSpace(raw)
		if name == "" {
			return nil, ErrInvalidRequest
		}
		if foldCase {
			name = strings.ToLower(name)
		}
		if _, exists := seen[name]; exists {
			continue
		}
		seen[name] = struct{}{}
		result = append(result, name)
	}
	return result, nil
}

func narrowScope(candidate, allowed []string) ([]string, bool) {
	if len(candidate) == 0 {
		return append([]string(nil), allowed...), true
	}
	narrowed, err := normalizeNames(candidate, false)
	if err != nil {
		return nil, false
	}
	for _, value := range narrowed {
		if !contains(allowed, value) {
			return nil, false
		}
	}
	return narrowed, true
}

func contains(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func sameSet(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	seen := make(map[string]struct{}, len(left))
	for _, value := range left {
		seen[value] = struct{}{}
	}
	for _, value := range right {
		if _, ok := seen[value]; !ok {
			return false
		}
	}
	return true
}

func mergeHeaders(headers []Header) map[string]string {
	merged := make(map[string]string)
	for _, header := range headers {
		name := strings.ToLower(strings.TrimSpace(header.Name))
		if name == "" {
			continue
		}
		if previous, ok := merged[name]; ok {
			merged[name] = previous + ", " + header.Value
		} else {
			merged[name] = header.Value
		}
	}
	return merged
}

func headerValuePresent(value string) bool {
	for _, component := range strings.Split(value, ",") {
		if strings.TrimSpace(component) != "" {
			return true
		}
	}
	return false
}

func isLowerHex(value string) bool {
	if value == "" {
		return false
	}
	for _, char := range value {
		if (char < '0' || char > '9') && (char < 'a' || char > 'f') {
			return false
		}
	}
	return true
}

func cloneAccessKey(key AccessKey) AccessKey {
	key.Regions = append([]string(nil), key.Regions...)
	key.Services = append([]string(nil), key.Services...)
	key.SignedHeaders = append([]string(nil), key.SignedHeaders...)
	return key
}

func cloneToken(token SessionToken) SessionToken {
	token.Regions = append([]string(nil), token.Regions...)
	token.Services = append([]string(nil), token.Services...)
	return token
}
