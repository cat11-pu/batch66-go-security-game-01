package task

import (
	"errors"
	"math"
	"reflect"
	"testing"

	impl "gsb/batch66-go-game-render-02"
)

func newFollower() *impl.RailCameraPathFollower {
	return impl.NewRailCameraPathFollower(impl.PathFollowerConfig{
		Speed:             2,
		LookAhead:         1,
		RollGain:          0,
		MaxRollDeg:        20,
		MaxStep:           1000,
		SamplesPerSegment: 16,
	})
}

func lineSegment(from, to impl.Vec3) impl.PathSegment {
	third := impl.Vec3{
		X: (to.X - from.X) / 3,
		Y: (to.Y - from.Y) / 3,
		Z: (to.Z - from.Z) / 3,
	}
	return impl.PathSegment{
		P0: from,
		P1: impl.Vec3{X: from.X + third.X, Y: from.Y + third.Y, Z: from.Z + third.Z},
		P2: impl.Vec3{X: from.X + 2*third.X, Y: from.Y + 2*third.Y, Z: from.Z + 2*third.Z},
		P3: to,
	}
}

func twoSegmentPath() []impl.PathSegment {
	joint := impl.Vec3{X: 10, Y: 0, Z: 0}
	return []impl.PathSegment{
		lineSegment(impl.Vec3{X: 0, Y: 0, Z: 0}, joint),
		lineSegment(joint, impl.Vec3{X: 10, Y: 0, Z: 20}),
	}
}

func curvedSegment() impl.PathSegment {
	return impl.PathSegment{
		P0: impl.Vec3{X: 0, Y: 0, Z: 0},
		P1: impl.Vec3{X: 0, Y: 0, Z: 8},
		P2: impl.Vec3{X: 8, Y: 0, Z: 12},
		P3: impl.Vec3{X: 12, Y: 0, Z: 12},
	}
}

func lengthOf(v impl.Vec3) float64 {
	return math.Sqrt(v.X*v.X + v.Y*v.Y + v.Z*v.Z)
}

func near(a, b float64) bool {
	return math.Abs(a-b) < 1e-6
}

func mustBuild(t *testing.T, f *impl.RailCameraPathFollower, segments []impl.PathSegment) impl.PathInfo {
	t.Helper()
	info, err := f.BuildPath("rail-a", segments)
	if err != nil {
		t.Fatalf("BuildPath failed: %v", err)
	}
	return info
}

func mustSeek(t *testing.T, f *impl.RailCameraPathFollower, arc float64) impl.Pose {
	t.Helper()
	pose, err := f.Seek(arc)
	if err != nil {
		t.Fatalf("Seek(%v) failed: %v", arc, err)
	}
	return pose
}

func mustAdvance(t *testing.T, f *impl.RailCameraPathFollower, dt float64) impl.Pose {
	t.Helper()
	pose, err := f.Advance(dt)
	if err != nil {
		t.Fatalf("Advance(%v) failed: %v", dt, err)
	}
	return pose
}

func TestBuildPathValidatesSegments(t *testing.T) {
	f := newFollower()
	if _, err := f.BuildPath("", twoSegmentPath()); !errors.Is(err, impl.ErrInvalidPath) {
		t.Fatalf("blank path id error = %v, want ErrInvalidPath", err)
	}
	if _, err := f.BuildPath("rail-a", nil); !errors.Is(err, impl.ErrInvalidPath) {
		t.Fatalf("empty path error = %v, want ErrInvalidPath", err)
	}
	gapped := twoSegmentPath()
	gapped[1].P0 = impl.Vec3{X: 11, Y: 0, Z: 0}
	if _, err := f.BuildPath("rail-a", gapped); !errors.Is(err, impl.ErrPathGap) {
		t.Fatalf("gapped path error = %v, want ErrPathGap", err)
	}
	if _, ok := f.CurrentPath(); ok {
		t.Fatal("rejected paths must not become current")
	}
}

func TestZeroLengthSegmentSkipped(t *testing.T) {
	f := newFollower()
	joint := impl.Vec3{X: 10, Y: 0, Z: 0}
	degenerate := impl.PathSegment{P0: joint, P1: joint, P2: joint, P3: joint}
	info := mustBuild(t, f, []impl.PathSegment{
		lineSegment(impl.Vec3{X: 0, Y: 0, Z: 0}, joint),
		degenerate,
		lineSegment(joint, impl.Vec3{X: 10, Y: 0, Z: 20}),
	})
	if info.Segments != 3 || info.Skipped != 1 {
		t.Fatalf("info = %+v, want 3 input segments with 1 skipped", info)
	}
	if !near(info.Length, 30) {
		t.Fatalf("length = %v, want 30 without the degenerate span", info.Length)
	}
	pose := mustSeek(t, f, 15)
	if !near(pose.Pos.X, 10) || !near(pose.Pos.Z, 5) {
		t.Fatalf("pose at arc 15 = %+v, want the middle of the second straight span", pose.Pos)
	}
}

func TestAdvanceUsesArcLengthRatio(t *testing.T) {
	f := newFollower()
	mustBuild(t, f, twoSegmentPath())
	for i := 0; i < 10; i++ {
		mustAdvance(t, f, 0.5)
	}
	if !near(f.Cursor(), 10) {
		t.Fatalf("cursor after first span = %v, want 10", f.Cursor())
	}
	for i := 0; i < 20; i++ {
		mustAdvance(t, f, 0.5)
	}
	if !near(f.Cursor(), 30) {
		t.Fatalf("cursor after both spans = %v, want 30", f.Cursor())
	}
	pose := mustSeek(t, f, 30)
	if !near(pose.Pos.Z, 20) {
		t.Fatalf("final position = %+v, want the path end", pose.Pos)
	}
}

func TestMaxStepClampsSingleAdvance(t *testing.T) {
	f := impl.NewRailCameraPathFollower(impl.PathFollowerConfig{
		Speed:             100,
		LookAhead:         1,
		MaxRollDeg:        20,
		MaxStep:           2,
		SamplesPerSegment: 8,
	})
	mustBuild(t, f, twoSegmentPath())
	first := mustAdvance(t, f, 1)
	if !near(first.Arc, 2) {
		t.Fatalf("first advance arc = %v, want the step cap 2", first.Arc)
	}
	second := mustAdvance(t, f, 1)
	if !near(second.Arc, 4) {
		t.Fatalf("second advance arc = %v, want 4", second.Arc)
	}
	if !near(second.Pos.X, 4) {
		t.Fatalf("position = %+v, want x=4 on the first straight span", second.Pos)
	}
}

func TestAdvanceAtEndClamps(t *testing.T) {
	f := newFollower()
	mustBuild(t, f, twoSegmentPath())
	mustSeek(t, f, 1000)
	if !near(f.Cursor(), 30) {
		t.Fatalf("cursor at end = %v, want 30", f.Cursor())
	}
	pose := mustAdvance(t, f, 5)
	if !near(pose.Arc, 30) || !near(pose.Pos.Z, 20) {
		t.Fatalf("advance past the end = %+v, want to stay at the end", pose)
	}
	mustAdvance(t, f, 5)
	if stats := f.Stats(); stats.EndHits != 2 {
		t.Fatalf("end hits = %d, want 2", stats.EndHits)
	}
}

func TestSeekClampsAndRequiresPath(t *testing.T) {
	empty := newFollower()
	if _, err := empty.Seek(5); !errors.Is(err, impl.ErrNoPath) {
		t.Fatalf("seek without a path error = %v, want ErrNoPath", err)
	}
	f := newFollower()
	mustBuild(t, f, twoSegmentPath())
	start := mustSeek(t, f, -5)
	if !near(start.Arc, 0) || !near(start.Pos.X, 0) || !near(start.Pos.Z, 0) {
		t.Fatalf("negative seek = %+v, want the path start", start)
	}
	end := mustSeek(t, f, 1e6)
	if !near(end.Arc, 30) || !near(end.Pos.Z, 20) {
		t.Fatalf("far seek = %+v, want the path end", end)
	}
	if !near(f.Cursor(), 30) {
		t.Fatalf("cursor = %v, want 30", f.Cursor())
	}
}

func TestPoseTangentIsUnit(t *testing.T) {
	f := newFollower()
	mustBuild(t, f, twoSegmentPath())
	pose := mustSeek(t, f, 15)
	if math.Abs(lengthOf(pose.Tangent)-1) > 1e-9 {
		t.Fatalf("tangent length = %v, want 1", lengthOf(pose.Tangent))
	}
	if pose.Segment != 1 {
		t.Fatalf("segment = %d, want 1 after the joint", pose.Segment)
	}
	current, ok := f.Pose()
	if !ok || !reflect.DeepEqual(current, pose) {
		t.Fatalf("Pose = %+v/%v, want %+v", current, ok, pose)
	}
}

func TestLookAheadChangesTangent(t *testing.T) {
	f := newFollower()
	mustBuild(t, f, []impl.PathSegment{curvedSegment()})
	if err := f.SetLookAhead(0.2); err != nil {
		t.Fatalf("SetLookAhead failed: %v", err)
	}
	short := mustSeek(t, f, 4)
	if err := f.SetLookAhead(8); err != nil {
		t.Fatalf("SetLookAhead failed: %v", err)
	}
	long := mustSeek(t, f, 4)
	diff := math.Abs(short.Tangent.X-long.Tangent.X) +
		math.Abs(short.Tangent.Y-long.Tangent.Y) +
		math.Abs(short.Tangent.Z-long.Tangent.Z)
	if diff < 1e-6 {
		t.Fatalf("tangent did not change with look ahead: %v vs %v", short.Tangent, long.Tangent)
	}
	if math.Abs(lengthOf(long.Tangent)-1) > 1e-9 {
		t.Fatalf("long look ahead tangent length = %v, want 1", lengthOf(long.Tangent))
	}
}

func TestRollIsClampedToLimit(t *testing.T) {
	f := impl.NewRailCameraPathFollower(impl.PathFollowerConfig{
		Speed:             2,
		LookAhead:         1,
		RollGain:          500,
		MaxRollDeg:        10,
		MaxStep:           1000,
		SamplesPerSegment: 32,
	})
	info := mustBuild(t, f, []impl.PathSegment{curvedSegment()})
	peak := 0.0
	for arc := 0.5; arc < info.Length; arc += 0.5 {
		pose := mustSeek(t, f, arc)
		if math.Abs(pose.RollDeg) > 10+1e-9 {
			t.Fatalf("roll at arc %v = %v, want it clamped to 10", arc, pose.RollDeg)
		}
		if math.Abs(pose.RollDeg) > peak {
			peak = math.Abs(pose.RollDeg)
		}
	}
	if peak < 0.1 {
		t.Fatalf("peak roll = %v on a curved path, want a non-zero clamped roll", peak)
	}
}

func TestResetReturnsToStart(t *testing.T) {
	f := newFollower()
	mustBuild(t, f, twoSegmentPath())
	mustAdvance(t, f, 0.5)
	mustAdvance(t, f, 0.5)
	if err := f.Reset(); err != nil {
		t.Fatalf("Reset failed: %v", err)
	}
	if !near(f.Cursor(), 0) {
		t.Fatalf("cursor after reset = %v, want 0", f.Cursor())
	}
	pose, ok := f.Pose()
	if !ok || !near(pose.Pos.X, 0) || !near(pose.Pos.Z, 0) {
		t.Fatalf("pose after reset = %+v/%v, want the path start", pose, ok)
	}
	stats := f.Stats()
	if stats.Advances != 0 || stats.EndHits != 0 {
		t.Fatalf("stats after reset = %+v, want cleared counters", stats)
	}
}

func TestSnapshotRestorePreservesCursor(t *testing.T) {
	f := newFollower()
	mustBuild(t, f, twoSegmentPath())
	for i := 0; i < 5; i++ {
		mustAdvance(t, f, 0.5)
	}
	data, err := f.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	original := mustAdvance(t, f, 0.5)
	restored := newFollower()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if !near(restored.Cursor(), 5) {
		t.Fatalf("restored cursor = %v, want 5", restored.Cursor())
	}
	info, ok := restored.CurrentPath()
	if !ok || !near(info.Length, 30) {
		t.Fatalf("restored path = %+v/%v, want length 30", info, ok)
	}
	continued := mustAdvance(t, restored, 0.5)
	if !near(continued.Arc, original.Arc) ||
		!near(continued.Pos.X, original.Pos.X) ||
		!near(continued.Pos.Z, original.Pos.Z) {
		t.Fatalf("continued pose = %+v, want %+v", continued, original)
	}
}

func TestRestoreRejectsMalformedPayload(t *testing.T) {
	f := newFollower()
	mustBuild(t, f, twoSegmentPath())
	mustAdvance(t, f, 0.5)
	before := f.Stats()
	if err := f.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := f.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if after := f.Stats(); after != before {
		t.Fatalf("stats after bad restore = %+v, want %+v", after, before)
	}
	if !near(f.Cursor(), 1) {
		t.Fatalf("cursor after bad restore = %v, want 1", f.Cursor())
	}
}

func TestSettersValidateAndConfig(t *testing.T) {
	f := impl.NewRailCameraPathFollower(impl.PathFollowerConfig{
		Speed:             3,
		LookAhead:         1,
		RollGain:          0.5,
		MaxRollDeg:        25,
		MaxStep:           50,
		SamplesPerSegment: 8,
	})
	if cfg := f.Config(); cfg.Speed != 3 || cfg.MaxStep != 50 || cfg.SamplesPerSegment != 8 {
		t.Fatalf("Config = %+v, want the constructor values", cfg)
	}
	if err := f.SetSpeed(-1); !errors.Is(err, impl.ErrInvalidParam) {
		t.Fatalf("negative speed error = %v, want ErrInvalidParam", err)
	}
	if err := f.SetSpeed(0); !errors.Is(err, impl.ErrInvalidParam) {
		t.Fatalf("zero speed error = %v, want ErrInvalidParam", err)
	}
	if err := f.SetLookAhead(-0.5); !errors.Is(err, impl.ErrInvalidParam) {
		t.Fatalf("negative look ahead error = %v, want ErrInvalidParam", err)
	}
	if err := f.SetRollGain(-1); !errors.Is(err, impl.ErrInvalidParam) {
		t.Fatalf("negative roll gain error = %v, want ErrInvalidParam", err)
	}
	if err := f.SetSpeed(2.5); err != nil {
		t.Fatalf("valid speed failed: %v", err)
	}
	if err := f.SetLookAhead(0); err != nil {
		t.Fatalf("zero look ahead failed: %v", err)
	}
	if err := f.SetRollGain(0); err != nil {
		t.Fatalf("zero roll gain failed: %v", err)
	}
}

func TestDeterministicAdvanceSequence(t *testing.T) {
	left := newFollower()
	right := newFollower()
	segments := []impl.PathSegment{curvedSegment()}
	mustBuild(t, left, segments)
	mustBuild(t, right, segments)
	for i := 0; i < 12; i++ {
		leftPose := mustAdvance(t, left, 0.25)
		rightPose := mustAdvance(t, right, 0.25)
		if !reflect.DeepEqual(leftPose, rightPose) {
			t.Fatalf("poses diverged at step %d: %+v vs %+v", i, leftPose, rightPose)
		}
	}
}

func TestStatsCountsSamplesAdvancesAndEndHits(t *testing.T) {
	f := newFollower()
	mustBuild(t, f, twoSegmentPath())
	for i := 0; i < 3; i++ {
		mustAdvance(t, f, 0.5)
	}
	mustSeek(t, f, 30)
	mustAdvance(t, f, 1)
	stats := f.Stats()
	if stats.Segments != 2 {
		t.Fatalf("segments = %d, want 2", stats.Segments)
	}
	if stats.Samples != 34 {
		t.Fatalf("samples = %d, want 34 arc table samples", stats.Samples)
	}
	if stats.Advances != 3 || stats.EndHits != 1 {
		t.Fatalf("advances/end hits = %d/%d, want 3/1", stats.Advances, stats.EndHits)
	}
}
