package task

import (
	"errors"
	"math"
	"testing"

	impl "gsb/batch66-go-game-av-01"
)

func baseMixerConfig() impl.MixerConfig {
	return impl.MixerConfig{
		SpeedOfSound:    343,
		MinDoppler:      0.5,
		MaxDoppler:      2,
		NearFieldRadius: 2,
		AbsorbPerMeter:  0.05,
		RampStep:        1,
		UpdateThreshold: 1e-9,
		FrameBudget:     8,
	}
}

func newMixer() *impl.DopplerAttenuationMixer {
	return impl.NewDopplerAttenuationMixer(baseMixerConfig())
}

func nearly(a, b float64) bool {
	return math.Abs(a-b) <= 1e-9
}

func sameSourceState(a, b impl.SourceState) bool {
	return a.ID == b.ID &&
		nearly(a.Position.X, b.Position.X) && nearly(a.Position.Y, b.Position.Y) && nearly(a.Position.Z, b.Position.Z) &&
		nearly(a.Velocity.X, b.Velocity.X) && nearly(a.Velocity.Y, b.Velocity.Y) && nearly(a.Velocity.Z, b.Velocity.Z) &&
		nearly(a.RefGain, b.RefGain) &&
		nearly(a.Rate, b.Rate) && nearly(a.TargetRate, b.TargetRate) &&
		nearly(a.Gain, b.Gain) && nearly(a.TargetGain, b.TargetGain) &&
		nearly(a.HighBandGain, b.HighBandGain) && nearly(a.TargetHighBand, b.TargetHighBand) &&
		a.RampSteps == b.RampSteps && a.UpdatedFrame == b.UpdatedFrame
}

func mustRegister(t *testing.T, m *impl.DopplerAttenuationMixer, id string, pos, vel impl.Vec3, refGain float64) {
	t.Helper()
	if err := m.RegisterSource(id, pos, vel, refGain); err != nil {
		t.Fatalf("RegisterSource(%q) failed: %v", id, err)
	}
}

func mustUpdate(t *testing.T, m *impl.DopplerAttenuationMixer) impl.FrameReport {
	t.Helper()
	report, err := m.UpdateFrame()
	if err != nil {
		t.Fatalf("UpdateFrame failed: %v", err)
	}
	return report
}

func mustSource(t *testing.T, m *impl.DopplerAttenuationMixer, id string) impl.SourceState {
	t.Helper()
	state, ok := m.SourceState(id)
	if !ok {
		t.Fatalf("SourceState(%q) not found", id)
	}
	return state
}

func TestRegisterSourceValidation(t *testing.T) {
	m := newMixer()
	if err := m.RegisterSource(" ", impl.Vec3{X: 10}, impl.Vec3{}, 1); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank id error = %v, want ErrInvalidRequest", err)
	}
	if err := m.RegisterSource("s1", impl.Vec3{X: 10}, impl.Vec3{}, 0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero refGain error = %v, want ErrInvalidRequest", err)
	}
	mustRegister(t, m, "s1", impl.Vec3{X: 10}, impl.Vec3{}, 1.5)
	if err := m.RegisterSource("s1", impl.Vec3{X: 10}, impl.Vec3{}, 1.5); !errors.Is(err, impl.ErrSourceExists) {
		t.Fatalf("duplicate source error = %v, want ErrSourceExists", err)
	}
	state := mustSource(t, m, "s1")
	if state.Rate != 1 || state.HighBandGain != 1 || state.Gain != 1.5 {
		t.Fatalf("initial state = %+v, want rate 1, gain 1.5 and absorption 1", state)
	}
	if state.UpdatedFrame != 0 {
		t.Fatalf("initial updated frame = %d, want 0", state.UpdatedFrame)
	}
}

func TestSourceOrderRemovalAndReregistration(t *testing.T) {
	m := newMixer()
	mustRegister(t, m, "source-a", impl.Vec3{X: 10}, impl.Vec3{}, 1)
	mustRegister(t, m, "source-b", impl.Vec3{X: 20}, impl.Vec3{}, 1)
	sources := m.Sources()
	if len(sources) != 2 || sources[0].ID != "source-a" || sources[1].ID != "source-b" {
		t.Fatalf("sources = %+v, want registration order source-a then source-b", sources)
	}
	if err := m.RemoveSource("source-missing"); !errors.Is(err, impl.ErrSourceNotFound) {
		t.Fatalf("remove unknown error = %v, want ErrSourceNotFound", err)
	}
	if err := m.RemoveSource("source-a"); err != nil {
		t.Fatalf("RemoveSource failed: %v", err)
	}
	if sources := m.Sources(); len(sources) != 1 || sources[0].ID != "source-b" {
		t.Fatalf("sources after removal = %+v, want only source-b", sources)
	}
	mustRegister(t, m, "source-a", impl.Vec3{X: 30}, impl.Vec3{}, 2)
	sources = m.Sources()
	if len(sources) != 2 || sources[1].ID != "source-a" {
		t.Fatalf("sources after re-registration = %+v, want source-a appended", sources)
	}
	state := mustSource(t, m, "source-a")
	if state.Rate != 1 || state.Gain != 2 || state.UpdatedFrame != 0 {
		t.Fatalf("re-registered state = %+v, want a fresh source", state)
	}
}

func TestEmptyMixerAdvancesFrame(t *testing.T) {
	m := newMixer()
	report := mustUpdate(t, m)
	if report.Frame != 1 || report.Updated != 0 || report.BudgetHit {
		t.Fatalf("first report = %+v, want frame 1 with no work", report)
	}
	if m.Frame() != 1 {
		t.Fatalf("Frame = %d, want 1", m.Frame())
	}
	stats := m.Stats()
	if stats.Sources != 0 || stats.Frames != 1 || stats.Updates != 0 {
		t.Fatalf("stats = %+v, want empty mixer after one frame", stats)
	}
}

func TestApproachingSourceRateAboveOne(t *testing.T) {
	m := newMixer()
	mustRegister(t, m, "runner", impl.Vec3{X: 10}, impl.Vec3{X: -80}, 1)
	mustUpdate(t, m)
	state := mustSource(t, m, "runner")
	if state.Rate <= 1 {
		t.Fatalf("approaching rate = %v, want greater than one", state.Rate)
	}
	if state.TargetRate <= 1 || state.TargetRate > 2 {
		t.Fatalf("approaching target rate = %v, want above one and within the upper bound", state.TargetRate)
	}
}

func TestRecedingSourceRateBelowOne(t *testing.T) {
	m := newMixer()
	mustRegister(t, m, "runner", impl.Vec3{X: 10}, impl.Vec3{X: 80}, 1)
	mustUpdate(t, m)
	state := mustSource(t, m, "runner")
	if state.Rate >= 1 {
		t.Fatalf("receding rate = %v, want less than one", state.Rate)
	}
	if state.Rate <= 0.5 {
		t.Fatalf("receding rate = %v, want above the lower bound", state.Rate)
	}
	if state.TargetRate >= 1 {
		t.Fatalf("receding target rate = %v, want less than one", state.TargetRate)
	}
}

func TestStationarySourceRateIsOne(t *testing.T) {
	m := newMixer()
	mustRegister(t, m, "still", impl.Vec3{X: 10}, impl.Vec3{}, 1)
	mustUpdate(t, m)
	state := mustSource(t, m, "still")
	if state.Rate != 1 || state.TargetRate != 1 {
		t.Fatalf("stationary rates = %v/%v, want exactly one", state.Rate, state.TargetRate)
	}
}

func TestDistanceGainFallsWithDistance(t *testing.T) {
	m := newMixer()
	mustRegister(t, m, "near", impl.Vec3{X: 10}, impl.Vec3{X: -60}, 1)
	mustRegister(t, m, "far", impl.Vec3{X: 40}, impl.Vec3{X: -60}, 1)
	mustUpdate(t, m)
	near := mustSource(t, m, "near")
	far := mustSource(t, m, "far")
	if !(near.Gain > far.Gain) {
		t.Fatalf("gains near/far = %v/%v, want the nearer source louder", near.Gain, far.Gain)
	}
	if far.Gain <= 0 || near.Gain <= 0 || near.Gain > 1 {
		t.Fatalf("gains near/far = %v/%v, want both above zero and below the reference", near.Gain, far.Gain)
	}
}

func TestHighBandAbsorptionFallsWithDistance(t *testing.T) {
	m := newMixer()
	mustRegister(t, m, "near", impl.Vec3{X: 10}, impl.Vec3{X: -60}, 1)
	mustRegister(t, m, "far", impl.Vec3{X: 40}, impl.Vec3{X: -60}, 1)
	mustUpdate(t, m)
	near := mustSource(t, m, "near")
	far := mustSource(t, m, "far")
	if !(near.HighBandGain > far.HighBandGain) {
		t.Fatalf("absorption near/far = %v/%v, want less absorption nearby", near.HighBandGain, far.HighBandGain)
	}
	if near.HighBandGain <= 0 || near.HighBandGain >= 1 || far.HighBandGain <= 0 || far.HighBandGain >= 1 {
		t.Fatalf("absorption near/far = %v/%v, want both strictly between zero and one", near.HighBandGain, far.HighBandGain)
	}
}

func TestRampApproachesTargetWithoutOvershoot(t *testing.T) {
	cfg := baseMixerConfig()
	cfg.RampStep = 0.05
	m := impl.NewDopplerAttenuationMixer(cfg)
	mustRegister(t, m, "runner", impl.Vec3{X: 10}, impl.Vec3{X: -20}, 1)
	mustUpdate(t, m)
	first := mustSource(t, m, "runner")
	if first.Rate <= 1 {
		t.Fatalf("first ramp step rate = %v, want above one", first.Rate)
	}
	if first.Rate >= first.TargetRate {
		t.Fatalf("first ramp step rate = %v, want below target %v", first.Rate, first.TargetRate)
	}
	for i := 0; i < 400; i++ {
		mustUpdate(t, m)
	}
	settled := mustSource(t, m, "runner")
	if !nearly(settled.Rate, settled.TargetRate) || !nearly(settled.Gain, settled.TargetGain) || !nearly(settled.HighBandGain, settled.TargetHighBand) {
		t.Fatalf("settled state = %+v, want all values at target", settled)
	}
	report := mustUpdate(t, m)
	if report.Updated != 0 {
		t.Fatalf("settled frame updated = %d, want 0", report.Updated)
	}
}

func TestFrameBudgetRotatesSources(t *testing.T) {
	cfg := baseMixerConfig()
	cfg.FrameBudget = 1
	m := impl.NewDopplerAttenuationMixer(cfg)
	mustRegister(t, m, "a", impl.Vec3{X: 10}, impl.Vec3{X: -60}, 1)
	mustRegister(t, m, "b", impl.Vec3{X: 20}, impl.Vec3{X: -60}, 1)
	mustRegister(t, m, "c", impl.Vec3{X: 30}, impl.Vec3{X: -60}, 1)
	for frame := 1; frame <= 3; frame++ {
		report := mustUpdate(t, m)
		if report.Updated != 1 {
			t.Fatalf("frame %d updated = %d, want exactly one source", frame, report.Updated)
		}
	}
	a := mustSource(t, m, "a")
	b := mustSource(t, m, "b")
	c := mustSource(t, m, "c")
	if a.UpdatedFrame != 1 || b.UpdatedFrame != 2 || c.UpdatedFrame != 3 {
		t.Fatalf("updated frames a/b/c = %d/%d/%d, want 1/2/3", a.UpdatedFrame, b.UpdatedFrame, c.UpdatedFrame)
	}
	report := mustUpdate(t, m)
	if report.Updated != 0 || report.BudgetHit {
		t.Fatalf("settled frame = %+v, want no work and no budget hit", report)
	}
}

func TestDeterminismAcrossMixers(t *testing.T) {
	first := newMixer()
	second := newMixer()
	for _, m := range []*impl.DopplerAttenuationMixer{first, second} {
		if err := m.SetListener(impl.Vec3{X: 1}, impl.Vec3{X: 2}); err != nil {
			t.Fatalf("SetListener failed: %v", err)
		}
		mustRegister(t, m, "a", impl.Vec3{X: 10, Y: 3}, impl.Vec3{X: -20, Y: -1}, 1)
		mustRegister(t, m, "b", impl.Vec3{X: 30, Y: -4}, impl.Vec3{X: 10, Y: 2}, 0.7)
	}
	for frame := 0; frame < 6; frame++ {
		mustUpdate(t, first)
		mustUpdate(t, second)
	}
	left := first.Sources()
	right := second.Sources()
	if len(left) != len(right) {
		t.Fatalf("source counts = %d/%d, want equal", len(left), len(right))
	}
	for i := range left {
		if !sameSourceState(left[i], right[i]) {
			t.Fatalf("source %d diverged:\n%+v\n%+v", i, left[i], right[i])
		}
	}
}

func TestSnapshotRestoreContinuesRamp(t *testing.T) {
	cfg := baseMixerConfig()
	cfg.RampStep = 0.03
	m := impl.NewDopplerAttenuationMixer(cfg)
	mustRegister(t, m, "runner", impl.Vec3{X: 10}, impl.Vec3{X: -40}, 1)
	mustRegister(t, m, "walker", impl.Vec3{X: 25}, impl.Vec3{X: 15}, 0.8)
	mustUpdate(t, m)
	mustUpdate(t, m)
	data, err := m.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewDopplerAttenuationMixer(cfg)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Frame() != m.Frame() {
		t.Fatalf("restored frame = %d, want %d", restored.Frame(), m.Frame())
	}
	for i := 0; i < 100; i++ {
		mustUpdate(t, m)
		mustUpdate(t, restored)
	}
	left := m.Sources()
	right := restored.Sources()
	for i := range left {
		if !sameSourceState(left[i], right[i]) {
			t.Fatalf("source %d after restore:\n%+v\n%+v", i, left[i], right[i])
		}
	}
	if m.Frame() != restored.Frame() {
		t.Fatalf("frames = %d/%d, want equal", m.Frame(), restored.Frame())
	}
	if m.Stats() != restored.Stats() {
		t.Fatalf("stats = %+v/%+v, want equal", m.Stats(), restored.Stats())
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	m := newMixer()
	mustRegister(t, m, "runner", impl.Vec3{X: 10}, impl.Vec3{X: -40}, 1)
	mustUpdate(t, m)
	before := m.Sources()
	if err := m.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if err := m.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if m.Frame() != 1 {
		t.Fatalf("frame after bad restore = %d, want 1", m.Frame())
	}
	after := m.Sources()
	for i := range before {
		if !sameSourceState(before[i], after[i]) {
			t.Fatalf("source %d changed after bad restore:\n%+v\n%+v", i, before[i], after[i])
		}
	}
	report := mustUpdate(t, m)
	if report.Frame != 2 {
		t.Fatalf("frame after continuing = %d, want 2", report.Frame)
	}
}

func TestListenerVelocityContributesToApproach(t *testing.T) {
	m := newMixer()
	mustRegister(t, m, "still", impl.Vec3{X: 10}, impl.Vec3{}, 1)
	if err := m.SetListener(impl.Vec3{}, impl.Vec3{X: 60}); err != nil {
		t.Fatalf("SetListener failed: %v", err)
	}
	mustUpdate(t, m)
	state := mustSource(t, m, "still")
	if state.Rate <= 1 {
		t.Fatalf("rate with moving listener = %v, want above one", state.Rate)
	}
	if err := m.SetSourcePose("ghost", impl.Vec3{X: 1}, impl.Vec3{}); !errors.Is(err, impl.ErrSourceNotFound) {
		t.Fatalf("unknown pose error = %v, want ErrSourceNotFound", err)
	}
}

func TestConfigFrameAndStats(t *testing.T) {
	cfg := baseMixerConfig()
	m := impl.NewDopplerAttenuationMixer(cfg)
	if m.Config() != cfg {
		t.Fatalf("config = %+v, want %+v", m.Config(), cfg)
	}
	mustRegister(t, m, "a", impl.Vec3{X: 10}, impl.Vec3{X: -30}, 1)
	mustRegister(t, m, "b", impl.Vec3{X: 15}, impl.Vec3{X: -30}, 1)
	for i := 0; i < 3; i++ {
		mustUpdate(t, m)
	}
	if m.Frame() != 3 {
		t.Fatalf("Frame = %d, want 3", m.Frame())
	}
	stats := m.Stats()
	if stats.Sources != 2 || stats.Frames != 3 || stats.Updates <= 0 {
		t.Fatalf("stats = %+v, want two sources and accumulated updates", stats)
	}
}
