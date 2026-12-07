package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch66-go-game-av-06"
)

func buildFrame(t *testing.T, w, h, rotation int, mirror bool, luma []byte) *impl.Frame {
	t.Helper()
	if len(luma) != w*h {
		t.Fatalf("luma length = %d, want %d", len(luma), w*h)
	}
	cw, ch := w/2, h/2
	if cw < 1 {
		cw = 1
	}
	if ch < 1 {
		ch = 1
	}
	f := &impl.Frame{Width: w, Height: h, Rotation: rotation, Mirror: mirror}
	f.Planes[0] = impl.Plane{Width: w, Height: h, Stride: w, Pixels: append([]byte(nil), luma...)}
	for i := 1; i < 3; i++ {
		f.Planes[i] = impl.Plane{Width: cw, Height: ch, Stride: cw, Pixels: make([]byte, cw*ch)}
	}
	return f
}

func lumaOf(f *impl.Frame) []byte {
	return append([]byte(nil), f.Planes[0].Pixels[:f.Width*f.Height]...)
}

func assertLuma(t *testing.T, label string, got, want []byte) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%s length = %d, want %d", label, len(got), len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("%s[%d] = %d, want %d; got %v, want %v", label, i, got[i], want[i], got, want)
		}
	}
}

func TestTargetSizeSwapsQuarterTurnsAndValidates(t *testing.T) {
	applier := impl.NewFrameOrientationApplier(impl.OrientationConfig{MaxPixels: 100})
	cases := []struct {
		w, h, rotation     int
		wantWidth, wantHit int
	}{
		{3, 2, 0, 3, 2},
		{3, 2, 90, 2, 3},
		{3, 2, 180, 3, 2},
		{3, 2, 270, 2, 3},
	}
	for _, c := range cases {
		width, height, err := applier.TargetSize(c.w, c.h, c.rotation)
		if err != nil {
			t.Fatalf("TargetSize(%d,%d,%d) error = %v, want nil", c.w, c.h, c.rotation, err)
		}
		if width != c.wantWidth || height != c.wantHit {
			t.Fatalf("TargetSize(%d,%d,%d) = %dx%d, want %dx%d", c.w, c.h, c.rotation, width, height, c.wantWidth, c.wantHit)
		}
	}
	if _, _, err := applier.TargetSize(3, 2, 45); !errors.Is(err, impl.ErrBadRotation) {
		t.Fatalf("TargetSize rotation 45 error = %v, want ErrBadRotation", err)
	}
	if _, _, err := applier.TargetSize(0, 2, 90); !errors.Is(err, impl.ErrInvalidFrame) {
		t.Fatalf("TargetSize zero width error = %v, want ErrInvalidFrame", err)
	}
	if _, _, err := applier.TargetSize(3, -1, 0); !errors.Is(err, impl.ErrInvalidFrame) {
		t.Fatalf("TargetSize negative height error = %v, want ErrInvalidFrame", err)
	}
}

func TestValidateRejectsMalformedFrame(t *testing.T) {
	applier := impl.NewFrameOrientationApplier(impl.OrientationConfig{})
	valid := buildFrame(t, 3, 2, 0, false, []byte{1, 2, 3, 4, 5, 6})
	if err := applier.Validate(valid); err != nil {
		t.Fatalf("Validate(valid) error = %v, want nil", err)
	}
	if err := applier.Validate(nil); !errors.Is(err, impl.ErrInvalidFrame) {
		t.Fatalf("Validate(nil) error = %v, want ErrInvalidFrame", err)
	}
	zeroWidth := buildFrame(t, 3, 2, 0, false, []byte{1, 2, 3, 4, 5, 6})
	zeroWidth.Width = 0
	if err := applier.Validate(zeroWidth); !errors.Is(err, impl.ErrInvalidFrame) {
		t.Fatalf("Validate(zero width) error = %v, want ErrInvalidFrame", err)
	}
	short := buildFrame(t, 3, 2, 0, false, []byte{1, 2, 3, 4, 5, 6})
	short.Planes[0].Pixels = short.Planes[0].Pixels[:5]
	if err := applier.Validate(short); !errors.Is(err, impl.ErrInvalidFrame) {
		t.Fatalf("Validate(short plane) error = %v, want ErrInvalidFrame", err)
	}
	narrowStride := buildFrame(t, 3, 2, 0, false, []byte{1, 2, 3, 4, 5, 6})
	narrowStride.Planes[0].Stride = 2
	if err := applier.Validate(narrowStride); !errors.Is(err, impl.ErrInvalidFrame) {
		t.Fatalf("Validate(stride below width) error = %v, want ErrInvalidFrame", err)
	}
	badRotation := buildFrame(t, 3, 2, 0, false, []byte{1, 2, 3, 4, 5, 6})
	badRotation.Rotation = 45
	if err := applier.Validate(badRotation); !errors.Is(err, impl.ErrBadRotation) {
		t.Fatalf("Validate(rotation 45) error = %v, want ErrBadRotation", err)
	}
}

func TestSetRotationAndMirrorValidateMetadata(t *testing.T) {
	applier := impl.NewFrameOrientationApplier(impl.OrientationConfig{})
	frame := buildFrame(t, 4, 2, 0, false, make([]byte, 8))
	if err := applier.SetRotation(frame, 270); err != nil || frame.Rotation != 270 {
		t.Fatalf("SetRotation(270) = %v, rotation = %d, want nil and 270", err, frame.Rotation)
	}
	if err := applier.SetRotation(frame, 45); !errors.Is(err, impl.ErrBadRotation) {
		t.Fatalf("SetRotation(45) error = %v, want ErrBadRotation", err)
	}
	if frame.Rotation != 270 {
		t.Fatalf("rotation after rejected update = %d, want 270", frame.Rotation)
	}
	if err := applier.SetMirror(frame, true); err != nil || !frame.Mirror {
		t.Fatalf("SetMirror(true) = %v, mirror = %v, want nil and true", err, frame.Mirror)
	}
	if err := applier.SetMirror(nil, true); !errors.Is(err, impl.ErrInvalidFrame) {
		t.Fatalf("SetMirror(nil) error = %v, want ErrInvalidFrame", err)
	}
	if err := applier.SetRotation(nil, 90); !errors.Is(err, impl.ErrInvalidFrame) {
		t.Fatalf("SetRotation(nil) error = %v, want ErrInvalidFrame", err)
	}
}

func TestClearMetadataZeroesOrientation(t *testing.T) {
	applier := impl.NewFrameOrientationApplier(impl.OrientationConfig{})
	frame := buildFrame(t, 4, 2, 90, true, make([]byte, 8))
	if err := applier.ClearMetadata(frame); err != nil {
		t.Fatalf("ClearMetadata error = %v, want nil", err)
	}
	if frame.Rotation != 0 || frame.Mirror {
		t.Fatalf("metadata after clear = %d/%v, want 0/false", frame.Rotation, frame.Mirror)
	}
	if err := applier.ClearMetadata(nil); !errors.Is(err, impl.ErrInvalidFrame) {
		t.Fatalf("ClearMetadata(nil) error = %v, want ErrInvalidFrame", err)
	}
}

func TestApplyIdentityKeepsPixels(t *testing.T) {
	applier := impl.NewFrameOrientationApplier(impl.OrientationConfig{MaxPixels: 64})
	frame := buildFrame(t, 4, 2, 0, false, []byte{1, 2, 3, 4, 5, 6, 7, 8})
	out, err := applier.Apply(frame)
	if err != nil {
		t.Fatalf("Apply error = %v, want nil", err)
	}
	if out.Width != 4 || out.Height != 2 {
		t.Fatalf("identity size = %dx%d, want 4x2", out.Width, out.Height)
	}
	if out.Planes[0].Width != 4 || out.Planes[0].Height != 2 {
		t.Fatalf("identity plane = %dx%d, want 4x2", out.Planes[0].Width, out.Planes[0].Height)
	}
	assertLuma(t, "identity luma", lumaOf(out), []byte{1, 2, 3, 4, 5, 6, 7, 8})
	if out.Rotation != 0 || out.Mirror {
		t.Fatalf("output metadata = %d/%v, want 0/false", out.Rotation, out.Mirror)
	}
	assertLuma(t, "source luma", lumaOf(frame), []byte{1, 2, 3, 4, 5, 6, 7, 8})
}

func TestApplyRotate180ReversesBothAxes(t *testing.T) {
	applier := impl.NewFrameOrientationApplier(impl.OrientationConfig{})
	frame := buildFrame(t, 3, 2, 180, false, []byte{1, 2, 3, 4, 5, 6})
	out, err := applier.Apply(frame)
	if err != nil {
		t.Fatalf("Apply(180) error = %v, want nil", err)
	}
	if out.Width != 3 || out.Height != 2 {
		t.Fatalf("180 size = %dx%d, want 3x2", out.Width, out.Height)
	}
	assertLuma(t, "180 luma", lumaOf(out), []byte{6, 5, 4, 3, 2, 1})
	if out.Rotation != 0 || out.Mirror {
		t.Fatalf("180 output metadata = %d/%v, want 0/false", out.Rotation, out.Mirror)
	}
	if frame.Rotation != 180 {
		t.Fatalf("source rotation after apply = %d, want 180", frame.Rotation)
	}
}

func TestApplyRotate90MapsCorners(t *testing.T) {
	applier := impl.NewFrameOrientationApplier(impl.OrientationConfig{})
	frame := buildFrame(t, 3, 2, 90, false, []byte{1, 2, 3, 4, 5, 6})
	out, err := applier.Apply(frame)
	if err != nil {
		t.Fatalf("Apply(90) error = %v, want nil", err)
	}
	if out.Width != 2 || out.Height != 3 {
		t.Fatalf("90 size = %dx%d, want 2x3", out.Width, out.Height)
	}
	if out.Planes[0].Width != 2 || out.Planes[0].Height != 3 {
		t.Fatalf("90 plane = %dx%d, want 2x3", out.Planes[0].Width, out.Planes[0].Height)
	}
	assertLuma(t, "90 luma", lumaOf(out), []byte{4, 1, 5, 2, 6, 3})
}

func TestApplyRotate270MapsCorners(t *testing.T) {
	applier := impl.NewFrameOrientationApplier(impl.OrientationConfig{})
	frame := buildFrame(t, 3, 2, 270, false, []byte{1, 2, 3, 4, 5, 6})
	out, err := applier.Apply(frame)
	if err != nil {
		t.Fatalf("Apply(270) error = %v, want nil", err)
	}
	if out.Width != 2 || out.Height != 3 {
		t.Fatalf("270 size = %dx%d, want 2x3", out.Width, out.Height)
	}
	assertLuma(t, "270 luma", lumaOf(out), []byte{3, 6, 2, 5, 1, 4})
}

func TestApplyMirrorFlipsUnrotatedFrame(t *testing.T) {
	applier := impl.NewFrameOrientationApplier(impl.OrientationConfig{})
	frame := buildFrame(t, 4, 2, 0, true, []byte{1, 2, 3, 4, 5, 6, 7, 8})
	out, err := applier.Apply(frame)
	if err != nil {
		t.Fatalf("Apply(mirror) error = %v, want nil", err)
	}
	assertLuma(t, "mirror luma", lumaOf(out), []byte{4, 3, 2, 1, 8, 7, 6, 5})
	if out.Mirror {
		t.Fatal("mirrored output still carries the mirror flag")
	}
}

func TestApplyIsDeterministicUnderConcurrency(t *testing.T) {
	applier := impl.NewFrameOrientationApplier(impl.OrientationConfig{})
	frame := buildFrame(t, 4, 2, 180, false, []byte{1, 2, 3, 4, 5, 6, 7, 8})
	const workers = 8
	results := make(chan []byte, workers)
	errs := make(chan error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			out, err := applier.Apply(frame)
			if err != nil {
				errs <- err
				return
			}
			results <- lumaOf(out)
		}()
	}
	wg.Wait()
	close(results)
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent Apply error = %v, want nil", err)
	}
	count := 0
	for got := range results {
		assertLuma(t, "concurrent luma", got, []byte{8, 7, 6, 5, 4, 3, 2, 1})
		count++
	}
	if count != workers {
		t.Fatalf("apply results = %d, want %d", count, workers)
	}
	if stats := applier.Stats(); stats.Applied != workers || stats.Rejected != 0 {
		t.Fatalf("stats = %+v, want %d applied and none rejected", stats, workers)
	}
}

func TestFrameBudgetRejectsOversizeTarget(t *testing.T) {
	applier := impl.NewFrameOrientationApplier(impl.OrientationConfig{MaxPixels: 10})
	frame := buildFrame(t, 4, 3, 90, true, []byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12})
	before := lumaOf(frame)
	if _, err := applier.Apply(frame); !errors.Is(err, impl.ErrFrameBudget) {
		t.Fatalf("Apply over budget error = %v, want ErrFrameBudget", err)
	}
	assertLuma(t, "source luma after rejection", lumaOf(frame), before)
	if frame.Rotation != 90 || !frame.Mirror {
		t.Fatalf("source metadata after rejection = %d/%v, want 90/true", frame.Rotation, frame.Mirror)
	}
	if stats := applier.Stats(); stats.Rejected != 1 || stats.Applied != 0 {
		t.Fatalf("stats after rejection = %+v, want one rejection and no apply", stats)
	}
}

func TestBeginStepFinishProcessesRows(t *testing.T) {
	applier := impl.NewFrameOrientationApplier(impl.OrientationConfig{})
	frame := buildFrame(t, 4, 3, 180, false, []byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12})
	if err := applier.Begin(frame); err != nil {
		t.Fatalf("Begin error = %v, want nil", err)
	}
	if done, total, active := applier.Progress(); done != 0 || total != 3 || !active {
		t.Fatalf("initial progress = %d/%d/%v, want 0/3/true", done, total, active)
	}
	moved, err := applier.Step(2)
	if err != nil || moved != 2 {
		t.Fatalf("Step(2) = %d/%v, want 2/nil", moved, err)
	}
	if done, total, active := applier.Progress(); done != 2 || total != 3 || !active {
		t.Fatalf("progress after step = %d/%d/%v, want 2/3/true", done, total, active)
	}
	moved, err = applier.Step(5)
	if err != nil || moved != 1 {
		t.Fatalf("final Step(5) = %d/%v, want 1/nil", moved, err)
	}
	if done, total, active := applier.Progress(); done != 3 || total != 3 || !active {
		t.Fatalf("progress before finish = %d/%d/%v, want 3/3/true", done, total, active)
	}
	out, err := applier.Finish()
	if err != nil {
		t.Fatalf("Finish error = %v, want nil", err)
	}
	assertLuma(t, "stepped luma", lumaOf(out), []byte{12, 11, 10, 9, 8, 7, 6, 5, 4, 3, 2, 1})
	if out.Rotation != 0 || out.Mirror {
		t.Fatalf("stepped output metadata = %d/%v, want 0/false", out.Rotation, out.Mirror)
	}
	if stats := applier.Stats(); stats.Applied != 1 || stats.RowsWritten != 3 {
		t.Fatalf("stats after finish = %+v, want one apply and three rows", stats)
	}
}

func TestFinishBeforeAllRowsFailsAndAbort(t *testing.T) {
	applier := impl.NewFrameOrientationApplier(impl.OrientationConfig{})
	frame := buildFrame(t, 4, 3, 0, false, make([]byte, 12))
	if err := applier.Begin(frame); err != nil {
		t.Fatalf("Begin error = %v, want nil", err)
	}
	if _, err := applier.Step(1); err != nil {
		t.Fatalf("Step(1) error = %v, want nil", err)
	}
	if _, err := applier.Finish(); !errors.Is(err, impl.ErrJobIncomplete) {
		t.Fatalf("early Finish error = %v, want ErrJobIncomplete", err)
	}
	if err := applier.Abort(); err != nil {
		t.Fatalf("Abort error = %v, want nil", err)
	}
	if _, _, active := applier.Progress(); active {
		t.Fatal("progress still active after Abort")
	}
	if _, err := applier.Step(1); !errors.Is(err, impl.ErrNoActiveJob) {
		t.Fatalf("Step after abort error = %v, want ErrNoActiveJob", err)
	}
	if _, err := applier.Finish(); !errors.Is(err, impl.ErrNoActiveJob) {
		t.Fatalf("Finish after abort error = %v, want ErrNoActiveJob", err)
	}
	if err := applier.Abort(); !errors.Is(err, impl.ErrNoActiveJob) {
		t.Fatalf("second Abort error = %v, want ErrNoActiveJob", err)
	}
}

func TestSnapshotRestoreResumesFromNextRow(t *testing.T) {
	applier := impl.NewFrameOrientationApplier(impl.OrientationConfig{MaxPixels: 64})
	frame := buildFrame(t, 4, 3, 90, false, []byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12})
	if err := applier.Begin(frame); err != nil {
		t.Fatalf("Begin error = %v, want nil", err)
	}
	if _, err := applier.Step(1); err != nil {
		t.Fatalf("Step(1) error = %v, want nil", err)
	}
	data, err := applier.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot error = %v, want nil", err)
	}
	restored := impl.NewFrameOrientationApplier(impl.OrientationConfig{})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore error = %v, want nil", err)
	}
	if done, total, active := restored.Progress(); done != 1 || total != 3 || !active {
		t.Fatalf("restored progress = %d/%d/%v, want 1/3/true", done, total, active)
	}
	if restored.Config().MaxPixels != 64 {
		t.Fatalf("restored budget = %d, want 64", restored.Config().MaxPixels)
	}
	if moved, err := restored.Step(2); err != nil || moved != 2 {
		t.Fatalf("restored Step(2) = %d/%v, want 2/nil", moved, err)
	}
	out, err := restored.Finish()
	if err != nil {
		t.Fatalf("restored Finish error = %v, want nil", err)
	}
	fresh := impl.NewFrameOrientationApplier(impl.OrientationConfig{MaxPixels: 64})
	want, err := fresh.Apply(buildFrame(t, 4, 3, 90, false, []byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12}))
	if err != nil {
		t.Fatalf("reference Apply error = %v, want nil", err)
	}
	assertLuma(t, "resumed luma", lumaOf(out), lumaOf(want))
	if stats := restored.Stats(); stats.Resumed != 1 || stats.Applied != 1 {
		t.Fatalf("restored stats = %+v, want one resumed apply", stats)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	applier := impl.NewFrameOrientationApplier(impl.OrientationConfig{})
	frame := buildFrame(t, 4, 3, 0, false, make([]byte, 12))
	if err := applier.Begin(frame); err != nil {
		t.Fatalf("Begin error = %v, want nil", err)
	}
	if _, err := applier.Step(1); err != nil {
		t.Fatalf("Step(1) error = %v, want nil", err)
	}
	beforeStats := applier.Stats()
	if err := applier.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(garbage) error = %v, want ErrBadSnapshot", err)
	}
	if err := applier.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(nil) error = %v, want ErrBadSnapshot", err)
	}
	if done, total, active := applier.Progress(); done != 1 || total != 3 || !active {
		t.Fatalf("progress after bad restore = %d/%d/%v, want 1/3/true", done, total, active)
	}
	if after := applier.Stats(); after != beforeStats {
		t.Fatalf("stats after bad restore = %+v, want %+v", after, beforeStats)
	}
}
