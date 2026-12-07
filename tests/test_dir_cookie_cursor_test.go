package task

import (
	"errors"
	"testing"

	impl "gsb/batch66-go-safety-sys-07"
)

func newCursorStore(maxBatch, maxGeneration int) *impl.DirCookieCursor {
	return impl.NewDirCookieCursor(impl.DirCursorConfig{
		MaxBatch:            maxBatch,
		MaxCookieGeneration: maxGeneration,
	})
}

func mustCreateDir(t *testing.T, c *impl.DirCookieCursor, dirID string, entries []string) {
	t.Helper()
	if err := c.CreateDir(dirID, entries); err != nil {
		t.Fatalf("CreateDir(%q) failed: %v", dirID, err)
	}
}

func mustOpenStream(t *testing.T, c *impl.DirCookieCursor, dirID string) impl.StreamID {
	t.Helper()
	stream, err := c.Open(dirID)
	if err != nil {
		t.Fatalf("Open(%q) failed: %v", dirID, err)
	}
	return stream
}

func mustReadDir(t *testing.T, c *impl.DirCookieCursor, stream impl.StreamID, prev impl.Cookie, max int) impl.DirBatch {
	t.Helper()
	batch, err := c.ReadDir(stream, prev, max)
	if err != nil {
		t.Fatalf("ReadDir(%d, %+v, %d) failed: %v", stream, prev, max, err)
	}
	return batch
}

func TestCreateDirValidatesInputAndRejectsDuplicates(t *testing.T) {
	c := newCursorStore(4, 8)
	if err := c.CreateDir("", nil); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank directory error = %v, want ErrInvalidRequest", err)
	}
	if err := c.CreateDir("dir-a", []string{""}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank entry error = %v, want ErrInvalidRequest", err)
	}
	if err := c.CreateDir("dir-a", []string{"a", "a"}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("duplicate initial entry error = %v, want ErrInvalidRequest", err)
	}
	mustCreateDir(t, c, "dir-a", []string{"a", "b"})
	if err := c.CreateDir("dir-a", []string{"c"}); !errors.Is(err, impl.ErrDirExists) {
		t.Fatalf("duplicate directory error = %v, want ErrDirExists", err)
	}
	if _, err := c.Generation("dir-ghost"); !errors.Is(err, impl.ErrDirNotFound) {
		t.Fatalf("unknown directory generation error = %v, want ErrDirNotFound", err)
	}
	if _, err := c.AddEntry("dir-ghost", "x"); !errors.Is(err, impl.ErrDirNotFound) {
		t.Fatalf("add to unknown directory error = %v, want ErrDirNotFound", err)
	}
}

func TestOpenAndFirstReadUseCurrentGeneration(t *testing.T) {
	c := newCursorStore(4, 8)
	mustCreateDir(t, c, "dir-a", []string{"a", "b", "c"})
	if _, err := c.Open("dir-ghost"); !errors.Is(err, impl.ErrDirNotFound) {
		t.Fatalf("open unknown directory error = %v, want ErrDirNotFound", err)
	}
	first := mustOpenStream(t, c, "dir-a")
	second := mustOpenStream(t, c, "dir-a")
	if second <= first {
		t.Fatalf("stream identifiers did not increase: %d then %d", first, second)
	}
	position, err := c.Position(first)
	if err != nil {
		t.Fatalf("Position failed: %v", err)
	}
	want := impl.Cookie{DirID: "dir-a", Generation: 1, Offset: 0, Stream: first}
	if position != want {
		t.Fatalf("initial position = %+v, want %+v", position, want)
	}
	batch := mustReadDir(t, c, first, impl.Cookie{}, 2)
	if len(batch.Entries) != 2 || batch.Entries[0] != "a" || batch.Entries[1] != "b" {
		t.Fatalf("first batch = %+v, want a,b", batch.Entries)
	}
	if batch.Next.Offset != 2 || batch.Next.Generation != 1 || batch.Next.Stream != first {
		t.Fatalf("next cookie = %+v, want offset 2 of generation 1", batch.Next)
	}
	if batch.EOF {
		t.Fatal("first batch reported EOF with entries remaining")
	}
}

func TestReadReachesEOFAndKeepsTerminalCookie(t *testing.T) {
	c := newCursorStore(4, 8)
	mustCreateDir(t, c, "dir-a", []string{"a", "b", "c"})
	stream := mustOpenStream(t, c, "dir-a")
	first := mustReadDir(t, c, stream, impl.Cookie{}, 2)
	second := mustReadDir(t, c, stream, first.Next, 2)
	if len(second.Entries) != 1 || second.Entries[0] != "c" {
		t.Fatalf("second batch = %+v, want c", second.Entries)
	}
	if !second.EOF {
		t.Fatal("second batch did not report EOF")
	}
	if second.Next.Offset != 3 {
		t.Fatalf("terminal offset = %d, want 3", second.Next.Offset)
	}
	tail := mustReadDir(t, c, stream, second.Next, 2)
	if len(tail.Entries) != 0 || !tail.EOF {
		t.Fatalf("read past EOF = %+v, want an empty end batch", tail)
	}
	if tail.Next != second.Next {
		t.Fatalf("terminal cookie moved from %+v to %+v", second.Next, tail.Next)
	}
}

func TestReadRejectsForeignAndBackwardCookies(t *testing.T) {
	c := newCursorStore(4, 8)
	mustCreateDir(t, c, "dir-a", []string{"a", "b", "c", "d"})
	stream := mustOpenStream(t, c, "dir-a")
	first := mustReadDir(t, c, stream, impl.Cookie{}, 2)
	second := mustReadDir(t, c, stream, first.Next, 1)
	if _, err := c.ReadDir(stream, first.Next, 1); !errors.Is(err, impl.ErrCookieBackward) {
		t.Fatalf("backward read error = %v, want ErrCookieBackward", err)
	}
	position, err := c.Position(stream)
	if err != nil || position != second.Next {
		t.Fatalf("position after rejected read = %+v/%v, want %+v", position, err, second.Next)
	}
	other := mustOpenStream(t, c, "dir-a")
	if _, err := c.ReadDir(other, second.Next, 1); !errors.Is(err, impl.ErrCookieForeign) {
		t.Fatalf("foreign cookie error = %v, want ErrCookieForeign", err)
	}
	tail := mustReadDir(t, c, stream, second.Next, 1)
	if len(tail.Entries) != 1 || tail.Entries[0] != "d" {
		t.Fatalf("owner read after foreign rejection = %+v, want d", tail.Entries)
	}
}

func TestReadEnforcesBatchBudget(t *testing.T) {
	c := newCursorStore(2, 8)
	mustCreateDir(t, c, "dir-a", []string{"a", "b", "c"})
	stream := mustOpenStream(t, c, "dir-a")
	if _, err := c.ReadDir(stream, impl.Cookie{}, 3); !errors.Is(err, impl.ErrBatchBudget) {
		t.Fatalf("over-budget read error = %v, want ErrBatchBudget", err)
	}
	if _, err := c.ReadDir(stream, impl.Cookie{}, 0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero-budget read error = %v, want ErrInvalidRequest", err)
	}
	if _, err := c.ReadDir(stream, impl.Cookie{}, -1); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative-budget read error = %v, want ErrInvalidRequest", err)
	}
	batch := mustReadDir(t, c, stream, impl.Cookie{}, 2)
	if len(batch.Entries) != 2 || batch.Next.Offset != 2 {
		t.Fatalf("budget-sized batch = %+v, want two entries", batch)
	}
}

func TestDirectoryModificationStalesOutstandingCookie(t *testing.T) {
	c := newCursorStore(4, 8)
	mustCreateDir(t, c, "dir-a", []string{"a", "b", "c"})
	stream := mustOpenStream(t, c, "dir-a")
	batch := mustReadDir(t, c, stream, impl.Cookie{}, 2)
	generation, err := c.AddEntry("dir-a", "d")
	if err != nil || generation != 2 {
		t.Fatalf("AddEntry = %d/%v, want generation 2", generation, err)
	}
	stale, err := c.ReadDir(stream, batch.Next, 2)
	if !errors.Is(err, impl.ErrCookieStale) {
		t.Fatalf("stale read error = %v, want ErrCookieStale", err)
	}
	if len(stale.Entries) != 0 {
		t.Fatalf("stale read returned partial entries %+v", stale.Entries)
	}
	if current, err := c.Generation("dir-a"); err != nil || current != 2 {
		t.Fatalf("generation after modification = %d/%v, want 2", current, err)
	}
	stats := c.Stats()
	if stats.Entries != 4 || stats.StaleReads != 1 {
		t.Fatalf("stats after stale read = %+v, want four entries and one stale read", stats)
	}
}

func TestStaleReadRestartsWithoutSkippingOrDuplicating(t *testing.T) {
	c := newCursorStore(4, 8)
	mustCreateDir(t, c, "dir-a", []string{"a", "b", "c"})
	stream := mustOpenStream(t, c, "dir-a")
	batch := mustReadDir(t, c, stream, impl.Cookie{}, 2)
	if _, err := c.AddEntry("dir-a", "d"); err != nil {
		t.Fatalf("AddEntry failed: %v", err)
	}
	if _, err := c.ReadDir(stream, batch.Next, 2); !errors.Is(err, impl.ErrCookieStale) {
		t.Fatal("expected the outstanding cookie to go stale")
	}
	position, err := c.Position(stream)
	if err != nil {
		t.Fatalf("Position after stale read failed: %v", err)
	}
	wantPosition := impl.Cookie{DirID: "dir-a", Generation: 2, Offset: 0, Stream: stream}
	if position != wantPosition {
		t.Fatalf("position after stale read = %+v, want %+v", position, wantPosition)
	}
	restarted := mustReadDir(t, c, stream, impl.Cookie{}, 8)
	wantEntries := []string{"a", "b", "c", "d"}
	if len(restarted.Entries) != len(wantEntries) {
		t.Fatalf("restarted entries = %+v, want %+v", restarted.Entries, wantEntries)
	}
	for i, entry := range wantEntries {
		if restarted.Entries[i] != entry {
			t.Fatalf("restarted entries = %+v, want %+v", restarted.Entries, wantEntries)
		}
	}
	if !restarted.EOF || restarted.Next.Offset != 4 {
		t.Fatalf("restarted batch = %+v, want EOF at offset 4", restarted)
	}
}

func TestCookieIsValidForOneStreamOnly(t *testing.T) {
	c := newCursorStore(4, 8)
	mustCreateDir(t, c, "dir-a", []string{"a", "b", "c", "d"})
	first := mustOpenStream(t, c, "dir-a")
	second := mustOpenStream(t, c, "dir-a")
	firstBatch := mustReadDir(t, c, first, impl.Cookie{}, 2)
	secondBatch := mustReadDir(t, c, second, impl.Cookie{}, 3)
	if _, err := c.ReadDir(second, firstBatch.Next, 1); !errors.Is(err, impl.ErrCookieForeign) {
		t.Fatalf("cookie reuse on another stream error = %v, want ErrCookieForeign", err)
	}
	if position, err := c.Position(second); err != nil || position != secondBatch.Next {
		t.Fatalf("second stream position = %+v/%v, want %+v", position, err, secondBatch.Next)
	}
	if _, err := c.ReadDir(first, secondBatch.Next, 1); !errors.Is(err, impl.ErrCookieForeign) {
		t.Fatalf("cookie reuse on first stream error = %v, want ErrCookieForeign", err)
	}
	tail := mustReadDir(t, c, first, firstBatch.Next, 2)
	if len(tail.Entries) != 2 || tail.Entries[0] != "c" || tail.Entries[1] != "d" {
		t.Fatalf("owner stream tail = %+v, want c,d", tail.Entries)
	}
}

func TestCloseInvalidatesStreamAndItsCookies(t *testing.T) {
	c := newCursorStore(4, 8)
	mustCreateDir(t, c, "dir-a", []string{"a", "b"})
	stream := mustOpenStream(t, c, "dir-a")
	batch := mustReadDir(t, c, stream, impl.Cookie{}, 1)
	if err := c.Close(stream); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
	if _, err := c.ReadDir(stream, batch.Next, 1); !errors.Is(err, impl.ErrStreamClosed) {
		t.Fatalf("read after close error = %v, want ErrStreamClosed", err)
	}
	if _, err := c.Position(stream); !errors.Is(err, impl.ErrStreamClosed) {
		t.Fatalf("position after close error = %v, want ErrStreamClosed", err)
	}
	if err := c.Seek(stream, batch.Next); !errors.Is(err, impl.ErrStreamClosed) {
		t.Fatalf("seek after close error = %v, want ErrStreamClosed", err)
	}
	if err := c.Close(stream); !errors.Is(err, impl.ErrStreamClosed) {
		t.Fatalf("second close error = %v, want ErrStreamClosed", err)
	}
	stats := c.Stats()
	if stats.Streams != 1 || stats.OpenStreams != 0 || stats.ClosedStreams != 1 {
		t.Fatalf("stats after close = %+v, want one closed stream", stats)
	}
}

func TestSeekMovesForwardOnly(t *testing.T) {
	c := newCursorStore(4, 8)
	mustCreateDir(t, c, "dir-a", []string{"a", "b", "c", "d"})
	stream := mustOpenStream(t, c, "dir-a")
	first := mustReadDir(t, c, stream, impl.Cookie{}, 2)
	back := impl.Cookie{DirID: "dir-a", Generation: 1, Offset: 1, Stream: stream}
	if err := c.Seek(stream, back); !errors.Is(err, impl.ErrCookieBackward) {
		t.Fatalf("backward seek error = %v, want ErrCookieBackward", err)
	}
	if position, err := c.Position(stream); err != nil || position != first.Next {
		t.Fatalf("position after backward seek = %+v/%v, want %+v", position, err, first.Next)
	}
	forward := impl.Cookie{DirID: "dir-a", Generation: 1, Offset: 3, Stream: stream}
	if err := c.Seek(stream, forward); err != nil {
		t.Fatalf("forward seek failed: %v", err)
	}
	batch := mustReadDir(t, c, stream, forward, 1)
	if len(batch.Entries) != 1 || batch.Entries[0] != "d" {
		t.Fatalf("batch after forward seek = %+v, want d", batch.Entries)
	}
	if err := c.Seek(stream, impl.Cookie{DirID: "dir-a", Generation: 1, Offset: 9, Stream: stream}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("seek past end error = %v, want ErrInvalidRequest", err)
	}
	if err := c.Seek(stream, impl.Cookie{DirID: "dir-b", Generation: 1, Offset: 3, Stream: stream}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("seek with another directory error = %v, want ErrInvalidRequest", err)
	}
	if err := c.Seek(stream, impl.Cookie{DirID: "dir-a", Generation: 0, Offset: 3, Stream: stream}); !errors.Is(err, impl.ErrCookieStale) {
		t.Fatalf("seek with old generation error = %v, want ErrCookieStale", err)
	}
	if position, err := c.Position(stream); err != nil || position.Offset != 3 {
		t.Fatalf("position after rejected seeks = %+v/%v, want offset 3", position, err)
	}
}

func TestOpenStreamsAdvanceIndependently(t *testing.T) {
	c := newCursorStore(4, 8)
	mustCreateDir(t, c, "dir-a", []string{"a", "b", "c", "d"})
	first := mustOpenStream(t, c, "dir-a")
	second := mustOpenStream(t, c, "dir-a")
	firstBatch := mustReadDir(t, c, first, impl.Cookie{}, 2)
	secondBatch := mustReadDir(t, c, second, impl.Cookie{}, 1)
	firstTail := mustReadDir(t, c, first, firstBatch.Next, 1)
	secondTail := mustReadDir(t, c, second, secondBatch.Next, 1)
	if len(firstTail.Entries) != 1 || firstTail.Entries[0] != "c" {
		t.Fatalf("first stream tail = %+v, want c", firstTail.Entries)
	}
	if len(secondTail.Entries) != 1 || secondTail.Entries[0] != "b" {
		t.Fatalf("second stream tail = %+v, want b", secondTail.Entries)
	}
	stats := c.Stats()
	if stats.Streams != 2 || stats.OpenStreams != 2 {
		t.Fatalf("stream stats = %+v, want two open streams", stats)
	}
}

func TestGenerationCapRejectsFurtherChanges(t *testing.T) {
	c := newCursorStore(4, 3)
	mustCreateDir(t, c, "dir-a", []string{"a"})
	if generation, err := c.AddEntry("dir-a", "b"); err != nil || generation != 2 {
		t.Fatalf("first change = %d/%v, want generation 2", generation, err)
	}
	if generation, err := c.AddEntry("dir-a", "c"); err != nil || generation != 3 {
		t.Fatalf("second change = %d/%v, want generation 3", generation, err)
	}
	if _, err := c.AddEntry("dir-a", "d"); !errors.Is(err, impl.ErrGenerationBudget) {
		t.Fatalf("change at generation cap error = %v, want ErrGenerationBudget", err)
	}
	if _, err := c.RemoveEntry("dir-a", "b"); !errors.Is(err, impl.ErrGenerationBudget) {
		t.Fatalf("removal at generation cap error = %v, want ErrGenerationBudget", err)
	}
	if current, err := c.Generation("dir-a"); err != nil || current != 3 {
		t.Fatalf("generation at cap = %d/%v, want 3", current, err)
	}
	stats := c.Stats()
	if stats.Entries != 3 {
		t.Fatalf("entries at generation cap = %d, want 3", stats.Entries)
	}
}

func TestRemoveEntryAdvancesGenerationAndRejectsUnknownNames(t *testing.T) {
	c := newCursorStore(4, 8)
	mustCreateDir(t, c, "dir-a", []string{"a", "b", "c"})
	stream := mustOpenStream(t, c, "dir-a")
	batch := mustReadDir(t, c, stream, impl.Cookie{}, 1)
	generation, err := c.RemoveEntry("dir-a", "c")
	if err != nil || generation != 2 {
		t.Fatalf("RemoveEntry = %d/%v, want generation 2", generation, err)
	}
	if _, err := c.ReadDir(stream, batch.Next, 1); !errors.Is(err, impl.ErrCookieStale) {
		t.Fatal("removal did not stale the outstanding cookie")
	}
	afterRemoval := mustReadDir(t, c, stream, impl.Cookie{}, 8)
	if len(afterRemoval.Entries) != 2 || afterRemoval.Entries[0] != "a" || afterRemoval.Entries[1] != "b" {
		t.Fatalf("entries after removal = %+v, want a,b", afterRemoval.Entries)
	}
	if generation, err := c.AddEntry("dir-a", "c"); err != nil || generation != 3 {
		t.Fatalf("re-add = %d/%v, want generation 3", generation, err)
	}
	if _, err := c.RemoveEntry("dir-a", "ghost"); !errors.Is(err, impl.ErrEntryNotFound) {
		t.Fatalf("unknown removal error = %v, want ErrEntryNotFound", err)
	}
	if _, err := c.AddEntry("dir-a", "a"); !errors.Is(err, impl.ErrEntryExists) {
		t.Fatalf("duplicate add error = %v, want ErrEntryExists", err)
	}
}

func TestSnapshotRestoreResumesStreamPosition(t *testing.T) {
	c := newCursorStore(4, 8)
	mustCreateDir(t, c, "dir-a", []string{"a", "b", "c", "d"})
	stream := mustOpenStream(t, c, "dir-a")
	batch := mustReadDir(t, c, stream, impl.Cookie{}, 2)
	data, err := c.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newCursorStore(4, 8)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != c.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), c.Config())
	}
	position, err := restored.Position(stream)
	if err != nil || position != batch.Next {
		t.Fatalf("restored position = %+v/%v, want %+v", position, err, batch.Next)
	}
	tail := mustReadDir(t, restored, stream, batch.Next, 2)
	if len(tail.Entries) != 2 || tail.Entries[0] != "c" || tail.Entries[1] != "d" || !tail.EOF {
		t.Fatalf("restored tail = %+v, want c,d and EOF", tail)
	}
	if restored.Stats() != c.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), c.Stats())
	}
}

func TestRestoreRejectsMalformedSnapshotAndKeepsState(t *testing.T) {
	c := newCursorStore(4, 8)
	mustCreateDir(t, c, "dir-a", []string{"a", "b"})
	stream := mustOpenStream(t, c, "dir-a")
	batch := mustReadDir(t, c, stream, impl.Cookie{}, 1)
	before := c.Stats()
	if err := c.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := c.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	position, err := c.Position(stream)
	if err != nil || position != batch.Next {
		t.Fatalf("position after rejected restore = %+v/%v, want %+v", position, err, batch.Next)
	}
	if current, err := c.Generation("dir-a"); err != nil || current != 1 {
		t.Fatalf("generation after rejected restore = %d/%v, want 1", current, err)
	}
	if after := c.Stats(); after != before {
		t.Fatalf("stats after rejected restore = %+v, want %+v", after, before)
	}
}
