package task

import "errors"

var errNotImplemented = errors.New("not implemented")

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
	cfg GuardConfig
}

// NewGobTypeRegistryGuard builds an empty registry with the given budgets.
func NewGobTypeRegistryGuard(cfg GuardConfig) *GobTypeRegistryGuard {
	return &GobTypeRegistryGuard{cfg: cfg}
}

// Config returns the budgets the guard was built with.
func (g *GobTypeRegistryGuard) Config() GuardConfig {
	return g.cfg
}

// RegisterType adds one concrete type signature to the registry.
func (g *GobTypeRegistryGuard) RegisterType(decl TypeDecl) error {
	return errNotImplemented
}

// LookupType returns the registered signature of one type identifier.
func (g *GobTypeRegistryGuard) LookupType(typeID string) (TypeDecl, bool) {
	return TypeDecl{}, false
}

// TypeCount reports how many type identifiers are registered.
func (g *GobTypeRegistryGuard) TypeCount() int {
	return 0
}

// DecodeStream restores every value of a stream or fails the whole stream.
func (g *GobTypeRegistryGuard) DecodeStream(stream WireStream) ([]DecodedValue, error) {
	return nil, errNotImplemented
}

// DecodeNode restores a single value in a fresh stream context.
func (g *GobTypeRegistryGuard) DecodeNode(node WireNode) (DecodedValue, error) {
	return DecodedValue{}, errNotImplemented
}

// Stats reports registry and decode counters.
func (g *GobTypeRegistryGuard) Stats() GuardStats {
	return GuardStats{}
}

// ResetStats clears decode and rejection counters while keeping the registry.
func (g *GobTypeRegistryGuard) ResetStats() {}

// Snapshot exports the registered signatures and counters.
func (g *GobTypeRegistryGuard) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the registry state from a snapshot.
func (g *GobTypeRegistryGuard) Restore(data []byte) error {
	return errNotImplemented
}
