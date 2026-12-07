package task

import (
	"errors"
	"math"
	"reflect"
	"testing"

	impl "gsb/batch66-go-game-render-08"
)

func encoderConfig() impl.EncodeConfig {
	return impl.EncodeConfig{
		Levels:            4,
		EndpointBits:      8,
		MaxBlocks:         64,
		MaxCandidateTries: 2,
		ErrorThreshold:    300,
	}
}

func mustEncoderFrame(t *testing.T, e *impl.BlockTextureEncoder, frameID, width, height int) {
	t.Helper()
	if err := e.BeginFrame(frameID, width, height); err != nil {
		t.Fatalf("BeginFrame(%d,%d,%d) failed: %v", frameID, width, height, err)
	}
}

func mustEncoderPixels(t *testing.T, e *impl.BlockTextureEncoder, pixels []impl.RGBA) {
	t.Helper()
	if err := e.SetPixels(pixels); err != nil {
		t.Fatalf("SetPixels(%d pixels) failed: %v", len(pixels), err)
	}
}

func mustEncodeTexture(t *testing.T, e *impl.BlockTextureEncoder) impl.EncodeResult {
	t.Helper()
	result, err := e.Encode()
	if err != nil {
		t.Fatalf("Encode failed: %v", err)
	}
	return result
}

func mustDecodeTexture(t *testing.T, e *impl.BlockTextureEncoder) []impl.RGBA {
	t.Helper()
	pixels, err := e.Decode()
	if err != nil {
		t.Fatalf("Decode failed: %v", err)
	}
	return pixels
}

func testTexture(width, height int) []impl.RGBA {
	pixels := make([]impl.RGBA, width*height)
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			pixels[y*width+x] = impl.RGBA{
				R: uint8((x*37 + y*11) % 256),
				G: uint8((x*13 + y*29) % 256),
				B: uint8((x*7 + y*53) % 256),
				A: 255,
			}
		}
	}
	return pixels
}

func twoTonePixels() []impl.RGBA {
	pixels := make([]impl.RGBA, 16)
	for i := range pixels {
		if i < 8 {
			pixels[i] = impl.RGBA{R: 0, G: 0, B: 0, A: 255}
		} else {
			pixels[i] = impl.RGBA{R: 255, G: 255, B: 255, A: 255}
		}
	}
	return pixels
}

func gradientPixels() []impl.RGBA {
	pixels := make([]impl.RGBA, 16)
	for i := range pixels {
		pixels[i] = impl.RGBA{R: uint8(i * 17), G: 0, B: 0, A: 255}
	}
	return pixels
}

func highErrorPixels() []impl.RGBA {
	red := impl.RGBA{R: 255, G: 0, B: 0, A: 255}
	green := impl.RGBA{R: 0, G: 255, B: 0, A: 255}
	blue := impl.RGBA{R: 0, G: 0, B: 255, A: 255}
	return []impl.RGBA{
		red, red, red, red,
		red, red, red, red,
		green, green, blue, blue,
		green, green, blue, blue,
	}
}

func TestBeginFrameValidatesGeometryAndConfig(t *testing.T) {
	e := impl.NewBlockTextureEncoder(encoderConfig())
	if err := e.BeginFrame(-1, 4, 4); !errors.Is(err, impl.ErrInvalidFrame) {
		t.Fatalf("negative frame error = %v, want ErrInvalidFrame", err)
	}
	if err := e.BeginFrame(0, 6, 4); !errors.Is(err, impl.ErrInvalidSize) {
		t.Fatalf("width not multiple of four error = %v, want ErrInvalidSize", err)
	}
	if err := e.BeginFrame(0, 4, 0); !errors.Is(err, impl.ErrInvalidSize) {
		t.Fatalf("zero height error = %v, want ErrInvalidSize", err)
	}
	cases := []struct {
		name string
		cfg  impl.EncodeConfig
	}{
		{"one level", impl.EncodeConfig{Levels: 1, EndpointBits: 8, MaxBlocks: 4, MaxCandidateTries: 2}},
		{"zero bits", impl.EncodeConfig{Levels: 4, EndpointBits: 0, MaxBlocks: 4, MaxCandidateTries: 2}},
		{"too many bits", impl.EncodeConfig{Levels: 4, EndpointBits: 9, MaxBlocks: 4, MaxCandidateTries: 2}},
		{"zero blocks", impl.EncodeConfig{Levels: 4, EndpointBits: 8, MaxBlocks: 0, MaxCandidateTries: 2}},
		{"zero tries", impl.EncodeConfig{Levels: 4, EndpointBits: 8, MaxBlocks: 4, MaxCandidateTries: 0}},
		{"negative threshold", impl.EncodeConfig{Levels: 4, EndpointBits: 8, MaxBlocks: 4, MaxCandidateTries: 2, ErrorThreshold: -1}},
	}
	for _, tc := range cases {
		bad := impl.NewBlockTextureEncoder(tc.cfg)
		if err := bad.BeginFrame(0, 4, 4); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("%s error = %v, want ErrInvalidConfig", tc.name, err)
		}
	}
	mustEncoderFrame(t, e, 2, 4, 4)
	if got := e.Config(); got != encoderConfig() {
		t.Fatalf("Config = %+v, want %+v", got, encoderConfig())
	}
}

func TestSetPixelsValidatesFrameAndLength(t *testing.T) {
	e := impl.NewBlockTextureEncoder(encoderConfig())
	if err := e.SetPixels(make([]impl.RGBA, 16)); !errors.Is(err, impl.ErrNoFrame) {
		t.Fatalf("pixels before frame error = %v, want ErrNoFrame", err)
	}
	mustEncoderFrame(t, e, 1, 4, 4)
	if err := e.SetPixels(make([]impl.RGBA, 15)); !errors.Is(err, impl.ErrInvalidPixels) {
		t.Fatalf("short pixels error = %v, want ErrInvalidPixels", err)
	}
	mustEncoderPixels(t, e, testTexture(4, 4))
}

func TestEncodeRequiresPixels(t *testing.T) {
	e := impl.NewBlockTextureEncoder(encoderConfig())
	if _, err := e.Encode(); !errors.Is(err, impl.ErrNoFrame) {
		t.Fatalf("encode before frame error = %v, want ErrNoFrame", err)
	}
	mustEncoderFrame(t, e, 1, 4, 4)
	if _, err := e.Encode(); !errors.Is(err, impl.ErrNoPixels) {
		t.Fatalf("encode without pixels error = %v, want ErrNoPixels", err)
	}
}

func TestEncodeLaysOutBlocksInRowMajorOrder(t *testing.T) {
	e := impl.NewBlockTextureEncoder(encoderConfig())
	mustEncoderFrame(t, e, 1, 8, 8)
	mustEncoderPixels(t, e, testTexture(8, 8))
	result := mustEncodeTexture(t, e)
	if result.Width != 8 || result.Height != 8 || result.Encoded != 4 || len(result.Blocks) != 4 {
		t.Fatalf("result = %+v, want 8x8 with four blocks", result)
	}
	want := [][2]int{{0, 0}, {1, 0}, {0, 1}, {1, 1}}
	for i, block := range result.Blocks {
		if block.BlockX != want[i][0] || block.BlockY != want[i][1] {
			t.Fatalf("block %d at (%d,%d), want (%d,%d)", i, block.BlockX, block.BlockY, want[i][0], want[i][1])
		}
	}
}

func TestEncodeTwoToneBlockUsesEndpointCandidates(t *testing.T) {
	e := impl.NewBlockTextureEncoder(encoderConfig())
	mustEncoderFrame(t, e, 1, 4, 4)
	mustEncoderPixels(t, e, twoTonePixels())
	result := mustEncodeTexture(t, e)
	if len(result.Blocks) != 1 {
		t.Fatalf("blocks = %d, want 1", len(result.Blocks))
	}
	block := result.Blocks[0]
	want := impl.EndpointPair{R0: 0, G0: 0, B0: 0, R1: 255, G1: 255, B1: 255}
	if block.Endpoints != want {
		t.Fatalf("endpoints = %+v, want %+v", block.Endpoints, want)
	}
	if block.Error != 0 || block.HighError {
		t.Fatalf("block error = %v high = %v, want zero error", block.Error, block.HighError)
	}
	if block.Candidate != 0 {
		t.Fatalf("candidate = %d, want the first candidate on a tie", block.Candidate)
	}
	if block.AlphaMax != 255 {
		t.Fatalf("AlphaMax = %d, want 255", block.AlphaMax)
	}
}

func TestEncodeGradientBlockHasLowError(t *testing.T) {
	e := impl.NewBlockTextureEncoder(encoderConfig())
	mustEncoderFrame(t, e, 1, 4, 4)
	mustEncoderPixels(t, e, gradientPixels())
	result := mustEncodeTexture(t, e)
	if len(result.Blocks) != 1 {
		t.Fatalf("blocks = %d, want 1", len(result.Blocks))
	}
	block := result.Blocks[0]
	if block.Endpoints.R0 != 0 || block.Endpoints.R1 != 255 {
		t.Fatalf("endpoints = %+v, want red endpoints 0 and 255", block.Endpoints)
	}
	if math.Abs(block.Error-180.625) > 1e-6 {
		t.Fatalf("block error = %v, want 180.625", block.Error)
	}
	if block.HighError {
		t.Fatalf("gradient block marked high error at error %v", block.Error)
	}
}

func TestEncodeMarksHighErrorWhenBothCandidatesMiss(t *testing.T) {
	cfg := encoderConfig()
	cfg.ErrorThreshold = 100
	e := impl.NewBlockTextureEncoder(cfg)
	mustEncoderFrame(t, e, 1, 4, 4)
	mustEncoderPixels(t, e, highErrorPixels())
	result := mustEncodeTexture(t, e)
	block := result.Blocks[0]
	if !block.HighError {
		t.Fatalf("block error = %v, want a high error marker", block.Error)
	}
	if block.Error <= cfg.ErrorThreshold {
		t.Fatalf("block error = %v, want above threshold %v", block.Error, cfg.ErrorThreshold)
	}
	if block.Candidate != 0 {
		t.Fatalf("candidate = %d, want the first candidate when both miss", block.Candidate)
	}
	if result.HighError != 1 {
		t.Fatalf("result high error count = %d, want 1", result.HighError)
	}
}

func TestEncodeReducesCandidatesBeyondBlockBudget(t *testing.T) {
	cfg := encoderConfig()
	cfg.MaxBlocks = 1
	e := impl.NewBlockTextureEncoder(cfg)
	mustEncoderFrame(t, e, 1, 8, 4)
	pixels := make([]impl.RGBA, 32)
	gradient := gradientPixels()
	noisy := highErrorPixels()
	for y := 0; y < 4; y++ {
		for x := 0; x < 4; x++ {
			pixels[y*8+x] = gradient[y*4+x]
			pixels[y*8+4+x] = noisy[y*4+x]
		}
	}
	mustEncoderPixels(t, e, pixels)
	result := mustEncodeTexture(t, e)
	if len(result.Blocks) != 2 || result.Reduced != 1 {
		t.Fatalf("result = %+v, want two blocks with one reduced", result)
	}
	if result.Blocks[0].Reduced {
		t.Fatal("the first block was reduced despite being inside the budget")
	}
	if !result.Blocks[1].Reduced {
		t.Fatal("the second block was not reduced beyond the block budget")
	}
	if result.Blocks[1].Candidate != 0 {
		t.Fatalf("reduced block candidate = %d, want the first candidate", result.Blocks[1].Candidate)
	}
	if stats := e.Stats(); stats.Reduced != 1 || stats.Blocks != 2 {
		t.Fatalf("Stats = %+v, want two blocks with one reduced", stats)
	}
}

func TestEncodeHonorsCandidateTries(t *testing.T) {
	cfg := encoderConfig()
	cfg.MaxCandidateTries = 1
	e := impl.NewBlockTextureEncoder(cfg)
	mustEncoderFrame(t, e, 1, 8, 4)
	mustEncoderPixels(t, e, testTexture(8, 4))
	result := mustEncodeTexture(t, e)
	if len(result.Blocks) != 2 || result.Reduced != 2 {
		t.Fatalf("result = %+v, want two reduced blocks", result)
	}
	for i, block := range result.Blocks {
		if !block.Reduced || block.Candidate != 0 {
			t.Fatalf("block %d = %+v, want a reduced first-candidate block", i, block)
		}
	}
}

func TestDecodeReproducesTwoToneBlock(t *testing.T) {
	e := impl.NewBlockTextureEncoder(encoderConfig())
	pixels := twoTonePixels()
	mustEncoderFrame(t, e, 1, 4, 4)
	mustEncoderPixels(t, e, pixels)
	mustEncodeTexture(t, e)
	decoded := mustDecodeTexture(t, e)
	if !reflect.DeepEqual(decoded, pixels) {
		t.Fatalf("decoded pixels = %+v, want %+v", decoded, pixels)
	}
}

func TestBlockLookupBounds(t *testing.T) {
	e := impl.NewBlockTextureEncoder(encoderConfig())
	mustEncoderFrame(t, e, 1, 8, 4)
	mustEncoderPixels(t, e, testTexture(8, 4))
	mustEncodeTexture(t, e)
	if block, ok := e.Block(0, 0); !ok || block.BlockX != 0 || block.BlockY != 0 {
		t.Fatalf("Block(0,0) = %+v/%v, want the first block", block, ok)
	}
	if block, ok := e.Block(1, 0); !ok || block.BlockX != 1 || block.BlockY != 0 {
		t.Fatalf("Block(1,0) = %+v/%v, want the second block", block, ok)
	}
	if _, ok := e.Block(2, 0); ok {
		t.Fatal("Block(2,0) reported a block beyond the width")
	}
	if _, ok := e.Block(0, 1); ok {
		t.Fatal("Block(0,1) reported a block beyond the height")
	}
	if _, ok := e.Block(-1, 0); ok {
		t.Fatal("Block(-1,0) reported a block")
	}
}

func TestStatsCountEncodedBlocks(t *testing.T) {
	e := impl.NewBlockTextureEncoder(encoderConfig())
	mustEncoderFrame(t, e, 1, 8, 8)
	mustEncoderPixels(t, e, testTexture(8, 8))
	result := mustEncodeTexture(t, e)
	stats := e.Stats()
	if stats.Frames != 1 || stats.Blocks != 4 {
		t.Fatalf("Stats = %+v, want one frame and four blocks", stats)
	}
	if stats.HighError != result.HighError || stats.Reduced != result.Reduced {
		t.Fatalf("Stats = %+v, want error and reduced counts matching %+v", stats, result)
	}
	again := mustEncodeTexture(t, e)
	if !reflect.DeepEqual(again, result) {
		t.Fatalf("second encode = %+v, want the cached %+v", again, result)
	}
	if stats := e.Stats(); stats.Blocks != 4 || stats.Frames != 1 {
		t.Fatalf("Stats after second encode = %+v, want no double counting", stats)
	}
}

func TestSnapshotRestorePreservesEncodedTexture(t *testing.T) {
	e := impl.NewBlockTextureEncoder(encoderConfig())
	mustEncoderFrame(t, e, 3, 8, 4)
	mustEncoderPixels(t, e, testTexture(8, 4))
	first := mustEncodeTexture(t, e)
	decoded := mustDecodeTexture(t, e)
	data, err := e.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewBlockTextureEncoder(impl.EncodeConfig{})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != e.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), e.Config())
	}
	if restored.Stats() != e.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), e.Stats())
	}
	for _, block := range first.Blocks {
		got, ok := restored.Block(block.BlockX, block.BlockY)
		if !ok || !reflect.DeepEqual(got, block) {
			t.Fatalf("restored block (%d,%d) = %+v/%v, want %+v", block.BlockX, block.BlockY, got, ok, block)
		}
	}
	if got := mustDecodeTexture(t, restored); !reflect.DeepEqual(got, decoded) {
		t.Fatalf("restored decode differs from the original decode")
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	e := impl.NewBlockTextureEncoder(encoderConfig())
	mustEncoderFrame(t, e, 1, 4, 4)
	mustEncoderPixels(t, e, gradientPixels())
	mustEncodeTexture(t, e)
	before, ok := e.Block(0, 0)
	if !ok {
		t.Fatal("missing block before malformed restore")
	}
	if err := e.Restore([]byte("not-a-texture-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := e.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	after, ok := e.Block(0, 0)
	if !ok || !reflect.DeepEqual(after, before) {
		t.Fatalf("block after malformed restore = %+v/%v, want %+v", after, ok, before)
	}
}

func TestEncodeIsDeterministicAndIdempotent(t *testing.T) {
	pixels := testTexture(8, 4)
	first := impl.NewBlockTextureEncoder(encoderConfig())
	mustEncoderFrame(t, first, 1, 8, 4)
	mustEncoderPixels(t, first, pixels)
	firstResult := mustEncodeTexture(t, first)
	second := impl.NewBlockTextureEncoder(encoderConfig())
	mustEncoderFrame(t, second, 1, 8, 4)
	mustEncoderPixels(t, second, pixels)
	secondResult := mustEncodeTexture(t, second)
	if !reflect.DeepEqual(firstResult, secondResult) {
		t.Fatalf("identical inputs produced different encoded blocks")
	}
	if !reflect.DeepEqual(mustDecodeTexture(t, first), mustDecodeTexture(t, second)) {
		t.Fatalf("identical inputs produced different decoded pixels")
	}
}
