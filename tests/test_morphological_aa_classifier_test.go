package task

import (
	"errors"
	"math"
	"reflect"
	"testing"

	impl "gsb/batch66-go-game-render-06"
)

func aaConfig() impl.AaConfig {
	return impl.AaConfig{
		LumaThreshold:    0.1,
		BlendCapFactor:   0.5,
		MaxBlendDistance: 2,
		MaxSegments:      64,
	}
}

func aaMustFrame(t *testing.T, c *impl.MorphologicalAaClassifier, frameID, width, height int) {
	t.Helper()
	if err := c.BeginFrame(frameID, width, height); err != nil {
		t.Fatalf("BeginFrame(%d,%d,%d) failed: %v", frameID, width, height, err)
	}
}

func aaMustLuma(t *testing.T, c *impl.MorphologicalAaClassifier, luma []float64) {
	t.Helper()
	if err := c.SetLuma(luma); err != nil {
		t.Fatalf("SetLuma(%d samples) failed: %v", len(luma), err)
	}
}

func aaMustColor(t *testing.T, c *impl.MorphologicalAaClassifier, colors []impl.RGB) {
	t.Helper()
	if err := c.SetColor(colors); err != nil {
		t.Fatalf("SetColor(%d samples) failed: %v", len(colors), err)
	}
}

func aaMustClassify(t *testing.T, c *impl.MorphologicalAaClassifier) []impl.EdgeSegment {
	t.Helper()
	segments, err := c.Classify()
	if err != nil {
		t.Fatalf("Classify failed: %v", err)
	}
	return segments
}

func aaMustBlend(t *testing.T, c *impl.MorphologicalAaClassifier) []impl.RGB {
	t.Helper()
	pixels, err := c.Blend()
	if err != nil {
		t.Fatalf("Blend failed: %v", err)
	}
	return pixels
}

func aaFindSegment(segments []impl.EdgeSegment, horizontal bool, from, to int, pattern string) (impl.EdgeSegment, bool) {
	for _, segment := range segments {
		if segment.Horizontal == horizontal && segment.From == from && segment.To == to && segment.Pattern == pattern {
			return segment, true
		}
	}
	return impl.EdgeSegment{}, false
}

func aaFlatColors(count int) []impl.RGB {
	colors := make([]impl.RGB, count)
	for i := range colors {
		colors[i] = impl.RGB{R: 0.25, G: 0.5, B: 0.75}
	}
	return colors
}

func TestBeginFrameValidatesGeometry(t *testing.T) {
	c := impl.NewMorphologicalAaClassifier(aaConfig())
	if err := c.BeginFrame(-1, 4, 4); !errors.Is(err, impl.ErrInvalidFrame) {
		t.Fatalf("negative frame error = %v, want ErrInvalidFrame", err)
	}
	if err := c.BeginFrame(0, 0, 4); !errors.Is(err, impl.ErrInvalidFrame) {
		t.Fatalf("zero width error = %v, want ErrInvalidFrame", err)
	}
	if err := c.BeginFrame(0, 4, 0); !errors.Is(err, impl.ErrInvalidFrame) {
		t.Fatalf("zero height error = %v, want ErrInvalidFrame", err)
	}
	aaMustFrame(t, c, 7, 4, 4)
	if got := c.Config(); got != aaConfig() {
		t.Fatalf("Config = %+v, want %+v", got, aaConfig())
	}
	if stats := c.Stats(); stats.FrameID != 7 {
		t.Fatalf("Stats.FrameID = %d, want 7", stats.FrameID)
	}
}

func TestSetLumaValidatesPlane(t *testing.T) {
	c := impl.NewMorphologicalAaClassifier(aaConfig())
	if err := c.SetLuma(make([]float64, 6)); !errors.Is(err, impl.ErrNoFrame) {
		t.Fatalf("luma before frame error = %v, want ErrNoFrame", err)
	}
	aaMustFrame(t, c, 1, 3, 2)
	if err := c.SetLuma(make([]float64, 5)); !errors.Is(err, impl.ErrInvalidLuma) {
		t.Fatalf("short luma error = %v, want ErrInvalidLuma", err)
	}
	if err := c.SetLuma([]float64{0, 0.5, math.NaN(), 0, 0, 0}); !errors.Is(err, impl.ErrInvalidLuma) {
		t.Fatalf("NaN luma error = %v, want ErrInvalidLuma", err)
	}
	if err := c.SetLuma([]float64{0, 0.5, 1.2, 0, 0, 0}); !errors.Is(err, impl.ErrInvalidLuma) {
		t.Fatalf("out of range luma error = %v, want ErrInvalidLuma", err)
	}
	aaMustLuma(t, c, []float64{0, 0.5, 0.5, 0.2, 0.1, 0})
}

func TestSetColorValidatesPlane(t *testing.T) {
	c := impl.NewMorphologicalAaClassifier(aaConfig())
	if err := c.SetColor(make([]impl.RGB, 6)); !errors.Is(err, impl.ErrNoFrame) {
		t.Fatalf("color before frame error = %v, want ErrNoFrame", err)
	}
	aaMustFrame(t, c, 1, 3, 2)
	if err := c.SetColor(make([]impl.RGB, 5)); !errors.Is(err, impl.ErrInvalidColor) {
		t.Fatalf("short color error = %v, want ErrInvalidColor", err)
	}
	if err := c.SetColor([]impl.RGB{{R: -0.1}, {}, {}, {}, {}, {}}); !errors.Is(err, impl.ErrInvalidColor) {
		t.Fatalf("negative channel error = %v, want ErrInvalidColor", err)
	}
	if err := c.SetColor([]impl.RGB{{G: math.NaN()}, {}, {}, {}, {}, {}}); !errors.Is(err, impl.ErrInvalidColor) {
		t.Fatalf("NaN channel error = %v, want ErrInvalidColor", err)
	}
	aaMustColor(t, c, aaFlatColors(6))
}

func TestClassifyRequiresFrameAndLuma(t *testing.T) {
	c := impl.NewMorphologicalAaClassifier(aaConfig())
	if _, err := c.Classify(); !errors.Is(err, impl.ErrNoFrame) {
		t.Fatalf("classify before frame error = %v, want ErrNoFrame", err)
	}
	aaMustFrame(t, c, 1, 4, 4)
	if _, err := c.Classify(); !errors.Is(err, impl.ErrNoLuma) {
		t.Fatalf("classify without luma error = %v, want ErrNoLuma", err)
	}
}

func TestClassifyFindsZAndUPatterns(t *testing.T) {
	u := impl.NewMorphologicalAaClassifier(aaConfig())
	aaMustFrame(t, u, 1, 7, 1)
	aaMustLuma(t, u, []float64{0, 0.6, 0.2, 0.2, 0.8, 0.1, 0})
	segments := aaMustClassify(t, u)
	if _, ok := aaFindSegment(segments, true, 1, 4, "U"); !ok {
		t.Fatalf("segments = %+v, want a horizontal U segment from 1 to 4", segments)
	}

	z := impl.NewMorphologicalAaClassifier(aaConfig())
	aaMustFrame(t, z, 1, 7, 1)
	aaMustLuma(t, z, []float64{0, 0.6, 0.2, 0.2, 0, 0.3, 0.6})
	segments = aaMustClassify(t, z)
	if _, ok := aaFindSegment(segments, true, 1, 4, "Z"); !ok {
		t.Fatalf("segments = %+v, want a horizontal Z segment from 1 to 4", segments)
	}
}

func TestClassifyFindsVerticalSegments(t *testing.T) {
	c := impl.NewMorphologicalAaClassifier(aaConfig())
	aaMustFrame(t, c, 1, 1, 7)
	aaMustLuma(t, c, []float64{0, 0.6, 0.2, 0.2, 0.8, 0.1, 0})
	segments := aaMustClassify(t, c)
	if _, ok := aaFindSegment(segments, false, 1, 4, "U"); !ok {
		t.Fatalf("segments = %+v, want a vertical U segment from 1 to 4", segments)
	}
}

func TestClassifyHonorsSegmentBudget(t *testing.T) {
	cfg := aaConfig()
	cfg.MaxSegments = 2
	c := impl.NewMorphologicalAaClassifier(cfg)
	aaMustFrame(t, c, 1, 16, 2)
	luma := make([]float64, 32)
	for i := range luma {
		if i%2 == 0 {
			luma[i] = 0
		} else {
			luma[i] = 1
		}
	}
	aaMustLuma(t, c, luma)
	segments := aaMustClassify(t, c)
	if len(segments) != 2 {
		t.Fatalf("segments = %d, want 2 under the budget", len(segments))
	}
	stats := c.Stats()
	if stats.Segments != 2 || stats.Skipped == 0 {
		t.Fatalf("Stats = %+v, want two classified and some skipped segments", stats)
	}
}

func TestBlendRequiresColorAndClassification(t *testing.T) {
	c := impl.NewMorphologicalAaClassifier(aaConfig())
	if _, err := c.Blend(); !errors.Is(err, impl.ErrNoFrame) {
		t.Fatalf("blend before frame error = %v, want ErrNoFrame", err)
	}
	aaMustFrame(t, c, 1, 4, 4)
	aaMustLuma(t, c, make([]float64, 16))
	if _, err := c.Blend(); !errors.Is(err, impl.ErrNoClassification) {
		t.Fatalf("blend before classify error = %v, want ErrNoClassification", err)
	}
	aaMustClassify(t, c)
	if _, err := c.Blend(); !errors.Is(err, impl.ErrNoColor) {
		t.Fatalf("blend without color error = %v, want ErrNoColor", err)
	}
	if err := c.SetColor(aaFlatColors(16)); !errors.Is(err, impl.ErrInputLocked) {
		t.Fatalf("color after classify error = %v, want ErrInputLocked", err)
	}
}

func TestBlendMixesTowardEndpointColors(t *testing.T) {
	c := impl.NewMorphologicalAaClassifier(aaConfig())
	aaMustFrame(t, c, 1, 7, 1)
	aaMustLuma(t, c, []float64{0, 0.6, 0.2, 0.2, 0.8, 0.1, 0})
	reds := []float64{0, 0.1, 0.2, 0.3, 0.9, 0.5, 0.7}
	colors := make([]impl.RGB, len(reds))
	for i, r := range reds {
		colors[i] = impl.RGB{R: r}
	}
	aaMustColor(t, c, colors)
	segments := aaMustClassify(t, c)
	if _, ok := aaFindSegment(segments, true, 1, 4, "U"); !ok {
		t.Fatalf("segments = %+v, want the U segment from 1 to 4", segments)
	}
	pixels := aaMustBlend(t, c)
	target := 0.1*(2.0/3.0) + 0.9*(1.0/3.0)
	want := 0.2*0.75 + target*0.25
	if math.Abs(pixels[2].R-want) > 1e-9 {
		t.Fatalf("pixel 2 red = %.12f, want %.12f", pixels[2].R, want)
	}
	if pixels[2].R == reds[2] {
		t.Fatalf("pixel 2 was not blended: red = %.12f", pixels[2].R)
	}
	pixel, ok := c.Pixel(2, 0)
	if !ok || pixel != pixels[2] {
		t.Fatalf("Pixel(2,0) = %+v/%v, want %+v", pixel, ok, pixels[2])
	}
}

func TestBlendLeavesFlatLumaUntouched(t *testing.T) {
	c := impl.NewMorphologicalAaClassifier(aaConfig())
	aaMustFrame(t, c, 1, 4, 2)
	luma := make([]float64, 8)
	for i := range luma {
		luma[i] = 0.5
	}
	aaMustLuma(t, c, luma)
	colors := aaFlatColors(8)
	aaMustColor(t, c, colors)
	segments := aaMustClassify(t, c)
	if len(segments) != 0 {
		t.Fatalf("segments = %+v, want none on a flat luma plane", segments)
	}
	pixels := aaMustBlend(t, c)
	if !reflect.DeepEqual(pixels, colors) {
		t.Fatalf("pixels = %+v, want the untouched color plane", pixels)
	}
	stats := c.Stats()
	if stats.Segments != 0 || stats.Blended != 0 {
		t.Fatalf("Stats = %+v, want no segments and no blended pixels", stats)
	}
}

func TestBlendStopsAtMaxBlendDistance(t *testing.T) {
	cfg := aaConfig()
	cfg.MaxBlendDistance = 2
	c := impl.NewMorphologicalAaClassifier(cfg)
	aaMustFrame(t, c, 1, 10, 1)
	aaMustLuma(t, c, []float64{0, 0.6, 0.4, 0.4, 0.4, 0.4, 0.4, 0.2, 0, 0.3})
	reds := []float64{0, 0.1, 0.2, 0.3, 0.9, 0.5, 0.7, 0.4, 0.2, 0.3}
	colors := make([]impl.RGB, len(reds))
	for i, r := range reds {
		colors[i] = impl.RGB{R: r}
	}
	aaMustColor(t, c, colors)
	segments := aaMustClassify(t, c)
	if _, ok := aaFindSegment(segments, true, 1, 8, "Z"); !ok {
		t.Fatalf("segments = %+v, want the Z segment from 1 to 8", segments)
	}
	pixels := aaMustBlend(t, c)
	if pixels[4].R != reds[4] {
		t.Fatalf("pixel 4 red = %.12f, want the original %.12f beyond the blend distance", pixels[4].R, reds[4])
	}
	if pixels[3].R == reds[3] {
		t.Fatalf("pixel 3 was not blended inside the blend distance")
	}
}

func TestStatsCountSegmentsAndBlendedPixels(t *testing.T) {
	c := impl.NewMorphologicalAaClassifier(aaConfig())
	aaMustFrame(t, c, 1, 7, 1)
	aaMustLuma(t, c, []float64{0, 0.6, 0.2, 0.2, 0.8, 0.1, 0})
	colors := make([]impl.RGB, 7)
	for i := range colors {
		colors[i] = impl.RGB{R: float64(i) / 10}
	}
	aaMustColor(t, c, colors)
	segments := aaMustClassify(t, c)
	aaMustBlend(t, c)
	stats := c.Stats()
	if stats.FrameID != 1 {
		t.Fatalf("Stats.FrameID = %d, want 1", stats.FrameID)
	}
	if stats.Segments != len(segments) {
		t.Fatalf("Stats.Segments = %d, want %d", stats.Segments, len(segments))
	}
	if stats.Blended <= 0 {
		t.Fatalf("Stats.Blended = %d, want blended pixels", stats.Blended)
	}
	if stats.Unchanged != 7-stats.Blended {
		t.Fatalf("Stats.Unchanged = %d, want %d", stats.Unchanged, 7-stats.Blended)
	}
}

func TestSnapshotRestorePreservesCommittedPixels(t *testing.T) {
	c := impl.NewMorphologicalAaClassifier(aaConfig())
	aaMustFrame(t, c, 3, 7, 1)
	aaMustLuma(t, c, []float64{0, 0.6, 0.2, 0.2, 0.8, 0.1, 0})
	colors := make([]impl.RGB, 7)
	for i := range colors {
		colors[i] = impl.RGB{R: float64(i) / 10, G: 0.2, B: 0.4}
	}
	aaMustColor(t, c, colors)
	aaMustClassify(t, c)
	aaMustBlend(t, c)
	data, err := c.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewMorphologicalAaClassifier(impl.AaConfig{})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != c.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), c.Config())
	}
	if restored.Stats() != c.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), c.Stats())
	}
	for y := 0; y < 1; y++ {
		for x := 0; x < 7; x++ {
			want, wantOK := c.Pixel(x, y)
			got, gotOK := restored.Pixel(x, y)
			if wantOK != gotOK || got != want {
				t.Fatalf("Pixel(%d,%d) after restore = %+v/%v, want %+v/%v", x, y, got, gotOK, want, wantOK)
			}
		}
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	c := impl.NewMorphologicalAaClassifier(aaConfig())
	aaMustFrame(t, c, 1, 4, 1)
	aaMustLuma(t, c, []float64{0, 0.6, 0.2, 0.8})
	aaMustColor(t, c, aaFlatColors(4))
	aaMustClassify(t, c)
	aaMustBlend(t, c)
	before, ok := c.Pixel(1, 0)
	if !ok {
		t.Fatal("no committed pixel before malformed restore")
	}
	if err := c.Restore([]byte("not-an-aa-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := c.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	after, ok := c.Pixel(1, 0)
	if !ok || after != before {
		t.Fatalf("pixel after malformed restore = %+v/%v, want %+v", after, ok, before)
	}
}

func TestDeterministicAcrossInstances(t *testing.T) {
	build := func() (*impl.MorphologicalAaClassifier, []impl.EdgeSegment, []impl.RGB) {
		c := impl.NewMorphologicalAaClassifier(aaConfig())
		aaMustFrame(t, c, 1, 7, 1)
		aaMustLuma(t, c, []float64{0, 0.6, 0.2, 0.2, 0.8, 0.1, 0})
		colors := make([]impl.RGB, 7)
		for i := range colors {
			colors[i] = impl.RGB{R: float64(i) / 10, G: 0.5 - float64(i)/20}
		}
		aaMustColor(t, c, colors)
		segments := aaMustClassify(t, c)
		pixels := aaMustBlend(t, c)
		return c, segments, pixels
	}
	first, firstSegments, firstPixels := build()
	second, secondSegments, secondPixels := build()
	if !reflect.DeepEqual(firstSegments, secondSegments) {
		t.Fatalf("segments differ between identical runs: %+v vs %+v", firstSegments, secondSegments)
	}
	if !reflect.DeepEqual(firstPixels, secondPixels) {
		t.Fatalf("pixels differ between identical runs")
	}
	if first.Stats() != second.Stats() {
		t.Fatalf("stats differ between identical runs: %+v vs %+v", first.Stats(), second.Stats())
	}
}
