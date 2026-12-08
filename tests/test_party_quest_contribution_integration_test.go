package task

import (
	"errors"
	"testing"

	impl "gsb/batch66-go-game-dev-06"
)

func TestFreezeRejoinDedupeAndSnapshotIntegration(t *testing.T) {
	q := impl.NewPartyQuestContribution(impl.QuestConfig{
		MaxSegmentsPerMember:     3,
		MaxContributionPerMember: 10,
		RewardLayers:             []int{2, 5},
	})
	if err := q.AcceptQuest("q1", "p1", 10); err != nil {
		t.Fatal(err)
	}
	if err := q.AcceptQuest("q2", "p2", 10); err != nil {
		t.Fatal(err)
	}
	if err := q.JoinMember("q1", "a"); err != nil {
		t.Fatal(err)
	}
	if err := q.JoinMember("q1", "b"); err != nil {
		t.Fatal(err)
	}
	if err := q.JoinMember("q2", "a"); err != nil {
		t.Fatal(err)
	}

	if progress, err := q.ReportEvent("q1", "a", "e1", 3); err != nil || progress.Current != 3 {
		t.Fatalf("first report = %+v/%v", progress, err)
	}
	if progress, err := q.ReportEvent("q1", "b", "e1", 4); err != nil || progress.Current != 3 {
		t.Fatalf("same-quest replay = %+v/%v", progress, err)
	}
	if progress, err := q.ReportEvent("q2", "a", "e1", 4); err != nil || progress.Current != 0 {
		t.Fatalf("cross-quest replay = %+v/%v", progress, err)
	}

	if err := q.LeaveMember("q1", "a"); err != nil {
		t.Fatal(err)
	}
	if progress, err := q.ReportEvent("q1", "b", "e2", 2); err != nil || progress.Current != 5 {
		t.Fatalf("report after leave = %+v/%v", progress, err)
	}
	frozen, _ := q.Contribution("q1", "a")
	if frozen.Total != 3 || frozen.Segments != 1 || !frozen.Frozen {
		t.Fatalf("frozen contribution = %+v", frozen)
	}

	if err := q.JoinMember("q1", "a"); err != nil {
		t.Fatal(err)
	}
	if progress, err := q.ReportEvent("q1", "a", "e3", 2); err != nil || progress.Current != 7 {
		t.Fatalf("rejoin report = %+v/%v", progress, err)
	}
	rejoined, _ := q.Contribution("q1", "a")
	if rejoined.Total != 5 || rejoined.Segments != 2 || rejoined.Frozen {
		t.Fatalf("rejoined contribution = %+v", rejoined)
	}

	data, err := q.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	restored := impl.NewPartyQuestContribution(impl.QuestConfig{})
	if err := restored.Restore(data); err != nil {
		t.Fatal(err)
	}
	restoredContribution, _ := restored.Contribution("q1", "a")
	if restoredContribution.Total != 5 || restoredContribution.Segments != 2 || restoredContribution.Frozen {
		t.Fatalf("restored contribution = %+v", restoredContribution)
	}
	if progress, err := restored.ReportEvent("q1", "a", "e1", 50); err != nil || progress.Current != 7 {
		t.Fatalf("restored replay = %+v/%v", progress, err)
	}
	if progress, err := restored.ReportEvent("q1", "a", "e4", 3); err != nil || progress.Current != 10 {
		t.Fatalf("restored new report = %+v/%v", progress, err)
	}
	if err := restored.LeaveMember("q1", "a"); err != nil {
		t.Fatal(err)
	}
	if err := restored.JoinMember("q1", "a"); !errors.Is(err, impl.ErrQuestNotJoinable) {
		t.Fatalf("rejoin deliverable error = %v", err)
	}
	settled, err := restored.Settle("q1")
	if err != nil {
		t.Fatal(err)
	}
	if settled[0].MemberID != "a" || settled[0].Total != 8 || settled[0].RewardLayer != 2 || !settled[0].Frozen {
		t.Fatalf("settled first = %+v", settled[0])
	}
	if settled[1].MemberID != "b" || settled[1].Total != 2 || settled[1].RewardLayer != 1 {
		t.Fatalf("settled second = %+v", settled[1])
	}
}

func TestSnapshotPreservesFrozenMemberAndEventDedupe(t *testing.T) {
	q := impl.NewPartyQuestContribution(impl.QuestConfig{
		MaxSegmentsPerMember:     3,
		MaxContributionPerMember: 10,
	})
	if err := q.AcceptQuest("q1", "p1", 10); err != nil {
		t.Fatal(err)
	}
	if err := q.JoinMember("q1", "a"); err != nil {
		t.Fatal(err)
	}
	if err := q.JoinMember("q1", "b"); err != nil {
		t.Fatal(err)
	}
	if progress, err := q.ReportEvent("q1", "a", "e1", 3); err != nil || progress.Current != 3 {
		t.Fatalf("first report = %+v/%v", progress, err)
	}
	if err := q.LeaveMember("q1", "a"); err != nil {
		t.Fatal(err)
	}
	if progress, err := q.ReportEvent("q1", "b", "e2", 2); err != nil || progress.Current != 5 {
		t.Fatalf("report after leave = %+v/%v", progress, err)
	}

	before, _ := q.Contribution("q1", "a")
	if before.Total != 3 || before.Segments != 1 || !before.Frozen {
		t.Fatalf("before snapshot = %+v", before)
	}
	data, err := q.Snapshot()
	if err != nil {
		t.Fatal(err)
	}

	restored := impl.NewPartyQuestContribution(impl.QuestConfig{})
	if err := restored.Restore(data); err != nil {
		t.Fatal(err)
	}
	after, _ := restored.Contribution("q1", "a")
	if after.Total != 3 || after.Segments != 1 || !after.Frozen {
		t.Fatalf("after snapshot = %+v", after)
	}
	state, _ := restored.State("q1")
	if state.Progress.Current != 5 {
		t.Fatalf("restored progress = %+v", state.Progress)
	}
	if progress, err := restored.ReportEvent("q1", "b", "e1", 50); err != nil || progress.Current != 5 {
		t.Fatalf("replayed event after restore = %+v/%v", progress, err)
	}
	if err := restored.JoinMember("q1", "a"); err != nil {
		t.Fatal(err)
	}
	rejoined, _ := restored.Contribution("q1", "a")
	if rejoined.Segments != 2 || rejoined.Frozen || rejoined.Total != 3 {
		t.Fatalf("rejoined after restore = %+v", rejoined)
	}
}
