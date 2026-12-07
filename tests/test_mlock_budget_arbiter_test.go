package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch66-go-safety-sys-06"
)

func newMlockArbiter(t *testing.T, pageSize int) *impl.MlockBudgetArbiter {
	t.Helper()
	return impl.NewMlockBudgetArbiter(impl.MlockConfig{PageSize: pageSize})
}

func mustRegisterUser(t *testing.T, m *impl.MlockBudgetArbiter, userID string, limit int) impl.UserInfo {
	t.Helper()
	info, err := m.RegisterUser(userID, limit)
	if err != nil {
		t.Fatalf("RegisterUser(%q, %d) failed: %v", userID, limit, err)
	}
	return info
}

func mustRegisterProcess(t *testing.T, m *impl.MlockBudgetArbiter, processID, userID string, limit int) impl.ProcessInfo {
	t.Helper()
	info, err := m.RegisterProcess(processID, userID, limit)
	if err != nil {
		t.Fatalf("RegisterProcess(%q, %q, %d) failed: %v", processID, userID, limit, err)
	}
	return info
}

func mustLock(t *testing.T, m *impl.MlockBudgetArbiter, processID string, pages ...string) impl.LockResult {
	t.Helper()
	result, err := m.Lock(processID, pages)
	if err != nil {
		t.Fatalf("Lock(%q, %v) failed: %v", processID, pages, err)
	}
	return result
}

func mustUnlock(t *testing.T, m *impl.MlockBudgetArbiter, processID string, pages ...string) impl.UnlockResult {
	t.Helper()
	result, err := m.Unlock(processID, pages)
	if err != nil {
		t.Fatalf("Unlock(%q, %v) failed: %v", processID, pages, err)
	}
	return result
}

func TestConfigAndRegisterUser(t *testing.T) {
	m := newMlockArbiter(t, 4096)
	if cfg := m.Config(); cfg.PageSize != 4096 {
		t.Fatalf("Config() = %+v, want page size 4096", cfg)
	}
	if got := impl.NewMlockBudgetArbiter(impl.MlockConfig{}).Config(); got.PageSize != impl.DefaultPageSize {
		t.Fatalf("default Config() = %+v, want page size %d", got, impl.DefaultPageSize)
	}
	info := mustRegisterUser(t, m, "u1", 16384)
	if info.UserID != "u1" || info.LimitBytes != 16384 || info.LockedBytes != 0 {
		t.Fatalf("registered user = %+v, want u1 with a 16384 budget and no locks", info)
	}
	usage, err := m.UserUsage("u1")
	if err != nil {
		t.Fatalf("UserUsage failed: %v", err)
	}
	if usage.UserID != "u1" || usage.LimitBytes != 16384 || usage.LockedBytes != 0 || usage.Processes != 0 {
		t.Fatalf("UserUsage = %+v, want an untouched 16384 budget", usage)
	}
	if _, err := m.RegisterUser("u1", 100); !errors.Is(err, impl.ErrUserExists) {
		t.Fatalf("duplicate user error = %v, want ErrUserExists", err)
	}
	for _, limit := range []int{0, -1} {
		if _, err := m.RegisterUser("u2", limit); !errors.Is(err, impl.ErrInvalidRequest) {
			t.Fatalf("user with limit %d error = %v, want ErrInvalidRequest", limit, err)
		}
	}
	if _, err := m.RegisterUser("", 100); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank user id error = %v, want ErrInvalidRequest", err)
	}
	if _, err := m.UserUsage("ghost"); !errors.Is(err, impl.ErrUserNotFound) {
		t.Fatalf("unknown user usage error = %v, want ErrUserNotFound", err)
	}
}

func TestRegisterProcessValidation(t *testing.T) {
	m := newMlockArbiter(t, 4096)
	mustRegisterUser(t, m, "u1", 32768)
	info := mustRegisterProcess(t, m, "p1", "u1", 8192)
	if info.ProcessID != "p1" || info.UserID != "u1" || info.LimitBytes != 8192 || info.LockedBytes != 0 || info.ParentID != "" {
		t.Fatalf("registered process = %+v, want p1 under u1 with an 8192 budget", info)
	}
	if _, err := m.RegisterProcess("p1", "u1", 100); !errors.Is(err, impl.ErrProcessExists) {
		t.Fatalf("duplicate process error = %v, want ErrProcessExists", err)
	}
	if _, err := m.RegisterProcess("p2", "ghost", 100); !errors.Is(err, impl.ErrUserNotFound) {
		t.Fatalf("unknown user process error = %v, want ErrUserNotFound", err)
	}
	if _, err := m.RegisterProcess("", "u1", 100); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank process id error = %v, want ErrInvalidRequest", err)
	}
	if _, err := m.RegisterProcess("p2", "u1", 0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero process limit error = %v, want ErrInvalidRequest", err)
	}
}

func TestLockPagesWithinBothBudgets(t *testing.T) {
	m := newMlockArbiter(t, 4096)
	mustRegisterUser(t, m, "u1", 16384)
	mustRegisterProcess(t, m, "p1", "u1", 8192)
	result := mustLock(t, m, "p1", "a", "b")
	if result.ProcessID != "p1" || result.UserID != "u1" || result.Pages != 2 || result.LockedBytes != 8192 {
		t.Fatalf("lock result = %+v, want two pages and 8192 bytes for p1", result)
	}
	if result.ProcessUsed != 8192 || result.UserUsed != 8192 {
		t.Fatalf("lock usage = %d/%d, want 8192/8192", result.ProcessUsed, result.UserUsed)
	}
	for _, page := range []string{"a", "b"} {
		locked, err := m.PageState("p1", page)
		if err != nil || !locked {
			t.Fatalf("PageState(p1, %q) = %v/%v, want locked", page, locked, err)
		}
	}
	processUsage, err := m.ProcessUsage("p1")
	if err != nil || processUsage.LockedBytes != 8192 || processUsage.Pages != 2 {
		t.Fatalf("ProcessUsage = %+v/%v, want two pages and 8192 bytes", processUsage, err)
	}
	userUsage, err := m.UserUsage("u1")
	if err != nil || userUsage.LockedBytes != 8192 || userUsage.Processes != 1 {
		t.Fatalf("UserUsage = %+v/%v, want 8192 bytes on one process", userUsage, err)
	}
	stats := m.Stats()
	if stats.Users != 1 || stats.Processes != 1 || stats.LockedPages != 2 || stats.LockedBytes != 8192 {
		t.Fatalf("Stats() = %+v, want one user, one process, two pages", stats)
	}
}

func TestLockRejectsProcessBudgetWithoutPartialLocks(t *testing.T) {
	m := newMlockArbiter(t, 4096)
	mustRegisterUser(t, m, "u1", 32768)
	mustRegisterProcess(t, m, "p1", "u1", 4096)
	if _, err := m.Lock("p1", []string{"a", "b"}); !errors.Is(err, impl.ErrProcessBudget) {
		t.Fatalf("over-budget lock error = %v, want ErrProcessBudget", err)
	}
	usage, err := m.ProcessUsage("p1")
	if err != nil || usage.LockedBytes != 0 || usage.Pages != 0 {
		t.Fatalf("ProcessUsage after rejection = %+v/%v, want zero", usage, err)
	}
	if locked, err := m.PageState("p1", "a"); err != nil || locked {
		t.Fatalf("PageState after rejection = %v/%v, want unlocked", locked, err)
	}
	userUsage, _ := m.UserUsage("u1")
	if userUsage.LockedBytes != 0 {
		t.Fatalf("user locked bytes after rejection = %d, want 0", userUsage.LockedBytes)
	}
}

func TestLockRejectsUserBudgetWithoutPartialLocks(t *testing.T) {
	m := newMlockArbiter(t, 4096)
	mustRegisterUser(t, m, "u1", 8192)
	mustRegisterProcess(t, m, "p1", "u1", 8192)
	mustRegisterProcess(t, m, "p2", "u1", 8192)
	mustLock(t, m, "p1", "a")
	if _, err := m.Lock("p2", []string{"b", "c"}); !errors.Is(err, impl.ErrUserBudget) {
		t.Fatalf("over-budget user lock error = %v, want ErrUserBudget", err)
	}
	usage, err := m.ProcessUsage("p2")
	if err != nil || usage.LockedBytes != 0 || usage.Pages != 0 {
		t.Fatalf("p2 usage after rejection = %+v/%v, want zero", usage, err)
	}
	first, _ := m.ProcessUsage("p1")
	if first.LockedBytes != 4096 {
		t.Fatalf("p1 locked bytes = %d, want the untouched 4096", first.LockedBytes)
	}
	if locked, err := m.PageState("p2", "b"); err != nil || locked {
		t.Fatalf("PageState(p2, b) = %v/%v, want unlocked", locked, err)
	}
}

func TestLockRejectsDuplicateAndInvalidPages(t *testing.T) {
	m := newMlockArbiter(t, 4096)
	mustRegisterUser(t, m, "u1", 32768)
	mustRegisterProcess(t, m, "p1", "u1", 16384)
	mustLock(t, m, "p1", "a")
	if _, err := m.Lock("p1", []string{"a"}); !errors.Is(err, impl.ErrPageLocked) {
		t.Fatalf("duplicate page lock error = %v, want ErrPageLocked", err)
	}
	if _, err := m.Lock("p1", []string{"a", "b"}); !errors.Is(err, impl.ErrPageLocked) {
		t.Fatalf("mixed duplicate lock error = %v, want ErrPageLocked", err)
	}
	if locked, err := m.PageState("p1", "b"); err != nil || locked {
		t.Fatalf("PageState(p1, b) = %v/%v, want b unlocked", locked, err)
	}
	if _, err := m.Lock("p1", nil); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty page list error = %v, want ErrInvalidRequest", err)
	}
	if _, err := m.Lock("p1", []string{" "}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank page id error = %v, want ErrInvalidRequest", err)
	}
	if _, err := m.Lock("ghost", []string{"x"}); !errors.Is(err, impl.ErrProcessNotFound) {
		t.Fatalf("unknown process lock error = %v, want ErrProcessNotFound", err)
	}
	usage, _ := m.ProcessUsage("p1")
	if usage.Pages != 1 || usage.LockedBytes != 4096 {
		t.Fatalf("usage after rejected locks = %+v, want the single original page", usage)
	}
}

func TestUnlockReleasesBytesAndIsIdempotent(t *testing.T) {
	m := newMlockArbiter(t, 4096)
	mustRegisterUser(t, m, "u1", 32768)
	mustRegisterProcess(t, m, "p1", "u1", 16384)
	mustLock(t, m, "p1", "a", "b")
	result := mustUnlock(t, m, "p1", "a")
	if result.ReleasedPages != 1 || result.ReleasedBytes != 4096 || result.ProcessUsed != 4096 || result.UserUsed != 4096 {
		t.Fatalf("unlock result = %+v, want one page and 4096 bytes released", result)
	}
	if locked, err := m.PageState("p1", "a"); err != nil || locked {
		t.Fatalf("PageState(p1, a) after unlock = %v/%v, want unlocked", locked, err)
	}
	again := mustUnlock(t, m, "p1", "a")
	if again.ReleasedPages != 0 || again.ReleasedBytes != 0 || again.ProcessUsed != 4096 {
		t.Fatalf("repeated unlock = %+v, want no further release", again)
	}
	final := mustUnlock(t, m, "p1", "a", "b", "ghost")
	if final.ReleasedPages != 1 || final.ReleasedBytes != 4096 || final.ProcessUsed != 0 || final.UserUsed != 0 {
		t.Fatalf("final unlock = %+v, want the remaining page released", final)
	}
	usage, _ := m.UserUsage("u1")
	if usage.LockedBytes != 0 {
		t.Fatalf("user locked bytes after all unlocks = %d, want 0", usage.LockedBytes)
	}
}

func TestUnlockFreesUserBudgetForAnotherProcess(t *testing.T) {
	m := newMlockArbiter(t, 4096)
	mustRegisterUser(t, m, "u1", 8192)
	mustRegisterProcess(t, m, "p1", "u1", 8192)
	mustRegisterProcess(t, m, "p2", "u1", 8192)
	mustLock(t, m, "p1", "a")
	if _, err := m.Lock("p2", []string{"b"}); !errors.Is(err, impl.ErrUserBudget) {
		t.Fatalf("blocked second process error = %v, want ErrUserBudget", err)
	}
	mustUnlock(t, m, "p1", "a")
	mustLock(t, m, "p2", "b")
	userUsage, _ := m.UserUsage("u1")
	if userUsage.LockedBytes != 4096 {
		t.Fatalf("user locked bytes after handoff = %d, want 4096", userUsage.LockedBytes)
	}
}

func TestExitProcessReleasesEveryLock(t *testing.T) {
	m := newMlockArbiter(t, 4096)
	mustRegisterUser(t, m, "u1", 32768)
	mustRegisterProcess(t, m, "p1", "u1", 16384)
	mustLock(t, m, "p1", "a", "b")
	freed, err := m.ExitProcess("p1")
	if err != nil {
		t.Fatalf("ExitProcess failed: %v", err)
	}
	if freed != 8192 {
		t.Fatalf("ExitProcess freed %d bytes, want 8192", freed)
	}
	if _, err := m.ProcessUsage("p1"); !errors.Is(err, impl.ErrProcessNotFound) {
		t.Fatalf("usage after exit error = %v, want ErrProcessNotFound", err)
	}
	if _, err := m.PageState("p1", "a"); !errors.Is(err, impl.ErrProcessNotFound) {
		t.Fatalf("page state after exit error = %v, want ErrProcessNotFound", err)
	}
	userUsage, _ := m.UserUsage("u1")
	if userUsage.LockedBytes != 0 || userUsage.Processes != 0 {
		t.Fatalf("user usage after exit = %+v, want no locks and no processes", userUsage)
	}
	if _, err := m.ExitProcess("p1"); !errors.Is(err, impl.ErrProcessNotFound) {
		t.Fatalf("second exit error = %v, want ErrProcessNotFound", err)
	}
}

func TestForkInheritsLocksWithoutDoublingUserUsage(t *testing.T) {
	m := newMlockArbiter(t, 4096)
	mustRegisterUser(t, m, "u1", 65536)
	mustRegisterProcess(t, m, "p", "u1", 16384)
	mustLock(t, m, "p", "a", "b")
	child, err := m.ForkProcess("p", "child")
	if err != nil {
		t.Fatalf("ForkProcess failed: %v", err)
	}
	if child.ProcessID != "child" || child.UserID != "u1" || child.ParentID != "p" || child.LockedBytes != 8192 || child.LimitBytes != 16384 {
		t.Fatalf("child process = %+v, want inherited user, limit, parent and 8192 bytes", child)
	}
	userUsage, _ := m.UserUsage("u1")
	if userUsage.LockedBytes != 8192 || userUsage.Processes != 2 {
		t.Fatalf("user usage after fork = %+v, want 8192 bytes on two processes", userUsage)
	}
	childUsage, err := m.ProcessUsage("child")
	if err != nil || childUsage.LockedBytes != 8192 || childUsage.Pages != 2 {
		t.Fatalf("child usage = %+v/%v, want two inherited pages", childUsage, err)
	}
	for _, page := range []string{"a", "b"} {
		if locked, err := m.PageState("child", page); err != nil || !locked {
			t.Fatalf("child PageState(%q) = %v/%v, want locked", page, locked, err)
		}
		if locked, err := m.PageState("p", page); err != nil || !locked {
			t.Fatalf("parent PageState(%q) = %v/%v, want locked", page, locked, err)
		}
	}
}

func TestForkValidationKeepsState(t *testing.T) {
	m := newMlockArbiter(t, 4096)
	if _, err := m.ForkProcess("ghost", "child"); !errors.Is(err, impl.ErrProcessNotFound) {
		t.Fatalf("fork of unknown parent error = %v, want ErrProcessNotFound", err)
	}
	mustRegisterUser(t, m, "u1", 32768)
	mustRegisterProcess(t, m, "p", "u1", 16384)
	if _, err := m.ForkProcess("p", "p"); !errors.Is(err, impl.ErrProcessExists) {
		t.Fatalf("fork into an existing id error = %v, want ErrProcessExists", err)
	}
	if _, err := m.ForkProcess("p", ""); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("fork with blank id error = %v, want ErrInvalidRequest", err)
	}
	userUsage, _ := m.UserUsage("u1")
	if userUsage.Processes != 1 || userUsage.LockedBytes != 0 {
		t.Fatalf("user usage after failed forks = %+v, want one empty process", userUsage)
	}
}

func TestExecImageRejectsUnknownProcess(t *testing.T) {
	m := newMlockArbiter(t, 4096)
	if _, err := m.ExecImage("ghost"); !errors.Is(err, impl.ErrProcessNotFound) {
		t.Fatalf("exec on unknown process error = %v, want ErrProcessNotFound", err)
	}
	mustRegisterUser(t, m, "u1", 32768)
	mustRegisterProcess(t, m, "p", "u1", 16384)
	info, err := m.ExecImage("p")
	if err != nil {
		t.Fatalf("ExecImage on empty process failed: %v", err)
	}
	if info.ProcessID != "p" || info.LockedBytes != 0 {
		t.Fatalf("exec result = %+v, want the unchanged empty process", info)
	}
}

func TestSnapshotRestorePreservesAccounting(t *testing.T) {
	m := newMlockArbiter(t, 4096)
	mustRegisterUser(t, m, "u1", 32768)
	mustRegisterProcess(t, m, "p1", "u1", 16384)
	mustRegisterProcess(t, m, "p2", "u1", 16384)
	mustLock(t, m, "p1", "a", "b")
	mustLock(t, m, "p2", "c")
	data, err := m.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newMlockArbiter(t, 4096)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	userUsage, err := restored.UserUsage("u1")
	if err != nil || userUsage.LockedBytes != 12288 || userUsage.Processes != 2 {
		t.Fatalf("restored user usage = %+v/%v, want 12288 bytes on two processes", userUsage, err)
	}
	first, err := restored.ProcessUsage("p1")
	if err != nil || first.LockedBytes != 8192 || first.Pages != 2 {
		t.Fatalf("restored p1 usage = %+v/%v, want two pages", first, err)
	}
	if locked, err := restored.PageState("p2", "c"); err != nil || !locked {
		t.Fatalf("restored page state = %v/%v, want c locked", locked, err)
	}
	if restored.Stats() != m.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), m.Stats())
	}
}

func TestRestoreRejectsMalformedSnapshotAndKeepsState(t *testing.T) {
	m := newMlockArbiter(t, 4096)
	mustRegisterUser(t, m, "u1", 32768)
	mustRegisterProcess(t, m, "p1", "u1", 16384)
	mustLock(t, m, "p1", "a")
	if err := m.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if err := m.Restore([]byte("not-an-mlock-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("garbage restore error = %v, want ErrBadSnapshot", err)
	}
	if locked, err := m.PageState("p1", "a"); err != nil || !locked {
		t.Fatalf("page state after bad restore = %v/%v, want a locked", locked, err)
	}
}

func TestConcurrentLocksRespectUserBudget(t *testing.T) {
	m := newMlockArbiter(t, 4096)
	mustRegisterUser(t, m, "u1", 8192)
	const workers = 16
	for i := 0; i < workers; i++ {
		mustRegisterProcess(t, m, fmt.Sprintf("p%02d", i), "u1", 8192)
	}
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, err := m.Lock(fmt.Sprintf("p%02d", n), []string{fmt.Sprintf("pg-%02d", n)})
			errs <- err
		}(i)
	}
	wg.Wait()
	close(errs)
	success, overBudget, other := 0, 0, 0
	for err := range errs {
		switch {
		case err == nil:
			success++
		case errors.Is(err, impl.ErrUserBudget):
			overBudget++
		default:
			other++
		}
	}
	if success != 2 || overBudget != workers-2 || other != 0 {
		t.Fatalf("concurrent lock results = success %d, over budget %d, other %d; want 2/14/0", success, overBudget, other)
	}
	userUsage, _ := m.UserUsage("u1")
	if userUsage.LockedBytes != 8192 {
		t.Fatalf("user locked bytes after contention = %d, want 8192", userUsage.LockedBytes)
	}
	total := 0
	for i := 0; i < workers; i++ {
		usage, err := m.ProcessUsage(fmt.Sprintf("p%02d", i))
		if err != nil {
			t.Fatalf("ProcessUsage(p%02d) failed: %v", i, err)
		}
		total += usage.LockedBytes
		if usage.LockedBytes != 0 && usage.LockedBytes != 4096 {
			t.Fatalf("process p%02d locked bytes = %d, want 0 or 4096", i, usage.LockedBytes)
		}
	}
	if total != 8192 {
		t.Fatalf("sum of process locked bytes = %d, want 8192", total)
	}
}
