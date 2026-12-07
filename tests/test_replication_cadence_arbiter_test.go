package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch66-go-game-dev-15"
)

func newArbiter(maxPerFrame int) *impl.ReplicationCadenceArbiter {
	return impl.NewReplicationCadenceArbiter(impl.CadenceConfig{
		MaxPerFrame: maxPerFrame,
		MinInterval: 2,
		MaxInterval: 16,
		TierCount:   2,
	})
}

func mustClass(t *testing.T, a *impl.ReplicationCadenceArbiter, classID string, interval, priority int) {
	t.Helper()
	if err := a.RegisterClass(impl.ClassSpec{ClassID: classID, Interval: interval, Priority: priority}); err != nil {
		t.Fatalf("RegisterClass(%q) failed: %v", classID, err)
	}
}

func mustEntity(t *testing.T, a *impl.ReplicationCadenceArbiter, entityID, classID string, frame int) {
	t.Helper()
	if err := a.RegisterEntity(impl.EntitySpec{EntityID: entityID, ClassID: classID}, frame); err != nil {
		t.Fatalf("RegisterEntity(%q) failed: %v", entityID, err)
	}
}

func mustNextDue(t *testing.T, a *impl.ReplicationCadenceArbiter, entityID string) int {
	t.Helper()
	frame, err := a.NextDue(entityID)
	if err != nil {
		t.Fatalf("NextDue(%q) failed: %v", entityID, err)
	}
	return frame
}

func TestCadenceConfigValidation(t *testing.T) {
	badConfigs := []impl.CadenceConfig{
		{MaxPerFrame: 0, MinInterval: 2, MaxInterval: 16, TierCount: 2},
		{MaxPerFrame: 4, MinInterval: 0, MaxInterval: 16, TierCount: 2},
		{MaxPerFrame: 4, MinInterval: 16, MaxInterval: 2, TierCount: 2},
		{MaxPerFrame: 4, MinInterval: 2, MaxInterval: 16, TierCount: 0},
	}
	for i, cfg := range badConfigs {
		a := impl.NewReplicationCadenceArbiter(cfg)
		if err := a.RegisterClass(impl.ClassSpec{ClassID: "class-a", Interval: 8, Priority: 1}); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("config case %d error = %v, want ErrInvalidConfig", i, err)
		}
	}
	good := newArbiter(4)
	if cfg := good.Config(); cfg.MaxPerFrame != 4 || cfg.MinInterval != 2 || cfg.MaxInterval != 16 || cfg.TierCount != 2 {
		t.Fatalf("Config = %+v, want the constructor bounds", cfg)
	}
}

func TestRegisterClassValidation(t *testing.T) {
	a := newArbiter(4)
	if err := a.RegisterClass(impl.ClassSpec{ClassID: "", Interval: 8, Priority: 1}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank class error = %v, want ErrInvalidRequest", err)
	}
	if err := a.RegisterClass(impl.ClassSpec{ClassID: "class-low", Interval: 1, Priority: 1}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("short interval error = %v, want ErrInvalidRequest", err)
	}
	if err := a.RegisterClass(impl.ClassSpec{ClassID: "class-high", Interval: 17, Priority: 1}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("long interval error = %v, want ErrInvalidRequest", err)
	}
	if err := a.RegisterClass(impl.ClassSpec{ClassID: "class-neg", Interval: 8, Priority: -1}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative priority error = %v, want ErrInvalidRequest", err)
	}
	mustClass(t, a, "class-a", 8, 1)
	if err := a.RegisterClass(impl.ClassSpec{ClassID: "class-a", Interval: 8, Priority: 2}); !errors.Is(err, impl.ErrClassExists) {
		t.Fatalf("duplicate class error = %v, want ErrClassExists", err)
	}
}

func TestRegisterEntityValidation(t *testing.T) {
	a := newArbiter(4)
	mustClass(t, a, "class-a", 8, 1)
	if err := a.RegisterEntity(impl.EntitySpec{EntityID: "entity-a", ClassID: "class-ghost"}, 0); !errors.Is(err, impl.ErrClassNotFound) {
		t.Fatalf("unknown class error = %v, want ErrClassNotFound", err)
	}
	if err := a.RegisterEntity(impl.EntitySpec{EntityID: "", ClassID: "class-a"}, 0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank entity error = %v, want ErrInvalidRequest", err)
	}
	if err := a.RegisterEntity(impl.EntitySpec{EntityID: "entity-a", ClassID: "class-a"}, -1); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative frame error = %v, want ErrInvalidRequest", err)
	}
	mustEntity(t, a, "entity-a", "class-a", 0)
	if err := a.RegisterEntity(impl.EntitySpec{EntityID: "entity-a", ClassID: "class-a"}, 1); !errors.Is(err, impl.ErrEntityExists) {
		t.Fatalf("duplicate entity error = %v, want ErrEntityExists", err)
	}
}

func TestPhaseAndNextDueAlignment(t *testing.T) {
	a := newArbiter(4)
	mustClass(t, a, "class-a", 8, 1)
	mustEntity(t, a, "entity-a", "class-a", 20)
	phase, err := a.PhaseOf("entity-a")
	if err != nil {
		t.Fatalf("PhaseOf failed: %v", err)
	}
	if phase < 0 || phase >= 8 {
		t.Fatalf("phase = %d, want a value in [0, 8)", phase)
	}
	due := mustNextDue(t, a, "entity-a")
	if due < 20 {
		t.Fatalf("next due = %d, want a frame at or after registration", due)
	}
	if due%8 != phase {
		t.Fatalf("next due %d is not aligned with phase %d", due, phase)
	}
	if _, err := a.PhaseOf("entity-ghost"); !errors.Is(err, impl.ErrEntityNotFound) {
		t.Fatalf("unknown phase error = %v, want ErrEntityNotFound", err)
	}
	if _, err := a.NextDue("entity-ghost"); !errors.Is(err, impl.ErrEntityNotFound) {
		t.Fatalf("unknown due error = %v, want ErrEntityNotFound", err)
	}
}

func TestTickBeforeDueIsEmpty(t *testing.T) {
	a := newArbiter(4)
	mustClass(t, a, "class-a", 8, 1)
	mustEntity(t, a, "entity-a", "class-a", 5)
	due := mustNextDue(t, a, "entity-a")
	batch, err := a.Tick(due - 1)
	if err != nil {
		t.Fatalf("Tick(%d) failed: %v", due-1, err)
	}
	if len(batch.Sent) != 0 || len(batch.Deferred) != 0 {
		t.Fatalf("early tick = %+v, want an empty batch", batch)
	}
	if stats := a.Stats(); stats.Ticks != 1 {
		t.Fatalf("ticks = %d, want 1", stats.Ticks)
	}
}

func TestTickSendsDueEntity(t *testing.T) {
	a := newArbiter(4)
	mustClass(t, a, "class-a", 8, 1)
	mustEntity(t, a, "entity-a", "class-a", 0)
	due := mustNextDue(t, a, "entity-a")
	batch, err := a.Tick(due)
	if err != nil {
		t.Fatalf("Tick(%d) failed: %v", due, err)
	}
	if len(batch.Sent) != 1 {
		t.Fatalf("sent = %d, want 1", len(batch.Sent))
	}
	item := batch.Sent[0]
	if item.EntityID != "entity-a" || item.ClassID != "class-a" || item.Frame != due || item.Immediate {
		t.Fatalf("sent item = %+v, want entity-a on its due frame", item)
	}
	if next := mustNextDue(t, a, "entity-a"); next <= due {
		t.Fatalf("next due = %d, want a frame after %d", next, due)
	}
	if stats := a.Stats(); stats.Sent != 1 {
		t.Fatalf("sent count = %d, want 1", stats.Sent)
	}
}

func TestTickOrdersByPriorityThenID(t *testing.T) {
	a := newArbiter(8)
	mustClass(t, a, "class-high", 8, 10)
	mustClass(t, a, "class-low", 8, 5)
	mustEntity(t, a, "entity-z", "class-high", 0)
	mustEntity(t, a, "entity-a", "class-high", 0)
	mustEntity(t, a, "entity-m", "class-low", 0)
	due := 0
	for _, id := range []string{"entity-z", "entity-a", "entity-m"} {
		if next := mustNextDue(t, a, id); next > due {
			due = next
		}
	}
	batch, err := a.Tick(due)
	if err != nil {
		t.Fatalf("Tick(%d) failed: %v", due, err)
	}
	if len(batch.Sent) != 3 {
		t.Fatalf("sent = %d, want 3", len(batch.Sent))
	}
	want := []string{"entity-a", "entity-z", "entity-m"}
	for i, id := range want {
		if batch.Sent[i].EntityID != id {
			t.Fatalf("sent order = %+v, want %v", batch.Sent, want)
		}
	}
}

func TestBandwidthBudgetDefersExcess(t *testing.T) {
	a := newArbiter(1)
	mustClass(t, a, "class-a", 8, 1)
	mustEntity(t, a, "entity-a", "class-a", 0)
	mustEntity(t, a, "entity-b", "class-a", 0)
	mustEntity(t, a, "entity-c", "class-a", 0)
	due := 0
	for _, id := range []string{"entity-a", "entity-b", "entity-c"} {
		if next := mustNextDue(t, a, id); next > due {
			due = next
		}
	}
	batch, err := a.Tick(due)
	if err != nil {
		t.Fatalf("Tick(%d) failed: %v", due, err)
	}
	if len(batch.Sent) != 1 || len(batch.Deferred) != 2 {
		t.Fatalf("budget batch = %+v, want one sent and two deferred", batch)
	}
	if len(batch.Downgraded) != 1 || batch.Downgraded[0] != "class-a" {
		t.Fatalf("downgraded = %v, want [class-a]", batch.Downgraded)
	}
	stats := a.Stats()
	if stats.Sent != 1 || stats.Deferred != 2 || stats.Downgrades == 0 {
		t.Fatalf("stats = %+v, want one sent, two deferred and a downgrade", stats)
	}
}

func TestSentEntityNotResentSameFrame(t *testing.T) {
	a := newArbiter(4)
	mustClass(t, a, "class-a", 8, 1)
	mustEntity(t, a, "entity-a", "class-a", 0)
	due := mustNextDue(t, a, "entity-a")
	if _, err := a.Tick(due); err != nil {
		t.Fatalf("first Tick failed: %v", err)
	}
	batch, err := a.Tick(due)
	if err != nil {
		t.Fatalf("second Tick failed: %v", err)
	}
	if len(batch.Sent) != 0 {
		t.Fatalf("second tick sent = %+v, want nothing", batch.Sent)
	}
}

func TestKeyEventSendsImmediately(t *testing.T) {
	a := newArbiter(4)
	mustClass(t, a, "class-a", 8, 1)
	mustEntity(t, a, "entity-a", "class-a", 0)
	item, err := a.KeyEvent("entity-a", 10)
	if err != nil {
		t.Fatalf("KeyEvent failed: %v", err)
	}
	if item.EntityID != "entity-a" || item.ClassID != "class-a" || item.Frame != 10 || !item.Immediate {
		t.Fatalf("key event item = %+v, want an immediate entity-a send on frame 10", item)
	}
	if stats := a.Stats(); stats.Immediate != 1 {
		t.Fatalf("immediate count = %d, want 1", stats.Immediate)
	}
	if _, err := a.KeyEvent("entity-ghost", 11); !errors.Is(err, impl.ErrEntityNotFound) {
		t.Fatalf("unknown key event error = %v, want ErrEntityNotFound", err)
	}
}

func TestSwitchClassValidation(t *testing.T) {
	a := newArbiter(4)
	mustClass(t, a, "class-a", 8, 1)
	mustClass(t, a, "class-b", 4, 2)
	mustEntity(t, a, "entity-a", "class-a", 0)
	if err := a.SwitchClass("entity-ghost", "class-b", 1); !errors.Is(err, impl.ErrEntityNotFound) {
		t.Fatalf("unknown entity switch error = %v, want ErrEntityNotFound", err)
	}
	if err := a.SwitchClass("entity-a", "class-ghost", 1); !errors.Is(err, impl.ErrClassNotFound) {
		t.Fatalf("unknown class switch error = %v, want ErrClassNotFound", err)
	}
	if err := a.SwitchClass("entity-a", "class-a", 1); err != nil {
		t.Fatalf("same class switch failed: %v", err)
	}
	if err := a.SwitchClass("entity-a", "class-b", 2); err != nil {
		t.Fatalf("class switch failed: %v", err)
	}
}

func TestTickRejectsBackwardFrame(t *testing.T) {
	a := newArbiter(4)
	mustClass(t, a, "class-a", 8, 1)
	mustEntity(t, a, "entity-a", "class-a", 0)
	if _, err := a.Tick(-1); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative frame error = %v, want ErrInvalidRequest", err)
	}
	if _, err := a.Tick(10); err != nil {
		t.Fatalf("Tick(10) failed: %v", err)
	}
	if _, err := a.Tick(9); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("backward frame error = %v, want ErrFrameOrder", err)
	}
}

func TestStatsCounters(t *testing.T) {
	a := newArbiter(4)
	mustClass(t, a, "class-a", 8, 1)
	mustEntity(t, a, "entity-a", "class-a", 0)
	mustEntity(t, a, "entity-b", "class-a", 0)
	due := 0
	for _, id := range []string{"entity-a", "entity-b"} {
		if next := mustNextDue(t, a, id); next > due {
			due = next
		}
	}
	if _, err := a.Tick(due); err != nil {
		t.Fatalf("Tick failed: %v", err)
	}
	if _, err := a.KeyEvent("entity-a", due+1); err != nil {
		t.Fatalf("KeyEvent failed: %v", err)
	}
	if err := a.RegisterClass(impl.ClassSpec{}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("invalid class error = %v, want ErrInvalidRequest", err)
	}
	stats := a.Stats()
	if stats.Ticks != 1 || stats.Sent != 2 || stats.Immediate != 1 || stats.Deferred != 0 || stats.Rejected == 0 {
		t.Fatalf("stats = %+v, want one tick, two sent, one immediate and a rejection", stats)
	}
}

func TestConcurrentTickNoDoubleSend(t *testing.T) {
	a := newArbiter(10)
	mustClass(t, a, "class-a", 8, 1)
	const entities = 10
	due := 0
	for i := 0; i < entities; i++ {
		id := "entity-" + string(rune('a'+i))
		mustEntity(t, a, id, "class-a", 0)
		if next := mustNextDue(t, a, id); next > due {
			due = next
		}
	}
	const workers = 8
	var wg sync.WaitGroup
	sent := make(chan impl.SyncItem, entities)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			batch, err := a.Tick(due)
			if err != nil {
				errs <- err
				return
			}
			for _, item := range batch.Sent {
				sent <- item
			}
		}()
	}
	wg.Wait()
	close(sent)
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent tick error = %v, want nil", err)
	}
	seen := make(map[string]bool)
	for item := range sent {
		if seen[item.EntityID] {
			t.Fatalf("entity %q was sent twice", item.EntityID)
		}
		seen[item.EntityID] = true
	}
	if len(seen) != entities {
		t.Fatalf("sent entities = %d, want %d", len(seen), entities)
	}
	if stats := a.Stats(); stats.Sent != entities {
		t.Fatalf("sent count = %d, want %d", stats.Sent, entities)
	}
}

func TestSnapshotRestorePreservesArbiter(t *testing.T) {
	a := newArbiter(4)
	mustClass(t, a, "class-a", 8, 1)
	mustEntity(t, a, "entity-a", "class-a", 0)
	due := mustNextDue(t, a, "entity-a")
	if _, err := a.Tick(due); err != nil {
		t.Fatalf("Tick failed: %v", err)
	}
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newArbiter(4)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if next := mustNextDue(t, restored, "entity-a"); next != mustNextDue(t, a, "entity-a") {
		t.Fatalf("restored next due = %d, want %d", next, mustNextDue(t, a, "entity-a"))
	}
	phase, err := restored.PhaseOf("entity-a")
	if err != nil {
		t.Fatalf("restored PhaseOf failed: %v", err)
	}
	original, err := a.PhaseOf("entity-a")
	if err != nil {
		t.Fatalf("original PhaseOf failed: %v", err)
	}
	if phase != original {
		t.Fatalf("restored phase = %d, want %d", phase, original)
	}
	batch, err := restored.Tick(mustNextDue(t, restored, "entity-a"))
	if err != nil {
		t.Fatalf("restored Tick failed: %v", err)
	}
	if len(batch.Sent) != 1 || batch.Sent[0].EntityID != "entity-a" {
		t.Fatalf("restored tick = %+v, want entity-a sent", batch)
	}
	if err := restored.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if _, err := restored.NextDue("entity-a"); err != nil {
		t.Fatalf("entity missing after bad restore: %v", err)
	}
}
