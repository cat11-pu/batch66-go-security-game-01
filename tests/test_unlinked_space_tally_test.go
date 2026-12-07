package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch66-go-safety-sys-12"
)

func newTally(maxEntries, maxBlocks int) *impl.UnlinkedSpaceTally {
	return impl.NewUnlinkedSpaceTally(impl.TallyConfig{
		MaxUnlinkedEntries: maxEntries,
		MaxBlocksPerFile:   maxBlocks,
	})
}

func mustCreate(t *testing.T, tally *impl.UnlinkedSpaceTally, path string, blocks int) impl.InodeID {
	t.Helper()
	inode, err := tally.CreateFile(path, blocks)
	if err != nil {
		t.Fatalf("CreateFile(%q, %d) failed: %v", path, blocks, err)
	}
	return inode
}

func mustOpen(t *testing.T, tally *impl.UnlinkedSpaceTally, path string) impl.FileHandle {
	t.Helper()
	handle, err := tally.Open(path)
	if err != nil {
		t.Fatalf("Open(%q) failed: %v", path, err)
	}
	return handle
}

func TestCreateFileValidatesInputAndRejectsDuplicatePath(t *testing.T) {
	tally := newTally(2, 8)
	if _, err := tally.CreateFile(" ", 1); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank path error = %v, want ErrInvalidRequest", err)
	}
	if _, err := tally.CreateFile("/data/a", 0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero blocks error = %v, want ErrInvalidRequest", err)
	}
	if _, err := tally.CreateFile("/data/a", 9); !errors.Is(err, impl.ErrBlockBudget) {
		t.Fatalf("oversized file error = %v, want ErrBlockBudget", err)
	}
	inode := mustCreate(t, tally, "/data/a", 3)
	if inode == 0 {
		t.Fatal("CreateFile returned the zero inode")
	}
	if _, err := tally.CreateFile("/data/a", 1); !errors.Is(err, impl.ErrPathExists) {
		t.Fatalf("duplicate path error = %v, want ErrPathExists", err)
	}
	stats := tally.Stats()
	if stats.UsedBlocks != 3 || stats.LiveFiles != 1 || stats.UnlinkedEntries != 0 {
		t.Fatalf("stats after create = %+v, want 3 used blocks and one live file", stats)
	}
}

func TestOpenReturnsIndependentHandlesForOneFile(t *testing.T) {
	tally := newTally(4, 16)
	inode := mustCreate(t, tally, "/data/a", 4)
	first := mustOpen(t, tally, "/data/a")
	second := mustOpen(t, tally, "/data/a")
	if first == second {
		t.Fatalf("two opens returned the same handle %d", first)
	}
	info, ok := tally.FileInfo(inode)
	if !ok || info.OpenRefs != 2 || info.Links != 1 {
		t.Fatalf("FileInfo = %+v/%v, want two open refs and one link", info, ok)
	}
	if _, err := tally.Open("/data/missing"); !errors.Is(err, impl.ErrPathNotFound) {
		t.Fatalf("unknown path error = %v, want ErrPathNotFound", err)
	}
	if err := tally.Close(first); err != nil {
		t.Fatalf("Close(first) failed: %v", err)
	}
	if info, _ := tally.FileInfo(inode); info.OpenRefs != 1 {
		t.Fatalf("open refs after one close = %d, want 1", info.OpenRefs)
	}
	if err := tally.Close(second); err != nil {
		t.Fatalf("Close(second) failed: %v", err)
	}
	if info, _ := tally.FileInfo(inode); info.OpenRefs != 0 {
		t.Fatalf("open refs after both closes = %d, want 0", info.OpenRefs)
	}
}

func TestUnlinkOpenFileKeepsBlocksAndAddsLedgerEntry(t *testing.T) {
	tally := newTally(4, 16)
	inode := mustCreate(t, tally, "/data/a", 5)
	mustOpen(t, tally, "/data/a")
	if err := tally.Unlink("/data/a"); err != nil {
		t.Fatalf("Unlink failed: %v", err)
	}
	stats := tally.Stats()
	if stats.UsedBlocks != 5 || stats.UnlinkedBlocks != 5 || stats.UnlinkedEntries != 1 {
		t.Fatalf("stats after unlink = %+v, want five used blocks still counted in one ledger entry", stats)
	}
	ledger := tally.UnlinkedLedger()
	if len(ledger) != 1 || ledger[0].Inode != inode || ledger[0].Blocks != 5 {
		t.Fatalf("ledger = %+v, want one entry for inode %d with five blocks", ledger, inode)
	}
	info, ok := tally.FileInfo(inode)
	if !ok || !info.Unlinked || info.Links != 0 || info.Blocks != 5 {
		t.Fatalf("FileInfo = %+v/%v, want unlinked with zero links and five blocks", info, ok)
	}
}

func TestLastCloseReleasesBlocksAndDropsLedgerEntry(t *testing.T) {
	tally := newTally(4, 16)
	mustCreate(t, tally, "/data/a", 5)
	first := mustOpen(t, tally, "/data/a")
	second := mustOpen(t, tally, "/data/a")
	if err := tally.Unlink("/data/a"); err != nil {
		t.Fatalf("Unlink failed: %v", err)
	}
	if err := tally.Close(first); err != nil {
		t.Fatalf("Close(first) failed: %v", err)
	}
	stats := tally.Stats()
	if stats.UsedBlocks != 5 || stats.UnlinkedBlocks != 5 || stats.UnlinkedEntries != 1 {
		t.Fatalf("stats after first close = %+v, want blocks still counted", stats)
	}
	if err := tally.Close(second); err != nil {
		t.Fatalf("Close(second) failed: %v", err)
	}
	stats = tally.Stats()
	if stats.UsedBlocks != 0 || stats.UnlinkedBlocks != 0 || stats.UnlinkedEntries != 0 {
		t.Fatalf("stats after last close = %+v, want all blocks returned", stats)
	}
	if stats.ReleasedBlocks != 5 {
		t.Fatalf("released blocks = %d, want 5", stats.ReleasedBlocks)
	}
	if len(tally.UnlinkedLedger()) != 0 {
		t.Fatalf("ledger after release = %+v, want empty", tally.UnlinkedLedger())
	}
}

func TestUnlinkedFileCannotBeOpenedByPath(t *testing.T) {
	tally := newTally(4, 16)
	mustCreate(t, tally, "/data/a", 2)
	handle := mustOpen(t, tally, "/data/a")
	if err := tally.Unlink("/data/a"); err != nil {
		t.Fatalf("Unlink failed: %v", err)
	}
	if _, err := tally.Open("/data/a"); !errors.Is(err, impl.ErrPathNotFound) {
		t.Fatalf("open after unlink error = %v, want ErrPathNotFound", err)
	}
	if err := tally.Close(handle); err != nil {
		t.Fatalf("existing handle must stay usable after unlink: %v", err)
	}
	stats := tally.Stats()
	if stats.UsedBlocks != 0 || stats.OpenHandles != 0 {
		t.Fatalf("stats after close = %+v, want no used blocks and no handles", stats)
	}
}

func TestRepeatedUnlinkDoesNotDuplicateLedger(t *testing.T) {
	tally := newTally(4, 16)
	inode := mustCreate(t, tally, "/data/a", 3)
	mustOpen(t, tally, "/data/a")
	if err := tally.Unlink("/data/a"); err != nil {
		t.Fatalf("first Unlink failed: %v", err)
	}
	if err := tally.Unlink("/data/a"); !errors.Is(err, impl.ErrPathNotFound) {
		t.Fatalf("second Unlink error = %v, want ErrPathNotFound", err)
	}
	ledger := tally.UnlinkedLedger()
	if len(ledger) != 1 || ledger[0].Inode != inode {
		t.Fatalf("ledger = %+v, want exactly one line for inode %d", ledger, inode)
	}
	if stats := tally.Stats(); stats.UnlinkedBlocks != 3 || stats.UnlinkedEntries != 1 {
		t.Fatalf("stats after repeated unlink = %+v, want one ledger line", stats)
	}
}

func TestLedgerEntryBudgetFailsClosed(t *testing.T) {
	tally := newTally(1, 16)
	mustCreate(t, tally, "/data/a", 2)
	mustCreate(t, tally, "/data/b", 3)
	mustCreate(t, tally, "/data/c", 4)
	mustOpen(t, tally, "/data/a")
	mustOpen(t, tally, "/data/b")
	if err := tally.Unlink("/data/a"); err != nil {
		t.Fatalf("first Unlink failed: %v", err)
	}
	if err := tally.Unlink("/data/b"); !errors.Is(err, impl.ErrLedgerFull) {
		t.Fatalf("second Unlink error = %v, want ErrLedgerFull", err)
	}
	stats := tally.Stats()
	if stats.UnlinkedEntries != 1 || stats.UsedBlocks != 9 || stats.UnlinkedBlocks != 2 {
		t.Fatalf("stats at ledger limit = %+v, want only the first file counted as unlinked", stats)
	}
	info, ok := tally.FileInfo(0)
	if ok {
		t.Fatalf("FileInfo(0) = %+v, want not found", info)
	}
}

func TestBlockBudgetCapsCreateAndWrite(t *testing.T) {
	tally := newTally(4, 4)
	inode := mustCreate(t, tally, "/data/a", 3)
	handle := mustOpen(t, tally, "/data/a")
	if err := tally.Write(handle, 0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero write error = %v, want ErrInvalidRequest", err)
	}
	if err := tally.Write(handle, 2); !errors.Is(err, impl.ErrBlockBudget) {
		t.Fatalf("over-budget write error = %v, want ErrBlockBudget", err)
	}
	if err := tally.Write(handle, 1); err != nil {
		t.Fatalf("in-budget write failed: %v", err)
	}
	info, ok := tally.FileInfo(inode)
	if !ok || info.Blocks != 4 {
		t.Fatalf("FileInfo = %+v/%v, want four blocks", info, ok)
	}
	if err := tally.Write(handle, 1); !errors.Is(err, impl.ErrBlockBudget) {
		t.Fatalf("write past the cap error = %v, want ErrBlockBudget", err)
	}
	if stats := tally.Stats(); stats.UsedBlocks != 4 {
		t.Fatalf("used blocks = %d, want 4", stats.UsedBlocks)
	}
}

func TestCloseRejectsUnknownAndClosedHandles(t *testing.T) {
	tally := newTally(4, 16)
	mustCreate(t, tally, "/data/a", 2)
	if err := tally.Close(impl.FileHandle(999)); !errors.Is(err, impl.ErrUnknownHandle) {
		t.Fatalf("unknown handle error = %v, want ErrUnknownHandle", err)
	}
	handle := mustOpen(t, tally, "/data/a")
	if err := tally.Close(handle); err != nil {
		t.Fatalf("first Close failed: %v", err)
	}
	if err := tally.Close(handle); !errors.Is(err, impl.ErrHandleClosed) {
		t.Fatalf("second Close error = %v, want ErrHandleClosed", err)
	}
	if stats := tally.Stats(); stats.OpenHandles != 0 {
		t.Fatalf("open handles = %d, want 0", stats.OpenHandles)
	}
}

func TestUnlinkWithoutOpenReferencesReleasesImmediately(t *testing.T) {
	tally := newTally(4, 16)
	inode := mustCreate(t, tally, "/data/a", 3)
	if err := tally.Unlink("/data/a"); err != nil {
		t.Fatalf("Unlink failed: %v", err)
	}
	stats := tally.Stats()
	if stats.UsedBlocks != 0 || stats.UnlinkedBlocks != 0 || stats.UnlinkedEntries != 0 || stats.ReleasedBlocks != 3 {
		t.Fatalf("stats after unlink without refs = %+v, want three blocks released immediately", stats)
	}
	if _, ok := tally.FileInfo(inode); ok {
		t.Fatal("released inode is still reported")
	}
	if _, err := tally.Open("/data/a"); !errors.Is(err, impl.ErrPathNotFound) {
		t.Fatalf("open after release error = %v, want ErrPathNotFound", err)
	}
}

func TestLinkRestoresPathAndValidatesTarget(t *testing.T) {
	tally := newTally(4, 16)
	inode := mustCreate(t, tally, "/data/a", 2)
	mustOpen(t, tally, "/data/a")
	if err := tally.Unlink("/data/a"); err != nil {
		t.Fatalf("Unlink failed: %v", err)
	}
	if err := tally.Link("/data/b", inode); err != nil {
		t.Fatalf("Link failed: %v", err)
	}
	handle, err := tally.Open("/data/b")
	if err != nil {
		t.Fatalf("Open(relinked) failed: %v", err)
	}
	if info, ok := tally.FileInfo(inode); !ok || info.Links != 1 || info.Unlinked {
		t.Fatalf("FileInfo after link = %+v/%v, want linked again", info, ok)
	}
	if err := tally.Link("/data/b", inode); !errors.Is(err, impl.ErrPathExists) {
		t.Fatalf("duplicate link path error = %v, want ErrPathExists", err)
	}
	if err := tally.Link("/data/c", impl.InodeID(4242)); !errors.Is(err, impl.ErrInodeNotFound) {
		t.Fatalf("unknown inode error = %v, want ErrInodeNotFound", err)
	}
	released := mustCreate(t, tally, "/data/d", 1)
	if err := tally.Unlink("/data/d"); err != nil {
		t.Fatalf("Unlink(/data/d) failed: %v", err)
	}
	if err := tally.Link("/data/e", released); !errors.Is(err, impl.ErrInodeReleased) {
		t.Fatalf("link to released inode error = %v, want ErrInodeReleased", err)
	}
	if err := tally.Close(handle); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
}

func TestFileInfoAndStatsReflectOpenReferences(t *testing.T) {
	tally := newTally(4, 16)
	first := mustCreate(t, tally, "/data/a", 3)
	second := mustCreate(t, tally, "/data/b", 4)
	mustOpen(t, tally, "/data/a")
	mustOpen(t, tally, "/data/a")
	info, ok := tally.FileInfo(first)
	if !ok || info.Path != "/data/a" || info.Blocks != 3 || info.OpenRefs != 2 {
		t.Fatalf("FileInfo(first) = %+v/%v, want two refs on /data/a", info, ok)
	}
	if other, ok := tally.FileInfo(second); !ok || other.OpenRefs != 0 || other.Path != "/data/b" {
		t.Fatalf("FileInfo(second) = %+v/%v, want no refs on /data/b", other, ok)
	}
	stats := tally.Stats()
	if stats.LiveFiles != 2 || stats.OpenHandles != 2 || stats.UsedBlocks != 7 {
		t.Fatalf("stats = %+v, want two live files, two handles and seven blocks", stats)
	}
	if _, ok := tally.FileInfo(impl.InodeID(7777)); ok {
		t.Fatal("unknown inode reported as present")
	}
}

func TestConcurrentUnlinkAndCloseReleaseOnce(t *testing.T) {
	tally := newTally(4, 16)
	inode := mustCreate(t, tally, "/data/a", 6)
	closing := mustOpen(t, tally, "/data/a")
	mustOpen(t, tally, "/data/a")
	if err := tally.Unlink("/data/a"); err != nil {
		t.Fatalf("Unlink failed: %v", err)
	}

	const workers = 32
	var wg sync.WaitGroup
	results := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results <- tally.Close(closing)
		}()
	}
	wg.Wait()
	close(results)

	successes := 0
	for err := range results {
		switch {
		case err == nil:
			successes++
		case errors.Is(err, impl.ErrHandleClosed):
		default:
			t.Fatalf("concurrent close error = %v, want nil or ErrHandleClosed", err)
		}
	}
	if successes != 1 {
		t.Fatalf("successful closes = %d, want exactly 1", successes)
	}
	stats := tally.Stats()
	if stats.UsedBlocks != 6 || stats.UnlinkedBlocks != 6 || stats.UnlinkedEntries != 1 || stats.OpenHandles != 1 {
		t.Fatalf("stats after concurrent close = %+v, want blocks still held by one reference", stats)
	}
	if info, ok := tally.FileInfo(inode); !ok || info.OpenRefs != 1 {
		t.Fatalf("FileInfo = %+v/%v, want one remaining reference", info, ok)
	}
}

func TestSnapshotRestorePreservesLedgerAndHandles(t *testing.T) {
	tally := newTally(4, 16)
	mustCreate(t, tally, "/data/a", 4)
	mustCreate(t, tally, "/data/b", 2)
	handleA := mustOpen(t, tally, "/data/a")
	handleB := mustOpen(t, tally, "/data/b")
	if err := tally.Unlink("/data/a"); err != nil {
		t.Fatalf("Unlink failed: %v", err)
	}
	data, err := tally.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newTally(4, 16)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != tally.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), tally.Config())
	}
	if restored.Stats() != tally.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), tally.Stats())
	}
	if ledger := restored.UnlinkedLedger(); len(ledger) != 1 || ledger[0].Blocks != 4 {
		t.Fatalf("restored ledger = %+v, want one four block line", ledger)
	}
	if err := restored.Close(handleA); err != nil {
		t.Fatalf("Close(handleA) on restored tally failed: %v", err)
	}
	stats := restored.Stats()
	if stats.UsedBlocks != 2 || stats.UnlinkedBlocks != 0 || stats.UnlinkedEntries != 0 || stats.ReleasedBlocks != 4 {
		t.Fatalf("stats after restored close = %+v, want four blocks released", stats)
	}
	if err := restored.Close(handleB); err != nil {
		t.Fatalf("Close(handleB) on restored tally failed: %v", err)
	}
	if restored.Stats().UsedBlocks != 0 {
		t.Fatalf("used blocks = %d, want 0", restored.Stats().UsedBlocks)
	}
}

func TestRestoreRejectsMalformedPayloadAndKeepsState(t *testing.T) {
	tally := newTally(4, 16)
	inode := mustCreate(t, tally, "/data/a", 5)
	mustOpen(t, tally, "/data/a")
	if err := tally.Unlink("/data/a"); err != nil {
		t.Fatalf("Unlink failed: %v", err)
	}
	before := tally.Stats()
	if err := tally.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if err := tally.Restore([]byte("not a snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if after := tally.Stats(); after != before {
		t.Fatalf("stats after failed restore = %+v, want %+v", after, before)
	}
	if ledger := tally.UnlinkedLedger(); len(ledger) != 1 || ledger[0].Inode != inode {
		t.Fatalf("ledger after failed restore = %+v, want the original line", ledger)
	}
}
