package task

import (
	"errors"
	"testing"

	impl "gsb/batch66-go-safety-net-13"
)

func newReassembler(cfg impl.FragmentConfig) *impl.WsFragmentReassembler {
	return impl.NewWsFragmentReassembler(cfg)
}

func openWS(t *testing.T, r *impl.WsFragmentReassembler, connID string) {
	t.Helper()
	if err := r.Open(connID); err != nil {
		t.Fatalf("Open(%q) failed: %v", connID, err)
	}
}

func ingestFrame(t *testing.T, r *impl.WsFragmentReassembler, connID string, frame impl.Frame) impl.IngestResult {
	t.Helper()
	result, err := r.Ingest(connID, frame)
	if err != nil {
		t.Fatalf("Ingest(%q, %+v) failed: %v", connID, frame, err)
	}
	return result
}

func TestOpenValidatesAndRejectsDuplicates(t *testing.T) {
	r := newReassembler(impl.FragmentConfig{MaxConnections: 1, MaxMessageBytes: 16, MaxControlPayload: 4, MaxFragments: 8})
	if err := r.Open(" "); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("blank connection error = %v, want ErrInvalidArgument", err)
	}
	openWS(t, r, "conn-1")
	if err := r.Open("conn-1"); !errors.Is(err, impl.ErrConnExists) {
		t.Fatalf("duplicate connection error = %v, want ErrConnExists", err)
	}
	if err := r.Open("conn-2"); !errors.Is(err, impl.ErrConnBudget) {
		t.Fatalf("connection budget error = %v, want ErrConnBudget", err)
	}
	if err := r.Close("conn-missing"); !errors.Is(err, impl.ErrConnNotFound) {
		t.Fatalf("close unknown connection error = %v, want ErrConnNotFound", err)
	}
}

func TestSingleFrameTextDelivered(t *testing.T) {
	r := newReassembler(impl.FragmentConfig{MaxConnections: 4, MaxMessageBytes: 16, MaxControlPayload: 4, MaxFragments: 8})
	openWS(t, r, "conn-1")

	result := ingestFrame(t, r, "conn-1", impl.Frame{Opcode: impl.OpText, Payload: []byte("hello"), Fin: true})
	if !result.Delivered || string(result.Message) != "hello" || result.Opcode != impl.OpText {
		t.Fatalf("result = %+v, want a delivered text message", result)
	}
	if result.Closed || result.ProtocolError || result.Control {
		t.Fatalf("result = %+v, want an open connection without a protocol error", result)
	}
	if _, ok := r.Pending("conn-1"); ok {
		t.Fatal("single frame message left a pending buffer")
	}
	stats, err := r.Stats("conn-1")
	if err != nil {
		t.Fatalf("Stats failed: %v", err)
	}
	if stats.Messages != 1 || stats.TextMessages != 1 || stats.Fragments != 1 {
		t.Fatalf("stats = %+v, want one text message made of one fragment", stats)
	}
}

func TestSingleFrameTextRejectsInvalidUTF8(t *testing.T) {
	r := newReassembler(impl.FragmentConfig{MaxConnections: 4, MaxMessageBytes: 16, MaxControlPayload: 4, MaxFragments: 8})
	openWS(t, r, "conn-1")

	result, err := r.Ingest("conn-1", impl.Frame{Opcode: impl.OpText, Payload: []byte{0xff, 0xfe}, Fin: true})
	if !errors.Is(err, impl.ErrInvalidText) {
		t.Fatalf("invalid text error = %v, want ErrInvalidText", err)
	}
	if result.Delivered || !result.Closed || !result.ProtocolError || result.Reason != impl.ReasonInvalidText {
		t.Fatalf("result = %+v, want a closed connection without delivery", result)
	}
	if !r.Closed("conn-1") {
		t.Fatal("connection is not reported closed after invalid text")
	}
	if _, err := r.Ingest("conn-1", impl.Frame{Opcode: impl.OpText, Payload: []byte("a"), Fin: true}); !errors.Is(err, impl.ErrConnClosed) {
		t.Fatalf("ingest after close error = %v, want ErrConnClosed", err)
	}
	stats, err := r.Stats("conn-1")
	if err != nil {
		t.Fatalf("Stats failed: %v", err)
	}
	if stats.ProtocolErrors != 1 || stats.Messages != 0 {
		t.Fatalf("stats = %+v, want one protocol error and no message", stats)
	}
}

func TestSingleFrameBinaryDelivered(t *testing.T) {
	r := newReassembler(impl.FragmentConfig{MaxConnections: 4, MaxMessageBytes: 16, MaxControlPayload: 4, MaxFragments: 8})
	openWS(t, r, "conn-1")

	result := ingestFrame(t, r, "conn-1", impl.Frame{Opcode: impl.OpBinary, Payload: []byte("AB"), Fin: true})
	if !result.Delivered || string(result.Message) != "AB" || result.Opcode != impl.OpBinary {
		t.Fatalf("result = %+v, want a delivered binary message", result)
	}
	stats, err := r.Stats("conn-1")
	if err != nil {
		t.Fatalf("Stats failed: %v", err)
	}
	if stats.BinaryMessages != 1 || stats.TextMessages != 0 {
		t.Fatalf("stats = %+v, want one binary message", stats)
	}
}

func TestFragmentedMessageCompletes(t *testing.T) {
	r := newReassembler(impl.FragmentConfig{MaxConnections: 4, MaxMessageBytes: 16, MaxControlPayload: 4, MaxFragments: 8})
	openWS(t, r, "conn-1")

	first := ingestFrame(t, r, "conn-1", impl.Frame{Opcode: impl.OpText, Payload: []byte("he"), Fin: false})
	if first.Delivered {
		t.Fatalf("first fragment result = %+v, want no delivery", first)
	}
	pending, ok := r.Pending("conn-1")
	if !ok || pending.Opcode != impl.OpText || pending.Bytes != 2 || pending.Fragments != 1 {
		t.Fatalf("pending after first fragment = %+v/%v, want two text bytes", pending, ok)
	}
	second := ingestFrame(t, r, "conn-1", impl.Frame{Opcode: impl.OpContinuation, Payload: []byte("ll"), Fin: false})
	if second.Delivered {
		t.Fatalf("second fragment result = %+v, want no delivery", second)
	}
	if pending, ok := r.Pending("conn-1"); !ok || pending.Bytes != 4 || pending.Fragments != 2 {
		t.Fatalf("pending after second fragment = %+v/%v, want four bytes", pending, ok)
	}
	last := ingestFrame(t, r, "conn-1", impl.Frame{Opcode: impl.OpContinuation, Payload: []byte("o"), Fin: true})
	if !last.Delivered || string(last.Message) != "hello" || last.Opcode != impl.OpText {
		t.Fatalf("final fragment result = %+v, want the whole text message", last)
	}
	if _, ok := r.Pending("conn-1"); ok {
		t.Fatal("completed message left a pending buffer")
	}
}

func TestContinuationWithoutPendingIsProtocolError(t *testing.T) {
	r := newReassembler(impl.FragmentConfig{MaxConnections: 4, MaxMessageBytes: 16, MaxControlPayload: 4, MaxFragments: 8})
	openWS(t, r, "conn-1")

	result, err := r.Ingest("conn-1", impl.Frame{Opcode: impl.OpContinuation, Payload: []byte("x"), Fin: true})
	if !errors.Is(err, impl.ErrProtocolViolation) {
		t.Fatalf("stray continuation error = %v, want ErrProtocolViolation", err)
	}
	if !result.Closed || result.Delivered || result.Reason != impl.ReasonUnexpectedContinuation {
		t.Fatalf("result = %+v, want a closed connection", result)
	}
	if !r.Closed("conn-1") {
		t.Fatal("connection is not reported closed")
	}
}

func TestNewFirstFragmentWhilePendingIsProtocolError(t *testing.T) {
	r := newReassembler(impl.FragmentConfig{MaxConnections: 4, MaxMessageBytes: 16, MaxControlPayload: 4, MaxFragments: 8})
	openWS(t, r, "conn-1")
	ingestFrame(t, r, "conn-1", impl.Frame{Opcode: impl.OpText, Payload: []byte("he"), Fin: false})

	result, err := r.Ingest("conn-1", impl.Frame{Opcode: impl.OpText, Payload: []byte("xx"), Fin: false})
	if !errors.Is(err, impl.ErrProtocolViolation) {
		t.Fatalf("second first fragment error = %v, want ErrProtocolViolation", err)
	}
	if !result.Closed || result.Delivered || result.Reason != impl.ReasonNewFirstFragment {
		t.Fatalf("result = %+v, want a closed connection without delivery", result)
	}
	if _, ok := r.Pending("conn-1"); ok {
		t.Fatal("protocol error kept the partial message")
	}
}

func TestControlFrameInterleavedWithFragments(t *testing.T) {
	r := newReassembler(impl.FragmentConfig{MaxConnections: 4, MaxMessageBytes: 16, MaxControlPayload: 4, MaxFragments: 8})
	openWS(t, r, "conn-1")
	ingestFrame(t, r, "conn-1", impl.Frame{Opcode: impl.OpText, Payload: []byte("he"), Fin: false})

	control := ingestFrame(t, r, "conn-1", impl.Frame{Opcode: impl.OpPing, Payload: []byte("p"), Fin: true})
	if !control.Control || string(control.Reply) != "p" || control.Closed {
		t.Fatalf("control result = %+v, want a ping reply without closing", control)
	}
	if pending, ok := r.Pending("conn-1"); !ok || pending.Opcode != impl.OpText {
		t.Fatalf("pending after control = %+v/%v, want the original text message", pending, ok)
	}
	last := ingestFrame(t, r, "conn-1", impl.Frame{Opcode: impl.OpContinuation, Payload: []byte("llo"), Fin: true})
	if !last.Delivered || string(last.Message) != "hello" {
		t.Fatalf("final fragment result = %+v, want the original message", last)
	}
	stats, err := r.Stats("conn-1")
	if err != nil {
		t.Fatalf("Stats failed: %v", err)
	}
	if stats.Controls != 1 {
		t.Fatalf("control frames = %d, want 1", stats.Controls)
	}
}

func TestControlFrameMustBeUnfragmented(t *testing.T) {
	r := newReassembler(impl.FragmentConfig{MaxConnections: 4, MaxMessageBytes: 16, MaxControlPayload: 4, MaxFragments: 8})
	openWS(t, r, "conn-1")

	result, err := r.Ingest("conn-1", impl.Frame{Opcode: impl.OpPing, Payload: []byte("p"), Fin: false})
	if !errors.Is(err, impl.ErrProtocolViolation) {
		t.Fatalf("fragmented control error = %v, want ErrProtocolViolation", err)
	}
	if !result.Closed || result.Reason != impl.ReasonControlFragmented {
		t.Fatalf("result = %+v, want a closed connection", result)
	}

	openWS(t, r, "conn-2")
	large := make([]byte, 5)
	oversized, err := r.Ingest("conn-2", impl.Frame{Opcode: impl.OpPong, Payload: large, Fin: true})
	if !errors.Is(err, impl.ErrControlBudget) {
		t.Fatalf("oversized control error = %v, want ErrControlBudget", err)
	}
	if !oversized.Closed || oversized.Reason != impl.ReasonControlBudget {
		t.Fatalf("result = %+v, want a closed connection", oversized)
	}
}

func TestMessageBufferBudgetClosesWithoutPartial(t *testing.T) {
	r := newReassembler(impl.FragmentConfig{MaxConnections: 4, MaxMessageBytes: 4, MaxControlPayload: 4, MaxFragments: 8})
	openWS(t, r, "conn-1")
	ingestFrame(t, r, "conn-1", impl.Frame{Opcode: impl.OpText, Payload: []byte("abc"), Fin: false})

	result, err := r.Ingest("conn-1", impl.Frame{Opcode: impl.OpContinuation, Payload: []byte("de"), Fin: true})
	if !errors.Is(err, impl.ErrMessageBudget) {
		t.Fatalf("over-budget message error = %v, want ErrMessageBudget", err)
	}
	if result.Delivered || !result.Closed || result.Reason != impl.ReasonMessageBudget {
		t.Fatalf("result = %+v, want a closed connection without delivery", result)
	}
	if _, ok := r.Pending("conn-1"); ok {
		t.Fatal("over-budget message kept the partial buffer")
	}
}

func TestFragmentBudgetCloses(t *testing.T) {
	r := newReassembler(impl.FragmentConfig{MaxConnections: 4, MaxMessageBytes: 16, MaxControlPayload: 4, MaxFragments: 2})
	openWS(t, r, "conn-1")
	ingestFrame(t, r, "conn-1", impl.Frame{Opcode: impl.OpText, Payload: []byte("a"), Fin: false})
	ingestFrame(t, r, "conn-1", impl.Frame{Opcode: impl.OpContinuation, Payload: []byte("b"), Fin: false})

	result, err := r.Ingest("conn-1", impl.Frame{Opcode: impl.OpContinuation, Payload: []byte("c"), Fin: true})
	if !errors.Is(err, impl.ErrFragmentBudget) {
		t.Fatalf("over-budget fragment error = %v, want ErrFragmentBudget", err)
	}
	if !result.Closed || result.Delivered || result.Reason != impl.ReasonFragmentBudget {
		t.Fatalf("result = %+v, want a closed connection without delivery", result)
	}
}

func TestTextValidatedOnlyAfterReassembly(t *testing.T) {
	r := newReassembler(impl.FragmentConfig{MaxConnections: 4, MaxMessageBytes: 16, MaxControlPayload: 4, MaxFragments: 8})
	openWS(t, r, "conn-1")
	ingestFrame(t, r, "conn-1", impl.Frame{Opcode: impl.OpText, Payload: []byte{0xff}, Fin: false})
	if pending, ok := r.Pending("conn-1"); !ok || pending.Bytes != 1 {
		t.Fatalf("pending after an incomplete byte = %+v/%v, want the byte buffered", pending, ok)
	}

	result, err := r.Ingest("conn-1", impl.Frame{Opcode: impl.OpContinuation, Payload: []byte("A"), Fin: true})
	if !errors.Is(err, impl.ErrInvalidText) {
		t.Fatalf("invalid completed text error = %v, want ErrInvalidText", err)
	}
	if !result.Closed || result.Delivered {
		t.Fatalf("result = %+v, want a closed connection without delivery", result)
	}

	openWS(t, r, "conn-2")
	valid := ingestFrame(t, r, "conn-2", impl.Frame{Opcode: impl.OpText, Payload: []byte{0xe4}, Fin: false})
	if valid.Delivered || valid.Closed {
		t.Fatalf("incomplete prefix result = %+v, want it buffered without a close", valid)
	}
	done := ingestFrame(t, r, "conn-2", impl.Frame{Opcode: impl.OpContinuation, Payload: []byte{0xbd, 0xa0}, Fin: true})
	if !done.Delivered || string(done.Message) != "你" {
		t.Fatalf("completed prefix result = %+v, want the reassembled character", done)
	}
}

func TestCloseIsIdempotentAndRejectsFrames(t *testing.T) {
	r := newReassembler(impl.FragmentConfig{MaxConnections: 4, MaxMessageBytes: 16, MaxControlPayload: 4, MaxFragments: 8})
	openWS(t, r, "conn-1")
	ingestFrame(t, r, "conn-1", impl.Frame{Opcode: impl.OpText, Payload: []byte("he"), Fin: false})

	if err := r.Close("conn-1"); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
	if err := r.Close("conn-1"); err != nil {
		t.Fatalf("second close failed: %v", err)
	}
	if _, err := r.Ingest("conn-1", impl.Frame{Opcode: impl.OpText, Payload: []byte("a"), Fin: true}); !errors.Is(err, impl.ErrConnClosed) {
		t.Fatalf("ingest after close error = %v, want ErrConnClosed", err)
	}
	openWS(t, r, "conn-1")
	if result := ingestFrame(t, r, "conn-1", impl.Frame{Opcode: impl.OpText, Payload: []byte("a"), Fin: true}); !result.Delivered {
		t.Fatalf("reopened connection result = %+v, want a delivered message", result)
	}
}

func TestStatsReportsCounters(t *testing.T) {
	r := newReassembler(impl.FragmentConfig{MaxConnections: 4, MaxMessageBytes: 16, MaxControlPayload: 4, MaxFragments: 8})
	openWS(t, r, "conn-1")
	ingestFrame(t, r, "conn-1", impl.Frame{Opcode: impl.OpText, Payload: []byte("he"), Fin: false})
	ingestFrame(t, r, "conn-1", impl.Frame{Opcode: impl.OpContinuation, Payload: []byte("llo"), Fin: true})
	ingestFrame(t, r, "conn-1", impl.Frame{Opcode: impl.OpPing, Payload: []byte("p"), Fin: true})
	ingestFrame(t, r, "conn-1", impl.Frame{Opcode: impl.OpBinary, Payload: []byte("AB"), Fin: true})

	stats, err := r.Stats("conn-1")
	if err != nil {
		t.Fatalf("Stats failed: %v", err)
	}
	if stats.Messages != 2 || stats.TextMessages != 1 || stats.BinaryMessages != 1 {
		t.Fatalf("stats = %+v, want one text and one binary message", stats)
	}
	if stats.Fragments != 3 || stats.Controls != 1 || stats.ProtocolErrors != 0 {
		t.Fatalf("stats = %+v, want three message fragments and one control", stats)
	}
	if buffered := r.Buffered("conn-1"); buffered != 0 {
		t.Fatalf("buffered bytes = %d, want 0 after delivery", buffered)
	}
}

func TestSnapshotRestorePreservesPending(t *testing.T) {
	cfg := impl.FragmentConfig{MaxConnections: 4, MaxMessageBytes: 16, MaxControlPayload: 4, MaxFragments: 8}
	r := newReassembler(cfg)
	openWS(t, r, "conn-1")
	openWS(t, r, "conn-closed")
	if err := r.Close("conn-closed"); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
	ingestFrame(t, r, "conn-1", impl.Frame{Opcode: impl.OpText, Payload: []byte("he"), Fin: false})
	ingestFrame(t, r, "conn-1", impl.Frame{Opcode: impl.OpPing, Payload: []byte("p"), Fin: true})

	data, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newReassembler(cfg)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	pending, ok := restored.Pending("conn-1")
	if !ok || pending.Bytes != 2 || pending.Fragments != 1 {
		t.Fatalf("restored pending = %+v/%v, want two buffered bytes", pending, ok)
	}
	if !restored.Closed("conn-closed") {
		t.Fatal("restored closed connection is reported open")
	}
	done := ingestFrame(t, restored, "conn-1", impl.Frame{Opcode: impl.OpContinuation, Payload: []byte("llo"), Fin: true})
	if !done.Delivered || string(done.Message) != "hello" {
		t.Fatalf("reassembled after restore = %+v, want hello", done)
	}
	before, err := r.Stats("conn-1")
	if err != nil {
		t.Fatalf("Stats failed: %v", err)
	}
	after, err := restored.Stats("conn-1")
	if err != nil {
		t.Fatalf("restored Stats failed: %v", err)
	}
	if after.Messages != 1 || after.Fragments != 2 || after.Controls != 1 || before.Controls != after.Controls {
		t.Fatalf("restored stats = %+v (original %+v), want the pending counters preserved", after, before)
	}
	if err := restored.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if _, ok := restored.Pending("conn-1"); ok {
		t.Fatal("rejected restore revived a pending message")
	}
}
