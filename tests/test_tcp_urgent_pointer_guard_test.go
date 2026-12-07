package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch66-go-safety-net-11"
)

func newUrgentGuard(cfg impl.UrgentConfig) *impl.TcpUrgentPointerGuard {
	return impl.NewTcpUrgentPointerGuard(cfg)
}

func openUrgent(t *testing.T, g *impl.TcpUrgentPointerGuard, id string, iss, irs uint32) {
	t.Helper()
	if err := g.Open(id, iss, irs); err != nil {
		t.Fatalf("Open(%q) failed: %v", id, err)
	}
}

func sendBytes(t *testing.T, g *impl.TcpUrgentPointerGuard, id string, seq uint32, length int) {
	t.Helper()
	if err := g.Send(id, seq, length); err != nil {
		t.Fatalf("Send(%q, %d, %d) failed: %v", id, seq, length, err)
	}
}

func mustPointer(t *testing.T, g *impl.TcpUrgentPointerGuard, id string, pointer uint32) impl.PointerVerdict {
	t.Helper()
	verdict, err := g.SetUrgentPointer(id, pointer)
	if err != nil {
		t.Fatalf("SetUrgentPointer(%q, %d) failed: %v", id, pointer, err)
	}
	return verdict
}

func mustReceive(t *testing.T, g *impl.TcpUrgentPointerGuard, id string, seq uint32, data []byte, urgentAt int) impl.ReceiveVerdict {
	t.Helper()
	verdict, err := g.Receive(id, seq, data, urgentAt)
	if err != nil {
		t.Fatalf("Receive(%q, %d, urgentAt=%d) failed: %v", id, seq, urgentAt, err)
	}
	return verdict
}

func TestOpenAndCloseLifecycle(t *testing.T) {
	g := newUrgentGuard(impl.UrgentConfig{MaxConnections: 4, MaxOutstanding: 64, MaxReceiveBuffer: 64})
	openUrgent(t, g, "conn-1", 100, 500)

	state, err := g.SendState("conn-1")
	if err != nil {
		t.Fatalf("SendState failed: %v", err)
	}
	if state.SndUna != 100 || state.SndNxt != 100 || state.Outstanding != 0 || state.HasUrgent {
		t.Fatalf("initial send state = %+v, want una=100 nxt=100 with no pointer", state)
	}
	if err := g.Close("conn-1"); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
	if err := g.Close("conn-1"); !errors.Is(err, impl.ErrConnNotFound) {
		t.Fatalf("second close error = %v, want ErrConnNotFound", err)
	}
	if err := g.Send("conn-1", 100, 1); !errors.Is(err, impl.ErrConnNotFound) {
		t.Fatalf("send after close error = %v, want ErrConnNotFound", err)
	}
	if stats := g.Summary(); stats.Connections != 0 {
		t.Fatalf("summary after close = %+v, want zero connections", stats)
	}
}

func TestOpenValidatesArgumentsAndBudget(t *testing.T) {
	g := newUrgentGuard(impl.UrgentConfig{MaxConnections: 1, MaxOutstanding: 32, MaxReceiveBuffer: 32})
	if err := g.Open(" ", 1, 1); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("blank connection error = %v, want ErrInvalidArgument", err)
	}
	openUrgent(t, g, "conn-1", 10, 20)
	if err := g.Open("conn-1", 10, 20); !errors.Is(err, impl.ErrConnExists) {
		t.Fatalf("duplicate connection error = %v, want ErrConnExists", err)
	}
	if err := g.Open("conn-2", 30, 40); !errors.Is(err, impl.ErrConnBudget) {
		t.Fatalf("connection budget error = %v, want ErrConnBudget", err)
	}
	if stats := g.Summary(); stats.Connections != 1 {
		t.Fatalf("summary = %+v, want one connection", stats)
	}
}

func TestSendAdvancesSequenceAndChecksGap(t *testing.T) {
	g := newUrgentGuard(impl.UrgentConfig{MaxConnections: 2, MaxOutstanding: 10, MaxReceiveBuffer: 64})
	openUrgent(t, g, "conn-1", 100, 500)
	sendBytes(t, g, "conn-1", 100, 10)
	if err := g.Send("conn-1", 111, 1); !errors.Is(err, impl.ErrSequenceGap) {
		t.Fatalf("gapped send error = %v, want ErrSequenceGap", err)
	}
	if err := g.Send("conn-1", 110, 1); !errors.Is(err, impl.ErrSendBudget) {
		t.Fatalf("over-budget send error = %v, want ErrSendBudget", err)
	}
	if err := g.Send("conn-1", 110, 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero-length send error = %v, want ErrInvalidArgument", err)
	}
	state, err := g.SendState("conn-1")
	if err != nil {
		t.Fatalf("SendState failed: %v", err)
	}
	if state.SndNxt != 110 || state.Outstanding != 10 {
		t.Fatalf("state after rejected sends = %+v, want nxt=110 outstanding=10", state)
	}
}

func TestAckValidatesRangeAndRetiresPointer(t *testing.T) {
	g := newUrgentGuard(impl.UrgentConfig{MaxConnections: 2, MaxOutstanding: 32, MaxReceiveBuffer: 64})
	openUrgent(t, g, "conn-1", 100, 500)
	sendBytes(t, g, "conn-1", 100, 10)
	verdict := mustPointer(t, g, "conn-1", 105)
	if !verdict.Advanced || verdict.Pointer != 105 {
		t.Fatalf("pointer verdict = %+v, want an advance to 105", verdict)
	}
	if err := g.Ack("conn-1", 100); err != nil {
		t.Fatalf("idempotent ack failed: %v", err)
	}
	if err := g.Ack("conn-1", 99); !errors.Is(err, impl.ErrBadAck) {
		t.Fatalf("ack below una error = %v, want ErrBadAck", err)
	}
	if err := g.Ack("conn-1", 111); !errors.Is(err, impl.ErrBadAck) {
		t.Fatalf("ack above nxt error = %v, want ErrBadAck", err)
	}
	if err := g.Ack("conn-1", 105); err != nil {
		t.Fatalf("ack to the pointer failed: %v", err)
	}
	if _, ok := g.UrgentPointer("conn-1"); ok {
		t.Fatal("pointer survived the acknowledgement that covered it")
	}
	state, err := g.SendState("conn-1")
	if err != nil {
		t.Fatalf("SendState failed: %v", err)
	}
	if state.SndUna != 105 || state.Outstanding != 5 || state.HasUrgent {
		t.Fatalf("state after ack = %+v, want una=105 outstanding=5 with no pointer", state)
	}
	stats, err := g.Stats("conn-1")
	if err != nil {
		t.Fatalf("Stats failed: %v", err)
	}
	if stats.Acked != 5 {
		t.Fatalf("acked bytes = %d, want 5", stats.Acked)
	}
}

func TestUrgentPointerAdvancesMonotonically(t *testing.T) {
	g := newUrgentGuard(impl.UrgentConfig{MaxConnections: 2, MaxOutstanding: 32, MaxReceiveBuffer: 64})
	openUrgent(t, g, "conn-1", 100, 500)
	sendBytes(t, g, "conn-1", 100, 10)
	if verdict := mustPointer(t, g, "conn-1", 105); !verdict.Advanced {
		t.Fatalf("first pointer verdict = %+v, want advanced", verdict)
	}
	back := mustPointer(t, g, "conn-1", 104)
	if !back.Ignored || back.Advanced || back.Invalid {
		t.Fatalf("backward pointer verdict = %+v, want ignored", back)
	}
	repeat := mustPointer(t, g, "conn-1", 105)
	if !repeat.Ignored || repeat.Pointer != 105 {
		t.Fatalf("repeated pointer verdict = %+v, want an ignored update at 105", repeat)
	}
	pointer, ok := g.UrgentPointer("conn-1")
	if !ok || pointer != 105 {
		t.Fatalf("pointer = %d/%v, want 105/true", pointer, ok)
	}
	stats, err := g.Stats("conn-1")
	if err != nil {
		t.Fatalf("Stats failed: %v", err)
	}
	if stats.PointerAdvances != 1 {
		t.Fatalf("pointer advances = %d, want 1", stats.PointerAdvances)
	}
}

func TestUrgentPointerOutsideSendRangeIsInvalid(t *testing.T) {
	g := newUrgentGuard(impl.UrgentConfig{MaxConnections: 2, MaxOutstanding: 32, MaxReceiveBuffer: 64})
	openUrgent(t, g, "conn-1", 100, 500)
	sendBytes(t, g, "conn-1", 100, 10)

	beyond := mustPointer(t, g, "conn-1", 120)
	if !beyond.Invalid || beyond.Advanced || beyond.Reason != impl.ReasonBeyondSend {
		t.Fatalf("pointer beyond nxt = %+v, want invalid beyond-send", beyond)
	}
	if _, ok := g.UrgentPointer("conn-1"); ok {
		t.Fatal("invalid pointer update installed a pointer")
	}
	acked := mustPointer(t, g, "conn-1", 95)
	if !acked.Invalid || acked.Reason != impl.ReasonAcked {
		t.Fatalf("pointer inside acknowledged range = %+v, want invalid acked", acked)
	}
	if verdict := mustPointer(t, g, "conn-1", 108); !verdict.Advanced {
		t.Fatalf("valid pointer verdict = %+v, want advanced", verdict)
	}
	stats, err := g.Stats("conn-1")
	if err != nil {
		t.Fatalf("Stats failed: %v", err)
	}
	if stats.PointerAdvances != 1 {
		t.Fatalf("pointer advances = %d, want only the valid update", stats.PointerAdvances)
	}
}

func TestReceiveDeliversInOrder(t *testing.T) {
	g := newUrgentGuard(impl.UrgentConfig{MaxConnections: 2, MaxOutstanding: 32, MaxReceiveBuffer: 64})
	openUrgent(t, g, "conn-1", 100, 500)

	first := mustReceive(t, g, "conn-1", 500, []byte("abcd"), -1)
	if first.Accepted != 4 || first.Next != 504 || first.OutOfBand || first.Dropped {
		t.Fatalf("first segment verdict = %+v, want four accepted bytes at 504", first)
	}
	if _, err := g.Receive("conn-1", 506, []byte("ef"), -1); !errors.Is(err, impl.ErrSequenceGap) {
		t.Fatalf("gap receive error = %v, want ErrSequenceGap", err)
	}
	second := mustReceive(t, g, "conn-1", 504, []byte("ef"), -1)
	if second.Accepted != 2 || second.Next != 506 {
		t.Fatalf("second segment verdict = %+v, want two accepted bytes at 506", second)
	}
	buffered, err := g.BufferedBytes("conn-1")
	if err != nil {
		t.Fatalf("BufferedBytes failed: %v", err)
	}
	if buffered != 6 {
		t.Fatalf("buffered bytes = %d, want 6", buffered)
	}
}

func TestReceiveUrgentByteLeavesStream(t *testing.T) {
	g := newUrgentGuard(impl.UrgentConfig{MaxConnections: 2, MaxOutstanding: 32, MaxReceiveBuffer: 64})
	openUrgent(t, g, "conn-1", 100, 500)

	verdict := mustReceive(t, g, "conn-1", 500, []byte("abcde"), 2)
	if verdict.Accepted != 4 || verdict.Next != 505 || !verdict.OutOfBand {
		t.Fatalf("urgent segment verdict = %+v, want four normal bytes at 505", verdict)
	}
	buffered, err := g.BufferedBytes("conn-1")
	if err != nil {
		t.Fatalf("BufferedBytes failed: %v", err)
	}
	if buffered != 4 {
		t.Fatalf("buffered bytes = %d, want the urgent byte removed", buffered)
	}
	oob, ok := g.ReadOutOfBand("conn-1")
	if !ok || string(oob.Data) != "c" || oob.Seq != 502 {
		t.Fatalf("out-of-band byte = %+v/%v, want %q at 502", oob, ok, "c")
	}
	if _, ok := g.ReadOutOfBand("conn-1"); ok {
		t.Fatal("the out-of-band slot was read twice")
	}
	next := mustReceive(t, g, "conn-1", 505, []byte("f"), -1)
	if next.Next != 506 {
		t.Fatalf("next segment verdict = %+v, want next 506", next)
	}
	stats, err := g.Stats("conn-1")
	if err != nil {
		t.Fatalf("Stats failed: %v", err)
	}
	if stats.OutOfBandRead != 1 {
		t.Fatalf("out-of-band reads = %d, want 1", stats.OutOfBandRead)
	}
}

func TestOutOfBandSlotKeepsOnlyLatest(t *testing.T) {
	g := newUrgentGuard(impl.UrgentConfig{MaxConnections: 2, MaxOutstanding: 32, MaxReceiveBuffer: 64})
	openUrgent(t, g, "conn-1", 100, 500)

	if verdict := mustReceive(t, g, "conn-1", 500, []byte("a"), 0); !verdict.OutOfBand {
		t.Fatalf("first urgent verdict = %+v, want out-of-band", verdict)
	}
	if verdict := mustReceive(t, g, "conn-1", 501, []byte("b"), 0); !verdict.OutOfBand {
		t.Fatalf("second urgent verdict = %+v, want out-of-band", verdict)
	}
	stats, err := g.Stats("conn-1")
	if err != nil {
		t.Fatalf("Stats failed: %v", err)
	}
	if stats.OutOfBandDropped != 1 {
		t.Fatalf("out-of-band drops = %d, want 1", stats.OutOfBandDropped)
	}
	oob, ok := g.ReadOutOfBand("conn-1")
	if !ok || string(oob.Data) != "b" || oob.Seq != 501 {
		t.Fatalf("out-of-band byte = %+v/%v, want the latest byte at 501", oob, ok)
	}
	if summary := g.Summary(); summary.OutOfBandPending != 0 {
		t.Fatalf("summary = %+v, want an empty out-of-band slot", summary)
	}
}

func TestReceiveRejectsBadUrgentOffsets(t *testing.T) {
	g := newUrgentGuard(impl.UrgentConfig{MaxConnections: 2, MaxOutstanding: 32, MaxReceiveBuffer: 64})
	openUrgent(t, g, "conn-1", 100, 500)

	if _, err := g.Receive("conn-1", 500, []byte("abc"), 3); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("offset at segment end error = %v, want ErrInvalidArgument", err)
	}
	if _, err := g.Receive("conn-1", 500, []byte("abc"), -2); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("negative offset error = %v, want ErrInvalidArgument", err)
	}
	if _, err := g.Receive("conn-1", 500, nil, -1); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty segment error = %v, want ErrInvalidArgument", err)
	}
	buffered, err := g.BufferedBytes("conn-1")
	if err != nil {
		t.Fatalf("BufferedBytes failed: %v", err)
	}
	if buffered != 0 {
		t.Fatalf("buffered bytes after rejected segments = %d, want 0", buffered)
	}
}

func TestReceiveBudgetDropsSegmentAndMarksHole(t *testing.T) {
	g := newUrgentGuard(impl.UrgentConfig{MaxConnections: 2, MaxOutstanding: 32, MaxReceiveBuffer: 4})
	openUrgent(t, g, "conn-1", 100, 500)
	mustReceive(t, g, "conn-1", 500, []byte("abcd"), -1)

	verdict, err := g.Receive("conn-1", 504, []byte("efg"), 1)
	if !errors.Is(err, impl.ErrReceiveBudget) {
		t.Fatalf("over-budget receive error = %v, want ErrReceiveBudget", err)
	}
	if !verdict.Dropped || !verdict.Hole || verdict.Next != 507 {
		t.Fatalf("over-budget verdict = %+v, want a dropped segment next at 507", verdict)
	}
	holes := g.Holes("conn-1")
	if len(holes) != 1 || holes[0].Seq != 504 || holes[0].Length != 3 || holes[0].Reason != impl.ReasonRecvBuffer {
		t.Fatalf("holes = %+v, want one hole at 504 covering three bytes", holes)
	}
	stats, err := g.Stats("conn-1")
	if err != nil {
		t.Fatalf("Stats failed: %v", err)
	}
	if stats.Holes != 1 || stats.OutOfBandDropped != 1 {
		t.Fatalf("stats after budget drop = %+v, want one hole and one out-of-band drop", stats)
	}
	buffered, err := g.BufferedBytes("conn-1")
	if err != nil {
		t.Fatalf("BufferedBytes failed: %v", err)
	}
	if buffered != 4 {
		t.Fatalf("buffered bytes after budget drop = %d, want 4", buffered)
	}
}

func TestStatsReportsConnectionCounters(t *testing.T) {
	g := newUrgentGuard(impl.UrgentConfig{MaxConnections: 2, MaxOutstanding: 32, MaxReceiveBuffer: 64})
	openUrgent(t, g, "conn-1", 100, 500)
	sendBytes(t, g, "conn-1", 100, 10)
	if err := g.Ack("conn-1", 104); err != nil {
		t.Fatalf("Ack failed: %v", err)
	}
	mustPointer(t, g, "conn-1", 106)
	mustPointer(t, g, "conn-1", 107)
	mustReceive(t, g, "conn-1", 500, []byte("hi"), 1)
	oob, ok := g.ReadOutOfBand("conn-1")
	if !ok || string(oob.Data) != "i" {
		t.Fatalf("out-of-band byte = %+v/%v, want %q", oob, ok, "i")
	}

	stats, err := g.Stats("conn-1")
	if err != nil {
		t.Fatalf("Stats failed: %v", err)
	}
	if stats.Sent != 10 || stats.Acked != 4 || stats.PointerAdvances != 2 {
		t.Fatalf("stats = %+v, want sent=10 acked=4 advances=2", stats)
	}
	if stats.OutOfBandRead != 1 || stats.OutOfBandDropped != 0 || stats.Holes != 0 {
		t.Fatalf("out-of-band stats = %+v, want one read and no drops", stats)
	}
	if summary := g.Summary(); summary.Connections != 1 || summary.OutOfBandPending != 0 {
		t.Fatalf("summary = %+v, want one connection and an empty slot", summary)
	}
}

func TestSnapshotRestorePreservesState(t *testing.T) {
	cfg := impl.UrgentConfig{MaxConnections: 4, MaxOutstanding: 32, MaxReceiveBuffer: 64}
	g := newUrgentGuard(cfg)
	openUrgent(t, g, "conn-1", 100, 500)
	sendBytes(t, g, "conn-1", 100, 10)
	mustPointer(t, g, "conn-1", 106)
	mustReceive(t, g, "conn-1", 500, []byte("xy"), 1)

	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newUrgentGuard(cfg)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	state, err := restored.SendState("conn-1")
	if err != nil {
		t.Fatalf("restored SendState failed: %v", err)
	}
	if state.SndUna != 100 || state.SndNxt != 110 || state.UrgentPointer != 106 || !state.HasUrgent {
		t.Fatalf("restored send state = %+v, want the pointer at 106", state)
	}
	buffered, err := restored.BufferedBytes("conn-1")
	if err != nil {
		t.Fatalf("restored BufferedBytes failed: %v", err)
	}
	if buffered != 1 {
		t.Fatalf("restored buffered bytes = %d, want 1", buffered)
	}
	oob, ok := restored.ReadOutOfBand("conn-1")
	if !ok || string(oob.Data) != "y" || oob.Seq != 501 {
		t.Fatalf("restored out-of-band byte = %+v/%v, want %q at 501", oob, ok, "y")
	}
	if verdict := mustPointer(t, restored, "conn-1", 104); !verdict.Ignored {
		t.Fatalf("stale pointer after restore = %+v, want ignored", verdict)
	}
	if verdict := mustPointer(t, restored, "conn-1", 109); !verdict.Advanced {
		t.Fatalf("forward pointer after restore = %+v, want advanced", verdict)
	}
}

func TestRestoreRejectsMalformedPayload(t *testing.T) {
	cfg := impl.UrgentConfig{MaxConnections: 4, MaxOutstanding: 32, MaxReceiveBuffer: 64}
	g := newUrgentGuard(cfg)
	openUrgent(t, g, "conn-1", 100, 500)
	sendBytes(t, g, "conn-1", 100, 10)
	mustPointer(t, g, "conn-1", 105)
	mustReceive(t, g, "conn-1", 500, []byte("ab"), 0)

	if err := g.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := g.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	pointer, ok := g.UrgentPointer("conn-1")
	if !ok || pointer != 105 {
		t.Fatalf("pointer after rejected restore = %d/%v, want 105/true", pointer, ok)
	}
	buffered, err := g.BufferedBytes("conn-1")
	if err != nil {
		t.Fatalf("BufferedBytes failed: %v", err)
	}
	if buffered != 1 {
		t.Fatalf("buffered bytes after rejected restore = %d, want 1", buffered)
	}
	stats, err := g.Stats("conn-1")
	if err != nil {
		t.Fatalf("Stats failed: %v", err)
	}
	if stats.PointerAdvances != 1 || stats.Sent != 10 {
		t.Fatalf("stats after rejected restore = %+v, want sent=10 advances=1", stats)
	}
}

func TestConcurrentAckIsIdempotent(t *testing.T) {
	g := newUrgentGuard(impl.UrgentConfig{MaxConnections: 2, MaxOutstanding: 32, MaxReceiveBuffer: 64})
	openUrgent(t, g, "conn-1", 100, 500)
	sendBytes(t, g, "conn-1", 100, 10)

	const workers = 32
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- g.Ack("conn-1", 104)
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent ack error = %v, want nil", err)
		}
	}
	state, err := g.SendState("conn-1")
	if err != nil {
		t.Fatalf("SendState failed: %v", err)
	}
	if state.SndUna != 104 {
		t.Fatalf("una after concurrent acks = %d, want 104", state.SndUna)
	}
	stats, err := g.Stats("conn-1")
	if err != nil {
		t.Fatalf("Stats failed: %v", err)
	}
	if stats.Acked != 4 {
		t.Fatalf("acked bytes after concurrent acks = %d, want 4", stats.Acked)
	}
}
