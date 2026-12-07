package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch66-go-safety-sys-03"
)

func newNameArbiter(t *testing.T, maxEntries, maxKey int) *impl.CasefoldNameArbiter {
	t.Helper()
	return impl.NewCasefoldNameArbiter(impl.CasefoldConfig{MaxEntriesPerDir: maxEntries, MaxFoldKeyBytes: maxKey})
}

func mustDirectory(t *testing.T, c *impl.CasefoldNameArbiter, parentID string, spec impl.DirectorySpec) impl.DirectoryInfo {
	t.Helper()
	info, err := c.CreateDirectory(parentID, spec)
	if err != nil {
		t.Fatalf("CreateDirectory(%q, %+v) failed: %v", parentID, spec, err)
	}
	return info
}

func mustFile(t *testing.T, c *impl.CasefoldNameArbiter, dirID, name string) impl.NameEntry {
	t.Helper()
	entry, err := c.CreateFile(dirID, name)
	if err != nil {
		t.Fatalf("CreateFile(%q, %q) failed: %v", dirID, name, err)
	}
	return entry
}

func mustLookup(t *testing.T, c *impl.CasefoldNameArbiter, dirID, name string) impl.NameEntry {
	t.Helper()
	entry, ok, err := c.Lookup(dirID, name)
	if err != nil {
		t.Fatalf("Lookup(%q, %q) failed: %v", dirID, name, err)
	}
	if !ok {
		t.Fatalf("Lookup(%q, %q) found nothing, want %q", dirID, name, name)
	}
	return entry
}

func rosterVariant(mask int) string {
	base := "roster"
	out := make([]byte, len(base))
	for i := 0; i < len(base); i++ {
		ch := base[i]
		if mask&(1<<uint(i)) != 0 {
			ch = ch - 'a' + 'A'
		}
		out[i] = ch
	}
	return string(out)
}

func TestConfigAndRootDirectory(t *testing.T) {
	c := newNameArbiter(t, 8, 32)
	cfg := c.Config()
	if cfg.MaxEntriesPerDir != 8 || cfg.MaxFoldKeyBytes != 32 {
		t.Fatalf("Config() = %+v, want entry bound 8 and key bound 32", cfg)
	}
	root, ok := c.Directory(impl.RootDirID)
	if !ok {
		t.Fatal("root directory is missing")
	}
	if root.Folded || root.ParentID != "" || root.DirID != impl.RootDirID {
		t.Fatalf("root directory = %+v, want a non-folded parentless root", root)
	}
	docs := mustDirectory(t, c, impl.RootDirID, impl.DirectorySpec{DirID: "docs", Name: "Docs", Folded: true})
	if docs.DirID != "docs" || docs.Name != "Docs" || docs.ParentID != impl.RootDirID || !docs.Folded || docs.Entries != 0 {
		t.Fatalf("created directory = %+v, want folded docs under root", docs)
	}
	if _, err := c.CreateDirectory(impl.RootDirID, impl.DirectorySpec{DirID: "docs", Name: "Other"}); !errors.Is(err, impl.ErrDirExists) {
		t.Fatalf("duplicate directory error = %v, want ErrDirExists", err)
	}
	if _, err := c.CreateDirectory("missing", impl.DirectorySpec{DirID: "x", Name: "X"}); !errors.Is(err, impl.ErrDirNotFound) {
		t.Fatalf("unknown parent error = %v, want ErrDirNotFound", err)
	}
}

func TestNameValidationAndUnknownDirectory(t *testing.T) {
	c := newNameArbiter(t, 8, 32)
	if _, err := c.CreateFile(impl.RootDirID, ""); !errors.Is(err, impl.ErrInvalidName) {
		t.Fatalf("blank file name error = %v, want ErrInvalidName", err)
	}
	if _, err := c.CreateFile(impl.RootDirID, "a/b"); !errors.Is(err, impl.ErrInvalidName) {
		t.Fatalf("file name with separator error = %v, want ErrInvalidName", err)
	}
	for _, spec := range []impl.DirectorySpec{
		{DirID: "", Name: "Docs"},
		{DirID: "docs", Name: ""},
		{DirID: "docs", Name: "a/b"},
	} {
		if _, err := c.CreateDirectory(impl.RootDirID, spec); !errors.Is(err, impl.ErrInvalidName) {
			t.Fatalf("CreateDirectory(%+v) error = %v, want ErrInvalidName", spec, err)
		}
	}
	if _, err := c.CreateFile("ghost", "x"); !errors.Is(err, impl.ErrDirNotFound) {
		t.Fatalf("CreateFile in unknown directory error = %v, want ErrDirNotFound", err)
	}
	if _, _, err := c.Lookup("ghost", "x"); !errors.Is(err, impl.ErrDirNotFound) {
		t.Fatalf("Lookup in unknown directory error = %v, want ErrDirNotFound", err)
	}
	if stats := c.Stats(); stats != (impl.CasefoldStats{}) {
		t.Fatalf("stats after rejected names = %+v, want zero", stats)
	}
}

func TestNonFoldedDirectoryMatchesExactSpelling(t *testing.T) {
	c := newNameArbiter(t, 8, 32)
	entry := mustFile(t, c, impl.RootDirID, "Notes")
	if entry.Name != "Notes" || entry.FoldKey != "Notes" || entry.Kind != impl.EntryKindFile {
		t.Fatalf("created entry = %+v, want a file named Notes", entry)
	}
	found := mustLookup(t, c, impl.RootDirID, "Notes")
	if found.Name != "Notes" {
		t.Fatalf("Lookup returned %+v, want the registered spelling", found)
	}
	if _, ok, err := c.Lookup(impl.RootDirID, "notes"); err != nil {
		t.Fatalf("lowercase lookup failed: %v", err)
	} else if ok {
		t.Fatal("non-folded directory matched a differently cased name")
	}
	list, err := c.List(impl.RootDirID)
	if err != nil || len(list) != 1 || list[0].Name != "Notes" {
		t.Fatalf("List = %+v/%v, want one entry named Notes", list, err)
	}
}

func TestFoldedDirectoryLookupIgnoresCase(t *testing.T) {
	c := newNameArbiter(t, 8, 32)
	cfg := mustDirectory(t, c, impl.RootDirID, impl.DirectorySpec{DirID: "cfg", Name: "Cfg", Folded: true})
	entry := mustFile(t, c, cfg.DirID, "Log.Txt")
	if entry.FoldKey != "log.txt" {
		t.Fatalf("fold key = %q, want log.txt", entry.FoldKey)
	}
	for _, name := range []string{"log.txt", "LOG.TXT", "lOg.TxT"} {
		found := mustLookup(t, c, cfg.DirID, name)
		if found.Name != "Log.Txt" {
			t.Fatalf("Lookup(%q) returned name %q, want the original Log.Txt", name, found.Name)
		}
	}
	list, err := c.List(cfg.DirID)
	if err != nil || len(list) != 1 || list[0].Name != "Log.Txt" {
		t.Fatalf("List = %+v/%v, want one Log.Txt entry", list, err)
	}
	if stats := c.Stats(); stats.Files != 1 || stats.FoldedDirs != 1 {
		t.Fatalf("stats = %+v, want one file and one folded directory", stats)
	}
}

func TestCreateConflictKeepsExistingEntry(t *testing.T) {
	c := newNameArbiter(t, 8, 32)
	cfg := mustDirectory(t, c, impl.RootDirID, impl.DirectorySpec{DirID: "cfg", Name: "Cfg", Folded: true})
	mustFile(t, c, cfg.DirID, "Report")
	if _, err := c.CreateFile(cfg.DirID, "report"); !errors.Is(err, impl.ErrNameConflict) {
		t.Fatalf("conflicting create error = %v, want ErrNameConflict", err)
	}
	if _, err := c.CreateFile(cfg.DirID, "REPORT"); !errors.Is(err, impl.ErrNameConflict) {
		t.Fatalf("second conflicting create error = %v, want ErrNameConflict", err)
	}
	list, err := c.List(cfg.DirID)
	if err != nil || len(list) != 1 || list[0].Name != "Report" {
		t.Fatalf("List after conflicts = %+v/%v, want only Report", list, err)
	}
	if stats := c.Stats(); stats.Files != 1 || stats.Entries != 2 {
		t.Fatalf("stats after conflicts = %+v, want one file and two entries", stats)
	}
}

func TestCaseOnlyRenameKeepsRegisteredName(t *testing.T) {
	c := newNameArbiter(t, 8, 32)
	cfg := mustDirectory(t, c, impl.RootDirID, impl.DirectorySpec{DirID: "cfg", Name: "Cfg", Folded: true})
	mustFile(t, c, cfg.DirID, "Report")
	entry, err := c.Rename(cfg.DirID, "report", "REPORT")
	if err != nil {
		t.Fatalf("case-only rename failed: %v", err)
	}
	if entry.Name != "Report" || entry.FoldKey != "report" {
		t.Fatalf("case-only rename result = %+v, want the original Report", entry)
	}
	found := mustLookup(t, c, cfg.DirID, "Report")
	if found.Name != "Report" {
		t.Fatalf("Lookup after case-only rename = %+v, want Report", found)
	}
	if list, err := c.List(cfg.DirID); err != nil || len(list) != 1 || list[0].Name != "Report" {
		t.Fatalf("List after case-only rename = %+v/%v, want one Report", list, err)
	}
}

func TestRenameToDifferentFoldKeyUpdatesName(t *testing.T) {
	c := newNameArbiter(t, 8, 32)
	cfg := mustDirectory(t, c, impl.RootDirID, impl.DirectorySpec{DirID: "cfg", Name: "Cfg", Folded: true})
	mustFile(t, c, cfg.DirID, "Report")
	entry, err := c.Rename(cfg.DirID, "report", "Summary")
	if err != nil {
		t.Fatalf("rename to a new fold key failed: %v", err)
	}
	if entry.Name != "Summary" || entry.FoldKey != "summary" {
		t.Fatalf("rename result = %+v, want Summary with key summary", entry)
	}
	if _, ok, err := c.Lookup(cfg.DirID, "Report"); err != nil {
		t.Fatalf("old-name lookup failed: %v", err)
	} else if ok {
		t.Fatal("old name still resolves after rename")
	}
	mustLookup(t, c, cfg.DirID, "SUMMARY")
}

func TestRenameConflictsWithOtherEntry(t *testing.T) {
	c := newNameArbiter(t, 8, 32)
	cfg := mustDirectory(t, c, impl.RootDirID, impl.DirectorySpec{DirID: "cfg", Name: "Cfg", Folded: true})
	mustFile(t, c, cfg.DirID, "Alpha")
	mustFile(t, c, cfg.DirID, "Beta")
	if _, err := c.Rename(cfg.DirID, "Alpha", "beta"); !errors.Is(err, impl.ErrNameConflict) {
		t.Fatalf("conflicting rename error = %v, want ErrNameConflict", err)
	}
	if list, err := c.List(cfg.DirID); err != nil || len(list) != 2 {
		t.Fatalf("List after conflicting rename = %+v/%v, want both entries", list, err)
	}
	mustLookup(t, c, cfg.DirID, "Alpha")
	mustLookup(t, c, cfg.DirID, "Beta")
}

func TestFoldScopeIsNotInherited(t *testing.T) {
	c := newNameArbiter(t, 8, 32)
	parent := mustDirectory(t, c, impl.RootDirID, impl.DirectorySpec{DirID: "cfg", Name: "Cfg", Folded: true})
	child := mustDirectory(t, c, parent.DirID, impl.DirectorySpec{DirID: "sub", Name: "Sub", Folded: false})
	mustFile(t, c, parent.DirID, "Log")
	mustLookup(t, c, parent.DirID, "log")
	mustFile(t, c, child.DirID, "Mixed")
	if _, ok, err := c.Lookup(child.DirID, "mixed"); err != nil {
		t.Fatalf("child lookup failed: %v", err)
	} else if ok {
		t.Fatal("child directory inherited the parent's fold mode")
	}
	found := mustLookup(t, c, child.DirID, "Mixed")
	if found.Name != "Mixed" {
		t.Fatalf("child lookup returned %+v, want Mixed", found)
	}
	if info, ok := c.Directory(child.DirID); !ok || info.Folded {
		t.Fatalf("child directory info = %+v/%v, want non-folded", info, ok)
	}
}

func TestEntryBudgetRejectsWithoutRegistration(t *testing.T) {
	c := newNameArbiter(t, 2, 32)
	mustFile(t, c, impl.RootDirID, "One")
	mustFile(t, c, impl.RootDirID, "Two")
	if _, err := c.CreateFile(impl.RootDirID, "Three"); !errors.Is(err, impl.ErrEntryBudget) {
		t.Fatalf("third create error = %v, want ErrEntryBudget", err)
	}
	if list, err := c.List(impl.RootDirID); err != nil || len(list) != 2 {
		t.Fatalf("List at budget = %+v/%v, want two entries", list, err)
	}
	if _, ok, err := c.Lookup(impl.RootDirID, "Three"); err != nil {
		t.Fatalf("lookup of rejected entry failed: %v", err)
	} else if ok {
		t.Fatal("budget-rejected entry was registered")
	}
}

func TestFoldKeyLengthBudget(t *testing.T) {
	c := newNameArbiter(t, 8, 4)
	mustFile(t, c, impl.RootDirID, "abcd")
	if _, err := c.CreateFile(impl.RootDirID, "abcde"); !errors.Is(err, impl.ErrNameTooLong) {
		t.Fatalf("overlong key error = %v, want ErrNameTooLong", err)
	}
	cfg := mustDirectory(t, c, impl.RootDirID, impl.DirectorySpec{DirID: "cfg", Name: "Cfg", Folded: true})
	mustFile(t, c, cfg.DirID, "ABC")
	if _, err := c.CreateFile(cfg.DirID, "ABCDE"); !errors.Is(err, impl.ErrNameTooLong) {
		t.Fatalf("overlong folded key error = %v, want ErrNameTooLong", err)
	}
	if stats := c.Stats(); stats.Files != 2 {
		t.Fatalf("stats after length checks = %+v, want two files", stats)
	}
}

func TestDeleteRemovesRegisteredEntry(t *testing.T) {
	c := newNameArbiter(t, 8, 32)
	mustFile(t, c, impl.RootDirID, "Keeper")
	mustFile(t, c, impl.RootDirID, "Gone")
	removed, err := c.Delete(impl.RootDirID, "Gone")
	if err != nil {
		t.Fatalf("Delete failed: %v", err)
	}
	if removed.Name != "Gone" {
		t.Fatalf("deleted entry = %+v, want Gone", removed)
	}
	if _, ok, err := c.Lookup(impl.RootDirID, "Gone"); err != nil {
		t.Fatalf("lookup after delete failed: %v", err)
	} else if ok {
		t.Fatal("deleted entry still resolves")
	}
	if _, err := c.Delete(impl.RootDirID, "Gone"); !errors.Is(err, impl.ErrNameNotFound) {
		t.Fatalf("second delete error = %v, want ErrNameNotFound", err)
	}
	if _, err := c.Delete("ghost", "Gone"); !errors.Is(err, impl.ErrDirNotFound) {
		t.Fatalf("delete in unknown directory error = %v, want ErrDirNotFound", err)
	}
	if list, err := c.List(impl.RootDirID); err != nil || len(list) != 1 || list[0].Name != "Keeper" {
		t.Fatalf("List after delete = %+v/%v, want only Keeper", list, err)
	}
}

func TestSnapshotRestorePreservesOriginalNamesAndFoldModes(t *testing.T) {
	c := newNameArbiter(t, 8, 32)
	mustFile(t, c, impl.RootDirID, "Readme")
	cfg := mustDirectory(t, c, impl.RootDirID, impl.DirectorySpec{DirID: "cfg", Name: "Cfg", Folded: true})
	mustFile(t, c, cfg.DirID, "Log.Txt")
	sub := mustDirectory(t, c, cfg.DirID, impl.DirectorySpec{DirID: "sub", Name: "Sub", Folded: false})
	mustFile(t, c, sub.DirID, "Data")
	data, err := c.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newNameArbiter(t, 8, 32)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	found := mustLookup(t, restored, "cfg", "LOG.TXT")
	if found.Name != "Log.Txt" {
		t.Fatalf("restored folded lookup = %+v, want Log.Txt", found)
	}
	if info, ok := restored.Directory("sub"); !ok || info.Folded {
		t.Fatalf("restored sub directory = %+v/%v, want non-folded", info, ok)
	}
	if _, ok, err := restored.Lookup("sub", "data"); err != nil {
		t.Fatalf("restored sub lookup failed: %v", err)
	} else if ok {
		t.Fatal("restored sub directory matched a different case")
	}
	if restored.Stats() != c.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), c.Stats())
	}
}

func TestRestoreRejectsMalformedSnapshotAndKeepsState(t *testing.T) {
	c := newNameArbiter(t, 8, 32)
	mustFile(t, c, impl.RootDirID, "Keep")
	if err := c.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if err := c.Restore([]byte("not-a-name-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("garbage restore error = %v, want ErrBadSnapshot", err)
	}
	mustLookup(t, c, impl.RootDirID, "Keep")
	if list, err := c.List(impl.RootDirID); err != nil || len(list) != 1 {
		t.Fatalf("List after bad restore = %+v/%v, want one entry", list, err)
	}
}

func TestConcurrentCreateSameFoldKeyHasSingleWinner(t *testing.T) {
	c := newNameArbiter(t, 64, 32)
	cfg := mustDirectory(t, c, impl.RootDirID, impl.DirectorySpec{DirID: "cfg", Name: "Cfg", Folded: true})
	const workers = 32
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(mask int) {
			defer wg.Done()
			_, err := c.CreateFile(cfg.DirID, rosterVariant(mask))
			errs <- err
		}(i)
	}
	wg.Wait()
	close(errs)
	success, conflicts, other := 0, 0, 0
	for err := range errs {
		switch {
		case err == nil:
			success++
		case errors.Is(err, impl.ErrNameConflict):
			conflicts++
		default:
			other++
		}
	}
	if success != 1 || conflicts != workers-1 || other != 0 {
		t.Fatalf("concurrent create results = success %d, conflict %d, other %d; want 1/31/0", success, conflicts, other)
	}
	list, err := c.List(cfg.DirID)
	if err != nil || len(list) != 1 {
		t.Fatalf("List after concurrent creates = %+v/%v, want one entry", list, err)
	}
	if list[0].FoldKey != "roster" {
		t.Fatalf("winning fold key = %q, want roster", list[0].FoldKey)
	}
}
