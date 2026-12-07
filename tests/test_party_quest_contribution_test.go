package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch66-go-game-dev-06"
)

func newPartyQuest(segments, contribution int) *impl.PartyQuestContribution {
	return impl.NewPartyQuestContribution(impl.QuestConfig{
		MaxSegmentsPerMember:     segments,
		MaxContributionPerMember: contribution,
	})
}

func mustAcceptQuest(t *testing.T, q *impl.PartyQuestContribution, questID, partyID string, required int) {
	t.Helper()
	if err := q.AcceptQuest(questID, partyID, required); err != nil {
		t.Fatalf("AcceptQuest(%q, %q, %d) failed: %v", questID, partyID, required, err)
	}
}

func mustJoinQuest(t *testing.T, q *impl.PartyQuestContribution, questID, memberID string) {
	t.Helper()
	if err := q.JoinMember(questID, memberID); err != nil {
		t.Fatalf("JoinMember(%q, %q) failed: %v", questID, memberID, err)
	}
}

func mustReportEvent(t *testing.T, q *impl.PartyQuestContribution, questID, memberID, eventID string, amount int) impl.QuestProgress {
	t.Helper()
	progress, err := q.ReportEvent(questID, memberID, eventID, amount)
	if err != nil {
		t.Fatalf("ReportEvent(%q, %q, %q, %d) failed: %v", questID, memberID, eventID, amount, err)
	}
	return progress
}

func findContribution(t *testing.T, list []impl.MemberContribution, memberID string) impl.MemberContribution {
	t.Helper()
	for _, item := range list {
		if item.MemberID == memberID {
			return item
		}
	}
	t.Fatalf("contribution for %q not found in %+v", memberID, list)
	return impl.MemberContribution{}
}

func TestAcceptQuestValidatesAndRejectsDuplicates(t *testing.T) {
	q := newPartyQuest(3, 100)
	if q.Config().MaxSegmentsPerMember != 3 || q.Config().MaxContributionPerMember != 100 {
		t.Fatalf("Config = %+v, want the bounds passed in", q.Config())
	}
	if err := q.AcceptQuest("", "party-1", 10); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank quest error = %v, want ErrInvalidRequest", err)
	}
	if err := q.AcceptQuest("quest-1", "", 10); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank party error = %v, want ErrInvalidRequest", err)
	}
	if err := q.AcceptQuest("quest-1", "party-1", 0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero required error = %v, want ErrInvalidRequest", err)
	}
	mustAcceptQuest(t, q, "quest-1", "party-1", 10)
	if err := q.AcceptQuest("quest-1", "party-1", 10); !errors.Is(err, impl.ErrQuestExists) {
		t.Fatalf("duplicate quest error = %v, want ErrQuestExists", err)
	}
	if _, ok := q.State("quest-missing"); ok {
		t.Fatal("State reported an unknown quest")
	}
}

func TestJoinMemberIsIdempotentAndCountsParty(t *testing.T) {
	q := newPartyQuest(3, 100)
	if err := q.JoinMember("quest-1", "player-1"); !errors.Is(err, impl.ErrQuestNotFound) {
		t.Fatalf("join unknown quest error = %v, want ErrQuestNotFound", err)
	}
	mustAcceptQuest(t, q, "quest-1", "party-1", 10)
	if err := q.JoinMember("quest-1", ""); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank player error = %v, want ErrInvalidRequest", err)
	}
	mustJoinQuest(t, q, "quest-1", "player-1")
	mustJoinQuest(t, q, "quest-1", "player-1")
	state, ok := q.State("quest-1")
	if !ok || state.Joined != 1 || state.Status != impl.QuestStatusActive {
		t.Fatalf("State = %+v/%v, want one joined player and active status", state, ok)
	}
	contribution, ok := q.Contribution("quest-1", "player-1")
	if !ok || contribution.Segments != 1 || contribution.Total != 0 || contribution.Frozen {
		t.Fatalf("Contribution = %+v/%v, want one open segment and no frozen flag", contribution, ok)
	}
	if stats := q.Stats(); stats.Quests != 1 || stats.Active != 1 || stats.Joined != 1 {
		t.Fatalf("Stats = %+v, want one active quest and one joined player", stats)
	}
}

func TestLeaveMemberFreezesAndBlocksReports(t *testing.T) {
	q := newPartyQuest(3, 100)
	mustAcceptQuest(t, q, "quest-1", "party-1", 20)
	mustJoinQuest(t, q, "quest-1", "player-1")
	mustJoinQuest(t, q, "quest-1", "player-2")
	mustReportEvent(t, q, "quest-1", "player-1", "event-1", 2)
	if err := q.LeaveMember("quest-1", "player-1"); err != nil {
		t.Fatalf("LeaveMember failed: %v", err)
	}
	contribution, ok := q.Contribution("quest-1", "player-1")
	if !ok || !contribution.Frozen || contribution.Total != 2 {
		t.Fatalf("Contribution after leave = %+v/%v, want frozen with total 2", contribution, ok)
	}
	if _, err := q.ReportEvent("quest-1", "player-1", "event-2", 1); !errors.Is(err, impl.ErrMemberNotJoined) {
		t.Fatalf("report after leave error = %v, want ErrMemberNotJoined", err)
	}
	if err := q.LeaveMember("quest-1", "player-1"); !errors.Is(err, impl.ErrMemberNotJoined) {
		t.Fatalf("second leave error = %v, want ErrMemberNotJoined", err)
	}
	if err := q.LeaveMember("quest-1", "player-ghost"); !errors.Is(err, impl.ErrMemberNotJoined) {
		t.Fatalf("leave unknown player error = %v, want ErrMemberNotJoined", err)
	}
	mustReportEvent(t, q, "quest-1", "player-2", "event-3", 3)
	if stats := q.Stats(); stats.Frozen != 1 || stats.Joined != 1 {
		t.Fatalf("Stats = %+v, want one frozen player and one joined player", stats)
	}
}

func TestReportEventAdvancesProgressAndContribution(t *testing.T) {
	q := newPartyQuest(3, 100)
	mustAcceptQuest(t, q, "quest-1", "party-1", 10)
	mustJoinQuest(t, q, "quest-1", "player-1")
	mustJoinQuest(t, q, "quest-1", "player-2")
	progress := mustReportEvent(t, q, "quest-1", "player-1", "event-1", 3)
	if progress.Current != 3 || progress.Required != 10 {
		t.Fatalf("progress after first report = %+v, want 3/10", progress)
	}
	progress = mustReportEvent(t, q, "quest-1", "player-2", "event-2", 4)
	if progress.Current != 7 {
		t.Fatalf("progress after second report = %+v, want current 7", progress)
	}
	first, ok := q.Contribution("quest-1", "player-1")
	if !ok || first.Total != 3 || first.Segments != 1 {
		t.Fatalf("player-1 contribution = %+v/%v, want total 3 in one segment", first, ok)
	}
	second, ok := q.Contribution("quest-1", "player-2")
	if !ok || second.Total != 4 || second.Segments != 1 {
		t.Fatalf("player-2 contribution = %+v/%v, want total 4 in one segment", second, ok)
	}
}

func TestReportEventValidatesInput(t *testing.T) {
	q := newPartyQuest(3, 100)
	mustAcceptQuest(t, q, "quest-1", "party-1", 10)
	mustJoinQuest(t, q, "quest-1", "player-1")
	if _, err := q.ReportEvent("quest-1", "player-1", "", 1); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank event error = %v, want ErrInvalidRequest", err)
	}
	if _, err := q.ReportEvent("quest-1", "player-1", "event-1", 0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero amount error = %v, want ErrInvalidRequest", err)
	}
	if _, err := q.ReportEvent("quest-1", "player-ghost", "event-1", 1); !errors.Is(err, impl.ErrMemberNotJoined) {
		t.Fatalf("unjoined player error = %v, want ErrMemberNotJoined", err)
	}
	if _, err := q.ReportEvent("quest-missing", "player-1", "event-1", 1); !errors.Is(err, impl.ErrQuestNotFound) {
		t.Fatalf("unknown quest error = %v, want ErrQuestNotFound", err)
	}
	state, ok := q.State("quest-1")
	if !ok || state.Progress.Current != 0 {
		t.Fatalf("State after rejected reports = %+v/%v, want progress 0", state, ok)
	}
}

func TestReportEventDeduplicatesEventIdentifier(t *testing.T) {
	q := newPartyQuest(3, 100)
	mustAcceptQuest(t, q, "quest-1", "party-1", 20)
	mustJoinQuest(t, q, "quest-1", "player-1")
	mustJoinQuest(t, q, "quest-1", "player-2")
	mustReportEvent(t, q, "quest-1", "player-1", "event-1", 2)
	replay := mustReportEvent(t, q, "quest-1", "player-1", "event-1", 5)
	if replay.Current != 2 {
		t.Fatalf("duplicate report progress = %d, want 2", replay.Current)
	}
	other := mustReportEvent(t, q, "quest-1", "player-2", "event-1", 5)
	if other.Current != 2 {
		t.Fatalf("duplicate report from another player = %d, want 2", other.Current)
	}
	first, _ := q.Contribution("quest-1", "player-1")
	second, _ := q.Contribution("quest-1", "player-2")
	if first.Total != 2 || second.Total != 0 {
		t.Fatalf("contributions after duplicate reports = %d/%d, want 2/0", first.Total, second.Total)
	}
}

func TestProgressCapMovesQuestToDeliverable(t *testing.T) {
	q := newPartyQuest(3, 100)
	mustAcceptQuest(t, q, "quest-1", "party-1", 5)
	mustJoinQuest(t, q, "quest-1", "player-1")
	mustReportEvent(t, q, "quest-1", "player-1", "event-1", 3)
	progress := mustReportEvent(t, q, "quest-1", "player-1", "event-2", 5)
	if progress.Current != 5 || progress.Required != 5 {
		t.Fatalf("capped progress = %+v, want 5/5", progress)
	}
	contribution, _ := q.Contribution("quest-1", "player-1")
	if contribution.Total != 5 {
		t.Fatalf("contribution after capped report = %d, want 5", contribution.Total)
	}
	state, _ := q.State("quest-1")
	if state.Status != impl.QuestStatusDeliverable {
		t.Fatalf("status = %q, want deliverable", state.Status)
	}
	if _, err := q.ReportEvent("quest-1", "player-1", "event-3", 1); !errors.Is(err, impl.ErrQuestDeliverable) {
		t.Fatalf("report on deliverable quest error = %v, want ErrQuestDeliverable", err)
	}
}

func TestContributionBudgetBlocksWholeReport(t *testing.T) {
	q := newPartyQuest(3, 4)
	mustAcceptQuest(t, q, "quest-1", "party-1", 10)
	mustJoinQuest(t, q, "quest-1", "player-1")
	mustReportEvent(t, q, "quest-1", "player-1", "event-1", 3)
	if _, err := q.ReportEvent("quest-1", "player-1", "event-2", 3); !errors.Is(err, impl.ErrContributionBudget) {
		t.Fatalf("over budget error = %v, want ErrContributionBudget", err)
	}
	state, _ := q.State("quest-1")
	if state.Progress.Current != 3 {
		t.Fatalf("progress after rejected report = %d, want 3", state.Progress.Current)
	}
	contribution, _ := q.Contribution("quest-1", "player-1")
	if contribution.Total != 3 || contribution.Segments != 1 {
		t.Fatalf("contribution after rejected report = %+v, want total 3", contribution)
	}
	mustReportEvent(t, q, "quest-1", "player-1", "event-3", 1)
	contribution, _ = q.Contribution("quest-1", "player-1")
	if contribution.Total != 4 {
		t.Fatalf("contribution at budget = %d, want 4", contribution.Total)
	}
}

func TestRejoinRespectsSegmentBudget(t *testing.T) {
	q := newPartyQuest(1, 100)
	mustAcceptQuest(t, q, "quest-1", "party-1", 10)
	mustJoinQuest(t, q, "quest-1", "player-1")
	mustReportEvent(t, q, "quest-1", "player-1", "event-1", 2)
	if err := q.LeaveMember("quest-1", "player-1"); err != nil {
		t.Fatalf("LeaveMember failed: %v", err)
	}
	if err := q.JoinMember("quest-1", "player-1"); !errors.Is(err, impl.ErrSegmentBudget) {
		t.Fatalf("rejoin over segment budget error = %v, want ErrSegmentBudget", err)
	}
	contribution, ok := q.Contribution("quest-1", "player-1")
	if !ok || !contribution.Frozen || contribution.Segments != 1 || contribution.Total != 2 {
		t.Fatalf("contribution after rejected rejoin = %+v/%v, want frozen single segment", contribution, ok)
	}
	mustJoinQuest(t, q, "quest-1", "player-2")
	if stats := q.Stats(); stats.Joined != 1 || stats.Frozen != 1 || stats.Segments != 2 {
		t.Fatalf("Stats = %+v, want one joined, one frozen and two segments", stats)
	}
}

func TestSettleOrdersByContributionAndRewardLayer(t *testing.T) {
	q := impl.NewPartyQuestContribution(impl.QuestConfig{
		MaxSegmentsPerMember:     3,
		MaxContributionPerMember: 100,
		RewardLayers:             []int{2, 4},
	})
	mustAcceptQuest(t, q, "quest-1", "party-1", 6)
	mustJoinQuest(t, q, "quest-1", "player-a")
	mustJoinQuest(t, q, "quest-1", "player-b")
	mustJoinQuest(t, q, "quest-1", "player-c")
	mustReportEvent(t, q, "quest-1", "player-a", "event-1", 4)
	mustReportEvent(t, q, "quest-1", "player-b", "event-2", 1)
	mustReportEvent(t, q, "quest-1", "player-c", "event-3", 1)
	settled, err := q.Settle("quest-1")
	if err != nil {
		t.Fatalf("Settle failed: %v", err)
	}
	if len(settled) != 3 {
		t.Fatalf("settled players = %d, want 3", len(settled))
	}
	if settled[0].MemberID != "player-a" || settled[0].Total != 4 || settled[0].RewardLayer != 2 {
		t.Fatalf("first settlement = %+v, want player-a with total 4 and layer 2", settled[0])
	}
	if settled[1].MemberID != "player-b" || settled[2].MemberID != "player-c" {
		t.Fatalf("tie order = %q/%q, want player-b before player-c", settled[1].MemberID, settled[2].MemberID)
	}
	if settled[1].RewardLayer != 0 || settled[2].RewardLayer != 0 {
		t.Fatalf("low contributions = %d/%d, want layer 0", settled[1].RewardLayer, settled[2].RewardLayer)
	}
	state, _ := q.State("quest-1")
	if state.Status != impl.QuestStatusSettled {
		t.Fatalf("status after settle = %q, want settled", state.Status)
	}
}

func TestSettleRejectsWrongState(t *testing.T) {
	q := newPartyQuest(3, 100)
	mustAcceptQuest(t, q, "quest-1", "party-1", 2)
	mustJoinQuest(t, q, "quest-1", "player-1")
	mustReportEvent(t, q, "quest-1", "player-1", "event-1", 1)
	if _, err := q.Settle("quest-1"); !errors.Is(err, impl.ErrQuestNotDeliverable) {
		t.Fatalf("settle active quest error = %v, want ErrQuestNotDeliverable", err)
	}
	if _, err := q.Settle("quest-missing"); !errors.Is(err, impl.ErrQuestNotFound) {
		t.Fatalf("settle unknown quest error = %v, want ErrQuestNotFound", err)
	}
	mustReportEvent(t, q, "quest-1", "player-1", "event-2", 1)
	if _, err := q.Settle("quest-1"); err != nil {
		t.Fatalf("settle deliverable quest failed: %v", err)
	}
	if _, err := q.Settle("quest-1"); !errors.Is(err, impl.ErrQuestSettled) {
		t.Fatalf("second settle error = %v, want ErrQuestSettled", err)
	}
}

func TestAbandonSettlesWholeParty(t *testing.T) {
	q := newPartyQuest(3, 100)
	mustAcceptQuest(t, q, "quest-1", "party-1", 10)
	mustJoinQuest(t, q, "quest-1", "player-a")
	mustJoinQuest(t, q, "quest-1", "player-b")
	mustReportEvent(t, q, "quest-1", "player-a", "event-1", 3)
	mustReportEvent(t, q, "quest-1", "player-b", "event-2", 2)
	settled, err := q.Abandon("quest-1")
	if err != nil {
		t.Fatalf("Abandon failed: %v", err)
	}
	if len(settled) != 2 || settled[0].MemberID != "player-a" || settled[1].MemberID != "player-b" {
		t.Fatalf("abandon settlement = %+v, want player-a then player-b", settled)
	}
	state, _ := q.State("quest-1")
	if state.Status != impl.QuestStatusSettled {
		t.Fatalf("status after abandon = %q, want settled", state.Status)
	}
	if _, err := q.Abandon("quest-1"); !errors.Is(err, impl.ErrQuestSettled) {
		t.Fatalf("second abandon error = %v, want ErrQuestSettled", err)
	}
	if stats := q.Stats(); stats.Settled != 1 || stats.Active != 0 {
		t.Fatalf("Stats = %+v, want one settled quest", stats)
	}
}

func TestSnapshotRestorePreservesProgressAndDedupe(t *testing.T) {
	q := impl.NewPartyQuestContribution(impl.QuestConfig{
		MaxSegmentsPerMember:     3,
		MaxContributionPerMember: 100,
		RewardLayers:             []int{1, 3},
	})
	mustAcceptQuest(t, q, "quest-1", "party-1", 10)
	mustJoinQuest(t, q, "quest-1", "player-1")
	mustReportEvent(t, q, "quest-1", "player-1", "event-1", 2)
	data, err := q.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newPartyQuest(1, 1)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config().MaxSegmentsPerMember != 3 || restored.Config().MaxContributionPerMember != 100 ||
		len(restored.Config().RewardLayers) != 2 || restored.Config().RewardLayers[0] != 1 || restored.Config().RewardLayers[1] != 3 {
		t.Fatalf("restored Config = %+v, want the exported bounds", restored.Config())
	}
	replay := mustReportEvent(t, restored, "quest-1", "player-1", "event-1", 2)
	if replay.Current != 2 {
		t.Fatalf("replayed event after restore = %d, want 2", replay.Current)
	}
	progress := mustReportEvent(t, restored, "quest-1", "player-1", "event-2", 3)
	if progress.Current != 5 {
		t.Fatalf("new event after restore = %d, want 5", progress.Current)
	}
	contribution, _ := restored.Contribution("quest-1", "player-1")
	if contribution.Total != 5 {
		t.Fatalf("restored contribution = %d, want 5", contribution.Total)
	}
}

func TestRestoreRejectsMalformedAndKeepsState(t *testing.T) {
	q := newPartyQuest(3, 100)
	mustAcceptQuest(t, q, "quest-1", "party-1", 10)
	mustJoinQuest(t, q, "quest-1", "player-1")
	mustReportEvent(t, q, "quest-1", "player-1", "event-1", 2)
	if err := q.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if err := q.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("garbage restore error = %v, want ErrBadSnapshot", err)
	}
	state, ok := q.State("quest-1")
	if !ok || state.Progress.Current != 2 || state.Status != impl.QuestStatusActive {
		t.Fatalf("state after failed restore = %+v/%v, want active with progress 2", state, ok)
	}
	contribution, _ := q.Contribution("quest-1", "player-1")
	if contribution.Total != 2 {
		t.Fatalf("contribution after failed restore = %d, want 2", contribution.Total)
	}
}

func TestConcurrentSameEventAdvancesOnce(t *testing.T) {
	q := newPartyQuest(3, 100)
	mustAcceptQuest(t, q, "quest-1", "party-1", 10)
	mustJoinQuest(t, q, "quest-1", "player-1")

	const workers = 16
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	progresses := make(chan impl.QuestProgress, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			progress, err := q.ReportEvent("quest-1", "player-1", "event-1", 2)
			errs <- err
			progresses <- progress
		}()
	}
	wg.Wait()
	close(errs)
	close(progresses)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent report error = %v, want nil", err)
		}
	}
	for progress := range progresses {
		if progress.Current != 2 || progress.Required != 10 {
			t.Fatalf("concurrent progress = %+v, want 2/10", progress)
		}
	}
	contribution, _ := q.Contribution("quest-1", "player-1")
	if contribution.Total != 2 {
		t.Fatalf("contribution after concurrent reports = %d, want 2", contribution.Total)
	}
	if stats := q.Stats(); stats.Joined != 1 {
		t.Fatalf("Stats = %+v, want one joined player", stats)
	}
}
