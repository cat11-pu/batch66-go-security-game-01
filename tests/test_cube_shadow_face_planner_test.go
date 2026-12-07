package task

import (
	"errors"
	"math"
	"reflect"
	"testing"

	impl "gsb/batch66-go-game-render-05"
)

func newPlanner() *impl.CubeShadowFacePlanner {
	return impl.NewCubeShadowFacePlanner(impl.ShadowConfig{
		Resolution:      4,
		MaxResolution:   64,
		SeamBand:        0.05,
		SamplesPerPoint: 2,
	})
}

func sampleLight() impl.LightPose {
	return impl.LightPose{
		Pos:    impl.Vec3{X: 0.25, Y: 1.5, Z: -0.5},
		Radius: 3,
	}
}

func mustLight(t *testing.T, p *impl.CubeShadowFacePlanner) int {
	t.Helper()
	generation, err := p.SetLight(sampleLight())
	if err != nil {
		t.Fatalf("SetLight failed: %v", err)
	}
	return generation
}

func mustPlan(t *testing.T, p *impl.CubeShadowFacePlanner, dir impl.Vec3) impl.SamplePlan {
	t.Helper()
	plan, err := p.Plan(dir)
	if err != nil {
		t.Fatalf("Plan(%+v) failed: %v", dir, err)
	}
	return plan
}

func TestSetLightValidatesAndBuildsTable(t *testing.T) {
	p := newPlanner()
	zero := sampleLight()
	zero.Radius = 0
	if _, err := p.SetLight(zero); !errors.Is(err, impl.ErrInvalidLight) {
		t.Fatalf("zero radius error = %v, want ErrInvalidLight", err)
	}
	negative := sampleLight()
	negative.Radius = -2
	if _, err := p.SetLight(negative); !errors.Is(err, impl.ErrInvalidLight) {
		t.Fatalf("negative radius error = %v, want ErrInvalidLight", err)
	}
	if generation := mustLight(t, p); generation != 1 {
		t.Fatalf("first generation = %d, want 1", generation)
	}
	info, ok := p.FaceTable()
	if !ok || info.Faces != 6 || info.Resolution != 4 || info.Generation != 1 {
		t.Fatalf("face table = %+v/%v, want six faces at resolution 4", info, ok)
	}
	if generation := mustLight(t, p); generation != 2 {
		t.Fatalf("second generation = %d, want 2", generation)
	}
}

func TestSetResolutionLimitsAndRebuilds(t *testing.T) {
	p := newPlanner()
	if err := p.SetResolution(8); !errors.Is(err, impl.ErrNoLight) {
		t.Fatalf("resolution without light error = %v, want ErrNoLight", err)
	}
	mustLight(t, p)
	if err := p.SetResolution(0); !errors.Is(err, impl.ErrResolutionLimit) {
		t.Fatalf("zero resolution error = %v, want ErrResolutionLimit", err)
	}
	if err := p.SetResolution(65); !errors.Is(err, impl.ErrResolutionLimit) {
		t.Fatalf("resolution above cap error = %v, want ErrResolutionLimit", err)
	}
	if err := p.SetResolution(8); err != nil {
		t.Fatalf("valid resolution failed: %v", err)
	}
	info, ok := p.FaceTable()
	if !ok || info.Resolution != 8 || info.Generation != 2 {
		t.Fatalf("face table after resize = %+v/%v, want resolution 8 and generation 2", info, ok)
	}
}

func TestPlanRejectsZeroDirection(t *testing.T) {
	p := newPlanner()
	if _, err := p.Plan(impl.Vec3{X: 0, Y: 0, Z: 1}); !errors.Is(err, impl.ErrNoLight) {
		t.Fatalf("plan without light error = %v, want ErrNoLight", err)
	}
	mustLight(t, p)
	if _, err := p.Plan(impl.Vec3{}); !errors.Is(err, impl.ErrInvalidDirection) {
		t.Fatalf("zero direction error = %v, want ErrInvalidDirection", err)
	}
	if _, err := p.PlanBatch([]impl.Vec3{{X: 0, Y: 0, Z: 0}}); !errors.Is(err, impl.ErrInvalidDirection) {
		t.Fatalf("zero direction in batch error = %v, want ErrInvalidDirection", err)
	}
}

func TestPlanMapsDominantAxisFaces(t *testing.T) {
	p := newPlanner()
	mustLight(t, p)
	cases := []struct {
		dir  impl.Vec3
		face int
	}{
		{dir: impl.Vec3{X: 1, Y: 0, Z: 0}, face: 0},
		{dir: impl.Vec3{X: -1, Y: 0, Z: 0}, face: 1},
		{dir: impl.Vec3{X: 0, Y: 1, Z: 0}, face: 2},
		{dir: impl.Vec3{X: 0, Y: -1, Z: 0}, face: 3},
		{dir: impl.Vec3{X: 0, Y: 0, Z: 1}, face: 4},
		{dir: impl.Vec3{X: 0, Y: 0, Z: -1}, face: 5},
	}
	for _, c := range cases {
		plan := mustPlan(t, p, c.dir)
		if plan.Face != c.face {
			t.Fatalf("direction %+v mapped to face %d, want %d", c.dir, plan.Face, c.face)
		}
		if math.Abs(plan.U) > 1e-9 || math.Abs(plan.V) > 1e-9 {
			t.Fatalf("axis direction %+v produced coordinates %v/%v, want 0/0", c.dir, plan.U, plan.V)
		}
	}
}

func TestPlanFaceCoordinates(t *testing.T) {
	p := newPlanner()
	mustLight(t, p)
	cases := []struct {
		dir  impl.Vec3
		face int
		u    float64
		v    float64
	}{
		{dir: impl.Vec3{X: 2, Y: 1, Z: -1}, face: 0, u: 0.5, v: 0.5},
		{dir: impl.Vec3{X: -2, Y: 1, Z: 1}, face: 1, u: 0.5, v: 0.5},
		{dir: impl.Vec3{X: 1, Y: 2, Z: -1}, face: 2, u: 0.5, v: 0.5},
		{dir: impl.Vec3{X: 1, Y: -2, Z: 1}, face: 3, u: 0.5, v: 0.5},
		{dir: impl.Vec3{X: 1, Y: 1, Z: 2}, face: 4, u: 0.5, v: 0.5},
		{dir: impl.Vec3{X: 1, Y: 1, Z: -2}, face: 5, u: -0.5, v: 0.5},
	}
	for _, c := range cases {
		plan := mustPlan(t, p, c.dir)
		if plan.Face != c.face {
			t.Fatalf("direction %+v mapped to face %d, want %d", c.dir, plan.Face, c.face)
		}
		if math.Abs(plan.U-c.u) > 1e-9 || math.Abs(plan.V-c.v) > 1e-9 {
			t.Fatalf("direction %+v coordinates = %v/%v, want %v/%v", c.dir, plan.U, plan.V, c.u, c.v)
		}
		if plan.Seam || plan.Samples != 1 {
			t.Fatalf("interior direction %+v plan = %+v, want one sample and no seam", c.dir, plan)
		}
	}
}

func TestPlanSeamBlendsAtEdge(t *testing.T) {
	p := newPlanner()
	mustLight(t, p)
	plan := mustPlan(t, p, impl.Vec3{X: 1, Y: 0.05, Z: -0.97})
	if !plan.Seam {
		t.Fatalf("plan near the u edge = %+v, want a seam blend", plan)
	}
	if plan.Neighbor != 5 {
		t.Fatalf("neighbour = %d, want the -Z face 5", plan.Neighbor)
	}
	if plan.Samples != 2 {
		t.Fatalf("samples = %d, want two faces blended", plan.Samples)
	}
	if plan.Blend <= 0 || plan.Blend >= 1 {
		t.Fatalf("blend = %v, want a fraction strictly inside the seam band", plan.Blend)
	}
	other := mustPlan(t, p, impl.Vec3{X: 1, Y: 0.97, Z: 0.05})
	if !other.Seam || other.Neighbor != 2 {
		t.Fatalf("plan near the v edge = %+v, want a seam blend to the +Y face 2", other)
	}
}

func TestSamplesPerPointLimitsSeamSamples(t *testing.T) {
	p := impl.NewCubeShadowFacePlanner(impl.ShadowConfig{
		Resolution:      4,
		MaxResolution:   64,
		SeamBand:        0.05,
		SamplesPerPoint: 1,
	})
	mustLight(t, p)
	plan := mustPlan(t, p, impl.Vec3{X: 1, Y: 0.05, Z: -0.97})
	if !plan.Seam {
		t.Fatalf("plan = %+v, want the seam still detected", plan)
	}
	if plan.Samples != 1 {
		t.Fatalf("samples = %d, want the per point cap of 1", plan.Samples)
	}
}

func TestPlanBatchSequentialAndAtomic(t *testing.T) {
	p := newPlanner()
	mustLight(t, p)
	dirs := []impl.Vec3{
		{X: 1, Y: 0.1, Z: 0.1},
		{X: -1, Y: 0.1, Z: 0.1},
		{X: 0.1, Y: 0.1, Z: 1},
	}
	plans, err := p.PlanBatch(dirs)
	if err != nil {
		t.Fatalf("PlanBatch failed: %v", err)
	}
	if len(plans) != 3 {
		t.Fatalf("plans = %d, want 3", len(plans))
	}
	if p.Cursor() != 3 {
		t.Fatalf("cursor = %d, want 3", p.Cursor())
	}
	broken := []impl.Vec3{{X: 1, Y: 0, Z: 0}, {X: 0, Y: 0, Z: 0}, {X: 0, Y: 1, Z: 0}}
	plans, err = p.PlanBatch(broken)
	if !errors.Is(err, impl.ErrInvalidDirection) {
		t.Fatalf("broken batch error = %v, want ErrInvalidDirection", err)
	}
	if plans != nil {
		t.Fatalf("broken batch returned %v, want no plans", plans)
	}
	if p.Cursor() != 3 {
		t.Fatalf("cursor after a rejected batch = %d, want it unchanged at 3", p.Cursor())
	}
	mustPlan(t, p, impl.Vec3{X: 0, Y: 1, Z: 0})
	if p.Cursor() != 4 {
		t.Fatalf("cursor after the next plan = %d, want 4", p.Cursor())
	}
}

func TestInvalidateBumpsGenerationAndResetsCursor(t *testing.T) {
	p := newPlanner()
	mustLight(t, p)
	mustPlan(t, p, impl.Vec3{X: 1, Y: 0, Z: 0})
	mustPlan(t, p, impl.Vec3{X: 0, Y: 1, Z: 0})
	generation := p.Invalidate()
	if generation != 2 {
		t.Fatalf("invalidate generation = %d, want 2", generation)
	}
	if p.Cursor() != 0 {
		t.Fatalf("cursor after invalidate = %d, want 0", p.Cursor())
	}
	info, ok := p.FaceTable()
	if !ok || info.Generation != 2 {
		t.Fatalf("face table after invalidate = %+v/%v, want generation 2", info, ok)
	}
	mustPlan(t, p, impl.Vec3{X: 0, Y: 0, Z: 1})
	stats := p.Stats()
	if stats.Planned != 3 || stats.Invalidated != 1 {
		t.Fatalf("stats = %+v, want three planned points and one invalidation", stats)
	}
}

func TestPlanDeterministic(t *testing.T) {
	left := newPlanner()
	right := newPlanner()
	mustLight(t, left)
	mustLight(t, right)
	dirs := []impl.Vec3{
		{X: 1, Y: 0.3, Z: -0.2},
		{X: -0.4, Y: -2, Z: 0.7},
		{X: 0.2, Y: 0.9, Z: 1.4},
	}
	for _, dir := range dirs {
		l := mustPlan(t, left, dir)
		r := mustPlan(t, right, dir)
		if !reflect.DeepEqual(l, r) {
			t.Fatalf("plan for %+v diverged: %+v vs %+v", dir, l, r)
		}
	}
}

func TestPlanCoordinatesWithinUnitSquare(t *testing.T) {
	p := newPlanner()
	mustLight(t, p)
	for x := -3; x <= 3; x++ {
		for y := -3; y <= 3; y++ {
			for z := -3; z <= 3; z++ {
				if x == 0 && y == 0 && z == 0 {
					continue
				}
				dir := impl.Vec3{X: float64(x), Y: float64(y), Z: float64(z)}
				plan := mustPlan(t, p, dir)
				if math.Abs(plan.U) > 1+1e-9 || math.Abs(plan.V) > 1+1e-9 {
					t.Fatalf("direction %+v coordinates = %v/%v, want inside the unit square", dir, plan.U, plan.V)
				}
				if plan.Face < 0 || plan.Face > 5 {
					t.Fatalf("direction %+v face = %d, want 0..5", dir, plan.Face)
				}
				if plan.Samples < 1 || plan.Samples > 2 {
					t.Fatalf("direction %+v samples = %d, want one or two", dir, plan.Samples)
				}
			}
		}
	}
}

func TestSnapshotRestorePreservesTableAndCursor(t *testing.T) {
	p := newPlanner()
	mustLight(t, p)
	mustPlan(t, p, impl.Vec3{X: 1, Y: 0.1, Z: 0.1})
	mustPlan(t, p, impl.Vec3{X: 0, Y: 1, Z: 0.2})
	data, err := p.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	next := mustPlan(t, p, impl.Vec3{X: 0, Y: 0.2, Z: 1})
	restored := newPlanner()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	info, ok := restored.FaceTable()
	if !ok || info.Generation != 1 || info.Resolution != 4 {
		t.Fatalf("restored face table = %+v/%v, want generation 1 at resolution 4", info, ok)
	}
	if restored.Cursor() != 2 {
		t.Fatalf("restored cursor = %d, want 2", restored.Cursor())
	}
	continued := mustPlan(t, restored, impl.Vec3{X: 0, Y: 0.2, Z: 1})
	if !reflect.DeepEqual(continued, next) {
		t.Fatalf("continued plan = %+v, want %+v", continued, next)
	}
}

func TestRestoreRejectsMalformedPayload(t *testing.T) {
	p := newPlanner()
	mustLight(t, p)
	mustPlan(t, p, impl.Vec3{X: 1, Y: 0, Z: 0})
	if err := p.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := p.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if p.Cursor() != 1 {
		t.Fatalf("cursor after bad restore = %d, want 1", p.Cursor())
	}
	if info, ok := p.FaceTable(); !ok || info.Generation != 1 {
		t.Fatalf("face table after bad restore = %+v/%v, want generation 1", info, ok)
	}
}

func TestResetClearsTable(t *testing.T) {
	p := newPlanner()
	mustLight(t, p)
	mustPlan(t, p, impl.Vec3{X: 1, Y: 0, Z: 0})
	if err := p.Reset(); err != nil {
		t.Fatalf("Reset failed: %v", err)
	}
	if _, ok := p.FaceTable(); ok {
		t.Fatal("face table survived a reset")
	}
	if p.Cursor() != 0 {
		t.Fatalf("cursor after reset = %d, want 0", p.Cursor())
	}
	if stats := p.Stats(); stats.Generation != 0 {
		t.Fatalf("generation after reset = %d, want 0", stats.Generation)
	}
	if _, err := p.Plan(impl.Vec3{X: 1, Y: 0, Z: 0}); !errors.Is(err, impl.ErrNoLight) {
		t.Fatalf("plan after reset error = %v, want ErrNoLight", err)
	}
}

func TestNeighborAndFaceBasis(t *testing.T) {
	p := newPlanner()
	want := map[int]int{0: 5, 1: 4, 2: 2, 3: 3}
	for edge, face := range want {
		neighbor, err := p.Neighbor(0, edge)
		if err != nil || neighbor != face {
			t.Fatalf("Neighbor(0, %d) = %d/%v, want %d", edge, neighbor, err, face)
		}
	}
	if _, err := p.Neighbor(9, 0); !errors.Is(err, impl.ErrInvalidFace) {
		t.Fatalf("invalid face error = %v, want ErrInvalidFace", err)
	}
	if _, err := p.Neighbor(0, 4); !errors.Is(err, impl.ErrInvalidEdge) {
		t.Fatalf("invalid edge error = %v, want ErrInvalidEdge", err)
	}
	if _, err := p.Neighbor(0, -1); !errors.Is(err, impl.ErrInvalidEdge) {
		t.Fatalf("negative edge error = %v, want ErrInvalidEdge", err)
	}
	right, up, forward, err := p.FaceBasis(0)
	if err != nil {
		t.Fatalf("FaceBasis failed: %v", err)
	}
	if math.Abs(forward.X-1) > 1e-9 || math.Abs(forward.Y) > 1e-9 || math.Abs(forward.Z) > 1e-9 {
		t.Fatalf("forward = %+v, want +X", forward)
	}
	for name, v := range map[string]impl.Vec3{"right": right, "up": up, "forward": forward} {
		if math.Abs(math.Sqrt(v.X*v.X+v.Y*v.Y+v.Z*v.Z)-1) > 1e-9 {
			t.Fatalf("%s axis length = %v, want 1", name, v)
		}
	}
	if math.Abs(right.X*up.X+right.Y*up.Y+right.Z*up.Z) > 1e-9 ||
		math.Abs(right.X*forward.X+right.Y*forward.Y+right.Z*forward.Z) > 1e-9 ||
		math.Abs(up.X*forward.X+up.Y*forward.Y+up.Z*forward.Z) > 1e-9 {
		t.Fatalf("face axes are not orthogonal: %+v %+v %+v", right, up, forward)
	}
	if _, _, _, err := p.FaceBasis(6); !errors.Is(err, impl.ErrInvalidFace) {
		t.Fatalf("invalid face basis error = %v, want ErrInvalidFace", err)
	}
}
