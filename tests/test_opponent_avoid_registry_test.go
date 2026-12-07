package task

import (
	"errors"
	"testing"

	impl "gsb/batch66-go-game-dev-12"
)

func newAvoidRegistry(budget, after, step int) *impl.OpponentAvoidRegistry {
	return impl.NewOpponentAvoidRegistry(impl.AvoidConfig{
		ListBudget: budget,
		RelaxAfter: after,
		RelaxStep:  step,
	})
}

func mustRecord(t *testing.T, r *impl.OpponentAvoidRegistry, matchID, opponentID string, endFrame, avoidFrames int) impl.AvoidEntry {
	t.Helper()
	entry, err := r.RecordMatch(impl.MatchRecord{
		MatchID:     matchID,
		OpponentID:  opponentID,
		EndFrame:    endFrame,
		AvoidFrames: avoidFrames,
	})
	if err != nil {
		t.Fatalf("RecordMatch(%q, %q) failed: %v", matchID, opponentID, err)
	}
	return entry
}

func mustBeginSearch(t *testing.T, r *impl.OpponentAvoidRegistry, searchID string, frame int) impl.SearchState {
	t.Helper()
	state, err := r.BeginSearch(searchID, frame)
	if err != nil {
		t.Fatalf("BeginSearch(%q, %d) failed: %v", searchID, frame, err)
	}
	return state
}

func mustRelax(t *testing.T, r *impl.OpponentAvoidRegistry, searchID string, frame int) impl.AvoidEntry {
	t.Helper()
	entry, err := r.Relax(searchID, frame)
	if err != nil {
		t.Fatalf("Relax(%q, %d) failed: %v", searchID, frame, err)
	}
	return entry
}

func TestAvoidConfigValidation(t *testing.T) {
	badConfigs := []impl.AvoidConfig{
		{ListBudget: 0, RelaxAfter: 0, RelaxStep: 1},
		{ListBudget: 2, RelaxAfter: -1, RelaxStep: 1},
		{ListBudget: 2, RelaxAfter: 0, RelaxStep: 0},
	}
	for i, cfg := range badConfigs {
		r := impl.NewOpponentAvoidRegistry(cfg)
		if _, err := r.RecordMatch(impl.MatchRecord{MatchID: "m", OpponentID: "o", EndFrame: 1, AvoidFrames: 2}); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("config case %d error = %v, want ErrInvalidConfig", i, err)
		}
	}
	good := newAvoidRegistry(4, 3, 2)
	if cfg := good.Config(); cfg.ListBudget != 4 || cfg.RelaxAfter != 3 || cfg.RelaxStep != 2 {
		t.Fatalf("Config = %+v, want the constructor bounds", cfg)
	}
}

func TestRecordMatchValidation(t *testing.T) {
	r := newAvoidRegistry(4, 0, 1)
	cases := []impl.MatchRecord{
		{MatchID: "", OpponentID: "o", EndFrame: 1, AvoidFrames: 2},
		{MatchID: "m", OpponentID: "", EndFrame: 1, AvoidFrames: 2},
		{MatchID: "m", OpponentID: "o", EndFrame: -1, AvoidFrames: 2},
		{MatchID: "m", OpponentID: "o", EndFrame: 1, AvoidFrames: 0},
	}
	for i, match := range cases {
		if _, err := r.RecordMatch(match); !errors.Is(err, impl.ErrInvalidRequest) {
			t.Fatalf("record case %d error = %v, want ErrInvalidRequest", i, err)
		}
	}
	if stats := r.Stats(); stats.Rejected != len(cases) || stats.Active != 0 {
		t.Fatalf("stats = %+v, want rejected records only", stats)
	}
}

func TestDuplicateMatchRecordedOnce(t *testing.T) {
	r := newAvoidRegistry(4, 0, 1)
	first := mustRecord(t, r, "match-1", "opponent-a", 10, 5)
	second, err := r.RecordMatch(impl.MatchRecord{
		MatchID:     "match-1",
		OpponentID:  "opponent-b",
		EndFrame:    30,
		AvoidFrames: 9,
	})
	if err != nil {
		t.Fatalf("duplicate match failed: %v", err)
	}
	if second.OpponentID != first.OpponentID || second.ExpireFrame != first.ExpireFrame || second.Rank != first.Rank {
		t.Fatalf("duplicate entry = %+v, want the first entry %+v", second, first)
	}
	if _, ok := r.Entry("opponent-b"); ok {
		t.Fatal("duplicate match inserted its opponent")
	}
	if stats := r.Stats(); stats.Recorded != 1 || stats.Active != 1 {
		t.Fatalf("stats = %+v, want one recorded entry", stats)
	}
}

func TestEntryRanksAndExpiry(t *testing.T) {
	r := newAvoidRegistry(4, 0, 1)
	a := mustRecord(t, r, "m1", "opponent-a", 10, 5)
	b := mustRecord(t, r, "m2", "opponent-b", 12, 7)
	c := mustRecord(t, r, "m3", "opponent-c", 15, 3)
	if a.Rank != 1 || b.Rank != 2 || c.Rank != 3 {
		t.Fatalf("ranks = %d/%d/%d, want 1/2/3", a.Rank, b.Rank, c.Rank)
	}
	if a.ExpireFrame != 15 || b.ExpireFrame != 19 || c.ExpireFrame != 18 {
		t.Fatalf("expiry frames = %d/%d/%d, want 15/19/18", a.ExpireFrame, b.ExpireFrame, c.ExpireFrame)
	}
	entries := r.Entries()
	if len(entries) != 3 {
		t.Fatalf("entries = %d, want 3", len(entries))
	}
	if entries[0].OpponentID != "opponent-a" || entries[1].OpponentID != "opponent-b" || entries[2].OpponentID != "opponent-c" {
		t.Fatalf("entry order = %+v, want entry rank order", entries)
	}
}

func TestEntryBudgetEvictsEarliest(t *testing.T) {
	r := newAvoidRegistry(2, 0, 1)
	mustRecord(t, r, "m1", "opponent-a", 1, 100)
	mustRecord(t, r, "m2", "opponent-b", 2, 100)
	third := mustRecord(t, r, "m3", "opponent-c", 3, 100)
	if third.Rank != 3 {
		t.Fatalf("third rank = %d, want 3", third.Rank)
	}
	entries := r.Entries()
	if len(entries) != 2 {
		t.Fatalf("entries = %d, want the budget of 2", len(entries))
	}
	if entries[0].OpponentID != "opponent-b" || entries[1].OpponentID != "opponent-c" {
		t.Fatalf("entries = %+v, want opponent-b and opponent-c", entries)
	}
	if stats := r.Stats(); stats.Evicted != 1 || stats.Active != 2 {
		t.Fatalf("stats = %+v, want one eviction and two active entries", stats)
	}
}

func TestEntryLookup(t *testing.T) {
	r := newAvoidRegistry(4, 0, 1)
	recorded := mustRecord(t, r, "m1", "opponent-a", 4, 6)
	entry, ok := r.Entry("opponent-a")
	if !ok || entry.ExpireFrame != recorded.ExpireFrame || entry.Rank != recorded.Rank || !entry.Active {
		t.Fatalf("Entry = %+v/%v, want the recorded entry %+v", entry, ok, recorded)
	}
	if _, ok := r.Entry("opponent-ghost"); ok {
		t.Fatal("unknown opponent reported an entry")
	}
}

func TestBeginSearchIsIdempotent(t *testing.T) {
	r := newAvoidRegistry(4, 5, 2)
	if _, err := r.BeginSearch("", 1); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank search error = %v, want ErrInvalidRequest", err)
	}
	if _, err := r.BeginSearch("search-1", -1); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative frame error = %v, want ErrInvalidRequest", err)
	}
	first := mustBeginSearch(t, r, "search-1", 10)
	if first.StartFrame != 10 || first.Relaxed != 0 {
		t.Fatalf("search state = %+v, want start frame 10", first)
	}
	second := mustBeginSearch(t, r, "search-1", 99)
	if second.StartFrame != 10 || second.Relaxed != 0 {
		t.Fatalf("duplicate search = %+v, want the first wait state", second)
	}
}

func TestRelaxBeforeWaitThresholdRejected(t *testing.T) {
	r := newAvoidRegistry(4, 10, 5)
	mustRecord(t, r, "m1", "opponent-a", 0, 100)
	mustBeginSearch(t, r, "search-1", 10)
	if _, err := r.Relax("search-1", 19); !errors.Is(err, impl.ErrRelaxTooEarly) {
		t.Fatalf("early relax error = %v, want ErrRelaxTooEarly", err)
	}
	if entries := r.Entries(); len(entries) != 1 {
		t.Fatalf("entries after early relax = %d, want 1", len(entries))
	}
}

func TestRelaxReleasesOneByExpiryOrder(t *testing.T) {
	r := newAvoidRegistry(4, 0, 5)
	mustRecord(t, r, "m1", "opponent-a", 0, 5)
	mustRecord(t, r, "m2", "opponent-b", 2, 5)
	mustBeginSearch(t, r, "search-1", 10)
	first := mustRelax(t, r, "search-1", 10)
	if first.OpponentID != "opponent-a" {
		t.Fatalf("first release = %q, want opponent-a", first.OpponentID)
	}
	if entries := r.Entries(); len(entries) != 1 || entries[0].OpponentID != "opponent-b" {
		t.Fatalf("entries after first release = %+v, want only opponent-b", entries)
	}
	second := mustRelax(t, r, "search-1", 15)
	if second.OpponentID != "opponent-b" {
		t.Fatalf("second release = %q, want opponent-b", second.OpponentID)
	}
	if entries := r.Entries(); len(entries) != 0 {
		t.Fatalf("entries after second release = %d, want 0", len(entries))
	}
}

func TestRelaxSpacingEnforced(t *testing.T) {
	r := newAvoidRegistry(4, 0, 5)
	mustRecord(t, r, "m1", "opponent-a", 0, 1)
	mustRecord(t, r, "m2", "opponent-b", 1, 1)
	mustBeginSearch(t, r, "search-1", 0)
	first := mustRelax(t, r, "search-1", 1)
	if first.OpponentID != "opponent-a" {
		t.Fatalf("first release = %q, want opponent-a", first.OpponentID)
	}
	if _, err := r.Relax("search-1", 4); !errors.Is(err, impl.ErrRelaxTooEarly) {
		t.Fatalf("spaced relax error = %v, want ErrRelaxTooEarly", err)
	}
	second := mustRelax(t, r, "search-1", 6)
	if second.OpponentID != "opponent-b" {
		t.Fatalf("second release = %q, want opponent-b", second.OpponentID)
	}
}

func TestFilterExcludesActiveEntries(t *testing.T) {
	r := newAvoidRegistry(4, 0, 1)
	mustRecord(t, r, "m1", "opponent-a", 0, 100)
	mustRecord(t, r, "m2", "opponent-b", 0, 100)
	result, err := r.Filter([]string{"candidate-c", "opponent-a", "candidate-d", "opponent-b"})
	if err != nil {
		t.Fatalf("Filter failed: %v", err)
	}
	if len(result.Allowed) != 2 || result.Allowed[0] != "candidate-c" || result.Allowed[1] != "candidate-d" {
		t.Fatalf("allowed = %v, want [candidate-c candidate-d]", result.Allowed)
	}
	if len(result.Excluded) != 2 || result.Excluded[0] != "opponent-a" || result.Excluded[1] != "opponent-b" {
		t.Fatalf("excluded = %v, want [opponent-a opponent-b]", result.Excluded)
	}
	if _, err := r.Filter([]string{"candidate-c", " "}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank candidate error = %v, want ErrInvalidRequest", err)
	}
}

func TestFilterAfterRelaxAllowsEntry(t *testing.T) {
	r := newAvoidRegistry(4, 0, 1)
	mustRecord(t, r, "m1", "opponent-a", 0, 2)
	mustRecord(t, r, "m2", "opponent-b", 0, 100)
	mustBeginSearch(t, r, "search-1", 0)
	mustRelax(t, r, "search-1", 2)
	result, err := r.Filter([]string{"opponent-a", "opponent-b"})
	if err != nil {
		t.Fatalf("Filter failed: %v", err)
	}
	if len(result.Allowed) != 1 || result.Allowed[0] != "opponent-a" {
		t.Fatalf("allowed = %v, want the released opponent-a", result.Allowed)
	}
	if len(result.Excluded) != 1 || result.Excluded[0] != "opponent-b" {
		t.Fatalf("excluded = %v, want opponent-b", result.Excluded)
	}
}

func TestEndSearch(t *testing.T) {
	r := newAvoidRegistry(4, 0, 1)
	mustBeginSearch(t, r, "search-1", 5)
	if err := r.EndSearch("search-1"); err != nil {
		t.Fatalf("EndSearch failed: %v", err)
	}
	if err := r.EndSearch("search-1"); !errors.Is(err, impl.ErrSearchNotFound) {
		t.Fatalf("second EndSearch error = %v, want ErrSearchNotFound", err)
	}
	if _, err := r.Relax("search-1", 5); !errors.Is(err, impl.ErrSearchNotFound) {
		t.Fatalf("relax after end error = %v, want ErrSearchNotFound", err)
	}
}

func TestStatsCounters(t *testing.T) {
	r := newAvoidRegistry(1, 0, 5)
	mustRecord(t, r, "m1", "opponent-a", 0, 5)
	mustRecord(t, r, "m2", "opponent-b", 0, 5)
	mustBeginSearch(t, r, "search-1", 0)
	mustRelax(t, r, "search-1", 5)
	if _, err := r.RecordMatch(impl.MatchRecord{MatchID: "bad"}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("invalid record error = %v, want ErrInvalidRequest", err)
	}
	stats := r.Stats()
	if stats.Recorded != 2 || stats.Evicted != 1 || stats.Relaxed != 1 || stats.Rejected != 1 || stats.Active != 0 {
		t.Fatalf("stats = %+v, want 2 recorded, 1 evicted, 1 relaxed, 1 rejected and none active", stats)
	}
}

func TestSnapshotRestorePreservesRegistry(t *testing.T) {
	r := newAvoidRegistry(4, 0, 1)
	mustRecord(t, r, "m1", "opponent-a", 2, 20)
	mustRecord(t, r, "m2", "opponent-b", 4, 20)
	search := mustBeginSearch(t, r, "search-1", 6)
	data, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newAvoidRegistry(4, 0, 1)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if len(restored.Entries()) != 2 {
		t.Fatalf("restored entries = %d, want 2", len(restored.Entries()))
	}
	if entry, ok := restored.Entry("opponent-a"); !ok || entry.ExpireFrame != 22 {
		t.Fatalf("restored entry = %+v/%v, want opponent-a expiring at 22", entry, ok)
	}
	again := mustBeginSearch(t, restored, "search-1", 100)
	if again.StartFrame != search.StartFrame {
		t.Fatalf("restored search start = %d, want %d", again.StartFrame, search.StartFrame)
	}
	filtered, err := restored.Filter([]string{"opponent-a", "candidate-c"})
	if err != nil {
		t.Fatalf("Filter after restore failed: %v", err)
	}
	if len(filtered.Allowed) != 1 || filtered.Allowed[0] != "candidate-c" {
		t.Fatalf("allowed after restore = %v, want [candidate-c]", filtered.Allowed)
	}
	if err := restored.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if len(restored.Entries()) != 2 {
		t.Fatalf("entries after bad restore = %d, want the previous state", len(restored.Entries()))
	}
}
