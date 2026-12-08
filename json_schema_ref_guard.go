package task

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sort"
	"strconv"
	"strings"
	"sync"
)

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

const (
	snapshotFormat  = "gsb/batch66-go-safety-vuln-01/json-schema-ref-guard"
	snapshotVersion = 1
)

type storedDocument struct {
	documentID string
	digest     string
	raw        []byte
	root       any
}

type cachedResolution struct {
	hops []RefHop
}

type snapshotDocument struct {
	ID     string `json:"id"`
	Digest string `json:"digest"`
	Raw    []byte `json:"raw"`
}

type snapshotCache struct {
	Digest string   `json:"digest"`
	Hops   []RefHop `json:"hops"`
}

type snapshotState struct {
	Format    string             `json:"format"`
	Version   int                `json:"version"`
	Stats     RefGuardStats      `json:"stats"`
	Documents []snapshotDocument `json:"documents"`
	Caches    []snapshotCache    `json:"caches"`
}

// JsonSchemaRefGuard owns loaded schema documents and their cached reference
// resolutions.
type JsonSchemaRefGuard struct {
	cfg       RefGuardConfig
	mu        sync.Mutex
	documents map[string]*storedDocument
	caches    map[string]*cachedResolution
	counters  RefGuardStats
}

// NewJsonSchemaRefGuard builds an empty guard with the given bounds.
func NewJsonSchemaRefGuard(cfg RefGuardConfig) *JsonSchemaRefGuard {
	return &JsonSchemaRefGuard{
		cfg:       cfg,
		documents: make(map[string]*storedDocument),
		caches:    make(map[string]*cachedResolution),
	}
}

// Config returns the bounds the guard was built with.
func (g *JsonSchemaRefGuard) Config() RefGuardConfig {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.cfg
}

// LoadDocument stores one raw JSON document under documentID and returns its
// SHA-256 digest over the original bytes.
func (g *JsonSchemaRefGuard) LoadDocument(documentID string, raw []byte) (string, error) {
	if documentID == "" || len(raw) == 0 {
		return "", ErrInvalidRequest
	}

	rawCopy := append([]byte(nil), raw...)
	var root any
	if err := json.Unmarshal(rawCopy, &root); err != nil {
		return "", ErrInvalidDocument
	}

	digestSum := sha256.Sum256(rawCopy)
	digest := hex.EncodeToString(digestSum[:])

	g.mu.Lock()
	defer g.mu.Unlock()
	if existing := g.documents[documentID]; existing != nil && existing.digest == digest {
		return digest, nil
	}

	g.documents[documentID] = &storedDocument{
		documentID: documentID,
		digest:     digest,
		raw:        rawCopy,
		root:       root,
	}
	g.pruneCachesLocked()
	return digest, nil
}

// DigestOf returns the digest of a loaded document.
func (g *JsonSchemaRefGuard) DigestOf(documentID string) (string, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	doc, ok := g.documents[documentID]
	if !ok {
		return "", false
	}
	return doc.digest, true
}

// ResolveDocument resolves every reachable reference of one document. A
// cached report is reused only when the document digest is unchanged.
func (g *JsonSchemaRefGuard) ResolveDocument(documentID string) (RefReport, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	doc, ok := g.documents[documentID]
	if !ok {
		return RefReport{}, ErrDocumentNotFound
	}

	if cache := g.caches[doc.digest]; cache != nil {
		g.counters.CacheHits++
		return buildReport(documentID, doc.digest, cache.hops), nil
	}

	report, err := analyzeDocument(documentID, doc.digest, doc.root, g.cfg)
	if err != nil {
		g.counters.RejectedRefs++
		if errors.Is(err, ErrRefCycle) {
			g.counters.CycleRejections++
		}
		return RefReport{}, err
	}

	g.caches[doc.digest] = &cachedResolution{hops: report.Hops}
	g.counters.ResolvedRefs += report.RefCount
	g.counters.CacheMisses++
	return buildReport(documentID, doc.digest, report.Hops), nil
}

// ResolveRef resolves one in-document fragment reference and returns a copy
// of the target JSON node.
func (g *JsonSchemaRefGuard) ResolveRef(documentID, ref string) (any, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	doc, ok := g.documents[documentID]
	if !ok {
		return nil, ErrDocumentNotFound
	}

	segments, _, err := parseFragmentRef(ref, g.cfg.MaxSegments)
	if err != nil {
		return nil, err
	}
	target, err := lookupPointer(doc.root, segments)
	if err != nil {
		return nil, err
	}
	return cloneJSONValue(target), nil
}

// Invalidate drops a loaded document and any cache entry no longer referenced
// by another loaded document with the same digest.
func (g *JsonSchemaRefGuard) Invalidate(documentID string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if _, ok := g.documents[documentID]; !ok {
		return ErrDocumentNotFound
	}
	delete(g.documents, documentID)
	g.pruneCachesLocked()
	return nil
}

// Refs returns the deduplicated reachable references in lexicographic order.
func (g *JsonSchemaRefGuard) Refs(documentID string) []string {
	g.mu.Lock()
	defer g.mu.Unlock()

	doc, ok := g.documents[documentID]
	if !ok {
		return []string{}
	}

	var hops []RefHop
	if cache := g.caches[doc.digest]; cache != nil {
		hops = cache.hops
	} else {
		report, _ := analyzeDocument(doc.documentID, doc.digest, doc.root, g.cfg)
		hops = report.Hops
	}
	return uniqueSortedRefs(hops)
}

// Stats reports document and resolution counters.
func (g *JsonSchemaRefGuard) Stats() RefGuardStats {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.statsLocked()
}

// Snapshot exports loaded documents, digests, cached resolutions and counters.
func (g *JsonSchemaRefGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	state := snapshotState{
		Format:  snapshotFormat,
		Version: snapshotVersion,
		Stats:   g.statsLocked(),
	}
	state.Documents = make([]snapshotDocument, 0, len(g.documents))
	for _, doc := range g.documents {
		state.Documents = append(state.Documents, snapshotDocument{
			ID:     doc.documentID,
			Digest: doc.digest,
			Raw:    append([]byte(nil), doc.raw...),
		})
	}
	sort.Slice(state.Documents, func(i, j int) bool {
		return state.Documents[i].ID < state.Documents[j].ID
	})

	state.Caches = make([]snapshotCache, 0, len(g.caches))
	for digest, cache := range g.caches {
		state.Caches = append(state.Caches, snapshotCache{
			Digest: digest,
			Hops:   cloneRefHops(cache.hops),
		})
	}
	sort.Slice(state.Caches, func(i, j int) bool {
		return state.Caches[i].Digest < state.Caches[j].Digest
	})

	return json.Marshal(state)
}

// Restore replaces the whole guard state from a validated snapshot. Invalid
// payloads leave the current documents, caches and counters untouched.
func (g *JsonSchemaRefGuard) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var state snapshotState
	if err := json.Unmarshal(data, &state); err != nil {
		return ErrBadSnapshot
	}
	if state.Format != snapshotFormat || state.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	documents := make(map[string]*storedDocument, len(state.Documents))
	for _, item := range state.Documents {
		if item.ID == "" || item.Digest == "" || len(item.Raw) == 0 {
			return ErrBadSnapshot
		}
		digestSum := sha256.Sum256(item.Raw)
		if hex.EncodeToString(digestSum[:]) != item.Digest {
			return ErrBadSnapshot
		}
		var root any
		if err := json.Unmarshal(item.Raw, &root); err != nil {
			return ErrBadSnapshot
		}
		if _, exists := documents[item.ID]; exists {
			return ErrBadSnapshot
		}
		raw := append([]byte(nil), item.Raw...)
		documents[item.ID] = &storedDocument{
			documentID: item.ID,
			digest:     item.Digest,
			raw:        raw,
			root:       root,
		}
	}

	caches := make(map[string]*cachedResolution, len(state.Caches))
	for _, item := range state.Caches {
		if item.Digest == "" {
			return ErrBadSnapshot
		}
		hops := make([]RefHop, 0, len(item.Hops))
		for _, hop := range item.Hops {
			if hop.Ref == "" || hop.Target == "" || hop.Depth <= 0 ||
				!isFragmentRef(hop.Ref) || !isFragmentRef(hop.Target) {
				return ErrBadSnapshot
			}
			hops = append(hops, hop)
		}
		if _, exists := caches[item.Digest]; exists {
			return ErrBadSnapshot
		}
		caches[item.Digest] = &cachedResolution{hops: hops}
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.documents = documents
	g.caches = caches
	g.counters = state.Stats
	g.pruneCachesLocked()
	return nil
}

func (g *JsonSchemaRefGuard) statsLocked() RefGuardStats {
	cachedDocuments := 0
	for _, doc := range g.documents {
		if g.caches[doc.digest] != nil {
			cachedDocuments++
		}
	}
	return RefGuardStats{
		Documents:       len(g.documents),
		Cached:          cachedDocuments,
		ResolvedRefs:    g.counters.ResolvedRefs,
		RejectedRefs:    g.counters.RejectedRefs,
		CycleRejections: g.counters.CycleRejections,
		CacheHits:       g.counters.CacheHits,
		CacheMisses:     g.counters.CacheMisses,
	}
}

func (g *JsonSchemaRefGuard) pruneCachesLocked() {
	referencedDigests := make(map[string]struct{}, len(g.documents))
	for _, doc := range g.documents {
		referencedDigests[doc.digest] = struct{}{}
	}
	for digest := range g.caches {
		if _, referenced := referencedDigests[digest]; !referenced {
			delete(g.caches, digest)
		}
	}
}

func buildReport(documentID, digest string, hops []RefHop) RefReport {
	clonedHops := cloneRefHops(hops)
	maxDepth := 0
	for _, hop := range clonedHops {
		if hop.Depth > maxDepth {
			maxDepth = hop.Depth
		}
	}
	return RefReport{
		DocumentID: documentID,
		Digest:     digest,
		RefCount:   len(clonedHops),
		MaxDepth:   maxDepth,
		Hops:       clonedHops,
	}
}

func cloneRefHops(hops []RefHop) []RefHop {
	cloned := make([]RefHop, len(hops))
	copy(cloned, hops)
	return cloned
}

func uniqueSortedRefs(hops []RefHop) []string {
	seen := make(map[string]struct{}, len(hops))
	refs := make([]string, 0, len(hops))
	for _, hop := range hops {
		if _, exists := seen[hop.Ref]; exists {
			continue
		}
		seen[hop.Ref] = struct{}{}
		refs = append(refs, hop.Ref)
	}
	sort.Strings(refs)
	return refs
}

type documentAnalyzer struct {
	root any
	cfg  RefGuardConfig
	hops []RefHop
}

func analyzeDocument(documentID, digest string, root any, cfg RefGuardConfig) (RefReport, error) {
	analyzer := &documentAnalyzer{
		root: root,
		cfg:  cfg,
		hops: make([]RefHop, 0),
	}
	if err := analyzer.walk(root, 0, nil); err != nil {
		return RefReport{
			DocumentID: documentID,
			Digest:     digest,
			Hops:       cloneRefHops(analyzer.hops),
		}, err
	}
	return buildReport(documentID, digest, analyzer.hops), nil
}

func (a *documentAnalyzer) walk(value any, depth int, chain []string) error {
	switch node := value.(type) {
	case map[string]any:
		if rawRef, exists := node["$ref"]; exists {
			if ref, ok := rawRef.(string); ok {
				return a.follow(ref, depth, chain)
			}
		}

		keys := make([]string, 0, len(node))
		for key := range node {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			if err := a.walk(node[key], depth, chain); err != nil {
				return err
			}
		}
	case []any:
		for _, item := range node {
			if err := a.walk(item, depth, chain); err != nil {
				return err
			}
		}
	}
	return nil
}

func (a *documentAnalyzer) follow(ref string, parentDepth int, chain []string) error {
	segments, targetPath, err := parseFragmentRef(ref, a.cfg.MaxSegments)
	if err != nil {
		return err
	}

	nextDepth := parentDepth + 1
	if len(a.hops)+1 > a.cfg.MaxRefsPerDocument {
		return ErrRefBudget
	}
	if nextDepth > a.cfg.MaxDepth {
		return ErrDepthLimit
	}
	for _, activeRef := range chain {
		if activeRef == ref {
			return ErrRefCycle
		}
	}

	target, err := lookupPointer(a.root, segments)
	if err != nil {
		return err
	}

	a.hops = append(a.hops, RefHop{
		Ref:    ref,
		Target: targetPath,
		Depth:  nextDepth,
	})

	nextChain := make([]string, 0, len(chain)+1)
	nextChain = append(nextChain, chain...)
	nextChain = append(nextChain, ref)
	return a.walk(target, nextDepth, nextChain)
}

func parseFragmentRef(ref string, maxSegments int) ([]string, string, error) {
	if ref == "#" {
		return nil, "#", nil
	}
	if !strings.HasPrefix(ref, "#/") {
		return nil, "", ErrExternalRef
	}

	segments := strings.Split(ref[2:], "/")
	if len(segments) > maxSegments {
		return nil, "", ErrBadPointer
	}
	return segments, ref, nil
}

func isFragmentRef(ref string) bool {
	return ref == "#" || strings.HasPrefix(ref, "#/")
}

func lookupPointer(root any, segments []string) (any, error) {
	current := root
	for _, segment := range segments {
		switch node := current.(type) {
		case map[string]any:
			value, exists := node[segment]
			if !exists {
				return nil, ErrRefNotFound
			}
			current = value
		case []any:
			index, err := strconv.Atoi(segment)
			if err != nil || index < 0 || index >= len(node) {
				return nil, ErrRefNotFound
			}
			current = node[index]
		default:
			return nil, ErrRefNotFound
		}
	}
	return current, nil
}

func cloneJSONValue(value any) any {
	switch node := value.(type) {
	case map[string]any:
		cloned := make(map[string]any, len(node))
		for key, item := range node {
			cloned[key] = cloneJSONValue(item)
		}
		return cloned
	case []any:
		cloned := make([]any, len(node))
		for index, item := range node {
			cloned[index] = cloneJSONValue(item)
		}
		return cloned
	default:
		return value
	}
}
