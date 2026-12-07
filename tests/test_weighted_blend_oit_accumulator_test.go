package task

import (
	"errors"
	"math"
	"reflect"
	"testing"

	impl "gsb/batch66-go-game-render-10"
)

func blendConfig() impl.BlendConfig {
	return impl.BlendConfig{
		MaxFragments:         32,
		MaxFragmentsPerPixel: 8,
		DepthFloor:           0.1,
		DepthScale:           1,
	}
}

func flatBackground(count int) []impl.Color {
	colors := make([]impl.Color, count)
	for i := range colors {
		colors[i] = impl.Color{R: 0.2, G: 0.4, B: 0.6}
	}
	return colors
}

func blackBackground(count int) []impl.Color {
	colors := make([]impl.Color, count)
	for i := range colors {
		colors[i] = impl.Color{}
	}
	return colors
}

func makeFragment(x, y int, depth, alpha float64, color impl.Color) impl.Fragment {
	return impl.Fragment{X: x, Y: y, Depth: depth, Alpha: alpha, Color: color}
}

func mustBlendBegin(t *testing.T, a *impl.WeightedBlendOitAccumulator, frameID, width, height int, background []impl.Color) {
	t.Helper()
	if err := a.BeginFrame(frameID, width, height, background); err != nil {
		t.Fatalf("BeginFrame(%d,%d,%d) failed: %v", frameID, width, height, err)
	}
}

func mustSubmitBlend(t *testing.T, a *impl.WeightedBlendOitAccumulator, fragments []impl.Fragment) {
	t.Helper()
	if err := a.Submit(fragments); err != nil {
		t.Fatalf("Submit(%d fragments) failed: %v", len(fragments), err)
	}
}

func mustAccumulate(t *testing.T, a *impl.WeightedBlendOitAccumulator) int {
	t.Helper()
	accepted, err := a.Accumulate()
	if err != nil {
		t.Fatalf("Accumulate failed: %v", err)
	}
	return accepted
}

func mustResolve(t *testing.T, a *impl.WeightedBlendOitAccumulator) impl.BlendFrame {
	t.Helper()
	frame, err := a.Resolve()
	if err != nil {
		t.Fatalf("Resolve failed: %v", err)
	}
	return frame
}

func colorNear(got, want impl.Color) bool {
	return math.Abs(got.R-want.R) < 1e-9 && math.Abs(got.G-want.G) < 1e-9 && math.Abs(got.B-want.B) < 1e-9
}

func TestBeginFrameValidatesFrameBackgroundAndConfig(t *testing.T) {
	a := impl.NewWeightedBlendOitAccumulator(blendConfig())
	if err := a.BeginFrame(-1, 1, 1, flatBackground(1)); !errors.Is(err, impl.ErrInvalidFrame) {
		t.Fatalf("negative frame error = %v, want ErrInvalidFrame", err)
	}
	if err := a.BeginFrame(1, 0, 1, flatBackground(1)); !errors.Is(err, impl.ErrInvalidFrame) {
		t.Fatalf("zero width error = %v, want ErrInvalidFrame", err)
	}
	if err := a.BeginFrame(1, 2, 1, flatBackground(1)); !errors.Is(err, impl.ErrInvalidBackground) {
		t.Fatalf("short background error = %v, want ErrInvalidBackground", err)
	}
	if err := a.BeginFrame(1, 1, 1, []impl.Color{{R: -0.1}}); !errors.Is(err, impl.ErrInvalidBackground) {
		t.Fatalf("negative background error = %v, want ErrInvalidBackground", err)
	}
	if err := a.BeginFrame(1, 1, 1, []impl.Color{{G: math.NaN()}}); !errors.Is(err, impl.ErrInvalidBackground) {
		t.Fatalf("NaN background error = %v, want ErrInvalidBackground", err)
	}
	cases := []struct {
		name string
		cfg  impl.BlendConfig
	}{
		{"zero frame budget", impl.BlendConfig{MaxFragments: 0, MaxFragmentsPerPixel: 4, DepthFloor: 0.1, DepthScale: 1}},
		{"zero pixel budget", impl.BlendConfig{MaxFragments: 4, MaxFragmentsPerPixel: 0, DepthFloor: 0.1, DepthScale: 1}},
		{"negative floor", impl.BlendConfig{MaxFragments: 4, MaxFragmentsPerPixel: 4, DepthFloor: -0.1, DepthScale: 1}},
		{"floor above one", impl.BlendConfig{MaxFragments: 4, MaxFragmentsPerPixel: 4, DepthFloor: 1.1, DepthScale: 1}},
		{"negative scale", impl.BlendConfig{MaxFragments: 4, MaxFragmentsPerPixel: 4, DepthFloor: 0.1, DepthScale: -1}},
	}
	for _, tc := range cases {
		bad := impl.NewWeightedBlendOitAccumulator(tc.cfg)
		if err := bad.BeginFrame(1, 1, 1, flatBackground(1)); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("%s error = %v, want ErrInvalidConfig", tc.name, err)
		}
	}
	mustBlendBegin(t, a, 2, 2, 2, flatBackground(4))
	if got := a.Config(); got != blendConfig() {
		t.Fatalf("Config = %+v, want %+v", got, blendConfig())
	}
	if stats := a.Stats(); stats.Frames != 1 {
		t.Fatalf("Stats.Frames = %d, want 1", stats.Frames)
	}
}

func TestSubmitValidatesFragments(t *testing.T) {
	a := impl.NewWeightedBlendOitAccumulator(blendConfig())
	if err := a.Submit([]impl.Fragment{makeFragment(0, 0, 0, 0.5, impl.Color{})}); !errors.Is(err, impl.ErrNoFrame) {
		t.Fatalf("submit before frame error = %v, want ErrNoFrame", err)
	}
	mustBlendBegin(t, a, 1, 2, 2, flatBackground(4))
	bad := []impl.Fragment{
		makeFragment(-1, 0, 0, 0.5, impl.Color{}),
		makeFragment(2, 0, 0, 0.5, impl.Color{}),
		makeFragment(0, -1, 0, 0.5, impl.Color{}),
		makeFragment(0, 2, 0, 0.5, impl.Color{}),
		makeFragment(0, 0, -1, 0.5, impl.Color{}),
		makeFragment(0, 0, math.NaN(), 0.5, impl.Color{}),
		makeFragment(0, 0, 0, -0.1, impl.Color{}),
		makeFragment(0, 0, 0, 1.1, impl.Color{}),
		makeFragment(0, 0, 0, 0.5, impl.Color{R: -0.1}),
		makeFragment(0, 0, 0, 0.5, impl.Color{G: math.NaN()}),
	}
	for i, fragment := range bad {
		if err := a.Submit([]impl.Fragment{fragment}); !errors.Is(err, impl.ErrInvalidFragment) {
			t.Fatalf("case %d error = %v, want ErrInvalidFragment", i, err)
		}
	}
	mustSubmitBlend(t, a, []impl.Fragment{makeFragment(0, 0, 0, 0.5, impl.Color{R: 1})})
	if stats := a.Stats(); stats.Submitted != 1 {
		t.Fatalf("Stats.Submitted = %d, want 1", stats.Submitted)
	}
}

func TestSubmitIsAtomicOnInvalidBatch(t *testing.T) {
	a := impl.NewWeightedBlendOitAccumulator(blendConfig())
	mustBlendBegin(t, a, 1, 1, 1, blackBackground(1))
	batch := []impl.Fragment{
		makeFragment(0, 0, 0, 0.5, impl.Color{R: 1}),
		makeFragment(0, 0, 1, 1.5, impl.Color{B: 1}),
	}
	if err := a.Submit(batch); !errors.Is(err, impl.ErrInvalidFragment) {
		t.Fatalf("invalid batch error = %v, want ErrInvalidFragment", err)
	}
	if stats := a.Stats(); stats.Submitted != 0 {
		t.Fatalf("Stats.Submitted after invalid batch = %d, want 0", stats.Submitted)
	}
	if pending := a.Pending(); pending != 0 {
		t.Fatalf("Pending after invalid batch = %d, want 0", pending)
	}
	mustSubmitBlend(t, a, []impl.Fragment{makeFragment(0, 0, 0, 0.5, impl.Color{R: 1})})
	if pending := a.Pending(); pending != 1 {
		t.Fatalf("Pending = %d, want 1", pending)
	}
}

func TestAccumulateRequiresFrameAndDrainsPending(t *testing.T) {
	a := impl.NewWeightedBlendOitAccumulator(blendConfig())
	if _, err := a.Accumulate(); !errors.Is(err, impl.ErrNoFrame) {
		t.Fatalf("accumulate before frame error = %v, want ErrNoFrame", err)
	}
	mustBlendBegin(t, a, 1, 2, 1, blackBackground(2))
	if accepted := mustAccumulate(t, a); accepted != 0 {
		t.Fatalf("empty accumulate = %d, want 0", accepted)
	}
	mustSubmitBlend(t, a, []impl.Fragment{
		makeFragment(0, 0, 0, 0.5, impl.Color{R: 1}),
		makeFragment(1, 0, 0, 0.5, impl.Color{B: 1}),
	})
	if accepted := mustAccumulate(t, a); accepted != 2 {
		t.Fatalf("accumulate accepted = %d, want 2", accepted)
	}
	if pending := a.Pending(); pending != 0 {
		t.Fatalf("Pending after accumulate = %d, want 0", pending)
	}
	if accepted := mustAccumulate(t, a); accepted != 0 {
		t.Fatalf("second accumulate = %d, want 0", accepted)
	}
}

func TestSingleFragmentCompositesWithBackground(t *testing.T) {
	a := impl.NewWeightedBlendOitAccumulator(blendConfig())
	mustBlendBegin(t, a, 1, 1, 1, flatBackground(1))
	mustSubmitBlend(t, a, []impl.Fragment{
		makeFragment(0, 0, 0, 0.5, impl.Color{R: 1}),
	})
	if accepted := mustAccumulate(t, a); accepted != 1 {
		t.Fatalf("accepted = %d, want 1", accepted)
	}
	frame := mustResolve(t, a)
	if frame.FrameID != 1 || frame.Width != 1 || frame.Height != 1 || len(frame.Pixels) != 1 {
		t.Fatalf("frame = %+v, want a 1x1 frame 1", frame)
	}
	want := impl.Color{R: 0.6, G: 0.2, B: 0.3}
	if !colorNear(frame.Pixels[0], want) {
		t.Fatalf("pixel = %+v, want %+v", frame.Pixels[0], want)
	}
	pixel, ok := a.Pixel(0, 0)
	if !ok || !colorNear(pixel, want) {
		t.Fatalf("Pixel(0,0) = %+v/%v, want %+v", pixel, ok, want)
	}
}

func TestTwoFragmentsNormalizeCoverage(t *testing.T) {
	a := impl.NewWeightedBlendOitAccumulator(blendConfig())
	mustBlendBegin(t, a, 1, 1, 1, blackBackground(1))
	mustSubmitBlend(t, a, []impl.Fragment{
		makeFragment(0, 0, 0, 0.5, impl.Color{R: 1}),
		makeFragment(0, 0, 0, 0.5, impl.Color{B: 1}),
	})
	if accepted := mustAccumulate(t, a); accepted != 2 {
		t.Fatalf("accepted = %d, want 2", accepted)
	}
	frame := mustResolve(t, a)
	want := impl.Color{R: 0.5, G: 0, B: 0.5}
	if !colorNear(frame.Pixels[0], want) {
		t.Fatalf("pixel = %+v, want %+v", frame.Pixels[0], want)
	}
}

func TestCompositeIsIndependentOfSubmissionOrder(t *testing.T) {
	first := makeFragment(0, 0, 0, 0.4, impl.Color{R: 1})
	second := makeFragment(0, 0, 2, 0.6, impl.Color{B: 1})
	run := func(fragments []impl.Fragment) impl.BlendFrame {
		a := impl.NewWeightedBlendOitAccumulator(blendConfig())
		mustBlendBegin(t, a, 1, 1, 1, flatBackground(1))
		mustSubmitBlend(t, a, fragments)
		mustAccumulate(t, a)
		return mustResolve(t, a)
	}
	forward := run([]impl.Fragment{first, second})
	backward := run([]impl.Fragment{second, first})
	if !reflect.DeepEqual(forward, backward) {
		t.Fatalf("forward frame %+v differs from backward frame %+v", forward, backward)
	}
}

func TestFrameBudgetDropsFarthestFragment(t *testing.T) {
	cfg := blendConfig()
	cfg.MaxFragments = 1
	a := impl.NewWeightedBlendOitAccumulator(cfg)
	mustBlendBegin(t, a, 1, 1, 1, blackBackground(1))
	mustSubmitBlend(t, a, []impl.Fragment{
		makeFragment(0, 0, 0, 0.5, impl.Color{R: 1}),
		makeFragment(0, 0, 10, 0.5, impl.Color{B: 1}),
	})
	if accepted := mustAccumulate(t, a); accepted != 1 {
		t.Fatalf("accepted = %d, want 1", accepted)
	}
	stats := a.Stats()
	if stats.Dropped != 1 {
		t.Fatalf("Stats.Dropped = %d, want 1", stats.Dropped)
	}
	frame := mustResolve(t, a)
	want := impl.Color{R: 0.5, G: 0, B: 0}
	if !colorNear(frame.Pixels[0], want) {
		t.Fatalf("pixel = %+v, want the near red fragment only", frame.Pixels[0])
	}
}

func TestPixelBudgetDropsExcessFragments(t *testing.T) {
	cfg := blendConfig()
	cfg.MaxFragmentsPerPixel = 1
	a := impl.NewWeightedBlendOitAccumulator(cfg)
	mustBlendBegin(t, a, 1, 1, 1, blackBackground(1))
	mustSubmitBlend(t, a, []impl.Fragment{
		makeFragment(0, 0, 0, 0.5, impl.Color{R: 1}),
		makeFragment(0, 0, 1, 0.5, impl.Color{B: 1}),
	})
	if accepted := mustAccumulate(t, a); accepted != 1 {
		t.Fatalf("accepted = %d, want 1", accepted)
	}
	if stats := a.Stats(); stats.Dropped != 1 {
		t.Fatalf("Stats.Dropped = %d, want 1", stats.Dropped)
	}
	frame := mustResolve(t, a)
	want := impl.Color{R: 0.5, G: 0, B: 0}
	if !colorNear(frame.Pixels[0], want) {
		t.Fatalf("pixel = %+v, want the nearest fragment only", frame.Pixels[0])
	}
}

func TestDoubleBufferKeepsCommittedFrameUntilResolve(t *testing.T) {
	a := impl.NewWeightedBlendOitAccumulator(blendConfig())
	mustBlendBegin(t, a, 1, 1, 1, blackBackground(1))
	mustSubmitBlend(t, a, []impl.Fragment{makeFragment(0, 0, 0, 0.5, impl.Color{R: 1, G: 1, B: 1})})
	mustAccumulate(t, a)
	first := mustResolve(t, a)
	firstPixel := first.Pixels[0]

	mustBlendBegin(t, a, 2, 1, 1, blackBackground(1))
	pixel, ok := a.Pixel(0, 0)
	if !ok || !colorNear(pixel, firstPixel) {
		t.Fatalf("Pixel after BeginFrame = %+v/%v, want the committed frame 1 pixel", pixel, ok)
	}
	current, ok := a.Current()
	if !ok || current.FrameID != 1 {
		t.Fatalf("Current after BeginFrame = %+v/%v, want frame 1", current, ok)
	}

	mustSubmitBlend(t, a, []impl.Fragment{makeFragment(0, 0, 0, 0.5, impl.Color{R: 1})})
	mustAccumulate(t, a)
	pixel, ok = a.Pixel(0, 0)
	if !ok || !colorNear(pixel, firstPixel) {
		t.Fatalf("Pixel before Resolve = %+v/%v, want the committed frame 1 pixel", pixel, ok)
	}
	second := mustResolve(t, a)
	if second.FrameID != 2 || !colorNear(second.Pixels[0], impl.Color{R: 0.5, G: 0, B: 0}) {
		t.Fatalf("second frame = %+v, want frame 2 with the red fragment", second)
	}
}

func TestPendingTracksSubmittedFragments(t *testing.T) {
	a := impl.NewWeightedBlendOitAccumulator(blendConfig())
	mustBlendBegin(t, a, 1, 2, 2, blackBackground(4))
	mustSubmitBlend(t, a, []impl.Fragment{
		makeFragment(0, 0, 0, 0.5, impl.Color{R: 1}),
		makeFragment(1, 0, 0, 0.5, impl.Color{G: 1}),
	})
	if pending := a.Pending(); pending != 2 {
		t.Fatalf("Pending = %d, want 2", pending)
	}
	mustSubmitBlend(t, a, []impl.Fragment{makeFragment(0, 1, 0, 0.5, impl.Color{B: 1})})
	if pending := a.Pending(); pending != 3 {
		t.Fatalf("Pending = %d, want 3", pending)
	}
	if accepted := mustAccumulate(t, a); accepted != 3 {
		t.Fatalf("accepted = %d, want 3", accepted)
	}
	if pending := a.Pending(); pending != 0 {
		t.Fatalf("Pending after accumulate = %d, want 0", pending)
	}
}

func TestStatsCountAcceptedDroppedAndTouched(t *testing.T) {
	a := impl.NewWeightedBlendOitAccumulator(blendConfig())
	mustBlendBegin(t, a, 1, 1, 1, blackBackground(1))
	mustSubmitBlend(t, a, []impl.Fragment{
		makeFragment(0, 0, 0, 0.4, impl.Color{R: 1}),
		makeFragment(0, 0, 1, 0.4, impl.Color{G: 1}),
	})
	mustAccumulate(t, a)
	mustResolve(t, a)
	stats := a.Stats()
	if stats.Frames != 1 || stats.Submitted != 2 || stats.Accepted != 2 || stats.Dropped != 0 {
		t.Fatalf("Stats = %+v, want one frame with two accepted fragments", stats)
	}
	if stats.PixelsTouched != 1 {
		t.Fatalf("Stats.PixelsTouched = %d, want 1", stats.PixelsTouched)
	}
}

func TestSnapshotRestoreContinuesFrame(t *testing.T) {
	build := func() *impl.WeightedBlendOitAccumulator {
		a := impl.NewWeightedBlendOitAccumulator(blendConfig())
		mustBlendBegin(t, a, 4, 2, 2, flatBackground(4))
		mustSubmitBlend(t, a, []impl.Fragment{
			makeFragment(0, 0, 0, 0.4, impl.Color{R: 1}),
			makeFragment(1, 0, 1, 0.5, impl.Color{G: 1}),
			makeFragment(0, 1, 2, 0.6, impl.Color{B: 1}),
			makeFragment(1, 1, 3, 0.3, impl.Color{R: 0.2, G: 0.2, B: 0.2}),
		})
		mustAccumulate(t, a)
		return a
	}
	uninterrupted := build()
	want := mustResolve(t, uninterrupted)

	interrupted := build()
	data, err := interrupted.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewWeightedBlendOitAccumulator(impl.BlendConfig{})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != interrupted.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), interrupted.Config())
	}
	if restored.Pending() != interrupted.Pending() {
		t.Fatalf("restored Pending = %d, want %d", restored.Pending(), interrupted.Pending())
	}
	got := mustResolve(t, restored)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("restored frame = %+v, want %+v", got, want)
	}
	if restored.Stats() != uninterrupted.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), uninterrupted.Stats())
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	a := impl.NewWeightedBlendOitAccumulator(blendConfig())
	mustBlendBegin(t, a, 1, 1, 1, blackBackground(1))
	mustSubmitBlend(t, a, []impl.Fragment{makeFragment(0, 0, 0, 0.5, impl.Color{R: 1})})
	mustAccumulate(t, a)
	mustResolve(t, a)
	before, ok := a.Pixel(0, 0)
	if !ok {
		t.Fatal("no committed pixel before malformed restore")
	}
	if err := a.Restore([]byte("not-a-blend-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := a.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	after, ok := a.Pixel(0, 0)
	if !ok || after != before {
		t.Fatalf("pixel after malformed restore = %+v/%v, want %+v", after, ok, before)
	}
}

func TestResolveIsDeterministicAndRepeatable(t *testing.T) {
	run := func() impl.BlendFrame {
		a := impl.NewWeightedBlendOitAccumulator(blendConfig())
		mustBlendBegin(t, a, 6, 2, 1, flatBackground(2))
		mustSubmitBlend(t, a, []impl.Fragment{
			makeFragment(0, 0, 0, 0.3, impl.Color{R: 1}),
			makeFragment(1, 0, 1, 0.7, impl.Color{G: 1}),
		})
		mustAccumulate(t, a)
		return mustResolve(t, a)
	}
	first := run()
	second := run()
	if !reflect.DeepEqual(first, second) {
		t.Fatalf("identical fragments produced different frames")
	}
	a := impl.NewWeightedBlendOitAccumulator(blendConfig())
	mustBlendBegin(t, a, 6, 2, 1, flatBackground(2))
	mustSubmitBlend(t, a, []impl.Fragment{
		makeFragment(0, 0, 0, 0.3, impl.Color{R: 1}),
		makeFragment(1, 0, 1, 0.7, impl.Color{G: 1}),
	})
	mustAccumulate(t, a)
	once := mustResolve(t, a)
	twice := mustResolve(t, a)
	if !reflect.DeepEqual(once, twice) {
		t.Fatalf("repeated Resolve changed the frame: %+v vs %+v", once, twice)
	}
}
