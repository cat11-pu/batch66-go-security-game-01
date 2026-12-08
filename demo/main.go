// Command demo prints the reproducible acceptance figures for the
// thin-film iridescence evaluator using only its public API.
//
//	go run ./demo
package main

import (
	"errors"
	"fmt"
	"math"
	"os"
	"reflect"

	impl "gsb/batch66-go-game-render-03"
)

func must(err error) {
	if err != nil {
		fmt.Fprintf(os.Stderr, "unexpected error: %v\n", err)
		os.Exit(1)
	}
}

func deg(v float64) float64 { return v * math.Pi / 180 }

func line(title string) {
	fmt.Println()
	fmt.Println("----------------------------------------------------------------------")
	fmt.Println(title)
	fmt.Println("----------------------------------------------------------------------")
}

func main() {
	mat := impl.FilmMaterial{
		ID:              "film-a",
		IOR:             1.5,
		BaseReflectance: 0.35,
		ThicknessMinNm:  200,
		ThicknessMaxNm:  900,
	}
	cfg := impl.FilmConfig{BandCount: 8, IncidentEnergy: 1, SampleBudget: 16}
	e := impl.NewThinFilmIridescenceEvaluator(cfg)
	must(e.RegisterMaterial(mat))

	fmt.Println("Thin-film iridescence evaluator - acceptance figures")
	fmt.Printf("config: bands=%d energy=%.2f budget=%d | material %+v\n",
		cfg.BandCount, cfg.IncidentEnergy, cfg.SampleBudget, mat)
	fmt.Printf("band wavelengths (nm): %v\n", e.BandWavelengths())

	// [1] Peak wavelengths at 400 nm and 800 nm (same scenario as the
	// official TestPeakWavelengthMovesLongerWithThickness: 30 deg).
	line("[1] Peak wavelength vs thickness (incidence 30 deg)")
	peak400, err := e.PeakWavelength("film-a", 400, deg(30))
	must(err)
	peak800, err := e.PeakWavelength("film-a", 800, deg(30))
	must(err)
	fmt.Printf("PeakWavelength(400 nm) = %.6f nm\n", peak400)
	fmt.Printf("PeakWavelength(800 nm) = %.6f nm\n", peak800)
	fmt.Printf("red shift 800-400      = %.6f nm (monotonic longer-wave: %v)\n",
		peak800-peak400, peak800 > peak400)
	for _, d := range []float64{200, 300, 400, 500, 600, 700, 800, 900} {
		p, perr := e.PeakWavelength("film-a", d, deg(30))
		must(perr)
		fmt.Printf("  d=%3.0f nm -> peak band %8.3f nm\n", d, p)
	}

	// [2] Channel difference before/after the grazing transition (same pair
	// as the official TestAngleChangesColor: 450 nm, 20 deg vs 70 deg).
	line("[2] Grazing angle channel difference (thickness 450 nm)")
	front, err := e.EvaluateThickness("film-a", 450, deg(20))
	must(err)
	grazing, err := e.EvaluateThickness("film-a", 450, deg(70))
	must(err)
	fmt.Printf("colour @20 deg: R=%.12f G=%.12f B=%.12f\n", front.R, front.G, front.B)
	fmt.Printf("colour @70 deg: R=%.12f G=%.12f B=%.12f\n", grazing.R, grazing.G, grazing.B)
	dR := math.Abs(front.R - grazing.R)
	dG := math.Abs(front.G - grazing.G)
	dB := math.Abs(front.B - grazing.B)
	fmt.Printf("per-channel |delta|: dR=%.9f dG=%.9f dB=%.9f\n", dR, dG, dB)
	fmt.Printf("L1 channel difference = %.9f\n", dR+dG+dB)
	normal, err := e.EvaluateThickness("film-a", 450, 0)
	must(err)
	nearGrazing, err := e.EvaluateThickness("film-a", 450, deg(89))
	must(err)
	fmt.Printf("colour @0 deg (normal): R=%.12f G=%.12f B=%.12f\n", normal.R, normal.G, normal.B)
	fmt.Printf("colour @89 deg (near grazing): R=%.12f G=%.12f B=%.12f\n", nearGrazing.R, nearGrazing.G, nearGrazing.B)
	fmt.Printf("L1 delta 0 vs 89 deg = %.9f\n",
		math.Abs(normal.R-nearGrazing.R)+math.Abs(normal.G-nearGrazing.G)+math.Abs(normal.B-nearGrazing.B))

	// [3] Budget exhaustion: canonical budget=2 over a 2x2 map.
	line("[3] Budget exhaustion -> Stale count and resume position (budget=2, 2x2 map)")
	b2 := impl.NewThinFilmIridescenceEvaluator(impl.FilmConfig{BandCount: 8, IncidentEnergy: 1, SampleBudget: 2})
	must(b2.RegisterMaterial(mat))
	gen, err := b2.SetThicknessMap(impl.ThicknessMap{
		Generation: 1, Width: 2, Height: 2, Samples: []float64{250, 350, 450, 550},
	})
	must(err)
	fmt.Printf("map installed generation=%d samples=4\n", gen)
	s0, err := b2.EvaluateSample("film-a", 0, 0.4)
	must(err)
	s1, err := b2.EvaluateSample("film-a", 1, 0.4)
	must(err)
	s2, err2 := b2.EvaluateSample("film-a", 2, 0.4)
	s3, err3 := b2.EvaluateSample("film-a", 3, 0.4)
	fmt.Printf("sample0 ok: stale=%v color=%+v thickness=%.0f\n", s0.Stale, s0.Color, s0.ThicknessNm)
	fmt.Printf("sample1 ok: stale=%v color=%+v thickness=%.0f\n", s1.Stale, s1.Color, s1.ThicknessNm)
	fmt.Printf("sample2: err=%v stale=%v color==sample1.color=%v\n", err2, s2.Stale, reflect.DeepEqual(s2.Color, s1.Color))
	fmt.Printf("sample3: err=%v stale=%v color==sample1.color=%v\n", err3, s3.Stale, reflect.DeepEqual(s3.Color, s1.Color))
	done, total := b2.Progress()
	st := b2.Stats()
	fmt.Printf("Progress() = %d/%d (successful samples / map texels)\n", done, total)
	fmt.Printf("Stats() = %+v (Evaluated=%d Stale=%d)\n", st, st.Evaluated, st.Stale)
	fmt.Printf("exhaustion resume cursor: next sequential index = %d; "+
		"ResetBudget() returns Progress to", st.Evaluated)
	must(b2.ResetBudget())
	done, total = b2.Progress()
	fmt.Printf(" %d/%d and clears %d stale marks\n", done, total, st.Stale)
	fresh, err := b2.EvaluateSample("film-a", 1, 0.4)
	must(err)
	fmt.Printf("after reset, EvaluateSample(index=1): stale=%v thickness=%.0f color==original sample1=%v\n",
		fresh.Stale, fresh.ThicknessNm, reflect.DeepEqual(fresh.Color, s1.Color))

	// [3b] Larger frame: budget=4 over a 4x4 = 16 texel map.
	line("[3b] Full-frame budget (budget=4, 4x4=16 texels, angle 0.4 rad)")
	b4 := impl.NewThinFilmIridescenceEvaluator(impl.FilmConfig{BandCount: 8, IncidentEnergy: 1, SampleBudget: 4})
	must(b4.RegisterMaterial(mat))
	values := make([]float64, 16)
	for i := range values {
		values[i] = 200 + 50*float64(i) // 200..950 nm (clamped to 900 by the material)
	}
	_, err = b4.SetThicknessMap(impl.ThicknessMap{Generation: 1, Width: 4, Height: 4, Samples: values})
	must(err)
	okCount, staleCount := 0, 0
	var lastOK impl.FilmSample
	for i := 0; i < 16; i++ {
		s, serr := b4.EvaluateSample("film-a", i, 0.4)
		if errors.Is(serr, impl.ErrBudgetExhausted) {
			staleCount++
			if !s.Stale || !reflect.DeepEqual(s.Color, lastOK.Color) {
				fmt.Printf("  stale sample %d did not hold the last colour\n", i)
				os.Exit(1)
			}
			continue
		}
		must(serr)
		okCount++
		lastOK = s
	}
	done, total = b4.Progress()
	st = b4.Stats()
	fmt.Printf("successful=%d stale=%d Progress=%d/%d Stats{Evaluated=%d Stale=%d Generation=%d}\n",
		okCount, staleCount, done, total, st.Evaluated, st.Stale, st.Generation)
	fmt.Printf("Stale count at exhaustion = %d; continuation position (next unevaluated index) = %d\n",
		staleCount, st.Evaluated)

	// [3c] Snapshot/restore continues from the next sample without re-eval.
	line("[3c] Snapshot/restore continuation (budget 16, 2x2 map)")
	sn := impl.NewThinFilmIridescenceEvaluator(impl.FilmConfig{BandCount: 8, IncidentEnergy: 1, SampleBudget: 16})
	must(sn.RegisterMaterial(mat))
	_, err = sn.SetThicknessMap(impl.ThicknessMap{Generation: 1, Width: 2, Height: 2, Samples: []float64{250, 350, 450, 550}})
	must(err)
	_, err = sn.EvaluateSample("film-a", 0, 0.4)
	must(err)
	data, err := sn.Snapshot()
	must(err)
	orig1, err := sn.EvaluateSample("film-a", 1, 0.4)
	must(err)
	restored := impl.NewThinFilmIridescenceEvaluator(impl.FilmConfig{BandCount: 8, IncidentEnergy: 1, SampleBudget: 16})
	must(restored.Restore(data))
	rdone, rtotal := restored.Progress()
	continued, err := restored.EvaluateSample("film-a", 1, 0.4)
	must(err)
	th, err := restored.ThicknessAt(0.75, 0.75)
	must(err)
	_, materialOK := restored.Material("film-a")
	fmt.Printf("restored Progress=%d/%d materialPresent=%v corner ThicknessAt(0.75,0.75)=%.0f\n",
		rdone, rtotal, materialOK, th)
	fmt.Printf("continued index1 DeepEqual original index1 = %v\n", reflect.DeepEqual(continued, orig1))
	fmt.Printf("continued sample = %+v\n", continued)

	// [4] Critical-condition degraded sample: exact grazing (90 deg) reaches
	// the film critical boundary and falls back to the base reflection.
	line("[4] Critical-condition degraded sample")
	crit, err := e.EvaluateThickness("film-a", 400, math.Pi/2)
	must(err)
	expectedBase := mat.BaseReflectance * cfg.IncidentEnergy
	fmt.Printf("EvaluateThickness(film-a, 400nm, pi/2) = R=%.12f G=%.12f B=%.12f\n", crit.R, crit.G, crit.B)
	fmt.Printf("base reflection level BaseReflectance*Energy = %.6f (R=G=B; exact neutral fallback: %v)\n",
		expectedBase, crit.R == expectedBase && crit.G == expectedBase && crit.B == expectedBase)
	zero, err := e.EvaluateThickness("film-a", 0, 0.4)
	must(err)
	fmt.Printf("zero-thickness sample (rule 6) = R=%.12f G=%.12f B=%.12f (equals base: %v)\n",
		zero.R, zero.G, zero.B, zero.R == expectedBase && zero.G == expectedBase && zero.B == expectedBase)

	// Energy bound sweep with IncidentEnergy=2.
	line("[5] Energy bound and determinism sweep (Energy=2)")
	e2 := impl.NewThinFilmIridescenceEvaluator(impl.FilmConfig{BandCount: 8, IncidentEnergy: 2, SampleBudget: 16})
	must(e2.RegisterMaterial(mat))
	limit := mat.BaseReflectance * 2
	violations := 0
	for d := 250.0; d <= 850; d += 100 {
		for _, ang := range []float64{20, 45, 70} {
			c1, cerr := e2.EvaluateThickness("film-a", d, deg(ang))
			must(cerr)
			c2, cerr2 := e2.EvaluateThickness("film-a", d, deg(ang))
			must(cerr2)
			for _, ch := range []float64{c1.R, c1.G, c1.B} {
				if ch < -1e-12 || ch > limit+1e-12 {
					violations++
				}
			}
			if !reflect.DeepEqual(c1, c2) {
				violations++
			}
		}
	}
	fmt.Printf("channel limit per channel = %.3f; bound/determinism violations = %d\n", limit, violations)

	fmt.Println()
	fmt.Println("All acceptance figures generated successfully.")
}
