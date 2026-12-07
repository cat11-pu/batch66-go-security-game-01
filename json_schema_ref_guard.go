package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while loading schema documents and resolving in-document
// references.
var (
	ErrInvalidRequest   = errors.New("invalid request")
	ErrInvalidDocument  = errors.New("malformed document")
	ErrDocumentNotFound = errors.New("document not loaded")
	ErrExternalRef      = errors.New("external reference rejected")
	ErrRefNotFound      = errors.New("reference target not found")
	ErrRefCycle         = errors.New("reference cycle detected")
	ErrDepthLimit       = errors.New("reference depth limit exceeded")
	ErrRefBudget        = errors.New("reference budget exceeded")
	ErrBadPointer       = errors.New("malformed fragment pointer")
	ErrBadSnapshot      = errors.New("malformed reference guard snapshot")
)

// RefGuardConfig carries the bounds on reference depth, references per
// document and pointer segments.
type RefGuardConfig struct {
	MaxDepth           int
	MaxRefsPerDocument int
	MaxSegments        int
}

// RefHop is one resolved reference in traversal order.
type RefHop struct {
	Ref    string
	Target string
	Depth  int
}

// RefReport is the result of resolving every reachable reference of one
// document.
type RefReport struct {
	DocumentID string
	Digest     string
	RefCount   int
	MaxDepth   int
	Hops       []RefHop
}

// RefGuardStats reports document and resolution counters.
type RefGuardStats struct {
	Documents       int
	Cached          int
	ResolvedRefs    int
	RejectedRefs    int
	CycleRejections int
	CacheHits       int
	CacheMisses     int
}

// JsonSchemaRefGuard owns loaded schema documents and their cached reference
// resolutions.
type JsonSchemaRefGuard struct {
	cfg RefGuardConfig
	mu  sync.Mutex
}

// NewJsonSchemaRefGuard builds an empty guard with the given bounds.
func NewJsonSchemaRefGuard(cfg RefGuardConfig) *JsonSchemaRefGuard {
	return &JsonSchemaRefGuard{cfg: cfg}
}

// Config returns the bounds the guard was built with.
func (g *JsonSchemaRefGuard) Config() RefGuardConfig {
	return g.cfg
}

// LoadDocument stores one raw JSON document under documentID and returns its
// digest.
func (g *JsonSchemaRefGuard) LoadDocument(documentID string, raw []byte) (string, error) {
	return "", errNotImplemented
}

// DigestOf returns the digest of a loaded document.
func (g *JsonSchemaRefGuard) DigestOf(documentID string) (string, bool) {
	return "", false
}

// ResolveDocument resolves every reference reachable from the document root.
func (g *JsonSchemaRefGuard) ResolveDocument(documentID string) (RefReport, error) {
	return RefReport{}, errNotImplemented
}

// ResolveRef resolves one reference against a loaded document and returns the
// target JSON node.
func (g *JsonSchemaRefGuard) ResolveRef(documentID, ref string) (any, error) {
	return nil, errNotImplemented
}

// Invalidate drops a loaded document and its cached resolution.
func (g *JsonSchemaRefGuard) Invalidate(documentID string) error {
	return errNotImplemented
}

// Refs returns the reachable references of a document in lexicographic order.
func (g *JsonSchemaRefGuard) Refs(documentID string) []string {
	return nil
}

// Stats reports document and resolution counters.
func (g *JsonSchemaRefGuard) Stats() RefGuardStats {
	return RefGuardStats{}
}

// Snapshot exports loaded documents, digests and cached resolutions.
func (g *JsonSchemaRefGuard) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole guard state from a snapshot.
func (g *JsonSchemaRefGuard) Restore(data []byte) error {
	return errNotImplemented
}
