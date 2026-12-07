package task

import (
	"errors"
	"testing"

	impl "gsb/batch66-go-game-av-07"
)

func onesTable() [256]float64 {
	var table [256]float64
	for i := range table {
		table[i] = 1
	}
	return table
}

func edgeTable() [256]float64 {
	var table [256]float64
	for i := 0; i <= 50; i++ {
		table[i] = 1
	}
	return table
}

func newSmoother(radius, maxPixels int, table [256]float64) *impl.BilateralSkinSmoother {
	return impl.NewBilateralSkinSmoother(impl.SmoothConfig{Radius: radius, MaxPixels: maxPixels, ColorTable: table})
}

func skinFrame(w, h int, pixels, mask []byte) impl.PixelFrame {
	return impl.PixelFrame{Width: w, Height: h, Pixels: pixels, Mask: mask}
}

func fullMask(n int) []byte {
	mask := make([]byte, n)
	for i := range mask {
		mask[i] = 1
	}
	return mask
}

func countUpdated(result impl.SmoothResult) int {
	count := 0
	for _, updated := range result.Updated {
		if updated {
			count++
		}
	}
	return count
}

func TestSubmitValidatesFrameShapes(t *testing.T) {
	smoother := newSmoother(1, 64, onesTable())
	if err := smoother.Submit(skinFrame(2, 2, make([]byte, 3), make([]byte, 4))); !errors.Is(err, impl.ErrInvalidFrame) {
		t.Fatalf("short pixels error = %v, want ErrInvalidFrame", err)
	}
	if err := smoother.Submit(skinFrame(2, 2, make([]byte, 4), make([]byte, 3))); !errors.Is(err, impl.ErrInvalidFrame) {
		t.Fatalf("short mask error = %v, want ErrInvalidFrame", err)
	}
	if err := smoother.Submit(skinFrame(2, 2, make([]byte, 4), []byte{1, 0, 2, 1})); !errors.Is(err, impl.ErrInvalidFrame) {
		t.Fatalf("bad mask value error = %v, want ErrInvalidFrame", err)
	}
	if err := smoother.Submit(skinFrame(0, 2, nil, nil)); !errors.Is(err, impl.ErrInvalidFrame) {
		t.Fatalf("zero width error = %v, want ErrInvalidFrame", err)
	}
	if err := smoother.Submit(skinFrame(2, 2, []byte{1, 2, 3, 4}, []byte{1, 1, 1, 1})); err != nil {
		t.Fatalf("valid submit error = %v, want nil", err)
	}
}

func TestSetKernelRejectsRadiusOutOfRange(t *testing.T) {
	smoother := newSmoother(1, 64, onesTable())
	if err := smoother.SetKernel(-1, onesTable()); !errors.Is(err, impl.ErrKernelRange) {
		t.Fatalf("radius -1 error = %v, want ErrKernelRange", err)
	}
	if err := smoother.SetKernel(9, onesTable()); !errors.Is(err, impl.ErrKernelRange) {
		t.Fatalf("radius 9 error = %v, want ErrKernelRange", err)
	}
	if smoother.KernelGeneration() != 0 {
		t.Fatalf("generation after rejected kernels = %d, want 0", smoother.KernelGeneration())
	}
	if err := smoother.SetKernel(2, onesTable()); err != nil {
		t.Fatalf("radius 2 error = %v, want nil", err)
	}
	if smoother.KernelGeneration() != 1 {
		t.Fatalf("generation after valid kernel = %d, want 1", smoother.KernelGeneration())
	}
	bad := newSmoother(9, 64, onesTable())
	if err := bad.Submit(skinFrame(1, 1, []byte{1}, []byte{1})); !errors.Is(err, impl.ErrKernelRange) {
		t.Fatalf("submit with radius 9 error = %v, want ErrKernelRange", err)
	}
}

func TestKernelGenerationIncrementsWithConfig(t *testing.T) {
	smoother := newSmoother(1, 64, onesTable())
	if err := smoother.SetKernel(1, onesTable()); err != nil {
		t.Fatalf("first SetKernel error = %v, want nil", err)
	}
	if err := smoother.SetKernel(3, edgeTable()); err != nil {
		t.Fatalf("second SetKernel error = %v, want nil", err)
	}
	if smoother.KernelGeneration() != 2 {
		t.Fatalf("generation = %d, want 2", smoother.KernelGeneration())
	}
	if smoother.Config().Radius != 3 {
		t.Fatalf("config radius = %d, want 3", smoother.Config().Radius)
	}
	if stats := smoother.Stats(); stats.Generation != 2 {
		t.Fatalf("stats generation = %d, want 2", stats.Generation)
	}
}

func TestUniformRegionStaysUnchanged(t *testing.T) {
	smoother := newSmoother(1, 64, onesTable())
	pixels := make([]byte, 16)
	for i := range pixels {
		pixels[i] = 100
	}
	if err := smoother.Submit(skinFrame(4, 4, pixels, fullMask(16))); err != nil {
		t.Fatalf("Submit error = %v, want nil", err)
	}
	moved, err := smoother.Process(0)
	if err != nil || moved != 16 {
		t.Fatalf("Process(0) = %d/%v, want 16/nil", moved, err)
	}
	if !smoother.Done() {
		t.Fatal("Done = false after processing every pixel")
	}
	result, err := smoother.Result()
	if err != nil {
		t.Fatalf("Result error = %v, want nil", err)
	}
	for i, value := range result.Pixels {
		if value != 100 {
			t.Fatalf("uniform pixel %d = %d, want 100", i, value)
		}
	}
	if countUpdated(result) != 16 {
		t.Fatalf("updated pixels = %d, want 16", countUpdated(result))
	}
	if stats := smoother.Stats(); stats.Processed != 16 || stats.Frames != 1 {
		t.Fatalf("stats = %+v, want 16 processed in one frame", stats)
	}
}

func TestMaskOutsideKeepsOriginalPixels(t *testing.T) {
	smoother := newSmoother(1, 64, onesTable())
	frame := skinFrame(1, 4, []byte{50, 50, 50, 200}, []byte{1, 1, 1, 0})
	if err := smoother.Submit(frame); err != nil {
		t.Fatalf("Submit error = %v, want nil", err)
	}
	if moved, err := smoother.Process(0); err != nil || moved != 4 {
		t.Fatalf("Process(0) = %d/%v, want 4/nil", moved, err)
	}
	result, err := smoother.Result()
	if err != nil {
		t.Fatalf("Result error = %v, want nil", err)
	}
	if result.Pixels[0] != 50 {
		t.Fatalf("masked pixel 0 = %d, want 50", result.Pixels[0])
	}
	if result.Pixels[3] != 200 {
		t.Fatalf("unmasked pixel 3 = %d, want 200", result.Pixels[3])
	}
	if !result.Updated[0] || !result.Updated[3] {
		t.Fatalf("updated flags = %v, want the mask pixel and the copied pixel visited", result.Updated)
	}
	if stats := smoother.Stats(); stats.MaskedOut != 1 {
		t.Fatalf("masked out count = %d, want 1", stats.MaskedOut)
	}
}

func TestSingleSpikeIsSmoothed(t *testing.T) {
	smoother := newSmoother(1, 64, onesTable())
	pixels := make([]byte, 9)
	for i := range pixels {
		pixels[i] = 100
	}
	pixels[4] = 200
	if err := smoother.Submit(skinFrame(3, 3, pixels, fullMask(9))); err != nil {
		t.Fatalf("Submit error = %v, want nil", err)
	}
	if _, err := smoother.Process(0); err != nil {
		t.Fatalf("Process(0) error = %v, want nil", err)
	}
	center, ok := smoother.Pixel(1, 1)
	if !ok {
		t.Fatal("Pixel(1,1) not available")
	}
	if center <= 100 || center >= 200 {
		t.Fatalf("spike center = %d, want a value strictly between 100 and 200", center)
	}
}

func TestStrongEdgeIsNotMixed(t *testing.T) {
	smoother := newSmoother(1, 64, edgeTable())
	pixels := make([]byte, 15)
	for y := 0; y < 3; y++ {
		for x := 0; x < 5; x++ {
			if x < 2 {
				pixels[y*5+x] = 10
			} else {
				pixels[y*5+x] = 200
			}
		}
	}
	if err := smoother.Submit(skinFrame(5, 3, pixels, fullMask(15))); err != nil {
		t.Fatalf("Submit error = %v, want nil", err)
	}
	if _, err := smoother.Process(0); err != nil {
		t.Fatalf("Process(0) error = %v, want nil", err)
	}
	left, ok := smoother.Pixel(1, 1)
	if !ok || left != 10 {
		t.Fatalf("left edge pixel = %d/%v, want 10/true", left, ok)
	}
	right, ok := smoother.Pixel(2, 1)
	if !ok || right != 200 {
		t.Fatalf("right edge pixel = %d/%v, want 200/true", right, ok)
	}
}

func TestProcessHonorsPerCallLimit(t *testing.T) {
	smoother := newSmoother(1, 0, onesTable())
	pixels := make([]byte, 16)
	for i := range pixels {
		pixels[i] = 100
	}
	if err := smoother.Submit(skinFrame(4, 4, pixels, fullMask(16))); err != nil {
		t.Fatalf("Submit error = %v, want nil", err)
	}
	moved, err := smoother.Process(5)
	if err != nil || moved != 5 {
		t.Fatalf("Process(5) = %d/%v, want 5/nil", moved, err)
	}
	if smoother.Done() {
		t.Fatal("Done = true after five of sixteen pixels")
	}
	result, err := smoother.Result()
	if err != nil {
		t.Fatalf("Result error = %v, want nil", err)
	}
	if countUpdated(result) != 5 {
		t.Fatalf("updated pixels = %d, want 5", countUpdated(result))
	}
	if !smoother.Updated(0, 0) || smoother.Updated(1, 1) {
		t.Fatalf("row-major cursor wrong: (0,0)=%v (1,1)=%v", smoother.Updated(0, 0), smoother.Updated(1, 1))
	}
	moved, err = smoother.Process(0)
	if err != nil || moved != 11 {
		t.Fatalf("second Process(0) = %d/%v, want 11/nil", moved, err)
	}
	if !smoother.Done() {
		t.Fatal("Done = false after all pixels were visited")
	}
}

func TestProcessHonorsFrameBudget(t *testing.T) {
	smoother := newSmoother(1, 6, onesTable())
	pixels := make([]byte, 16)
	for i := range pixels {
		pixels[i] = 80
	}
	if err := smoother.Submit(skinFrame(4, 4, pixels, fullMask(16))); err != nil {
		t.Fatalf("Submit error = %v, want nil", err)
	}
	moved, err := smoother.Process(0)
	if err != nil || moved != 6 {
		t.Fatalf("Process(0) = %d/%v, want 6/nil", moved, err)
	}
	if !smoother.Done() {
		t.Fatal("Done = false after the pixel budget was spent")
	}
	result, err := smoother.Result()
	if err != nil {
		t.Fatalf("Result error = %v, want nil", err)
	}
	if countUpdated(result) != 6 {
		t.Fatalf("updated pixels = %d, want 6", countUpdated(result))
	}
	if _, err := smoother.Process(1); !errors.Is(err, impl.ErrFrameBudget) {
		t.Fatalf("Process after budget error = %v, want ErrFrameBudget", err)
	}
	if stats := smoother.Stats(); stats.Processed != 6 {
		t.Fatalf("processed = %d, want 6", stats.Processed)
	}
}

func TestSecondFrameKeepsPreviousResults(t *testing.T) {
	smoother := newSmoother(1, 32, onesTable())
	if err := smoother.Submit(skinFrame(2, 2, []byte{40, 40, 40, 40}, fullMask(4))); err != nil {
		t.Fatalf("first Submit error = %v, want nil", err)
	}
	if _, err := smoother.Process(0); err != nil {
		t.Fatalf("first Process error = %v, want nil", err)
	}
	if err := smoother.Submit(skinFrame(2, 2, []byte{90, 90, 90, 90}, fullMask(4))); err != nil {
		t.Fatalf("second Submit error = %v, want nil", err)
	}
	if moved, err := smoother.Process(1); err != nil || moved != 1 {
		t.Fatalf("partial Process(1) = %d/%v, want 1/nil", moved, err)
	}
	result, err := smoother.Result()
	if err != nil {
		t.Fatalf("Result error = %v, want nil", err)
	}
	if result.Pixels[0] != 90 {
		t.Fatalf("processed pixel = %d, want 90", result.Pixels[0])
	}
	if result.Pixels[1] != 40 {
		t.Fatalf("unprocessed pixel = %d, want the previous frame value 40", result.Pixels[1])
	}
	if result.Updated[1] {
		t.Fatal("unprocessed pixel is marked updated")
	}
	if moved, err := smoother.Process(0); err != nil || moved != 3 {
		t.Fatalf("remaining Process(0) = %d/%v, want 3/nil", moved, err)
	}
	result, err = smoother.Result()
	if err != nil {
		t.Fatalf("final Result error = %v, want nil", err)
	}
	for i, value := range result.Pixels {
		if value != 90 {
			t.Fatalf("final pixel %d = %d, want 90", i, value)
		}
	}
}

func TestSnapshotRestoreContinuesProcessing(t *testing.T) {
	table := onesTable()
	smoother := newSmoother(2, 64, table)
	pixels := make([]byte, 16)
	for i := range pixels {
		pixels[i] = byte(10 + i*5)
	}
	frame := skinFrame(4, 4, pixels, fullMask(16))
	if err := smoother.Submit(frame); err != nil {
		t.Fatalf("Submit error = %v, want nil", err)
	}
	if moved, err := smoother.Process(6); err != nil || moved != 6 {
		t.Fatalf("Process(6) = %d/%v, want 6/nil", moved, err)
	}
	data, err := smoother.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot error = %v, want nil", err)
	}
	restored := impl.NewBilateralSkinSmoother(impl.SmoothConfig{})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore error = %v, want nil", err)
	}
	if stats := restored.Stats(); stats.Processed != 6 {
		t.Fatalf("restored processed = %d, want 6", stats.Processed)
	}
	if restored.Done() {
		t.Fatal("restored run is already done")
	}
	if moved, err := restored.Process(0); err != nil || moved != 10 {
		t.Fatalf("restored Process(0) = %d/%v, want 10/nil", moved, err)
	}
	got, err := restored.Result()
	if err != nil {
		t.Fatalf("restored Result error = %v, want nil", err)
	}
	fresh := newSmoother(2, 64, table)
	if err := fresh.Submit(frame); err != nil {
		t.Fatalf("fresh Submit error = %v, want nil", err)
	}
	if _, err := fresh.Process(0); err != nil {
		t.Fatalf("fresh Process error = %v, want nil", err)
	}
	want, err := fresh.Result()
	if err != nil {
		t.Fatalf("fresh Result error = %v, want nil", err)
	}
	for i := range want.Pixels {
		if got.Pixels[i] != want.Pixels[i] || got.Updated[i] != want.Updated[i] {
			t.Fatalf("pixel %d = %d/%v, want %d/%v", i, got.Pixels[i], got.Updated[i], want.Pixels[i], want.Updated[i])
		}
	}
}

func TestSnapshotRestorePreservesGeneration(t *testing.T) {
	smoother := newSmoother(1, 64, onesTable())
	if err := smoother.SetKernel(2, onesTable()); err != nil {
		t.Fatalf("SetKernel error = %v, want nil", err)
	}
	if err := smoother.Submit(skinFrame(2, 2, []byte{5, 5, 5, 5}, fullMask(4))); err != nil {
		t.Fatalf("Submit error = %v, want nil", err)
	}
	if _, err := smoother.Process(3); err != nil {
		t.Fatalf("Process(3) error = %v, want nil", err)
	}
	data, err := smoother.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot error = %v, want nil", err)
	}
	restored := impl.NewBilateralSkinSmoother(impl.SmoothConfig{})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore error = %v, want nil", err)
	}
	if restored.KernelGeneration() != 1 {
		t.Fatalf("restored generation = %d, want 1", restored.KernelGeneration())
	}
	if restored.Config().Radius != 2 {
		t.Fatalf("restored radius = %d, want 2", restored.Config().Radius)
	}
	if err := restored.SetKernel(1, onesTable()); err != nil {
		t.Fatalf("SetKernel after restore error = %v, want nil", err)
	}
	if restored.KernelGeneration() != 2 {
		t.Fatalf("generation after restore = %d, want 2", restored.KernelGeneration())
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	smoother := newSmoother(1, 64, onesTable())
	if err := smoother.Submit(skinFrame(2, 2, []byte{1, 2, 3, 4}, fullMask(4))); err != nil {
		t.Fatalf("Submit error = %v, want nil", err)
	}
	if _, err := smoother.Process(2); err != nil {
		t.Fatalf("Process(2) error = %v, want nil", err)
	}
	before := smoother.Stats()
	if err := smoother.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(garbage) error = %v, want ErrBadSnapshot", err)
	}
	if err := smoother.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(nil) error = %v, want ErrBadSnapshot", err)
	}
	if after := smoother.Stats(); after != before {
		t.Fatalf("stats after bad restore = %+v, want %+v", after, before)
	}
	if moved, err := smoother.Process(0); err != nil || moved != 2 {
		t.Fatalf("Process after bad restore = %d/%v, want 2/nil", moved, err)
	}
}

func TestResultAndPixelRequireSubmittedFrame(t *testing.T) {
	smoother := newSmoother(1, 64, onesTable())
	if smoother.Done() {
		t.Fatal("Done = true without a frame")
	}
	if _, err := smoother.Result(); !errors.Is(err, impl.ErrNoFrame) {
		t.Fatalf("Result error = %v, want ErrNoFrame", err)
	}
	if _, err := smoother.Process(1); !errors.Is(err, impl.ErrNoFrame) {
		t.Fatalf("Process error = %v, want ErrNoFrame", err)
	}
	if _, ok := smoother.Pixel(0, 0); ok {
		t.Fatal("Pixel reported a value without a frame")
	}
	if smoother.Updated(0, 0) {
		t.Fatal("Updated reported true without a frame")
	}
}

func TestResetClearsActiveFrame(t *testing.T) {
	smoother := newSmoother(1, 64, onesTable())
	if err := smoother.SetKernel(1, onesTable()); err != nil {
		t.Fatalf("SetKernel error = %v, want nil", err)
	}
	if err := smoother.Submit(skinFrame(2, 2, []byte{9, 9, 9, 9}, fullMask(4))); err != nil {
		t.Fatalf("Submit error = %v, want nil", err)
	}
	if _, err := smoother.Process(4); err != nil {
		t.Fatalf("Process(4) error = %v, want nil", err)
	}
	if err := smoother.Reset(); err != nil {
		t.Fatalf("Reset error = %v, want nil", err)
	}
	if _, err := smoother.Result(); !errors.Is(err, impl.ErrNoFrame) {
		t.Fatalf("Result after Reset error = %v, want ErrNoFrame", err)
	}
	if smoother.Done() {
		t.Fatal("Done = true after Reset")
	}
	stats := smoother.Stats()
	if stats.Processed != 0 || stats.Frames != 0 {
		t.Fatalf("stats after Reset = %+v, want zero counters", stats)
	}
	if smoother.KernelGeneration() != 1 {
		t.Fatalf("generation after Reset = %d, want the kernel kept at 1", smoother.KernelGeneration())
	}
	if err := smoother.Submit(skinFrame(1, 1, []byte{3}, []byte{1})); err != nil {
		t.Fatalf("Submit after Reset error = %v, want nil", err)
	}
}
