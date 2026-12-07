package task

import (
	"errors"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch66-go-game-dev-13"
)

func newLedger(maxItems int) *impl.DungeonCheckpointLedger {
	return impl.NewDungeonCheckpointLedger(impl.LedgerConfig{MaxItemsPerSegment: maxItems})
}

func mustToken(t *testing.T, l *impl.DungeonCheckpointLedger, segmentNo int) impl.SegmentToken {
	t.Helper()
	token, err := l.IssueToken(segmentNo)
	if err != nil {
		t.Fatalf("IssueToken(%d) failed: %v", segmentNo, err)
	}
	return token
}

func mustStage(t *testing.T, l *impl.DungeonCheckpointLedger, draft impl.SegmentDraft) impl.SegmentRecord {
	t.Helper()
	record, err := l.Stage(draft)
	if err != nil {
		t.Fatalf("Stage(segment %d) failed: %v", draft.Token.SegmentNo, err)
	}
	return record
}

func mustCommit(t *testing.T, l *impl.DungeonCheckpointLedger, segmentNo int, token impl.SegmentToken) impl.CommitResult {
	t.Helper()
	result, err := l.Commit(segmentNo, token)
	if err != nil {
		t.Fatalf("Commit(%d) failed: %v", segmentNo, err)
	}
	return result
}

func draft(token impl.SegmentToken, score int, items, flags []string) impl.SegmentDraft {
	return impl.SegmentDraft{Token: token, ScoreDelta: score, Items: items, Flags: flags}
}

func TestLedgerConfigAndInitialTokens(t *testing.T) {
	bad := newLedger(0)
	if _, err := bad.IssueToken(1); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("zero item budget error = %v, want ErrInvalidConfig", err)
	}
	l := newLedger(2)
	if cfg := l.Config(); cfg.MaxItemsPerSegment != 2 {
		t.Fatalf("Config = %+v, want an item budget of 2", cfg)
	}
	if l.Epoch() != 1 || l.SettledPrefix() != 0 {
		t.Fatalf("initial epoch/prefix = %d/%d, want 1/0", l.Epoch(), l.SettledPrefix())
	}
	token := mustToken(t, l, 1)
	if token.Epoch != 1 || token.SegmentNo != 1 {
		t.Fatalf("first token = %+v, want epoch 1 segment 1", token)
	}
	if _, err := l.IssueToken(2); !errors.Is(err, impl.ErrOutOfOrder) {
		t.Fatalf("skipping token error = %v, want ErrOutOfOrder", err)
	}
	if _, err := l.IssueToken(0); !errors.Is(err, impl.ErrOutOfOrder) {
		t.Fatalf("zero token error = %v, want ErrOutOfOrder", err)
	}
}

func TestStageValidation(t *testing.T) {
	l := newLedger(2)
	token := mustToken(t, l, 1)
	cases := []struct {
		name  string
		draft impl.SegmentDraft
		want  error
	}{
		{"stale epoch", draft(impl.SegmentToken{Epoch: 2, SegmentNo: 1}, 1, []string{"sword"}, nil), impl.ErrEpochStale},
		{"wrong segment", draft(impl.SegmentToken{Epoch: 1, SegmentNo: 2}, 1, []string{"sword"}, nil), impl.ErrOutOfOrder},
		{"negative score", draft(token, -1, []string{"sword"}, nil), impl.ErrInvalidRequest},
		{"blank item", draft(token, 1, []string{" "}, nil), impl.ErrInvalidRequest},
		{"item budget", draft(token, 1, []string{"sword", "shield", "helm"}, nil), impl.ErrItemBudget},
		{"duplicate item", draft(token, 1, []string{"sword", "sword"}, nil), impl.ErrItemConflict},
	}
	for _, c := range cases {
		if _, err := l.Stage(c.draft); !errors.Is(err, c.want) {
			t.Fatalf("%s error = %v, want %v", c.name, err, c.want)
		}
	}
	if _, ok := l.Segment(1); ok {
		t.Fatal("rejected drafts left a staged segment")
	}
	if agg := l.Aggregate(); agg.Score != 0 || len(agg.Items) != 0 || len(agg.Flags) != 0 {
		t.Fatalf("aggregate after rejected drafts = %+v, want empty", agg)
	}
}

func TestStageDuplicateReturnsFirstRecord(t *testing.T) {
	l := newLedger(2)
	token := mustToken(t, l, 1)
	first := mustStage(t, l, draft(token, 10, []string{"sword"}, []string{"flag-a"}))
	second, err := l.Stage(draft(token, 99, []string{"shield"}, []string{"flag-b"}))
	if err != nil {
		t.Fatalf("duplicate stage failed: %v", err)
	}
	if !reflect.DeepEqual(first, second) {
		t.Fatalf("duplicate stage = %+v, want the first record %+v", second, first)
	}
	if stats := l.Stats(); stats.Staged != 1 {
		t.Fatalf("staged count = %d, want 1", stats.Staged)
	}
}

func TestStageItemConflictRejectsWholeSegment(t *testing.T) {
	l := newLedger(3)
	firstToken := mustToken(t, l, 1)
	mustStage(t, l, draft(firstToken, 10, []string{"sword"}, []string{"flag-a"}))
	mustCommit(t, l, 1, firstToken)
	secondToken := mustToken(t, l, 2)
	if _, err := l.Stage(draft(secondToken, 25, []string{"shield", "sword"}, []string{"flag-b"})); !errors.Is(err, impl.ErrItemConflict) {
		t.Fatalf("conflicting item error = %v, want ErrItemConflict", err)
	}
	agg := l.Aggregate()
	if agg.Score != 10 || len(agg.Items) != 1 || agg.Items[0] != "sword" {
		t.Fatalf("aggregate after conflict = %+v, want the unchanged prefix", agg)
	}
	if _, ok := l.Segment(2); ok {
		t.Fatal("conflicting segment was staged")
	}
	if token := mustToken(t, l, 2); token.SegmentNo != 2 {
		t.Fatalf("next token = %+v, want segment 2", token)
	}
}

func TestCommitRequiresStagedSegment(t *testing.T) {
	l := newLedger(2)
	token := mustToken(t, l, 1)
	if _, err := l.Commit(1, token); !errors.Is(err, impl.ErrSegmentNotStaged) {
		t.Fatalf("un-staged commit error = %v, want ErrSegmentNotStaged", err)
	}
	if _, err := l.Commit(2, token); !errors.Is(err, impl.ErrOutOfOrder) {
		t.Fatalf("wrong segment commit error = %v, want ErrOutOfOrder", err)
	}
	if agg := l.Aggregate(); agg.Score != 0 {
		t.Fatalf("aggregate after failed commit = %+v, want empty", agg)
	}
}

func TestCommitAppliesAllEffects(t *testing.T) {
	l := newLedger(2)
	token := mustToken(t, l, 1)
	mustStage(t, l, draft(token, 10, []string{"sword"}, []string{"flag-a"}))
	first := mustCommit(t, l, 1, token)
	if first.Replayed || first.SegmentNo != 1 || first.Epoch != 1 {
		t.Fatalf("first commit = %+v, want segment 1 epoch 1", first)
	}
	if first.Aggregate.Score != 10 || len(first.Aggregate.Items) != 1 || len(first.Aggregate.Flags) != 1 {
		t.Fatalf("first aggregate = %+v, want score 10 with sword and flag-a", first.Aggregate)
	}
	secondToken := mustToken(t, l, 2)
	mustStage(t, l, draft(secondToken, 5, []string{"shield"}, []string{"flag-b", "flag-a"}))
	second := mustCommit(t, l, 2, secondToken)
	agg := second.Aggregate
	if agg.Score != 15 {
		t.Fatalf("aggregate score = %d, want 15", agg.Score)
	}
	if len(agg.Items) != 2 || agg.Items[0] != "sword" || agg.Items[1] != "shield" {
		t.Fatalf("aggregate items = %v, want [sword shield]", agg.Items)
	}
	if len(agg.Flags) != 2 || agg.Flags[0] != "flag-a" || agg.Flags[1] != "flag-b" {
		t.Fatalf("aggregate flags = %v, want [flag-a flag-b]", agg.Flags)
	}
	if stats := l.Stats(); stats.Committed != 2 || stats.Staged != 2 {
		t.Fatalf("stats = %+v, want two staged and two committed", stats)
	}
}

func TestCommitDuplicateReturnsFirstResult(t *testing.T) {
	l := newLedger(2)
	token := mustToken(t, l, 1)
	mustStage(t, l, draft(token, 10, []string{"sword"}, []string{"flag-a"}))
	first := mustCommit(t, l, 1, token)
	again := mustCommit(t, l, 1, token)
	if !again.Replayed {
		t.Fatalf("duplicate commit = %+v, want Replayed", again)
	}
	if !reflect.DeepEqual(first.Aggregate, again.Aggregate) {
		t.Fatalf("duplicate aggregate = %+v, want %+v", again.Aggregate, first.Aggregate)
	}
	if agg := l.Aggregate(); agg.Score != 10 || len(agg.Items) != 1 {
		t.Fatalf("aggregate after duplicate = %+v, want score 10 with one item", agg)
	}
	if stats := l.Stats(); stats.Committed != 1 || stats.Replayed != 1 {
		t.Fatalf("stats = %+v, want one commit and one replay", stats)
	}
}

func TestRollbackToZeroDiscardsEverything(t *testing.T) {
	l := newLedger(2)
	first := mustToken(t, l, 1)
	mustStage(t, l, draft(first, 10, []string{"sword"}, []string{"flag-a"}))
	mustCommit(t, l, 1, first)
	second := mustToken(t, l, 2)
	mustStage(t, l, draft(second, 20, []string{"shield"}, []string{"flag-b"}))
	mustCommit(t, l, 2, second)
	agg, err := l.Rollback(0)
	if err != nil {
		t.Fatalf("Rollback(0) failed: %v", err)
	}
	if agg.Score != 0 || len(agg.Items) != 0 || len(agg.Flags) != 0 {
		t.Fatalf("aggregate after rollback = %+v, want empty", agg)
	}
	if l.Epoch() != 2 || l.SettledPrefix() != 0 {
		t.Fatalf("epoch/prefix = %d/%d, want 2/0", l.Epoch(), l.SettledPrefix())
	}
	if len(l.Segments()) != 0 {
		t.Fatalf("segments after rollback = %+v, want none", l.Segments())
	}
	if _, ok := l.Segment(1); ok {
		t.Fatal("rolled back segment 1 is still retained")
	}
	if stats := l.Stats(); stats.Voided != 2 || stats.RolledBack != 1 {
		t.Fatalf("stats = %+v, want two voided and one rollback", stats)
	}
}

func TestRollbackRecomputesSettledPrefix(t *testing.T) {
	l := newLedger(3)
	first := mustToken(t, l, 1)
	mustStage(t, l, draft(first, 10, []string{"sword"}, []string{"flag-a"}))
	mustCommit(t, l, 1, first)
	second := mustToken(t, l, 2)
	mustStage(t, l, draft(second, 20, []string{"shield"}, []string{"flag-b"}))
	mustCommit(t, l, 2, second)
	third := mustToken(t, l, 3)
	mustStage(t, l, draft(third, 30, []string{"helm"}, []string{"flag-c"}))
	mustCommit(t, l, 3, third)
	agg, err := l.Rollback(1)
	if err != nil {
		t.Fatalf("Rollback(1) failed: %v", err)
	}
	if agg.Score != 10 || len(agg.Items) != 1 || agg.Items[0] != "sword" {
		t.Fatalf("aggregate after rollback = %+v, want only the first segment", agg)
	}
	if len(agg.Flags) != 1 || agg.Flags[0] != "flag-a" {
		t.Fatalf("aggregate flags = %v, want [flag-a]", agg.Flags)
	}
	if l.Epoch() != 2 || l.SettledPrefix() != 1 {
		t.Fatalf("epoch/prefix = %d/%d, want 2/1", l.Epoch(), l.SettledPrefix())
	}
	record, ok := l.Segment(1)
	if !ok || record.Status != impl.SegmentSettled {
		t.Fatalf("segment 1 = %+v/%v, want a settled record", record, ok)
	}
	if _, ok := l.Segment(2); ok {
		t.Fatal("segment 2 survived the rollback")
	}
	if stats := l.Stats(); stats.Voided != 2 {
		t.Fatalf("voided = %d, want 2", stats.Voided)
	}
}

func TestReenterContinuesFromSettledPrefix(t *testing.T) {
	l := newLedger(2)
	if _, err := l.Reenter(); !errors.Is(err, impl.ErrNoRollback) {
		t.Fatalf("reenter before rollback error = %v, want ErrNoRollback", err)
	}
	first := mustToken(t, l, 1)
	mustStage(t, l, draft(first, 10, []string{"sword"}, []string{"flag-a"}))
	mustCommit(t, l, 1, first)
	second := mustToken(t, l, 2)
	mustStage(t, l, draft(second, 20, []string{"shield"}, []string{"flag-b"}))
	mustCommit(t, l, 2, second)
	if _, err := l.Rollback(1); err != nil {
		t.Fatalf("Rollback(1) failed: %v", err)
	}
	agg, err := l.Reenter()
	if err != nil {
		t.Fatalf("Reenter failed: %v", err)
	}
	if agg.Score != 10 || len(agg.Items) != 1 {
		t.Fatalf("reenter aggregate = %+v, want the settled prefix", agg)
	}
	token := mustToken(t, l, 2)
	if token.Epoch != 2 || token.SegmentNo != 2 {
		t.Fatalf("reenter token = %+v, want epoch 2 segment 2", token)
	}
	mustStage(t, l, draft(token, 7, []string{"gem"}, []string{"flag-d"}))
	result := mustCommit(t, l, 2, token)
	if result.Aggregate.Score != 17 {
		t.Fatalf("aggregate after reentry commit = %+v, want score 17", result.Aggregate)
	}
	if len(result.Aggregate.Items) != 2 || result.Aggregate.Items[1] != "gem" {
		t.Fatalf("aggregate items after reentry = %v, want [sword gem]", result.Aggregate.Items)
	}
}

func TestRollbackCheckpointValidation(t *testing.T) {
	l := newLedger(2)
	token := mustToken(t, l, 1)
	mustStage(t, l, draft(token, 10, []string{"sword"}, nil))
	mustCommit(t, l, 1, token)
	if _, err := l.Rollback(2); !errors.Is(err, impl.ErrCheckpointAhead) {
		t.Fatalf("ahead checkpoint error = %v, want ErrCheckpointAhead", err)
	}
	if _, err := l.Rollback(-1); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative checkpoint error = %v, want ErrInvalidRequest", err)
	}
	if l.Epoch() != 1 || l.SettledPrefix() != 1 {
		t.Fatalf("epoch/prefix after rejected rollbacks = %d/%d, want 1/1", l.Epoch(), l.SettledPrefix())
	}
	if agg := l.Aggregate(); agg.Score != 10 {
		t.Fatalf("aggregate after rejected rollbacks = %+v, want score 10", agg)
	}
}

func TestSegmentsAndStats(t *testing.T) {
	l := newLedger(2)
	first := mustToken(t, l, 1)
	mustStage(t, l, draft(first, 10, []string{"sword"}, nil))
	mustCommit(t, l, 1, first)
	second := mustToken(t, l, 2)
	mustStage(t, l, draft(second, 20, []string{"shield"}, nil))
	records := l.Segments()
	if len(records) != 2 {
		t.Fatalf("segments = %d, want 2", len(records))
	}
	if records[0].Status != impl.SegmentCommitted || records[1].Status != impl.SegmentStaged {
		t.Fatalf("segment statuses = %v/%v, want committed then staged", records[0].Status, records[1].Status)
	}
	if stats := l.Stats(); stats.Committed != 1 || stats.Staged != 2 {
		t.Fatalf("stats = %+v, want one commit and two stages", stats)
	}
	if _, err := l.Rollback(1); err != nil {
		t.Fatalf("Rollback(1) failed: %v", err)
	}
	records = l.Segments()
	if len(records) != 1 || records[0].Status != impl.SegmentSettled {
		t.Fatalf("segments after rollback = %+v, want one settled segment", records)
	}
	if stats := l.Stats(); stats.Voided != 1 {
		t.Fatalf("voided = %d, want the staged segment to be voided", stats.Voided)
	}
}

func TestSnapshotRestorePreservesLedger(t *testing.T) {
	l := newLedger(2)
	first := mustToken(t, l, 1)
	mustStage(t, l, draft(first, 10, []string{"sword"}, []string{"flag-a"}))
	mustCommit(t, l, 1, first)
	second := mustToken(t, l, 2)
	mustStage(t, l, draft(second, 20, []string{"shield"}, []string{"flag-b"}))
	mustCommit(t, l, 2, second)
	data, err := l.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newLedger(2)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Epoch() != 1 || restored.SettledPrefix() != 2 {
		t.Fatalf("restored epoch/prefix = %d/%d, want 1/2", restored.Epoch(), restored.SettledPrefix())
	}
	if !reflect.DeepEqual(restored.Aggregate(), l.Aggregate()) {
		t.Fatalf("restored aggregate = %+v, want %+v", restored.Aggregate(), l.Aggregate())
	}
	replay := mustCommit(t, restored, 2, second)
	if !replay.Replayed || replay.Aggregate.Score != 30 {
		t.Fatalf("replay after restore = %+v, want a replayed score of 30", replay)
	}
	if err := restored.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if restored.SettledPrefix() != 2 || restored.Aggregate().Score != 30 {
		t.Fatalf("state after bad restore = prefix %d score %d, want 2/30",
			restored.SettledPrefix(), restored.Aggregate().Score)
	}
}

func TestConcurrentDuplicateCommit(t *testing.T) {
	l := newLedger(2)
	token := mustToken(t, l, 1)
	mustStage(t, l, draft(token, 10, []string{"sword"}, []string{"flag-a"}))
	const workers = 20
	var wg sync.WaitGroup
	results := make(chan impl.CommitResult, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			result, err := l.Commit(1, token)
			results <- result
			errs <- err
		}()
	}
	wg.Wait()
	close(results)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent commit error = %v, want nil", err)
		}
	}
	var first impl.CommitResult
	seen := 0
	for result := range results {
		if seen == 0 {
			first = result
		} else if !reflect.DeepEqual(result.Aggregate, first.Aggregate) {
			t.Fatalf("concurrent aggregate %+v diverged from %+v", result.Aggregate, first.Aggregate)
		}
		seen++
	}
	if seen != workers {
		t.Fatalf("results = %d, want %d", seen, workers)
	}
	if stats := l.Stats(); stats.Committed != 1 || l.Aggregate().Score != 10 {
		t.Fatalf("stats = %+v score = %d, want one commit and score 10", stats, l.Aggregate().Score)
	}
}

func TestNewEpochAcceptsSameSegmentNumber(t *testing.T) {
	l := newLedger(2)
	first := mustToken(t, l, 1)
	mustStage(t, l, draft(first, 10, []string{"sword"}, nil))
	mustCommit(t, l, 1, first)
	if _, err := l.Rollback(0); err != nil {
		t.Fatalf("Rollback(0) failed: %v", err)
	}
	if _, err := l.Reenter(); err != nil {
		t.Fatalf("Reenter failed: %v", err)
	}
	token := mustToken(t, l, 1)
	if token.Epoch != 2 {
		t.Fatalf("new epoch token = %+v, want epoch 2", token)
	}
	mustStage(t, l, draft(token, 50, []string{"sword"}, []string{"flag-new"}))
	result := mustCommit(t, l, 1, token)
	if result.Aggregate.Score != 50 || len(result.Aggregate.Items) != 1 || result.Aggregate.Items[0] != "sword" {
		t.Fatalf("new epoch aggregate = %+v, want score 50 with sword", result.Aggregate)
	}
	if l.Epoch() != 2 || l.SettledPrefix() != 1 {
		t.Fatalf("epoch/prefix = %d/%d, want 2/1", l.Epoch(), l.SettledPrefix())
	}
}
