package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch66-go-game-dev-16"
)

func newDeltaReplicator(budget int) *impl.FieldDeltaReplicator {
	return impl.NewFieldDeltaReplicator(impl.DeltaConfig{
		FrameBudget:        budget,
		EntityCost:         1,
		FieldCost:          1,
		MaxFieldsPerEntity: 3,
	})
}

func mustRegisterDelta(t *testing.T, r *impl.FieldDeltaReplicator, entityID string, priority int, fields ...string) {
	t.Helper()
	if err := r.RegisterEntity(entityID, priority, fields); err != nil {
		t.Fatalf("RegisterEntity(%q) failed: %v", entityID, err)
	}
}

func mustWriteDelta(t *testing.T, r *impl.FieldDeltaReplicator, entityID, fieldID string, value int64) {
	t.Helper()
	if err := r.Write(entityID, fieldID, value); err != nil {
		t.Fatalf("Write(%q, %q, %d) failed: %v", entityID, fieldID, value, err)
	}
}

func mustPackDelta(t *testing.T, r *impl.FieldDeltaReplicator, frame uint64) impl.DeltaFrame {
	t.Helper()
	out, err := r.PackFrame(frame)
	if err != nil {
		t.Fatalf("PackFrame(%d) failed: %v", frame, err)
	}
	return out
}

func mustPendingDelta(t *testing.T, r *impl.FieldDeltaReplicator, entityID string) []impl.FieldValue {
	t.Helper()
	fields, err := r.PendingFields(entityID)
	if err != nil {
		t.Fatalf("PendingFields(%q) failed: %v", entityID, err)
	}
	return fields
}

func TestRegisterEntityValidatesAndRejectsDuplicates(t *testing.T) {
	r := newDeltaReplicator(8)
	if err := r.RegisterEntity("", 1, []string{"a"}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank entity error = %v, want ErrInvalidRequest", err)
	}
	if err := r.RegisterEntity("ent", 1, nil); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty field list error = %v, want ErrInvalidRequest", err)
	}
	if err := r.RegisterEntity("ent", 1, []string{"a", "a"}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("duplicate field error = %v, want ErrInvalidRequest", err)
	}
	mustRegisterDelta(t, r, "ent", 1, "a", "b")
	if err := r.RegisterEntity("ent", 2, []string{"c"}); !errors.Is(err, impl.ErrEntityExists) {
		t.Fatalf("second registration error = %v, want ErrEntityExists", err)
	}
	if err := r.RegisterEntity("wide", 1, []string{"a", "b", "c", "d"}); !errors.Is(err, impl.ErrFieldBudget) {
		t.Fatalf("wide entity error = %v, want ErrFieldBudget", err)
	}
	if stats := r.Stats(); stats.Entities != 1 || stats.Fields != 2 {
		t.Fatalf("stats after rejected registrations = %+v, want one entity with two fields", stats)
	}
}

func TestPendingFieldsKeepRegistrationOrder(t *testing.T) {
	r := newDeltaReplicator(8)
	mustRegisterDelta(t, r, "ent", 1, "c", "a", "b")
	mustWriteDelta(t, r, "ent", "b", 2)
	mustWriteDelta(t, r, "ent", "c", 3)
	mustWriteDelta(t, r, "ent", "a", 1)
	fields := mustPendingDelta(t, r, "ent")
	if len(fields) != 3 {
		t.Fatalf("pending fields = %+v, want three fields", fields)
	}
	want := []string{"c", "a", "b"}
	for i, fieldID := range want {
		if fields[i].FieldID != fieldID {
			t.Fatalf("pending field %d = %q, want %q", i, fields[i].FieldID, fieldID)
		}
	}
	if fields[0].Value != 3 || fields[1].Value != 1 || fields[2].Value != 2 {
		t.Fatalf("pending values = %+v, want c=3 a=1 b=2", fields)
	}
}

func TestRepeatedWritesKeepFinalValue(t *testing.T) {
	r := newDeltaReplicator(8)
	mustRegisterDelta(t, r, "ent", 1, "hp", "pos")
	mustWriteDelta(t, r, "ent", "hp", 100)
	mustWriteDelta(t, r, "ent", "hp", 80)
	mustWriteDelta(t, r, "ent", "hp", 55)
	fields := mustPendingDelta(t, r, "ent")
	if len(fields) != 1 {
		t.Fatalf("pending fields = %+v, want one merged field", fields)
	}
	if fields[0].FieldID != "hp" || fields[0].Value != 55 {
		t.Fatalf("merged field = %+v, want hp=55", fields[0])
	}
	if stats := r.Stats(); stats.Pending != 1 || stats.Fields != 2 {
		t.Fatalf("stats after repeated writes = %+v, want one pending of two fields", stats)
	}
}

func TestWriteRejectsUnknownEntityAndField(t *testing.T) {
	r := newDeltaReplicator(8)
	if err := r.Write("", "hp", 1); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank entity write error = %v, want ErrInvalidRequest", err)
	}
	if err := r.Write("ent", " ", 1); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank field write error = %v, want ErrInvalidRequest", err)
	}
	if err := r.Write("ghost", "hp", 1); !errors.Is(err, impl.ErrEntityUnknown) {
		t.Fatalf("unknown entity write error = %v, want ErrEntityUnknown", err)
	}
	mustRegisterDelta(t, r, "ent", 1, "hp")
	if err := r.Write("ent", "mp", 1); !errors.Is(err, impl.ErrFieldUnknown) {
		t.Fatalf("unknown field write error = %v, want ErrFieldUnknown", err)
	}
	if stats := r.Stats(); stats.Pending != 0 {
		t.Fatalf("pending after rejected writes = %d, want 0", stats.Pending)
	}
}

func TestPackFrameSendsOnlyChangedFields(t *testing.T) {
	r := newDeltaReplicator(16)
	mustRegisterDelta(t, r, "ent", 1, "a", "b")
	mustWriteDelta(t, r, "ent", "b", 9)
	frame := mustPackDelta(t, r, 1)
	if len(frame.Entries) != 1 || frame.Entries[0].EntityID != "ent" {
		t.Fatalf("frame entries = %+v, want one ent entry", frame.Entries)
	}
	fields := frame.Entries[0].Fields
	if len(fields) != 1 || fields[0].FieldID != "b" || fields[0].Value != 9 {
		t.Fatalf("frame fields = %+v, want only b=9", fields)
	}
	if frame.Bytes != 2 {
		t.Fatalf("frame bytes = %d, want 2", frame.Bytes)
	}
	if frame.Frame != 1 {
		t.Fatalf("frame number = %d, want 1", frame.Frame)
	}
}

func TestPackFrameOrdersEntitiesByPriority(t *testing.T) {
	r := newDeltaReplicator(32)
	mustRegisterDelta(t, r, "ent-low", 9, "x")
	mustRegisterDelta(t, r, "ent-high", 1, "x")
	mustRegisterDelta(t, r, "ent-mid", 5, "x")
	mustWriteDelta(t, r, "ent-low", "x", 1)
	mustWriteDelta(t, r, "ent-high", "x", 2)
	mustWriteDelta(t, r, "ent-mid", "x", 3)
	frame := mustPackDelta(t, r, 1)
	if len(frame.Entries) != 3 {
		t.Fatalf("frame entries = %+v, want three entities", frame.Entries)
	}
	want := []string{"ent-high", "ent-mid", "ent-low"}
	for i, entityID := range want {
		if frame.Entries[i].EntityID != entityID {
			t.Fatalf("entry %d = %q, want %q", i, frame.Entries[i].EntityID, entityID)
		}
	}
}

func TestPackFrameKeepsFieldOrder(t *testing.T) {
	r := newDeltaReplicator(32)
	mustRegisterDelta(t, r, "ent", 1, "a", "b", "c")
	mustWriteDelta(t, r, "ent", "c", 3)
	mustWriteDelta(t, r, "ent", "a", 1)
	frame := mustPackDelta(t, r, 1)
	if len(frame.Entries) != 1 {
		t.Fatalf("frame entries = %+v, want one entity", frame.Entries)
	}
	fields := frame.Entries[0].Fields
	if len(fields) != 2 || fields[0].FieldID != "a" || fields[1].FieldID != "c" {
		t.Fatalf("frame fields = %+v, want a then c", fields)
	}
}

func TestPackFrameHonoursByteBudget(t *testing.T) {
	r := newDeltaReplicator(2)
	mustRegisterDelta(t, r, "ent-a", 1, "x")
	mustRegisterDelta(t, r, "ent-b", 2, "y")
	mustWriteDelta(t, r, "ent-a", "x", 7)
	mustWriteDelta(t, r, "ent-b", "y", 8)
	frame := mustPackDelta(t, r, 1)
	if len(frame.Entries) != 1 || frame.Entries[0].EntityID != "ent-a" {
		t.Fatalf("frame entries = %+v, want only ent-a", frame.Entries)
	}
	if frame.Bytes != 2 {
		t.Fatalf("frame bytes = %d, want 2", frame.Bytes)
	}
	if frame.Skipped != 1 {
		t.Fatalf("skipped entities = %d, want 1", frame.Skipped)
	}
}

func TestPackFrameRequiresIncreasingFrames(t *testing.T) {
	r := newDeltaReplicator(8)
	mustRegisterDelta(t, r, "ent", 1, "a")
	mustWriteDelta(t, r, "ent", "a", 1)
	mustPackDelta(t, r, 5)
	if _, err := r.PackFrame(5); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("repeated frame error = %v, want ErrFrameOrder", err)
	}
	if _, err := r.PackFrame(4); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("older frame error = %v, want ErrFrameOrder", err)
	}
	if stats := r.Stats(); stats.Frames != 1 {
		t.Fatalf("frames = %d, want 1", stats.Frames)
	}
	mustWriteDelta(t, r, "ent", "a", 2)
	mustPackDelta(t, r, 6)
}

func TestAcknowledgeClearsConfirmedFieldsAndValidates(t *testing.T) {
	r := newDeltaReplicator(16)
	mustRegisterDelta(t, r, "ent", 1, "a", "b")
	mustWriteDelta(t, r, "ent", "a", 1)
	mustWriteDelta(t, r, "ent", "b", 2)
	mustPackDelta(t, r, 1)
	mustWriteDelta(t, r, "ent", "b", 3)
	if err := r.Acknowledge("ent", 1); err != nil {
		t.Fatalf("Acknowledge failed: %v", err)
	}
	fields := mustPendingDelta(t, r, "ent")
	if len(fields) != 1 || fields[0].FieldID != "b" || fields[0].Value != 3 {
		t.Fatalf("pending after acknowledgement = %+v, want only b=3", fields)
	}
	if err := r.Acknowledge("ent", 9); !errors.Is(err, impl.ErrAckUnknown) {
		t.Fatalf("future baseline error = %v, want ErrAckUnknown", err)
	}
	if err := r.Acknowledge("ghost", 1); !errors.Is(err, impl.ErrEntityUnknown) {
		t.Fatalf("unknown entity ack error = %v, want ErrEntityUnknown", err)
	}
	if stats := r.Stats(); stats.Pending != 1 || stats.AwaitingAck != 1 {
		t.Fatalf("stats after acknowledgement = %+v, want one pending and one awaiting", stats)
	}
}

func TestDestroyEntityDropsRegistration(t *testing.T) {
	r := newDeltaReplicator(8)
	mustRegisterDelta(t, r, "ent", 1, "a")
	mustWriteDelta(t, r, "ent", "a", 1)
	if err := r.DestroyEntity("ent"); err != nil {
		t.Fatalf("DestroyEntity failed: %v", err)
	}
	if err := r.DestroyEntity("ent"); !errors.Is(err, impl.ErrEntityUnknown) {
		t.Fatalf("second destroy error = %v, want ErrEntityUnknown", err)
	}
	if err := r.Write("ent", "a", 2); !errors.Is(err, impl.ErrEntityUnknown) {
		t.Fatalf("write after destroy error = %v, want ErrEntityUnknown", err)
	}
	if _, err := r.PendingFields("ent"); !errors.Is(err, impl.ErrEntityUnknown) {
		t.Fatalf("pending after destroy error = %v, want ErrEntityUnknown", err)
	}
	if stats := r.Stats(); stats.Entities != 0 || stats.Destroyed != 1 {
		t.Fatalf("stats after destroy = %+v, want no entities and one destroyed", stats)
	}
}

func TestStatsTrackPendingAndAckedFields(t *testing.T) {
	r := newDeltaReplicator(16)
	mustRegisterDelta(t, r, "ent", 1, "a", "b", "c")
	mustWriteDelta(t, r, "ent", "a", 1)
	mustWriteDelta(t, r, "ent", "b", 2)
	stats := r.Stats()
	if stats.Entities != 1 || stats.Fields != 3 || stats.Pending != 2 || stats.AwaitingAck != 0 {
		t.Fatalf("initial stats = %+v, want one entity, three fields, two pending", stats)
	}
	frame := mustPackDelta(t, r, 1)
	stats = r.Stats()
	if stats.Pending != 2 || stats.AwaitingAck != 2 {
		t.Fatalf("stats after pack = %+v, want two pending and two awaiting", stats)
	}
	if stats.BytesPacked != frame.Bytes || stats.Frames != 1 {
		t.Fatalf("pack accounting = %+v, want %d bytes and one frame", stats, frame.Bytes)
	}
	if err := r.Acknowledge("ent", 1); err != nil {
		t.Fatalf("Acknowledge failed: %v", err)
	}
	stats = r.Stats()
	if stats.Pending != 0 || stats.AwaitingAck != 0 {
		t.Fatalf("stats after ack = %+v, want no pending fields", stats)
	}
}

func TestSnapshotRestorePreservesDeltaState(t *testing.T) {
	r := newDeltaReplicator(16)
	mustRegisterDelta(t, r, "ent", 3, "a", "b")
	mustWriteDelta(t, r, "ent", "a", 7)
	mustPackDelta(t, r, 1)
	mustWriteDelta(t, r, "ent", "b", 8)
	data, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newDeltaReplicator(16)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	fields := mustPendingDelta(t, restored, "ent")
	if len(fields) != 2 || fields[0].FieldID != "a" || fields[1].FieldID != "b" {
		t.Fatalf("restored pending fields = %+v, want a then b", fields)
	}
	if restored.Stats() != r.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), r.Stats())
	}
	if _, err := restored.PackFrame(1); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("restored frame order error = %v, want ErrFrameOrder", err)
	}
	mustPackDelta(t, restored, 2)
	if restored.Config() != r.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), r.Config())
	}
}

func TestRestoreRejectsMalformedPayload(t *testing.T) {
	r := newDeltaReplicator(8)
	mustRegisterDelta(t, r, "ent", 1, "a")
	mustWriteDelta(t, r, "ent", "a", 4)
	if err := r.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := r.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	fields := mustPendingDelta(t, r, "ent")
	if len(fields) != 1 || fields[0].Value != 4 {
		t.Fatalf("pending after bad restore = %+v, want a=4", fields)
	}
	mustWriteDelta(t, r, "ent", "a", 5)
	if fields := mustPendingDelta(t, r, "ent"); fields[0].Value != 5 {
		t.Fatalf("pending after write = %+v, want a=5", fields)
	}
}

func TestConcurrentWritesKeepWholeValue(t *testing.T) {
	r := newDeltaReplicator(16)
	mustRegisterDelta(t, r, "ent", 1, "a")
	const workers = 32
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(value int64) {
			defer wg.Done()
			errs <- r.Write("ent", "a", value)
		}(int64(i + 1))
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent write error = %v, want nil", err)
		}
	}
	fields := mustPendingDelta(t, r, "ent")
	if len(fields) != 1 {
		t.Fatalf("pending fields = %+v, want exactly one merged field", fields)
	}
	if fields[0].Value < 1 || fields[0].Value > workers {
		t.Fatalf("merged value = %d, want one of the written values", fields[0].Value)
	}
}
