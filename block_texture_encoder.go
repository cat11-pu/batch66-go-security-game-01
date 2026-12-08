package task

import (
	"encoding/json"
	"errors"
	"math"
	"sync"
)

// Errors reported while beginning frames, loading pixels, encoding blocks and
// exchanging snapshots.
var (
	ErrInvalidFrame  = errors.New("invalid encode frame")
	ErrInvalidSize   = errors.New("invalid texture size")
	ErrInvalidConfig = errors.New("invalid encode config")
	ErrNoFrame       = errors.New("encode frame not begun")
	ErrInvalidPixels = errors.New("invalid pixel slice")
	ErrNoPixels      = errors.New("pixel slice missing")
	ErrBadSnapshot   = errors.New("malformed texture encoder snapshot")
)

var errNoEncodedBlocks = errors.New("no encoded blocks")

// EncodeConfig carries quantization levels, endpoint bit width, block and
// candidate budgets and the block error threshold.
type EncodeConfig struct {
	Levels            int
	EndpointBits      int
	MaxBlocks         int
	MaxCandidateTries int
	ErrorThreshold    float64
}

// RGBA is one texture pixel.
type RGBA struct {
	R uint8
	G uint8
	B uint8
	A uint8
}

// EndpointPair is the quantized endpoint pair of one block.
type EndpointPair struct {
	R0 uint8
	G0 uint8
	B0 uint8
	R1 uint8
	G1 uint8
	B1 uint8
}

// EncodedBlock is the encoded form of one 4x4 block.
type EncodedBlock struct {
	BlockX    int
	BlockY    int
	Endpoints EndpointPair
	Indices   [16]uint8
	AlphaMax  uint8
	Error     float64
	HighError bool
	Reduced   bool
	Candidate int
}

// EncodeResult is the encoded texture of one frame.
type EncodeResult struct {
	FrameID   int
	Width     int
	Height    int
	Blocks    []EncodedBlock
	Encoded   int
	Reduced   int
	HighError int
}

// EncodeStats reports encoded frames, blocks, high error blocks, reduced blocks
// and output bytes.
type EncodeStats struct {
	Frames    int
	Blocks    int
	HighError int
	Reduced   int
	Bytes     int
}

// BlockTextureEncoder owns the pixel plane, candidate selection and encoded
// blocks of one frame.
type BlockTextureEncoder struct {
	cfg EncodeConfig
	mu  sync.Mutex

	begun   bool
	frameID int
	width   int
	height  int

	pixels  []RGBA
	encoded bool

	result EncodeResult
	stats  EncodeStats
}

const (
	blockSideSize      = 4
	blockPixelCount    = blockSideSize * blockSideSize
	colorChannelCount  = 3
	encodedRecordBytes = 6 + blockPixelCount + 1
	snapshotMagic      = "gsb-batch66-go-game-render-08/block-texture-encoder/v1"
)

type endpointEvaluation struct {
	endpoints EndpointPair
	indices   [blockPixelCount]uint8
	error     float64
}

type snapshotState struct {
	Magic   string       `json:"magic"`
	Config  EncodeConfig `json:"config"`
	Begun   bool         `json:"begun"`
	FrameID int          `json:"frame_id"`
	Width   int          `json:"width"`
	Height  int          `json:"height"`
	Pixels  []RGBA       `json:"pixels"`
	Encoded bool         `json:"encoded"`
	Result  EncodeResult `json:"result"`
	Stats   EncodeStats  `json:"stats"`
}

// NewBlockTextureEncoder builds an empty encoder with the given limits.
func NewBlockTextureEncoder(cfg EncodeConfig) *BlockTextureEncoder {
	return &BlockTextureEncoder{cfg: cfg}
}

// Config returns the limits the encoder was built with.
func (e *BlockTextureEncoder) Config() EncodeConfig {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.cfg
}

// BeginFrame opens one frame and clears the pixel plane and encoded blocks.
func (e *BlockTextureEncoder) BeginFrame(frameID, width, height int) error {
	e.mu.Lock()
	defer e.mu.Unlock()

	if frameID < 0 {
		return ErrInvalidFrame
	}
	if width <= 0 || height <= 0 || width%blockSideSize != 0 || height%blockSideSize != 0 {
		return ErrInvalidSize
	}
	if !validEncodeConfig(e.cfg) {
		return ErrInvalidConfig
	}

	e.begun = true
	e.frameID = frameID
	e.width = width
	e.height = height
	e.pixels = nil
	e.encoded = false
	e.result = EncodeResult{}
	return nil
}

// SetPixels stores the full pixel plane of the current frame.
func (e *BlockTextureEncoder) SetPixels(pixels []RGBA) error {
	e.mu.Lock()
	defer e.mu.Unlock()

	if !e.begun {
		return ErrNoFrame
	}
	expected := e.width * e.height
	if len(pixels) != expected {
		return ErrInvalidPixels
	}

	copied := make([]RGBA, expected)
	copy(copied, pixels)
	e.pixels = copied
	e.encoded = false
	e.result = EncodeResult{}
	return nil
}

// Encode splits the pixel plane into 4x4 blocks, tries endpoint candidates and
// commits the resulting blocks.
func (e *BlockTextureEncoder) Encode() (EncodeResult, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	if !e.begun {
		return EncodeResult{}, ErrNoFrame
	}
	if len(e.pixels) != e.width*e.height {
		return EncodeResult{}, ErrNoPixels
	}
	if e.encoded {
		return cloneEncodeResult(e.result), nil
	}

	blocksPerRow := e.width / blockSideSize
	blocksPerColumn := e.height / blockSideSize
	blocks := make([]EncodedBlock, 0, blocksPerRow*blocksPerColumn)

	for blockY := 0; blockY < blocksPerColumn; blockY++ {
		for blockX := 0; blockX < blocksPerRow; blockX++ {
			blockIndex := blockY*blocksPerRow + blockX
			trySecondCandidate := blockIndex < e.cfg.MaxBlocks && e.cfg.MaxCandidateTries >= 2
			block := encodeBlock(e.pixels, e.width, blockX, blockY, e.cfg, trySecondCandidate)
			blocks = append(blocks, block)
		}
	}

	result := EncodeResult{
		FrameID: e.frameID,
		Width:   e.width,
		Height:  e.height,
		Blocks:  blocks,
		Encoded: len(blocks),
	}
	for _, block := range blocks {
		if block.HighError {
			result.HighError++
		}
		if block.Reduced {
			result.Reduced++
		}
	}

	e.result = result
	e.encoded = true
	e.stats.Frames++
	e.stats.Blocks += result.Encoded
	e.stats.HighError += result.HighError
	e.stats.Reduced += result.Reduced
	e.stats.Bytes += result.Encoded * encodedRecordBytes

	return cloneEncodeResult(result), nil
}

// Block returns one encoded block by block coordinates.
func (e *BlockTextureEncoder) Block(blockX, blockY int) (EncodedBlock, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()

	if !e.encoded || blockX < 0 || blockY < 0 {
		return EncodedBlock{}, false
	}
	blocksPerRow := e.width / blockSideSize
	if blockX >= blocksPerRow || blockY >= e.height/blockSideSize {
		return EncodedBlock{}, false
	}
	index := blockY*blocksPerRow + blockX
	if index >= len(e.result.Blocks) {
		return EncodedBlock{}, false
	}
	return e.result.Blocks[index], true
}

// Decode reconstructs the full pixel plane from the encoded blocks.
func (e *BlockTextureEncoder) Decode() ([]RGBA, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	if !e.encoded {
		return nil, errNoEncodedBlocks
	}

	pixels := make([]RGBA, e.width*e.height)
	for _, block := range e.result.Blocks {
		originX := block.BlockX * blockSideSize
		originY := block.BlockY * blockSideSize
		for row := 0; row < blockSideSize; row++ {
			for column := 0; column < blockSideSize; column++ {
				index := int(block.Indices[row*blockSideSize+column])
				color := reconstructColor(block.Endpoints, index, e.cfg.Levels)
				x := originX + column
				y := originY + row
				pixels[y*e.width+x] = RGBA{
					R: color.R,
					G: color.G,
					B: color.B,
					A: block.AlphaMax,
				}
			}
		}
	}
	return pixels, nil
}

// Stats reports encoded frames, blocks, high error blocks, reduced blocks and
// output bytes.
func (e *BlockTextureEncoder) Stats() EncodeStats {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.stats
}

// Snapshot exports the config, pixel plane, encoded blocks and stats.
func (e *BlockTextureEncoder) Snapshot() ([]byte, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	state := snapshotState{
		Magic:   snapshotMagic,
		Config:  e.cfg,
		Begun:   e.begun,
		FrameID: e.frameID,
		Width:   e.width,
		Height:  e.height,
		Pixels:  cloneRGBA(e.pixels),
		Encoded: e.encoded,
		Result:  cloneEncodeResult(e.result),
		Stats:   e.stats,
	}
	return json.Marshal(state)
}

// Restore replaces the whole encoder state from a snapshot.
func (e *BlockTextureEncoder) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var state snapshotState
	if err := json.Unmarshal(data, &state); err != nil {
		return ErrBadSnapshot
	}
	if state.Magic != snapshotMagic || !validSnapshotState(&state) {
		return ErrBadSnapshot
	}

	e.mu.Lock()
	defer e.mu.Unlock()

	e.cfg = state.Config
	e.begun = state.Begun
	e.frameID = state.FrameID
	e.width = state.Width
	e.height = state.Height
	e.pixels = cloneRGBA(state.Pixels)
	e.encoded = state.Encoded
	e.result = cloneEncodeResult(state.Result)
	e.stats = state.Stats
	return nil
}

// Reset drops the frame, pixels and encoded blocks but keeps the config.
func (e *BlockTextureEncoder) Reset() {
	e.mu.Lock()
	defer e.mu.Unlock()

	e.begun = false
	e.frameID = 0
	e.width = 0
	e.height = 0
	e.pixels = nil
	e.encoded = false
	e.result = EncodeResult{}
	e.stats = EncodeStats{}
}

func validEncodeConfig(cfg EncodeConfig) bool {
	return cfg.Levels >= 2 &&
		cfg.EndpointBits >= 1 && cfg.EndpointBits <= 8 &&
		cfg.MaxBlocks > 0 &&
		cfg.MaxCandidateTries > 0 &&
		cfg.ErrorThreshold >= 0
}

func validSnapshotState(state *snapshotState) bool {
	if state.FrameID < 0 || state.Width < 0 || state.Height < 0 {
		return false
	}
	if state.Stats.Frames < 0 || state.Stats.Blocks < 0 || state.Stats.HighError < 0 ||
		state.Stats.Reduced < 0 || state.Stats.Bytes < 0 {
		return false
	}

	blocksPerRow := 0
	blocksPerColumn := 0
	if state.Begun {
		if state.Width <= 0 || state.Height <= 0 ||
			state.Width%blockSideSize != 0 || state.Height%blockSideSize != 0 ||
			!validEncodeConfig(state.Config) {
			return false
		}
		expectedPixels := state.Width * state.Height
		if len(state.Pixels) != 0 && len(state.Pixels) != expectedPixels {
			return false
		}
		blocksPerRow = state.Width / blockSideSize
		blocksPerColumn = state.Height / blockSideSize
	} else if state.Width != 0 || state.Height != 0 {
		return false
	}

	if !state.Encoded {
		return len(state.Result.Blocks) == 0 &&
			state.Result.Encoded == 0 &&
			state.Result.HighError == 0 &&
			state.Result.Reduced == 0
	}

	if !state.Begun || len(state.Pixels) != state.Width*state.Height {
		return false
	}
	if state.Result.FrameID != state.FrameID || state.Result.Width != state.Width ||
		state.Result.Height != state.Height ||
		len(state.Result.Blocks) != blocksPerRow*blocksPerColumn ||
		state.Result.Encoded != len(state.Result.Blocks) {
		return false
	}

	highErrorBlocks := 0
	reducedBlocks := 0
	for index, block := range state.Result.Blocks {
		if block.BlockX != index%blocksPerRow || block.BlockY != index/blocksPerRow {
			return false
		}
		if math.IsNaN(block.Error) || math.IsInf(block.Error, 0) {
			return false
		}
		if block.HighError {
			highErrorBlocks++
		}
		if block.Reduced {
			reducedBlocks++
		}
	}
	if state.Result.HighError != highErrorBlocks || state.Result.Reduced != reducedBlocks {
		return false
	}
	if state.Stats.Frames < 1 ||
		state.Stats.Blocks < len(state.Result.Blocks) ||
		state.Stats.HighError < highErrorBlocks ||
		state.Stats.Reduced < reducedBlocks ||
		state.Stats.Bytes < len(state.Result.Blocks)*encodedRecordBytes {
		return false
	}
	return true
}

func cloneRGBA(pixels []RGBA) []RGBA {
	if pixels == nil {
		return nil
	}
	cloned := make([]RGBA, len(pixels))
	copy(cloned, pixels)
	return cloned
}

func cloneEncodeResult(result EncodeResult) EncodeResult {
	cloned := result
	if result.Blocks != nil {
		cloned.Blocks = append([]EncodedBlock(nil), result.Blocks...)
	}
	return cloned
}

func encodeBlock(plane []RGBA, width, blockX, blockY int, cfg EncodeConfig, trySecondCandidate bool) EncodedBlock {
	var pixels [blockPixelCount]RGBA
	alphaMax := uint8(0)
	originX := blockX * blockSideSize
	originY := blockY * blockSideSize

	for row := 0; row < blockSideSize; row++ {
		for column := 0; column < blockSideSize; column++ {
			pixel := plane[(originY+row)*width+(originX+column)]
			pixels[row*blockSideSize+column] = pixel
			if pixel.A > alphaMax {
				alphaMax = pixel.A
			}
		}
	}

	firstRaw := minMaxEndpoints(pixels)
	first := evaluateCandidate(pixels, firstRaw, cfg)
	selected := first
	candidate := 0
	reduced := !trySecondCandidate
	highError := first.error > cfg.ErrorThreshold

	if trySecondCandidate {
		secondRaw := farthestPairEndpoints(pixels)
		second := evaluateCandidate(pixels, secondRaw, cfg)
		bothCandidatesHigh := first.error > cfg.ErrorThreshold && second.error > cfg.ErrorThreshold

		switch {
		case bothCandidatesHigh:
			selected = first
			candidate = 0
			highError = true
		case second.error < first.error:
			selected = second
			candidate = 1
			highError = false
		default:
			selected = first
			candidate = 0
			highError = false
		}
	}

	return EncodedBlock{
		BlockX:    blockX,
		BlockY:    blockY,
		Endpoints: selected.endpoints,
		Indices:   selected.indices,
		AlphaMax:  alphaMax,
		Error:     selected.error,
		HighError: highError,
		Reduced:   reduced,
		Candidate: candidate,
	}
}

func minMaxEndpoints(pixels [blockPixelCount]RGBA) EndpointPair {
	minR, minG, minB := uint8(255), uint8(255), uint8(255)
	maxR, maxG, maxB := uint8(0), uint8(0), uint8(0)

	for _, pixel := range pixels {
		minR = minUint8(minR, pixel.R)
		minG = minUint8(minG, pixel.G)
		minB = minUint8(minB, pixel.B)
		maxR = maxUint8(maxR, pixel.R)
		maxG = maxUint8(maxG, pixel.G)
		maxB = maxUint8(maxB, pixel.B)
	}

	return EndpointPair{
		R0: minR, G0: minG, B0: minB,
		R1: maxR, G1: maxG, B1: maxB,
	}
}

func farthestPairEndpoints(pixels [blockPixelCount]RGBA) EndpointPair {
	var sumR, sumG, sumB int
	for _, pixel := range pixels {
		sumR += int(pixel.R)
		sumG += int(pixel.G)
		sumB += int(pixel.B)
	}

	startIndex := 0
	bestDistance := -1
	for index, pixel := range pixels {
		distance := meanScaledDistance(pixel, sumR, sumG, sumB)
		if distance > bestDistance {
			bestDistance = distance
			startIndex = index
		}
	}

	endIndex := startIndex
	bestDistance = -1
	startPixel := pixels[startIndex]
	for index, pixel := range pixels {
		distance := colorDistanceSquared(pixel, startPixel)
		if distance > bestDistance {
			bestDistance = distance
			endIndex = index
		}
	}

	return endpointsFromPixels(pixels[startIndex], pixels[endIndex])
}

func evaluateCandidate(pixels [blockPixelCount]RGBA, raw EndpointPair, cfg EncodeConfig) endpointEvaluation {
	endpoints := quantizeEndpoints(raw, cfg.EndpointBits)
	evaluation := endpointEvaluation{endpoints: endpoints}
	levelSteps := float64(cfg.Levels - 1)

	var squaredError float64
	for index, pixel := range pixels {
		parameter := projectionParameter(pixel, endpoints)
		level := int(math.Round(parameter * levelSteps))
		maxLevel := cfg.Levels - 1
		if level < 0 {
			level = 0
		} else if level > maxLevel {
			level = maxLevel
		}
		evaluation.indices[index] = uint8(level)

		rebuilt := reconstructColor(endpoints, level, cfg.Levels)
		deltaR := float64(pixel.R) - float64(rebuilt.R)
		deltaG := float64(pixel.G) - float64(rebuilt.G)
		deltaB := float64(pixel.B) - float64(rebuilt.B)
		squaredError += deltaR*deltaR + deltaG*deltaG + deltaB*deltaB
	}

	evaluation.error = squaredError / float64(blockPixelCount*colorChannelCount)
	return evaluation
}

func quantizeEndpoints(endpoints EndpointPair, bits int) EndpointPair {
	return EndpointPair{
		R0: quantizeChannel(endpoints.R0, bits),
		G0: quantizeChannel(endpoints.G0, bits),
		B0: quantizeChannel(endpoints.B0, bits),
		R1: quantizeChannel(endpoints.R1, bits),
		G1: quantizeChannel(endpoints.G1, bits),
		B1: quantizeChannel(endpoints.B1, bits),
	}
}

func quantizeChannel(value uint8, bits int) uint8 {
	if bits >= 8 {
		return value
	}
	shift := uint(8 - bits)
	return (value >> shift) << shift
}

func projectionParameter(pixel RGBA, endpoints EndpointPair) float64 {
	deltaR := float64(endpoints.R1) - float64(endpoints.R0)
	deltaG := float64(endpoints.G1) - float64(endpoints.G0)
	deltaB := float64(endpoints.B1) - float64(endpoints.B0)
	denominator := deltaR*deltaR + deltaG*deltaG + deltaB*deltaB
	if denominator == 0 {
		return 0
	}

	offsetR := float64(pixel.R) - float64(endpoints.R0)
	offsetG := float64(pixel.G) - float64(endpoints.G0)
	offsetB := float64(pixel.B) - float64(endpoints.B0)
	parameter := (offsetR*deltaR + offsetG*deltaG + offsetB*deltaB) / denominator
	if parameter < 0 {
		return 0
	}
	if parameter > 1 {
		return 1
	}
	return parameter
}

func reconstructColor(endpoints EndpointPair, level, levels int) RGBA {
	if levels <= 1 {
		return RGBA{R: endpoints.R0, G: endpoints.G0, B: endpoints.B0}
	}
	steps := float64(levels - 1)
	return RGBA{
		R: interpolateChannel(endpoints.R0, endpoints.R1, level, steps),
		G: interpolateChannel(endpoints.G0, endpoints.G1, level, steps),
		B: interpolateChannel(endpoints.B0, endpoints.B1, level, steps),
	}
}

func interpolateChannel(start, end uint8, level int, steps float64) uint8 {
	if level <= 0 {
		return start
	}
	if float64(level) >= steps {
		return end
	}
	value := float64(start) + (float64(end)-float64(start))*float64(level)/steps
	rounded := math.Round(value)
	if rounded <= 0 {
		return 0
	}
	if rounded >= 255 {
		return 255
	}
	return uint8(rounded)
}

func meanScaledDistance(pixel RGBA, sumR, sumG, sumB int) int {
	deltaR := blockPixelCount*int(pixel.R) - sumR
	deltaG := blockPixelCount*int(pixel.G) - sumG
	deltaB := blockPixelCount*int(pixel.B) - sumB
	return deltaR*deltaR + deltaG*deltaG + deltaB*deltaB
}

func colorDistanceSquared(first, second RGBA) int {
	deltaR := int(first.R) - int(second.R)
	deltaG := int(first.G) - int(second.G)
	deltaB := int(first.B) - int(second.B)
	return deltaR*deltaR + deltaG*deltaG + deltaB*deltaB
}

func endpointsFromPixels(start, end RGBA) EndpointPair {
	return EndpointPair{
		R0: start.R, G0: start.G, B0: start.B,
		R1: end.R, G1: end.G, B1: end.B,
	}
}

func minUint8(first, second uint8) uint8 {
	if first < second {
		return first
	}
	return second
}

func maxUint8(first, second uint8) uint8 {
	if first > second {
		return first
	}
	return second
}
