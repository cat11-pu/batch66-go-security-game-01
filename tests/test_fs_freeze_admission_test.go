package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch66-go-safety-sys-10"
)

func newFreezeGate(maxParked int) *impl.FsFreezeAdmission {
	return impl.NewFsFreezeAdmission(impl.FreezeConfig{MaxParked: maxParked})
}

func mustRegisterFS(t *testing.T, g *impl.FsFreezeAdmission, fsID string) {
	t.Helper()
	if err := g.RegisterFS(fsID); err != nil {
		t.Fatalf("RegisterFS(%q) failed: %v", fsID, err)
	}
}

func mustFreeze(t *testing.T, g *impl.FsFreezeAdmission, fsID string) int {
	t.Helper()
	generation, err := g.Freeze(fsID)
	if err != nil {
		t.Fatalf("Freeze(%q) failed: %v", fsID, err)
	}
	return generation
}

func mustBeginWrite(t *testing.T, g *impl.FsFreezeAdmission, fsID, writeID string) impl.Admission {
	t.Helper()
	admission, err := g.BeginWrite(fsID, writeID)
	if err != nil {
		t.Fatalf("BeginWrite(%q, %q) failed: %v", fsID, writeID, err)
	}
	return admission
}

func mustThaw(t *testing.T, g *impl.FsFreezeAdmission, fsID string, generation int) []string {
	t.Helper()
	released, err := g.Thaw(fsID, generation)
	if err != nil {
		t.Fatalf("Thaw(%q, %d) failed: %v", fsID, generation, err)
	}
	return released
}

func sameWriteIDs(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

func TestRegisterFSValidatesIdentity(t *testing.T) {
	g := newFreezeGate(0)
	if err := g.RegisterFS(""); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank filesystem error = %v, want ErrInvalidRequest", err)
	}
	mustRegisterFS(t, g, "fs-a")
	if err := g.RegisterFS("fs-a"); !errors.Is(err, impl.ErrFSExists) {
		t.Fatalf("duplicate filesystem error = %v, want ErrFSExists", err)
	}
	if _, err := g.State("fs-ghost"); !errors.Is(err, impl.ErrFSNotFound) {
		t.Fatalf("state of unknown filesystem error = %v, want ErrFSNotFound", err)
	}
	if _, err := g.Pending("fs-ghost"); !errors.Is(err, impl.ErrFSNotFound) {
		t.Fatalf("pending of unknown filesystem error = %v, want ErrFSNotFound", err)
	}
	if _, err := g.BeginWrite("fs-ghost", "write-1"); !errors.Is(err, impl.ErrFSNotFound) {
		t.Fatalf("write on unknown filesystem error = %v, want ErrFSNotFound", err)
	}
}

func TestBeginWriteOnActiveFilesystemIsAdmitted(t *testing.T) {
	g := newFreezeGate(0)
	mustRegisterFS(t, g, "fs-a")
	first := mustBeginWrite(t, g, "fs-a", "write-1")
	if !first.Admitted || first.Parked || first.WriteID != "write-1" || first.Sequence != 1 {
		t.Fatalf("first admission = %+v, want admitted write-1 with sequence 1", first)
	}
	second := mustBeginWrite(t, g, "fs-a", "write-2")
	if !second.Admitted || second.Sequence != 2 {
		t.Fatalf("second admission = %+v, want admitted write-2 with sequence 2", second)
	}
	inFlight, err := g.InFlight("fs-a")
	if err != nil || !sameWriteIDs(inFlight, []string{"write-1", "write-2"}) {
		t.Fatalf("in-flight writes = %+v/%v, want write-1,write-2", inFlight, err)
	}
	if state, err := g.State("fs-a"); err != nil || state != impl.FreezeActive {
		t.Fatalf("state = %q/%v, want active", state, err)
	}
	if _, err := g.BeginWrite("fs-a", ""); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank write error = %v, want ErrInvalidRequest", err)
	}
	if _, err := g.BeginWrite("fs-a", "write-1"); !errors.Is(err, impl.ErrWriteExists) {
		t.Fatalf("duplicate write error = %v, want ErrWriteExists", err)
	}
}

func TestFinishWriteOnlyAcceptsAdmittedWrites(t *testing.T) {
	g := newFreezeGate(0)
	mustRegisterFS(t, g, "fs-a")
	mustBeginWrite(t, g, "fs-a", "write-1")
	generation := mustFreeze(t, g, "fs-a")
	parked := mustBeginWrite(t, g, "fs-a", "write-2")
	if !parked.Parked || parked.Generation != generation {
		t.Fatalf("parked admission = %+v, want parked at generation %d", parked, generation)
	}
	if err := g.FinishWrite("fs-a", "write-2"); !errors.Is(err, impl.ErrWriteNotAdmitted) {
		t.Fatalf("finish parked write error = %v, want ErrWriteNotAdmitted", err)
	}
	if err := g.FinishWrite("fs-a", "write-1"); err != nil {
		t.Fatalf("FinishWrite failed: %v", err)
	}
	if err := g.FinishWrite("fs-a", "write-1"); !errors.Is(err, impl.ErrWriteNotFound) {
		t.Fatalf("repeated finish error = %v, want ErrWriteNotFound", err)
	}
	inFlight, err := g.InFlight("fs-a")
	if err != nil || len(inFlight) != 0 {
		t.Fatalf("in-flight after finish = %+v/%v, want empty", inFlight, err)
	}
	if state, err := g.State("fs-a"); err != nil || state != impl.FreezeFrozen {
		t.Fatalf("state after last in-flight finish = %q/%v, want frozen", state, err)
	}
}

func TestFreezeWithoutInFlightBecomesFrozen(t *testing.T) {
	g := newFreezeGate(0)
	mustRegisterFS(t, g, "fs-a")
	first := mustFreeze(t, g, "fs-a")
	if first <= 0 {
		t.Fatalf("first freeze generation = %d, want a positive value", first)
	}
	if state, err := g.State("fs-a"); err != nil || state != impl.FreezeFrozen {
		t.Fatalf("state after freeze = %q/%v, want frozen", state, err)
	}
	second := mustFreeze(t, g, "fs-a")
	if second <= first {
		t.Fatalf("second freeze generation = %d, want greater than %d", second, first)
	}
	if state, err := g.State("fs-a"); err != nil || state != impl.FreezeFrozen {
		t.Fatalf("state after nested freeze = %q/%v, want frozen", state, err)
	}
	if stats := g.Stats(); stats.FreezeCalls != 2 || stats.Pending != 0 || stats.InFlight != 0 {
		t.Fatalf("stats after freezes = %+v, want two freeze calls and no writes", stats)
	}
	if _, err := g.Freeze("fs-ghost"); !errors.Is(err, impl.ErrFSNotFound) {
		t.Fatalf("freeze of unknown filesystem error = %v, want ErrFSNotFound", err)
	}
}

func TestFreezeWithInFlightWriteEntersFreezingAndParksNewWrites(t *testing.T) {
	g := newFreezeGate(0)
	mustRegisterFS(t, g, "fs-a")
	mustBeginWrite(t, g, "fs-a", "write-1")
	generation := mustFreeze(t, g, "fs-a")
	if state, err := g.State("fs-a"); err != nil || state != impl.FreezeFreezing {
		t.Fatalf("state with in-flight write = %q/%v, want freezing", state, err)
	}
	second := mustBeginWrite(t, g, "fs-a", "write-2")
	if second.Admitted || !second.Parked {
		t.Fatalf("write during freezing = %+v, want parked", second)
	}
	third := mustBeginWrite(t, g, "fs-a", "write-3")
	if !third.Parked || third.Sequence <= second.Sequence {
		t.Fatalf("third write = %+v, want a later parked sequence", third)
	}
	pending, err := g.Pending("fs-a")
	if err != nil || !sameWriteIDs(pending, []string{"write-2", "write-3"}) {
		t.Fatalf("pending writes = %+v/%v, want write-2,write-3", pending, err)
	}
	inFlight, err := g.InFlight("fs-a")
	if err != nil || !sameWriteIDs(inFlight, []string{"write-1"}) {
		t.Fatalf("in-flight writes = %+v/%v, want only write-1", inFlight, err)
	}
	if second.Generation != generation {
		t.Fatalf("parked generation = %d, want %d", second.Generation, generation)
	}
}

func TestLastInFlightCommitCompletesFreeze(t *testing.T) {
	g := newFreezeGate(0)
	mustRegisterFS(t, g, "fs-a")
	mustBeginWrite(t, g, "fs-a", "write-1")
	mustFreeze(t, g, "fs-a")
	mustBeginWrite(t, g, "fs-a", "write-2")
	if err := g.FinishWrite("fs-a", "write-1"); err != nil {
		t.Fatalf("FinishWrite failed: %v", err)
	}
	if state, err := g.State("fs-a"); err != nil || state != impl.FreezeFrozen {
		t.Fatalf("state after last commit = %q/%v, want frozen", state, err)
	}
	if _, err := g.Pending("fs-a"); err != nil {
		t.Fatalf("Pending failed: %v", err)
	}
	if stats := g.Stats(); stats.InFlight != 0 || stats.Pending != 1 {
		t.Fatalf("stats after freeze completion = %+v, want no in-flight and one pending", stats)
	}
}

func TestNestedFreezeCountKeepsFilesystemFrozen(t *testing.T) {
	g := newFreezeGate(0)
	mustRegisterFS(t, g, "fs-a")
	first := mustFreeze(t, g, "fs-a")
	mustBeginWrite(t, g, "fs-a", "write-1")
	second := mustFreeze(t, g, "fs-a")
	if second <= first {
		t.Fatalf("second freeze generation = %d, want greater than %d", second, first)
	}
	released := mustThaw(t, g, "fs-a", first)
	if len(released) != 0 {
		t.Fatalf("partial thaw released %+v, want nothing", released)
	}
	if state, err := g.State("fs-a"); err != nil || state != impl.FreezeFrozen {
		t.Fatalf("state after partial thaw = %q/%v, want frozen", state, err)
	}
	pending, err := g.Pending("fs-a")
	if err != nil || !sameWriteIDs(pending, []string{"write-1"}) {
		t.Fatalf("pending after partial thaw = %+v/%v, want write-1", pending, err)
	}
	released = mustThaw(t, g, "fs-a", second)
	if !sameWriteIDs(released, []string{"write-1"}) {
		t.Fatalf("full thaw released %+v, want write-1", released)
	}
	if state, err := g.State("fs-a"); err != nil || state != impl.FreezeActive {
		t.Fatalf("state after full thaw = %q/%v, want active", state, err)
	}
}

func TestStaleThawGenerationIsRejected(t *testing.T) {
	g := newFreezeGate(0)
	mustRegisterFS(t, g, "fs-a")
	generation := mustFreeze(t, g, "fs-a")
	if _, err := g.Thaw("fs-a", generation+100); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("unknown generation thaw error = %v, want ErrStaleGeneration", err)
	}
	if state, err := g.State("fs-a"); err != nil || state != impl.FreezeFrozen {
		t.Fatalf("state after rejected thaw = %q/%v, want frozen", state, err)
	}
	mustThaw(t, g, "fs-a", generation)
	if _, err := g.Thaw("fs-a", generation); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("repeated thaw error = %v, want ErrStaleGeneration", err)
	}
	if state, err := g.State("fs-a"); err != nil || state != impl.FreezeActive {
		t.Fatalf("state after repeated thaw = %q/%v, want active", state, err)
	}
	if _, err := g.Thaw("fs-ghost", 1); !errors.Is(err, impl.ErrFSNotFound) {
		t.Fatalf("thaw of unknown filesystem error = %v, want ErrFSNotFound", err)
	}
}

func TestOldGenerationThawDoesNotAffectNewFreeze(t *testing.T) {
	g := newFreezeGate(0)
	mustRegisterFS(t, g, "fs-a")
	first := mustFreeze(t, g, "fs-a")
	mustThaw(t, g, "fs-a", first)
	second := mustFreeze(t, g, "fs-a")
	if _, err := g.Thaw("fs-a", first); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("old generation thaw error = %v, want ErrStaleGeneration", err)
	}
	if state, err := g.State("fs-a"); err != nil || state != impl.FreezeFrozen {
		t.Fatalf("state after old generation thaw = %q/%v, want frozen", state, err)
	}
	mustThaw(t, g, "fs-a", second)
	if state, err := g.State("fs-a"); err != nil || state != impl.FreezeActive {
		t.Fatalf("state after current generation thaw = %q/%v, want active", state, err)
	}
}

func TestThawReleasesParkedWritesInArrivalOrder(t *testing.T) {
	g := newFreezeGate(0)
	mustRegisterFS(t, g, "fs-a")
	generation := mustFreeze(t, g, "fs-a")
	mustBeginWrite(t, g, "fs-a", "write-1")
	mustBeginWrite(t, g, "fs-a", "write-2")
	mustBeginWrite(t, g, "fs-a", "write-3")
	released := mustThaw(t, g, "fs-a", generation)
	if !sameWriteIDs(released, []string{"write-1", "write-2", "write-3"}) {
		t.Fatalf("released writes = %+v, want write-1,write-2,write-3", released)
	}
	if state, err := g.State("fs-a"); err != nil || state != impl.FreezeActive {
		t.Fatalf("state after release = %q/%v, want active", state, err)
	}
	pending, err := g.Pending("fs-a")
	if err != nil || len(pending) != 0 {
		t.Fatalf("pending after release = %+v/%v, want empty", pending, err)
	}
	inFlight, err := g.InFlight("fs-a")
	if err != nil || !sameWriteIDs(inFlight, []string{"write-1", "write-2", "write-3"}) {
		t.Fatalf("in-flight after release = %+v/%v, want the released writes", inFlight, err)
	}
	if stats := g.Stats(); stats.Released != 3 {
		t.Fatalf("released count = %d, want 3", stats.Released)
	}
}

func TestMountRejectedUnlessFilesystemIsActive(t *testing.T) {
	g := newFreezeGate(0)
	mustRegisterFS(t, g, "fs-a")
	if err := g.Mount("fs-a", "mount-1"); err != nil {
		t.Fatalf("mount on active filesystem failed: %v", err)
	}
	if err := g.Mount("fs-a", "mount-1"); !errors.Is(err, impl.ErrMountExists) {
		t.Fatalf("duplicate mount error = %v, want ErrMountExists", err)
	}
	if err := g.Mount("fs-a", ""); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank mount error = %v, want ErrInvalidRequest", err)
	}
	mustBeginWrite(t, g, "fs-a", "write-1")
	generation := mustFreeze(t, g, "fs-a")
	if err := g.Mount("fs-a", "mount-2"); !errors.Is(err, impl.ErrFilesystemFrozen) {
		t.Fatalf("mount while freezing error = %v, want ErrFilesystemFrozen", err)
	}
	if err := g.FinishWrite("fs-a", "write-1"); err != nil {
		t.Fatalf("FinishWrite failed: %v", err)
	}
	if err := g.Mount("fs-a", "mount-3"); !errors.Is(err, impl.ErrFilesystemFrozen) {
		t.Fatalf("mount while frozen error = %v, want ErrFilesystemFrozen", err)
	}
	mustThaw(t, g, "fs-a", generation)
	if err := g.Mount("fs-a", "mount-2"); err != nil {
		t.Fatalf("mount after thaw failed: %v", err)
	}
	if stats := g.Stats(); stats.Mounts != 2 {
		t.Fatalf("mount count = %d, want 2", stats.Mounts)
	}
}

func TestFilesystemsFreezeIndependently(t *testing.T) {
	g := newFreezeGate(0)
	mustRegisterFS(t, g, "fs-a")
	mustRegisterFS(t, g, "fs-b")
	mustBeginWrite(t, g, "fs-a", "write-a")
	mustFreeze(t, g, "fs-a")
	admission := mustBeginWrite(t, g, "fs-b", "write-b")
	if !admission.Admitted {
		t.Fatalf("write on second filesystem = %+v, want admitted", admission)
	}
	if state, err := g.State("fs-a"); err != nil || state != impl.FreezeFreezing {
		t.Fatalf("first filesystem state = %q/%v, want freezing", state, err)
	}
	if state, err := g.State("fs-b"); err != nil || state != impl.FreezeActive {
		t.Fatalf("second filesystem state = %q/%v, want active", state, err)
	}
	if pending, err := g.Pending("fs-b"); err != nil || len(pending) != 0 {
		t.Fatalf("second filesystem pending = %+v/%v, want empty", pending, err)
	}
	if err := g.FinishWrite("fs-b", "write-b"); err != nil {
		t.Fatalf("FinishWrite on second filesystem failed: %v", err)
	}
	if err := g.FinishWrite("fs-a", "write-a"); err != nil {
		t.Fatalf("FinishWrite on first filesystem failed: %v", err)
	}
}

func TestStatsTrackFreezeWriteAndMountCounters(t *testing.T) {
	g := newFreezeGate(0)
	mustRegisterFS(t, g, "fs-a")
	mustBeginWrite(t, g, "fs-a", "write-1")
	generation := mustFreeze(t, g, "fs-a")
	mustBeginWrite(t, g, "fs-a", "write-2")
	if err := g.FinishWrite("fs-a", "write-1"); err != nil {
		t.Fatalf("FinishWrite failed: %v", err)
	}
	released := mustThaw(t, g, "fs-a", generation)
	if !sameWriteIDs(released, []string{"write-2"}) {
		t.Fatalf("released = %+v, want write-2", released)
	}
	if err := g.FinishWrite("fs-a", "write-2"); err != nil {
		t.Fatalf("finishing released write failed: %v", err)
	}
	if err := g.Mount("fs-a", "mount-1"); err != nil {
		t.Fatalf("Mount failed: %v", err)
	}
	stats := g.Stats()
	if stats.Filesystems != 1 || stats.FreezeCalls != 1 || stats.ThawCalls != 1 || stats.Released != 1 || stats.Pending != 0 || stats.InFlight != 0 || stats.Mounts != 1 {
		t.Fatalf("stats = %+v, want one of each completed action and no live writes", stats)
	}
}

func TestSnapshotRestorePreservesFreezeAndPendingOrder(t *testing.T) {
	g := newFreezeGate(0)
	mustRegisterFS(t, g, "fs-a")
	if err := g.Mount("fs-a", "mount-1"); err != nil {
		t.Fatalf("Mount failed: %v", err)
	}
	mustBeginWrite(t, g, "fs-a", "write-1")
	generation := mustFreeze(t, g, "fs-a")
	mustBeginWrite(t, g, "fs-a", "write-2")
	mustBeginWrite(t, g, "fs-a", "write-3")
	if err := g.FinishWrite("fs-a", "write-1"); err != nil {
		t.Fatalf("FinishWrite failed: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newFreezeGate(0)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != g.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), g.Config())
	}
	if state, err := restored.State("fs-a"); err != nil || state != impl.FreezeFrozen {
		t.Fatalf("restored state = %q/%v, want frozen", state, err)
	}
	pending, err := restored.Pending("fs-a")
	if err != nil || !sameWriteIDs(pending, []string{"write-2", "write-3"}) {
		t.Fatalf("restored pending = %+v/%v, want write-2,write-3", pending, err)
	}
	if restored.Stats() != g.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), g.Stats())
	}
	released := mustThaw(t, restored, "fs-a", generation)
	if !sameWriteIDs(released, []string{"write-2", "write-3"}) {
		t.Fatalf("restored thaw released = %+v, want write-2,write-3", released)
	}
	before := restored.Stats()
	if err := restored.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := restored.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if after := restored.Stats(); after != before {
		t.Fatalf("stats after rejected restore = %+v, want %+v", after, before)
	}
}

func TestConcurrentFreezeAndWritesStayConsistent(t *testing.T) {
	g := newFreezeGate(0)
	mustRegisterFS(t, g, "fs-a")

	const writers = 24
	var wg sync.WaitGroup
	admissions := make(chan impl.Admission, writers)
	errs := make(chan error, writers+1)
	generationCh := make(chan int, 1)

	wg.Add(1)
	go func() {
		defer wg.Done()
		generation, err := g.Freeze("fs-a")
		if err != nil {
			errs <- err
			return
		}
		generationCh <- generation
	}()

	for i := 0; i < writers; i++ {
		writeID := "write-" + string(rune('a'+i))
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			admission, err := g.BeginWrite("fs-a", id)
			if err != nil {
				errs <- err
				return
			}
			admissions <- admission
		}(writeID)
	}
	wg.Wait()
	close(admissions)
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent freeze or write error = %v, want nil", err)
	}
	generation := <-generationCh
	if generation <= 0 {
		t.Fatalf("freeze generation = %d, want a positive value", generation)
	}

	admitted := make([]string, 0, writers)
	parkedCount := 0
	for admission := range admissions {
		if admission.Admitted {
			admitted = append(admitted, admission.WriteID)
		} else if admission.Parked {
			parkedCount++
		} else {
			t.Fatalf("admission %+v is neither admitted nor parked", admission)
		}
	}
	if len(admitted)+parkedCount != writers {
		t.Fatalf("admitted %d plus parked %d != %d", len(admitted), parkedCount, writers)
	}
	pending, err := g.Pending("fs-a")
	if err != nil || len(pending) != parkedCount {
		t.Fatalf("pending = %+v/%v, want %d parked writes", pending, err, parkedCount)
	}
	inFlight, err := g.InFlight("fs-a")
	if err != nil || len(inFlight) != len(admitted) {
		t.Fatalf("in-flight = %+v/%v, want %d admitted writes", inFlight, err, len(admitted))
	}
	for _, writeID := range admitted {
		if err := g.FinishWrite("fs-a", writeID); err != nil {
			t.Fatalf("FinishWrite(%q) failed: %v", writeID, err)
		}
	}
	if state, err := g.State("fs-a"); err != nil || state != impl.FreezeFrozen {
		t.Fatalf("state after admitted writes finish = %q/%v, want frozen", state, err)
	}
	released := mustThaw(t, g, "fs-a", generation)
	if !sameWriteIDs(released, pending) {
		t.Fatalf("released = %+v, want parked order %+v", released, pending)
	}
}
