package task

import (
	"errors"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch66-go-game-dev-19"
)

func newReplayArbiter() *impl.ChapterReplayArbiter {
	return impl.NewChapterReplayArbiter(impl.ReplayConfig{
		MaxCarryItems:   2,
		MaxCarryPerItem: 2,
		RetentionFrames: 5,
	}, impl.MainlineState{
		Rank:     20,
		Currency: 100,
		Quests:   []string{"main-1"},
		Collections: []impl.Collection{
			{ItemID: "relic-main", Count: 1},
		},
	})
}

func replayCheckpoint() impl.ReplayCheckpoint {
	return impl.ReplayCheckpoint{
		Rank:     10,
		Currency: 5,
		Quests:   []string{"side-1"},
	}
}

func mustStartReplay(t *testing.T, a *impl.ChapterReplayArbiter, chapterID string, checkpoint impl.ReplayCheckpoint) impl.ReplayView {
	t.Helper()
	view, err := a.StartReplay(chapterID, checkpoint)
	if err != nil {
		t.Fatalf("StartReplay(%q) failed: %v", chapterID, err)
	}
	return view
}

func mustReplayView(t *testing.T, a *impl.ChapterReplayArbiter, chapterID string) impl.ReplayView {
	t.Helper()
	view, ok := a.ContextOf(chapterID)
	if !ok {
		t.Fatalf("ContextOf(%q) missed the active context", chapterID)
	}
	return view
}

func findCollection(collections []impl.Collection, itemID string) (impl.Collection, bool) {
	for _, collection := range collections {
		if collection.ItemID == itemID {
			return collection, true
		}
	}
	return impl.Collection{}, false
}

func TestStartReplayValidatesCheckpoint(t *testing.T) {
	a := newReplayArbiter()
	if _, err := a.StartReplay("", replayCheckpoint()); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank chapter error = %v, want ErrInvalidRequest", err)
	}
	negativeRank := replayCheckpoint()
	negativeRank.Rank = -1
	if _, err := a.StartReplay("chapter-1", negativeRank); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative rank error = %v, want ErrInvalidRequest", err)
	}
	negativeCurrency := replayCheckpoint()
	negativeCurrency.Currency = -3
	if _, err := a.StartReplay("chapter-1", negativeCurrency); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative currency error = %v, want ErrInvalidRequest", err)
	}
	if stats := a.Stats(); stats.ActiveContexts != 0 {
		t.Fatalf("active contexts after rejected starts = %d, want 0", stats.ActiveContexts)
	}
}

func TestStartReplayLoadsCheckpoint(t *testing.T) {
	a := newReplayArbiter()
	view := mustStartReplay(t, a, "chapter-1", replayCheckpoint())
	if view.ChapterID != "chapter-1" || view.Rank != 10 || view.Currency != 5 {
		t.Fatalf("view = %+v, want chapter-1 at rank 10 with 5 currency", view)
	}
	if !reflect.DeepEqual(view.Quests, []string{"side-1"}) {
		t.Fatalf("view quests = %v, want [side-1]", view.Quests)
	}
	if len(view.Carried) != 0 || view.Frames != 0 {
		t.Fatalf("view carried/frames = %v/%d, want empty and zero", view.Carried, view.Frames)
	}
	again := mustReplayView(t, a, "chapter-1")
	if !reflect.DeepEqual(again, view) {
		t.Fatalf("ContextOf = %+v, want %+v", again, view)
	}
	if stats := a.Stats(); stats.ActiveContexts != 1 {
		t.Fatalf("active contexts = %d, want 1", stats.ActiveContexts)
	}
}

func TestStartReplayIsIdempotent(t *testing.T) {
	a := newReplayArbiter()
	mustStartReplay(t, a, "chapter-1", replayCheckpoint())
	other := impl.ReplayCheckpoint{Rank: 99, Currency: 99, Quests: []string{"other"}}
	view := mustStartReplay(t, a, "chapter-1", other)
	if view.Rank != 10 || view.Currency != 5 {
		t.Fatalf("second start view = %+v, want the existing checkpoint values", view)
	}
	if stats := a.Stats(); stats.ActiveContexts != 1 {
		t.Fatalf("active contexts = %d, want 1", stats.ActiveContexts)
	}
}

func TestReplayContextsAreIndependent(t *testing.T) {
	a := newReplayArbiter()
	mustStartReplay(t, a, "chapter-1", replayCheckpoint())
	mustStartReplay(t, a, "chapter-2", impl.ReplayCheckpoint{Rank: 20, Currency: 7, Quests: []string{"side-2"}})
	if err := a.ApplyRank("chapter-1", 5); err != nil {
		t.Fatalf("ApplyRank failed: %v", err)
	}
	if view := mustReplayView(t, a, "chapter-1"); view.Rank != 15 {
		t.Fatalf("chapter-1 rank = %d, want 15", view.Rank)
	}
	if view := mustReplayView(t, a, "chapter-2"); view.Rank != 20 || view.Currency != 7 {
		t.Fatalf("chapter-2 view = %+v, want rank 20 and currency 7", view)
	}
}

func TestApplyRankAndCurrency(t *testing.T) {
	a := newReplayArbiter()
	mustStartReplay(t, a, "chapter-1", replayCheckpoint())
	if err := a.ApplyRank("chapter-1", 3); err != nil {
		t.Fatalf("ApplyRank(+3) failed: %v", err)
	}
	if err := a.ApplyRank("chapter-1", -1); err != nil {
		t.Fatalf("ApplyRank(-1) failed: %v", err)
	}
	if view := mustReplayView(t, a, "chapter-1"); view.Rank != 12 {
		t.Fatalf("rank = %d, want 12", view.Rank)
	}
	if err := a.ApplyRank("chapter-1", -20); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative rank result error = %v, want ErrInvalidRequest", err)
	}
	if err := a.ApplyCurrency("chapter-1", 4); err != nil {
		t.Fatalf("ApplyCurrency(+4) failed: %v", err)
	}
	if view := mustReplayView(t, a, "chapter-1"); view.Currency != 9 {
		t.Fatalf("currency = %d, want 9", view.Currency)
	}
	if err := a.ApplyCurrency("chapter-1", -100); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative currency result error = %v, want ErrInvalidRequest", err)
	}
	if view := mustReplayView(t, a, "chapter-1"); view.Currency != 9 {
		t.Fatalf("currency after rejected delta = %d, want 9", view.Currency)
	}
}

func TestApplyQuest(t *testing.T) {
	a := newReplayArbiter()
	mustStartReplay(t, a, "chapter-1", replayCheckpoint())
	if err := a.ApplyQuest("chapter-1", "side-2"); err != nil {
		t.Fatalf("ApplyQuest failed: %v", err)
	}
	if err := a.ApplyQuest("chapter-1", "side-2"); err != nil {
		t.Fatalf("repeated ApplyQuest failed: %v", err)
	}
	view := mustReplayView(t, a, "chapter-1")
	want := []string{"side-1", "side-2"}
	if !reflect.DeepEqual(view.Quests, want) {
		t.Fatalf("quests = %v, want %v", view.Quests, want)
	}
	if err := a.ApplyQuest("chapter-1", " "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank quest error = %v, want ErrInvalidRequest", err)
	}
}

func TestApplyWithoutContext(t *testing.T) {
	a := newReplayArbiter()
	if err := a.ApplyRank("ghost", 1); !errors.Is(err, impl.ErrNoReplay) {
		t.Fatalf("rank without context error = %v, want ErrNoReplay", err)
	}
	if err := a.ApplyCurrency("ghost", 1); !errors.Is(err, impl.ErrNoReplay) {
		t.Fatalf("currency without context error = %v, want ErrNoReplay", err)
	}
	if err := a.ApplyQuest("ghost", "q"); !errors.Is(err, impl.ErrNoReplay) {
		t.Fatalf("quest without context error = %v, want ErrNoReplay", err)
	}
	if err := a.MarkCarryBack("ghost", "item", 1); !errors.Is(err, impl.ErrNoReplay) {
		t.Fatalf("carry without context error = %v, want ErrNoReplay", err)
	}
	if _, err := a.SettleReplay("ghost"); !errors.Is(err, impl.ErrNoReplay) {
		t.Fatalf("settle without context error = %v, want ErrNoReplay", err)
	}
	if err := a.AbandonReplay("ghost"); !errors.Is(err, impl.ErrNoReplay) {
		t.Fatalf("abandon without context error = %v, want ErrNoReplay", err)
	}
}

func TestMarkCarryBackValidatesAndBounds(t *testing.T) {
	a := newReplayArbiter()
	mustStartReplay(t, a, "chapter-1", replayCheckpoint())
	if err := a.MarkCarryBack("chapter-1", "", 1); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank item error = %v, want ErrInvalidRequest", err)
	}
	if err := a.MarkCarryBack("chapter-1", "potion", 0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero count error = %v, want ErrInvalidRequest", err)
	}
	if err := a.MarkCarryBack("chapter-1", "potion", 3); err != nil {
		t.Fatalf("first carry failed: %v", err)
	}
	if err := a.MarkCarryBack("chapter-1", "relic", 1); err != nil {
		t.Fatalf("second carry failed: %v", err)
	}
	if err := a.MarkCarryBack("chapter-1", "token", 1); !errors.Is(err, impl.ErrCarryBudget) {
		t.Fatalf("carry budget error = %v, want ErrCarryBudget", err)
	}
	if err := a.MarkCarryBack("chapter-1", "potion", 9); err != nil {
		t.Fatalf("repeated carry failed: %v", err)
	}
	view := mustReplayView(t, a, "chapter-1")
	if len(view.Carried) != 2 {
		t.Fatalf("carried items = %+v, want two distinct items", view.Carried)
	}
	if view.Carried[0].ItemID != "potion" || view.Carried[0].Count != 3 {
		t.Fatalf("first carried item = %+v, want potion with its original count", view.Carried[0])
	}
}

func TestSettleMergesCarriedItemsCapped(t *testing.T) {
	a := newReplayArbiter()
	mustStartReplay(t, a, "chapter-1", replayCheckpoint())
	if err := a.MarkCarryBack("chapter-1", "potion", 5); err != nil {
		t.Fatalf("MarkCarryBack failed: %v", err)
	}
	settlement, err := a.SettleReplay("chapter-1")
	if err != nil {
		t.Fatalf("SettleReplay failed: %v", err)
	}
	if len(settlement.Merged) != 1 || settlement.Merged[0].ItemID != "potion" || settlement.Merged[0].Count != 2 {
		t.Fatalf("settlement merged = %+v, want potion capped at 2", settlement.Merged)
	}
	mainline := a.MainlineState()
	collection, ok := findCollection(mainline.Collections, "potion")
	if !ok || collection.Count != 2 {
		t.Fatalf("mainline potion = %+v/%v, want count 2", collection, ok)
	}
	relic, ok := findCollection(mainline.Collections, "relic-main")
	if !ok || relic.Count != 1 {
		t.Fatalf("mainline relic = %+v/%v, want the untouched count 1", relic, ok)
	}
	if stats := a.Stats(); stats.Settled != 1 || stats.MergedItems != 2 {
		t.Fatalf("stats after settlement = %+v, want one settlement and two merged items", stats)
	}
}

func TestSettleRemovesContext(t *testing.T) {
	a := newReplayArbiter()
	mustStartReplay(t, a, "chapter-1", replayCheckpoint())
	if _, err := a.SettleReplay("chapter-1"); err != nil {
		t.Fatalf("SettleReplay failed: %v", err)
	}
	if _, ok := a.ContextOf("chapter-1"); ok {
		t.Fatal("context survived settlement")
	}
	if _, err := a.SettleReplay("chapter-1"); !errors.Is(err, impl.ErrNoReplay) {
		t.Fatalf("second settlement error = %v, want ErrNoReplay", err)
	}
	if err := a.ApplyRank("chapter-1", 1); !errors.Is(err, impl.ErrNoReplay) {
		t.Fatalf("apply after settlement error = %v, want ErrNoReplay", err)
	}
}

func TestAbandonDropsContext(t *testing.T) {
	a := newReplayArbiter()
	mustStartReplay(t, a, "chapter-1", replayCheckpoint())
	if err := a.MarkCarryBack("chapter-1", "potion", 2); err != nil {
		t.Fatalf("MarkCarryBack failed: %v", err)
	}
	if err := a.AbandonReplay("chapter-1"); err != nil {
		t.Fatalf("AbandonReplay failed: %v", err)
	}
	if _, ok := a.ContextOf("chapter-1"); ok {
		t.Fatal("context survived abandonment")
	}
	if err := a.AbandonReplay("chapter-1"); !errors.Is(err, impl.ErrNoReplay) {
		t.Fatalf("second abandonment error = %v, want ErrNoReplay", err)
	}
	if err := a.ApplyRank("chapter-1", 1); !errors.Is(err, impl.ErrNoReplay) {
		t.Fatalf("apply after abandonment error = %v, want ErrNoReplay", err)
	}
	if stats := a.Stats(); stats.Abandoned != 1 || stats.ActiveContexts != 0 {
		t.Fatalf("stats after abandonment = %+v, want one abandoned and no active context", stats)
	}
}

func TestTickExpiresContexts(t *testing.T) {
	a := newReplayArbiter()
	mustStartReplay(t, a, "chapter-1", replayCheckpoint())
	if expired := a.Tick(4); expired != 0 {
		t.Fatalf("expired after 4 frames = %d, want 0", expired)
	}
	if view := mustReplayView(t, a, "chapter-1"); view.Frames != 4 {
		t.Fatalf("context frames = %d, want 4", view.Frames)
	}
	mustStartReplay(t, a, "chapter-2", replayCheckpoint())
	if expired := a.Tick(2); expired != 1 {
		t.Fatalf("expired after 6 frames = %d, want 1", expired)
	}
	if _, ok := a.ContextOf("chapter-1"); ok {
		t.Fatal("context beyond retention survived")
	}
	if _, ok := a.ContextOf("chapter-2"); !ok {
		t.Fatal("fresh context expired too early")
	}
	if stats := a.Stats(); stats.Expired != 1 || stats.ActiveContexts != 1 {
		t.Fatalf("stats after expiry = %+v, want one expired and one active", stats)
	}
}

func TestSnapshotRestorePreservesReplayState(t *testing.T) {
	a := newReplayArbiter()
	mustStartReplay(t, a, "chapter-1", replayCheckpoint())
	if err := a.ApplyCurrency("chapter-1", 4); err != nil {
		t.Fatalf("ApplyCurrency failed: %v", err)
	}
	if err := a.MarkCarryBack("chapter-1", "potion", 3); err != nil {
		t.Fatalf("MarkCarryBack failed: %v", err)
	}
	mustStartReplay(t, a, "chapter-2", impl.ReplayCheckpoint{Rank: 30, Currency: 1, Quests: []string{"side-2"}})
	beforeMainline := a.MainlineState()
	beforeView := mustReplayView(t, a, "chapter-1")
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewChapterReplayArbiter(impl.ReplayConfig{
		MaxCarryItems:   2,
		MaxCarryPerItem: 2,
		RetentionFrames: 5,
	}, impl.MainlineState{Rank: 1, Currency: 1})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.MainlineState(); !reflect.DeepEqual(got, beforeMainline) {
		t.Fatalf("restored mainline = %+v, want %+v", got, beforeMainline)
	}
	afterView := mustReplayView(t, restored, "chapter-1")
	if afterView.Rank != beforeView.Rank || afterView.Currency != beforeView.Currency {
		t.Fatalf("restored view = %+v, want %+v", afterView, beforeView)
	}
	if !reflect.DeepEqual(afterView.Carried, beforeView.Carried) {
		t.Fatalf("restored carried = %+v, want %+v", afterView.Carried, beforeView.Carried)
	}
	if _, err := restored.SettleReplay("chapter-1"); err != nil {
		t.Fatalf("settle after restore failed: %v", err)
	}
	collection, ok := findCollection(restored.MainlineState().Collections, "potion")
	if !ok || collection.Count != 2 {
		t.Fatalf("restored settlement = %+v/%v, want potion capped at 2", collection, ok)
	}
}

func TestRestoreRejectsMalformedPayload(t *testing.T) {
	a := newReplayArbiter()
	mustStartReplay(t, a, "chapter-1", replayCheckpoint())
	if err := a.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := a.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if view := mustReplayView(t, a, "chapter-1"); view.Rank != 10 {
		t.Fatalf("rank after bad restore = %d, want 10", view.Rank)
	}
	if err := a.ApplyRank("chapter-1", 1); err != nil {
		t.Fatalf("apply after bad restore failed: %v", err)
	}
}

func TestConcurrentStartReplaySingleContext(t *testing.T) {
	a := newReplayArbiter()
	const workers = 16
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	views := make(chan impl.ReplayView, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			view, err := a.StartReplay("chapter-1", replayCheckpoint())
			errs <- err
			views <- view
		}()
	}
	wg.Wait()
	close(errs)
	close(views)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent StartReplay error = %v, want nil", err)
		}
	}
	for view := range views {
		if view.Rank != 10 || view.Currency != 5 {
			t.Fatalf("concurrent view = %+v, want the checkpoint values", view)
		}
	}
	if stats := a.Stats(); stats.ActiveContexts != 1 {
		t.Fatalf("active contexts = %d, want exactly 1", stats.ActiveContexts)
	}
	if err := a.ApplyRank("chapter-1", 1); err != nil {
		t.Fatalf("apply after concurrent starts failed: %v", err)
	}
	if view := mustReplayView(t, a, "chapter-1"); view.Rank != 11 {
		t.Fatalf("rank after single increment = %d, want 11", view.Rank)
	}
}
