package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while decoding one indefinite-length data item.
var (
	ErrInvalidArgument   = errors.New("invalid argument")
	ErrTruncated         = errors.New("truncated input")
	ErrTrailingBytes     = errors.New("trailing bytes after the data item")
	ErrMisplacedBreak    = errors.New("break outside an indefinite container")
	ErrInvalidMapKey     = errors.New("map key is not a definite scalar")
	ErrDuplicateKey      = errors.New("duplicate map key")
	ErrUnknownTag        = errors.New("unregistered type tag")
	ErrDepthLimit        = errors.New("nesting depth limit exceeded")
	ErrChunkBudget       = errors.New("chunk budget exceeded")
	ErrByteBudget        = errors.New("decoded byte budget exceeded")
	ErrUnsupportedSimple = errors.New("unsupported simple value")
	ErrBadSnapshot       = errors.New("malformed indefinite guard snapshot")
)

// CborKind names the decoded item kinds.
type CborKind string

// Decoded item kinds reported by this guard.
const (
	KindUnsigned CborKind = "unsigned"
	KindNegative CborKind = "negative"
	KindBytes    CborKind = "bytes"
	KindText     CborKind = "text"
	KindArray    CborKind = "array"
	KindMap      CborKind = "map"
	KindTagged   CborKind = "tagged"
	KindSimple   CborKind = "simple"
)

// CborGuardConfig carries the bounds on nesting depth, chunk count, decoded
// payload bytes and the registered type tags.
type CborGuardConfig struct {
	MaxDepth        int
	MaxChunks       int
	MaxDecodedBytes int
	AllowedTags     []uint64
}

// CborPair is one key/value pair of a map.
type CborPair struct {
	Key   CborValue
	Value CborValue
}

// CborValue is one decoded data item.
type CborValue struct {
	Kind       CborKind
	Unsigned   uint64
	Negative   int64
	Text       string
	Bytes      []byte
	Items      []CborValue
	Pairs      []CborPair
	Tag        uint64
	Inner      *CborValue
	Simple     uint8
	Indefinite bool
	Depth      int
}

// DecodeReport summarizes one successful validation.
type DecodeReport struct {
	Kind         CborKind
	Depth        int
	Chunks       int
	DecodedBytes int
	Tags         []uint64
}

// CborGuardStats reports decode counters.
type CborGuardStats struct {
	Decodes      int
	Failures     int
	Breaks       int
	TaggedValues int
	Chunks       int
	MaxDepthSeen int
}

// CborIndefiniteGuard validates and decodes one CBOR data item at a time.
type CborIndefiniteGuard struct {
	cfg CborGuardConfig
	mu  sync.Mutex
}

// NewCborIndefiniteGuard builds an empty guard with the given bounds.
func NewCborIndefiniteGuard(cfg CborGuardConfig) *CborIndefiniteGuard {
	return &CborIndefiniteGuard{cfg: cfg}
}

// Config returns the bounds the guard was built with.
func (g *CborIndefiniteGuard) Config() CborGuardConfig {
	return g.cfg
}

// Decode parses exactly one data item and returns its value tree.
func (g *CborIndefiniteGuard) Decode(data []byte) (CborValue, error) {
	return CborValue{}, errNotImplemented
}

// Validate checks one data item without returning its value tree.
func (g *CborIndefiniteGuard) Validate(data []byte) (DecodeReport, error) {
	return DecodeReport{}, errNotImplemented
}

// Chunks counts the indefinite string chunks of one data item.
func (g *CborIndefiniteGuard) Chunks(data []byte) (int, error) {
	return 0, errNotImplemented
}

// TagPath returns the type tags applied to one data item from outermost to
// innermost.
func (g *CborIndefiniteGuard) TagPath(data []byte) ([]uint64, error) {
	return nil, errNotImplemented
}

// IsAllowedTag reports whether tag is in the registered set.
func (g *CborIndefiniteGuard) IsAllowedTag(tag uint64) bool {
	return false
}

// Stats reports decode counters.
func (g *CborIndefiniteGuard) Stats() CborGuardStats {
	return CborGuardStats{}
}

// Reset clears the counters while keeping the registered tag set.
func (g *CborIndefiniteGuard) Reset() {
}

// Snapshot exports counters and the registered tag set.
func (g *CborIndefiniteGuard) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole guard state from a snapshot.
func (g *CborIndefiniteGuard) Restore(data []byte) error {
	return errNotImplemented
}
