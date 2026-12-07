package task

import (
	"errors"
	"math"
	"reflect"
	"testing"

	impl "gsb/batch66-go-game-render-07"
)

func sorterConfig() impl.SortConfig {
	return impl.SortConfig{
		BucketWidth:      10,
		MaxBuckets:       4,
		SubmitBudget:     2,
		MaxStateSwitches: 4,
	}
}

func opaqueItem(id int, shader, material string, depth float64) impl.DrawItem {
	return impl.DrawItem{
		ID:       id,
		Shader:   shader,
		Material: material,
		MinDepth: depth,
		MaxDepth: depth,
	}
}

func mustBeginSort(t *testing.T, s *impl.EarlyZDrawSorter, frameID int) {
	t.Helper()
	if err := s.BeginFrame(frameID); err != nil {
		t.Fatalf("BeginFrame(%d) failed: %v", frameID, err)
	}
}

func mustSubmitSort(t *testing.T, s *impl.EarlyZDrawSorter, items []impl.DrawItem) {
	t.Helper()
	if err := s.Submit(items); err != nil {
		t.Fatalf("Submit(%d items) failed: %v", len(items), err)
	}
}

func mustSortBuckets(t *testing.T, s *impl.EarlyZDrawSorter) []impl.DepthBucket {
	t.Helper()
	buckets, err := s.Sort()
	if err != nil {
		t.Fatalf("Sort failed: %v", err)
	}
	return buckets
}

func mustCommitSort(t *testing.T, s *impl.EarlyZDrawSorter) impl.DrawList {
	t.Helper()
	list, err := s.Commit()
	if err != nil {
		t.Fatalf("Commit failed: %v", err)
	}
	return list
}

func TestBeginFrameValidatesConfigAndFrame(t *testing.T) {
	s := impl.NewEarlyZDrawSorter(sorterConfig())
	if err := s.BeginFrame(-1); !errors.Is(err, impl.ErrInvalidFrame) {
		t.Fatalf("negative frame error = %v, want ErrInvalidFrame", err)
	}
	cases := []struct {
		name string
		cfg  impl.SortConfig
	}{
		{"zero bucket width", impl.SortConfig{BucketWidth: 0, MaxBuckets: 4, SubmitBudget: 2}},
		{"zero buckets", impl.SortConfig{BucketWidth: 10, MaxBuckets: 0, SubmitBudget: 2}},
		{"zero budget", impl.SortConfig{BucketWidth: 10, MaxBuckets: 4, SubmitBudget: 0}},
		{"negative switches", impl.SortConfig{BucketWidth: 10, MaxBuckets: 4, SubmitBudget: 2, MaxStateSwitches: -1}},
	}
	for _, tc := range cases {
		bad := impl.NewEarlyZDrawSorter(tc.cfg)
		if err := bad.BeginFrame(0); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("%s error = %v, want ErrInvalidConfig", tc.name, err)
		}
	}
	mustBeginSort(t, s, 3)
	if got := s.Config(); got != sorterConfig() {
		t.Fatalf("Config = %+v, want %+v", got, sorterConfig())
	}
}

func TestSubmitValidatesItems(t *testing.T) {
	s := impl.NewEarlyZDrawSorter(sorterConfig())
	if err := s.Submit([]impl.DrawItem{opaqueItem(1, "s", "m", 1)}); !errors.Is(err, impl.ErrNoFrame) {
		t.Fatalf("submit before frame error = %v, want ErrNoFrame", err)
	}
	mustBeginSort(t, s, 1)
	bad := []impl.DrawItem{
		{ID: 0, Shader: "s", Material: "m", MinDepth: 1, MaxDepth: 1},
		{ID: 1, Shader: "", Material: "m", MinDepth: 1, MaxDepth: 1},
		{ID: 1, Shader: "s", Material: "", MinDepth: 1, MaxDepth: 1},
		{ID: 1, Shader: "s", Material: "m", MinDepth: -1, MaxDepth: 1},
		{ID: 1, Shader: "s", Material: "m", MinDepth: 2, MaxDepth: 1},
		{ID: 1, Shader: "s", Material: "m", MinDepth: math.NaN(), MaxDepth: 1},
	}
	for i, item := range bad {
		if err := s.Submit([]impl.DrawItem{item}); !errors.Is(err, impl.ErrInvalidItem) {
			t.Fatalf("case %d error = %v, want ErrInvalidItem", i, err)
		}
	}
	mustSubmitSort(t, s, []impl.DrawItem{opaqueItem(1, "s", "m", 1)})
	if stats := s.Stats(); stats.Items != 1 || stats.Rejected != len(bad) {
		t.Fatalf("Stats = %+v, want one item and %d rejects", stats, len(bad))
	}
}

func TestSubmitRejectsDuplicateIDs(t *testing.T) {
	s := impl.NewEarlyZDrawSorter(sorterConfig())
	mustBeginSort(t, s, 1)
	mustSubmitSort(t, s, []impl.DrawItem{opaqueItem(1, "s", "m", 1)})
	if err := s.Submit([]impl.DrawItem{opaqueItem(1, "s", "m", 2)}); !errors.Is(err, impl.ErrDuplicateItem) {
		t.Fatalf("duplicate against existing error = %v, want ErrDuplicateItem", err)
	}
	if err := s.Submit([]impl.DrawItem{opaqueItem(2, "s", "m", 2), opaqueItem(2, "s", "m", 3)}); !errors.Is(err, impl.ErrDuplicateItem) {
		t.Fatalf("duplicate in batch error = %v, want ErrDuplicateItem", err)
	}
	if stats := s.Stats(); stats.Items != 1 {
		t.Fatalf("Stats.Items = %d, want 1", stats.Items)
	}
}

func TestSubmitIsAtomicOnInvalidBatch(t *testing.T) {
	s := impl.NewEarlyZDrawSorter(sorterConfig())
	mustBeginSort(t, s, 1)
	batch := []impl.DrawItem{
		opaqueItem(1, "s", "m", 1),
		{ID: 2, Shader: "s", Material: "", MinDepth: 2, MaxDepth: 2},
	}
	if err := s.Submit(batch); !errors.Is(err, impl.ErrInvalidItem) {
		t.Fatalf("invalid batch error = %v, want ErrInvalidItem", err)
	}
	if stats := s.Stats(); stats.Items != 0 {
		t.Fatalf("Stats.Items after invalid batch = %d, want 0", stats.Items)
	}
	mustSubmitSort(t, s, []impl.DrawItem{opaqueItem(1, "s", "m", 1)})
	if stats := s.Stats(); stats.Items != 1 {
		t.Fatalf("Stats.Items = %d, want 1", stats.Items)
	}
}

func TestSortRequiresItemsAndPrecedesCommit(t *testing.T) {
	s := impl.NewEarlyZDrawSorter(sorterConfig())
	mustBeginSort(t, s, 1)
	if _, err := s.Sort(); !errors.Is(err, impl.ErrNoItems) {
		t.Fatalf("empty sort error = %v, want ErrNoItems", err)
	}
	if _, err := s.Commit(); !errors.Is(err, impl.ErrNotSorted) {
		t.Fatalf("commit before sort error = %v, want ErrNotSorted", err)
	}
	mustSubmitSort(t, s, []impl.DrawItem{opaqueItem(1, "s", "m", 1)})
	if _, err := s.Commit(); !errors.Is(err, impl.ErrNotSorted) {
		t.Fatalf("commit before sort with items error = %v, want ErrNotSorted", err)
	}
	if _, err := s.Sort(); err != nil {
		t.Fatalf("Sort failed: %v", err)
	}
	if err := s.Submit([]impl.DrawItem{opaqueItem(2, "s", "m", 2)}); !errors.Is(err, impl.ErrFrameLocked) {
		t.Fatalf("submit after sort error = %v, want ErrFrameLocked", err)
	}
}

func TestSortAssignsNearestDepthBuckets(t *testing.T) {
	cfg := sorterConfig()
	cfg.BucketWidth = 10
	cfg.MaxBuckets = 2
	s := impl.NewEarlyZDrawSorter(cfg)
	mustBeginSort(t, s, 1)
	mustSubmitSort(t, s, []impl.DrawItem{
		opaqueItem(1, "a", "m", 1),
		opaqueItem(2, "b", "m", 25),
		opaqueItem(3, "c", "m", 99),
	})
	buckets := mustSortBuckets(t, s)
	if len(buckets) != 2 {
		t.Fatalf("buckets = %+v, want two buckets", buckets)
	}
	if buckets[0].Index != 0 || !reflect.DeepEqual(buckets[0].Items, []int{1}) {
		t.Fatalf("first bucket = %+v, want index 0 with item 1", buckets[0])
	}
	if buckets[1].Index != 1 || !reflect.DeepEqual(buckets[1].Items, []int{2, 3}) {
		t.Fatalf("second bucket = %+v, want index 1 with items 2 and 3", buckets[1])
	}
}

func TestSortGroupsByStateKeyInsideBucket(t *testing.T) {
	s := impl.NewEarlyZDrawSorter(sorterConfig())
	mustBeginSort(t, s, 1)
	mustSubmitSort(t, s, []impl.DrawItem{
		opaqueItem(1, "s", "m1", 5),
		opaqueItem(2, "s", "m2", 5),
		opaqueItem(3, "s", "m1", 5),
	})
	buckets := mustSortBuckets(t, s)
	if len(buckets) != 1 {
		t.Fatalf("buckets = %+v, want one bucket", buckets)
	}
	if !reflect.DeepEqual(buckets[0].Items, []int{1, 3, 2}) {
		t.Fatalf("bucket items = %v, want [1 3 2]", buckets[0].Items)
	}
	if stats := s.Stats(); stats.StateSwitches != 1 {
		t.Fatalf("Stats.StateSwitches = %d, want 1", stats.StateSwitches)
	}
}

func TestSortHonorsStateSwitchBudget(t *testing.T) {
	cfg := sorterConfig()
	cfg.MaxStateSwitches = 1
	s := impl.NewEarlyZDrawSorter(cfg)
	mustBeginSort(t, s, 1)
	mustSubmitSort(t, s, []impl.DrawItem{
		opaqueItem(9, "s", "m1", 5),
		opaqueItem(8, "s", "m2", 5),
		opaqueItem(1, "s", "m3", 5),
		opaqueItem(2, "s", "m3", 5),
	})
	buckets := mustSortBuckets(t, s)
	if len(buckets) != 1 {
		t.Fatalf("buckets = %+v, want one bucket", buckets)
	}
	if !reflect.DeepEqual(buckets[0].Items, []int{9, 1, 2, 8}) {
		t.Fatalf("bucket items = %v, want [9 1 2 8]", buckets[0].Items)
	}
	if stats := s.Stats(); stats.StateSwitches != 1 {
		t.Fatalf("Stats.StateSwitches = %d, want one executed switch", stats.StateSwitches)
	}
}

func TestCommitKeepsPreviousTailUntilOverwritten(t *testing.T) {
	s := impl.NewEarlyZDrawSorter(sorterConfig())
	mustBeginSort(t, s, 1)
	mustSubmitSort(t, s, []impl.DrawItem{
		opaqueItem(1, "s", "m", 1),
		opaqueItem(2, "s", "m", 2),
		opaqueItem(3, "s", "m", 3),
		opaqueItem(4, "s", "m", 4),
	})
	mustSortBuckets(t, s)
	mustCommitSort(t, s)
	first := mustCommitSort(t, s)
	if !first.Sealed || !reflect.DeepEqual(first.Items, []int{1, 2, 3, 4}) {
		t.Fatalf("first frame list = %+v, want sealed [1 2 3 4]", first)
	}

	mustBeginSort(t, s, 2)
	mustSubmitSort(t, s, []impl.DrawItem{
		opaqueItem(11, "s", "m", 1),
		opaqueItem(12, "s", "m", 2),
		opaqueItem(13, "s", "m", 3),
		opaqueItem(14, "s", "m", 4),
	})
	mustSortBuckets(t, s)
	partial := mustCommitSort(t, s)
	if partial.FrameID != 2 || partial.Committed != 2 || partial.Total != 4 || partial.Sealed {
		t.Fatalf("partial list = %+v, want frame 2 with 2 of 4 committed", partial)
	}
	if !reflect.DeepEqual(partial.Items, []int{11, 12, 3, 4}) {
		t.Fatalf("partial items = %v, want [11 12 3 4]", partial.Items)
	}
	final := mustCommitSort(t, s)
	if !final.Sealed || !reflect.DeepEqual(final.Items, []int{11, 12, 13, 14}) {
		t.Fatalf("final list = %+v, want sealed [11 12 13 14]", final)
	}
}

func TestCommitSealsAndIsIdempotent(t *testing.T) {
	s := impl.NewEarlyZDrawSorter(sorterConfig())
	mustBeginSort(t, s, 1)
	mustSubmitSort(t, s, []impl.DrawItem{
		opaqueItem(1, "s", "m", 1),
		opaqueItem(2, "s", "m", 2),
		opaqueItem(3, "s", "m", 3),
	})
	mustSortBuckets(t, s)
	mustCommitSort(t, s)
	sealed := mustCommitSort(t, s)
	if !sealed.Sealed {
		t.Fatalf("list = %+v, want sealed after two commits", sealed)
	}
	again := mustCommitSort(t, s)
	if !reflect.DeepEqual(again, sealed) {
		t.Fatalf("commit after seal = %+v, want %+v", again, sealed)
	}
	if pending := s.Pending(); pending != 0 {
		t.Fatalf("Pending = %d, want 0", pending)
	}
}

func TestCurrentAndPendingFollowCommitCursor(t *testing.T) {
	s := impl.NewEarlyZDrawSorter(sorterConfig())
	mustBeginSort(t, s, 4)
	mustSubmitSort(t, s, []impl.DrawItem{
		opaqueItem(1, "s", "m", 1),
		opaqueItem(2, "s", "m", 2),
		opaqueItem(3, "s", "m", 3),
		opaqueItem(4, "s", "m", 4),
	})
	mustSortBuckets(t, s)
	if _, ok := s.Current(); ok {
		t.Fatal("Current reported a draw list before the first commit")
	}
	if pending := s.Pending(); pending != 4 {
		t.Fatalf("Pending before commit = %d, want 4", pending)
	}
	partial := mustCommitSort(t, s)
	current, ok := s.Current()
	if !ok || !reflect.DeepEqual(current, partial) {
		t.Fatalf("Current = %+v/%v, want %+v", current, ok, partial)
	}
	if pending := s.Pending(); pending != 2 {
		t.Fatalf("Pending after first commit = %d, want 2", pending)
	}
	mustCommitSort(t, s)
	if pending := s.Pending(); pending != 0 {
		t.Fatalf("Pending after seal = %d, want 0", pending)
	}
}

func TestStatsCountFrameWork(t *testing.T) {
	s := impl.NewEarlyZDrawSorter(sorterConfig())
	mustBeginSort(t, s, 1)
	mustSubmitSort(t, s, []impl.DrawItem{
		opaqueItem(1, "s", "m", 1),
		opaqueItem(2, "s", "m", 2),
		opaqueItem(3, "s", "m", 3),
	})
	mustSortBuckets(t, s)
	mustCommitSort(t, s)
	mustCommitSort(t, s)
	stats := s.Stats()
	if stats.Frames != 1 || stats.Items != 3 || stats.Buckets != 1 {
		t.Fatalf("Stats = %+v, want one frame, three items and one bucket", stats)
	}
	if stats.StateSwitches != 0 || stats.Deferred != 0 || stats.Rejected != 0 {
		t.Fatalf("Stats = %+v, want no switches, no deferred items and no rejects", stats)
	}
}

func TestSnapshotRestoreContinuesCommit(t *testing.T) {
	build := func() *impl.EarlyZDrawSorter {
		s := impl.NewEarlyZDrawSorter(sorterConfig())
		mustBeginSort(t, s, 5)
		mustSubmitSort(t, s, []impl.DrawItem{
			opaqueItem(21, "s", "m", 1),
			opaqueItem(22, "s", "m", 2),
			opaqueItem(23, "s", "m", 3),
			opaqueItem(24, "s", "m", 4),
		})
		mustSortBuckets(t, s)
		mustCommitSort(t, s)
		return s
	}
	uninterrupted := build()
	mustCommitSort(t, uninterrupted)
	want := mustCommitSort(t, uninterrupted)

	interrupted := build()
	data, err := interrupted.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewEarlyZDrawSorter(impl.SortConfig{})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != sorterConfig() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), sorterConfig())
	}
	mustCommitSort(t, restored)
	got := mustCommitSort(t, restored)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("restored draw list = %+v, want %+v", got, want)
	}
	if restored.Stats() != uninterrupted.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), uninterrupted.Stats())
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	s := impl.NewEarlyZDrawSorter(sorterConfig())
	mustBeginSort(t, s, 1)
	mustSubmitSort(t, s, []impl.DrawItem{
		opaqueItem(1, "s", "m", 1),
		opaqueItem(2, "s", "m", 2),
		opaqueItem(3, "s", "m", 3),
	})
	mustSortBuckets(t, s)
	before := mustCommitSort(t, s)
	if err := s.Restore([]byte("not-a-draw-sorter-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := s.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	after, ok := s.Current()
	if !ok || !reflect.DeepEqual(after, before) {
		t.Fatalf("draw list after malformed restore = %+v/%v, want %+v", after, ok, before)
	}
	if pending := s.Pending(); pending != 1 {
		t.Fatalf("Pending after malformed restore = %d, want 1", pending)
	}
}

func TestSortOrderIsIndependentOfSubmissionOrder(t *testing.T) {
	items := []impl.DrawItem{
		opaqueItem(4, "d", "m", 30),
		opaqueItem(3, "a", "m", 10),
		opaqueItem(2, "b", "m", 10),
		opaqueItem(1, "c", "m", 20),
	}
	run := func(order []int) impl.DrawList {
		s := impl.NewEarlyZDrawSorter(sorterConfig())
		mustBeginSort(t, s, 1)
		batch := make([]impl.DrawItem, 0, len(order))
		for _, index := range order {
			batch = append(batch, items[index])
		}
		mustSubmitSort(t, s, batch)
		mustSortBuckets(t, s)
		mustCommitSort(t, s)
		return mustCommitSort(t, s)
	}
	forward := run([]int{0, 1, 2, 3})
	backward := run([]int{3, 2, 1, 0})
	if !reflect.DeepEqual(forward.Items, backward.Items) {
		t.Fatalf("forward order %v, backward order %v", forward.Items, backward.Items)
	}
	want := []int{3, 2, 1, 4}
	if !reflect.DeepEqual(forward.Items, want) {
		t.Fatalf("items = %v, want %v", forward.Items, want)
	}
}
