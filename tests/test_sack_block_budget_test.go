package task

import (
	"errors"
	"reflect"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch66-go-safety-net-10"
)

func newSack() *impl.SackBlockBudget {
	return impl.NewSackBlockBudget(impl.SackConfig{MaxBlocks: 4, MaxCovered: 1000})
}

func newTightSack() *impl.SackBlockBudget {
	return impl.NewSackBlockBudget(impl.SackConfig{MaxBlocks: 4, MaxCovered: 20})
}

func mustWindow(t *testing.T, s *impl.SackBlockBudget, left, right uint64) {
	t.Helper()
	if err := s.SetWindow(left, right); err != nil {
		t.Fatalf("SetWindow(%d, %d) failed: %v", left, right, err)
	}
}

func mustAccept(t *testing.T, s *impl.SackBlockBudget, blocks []impl.SackBlock) impl.SackVerdict {
	t.Helper()
	verdict, err := s.Accept(blocks)
	if err != nil {
		t.Fatalf("Accept(%+v) failed: %v", blocks, err)
	}
	return verdict
}

func TestSetWindowValidatesAndClearsTable(t *testing.T) {
	s := newSack()
	if err := s.SetWindow(10, 10); !errors.Is(err, impl.ErrInvalidWindow) {
		t.Fatalf("equal bounds error = %v, want ErrInvalidWindow", err)
	}
	if err := s.SetWindow(20, 10); !errors.Is(err, impl.ErrInvalidWindow) {
		t.Fatalf("inverted bounds error = %v, want ErrInvalidWindow", err)
	}
	if _, _, ok := s.Window(); ok {
		t.Fatal("Window reported a window before one was set")
	}
	if _, err := s.Accept([]impl.SackBlock{{Left: 0, Right: 1}}); !errors.Is(err, impl.ErrNoWindow) {
		t.Fatalf("accept without window error = %v, want ErrNoWindow", err)
	}
	mustWindow(t, s, 0, 100)
	if _, err := s.Accept([]impl.SackBlock{{Left: 10, Right: 20}}); err != nil {
		t.Fatalf("accept with window failed: %v", err)
	}
	mustWindow(t, s, 0, 200)
	if table := s.Table(); table.Revision != 0 || len(table.Blocks) != 0 {
		t.Fatalf("table after new window = %+v, want an empty table", table)
	}
	left, right, ok := s.Window()
	if !ok || left != 0 || right != 200 {
		t.Fatalf("window = %d/%d/%v, want 0/200/true", left, right, ok)
	}
}

func TestParseRequiresWindow(t *testing.T) {
	s := newSack()
	if _, err := s.Parse([]impl.SackBlock{{Left: 0, Right: 1}}); !errors.Is(err, impl.ErrNoWindow) {
		t.Fatalf("parse without window error = %v, want ErrNoWindow", err)
	}
	mustWindow(t, s, 0, 100)
	blocks, err := s.Parse([]impl.SackBlock{{Left: 10, Right: 20}})
	if err != nil || len(blocks) != 1 {
		t.Fatalf("parse = %+v/%v, want one block", blocks, err)
	}
}

func TestParseRejectsInvalidBlocks(t *testing.T) {
	s := newSack()
	mustWindow(t, s, 0, 100)
	if _, err := s.Parse([]impl.SackBlock{{Left: 5, Right: 5}}); !errors.Is(err, impl.ErrInvalidBlock) {
		t.Fatalf("empty block error = %v, want ErrInvalidBlock", err)
	}
	if _, err := s.Parse([]impl.SackBlock{{Left: 9, Right: 4}}); !errors.Is(err, impl.ErrInvalidBlock) {
		t.Fatalf("inverted block error = %v, want ErrInvalidBlock", err)
	}
}

func TestParseRejectsOutOfWindow(t *testing.T) {
	s := newSack()
	mustWindow(t, s, 10, 100)
	if _, err := s.Parse([]impl.SackBlock{{Left: 5, Right: 20}}); !errors.Is(err, impl.ErrBlockOutOfWindow) {
		t.Fatalf("left outside window error = %v, want ErrBlockOutOfWindow", err)
	}
	if _, err := s.Parse([]impl.SackBlock{{Left: 80, Right: 101}}); !errors.Is(err, impl.ErrBlockOutOfWindow) {
		t.Fatalf("right outside window error = %v, want ErrBlockOutOfWindow", err)
	}
}

func TestParseOrdersAndMerges(t *testing.T) {
	s := newSack()
	mustWindow(t, s, 0, 100)
	blocks, err := s.Parse([]impl.SackBlock{
		{Left: 30, Right: 40},
		{Left: 10, Right: 20},
		{Left: 20, Right: 25},
		{Left: 50, Right: 60},
	})
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	want := []impl.SackBlock{
		{Left: 10, Right: 25},
		{Left: 30, Right: 40},
		{Left: 50, Right: 60},
	}
	if !slices.Equal(blocks, want) {
		t.Fatalf("blocks = %+v, want %+v", blocks, want)
	}
}

func TestParseRejectsOverlap(t *testing.T) {
	s := newSack()
	mustWindow(t, s, 0, 100)
	if _, err := s.Parse([]impl.SackBlock{{Left: 10, Right: 30}, {Left: 20, Right: 40}}); !errors.Is(err, impl.ErrOverlap) {
		t.Fatalf("overlap error = %v, want ErrOverlap", err)
	}
	if _, err := s.Parse([]impl.SackBlock{{Left: 10, Right: 30}, {Left: 29, Right: 40}}); !errors.Is(err, impl.ErrOverlap) {
		t.Fatalf("one byte overlap error = %v, want ErrOverlap", err)
	}
}

func TestAcceptRejectsOverlapKeepsPrevious(t *testing.T) {
	s := newSack()
	mustWindow(t, s, 0, 100)
	mustAccept(t, s, []impl.SackBlock{{Left: 10, Right: 20}})
	if _, err := s.Accept([]impl.SackBlock{{Left: 30, Right: 40}, {Left: 35, Right: 50}}); !errors.Is(err, impl.ErrOverlap) {
		t.Fatalf("overlapping table error = %v, want ErrOverlap", err)
	}
	table := s.Table()
	if table.Revision != 1 || !slices.Equal(table.Blocks, []impl.SackBlock{{Left: 10, Right: 20}}) {
		t.Fatalf("table after rejection = %+v, want the previous table", table)
	}
	if stats := s.Stats(); stats.Rejected != 1 || stats.Accepted != 1 {
		t.Fatalf("stats = %+v, want one accepted and one rejected", stats)
	}
}

func TestAcceptEnforcesBlockBudget(t *testing.T) {
	s := newSack()
	mustWindow(t, s, 0, 100)
	five := []impl.SackBlock{
		{Left: 0, Right: 5},
		{Left: 10, Right: 15},
		{Left: 20, Right: 25},
		{Left: 30, Right: 35},
		{Left: 40, Right: 45},
	}
	if _, err := s.Accept(five); !errors.Is(err, impl.ErrBlockBudget) {
		t.Fatalf("block budget error = %v, want ErrBlockBudget", err)
	}
	if table := s.Table(); table.Revision != 0 || len(table.Blocks) != 0 {
		t.Fatalf("table after block budget = %+v, want an empty table", table)
	}
	if gaps := s.RetransmitRanges(); !slices.Equal(gaps, []impl.SackBlock{{Left: 0, Right: 100}}) {
		t.Fatalf("gaps after block budget = %+v, want the whole window", gaps)
	}
	if stats := s.Stats(); stats.Rejected != 1 {
		t.Fatalf("rejected count = %d, want 1", stats.Rejected)
	}
}

func TestAcceptEnforcesCoveredBudget(t *testing.T) {
	s := newTightSack()
	mustWindow(t, s, 0, 1000)
	mustAccept(t, s, []impl.SackBlock{{Left: 0, Right: 15}})
	if _, err := s.Accept([]impl.SackBlock{{Left: 100, Right: 125}}); !errors.Is(err, impl.ErrCoverBudget) {
		t.Fatalf("covered budget error = %v, want ErrCoverBudget", err)
	}
	table := s.Table()
	if table.Revision != 1 || !slices.Equal(table.Blocks, []impl.SackBlock{{Left: 0, Right: 15}}) {
		t.Fatalf("table after covered budget = %+v, want the previous table", table)
	}
}

func TestAcceptPublishesTableAndStats(t *testing.T) {
	s := newSack()
	mustWindow(t, s, 0, 100)
	verdict := mustAccept(t, s, []impl.SackBlock{{Left: 10, Right: 20}, {Left: 30, Right: 35}})
	if !verdict.Accepted || verdict.Revision != 1 || verdict.Covered != 15 || len(verdict.Blocks) != 2 {
		t.Fatalf("verdict = %+v, want an accepted table of two blocks covering 15 bytes", verdict)
	}
	table := s.Table()
	if table.Revision != 1 || table.WindowLeft != 0 || table.WindowRight != 100 || table.Covered != 15 || len(table.Blocks) != 2 {
		t.Fatalf("table = %+v, want revision 1 over the full window", table)
	}
	stats := s.Stats()
	if stats.Accepted != 1 || stats.Blocks != 2 || stats.Covered != 15 || stats.Rejected != 0 {
		t.Fatalf("stats = %+v, want one accepted table", stats)
	}
	second := mustAccept(t, s, []impl.SackBlock{{Left: 40, Right: 50}})
	if second.Revision != 2 || second.Covered != 10 {
		t.Fatalf("second verdict = %+v, want revision 2 covering 10 bytes", second)
	}
	if table := s.Table(); !slices.Equal(table.Blocks, []impl.SackBlock{{Left: 40, Right: 50}}) {
		t.Fatalf("second table = %+v, want the single new block", table)
	}
}

func TestRetransmitRangesReportGaps(t *testing.T) {
	s := newSack()
	mustWindow(t, s, 0, 100)
	if gaps := s.RetransmitRanges(); !slices.Equal(gaps, []impl.SackBlock{{Left: 0, Right: 100}}) {
		t.Fatalf("gaps before any table = %+v, want the whole window", gaps)
	}
	mustAccept(t, s, []impl.SackBlock{{Left: 10, Right: 20}, {Left: 30, Right: 40}})
	want := []impl.SackBlock{
		{Left: 0, Right: 10},
		{Left: 20, Right: 30},
		{Left: 40, Right: 100},
	}
	if gaps := s.RetransmitRanges(); !slices.Equal(gaps, want) {
		t.Fatalf("gaps = %+v, want %+v", gaps, want)
	}
}

func TestRejectedTableDoesNotChangeRetransmit(t *testing.T) {
	s := newSack()
	mustWindow(t, s, 0, 100)
	mustAccept(t, s, []impl.SackBlock{{Left: 10, Right: 20}})
	before := s.RetransmitRanges()
	if _, err := s.Accept([]impl.SackBlock{{Left: 30, Right: 40}, {Left: 35, Right: 50}}); !errors.Is(err, impl.ErrOverlap) {
		t.Fatalf("overlapping table error = %v, want ErrOverlap", err)
	}
	if after := s.RetransmitRanges(); !slices.Equal(after, before) {
		t.Fatalf("gaps after rejection = %+v, want %+v", after, before)
	}
	if stats := s.Stats(); stats.Rejected != 1 {
		t.Fatalf("rejected count = %d, want 1", stats.Rejected)
	}
}

func TestConcurrentAcceptKeepsSingleTable(t *testing.T) {
	s := newSack()
	mustWindow(t, s, 0, 100)
	blocks := []impl.SackBlock{{Left: 10, Right: 20}, {Left: 30, Right: 40}}
	const workers = 16
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := s.Accept(blocks)
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent accept error = %v", err)
		}
	}
	table := s.Table()
	if table.Revision != workers || !slices.Equal(table.Blocks, blocks) {
		t.Fatalf("table = %+v, want revision %d with the accepted blocks", table, workers)
	}
	if stats := s.Stats(); stats.Accepted != workers {
		t.Fatalf("accepted count = %d, want %d", stats.Accepted, workers)
	}
}

func TestSnapshotRestore(t *testing.T) {
	s := newSack()
	mustWindow(t, s, 0, 100)
	mustAccept(t, s, []impl.SackBlock{{Left: 10, Right: 20}})
	data, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newSack()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if !reflect.DeepEqual(restored.Table(), s.Table()) {
		t.Fatalf("restored table = %+v, want %+v", restored.Table(), s.Table())
	}
	if !reflect.DeepEqual(restored.Stats(), s.Stats()) {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), s.Stats())
	}
	left, right, ok := restored.Window()
	if !ok || left != 0 || right != 100 {
		t.Fatalf("restored window = %d/%d/%v, want 0/100/true", left, right, ok)
	}
	mustAccept(t, restored, []impl.SackBlock{{Left: 30, Right: 40}})
	if restored.Table().Revision != 2 {
		t.Fatalf("revision after restore = %d, want 2", restored.Table().Revision)
	}
}

func TestRestoreRejectsMalformed(t *testing.T) {
	s := newSack()
	mustWindow(t, s, 0, 100)
	mustAccept(t, s, []impl.SackBlock{{Left: 10, Right: 20}})
	before := s.Table()
	if err := s.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := s.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if !reflect.DeepEqual(s.Table(), before) {
		t.Fatalf("table after bad restore = %+v, want %+v", s.Table(), before)
	}
}
