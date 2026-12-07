package task

import (
	"errors"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch66-go-game-dev-18"
)

func newFocusCoordinator() *impl.FocusFireCoordinator {
	return impl.NewFocusFireCoordinator(impl.FocusConfig{
		SwitchCooldownFrames: 3,
		MaxBonusStacks:       2,
		MaxMembers:           3,
	})
}

func mustJoinFocus(t *testing.T, c *impl.FocusFireCoordinator, squadID, memberID string) int {
	t.Helper()
	order, err := c.Join(squadID, memberID)
	if err != nil {
		t.Fatalf("Join(%q, %q) failed: %v", squadID, memberID, err)
	}
	return order
}

func mustLockFocus(t *testing.T, c *impl.FocusFireCoordinator, squadID, memberID, targetID string) {
	t.Helper()
	if err := c.LockTarget(squadID, memberID, targetID); err != nil {
		t.Fatalf("LockTarget(%q, %q, %q) failed: %v", squadID, memberID, targetID, err)
	}
}

func mustFocusState(t *testing.T, c *impl.FocusFireCoordinator, squadID string) impl.FocusSnapshot {
	t.Helper()
	state, err := c.FocusState(squadID)
	if err != nil {
		t.Fatalf("FocusState(%q) failed: %v", squadID, err)
	}
	return state
}

func TestJoinValidatesAndOrders(t *testing.T) {
	c := newFocusCoordinator()
	if _, err := c.Join("", "m1"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank squad error = %v, want ErrInvalidRequest", err)
	}
	if _, err := c.Join("squad", " "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank member error = %v, want ErrInvalidRequest", err)
	}
	if order := mustJoinFocus(t, c, "squad", "m1"); order != 1 {
		t.Fatalf("first join order = %d, want 1", order)
	}
	if order := mustJoinFocus(t, c, "squad", "m2"); order != 2 {
		t.Fatalf("second join order = %d, want 2", order)
	}
	if order := mustJoinFocus(t, c, "squad", "m3"); order != 3 {
		t.Fatalf("third join order = %d, want 3", order)
	}
	state := mustFocusState(t, c, "squad")
	if !reflect.DeepEqual(state.Members, []string{"m1", "m2", "m3"}) {
		t.Fatalf("members = %v, want [m1 m2 m3]", state.Members)
	}
	if stats := c.Stats(); stats.Squads != 1 || stats.Members != 3 {
		t.Fatalf("stats = %+v, want one squad with three members", stats)
	}
}

func TestJoinIsIdempotentAndBounded(t *testing.T) {
	c := newFocusCoordinator()
	mustJoinFocus(t, c, "squad", "m1")
	mustJoinFocus(t, c, "squad", "m2")
	if order := mustJoinFocus(t, c, "squad", "m1"); order != 1 {
		t.Fatalf("rejoin order = %d, want the original order 1", order)
	}
	if stats := c.Stats(); stats.Members != 2 {
		t.Fatalf("members after rejoin = %d, want 2", stats.Members)
	}
	mustJoinFocus(t, c, "squad", "m3")
	if _, err := c.Join("squad", "m4"); !errors.Is(err, impl.ErrMemberBudget) {
		t.Fatalf("member budget error = %v, want ErrMemberBudget", err)
	}
	if stats := c.Stats(); stats.Members != 3 {
		t.Fatalf("members at budget = %d, want 3", stats.Members)
	}
	if err := c.Leave("squad", "m2"); err != nil {
		t.Fatalf("Leave(m2) failed: %v", err)
	}
	if stats := c.Stats(); stats.Members != 2 {
		t.Fatalf("members after leave = %d, want 2", stats.Members)
	}
	if err := c.Leave("squad", "m2"); !errors.Is(err, impl.ErrMemberUnknown) {
		t.Fatalf("second leave error = %v, want ErrMemberUnknown", err)
	}
}

func TestLockTargetRequiresHolderAndValidates(t *testing.T) {
	c := newFocusCoordinator()
	mustJoinFocus(t, c, "squad", "m1")
	mustJoinFocus(t, c, "squad", "m2")
	if err := c.LockTarget("squad", "m2", "t1"); !errors.Is(err, impl.ErrNotHolder) {
		t.Fatalf("non-holder lock error = %v, want ErrNotHolder", err)
	}
	if err := c.LockTarget("squad", "m1", " "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank target error = %v, want ErrInvalidRequest", err)
	}
	mustLockFocus(t, c, "squad", "m1", "t1")
	if err := c.LockTarget("squad", "m1", "t2"); !errors.Is(err, impl.ErrTargetLocked) {
		t.Fatalf("second lock error = %v, want ErrTargetLocked", err)
	}
	if err := c.InvalidateTarget("squad", "other"); err != nil {
		t.Fatalf("InvalidateTarget(other) failed: %v", err)
	}
	if state := mustFocusState(t, c, "squad"); state.Target != "t1" {
		t.Fatalf("target after unrelated invalidation = %q, want t1", state.Target)
	}
	state := mustFocusState(t, c, "squad")
	if state.Holder != "m1" || state.Target != "t1" || state.Generation != 1 {
		t.Fatalf("state = %+v, want m1 holding t1 at generation 1", state)
	}
	if stats := c.Stats(); stats.Locked != 1 {
		t.Fatalf("locked squads = %d, want 1", stats.Locked)
	}
}

func TestSwitchTargetRequiresHolderAndTarget(t *testing.T) {
	c := newFocusCoordinator()
	mustJoinFocus(t, c, "squad", "m1")
	mustJoinFocus(t, c, "squad", "m2")
	if err := c.SwitchTarget("squad", "m2", "t1"); !errors.Is(err, impl.ErrNotHolder) {
		t.Fatalf("non-holder switch error = %v, want ErrNotHolder", err)
	}
	if err := c.SwitchTarget("squad", "m1", "t1"); !errors.Is(err, impl.ErrNoTarget) {
		t.Fatalf("switch without target error = %v, want ErrNoTarget", err)
	}
	state := mustFocusState(t, c, "squad")
	if state.Target != "" || state.Generation != 0 {
		t.Fatalf("state after refused switches = %+v, want no target and no generation", state)
	}
}

func TestSwitchTargetRewritesTargetAndGeneration(t *testing.T) {
	c := newFocusCoordinator()
	mustJoinFocus(t, c, "squad", "m1")
	mustJoinFocus(t, c, "squad", "m2")
	mustLockFocus(t, c, "squad", "m1", "t1")
	if err := c.SwitchTarget("squad", "m1", "t2"); err != nil {
		t.Fatalf("SwitchTarget failed: %v", err)
	}
	state := mustFocusState(t, c, "squad")
	if state.Target != "t2" || state.Generation != 2 || state.Cooldown != 3 {
		t.Fatalf("state after switch = %+v, want target t2 at generation 2 with cooldown 3", state)
	}
	if state.Holder != "m1" || state.Stacks != 0 {
		t.Fatalf("holder/stacks after switch = %q/%d, want m1/0", state.Holder, state.Stacks)
	}
	if stats := c.Stats(); stats.Switches != 1 {
		t.Fatalf("switches = %d, want 1", stats.Switches)
	}
}

func TestSwitchTargetCooldown(t *testing.T) {
	c := newFocusCoordinator()
	mustJoinFocus(t, c, "squad", "m1")
	mustLockFocus(t, c, "squad", "m1", "t1")
	if err := c.SwitchTarget("squad", "m1", "t2"); err != nil {
		t.Fatalf("first switch failed: %v", err)
	}
	if err := c.SwitchTarget("squad", "m1", "t3"); !errors.Is(err, impl.ErrSwitchCooldown) {
		t.Fatalf("switch during cooldown error = %v, want ErrSwitchCooldown", err)
	}
	if err := c.Tick(2); err != nil {
		t.Fatalf("Tick(2) failed: %v", err)
	}
	if state := mustFocusState(t, c, "squad"); state.Cooldown != 1 {
		t.Fatalf("cooldown after Tick(2) = %d, want 1", state.Cooldown)
	}
	if err := c.SwitchTarget("squad", "m1", "t3"); !errors.Is(err, impl.ErrSwitchCooldown) {
		t.Fatalf("switch one frame early error = %v, want ErrSwitchCooldown", err)
	}
	if err := c.Tick(1); err != nil {
		t.Fatalf("Tick(1) failed: %v", err)
	}
	if err := c.SwitchTarget("squad", "m1", "t3"); err != nil {
		t.Fatalf("switch after cooldown failed: %v", err)
	}
	state := mustFocusState(t, c, "squad")
	if state.Target != "t3" || state.Generation != 3 || state.Frame != 3 {
		t.Fatalf("state after cooled switch = %+v, want t3 at generation 3 on frame 3", state)
	}
	if err := c.Tick(-1); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative tick error = %v, want ErrInvalidRequest", err)
	}
}

func TestSwitchTargetSameTargetIsIdempotent(t *testing.T) {
	c := newFocusCoordinator()
	mustJoinFocus(t, c, "squad", "m1")
	mustLockFocus(t, c, "squad", "m1", "t1")
	if err := c.SwitchTarget("squad", "m1", "t1"); err != nil {
		t.Fatalf("same target switch failed: %v", err)
	}
	state := mustFocusState(t, c, "squad")
	if state.Target != "t1" || state.Generation != 1 || state.Cooldown != 0 {
		t.Fatalf("state after same target switch = %+v, want unchanged t1 at generation 1", state)
	}
	if stats := c.Stats(); stats.Switches != 0 {
		t.Fatalf("switches after same target = %d, want 0", stats.Switches)
	}
}

func TestRecordAttackRequiresMember(t *testing.T) {
	c := newFocusCoordinator()
	mustJoinFocus(t, c, "squad", "m1")
	mustLockFocus(t, c, "squad", "m1", "t1")
	if _, err := c.RecordAttack("squad", "ghost", "t1", 10); !errors.Is(err, impl.ErrMemberUnknown) {
		t.Fatalf("unknown member attack error = %v, want ErrMemberUnknown", err)
	}
	if _, err := c.RecordAttack("squad", "m1", "t1", -1); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative damage error = %v, want ErrInvalidRequest", err)
	}
	if _, err := c.RecordAttack("ghost", "m1", "t1", 10); !errors.Is(err, impl.ErrSquadUnknown) {
		t.Fatalf("unknown squad attack error = %v, want ErrSquadUnknown", err)
	}
	if stats := c.Stats(); stats.Attacks != 0 {
		t.Fatalf("attacks after rejected input = %d, want 0", stats.Attacks)
	}
}

func TestRecordAttackStacksCapped(t *testing.T) {
	c := newFocusCoordinator()
	mustJoinFocus(t, c, "squad", "m1")
	mustLockFocus(t, c, "squad", "m1", "t1")
	first, err := c.RecordAttack("squad", "m1", "t1", 10)
	if err != nil {
		t.Fatalf("first attack failed: %v", err)
	}
	if !first.Focused || first.BonusStacks != 1 || first.Damage <= 10 {
		t.Fatalf("first attack = %+v, want focused with one stack and bonus damage", first)
	}
	second, err := c.RecordAttack("squad", "m1", "t1", 10)
	if err != nil {
		t.Fatalf("second attack failed: %v", err)
	}
	if second.BonusStacks != 2 {
		t.Fatalf("second attack stacks = %d, want 2", second.BonusStacks)
	}
	third, err := c.RecordAttack("squad", "m1", "t1", 10)
	if err != nil {
		t.Fatalf("third attack failed: %v", err)
	}
	if third.BonusStacks != 2 {
		t.Fatalf("third attack stacks = %d, want the cap 2", third.BonusStacks)
	}
	if third.Damage != second.Damage {
		t.Fatalf("damage at cap = %d, want %d", third.Damage, second.Damage)
	}
	if stats := c.Stats(); stats.Attacks != 3 {
		t.Fatalf("attacks = %d, want 3", stats.Attacks)
	}
}

func TestMarkDeadNonHolder(t *testing.T) {
	c := newFocusCoordinator()
	mustJoinFocus(t, c, "squad", "m1")
	mustJoinFocus(t, c, "squad", "m2")
	mustJoinFocus(t, c, "squad", "m3")
	handover, err := c.MarkDead("squad", "m2")
	if err != nil {
		t.Fatalf("MarkDead(m2) failed: %v", err)
	}
	if handover.NewHolder != "" {
		t.Fatalf("handover = %+v, want no new holder when a non-holder dies", handover)
	}
	state := mustFocusState(t, c, "squad")
	if state.Holder != "m1" || len(state.Members) != 2 {
		t.Fatalf("state after non-holder death = holder %q with %d members, want m1 with 2", state.Holder, len(state.Members))
	}
	if _, err := c.MarkDead("squad", "m2"); !errors.Is(err, impl.ErrMemberUnknown) {
		t.Fatalf("second death error = %v, want ErrMemberUnknown", err)
	}
	if stats := c.Stats(); stats.Handovers != 0 || stats.Members != 2 {
		t.Fatalf("stats after non-holder death = %+v, want no handover and two members", stats)
	}
}

func TestMarkDeadHolderHandsOver(t *testing.T) {
	c := newFocusCoordinator()
	mustJoinFocus(t, c, "squad", "m1")
	mustJoinFocus(t, c, "squad", "m2")
	mustJoinFocus(t, c, "squad", "m3")
	mustLockFocus(t, c, "squad", "m1", "t1")
	handover, err := c.MarkDead("squad", "m1")
	if err != nil {
		t.Fatalf("MarkDead(m1) failed: %v", err)
	}
	if handover.NewHolder != "m2" {
		t.Fatalf("new holder = %q, want m2 by join order", handover.NewHolder)
	}
	if state := mustFocusState(t, c, "squad"); state.Holder != "m2" {
		t.Fatalf("holder after handover = %q, want m2", state.Holder)
	}
	second, err := c.MarkDead("squad", "m2")
	if err != nil {
		t.Fatalf("MarkDead(m2) failed: %v", err)
	}
	if second.NewHolder != "m3" {
		t.Fatalf("second new holder = %q, want m3", second.NewHolder)
	}
	if stats := c.Stats(); stats.Handovers != 2 || stats.Members != 1 {
		t.Fatalf("stats after handovers = %+v, want two handovers and one member", stats)
	}
}

func TestStatsTrackSquadsAndAttacks(t *testing.T) {
	c := newFocusCoordinator()
	mustJoinFocus(t, c, "squad-a", "m1")
	mustJoinFocus(t, c, "squad-a", "m2")
	mustJoinFocus(t, c, "squad-b", "m3")
	mustLockFocus(t, c, "squad-a", "m1", "t1")
	if _, err := c.RecordAttack("squad-a", "m1", "t1", 5); err != nil {
		t.Fatalf("attack failed: %v", err)
	}
	if _, err := c.RecordAttack("squad-a", "m2", "t1", 5); err != nil {
		t.Fatalf("attack failed: %v", err)
	}
	stats := c.Stats()
	if stats.Squads != 2 || stats.Members != 3 || stats.Locked != 1 || stats.Attacks != 2 {
		t.Fatalf("stats = %+v, want two squads, three members, one locked and two attacks", stats)
	}
	if state := mustFocusState(t, c, "squad-a"); state.Stacks != 2 {
		t.Fatalf("stacks = %d, want 2 after two focused attacks", state.Stacks)
	}
}

func TestSnapshotRestorePreservesFocusState(t *testing.T) {
	c := newFocusCoordinator()
	mustJoinFocus(t, c, "squad", "m1")
	mustJoinFocus(t, c, "squad", "m2")
	mustJoinFocus(t, c, "squad", "m3")
	mustLockFocus(t, c, "squad", "m1", "t1")
	if err := c.SwitchTarget("squad", "m1", "t2"); err != nil {
		t.Fatalf("SwitchTarget failed: %v", err)
	}
	if err := c.Tick(1); err != nil {
		t.Fatalf("Tick failed: %v", err)
	}
	if _, err := c.RecordAttack("squad", "m1", "t2", 10); err != nil {
		t.Fatalf("attack failed: %v", err)
	}
	before := mustFocusState(t, c, "squad")
	data, err := c.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newFocusCoordinator()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	after := mustFocusState(t, restored, "squad")
	if after.Holder != before.Holder || after.Target != before.Target || after.Generation != before.Generation {
		t.Fatalf("restored identity = %+v, want holder %q target %q generation %d", after, before.Holder, before.Target, before.Generation)
	}
	if after.Cooldown != before.Cooldown || after.Stacks != before.Stacks || after.Frame != before.Frame {
		t.Fatalf("restored counters = %+v, want cooldown %d stacks %d frame %d", after, before.Cooldown, before.Stacks, before.Frame)
	}
	if !reflect.DeepEqual(after.Members, before.Members) {
		t.Fatalf("restored members = %v, want %v", after.Members, before.Members)
	}
	if err := restored.Tick(2); err != nil {
		t.Fatalf("Tick after restore failed: %v", err)
	}
	if err := restored.SwitchTarget("squad", "m1", "t3"); err != nil {
		t.Fatalf("switch after restore failed: %v", err)
	}
	if stats := restored.Stats(); stats.Switches != 2 {
		t.Fatalf("switches after restore = %d, want 2", stats.Switches)
	}
}

func TestRestoreRejectsMalformedPayload(t *testing.T) {
	c := newFocusCoordinator()
	mustJoinFocus(t, c, "squad", "m1")
	mustLockFocus(t, c, "squad", "m1", "t1")
	if err := c.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := c.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	state := mustFocusState(t, c, "squad")
	if state.Holder != "m1" || state.Target != "t1" || state.Generation != 1 {
		t.Fatalf("state after bad restore = %+v, want m1 holding t1", state)
	}
	if err := c.SwitchTarget("squad", "m1", "t2"); err != nil {
		t.Fatalf("switch after bad restore failed: %v", err)
	}
}

func TestConcurrentSwitchSingleWinner(t *testing.T) {
	c := newFocusCoordinator()
	mustJoinFocus(t, c, "squad", "m1")
	mustJoinFocus(t, c, "squad", "m2")
	mustLockFocus(t, c, "squad", "m1", "t1")
	targets := []string{"t2", "t3"}
	var wg sync.WaitGroup
	errs := make(chan error, len(targets))
	for _, target := range targets {
		wg.Add(1)
		go func(targetID string) {
			defer wg.Done()
			errs <- c.SwitchTarget("squad", "m1", targetID)
		}(target)
	}
	wg.Wait()
	close(errs)
	winners := 0
	for err := range errs {
		switch {
		case err == nil:
			winners++
		case errors.Is(err, impl.ErrSwitchCooldown):
		default:
			t.Fatalf("concurrent switch error = %v, want nil or ErrSwitchCooldown", err)
		}
	}
	if winners != 1 {
		t.Fatalf("successful switches = %d, want exactly 1", winners)
	}
	state := mustFocusState(t, c, "squad")
	if state.Generation != 2 || (state.Target != "t2" && state.Target != "t3") {
		t.Fatalf("state after concurrent switches = %+v, want generation 2 at one of the switched targets", state)
	}
	if stats := c.Stats(); stats.Switches != 1 {
		t.Fatalf("switch count = %d, want 1", stats.Switches)
	}
}
