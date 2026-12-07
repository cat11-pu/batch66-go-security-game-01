package task

import (
	"errors"
	"testing"
	"time"

	impl "gsb/batch66-go-game-other-02"
)

var eventBase = time.Date(2026, 12, 1, 20, 0, 0, 0, time.UTC)

func newArbiter() *impl.EventCalendarArbiter {
	arbiter := impl.NewEventCalendarArbiter(impl.CalendarConfig{
		MaxOverlapPerType: 2,
		PreviewFrames:     5,
		FrameDuration:     100 * time.Millisecond,
		MaxDuration:       4 * time.Hour,
	})
	arbiter.SetNow(eventBase)
	return arbiter
}

func eventRequest(id, eventType string, start, end time.Time, offsetMinutes int) impl.EventRequest {
	return impl.EventRequest{ID: id, Type: eventType, Start: start, End: end, OffsetMinutes: offsetMinutes}
}

func mustSchedule(t *testing.T, arbiter *impl.EventCalendarArbiter, req impl.EventRequest) impl.EventSchedule {
	t.Helper()
	schedule, err := arbiter.Schedule(req)
	if err != nil {
		t.Fatalf("Schedule(%q) failed: %v", req.ID, err)
	}
	return schedule
}

func TestScheduleValidatesWindow(t *testing.T) {
	arbiter := newArbiter()
	start := eventBase.Add(10 * time.Minute)
	end := start.Add(time.Hour)
	cases := []struct {
		name string
		req  impl.EventRequest
	}{
		{"blank id", eventRequest(" ", "ranked", start, end, 0)},
		{"blank type", eventRequest("event-1", "", start, end, 0)},
		{"empty window", eventRequest("event-1", "ranked", start, start, 0)},
		{"reversed window", eventRequest("event-1", "ranked", end, start, 0)},
		{"too long", eventRequest("event-1", "ranked", start, start.Add(5*time.Hour), 0)},
		{"offset out of range", eventRequest("event-1", "ranked", start, end, 2000)},
	}
	for _, c := range cases {
		if _, err := arbiter.Schedule(c.req); !errors.Is(err, impl.ErrInvalidRequest) {
			t.Fatalf("%s error = %v, want ErrInvalidRequest", c.name, err)
		}
	}
	schedule := mustSchedule(t, arbiter, eventRequest("event-1", "ranked", start, end, 0))
	if schedule.State != impl.StateEventScheduled {
		t.Fatalf("state = %q, want scheduled", schedule.State)
	}
	if _, ok := arbiter.Lookup("event-missing"); ok {
		t.Fatal("Lookup found an unscheduled event")
	}
}

func TestScheduleStoresWindowAndLocalTime(t *testing.T) {
	arbiter := newArbiter()
	start := eventBase.Add(10 * time.Minute)
	end := start.Add(time.Hour)
	schedule := mustSchedule(t, arbiter, eventRequest("event-1", "ranked", start, end, 480))
	if schedule.ID != "event-1" || schedule.Type != "ranked" || !schedule.Start.Equal(start) || !schedule.End.Equal(end) {
		t.Fatalf("schedule = %+v, want event-1 ranked %v..%v", schedule, start, end)
	}
	if !schedule.PreviewStart.Equal(start.Add(-500 * time.Millisecond)) {
		t.Fatalf("preview start = %v, want %v", schedule.PreviewStart, start.Add(-500*time.Millisecond))
	}
	stored, ok := arbiter.Lookup("event-1")
	if !ok || stored.State != impl.StateEventScheduled {
		t.Fatalf("Lookup = %+v/%v, want a scheduled event", stored, ok)
	}
	local, err := arbiter.LocalTime("event-1")
	if err != nil {
		t.Fatalf("LocalTime error = %v, want nil", err)
	}
	if !local.Equal(start) || local.Format("15:04") != "04:10" {
		t.Fatalf("local start = %v (%s), want the same instant rendered at 04:10", local, local.Format("15:04"))
	}
	if _, err := arbiter.LocalTime("event-missing"); !errors.Is(err, impl.ErrEventNotFound) {
		t.Fatalf("LocalTime missing error = %v, want ErrEventNotFound", err)
	}
	if count := arbiter.OverlapAt("ranked", start.Add(10*time.Minute)); count != 1 {
		t.Fatalf("overlap at window = %d, want 1", count)
	}
	if count := arbiter.OverlapAt("casual", start.Add(10*time.Minute)); count != 0 {
		t.Fatalf("overlap for another type = %d, want 0", count)
	}
	if active := arbiter.ActiveAt(start.Add(10 * time.Minute)); len(active) != 1 || active[0].ID != "event-1" {
		t.Fatalf("active at window = %+v, want event-1", active)
	}
}

func TestScheduleIsIdempotentByID(t *testing.T) {
	arbiter := newArbiter()
	start := eventBase.Add(10 * time.Minute)
	first := mustSchedule(t, arbiter, eventRequest("event-1", "ranked", start, start.Add(time.Hour), 0))
	second, err := arbiter.Schedule(eventRequest("event-1", "casual", start.Add(time.Hour), start.Add(2*time.Hour), 60))
	if err != nil {
		t.Fatalf("repeated Schedule error = %v, want nil", err)
	}
	if second != first {
		t.Fatalf("repeated schedule = %+v, want the first %+v", second, first)
	}
	if stats := arbiter.Stats(); stats.Scheduled != 1 {
		t.Fatalf("scheduled count = %d, want 1", stats.Scheduled)
	}
	if count := arbiter.OverlapAt("casual", start.Add(90*time.Minute)); count != 0 {
		t.Fatalf("repeated schedule reserved the second type, overlap = %d", count)
	}
}

func TestOverlapBudgetRejectsNewSameType(t *testing.T) {
	arbiter := newArbiter()
	start := eventBase.Add(10 * time.Minute)
	mustSchedule(t, arbiter, eventRequest("event-a", "ranked", start, start.Add(2*time.Hour), 0))
	mustSchedule(t, arbiter, eventRequest("event-b", "ranked", start.Add(time.Hour), start.Add(3*time.Hour), 0))
	if _, err := arbiter.Schedule(eventRequest("event-c", "ranked", start.Add(90*time.Minute), start.Add(150*time.Minute), 0)); !errors.Is(err, impl.ErrOverlapBudget) {
		t.Fatalf("third overlapping schedule error = %v, want ErrOverlapBudget", err)
	}
	if _, ok := arbiter.Lookup("event-c"); ok {
		t.Fatal("rejected schedule left a record behind")
	}
	if stats := arbiter.Stats(); stats.Scheduled != 2 {
		t.Fatalf("scheduled count = %d, want 2", stats.Scheduled)
	}
	storedA, _ := arbiter.Lookup("event-a")
	storedB, _ := arbiter.Lookup("event-b")
	if !storedA.End.Equal(start.Add(2*time.Hour)) || !storedB.End.Equal(start.Add(3*time.Hour)) {
		t.Fatalf("existing schedules changed: %+v %+v", storedA, storedB)
	}
}

func TestNonOverlappingSameTypeAllowed(t *testing.T) {
	arbiter := newArbiter()
	start := eventBase.Add(10 * time.Minute)
	mustSchedule(t, arbiter, eventRequest("event-a", "ranked", start, start.Add(time.Hour), 0))
	mustSchedule(t, arbiter, eventRequest("event-b", "ranked", start.Add(time.Hour), start.Add(2*time.Hour), 0))
	if count := arbiter.OverlapAt("ranked", start.Add(time.Hour)); count != 1 {
		t.Fatalf("overlap at the shared boundary = %d, want 1", count)
	}
	if stats := arbiter.Stats(); stats.Scheduled != 2 {
		t.Fatalf("scheduled count = %d, want 2", stats.Scheduled)
	}
}

func TestPreviewOpensAtFrameBoundary(t *testing.T) {
	arbiter := newArbiter()
	if err := arbiter.SetPreviewFrames(-1); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative preview frames error = %v, want ErrInvalidRequest", err)
	}
	if err := arbiter.SetPreviewFrames(5); err != nil {
		t.Fatalf("SetPreviewFrames(5) error = %v, want nil", err)
	}
	start := eventBase.Add(10 * time.Second)
	schedule := mustSchedule(t, arbiter, eventRequest("event-1", "ranked", start, start.Add(10*time.Second), 0))
	previewStart := start.Add(-500 * time.Millisecond)
	if !schedule.PreviewStart.Equal(previewStart) {
		t.Fatalf("preview start = %v, want %v", schedule.PreviewStart, previewStart)
	}
	arbiter.SetNow(previewStart.Add(-time.Millisecond))
	if transitions := arbiter.Tick(); len(transitions) != 0 {
		t.Fatalf("tick before preview = %+v, want no transition", transitions)
	}
	stored, _ := arbiter.Lookup("event-1")
	if stored.State != impl.StateEventScheduled {
		t.Fatalf("state before preview = %q, want scheduled", stored.State)
	}
	arbiter.SetNow(previewStart)
	transitions := arbiter.Tick()
	if len(transitions) != 1 {
		t.Fatalf("tick at preview = %+v, want one transition", transitions)
	}
	got := transitions[0]
	if got.ID != "event-1" || got.From != impl.StateEventScheduled || got.To != impl.StateEventPreview || !got.At.Equal(previewStart) {
		t.Fatalf("preview transition = %+v, want event-1 scheduled->preview at %v", got, previewStart)
	}
	stored, _ = arbiter.Lookup("event-1")
	if stored.State != impl.StateEventPreview {
		t.Fatalf("state at preview = %q, want preview", stored.State)
	}
}

func TestStartBoundarySwitchesOnce(t *testing.T) {
	arbiter := newArbiter()
	start := eventBase.Add(10 * time.Second)
	end := start.Add(10 * time.Second)
	mustSchedule(t, arbiter, eventRequest("event-1", "ranked", start, end, 0))
	arbiter.SetNow(start)
	transitions := arbiter.Tick()
	if len(transitions) != 1 || transitions[0].To != impl.StateEventRunning {
		t.Fatalf("start tick = %+v, want one transition to running", transitions)
	}
	if transitions := arbiter.Tick(); len(transitions) != 0 {
		t.Fatalf("second start tick = %+v, want no transition", transitions)
	}
	arbiter.SetNow(start.Add(5 * time.Second))
	if transitions := arbiter.Tick(); len(transitions) != 0 {
		t.Fatalf("mid-window tick = %+v, want no transition", transitions)
	}
	stored, _ := arbiter.Lookup("event-1")
	if stored.State != impl.StateEventRunning {
		t.Fatalf("state after start = %q, want running", stored.State)
	}
}

func TestEndBoundaryClosesEvent(t *testing.T) {
	arbiter := newArbiter()
	start := eventBase.Add(10 * time.Second)
	end := start.Add(10 * time.Second)
	mustSchedule(t, arbiter, eventRequest("event-1", "ranked", start, end, 0))
	arbiter.SetNow(start)
	arbiter.Tick()
	arbiter.SetNow(end)
	transitions := arbiter.Tick()
	if len(transitions) != 1 || transitions[0].From != impl.StateEventRunning || transitions[0].To != impl.StateEventEnded {
		t.Fatalf("end tick = %+v, want running->ended", transitions)
	}
	if transitions := arbiter.Tick(); len(transitions) != 0 {
		t.Fatalf("tick after end = %+v, want no transition", transitions)
	}
	stored, _ := arbiter.Lookup("event-1")
	if stored.State != impl.StateEventEnded {
		t.Fatalf("state after end = %q, want ended", stored.State)
	}
}

func TestCancelBeforeStart(t *testing.T) {
	arbiter := newArbiter()
	start := eventBase.Add(10 * time.Minute)
	mustSchedule(t, arbiter, eventRequest("event-1", "ranked", start, start.Add(time.Hour), 0))
	cancelled, err := arbiter.Cancel("event-1")
	if err != nil {
		t.Fatalf("Cancel error = %v, want nil", err)
	}
	if cancelled.State != impl.StateEventCancelled {
		t.Fatalf("cancelled state = %q, want cancelled", cancelled.State)
	}
	if _, err := arbiter.Cancel("event-1"); !errors.Is(err, impl.ErrEventCancelled) {
		t.Fatalf("second Cancel error = %v, want ErrEventCancelled", err)
	}
	if _, err := arbiter.Cancel("event-missing"); !errors.Is(err, impl.ErrEventNotFound) {
		t.Fatalf("missing Cancel error = %v, want ErrEventNotFound", err)
	}
	if count := arbiter.OverlapAt("ranked", start.Add(time.Minute)); count != 0 {
		t.Fatalf("cancelled event still counts, overlap = %d", count)
	}
	if active := arbiter.ActiveAt(start.Add(time.Minute)); len(active) != 0 {
		t.Fatalf("cancelled event still active: %+v", active)
	}
}

func TestCancelAfterEndRejected(t *testing.T) {
	arbiter := newArbiter()
	start := eventBase.Add(10 * time.Second)
	end := start.Add(10 * time.Second)
	mustSchedule(t, arbiter, eventRequest("event-1", "ranked", start, end, 0))
	arbiter.SetNow(end)
	arbiter.Tick()
	if _, err := arbiter.Cancel("event-1"); !errors.Is(err, impl.ErrEventStarted) {
		t.Fatalf("cancel after end error = %v, want ErrEventStarted", err)
	}
	stored, _ := arbiter.Lookup("event-1")
	if stored.State != impl.StateEventEnded {
		t.Fatalf("state after rejected cancel = %q, want ended", stored.State)
	}
}

func TestCancelFreesOverlapBudget(t *testing.T) {
	arbiter := newArbiter()
	start := eventBase.Add(10 * time.Minute)
	mustSchedule(t, arbiter, eventRequest("event-a", "ranked", start, start.Add(2*time.Hour), 0))
	mustSchedule(t, arbiter, eventRequest("event-b", "ranked", start.Add(30*time.Minute), start.Add(90*time.Minute), 0))
	if _, err := arbiter.Schedule(eventRequest("event-c", "ranked", start.Add(time.Hour), start.Add(3*time.Hour), 0)); !errors.Is(err, impl.ErrOverlapBudget) {
		t.Fatalf("schedule at budget error = %v, want ErrOverlapBudget", err)
	}
	if _, err := arbiter.Cancel("event-b"); err != nil {
		t.Fatalf("Cancel(event-b) error = %v, want nil", err)
	}
	if _, err := arbiter.Schedule(eventRequest("event-c", "ranked", start.Add(time.Hour), start.Add(3*time.Hour), 0)); err != nil {
		t.Fatalf("schedule after cancel error = %v, want nil", err)
	}
	if stats := arbiter.Stats(); stats.Scheduled != 2 || stats.Cancelled != 1 {
		t.Fatalf("stats = %+v, want two scheduled and one cancelled", stats)
	}
}

func TestTickReturnsTransitionsInIDOrder(t *testing.T) {
	arbiter := newArbiter()
	start := eventBase.Add(10 * time.Second)
	end := start.Add(time.Minute)
	mustSchedule(t, arbiter, eventRequest("event-b", "ranked", start, end, 0))
	mustSchedule(t, arbiter, eventRequest("event-a", "ranked", start, end, 0))
	arbiter.SetNow(start)
	transitions := arbiter.Tick()
	if len(transitions) != 2 {
		t.Fatalf("transitions = %+v, want two", transitions)
	}
	if transitions[0].ID != "event-a" || transitions[1].ID != "event-b" {
		t.Fatalf("transition order = %q,%q, want event-a,event-b", transitions[0].ID, transitions[1].ID)
	}
	if transitions[0].To != impl.StateEventRunning || transitions[1].To != impl.StateEventRunning {
		t.Fatalf("transition targets = %+v, want both running", transitions)
	}
}

func TestSnapshotRestorePreservesStatesAndBudget(t *testing.T) {
	arbiter := newArbiter()
	start := eventBase.Add(10 * time.Minute)
	end := start.Add(2 * time.Hour)
	mustSchedule(t, arbiter, eventRequest("event-a", "ranked", start, end, 480))
	mustSchedule(t, arbiter, eventRequest("event-b", "ranked", start, end, 0))
	arbiter.SetNow(start.Add(-500 * time.Millisecond))
	if transitions := arbiter.Tick(); len(transitions) != 2 {
		t.Fatalf("preview tick = %+v, want two transitions", transitions)
	}
	data, err := arbiter.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot error = %v, want nil", err)
	}
	restored := impl.NewEventCalendarArbiter(impl.CalendarConfig{})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore error = %v, want nil", err)
	}
	if restored.Config().MaxOverlapPerType != 2 {
		t.Fatalf("restored overlap budget = %d, want 2", restored.Config().MaxOverlapPerType)
	}
	stored, ok := restored.Lookup("event-a")
	if !ok || stored.State != impl.StateEventPreview {
		t.Fatalf("restored event-a = %+v/%v, want preview", stored, ok)
	}
	if stats := restored.Stats(); stats.Transitions != 2 {
		t.Fatalf("restored transitions = %d, want 2", stats.Transitions)
	}
	restored.SetNow(start)
	if transitions := restored.Tick(); len(transitions) != 2 {
		t.Fatalf("restored start tick = %+v, want two transitions", transitions)
	}
	if _, err := restored.Schedule(eventRequest("event-c", "ranked", start.Add(time.Hour), end, 0)); !errors.Is(err, impl.ErrOverlapBudget) {
		t.Fatalf("restored budget check error = %v, want ErrOverlapBudget", err)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	arbiter := newArbiter()
	start := eventBase.Add(10 * time.Minute)
	mustSchedule(t, arbiter, eventRequest("event-1", "ranked", start, start.Add(time.Hour), 0))
	arbiter.SetNow(start.Add(-500 * time.Millisecond))
	arbiter.Tick()
	before := arbiter.Stats()
	if err := arbiter.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(garbage) error = %v, want ErrBadSnapshot", err)
	}
	if err := arbiter.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(nil) error = %v, want ErrBadSnapshot", err)
	}
	if err := arbiter.Restore([]byte("{}")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(empty object) error = %v, want ErrBadSnapshot", err)
	}
	stored, ok := arbiter.Lookup("event-1")
	if !ok || stored.State != impl.StateEventPreview {
		t.Fatalf("state after bad restore = %+v/%v, want preview", stored, ok)
	}
	if after := arbiter.Stats(); after != before {
		t.Fatalf("stats after bad restore = %+v, want %+v", after, before)
	}
}

func TestStatsAndReset(t *testing.T) {
	arbiter := newArbiter()
	runningStart := eventBase
	runningEnd := eventBase.Add(time.Hour)
	mustSchedule(t, arbiter, eventRequest("event-run", "ranked", runningStart, runningEnd, 0))
	mustSchedule(t, arbiter, eventRequest("event-later", "ranked", eventBase.Add(10*time.Minute), eventBase.Add(70*time.Minute), 0))
	mustSchedule(t, arbiter, eventRequest("event-cancel", "casual", eventBase.Add(2*time.Hour), eventBase.Add(3*time.Hour), 0))
	if _, err := arbiter.Cancel("event-cancel"); err != nil {
		t.Fatalf("Cancel error = %v, want nil", err)
	}
	arbiter.SetNow(eventBase)
	if transitions := arbiter.Tick(); len(transitions) != 1 || transitions[0].ID != "event-run" {
		t.Fatalf("tick transitions = %+v, want only event-run", transitions)
	}
	stats := arbiter.Stats()
	if stats.Running != 1 || stats.Scheduled != 1 || stats.Cancelled != 1 || stats.Transitions != 1 {
		t.Fatalf("stats = %+v, want running 1, scheduled 1, cancelled 1, transition 1", stats)
	}
	if err := arbiter.Reset(); err != nil {
		t.Fatalf("Reset error = %v, want nil", err)
	}
	if _, ok := arbiter.Lookup("event-run"); ok {
		t.Fatal("Reset kept an event")
	}
	if after := arbiter.Stats(); after.Transitions != 0 || after.Running != 0 || after.Scheduled != 0 {
		t.Fatalf("stats after Reset = %+v, want zero", after)
	}
	if arbiter.Config().MaxOverlapPerType != 2 {
		t.Fatalf("config after Reset = %+v, want the limits kept", arbiter.Config())
	}
}
