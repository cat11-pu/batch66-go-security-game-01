package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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

// EncodeStats reports encoded frames, blocks, high error blocks, reduced
// blocks and output bytes.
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

// NewBlockTextureEncoder builds an empty encoder with the given limits.
func NewBlockTextureEncoder(cfg EncodeConfig) *BlockTextureEncoder {
	return &BlockTextureEncoder{cfg: cfg}
}

// Config returns the limits the encoder was built with.
func (e *BlockTextureEncoder) Config() EncodeConfig {
	return e.cfg
}

// BeginFrame opens one frame and clears the pixel plane and encoded blocks.
func (e *BlockTextureEncoder) BeginFrame(frameID, width, height int) error {
	return errNotImplemented
}

// SetPixels stores the full pixel plane of the current frame.
func (e *BlockTextureEncoder) SetPixels(pixels []RGBA) error {
	return errNotImplemented
}

// Encode splits the pixel plane into 4x4 blocks, tries endpoint candidates and
// commits the resulting blocks.
func (e *BlockTextureEncoder) Encode() (EncodeResult, error) {
	return EncodeResult{}, errNotImplemented
}

// Block returns one encoded block by block coordinates.
func (e *BlockTextureEncoder) Block(blockX, blockY int) (EncodedBlock, bool) {
	return EncodedBlock{}, false
}

// Decode reconstructs the full pixel plane from the encoded blocks.
func (e *BlockTextureEncoder) Decode() ([]RGBA, error) {
	return nil, errNotImplemented
}

// Stats reports encoded frames, blocks, high error blocks, reduced blocks and
// output bytes.
func (e *BlockTextureEncoder) Stats() EncodeStats {
	return EncodeStats{}
}

// Snapshot exports the config, pixel plane, encoded blocks and stats.
func (e *BlockTextureEncoder) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole encoder state from a snapshot.
func (e *BlockTextureEncoder) Restore(data []byte) error {
	return errNotImplemented
}

// Reset drops the frame, pixels and encoded blocks but keeps the config.
func (e *BlockTextureEncoder) Reset() {}
