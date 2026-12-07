package task_test

import (
	"bytes"
	"errors"
	"reflect"
	"sync"
	"testing"

	task "gsb/batch66-go-safety-sys-01"
)

func newLedger(t *testing.T, maxPages, maxPrivate, pageSize int) *task.MmapCowPageLedger {
	t.Helper()
	l, err := task.NewMmapCowPageLedger(task.LedgerConfig{
		MaxPages:        maxPages,
		MaxPrivatePages: maxPrivate,
		PageSize:        pageSize,
	})
	if err != nil {
		t.Fatalf("NewMmapCowPageLedger: %v", err)
	}
	if l == nil {
		t.Fatal("NewMmapCowPageLedger returned nil ledger")
	}
	return l
}

func mustMap(t *testing.T, l *task.MmapCowPageLedger, name string, pages int) *task.MappingHandle {
	t.Helper()
	h, err := l.Map(name, pages)
	if err != nil {
		t.Fatalf("Map(%q, %d): %v", name, pages, err)
	}
	if h == nil {
		t.Fatalf("Map(%q, %d) returned nil handle", name, pages)
	}
	return h
}

func mustWrite(t *testing.T, l *task.MmapCowPageLedger, h *task.MappingHandle, page int, data []byte) {
	t.Helper()
	if err := l.Write(h, page, data); err != nil {
		t.Fatalf("Write(page=%d, data=%q): %v", page, data, err)
	}
}

func TestNewLedgerConfigValidation(t *testing.T) {
	bad := []task.LedgerConfig{
		{MaxPages: 0, MaxPrivatePages: 1, PageSize: 64},
		{MaxPages: 4, MaxPrivatePages: -1, PageSize: 64},
		{MaxPages: 4, MaxPrivatePages: 1, PageSize: 0},
		{MaxPages: 4, MaxPrivatePages: 1, PageSize: 1 << 21},
	}
	for _, cfg := range bad {
		l, err := task.NewMmapCowPageLedger(cfg)
		if !errors.Is(err, task.ErrInvalidConfig) || l != nil {
			t.Fatalf("NewMmapCowPageLedger(%+v) = (%v, %v), want (nil, ErrInvalidConfig)", cfg, l, err)
		}
	}

	l := newLedger(t, 8, 4, 64)
	if got, err := l.PrivatePageCount(); err != nil || got != 0 {
		t.Fatalf("PrivatePageCount() = (%d, %v), want (0, nil)", got, err)
	}
	if got, err := l.Stats(); err != nil || got != (task.LedgerStats{}) {
		t.Fatalf("Stats() = (%+v, %v), want zero stats", got, err)
	}
	snap, err := l.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot(): %v", err)
	}
	if snap.MaxPages != 8 || snap.PageSize != 64 || snap.PrivateBudget != 4 || snap.PrivatePages != 0 {
		t.Fatalf("Snapshot() = %+v, want maxPages=8 pageSize=64 budget=4 private=0", snap)
	}
	if names, err := l.MappingNames(); err != nil || len(names) != 0 {
		t.Fatalf("MappingNames() = (%v, %v), want empty", names, err)
	}
}

func TestMapRegistersSharedPages(t *testing.T) {
	l := newLedger(t, 8, 4, 64)
	h := mustMap(t, l, "heap", 5)

	name, err := h.Name()
	if err != nil || name != "heap" {
		t.Fatalf("handle.Name() = (%q, %v), want (\"heap\", nil)", name, err)
	}
	gen, err := h.Generation()
	if err != nil || gen != 1 {
		t.Fatalf("handle.Generation() = (%d, %v), want (1, nil)", gen, err)
	}
	pages, err := h.PageCount()
	if err != nil || pages != 5 {
		t.Fatalf("handle.PageCount() = (%d, %v), want (5, nil)", pages, err)
	}
	for page := 0; page < 5; page++ {
		state, err := l.PageState(h, page)
		if err != nil || state != task.PageShared {
			t.Fatalf("PageState(%d) = (%d, %v), want PageShared", page, state, err)
		}
	}
	data, state, err := l.Read(h, 4)
	if err != nil || state != task.PageShared {
		t.Fatalf("Read(4) = (%d bytes, %d, %v), want a shared read", len(data), state, err)
	}
	if len(data) != 64 || !bytes.Equal(data, make([]byte, 64)) {
		t.Fatalf("Read(4) returned %d bytes, want zero filled 64", len(data))
	}
	if _, err := l.Map("heap", 1); !errors.Is(err, task.ErrMappingExists) {
		t.Fatalf("duplicate Map error = %v, want ErrMappingExists", err)
	}
	if _, err := l.Map("", 1); !errors.Is(err, task.ErrInvalidMapping) {
		t.Fatalf("empty name Map error = %v, want ErrInvalidMapping", err)
	}
	if _, err := l.Map("zero", 0); !errors.Is(err, task.ErrMappingPageLimit) {
		t.Fatalf("zero page Map error = %v, want ErrMappingPageLimit", err)
	}
	if _, err := l.Map("big", 9); !errors.Is(err, task.ErrMappingPageLimit) {
		t.Fatalf("oversized Map error = %v, want ErrMappingPageLimit", err)
	}
	gotGen, err := l.Generation("heap")
	if err != nil || gotGen != 1 {
		t.Fatalf("Generation(\"heap\") = (%d, %v), want (1, nil)", gotGen, err)
	}
	names, err := l.MappingNames()
	if err != nil || !reflect.DeepEqual(names, []string{"heap"}) {
		t.Fatalf("MappingNames() = (%v, %v), want [heap]", names, err)
	}
	if count, err := l.PrivatePageCount(); err != nil || count != 0 {
		t.Fatalf("PrivatePageCount() = (%d, %v), want 0", count, err)
	}
	stats, err := l.Stats()
	if err != nil || stats.Maps != 1 {
		t.Fatalf("Stats().Maps = %d (err %v), want 1", stats.Maps, err)
	}
}

func TestReadSharedPage(t *testing.T) {
	l := newLedger(t, 4, 2, 32)
	h := mustMap(t, l, "ro", 3)

	data, state, err := l.Read(h, 1)
	if err != nil || state != task.PageShared {
		t.Fatalf("Read(1) = (%d bytes, %d, %v), want shared page", len(data), state, err)
	}
	if len(data) != 32 || !bytes.Equal(data, make([]byte, 32)) {
		t.Fatalf("Read(1) returned %d bytes, want zero filled 32", len(data))
	}
	if _, _, err := l.Read(h, 3); !errors.Is(err, task.ErrInvalidPage) {
		t.Fatalf("Read(3) error = %v, want ErrInvalidPage", err)
	}
	if _, _, err := l.Read(nil, 0); !errors.Is(err, task.ErrInvalidHandle) {
		t.Fatalf("Read(nil) error = %v, want ErrInvalidHandle", err)
	}
	stats, err := l.Stats()
	if err != nil || stats.Reads != 1 {
		t.Fatalf("Stats().Reads = %d (err %v), want 1", stats.Reads, err)
	}
}

func TestWriteCowsSharedPageOnce(t *testing.T) {
	l := newLedger(t, 4, 4, 32)
	h := mustMap(t, l, "cow", 2)

	mustWrite(t, l, h, 1, []byte("beta"))
	state, err := l.PageState(h, 1)
	if err != nil || state != task.PagePrivateDirty {
		t.Fatalf("PageState(1) = (%d, %v), want PagePrivateDirty", state, err)
	}
	if count, err := l.PrivatePageCount(); err != nil || count != 1 {
		t.Fatalf("PrivatePageCount() = (%d, %v), want 1", count, err)
	}
	stats, err := l.Stats()
	if err != nil || stats.CowAllocs != 1 || stats.Writes != 1 {
		t.Fatalf("Stats() = %+v (err %v), want one COW and one write", stats, err)
	}

	mustWrite(t, l, h, 1, []byte("gamma"))
	if count, err := l.PrivatePageCount(); err != nil || count != 1 {
		t.Fatalf("PrivatePageCount() after reuse = (%d, %v), want 1", count, err)
	}
	stats, err = l.Stats()
	if err != nil || stats.CowAllocs != 1 || stats.Writes != 2 {
		t.Fatalf("Stats() after reuse = %+v (err %v), want one COW and two writes", stats, err)
	}
	data, state, err := l.Read(h, 1)
	if err != nil || state != task.PagePrivateDirty {
		t.Fatalf("Read(1) = (%d bytes, %d, %v), want private dirty", len(data), state, err)
	}
	if len(data) != 32 || !bytes.HasPrefix(data, []byte("gamma")) || data[5] != 0 {
		t.Fatalf("Read(1) = %q, want zero padded gamma payload", data)
	}
	if state, err := l.PageState(h, 0); err != nil || state != task.PageShared {
		t.Fatalf("PageState(0) = (%d, %v), want PageShared", state, err)
	}
}

func TestConcurrentWritesSingleCow(t *testing.T) {
	l := newLedger(t, 4, 4, 32)
	h := mustMap(t, l, "race", 1)

	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for i := 0; i < 8; i++ {
		payload := []byte{byte('a' + i)}
		wg.Add(1)
		go func(p []byte) {
			defer wg.Done()
			if err := l.Write(h, 0, p); err != nil {
				errs <- err
			}
		}(payload)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent Write: %v", err)
	}

	if count, err := l.PrivatePageCount(); err != nil || count != 1 {
		t.Fatalf("PrivatePageCount() = (%d, %v), want exactly 1", count, err)
	}
	stats, err := l.Stats()
	if err != nil || stats.CowAllocs != 1 || stats.Writes != 8 {
		t.Fatalf("Stats() = %+v (err %v), want 1 COW and 8 writes", stats, err)
	}
	data, state, err := l.Read(h, 0)
	if err != nil || state != task.PagePrivateDirty {
		t.Fatalf("Read(0) = (%d bytes, %d, %v), want private dirty", len(data), state, err)
	}
	if len(data) != 32 || data[0] < 'a' || data[0] > 'h' || data[1] != 0 {
		t.Fatalf("Read(0) = %q, want one of the racing payloads", data)
	}
}

func TestMsyncClearsDirtyKeepsPrivateCopy(t *testing.T) {
	l := newLedger(t, 4, 4, 32)
	h := mustMap(t, l, "sync", 4)
	mustWrite(t, l, h, 0, []byte("zero"))
	mustWrite(t, l, h, 2, []byte("two"))

	synced, err := l.Msync(h, []int{0, 2})
	if err != nil || synced != 2 {
		t.Fatalf("Msync([0 2]) = (%d, %v), want (2, nil)", synced, err)
	}
	for _, page := range []int{0, 2} {
		state, err := l.PageState(h, page)
		if err != nil || state != task.PagePrivateClean {
			t.Fatalf("PageState(%d) = (%d, %v), want PagePrivateClean", page, state, err)
		}
	}
	if count, err := l.PrivatePageCount(); err != nil || count != 2 {
		t.Fatalf("PrivatePageCount() = (%d, %v), want 2 after msync", count, err)
	}
	data, state, err := l.Read(h, 0)
	if err != nil || state != task.PagePrivateClean || !bytes.HasPrefix(data, []byte("zero")) {
		t.Fatalf("Read(0) = (%q, %d, %v), want clean private copy", data, state, err)
	}
	if synced, err := l.Msync(h, []int{0, 2}); err != nil || synced != 0 {
		t.Fatalf("second Msync = (%d, %v), want (0, nil)", synced, err)
	}
	if synced, err := l.Msync(h, []int{1}); err != nil || synced != 0 {
		t.Fatalf("shared page Msync = (%d, %v), want (0, nil)", synced, err)
	}
	if state, err := l.PageState(h, 1); err != nil || state != task.PageShared {
		t.Fatalf("PageState(1) = (%d, %v), want PageShared", state, err)
	}
	stats, err := l.Stats()
	if err != nil || stats.Syncs != 3 || stats.SyncedPages != 2 {
		t.Fatalf("Stats() = %+v (err %v), want 3 syncs and 2 synced pages", stats, err)
	}
}

func TestMsyncRejectsOutOfRangeAtomically(t *testing.T) {
	l := newLedger(t, 4, 4, 32)
	h := mustMap(t, l, "atomic", 3)
	mustWrite(t, l, h, 0, []byte("a"))
	mustWrite(t, l, h, 1, []byte("b"))

	synced, err := l.Msync(h, []int{0, 9})
	if !errors.Is(err, task.ErrInvalidPage) || synced != 0 {
		t.Fatalf("Msync([0 9]) = (%d, %v), want (0, ErrInvalidPage)", synced, err)
	}
	for _, page := range []int{0, 1} {
		if state, err := l.PageState(h, page); err != nil || state != task.PagePrivateDirty {
			t.Fatalf("PageState(%d) = (%d, %v), want dirty after rejected msync", page, state, err)
		}
	}
	if _, err := l.Msync(h, nil); !errors.Is(err, task.ErrInvalidPage) {
		t.Fatalf("Msync(nil) error = %v, want ErrInvalidPage", err)
	}
	if _, err := l.Msync(nil, []int{0}); !errors.Is(err, task.ErrInvalidHandle) {
		t.Fatalf("Msync(nil handle) error = %v, want ErrInvalidHandle", err)
	}
	stats, err := l.Stats()
	if err != nil || stats.Syncs != 0 || stats.SyncedPages != 0 {
		t.Fatalf("Stats() = %+v (err %v), want no sync accounting", stats, err)
	}
	if synced, err := l.Msync(h, []int{0, 1}); err != nil || synced != 2 {
		t.Fatalf("Msync([0 1]) = (%d, %v), want (2, nil)", synced, err)
	}
}

func TestMunmapInvalidatesOldHandles(t *testing.T) {
	l := newLedger(t, 4, 4, 32)
	h := mustMap(t, l, "gone", 3)
	mustWrite(t, l, h, 0, []byte("x"))
	mustWrite(t, l, h, 2, []byte("z"))

	if err := l.Munmap(h); err != nil {
		t.Fatalf("Munmap: %v", err)
	}
	if _, _, err := l.Read(h, 0); !errors.Is(err, task.ErrStaleGeneration) {
		t.Fatalf("Read after Munmap error = %v, want ErrStaleGeneration", err)
	}
	if err := l.Write(h, 0, []byte("y")); !errors.Is(err, task.ErrStaleGeneration) {
		t.Fatalf("Write after Munmap error = %v, want ErrStaleGeneration", err)
	}
	if _, err := l.PageState(h, 0); !errors.Is(err, task.ErrStaleGeneration) {
		t.Fatalf("PageState after Munmap error = %v, want ErrStaleGeneration", err)
	}
	if _, err := l.DirtyPages(h); !errors.Is(err, task.ErrStaleGeneration) {
		t.Fatalf("DirtyPages after Munmap error = %v, want ErrStaleGeneration", err)
	}
	if _, err := l.Msync(h, []int{0}); !errors.Is(err, task.ErrStaleGeneration) {
		t.Fatalf("Msync after Munmap error = %v, want ErrStaleGeneration", err)
	}
	if err := l.Munmap(h); !errors.Is(err, task.ErrStaleGeneration) {
		t.Fatalf("second Munmap error = %v, want ErrStaleGeneration", err)
	}

	if count, err := l.PrivatePageCount(); err != nil || count != 0 {
		t.Fatalf("PrivatePageCount() = (%d, %v), want 0 after munmap", count, err)
	}
	stats, err := l.Stats()
	if err != nil || stats.PrivateReleased != 2 || stats.Munmaps != 1 || stats.Writes != 2 {
		t.Fatalf("Stats() = %+v (err %v), want 2 released, 1 munmap, 2 writes", stats, err)
	}
	if gen, err := l.Generation("gone"); err != nil || gen != 1 {
		t.Fatalf("Generation(\"gone\") = (%d, %v), want 1", gen, err)
	}
	if names, err := l.MappingNames(); err != nil || len(names) != 0 {
		t.Fatalf("MappingNames() = (%v, %v), want empty", names, err)
	}
}

func TestOldGenerationHandleRejected(t *testing.T) {
	l := newLedger(t, 4, 4, 32)
	first := mustMap(t, l, "gen", 2)
	mustWrite(t, l, first, 0, []byte("one"))
	if err := l.Munmap(first); err != nil {
		t.Fatalf("Munmap(first): %v", err)
	}

	second := mustMap(t, l, "gen", 2)
	gen, err := second.Generation()
	if err != nil || gen != 2 {
		t.Fatalf("second.Generation() = (%d, %v), want (2, nil)", gen, err)
	}
	if got, err := l.Generation("gen"); err != nil || got != 2 {
		t.Fatalf("Generation(\"gen\") = (%d, %v), want 2", got, err)
	}
	if _, _, err := l.Read(first, 0); !errors.Is(err, task.ErrStaleGeneration) {
		t.Fatalf("old Read error = %v, want ErrStaleGeneration", err)
	}
	if err := l.Write(first, 0, []byte("bad")); !errors.Is(err, task.ErrStaleGeneration) {
		t.Fatalf("old Write error = %v, want ErrStaleGeneration", err)
	}
	if err := l.Munmap(first); !errors.Is(err, task.ErrStaleGeneration) {
		t.Fatalf("old Munmap error = %v, want ErrStaleGeneration", err)
	}
	if count, err := l.PrivatePageCount(); err != nil || count != 0 {
		t.Fatalf("PrivatePageCount() = (%d, %v), want 0 after rejected old write", count, err)
	}

	mustWrite(t, l, second, 0, []byte("two"))
	if count, err := l.PrivatePageCount(); err != nil || count != 1 {
		t.Fatalf("PrivatePageCount() = (%d, %v), want 1 after new write", count, err)
	}
	data, state, err := l.Read(second, 0)
	if err != nil || state != task.PagePrivateDirty || !bytes.HasPrefix(data, []byte("two")) {
		t.Fatalf("Read(second, 0) = (%q, %d, %v), want new private payload", data, state, err)
	}
}

func TestMapPageLimit(t *testing.T) {
	l := newLedger(t, 4, 2, 32)
	for _, pages := range []int{5, 0, -1} {
		if _, err := l.Map("over", pages); !errors.Is(err, task.ErrMappingPageLimit) {
			t.Fatalf("Map(pages=%d) error = %v, want ErrMappingPageLimit", pages, err)
		}
	}
	if names, err := l.MappingNames(); err != nil || len(names) != 0 {
		t.Fatalf("MappingNames() = (%v, %v), want empty after rejected maps", names, err)
	}
	if stats, err := l.Stats(); err != nil || stats.Maps != 0 {
		t.Fatalf("Stats().Maps = %d (err %v), want 0", stats.Maps, err)
	}
	if gen, err := l.Generation("over"); err != nil || gen != 0 {
		t.Fatalf("Generation(\"over\") = (%d, %v), want 0", gen, err)
	}

	mustMap(t, l, "fit", 4)
	mustMap(t, l, "fit2", 1)
	names, err := l.MappingNames()
	if err != nil || !reflect.DeepEqual(names, []string{"fit", "fit2"}) {
		t.Fatalf("MappingNames() = (%v, %v), want [fit fit2]", names, err)
	}
}

func TestPrivateBudgetLimit(t *testing.T) {
	l := newLedger(t, 8, 1, 32)
	h := mustMap(t, l, "budget", 3)
	mustWrite(t, l, h, 0, []byte("a"))

	if err := l.Write(h, 1, []byte("b")); !errors.Is(err, task.ErrPrivateBudgetExceeded) {
		t.Fatalf("over budget Write error = %v, want ErrPrivateBudgetExceeded", err)
	}
	if state, err := l.PageState(h, 1); err != nil || state != task.PageShared {
		t.Fatalf("PageState(1) = (%d, %v), want PageShared after failed COW", state, err)
	}
	if count, err := l.PrivatePageCount(); err != nil || count != 1 {
		t.Fatalf("PrivatePageCount() = (%d, %v), want 1 after failed COW", count, err)
	}
	stats, err := l.Stats()
	if err != nil || stats.CowAllocs != 1 || stats.Writes != 1 {
		t.Fatalf("Stats() = %+v (err %v), want no accounting for failed COW", stats, err)
	}
	if err := l.Write(h, 1, []byte("b")); !errors.Is(err, task.ErrPrivateBudgetExceeded) {
		t.Fatalf("retry over budget error = %v, want ErrPrivateBudgetExceeded", err)
	}
	if count, err := l.PrivatePageCount(); err != nil || count != 1 {
		t.Fatalf("PrivatePageCount() after retry = (%d, %v), want 1", count, err)
	}

	if err := l.SetPrivateBudget(0); !errors.Is(err, task.ErrInvalidBudget) {
		t.Fatalf("SetPrivateBudget(0) error = %v, want ErrInvalidBudget", err)
	}
	if err := l.SetPrivateBudget(-1); !errors.Is(err, task.ErrInvalidBudget) {
		t.Fatalf("SetPrivateBudget(-1) error = %v, want ErrInvalidBudget", err)
	}
	snap, err := l.Snapshot()
	if err != nil || snap.PrivateBudget != 1 {
		t.Fatalf("Snapshot().PrivateBudget = %d (err %v), want 1", snap.PrivateBudget, err)
	}
	if err := l.SetPrivateBudget(2); err != nil {
		t.Fatalf("SetPrivateBudget(2): %v", err)
	}

	mustWrite(t, l, h, 1, []byte("b"))
	if count, err := l.PrivatePageCount(); err != nil || count != 2 {
		t.Fatalf("PrivatePageCount() = (%d, %v), want 2", count, err)
	}
	stats, err = l.Stats()
	if err != nil || stats.CowAllocs != 2 || stats.Writes != 2 {
		t.Fatalf("Stats() = %+v (err %v), want 2 COW allocations and 2 writes", stats, err)
	}
	if state, err := l.PageState(h, 1); err != nil || state != task.PagePrivateDirty {
		t.Fatalf("PageState(1) = (%d, %v), want PagePrivateDirty", state, err)
	}
}

func TestFailedWriteKeepsState(t *testing.T) {
	l := newLedger(t, 4, 2, 32)
	h := mustMap(t, l, "fail", 2)

	if err := l.Write(h, 2, []byte("x")); !errors.Is(err, task.ErrInvalidPage) {
		t.Fatalf("out of range Write error = %v, want ErrInvalidPage", err)
	}
	if err := l.Write(h, -1, []byte("x")); !errors.Is(err, task.ErrInvalidPage) {
		t.Fatalf("negative page Write error = %v, want ErrInvalidPage", err)
	}
	if err := l.Write(h, 0, nil); !errors.Is(err, task.ErrInvalidPayload) {
		t.Fatalf("nil payload Write error = %v, want ErrInvalidPayload", err)
	}
	if err := l.Write(h, 0, make([]byte, 33)); !errors.Is(err, task.ErrInvalidPayload) {
		t.Fatalf("oversized payload Write error = %v, want ErrInvalidPayload", err)
	}
	if err := l.Write(nil, 0, []byte("x")); !errors.Is(err, task.ErrInvalidHandle) {
		t.Fatalf("nil handle Write error = %v, want ErrInvalidHandle", err)
	}

	if state, err := l.PageState(h, 0); err != nil || state != task.PageShared {
		t.Fatalf("PageState(0) = (%d, %v), want PageShared", state, err)
	}
	if count, err := l.PrivatePageCount(); err != nil || count != 0 {
		t.Fatalf("PrivatePageCount() = (%d, %v), want 0", count, err)
	}
	stats, err := l.Stats()
	if err != nil || stats.Writes != 0 || stats.CowAllocs != 0 || stats.Reads != 0 {
		t.Fatalf("Stats() = %+v (err %v), want no accounting for failed writes", stats, err)
	}

	other := newLedger(t, 4, 2, 32)
	foreign := mustMap(t, other, "else", 1)
	if err := l.Write(foreign, 0, []byte("x")); !errors.Is(err, task.ErrInvalidHandle) {
		t.Fatalf("foreign handle Write error = %v, want ErrInvalidHandle", err)
	}
	if state, err := l.PageState(h, 0); err != nil || state != task.PageShared {
		t.Fatalf("PageState(0) = (%d, %v), want PageShared after foreign write", state, err)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	l := newLedger(t, 8, 4, 32)
	a := mustMap(t, l, "a", 3)
	b := mustMap(t, l, "b", 2)
	mustWrite(t, l, a, 0, []byte("a0"))
	mustWrite(t, l, a, 2, []byte("a2"))
	mustWrite(t, l, b, 1, []byte("b1"))
	if _, err := l.Msync(a, []int{0}); err != nil {
		t.Fatalf("Msync(a, [0]): %v", err)
	}

	before, err := l.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot(): %v", err)
	}
	if before.PrivatePages != 3 || before.PrivateBudget != 4 {
		t.Fatalf("Snapshot() = %+v, want 3 private pages and budget 4", before)
	}

	mustWrite(t, l, a, 2, []byte("changed"))
	mustWrite(t, l, b, 0, []byte("b0"))
	if err := l.Munmap(a); err != nil {
		t.Fatalf("Munmap(a): %v", err)
	}
	c := mustMap(t, l, "c", 1)
	mustWrite(t, l, c, 0, []byte("c0"))

	if err := l.Restore(before); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if count, err := l.PrivatePageCount(); err != nil || count != 3 {
		t.Fatalf("PrivatePageCount() = (%d, %v), want 3", count, err)
	}
	if gen, err := l.Generation("a"); err != nil || gen != 1 {
		t.Fatalf("Generation(\"a\") = (%d, %v), want 1", gen, err)
	}
	if gen, err := l.Generation("c"); err != nil || gen != 0 {
		t.Fatalf("Generation(\"c\") = (%d, %v), want 0 after restore", gen, err)
	}
	wantStates := map[int]task.PageState{0: task.PagePrivateClean, 2: task.PagePrivateDirty}
	for page, want := range wantStates {
		if state, err := l.PageState(a, page); err != nil || state != want {
			t.Fatalf("PageState(a, %d) = (%d, %v), want %d", page, state, err, want)
		}
	}
	if state, err := l.PageState(b, 1); err != nil || state != task.PagePrivateDirty {
		t.Fatalf("PageState(b, 1) = (%d, %v), want PagePrivateDirty", state, err)
	}
	if state, err := l.PageState(b, 0); err != nil || state != task.PageShared {
		t.Fatalf("PageState(b, 0) = (%d, %v), want PageShared", state, err)
	}
	if dirty, err := l.DirtyPages(a); err != nil || !reflect.DeepEqual(dirty, []int{2}) {
		t.Fatalf("DirtyPages(a) = (%v, %v), want [2]", dirty, err)
	}
	if dirty, err := l.DirtyPages(b); err != nil || !reflect.DeepEqual(dirty, []int{1}) {
		t.Fatalf("DirtyPages(b) = (%v, %v), want [1]", dirty, err)
	}
	stats, err := l.Stats()
	if err != nil || !reflect.DeepEqual(stats, before.Stats) {
		t.Fatalf("Stats() = %+v (err %v), want %+v", stats, err, before.Stats)
	}
	after, err := l.Snapshot()
	if err != nil || !reflect.DeepEqual(after, before) {
		t.Fatalf("Snapshot after restore differs from before")
	}
	if names, err := l.MappingNames(); err != nil || !reflect.DeepEqual(names, []string{"a", "b"}) {
		t.Fatalf("MappingNames() = (%v, %v), want [a b]", names, err)
	}
	data, _, err := l.Read(a, 2)
	if err != nil || !bytes.HasPrefix(data, []byte("a2")) || data[2] != 0 {
		t.Fatalf("Read(a, 2) = %q (err %v), want restored a2 payload", data, err)
	}
}

func TestDirtyPagesDeterministicOrder(t *testing.T) {
	run := func() (*task.MmapCowPageLedger, *task.MappingHandle) {
		l := newLedger(t, 8, 6, 32)
		h := mustMap(t, l, "det", 6)
		for _, page := range []int{4, 1, 3} {
			mustWrite(t, l, h, page, []byte("v"))
		}
		return l, h
	}

	l1, h1 := run()
	dirty, err := l1.DirtyPages(h1)
	if err != nil || !reflect.DeepEqual(dirty, []int{1, 3, 4}) {
		t.Fatalf("DirtyPages() = (%v, %v), want [1 3 4]", dirty, err)
	}
	if _, err := l1.Msync(h1, []int{3}); err != nil {
		t.Fatalf("Msync(h1, [3]): %v", err)
	}
	dirty, err = l1.DirtyPages(h1)
	if err != nil || !reflect.DeepEqual(dirty, []int{1, 4}) {
		t.Fatalf("DirtyPages() after msync = (%v, %v), want [1 4]", dirty, err)
	}

	l2, h2 := run()
	if _, err := l2.Msync(h2, []int{3}); err != nil {
		t.Fatalf("Msync(h2, [3]): %v", err)
	}
	dirty2, err := l2.DirtyPages(h2)
	if err != nil || !reflect.DeepEqual(dirty2, []int{1, 4}) {
		t.Fatalf("DirtyPages() on replay = (%v, %v), want [1 4]", dirty2, err)
	}
	stats1, err := l1.Stats()
	if err != nil {
		t.Fatalf("Stats(): %v", err)
	}
	stats2, err := l2.Stats()
	if err != nil || stats1 != stats2 {
		t.Fatalf("replay Stats() = %+v, want %+v", stats2, stats1)
	}
	if state, err := l1.PageState(h1, 3); err != nil || state != task.PagePrivateClean {
		t.Fatalf("PageState(3) = (%d, %v), want PagePrivateClean", state, err)
	}
	if state, err := l1.PageState(h1, 1); err != nil || state != task.PagePrivateDirty {
		t.Fatalf("PageState(1) = (%d, %v), want PagePrivateDirty", state, err)
	}
}

func TestStatsAndGenerationAccounting(t *testing.T) {
	l := newLedger(t, 4, 2, 32)
	h := mustMap(t, l, "stats", 2)
	for i := 0; i < 3; i++ {
		if _, _, err := l.Read(h, 0); err != nil {
			t.Fatalf("Read(%d): %v", i, err)
		}
	}
	mustWrite(t, l, h, 0, []byte("p"))
	mustWrite(t, l, h, 1, []byte("q"))
	if _, err := l.Msync(h, []int{0, 1}); err != nil {
		t.Fatalf("Msync([0 1]): %v", err)
	}
	if err := l.Munmap(h); err != nil {
		t.Fatalf("Munmap: %v", err)
	}

	want := task.LedgerStats{
		Maps:             1,
		Reads:            3,
		Writes:           2,
		CowAllocs:        2,
		Syncs:            1,
		SyncedPages:      2,
		Munmaps:          1,
		PrivateAllocated: 2,
		PrivateReleased:  2,
	}
	stats, err := l.Stats()
	if err != nil || stats != want {
		t.Fatalf("Stats() = %+v (err %v), want %+v", stats, err, want)
	}
	if count, err := l.PrivatePageCount(); err != nil || count != 0 {
		t.Fatalf("PrivatePageCount() = (%d, %v), want 0", count, err)
	}
	if _, _, err := l.Read(h, 0); !errors.Is(err, task.ErrStaleGeneration) {
		t.Fatalf("stale Read error = %v, want ErrStaleGeneration", err)
	}
	if err := l.Write(h, 0, []byte("x")); !errors.Is(err, task.ErrStaleGeneration) {
		t.Fatalf("stale Write error = %v, want ErrStaleGeneration", err)
	}
	statsAfter, err := l.Stats()
	if err != nil || statsAfter != want {
		t.Fatalf("Stats() after failed ops = %+v (err %v), want %+v", statsAfter, err, want)
	}
	snap, err := l.Snapshot()
	if err != nil || snap.Stats != want {
		t.Fatalf("Snapshot().Stats = %+v (err %v), want %+v", snap.Stats, err, want)
	}
	if gen, err := l.Generation("stats"); err != nil || gen != 1 {
		t.Fatalf("Generation(\"stats\") = (%d, %v), want 1", gen, err)
	}
	if names, err := l.MappingNames(); err != nil || len(names) != 0 {
		t.Fatalf("MappingNames() = (%v, %v), want empty after munmap", names, err)
	}
}
