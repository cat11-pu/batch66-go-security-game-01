package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch66-go-safety-sys-04"
)

func newOwnershipGuard(t *testing.T, maxFiles int) *impl.ChownTransitionGuard {
	t.Helper()
	return impl.NewChownTransitionGuard(impl.ChownConfig{MaxFiles: maxFiles})
}

func mustAddGroup(t *testing.T, g *impl.ChownTransitionGuard, gid int) {
	t.Helper()
	if err := g.AddGroup(gid); err != nil {
		t.Fatalf("AddGroup(%d) failed: %v", gid, err)
	}
}

func mustRegisterFile(t *testing.T, g *impl.ChownTransitionGuard, fileID string, owner, group int, mode uint32) impl.FileRecord {
	t.Helper()
	record, err := g.RegisterFile(fileID, owner, group, mode)
	if err != nil {
		t.Fatalf("RegisterFile(%q) failed: %v", fileID, err)
	}
	return record
}

func mustChown(t *testing.T, g *impl.ChownTransitionGuard, req impl.ChownRequest) impl.ChownResult {
	t.Helper()
	result, err := g.Chown(req)
	if err != nil {
		t.Fatalf("Chown(%+v) failed: %v", req, err)
	}
	return result
}

func intValue(v int) *int {
	return &v
}

func TestConfigAndKnownGroups(t *testing.T) {
	g := newOwnershipGuard(t, 3)
	if cfg := g.Config(); cfg.MaxFiles != 3 {
		t.Fatalf("Config() = %+v, want file bound 3", cfg)
	}
	mustAddGroup(t, g, 10)
	if err := g.AddGroup(10); !errors.Is(err, impl.ErrGroupExists) {
		t.Fatalf("duplicate group error = %v, want ErrGroupExists", err)
	}
	if err := g.AddGroup(-1); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative group error = %v, want ErrInvalidRequest", err)
	}
	mustAddGroup(t, g, 20)
	groups := g.KnownGroups()
	if len(groups) != 2 || groups[0] != 10 || groups[1] != 20 {
		t.Fatalf("KnownGroups() = %v, want [10 20]", groups)
	}
	if _, ok := g.Stat("missing"); ok {
		t.Fatal("Stat found an unregistered file")
	}
}

func TestRegisterFileValidatesAllFields(t *testing.T) {
	g := newOwnershipGuard(t, 2)
	mustAddGroup(t, g, 10)
	mustAddGroup(t, g, 20)
	record := mustRegisterFile(t, g, "f1", 100, 10, 0o644)
	if record.FileID != "f1" || record.Owner != 100 || record.Group != 10 || record.Mode != 0o644 {
		t.Fatalf("registered record = %+v, want f1/100/10/0644", record)
	}
	if _, err := g.RegisterFile("f1", 200, 10, 0o600); !errors.Is(err, impl.ErrFileExists) {
		t.Fatalf("duplicate file error = %v, want ErrFileExists", err)
	}
	if _, err := g.RegisterFile("", 100, 10, 0o600); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank file id error = %v, want ErrInvalidRequest", err)
	}
	if _, err := g.RegisterFile("f9", 100, 99, 0o600); !errors.Is(err, impl.ErrGroupUnknown) {
		t.Fatalf("unknown group error = %v, want ErrGroupUnknown", err)
	}
	if _, err := g.RegisterFile("f9", 100, 10, 0o17777); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("mode with foreign bits error = %v, want ErrInvalidRequest", err)
	}
	mustRegisterFile(t, g, "f2", 200, 20, 0o600)
	if _, err := g.RegisterFile("f3", 300, 10, 0o600); !errors.Is(err, impl.ErrFileBudget) {
		t.Fatalf("third file error = %v, want ErrFileBudget", err)
	}
	if stats := g.Stats(); stats.Files != 2 {
		t.Fatalf("stats = %+v, want two files", stats)
	}
}

func TestPrivilegedOwnerChangeClearsSetIDBits(t *testing.T) {
	g := newOwnershipGuard(t, 4)
	mustAddGroup(t, g, 10)
	mustAddGroup(t, g, 20)
	mustRegisterFile(t, g, "f1", 100, 10, 0o6755)
	result := mustChown(t, g, impl.ChownRequest{
		FileID:   "f1",
		Actor:    impl.Identity{UID: 0, Privileged: true},
		NewOwner: intValue(200),
	})
	if !result.ChangedOwner || result.ChangedGroup || !result.ClearedSetID {
		t.Fatalf("owner transition result = %+v, want an owner change that clears set id bits", result)
	}
	if result.Record.Owner != 200 || result.Record.Group != 10 || result.Record.Mode != 0o755 {
		t.Fatalf("record after owner change = %+v, want owner 200 group 10 mode 0755", result.Record)
	}
	stored, ok := g.Stat("f1")
	if !ok || stored != result.Record {
		t.Fatalf("stored record = %+v/%v, want %+v", stored, ok, result.Record)
	}
}

func TestNonPrivilegedOwnerChangeDenied(t *testing.T) {
	g := newOwnershipGuard(t, 4)
	mustAddGroup(t, g, 10)
	mustAddGroup(t, g, 20)
	mustRegisterFile(t, g, "f1", 100, 10, 0o4755)
	_, err := g.Chown(impl.ChownRequest{
		FileID:   "f1",
		Actor:    impl.Identity{UID: 100, GIDs: []int{10}},
		NewOwner: intValue(200),
	})
	if !errors.Is(err, impl.ErrPrivilegeRequired) {
		t.Fatalf("non-privileged owner change error = %v, want ErrPrivilegeRequired", err)
	}
	stored, ok := g.Stat("f1")
	if !ok || stored.Owner != 100 || stored.Mode != 0o4755 {
		t.Fatalf("record after denied owner change = %+v/%v, want unchanged owner and mode", stored, ok)
	}
}

func TestOwnerChangesGroupWithinOwnGroupSet(t *testing.T) {
	g := newOwnershipGuard(t, 4)
	mustAddGroup(t, g, 10)
	mustAddGroup(t, g, 20)
	mustRegisterFile(t, g, "f1", 100, 10, 0o7777)
	result := mustChown(t, g, impl.ChownRequest{
		FileID:   "f1",
		Actor:    impl.Identity{UID: 100, GIDs: []int{20}},
		NewGroup: intValue(20),
	})
	if result.ChangedOwner || !result.ChangedGroup || !result.ClearedSetID {
		t.Fatalf("group transition result = %+v, want a group change that clears set id bits", result)
	}
	if result.Record.Group != 20 || result.Record.Owner != 100 {
		t.Fatalf("record after group change = %+v, want owner 100 group 20", result.Record)
	}
	if want := uint32(0o1777); result.Record.Mode != want {
		t.Fatalf("mode after group change = %#o, want %#o with sticky and permission bits", result.Record.Mode, want)
	}
}

func TestNonOwnerGroupChangeDenied(t *testing.T) {
	g := newOwnershipGuard(t, 4)
	mustAddGroup(t, g, 10)
	mustAddGroup(t, g, 20)
	mustRegisterFile(t, g, "f1", 100, 10, 0o664)
	_, err := g.Chown(impl.ChownRequest{
		FileID:   "f1",
		Actor:    impl.Identity{UID: 200, GIDs: []int{20}},
		NewGroup: intValue(20),
	})
	if !errors.Is(err, impl.ErrNotOwner) {
		t.Fatalf("non-owner group change error = %v, want ErrNotOwner", err)
	}
	stored, _ := g.Stat("f1")
	if stored.Group != 10 || stored.Owner != 100 {
		t.Fatalf("record after denied group change = %+v, want owner 100 group 10", stored)
	}
}

func TestGroupOutsideActorSetDenied(t *testing.T) {
	g := newOwnershipGuard(t, 4)
	mustAddGroup(t, g, 10)
	mustAddGroup(t, g, 20)
	mustRegisterFile(t, g, "f1", 100, 10, 0o664)
	_, err := g.Chown(impl.ChownRequest{
		FileID:   "f1",
		Actor:    impl.Identity{UID: 100, GIDs: []int{10}},
		NewGroup: intValue(20),
	})
	if !errors.Is(err, impl.ErrGroupNotPermitted) {
		t.Fatalf("foreign group change error = %v, want ErrGroupNotPermitted", err)
	}
	stored, _ := g.Stat("f1")
	if stored.Group != 10 {
		t.Fatalf("record after denied foreign group = %+v, want group 10", stored)
	}
}

func TestUnknownTargetGroupDeniedEvenForPrivilegedActor(t *testing.T) {
	g := newOwnershipGuard(t, 4)
	mustAddGroup(t, g, 10)
	mustRegisterFile(t, g, "f1", 100, 10, 0o6755)
	_, err := g.Chown(impl.ChownRequest{
		FileID:   "f1",
		Actor:    impl.Identity{UID: 0, Privileged: true},
		NewGroup: intValue(99),
	})
	if !errors.Is(err, impl.ErrGroupUnknown) {
		t.Fatalf("unknown target group error = %v, want ErrGroupUnknown", err)
	}
	stored, _ := g.Stat("f1")
	if stored.Group != 10 || stored.Mode != 0o6755 {
		t.Fatalf("record after unknown target group = %+v, want unchanged group and mode", stored)
	}
}

func TestNoOpChownPreservesSetIDBits(t *testing.T) {
	g := newOwnershipGuard(t, 4)
	mustAddGroup(t, g, 10)
	mustRegisterFile(t, g, "f1", 100, 10, 0o6755)
	result := mustChown(t, g, impl.ChownRequest{
		FileID:   "f1",
		Actor:    impl.Identity{UID: 100, GIDs: []int{10}},
		NewOwner: intValue(100),
		NewGroup: intValue(10),
	})
	if result.ChangedOwner || result.ChangedGroup || result.ClearedSetID {
		t.Fatalf("no-op result = %+v, want no reported changes", result)
	}
	if result.Record.Mode != 0o6755 || result.Record.Owner != 100 || result.Record.Group != 10 {
		t.Fatalf("no-op record = %+v, want the original owner, group and mode", result.Record)
	}
}

func TestCombinedChangeIsAtomicAndOrdered(t *testing.T) {
	g := newOwnershipGuard(t, 4)
	mustAddGroup(t, g, 10)
	mustAddGroup(t, g, 20)
	mustRegisterFile(t, g, "f1", 100, 10, 0o6755)
	actor := impl.Identity{UID: 0, Privileged: true}
	_, err := g.Chown(impl.ChownRequest{
		FileID:   "f1",
		Actor:    actor,
		NewOwner: intValue(200),
		NewGroup: intValue(99),
	})
	if !errors.Is(err, impl.ErrGroupUnknown) {
		t.Fatalf("combined invalid group error = %v, want ErrGroupUnknown", err)
	}
	stored, _ := g.Stat("f1")
	if stored.Owner != 100 || stored.Group != 10 || stored.Mode != 0o6755 {
		t.Fatalf("record after failed combined change = %+v, want nothing applied", stored)
	}
	result := mustChown(t, g, impl.ChownRequest{
		FileID:   "f1",
		Actor:    actor,
		NewOwner: intValue(200),
		NewGroup: intValue(20),
	})
	if !result.ChangedOwner || !result.ChangedGroup || !result.ClearedSetID {
		t.Fatalf("combined result = %+v, want both fields changed and set id bits cleared", result)
	}
	if result.Record.Owner != 200 || result.Record.Group != 20 || result.Record.Mode != 0o755 {
		t.Fatalf("combined record = %+v, want owner 200 group 20 mode 0755", result.Record)
	}
}

func TestFilesAndStats(t *testing.T) {
	g := newOwnershipGuard(t, 4)
	mustAddGroup(t, g, 10)
	mustAddGroup(t, g, 20)
	mustRegisterFile(t, g, "a", 100, 10, 0o4755)
	mustRegisterFile(t, g, "b", 200, 20, 0o644)
	mustChown(t, g, impl.ChownRequest{
		FileID:   "a",
		Actor:    impl.Identity{UID: 0, Privileged: true},
		NewOwner: intValue(300),
	})
	mustChown(t, g, impl.ChownRequest{
		FileID:   "b",
		Actor:    impl.Identity{UID: 200, GIDs: []int{10}},
		NewGroup: intValue(10),
	})
	files := g.Files()
	if len(files) != 2 || files[0].FileID != "a" || files[1].FileID != "b" {
		t.Fatalf("Files() = %+v, want a then b", files)
	}
	stats := g.Stats()
	if stats.Files != 2 || stats.Owners != 2 || stats.Groups != 1 || stats.SetIDClears != 1 {
		t.Fatalf("Stats() = %+v, want 2 files, 2 owners, 1 group and 1 clear", stats)
	}
	if files[0].Mode != 0o755 || files[1].Mode != 0o644 {
		t.Fatalf("recorded modes = %#o/%#o, want 0755/0644", files[0].Mode, files[1].Mode)
	}
}

func TestSnapshotRestorePreservesRecordsAndGroups(t *testing.T) {
	g := newOwnershipGuard(t, 4)
	mustAddGroup(t, g, 10)
	mustAddGroup(t, g, 20)
	mustRegisterFile(t, g, "f1", 100, 10, 0o6755)
	mustChown(t, g, impl.ChownRequest{
		FileID:   "f1",
		Actor:    impl.Identity{UID: 0, Privileged: true},
		NewOwner: intValue(200),
	})
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newOwnershipGuard(t, 4)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	stored, ok := restored.Stat("f1")
	if !ok || stored.Owner != 200 || stored.Group != 10 || stored.Mode != 0o755 {
		t.Fatalf("restored record = %+v/%v, want owner 200 group 10 mode 0755", stored, ok)
	}
	groups := restored.KnownGroups()
	if len(groups) != 2 || groups[0] != 10 || groups[1] != 20 {
		t.Fatalf("restored groups = %v, want [10 20]", groups)
	}
	if restored.Stats() != g.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), g.Stats())
	}
	result := mustChown(t, restored, impl.ChownRequest{
		FileID:   "f1",
		Actor:    impl.Identity{UID: 0, Privileged: true},
		NewOwner: intValue(300),
	})
	if result.Record.Owner != 300 {
		t.Fatalf("owner after restored transition = %+v, want 300", result.Record)
	}
}

func TestRestoreRejectsMalformedSnapshotAndKeepsState(t *testing.T) {
	g := newOwnershipGuard(t, 4)
	mustAddGroup(t, g, 10)
	mustRegisterFile(t, g, "f1", 100, 10, 0o6755)
	if err := g.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if err := g.Restore([]byte("not-an-ownership-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("garbage restore error = %v, want ErrBadSnapshot", err)
	}
	stored, ok := g.Stat("f1")
	if !ok || stored.Mode != 0o6755 {
		t.Fatalf("record after bad restore = %+v/%v, want the original mode", stored, ok)
	}
	if groups := g.KnownGroups(); len(groups) != 1 || groups[0] != 10 {
		t.Fatalf("groups after bad restore = %v, want [10]", groups)
	}
}

func TestConcurrentOwnerChangesStayAtomic(t *testing.T) {
	g := newOwnershipGuard(t, 4)
	mustAddGroup(t, g, 10)
	mustRegisterFile(t, g, "f1", 100, 10, 0o6755)
	const workers = 24
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(target int) {
			defer wg.Done()
			_, err := g.Chown(impl.ChownRequest{
				FileID:   "f1",
				Actor:    impl.Identity{UID: 0, Privileged: true},
				NewOwner: intValue(target),
			})
			errs <- err
		}(200 + i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent owner change error = %v, want nil", err)
		}
	}
	stored, ok := g.Stat("f1")
	if !ok {
		t.Fatal("file disappeared after concurrent owner changes")
	}
	if stored.Owner < 200 || stored.Owner >= 200+workers {
		t.Fatalf("final owner = %d, want one of the requested owners", stored.Owner)
	}
	if stored.Mode&(impl.ModeSetUID|impl.ModeSetGID) != 0 {
		t.Fatalf("final mode = %#o, want set id bits cleared", stored.Mode)
	}
	if stats := g.Stats(); stats.SetIDClears != 1 {
		t.Fatalf("set id clears = %d, want exactly 1", stats.SetIDClears)
	}
}

func TestConcurrentGroupChangesStayAtomic(t *testing.T) {
	g := newOwnershipGuard(t, 4)
	mustAddGroup(t, g, 10)
	mustAddGroup(t, g, 20)
	mustAddGroup(t, g, 30)
	mustRegisterFile(t, g, "f1", 100, 10, 0o2775)
	const workers = 16
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(target int) {
			defer wg.Done()
			_, err := g.Chown(impl.ChownRequest{
				FileID:   "f1",
				Actor:    impl.Identity{UID: 100, GIDs: []int{20, 30}},
				NewGroup: intValue(target),
			})
			errs <- err
		}(20 + (i%2)*10)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent group change error = %v, want nil", err)
		}
	}
	stored, ok := g.Stat("f1")
	if !ok {
		t.Fatal("file disappeared after concurrent group changes")
	}
	if stored.Owner != 100 {
		t.Fatalf("final owner = %d, want 100", stored.Owner)
	}
	if stored.Group != 20 && stored.Group != 30 {
		t.Fatalf("final group = %d, want 20 or 30", stored.Group)
	}
	if stored.Mode&impl.ModeSetGID != 0 {
		t.Fatalf("final mode = %#o, want the set group id bit cleared", stored.Mode)
	}
	if stats := g.Stats(); stats.SetIDClears != 1 {
		t.Fatalf("set id clears = %d, want exactly 1", stats.SetIDClears)
	}
}
