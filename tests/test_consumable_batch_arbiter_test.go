package task

import (
	"errors"
	"testing"

	impl "gsb/batch66-go-game-dev-07"
)

func newConsumableArbiter(units, stacks, cooldown int) *impl.ConsumableBatchArbiter {
	return impl.NewConsumableBatchArbiter(impl.ConsumableConfig{
		MaxUnitsPerUse:        units,
		MaxEffectStacks:       stacks,
		CooldownFramesPerUnit: cooldown,
	})
}

func mustRegisterConsumable(t *testing.T, a *impl.ConsumableBatchArbiter, consumableID, effectID string) {
	t.Helper()
	if err := a.RegisterConsumable(consumableID, effectID); err != nil {
		t.Fatalf("RegisterConsumable(%q, %q) failed: %v", consumableID, effectID, err)
	}
}

func mustUseConsumable(t *testing.T, a *impl.ConsumableBatchArbiter, requestID, consumableID string, count int, seq int64) impl.UseResult {
	t.Helper()
	result, err := a.Use(requestID, consumableID, count, seq)
	if err != nil {
		t.Fatalf("Use(%q, %q, %d, %d) failed: %v", requestID, consumableID, count, seq, err)
	}
	return result
}

func TestRegisterConsumableValidatesAndRejectsDuplicates(t *testing.T) {
	a := newConsumableArbiter(5, 10, 2)
	cfg := a.Config()
	if cfg.MaxUnitsPerUse != 5 || cfg.MaxEffectStacks != 10 || cfg.CooldownFramesPerUnit != 2 {
		t.Fatalf("Config = %+v, want the bounds passed in", cfg)
	}
	if err := a.RegisterConsumable("", "effect-1"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank consumable error = %v, want ErrInvalidRequest", err)
	}
	if err := a.RegisterConsumable("potion", ""); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank effect error = %v, want ErrInvalidRequest", err)
	}
	mustRegisterConsumable(t, a, "potion", "effect-1")
	if err := a.RegisterConsumable("potion", "effect-2"); !errors.Is(err, impl.ErrConsumableExists) {
		t.Fatalf("duplicate consumable error = %v, want ErrConsumableExists", err)
	}
}

func TestUseValidatesRequestAndUnitBudget(t *testing.T) {
	a := newConsumableArbiter(5, 10, 2)
	mustRegisterConsumable(t, a, "potion", "effect-1")
	if _, err := a.Use("", "potion", 1, 1); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank request error = %v, want ErrInvalidRequest", err)
	}
	if _, err := a.Use("request-1", "", 1, 1); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank consumable error = %v, want ErrInvalidRequest", err)
	}
	if _, err := a.Use("request-1", "potion-ghost", 1, 1); !errors.Is(err, impl.ErrConsumableNotFound) {
		t.Fatalf("unknown consumable error = %v, want ErrConsumableNotFound", err)
	}
	if _, err := a.Use("request-1", "potion", 0, 1); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero units error = %v, want ErrInvalidRequest", err)
	}
	if _, err := a.Use("request-1", "potion", 6, 1); !errors.Is(err, impl.ErrUnitBudget) {
		t.Fatalf("over unit budget error = %v, want ErrUnitBudget", err)
	}
	if stats := a.Stats(); stats != (impl.ConsumableStats{}) {
		t.Fatalf("Stats after rejected uses = %+v, want zero", stats)
	}
	if a.Stacks("effect-1") != 0 || a.CooldownUntil("potion") != 0 {
		t.Fatalf("stack/cooldown after rejected uses = %d/%d, want 0/0", a.Stacks("effect-1"), a.CooldownUntil("potion"))
	}
}

func TestSetFrameRejectsRegression(t *testing.T) {
	a := newConsumableArbiter(5, 10, 2)
	if err := a.SetFrame(-1); !errors.Is(err, impl.ErrInvalidFrame) {
		t.Fatalf("negative frame error = %v, want ErrInvalidFrame", err)
	}
	if err := a.SetFrame(3); err != nil {
		t.Fatalf("SetFrame(3) failed: %v", err)
	}
	if frame := a.Frame(); frame != 3 {
		t.Fatalf("Frame = %d, want 3", frame)
	}
	if err := a.SetFrame(3); err != nil {
		t.Fatalf("same frame failed: %v", err)
	}
	if err := a.SetFrame(2); !errors.Is(err, impl.ErrFrameRegression) {
		t.Fatalf("regressed frame error = %v, want ErrFrameRegression", err)
	}
	if frame := a.Frame(); frame != 3 {
		t.Fatalf("Frame after failed regression = %d, want 3", frame)
	}
}

func TestUseRejectsOutOfOrderSequence(t *testing.T) {
	a := newConsumableArbiter(5, 100, 0)
	mustRegisterConsumable(t, a, "potion", "effect-1")
	if err := a.SetFrame(1); err != nil {
		t.Fatalf("SetFrame(1) failed: %v", err)
	}
	mustUseConsumable(t, a, "request-1", "potion", 1, 5)
	if _, err := a.Use("request-2", "potion", 1, 5); !errors.Is(err, impl.ErrOrderViolation) {
		t.Fatalf("repeated sequence error = %v, want ErrOrderViolation", err)
	}
	if _, err := a.Use("request-3", "potion", 1, 4); !errors.Is(err, impl.ErrOrderViolation) {
		t.Fatalf("decreasing sequence error = %v, want ErrOrderViolation", err)
	}
	if _, found := a.Result("request-2"); found {
		t.Fatal("out-of-order request was recorded")
	}
	mustUseConsumable(t, a, "request-4", "potion", 1, 6)
	if err := a.SetFrame(2); err != nil {
		t.Fatalf("SetFrame(2) failed: %v", err)
	}
	mustUseConsumable(t, a, "request-5", "potion", 1, 1)
	if stats := a.Stats(); stats.Requests != 3 || stats.Applied != 3 {
		t.Fatalf("Stats = %+v, want three settled units", stats)
	}
}

func TestUseSettlesOneUnitAndAdvancesCooldown(t *testing.T) {
	a := newConsumableArbiter(5, 10, 3)
	mustRegisterConsumable(t, a, "potion", "effect-1")
	if err := a.SetFrame(5); err != nil {
		t.Fatalf("SetFrame(5) failed: %v", err)
	}
	result := mustUseConsumable(t, a, "request-1", "potion", 1, 1)
	if result.RequestID != "request-1" || result.ConsumableID != "potion" || result.EffectID != "effect-1" {
		t.Fatalf("result identity = %+v, want request-1/potion/effect-1", result)
	}
	if result.Requested != 1 || result.Applied != 1 || result.Returned != 0 || result.Refused != 0 || result.Interrupted {
		t.Fatalf("result counts = %+v, want one applied unit without interruption", result)
	}
	if len(result.Units) != 1 {
		t.Fatalf("unit records = %d, want 1", len(result.Units))
	}
	unit := result.Units[0]
	if unit.Index != 1 || unit.Outcome != impl.UnitApplied || unit.StacksAfter != 1 || unit.CooldownUntil != 8 {
		t.Fatalf("unit record = %+v, want index 1, applied, stacks 1, cooldown 8", unit)
	}
	if a.Stacks("effect-1") != 1 {
		t.Fatalf("Stacks = %d, want 1", a.Stacks("effect-1"))
	}
	if a.CooldownUntil("potion") != 8 {
		t.Fatalf("CooldownUntil = %d, want 8", a.CooldownUntil("potion"))
	}
	if stored, found := a.Result("request-1"); !found || stored.Applied != 1 {
		t.Fatalf("Result = %+v/%v, want the settled request", stored, found)
	}
}

func TestUseRejectsWhileCooling(t *testing.T) {
	a := newConsumableArbiter(5, 10, 3)
	mustRegisterConsumable(t, a, "potion", "effect-1")
	if err := a.SetFrame(5); err != nil {
		t.Fatalf("SetFrame(5) failed: %v", err)
	}
	mustUseConsumable(t, a, "request-1", "potion", 1, 1)
	if err := a.SetFrame(7); err != nil {
		t.Fatalf("SetFrame(7) failed: %v", err)
	}
	if _, err := a.Use("request-2", "potion", 1, 2); !errors.Is(err, impl.ErrCooling) {
		t.Fatalf("cooling use error = %v, want ErrCooling", err)
	}
	if _, found := a.Result("request-2"); found {
		t.Fatal("rejected cooling request was recorded")
	}
	if a.Stacks("effect-1") != 1 {
		t.Fatalf("Stacks after rejected cooling use = %d, want 1", a.Stacks("effect-1"))
	}
	if err := a.SetFrame(8); err != nil {
		t.Fatalf("SetFrame(8) failed: %v", err)
	}
	mustUseConsumable(t, a, "request-3", "potion", 1, 3)
	if a.Stacks("effect-1") != 2 || a.CooldownUntil("potion") != 11 {
		t.Fatalf("stack/cooldown after cooldown boundary = %d/%d, want 2/11", a.Stacks("effect-1"), a.CooldownUntil("potion"))
	}
}

func TestUseStopsAtEffectStackCap(t *testing.T) {
	a := newConsumableArbiter(5, 3, 2)
	mustRegisterConsumable(t, a, "potion", "effect-1")
	if err := a.SetFrame(10); err != nil {
		t.Fatalf("SetFrame(10) failed: %v", err)
	}
	result := mustUseConsumable(t, a, "request-1", "potion", 5, 1)
	if result.Requested != 5 || result.Applied != 3 || result.Returned != 2 || result.Refused != 0 {
		t.Fatalf("stack cap result = %+v, want 5 requested, 3 applied, 2 returned", result)
	}
	if !result.Interrupted {
		t.Fatal("stack cap use was not marked interrupted")
	}
	if len(result.Units) != 3 {
		t.Fatalf("unit records = %d, want 3", len(result.Units))
	}
	for i, unit := range result.Units {
		if unit.Index != i+1 || unit.Outcome != impl.UnitApplied {
			t.Fatalf("unit %d = %+v, want applied with increasing index", i, unit)
		}
	}
}

func TestUseReturnsAllRemainingUnitsAfterInterrupt(t *testing.T) {
	a := newConsumableArbiter(5, 1, 2)
	mustRegisterConsumable(t, a, "potion", "effect-1")
	if err := a.SetFrame(3); err != nil {
		t.Fatalf("SetFrame(3) failed: %v", err)
	}
	result := mustUseConsumable(t, a, "request-1", "potion", 4, 1)
	if result.Requested != 4 || result.Applied != 1 || result.Returned != 3 || result.Refused != 0 {
		t.Fatalf("interrupt result = %+v, want 4 requested, 1 applied, 3 returned", result)
	}
	if !result.Interrupted || len(result.Units) != 1 {
		t.Fatalf("interrupt flags = %+v, want interrupted with one unit record", result)
	}
}

func TestSetImmuneValidatesEffect(t *testing.T) {
	a := newConsumableArbiter(5, 10, 2)
	if err := a.SetImmune("", true); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank effect immunity error = %v, want ErrInvalidRequest", err)
	}
	if err := a.SetImmune("effect-1", true); err != nil {
		t.Fatalf("SetImmune(true) failed: %v", err)
	}
	if err := a.SetImmune("effect-1", false); err != nil {
		t.Fatalf("SetImmune(false) failed: %v", err)
	}
}

func TestUseReplayReturnsFirstResult(t *testing.T) {
	a := newConsumableArbiter(5, 10, 0)
	mustRegisterConsumable(t, a, "potion", "effect-1")
	if err := a.SetFrame(1); err != nil {
		t.Fatalf("SetFrame(1) failed: %v", err)
	}
	first := mustUseConsumable(t, a, "request-1", "potion", 1, 1)
	replay := mustUseConsumable(t, a, "request-1", "potion", 1, 2)
	if replay.Applied != first.Applied || replay.Requested != first.Requested || len(replay.Units) != len(first.Units) {
		t.Fatalf("replayed result = %+v, want the first result %+v", replay, first)
	}
	if a.Stacks("effect-1") != 1 {
		t.Fatalf("Stacks after replay = %d, want 1", a.Stacks("effect-1"))
	}
	stats := a.Stats()
	if stats.Requests != 1 || stats.Applied != 1 || stats.Replays != 1 {
		t.Fatalf("Stats after replay = %+v, want one request, one unit and one replay", stats)
	}
}

func TestUseRejectsRequestConflict(t *testing.T) {
	a := newConsumableArbiter(5, 10, 0)
	mustRegisterConsumable(t, a, "potion", "effect-1")
	mustRegisterConsumable(t, a, "potion-2", "effect-2")
	if err := a.SetFrame(1); err != nil {
		t.Fatalf("SetFrame(1) failed: %v", err)
	}
	mustUseConsumable(t, a, "request-1", "potion", 1, 1)
	if _, err := a.Use("request-1", "potion", 2, 2); !errors.Is(err, impl.ErrRequestConflict) {
		t.Fatalf("count conflict error = %v, want ErrRequestConflict", err)
	}
	if _, err := a.Use("request-1", "potion-2", 1, 3); !errors.Is(err, impl.ErrRequestConflict) {
		t.Fatalf("consumable conflict error = %v, want ErrRequestConflict", err)
	}
	if a.Stacks("effect-1") != 1 || a.Stacks("effect-2") != 0 {
		t.Fatalf("stacks after conflict = %d/%d, want 1/0", a.Stacks("effect-1"), a.Stacks("effect-2"))
	}
	if stats := a.Stats(); stats.Requests != 1 || stats.Applied != 1 {
		t.Fatalf("Stats after conflicts = %+v, want one settled request", stats)
	}
}

func TestResultLooksUpSettledRequest(t *testing.T) {
	a := newConsumableArbiter(5, 10, 0)
	mustRegisterConsumable(t, a, "potion", "effect-1")
	if err := a.SetFrame(1); err != nil {
		t.Fatalf("SetFrame(1) failed: %v", err)
	}
	mustUseConsumable(t, a, "request-1", "potion", 2, 1)
	stored, found := a.Result("request-1")
	if !found || stored.RequestID != "request-1" || stored.ConsumableID != "potion" || stored.Applied != 2 {
		t.Fatalf("Result = %+v/%v, want request-1 with two applied units", stored, found)
	}
	if _, found := a.Result("request-ghost"); found {
		t.Fatal("Result reported an unknown request")
	}
}

func TestSnapshotRestorePreservesCooldownAndRequests(t *testing.T) {
	a := newConsumableArbiter(5, 10, 2)
	mustRegisterConsumable(t, a, "potion", "effect-1")
	if err := a.SetFrame(5); err != nil {
		t.Fatalf("SetFrame(5) failed: %v", err)
	}
	mustUseConsumable(t, a, "request-1", "potion", 2, 1)
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newConsumableArbiter(1, 1, 1)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != a.Config() {
		t.Fatalf("restored Config = %+v, want %+v", restored.Config(), a.Config())
	}
	if restored.Frame() != 5 {
		t.Fatalf("restored Frame = %d, want 5", restored.Frame())
	}
	if restored.Stacks("effect-1") != 2 || restored.CooldownUntil("potion") != 9 {
		t.Fatalf("restored stack/cooldown = %d/%d, want 2/9", restored.Stacks("effect-1"), restored.CooldownUntil("potion"))
	}
	stored, found := restored.Result("request-1")
	if !found || stored.Applied != 2 {
		t.Fatalf("restored Result = %+v/%v, want two applied units", stored, found)
	}
	replay := mustUseConsumable(t, restored, "request-1", "potion", 2, 2)
	if replay.Applied != 2 {
		t.Fatalf("replay after restore = %+v, want two applied units", replay)
	}
	if err := restored.SetFrame(9); err != nil {
		t.Fatalf("SetFrame(9) failed: %v", err)
	}
	mustUseConsumable(t, restored, "request-2", "potion", 1, 1)
	if restored.Stacks("effect-1") != 3 || restored.CooldownUntil("potion") != 11 {
		t.Fatalf("stack/cooldown after restore use = %d/%d, want 3/11", restored.Stacks("effect-1"), restored.CooldownUntil("potion"))
	}
}

func TestRestoreRejectsMalformedAndKeepsState(t *testing.T) {
	a := newConsumableArbiter(5, 10, 3)
	mustRegisterConsumable(t, a, "potion", "effect-1")
	if err := a.SetFrame(5); err != nil {
		t.Fatalf("SetFrame(5) failed: %v", err)
	}
	mustUseConsumable(t, a, "request-1", "potion", 1, 1)
	if err := a.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if err := a.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("garbage restore error = %v, want ErrBadSnapshot", err)
	}
	if a.Frame() != 5 || a.Stacks("effect-1") != 1 || a.CooldownUntil("potion") != 8 {
		t.Fatalf("state after failed restore = %d/%d/%d, want frame 5, stacks 1, cooldown 8", a.Frame(), a.Stacks("effect-1"), a.CooldownUntil("potion"))
	}
	if _, found := a.Result("request-1"); !found {
		t.Fatal("settled request disappeared after failed restore")
	}
}

func TestStatsCountsUnitsAndReplays(t *testing.T) {
	a := newConsumableArbiter(5, 10, 0)
	mustRegisterConsumable(t, a, "potion", "effect-1")
	mustRegisterConsumable(t, a, "potion-2", "effect-1")
	mustRegisterConsumable(t, a, "potion-3", "effect-1")
	if err := a.SetFrame(1); err != nil {
		t.Fatalf("SetFrame(1) failed: %v", err)
	}
	mustUseConsumable(t, a, "request-1", "potion", 2, 1)
	mustUseConsumable(t, a, "request-2", "potion-2", 1, 2)
	mustUseConsumable(t, a, "request-3", "potion-3", 5, 3)
	mustUseConsumable(t, a, "request-2", "potion-2", 1, 4)
	stats := a.Stats()
	if stats.Requests != 3 || stats.Applied != 8 || stats.Returned != 0 || stats.Refused != 0 || stats.Replays != 1 || stats.Stacks != 8 {
		t.Fatalf("Stats = %+v, want 3 requests, 8 applied, 1 replay and 8 stacks", stats)
	}
}
