package task

import (
	"errors"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch66-go-game-dev-11"
)

func newScaler() *impl.RewardGradeScaler {
	return impl.NewRewardGradeScaler(impl.GradeScaleConfig{
		Tolerance:    2,
		BandWidth:    4,
		StepPercents: []int{80, 60, 40},
		FloorExp:     5,
		MaxMembers:   4,
	})
}

func settleReq() impl.RewardRequest {
	return impl.RewardRequest{
		RewardID:    "reward-1",
		SourceGrade: 20,
		BaseExp:     1000,
		Members: []impl.MemberGrade{
			{Seat: 1, Grade: 10, Online: true},
			{Seat: 2, Grade: 14, Online: true},
		},
	}
}

func mustSettle(t *testing.T, s *impl.RewardGradeScaler, req impl.RewardRequest) impl.RewardSettlement {
	t.Helper()
	result, err := s.Settle(req)
	if err != nil {
		t.Fatalf("Settle(%q) failed: %v", req.RewardID, err)
	}
	return result
}

func TestConfigValidation(t *testing.T) {
	req := impl.RewardRequest{
		RewardID:    "reward-x",
		SourceGrade: 10,
		BaseExp:     100,
		Members:     []impl.MemberGrade{{Seat: 1, Grade: 10, Online: true}},
	}
	badConfigs := []impl.GradeScaleConfig{
		{Tolerance: -1, BandWidth: 4, StepPercents: []int{80}, FloorExp: 5, MaxMembers: 2},
		{Tolerance: 0, BandWidth: 0, StepPercents: []int{80}, FloorExp: 5, MaxMembers: 2},
		{Tolerance: 0, BandWidth: 2, StepPercents: nil, FloorExp: 5, MaxMembers: 2},
		{Tolerance: 0, BandWidth: 2, StepPercents: []int{80, 90}, FloorExp: 5, MaxMembers: 2},
		{Tolerance: 0, BandWidth: 2, StepPercents: []int{120, 60}, FloorExp: 5, MaxMembers: 2},
		{Tolerance: 0, BandWidth: 2, StepPercents: []int{80, 60}, FloorExp: 0, MaxMembers: 2},
		{Tolerance: 0, BandWidth: 2, StepPercents: []int{80, 60}, FloorExp: 1, MaxMembers: 0},
	}
	for i, cfg := range badConfigs {
		s := impl.NewRewardGradeScaler(cfg)
		if _, err := s.Settle(req); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("config case %d error = %v, want ErrInvalidConfig", i, err)
		}
	}
	good := newScaler()
	if cfg := good.Config(); cfg.MaxMembers != 4 || cfg.Tolerance != 2 || cfg.FloorExp != 5 {
		t.Fatalf("Config = %+v, want the constructor table", cfg)
	}
}

func TestRequestValidation(t *testing.T) {
	s := newScaler()
	cases := []impl.RewardRequest{
		{RewardID: "", SourceGrade: 10, BaseExp: 100, Members: []impl.MemberGrade{{Seat: 1, Grade: 10, Online: true}}},
		{RewardID: "r", SourceGrade: 10, BaseExp: 0, Members: []impl.MemberGrade{{Seat: 1, Grade: 10, Online: true}}},
		{RewardID: "r", SourceGrade: -1, BaseExp: 100, Members: []impl.MemberGrade{{Seat: 1, Grade: 10, Online: true}}},
		{RewardID: "r", SourceGrade: 10, BaseExp: 100, Members: nil},
	}
	for i, req := range cases {
		if _, err := s.Settle(req); !errors.Is(err, impl.ErrInvalidRequest) {
			t.Fatalf("request case %d error = %v, want ErrInvalidRequest", i, err)
		}
	}
	if stats := s.Stats(); stats.Rejected != len(cases) {
		t.Fatalf("rejected = %d, want %d", stats.Rejected, len(cases))
	}
}

func TestMemberBudgetAndSeatValidation(t *testing.T) {
	s := newScaler()
	over := impl.RewardRequest{
		RewardID:    "reward-over",
		SourceGrade: 20,
		BaseExp:     1000,
		Members: []impl.MemberGrade{
			{Seat: 1, Grade: 10, Online: true},
			{Seat: 2, Grade: 10, Online: true},
			{Seat: 3, Grade: 10, Online: true},
			{Seat: 4, Grade: 10, Online: true},
			{Seat: 5, Grade: 10, Online: true},
		},
	}
	if _, err := s.Settle(over); !errors.Is(err, impl.ErrMemberBudget) {
		t.Fatalf("over budget error = %v, want ErrMemberBudget", err)
	}
	dup := impl.RewardRequest{
		RewardID:    "reward-dup",
		SourceGrade: 20,
		BaseExp:     1000,
		Members: []impl.MemberGrade{
			{Seat: 1, Grade: 10, Online: true},
			{Seat: 1, Grade: 12, Online: true},
		},
	}
	if _, err := s.Settle(dup); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("duplicate seat error = %v, want ErrInvalidRequest", err)
	}
	neg := impl.RewardRequest{
		RewardID:    "reward-neg",
		SourceGrade: 20,
		BaseExp:     1000,
		Members:     []impl.MemberGrade{{Seat: 1, Grade: -3, Online: true}},
	}
	if _, err := s.Settle(neg); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative grade error = %v, want ErrInvalidRequest", err)
	}
	if _, ok := s.Lookup("reward-over"); ok {
		t.Fatal("rejected reward was recorded")
	}
}

func TestPercentForBands(t *testing.T) {
	s := newScaler()
	cases := []struct {
		gap  int
		want int
	}{
		{-4, 100},
		{0, 100},
		{2, 100},
		{3, 80},
		{6, 80},
		{7, 60},
		{10, 60},
		{11, 40},
		{14, 40},
	}
	for _, c := range cases {
		if got := s.PercentFor(c.gap); got != c.want {
			t.Fatalf("PercentFor(%d) = %d, want %d", c.gap, got, c.want)
		}
	}
}

func TestSettleAppliesTeamThenPersonalScale(t *testing.T) {
	s := newScaler()
	result := mustSettle(t, s, settleReq())
	if result.TeamGrade != 12 || result.TeamPercent != 60 {
		t.Fatalf("team grade/percent = %d/%d, want 12/60", result.TeamGrade, result.TeamPercent)
	}
	if len(result.Payouts) != 2 {
		t.Fatalf("payouts = %d, want 2", len(result.Payouts))
	}
	first, second := result.Payouts[0], result.Payouts[1]
	if first.Seat != 1 || first.MemberPercent != 60 || first.Exp != 360 {
		t.Fatalf("first payout = %+v, want seat 1 at 60%% and 360 exp", first)
	}
	if second.Seat != 2 || second.MemberPercent != 80 || second.Exp != 480 {
		t.Fatalf("second payout = %+v, want seat 2 at 80%% and 480 exp", second)
	}
	if result.TotalExp != 840 {
		t.Fatalf("total exp = %d, want 840", result.TotalExp)
	}
}

func TestOfflineMembersSkippedAndOrdered(t *testing.T) {
	s := newScaler()
	req := impl.RewardRequest{
		RewardID:    "reward-offline",
		SourceGrade: 20,
		BaseExp:     1000,
		Members: []impl.MemberGrade{
			{Seat: 3, Grade: 10, Online: true},
			{Seat: 2, Grade: 90, Online: false},
			{Seat: 1, Grade: 10, Online: true},
		},
	}
	result := mustSettle(t, s, req)
	if len(result.Payouts) != 2 {
		t.Fatalf("payouts = %d, want 2 online payouts", len(result.Payouts))
	}
	if result.Payouts[0].Seat != 1 || result.Payouts[1].Seat != 3 {
		t.Fatalf("payout seats = %d/%d, want 1/3", result.Payouts[0].Seat, result.Payouts[1].Seat)
	}
	for _, payout := range result.Payouts {
		if payout.Seat == 2 {
			t.Fatal("offline member received a payout")
		}
	}
}

func TestDuplicateRewardReturnsFirstResult(t *testing.T) {
	s := newScaler()
	first := mustSettle(t, s, settleReq())
	second, err := s.Settle(impl.RewardRequest{
		RewardID:    "reward-1",
		SourceGrade: 40,
		BaseExp:     5000,
		Members:     []impl.MemberGrade{{Seat: 9, Grade: 1, Online: true}},
	})
	if err != nil {
		t.Fatalf("duplicate settlement failed: %v", err)
	}
	if !reflect.DeepEqual(first, second) {
		t.Fatalf("duplicate settlement = %+v, want the first result %+v", second, first)
	}
	if total := s.TotalExp("reward-1"); total != 840 {
		t.Fatalf("total after duplicate = %d, want 840", total)
	}
	if stats := s.Stats(); stats.Settled != 1 || stats.Payouts != 2 {
		t.Fatalf("stats after duplicate = %+v, want one settlement with two payouts", stats)
	}
	if ids := s.SettledIDs(); len(ids) != 1 || ids[0] != "reward-1" {
		t.Fatalf("settled ids = %v, want [reward-1]", ids)
	}
}

func TestPreviewDoesNotRecord(t *testing.T) {
	s := newScaler()
	preview, err := s.Preview(settleReq())
	if err != nil {
		t.Fatalf("Preview failed: %v", err)
	}
	if preview.TotalExp != 840 {
		t.Fatalf("preview total = %d, want 840", preview.TotalExp)
	}
	if _, ok := s.Lookup("reward-1"); ok {
		t.Fatal("preview recorded the reward")
	}
	if total := s.TotalExp("reward-1"); total != 0 {
		t.Fatalf("total after preview = %d, want 0", total)
	}
	if stats := s.Stats(); stats.Settled != 0 || stats.Payouts != 0 {
		t.Fatalf("stats after preview = %+v, want no settlement", stats)
	}
	settled := mustSettle(t, s, settleReq())
	if !reflect.DeepEqual(preview, settled) {
		t.Fatalf("settled result = %+v, want the preview %+v", settled, preview)
	}
}

func TestLookupTotalExpAndSettledIDs(t *testing.T) {
	s := newScaler()
	first := mustSettle(t, s, settleReq())
	secondReq := impl.RewardRequest{
		RewardID:    "reward-2",
		SourceGrade: 20,
		BaseExp:     1000,
		Members:     []impl.MemberGrade{{Seat: 1, Grade: 20, Online: true}},
	}
	second := mustSettle(t, s, secondReq)
	if got, ok := s.Lookup("reward-1"); !ok || !reflect.DeepEqual(got, first) {
		t.Fatalf("Lookup(reward-1) = %+v/%v, want the first settlement", got, ok)
	}
	if total := s.TotalExp("reward-2"); total != second.TotalExp {
		t.Fatalf("TotalExp(reward-2) = %d, want %d", total, second.TotalExp)
	}
	if total := s.TotalExp("reward-ghost"); total != 0 {
		t.Fatalf("TotalExp(ghost) = %d, want 0", total)
	}
	if _, ok := s.Lookup("reward-ghost"); ok {
		t.Fatal("Lookup(ghost) reported a settlement")
	}
	ids := s.SettledIDs()
	if len(ids) != 2 || ids[0] != "reward-1" || ids[1] != "reward-2" {
		t.Fatalf("settled ids = %v, want [reward-1 reward-2]", ids)
	}
}

func TestStatsCounters(t *testing.T) {
	s := newScaler()
	mustSettle(t, s, settleReq())
	second := mustSettle(t, s, impl.RewardRequest{
		RewardID:    "reward-2",
		SourceGrade: 20,
		BaseExp:     1000,
		Members:     []impl.MemberGrade{{Seat: 1, Grade: 20, Online: true}},
	})
	if second.TotalExp != 1000 {
		t.Fatalf("second total = %d, want 1000", second.TotalExp)
	}
	if _, err := s.Settle(impl.RewardRequest{RewardID: "bad"}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("invalid request error = %v, want ErrInvalidRequest", err)
	}
	stats := s.Stats()
	if stats.Settled != 2 || stats.Payouts != 3 || stats.Rejected != 1 || stats.FloorPayouts != 0 {
		t.Fatalf("stats = %+v, want two settled, three payouts, one rejected and no floor", stats)
	}
}

func TestSnapshotRestorePreservesSettlements(t *testing.T) {
	s := newScaler()
	first := mustSettle(t, s, settleReq())
	data, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newScaler()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got, ok := restored.Lookup("reward-1"); !ok || !reflect.DeepEqual(got, first) {
		t.Fatalf("restored settlement = %+v/%v, want the first result", got, ok)
	}
	again := mustSettle(t, restored, settleReq())
	if !reflect.DeepEqual(again, first) {
		t.Fatalf("duplicate after restore = %+v, want %+v", again, first)
	}
	if restored.TotalExp("reward-1") != s.TotalExp("reward-1") || restored.Stats() != s.Stats() {
		t.Fatalf("restored total/stats = %d/%+v, want %d/%+v",
			restored.TotalExp("reward-1"), restored.Stats(), s.TotalExp("reward-1"), s.Stats())
	}
}

func TestRestoreRejectsMalformed(t *testing.T) {
	s := newScaler()
	first := mustSettle(t, s, settleReq())
	if err := s.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := s.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if got, ok := s.Lookup("reward-1"); !ok || !reflect.DeepEqual(got, first) {
		t.Fatalf("settlement after bad restore = %+v/%v, want the first result", got, ok)
	}
	if stats := s.Stats(); stats.Settled != 1 || stats.Payouts != 2 {
		t.Fatalf("stats after bad restore = %+v, want one settlement", stats)
	}
}

func TestConcurrentSettleSingleResult(t *testing.T) {
	s := newScaler()
	const workers = 24
	var wg sync.WaitGroup
	results := make(chan impl.RewardSettlement, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			result, err := s.Settle(settleReq())
			results <- result
			errs <- err
		}()
	}
	wg.Wait()
	close(results)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent settlement error = %v, want nil", err)
		}
	}
	var first impl.RewardSettlement
	seen := 0
	for result := range results {
		if seen == 0 {
			first = result
		} else if !reflect.DeepEqual(result, first) {
			t.Fatalf("concurrent result %+v diverged from %+v", result, first)
		}
		seen++
	}
	if seen != workers {
		t.Fatalf("results = %d, want %d", seen, workers)
	}
	if stats := s.Stats(); stats.Settled != 1 || stats.Payouts != 2 {
		t.Fatalf("stats after concurrent settlement = %+v, want one settlement", stats)
	}
}

func TestSettlementDeterministicAcrossInstances(t *testing.T) {
	first := newScaler()
	second := newScaler()
	a := mustSettle(t, first, settleReq())
	b := mustSettle(t, second, settleReq())
	if !reflect.DeepEqual(a, b) {
		t.Fatalf("two instances produced %+v and %+v", a, b)
	}
	preview, err := second.Preview(settleReq())
	if err != nil {
		t.Fatalf("Preview failed: %v", err)
	}
	if !reflect.DeepEqual(preview, b) {
		t.Fatalf("preview = %+v, want the settled result %+v", preview, b)
	}
}

func TestNoOnlineMembersRejected(t *testing.T) {
	s := newScaler()
	req := impl.RewardRequest{
		RewardID:    "reward-offline-only",
		SourceGrade: 20,
		BaseExp:     1000,
		Members: []impl.MemberGrade{
			{Seat: 1, Grade: 10, Online: false},
			{Seat: 2, Grade: 14, Online: false},
		},
	}
	if _, err := s.Settle(req); !errors.Is(err, impl.ErrNoOnlineMembers) {
		t.Fatalf("no online error = %v, want ErrNoOnlineMembers", err)
	}
	if _, ok := s.Lookup("reward-offline-only"); ok {
		t.Fatal("reward with no online members was recorded")
	}
	if stats := s.Stats(); stats.Settled != 0 || stats.Rejected != 1 {
		t.Fatalf("stats = %+v, want no settlement and one rejection", stats)
	}
}
