package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// MediaTypeDNSMessage is the only media type accepted for DNS over HTTPS.
const MediaTypeDNSMessage = "application/dns-message"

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

// BindingConfig carries the request and message size limits.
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

// DohMessageBinding registers endpoints and binds requests, cache keys and
// responses to one DNS message.
type DohMessageBinding struct {
	cfg BindingConfig
	mu  sync.Mutex
}

// NewDohMessageBinding builds an empty binding with the given limits.
func NewDohMessageBinding(cfg BindingConfig) *DohMessageBinding {
	return &DohMessageBinding{cfg: cfg}
}

// Config returns the limits the binding was built with.
func (b *DohMessageBinding) Config() BindingConfig {
	return b.cfg
}

// RegisterEndpoint registers one path, method and media type combination.
func (b *DohMessageBinding) RegisterEndpoint(path, method, mediaType string) error {
	return errNotImplemented
}

// DecodeGetParam decodes one unpadded base64url dns parameter.
func (b *DohMessageBinding) DecodeGetParam(param string) ([]byte, error) {
	return nil, errNotImplemented
}

// CacheKeyFor derives the canonical cache key of a request.
func (b *DohMessageBinding) CacheKeyFor(req Request) (string, error) {
	return "", errNotImplemented
}

// Bind checks a request against the registered endpoints and records it.
func (b *DohMessageBinding) Bind(req Request) (BoundRequest, error) {
	return BoundRequest{}, errNotImplemented
}

// Lookup returns the binding recorded for a cache key.
func (b *DohMessageBinding) Lookup(cacheKey string) (BoundRequest, bool) {
	return BoundRequest{}, false
}

// VerifyResponse checks a response against the binding it answers.
func (b *DohMessageBinding) VerifyResponse(bound BoundRequest, resp Response) error {
	return errNotImplemented
}

// Stats reports endpoint, bind and cache counters.
func (b *DohMessageBinding) Stats() BindingStats {
	return BindingStats{}
}

// Snapshot exports endpoints, recorded bindings and counters.
func (b *DohMessageBinding) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole binding state from a snapshot.
func (b *DohMessageBinding) Restore(data []byte) error {
	return errNotImplemented
}
