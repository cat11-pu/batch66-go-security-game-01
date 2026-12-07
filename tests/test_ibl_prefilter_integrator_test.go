package task

import (
	"errors"
	"math"
	"reflect"
	"testing"

	impl "gsb/batch66-go-game-render-04"
)

func newIntegrator(samples, budget int) *impl.IblPrefilterIntegrator {
	return impl.NewIblPrefilterIntegrator(impl.PrefilterConfig{
		MaxLevels:       4,
		SamplesPerLevel: samples,
		LevelBudget:     budget,
	})
}

func sourceCube(id string, size int) impl.SourceCube {
	faces := make([]impl.CubeFace, 0, 6)
	for face := 0; face < 6; face++ {
		pixels := make([]impl.Vec3, 0, size*size)
		for p := 0; p < size*size; p++ {
			pixels = append(pixels, impl.Vec3{
				X: 0.1 * float64(face+1),
				Y: 0.05 * float64(p%size),
				Z: 0.1,
			})
		}
		faces = append(faces, impl.CubeFace{Index: face, Size: size, Pixels: pixels})
	}
	return impl.SourceCube{ID: id, Faces: faces}
}

func mustSource(t *testing.T, i *impl.IblPrefilterIntegrator, size int) int {
	t.Helper()
	generation, err := i.SetSourceCube(sourceCube("env-a", size))
	if err != nil {
		t.Fatalf("SetSourceCube failed: %v", err)
	}
	return generation
}

func mustPlan(t *testing.T, i *impl.IblPrefilterIntegrator, roughness []float64) []impl.RoughnessPlan {
	t.Helper()
	plans, err := i.PlanRoughness(roughness)
	if err != nil {
		t.Fatalf("PlanRoughness failed: %v", err)
	}
	return plans
}

func mustIntegrateAll(t *testing.T, i *impl.IblPrefilterIntegrator, level int) {
	t.Helper()
	if err := i.IntegrateAll(level); err != nil {
		t.Fatalf("IntegrateAll(%d) failed: %v", level, err)
	}
}

func unitLength(v impl.Vec3) float64 {
	return math.Sqrt(v.X*v.X + v.Y*v.Y + v.Z*v.Z)
}

func TestSetSourceCubeValidatesFaces(t *testing.T) {
	i := newIntegrator(8, 1000)
	blank := sourceCube(" ", 2)
	if _, err := i.SetSourceCube(blank); !errors.Is(err, impl.ErrInvalidCube) {
		t.Fatalf("blank cube id error = %v, want ErrInvalidCube", err)
	}
	five := sourceCube("env-a", 2)
	five.Faces = five.Faces[:5]
	if _, err := i.SetSourceCube(five); !errors.Is(err, impl.ErrInvalidCube) {
		t.Fatalf("five faces error = %v, want ErrInvalidCube", err)
	}
	duplicated := sourceCube("env-a", 2)
	duplicated.Faces[5].Index = 4
	if _, err := i.SetSourceCube(duplicated); !errors.Is(err, impl.ErrInvalidCube) {
		t.Fatalf("duplicate face index error = %v, want ErrInvalidCube", err)
	}
	mismatched := sourceCube("env-a", 2)
	mismatched.Faces[3].Size = 3
	if _, err := i.SetSourceCube(mismatched); !errors.Is(err, impl.ErrInvalidCube) {
		t.Fatalf("mismatched face size error = %v, want ErrInvalidCube", err)
	}
	short := sourceCube("env-a", 2)
	short.Faces[2].Pixels = short.Faces[2].Pixels[:2]
	if _, err := i.SetSourceCube(short); !errors.Is(err, impl.ErrInvalidCube) {
		t.Fatalf("short pixel slice error = %v, want ErrInvalidCube", err)
	}
	if generation := mustSource(t, i, 2); generation != 1 {
		t.Fatalf("first generation = %d, want 1", generation)
	}
	if generation := mustSource(t, i, 2); generation != 2 {
		t.Fatalf("second generation = %d, want 2", generation)
	}
}

func TestPlanRoughnessValidates(t *testing.T) {
	i := newIntegrator(8, 1000)
	if _, err := i.PlanRoughness([]float64{0.2}); !errors.Is(err, impl.ErrNoSource) {
		t.Fatalf("plan without source error = %v, want ErrNoSource", err)
	}
	mustSource(t, i, 2)
	if _, err := i.PlanRoughness(nil); !errors.Is(err, impl.ErrInvalidPlan) {
		t.Fatalf("empty plan error = %v, want ErrInvalidPlan", err)
	}
	if _, err := i.PlanRoughness([]float64{0.5, 0.2}); !errors.Is(err, impl.ErrInvalidPlan) {
		t.Fatalf("decreasing plan error = %v, want ErrInvalidPlan", err)
	}
	if _, err := i.PlanRoughness([]float64{-0.1}); !errors.Is(err, impl.ErrInvalidRoughness) {
		t.Fatalf("negative roughness error = %v, want ErrInvalidRoughness", err)
	}
	if _, err := i.PlanRoughness([]float64{1.2}); !errors.Is(err, impl.ErrInvalidRoughness) {
		t.Fatalf("roughness above one error = %v, want ErrInvalidRoughness", err)
	}
	if _, err := i.PlanRoughness([]float64{0.1, 0.2, 0.3, 0.4, 0.5}); !errors.Is(err, impl.ErrPlanLimit) {
		t.Fatalf("too many levels error = %v, want ErrPlanLimit", err)
	}
	plans := mustPlan(t, i, []float64{0.1, 0.5, 1})
	if len(plans) != 3 {
		t.Fatalf("plans = %v, want three levels", plans)
	}
}

func TestPlanRoughnessBuildsMonotonicSamples(t *testing.T) {
	i := newIntegrator(16, 1000)
	mustSource(t, i, 2)
	plans := mustPlan(t, i, []float64{0.1, 0.3, 0.6, 1})
	if len(plans) != 4 {
		t.Fatalf("plan count = %d, want 4", len(plans))
	}
	for level, plan := range plans {
		if plan.Index != level {
			t.Fatalf("plan %d level = %d", level, plan.Index)
		}
		if plan.Roughness != []float64{0.1, 0.3, 0.6, 1}[level] {
			t.Fatalf("plan %d roughness = %v", level, plan.Roughness)
		}
		if plan.Done != 0 {
			t.Fatalf("plan %d done = %d, want 0", level, plan.Done)
		}
		if plan.Samples < 1 {
			t.Fatalf("plan %d samples = %d, want at least one", level, plan.Samples)
		}
		if level > 0 && plan.Samples > plans[level-1].Samples {
			t.Fatalf("samples grew from level %d to %d: %v vs %v", level-1, level, plans[level-1].Samples, plan.Samples)
		}
	}
	if i.PlanCount() != 4 {
		t.Fatalf("PlanCount = %d, want 4", i.PlanCount())
	}
}

func TestIntegrateRequiresSourceAndPlan(t *testing.T) {
	i := newIntegrator(8, 1000)
	if err := i.IntegrateAll(0); !errors.Is(err, impl.ErrNoSource) {
		t.Fatalf("integrate without source error = %v, want ErrNoSource", err)
	}
	mustSource(t, i, 2)
	if err := i.IntegrateAll(0); !errors.Is(err, impl.ErrPlanNotFound) {
		t.Fatalf("integrate without plan error = %v, want ErrPlanNotFound", err)
	}
	if _, err := i.Integrate(0, impl.Vec3{X: 0, Y: 0, Z: 1}); !errors.Is(err, impl.ErrPlanNotFound) {
		t.Fatalf("single integrate without plan error = %v, want ErrPlanNotFound", err)
	}
}

func TestIntegrateRejectsBadDirection(t *testing.T) {
	i := newIntegrator(8, 1000)
	mustSource(t, i, 2)
	mustPlan(t, i, []float64{0.2})
	if _, err := i.Integrate(0, impl.Vec3{}); !errors.Is(err, impl.ErrInvalidDirection) {
		t.Fatalf("zero direction error = %v, want ErrInvalidDirection", err)
	}
	if _, err := i.Integrate(9, impl.Vec3{X: 1, Y: 0, Z: 0}); !errors.Is(err, impl.ErrPlanNotFound) {
		t.Fatalf("unknown level error = %v, want ErrPlanNotFound", err)
	}
	if _, err := i.Integrate(-1, impl.Vec3{X: 1, Y: 0, Z: 0}); !errors.Is(err, impl.ErrPlanNotFound) {
		t.Fatalf("negative level error = %v, want ErrPlanNotFound", err)
	}
}

func TestIntegrateAllCoversAllDirections(t *testing.T) {
	i := newIntegrator(8, 1000)
	mustSource(t, i, 2)
	mustPlan(t, i, []float64{0.2})
	mustIntegrateAll(t, i, 0)
	for face := 0; face < 6; face++ {
		for x := 0; x < 2; x++ {
			for y := 0; y < 2; y++ {
				color, ok := i.Result(0, face, x, y)
				if !ok {
					t.Fatalf("missing result for face %d texel %d,%d", face, x, y)
				}
				for _, channel := range []float64{color.X, color.Y, color.Z} {
					if channel < 0 || channel > 1 {
						t.Fatalf("result channel %v outside [0, 1]", channel)
					}
				}
			}
		}
	}
	if stats := i.Stats(); stats.Directions != 24 {
		t.Fatalf("directions = %d, want 24", stats.Directions)
	}
	dir, err := i.FaceDirection(0, 0, 0)
	if err != nil {
		t.Fatalf("FaceDirection failed: %v", err)
	}
	if math.Abs(unitLength(dir)-1) > 1e-9 {
		t.Fatalf("face direction length = %v, want 1", unitLength(dir))
	}
	sample, err := i.Integrate(0, dir)
	if err != nil {
		t.Fatalf("single integrate failed: %v", err)
	}
	stored, ok := i.Result(0, 0, 0, 0)
	if !ok || !reflect.DeepEqual(sample.Color, stored) {
		t.Fatalf("single integrate colour = %+v, want %+v", sample.Color, stored)
	}
}

func TestIntegrateResultBoundedAndDeterministic(t *testing.T) {
	i := newIntegrator(8, 1000)
	mustSource(t, i, 3)
	mustPlan(t, i, []float64{0.6})
	mustIntegrateAll(t, i, 0)
	first, ok := i.Result(0, 3, 1, 2)
	if !ok {
		t.Fatal("missing result for a three by three face")
	}
	mustIntegrateAll(t, i, 0)
	second, ok := i.Result(0, 3, 1, 2)
	if !ok || !reflect.DeepEqual(first, second) {
		t.Fatalf("repeated integration = %+v vs %+v, want identical colours", first, second)
	}
	for face := 0; face < 6; face++ {
		for x := 0; x < 3; x++ {
			for y := 0; y < 3; y++ {
				color, ok := i.Result(0, face, x, y)
				if !ok {
					t.Fatalf("missing result for face %d texel %d,%d", face, x, y)
				}
				if color.X < 0 || color.X > 1 || color.Y < 0 || color.Y > 1 || color.Z < 0 || color.Z > 1 {
					t.Fatalf("result %+v outside the source radiance range", color)
				}
			}
		}
	}
}

func TestLevelBudgetCapsSamples(t *testing.T) {
	i := newIntegrator(16, 3)
	mustSource(t, i, 2)
	mustPlan(t, i, []float64{0.2, 0.8})
	mustIntegrateAll(t, i, 0)
	mustIntegrateAll(t, i, 1)
	for level := 0; level < 2; level++ {
		used := i.SamplesUsed(level)
		if used <= 0 {
			t.Fatalf("level %d used %d samples, want a positive count", level, used)
		}
		if used > 3*24 {
			t.Fatalf("level %d used %d samples, want at most %d", level, used, 3*24)
		}
	}
	sample, err := i.Integrate(0, impl.Vec3{X: 0, Y: 0, Z: 1})
	if err != nil {
		t.Fatalf("budgeted integrate failed: %v", err)
	}
	if sample.Samples < 1 || sample.Samples > 3 {
		t.Fatalf("sample count = %d, want within the budget of 3", sample.Samples)
	}
}

func TestSamplesUsedMonotonic(t *testing.T) {
	i := newIntegrator(8, 1000)
	mustSource(t, i, 2)
	mustPlan(t, i, []float64{0.1, 0.4, 0.9})
	for level := 0; level < 3; level++ {
		mustIntegrateAll(t, i, level)
	}
	first := i.SamplesUsed(0)
	second := i.SamplesUsed(1)
	third := i.SamplesUsed(2)
	if first <= 0 || second <= 0 || third <= 0 {
		t.Fatalf("sample counts = %d/%d/%d, want all positive", first, second, third)
	}
	if first < second || second < third {
		t.Fatalf("sample counts = %d/%d/%d, want non-increasing across levels", first, second, third)
	}
	if first <= third {
		t.Fatalf("sample counts = %d/%d, want the smoothest level to use fewer samples", first, third)
	}
}

func TestDeterministicPrefilter(t *testing.T) {
	left := newIntegrator(8, 1000)
	right := newIntegrator(8, 1000)
	for _, i := range []*impl.IblPrefilterIntegrator{left, right} {
		mustSource(t, i, 2)
		mustPlan(t, i, []float64{0.2, 0.7})
		mustIntegrateAll(t, i, 0)
	}
	for face := 0; face < 6; face++ {
		for x := 0; x < 2; x++ {
			for y := 0; y < 2; y++ {
				l, ok := left.Result(0, face, x, y)
				if !ok {
					t.Fatalf("left result missing at %d/%d/%d", face, x, y)
				}
				r, ok := right.Result(0, face, x, y)
				if !ok || !reflect.DeepEqual(l, r) {
					t.Fatalf("result diverged at %d/%d/%d: %+v vs %+v", face, x, y, l, r)
				}
			}
		}
	}
	if left.SamplesUsed(0) != right.SamplesUsed(0) {
		t.Fatalf("sample counts diverged: %d vs %d", left.SamplesUsed(0), right.SamplesUsed(0))
	}
}

func TestNewSourceInvalidatesResults(t *testing.T) {
	i := newIntegrator(8, 1000)
	mustSource(t, i, 2)
	mustPlan(t, i, []float64{0.3})
	mustIntegrateAll(t, i, 0)
	if generation := mustSource(t, i, 2); generation != 2 {
		t.Fatalf("second generation = %d, want 2", generation)
	}
	if i.PlanCount() != 0 {
		t.Fatalf("level count after a new source = %d, want 0", i.PlanCount())
	}
	if _, ok := i.Result(0, 0, 0, 0); ok {
		t.Fatal("old level result survived a new source cube")
	}
	if stats := i.Stats(); stats.Generation != 2 || stats.Directions != 0 {
		t.Fatalf("stats after a new source = %+v, want generation 2 and no directions", stats)
	}
}

func TestResetClearsResultsKeepsSource(t *testing.T) {
	i := newIntegrator(8, 1000)
	mustSource(t, i, 2)
	mustPlan(t, i, []float64{0.3})
	mustIntegrateAll(t, i, 0)
	if err := i.Reset(); err != nil {
		t.Fatalf("Reset failed: %v", err)
	}
	if i.PlanCount() != 0 {
		t.Fatalf("level count after reset = %d, want 0", i.PlanCount())
	}
	if _, ok := i.Result(0, 0, 0, 0); ok {
		t.Fatal("result survived a reset")
	}
	if _, err := i.FaceDirection(1, 0, 0); err != nil {
		t.Fatalf("source cube was dropped by reset: %v", err)
	}
	if stats := i.Stats(); stats.Generation != 1 || stats.Directions != 0 {
		t.Fatalf("stats after reset = %+v, want generation 1 and no directions", stats)
	}
	mustPlan(t, i, []float64{0.4})
}

func TestSnapshotRestoreContinues(t *testing.T) {
	i := newIntegrator(8, 1000)
	mustSource(t, i, 2)
	mustPlan(t, i, []float64{0.2, 0.7})
	mustIntegrateAll(t, i, 0)
	stored, ok := i.Result(0, 0, 0, 0)
	if !ok {
		t.Fatal("missing result before snapshot")
	}
	data, err := i.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newIntegrator(8, 1000)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.PlanCount() != 2 {
		t.Fatalf("restored level count = %d, want 2", restored.PlanCount())
	}
	again, ok := restored.Result(0, 0, 0, 0)
	if !ok || !reflect.DeepEqual(again, stored) {
		t.Fatalf("restored result = %+v/%v, want %+v", again, ok, stored)
	}
	if stats := restored.Stats(); stats.Generation != 1 || stats.Plans != 2 {
		t.Fatalf("restored stats = %+v, want generation 1 and two levels", stats)
	}
	mustIntegrateAll(t, restored, 1)
	if restored.SamplesUsed(1) <= 0 {
		t.Fatalf("restored samples at level 1 = %d, want a positive count", restored.SamplesUsed(1))
	}
}

func TestRestoreRejectsMalformedPayload(t *testing.T) {
	i := newIntegrator(8, 1000)
	mustSource(t, i, 2)
	mustPlan(t, i, []float64{0.3})
	mustIntegrateAll(t, i, 0)
	before := i.Stats()
	if err := i.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := i.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if after := i.Stats(); after != before {
		t.Fatalf("stats after bad restore = %+v, want %+v", after, before)
	}
	if _, ok := i.Result(0, 0, 0, 0); !ok {
		t.Fatal("bad restore dropped a stored result")
	}
}

func TestConfigAndStats(t *testing.T) {
	i := impl.NewIblPrefilterIntegrator(impl.PrefilterConfig{MaxLevels: 3, SamplesPerLevel: 12, LevelBudget: 40})
	cfg := i.Config()
	if cfg.MaxLevels != 3 || cfg.SamplesPerLevel != 12 || cfg.LevelBudget != 40 {
		t.Fatalf("Config = %+v, want the constructor values", cfg)
	}
	mustSource(t, i, 2)
	mustPlan(t, i, []float64{0.15, 0.75})
	mustIntegrateAll(t, i, 0)
	stats := i.Stats()
	if stats.Plans != 2 || stats.Directions != 24 || stats.Generation != 1 {
		t.Fatalf("stats = %+v, want two levels, 24 directions and generation 1", stats)
	}
	if stats.Samples != i.SamplesUsed(0) {
		t.Fatalf("stats samples = %d, want the level total %d", stats.Samples, i.SamplesUsed(0))
	}
}
