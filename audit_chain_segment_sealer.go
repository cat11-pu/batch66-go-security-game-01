package task

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
)

// zeroHash is the sixty-four lowercase hexadecimal zero characters that seed
// the predecessor of both the first event and the first segment.
const zeroHash = "0000000000000000000000000000000000000000000000000000000000000000"

// snapshotVersion is the deterministic snapshot envelope format version.
const snapshotVersion = 1

// Errors reported while appending audit events, sealing segments, truncating
// the chain and restoring a snapshot.
var (
	ErrInvalidSeq        = errors.New("invalid sequence")
	ErrSeqGap            = errors.New("sequence gap")
	ErrDuplicateSeq      = errors.New("duplicate sequence")
	ErrDuplicateEvent    = errors.New("duplicate event payload")
	ErrEmptyPayload      = errors.New("empty payload")
	ErrEventTooLarge     = errors.New("event exceeds segment byte budget")
	ErrLimitExceeded     = errors.New("chain limit exceeded")
	ErrEmptySegment      = errors.New("empty segment")
	ErrNoSealedSegment   = errors.New("no sealed segment")
	ErrNotSealedBoundary = errors.New("not a sealed segment boundary")
	ErrOpenSegment       = errors.New("open segment boundary")
	ErrSeqNotFound       = errors.New("sequence not found")
	ErrBadSnapshot       = errors.New("malformed chain snapshot")
	ErrTampered          = errors.New("chain content tampered")
)

// TamperError identifies the first event that no longer matches the recorded
// hash chain or segment root.
type TamperError struct {
	Seq     int64
	Segment int
	Reason  string
}

func (e *TamperError) Error() string {
	return fmt.Sprintf("tampered event seq %d in segment %d: %s", e.Seq, e.Segment, e.Reason)
}

// Unwrap reports the sentinel that classifies every tamper finding.
func (e *TamperError) Unwrap() error { return ErrTampered }

// ChainConfig carries the hard bounds. A non-positive value means the bound is
// not enforced.
type ChainConfig struct {
	MaxEvents        int `json:"max_events"`
	MaxSegmentEvents int `json:"max_segment_events"`
	MaxSegmentBytes  int `json:"max_segment_bytes"`
	MaxSegments      int `json:"max_segments"`
}

// Event is one registered audit record. Hash binds the sequence number, the
// previous event hash and the payload.
type Event struct {
	Seq      int64  `json:"seq"`
	Segment  int    `json:"segment"`
	Payload  string `json:"payload"`
	PrevHash string `json:"prev_hash"`
	Hash     string `json:"hash"`
}

// AppendResult reports where an appended event landed and whether the append
// closed its segment.
type AppendResult struct {
	Seq         int64
	Segment     int
	EventHash   string
	SegmentRoot string
	ChainHead   string
	Sealed      bool
}

// SealResult reports the segment that an explicit seal closed.
type SealResult struct {
	Segment     int
	FirstSeq    int64
	LastSeq     int64
	EventCount  int
	ByteSize    int
	SegmentRoot string
	ChainHead   string
}

// SegmentInfo is the description of one sealed or open segment.
type SegmentInfo struct {
	Index        int    `json:"index"`
	FirstSeq     int64  `json:"first_seq"`
	LastSeq      int64  `json:"last_seq"`
	EventCount   int    `json:"event_count"`
	ByteSize     int    `json:"byte_size"`
	PreviousRoot string `json:"previous_root"`
	Root         string `json:"root"`
	Sealed       bool   `json:"sealed"`
}

// TruncateResult reports the chain that remains after a truncation.
type TruncateResult struct {
	Segments      int
	Events        int
	LastSeq       int64
	ChainHead     string
	DroppedEvents int
}

// EventProof locates one event inside the chain and names its segment root.
type EventProof struct {
	Seq          int64
	Segment      int
	EventHash    string
	SegmentRoot  string
	Sealed       bool
	SegmentFirst int64
	SegmentLast  int64
}

// VerifyIssue is the first inconsistency found while replaying the chain.
type VerifyIssue struct {
	Seq     int64
	Segment int
	Reason  string
}

// ChainStats reports the event, segment, append, seal, reject and truncate
// counters. Events and Segments are current gauges; Appended, Sealed,
// Rejected and Truncated are cumulative operation counters.
type ChainStats struct {
	Events    int `json:"events"`
	Segments  int `json:"segments"`
	Appended  int `json:"appended"`
	Sealed    int `json:"sealed"`
	Rejected  int `json:"rejected"`
	Truncated int `json:"truncated"`
}

// snapshotEnvelope is the deterministic JSON representation of the whole
// sealer state. Every field is a value or an ordered slice so that two
// snapshots of the same state encode byte-for-byte identically.
type snapshotEnvelope struct {
	Version     int           `json:"version"`
	Config      ChainConfig   `json:"config"`
	Events      []Event       `json:"events"`
	Segments    []SegmentInfo `json:"segments"`
	Head        string        `json:"head"`
	OpenSegment *SegmentInfo  `json:"open_segment,omitempty"`
	Stats       ChainStats    `json:"stats"`
}

// AuditChainSegmentSealer owns the audit events, their segment roots and the
// chain head. Segment zero is the oldest segment. All state transitions run
// under mu so sequence allocation, duplicate detection, segment placement and
// root commitment are one atomic step.
type AuditChainSegmentSealer struct {
	cfg      ChainConfig
	mu       sync.Mutex
	events   []Event
	segments []SegmentInfo
	head     string
	digests  map[string]int64
	stats    ChainStats
}

// NewAuditChainSegmentSealer builds an empty chain with the given bounds.
func NewAuditChainSegmentSealer(cfg ChainConfig) *AuditChainSegmentSealer {
	return &AuditChainSegmentSealer{
		cfg:     cfg,
		head:    zeroHash,
		digests: make(map[string]int64),
	}
}

// Config returns the bounds the sealer was built with.
func (s *AuditChainSegmentSealer) Config() ChainConfig {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg
}

// bigEndianSeq encodes a sequence number as eight big-endian bytes.
func bigEndianSeq(seq int64) []byte {
	buf := make([]byte, 8)
	binary.BigEndian.PutUint64(buf, uint64(seq))
	return buf
}

// sha256Hex concatenates the parts and returns the SHA-256 digest as lowercase
// hexadecimal text.
func sha256Hex(parts ...[]byte) string {
	h := sha256.New()
	for _, part := range parts {
		_, _ = h.Write(part)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// computeEventHash implements rule ③: SHA-256 over the sequence encoded as
// eight big-endian bytes, the previous event hash as its sixty-four byte ASCII
// text and the raw payload bytes. The first event uses the zero hash.
func computeEventHash(seq int64, prevHash, payload string) string {
	return sha256Hex(bigEndianSeq(seq), []byte(prevHash), []byte(payload))
}

// computeSegmentRoot implements rule ⑥: SHA-256 over the segment index encoded
// as eight big-endian bytes, the previous segment root as its sixty-four byte
// ASCII text and the ordered event hash texts of the segment. The first
// segment uses the zero root.
func computeSegmentRoot(segmentIndex int, previousRoot string, eventHashes []string) string {
	parts := make([][]byte, 0, len(eventHashes)+2)
	parts = append(parts, bigEndianSeq(int64(segmentIndex)), []byte(previousRoot))
	for _, eventHash := range eventHashes {
		parts = append(parts, []byte(eventHash))
	}
	return sha256Hex(parts...)
}

// payloadDigest returns the stable digest used for duplicate payload
// registration (rule ②).
func payloadDigest(payload string) string {
	sum := sha256.Sum256([]byte(payload))
	return hex.EncodeToString(sum[:])
}

// rejectAppend records a rejected append attempt and returns the sentinel
// error. The chain state is left untouched by every validation path.
func (s *AuditChainSegmentSealer) rejectAppend(err error) (AppendResult, error) {
	s.stats.Rejected++
	return AppendResult{}, err
}

// sealOpenSegmentLocked computes the root of the trailing open segment, marks
// it sealed and advances the chain head. The caller must hold s.mu.
func (s *AuditChainSegmentSealer) sealOpenSegmentLocked(index int) {
	segment := &s.segments[index]
	eventHashes := make([]string, 0, segment.EventCount)
	for i := range s.events {
		if s.events[i].Segment == index {
			eventHashes = append(eventHashes, s.events[i].Hash)
		}
	}
	segment.Root = computeSegmentRoot(segment.Index, segment.PreviousRoot, eventHashes)
	segment.Sealed = true
	s.head = segment.Root
	s.stats.Sealed++
}

// Append registers the next audit event and auto-seals the open segment when
// the event-count or byte-count bound is reached. Every rejection happens
// before any chain mutation so a failed append leaves no partial event.
func (s *AuditChainSegmentSealer) Append(seq int64, payload string) (AppendResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	lastSeq := int64(0)
	if n := len(s.events); n > 0 {
		lastSeq = s.events[n-1].Seq
	}
	switch {
	case seq <= 0:
		return s.rejectAppend(ErrInvalidSeq)
	case seq > lastSeq+1:
		return s.rejectAppend(ErrSeqGap)
	case seq <= lastSeq:
		return s.rejectAppend(ErrDuplicateSeq)
	}

	if payload == "" {
		return s.rejectAppend(ErrEmptyPayload)
	}
	digest := payloadDigest(payload)
	if _, exists := s.digests[digest]; exists {
		return s.rejectAppend(ErrDuplicateEvent)
	}

	if s.cfg.MaxEvents > 0 && len(s.events) >= s.cfg.MaxEvents {
		return s.rejectAppend(ErrLimitExceeded)
	}
	payloadBytes := len(payload)
	if s.cfg.MaxSegmentBytes > 0 && payloadBytes > s.cfg.MaxSegmentBytes {
		return s.rejectAppend(ErrEventTooLarge)
	}

	openIndex := -1
	if n := len(s.segments); n > 0 && !s.segments[n-1].Sealed {
		openIndex = n - 1
	}

	// Decide the target segment and verify every segment-cap budget before
	// the first mutation.
	targetIndex := len(s.segments)
	sealOpenBeforeWrite := false
	if openIndex >= 0 {
		openSegment := &s.segments[openIndex]
		countFull := s.cfg.MaxSegmentEvents > 0 && openSegment.EventCount >= s.cfg.MaxSegmentEvents
		byteWouldOverflow := s.cfg.MaxSegmentBytes > 0 &&
			openSegment.ByteSize+payloadBytes > s.cfg.MaxSegmentBytes
		if countFull || byteWouldOverflow {
			// The current open segment reaches a budget while this event is
			// added: seal it and place the event in a fresh segment.
			if s.cfg.MaxSegments > 0 && len(s.segments) >= s.cfg.MaxSegments {
				return s.rejectAppend(ErrLimitExceeded)
			}
			targetIndex = len(s.segments)
			sealOpenBeforeWrite = true
		} else {
			targetIndex = openIndex
		}
	} else if s.cfg.MaxSegments > 0 && len(s.segments) >= s.cfg.MaxSegments {
		return s.rejectAppend(ErrLimitExceeded)
	}

	previousEventHash := zeroHash
	if n := len(s.events); n > 0 {
		previousEventHash = s.events[n-1].Hash
	}
	eventHashValue := computeEventHash(seq, previousEventHash, payload)
	event := Event{
		Seq:      seq,
		Segment:  targetIndex,
		Payload:  payload,
		PrevHash: previousEventHash,
		Hash:     eventHashValue,
	}

	if sealOpenBeforeWrite {
		s.sealOpenSegmentLocked(openIndex)
	}

	if targetIndex == len(s.segments) {
		s.segments = append(s.segments, SegmentInfo{
			Index:        targetIndex,
			FirstSeq:     seq,
			LastSeq:      seq,
			PreviousRoot: s.head,
			Root:         "",
			Sealed:       false,
		})
	}

	segment := &s.segments[targetIndex]
	s.events = append(s.events, event)
	s.digests[digest] = seq
	segment.EventCount++
	segment.ByteSize += payloadBytes
	segment.LastSeq = seq
	s.stats.Appended++
	s.stats.Events = len(s.events)
	s.stats.Segments = len(s.segments)

	result := AppendResult{
		Seq:       seq,
		Segment:   targetIndex,
		EventHash: eventHashValue,
		ChainHead: s.head,
	}

	if s.cfg.MaxSegmentEvents > 0 && segment.EventCount >= s.cfg.MaxSegmentEvents {
		s.sealOpenSegmentLocked(targetIndex)
		result.Sealed = true
		result.SegmentRoot = s.segments[targetIndex].Root
		result.ChainHead = s.head
		s.stats.Segments = len(s.segments)
	}

	return result, nil
}

// Seal closes the open segment, computes its root and links it to the previous
// segment root. An empty or already-closed chain returns ErrEmptySegment
// without creating a segment or moving the head.
func (s *AuditChainSegmentSealer) Seal() (SealResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if len(s.segments) == 0 ||
		s.segments[len(s.segments)-1].Sealed ||
		s.segments[len(s.segments)-1].EventCount == 0 {
		return SealResult{}, ErrEmptySegment
	}

	index := len(s.segments) - 1
	s.sealOpenSegmentLocked(index)
	segment := s.segments[index]
	return SealResult{
		Segment:     segment.Index,
		FirstSeq:    segment.FirstSeq,
		LastSeq:     segment.LastSeq,
		EventCount:  segment.EventCount,
		ByteSize:    segment.ByteSize,
		SegmentRoot: segment.Root,
		ChainHead:   s.head,
	}, nil
}

// TruncateTo drops every event and segment after the sealed segment whose last
// sequence is afterSeq and rolls the chain head back to that segment root.
func (s *AuditChainSegmentSealer) TruncateTo(afterSeq int64) (TruncateResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	targetIndex := -1
	for i := range s.segments {
		if s.segments[i].LastSeq == afterSeq {
			if !s.segments[i].Sealed {
				return TruncateResult{}, ErrOpenSegment
			}
			targetIndex = i
			break
		}
	}
	if targetIndex < 0 {
		return TruncateResult{}, ErrNotSealedBoundary
	}

	keptEvents := 0
	for keptEvents < len(s.events) && s.events[keptEvents].Seq <= afterSeq {
		keptEvents++
	}
	droppedEvents := len(s.events) - keptEvents

	s.events = s.events[:keptEvents]
	s.segments = s.segments[:targetIndex+1]
	s.head = s.segments[targetIndex].Root

	digests := make(map[string]int64, keptEvents)
	for _, event := range s.events {
		digests[payloadDigest(event.Payload)] = event.Seq
	}
	s.digests = digests

	s.stats.Truncated++
	s.stats.Events = len(s.events)
	s.stats.Segments = len(s.segments)

	return TruncateResult{
		Segments:      len(s.segments),
		Events:        len(s.events),
		LastSeq:       afterSeq,
		ChainHead:     s.head,
		DroppedEvents: droppedEvents,
	}, nil
}

// Prove returns the segment and segment root that hold the event with seq.
// An open segment reports an empty root; an unknown sequence returns
// ErrSeqNotFound.
func (s *AuditChainSegmentSealer) Prove(seq int64) (EventProof, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	for i := range s.events {
		event := s.events[i]
		if event.Seq != seq {
			continue
		}
		segment := s.segments[event.Segment]
		proof := EventProof{
			Seq:          event.Seq,
			Segment:      event.Segment,
			EventHash:    event.Hash,
			Sealed:       segment.Sealed,
			SegmentFirst: segment.FirstSeq,
			SegmentLast:  segment.LastSeq,
		}
		if segment.Sealed {
			proof.SegmentRoot = segment.Root
		}
		return proof, nil
	}
	return EventProof{}, ErrSeqNotFound
}

// replayEventChain checks sequence continuity, previous-hash linkage and
// every event hash in order. It returns the first mismatch only.
func replayEventChain(log []Event) *VerifyIssue {
	previousHash := zeroHash
	for i := range log {
		event := log[i]
		expectedSeq := int64(i + 1)
		if event.Seq != expectedSeq {
			return &VerifyIssue{
				Seq:     event.Seq,
				Segment: event.Segment,
				Reason:  fmt.Sprintf("sequence mismatch at position %d: expected seq %d", i, expectedSeq),
			}
		}
		if event.PrevHash != previousHash {
			return &VerifyIssue{
				Seq:     event.Seq,
				Segment: event.Segment,
				Reason:  "previous event hash does not link to the preceding event hash",
			}
		}
		if expected := computeEventHash(event.Seq, event.PrevHash, event.Payload); expected != event.Hash {
			return &VerifyIssue{
				Seq:     event.Seq,
				Segment: event.Segment,
				Reason:  "event hash does not match the recomputed hash",
			}
		}
		previousHash = event.Hash
	}
	return nil
}

// replaySegmentsLocked validates segment roots and the chain head against the
// recorded segment commitments, grouping the supplied log by its Segment
// labels. Open segments do not participate in root or head verification.
// The caller must hold s.mu.
func (s *AuditChainSegmentSealer) replaySegmentsLocked(log []Event) *VerifyIssue {
	if len(s.segments) == 0 {
		if len(log) != 0 {
			return &VerifyIssue{
				Seq:     log[0].Seq,
				Segment: log[0].Segment,
				Reason:  "event log contains events but the chain has no segments",
			}
		}
		if s.head != zeroHash {
			return &VerifyIssue{Seq: 0, Segment: 0, Reason: "chain head is not the zero hash"}
		}
		return nil
	}

	groups := make(map[int][]Event)
	for _, event := range log {
		groups[event.Segment] = append(groups[event.Segment], event)
	}

	previousRoot := zeroHash
	lastSealedRoot := zeroHash
	lastSealedIndex := -1
	lastSealedSeq := int64(0)

	for i := range s.segments {
		segment := s.segments[i]
		if segment.Index != i {
			return &VerifyIssue{Seq: segment.LastSeq, Segment: segment.Index, Reason: "segment index is not contiguous"}
		}
		group := groups[segment.Index]
		if len(group) != segment.EventCount {
			return &VerifyIssue{
				Seq:     segment.LastSeq,
				Segment: segment.Index,
				Reason:  fmt.Sprintf("segment %d event count mismatch: log has %d, segment records %d", segment.Index, len(group), segment.EventCount),
			}
		}
		if len(group) > 0 && (group[0].Seq != segment.FirstSeq || group[len(group)-1].Seq != segment.LastSeq) {
			return &VerifyIssue{Seq: segment.LastSeq, Segment: segment.Index, Reason: fmt.Sprintf("segment %d sequence range mismatch", segment.Index)}
		}

		if !segment.Sealed {
			if segment.Root != "" {
				return &VerifyIssue{Seq: segment.LastSeq, Segment: segment.Index, Reason: fmt.Sprintf("open segment %d must not define a root", segment.Index)}
			}
			if segment.PreviousRoot != previousRoot {
				return &VerifyIssue{Seq: segment.FirstSeq, Segment: segment.Index, Reason: fmt.Sprintf("open segment %d previous root link mismatch", segment.Index)}
			}
			continue
		}

		if segment.Root == "" || len(segment.Root) != hex.EncodedLen(sha256.Size) {
			return &VerifyIssue{Seq: segment.LastSeq, Segment: segment.Index, Reason: fmt.Sprintf("sealed segment %d has an invalid root", segment.Index)}
		}
		if segment.PreviousRoot != previousRoot {
			return &VerifyIssue{Seq: segment.FirstSeq, Segment: segment.Index, Reason: fmt.Sprintf("segment %d previous root does not link to the prior segment root", segment.Index)}
		}

		eventHashes := make([]string, len(group))
		for j, event := range group {
			eventHashes[j] = event.Hash
		}
		if expected := computeSegmentRoot(segment.Index, previousRoot, eventHashes); expected != segment.Root {
			return &VerifyIssue{Seq: segment.LastSeq, Segment: segment.Index, Reason: fmt.Sprintf("segment %d root mismatch", segment.Index)}
		}

		previousRoot = segment.Root
		lastSealedRoot = segment.Root
		lastSealedIndex = i
		lastSealedSeq = segment.LastSeq
	}

	for label, group := range groups {
		if label < 0 || label >= len(s.segments) {
			return &VerifyIssue{Seq: group[0].Seq, Segment: label, Reason: "event references an unknown segment index"}
		}
	}

	if s.head != lastSealedRoot {
		segmentIndex := 0
		seq := int64(0)
		if lastSealedIndex >= 0 {
			segmentIndex = lastSealedIndex
			seq = lastSealedSeq
		}
		return &VerifyIssue{Seq: seq, Segment: segmentIndex, Reason: "chain head does not match the root of the last sealed segment"}
	}
	return nil
}

// replayLogLocked returns the first inconsistency in the supplied ordered log,
// event chain first and segment commitments second. The caller must hold s.mu.
func (s *AuditChainSegmentSealer) replayLogLocked(log []Event) []VerifyIssue {
	if issue := replayEventChain(log); issue != nil {
		return []VerifyIssue{*issue}
	}
	if issue := s.replaySegmentsLocked(log); issue != nil {
		return []VerifyIssue{*issue}
	}
	return nil
}

// Verify replays the internal chain and returns its first inconsistency.
func (s *AuditChainSegmentSealer) Verify() []VerifyIssue {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.replayLogLocked(s.events)
}

// VerifyLog replays an ordered event log and returns its first inconsistency.
func (s *AuditChainSegmentSealer) VerifyLog(events []Event) []VerifyIssue {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.replayLogLocked(events)
}

// Segments returns every segment in index order, including the open trailing
// segment with an empty root.
func (s *AuditChainSegmentSealer) Segments() []SegmentInfo {
	s.mu.Lock()
	defer s.mu.Unlock()
	result := make([]SegmentInfo, len(s.segments))
	copy(result, s.segments)
	return result
}

// Events returns every registered event in sequence order.
func (s *AuditChainSegmentSealer) Events() []Event {
	s.mu.Lock()
	defer s.mu.Unlock()
	result := make([]Event, len(s.events))
	copy(result, s.events)
	return result
}

// Head returns the root of the last sealed segment, or sixty-four zero
// hexadecimal characters when no segment is sealed.
func (s *AuditChainSegmentSealer) Head() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.head
}

// Stats reports the event, segment, append, seal, reject and truncate counters.
func (s *AuditChainSegmentSealer) Stats() ChainStats {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stats
}

// Snapshot exports the configuration, events, segments, chain head, open
// segment and counters as deterministic JSON.
func (s *AuditChainSegmentSealer) Snapshot() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	doc := snapshotEnvelope{
		Version:  snapshotVersion,
		Config:   s.cfg,
		Events:   make([]Event, len(s.events)),
		Segments: make([]SegmentInfo, len(s.segments)),
		Head:     s.head,
		Stats:    s.stats,
	}
	copy(doc.Events, s.events)
	copy(doc.Segments, s.segments)
	if n := len(s.segments); n > 0 && !s.segments[n-1].Sealed {
		openSegment := s.segments[n-1]
		doc.OpenSegment = &openSegment
	}
	return json.Marshal(doc)
}

// decodeSnapshot parses the envelope and normalizes absent arrays. Malformed
// JSON or an unsupported format returns ErrBadSnapshot.
func decodeSnapshot(data []byte) (*snapshotEnvelope, error) {
	if len(data) == 0 {
		return nil, ErrBadSnapshot
	}
	var doc snapshotEnvelope
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, ErrBadSnapshot
	}
	if doc.Version != snapshotVersion {
		return nil, ErrBadSnapshot
	}
	if doc.Events == nil {
		doc.Events = []Event{}
	}
	if doc.Segments == nil {
		doc.Segments = []SegmentInfo{}
	}
	return &doc, nil
}

// validateSnapshotSegments checks the segment topology, aggregates, roots and
// chain head carried by a snapshot. It returns the rebuilt segment list and
// digest index. Structural problems are ErrBadSnapshot; hash or root
// disagreements are *TamperError naming the first bad sequence and segment.
func validateSnapshotSegments(doc *snapshotEnvelope) ([]SegmentInfo, map[string]int64, string, error) {
	segments := make([]SegmentInfo, len(doc.Segments))
	copy(segments, doc.Segments)

	if len(segments) == 0 {
		if len(doc.Events) != 0 || doc.Head != zeroHash {
			return nil, nil, "", ErrBadSnapshot
		}
		return segments, make(map[string]int64), zeroHash, nil
	}

	cursor := 0
	previousRoot := zeroHash
	expectedHead := zeroHash

	for i := range segments {
		segment := &segments[i]
		if segment.Index != i || segment.EventCount <= 0 {
			return nil, nil, "", ErrBadSnapshot
		}
		if cursor+segment.EventCount > len(doc.Events) {
			return nil, nil, "", ErrBadSnapshot
		}

		group := doc.Events[cursor : cursor+segment.EventCount]
		byteSize := 0
		for j, event := range group {
			if event.Segment != i {
				return nil, nil, "", ErrBadSnapshot
			}
			if event.Seq != segment.FirstSeq+int64(j) {
				return nil, nil, "", &TamperError{Seq: event.Seq, Segment: i, Reason: "event sequence does not match the segment range"}
			}
			byteSize += len(event.Payload)
		}
		if group[0].Seq != segment.FirstSeq || group[len(group)-1].Seq != segment.LastSeq {
			return nil, nil, "", ErrBadSnapshot
		}
		if byteSize != segment.ByteSize {
			return nil, nil, "", &TamperError{Seq: segment.LastSeq, Segment: i, Reason: "segment byte size does not match its payloads"}
		}
		if i < len(segments)-1 && !segment.Sealed {
			return nil, nil, "", ErrBadSnapshot
		}
		if segment.PreviousRoot != previousRoot {
			return nil, nil, "", &TamperError{Seq: segment.FirstSeq, Segment: i, Reason: "segment previous root link mismatch"}
		}

		if segment.Sealed {
			if segment.Root == "" || len(segment.Root) != hex.EncodedLen(sha256.Size) {
				return nil, nil, "", ErrBadSnapshot
			}
			eventHashes := make([]string, len(group))
			for j, event := range group {
				eventHashes[j] = event.Hash
			}
			if expected := computeSegmentRoot(segment.Index, previousRoot, eventHashes); expected != segment.Root {
				return nil, nil, "", &TamperError{Seq: segment.LastSeq, Segment: i, Reason: "segment root mismatch"}
			}
			previousRoot = segment.Root
			expectedHead = segment.Root
		} else if segment.Root != "" {
			return nil, nil, "", ErrBadSnapshot
		}

		cursor += segment.EventCount
	}

	if cursor != len(doc.Events) {
		return nil, nil, "", ErrBadSnapshot
	}
	if doc.Head != expectedHead {
		last := segments[len(segments)-1]
		return nil, nil, "", &TamperError{Seq: last.LastSeq, Segment: last.Index, Reason: "chain head does not match the last sealed segment root"}
	}
	if doc.OpenSegment != nil {
		lastIndex := len(segments) - 1
		openSegment := *doc.OpenSegment
		if segments[lastIndex].Sealed || openSegment != segments[lastIndex] {
			return nil, nil, "", ErrBadSnapshot
		}
	}

	digests := make(map[string]int64, len(doc.Events))
	for _, event := range doc.Events {
		digest := payloadDigest(event.Payload)
		if _, exists := digests[digest]; exists {
			return nil, nil, "", ErrBadSnapshot
		}
		digests[digest] = event.Seq
	}
	return segments, digests, expectedHead, nil
}

// Restore validates a snapshot and replaces the whole chain state only when
// every event hash, segment root, link and chain head agree. Malformed data
// returns ErrBadSnapshot; tampered content returns *TamperError naming the
// first bad sequence and segment. Any failure leaves the live state intact.
func (s *AuditChainSegmentSealer) Restore(data []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	doc, err := decodeSnapshot(data)
	if err != nil {
		return err
	}

	if issue := replayEventChain(doc.Events); issue != nil {
		return &TamperError{Seq: issue.Seq, Segment: issue.Segment, Reason: issue.Reason}
	}

	segments, digests, head, err := validateSnapshotSegments(doc)
	if err != nil {
		return err
	}

	s.cfg = doc.Config
	s.events = doc.Events
	s.segments = segments
	s.head = head
	s.digests = digests
	s.stats = doc.Stats
	s.stats.Events = len(s.events)
	s.stats.Segments = len(s.segments)
	return nil
}
