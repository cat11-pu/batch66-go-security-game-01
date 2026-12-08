package task

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
	"unicode/utf8"
)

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

const (
	cborBreakByte       byte = 0xff
	cborSnapshotFormat       = "gsb/batch66-go-safety-vuln-03/cbor-indefinite-guard"
	cborSnapshotVersion      = 1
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
	cfg     CborGuardConfig
	allowed map[uint64]struct{}
	stats   CborGuardStats
	mu      sync.Mutex
}

type cborHeader struct {
	major      byte
	additional byte
	value      uint64
	size       int
}

type semanticMapKey struct {
	keyType byte
	number  uint64
	payload string
}

type cborCounters struct {
	breaks            int
	taggedValues      int
	chunks            int
	payloadBytes      int
	maxContainerDepth int
}

type cborParser struct {
	data     []byte
	pos      int
	cfg      CborGuardConfig
	allowed  map[uint64]struct{}
	counters cborCounters
}

type cborSnapshot struct {
	Format  string          `json:"format"`
	Version int             `json:"version"`
	Config  CborGuardConfig `json:"config"`
	Stats   CborGuardStats  `json:"stats"`
}

// NewCborIndefiniteGuard builds an empty guard with the given bounds.
func NewCborIndefiniteGuard(cfg CborGuardConfig) *CborIndefiniteGuard {
	cfg = cloneCborConfig(cfg)
	return &CborIndefiniteGuard{
		cfg:     cfg,
		allowed: cborTagSet(cfg.AllowedTags),
	}
}

// Config returns the bounds the guard was built with.
func (g *CborIndefiniteGuard) Config() CborGuardConfig {
	g.mu.Lock()
	defer g.mu.Unlock()
	return cloneCborConfig(g.cfg)
}

// Decode parses exactly one data item and returns its value tree.
func (g *CborIndefiniteGuard) Decode(data []byte) (CborValue, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	g.stats.Decodes++
	value, _, counters, err := parseCborDocument(data, g.cfg, g.allowed)
	if err != nil {
		g.stats.Failures++
		return CborValue{}, err
	}

	g.stats.Breaks += counters.breaks
	g.stats.TaggedValues += counters.taggedValues
	g.stats.Chunks += counters.chunks
	if counters.maxContainerDepth > g.stats.MaxDepthSeen {
		g.stats.MaxDepthSeen = counters.maxContainerDepth
	}
	return value, nil
}

// Validate checks one data item without returning its value tree.
func (g *CborIndefiniteGuard) Validate(data []byte) (DecodeReport, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	_, report, _, err := parseCborDocument(data, g.cfg, g.allowed)
	return report, err
}

// Chunks counts the indefinite string chunks of one data item.
func (g *CborIndefiniteGuard) Chunks(data []byte) (int, error) {
	report, err := g.Validate(data)
	if err != nil {
		return 0, err
	}
	return report.Chunks, nil
}

// TagPath returns the type tags applied to one data item from outermost to
// innermost.
func (g *CborIndefiniteGuard) TagPath(data []byte) ([]uint64, error) {
	report, err := g.Validate(data)
	if err != nil {
		return nil, err
	}
	return append([]uint64(nil), report.Tags...), nil
}

// IsAllowedTag reports whether tag is in the registered set.
func (g *CborIndefiniteGuard) IsAllowedTag(tag uint64) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	_, ok := g.allowed[tag]
	return ok
}

// Stats reports decode counters.
func (g *CborIndefiniteGuard) Stats() CborGuardStats {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.stats
}

// Reset clears the counters while keeping the registered tag set.
func (g *CborIndefiniteGuard) Reset() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.stats = CborGuardStats{}
}

// Snapshot exports counters and the registered tag set.
func (g *CborIndefiniteGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	snapshot := cborSnapshot{
		Format:  cborSnapshotFormat,
		Version: cborSnapshotVersion,
		Config:  cloneCborConfig(g.cfg),
		Stats:   g.stats,
	}
	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	return data, nil
}

// Restore replaces the whole guard state from a snapshot.
func (g *CborIndefiniteGuard) Restore(data []byte) error {
	snapshot, err := decodeCborSnapshot(data)
	if err != nil {
		return err
	}

	cfg := cloneCborConfig(snapshot.Config)
	allowed := cborTagSet(cfg.AllowedTags)

	g.mu.Lock()
	defer g.mu.Unlock()
	g.cfg = cfg
	g.allowed = allowed
	g.stats = snapshot.Stats
	return nil
}

func cloneCborConfig(cfg CborGuardConfig) CborGuardConfig {
	if cfg.AllowedTags != nil {
		cfg.AllowedTags = append([]uint64(nil), cfg.AllowedTags...)
	}
	return cfg
}

func cborTagSet(tags []uint64) map[uint64]struct{} {
	allowed := make(map[uint64]struct{}, len(tags))
	for _, tag := range tags {
		allowed[tag] = struct{}{}
	}
	return allowed
}

func parseCborDocument(data []byte, cfg CborGuardConfig, allowed map[uint64]struct{}) (CborValue, DecodeReport, cborCounters, error) {
	if len(data) == 0 {
		return CborValue{}, DecodeReport{}, cborCounters{}, ErrInvalidArgument
	}

	parser := &cborParser{
		data:    data,
		cfg:     cfg,
		allowed: allowed,
	}
	root, err := parser.parseItem(1)
	if err != nil {
		return CborValue{}, DecodeReport{}, cborCounters{}, err
	}
	if parser.pos != len(data) {
		return CborValue{}, DecodeReport{}, cborCounters{}, ErrTrailingBytes
	}

	report := DecodeReport{
		Kind:         root.Kind,
		Depth:        parser.counters.maxContainerDepth,
		Chunks:       parser.counters.chunks,
		DecodedBytes: parser.counters.payloadBytes,
		Tags:         cborRootTagPath(root),
	}
	return root, report, parser.counters, nil
}

func cborRootTagPath(value CborValue) []uint64 {
	var tags []uint64
	for value.Kind == KindTagged && value.Inner != nil {
		tags = append(tags, value.Tag)
		value = *value.Inner
	}
	return tags
}

func (p *cborParser) readHeader() (cborHeader, error) {
	if p.pos >= len(p.data) {
		return cborHeader{}, ErrTruncated
	}

	first := p.data[p.pos]
	header := cborHeader{
		major:      first >> 5,
		additional: first & 0x1f,
		size:       1,
	}
	p.pos++

	if header.additional < 24 {
		header.value = uint64(header.additional)
		return header, nil
	}

	switch header.additional {
	case 24:
		if p.pos+1 > len(p.data) {
			return cborHeader{}, ErrTruncated
		}
		header.value = uint64(p.data[p.pos])
		header.size = 2
		p.pos++
	case 25:
		if p.pos+2 > len(p.data) {
			return cborHeader{}, ErrTruncated
		}
		header.value = uint64(binary.BigEndian.Uint16(p.data[p.pos:]))
		header.size = 3
		p.pos += 2
	case 26:
		if p.pos+4 > len(p.data) {
			return cborHeader{}, ErrTruncated
		}
		header.value = uint64(binary.BigEndian.Uint32(p.data[p.pos:]))
		header.size = 5
		p.pos += 4
	case 27:
		if p.pos+8 > len(p.data) {
			return cborHeader{}, ErrTruncated
		}
		header.value = binary.BigEndian.Uint64(p.data[p.pos:])
		header.size = 9
		p.pos += 8
	case 28, 29, 30:
		return cborHeader{}, fmt.Errorf("%w: reserved additional information %d", ErrInvalidArgument, header.additional)
	case 31:
		header.value = 31
	default:
		return cborHeader{}, ErrInvalidArgument
	}
	return header, nil
}

func (p *cborParser) parseItem(level int) (CborValue, error) {
	if p.pos >= len(p.data) {
		return CborValue{}, ErrTruncated
	}
	if p.data[p.pos] == cborBreakByte {
		return CborValue{}, ErrMisplacedBreak
	}

	header, err := p.readHeader()
	if err != nil {
		return CborValue{}, err
	}

	if header.major == 6 {
		var tags []uint64
		for header.major == 6 {
			if header.additional == 31 || header.additional >= 28 {
				return CborValue{}, fmt.Errorf("%w: invalid tag header", ErrInvalidArgument)
			}
			if _, ok := p.allowed[header.value]; !ok {
				return CborValue{}, fmt.Errorf("%w: tag %d is not registered", ErrUnknownTag, header.value)
			}

			p.counters.taggedValues++
			tags = append(tags, header.value)

			header, err = p.readHeader()
			if err != nil {
				return CborValue{}, err
			}
		}

		inner, err := p.parseHeader(header, level)
		if err != nil {
			return CborValue{}, err
		}

		var next *CborValue = &inner
		for index := len(tags) - 1; index >= 0; index-- {
			node := CborValue{
				Kind:  KindTagged,
				Tag:   tags[index],
				Depth: level,
				Inner: next,
			}
			next = &node
		}
		return *next, nil
	}

	return p.parseHeader(header, level)
}

func (p *cborParser) parseHeader(header cborHeader, level int) (CborValue, error) {
	switch header.major {
	case 0:
		return CborValue{Kind: KindUnsigned, Unsigned: header.value, Depth: level}, nil
	case 1:
		return CborValue{Kind: KindNegative, Negative: decodeNegativeInteger(header.value), Depth: level}, nil
	case 2:
		return p.parseString(header, level, KindBytes)
	case 3:
		return p.parseString(header, level, KindText)
	case 4:
		return p.parseArray(header, level)
	case 5:
		return p.parseMap(header, level)
	case 7:
		return p.parseSimple(header, level)
	default:
		return CborValue{}, fmt.Errorf("%w: unsupported major type %d", ErrInvalidArgument, header.major)
	}
}

func decodeNegativeInteger(value uint64) int64 {
	const maxInt64 = uint64(1<<63 - 1)
	if value <= maxInt64 {
		return -1 - int64(value)
	}
	return -1 << 63
}

func (p *cborParser) parseSimple(header cborHeader, level int) (CborValue, error) {
	if header.additional == 31 {
		return CborValue{}, ErrMisplacedBreak
	}
	if header.additional >= 25 {
		return CborValue{}, fmt.Errorf("%w: floating-point or unsupported major-type-7 item", ErrUnsupportedSimple)
	}
	return CborValue{Kind: KindSimple, Simple: uint8(header.value), Depth: level}, nil
}

func (p *cborParser) parseString(header cborHeader, level int, kind CborKind) (CborValue, error) {
	if header.additional == 31 {
		return p.parseIndefiniteString(kind, level)
	}
	if header.additional >= 28 {
		return CborValue{}, fmt.Errorf("%w: reserved string length encoding", ErrInvalidArgument)
	}
	if err := p.chargePayloadBytes(header.value); err != nil {
		return CborValue{}, err
	}

	payload, err := p.takePayload(header.value)
	if err != nil {
		return CborValue{}, err
	}
	if kind == KindText && !utf8.Valid(payload) {
		return CborValue{}, fmt.Errorf("%w: definite text is not valid UTF-8", ErrInvalidArgument)
	}

	value := CborValue{Kind: kind, Depth: level}
	if kind == KindText {
		value.Text = string(payload)
	} else {
		value.Bytes = append([]byte(nil), payload...)
	}
	return value, nil
}

func (p *cborParser) parseIndefiniteString(kind CborKind, level int) (CborValue, error) {
	expectedMajor := byte(2)
	if kind == KindText {
		expectedMajor = 3
	}

	var combined []byte
	for {
		if p.pos >= len(p.data) {
			return CborValue{}, ErrTruncated
		}
		if p.data[p.pos] == cborBreakByte {
			p.pos++
			p.counters.breaks++
			break
		}

		chunkHeader, err := p.readHeader()
		if err != nil {
			return CborValue{}, err
		}
		if chunkHeader.major != expectedMajor || chunkHeader.additional == 31 || chunkHeader.additional >= 28 {
			return CborValue{}, fmt.Errorf("%w: string chunk major type does not match container", ErrMisplacedBreak)
		}

		p.counters.chunks++
		maxChunks := p.cfg.MaxChunks
		if maxChunks < 0 {
			maxChunks = 0
		}
		if p.counters.chunks > maxChunks {
			return CborValue{}, ErrChunkBudget
		}
		if err := p.chargePayloadBytes(chunkHeader.value); err != nil {
			return CborValue{}, err
		}

		chunk, err := p.takePayload(chunkHeader.value)
		if err != nil {
			return CborValue{}, err
		}
		if kind == KindText && !utf8.Valid(chunk) {
			return CborValue{}, fmt.Errorf("%w: text chunk is not valid UTF-8", ErrInvalidArgument)
		}
		combined = append(combined, chunk...)
	}

	if kind == KindText && !utf8.Valid(combined) {
		return CborValue{}, fmt.Errorf("%w: concatenated text is not valid UTF-8", ErrInvalidArgument)
	}

	value := CborValue{Kind: kind, Indefinite: true, Depth: level}
	if kind == KindText {
		value.Text = string(combined)
	} else {
		value.Bytes = combined
	}
	return value, nil
}

func (p *cborParser) chargePayloadBytes(length uint64) error {
	limit := p.cfg.MaxDecodedBytes
	if limit < 0 {
		limit = 0
	}
	used := uint64(p.counters.payloadBytes)
	if length > uint64(limit)-used {
		return ErrByteBudget
	}
	p.counters.payloadBytes += int(length)
	return nil
}

func (p *cborParser) takePayload(length uint64) ([]byte, error) {
	end := uint64(p.pos) + length
	if end > uint64(len(p.data)) {
		return nil, ErrTruncated
	}
	payload := p.data[p.pos:end]
	p.pos = int(end)
	return payload, nil
}

func (p *cborParser) enterContainer(level int) error {
	maxDepth := p.cfg.MaxDepth
	if maxDepth < 0 {
		maxDepth = 0
	}
	if level > maxDepth {
		return fmt.Errorf("%w: container depth %d exceeds limit %d", ErrDepthLimit, level, maxDepth)
	}
	if level > p.counters.maxContainerDepth {
		p.counters.maxContainerDepth = level
	}
	return nil
}

func (p *cborParser) parseArray(header cborHeader, level int) (CborValue, error) {
	if header.additional == 31 {
		return p.parseIndefiniteArray(level)
	}
	if header.additional >= 28 {
		return CborValue{}, fmt.Errorf("%w: reserved array length encoding", ErrInvalidArgument)
	}
	if err := p.enterContainer(level); err != nil {
		return CborValue{}, err
	}

	value := CborValue{Kind: KindArray, Depth: level}
	items := make([]CborValue, 0)
	for index := uint64(0); index < header.value; index++ {
		item, err := p.parseItem(level + 1)
		if err != nil {
			return CborValue{}, err
		}
		items = append(items, item)
	}
	value.Items = items
	return value, nil
}

func (p *cborParser) parseIndefiniteArray(level int) (CborValue, error) {
	if err := p.enterContainer(level); err != nil {
		return CborValue{}, err
	}

	value := CborValue{Kind: KindArray, Indefinite: true, Depth: level}
	items := make([]CborValue, 0)
	for {
		if p.pos >= len(p.data) {
			return CborValue{}, ErrTruncated
		}
		if p.data[p.pos] == cborBreakByte {
			p.pos++
			p.counters.breaks++
			break
		}

		item, err := p.parseItem(level + 1)
		if err != nil {
			return CborValue{}, err
		}
		items = append(items, item)
	}
	value.Items = items
	return value, nil
}

func (p *cborParser) parseMap(header cborHeader, level int) (CborValue, error) {
	if header.additional == 31 {
		return p.parseIndefiniteMap(level)
	}
	if header.additional >= 28 {
		return CborValue{}, fmt.Errorf("%w: reserved map length encoding", ErrInvalidArgument)
	}
	if err := p.enterContainer(level); err != nil {
		return CborValue{}, err
	}

	value := CborValue{Kind: KindMap, Depth: level}
	pairs := make([]CborPair, 0)
	keys := make(map[semanticMapKey]struct{})
	for index := uint64(0); index < header.value; index++ {
		key, keyID, err := p.parseMapKey(level + 1)
		if err != nil {
			return CborValue{}, err
		}
		if _, exists := keys[keyID]; exists {
			return CborValue{}, ErrDuplicateKey
		}
		keys[keyID] = struct{}{}

		mapValue, err := p.parseItem(level + 1)
		if err != nil {
			return CborValue{}, err
		}
		pairs = append(pairs, CborPair{Key: key, Value: mapValue})
	}
	value.Pairs = pairs
	return value, nil
}

func (p *cborParser) parseIndefiniteMap(level int) (CborValue, error) {
	if err := p.enterContainer(level); err != nil {
		return CborValue{}, err
	}

	value := CborValue{Kind: KindMap, Indefinite: true, Depth: level}
	pairs := make([]CborPair, 0)
	keys := make(map[semanticMapKey]struct{})

	for {
		if p.pos >= len(p.data) {
			return CborValue{}, ErrTruncated
		}
		if p.data[p.pos] == cborBreakByte {
			p.pos++
			p.counters.breaks++
			break
		}

		key, keyID, err := p.parseMapKey(level + 1)
		if err != nil {
			return CborValue{}, err
		}
		if _, exists := keys[keyID]; exists {
			return CborValue{}, ErrDuplicateKey
		}
		keys[keyID] = struct{}{}

		mapValue, err := p.parseItem(level + 1)
		if err != nil {
			return CborValue{}, err
		}
		pairs = append(pairs, CborPair{Key: key, Value: mapValue})
	}
	value.Pairs = pairs
	return value, nil
}

func (p *cborParser) parseMapKey(level int) (CborValue, semanticMapKey, error) {
	if p.pos >= len(p.data) {
		return CborValue{}, semanticMapKey{}, ErrTruncated
	}
	if p.data[p.pos] == cborBreakByte {
		return CborValue{}, semanticMapKey{}, ErrMisplacedBreak
	}

	header, err := p.readHeader()
	if err != nil {
		return CborValue{}, semanticMapKey{}, err
	}

	switch header.major {
	case 0:
		return CborValue{Kind: KindUnsigned, Unsigned: header.value, Depth: level},
			semanticMapKey{keyType: 0, number: header.value}, nil
	case 1:
		return CborValue{Kind: KindNegative, Negative: decodeNegativeInteger(header.value), Depth: level},
			semanticMapKey{keyType: 1, number: header.value}, nil
	case 2, 3:
		if header.additional == 31 || header.additional >= 28 {
			return CborValue{}, semanticMapKey{}, ErrInvalidMapKey
		}
		if err := p.chargePayloadBytes(header.value); err != nil {
			return CborValue{}, semanticMapKey{}, err
		}
		payload, err := p.takePayload(header.value)
		if err != nil {
			return CborValue{}, semanticMapKey{}, err
		}

		keyID := semanticMapKey{keyType: header.major, payload: string(payload)}
		key := CborValue{Depth: level}
		if header.major == 3 {
			if !utf8.Valid(payload) {
				return CborValue{}, semanticMapKey{}, fmt.Errorf("%w: map text key is not valid UTF-8", ErrInvalidArgument)
			}
			key.Kind = KindText
			key.Text = string(payload)
		} else {
			key.Kind = KindBytes
			key.Bytes = append([]byte(nil), payload...)
		}
		return key, keyID, nil
	default:
		return CborValue{}, semanticMapKey{}, ErrInvalidMapKey
	}
}

func decodeCborSnapshot(data []byte) (cborSnapshot, error) {
	if len(data) == 0 {
		return cborSnapshot{}, ErrBadSnapshot
	}

	var snapshot cborSnapshot
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&snapshot); err != nil {
		return cborSnapshot{}, ErrBadSnapshot
	}

	var trailing json.RawMessage
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return cborSnapshot{}, ErrBadSnapshot
	}

	if snapshot.Format != cborSnapshotFormat || snapshot.Version != cborSnapshotVersion {
		return cborSnapshot{}, ErrBadSnapshot
	}
	if snapshot.Config.MaxDepth < 0 || snapshot.Config.MaxChunks < 0 || snapshot.Config.MaxDecodedBytes < 0 {
		return cborSnapshot{}, ErrBadSnapshot
	}

	stats := snapshot.Stats
	if stats.Decodes < 0 || stats.Failures < 0 || stats.Breaks < 0 ||
		stats.TaggedValues < 0 || stats.Chunks < 0 || stats.MaxDepthSeen < 0 ||
		stats.Failures > stats.Decodes {
		return cborSnapshot{}, ErrBadSnapshot
	}

	return snapshot, nil
}
