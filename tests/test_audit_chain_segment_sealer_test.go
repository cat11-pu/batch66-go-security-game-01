package task

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	impl "gsb/batch66-go-safety-other-02"
)

const zeroHash = "0000000000000000000000000000000000000000000000000000000000000000"

func newChain(cfg impl.ChainConfig) *impl.AuditChainSegmentSealer {
	return impl.NewAuditChainSegmentSealer(cfg)
}

func defaultChainConfig() impl.ChainConfig {
	return impl.ChainConfig{
		MaxEvents:        64,
		MaxSegmentEvents: 4,
		MaxSegmentBytes:  256,
		MaxSegments:      8,
	}
}

func appendEvent(t *testing.T, s *impl.AuditChainSegmentSealer, seq int64, payload string) impl.AppendResult {
	t.Helper()
	result, err := s.Append(seq, payload)
	if err != nil {
		t.Fatalf("Append(%d, %q) failed: %v", seq, payload, err)
	}
	return result
}

func sequenceBytes(seq int64) []byte {
	buf := make([]byte, 8)
	binary.BigEndian.PutUint64(buf, uint64(seq))
	return buf
}

func sumHex(parts ...[]byte) string {
	h := sha256.New()
	for _, part := range parts {
		h.Write(part)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func cloneEvents(events []impl.Event) []impl.Event {
	copied := make([]impl.Event, len(events))
	copy(copied, events)
	return copied
}

func TestAppendRequiresContiguousSequence(t *testing.T) {
	s := newChain(defaultChainConfig())
	if _, err := s.Append(0, "zero"); !errors.Is(err, impl.ErrInvalidSeq) {
		t.Fatalf("Append(0) error = %v, want ErrInvalidSeq", err)
	}
	if _, err := s.Append(2, "two"); !errors.Is(err, impl.ErrSeqGap) {
		t.Fatalf("Append(2) before seq 1 error = %v, want ErrSeqGap", err)
	}
	first := appendEvent(t, s, 1, "one")
	if first.Seq != 1 || first.Segment != 0 {
		t.Fatalf("first append = seq %d segment %d, want seq 1 segment 0", first.Seq, first.Segment)
	}
	if _, err := s.Append(1, "again"); !errors.Is(err, impl.ErrDuplicateSeq) {
		t.Fatalf("duplicate seq error = %v, want ErrDuplicateSeq", err)
	}
	second := appendEvent(t, s, 2, "two")
	if second.Seq != 2 {
		t.Fatalf("second append seq = %d, want 2", second.Seq)
	}
	events := s.Events()
	if len(events) != 2 {
		t.Fatalf("event count = %d, want 2", len(events))
	}
	if stats := s.Stats(); stats.Events != 2 || stats.Rejected < 3 {
		t.Fatalf("stats = %+v, want events 2 and at least 3 rejected", stats)
	}
}

func TestAppendRejectsEmptyAndDuplicatePayload(t *testing.T) {
	s := newChain(defaultChainConfig())
	if _, err := s.Append(1, ""); !errors.Is(err, impl.ErrEmptyPayload) {
		t.Fatalf("empty payload error = %v, want ErrEmptyPayload", err)
	}
	result := appendEvent(t, s, 1, "alpha")
	if len(result.EventHash) != 64 {
		t.Fatalf("event hash = %q, want 64 hexadecimal characters", result.EventHash)
	}
	if _, err := s.Append(2, "alpha"); !errors.Is(err, impl.ErrDuplicateEvent) {
		t.Fatalf("duplicate payload error = %v, want ErrDuplicateEvent", err)
	}
	if events := s.Events(); len(events) != 1 {
		t.Fatalf("event count = %d, want 1", len(events))
	}
	if stats := s.Stats(); stats.Rejected < 2 {
		t.Fatalf("rejected count = %d, want at least 2", stats.Rejected)
	}
}

func TestEventHashBindsSequencePreviousAndPayload(t *testing.T) {
	s := newChain(defaultChainConfig())
	first := appendEvent(t, s, 1, "alpha")
	wantFirst := sumHex(sequenceBytes(1), []byte(zeroHash), []byte("alpha"))
	if first.EventHash != wantFirst {
		t.Fatalf("first event hash = %q, want %q", first.EventHash, wantFirst)
	}
	second := appendEvent(t, s, 2, "beta")
	wantSecond := sumHex(sequenceBytes(2), []byte(first.EventHash), []byte("beta"))
	if second.EventHash != wantSecond {
		t.Fatalf("second event hash = %q, want %q", second.EventHash, wantSecond)
	}
	events := s.Events()
	if len(events) != 2 {
		t.Fatalf("event count = %d, want 2", len(events))
	}
	if events[0].PrevHash != zeroHash {
		t.Fatalf("first previous hash = %q, want zero hash", events[0].PrevHash)
	}
	if events[1].PrevHash != first.EventHash {
		t.Fatalf("second previous hash = %q, want %q", events[1].PrevHash, first.EventHash)
	}
	if events[1].Hash != second.EventHash {
		t.Fatalf("stored second hash = %q, want %q", events[1].Hash, second.EventHash)
	}
}

func TestAutoSealOnEventBudgetAndChainHead(t *testing.T) {
	cfg := impl.ChainConfig{MaxEvents: 32, MaxSegmentEvents: 2, MaxSegmentBytes: 1024, MaxSegments: 8}
	s := newChain(cfg)
	first := appendEvent(t, s, 1, "a")
	if first.Sealed {
		t.Fatal("first append must not seal the segment")
	}
	if first.ChainHead != zeroHash || first.SegmentRoot != "" {
		t.Fatalf("head after open append = %q root %q, want zero head and empty root", first.ChainHead, first.SegmentRoot)
	}
	second := appendEvent(t, s, 2, "b")
	if !second.Sealed {
		t.Fatal("second append must auto-seal the segment")
	}
	if len(second.SegmentRoot) != 64 {
		t.Fatalf("segment root = %q, want 64 hexadecimal characters", second.SegmentRoot)
	}
	if second.ChainHead != second.SegmentRoot {
		t.Fatalf("chain head = %q, want segment root %q", second.ChainHead, second.SegmentRoot)
	}
	segments := s.Segments()
	if len(segments) != 1 {
		t.Fatalf("segment count = %d, want 1", len(segments))
	}
	seg := segments[0]
	if seg.Index != 0 || seg.FirstSeq != 1 || seg.LastSeq != 2 || seg.EventCount != 2 || !seg.Sealed {
		t.Fatalf("segment = %+v, want index 0 seq 1..2 count 2 sealed", seg)
	}
	if seg.Root != second.SegmentRoot || seg.PreviousRoot != zeroHash {
		t.Fatalf("segment root = %q previous = %q", seg.Root, seg.PreviousRoot)
	}
	third := appendEvent(t, s, 3, "c")
	if third.Segment != 1 || third.Sealed {
		t.Fatalf("third append = segment %d sealed %v, want segment 1 open", third.Segment, third.Sealed)
	}
	if third.ChainHead != second.SegmentRoot {
		t.Fatalf("open append moved head to %q, want %q", third.ChainHead, second.SegmentRoot)
	}
	if stats := s.Stats(); stats.Events != 3 || stats.Segments != 2 || stats.Sealed != 1 {
		t.Fatalf("stats = %+v, want events 3 segments 2 sealed 1", stats)
	}
}

func TestAutoSealBeforeByteOverflowAndOversizedEvent(t *testing.T) {
	cfg := impl.ChainConfig{MaxEvents: 32, MaxSegmentEvents: 100, MaxSegmentBytes: 8, MaxSegments: 8}
	s := newChain(cfg)
	appendEvent(t, s, 1, "aaaa")
	appendEvent(t, s, 2, "bbbb")
	third := appendEvent(t, s, 3, "cc")
	if third.Segment != 1 {
		t.Fatalf("overflow append segment = %d, want 1", third.Segment)
	}
	segments := s.Segments()
	if len(segments) != 2 {
		t.Fatalf("segment count = %d, want 2", len(segments))
	}
	if segments[0].EventCount != 2 || segments[0].ByteSize != 8 || !segments[0].Sealed {
		t.Fatalf("first segment = %+v, want 2 events 8 bytes sealed", segments[0])
	}
	if segments[1].ByteSize != 2 || segments[1].Sealed {
		t.Fatalf("second segment = %+v, want 2 bytes open", segments[1])
	}
	if _, err := s.Append(4, strings.Repeat("x", 9)); !errors.Is(err, impl.ErrEventTooLarge) {
		t.Fatalf("oversized event error = %v, want ErrEventTooLarge", err)
	}
	if events := s.Events(); len(events) != 3 {
		t.Fatalf("event count = %d, want 3", len(events))
	}
}

func TestExplicitSealRejectsEmptySegment(t *testing.T) {
	s := newChain(defaultChainConfig())
	if _, err := s.Seal(); !errors.Is(err, impl.ErrEmptySegment) {
		t.Fatalf("seal of empty chain error = %v, want ErrEmptySegment", err)
	}
	if segments := s.Segments(); len(segments) != 0 {
		t.Fatalf("empty seal created %d segments, want 0", len(segments))
	}
	if head := s.Head(); head != zeroHash {
		t.Fatalf("head after empty seal = %q, want zero hash", head)
	}
	appendEvent(t, s, 1, "alpha")
	sealed, err := s.Seal()
	if err != nil {
		t.Fatalf("Seal after append failed: %v", err)
	}
	if len(sealed.SegmentRoot) != 64 || sealed.ChainHead != sealed.SegmentRoot {
		t.Fatalf("seal result = %+v, want 64-character root used as head", sealed)
	}
	if head := s.Head(); head != sealed.SegmentRoot {
		t.Fatalf("head = %q, want %q", head, sealed.SegmentRoot)
	}
	if _, err := s.Seal(); !errors.Is(err, impl.ErrEmptySegment) {
		t.Fatalf("second empty seal error = %v, want ErrEmptySegment", err)
	}
	if segments := s.Segments(); len(segments) != 1 {
		t.Fatalf("segment count = %d, want 1", len(segments))
	}
}

func TestSealComputesRootAndLinksPrevious(t *testing.T) {
	cfg := impl.ChainConfig{MaxEvents: 32, MaxSegmentEvents: 10, MaxSegmentBytes: 1024, MaxSegments: 8}
	s := newChain(cfg)
	appendEvent(t, s, 1, "a")
	appendEvent(t, s, 2, "b")
	sealOne, err := s.Seal()
	if err != nil {
		t.Fatalf("first Seal failed: %v", err)
	}
	appendEvent(t, s, 3, "c")
	appendEvent(t, s, 4, "d")
	sealTwo, err := s.Seal()
	if err != nil {
		t.Fatalf("second Seal failed: %v", err)
	}
	events := s.Events()
	if len(events) != 4 {
		t.Fatalf("event count = %d, want 4", len(events))
	}
	wantOne := sumHex(sequenceBytes(0), []byte(zeroHash), []byte(events[0].Hash), []byte(events[1].Hash))
	if sealOne.SegmentRoot != wantOne {
		t.Fatalf("first root = %q, want %q", sealOne.SegmentRoot, wantOne)
	}
	wantTwo := sumHex(sequenceBytes(1), []byte(sealOne.SegmentRoot), []byte(events[2].Hash), []byte(events[3].Hash))
	if sealTwo.SegmentRoot != wantTwo {
		t.Fatalf("second root = %q, want %q", sealTwo.SegmentRoot, wantTwo)
	}
	segments := s.Segments()
	if len(segments) != 2 {
		t.Fatalf("segment count = %d, want 2", len(segments))
	}
	if segments[1].PreviousRoot != sealOne.SegmentRoot || segments[1].Root != sealTwo.SegmentRoot {
		t.Fatalf("second segment link = %+v, want previous %q root %q", segments[1], sealOne.SegmentRoot, sealTwo.SegmentRoot)
	}
	if head := s.Head(); head != sealTwo.SegmentRoot {
		t.Fatalf("head = %q, want %q", head, sealTwo.SegmentRoot)
	}
}

func TestLimitsRejectWithoutMutation(t *testing.T) {
	cfg := impl.ChainConfig{MaxEvents: 3, MaxSegmentEvents: 10, MaxSegmentBytes: 256, MaxSegments: 4}
	s := newChain(cfg)
	appendEvent(t, s, 1, "a")
	appendEvent(t, s, 2, "b")
	appendEvent(t, s, 3, "c")
	if _, err := s.Append(4, "d"); !errors.Is(err, impl.ErrLimitExceeded) {
		t.Fatalf("event budget error = %v, want ErrLimitExceeded", err)
	}
	if events := s.Events(); len(events) != 3 {
		t.Fatalf("event count = %d, want 3", len(events))
	}
	if stats := s.Stats(); stats.Rejected < 1 {
		t.Fatalf("rejected count = %d, want at least 1", stats.Rejected)
	}
	narrow := impl.ChainConfig{MaxEvents: 10, MaxSegmentEvents: 2, MaxSegmentBytes: 256, MaxSegments: 1}
	two := newChain(narrow)
	appendEvent(t, two, 1, "a")
	appendEvent(t, two, 2, "b")
	if _, err := two.Append(3, "c"); !errors.Is(err, impl.ErrLimitExceeded) {
		t.Fatalf("segment budget error = %v, want ErrLimitExceeded", err)
	}
	if events := two.Events(); len(events) != 2 {
		t.Fatalf("event count = %d, want 2", len(events))
	}
	if segments := two.Segments(); len(segments) != 1 {
		t.Fatalf("segment count = %d, want 1", len(segments))
	}
}

func TestTruncateToSealedBoundaryRollsHeadBack(t *testing.T) {
	cfg := impl.ChainConfig{MaxEvents: 20, MaxSegmentEvents: 2, MaxSegmentBytes: 256, MaxSegments: 8}
	s := newChain(cfg)
	appendEvent(t, s, 1, "a")
	appendEvent(t, s, 2, "b")
	appendEvent(t, s, 3, "c")
	appendEvent(t, s, 4, "d")
	headBefore := s.Head()
	appendEvent(t, s, 5, "e")
	result, err := s.TruncateTo(2)
	if err != nil {
		t.Fatalf("TruncateTo(2) failed: %v", err)
	}
	if result.Segments != 1 || result.Events != 2 || result.LastSeq != 2 || result.DroppedEvents != 3 {
		t.Fatalf("truncate result = %+v, want 1 segment 2 events last seq 2 dropped 3", result)
	}
	if result.ChainHead == headBefore {
		t.Fatalf("chain head did not roll back, still %q", result.ChainHead)
	}
	if head := s.Head(); head != result.ChainHead {
		t.Fatalf("head = %q, want %q", head, result.ChainHead)
	}
	segments := s.Segments()
	if len(segments) != 1 || !segments[0].Sealed || segments[0].Root != result.ChainHead {
		t.Fatalf("segments after truncate = %+v, want one sealed segment whose root is the head", segments)
	}
	if events := s.Events(); len(events) != 2 {
		t.Fatalf("event count after truncate = %d, want 2", len(events))
	}
	if issues := s.Verify(); len(issues) != 0 {
		t.Fatalf("verification after truncate returned %+v, want no issues", issues)
	}
	reused := appendEvent(t, s, 3, "c")
	if reused.Segment != 1 {
		t.Fatalf("append after truncate segment = %d, want 1", reused.Segment)
	}
	if stats := s.Stats(); stats.Truncated != 1 {
		t.Fatalf("truncated counter = %d, want 1", stats.Truncated)
	}
}

func TestTruncateRejectsOpenSegmentAndUnknownBoundary(t *testing.T) {
	cfg := impl.ChainConfig{MaxEvents: 20, MaxSegmentEvents: 2, MaxSegmentBytes: 256, MaxSegments: 8}
	s := newChain(cfg)
	appendEvent(t, s, 1, "a")
	appendEvent(t, s, 2, "b")
	appendEvent(t, s, 3, "c")
	appendEvent(t, s, 4, "d")
	appendEvent(t, s, 5, "e")
	headBefore := s.Head()
	if _, err := s.TruncateTo(5); !errors.Is(err, impl.ErrOpenSegment) {
		t.Fatalf("truncate open segment error = %v, want ErrOpenSegment", err)
	}
	if _, err := s.TruncateTo(3); !errors.Is(err, impl.ErrNotSealedBoundary) {
		t.Fatalf("truncate mid-segment error = %v, want ErrNotSealedBoundary", err)
	}
	if _, err := s.TruncateTo(99); !errors.Is(err, impl.ErrNotSealedBoundary) {
		t.Fatalf("truncate unknown sequence error = %v, want ErrNotSealedBoundary", err)
	}
	if events := s.Events(); len(events) != 5 {
		t.Fatalf("event count = %d, want 5", len(events))
	}
	if head := s.Head(); head != headBefore {
		t.Fatalf("head changed from %q to %q after rejected truncations", headBefore, head)
	}
	empty := newChain(cfg)
	if _, err := empty.TruncateTo(1); !errors.Is(err, impl.ErrNotSealedBoundary) {
		t.Fatalf("truncate empty chain error = %v, want ErrNotSealedBoundary", err)
	}
	single := newChain(cfg)
	appendEvent(t, single, 1, "only")
	if _, err := single.TruncateTo(1); !errors.Is(err, impl.ErrOpenSegment) {
		t.Fatalf("truncate sole open event error = %v, want ErrOpenSegment", err)
	}
}

func TestVerifyLogDetectsFirstTamperedEvent(t *testing.T) {
	cfg := impl.ChainConfig{MaxEvents: 20, MaxSegmentEvents: 2, MaxSegmentBytes: 256, MaxSegments: 8}
	s := newChain(cfg)
	appendEvent(t, s, 1, "a")
	appendEvent(t, s, 2, "b")
	appendEvent(t, s, 3, "c")
	appendEvent(t, s, 4, "d")
	appendEvent(t, s, 5, "e")
	events := s.Events()
	if len(events) != 5 {
		t.Fatalf("event count = %d, want 5", len(events))
	}
	if issues := s.VerifyLog(events); len(issues) != 0 {
		t.Fatalf("clean log issues = %+v, want none", issues)
	}
	if issues := s.Verify(); len(issues) != 0 {
		t.Fatalf("clean chain issues = %+v, want none", issues)
	}
	tampered := cloneEvents(events)
	tampered[2].Payload = "tampered"
	issues := s.VerifyLog(tampered)
	if len(issues) != 1 {
		t.Fatalf("tampered log issues = %+v, want exactly one", issues)
	}
	if issues[0].Seq != 3 || issues[0].Segment != 1 || issues[0].Reason == "" {
		t.Fatalf("issue = %+v, want seq 3 in segment 1 with a reason", issues[0])
	}
	firstBad := cloneEvents(events)
	firstBad[1].Payload = "changed"
	firstBad[3].Payload = "changed"
	issues = s.VerifyLog(firstBad)
	if len(issues) != 1 || issues[0].Seq != 2 || issues[0].Segment != 0 {
		t.Fatalf("first bad issues = %+v, want only seq 2 in segment 0", issues)
	}
}

func TestVerifyLogDetectsBrokenPreviousHash(t *testing.T) {
	cfg := impl.ChainConfig{MaxEvents: 20, MaxSegmentEvents: 2, MaxSegmentBytes: 256, MaxSegments: 8}
	s := newChain(cfg)
	appendEvent(t, s, 1, "a")
	appendEvent(t, s, 2, "b")
	appendEvent(t, s, 3, "c")
	appendEvent(t, s, 4, "d")
	events := s.Events()
	if len(events) != 4 {
		t.Fatalf("event count = %d, want 4", len(events))
	}
	broken := cloneEvents(events)
	broken[2].PrevHash = strings.Repeat("a", 64)
	issues := s.VerifyLog(broken)
	if len(issues) != 1 || issues[0].Seq != 3 || issues[0].Segment != 1 {
		t.Fatalf("broken previous hash issues = %+v, want seq 3 in segment 1", issues)
	}
	badHash := cloneEvents(events)
	badHash[1].Hash = strings.Repeat("b", 64)
	issues = s.VerifyLog(badHash)
	if len(issues) != 1 || issues[0].Seq != 2 || issues[0].Segment != 0 {
		t.Fatalf("bad event hash issues = %+v, want seq 2 in segment 0", issues)
	}
}

func TestProveLocatesEventSegmentAndRoot(t *testing.T) {
	cfg := impl.ChainConfig{MaxEvents: 20, MaxSegmentEvents: 2, MaxSegmentBytes: 256, MaxSegments: 8}
	s := newChain(cfg)
	appendEvent(t, s, 1, "a")
	appendEvent(t, s, 2, "b")
	appendEvent(t, s, 3, "c")
	events := s.Events()
	if len(events) != 3 {
		t.Fatalf("event count = %d, want 3", len(events))
	}
	sealed, err := s.Prove(2)
	if err != nil {
		t.Fatalf("Prove(2) failed: %v", err)
	}
	if sealed.Seq != 2 || sealed.Segment != 0 || !sealed.Sealed {
		t.Fatalf("proof = %+v, want seq 2 segment 0 sealed", sealed)
	}
	if sealed.SegmentRoot != s.Head() || sealed.EventHash != events[1].Hash {
		t.Fatalf("proof root = %q event hash = %q, want head %q and %q", sealed.SegmentRoot, sealed.EventHash, s.Head(), events[1].Hash)
	}
	if sealed.SegmentFirst != 1 || sealed.SegmentLast != 2 {
		t.Fatalf("proof bounds = %d..%d, want 1..2", sealed.SegmentFirst, sealed.SegmentLast)
	}
	open, err := s.Prove(3)
	if err != nil {
		t.Fatalf("Prove(3) failed: %v", err)
	}
	if open.Segment != 1 || open.Sealed || open.SegmentRoot != "" {
		t.Fatalf("open proof = %+v, want segment 1 open with empty root", open)
	}
	if _, err := s.Prove(99); !errors.Is(err, impl.ErrSeqNotFound) {
		t.Fatalf("unknown proof error = %v, want ErrSeqNotFound", err)
	}
}

func TestConcurrentAppendSameSeqOnlyOneSucceeds(t *testing.T) {
	s := newChain(defaultChainConfig())
	const workers = 8
	var success atomic.Int32
	errs := make(chan error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			_, err := s.Append(1, fmt.Sprintf("payload-%d", index))
			if err == nil {
				success.Add(1)
				return
			}
			errs <- err
		}(i)
	}
	wg.Wait()
	close(errs)
	if got := success.Load(); got != 1 {
		t.Fatalf("successful appends = %d, want exactly 1", got)
	}
	failures := 0
	for err := range errs {
		failures++
		if !errors.Is(err, impl.ErrDuplicateSeq) {
			t.Fatalf("losing append error = %v, want ErrDuplicateSeq", err)
		}
	}
	if failures != workers-1 {
		t.Fatalf("losing appends = %d, want %d", failures, workers-1)
	}
	if events := s.Events(); len(events) != 1 {
		t.Fatalf("event count = %d, want 1", len(events))
	}
}

func TestSnapshotRestoreRoundTripAndTamperRejection(t *testing.T) {
	cfg := impl.ChainConfig{MaxEvents: 20, MaxSegmentEvents: 2, MaxSegmentBytes: 256, MaxSegments: 8}
	s := newChain(cfg)
	appendEvent(t, s, 1, "alpha")
	appendEvent(t, s, 2, "beta")
	appendEvent(t, s, 3, "gamma")
	if _, err := s.Append(0, "rejected"); !errors.Is(err, impl.ErrInvalidSeq) {
		t.Fatalf("rejected append error = %v, want ErrInvalidSeq", err)
	}
	head := s.Head()
	data, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	again, err := s.Snapshot()
	if err != nil || !bytes.Equal(data, again) {
		t.Fatalf("second snapshot differs or failed: %v", err)
	}
	restored := newChain(impl.ChainConfig{})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != cfg {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), cfg)
	}
	if restored.Head() != head {
		t.Fatalf("restored head = %q, want %q", restored.Head(), head)
	}
	if restored.Stats() != s.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), s.Stats())
	}
	if !reflect.DeepEqual(restored.Events(), s.Events()) {
		t.Fatal("restored events differ from the source chain")
	}
	if !reflect.DeepEqual(restored.Segments(), s.Segments()) {
		t.Fatal("restored segments differ from the source chain")
	}
	resumed := appendEvent(t, restored, 4, "delta")
	continued := appendEvent(t, s, 4, "delta")
	if resumed.SegmentRoot != continued.SegmentRoot || resumed.ChainHead != continued.ChainHead || !resumed.Sealed {
		t.Fatalf("resumed append = %+v, want sealed root %q head %q", resumed, continued.SegmentRoot, continued.ChainHead)
	}
	stateBefore := restored.Events()
	var doc map[string]any
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatalf("snapshot is not JSON: %v", err)
	}
	items, ok := doc["events"].([]any)
	if !ok || len(items) != 3 {
		t.Fatalf("snapshot events = %v, want three entries", doc["events"])
	}
	third, ok := items[2].(map[string]any)
	if !ok {
		t.Fatalf("snapshot event entry = %v, want an object", items[2])
	}
	third["payload"] = "tampered"
	tamperedData, err := json.Marshal(doc)
	if err != nil {
		t.Fatalf("re-encode tampered snapshot failed: %v", err)
	}
	err = restored.Restore(tamperedData)
	if !errors.Is(err, impl.ErrTampered) {
		t.Fatalf("tampered restore error = %v, want ErrTampered", err)
	}
	var tamper *impl.TamperError
	if !errors.As(err, &tamper) {
		t.Fatalf("tampered restore error = %v, want *TamperError", err)
	}
	if tamper.Seq != 3 || tamper.Segment != 1 {
		t.Fatalf("tamper location = seq %d segment %d, want seq 3 segment 1", tamper.Seq, tamper.Segment)
	}
	if !reflect.DeepEqual(restored.Events(), stateBefore) {
		t.Fatal("tampered restore changed the current chain")
	}
	if err := restored.Restore([]byte("{not-json")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if !reflect.DeepEqual(restored.Events(), stateBefore) {
		t.Fatal("malformed restore changed the current chain")
	}
}
