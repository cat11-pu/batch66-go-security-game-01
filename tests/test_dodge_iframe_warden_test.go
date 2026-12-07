package task

import (
	"errors"
	"testing"

	impl "gsb/batch66-go-game-dev-01"
)

var dodgeCfg = impl.DodgeConfig{
	MaxHealth:        100,
	MaxStamina:       60,
	StaminaFloor:     0,
	BaseCost:         10,
	ChainCostStep:    4,
	BaseIframeFrames: 12,
	ChainIframeStep:  3,
	MinIframeFrames:  6,
	MaxChain:         4,
	RecoveryFrames:   6,
	ResetFrames:      200,
}

func newWarden(cfg impl.DodgeConfig) *impl.DodgeIframeWarden {
	return impl.NewDodgeIframeWarden(cfg)
}

func mustAdvance(t *testing.T, w *impl.DodgeIframeWarden, frame int) {
	t.Helper()
	if err := w.AdvanceTo(frame); err != nil {
		t.Fatalf("AdvanceTo(%d) failed: %v", frame, err)
	}
}

func mustRoll(t *testing.T, w *impl.DodgeIframeWarden, requestID string, frame int) impl.RollResult {
	t.Helper()
	result, err := w.BeginRoll(impl.RollRequest{RequestID: requestID, Frame: frame})
	if err != nil {
		t.Fatalf("BeginRoll(%q, %d) failed: %v", requestID, frame, err)
	}
	return result
}

func TestWardenConfigAndInitialState(t *testing.T) {
	w := newWarden(dodgeCfg)
	if got := w.Config(); got.MaxStamina != 60 || got.BaseIframeFrames != 12 || got.MaxChain != 4 {
		t.Fatalf("Config() = %+v, want the configured bounds", got)
	}
	if w.Frame() != 0 || w.Health() != 100 || w.Stamina() != 60 || w.ChainCount() != 0 {
		t.Fatalf("initial frame/health/stamina/chain = %d/%d/%d/%d, want 0/100/60/0",
			w.Frame(), w.Health(), w.Stamina(), w.ChainCount())
	}
	if w.State() != impl.RollIdle || w.Controlled() {
		t.Fatalf("initial state = %v controlled=%v, want idle and not controlled", w.State(), w.Controlled())
	}
	if _, ok := w.CurrentIframe(); ok {
		t.Fatal("new warden reports an open iframe window")
	}
	if err := w.AdvanceTo(0); err != nil {
		t.Fatalf("AdvanceTo(0) on a fresh warden failed: %v", err)
	}
}

func TestBeginRollDeductsStaminaAndOpensWindow(t *testing.T) {
	w := newWarden(dodgeCfg)
	result := mustRoll(t, w, "roll-1", 0)
	if result.Cost != 10 || result.Stamina != 50 || result.ChainCount != 1 {
		t.Fatalf("result = %+v, want cost 10, stamina 50 and chain 1", result)
	}
	if result.Iframe.StartFrame != 0 || result.Iframe.EndFrame != 12 || result.Iframe.Frames != 12 {
		t.Fatalf("iframe = %+v, want [0,12) of 12 frames", result.Iframe)
	}
	if w.Stamina() != 50 || w.ChainCount() != 1 || w.State() != impl.RollIframe {
		t.Fatalf("state after roll = stamina %d chain %d state %v", w.Stamina(), w.ChainCount(), w.State())
	}
	window, ok := w.CurrentIframe()
	if !ok || window != result.Iframe {
		t.Fatalf("CurrentIframe = %+v/%v, want %+v", window, ok, result.Iframe)
	}
}

func TestConsecutiveRollsRaiseCostAndShortenWindow(t *testing.T) {
	w := newWarden(dodgeCfg)
	first := mustRoll(t, w, "roll-1", 0)
	mustAdvance(t, w, 18)
	if w.State() != impl.RollIdle {
		t.Fatalf("state at frame 18 = %v, want idle", w.State())
	}
	second := mustRoll(t, w, "roll-2", 18)
	if second.Cost != 14 || second.ChainCount != 2 {
		t.Fatalf("second result = %+v, want cost 14 and chain 2", second)
	}
	if second.Iframe.Frames != first.Iframe.Frames-3 {
		t.Fatalf("second iframe length = %d, want %d", second.Iframe.Frames, first.Iframe.Frames-3)
	}
	if w.Stamina() != 36 {
		t.Fatalf("stamina = %d, want 36", w.Stamina())
	}
}

func TestIframeLengthHonoursMinimum(t *testing.T) {
	cfg := dodgeCfg
	cfg.MaxStamina = 200
	w := newWarden(cfg)
	lengths := make([]int, 0, 4)
	for i, frame := 0, 0; i < 4; i, frame = i+1, frame+18 {
		if i > 0 {
			mustAdvance(t, w, frame)
		}
		result := mustRoll(t, w, "roll-"+string(rune('a'+i)), frame)
		lengths = append(lengths, result.Iframe.Frames)
	}
	want := []int{12, 9, 6, 6}
	for i := range want {
		if lengths[i] != want[i] {
			t.Fatalf("iframe lengths = %v, want %v", lengths, want)
		}
	}
}

func TestBeginRollRejectedWhileActiveOrRecovering(t *testing.T) {
	w := newWarden(dodgeCfg)
	mustRoll(t, w, "roll-1", 0)
	if _, err := w.BeginRoll(impl.RollRequest{RequestID: "roll-2", Frame: 0}); !errors.Is(err, impl.ErrRollBusy) {
		t.Fatalf("roll during iframe error = %v, want ErrRollBusy", err)
	}
	mustAdvance(t, w, 13)
	if w.State() != impl.RollRecovery {
		t.Fatalf("state at frame 13 = %v, want recovery", w.State())
	}
	if _, err := w.BeginRoll(impl.RollRequest{RequestID: "roll-3", Frame: 13}); !errors.Is(err, impl.ErrRollBusy) {
		t.Fatalf("roll during recovery error = %v, want ErrRollBusy", err)
	}
	mustAdvance(t, w, 18)
	if _, err := w.BeginRoll(impl.RollRequest{RequestID: "roll-4", Frame: 18}); err != nil {
		t.Fatalf("roll after recovery failed: %v", err)
	}
}

func TestInsufficientStaminaIsRejected(t *testing.T) {
	cfg := dodgeCfg
	cfg.MaxStamina = 5
	w := newWarden(cfg)
	if _, err := w.BeginRoll(impl.RollRequest{RequestID: "roll-1", Frame: 0}); !errors.Is(err, impl.ErrNoStamina) {
		t.Fatalf("low stamina roll error = %v, want ErrNoStamina", err)
	}
}

func TestChainLimitRejectsFurtherRoll(t *testing.T) {
	cfg := dodgeCfg
	cfg.MaxChain = 2
	cfg.MaxStamina = 200
	w := newWarden(cfg)
	mustRoll(t, w, "roll-1", 0)
	mustAdvance(t, w, 18)
	mustRoll(t, w, "roll-2", 18)
	mustAdvance(t, w, 36)
	if _, err := w.BeginRoll(impl.RollRequest{RequestID: "roll-3", Frame: 36}); !errors.Is(err, impl.ErrChainLimit) {
		t.Fatalf("roll at chain limit error = %v, want ErrChainLimit", err)
	}
	stats := w.Stats()
	if stats.Rolls != 2 || stats.Stamina != 176 {
		t.Fatalf("stats at chain limit = %+v, want two rolls and stamina 176", stats)
	}
}

func TestHitOutsideWindowAppliesDamage(t *testing.T) {
	w := newWarden(dodgeCfg)
	mustRoll(t, w, "roll-1", 0)
	mustAdvance(t, w, 13)
	outcome, err := w.ApplyHit(impl.HitEvent{HitID: "hit-1", Frame: 13, Damage: 7})
	if err != nil {
		t.Fatalf("ApplyHit failed: %v", err)
	}
	if !outcome.Applied || outcome.Damage != 7 || outcome.Health != 93 {
		t.Fatalf("outcome = %+v, want applied 7 damage and health 93", outcome)
	}
	if w.Health() != 93 {
		t.Fatalf("health = %d, want 93", w.Health())
	}
	if log := w.HitLog(); len(log) != 1 || log[0].HitID != "hit-1" {
		t.Fatalf("hit log = %+v, want one recorded hit", log)
	}
}

func TestFrameRegressionIsRejected(t *testing.T) {
	w := newWarden(dodgeCfg)
	mustAdvance(t, w, 10)
	if err := w.AdvanceTo(9); !errors.Is(err, impl.ErrFrameRegression) {
		t.Fatalf("backward advance error = %v, want ErrFrameRegression", err)
	}
	if w.Frame() != 10 {
		t.Fatalf("frame = %d, want 10 after rejected advance", w.Frame())
	}
	if _, err := w.BeginRoll(impl.RollRequest{RequestID: "roll-old", Frame: 5}); !errors.Is(err, impl.ErrFrameRegression) {
		t.Fatalf("old roll frame error = %v, want ErrFrameRegression", err)
	}
}

func TestInvalidRequestsAreRejected(t *testing.T) {
	w := newWarden(dodgeCfg)
	if _, err := w.BeginRoll(impl.RollRequest{RequestID: " ", Frame: 0}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank request error = %v, want ErrInvalidRequest", err)
	}
	if _, err := w.BeginRoll(impl.RollRequest{RequestID: "roll-1", Frame: -1}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative frame error = %v, want ErrInvalidRequest", err)
	}
	if _, err := w.ApplyHit(impl.HitEvent{HitID: "", Frame: 0, Damage: 5}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank hit error = %v, want ErrInvalidRequest", err)
	}
	if _, err := w.ApplyHit(impl.HitEvent{HitID: "hit-1", Frame: 0, Damage: 0}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero damage error = %v, want ErrInvalidRequest", err)
	}
}

func TestDuplicateRequestOnlyAppliesOnce(t *testing.T) {
	w := newWarden(dodgeCfg)
	mustRoll(t, w, "roll-1", 0)
	if _, err := w.BeginRoll(impl.RollRequest{RequestID: "roll-1", Frame: 0}); !errors.Is(err, impl.ErrDuplicateRequest) {
		t.Fatalf("duplicate roll error = %v, want ErrDuplicateRequest", err)
	}
	if w.Stamina() != 50 || w.ChainCount() != 1 {
		t.Fatalf("stamina/chain after duplicate = %d/%d, want 50/1", w.Stamina(), w.ChainCount())
	}
}

func TestControlledStateBlocksRolls(t *testing.T) {
	w := newWarden(dodgeCfg)
	if err := w.SetControlled(true); err != nil {
		t.Fatalf("SetControlled(true) failed: %v", err)
	}
	if _, err := w.BeginRoll(impl.RollRequest{RequestID: "roll-1", Frame: 0}); !errors.Is(err, impl.ErrControlled) {
		t.Fatalf("controlled roll error = %v, want ErrControlled", err)
	}
	if err := w.SetControlled(false); err != nil {
		t.Fatalf("SetControlled(false) failed: %v", err)
	}
	if _, err := w.BeginRoll(impl.RollRequest{RequestID: "roll-2", Frame: 0}); err != nil {
		t.Fatalf("roll after control ended failed: %v", err)
	}
}

func TestSnapshotRestoreKeepsWarden(t *testing.T) {
	w := newWarden(dodgeCfg)
	mustRoll(t, w, "roll-1", 0)
	if _, err := w.ApplyHit(impl.HitEvent{HitID: "hit-1", Frame: 20, Damage: 9}); err != nil {
		t.Fatalf("ApplyHit failed: %v", err)
	}
	data, err := w.Snapshot()
	if err != nil || len(data) == 0 {
		t.Fatalf("Snapshot = %d bytes/%v, want data", len(data), err)
	}
	restored := newWarden(dodgeCfg)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Frame() != 20 || restored.Health() != 91 || restored.Stamina() != 50 {
		t.Fatalf("restored frame/health/stamina = %d/%d/%d, want 20/91/50",
			restored.Frame(), restored.Health(), restored.Stamina())
	}
	if restored.ChainCount() != 1 || restored.State() != impl.RollIdle {
		t.Fatalf("restored chain/state = %d/%v, want 1/idle", restored.ChainCount(), restored.State())
	}
	if _, err := restored.BeginRoll(impl.RollRequest{RequestID: "roll-1", Frame: 20}); !errors.Is(err, impl.ErrDuplicateRequest) {
		t.Fatalf("duplicate after restore error = %v, want ErrDuplicateRequest", err)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	w := newWarden(dodgeCfg)
	mustRoll(t, w, "roll-1", 0)
	if err := w.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := w.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if w.Stamina() != 50 || w.ChainCount() != 1 || w.State() != impl.RollIframe {
		t.Fatalf("state after bad restore = %d/%d/%v, want 50/1/iframe",
			w.Stamina(), w.ChainCount(), w.State())
	}
}

func TestStatsReportRollsAndDamage(t *testing.T) {
	w := newWarden(dodgeCfg)
	mustRoll(t, w, "roll-1", 0)
	if _, err := w.ApplyHit(impl.HitEvent{HitID: "hit-1", Frame: 20, Damage: 9}); err != nil {
		t.Fatalf("ApplyHit failed: %v", err)
	}
	stats := w.Stats()
	if stats.Rolls != 1 || stats.DamageApplied != 9 || stats.Health != 91 {
		t.Fatalf("stats = %+v, want one roll, 9 damage and health 91", stats)
	}
	if stats.ChainCount != 1 || stats.Stamina != 50 || stats.IframeHits != 0 {
		t.Fatalf("stats chain/stamina/iframe hits = %d/%d/%d, want 1/50/0",
			stats.ChainCount, stats.Stamina, stats.IframeHits)
	}
}
