package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch66-go-safety-sys-08"
)

func newRusageMeter(maxField int64, maxRecords int) *impl.ChildRusageMeter {
	return impl.NewChildRusageMeter(impl.RusageConfig{
		MaxUsageField:  maxField,
		MaxReapRecords: maxRecords,
	})
}

func mustSpawn(t *testing.T, m *impl.ChildRusageMeter, parentID, childID string, own impl.Usage) {
	t.Helper()
	if err := m.Spawn(parentID, childID, own); err != nil {
		t.Fatalf("Spawn(%q, %q) failed: %v", parentID, childID, err)
	}
}

func mustStop(t *testing.T, m *impl.ChildRusageMeter, pid string) {
	t.Helper()
	if err := m.Stop(pid); err != nil {
		t.Fatalf("Stop(%q) failed: %v", pid, err)
	}
}

func mustReap(t *testing.T, m *impl.ChildRusageMeter, parentID, childID string) impl.ReapResult {
	t.Helper()
	result, err := m.Reap(parentID, childID)
	if err != nil {
		t.Fatalf("Reap(%q, %q) failed: %v", parentID, childID, err)
	}
	return result
}

func usage(user, sys, rss int64) impl.Usage {
	return impl.Usage{UserTime: user, SysTime: sys, MaxRSS: rss}
}

func TestSpawnValidatesParentsChildrenAndUsage(t *testing.T) {
	m := newRusageMeter(100, 8)
	if root, err := m.Account("init"); err != nil || root != (impl.Usage{}) {
		t.Fatalf("root account = %+v/%v, want zero", root, err)
	}
	if err := m.Spawn("", "child-1", usage(1, 1, 1)); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank parent error = %v, want ErrInvalidRequest", err)
	}
	if err := m.Spawn("init", "", usage(1, 1, 1)); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank child error = %v, want ErrInvalidRequest", err)
	}
	if err := m.Spawn("ghost", "child-1", usage(1, 1, 1)); !errors.Is(err, impl.ErrParentNotFound) {
		t.Fatalf("unknown parent error = %v, want ErrParentNotFound", err)
	}
	if err := m.Spawn("init", "child-1", usage(-1, 0, 0)); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative usage error = %v, want ErrInvalidRequest", err)
	}
	mustSpawn(t, m, "init", "child-1", usage(1, 2, 3))
	if err := m.Spawn("init", "child-1", usage(4, 5, 6)); !errors.Is(err, impl.ErrProcessExists) {
		t.Fatalf("duplicate child error = %v, want ErrProcessExists", err)
	}
	stats := m.Stats()
	if stats.Processes != 2 || stats.Children != 1 || stats.RunningChildren != 1 {
		t.Fatalf("stats after spawn = %+v, want two processes and one running child", stats)
	}
}

func TestSpawnedChildStartsRunningWithOwnUsageOnly(t *testing.T) {
	m := newRusageMeter(100, 8)
	mustSpawn(t, m, "init", "child-1", usage(4, 5, 6))
	state, err := m.State("child-1")
	if err != nil || state != impl.ChildRunning {
		t.Fatalf("state = %q/%v, want running", state, err)
	}
	own, ok := m.ChildUsage("child-1")
	if !ok || own != usage(4, 5, 6) {
		t.Fatalf("own usage = %+v/%v, want 4,5,6", own, ok)
	}
	if account, err := m.Account("child-1"); err != nil || account != (impl.Usage{}) {
		t.Fatalf("new child account = %+v/%v, want zero", account, err)
	}
	if account, err := m.Account("init"); err != nil || account != (impl.Usage{}) {
		t.Fatalf("parent account = %+v/%v, want zero before reap", account, err)
	}
	children, err := m.Children("init")
	if err != nil || len(children) != 1 || children[0] != "child-1" {
		t.Fatalf("children = %+v/%v, want child-1", children, err)
	}
	if _, ok := m.ChildUsage("child-ghost"); ok {
		t.Fatal("unknown child reported own usage")
	}
}

func TestReapRunningChildIsRejected(t *testing.T) {
	m := newRusageMeter(100, 8)
	mustSpawn(t, m, "init", "child-1", usage(2, 2, 2))
	if _, err := m.Reap("init", "child-1"); !errors.Is(err, impl.ErrChildRunning) {
		t.Fatalf("reap running child error = %v, want ErrChildRunning", err)
	}
	if account, err := m.Account("init"); err != nil || account != (impl.Usage{}) {
		t.Fatalf("parent account after rejected reap = %+v/%v, want zero", account, err)
	}
	if state, err := m.State("child-1"); err != nil || state != impl.ChildRunning {
		t.Fatalf("child state after rejected reap = %q/%v, want running", state, err)
	}
	if stats := m.Stats(); stats.ReapRecords != 0 || stats.ReapedChildren != 0 {
		t.Fatalf("stats after rejected reap = %+v, want no reap records", stats)
	}
}

func TestStopAndReapFoldsUsageIntoParent(t *testing.T) {
	m := newRusageMeter(100, 8)
	mustSpawn(t, m, "init", "child-1", usage(2, 3, 4))
	mustStop(t, m, "child-1")
	if err := m.Stop("child-1"); err != nil {
		t.Fatalf("repeated stop failed: %v", err)
	}
	result := mustReap(t, m, "init", "child-1")
	if result.Parent != "init" || result.Child != "child-1" || result.AlreadyReaped {
		t.Fatalf("reap result = %+v, want a fresh init/child-1 reap", result)
	}
	if result.Added != usage(2, 3, 4) || result.Total != usage(2, 3, 4) {
		t.Fatalf("reap usage = added %+v total %+v, want 2,3,4", result.Added, result.Total)
	}
	if state, err := m.State("child-1"); err != nil || state != impl.ChildReaped {
		t.Fatalf("child state after reap = %q/%v, want reaped", state, err)
	}
	if err := m.Stop("child-1"); !errors.Is(err, impl.ErrAlreadyReaped) {
		t.Fatalf("stop after reap error = %v, want ErrAlreadyReaped", err)
	}
	if account, err := m.Account("init"); err != nil || account != usage(2, 3, 4) {
		t.Fatalf("parent account = %+v/%v, want 2,3,4", account, err)
	}
	stats := m.Stats()
	if stats.ReapRecords != 1 || stats.ReapedChildren != 1 {
		t.Fatalf("stats after reap = %+v, want one record and one reaped child", stats)
	}
}

func TestReapIsIdempotent(t *testing.T) {
	m := newRusageMeter(100, 8)
	mustSpawn(t, m, "init", "child-1", usage(6, 7, 8))
	mustStop(t, m, "child-1")
	first := mustReap(t, m, "init", "child-1")
	second := mustReap(t, m, "init", "child-1")
	if !second.AlreadyReaped {
		t.Fatalf("second reap = %+v, want AlreadyReaped", second)
	}
	if second.Added != (impl.Usage{}) || second.Total != first.Total {
		t.Fatalf("second reap usage = added %+v total %+v, want no change", second.Added, second.Total)
	}
	if account, err := m.Account("init"); err != nil || account != usage(6, 7, 8) {
		t.Fatalf("parent account after repeated reap = %+v/%v, want 6,7,8", account, err)
	}
	if stats := m.Stats(); stats.ReapRecords != 1 {
		t.Fatalf("reap records = %d, want 1", stats.ReapRecords)
	}
}

func TestGrandchildUsageRollsUpThroughItsParent(t *testing.T) {
	m := newRusageMeter(100, 8)
	mustSpawn(t, m, "init", "child-1", usage(2, 0, 0))
	mustSpawn(t, m, "child-1", "grandchild-1", usage(3, 0, 0))
	mustStop(t, m, "grandchild-1")
	mustReap(t, m, "child-1", "grandchild-1")
	if account, err := m.Account("child-1"); err != nil || account != usage(3, 0, 0) {
		t.Fatalf("child account = %+v/%v, want 3", account, err)
	}
	if account, err := m.Account("init"); err != nil || account != (impl.Usage{}) {
		t.Fatalf("root account after grandchild reap = %+v/%v, want zero", account, err)
	}
	mustStop(t, m, "child-1")
	result := mustReap(t, m, "init", "child-1")
	if result.Added != usage(5, 0, 0) {
		t.Fatalf("root added = %+v, want child own 2 plus rolled up 3", result.Added)
	}
	if account, err := m.Account("init"); err != nil || account != usage(5, 0, 0) {
		t.Fatalf("root account = %+v/%v, want 5", account, err)
	}
}

func TestSiblingChildrenAccumulateInReapOrder(t *testing.T) {
	m := newRusageMeter(100, 8)
	mustSpawn(t, m, "init", "child-a", usage(1, 1, 1))
	mustSpawn(t, m, "init", "child-b", usage(2, 2, 2))
	mustStop(t, m, "child-a")
	mustStop(t, m, "child-b")
	first := mustReap(t, m, "init", "child-a")
	second := mustReap(t, m, "init", "child-b")
	if first.Total != usage(1, 1, 1) || second.Total != usage(3, 3, 3) {
		t.Fatalf("totals = %+v then %+v, want 1,1,1 then 3,3,3", first.Total, second.Total)
	}
	if second.Added != usage(2, 2, 2) {
		t.Fatalf("second added = %+v, want 2,2,2", second.Added)
	}
	if stats := m.Stats(); stats.ReapRecords != 2 || stats.ReapedChildren != 2 {
		t.Fatalf("stats = %+v, want two reaped children and two records", stats)
	}
}

func TestUsageFieldsSaturateAtConfiguredBound(t *testing.T) {
	m := newRusageMeter(10, 8)
	mustSpawn(t, m, "init", "child-1", usage(8, 9, 10))
	mustSpawn(t, m, "init", "child-2", usage(5, 5, 5))
	mustStop(t, m, "child-1")
	first := mustReap(t, m, "init", "child-1")
	if first.Added != usage(8, 9, 10) || first.Total != usage(8, 9, 10) {
		t.Fatalf("first reap = added %+v total %+v, want 8,9,10", first.Added, first.Total)
	}
	mustStop(t, m, "child-2")
	second := mustReap(t, m, "init", "child-2")
	if second.Added != usage(2, 1, 0) {
		t.Fatalf("saturated added = %+v, want 2,1,0", second.Added)
	}
	if second.Total != usage(10, 10, 10) {
		t.Fatalf("saturated total = %+v, want 10,10,10", second.Total)
	}
}

func TestReapRecordBudgetFailsClosed(t *testing.T) {
	m := newRusageMeter(100, 1)
	mustSpawn(t, m, "init", "child-1", usage(1, 0, 0))
	mustSpawn(t, m, "init", "child-2", usage(2, 0, 0))
	mustStop(t, m, "child-1")
	mustStop(t, m, "child-2")
	mustReap(t, m, "init", "child-1")
	if _, err := m.Reap("init", "child-2"); !errors.Is(err, impl.ErrReapRecordBudget) {
		t.Fatalf("reap over record budget error = %v, want ErrReapRecordBudget", err)
	}
	if account, err := m.Account("init"); err != nil || account != usage(1, 0, 0) {
		t.Fatalf("parent account after budget rejection = %+v/%v, want 1,0,0", account, err)
	}
	if state, err := m.State("child-2"); err != nil || state != impl.ChildStopped {
		t.Fatalf("rejected child state = %q/%v, want stopped", state, err)
	}
	if stats := m.Stats(); stats.ReapRecords != 1 {
		t.Fatalf("reap records after budget rejection = %d, want 1", stats.ReapRecords)
	}
	repeated := mustReap(t, m, "init", "child-1")
	if !repeated.AlreadyReaped {
		t.Fatalf("repeated reap at record budget = %+v, want AlreadyReaped", repeated)
	}
}

func TestExecKeepsAccountAndChildLinks(t *testing.T) {
	m := newRusageMeter(100, 8)
	mustSpawn(t, m, "init", "child-1", usage(2, 2, 2))
	mustSpawn(t, m, "child-1", "grandchild-1", usage(1, 0, 0))
	mustStop(t, m, "grandchild-1")
	mustReap(t, m, "child-1", "grandchild-1")
	if err := m.Exec("child-1"); err != nil {
		t.Fatalf("Exec failed: %v", err)
	}
	if account, err := m.Account("child-1"); err != nil || account != usage(1, 0, 0) {
		t.Fatalf("account after exec = %+v/%v, want 1,0,0", account, err)
	}
	children, err := m.Children("child-1")
	if err != nil || len(children) != 1 || children[0] != "grandchild-1" {
		t.Fatalf("children after exec = %+v/%v, want grandchild-1", children, err)
	}
	if state, err := m.State("grandchild-1"); err != nil || state != impl.ChildReaped {
		t.Fatalf("grandchild state after exec = %q/%v, want reaped", state, err)
	}
	if err := m.Exec("child-ghost"); !errors.Is(err, impl.ErrProcessNotFound) {
		t.Fatalf("exec on unknown process error = %v, want ErrProcessNotFound", err)
	}
}

func TestExitRemovesProcessAndItsAccount(t *testing.T) {
	m := newRusageMeter(100, 8)
	mustSpawn(t, m, "init", "child-1", usage(0, 0, 0))
	mustSpawn(t, m, "child-1", "grandchild-1", usage(4, 4, 4))
	mustStop(t, m, "grandchild-1")
	mustReap(t, m, "child-1", "grandchild-1")
	if err := m.Exit("child-1"); err != nil {
		t.Fatalf("Exit failed: %v", err)
	}
	if _, err := m.Account("child-1"); !errors.Is(err, impl.ErrProcessNotFound) {
		t.Fatalf("account after exit error = %v, want ErrProcessNotFound", err)
	}
	if _, err := m.State("child-1"); !errors.Is(err, impl.ErrProcessNotFound) {
		t.Fatalf("state after exit error = %v, want ErrProcessNotFound", err)
	}
	if _, err := m.Children("child-1"); !errors.Is(err, impl.ErrProcessNotFound) {
		t.Fatalf("children after exit error = %v, want ErrProcessNotFound", err)
	}
	if _, err := m.Reap("init", "child-1"); !errors.Is(err, impl.ErrChildNotFound) {
		t.Fatalf("reap after exit error = %v, want ErrChildNotFound", err)
	}
	if _, err := m.Reap("child-1", "grandchild-1"); !errors.Is(err, impl.ErrParentNotFound) {
		t.Fatalf("reap under exited parent error = %v, want ErrParentNotFound", err)
	}
	if err := m.Exit("init"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("root exit error = %v, want ErrInvalidRequest", err)
	}
	if err := m.Exit("child-ghost"); !errors.Is(err, impl.ErrProcessNotFound) {
		t.Fatalf("exit unknown process error = %v, want ErrProcessNotFound", err)
	}
}

func TestReapRequiresTheRecordedParent(t *testing.T) {
	m := newRusageMeter(100, 8)
	mustSpawn(t, m, "init", "child-1", usage(3, 0, 0))
	mustSpawn(t, m, "init", "child-2", usage(0, 0, 0))
	mustStop(t, m, "child-1")
	if _, err := m.Reap("child-2", "child-1"); !errors.Is(err, impl.ErrNotParent) {
		t.Fatalf("wrong parent error = %v, want ErrNotParent", err)
	}
	if account, err := m.Account("child-2"); err != nil || account != (impl.Usage{}) {
		t.Fatalf("wrong parent account = %+v/%v, want zero", account, err)
	}
	result := mustReap(t, m, "init", "child-1")
	if result.Added != usage(3, 0, 0) {
		t.Fatalf("recorded parent added = %+v, want 3,0,0", result.Added)
	}
}

func TestSnapshotRestorePreservesAccountsAndStates(t *testing.T) {
	m := newRusageMeter(100, 8)
	mustSpawn(t, m, "init", "child-a", usage(1, 1, 1))
	mustSpawn(t, m, "child-a", "grandchild-a", usage(2, 2, 2))
	mustStop(t, m, "grandchild-a")
	mustReap(t, m, "child-a", "grandchild-a")
	mustSpawn(t, m, "init", "child-b", usage(4, 4, 4))
	mustStop(t, m, "child-b")
	mustReap(t, m, "init", "child-b")
	if err := m.Exec("child-a"); err != nil {
		t.Fatalf("Exec failed: %v", err)
	}
	data, err := m.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newRusageMeter(100, 8)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != m.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), m.Config())
	}
	if account, err := restored.Account("init"); err != nil || account != usage(4, 4, 4) {
		t.Fatalf("restored root account = %+v/%v, want 4,4,4", account, err)
	}
	if account, err := restored.Account("child-a"); err != nil || account != usage(2, 2, 2) {
		t.Fatalf("restored child account = %+v/%v, want 2,2,2", account, err)
	}
	if state, err := restored.State("grandchild-a"); err != nil || state != impl.ChildReaped {
		t.Fatalf("restored grandchild state = %q/%v, want reaped", state, err)
	}
	children, err := restored.Children("child-a")
	if err != nil || len(children) != 1 || children[0] != "grandchild-a" {
		t.Fatalf("restored children = %+v/%v, want grandchild-a", children, err)
	}
	if restored.Stats() != m.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), m.Stats())
	}
}

func TestRestoreRejectsMalformedSnapshotAndKeepsState(t *testing.T) {
	m := newRusageMeter(100, 8)
	mustSpawn(t, m, "init", "child-1", usage(2, 3, 4))
	mustStop(t, m, "child-1")
	mustReap(t, m, "init", "child-1")
	before := m.Stats()
	if err := m.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := m.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if account, err := m.Account("init"); err != nil || account != usage(2, 3, 4) {
		t.Fatalf("account after rejected restore = %+v/%v, want 2,3,4", account, err)
	}
	if state, err := m.State("child-1"); err != nil || state != impl.ChildReaped {
		t.Fatalf("state after rejected restore = %q/%v, want reaped", state, err)
	}
	if after := m.Stats(); after != before {
		t.Fatalf("stats after rejected restore = %+v, want %+v", after, before)
	}
}

func TestConcurrentReapCountsChildExactlyOnce(t *testing.T) {
	m := newRusageMeter(100, 8)
	mustSpawn(t, m, "init", "child-1", usage(5, 0, 0))
	mustStop(t, m, "child-1")

	const workers = 32
	var wg sync.WaitGroup
	results := make(chan impl.ReapResult, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			result, err := m.Reap("init", "child-1")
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
		t.Fatalf("concurrent reap error = %v, want nil", err)
	}
	fresh := 0
	total := 0
	for result := range results {
		total++
		if !result.AlreadyReaped {
			fresh++
		}
	}
	if total != workers {
		t.Fatalf("reap results = %d, want %d", total, workers)
	}
	if fresh != 1 {
		t.Fatalf("fresh reaps = %d, want exactly 1", fresh)
	}
	if account, err := m.Account("init"); err != nil || account != usage(5, 0, 0) {
		t.Fatalf("account after concurrent reap = %+v/%v, want 5,0,0", account, err)
	}
	if stats := m.Stats(); stats.ReapRecords != 1 {
		t.Fatalf("reap records after concurrent reap = %d, want 1", stats.ReapRecords)
	}
}
