package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch66-go-safety-sys-11"
)

func newNiceGuard() *impl.NiceInheritanceGuard {
	return impl.NewNiceInheritanceGuard(impl.NiceConfig{MinNice: -20, MaxNice: 19})
}

func mustSpawnProcess(t *testing.T, g *impl.NiceInheritanceGuard, parentPID, pid string, privileged bool) {
	t.Helper()
	if err := g.Spawn(parentPID, pid, privileged); err != nil {
		t.Fatalf("Spawn(%q, %q) failed: %v", parentPID, pid, err)
	}
}

func unprivilegedActor(id string) impl.Actor {
	return impl.Actor{ID: id}
}

func privilegedActor(id string) impl.Actor {
	return impl.Actor{ID: id, Privileged: true}
}

func mustSetNice(t *testing.T, g *impl.NiceInheritanceGuard, pid, threadID string, value int, actor impl.Actor) impl.AdjustResult {
	t.Helper()
	result, err := g.SetNice(pid, threadID, value, actor)
	if err != nil {
		t.Fatalf("SetNice(%q, %q, %d) failed: %v", pid, threadID, value, err)
	}
	return result
}

func TestRootProcessStartsAtBaseline(t *testing.T) {
	g := newNiceGuard()
	process, err := g.Process("init")
	if err != nil {
		t.Fatalf("Process(init) failed: %v", err)
	}
	if process.PID != "init" || process.Nice != 0 || process.Policy != "other" || !process.Privileged || process.Execs != 0 {
		t.Fatalf("root process = %+v, want nice 0, policy other and privilege", process)
	}
	threads, err := g.Threads("init")
	if err != nil || len(threads) != 1 || threads[0] != "main" {
		t.Fatalf("root threads = %+v/%v, want main", threads, err)
	}
	if nice, err := g.GetNice("init"); err != nil || nice != 0 {
		t.Fatalf("root nice = %d/%v, want 0", nice, err)
	}
	if stats := g.Stats(); stats.Processes != 1 || stats.Threads != 1 || stats.Adjustments != 0 {
		t.Fatalf("stats = %+v, want one process, one thread and no adjustments", stats)
	}
}

func TestSpawnInheritsParentNiceAtSpawnTime(t *testing.T) {
	g := newNiceGuard()
	mustSpawnProcess(t, g, "init", "child-1", false)
	if nice, err := g.GetNice("child-1"); err != nil || nice != 0 {
		t.Fatalf("child nice = %d/%v, want inherited 0", nice, err)
	}
	mustSetNice(t, g, "init", "main", 5, unprivilegedActor("runner-1"))
	if nice, err := g.GetNice("child-1"); err != nil || nice != 0 {
		t.Fatalf("existing child nice = %d/%v, want unchanged 0", nice, err)
	}
	mustSpawnProcess(t, g, "init", "child-2", false)
	if nice, err := g.GetNice("child-2"); err != nil || nice != 5 {
		t.Fatalf("new child nice = %d/%v, want inherited 5", nice, err)
	}
	mustSetNice(t, g, "init", "main", 9, unprivilegedActor("runner-1"))
	mustSpawnProcess(t, g, "init", "child-3", true)
	if nice, err := g.GetNice("child-3"); err != nil || nice != 9 {
		t.Fatalf("third child nice = %d/%v, want inherited 9", nice, err)
	}
	process, err := g.Process("child-3")
	if err != nil || !process.Privileged {
		t.Fatalf("third child process = %+v/%v, want a privileged process", process, err)
	}
}

func TestSpawnValidatesProcessIdentity(t *testing.T) {
	g := newNiceGuard()
	if err := g.Spawn("init", "", false); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank child error = %v, want ErrInvalidRequest", err)
	}
	if err := g.Spawn("ghost", "child-1", false); !errors.Is(err, impl.ErrProcessNotFound) {
		t.Fatalf("unknown parent error = %v, want ErrProcessNotFound", err)
	}
	mustSpawnProcess(t, g, "init", "child-1", false)
	if err := g.Spawn("init", "child-1", false); !errors.Is(err, impl.ErrProcessExists) {
		t.Fatalf("duplicate process error = %v, want ErrProcessExists", err)
	}
	if _, err := g.Process("child-ghost"); !errors.Is(err, impl.ErrProcessNotFound) {
		t.Fatalf("unknown process lookup error = %v, want ErrProcessNotFound", err)
	}
}

func TestUnprivilegedIncreaseAndEqualValueAreAllowed(t *testing.T) {
	g := newNiceGuard()
	first := mustSetNice(t, g, "init", "main", 5, unprivilegedActor("runner-1"))
	if first.Nice != 5 || first.Sequence != 1 || first.Restored {
		t.Fatalf("first adjustment = %+v, want nice 5 at sequence 1", first)
	}
	second := mustSetNice(t, g, "init", "main", 9, unprivilegedActor("runner-1"))
	if second.Nice != 9 || second.Sequence != 2 {
		t.Fatalf("second adjustment = %+v, want nice 9 at sequence 2", second)
	}
	third := mustSetNice(t, g, "init", "main", 9, unprivilegedActor("runner-1"))
	if third.Nice != 9 || third.Sequence != 3 {
		t.Fatalf("equal adjustment = %+v, want nice 9 at sequence 3", third)
	}
	if nice, err := g.GetNice("init"); err != nil || nice != 9 {
		t.Fatalf("nice after increases = %d/%v, want 9", nice, err)
	}
	if stats := g.Stats(); stats.Adjustments != 3 || stats.Rejections != 0 || stats.LastSequence != 3 {
		t.Fatalf("stats after increases = %+v, want three adjustments", stats)
	}
}

func TestUnprivilegedDecreaseIsRejected(t *testing.T) {
	g := newNiceGuard()
	mustSetNice(t, g, "init", "main", 5, unprivilegedActor("runner-1"))
	if _, err := g.SetNice("init", "main", 4, unprivilegedActor("runner-1")); !errors.Is(err, impl.ErrNiceDecreaseRejected) {
		t.Fatalf("decrease from 5 error = %v, want ErrNiceDecreaseRejected", err)
	}
	if nice, err := g.GetNice("init"); err != nil || nice != 5 {
		t.Fatalf("nice after rejected decrease = %d/%v, want 5", nice, err)
	}
	if _, err := g.SetNice("init", "main", -1, unprivilegedActor("runner-1")); !errors.Is(err, impl.ErrNiceDecreaseRejected) {
		t.Fatalf("decrease to negative error = %v, want ErrNiceDecreaseRejected", err)
	}
	if stats := g.Stats(); stats.Rejections != 2 || stats.Adjustments != 1 {
		t.Fatalf("stats after rejected decreases = %+v, want two rejections and one adjustment", stats)
	}
}

func TestUnprivilegedCannotSelfRestoreAfterIncrease(t *testing.T) {
	g := newNiceGuard()
	mustSetNice(t, g, "init", "main", 10, unprivilegedActor("runner-1"))
	if _, err := g.SetNice("init", "main", 2, unprivilegedActor("runner-1")); !errors.Is(err, impl.ErrNiceDecreaseRejected) {
		t.Fatalf("self restore error = %v, want ErrNiceDecreaseRejected", err)
	}
	if nice, err := g.GetNice("init"); err != nil || nice != 10 {
		t.Fatalf("nice after failed self restore = %d/%v, want 10", nice, err)
	}
	if result := mustSetNice(t, g, "init", "main", 11, unprivilegedActor("runner-1")); result.Nice != 11 {
		t.Fatalf("further increase = %+v, want nice 11", result)
	}
	if _, err := g.SetNice("init", "main", 0, unprivilegedActor("runner-1")); !errors.Is(err, impl.ErrNiceDecreaseRejected) {
		t.Fatalf("second self restore error = %v, want ErrNiceDecreaseRejected", err)
	}
	if nice, err := g.GetNice("init"); err != nil || nice != 11 {
		t.Fatalf("final nice = %d/%v, want 11", nice, err)
	}
}

func TestPrivilegedRestoreLowersNiceValue(t *testing.T) {
	g := newNiceGuard()
	mustSetNice(t, g, "init", "main", 8, unprivilegedActor("runner-1"))
	result := mustSetNice(t, g, "init", "main", 3, privilegedActor("peer-1"))
	if result.Nice != 3 || !result.Restored {
		t.Fatalf("privileged restore = %+v, want nice 3 and Restored", result)
	}
	if nice, err := g.GetNice("init"); err != nil || nice != 3 {
		t.Fatalf("nice after privileged restore = %d/%v, want 3", nice, err)
	}
	if _, err := g.SetNice("init", "main", 2, unprivilegedActor("runner-1")); !errors.Is(err, impl.ErrNiceDecreaseRejected) {
		t.Fatalf("unprivileged decrease after restore error = %v, want ErrNiceDecreaseRejected", err)
	}
	if stats := g.Stats(); stats.Restores != 1 || stats.Rejections != 1 {
		t.Fatalf("stats after restore = %+v, want one restore and one rejection", stats)
	}
}

func TestNiceRangeAndActorValidation(t *testing.T) {
	g := newNiceGuard()
	mustSpawnProcess(t, g, "init", "child-1", false)
	if _, err := g.SetNice("child-1", "main", -21, unprivilegedActor("runner-1")); !errors.Is(err, impl.ErrNiceOutOfRange) {
		t.Fatalf("below-range error = %v, want ErrNiceOutOfRange", err)
	}
	if _, err := g.SetNice("child-1", "main", 20, unprivilegedActor("runner-1")); !errors.Is(err, impl.ErrNiceOutOfRange) {
		t.Fatalf("above-range error = %v, want ErrNiceOutOfRange", err)
	}
	if _, err := g.SetNice("child-1", "main", 0, impl.Actor{}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank actor error = %v, want ErrInvalidRequest", err)
	}
	if _, err := g.SetNice("child-ghost", "main", 0, unprivilegedActor("runner-1")); !errors.Is(err, impl.ErrProcessNotFound) {
		t.Fatalf("unknown process error = %v, want ErrProcessNotFound", err)
	}
	if _, err := g.SetNice("child-1", "thread-ghost", 0, unprivilegedActor("runner-1")); !errors.Is(err, impl.ErrThreadNotFound) {
		t.Fatalf("unknown thread error = %v, want ErrThreadNotFound", err)
	}
	if nice, err := g.GetNice("child-1"); err != nil || nice != 0 {
		t.Fatalf("nice after rejected adjustments = %d/%v, want 0", nice, err)
	}
}

func TestThreadRegistrationAndInitialValues(t *testing.T) {
	g := newNiceGuard()
	if err := g.AddThread("init", "worker"); err != nil {
		t.Fatalf("AddThread failed: %v", err)
	}
	if err := g.AddThread("init", "worker"); !errors.Is(err, impl.ErrThreadExists) {
		t.Fatalf("duplicate thread error = %v, want ErrThreadExists", err)
	}
	if err := g.AddThread("init", ""); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank thread error = %v, want ErrInvalidRequest", err)
	}
	threads, err := g.Threads("init")
	if err != nil || len(threads) != 2 || threads[0] != "main" || threads[1] != "worker" {
		t.Fatalf("threads = %+v/%v, want main,worker", threads, err)
	}
	for _, threadID := range threads {
		nice, err := g.ThreadNice("init", threadID)
		if err != nil || nice != 0 {
			t.Fatalf("thread %q nice = %d/%v, want 0 before any adjustment", threadID, nice, err)
		}
	}
	if err := g.AddThread("child-ghost", "worker"); !errors.Is(err, impl.ErrProcessNotFound) {
		t.Fatalf("thread on unknown process error = %v, want ErrProcessNotFound", err)
	}
	if _, err := g.ThreadNice("init", "thread-ghost"); !errors.Is(err, impl.ErrThreadNotFound) {
		t.Fatalf("nice of unknown thread error = %v, want ErrThreadNotFound", err)
	}
	if _, err := g.Threads("child-ghost"); !errors.Is(err, impl.ErrProcessNotFound) {
		t.Fatalf("threads of unknown process error = %v, want ErrProcessNotFound", err)
	}
}

func TestPolicyIsRecordedSeparatelyFromNice(t *testing.T) {
	g := newNiceGuard()
	policy, err := g.SetPolicy("init", "batch")
	if err != nil || policy != "batch" {
		t.Fatalf("SetPolicy(batch) = %q/%v, want batch", policy, err)
	}
	if nice, err := g.GetNice("init"); err != nil || nice != 0 {
		t.Fatalf("nice after policy change = %d/%v, want 0", nice, err)
	}
	if policy, err := g.Policy("init"); err != nil || policy != "batch" {
		t.Fatalf("policy after change = %q/%v, want batch", policy, err)
	}
	if _, err := g.SetPolicy("init", "turbo"); !errors.Is(err, impl.ErrInvalidPolicy) {
		t.Fatalf("invalid policy error = %v, want ErrInvalidPolicy", err)
	}
	if _, err := g.SetPolicy("init", ""); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank policy error = %v, want ErrInvalidRequest", err)
	}
	if _, err := g.SetPolicy("child-ghost", "batch"); !errors.Is(err, impl.ErrProcessNotFound) {
		t.Fatalf("policy on unknown process error = %v, want ErrProcessNotFound", err)
	}
	mustSetNice(t, g, "init", "main", 4, unprivilegedActor("runner-1"))
	if policy, err := g.Policy("init"); err != nil || policy != "batch" {
		t.Fatalf("policy after nice change = %q/%v, want batch", policy, err)
	}
}

func TestExecPreservesNiceAndPolicy(t *testing.T) {
	g := newNiceGuard()
	mustSetNice(t, g, "init", "main", 7, unprivilegedActor("runner-1"))
	if _, err := g.SetPolicy("init", "idle"); err != nil {
		t.Fatalf("SetPolicy failed: %v", err)
	}
	if err := g.Exec("init"); err != nil {
		t.Fatalf("Exec failed: %v", err)
	}
	if nice, err := g.GetNice("init"); err != nil || nice != 7 {
		t.Fatalf("nice after exec = %d/%v, want 7", nice, err)
	}
	process, err := g.Process("init")
	if err != nil || process.Execs != 1 || process.Policy != "idle" {
		t.Fatalf("process after exec = %+v/%v, want one exec and idle policy", process, err)
	}
	if err := g.Exec("child-ghost"); !errors.Is(err, impl.ErrProcessNotFound) {
		t.Fatalf("exec on unknown process error = %v, want ErrProcessNotFound", err)
	}
	if stats := g.Stats(); stats.Execs != 1 {
		t.Fatalf("exec count = %d, want 1", stats.Execs)
	}
}

func TestExecDoesNotGrantRestorePermission(t *testing.T) {
	g := newNiceGuard()
	mustSetNice(t, g, "init", "main", 6, unprivilegedActor("runner-1"))
	if err := g.Exec("init"); err != nil {
		t.Fatalf("Exec failed: %v", err)
	}
	if _, err := g.SetNice("init", "main", 5, unprivilegedActor("runner-1")); !errors.Is(err, impl.ErrNiceDecreaseRejected) {
		t.Fatalf("decrease after exec error = %v, want ErrNiceDecreaseRejected", err)
	}
	if nice, err := g.GetNice("init"); err != nil || nice != 6 {
		t.Fatalf("nice after rejected decrease = %d/%v, want 6", nice, err)
	}
	result := mustSetNice(t, g, "init", "main", 2, privilegedActor("peer-1"))
	if result.Nice != 2 || !result.Restored {
		t.Fatalf("privileged restore after exec = %+v, want nice 2", result)
	}
}

func TestConcurrentPrivilegedAdjustmentsUseCommitOrder(t *testing.T) {
	g := newNiceGuard()
	mustSpawnProcess(t, g, "init", "child-1", false)

	const workers = 24
	var wg sync.WaitGroup
	results := make(chan impl.AdjustResult, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			result, err := g.SetNice("child-1", "main", 7, privilegedActor("peer-1"))
			if err != nil {
				errs <- err
				return
			}
			results <- result
		}()
	}
	wg.Wait()
	close(results)
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent privileged adjustment error = %v, want nil", err)
	}
	seen := make(map[uint64]bool)
	var lastSeq uint64
	count := 0
	for result := range results {
		count++
		if result.Nice != 7 {
			t.Fatalf("concurrent result = %+v, want nice 7", result)
		}
		if seen[result.Sequence] {
			t.Fatalf("sequence %d committed twice", result.Sequence)
		}
		seen[result.Sequence] = true
		if result.Sequence > lastSeq {
			lastSeq = result.Sequence
		}
	}
	if count != workers || len(seen) != workers {
		t.Fatalf("committed adjustments = %d with %d sequences, want %d", count, len(seen), workers)
	}
	if nice, err := g.GetNice("child-1"); err != nil || nice != 7 {
		t.Fatalf("final nice = %d/%v, want 7 from the last commit", nice, err)
	}
	stats := g.Stats()
	if stats.Adjustments != workers || stats.LastSequence != lastSeq {
		t.Fatalf("stats after concurrent adjustments = %+v, want %d adjustments and last sequence %d", stats, workers, lastSeq)
	}
}

func TestConcurrentUnprivilegedSameValueAdjustments(t *testing.T) {
	g := newNiceGuard()
	mustSpawnProcess(t, g, "init", "child-1", false)

	const workers = 16
	var wg sync.WaitGroup
	results := make(chan impl.AdjustResult, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			result, err := g.SetNice("child-1", "main", 5, unprivilegedActor("runner-1"))
			if err != nil {
				errs <- err
				return
			}
			results <- result
		}()
	}
	wg.Wait()
	close(results)
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent unprivileged adjustment error = %v, want nil", err)
	}
	sequences := make(map[uint64]bool)
	var lastSeq uint64
	for result := range results {
		if result.Nice != 5 {
			t.Fatalf("concurrent result = %+v, want nice 5", result)
		}
		if sequences[result.Sequence] {
			t.Fatalf("sequence %d committed twice", result.Sequence)
		}
		sequences[result.Sequence] = true
		if result.Sequence > lastSeq {
			lastSeq = result.Sequence
		}
	}
	if len(sequences) != workers {
		t.Fatalf("unique sequences = %d, want %d", len(sequences), workers)
	}
	if nice, err := g.GetNice("child-1"); err != nil || nice != 5 {
		t.Fatalf("nice after concurrent increases = %d/%v, want 5", nice, err)
	}
	stats := g.Stats()
	if stats.Adjustments != workers || stats.Rejections != 0 || stats.LastSequence != lastSeq {
		t.Fatalf("stats after concurrent increases = %+v, want %d successful adjustments", stats, workers)
	}
}

func TestSnapshotRestorePreservesProcessState(t *testing.T) {
	g := newNiceGuard()
	mustSpawnProcess(t, g, "init", "child-1", false)
	if err := g.AddThread("child-1", "worker"); err != nil {
		t.Fatalf("AddThread failed: %v", err)
	}
	mustSetNice(t, g, "child-1", "main", 5, unprivilegedActor("runner-1"))
	if _, err := g.SetPolicy("child-1", "batch"); err != nil {
		t.Fatalf("SetPolicy failed: %v", err)
	}
	if err := g.Exec("child-1"); err != nil {
		t.Fatalf("Exec failed: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newNiceGuard()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != g.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), g.Config())
	}
	process, err := restored.Process("child-1")
	if err != nil {
		t.Fatalf("Process after restore failed: %v", err)
	}
	if process.Nice != 5 || process.Policy != "batch" || process.Execs != 1 || process.Privileged {
		t.Fatalf("restored process = %+v, want nice 5, batch policy, one exec and no privilege", process)
	}
	threads, err := restored.Threads("child-1")
	if err != nil || len(threads) != 2 || threads[0] != "main" || threads[1] != "worker" {
		t.Fatalf("restored threads = %+v/%v, want main,worker", threads, err)
	}
	if restored.Stats() != g.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), g.Stats())
	}
	before := restored.Stats()
	if err := restored.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := restored.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if nice, err := restored.GetNice("child-1"); err != nil || nice != 5 {
		t.Fatalf("nice after rejected restore = %d/%v, want 5", nice, err)
	}
	if after := restored.Stats(); after != before {
		t.Fatalf("stats after rejected restore = %+v, want %+v", after, before)
	}
}
