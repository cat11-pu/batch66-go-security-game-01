package task

import (
	"errors"
	"testing"

	impl "gsb/batch66-go-game-dev-03"
)

var chargeCfg = impl.ChargeConfig{
	Thresholds:          []int{4, 8, 12},
	Effects:             []int{10, 20, 30},
	ChargePerFrame:      1,
	OverchargeCap:       20,
	FallPerFrame:        1,
	MaxChargeFrames:     18,
	EnergyMax:           100,
	ReleaseCost:         30,
	CancelRefundPercent: 50,
	BaseSpeed:           1000,
	StageSpeeds:         []int{800, 600, 400},
}

func newCharger(cfg impl.ChargeConfig) *impl.ChargeStageWarden {
	return impl.NewChargeStageWarden(cfg)
}

func mustBeginCharge(t *testing.T, w *impl.ChargeStageWarden, requestID string, frame int) impl.ChargeProgress {
	t.Helper()
	progress, err := w.BeginCharge(impl.ChargeRequest{RequestID: requestID, Frame: frame})
	if err != nil {
		t.Fatalf("BeginCharge(%q, %d) failed: %v", requestID, frame, err)
	}
	return progress
}

func mustChargeTo(t *testing.T, w *impl.ChargeStageWarden, frame int) impl.ChargeProgress {
	t.Helper()
	progress, err := w.AdvanceTo(frame)
	if err != nil {
		t.Fatalf("AdvanceTo(%d) failed: %v", frame, err)
	}
	return progress
}

func TestChargerConfigAndInitialState(t *testing.T) {
	w := newCharger(chargeCfg)
	cfg := w.Config()
	if len(cfg.Thresholds) != 3 || cfg.ReleaseCost != 30 || cfg.MaxChargeFrames != 18 {
		t.Fatalf("Config() = %+v, want three thresholds and the configured budgets", cfg)
	}
	if w.Energy() != 100 || w.Stage() != 0 || w.Reading() != 0 || w.ChargedFrames() != 0 {
		t.Fatalf("initial energy/stage/reading/frames = %d/%d/%d/%d, want 100/0/0/0",
			w.Energy(), w.Stage(), w.Reading(), w.ChargedFrames())
	}
	if w.State() != impl.ChargeIdle || w.Controlled() {
		t.Fatalf("initial state = %v controlled=%v, want idle and not controlled", w.State(), w.Controlled())
	}
	if w.Speed() != 1000 {
		t.Fatalf("initial speed = %d, want 1000", w.Speed())
	}
	if _, err := w.AdvanceTo(0); err != nil {
		t.Fatalf("AdvanceTo(0) on an idle warden failed: %v", err)
	}
}

func TestBeginChargeDeductsEnergy(t *testing.T) {
	w := newCharger(chargeCfg)
	progress := mustBeginCharge(t, w, "charge-1", 0)
	if progress.State != impl.ChargeActive || progress.Stage != 0 || progress.Reading != 0 {
		t.Fatalf("progress = %+v, want active at stage 0 with no reading", progress)
	}
	if progress.Energy != 70 || progress.Speed != 1000 {
		t.Fatalf("progress energy/speed = %d/%d, want 70/1000", progress.Energy, progress.Speed)
	}
	if w.Energy() != 70 || w.State() != impl.ChargeActive {
		t.Fatalf("warden energy/state = %d/%v, want 70/active", w.Energy(), w.State())
	}
}

func TestBeginChargeRejectsLowEnergy(t *testing.T) {
	cfg := chargeCfg
	cfg.EnergyMax = 10
	w := newCharger(cfg)
	if _, err := w.BeginCharge(impl.ChargeRequest{RequestID: "charge-1", Frame: 0}); !errors.Is(err, impl.ErrLowEnergy) {
		t.Fatalf("low energy error = %v, want ErrLowEnergy", err)
	}
	if w.Energy() != 10 || w.State() != impl.ChargeIdle {
		t.Fatalf("energy/state after rejection = %d/%v, want 10/idle", w.Energy(), w.State())
	}
}

func TestAdvanceRaisesStagesAtThresholds(t *testing.T) {
	w := newCharger(chargeCfg)
	mustBeginCharge(t, w, "charge-1", 0)
	first := mustChargeTo(t, w, 4)
	if first.Stage != 1 || first.Reading != 4 || first.LockedEffect != 10 {
		t.Fatalf("progress at frame 4 = %+v, want stage 1, reading 4 and effect 10", first)
	}
	second := mustChargeTo(t, w, 8)
	if second.Stage != 2 || second.Reading != 8 || second.LockedEffect != 20 {
		t.Fatalf("progress at frame 8 = %+v, want stage 2, reading 8 and effect 20", second)
	}
	third := mustChargeTo(t, w, 12)
	if third.Stage != 3 || third.Reading != 12 || third.LockedEffect != 30 {
		t.Fatalf("progress at frame 12 = %+v, want stage 3, reading 12 and effect 30", third)
	}
}

func TestStageReducesMovementSpeed(t *testing.T) {
	w := newCharger(chargeCfg)
	mustBeginCharge(t, w, "charge-1", 0)
	mustChargeTo(t, w, 4)
	if got := w.Speed(); got != 800 {
		t.Fatalf("speed at stage 1 = %d, want 800", got)
	}
	mustChargeTo(t, w, 8)
	if got := w.Speed(); got != 600 {
		t.Fatalf("speed at stage 2 = %d, want 600", got)
	}
	mustChargeTo(t, w, 12)
	if got := w.Speed(); got != 400 {
		t.Fatalf("speed at stage 3 = %d, want 400", got)
	}
}

func TestReleaseSettlesStageEffect(t *testing.T) {
	w := newCharger(chargeCfg)
	mustBeginCharge(t, w, "charge-1", 0)
	mustChargeTo(t, w, 12)
	result, err := w.Release(impl.ReleaseRequest{RequestID: "release-1", Frame: 12})
	if err != nil {
		t.Fatalf("Release failed: %v", err)
	}
	if result.Stage != 3 || result.Effect != 30 || result.Reading != 12 || result.ChargedFrames != 12 {
		t.Fatalf("release result = %+v, want stage 3, effect 30 and twelve frames", result)
	}
	if result.Energy != 70 {
		t.Fatalf("release energy = %d, want 70", result.Energy)
	}
}

func TestReleaseClearsSession(t *testing.T) {
	w := newCharger(chargeCfg)
	mustBeginCharge(t, w, "charge-1", 0)
	mustChargeTo(t, w, 4)
	if _, err := w.Release(impl.ReleaseRequest{RequestID: "release-1", Frame: 4}); err != nil {
		t.Fatalf("Release failed: %v", err)
	}
	if w.State() != impl.ChargeIdle || w.Stage() != 0 || w.Reading() != 0 || w.ChargedFrames() != 0 {
		t.Fatalf("state after release = %v stage %d reading %d frames %d, want idle and cleared",
			w.State(), w.Stage(), w.Reading(), w.ChargedFrames())
	}
	if w.Energy() != 70 {
		t.Fatalf("energy after release = %d, want 70", w.Energy())
	}
}

func TestReleaseRequiresActiveCharge(t *testing.T) {
	w := newCharger(chargeCfg)
	if _, err := w.Release(impl.ReleaseRequest{RequestID: "release-1", Frame: 0}); !errors.Is(err, impl.ErrNoCharge) {
		t.Fatalf("idle release error = %v, want ErrNoCharge", err)
	}
}

func TestDuplicateReleaseSettlesOnce(t *testing.T) {
	w := newCharger(chargeCfg)
	mustBeginCharge(t, w, "charge-1", 0)
	mustChargeTo(t, w, 4)
	req := impl.ReleaseRequest{RequestID: "release-1", Frame: 4}
	if _, err := w.Release(req); err != nil {
		t.Fatalf("first release failed: %v", err)
	}
	if _, err := w.Release(req); !errors.Is(err, impl.ErrDuplicateRequest) {
		t.Fatalf("duplicate release error = %v, want ErrDuplicateRequest", err)
	}
	if w.Energy() != 70 {
		t.Fatalf("energy after duplicate = %d, want 70", w.Energy())
	}
	if _, err := w.Release(impl.ReleaseRequest{RequestID: "release-2", Frame: 4}); !errors.Is(err, impl.ErrNoCharge) {
		t.Fatalf("second distinct release error = %v, want ErrNoCharge", err)
	}
}

func TestCancelRequiresActiveCharge(t *testing.T) {
	w := newCharger(chargeCfg)
	if _, err := w.Cancel(impl.CancelRequest{RequestID: "cancel-1", Frame: 0}); !errors.Is(err, impl.ErrNoCharge) {
		t.Fatalf("idle cancel error = %v, want ErrNoCharge", err)
	}
}

func TestMaxChargeFramesCapsReading(t *testing.T) {
	cfg := chargeCfg
	cfg.MaxChargeFrames = 5
	cfg.OverchargeCap = 100
	w := newCharger(cfg)
	mustBeginCharge(t, w, "charge-1", 0)
	progress := mustChargeTo(t, w, 10)
	if progress.Reading != 5 || progress.ChargedFrames != 5 {
		t.Fatalf("progress after ten frames = reading %d frames %d, want 5/5",
			progress.Reading, progress.ChargedFrames)
	}
	if progress.Stage != 1 || progress.LockedEffect != 10 {
		t.Fatalf("progress stage/effect = %d/%d, want 1/10", progress.Stage, progress.LockedEffect)
	}
}

func TestControlledStateBlocksBegin(t *testing.T) {
	w := newCharger(chargeCfg)
	if err := w.SetControlled(true); err != nil {
		t.Fatalf("SetControlled(true) failed: %v", err)
	}
	if _, err := w.BeginCharge(impl.ChargeRequest{RequestID: "charge-1", Frame: 0}); !errors.Is(err, impl.ErrControlled) {
		t.Fatalf("controlled begin error = %v, want ErrControlled", err)
	}
	if err := w.SetControlled(false); err != nil {
		t.Fatalf("SetControlled(false) failed: %v", err)
	}
	if _, err := w.BeginCharge(impl.ChargeRequest{RequestID: "charge-2", Frame: 0}); err != nil {
		t.Fatalf("begin after control ended failed: %v", err)
	}
}

func TestChargeValidatesRequestsAndFrames(t *testing.T) {
	w := newCharger(chargeCfg)
	if _, err := w.BeginCharge(impl.ChargeRequest{RequestID: " ", Frame: 0}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank request error = %v, want ErrInvalidRequest", err)
	}
	if _, err := w.BeginCharge(impl.ChargeRequest{RequestID: "charge-1", Frame: -1}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative frame error = %v, want ErrInvalidRequest", err)
	}
	mustBeginCharge(t, w, "charge-2", 10)
	if _, err := w.AdvanceTo(9); !errors.Is(err, impl.ErrFrameRegression) {
		t.Fatalf("backward advance error = %v, want ErrFrameRegression", err)
	}
	if w.Frame() != 10 {
		t.Fatalf("frame after rejected advance = %d, want 10", w.Frame())
	}
}

func TestSnapshotRestoreKeepsActiveCharge(t *testing.T) {
	w := newCharger(chargeCfg)
	mustBeginCharge(t, w, "charge-1", 0)
	mustChargeTo(t, w, 9)
	data, err := w.Snapshot()
	if err != nil || len(data) == 0 {
		t.Fatalf("Snapshot = %d bytes/%v, want data", len(data), err)
	}
	restored := newCharger(chargeCfg)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Energy() != 70 || restored.Stage() != 2 || restored.Reading() != 9 {
		t.Fatalf("restored energy/stage/reading = %d/%d/%d, want 70/2/9",
			restored.Energy(), restored.Stage(), restored.Reading())
	}
	if restored.ChargedFrames() != 9 || restored.Speed() != 600 {
		t.Fatalf("restored frames/speed = %d/%d, want 9/600", restored.ChargedFrames(), restored.Speed())
	}
	result, err := restored.Release(impl.ReleaseRequest{RequestID: "release-1", Frame: 9})
	if err != nil {
		t.Fatalf("release after restore failed: %v", err)
	}
	if result.Stage != 2 || result.Effect != 20 {
		t.Fatalf("release after restore = %+v, want stage 2 and effect 20", result)
	}
}

func TestStatsReportChargeLifecycle(t *testing.T) {
	w := newCharger(chargeCfg)
	mustBeginCharge(t, w, "charge-1", 0)
	mustChargeTo(t, w, 12)
	if _, err := w.Release(impl.ReleaseRequest{RequestID: "release-1", Frame: 12}); err != nil {
		t.Fatalf("Release failed: %v", err)
	}
	stats := w.Stats()
	if stats.Started != 1 || stats.Released != 1 || stats.PeakStage != 3 || stats.ChargedFrames != 12 {
		t.Fatalf("stats = %+v, want one started, one released, peak 3 and twelve frames", stats)
	}
}
