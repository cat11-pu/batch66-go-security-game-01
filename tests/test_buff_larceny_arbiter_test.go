package task

import (
	"errors"
	"testing"

	impl "gsb/batch66-go-game-dev-02"
)

var larcenyCfg = impl.LarcenyConfig{
	MaxTransfersPerRequest: 2,
	MinInheritFrames:       5,
	CooldownFrames:         6,
	SkillCharges:           4,
	MaxStacksPerBuff:       3,
}

func newArbiter(cfg impl.LarcenyConfig) *impl.BuffLarcenyArbiter {
	return impl.NewBuffLarcenyArbiter(cfg)
}

func mustAdvanceArbiter(t *testing.T, a *impl.BuffLarcenyArbiter, frame int) {
	t.Helper()
	if err := a.AdvanceTo(frame); err != nil {
		t.Fatalf("AdvanceTo(%d) failed: %v", frame, err)
	}
}

func mustAddBuff(t *testing.T, a *impl.BuffLarcenyArbiter, ownerID string, spec impl.BuffSpec) impl.BuffInstance {
	t.Helper()
	instance, err := a.AddBuff(ownerID, spec)
	if err != nil {
		t.Fatalf("AddBuff(%q, %+v) failed: %v", ownerID, spec, err)
	}
	return instance
}

func mustSteal(t *testing.T, a *impl.BuffLarcenyArbiter, req impl.StealRequest) impl.StealResult {
	t.Helper()
	result, err := a.Steal(req)
	if err != nil {
		t.Fatalf("Steal(%+v) failed: %v", req, err)
	}
	return result
}

func TestAddBuffAndLookup(t *testing.T) {
	a := newArbiter(larcenyCfg)
	cfg := a.Config()
	if cfg.SkillCharges != 4 || cfg.MaxTransfersPerRequest != 2 || cfg.MaxStacksPerBuff != 3 {
		t.Fatalf("Config() = %+v, want the configured bounds", cfg)
	}
	instance := mustAddBuff(t, a, "target", impl.BuffSpec{
		Key:            "might",
		Category:       impl.BuffStealable,
		SourceID:       "target",
		DurationFrames: 10,
		Stacks:         1,
	})
	if instance.InstanceID == "" || instance.Key != "might" || instance.OwnerID != "target" {
		t.Fatalf("instance = %+v, want a keyed might buff owned by target", instance)
	}
	if instance.SourceID != "target" || instance.RemainingFrames != 10 || instance.ExpiresAt != 10 || instance.Stacks != 1 {
		t.Fatalf("instance metadata = %+v, want source target, ten frames and one stack", instance)
	}
	found, ok := a.BuffOn("target", "might")
	if !ok || found.InstanceID != instance.InstanceID {
		t.Fatalf("BuffOn = %+v/%v, want the registered instance", found, ok)
	}
	if buffs := a.BuffsOf("target"); len(buffs) != 1 || buffs[0].Key != "might" {
		t.Fatalf("BuffsOf = %+v, want one might buff", buffs)
	}
}

func TestAddBuffValidatesAndMergesDuplicate(t *testing.T) {
	a := newArbiter(larcenyCfg)
	if _, err := a.AddBuff("target", impl.BuffSpec{Key: " ", Category: impl.BuffStealable, SourceID: "target", DurationFrames: 5, Stacks: 1}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank key error = %v, want ErrInvalidRequest", err)
	}
	if _, err := a.AddBuff("target", impl.BuffSpec{Key: "might", Category: impl.BuffStealable, SourceID: "target", DurationFrames: 0, Stacks: 1}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero duration error = %v, want ErrInvalidRequest", err)
	}
	spec := impl.BuffSpec{Key: "might", Category: impl.BuffStealable, SourceID: "target", DurationFrames: 10, Stacks: 1}
	mustAddBuff(t, a, "target", spec)
	merged := mustAddBuff(t, a, "target", spec)
	if merged.Stacks != 2 {
		t.Fatalf("merged stacks = %d, want 2", merged.Stacks)
	}
	if buffs := a.BuffsOf("target"); len(buffs) != 1 || buffs[0].Stacks != 2 {
		t.Fatalf("BuffsOf after duplicate = %+v, want one two-stack instance", buffs)
	}
}

func TestStealTransfersOwnershipAndRemainingFrames(t *testing.T) {
	a := newArbiter(larcenyCfg)
	mustAddBuff(t, a, "target", impl.BuffSpec{Key: "might", Category: impl.BuffStealable, SourceID: "target", DurationFrames: 10, Stacks: 1})
	mustAdvanceArbiter(t, a, 3)
	result := mustSteal(t, a, impl.StealRequest{
		RequestID: "steal-1",
		StealerID: "thief",
		TargetID:  "target",
		BuffKey:   "might",
		Frame:     3,
		Distance:  2,
	})
	if len(result.Transferred) != 1 || result.ChargeLeft != 3 {
		t.Fatalf("result = %+v, want one transfer and three charges left", result)
	}
	moved := result.Transferred[0]
	if moved.OwnerID != "thief" || moved.SourceID != "thief" {
		t.Fatalf("moved ownership = %+v, want owner and source thief", moved)
	}
	if moved.RemainingFrames != 7 || moved.ExpiresAt != 10 || moved.Stacks != 1 {
		t.Fatalf("moved timing = %+v, want seven frames left and expiry 10", moved)
	}
	if _, ok := a.BuffOn("target", "might"); ok {
		t.Fatal("target still owns the stolen buff")
	}
	stolen, ok := a.BuffOn("thief", "might")
	if !ok || stolen.RemainingFrames != 7 {
		t.Fatalf("thief buff = %+v/%v, want seven remaining frames", stolen, ok)
	}
}

func TestStolenBuffExpiresAtInheritedFrame(t *testing.T) {
	a := newArbiter(larcenyCfg)
	mustAddBuff(t, a, "target", impl.BuffSpec{Key: "might", Category: impl.BuffStealable, SourceID: "target", DurationFrames: 10, Stacks: 1})
	mustAdvanceArbiter(t, a, 4)
	mustSteal(t, a, impl.StealRequest{RequestID: "steal-1", StealerID: "thief", TargetID: "target", BuffKey: "might", Frame: 4, Distance: 1})
	if _, ok := a.BuffOn("thief", "might"); !ok {
		t.Fatal("stolen buff missing before its inherited expiry")
	}
	mustAdvanceArbiter(t, a, 10)
	if _, ok := a.BuffOn("thief", "might"); ok {
		t.Fatal("stolen buff survived its inherited expiry frame")
	}
	if stats := a.Stats(); stats.Expired != 1 || stats.Instances != 0 {
		t.Fatalf("stats after inherited expiry = %+v, want one expired and no live instances", stats)
	}
}

func TestDuplicateStealRequestAdjudicatedOnce(t *testing.T) {
	a := newArbiter(larcenyCfg)
	mustAddBuff(t, a, "target", impl.BuffSpec{Key: "might", Category: impl.BuffStealable, SourceID: "target", DurationFrames: 10, Stacks: 1})
	req := impl.StealRequest{RequestID: "steal-1", StealerID: "thief", TargetID: "target", BuffKey: "might", Frame: 0, Distance: 1}
	mustSteal(t, a, req)
	if _, err := a.Steal(req); !errors.Is(err, impl.ErrDuplicateRequest) {
		t.Fatalf("duplicate steal error = %v, want ErrDuplicateRequest", err)
	}
	if got := a.Charges("thief"); got != 3 {
		t.Fatalf("charges after duplicate = %d, want 3", got)
	}
}

func TestCooldownBlocksSteal(t *testing.T) {
	a := newArbiter(larcenyCfg)
	mustAddBuff(t, a, "target", impl.BuffSpec{Key: "might", Category: impl.BuffStealable, SourceID: "target", DurationFrames: 10, Stacks: 1})
	mustAddBuff(t, a, "target", impl.BuffSpec{Key: "guard", Category: impl.BuffStealable, SourceID: "target", DurationFrames: 20, Stacks: 1})
	mustSteal(t, a, impl.StealRequest{RequestID: "steal-1", StealerID: "thief", TargetID: "target", BuffKey: "might", Frame: 0, Distance: 1})
	mustAdvanceArbiter(t, a, 5)
	if _, err := a.Steal(impl.StealRequest{RequestID: "steal-2", StealerID: "thief", TargetID: "target", BuffKey: "guard", Frame: 5, Distance: 1}); !errors.Is(err, impl.ErrCooldown) {
		t.Fatalf("steal during cooldown error = %v, want ErrCooldown", err)
	}
	if got := a.Charges("thief"); got != 3 {
		t.Fatalf("charges during cooldown = %d, want 3", got)
	}
	mustAdvanceArbiter(t, a, 6)
	mustSteal(t, a, impl.StealRequest{RequestID: "steal-3", StealerID: "thief", TargetID: "target", BuffKey: "guard", Frame: 6, Distance: 1})
	if got := a.Charges("thief"); got != 2 {
		t.Fatalf("charges after cooldown ended = %d, want 2", got)
	}
}

func TestStealRequiresCharges(t *testing.T) {
	cfg := larcenyCfg
	cfg.SkillCharges = 1
	a := newArbiter(cfg)
	mustAddBuff(t, a, "target", impl.BuffSpec{Key: "might", Category: impl.BuffStealable, SourceID: "target", DurationFrames: 10, Stacks: 1})
	mustSteal(t, a, impl.StealRequest{RequestID: "steal-1", StealerID: "thief", TargetID: "target", BuffKey: "might", Frame: 0, Distance: 1})
	mustAddBuff(t, a, "target", impl.BuffSpec{Key: "guard", Category: impl.BuffStealable, SourceID: "target", DurationFrames: 10, Stacks: 1})
	if _, err := a.Steal(impl.StealRequest{RequestID: "steal-2", StealerID: "thief", TargetID: "target", BuffKey: "guard", Frame: 0, Distance: 1}); !errors.Is(err, impl.ErrNoCharges) {
		t.Fatalf("steal without charges error = %v, want ErrNoCharges", err)
	}
	if _, ok := a.BuffOn("target", "guard"); !ok {
		t.Fatal("charge rejection still moved the buff")
	}
	if got := a.Charges("thief"); got != 0 {
		t.Fatalf("charges after rejection = %d, want 0", got)
	}
}

func TestImmuneTargetRejectsWholeRequest(t *testing.T) {
	a := newArbiter(larcenyCfg)
	mustAddBuff(t, a, "target", impl.BuffSpec{Key: "might", Category: impl.BuffStealable, SourceID: "target", DurationFrames: 10, Stacks: 1})
	if err := a.SetImmune("target", true); err != nil {
		t.Fatalf("SetImmune failed: %v", err)
	}
	if !a.Immune("target") {
		t.Fatal("Immune(target) = false after SetImmune(true)")
	}
	if _, err := a.Steal(impl.StealRequest{RequestID: "steal-1", StealerID: "thief", TargetID: "target", BuffKey: "might", Frame: 0, Distance: 1}); !errors.Is(err, impl.ErrStealImmune) {
		t.Fatalf("immune steal error = %v, want ErrStealImmune", err)
	}
	if _, ok := a.BuffOn("target", "might"); !ok {
		t.Fatal("immune target lost the buff")
	}
	if _, ok := a.BuffOn("thief", "might"); ok {
		t.Fatal("immune rejection still granted the buff")
	}
	if got := a.Charges("thief"); got != 4 {
		t.Fatalf("charges after immune rejection = %d, want 4", got)
	}
}

func TestAnchoredBuffIsNotStealable(t *testing.T) {
	a := newArbiter(larcenyCfg)
	mustAddBuff(t, a, "target", impl.BuffSpec{Key: "ward", Category: impl.BuffAnchored, SourceID: "target", DurationFrames: 10, Stacks: 1})
	result := mustSteal(t, a, impl.StealRequest{RequestID: "steal-1", StealerID: "thief", TargetID: "target", BuffKey: "ward", Frame: 0, Distance: 1})
	if len(result.Transferred) != 0 || len(result.ExpiredImmediately) != 0 {
		t.Fatalf("anchored steal result = %+v, want no transfer", result)
	}
	if _, ok := a.BuffOn("target", "ward"); !ok {
		t.Fatal("anchored buff left its holder")
	}
	if got := a.Charges("thief"); got != 3 {
		t.Fatalf("charges after anchored request = %d, want 3", got)
	}
}

func TestStealAllHonoursTransferLimitAndOrder(t *testing.T) {
	a := newArbiter(larcenyCfg)
	mustAddBuff(t, a, "target", impl.BuffSpec{Key: "key-a", Category: impl.BuffStealable, SourceID: "target", DurationFrames: 8, Stacks: 1})
	mustAddBuff(t, a, "target", impl.BuffSpec{Key: "key-b", Category: impl.BuffStealable, SourceID: "target", DurationFrames: 3, Stacks: 1})
	mustAddBuff(t, a, "target", impl.BuffSpec{Key: "key-c", Category: impl.BuffStealable, SourceID: "target", DurationFrames: 5, Stacks: 1})
	result := mustSteal(t, a, impl.StealRequest{RequestID: "steal-1", StealerID: "thief", TargetID: "target", Frame: 0, Distance: 1})
	if len(result.Transferred) != 2 {
		t.Fatalf("transferred %d buffs, want 2", len(result.Transferred))
	}
	if result.Transferred[0].Key != "key-b" || result.Transferred[1].Key != "key-c" {
		t.Fatalf("transfer order = %q/%q, want key-b then key-c", result.Transferred[0].Key, result.Transferred[1].Key)
	}
	if _, ok := a.BuffOn("target", "key-a"); !ok {
		t.Fatal("transfer limit should leave key-a on the target")
	}
	if buffs := a.BuffsOf("thief"); len(buffs) != 2 {
		t.Fatalf("thief buffs = %+v, want two transferred instances", buffs)
	}
}

func TestStealBatchOrdersByDistanceThenTarget(t *testing.T) {
	cfg := larcenyCfg
	cfg.CooldownFrames = 0
	a := newArbiter(cfg)
	mustAddBuff(t, a, "far", impl.BuffSpec{Key: "might", Category: impl.BuffStealable, SourceID: "far", DurationFrames: 10, Stacks: 1})
	mustAddBuff(t, a, "near", impl.BuffSpec{Key: "might", Category: impl.BuffStealable, SourceID: "near", DurationFrames: 10, Stacks: 1})
	outcomes, err := a.StealBatch([]impl.StealRequest{
		{RequestID: "steal-far", StealerID: "thief", TargetID: "far", Frame: 0, Distance: 9},
		{RequestID: "steal-near", StealerID: "thief", TargetID: "near", Frame: 0, Distance: 2},
	})
	if err != nil {
		t.Fatalf("StealBatch failed: %v", err)
	}
	if len(outcomes) != 2 {
		t.Fatalf("outcomes = %d, want 2", len(outcomes))
	}
	if outcomes[0].TargetID != "near" || outcomes[1].TargetID != "far" {
		t.Fatalf("batch order = %q/%q, want near then far", outcomes[0].TargetID, outcomes[1].TargetID)
	}
	for _, outcome := range outcomes {
		if outcome.Err != nil || len(outcome.Result.Transferred) != 1 {
			t.Fatalf("batch outcome = %+v, want one transfer and no error", outcome)
		}
	}
	if got := a.Charges("thief"); got != 2 {
		t.Fatalf("charges after batch = %d, want 2", got)
	}
}

func TestStealMergesSameKeyAndSource(t *testing.T) {
	a := newArbiter(larcenyCfg)
	mustAddBuff(t, a, "thief", impl.BuffSpec{Key: "haste", Category: impl.BuffStealable, SourceID: "thief", DurationFrames: 20, Stacks: 1})
	mustAddBuff(t, a, "target", impl.BuffSpec{Key: "haste", Category: impl.BuffStealable, SourceID: "target", DurationFrames: 10, Stacks: 1})
	mustAdvanceArbiter(t, a, 2)
	result := mustSteal(t, a, impl.StealRequest{RequestID: "steal-1", StealerID: "thief", TargetID: "target", BuffKey: "haste", Frame: 2, Distance: 1})
	if len(result.Merged) != 1 || len(result.Transferred) != 0 {
		t.Fatalf("merge result = %+v, want one merged and no new instance", result)
	}
	buffs := a.BuffsOf("thief")
	if len(buffs) != 1 || buffs[0].Key != "haste" || buffs[0].Stacks != 2 {
		t.Fatalf("thief buffs after merge = %+v, want one two-stack haste", buffs)
	}
	if _, ok := a.BuffOn("target", "haste"); ok {
		t.Fatal("target still owns the merged buff")
	}
}

func TestStealValidatesRequestAndFrames(t *testing.T) {
	a := newArbiter(larcenyCfg)
	if _, err := a.AddBuff(" ", impl.BuffSpec{Key: "might", Category: impl.BuffStealable, SourceID: "target", DurationFrames: 5, Stacks: 1}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank owner error = %v, want ErrInvalidRequest", err)
	}
	if _, err := a.Steal(impl.StealRequest{RequestID: " ", StealerID: "thief", TargetID: "target", Frame: 0}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank request error = %v, want ErrInvalidRequest", err)
	}
	if _, err := a.Steal(impl.StealRequest{RequestID: "steal-1", StealerID: "thief", TargetID: "target", Frame: 0, Distance: -1}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative distance error = %v, want ErrInvalidRequest", err)
	}
	mustAdvanceArbiter(t, a, 5)
	if err := a.AdvanceTo(4); !errors.Is(err, impl.ErrFrameRegression) {
		t.Fatalf("backward advance error = %v, want ErrFrameRegression", err)
	}
}

func TestSnapshotRestoreKeepsLarcenyState(t *testing.T) {
	a := newArbiter(larcenyCfg)
	mustAddBuff(t, a, "target", impl.BuffSpec{Key: "might", Category: impl.BuffStealable, SourceID: "target", DurationFrames: 10, Stacks: 1})
	mustAddBuff(t, a, "target", impl.BuffSpec{Key: "guard", Category: impl.BuffStealable, SourceID: "target", DurationFrames: 20, Stacks: 1})
	mustSteal(t, a, impl.StealRequest{RequestID: "steal-1", StealerID: "thief", TargetID: "target", BuffKey: "might", Frame: 0, Distance: 1})
	mustAdvanceArbiter(t, a, 3)
	data, err := a.Snapshot()
	if err != nil || len(data) == 0 {
		t.Fatalf("Snapshot = %d bytes/%v, want data", len(data), err)
	}
	restored := newArbiter(larcenyCfg)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Frame() != 3 || restored.Charges("thief") != 3 {
		t.Fatalf("restored frame/charges = %d/%d, want 3/3", restored.Frame(), restored.Charges("thief"))
	}
	buff, ok := restored.BuffOn("thief", "might")
	if !ok || buff.RemainingFrames != 7 {
		t.Fatalf("restored buff = %+v/%v, want seven remaining frames", buff, ok)
	}
	if _, err := restored.Steal(impl.StealRequest{RequestID: "steal-1", StealerID: "thief", TargetID: "target", BuffKey: "guard", Frame: 3, Distance: 1}); !errors.Is(err, impl.ErrDuplicateRequest) {
		t.Fatalf("duplicate after restore error = %v, want ErrDuplicateRequest", err)
	}
	mustAdvanceArbiter(t, restored, 5)
	if _, err := restored.Steal(impl.StealRequest{RequestID: "steal-2", StealerID: "thief", TargetID: "target", BuffKey: "guard", Frame: 5, Distance: 1}); !errors.Is(err, impl.ErrCooldown) {
		t.Fatalf("cooldown after restore error = %v, want ErrCooldown", err)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	a := newArbiter(larcenyCfg)
	mustAddBuff(t, a, "target", impl.BuffSpec{Key: "might", Category: impl.BuffStealable, SourceID: "target", DurationFrames: 10, Stacks: 1})
	mustSteal(t, a, impl.StealRequest{RequestID: "steal-1", StealerID: "thief", TargetID: "target", BuffKey: "might", Frame: 0, Distance: 1})
	if err := a.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := a.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if _, ok := a.BuffOn("thief", "might"); !ok {
		t.Fatal("bad restore dropped the live buff")
	}
	if got := a.Charges("thief"); got != 3 {
		t.Fatalf("charges after bad restore = %d, want 3", got)
	}
}
