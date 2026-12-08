package task

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"sync"
)

// MediaTypeDNSMessage is the only media type accepted for DNS over HTTPS.
const MediaTypeDNSMessage = "application/dns-message"

const (
	snapshotMagic   = "gsb-batch66-doh-message-binding"
	snapshotVersion = 1
	cacheKeyPrefix  = "doh-binding-v1:"
	sha256HexLength = sha256.Size * 2
)

// Errors reported while registering endpoints and while binding requests and
// responses to one DNS message.
var (
	ErrInvalidConfig    = errors.New("invalid binding config")
	ErrInvalidEndpoint  = errors.New("invalid endpoint")
	ErrEndpointExists   = errors.New("endpoint already registered")
	ErrEndpointNotFound = errors.New("endpoint not registered")
	ErrMethodDenied     = errors.New("method not allowed")
	ErrMediaType        = errors.New("unsupported media type")
	ErrInvalidQuery     = errors.New("invalid dns parameter")
	ErrBodyTooLarge     = errors.New("body too large")
	ErrIDMismatch       = errors.New("message id mismatch")
	ErrQuestionMismatch = errors.New("question mismatch")
	ErrCacheKeyMismatch = errors.New("cache key mismatch")
	ErrCacheConflict    = errors.New("cache key conflict")
	ErrRedirectDenied   = errors.New("redirect denied")
	ErrUnexpectedStatus = errors.New("unexpected status")
	ErrEncodingMismatch = errors.New("content encoding mismatch")
	ErrBadSnapshot      = errors.New("malformed doh snapshot")
)

// BindingConfig carries the request and message size limits. A non-positive
// limit means the corresponding dimension is unbounded.
type BindingConfig struct {
	MaxBodyBytes    int
	MaxMessageBytes int
}

// EndpointInfo is one registered method and media type combination.
type EndpointInfo struct {
	Path      string
	Method    string
	MediaType string
}

// Request is one incoming DNS over HTTPS request.
type Request struct {
	Method    string
	Path      string
	MediaType string
	Query     string
	Body      []byte
	MessageID uint16
	CacheKey  string
}

// Response is one response to be checked against a bound request.
type Response struct {
	Status          int
	Location        string
	ContentType     string
	ContentEncoding string
	Body            []byte
}

// BoundRequest is the identity of one decoded request.
type BoundRequest struct {
	MessageID uint16
	Question  string
	Type      uint16
	Method    string
	Path      string
	MediaType string
	CacheKey  string
}

// BindingStats reports endpoint, bind and cache counters.
type BindingStats struct {
	Endpoints int
	Bound     int
	Cached    int
	Rejected  int
}

// dnsQuestion is the validated single question carried by a DNS message.
type dnsQuestion struct {
	ID    uint16
	Name  string
	Type  uint16
	Class uint16
}

// cacheEntry records the binding stored under one derived cache key together
// with the fingerprint of the exact wire message that produced it.
type cacheEntry struct {
	bound       BoundRequest
	fingerprint string
}

// cacheKeyIdentity is the canonical, unambiguous composition of a cache key.
type cacheKeyIdentity struct {
	Method    string `json:"method"`
	Path      string `json:"path"`
	MessageID uint16 `json:"message_id"`
	Question  string `json:"question"`
	QueryType uint16 `json:"query_type"`
}

// snapshotPayload is the versioned representation persisted by Snapshot.
type snapshotPayload struct {
	Magic         string               `json:"magic"`
	Version       int                  `json:"version"`
	Endpoints     []EndpointInfo       `json:"endpoints"`
	Entries       []snapshotCacheEntry `json:"entries"`
	BoundCount    int                  `json:"bound_count"`
	RejectedCount int                  `json:"rejected_count"`
}

// snapshotCacheEntry is one cache binding with its content fingerprint.
type snapshotCacheEntry struct {
	Key         string       `json:"key"`
	Bound       BoundRequest `json:"bound"`
	Fingerprint string       `json:"fingerprint"`
}

// DohMessageBinding registers endpoints and binds requests, cache keys and
// responses to one DNS message.
type DohMessageBinding struct {
	cfg       BindingConfig
	mu        sync.Mutex
	endpoints map[string]map[string]map[string]struct{}
	cache     map[string]cacheEntry
	stats     BindingStats
}

// NewDohMessageBinding builds an empty binding with the given limits.
func NewDohMessageBinding(cfg BindingConfig) *DohMessageBinding {
	return &DohMessageBinding{
		cfg:       cfg,
		endpoints: make(map[string]map[string]map[string]struct{}),
		cache:     make(map[string]cacheEntry),
	}
}

// Config returns the limits the binding was built with.
func (b *DohMessageBinding) Config() BindingConfig {
	return b.cfg
}

// RegisterEndpoint registers one path, method and media type combination.
func (b *DohMessageBinding) RegisterEndpoint(path, method, mediaType string) error {
	if !isValidEndpoint(path, method, mediaType) {
		return ErrInvalidEndpoint
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	methods, ok := b.endpoints[path]
	if !ok {
		methods = make(map[string]map[string]struct{})
		b.endpoints[path] = methods
	}
	mediaTypes, ok := methods[method]
	if !ok {
		mediaTypes = make(map[string]struct{})
		methods[method] = mediaTypes
	}
	if _, exists := mediaTypes[mediaType]; exists {
		return ErrEndpointExists
	}
	mediaTypes[mediaType] = struct{}{}
	return nil
}

// DecodeGetParam decodes one unpadded base64url dns parameter.
func (b *DohMessageBinding) DecodeGetParam(param string) ([]byte, error) {
	return decodeDNSParam(param)
}

// CacheKeyFor derives the canonical cache key of a request without touching
// registered endpoints or cache state.
func (b *DohMessageBinding) CacheKeyFor(req Request) (string, error) {
	msg, err := decodeRequestMessage(req)
	if err != nil {
		return "", err
	}
	question, err := parseDNSQuestion(msg)
	if err != nil {
		return "", err
	}
	return deriveCacheKey(req.Method, req.Path, question), nil
}

// Bind checks a request against the registered endpoints and records it.
func (b *DohMessageBinding) Bind(req Request) (BoundRequest, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	bound, err := b.bindLocked(req)
	if err != nil {
		b.stats.Rejected++
		return BoundRequest{}, err
	}
	return bound, nil
}

// bindLocked runs the full binding pipeline. The endpoint gate (path, then
// method, then media type) always runs before any message decoding.
func (b *DohMessageBinding) bindLocked(req Request) (BoundRequest, error) {
	methods, pathRegistered := b.endpoints[req.Path]
	if !pathRegistered {
		return BoundRequest{}, ErrEndpointNotFound
	}
	mediaTypes, methodRegistered := methods[req.Method]
	if !methodRegistered {
		return BoundRequest{}, ErrMethodDenied
	}
	if _, mediaRegistered := mediaTypes[req.MediaType]; !mediaRegistered {
		return BoundRequest{}, ErrMediaType
	}

	msg, err := decodeRequestMessage(req)
	if err != nil {
		return BoundRequest{}, err
	}

	if req.Method == "POST" {
		if b.limitExceeded(b.cfg.MaxBodyBytes, len(req.Body)) ||
			b.limitExceeded(b.cfg.MaxMessageBytes, len(msg)) {
			return BoundRequest{}, ErrBodyTooLarge
		}
	} else if b.limitExceeded(b.cfg.MaxMessageBytes, len(msg)) {
		return BoundRequest{}, ErrBodyTooLarge
	}

	question, err := parseDNSQuestion(msg)
	if err != nil {
		return BoundRequest{}, err
	}
	if question.ID != req.MessageID {
		return BoundRequest{}, ErrIDMismatch
	}

	key := deriveCacheKey(req.Method, req.Path, question)
	if req.CacheKey != "" && req.CacheKey != key {
		return BoundRequest{}, ErrCacheKeyMismatch
	}

	fingerprint := fingerprintMessage(msg)
	if existing, ok := b.cache[key]; ok {
		if existing.fingerprint != fingerprint {
			return BoundRequest{}, ErrCacheConflict
		}
		return existing.bound, nil
	}

	bound := BoundRequest{
		MessageID: question.ID,
		Question:  question.Name,
		Type:      question.Type,
		Method:    req.Method,
		Path:      req.Path,
		MediaType: req.MediaType,
		CacheKey:  key,
	}
	b.cache[key] = cacheEntry{bound: bound, fingerprint: fingerprint}
	b.stats.Bound++
	return bound, nil
}

// Lookup returns the binding recorded for a cache key.
func (b *DohMessageBinding) Lookup(cacheKey string) (BoundRequest, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()

	entry, ok := b.cache[cacheKey]
	if !ok {
		return BoundRequest{}, false
	}
	return entry.bound, true
}

// VerifyResponse checks a response against the binding it answers.
func (b *DohMessageBinding) VerifyResponse(bound BoundRequest, resp Response) error {
	if resp.Status >= 300 && resp.Status < 400 {
		return ErrRedirectDenied
	}
	if resp.Status != 200 {
		return ErrUnexpectedStatus
	}

	if resp.ContentType != bound.MediaType {
		return ErrMediaType
	}
	if resp.ContentEncoding != "" && resp.ContentEncoding != "identity" {
		return ErrEncodingMismatch
	}

	if b.limitExceeded(b.cfg.MaxMessageBytes, len(resp.Body)) {
		return ErrBodyTooLarge
	}

	question, err := parseDNSQuestion(resp.Body)
	if err != nil {
		return err
	}
	if question.ID != bound.MessageID {
		return ErrIDMismatch
	}
	if question.Name != bound.Question || question.Type != bound.Type {
		return ErrQuestionMismatch
	}
	return nil
}

// Stats reports endpoint, bind and cache counters.
func (b *DohMessageBinding) Stats() BindingStats {
	b.mu.Lock()
	defer b.mu.Unlock()

	endpointCount := 0
	for _, methods := range b.endpoints {
		for _, mediaTypes := range methods {
			endpointCount += len(mediaTypes)
		}
	}
	return BindingStats{
		Endpoints: endpointCount,
		Bound:     b.stats.Bound,
		Cached:    len(b.cache),
		Rejected:  b.stats.Rejected,
	}
}

// Snapshot exports endpoints, recorded bindings and counters.
func (b *DohMessageBinding) Snapshot() ([]byte, error) {
	b.mu.Lock()
	payload := snapshotPayload{
		Magic:         snapshotMagic,
		Version:       snapshotVersion,
		BoundCount:    b.stats.Bound,
		RejectedCount: b.stats.Rejected,
	}
	for path, methods := range b.endpoints {
		for method, mediaTypes := range methods {
			for mediaType := range mediaTypes {
				payload.Endpoints = append(payload.Endpoints, EndpointInfo{
					Path:      path,
					Method:    method,
					MediaType: mediaType,
				})
			}
		}
	}
	for key, entry := range b.cache {
		payload.Entries = append(payload.Entries, snapshotCacheEntry{
			Key:         key,
			Bound:       entry.bound,
			Fingerprint: entry.fingerprint,
		})
	}
	b.mu.Unlock()

	data, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the whole binding state from a snapshot. A rejected
// snapshot leaves the current state untouched.
func (b *DohMessageBinding) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrBadSnapshot
	}
	if payload.Magic != snapshotMagic || payload.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	endpoints := make(map[string]map[string]map[string]struct{})
	for _, endpoint := range payload.Endpoints {
		if !isValidEndpoint(endpoint.Path, endpoint.Method, endpoint.MediaType) {
			return ErrBadSnapshot
		}
		methods, ok := endpoints[endpoint.Path]
		if !ok {
			methods = make(map[string]map[string]struct{})
			endpoints[endpoint.Path] = methods
		}
		mediaTypes, ok := methods[endpoint.Method]
		if !ok {
			mediaTypes = make(map[string]struct{})
			methods[endpoint.Method] = mediaTypes
		}
		mediaTypes[endpoint.MediaType] = struct{}{}
	}

	cache := make(map[string]cacheEntry, len(payload.Entries))
	for _, entry := range payload.Entries {
		if entry.Key == "" || entry.Bound.CacheKey != entry.Key {
			return ErrBadSnapshot
		}
		if entry.Bound.Method == "" || entry.Bound.Path == "" || entry.Bound.MediaType == "" {
			return ErrBadSnapshot
		}
		if len(entry.Fingerprint) != sha256HexLength {
			return ErrBadSnapshot
		}
		if _, err := hex.DecodeString(entry.Fingerprint); err != nil {
			return ErrBadSnapshot
		}
		cache[entry.Key] = cacheEntry{bound: entry.Bound, fingerprint: entry.Fingerprint}
	}

	b.mu.Lock()
	b.endpoints = endpoints
	b.cache = cache
	b.stats.Bound = payload.BoundCount
	b.stats.Rejected = payload.RejectedCount
	b.mu.Unlock()
	return nil
}

func isValidEndpoint(path, method, mediaType string) bool {
	return strings.HasPrefix(path, "/") &&
		(method == "GET" || method == "POST") &&
		mediaType == MediaTypeDNSMessage
}

func (b *DohMessageBinding) limitExceeded(limit, value int) bool {
	return limit > 0 && value > limit
}

// decodeRequestMessage extracts the DNS wire message carried by a request
// according to its method-specific carrier rules.
func decodeRequestMessage(req Request) ([]byte, error) {
	switch req.Method {
	case "GET":
		if len(req.Body) != 0 {
			return nil, ErrInvalidQuery
		}
		param, err := extractDNSParameter(req.Query)
		if err != nil {
			return nil, err
		}
		return decodeDNSParam(param)
	case "POST":
		if req.Query != "" {
			return nil, ErrInvalidQuery
		}
		if len(req.Body) == 0 {
			return nil, ErrInvalidQuery
		}
		return req.Body, nil
	default:
		if len(req.Body) > 0 {
			return req.Body, nil
		}
		param, err := extractDNSParameter(req.Query)
		if err != nil {
			return nil, err
		}
		return decodeDNSParam(param)
	}
}

// extractDNSParameter parses the query string and requires exactly one
// dns parameter.
func extractDNSParameter(query string) (string, error) {
	if query == "" {
		return "", ErrInvalidQuery
	}

	param := ""
	count := 0
	for _, segment := range strings.Split(query, "&") {
		if segment == "" {
			return "", ErrInvalidQuery
		}
		key, value, hasEquals := strings.Cut(segment, "=")
		if !hasEquals || key != "dns" {
			return "", ErrInvalidQuery
		}
		decoded, err := url.QueryUnescape(value)
		if err != nil {
			return "", ErrInvalidQuery
		}
		count++
		if count > 1 {
			return "", ErrInvalidQuery
		}
		param = decoded
	}
	if count != 1 {
		return "", ErrInvalidQuery
	}
	return param, nil
}

// decodeDNSParam decodes one unpadded base64url parameter. A padding
// character is rejected explicitly.
func decodeDNSParam(param string) ([]byte, error) {
	if strings.Contains(param, "=") {
		return nil, ErrInvalidQuery
	}
	msg, err := base64.RawURLEncoding.DecodeString(param)
	if err != nil {
		return nil, ErrInvalidQuery
	}
	return msg, nil
}

// parseDNSQuestion validates the 12-byte header and the single question that
// follows it, returning the identity that binds the request and response.
func parseDNSQuestion(msg []byte) (dnsQuestion, error) {
	if len(msg) < 12 {
		return dnsQuestion{}, ErrInvalidQuery
	}

	id := binary.BigEndian.Uint16(msg[0:2])
	if binary.BigEndian.Uint16(msg[4:6]) != 1 {
		return dnsQuestion{}, ErrInvalidQuery
	}

	pos := 12
	labels := make([]string, 0, 4)
	for {
		if pos >= len(msg) {
			return dnsQuestion{}, ErrInvalidQuery
		}
		labelLength := int(msg[pos])
		pos++
		if labelLength == 0 {
			break
		}
		// Values with the top two bits set are compression pointers or
		// reserved lengths; plain labels are at most 63 bytes.
		if labelLength&0xC0 != 0 {
			return dnsQuestion{}, ErrInvalidQuery
		}
		if pos+labelLength > len(msg) {
			return dnsQuestion{}, ErrInvalidQuery
		}
		labels = append(labels, string(msg[pos:pos+labelLength]))
		pos += labelLength
	}

	if pos+4 > len(msg) {
		return dnsQuestion{}, ErrInvalidQuery
	}
	queryType := binary.BigEndian.Uint16(msg[pos : pos+2])
	queryClass := binary.BigEndian.Uint16(msg[pos+2 : pos+4])
	if queryClass != 1 {
		return dnsQuestion{}, ErrInvalidQuery
	}

	return dnsQuestion{
		ID:    id,
		Name:  strings.Join(labels, "."),
		Type:  queryType,
		Class: queryClass,
	}, nil
}

// deriveCacheKey builds the canonical key from method, path, message id,
// question name and query type only.
func deriveCacheKey(method, path string, question dnsQuestion) string {
	raw, _ := json.Marshal(cacheKeyIdentity{
		Method:    method,
		Path:      path,
		MessageID: question.ID,
		Question:  question.Name,
		QueryType: question.Type,
	})
	return cacheKeyPrefix + string(raw)
}

// fingerprintMessage hashes the exact wire message so two requests sharing a
// derived key but carrying different query content stay distinguishable.
func fingerprintMessage(msg []byte) string {
	sum := sha256.Sum256(msg)
	return hex.EncodeToString(sum[:])
}
