package task

import (
	"errors"
	"math"
	"reflect"
	"testing"

	impl "gsb/batch66-go-game-render-09"
)

func emitterConfig() impl.EmitConfig {
	return impl.EmitConfig{
		MaxSamplesPerFrame:  400,
		MaxRetriesPerSample: 2,
		MaxNormalAngle:      60,
		Seed:                20261207,
	}
}

func mustEmitterMesh(t *testing.T, s *impl.MeshSurfaceEmitterSampler, triangles []impl.Triangle) {
	t.Helper()
	if err := s.SetMesh(triangles); err != nil {
		t.Fatalf("SetMesh(%d triangles) failed: %v", len(triangles), err)
	}
}

func mustEmitDirection(t *testing.T, s *impl.MeshSurfaceEmitterSampler, dir impl.Vec3) {
	t.Helper()
	if err := s.SetDirection(dir); err != nil {
		t.Fatalf("SetDirection(%+v) failed: %v", dir, err)
	}
}

func mustEmitterFrame(t *testing.T, s *impl.MeshSurfaceEmitterSampler, frameID, count int) {
	t.Helper()
	if err := s.BeginFrame(frameID, count); err != nil {
		t.Fatalf("BeginFrame(%d,%d) failed: %v", frameID, count, err)
	}
}

func mustEmitSamples(t *testing.T, s *impl.MeshSurfaceEmitterSampler) []impl.SurfaceSample {
	t.Helper()
	samples, err := s.Emit()
	if err != nil {
		t.Fatalf("Emit failed: %v", err)
	}
	return samples
}

func upNormal() impl.Vec3 {
	return impl.Vec3{Z: 1}
}

func largeTriangle() impl.Triangle {
	return impl.Triangle{
		A:  impl.Vec3{X: 0, Y: 0, Z: 0},
		B:  impl.Vec3{X: 3, Y: 0, Z: 0},
		C:  impl.Vec3{X: 0, Y: 2, Z: 0},
		NA: upNormal(),
		NB: upNormal(),
		NC: upNormal(),
	}
}

func smallTriangle() impl.Triangle {
	return impl.Triangle{
		A:  impl.Vec3{X: 0, Y: 0, Z: 0},
		B:  impl.Vec3{X: 1, Y: 0, Z: 0},
		C:  impl.Vec3{X: 0, Y: 2, Z: 0},
		NA: upNormal(),
		NB: upNormal(),
		NC: upNormal(),
	}
}

func backTriangle() impl.Triangle {
	normal := impl.Vec3{Z: -1}
	return impl.Triangle{
		A:  impl.Vec3{X: 0, Y: 0, Z: 0},
		B:  impl.Vec3{X: 0, Y: 2, Z: 0},
		C:  impl.Vec3{X: 1, Y: 0, Z: 0},
		NA: normal,
		NB: normal,
		NC: normal,
	}
}

func TestSetMeshValidatesTriangles(t *testing.T) {
	s := impl.NewMeshSurfaceEmitterSampler(emitterConfig())
	if err := s.SetMesh(nil); !errors.Is(err, impl.ErrInvalidMesh) {
		t.Fatalf("empty mesh error = %v, want ErrInvalidMesh", err)
	}
	bad := largeTriangle()
	bad.B.X = math.NaN()
	if err := s.SetMesh([]impl.Triangle{bad}); !errors.Is(err, impl.ErrInvalidMesh) {
		t.Fatalf("NaN vertex error = %v, want ErrInvalidMesh", err)
	}
	mustEmitterMesh(t, s, []impl.Triangle{largeTriangle(), smallTriangle()})
}

func TestSetDirectionValidatesDirection(t *testing.T) {
	s := impl.NewMeshSurfaceEmitterSampler(emitterConfig())
	if err := s.SetDirection(impl.Vec3{}); !errors.Is(err, impl.ErrInvalidDirection) {
		t.Fatalf("zero direction error = %v, want ErrInvalidDirection", err)
	}
	if err := s.SetDirection(impl.Vec3{X: math.NaN(), Z: 1}); !errors.Is(err, impl.ErrInvalidDirection) {
		t.Fatalf("NaN direction error = %v, want ErrInvalidDirection", err)
	}
	mustEmitDirection(t, s, impl.Vec3{X: 1, Y: 2, Z: 2})
}

func TestBeginFrameValidatesConfigAndRequest(t *testing.T) {
	s := impl.NewMeshSurfaceEmitterSampler(emitterConfig())
	if err := s.BeginFrame(-1, 4); !errors.Is(err, impl.ErrInvalidFrame) {
		t.Fatalf("negative frame error = %v, want ErrInvalidFrame", err)
	}
	if err := s.BeginFrame(1, -2); !errors.Is(err, impl.ErrInvalidFrame) {
		t.Fatalf("negative count error = %v, want ErrInvalidFrame", err)
	}
	cases := []struct {
		name string
		cfg  impl.EmitConfig
	}{
		{"zero samples", impl.EmitConfig{MaxSamplesPerFrame: 0, MaxNormalAngle: 60}},
		{"negative retries", impl.EmitConfig{MaxSamplesPerFrame: 4, MaxRetriesPerSample: -1, MaxNormalAngle: 60}},
		{"angle above range", impl.EmitConfig{MaxSamplesPerFrame: 4, MaxNormalAngle: 181}},
		{"angle below range", impl.EmitConfig{MaxSamplesPerFrame: 4, MaxNormalAngle: -1}},
	}
	for _, tc := range cases {
		bad := impl.NewMeshSurfaceEmitterSampler(tc.cfg)
		if err := bad.BeginFrame(1, 4); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("%s error = %v, want ErrInvalidConfig", tc.name, err)
		}
	}
	mustEmitterFrame(t, s, 2, 6)
	if got := s.Config(); got != emitterConfig() {
		t.Fatalf("Config = %+v, want %+v", got, emitterConfig())
	}
	if stats := s.Stats(); stats.Frames != 1 || stats.Deferred != 6 {
		t.Fatalf("Stats = %+v, want one frame and six deferred samples", stats)
	}
}

func TestEmitRequiresMeshAndDirection(t *testing.T) {
	s := impl.NewMeshSurfaceEmitterSampler(emitterConfig())
	if _, err := s.Emit(); !errors.Is(err, impl.ErrNoFrame) {
		t.Fatalf("emit before frame error = %v, want ErrNoFrame", err)
	}
	mustEmitterFrame(t, s, 1, 4)
	if _, err := s.Emit(); !errors.Is(err, impl.ErrNoMesh) {
		t.Fatalf("emit without mesh error = %v, want ErrNoMesh", err)
	}
	mustEmitterMesh(t, s, []impl.Triangle{largeTriangle()})
	if _, err := s.Emit(); !errors.Is(err, impl.ErrNoDirection) {
		t.Fatalf("emit without direction error = %v, want ErrNoDirection", err)
	}
	mustEmitDirection(t, s, upNormal())
	mustEmitSamples(t, s)
}

func TestEmitReturnsBudgetedSamples(t *testing.T) {
	cfg := emitterConfig()
	cfg.MaxSamplesPerFrame = 10
	s := impl.NewMeshSurfaceEmitterSampler(cfg)
	mustEmitterMesh(t, s, []impl.Triangle{largeTriangle()})
	mustEmitDirection(t, s, upNormal())
	mustEmitterFrame(t, s, 1, 10)
	samples := mustEmitSamples(t, s)
	if len(samples) != 10 {
		t.Fatalf("samples = %d, want 10", len(samples))
	}
	if pending := s.Pending(); pending != 0 {
		t.Fatalf("Pending = %d, want 0", pending)
	}
	for i, sample := range samples {
		if sample.FrameID != 1 || sample.Index != i || sample.Triangle != 0 {
			t.Fatalf("sample %d = %+v, want frame 1 index %d triangle 0", i, sample, i)
		}
	}
}

func TestSamplesLieInsideTriangles(t *testing.T) {
	cfg := emitterConfig()
	cfg.MaxSamplesPerFrame = 50
	s := impl.NewMeshSurfaceEmitterSampler(cfg)
	triangle := largeTriangle()
	mustEmitterMesh(t, s, []impl.Triangle{triangle})
	mustEmitDirection(t, s, upNormal())
	mustEmitterFrame(t, s, 1, 50)
	samples := mustEmitSamples(t, s)
	if len(samples) != 50 {
		t.Fatalf("samples = %d, want 50", len(samples))
	}
	for i, sample := range samples {
		bary := sample.Bary
		if bary.X < -1e-9 || bary.Y < -1e-9 || bary.Z < -1e-9 {
			t.Fatalf("sample %d barycentric = %+v, want non-negative coordinates", i, bary)
		}
		if math.Abs(bary.X+bary.Y+bary.Z-1) > 1e-9 {
			t.Fatalf("sample %d barycentric sum = %v, want 1", i, bary.X+bary.Y+bary.Z)
		}
		want := impl.Vec3{
			X: triangle.A.X*bary.X + triangle.B.X*bary.Y + triangle.C.X*bary.Z,
			Y: triangle.A.Y*bary.X + triangle.B.Y*bary.Y + triangle.C.Y*bary.Z,
			Z: triangle.A.Z*bary.X + triangle.B.Z*bary.Y + triangle.C.Z*bary.Z,
		}
		if math.Abs(sample.Position.X-want.X) > 1e-9 || math.Abs(sample.Position.Y-want.Y) > 1e-9 || math.Abs(sample.Position.Z-want.Z) > 1e-9 {
			t.Fatalf("sample %d position = %+v, want %+v", i, sample.Position, want)
		}
		if math.Abs(sample.Normal.Z-1) > 1e-9 {
			t.Fatalf("sample %d normal = %+v, want an up normal", i, sample.Normal)
		}
	}
}

func TestAreaWeightedSampling(t *testing.T) {
	cfg := emitterConfig()
	cfg.MaxSamplesPerFrame = 400
	s := impl.NewMeshSurfaceEmitterSampler(cfg)
	mustEmitterMesh(t, s, []impl.Triangle{largeTriangle(), smallTriangle()})
	mustEmitDirection(t, s, upNormal())
	mustEmitterFrame(t, s, 1, 400)
	samples := mustEmitSamples(t, s)
	if len(samples) != 400 {
		t.Fatalf("samples = %d, want 400", len(samples))
	}
	counts := [2]int{}
	for _, sample := range samples {
		if sample.Triangle < 0 || sample.Triangle > 1 {
			t.Fatalf("triangle index = %d, want 0 or 1", sample.Triangle)
		}
		counts[sample.Triangle]++
	}
	if counts[0] < 200 || counts[1] < 20 {
		t.Fatalf("triangle counts = %v, want a strong 3:1 split", counts)
	}
	ratio := float64(counts[0]) / float64(counts[1])
	if ratio < 2.0 || ratio > 4.5 {
		t.Fatalf("triangle ratio = %.3f from %v, want close to 3", ratio, counts)
	}
}

func TestEmitIsDeterministic(t *testing.T) {
	run := func() []impl.SurfaceSample {
		s := impl.NewMeshSurfaceEmitterSampler(emitterConfig())
		mustEmitterMesh(t, s, []impl.Triangle{largeTriangle(), smallTriangle()})
		mustEmitDirection(t, s, impl.Vec3{X: 1, Y: 1, Z: 3})
		mustEmitterFrame(t, s, 9, 64)
		return mustEmitSamples(t, s)
	}
	first := run()
	second := run()
	if !reflect.DeepEqual(first, second) {
		t.Fatal("identical mesh, direction, frame and seed produced different samples")
	}
}

func TestSampleBudgetDefersAcrossFrames(t *testing.T) {
	cfg := emitterConfig()
	cfg.MaxSamplesPerFrame = 2
	s := impl.NewMeshSurfaceEmitterSampler(cfg)
	mustEmitterMesh(t, s, []impl.Triangle{largeTriangle()})
	mustEmitDirection(t, s, upNormal())
	mustEmitterFrame(t, s, 1, 5)
	if pending := s.Pending(); pending != 5 {
		t.Fatalf("Pending after request = %d, want 5", pending)
	}
	first := mustEmitSamples(t, s)
	if len(first) != 2 || first[0].FrameID != 1 || first[1].FrameID != 1 {
		t.Fatalf("first batch = %+v, want two frame 1 samples", first)
	}
	if pending := s.Pending(); pending != 3 {
		t.Fatalf("Pending after first batch = %d, want 3", pending)
	}
	mustEmitterFrame(t, s, 2, 0)
	second := mustEmitSamples(t, s)
	if len(second) != 2 || second[0].FrameID != 2 || second[1].FrameID != 2 {
		t.Fatalf("second batch = %+v, want two frame 2 samples", second)
	}
	if pending := s.Pending(); pending != 1 {
		t.Fatalf("Pending after second batch = %d, want 1", pending)
	}
	mustEmitterFrame(t, s, 3, 0)
	third := mustEmitSamples(t, s)
	if len(third) != 1 || third[0].FrameID != 3 {
		t.Fatalf("third batch = %+v, want one frame 3 sample", third)
	}
	if pending := s.Pending(); pending != 0 {
		t.Fatalf("Pending after third batch = %d, want 0", pending)
	}
}

func TestNormalFilteringRemovesBackFacingTriangle(t *testing.T) {
	cfg := emitterConfig()
	cfg.MaxSamplesPerFrame = 100
	cfg.MaxNormalAngle = 30
	s := impl.NewMeshSurfaceEmitterSampler(cfg)
	mustEmitterMesh(t, s, []impl.Triangle{largeTriangle(), backTriangle()})
	mustEmitDirection(t, s, upNormal())
	mustEmitterFrame(t, s, 1, 100)
	samples := mustEmitSamples(t, s)
	if len(samples) != 100 {
		t.Fatalf("samples = %d, want 100", len(samples))
	}
	for i, sample := range samples {
		if sample.Triangle != 0 {
			t.Fatalf("sample %d landed on filtered triangle %d", i, sample.Triangle)
		}
	}
	if stats := s.Stats(); stats.Filtered != 1 {
		t.Fatalf("Stats.Filtered = %d, want 1", stats.Filtered)
	}
}

func TestStatsCountSamplesAndFrames(t *testing.T) {
	cfg := emitterConfig()
	cfg.MaxSamplesPerFrame = 8
	s := impl.NewMeshSurfaceEmitterSampler(cfg)
	mustEmitterMesh(t, s, []impl.Triangle{largeTriangle()})
	mustEmitDirection(t, s, upNormal())
	mustEmitterFrame(t, s, 1, 8)
	mustEmitSamples(t, s)
	stats := s.Stats()
	if stats.Frames != 1 || stats.Samples != 8 || stats.Deferred != 0 || stats.Filtered != 0 {
		t.Fatalf("Stats = %+v, want one frame, eight samples and nothing deferred", stats)
	}
}

func TestSnapshotRestoreContinuesSampling(t *testing.T) {
	build := func() *impl.MeshSurfaceEmitterSampler {
		cfg := emitterConfig()
		cfg.MaxSamplesPerFrame = 3
		s := impl.NewMeshSurfaceEmitterSampler(cfg)
		mustEmitterMesh(t, s, []impl.Triangle{largeTriangle(), smallTriangle()})
		mustEmitDirection(t, s, upNormal())
		mustEmitterFrame(t, s, 5, 6)
		mustEmitSamples(t, s)
		return s
	}
	uninterrupted := build()
	want := mustEmitSamples(t, uninterrupted)

	interrupted := build()
	data, err := interrupted.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewMeshSurfaceEmitterSampler(impl.EmitConfig{})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != interrupted.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), interrupted.Config())
	}
	if pending := restored.Pending(); pending != interrupted.Pending() {
		t.Fatalf("restored Pending = %d, want %d", pending, interrupted.Pending())
	}
	got := mustEmitSamples(t, restored)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("restored batch = %+v, want %+v", got, want)
	}
	if restored.Stats() != uninterrupted.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), uninterrupted.Stats())
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	s := impl.NewMeshSurfaceEmitterSampler(emitterConfig())
	mustEmitterMesh(t, s, []impl.Triangle{largeTriangle()})
	mustEmitDirection(t, s, upNormal())
	mustEmitterFrame(t, s, 1, 5)
	mustEmitSamples(t, s)
	before := s.Pending()
	if err := s.Restore([]byte("not-an-emitter-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := s.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	after := s.Pending()
	if after != before {
		t.Fatalf("Pending after malformed restore = %d, want %d", after, before)
	}
	if stats := s.Stats(); stats.Samples == 0 {
		t.Fatal("malformed restore cleared the emitted samples")
	}
}

func TestEmitWithZeroRequestReturnsNothing(t *testing.T) {
	s := impl.NewMeshSurfaceEmitterSampler(emitterConfig())
	mustEmitterMesh(t, s, []impl.Triangle{largeTriangle()})
	mustEmitDirection(t, s, upNormal())
	mustEmitterFrame(t, s, 1, 0)
	samples := mustEmitSamples(t, s)
	if len(samples) != 0 {
		t.Fatalf("samples = %d, want none", len(samples))
	}
	if pending := s.Pending(); pending != 0 {
		t.Fatalf("Pending = %d, want 0", pending)
	}
}

func TestConsecutiveBatchesUseDistinctIndices(t *testing.T) {
	cfg := emitterConfig()
	cfg.MaxSamplesPerFrame = 3
	s := impl.NewMeshSurfaceEmitterSampler(cfg)
	mustEmitterMesh(t, s, []impl.Triangle{largeTriangle()})
	mustEmitDirection(t, s, upNormal())
	mustEmitterFrame(t, s, 7, 6)
	first := mustEmitSamples(t, s)
	second := mustEmitSamples(t, s)
	if len(first) != 3 || len(second) != 3 {
		t.Fatalf("batches = %d/%d, want 3/3", len(first), len(second))
	}
	seen := map[int]bool{}
	for _, sample := range append(append([]impl.SurfaceSample{}, first...), second...) {
		if seen[sample.Index] {
			t.Fatalf("sample index %d was emitted twice", sample.Index)
		}
		seen[sample.Index] = true
		if sample.FrameID != 7 {
			t.Fatalf("sample frame = %d, want 7", sample.FrameID)
		}
	}
	for i := 0; i < 6; i++ {
		if !seen[i] {
			t.Fatalf("sample index %d was never emitted", i)
		}
	}
}
