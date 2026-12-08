package task

import (
	"errors"
	"testing"

	impl "gsb/batch66-go-game-dev-02"
)

func TestAgedBuffBelowMinInheritExpiresImmediately(t *testing.T) {
	a := newArbiter(larcenyCfg)
	mustAddBuff(t, a, "target", impl.BuffSpec{
		Key: "short", Category: impl.BuffStealable, SourceID: "target", DurationFrames: 10, Stacks: 1,
	})
	mustAdvanceArbiter(t, a, 8)
	result := mustSteal(t, a, impl.StealRequest{
		RequestID: "short-1", StealerID: "thief", TargetID: "target", BuffKey: "short", Frame: 8, Distance: 1,
	})
	if len(result.ExpiredImmediately) != 1 || len(result.Transferred) != 0 {
		t.Fatalf("result = %+v, want one immediate expiry and no live transfer", result)
	}
	if _, ok := a.BuffOn("target", "short"); ok {
		t.Fatal("immediately expired buff remained on target")
	}
	if _, ok := a.BuffOn("thief", "short"); ok {
		t.Fatal("immediately expired buff was attached to thief")
	}
	stats := a.Stats()
	if stats.Steals != 1 || stats.Expired != 1 || stats.Instances != 0 {
		t.Fatalf("stats = %+v, want one successful steal, one expiry and no live instances", stats)
	}
}

func TestMergeKeepsOriginalExpiryAndStackCap(t *testing.T) {
	a := newArbiter(larcenyCfg)
	mustAddBuff(t, a, "thief", impl.BuffSpec{
		Key: "haste", Category: impl.BuffStealable, SourceID: "thief", DurationFrames: 20, Stacks: 1,
	})
	mustAddBuff(t, a, "target", impl.BuffSpec{
		Key: "haste", Category: impl.BuffStealable, SourceID: "target", DurationFrames: 10, Stacks: 1,
	})
	mustAdvanceArbiter(t, a, 2)
	result := mustSteal(t, a, impl.StealRequest{
		RequestID: "merge-1", StealerID: "thief", TargetID: "target", BuffKey: "haste", Frame: 2, Distance: 1,
	})
	if len(result.Merged) != 1 || len(result.Transferred) != 0 {
		t.Fatalf("result = %+v, want one merge", result)
	}
	merged, ok := a.BuffOn("thief", "haste")
	if !ok || merged.Stacks != 2 || merged.ExpiresAt != 20 || merged.RemainingFrames != 18 {
		t.Fatalf("merged buff = %+v/%v, want two stacks and the original expiry", merged, ok)
	}

	mustAddBuff(t, a, "thief", impl.BuffSpec{
		Key: "haste", Category: impl.BuffStealable, SourceID: "thief", DurationFrames: 30, Stacks: 2,
	})
	refreshed, _ := a.BuffOn("thief", "haste")
	if refreshed.Stacks != larcenyCfg.MaxStacksPerBuff || refreshed.ExpiresAt != 20 || refreshed.RemainingFrames != 18 {
		t.Fatalf("merge refresh = %+v, want capped stacks without an expiry refresh", refreshed)
	}
}

func TestImmuneTargetStillExpiresNaturally(t *testing.T) {
	a := newArbiter(larcenyCfg)
	mustAddBuff(t, a, "target", impl.BuffSpec{
		Key: "guard", Category: impl.BuffStealable, SourceID: "target", DurationFrames: 5, Stacks: 1,
	})
	if err := a.SetImmune("target", true); err != nil {
		t.Fatalf("SetImmune failed: %v", err)
	}
	mustAdvanceArbiter(t, a, 5)
	if _, ok := a.BuffOn("target", "guard"); ok {
		t.Fatal("immune target's timed buff did not expire")
	}
	if stats := a.Stats(); stats.Expired != 1 || stats.Instances != 0 {
		t.Fatalf("stats after immune expiry = %+v, want one expired instance", stats)
	}
}

func TestBatchContinuesAfterImmuneRejection(t *testing.T) {
	cfg := larcenyCfg
	cfg.CooldownFrames = 0
	a := newArbiter(cfg)
	mustAddBuff(t, a, "near", impl.BuffSpec{
		Key: "might", Category: impl.BuffStealable, SourceID: "near", DurationFrames: 10, Stacks: 1,
	})
	mustAddBuff(t, a, "far", impl.BuffSpec{
		Key: "might", Category: impl.BuffStealable, SourceID: "far", DurationFrames: 10, Stacks: 1,
	})
	if err := a.SetImmune("near", true); err != nil {
		t.Fatalf("SetImmune failed: %v", err)
	}
	outcomes, err := a.StealBatch([]impl.StealRequest{
		{RequestID: "far-1", StealerID: "thief", TargetID: "far", Frame: 0, Distance: 5},
		{RequestID: "near-1", StealerID: "thief", TargetID: "near", Frame: 0, Distance: 1},
	})
	if err != nil {
		t.Fatalf("StealBatch failed: %v", err)
	}
	if outcomes[0].TargetID != "near" || outcomes[1].TargetID != "far" {
		t.Fatalf("batch order = %q/%q, want near then far", outcomes[0].TargetID, outcomes[1].TargetID)
	}
	if !errors.Is(outcomes[0].Err, impl.ErrStealImmune) {
		t.Fatalf("near outcome error = %v, want ErrStealImmune", outcomes[0].Err)
	}
	if outcomes[1].Err != nil || len(outcomes[1].Result.Transferred) != 1 {
		t.Fatalf("far outcome = %+v, want one transfer", outcomes[1])
	}
	if _, ok := a.BuffOn("near", "might"); !ok {
		t.Fatal("immune target lost its buff in a batch")
	}
	if got := a.Charges("thief"); got != 3 {
		t.Fatalf("charges after partial batch = %d, want 3", got)
	}
}

func TestBatchRejectsMixedFramesWithoutChangingOwnership(t *testing.T) {
	a := newArbiter(larcenyCfg)
	mustAddBuff(t, a, "target", impl.BuffSpec{
		Key: "might", Category: impl.BuffStealable, SourceID: "target", DurationFrames: 10, Stacks: 1,
	})
	outcomes, err := a.StealBatch([]impl.StealRequest{
		{RequestID: "one", StealerID: "thief", TargetID: "target", Frame: 0, Distance: 1},
		{RequestID: "two", StealerID: "thief", TargetID: "target", Frame: 1, Distance: 2},
	})
	if !errors.Is(err, impl.ErrInvalidRequest) || outcomes != nil {
		t.Fatalf("mixed-frame batch = %+v/%v, want ErrInvalidRequest", outcomes, err)
	}
	if _, ok := a.BuffOn("target", "might"); !ok {
		t.Fatal("mixed-frame batch moved the buff")
	}
	if got := a.Charges("thief"); got != larcenyCfg.SkillCharges {
		t.Fatalf("charges after mixed-frame batch = %d, want %d", got, larcenyCfg.SkillCharges)
	}
}
