package verify_test

import (
	"errors"
	"math"
	"reflect"
	"testing"

	impl "gsb/batch66-go-game-render-03"
)

const tfSnapshotMagic = "gsb/batch66-go-game-render-03/thin-film-snapshot"

func tfEdgeConfig(budget int) impl.FilmConfig {
	return impl.FilmConfig{BandCount: 8, IncidentEnergy: 1, SampleBudget: budget}
}

func tfEdgeMaterial(id string) impl.FilmMaterial {
	return impl.FilmMaterial{
		ID:              id,
		IOR:             1.5,
		BaseReflectance: 0.35,
		ThicknessMinNm:  200,
		ThicknessMaxNm:  900,
	}
}

func tfMustRegister(t *testing.T, e *impl.ThinFilmIridescenceEvaluator, m impl.FilmMaterial) {
	t.Helper()
	if err := e.RegisterMaterial(m); err != nil {
		t.Fatalf("RegisterMaterial(%q): %v", m.ID, err)
	}
}

func tfMustMap(t *testing.T, e *impl.ThinFilmIridescenceEvaluator, m impl.ThicknessMap) int {
	t.Helper()
	gen, err := e.SetThicknessMap(m)
	if err != nil {
		t.Fatalf("SetThicknessMap: %v", err)
	}
	return gen
}

func tfCloseRGB(a, b impl.RGB, tol float64) bool {
	return math.Abs(a.R-b.R) <= tol && math.Abs(a.G-b.G) <= tol && math.Abs(a.B-b.B) <= tol
}

func TestEdgeMaterialValidationContract(t *testing.T) {
	e := impl.NewThinFilmIridescenceEvaluator(tfEdgeConfig(16))

	cases := []struct {
		name string
		mut  func(*impl.FilmMaterial)
		want error
	}{
		{"blank id", func(m *impl.FilmMaterial) { m.ID = "   " }, impl.ErrInvalidMaterial},
		{"zero ior", func(m *impl.FilmMaterial) { m.IOR = 0 }, impl.ErrInvalidMaterial},
		{"sub-one ior", func(m *impl.FilmMaterial) { m.IOR = 0.99 }, impl.ErrInvalidMaterial},
		{"zero base", func(m *impl.FilmMaterial) { m.BaseReflectance = 0 }, impl.ErrInvalidMaterial},
		{"negative base", func(m *impl.FilmMaterial) { m.BaseReflectance = -0.1 }, impl.ErrInvalidMaterial},
		{"base above one", func(m *impl.FilmMaterial) { m.BaseReflectance = 1.01 }, impl.ErrInvalidMaterial},
		{"zero min", func(m *impl.FilmMaterial) { m.ThicknessMinNm = 0 }, impl.ErrInvalidMaterial},
		{"negative min", func(m *impl.FilmMaterial) { m.ThicknessMinNm = -50 }, impl.ErrInvalidMaterial},
		{"inverted range", func(m *impl.FilmMaterial) { m.ThicknessMinNm = 950 }, impl.ErrInvalidMaterial},
		{"fixture high window above red edge", func(m *impl.FilmMaterial) {
			m.ThicknessMinNm = 800
			m.ThicknessMaxNm = 900
		}, impl.ErrInvalidMaterial},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := tfEdgeMaterial("bad-" + tc.name)
			tc.mut(&m)
			if err := e.RegisterMaterial(m); !errors.Is(err, tc.want) {
				t.Fatalf("RegisterMaterial = %v, want %v", err, tc.want)
			}
		})
	}

	valid := tfEdgeMaterial("film-ok")
	valid.IOR = 1.0
	valid.BaseReflectance = 1.0
	valid.ThicknessMinNm = 380
	valid.ThicknessMaxNm = 780
	tfMustRegister(t, e, valid)
	if _, ok := e.Material("film-ok"); !ok {
		t.Fatal("valid boundary material not stored")
	}
	tfMustRegister(t, e, tfEdgeMaterial("film-a"))
	if err := e.RegisterMaterial(tfEdgeMaterial("film-a")); !errors.Is(err, impl.ErrMaterialExists) {
		t.Fatalf("duplicate = %v, want ErrMaterialExists", err)
	}
	if _, ok := e.Material("ghost"); ok {
		t.Fatal("unknown material reported")
	}
	if _, err := e.EvaluateThickness("ghost", 400, 0.4); !errors.Is(err, impl.ErrMaterialNotFound) {
		t.Fatalf("unknown evaluate = %v, want ErrMaterialNotFound", err)
	}
	if _, err := e.EvaluateSample("ghost", 0, 0.4); !errors.Is(err, impl.ErrMaterialNotFound) {
		t.Fatalf("unknown sample = %v, want ErrMaterialNotFound", err)
	}
	if st := e.Stats(); st.Materials != 2 {
		t.Fatalf("Materials = %d, want 2 (invalid registrations must not store)", st.Materials)
	}
}

func TestEdgeBandTableAndCopy(t *testing.T) {
	e := impl.NewThinFilmIridescenceEvaluator(tfEdgeConfig(16))
	if got := e.BandCount(); got != 8 || len(e.BandWavelengths()) != 8 {
		t.Fatalf("default bands = %d/%d", e.BandCount(), len(e.BandWavelengths()))
	}
	for _, n := range []int{3, 64} {
		if err := e.SetBandCount(n); err != nil {
			t.Fatalf("SetBandCount(%d): %v", n, err)
		}
		b := e.BandWavelengths()
		if len(b) != n || b[0] != 380 || b[n-1] != 780 {
			t.Fatalf("n=%d endpoints wrong: %v", n, b)
		}
		step := 400.0 / float64(n-1)
		for i := 1; i < n; i++ {
			if math.Abs((b[i]-b[i-1])-step) > 1e-9 {
				t.Fatalf("n=%d step at %d = %v want %v", n, i, b[i]-b[i-1], step)
			}
		}
	}
	if err := e.SetBandCount(2); !errors.Is(err, impl.ErrBandCount) {
		t.Fatalf("2 bands = %v, want ErrBandCount", err)
	}
	if err := e.SetBandCount(65); !errors.Is(err, impl.ErrBandCount) {
		t.Fatalf("65 bands = %v, want ErrBandCount", err)
	}
	if e.BandCount() != 64 {
		t.Fatalf("failed SetBandCount mutated count to %d", e.BandCount())
	}
	b := e.BandWavelengths()
	b[0] = -1
	if again := e.BandWavelengths(); again[0] != 380 {
		t.Fatal("BandWavelengths returned an internal slice alias")
	}
}

func TestEdgeMapGenerationAndNearestTexel(t *testing.T) {
	e := impl.NewThinFilmIridescenceEvaluator(tfEdgeConfig(16))
	if _, err := e.ThicknessAt(0.5, 0.5); !errors.Is(err, impl.ErrInvalidSample) {
		t.Fatalf("ThicknessAt without map = %v, want ErrInvalidSample", err)
	}
	if _, err := e.SetThicknessMap(impl.ThicknessMap{Generation: 1, Width: 2, Height: 1, Samples: []float64{300}}); !errors.Is(err, impl.ErrInvalidMap) {
		t.Fatalf("short samples = %v, want ErrInvalidMap", err)
	}
	if _, err := e.SetThicknessMap(impl.ThicknessMap{Generation: 1, Width: 0, Height: 1}); !errors.Is(err, impl.ErrInvalidMap) {
		t.Fatalf("zero width = %v, want ErrInvalidMap", err)
	}
	if _, err := e.SetThicknessMap(impl.ThicknessMap{Generation: 0, Width: 1, Height: 1, Samples: []float64{1}}); !errors.Is(err, impl.ErrStaleMap) {
		t.Fatalf("generation zero = %v, want ErrStaleMap", err)
	}
	if g := tfMustMap(t, e, impl.ThicknessMap{Generation: 1, Width: 2, Height: 1, Samples: []float64{300, 600}}); g != 1 {
		t.Fatalf("installed generation = %d", g)
	}
	if _, err := e.SetThicknessMap(impl.ThicknessMap{Generation: 1, Width: 2, Height: 1, Samples: []float64{400, 700}}); !errors.Is(err, impl.ErrStaleMap) {
		t.Fatalf("equal generation = %v, want ErrStaleMap", err)
	}
	first, err := e.ThicknessAt(0.25, 0.5)
	if err != nil || first != 300 {
		t.Fatalf("u=0.25 = %v/%v want 300", first, err)
	}
	second, err := e.ThicknessAt(0.75, 0.5)
	if err != nil || second != 600 {
		t.Fatalf("u=0.75 = %v/%v want 600", second, err)
	}
	for _, uv := range [][2]float64{{-0.01, 0.5}, {1.01, 0.5}, {0.5, -0.01}, {0.5, 1.01}} {
		if _, err := e.ThicknessAt(uv[0], uv[1]); !errors.Is(err, impl.ErrInvalidSample) {
			t.Fatalf("ThicknessAt(%v,%v) = %v want ErrInvalidSample", uv[0], uv[1], err)
		}
	}

	// New generation replaces old data; old generation is unreadable.
	tfMustMap(t, e, impl.ThicknessMap{Generation: 2, Width: 3, Height: 2, Samples: []float64{
		10, 20, 30, 40, 50, 60,
	}})
	corners := map[[2]float64]float64{
		{0, 0}:       10,
		{0.99, 0}:    30,
		{0, 0.99}:    40,
		{0.99, 0.99}: 60,
		{0.5, 0.5}:   50, // floor(0.5*3)=1 col, floor(0.5*2)=1 row -> idx 1*3+1 = samples[4] = 50
	}
	for uv, want := range corners {
		got, err := e.ThicknessAt(uv[0], uv[1])
		if err != nil || got != want {
			t.Fatalf("ThicknessAt%v = %v/%v want %v", uv, got, err, want)
		}
	}
	if _, err := e.SetThicknessMap(impl.ThicknessMap{Generation: 1, Width: 2, Height: 1, Samples: []float64{300, 600}}); !errors.Is(err, impl.ErrStaleMap) {
		t.Fatalf("old generation after upgrade = %v, want ErrStaleMap", err)
	}
}

func TestEdgePhysicsRulesAndBounds(t *testing.T) {
	e := impl.NewThinFilmIridescenceEvaluator(impl.FilmConfig{BandCount: 8, IncidentEnergy: 1, SampleBudget: 16})
	tfMustRegister(t, e, tfEdgeMaterial("film-a"))
	rad := func(deg float64) float64 { return deg * math.Pi / 180 }

	// Rule 6: zero thickness is exactly the neutral base reflection.
	zero, err := e.EvaluateThickness("film-a", 0, 0.4)
	if err != nil || zero != (impl.RGB{R: 0.35, G: 0.35, B: 0.35}) {
		t.Fatalf("zero thickness = %+v/%v want exact base 0.35", zero, err)
	}
	// Rule 5: clamping to material bounds.
	below, _ := e.EvaluateThickness("film-a", 100, 0.4)
	atMin, _ := e.EvaluateThickness("film-a", 200, 0.4)
	above, _ := e.EvaluateThickness("film-a", 5000, 0.4)
	atMax, _ := e.EvaluateThickness("film-a", 900, 0.4)
	if !reflect.DeepEqual(below, atMin) || !reflect.DeepEqual(above, atMax) {
		t.Fatalf("clamp equality failed: below=%+v atMin=%+v above=%+v atMax=%+v", below, atMin, above, atMax)
	}
	// Rule 5 critical fallback at the exact grazing boundary.
	crit, err := e.EvaluateThickness("film-a", 400, math.Pi/2)
	if err != nil || crit != (impl.RGB{R: 0.35, G: 0.35, B: 0.35}) {
		t.Fatalf("critical sample = %+v/%v want neutral base", crit, err)
	}
	// Angle changes the colour while staying in the interference regime.
	front, _ := e.EvaluateThickness("film-a", 450, rad(20))
	grazing, _ := e.EvaluateThickness("film-a", 450, rad(70))
	if tfChannelL1(front, grazing) < 1e-9 {
		t.Fatalf("angle did not change colour: %+v vs %+v", front, grazing)
	}
	// Rule 10: peak is a table band, inside visible, red-shifts 400 -> 800.
	for _, n := range []int{3, 4, 8, 16, 64} {
		if err := e.SetBandCount(n); err != nil {
			t.Fatalf("SetBandCount(%d): %v", n, err)
		}
		bands := e.BandWavelengths()
		p400, err := e.PeakWavelength("film-a", 400, rad(30))
		if err != nil {
			t.Fatal(err)
		}
		p800, err := e.PeakWavelength("film-a", 800, rad(30))
		if err != nil {
			t.Fatal(err)
		}
		if !tfContainsFloat(bands, p400) || !tfContainsFloat(bands, p800) {
			t.Fatalf("n=%d peaks %v/%v not table bands %v", n, p400, p800, bands)
		}
		if p800 <= p400 {
			t.Fatalf("n=%d peak did not red-shift: 400->%v 800->%v", n, p400, p800)
		}
	}

	// Rule 9: energy ceiling and determinism across band counts/energies.
	for _, n := range []int{3, 8, 32, 64} {
		ee := impl.NewThinFilmIridescenceEvaluator(impl.FilmConfig{BandCount: n, IncidentEnergy: 2, SampleBudget: 16})
		tfMustRegister(t, ee, tfEdgeMaterial("film-a"))
		limit := 0.35 * 2
		for d := 200.0; d <= 900; d += 50 {
			for _, ang := range []float64{0, 0.4, rad(30), rad(70)} {
				c1, err := ee.EvaluateThickness("film-a", d, ang)
				if err != nil {
					t.Fatal(err)
				}
				c2, _ := ee.EvaluateThickness("film-a", d, ang)
				if !reflect.DeepEqual(c1, c2) {
					t.Fatalf("non-deterministic at n=%d d=%v ang=%v", n, d, ang)
				}
				for _, ch := range []float64{c1.R, c1.G, c1.B} {
					if ch < -1e-12 || ch > limit+1e-12 {
						t.Fatalf("channel %v out of [0,%v] at n=%d d=%v ang=%v color=%+v", ch, limit, n, d, ang, c1)
					}
				}
			}
		}
	}
}

func TestEdgeSampleBudgetSemantics(t *testing.T) {
	// Zero budget: every sample is stale.
	z := impl.NewThinFilmIridescenceEvaluator(impl.FilmConfig{BandCount: 8, IncidentEnergy: 1, SampleBudget: 0})
	tfMustRegister(t, z, tfEdgeMaterial("film-a"))
	tfMustMap(t, z, impl.ThicknessMap{Generation: 1, Width: 1, Height: 2, Samples: []float64{100, 200}})
	s, err := z.EvaluateSample("film-a", 0, 0.4)
	if !errors.Is(err, impl.ErrBudgetExhausted) || !s.Stale {
		t.Fatalf("zero budget sample = %+v/%v want stale ErrBudgetExhausted", s, err)
	}
	if st := z.Stats(); st.Evaluated != 0 || st.Stale != 1 {
		t.Fatalf("zero budget stats = %+v", st)
	}

	// EvaluateThickness never consumes the sample budget.
	b1 := impl.NewThinFilmIridescenceEvaluator(impl.FilmConfig{BandCount: 8, IncidentEnergy: 1, SampleBudget: 1})
	tfMustRegister(t, b1, tfEdgeMaterial("film-a"))
	tfMustMap(t, b1, impl.ThicknessMap{Generation: 1, Width: 1, Height: 2, Samples: []float64{250, 350}})
	for i := 0; i < 50; i++ {
		if _, err := b1.EvaluateThickness("film-a", 400, 0.4); err != nil {
			t.Fatal(err)
		}
	}
	ok, err := b1.EvaluateSample("film-a", 0, 0.4)
	if err != nil || ok.Stale {
		t.Fatalf("EvaluateThickness consumed budget: sample=%+v err=%v", ok, err)
	}

	// Validation errors do not consume budget.
	if _, err := b1.EvaluateSample("film-a", 9, 0.4); !errors.Is(err, impl.ErrInvalidSample) {
		t.Fatalf("bad index = %v want ErrInvalidSample", err)
	}
	if _, err := b1.EvaluateSample("ghost", 0, 0.4); !errors.Is(err, impl.ErrMaterialNotFound) {
		t.Fatalf("ghost = %v want ErrMaterialNotFound", err)
	}

	// Stale samples hold the previous successful colour; reset clears all.
	b3 := impl.NewThinFilmIridescenceEvaluator(impl.FilmConfig{BandCount: 8, IncidentEnergy: 1, SampleBudget: 1})
	tfMustRegister(t, b3, tfEdgeMaterial("film-a"))
	tfMustMap(t, b3, impl.ThicknessMap{Generation: 1, Width: 1, Height: 3, Samples: []float64{250, 350, 450}})
	first, err := b3.EvaluateSample("film-a", 0, 0.4)
	if err != nil {
		t.Fatal(err)
	}
	stale1, err := b3.EvaluateSample("film-a", 1, 0.4)
	if !errors.Is(err, impl.ErrBudgetExhausted) || !stale1.Stale || !reflect.DeepEqual(stale1.Color, first.Color) {
		t.Fatalf("stale1 = %+v/%v want held first colour", stale1, err)
	}
	stale2, err := b3.EvaluateSample("film-a", 2, 0.4)
	if !errors.Is(err, impl.ErrBudgetExhausted) || !stale2.Stale || !reflect.DeepEqual(stale2.Color, first.Color) {
		t.Fatalf("stale2 = %+v/%v want held first colour", stale2, err)
	}
	if done, total := b3.Progress(); done != 1 || total != 3 {
		t.Fatalf("progress = %d/%d want 1/3", done, total)
	}
	if st := b3.Stats(); st.Evaluated != 1 || st.Stale != 2 {
		t.Fatalf("stats = %+v want Evaluated1 Stale2", st)
	}
	if err := b3.ResetBudget(); err != nil {
		t.Fatal(err)
	}
	if done, total := b3.Progress(); done != 0 || total != 3 {
		t.Fatalf("progress after reset = %d/%d want 0/3", done, total)
	}
	if st := b3.Stats(); st.Evaluated != 0 || st.Stale != 0 {
		t.Fatalf("stats after reset = %+v", st)
	}
	fresh, err := b3.EvaluateSample("film-a", 2, 0.4)
	if err != nil || fresh.Stale || fresh.ThicknessNm != 450 {
		t.Fatalf("fresh after reset = %+v/%v", fresh, err)
	}
}

func TestEdgeSnapshotRestoreRoundtripAndAtomicBadPayload(t *testing.T) {
	e := impl.NewThinFilmIridescenceEvaluator(impl.FilmConfig{BandCount: 8, IncidentEnergy: 1, SampleBudget: 10})
	tfMustRegister(t, e, tfEdgeMaterial("film-a"))
	filmB := tfEdgeMaterial("film-b")
	filmB.IOR = 2.0
	filmB.BaseReflectance = 0.5
	filmB.ThicknessMinNm = 100
	filmB.ThicknessMaxNm = 800
	tfMustRegister(t, e, filmB)
	if err := e.SetBandCount(5); err != nil {
		t.Fatal(err)
	}
	tfMustMap(t, e, impl.ThicknessMap{Generation: 7, Width: 3, Height: 2, Samples: []float64{
		100, 200, 300, 400, 500, 600,
	}})
	if _, err := e.EvaluateSample("film-a", 0, 0.4); err != nil {
		t.Fatal(err)
	}
	if _, err := e.EvaluateSample("film-b", 1, 0.5); err != nil {
		t.Fatal(err)
	}
	data, err := e.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	dataAgain, err := e.Snapshot()
	if err != nil || !reflect.DeepEqual(data, dataAgain) {
		t.Fatal("snapshot bytes are not deterministic")
	}

	// Restore into a fresh evaluator with a different constructor band count
	// and a budget large enough to continue past the snapshotted cursor; the
	// snapshot's band count (5) overrides the constructor value. Energy must
	// match the original so continued colours compare DeepEqual.
	restored := impl.NewThinFilmIridescenceEvaluator(impl.FilmConfig{BandCount: 64, IncidentEnergy: 1, SampleBudget: 16})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if restored.BandCount() != 5 || len(restored.BandWavelengths()) != 5 {
		t.Fatalf("restored bands = %d", restored.BandCount())
	}
	if b := restored.BandWavelengths(); b[0] != 380 || b[4] != 780 {
		t.Fatalf("restored wavelengths = %v", b)
	}
	if m, ok := restored.Material("film-a"); !ok || m.IOR != 1.5 {
		t.Fatalf("film-a missing/wrong: %+v %v", m, ok)
	}
	if m, ok := restored.Material("film-b"); !ok || m.IOR != 2.0 || m.BaseReflectance != 0.5 {
		t.Fatalf("film-b missing/wrong: %+v %v", m, ok)
	}
	if done, total := restored.Progress(); done != 2 || total != 6 {
		t.Fatalf("restored progress = %d/%d want 2/6", done, total)
	}
	if st := restored.Stats(); st != (impl.FilmStats{Materials: 2, Bands: 5, Evaluated: 2, Stale: 0, Generation: 7}) {
		t.Fatalf("restored stats = %+v", st)
	}
	if th, err := restored.ThicknessAt(0.99, 0.99); err != nil || th != 600 {
		t.Fatalf("restored corner = %v/%v want 600", th, err)
	}
	// Continue from the next sample; result must match the original evaluator.
	origNext, err := e.EvaluateSample("film-a", 2, 0.4)
	if err != nil {
		t.Fatal(err)
	}
	contNext, err := restored.EvaluateSample("film-a", 2, 0.4)
	if err != nil {
		t.Fatalf("continued eval: %v", err)
	}
	if !reflect.DeepEqual(contNext, origNext) {
		t.Fatalf("continued sample %+v != original %+v", contNext, origNext)
	}

	// Malformed payloads must be rejected and leave state untouched.
	before := e.Stats()
	badPayloads := [][]byte{
		nil,
		[]byte("broken"),
		[]byte("{}"),
		[]byte(`{"format":"other","version":1}`),
		[]byte(`{"format":"` + tfSnapshotMagic + `","version":99}`),
		[]byte(`{"format":"` + tfSnapshotMagic + `","version":1,"band_count":2}`),
		[]byte(`{"format":"` + tfSnapshotMagic + `","version":1,"band_count":8,"materials":[{"ID":"","IOR":1.5,"BaseReflectance":0.35,"ThicknessMinNm":200,"ThicknessMaxNm":900}]}`),
		[]byte(`{"format":"` + tfSnapshotMagic + `","version":1,"band_count":8,"map_present":true,"map":{"generation":1,"width":2,"height":2,"samples":[1,2,3]}}`),
		[]byte(`{not json`),
	}
	for i, bad := range badPayloads {
		if err := e.Restore(bad); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("bad payload #%d Restore = %v, want ErrBadSnapshot", i, err)
		}
		if after := e.Stats(); after != before {
			t.Fatalf("bad payload #%d mutated stats: before=%+v after=%+v", i, before, after)
		}
		if _, ok := e.Material("film-a"); !ok {
			t.Fatalf("bad payload #%d dropped materials", i)
		}
		if done, total := e.Progress(); done != before.Evaluated || total != 6 {
			t.Fatalf("bad payload #%d changed progress %d/%d", i, done, total)
		}
	}
}

func TestEdgeSnapshotPreservesStaleState(t *testing.T) {
	e := impl.NewThinFilmIridescenceEvaluator(impl.FilmConfig{BandCount: 8, IncidentEnergy: 1, SampleBudget: 1})
	tfMustRegister(t, e, tfEdgeMaterial("film-a"))
	tfMustMap(t, e, impl.ThicknessMap{Generation: 1, Width: 1, Height: 2, Samples: []float64{250, 350}})
	first, err := e.EvaluateSample("film-a", 0, 0.4)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.EvaluateSample("film-a", 1, 0.4); !errors.Is(err, impl.ErrBudgetExhausted) {
		t.Fatal("expected exhaustion")
	}
	data, err := e.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	r := impl.NewThinFilmIridescenceEvaluator(impl.FilmConfig{BandCount: 8, IncidentEnergy: 1, SampleBudget: 1})
	if err := r.Restore(data); err != nil {
		t.Fatal(err)
	}
	if st := r.Stats(); st.Evaluated != 1 || st.Stale != 1 {
		t.Fatalf("restored stale stats = %+v", st)
	}
	stale, err := r.EvaluateSample("film-a", 1, 0.4)
	if !errors.Is(err, impl.ErrBudgetExhausted) || !stale.Stale || !reflect.DeepEqual(stale.Color, first.Color) {
		t.Fatalf("post-restore stale = %+v/%v want held colour %+v", stale, err, first.Color)
	}
}

func TestEdgeOrderIndependentPerSampleColour(t *testing.T) {
	values := []float64{250, 350, 450, 550}
	newEval := func(budget int) *impl.ThinFilmIridescenceEvaluator {
		e := impl.NewThinFilmIridescenceEvaluator(impl.FilmConfig{BandCount: 8, IncidentEnergy: 1, SampleBudget: budget})
		tfMustRegister(t, e, tfEdgeMaterial("film-a"))
		tfMustMap(t, e, impl.ThicknessMap{Generation: 1, Width: 2, Height: 2, Samples: values})
		return e
	}
	forward := newEval(16)
	reverse := newEval(16)
	for i := 0; i < 4; i++ {
		if _, err := forward.EvaluateSample("film-a", i, 0.4); err != nil {
			t.Fatal(err)
		}
	}
	for i := 3; i >= 0; i-- {
		s, err := reverse.EvaluateSample("film-a", i, 0.4)
		if err != nil {
			t.Fatal(err)
		}
		want, _ := forward.EvaluateThickness("film-a", values[i], 0.4)
		if !reflect.DeepEqual(s.Color, want) {
			t.Fatalf("index %d colour %+v != direct %+v", i, s.Color, want)
		}
	}
}

func tfChannelL1(a, b impl.RGB) float64 {
	return math.Abs(a.R-b.R) + math.Abs(a.G-b.G) + math.Abs(a.B-b.B)
}

func tfContainsFloat(xs []float64, want float64) bool {
	for _, x := range xs {
		if x == want {
			return true
		}
	}
	return false
}
