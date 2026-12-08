package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"sync"
)

// Errors reported while registering type signatures and while decoding a
// stream against the registered table.
var (
	ErrInvalidDeclaration  = errors.New("invalid type declaration")
	ErrInterfaceType       = errors.New("interface type is not supported")
	ErrTypeConflict        = errors.New("type signature conflict")
	ErrRegistryFull        = errors.New("type registry is full")
	ErrUnknownType         = errors.New("unknown type identifier")
	ErrMissingDefinition   = errors.New("type definition missing on first appearance")
	ErrSignatureMismatch   = errors.New("declared signature does not match registry")
	ErrDuplicateDefinition = errors.New("type defined twice in one stream")
	ErrValueShape          = errors.New("value fields do not match declaration")
	ErrDepthExceeded       = errors.New("decode depth budget exceeded")
	ErrValueTooLarge       = errors.New("single value exceeds byte budget")
	ErrTrailingBytes       = errors.New("bytes remain after the last value")
	ErrBadSnapshot         = errors.New("malformed registry snapshot")
)

// Field kinds accepted by the registry.
const (
	KindInt       = "int"
	KindString    = "string"
	KindBool      = "bool"
	KindBytes     = "bytes"
	KindInterface = "interface"
)

// FieldSpec is one field of a registered type signature.
type FieldSpec struct {
	Name string
	Kind string
}

// TypeDecl is one type signature as declared by a producer.
type TypeDecl struct {
	TypeID   string
	TypeName string
	Fields   []FieldSpec
}

// FieldValue carries the payload of one field of a decoded value.
type FieldValue struct {
	Name string
	Kind string
	Int  int64
	Text string
	Bool bool
	Data []byte
}

// WireNode is one value in the stream. Decl is present only when the node
// defines its type for the first time in the stream.
type WireNode struct {
	TypeID string
	Decl   *TypeDecl
	Fields []FieldValue
	Child  *WireNode
}

// WireStream is a sequence of values followed by an optional trailer.
type WireStream struct {
	Nodes   []WireNode
	Trailer []byte
}

// DecodedValue is one value restored from a stream.
type DecodedValue struct {
	TypeID   string
	TypeName string
	Fields   []FieldValue
	Depth    int
}

// GuardConfig carries the registry and decode budgets. Non-positive values
// mean no bound.
type GuardConfig struct {
	MaxTypes      int
	MaxDepth      int
	MaxValueBytes int
}

// GuardStats reports registry and decode counters.
type GuardStats struct {
	RegisteredTypes int
	DecodedValues   int
	RejectedStreams int
	Declarations    int
}

// GobTypeRegistryGuard owns the registered type signatures and decodes
// streams strictly against them.
type GobTypeRegistryGuard struct {
	cfg   GuardConfig
	mu    sync.Mutex
	types map[string]TypeDecl
	names map[string]string
	stats GuardStats
}

// NewGobTypeRegistryGuard builds an empty registry with the given budgets.
func NewGobTypeRegistryGuard(cfg GuardConfig) *GobTypeRegistryGuard {
	return &GobTypeRegistryGuard{
		cfg:   cfg,
		types: make(map[string]TypeDecl),
		names: make(map[string]string),
	}
}

// Config returns the budgets the guard was built with.
func (g *GobTypeRegistryGuard) Config() GuardConfig {
	return g.cfg
}

// RegisterType adds one concrete type signature to the registry.
func (g *GobTypeRegistryGuard) RegisterType(decl TypeDecl) error {
	if err := validateRegistration(decl); err != nil {
		return err
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.ensureState()

	if existing, ok := g.types[decl.TypeID]; ok {
		if sameSignature(existing, decl) {
			return nil
		}
		return ErrTypeConflict
	}
	if owner, ok := g.names[decl.TypeName]; ok && owner != decl.TypeID {
		return ErrTypeConflict
	}
	if g.cfg.MaxTypes > 0 && len(g.types) >= g.cfg.MaxTypes {
		return ErrRegistryFull
	}

	g.types[decl.TypeID] = cloneDecl(decl)
	g.names[decl.TypeName] = decl.TypeID
	g.stats.Declarations++
	return nil
}

// LookupType returns the registered signature of one type identifier.
func (g *GobTypeRegistryGuard) LookupType(typeID string) (TypeDecl, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	decl, ok := g.types[typeID]
	if !ok {
		return TypeDecl{}, false
	}
	return cloneDecl(decl), true
}

// TypeCount reports how many type identifiers are registered.
func (g *GobTypeRegistryGuard) TypeCount() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.types)
}

// DecodeStream restores every value of a stream or fails the whole stream.
func (g *GobTypeRegistryGuard) DecodeStream(stream WireStream) ([]DecodedValue, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.ensureState()

	values, err := g.decodeStream(stream)
	if err != nil {
		g.stats.RejectedStreams++
		return nil, err
	}
	g.stats.DecodedValues += len(values)
	return values, nil
}

// DecodeNode restores a single value in a fresh stream context.
func (g *GobTypeRegistryGuard) DecodeNode(node WireNode) (DecodedValue, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.ensureState()

	values, err := g.decodeStream(WireStream{Nodes: []WireNode{node}})
	if err != nil {
		g.stats.RejectedStreams++
		return DecodedValue{}, err
	}
	if len(values) == 0 {
		return DecodedValue{}, ErrValueShape
	}
	g.stats.DecodedValues++
	return values[0], nil
}

// Stats reports registry and decode counters.
func (g *GobTypeRegistryGuard) Stats() GuardStats {
	g.mu.Lock()
	defer g.mu.Unlock()

	stats := g.stats
	stats.RegisteredTypes = len(g.types)
	return stats
}

// ResetStats clears decode and rejection counters while keeping the registry.
func (g *GobTypeRegistryGuard) ResetStats() {
	g.mu.Lock()
	defer g.mu.Unlock()

	g.stats.DecodedValues = 0
	g.stats.RejectedStreams = 0
}

// Snapshot exports the registered signatures and counters.
func (g *GobTypeRegistryGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	ids := make([]string, 0, len(g.types))
	for id := range g.types {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	decls := make([]TypeDecl, 0, len(ids))
	for _, id := range ids {
		decls = append(decls, cloneDecl(g.types[id]))
	}
	stats := g.stats
	stats.RegisteredTypes = len(decls)
	doc := snapshotDocument{
		Magic:   snapshotMagic,
		Version: snapshotVersion,
		Types:   decls,
		Stats:   stats,
	}
	data, err := json.Marshal(doc)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the registry state from a snapshot.
func (g *GobTypeRegistryGuard) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	doc, err := decodeSnapshot(data)
	if err != nil {
		return ErrBadSnapshot
	}

	newTypes := make(map[string]TypeDecl, len(doc.Types))
	newNames := make(map[string]string, len(doc.Types))
	for _, decl := range doc.Types {
		if err := validateRegistration(decl); err != nil {
			return ErrBadSnapshot
		}
		if _, ok := newTypes[decl.TypeID]; ok {
			return ErrBadSnapshot
		}
		if owner, ok := newNames[decl.TypeName]; ok && owner != decl.TypeID {
			return ErrBadSnapshot
		}
		newTypes[decl.TypeID] = cloneDecl(decl)
		newNames[decl.TypeName] = decl.TypeID
	}
	if doc.Stats.RegisteredTypes != len(doc.Types) || invalidStats(doc.Stats) {
		return ErrBadSnapshot
	}
	if g.cfg.MaxTypes > 0 && len(newTypes) > g.cfg.MaxTypes {
		return ErrRegistryFull
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.types = newTypes
	g.names = newNames
	g.stats = doc.Stats
	g.stats.RegisteredTypes = len(newTypes)
	return nil
}

const (
	snapshotMagic   = "gsb/gob-type-registry-guard/v1"
	snapshotVersion = 1
)

type snapshotDocument struct {
	Magic   string     `json:"magic"`
	Version int        `json:"version"`
	Types   []TypeDecl `json:"types"`
	Stats   GuardStats `json:"stats"`
}

func decodeSnapshot(data []byte) (snapshotDocument, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()

	var doc snapshotDocument
	if err := dec.Decode(&doc); err != nil {
		return snapshotDocument{}, err
	}
	if doc.Magic != snapshotMagic || doc.Version != snapshotVersion || doc.Types == nil {
		return snapshotDocument{}, ErrBadSnapshot
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return snapshotDocument{}, ErrBadSnapshot
	}
	return doc, nil
}

func invalidStats(stats GuardStats) bool {
	return stats.RegisteredTypes < 0 ||
		stats.DecodedValues < 0 ||
		stats.RejectedStreams < 0 ||
		stats.Declarations < 0
}

func (g *GobTypeRegistryGuard) ensureState() {
	if g.types == nil {
		g.types = make(map[string]TypeDecl)
	}
	if g.names == nil {
		g.names = make(map[string]string)
	}
	for id, decl := range g.types {
		if _, ok := g.names[decl.TypeName]; !ok {
			g.names[decl.TypeName] = id
		}
	}
}

func validateRegistration(decl TypeDecl) error {
	if decl.TypeID == "" || decl.TypeName == "" || len(decl.Fields) == 0 {
		return ErrInvalidDeclaration
	}

	seen := make(map[string]struct{}, len(decl.Fields))
	for _, field := range decl.Fields {
		if field.Name == "" {
			return ErrInvalidDeclaration
		}
		if _, ok := seen[field.Name]; ok {
			return ErrInvalidDeclaration
		}
		seen[field.Name] = struct{}{}

		switch field.Kind {
		case KindInt, KindString, KindBool, KindBytes:
		case KindInterface:
			return ErrInterfaceType
		default:
			return ErrInvalidDeclaration
		}
	}
	return nil
}

func sameSignature(a, b TypeDecl) bool {
	if a.TypeID != b.TypeID || a.TypeName != b.TypeName || len(a.Fields) != len(b.Fields) {
		return false
	}
	for i := range a.Fields {
		if a.Fields[i].Name != b.Fields[i].Name || a.Fields[i].Kind != b.Fields[i].Kind {
			return false
		}
	}
	return true
}

func cloneDecl(decl TypeDecl) TypeDecl {
	cloned := decl
	cloned.Fields = append([]FieldSpec(nil), decl.Fields...)
	return cloned
}

func cloneFieldValues(fields []FieldValue) []FieldValue {
	cloned := make([]FieldValue, len(fields))
	for i := range fields {
		cloned[i] = fields[i]
		if fields[i].Data != nil {
			cloned[i].Data = append([]byte(nil), fields[i].Data...)
		}
	}
	return cloned
}

func (g *GobTypeRegistryGuard) decodeStream(stream WireStream) ([]DecodedValue, error) {
	appeared := make(map[string]struct{}, len(g.types))
	values := make([]DecodedValue, 0, len(stream.Nodes))
	for i := range stream.Nodes {
		decoded, err := g.decodeNode(stream.Nodes[i], 1, appeared)
		if err != nil {
			return nil, err
		}
		values = append(values, decoded...)
	}
	if len(stream.Trailer) != 0 {
		return nil, ErrTrailingBytes
	}
	return values, nil
}

func (g *GobTypeRegistryGuard) decodeNode(node WireNode, depth int, appeared map[string]struct{}) ([]DecodedValue, error) {
	if g.cfg.MaxDepth > 0 && depth > g.cfg.MaxDepth {
		return nil, ErrDepthExceeded
	}

	decl, ok := g.types[node.TypeID]
	if !ok {
		return nil, ErrUnknownType
	}

	if _, seen := appeared[node.TypeID]; seen {
		if node.Decl != nil {
			return nil, ErrDuplicateDefinition
		}
	} else {
		if node.Decl == nil {
			return nil, ErrMissingDefinition
		}
		if !sameSignature(decl, *node.Decl) {
			return nil, ErrSignatureMismatch
		}
		appeared[node.TypeID] = struct{}{}
	}

	if len(node.Fields) != len(decl.Fields) {
		return nil, ErrValueShape
	}
	for i := range decl.Fields {
		if node.Fields[i].Name != decl.Fields[i].Name || node.Fields[i].Kind != decl.Fields[i].Kind {
			return nil, ErrValueShape
		}
	}
	if g.cfg.MaxValueBytes > 0 && valueTooLarge(node.Fields, g.cfg.MaxValueBytes) {
		return nil, ErrValueTooLarge
	}

	value := DecodedValue{
		TypeID:   node.TypeID,
		TypeName: decl.TypeName,
		Fields:   cloneFieldValues(node.Fields),
		Depth:    depth,
	}
	values := []DecodedValue{value}
	if node.Child != nil {
		child, err := g.decodeNode(*node.Child, depth+1, appeared)
		if err != nil {
			return nil, err
		}
		values = append(values, child...)
	}
	return values, nil
}

func valueTooLarge(fields []FieldValue, max int) bool {
	total := 0
	for _, field := range fields {
		if len(field.Text) > max-total {
			return true
		}
		total += len(field.Text)
		if len(field.Data) > max-total {
			return true
		}
		total += len(field.Data)
	}
	return false
}
