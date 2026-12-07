package task

import (
	"errors"
	"math"
	"reflect"
	"testing"

	impl "gsb/batch66-go-game-render-03"
)

func newEvaluator() *impl.ThinFilmIridescenceEvaluator {
	return impl.NewThinFilmIridescenceEvaluator(impl.FilmConfig{
		BandCount:      8,
		IncidentEnergy: 1,
		SampleBudget:   16,
	})
}

func newBudgetEvaluator(budget int) *impl.ThinFilmIridescenceEvaluator {
	return impl.NewThinFilmIridescenceEvaluator(impl.FilmConfig{
		BandCount:      8,
		IncidentEnergy: 1,
		SampleBudget:   budget,
	})
}

func filmMaterial() impl.FilmMaterial {
	return impl.FilmMaterial{
		ID:              "film-a",
		IOR:             1.5,
		BaseReflectance: 0.35,
		ThicknessMinNm:  200,
		ThicknessMaxNm:  900,
	}
}

func flatMap(generation int, values ...float64) impl.ThicknessMap {
	return impl.ThicknessMap{
		Generation: generation,
		Width:      len(values),
		Height:     1,
		Samples:    values,
	}
}

func gridMap(generation int, width, height int, values []float64) impl.ThicknessMap {
	return impl.ThicknessMap{
		Generation: generation,
		Width:      width,
		Height:     height,
		Samples:    values,
	}
}

func mustMaterial(t *testing.T, e *impl.ThinFilmIridescenceEvaluator) {
	t.Helper()
	if err := e.RegisterMaterial(filmMaterial()); err != nil {
		t.Fatalf("RegisterMaterial failed: %v", err)
	}
}

func mustMap(t *testing.T, e *impl.ThinFilmIridescenceEvaluator, m impl.ThicknessMap) int {
	t.Helper()
	generation, err := e.SetThicknessMap(m)
	if err != nil {
		t.Fatalf("SetThicknessMap failed: %v", err)
	}
	return generation
}

func channelsClose(a, b impl.RGB) bool {
	return math.Abs(a.R-b.R) < 1e-12 && math.Abs(a.G-b.G) < 1e-12 && math.Abs(a.B-b.B) < 1e-12
}

func channelDelta(a, b impl.RGB) float64 {
	return math.Abs(a.R-b.R) + math.Abs(a.G-b.G) + math.Abs(a.B-b.B)
}

func TestRegisterMaterialValidation(t *testing.T) {
	e := newEvaluator()
	blank := filmMaterial()
	blank.ID = " "
	if err := e.RegisterMaterial(blank); !errors.Is(err, impl.ErrInvalidMaterial) {
		t.Fatalf("blank material id error = %v, want ErrInvalidMaterial", err)
	}
	lowIOR := filmMaterial()
	lowIOR.IOR = 0.9
	if err := e.RegisterMaterial(lowIOR); !errors.Is(err, impl.ErrInvalidMaterial) {
		t.Fatalf("low ior error = %v, want ErrInvalidMaterial", err)
	}
	noBase := filmMaterial()
	noBase.BaseReflectance = 0
	if err := e.RegisterMaterial(noBase); !errors.Is(err, impl.ErrInvalidMaterial) {
		t.Fatalf("zero base reflectance error = %v, want ErrInvalidMaterial", err)
	}
	inverted := filmMaterial()
	inverted.ThicknessMinNm = 800
	if err := e.RegisterMaterial(inverted); !errors.Is(err, impl.ErrInvalidMaterial) {
		t.Fatalf("inverted thickness range error = %v, want ErrInvalidMaterial", err)
	}
	if err := e.RegisterMaterial(filmMaterial()); err != nil {
		t.Fatalf("valid material failed: %v", err)
	}
	if err := e.RegisterMaterial(filmMaterial()); !errors.Is(err, impl.ErrMaterialExists) {
		t.Fatalf("duplicate material error = %v, want ErrMaterialExists", err)
	}
	if stats := e.Stats(); stats.Materials != 1 || stats.Bands != 8 {
		t.Fatalf("stats = %+v, want one material and eight bands", stats)
	}
}

func TestMaterialLookupAndConfig(t *testing.T) {
	e := newEvaluator()
	mustMaterial(t, e)
	stored, ok := e.Material("film-a")
	if !ok || stored.IOR != 1.5 || stored.ThicknessMaxNm != 900 {
		t.Fatalf("Material = %+v/%v, want the registered film", stored, ok)
	}
	if _, ok := e.Material("film-ghost"); ok {
		t.Fatal("unknown material was reported as registered")
	}
	cfg := e.Config()
	if cfg.BandCount != 8 || cfg.SampleBudget != 16 || cfg.IncidentEnergy != 1 {
		t.Fatalf("Config = %+v, want the constructor values", cfg)
	}
}

func TestSetBandCountBounds(t *testing.T) {
	e := newEvaluator()
	if err := e.SetBandCount(2); !errors.Is(err, impl.ErrBandCount) {
		t.Fatalf("two bands error = %v, want ErrBandCount", err)
	}
	if err := e.SetBandCount(65); !errors.Is(err, impl.ErrBandCount) {
		t.Fatalf("65 bands error = %v, want ErrBandCount", err)
	}
	if err := e.SetBandCount(3); err != nil {
		t.Fatalf("three bands failed: %v", err)
	}
	if e.BandCount() != 3 {
		t.Fatalf("BandCount = %d, want 3", e.BandCount())
	}
	if err := e.SetBandCount(64); err != nil {
		t.Fatalf("64 bands failed: %v", err)
	}
	if e.BandCount() != 64 {
		t.Fatalf("BandCount = %d, want 64", e.BandCount())
	}
}

func TestBandWavelengthsEvenlySpaced(t *testing.T) {
	e := newEvaluator()
	bands := e.BandWavelengths()
	if len(bands) != 8 {
		t.Fatalf("band count = %d, want 8", len(bands))
	}
	if bands[0] != 380 || bands[7] != 780 {
		t.Fatalf("band ends = %v/%v, want 380/780", bands[0], bands[7])
	}
	for i := 1; i < len(bands); i++ {
		if bands[i] <= bands[i-1] {
			t.Fatalf("bands are not ascending at %d: %v", i, bands)
		}
		if math.Abs((bands[i]-bands[i-1])-(400.0/7.0)) > 1e-9 {
			t.Fatalf("band step at %d = %v, want an even spacing", i, bands[i]-bands[i-1])
		}
	}
	if err := e.SetBandCount(4); err != nil {
		t.Fatalf("SetBandCount failed: %v", err)
	}
	if got := e.BandWavelengths(); len(got) != 4 || math.Abs(got[1]-got[0]-400.0/3.0) > 1e-9 {
		t.Fatalf("four band wavelengths = %v, want an even spacing", got)
	}
}

func TestThicknessMapValidationAndGeneration(t *testing.T) {
	e := newEvaluator()
	if _, err := e.SetThicknessMap(impl.ThicknessMap{Generation: 1, Width: 2, Height: 1, Samples: []float64{300}}); !errors.Is(err, impl.ErrInvalidMap) {
		t.Fatalf("short sample slice error = %v, want ErrInvalidMap", err)
	}
	if _, err := e.SetThicknessMap(impl.ThicknessMap{Generation: 1, Width: 0, Height: 1, Samples: nil}); !errors.Is(err, impl.ErrInvalidMap) {
		t.Fatalf("zero width error = %v, want ErrInvalidMap", err)
	}
	if _, err := e.SetThicknessMap(flatMap(0, 300)); !errors.Is(err, impl.ErrStaleMap) {
		t.Fatalf("generation zero error = %v, want ErrStaleMap", err)
	}
	if generation := mustMap(t, e, flatMap(1, 300)); generation != 1 {
		t.Fatalf("generation = %d, want 1", generation)
	}
	if _, err := e.SetThicknessMap(flatMap(1, 400)); !errors.Is(err, impl.ErrStaleMap) {
		t.Fatalf("repeated generation error = %v, want ErrStaleMap", err)
	}
	if generation := mustMap(t, e, flatMap(2, 500)); generation != 2 {
		t.Fatalf("generation = %d, want 2", generation)
	}
	if stats := e.Stats(); stats.Generation != 2 {
		t.Fatalf("stats generation = %d, want 2", stats.Generation)
	}
}

func TestThicknessAtRejectsOutOfRange(t *testing.T) {
	e := newEvaluator()
	if _, err := e.ThicknessAt(0.5, 0.5); !errors.Is(err, impl.ErrInvalidSample) {
		t.Fatalf("thickness without a map error = %v, want ErrInvalidSample", err)
	}
	mustMap(t, e, flatMap(1, 300, 600))
	first, err := e.ThicknessAt(0.25, 0.5)
	if err != nil || first != 300 {
		t.Fatalf("ThicknessAt = %v/%v, want 300", first, err)
	}
	second, err := e.ThicknessAt(0.75, 0.5)
	if err != nil || second != 600 {
		t.Fatalf("ThicknessAt = %v/%v, want 600", second, err)
	}
	if _, err := e.ThicknessAt(-0.01, 0.5); !errors.Is(err, impl.ErrInvalidSample) {
		t.Fatalf("negative u error = %v, want ErrInvalidSample", err)
	}
	if _, err := e.ThicknessAt(0.5, 1.01); !errors.Is(err, impl.ErrInvalidSample) {
		t.Fatalf("v above one error = %v, want ErrInvalidSample", err)
	}
}

func TestEvaluateThicknessClampsToMaterialBounds(t *testing.T) {
	e := newEvaluator()
	mustMaterial(t, e)
	below, err := e.EvaluateThickness("film-a", 100, 0.4)
	if err != nil {
		t.Fatalf("below range evaluation failed: %v", err)
	}
	atMin, err := e.EvaluateThickness("film-a", 200, 0.4)
	if err != nil {
		t.Fatalf("minimum evaluation failed: %v", err)
	}
	if !channelsClose(below, atMin) {
		t.Fatalf("below range colour = %+v, want it clamped to the minimum %+v", below, atMin)
	}
	above, err := e.EvaluateThickness("film-a", 5000, 0.4)
	if err != nil {
		t.Fatalf("above range evaluation failed: %v", err)
	}
	atMax, err := e.EvaluateThickness("film-a", 900, 0.4)
	if err != nil {
		t.Fatalf("maximum evaluation failed: %v", err)
	}
	if !channelsClose(above, atMax) {
		t.Fatalf("above range colour = %+v, want it clamped to the maximum %+v", above, atMax)
	}
	if _, err := e.EvaluateThickness("film-ghost", 400, 0.4); !errors.Is(err, impl.ErrMaterialNotFound) {
		t.Fatalf("unknown material error = %v, want ErrMaterialNotFound", err)
	}
}

func TestEvaluateThicknessBoundedByEnergy(t *testing.T) {
	e := impl.NewThinFilmIridescenceEvaluator(impl.FilmConfig{
		BandCount:      8,
		IncidentEnergy: 2,
		SampleBudget:   16,
	})
	mustMaterial(t, e)
	limit := 0.35 * 2
	for thickness := 250.0; thickness <= 850; thickness += 100 {
		for _, angle := range []float64{20, 45, 70} {
			rad := angle * math.Pi / 180
			color, err := e.EvaluateThickness("film-a", thickness, rad)
			if err != nil {
				t.Fatalf("EvaluateThickness(%v, %v) failed: %v", thickness, angle, err)
			}
			for _, channel := range []float64{color.R, color.G, color.B} {
				if channel < 0 || channel > limit+1e-12 {
					t.Fatalf("channel %v at %v nm and %v deg, want within [0, %v]", channel, thickness, angle, limit)
				}
			}
			again, err := e.EvaluateThickness("film-a", thickness, rad)
			if err != nil || !reflect.DeepEqual(color, again) {
				t.Fatalf("evaluation is not deterministic at %v nm: %+v vs %+v", thickness, color, again)
			}
		}
	}
}

func TestPeakWavelengthMovesLongerWithThickness(t *testing.T) {
	e := newEvaluator()
	mustMaterial(t, e)
	thin, err := e.PeakWavelength("film-a", 400, 30*math.Pi/180)
	if err != nil {
		t.Fatalf("thin film peak failed: %v", err)
	}
	thick, err := e.PeakWavelength("film-a", 800, 30*math.Pi/180)
	if err != nil {
		t.Fatalf("thick film peak failed: %v", err)
	}
	for _, peak := range []float64{thin, thick} {
		if peak < 380 || peak > 780 {
			t.Fatalf("peak wavelength %v outside the visible band table", peak)
		}
	}
	if thick <= thin {
		t.Fatalf("peak moved from %v to %v, want the thicker film to peak at a longer wavelength", thin, thick)
	}
}

func TestAngleChangesColor(t *testing.T) {
	e := newEvaluator()
	mustMaterial(t, e)
	front, err := e.EvaluateThickness("film-a", 450, 20*math.Pi/180)
	if err != nil {
		t.Fatalf("front evaluation failed: %v", err)
	}
	grazing, err := e.EvaluateThickness("film-a", 450, 70*math.Pi/180)
	if err != nil {
		t.Fatalf("grazing evaluation failed: %v", err)
	}
	if channelDelta(front, grazing) < 1e-9 {
		t.Fatalf("colour did not change with incidence angle: %+v vs %+v", front, grazing)
	}
}

func TestEvaluateSampleUsesMapAndCountsProgress(t *testing.T) {
	e := newEvaluator()
	mustMaterial(t, e)
	mustMap(t, e, gridMap(1, 2, 2, []float64{250, 350, 450, 550}))
	sample, err := e.EvaluateSample("film-a", 0, 0.4)
	if err != nil {
		t.Fatalf("EvaluateSample failed: %v", err)
	}
	if sample.Index != 0 || sample.MaterialID != "film-a" || sample.ThicknessNm != 250 || sample.Stale {
		t.Fatalf("sample = %+v, want the first map texel evaluated", sample)
	}
	expected, err := e.EvaluateThickness("film-a", 250, 0.4)
	if err != nil || !reflect.DeepEqual(sample.Color, expected) {
		t.Fatalf("sample colour = %+v, want %+v from the same thickness", sample.Color, expected)
	}
	corner, err := e.ThicknessAt(0.75, 0.75)
	if err != nil || corner != 550 {
		t.Fatalf("bottom right thickness = %v/%v, want 550", corner, err)
	}
	done, total := e.Progress()
	if done != 1 || total != 4 {
		t.Fatalf("progress = %d/%d, want 1/4", done, total)
	}
	if _, err := e.EvaluateSample("film-a", 9, 0.4); !errors.Is(err, impl.ErrInvalidSample) {
		t.Fatalf("out of range sample error = %v, want ErrInvalidSample", err)
	}
	if _, err := e.EvaluateSample("film-ghost", 0, 0.4); !errors.Is(err, impl.ErrMaterialNotFound) {
		t.Fatalf("unknown material sample error = %v, want ErrMaterialNotFound", err)
	}
	if stats := e.Stats(); stats.Evaluated != 1 || stats.Stale != 0 {
		t.Fatalf("stats = %+v, want one evaluated and no stale sample", stats)
	}
}

func TestSampleBudgetMarksStale(t *testing.T) {
	e := newBudgetEvaluator(2)
	mustMaterial(t, e)
	mustMap(t, e, gridMap(1, 2, 2, []float64{250, 350, 450, 550}))
	if _, err := e.EvaluateSample("film-a", 0, 0.4); err != nil {
		t.Fatalf("first sample failed: %v", err)
	}
	second, err := e.EvaluateSample("film-a", 1, 0.4)
	if err != nil {
		t.Fatalf("second sample failed: %v", err)
	}
	third, err := e.EvaluateSample("film-a", 2, 0.4)
	if !errors.Is(err, impl.ErrBudgetExhausted) {
		t.Fatalf("third sample error = %v, want ErrBudgetExhausted", err)
	}
	if !third.Stale {
		t.Fatalf("third sample = %+v, want it marked stale", third)
	}
	if !reflect.DeepEqual(third.Color, second.Color) {
		t.Fatalf("stale sample colour = %+v, want the previous colour %+v", third.Color, second.Color)
	}
	if _, err := e.EvaluateSample("film-a", 3, 0.4); !errors.Is(err, impl.ErrBudgetExhausted) {
		t.Fatalf("fourth sample error = %v, want ErrBudgetExhausted", err)
	}
	done, total := e.Progress()
	if done != 2 || total != 4 {
		t.Fatalf("progress = %d/%d, want 2/4", done, total)
	}
	if stats := e.Stats(); stats.Evaluated != 2 || stats.Stale != 2 {
		t.Fatalf("stats = %+v, want two evaluated and two stale samples", stats)
	}
}

func TestResetBudgetAllowsFreshEvaluation(t *testing.T) {
	e := newBudgetEvaluator(1)
	mustMaterial(t, e)
	mustMap(t, e, gridMap(1, 2, 2, []float64{250, 350, 450, 550}))
	if _, err := e.EvaluateSample("film-a", 0, 0.4); err != nil {
		t.Fatalf("first sample failed: %v", err)
	}
	if _, err := e.EvaluateSample("film-a", 1, 0.4); !errors.Is(err, impl.ErrBudgetExhausted) {
		t.Fatalf("over budget error = %v, want ErrBudgetExhausted", err)
	}
	if err := e.ResetBudget(); err != nil {
		t.Fatalf("ResetBudget failed: %v", err)
	}
	done, total := e.Progress()
	if done != 0 || total != 4 {
		t.Fatalf("progress after reset = %d/%d, want 0/4", done, total)
	}
	sample, err := e.EvaluateSample("film-a", 1, 0.4)
	if err != nil {
		t.Fatalf("sample after reset failed: %v", err)
	}
	if sample.Stale || sample.ThicknessNm != 350 {
		t.Fatalf("sample after reset = %+v, want the fresh second texel", sample)
	}
	if stats := e.Stats(); stats.Stale != 0 || stats.Evaluated != 1 {
		t.Fatalf("stats after reset = %+v, want one fresh evaluation", stats)
	}
}

func TestSnapshotRestoreContinuesBudget(t *testing.T) {
	e := newEvaluator()
	mustMaterial(t, e)
	mustMap(t, e, gridMap(1, 2, 2, []float64{250, 350, 450, 550}))
	if _, err := e.EvaluateSample("film-a", 0, 0.4); err != nil {
		t.Fatalf("first sample failed: %v", err)
	}
	data, err := e.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	original, err := e.EvaluateSample("film-a", 1, 0.4)
	if err != nil {
		t.Fatalf("original second sample failed: %v", err)
	}
	restored := newEvaluator()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	done, total := restored.Progress()
	if done != 1 || total != 4 {
		t.Fatalf("restored progress = %d/%d, want 1/4", done, total)
	}
	if _, ok := restored.Material("film-a"); !ok {
		t.Fatal("restore dropped the registered material")
	}
	thickness, err := restored.ThicknessAt(0.75, 0.75)
	if err != nil || thickness != 550 {
		t.Fatalf("restored map corner = %v/%v, want 550", thickness, err)
	}
	continued, err := restored.EvaluateSample("film-a", 1, 0.4)
	if err != nil {
		t.Fatalf("continued evaluation failed: %v", err)
	}
	if !reflect.DeepEqual(continued, original) {
		t.Fatalf("continued sample = %+v, want %+v", continued, original)
	}
}

func TestRestoreRejectsMalformedPayload(t *testing.T) {
	e := newEvaluator()
	mustMaterial(t, e)
	mustMap(t, e, flatMap(1, 300, 600))
	if _, err := e.EvaluateSample("film-a", 0, 0.4); err != nil {
		t.Fatalf("sample failed: %v", err)
	}
	before := e.Stats()
	if err := e.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := e.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if after := e.Stats(); after != before {
		t.Fatalf("stats after bad restore = %+v, want %+v", after, before)
	}
	if _, ok := e.Material("film-a"); !ok {
		t.Fatal("bad restore dropped the registered material")
	}
	if done, total := e.Progress(); done != 1 || total != 2 {
		t.Fatalf("progress after bad restore = %d/%d, want 1/2", done, total)
	}
}
