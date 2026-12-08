package task

import (
	"encoding/binary"
	"errors"
	"hash/crc32"
	"math"
	"sync"
)

// Errors reported while accepting frames, driving the filter and restoring
// snapshots.
var (
	ErrInvalidFrame = errors.New("invalid frame")
	ErrKernelRange  = errors.New("kernel parameter out of range")
	ErrNoFrame      = errors.New("no frame submitted")
	ErrFrameBudget  = errors.New("frame pixel budget exhausted")
	ErrBadSnapshot  = errors.New("malformed smoother snapshot")
)

// SmoothConfig carries the filter parameters applied to one frame. Radius is
// the window radius in pixels, MaxPixels is the per-frame pixel budget and
// ColorTable maps a channel difference to a weight. A non-positive MaxPixels
// means the frame is not bounded.
type SmoothConfig struct {
	Radius     int
	MaxPixels  int
	ColorTable [256]float64
}

// PixelFrame is one grayscale frame together with the skin mask. Mask entries
// are 1 for skin pixels and 0 for pixels that must stay untouched.
type PixelFrame struct {
	Width  int
	Height int
	Pixels []byte
	Mask   []byte
}

// SmoothResult is the filtered frame. Updated reports whether a pixel was
// visited by the current frame run.
type SmoothResult struct {
	Width   int
	Height  int
	Pixels  []byte
	Updated []bool
}

// SmoothStats reports the cumulative work of the smoother.
type SmoothStats struct {
	Processed  int
	MaskedOut  int
	Kept       int
	Frames     int
	Generation int
}

// BilateralSkinSmoother applies a separable bilateral filter to the skin
// pixels of grayscale frames. Pixels outside the mask keep their input value,
// and pixels beyond the frame budget keep the result of the previous frame.
type BilateralSkinSmoother struct {
	cfg        SmoothConfig
	generation int
	stats      SmoothStats
	mu         sync.Mutex

	hasFrame    bool
	width       int
	height      int
	input       []byte
	mask        []byte
	result      []byte
	updated     []bool
	cursor      int
	budgetSpent bool
}

// NewBilateralSkinSmoother builds a smoother with the given parameters.
func NewBilateralSkinSmoother(cfg SmoothConfig) *BilateralSkinSmoother {
	return &BilateralSkinSmoother{cfg: cfg}
}

// Config returns the parameters the smoother was built with.
func (s *BilateralSkinSmoother) Config() SmoothConfig {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg
}

// SetKernel replaces the window radius and the color weight table and bumps
// the kernel generation.
func (s *BilateralSkinSmoother) SetKernel(radius int, table [256]float64) error {
	if radius < 0 || radius > 8 {
		return ErrKernelRange
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.cfg.Radius = radius
	s.cfg.ColorTable = table
	s.generation++
	s.stats.Generation = s.generation
	return nil
}

// KernelGeneration reports the generation of the active kernel parameters.
func (s *BilateralSkinSmoother) KernelGeneration() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.generation
}

// Submit accepts one frame and its skin mask. Pixels not yet visited keep the
// result of the previous frame with the same geometry.
func (s *BilateralSkinSmoother) Submit(frame PixelFrame) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.cfg.Radius < 0 || s.cfg.Radius > 8 {
		return ErrKernelRange
	}

	width, height := frame.Width, frame.Height
	if width <= 0 || height <= 0 || width > int(^uint(0)>>1)/height {
		return ErrInvalidFrame
	}
	size := width * height
	if len(frame.Pixels) != size || len(frame.Mask) != size {
		return ErrInvalidFrame
	}
	for _, value := range frame.Mask {
		if value != 0 && value != 1 {
			return ErrInvalidFrame
		}
	}

	input := append([]byte(nil), frame.Pixels...)
	mask := append([]byte(nil), frame.Mask...)
	result := make([]byte, size)
	if s.hasFrame && s.width == width && s.height == height {
		copy(result, s.result)
	} else {
		copy(result, input)
	}

	s.hasFrame = true
	s.width = width
	s.height = height
	s.input = input
	s.mask = mask
	s.result = result
	s.updated = make([]bool, size)
	s.cursor = 0
	s.budgetSpent = false
	s.stats.Frames++
	return nil
}

// Process visits up to limit pixels of the submitted frame and reports how
// many pixels were visited. A non-positive limit uses the remaining budget.
func (s *BilateralSkinSmoother) Process(limit int) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !s.hasFrame {
		return 0, ErrNoFrame
	}
	if s.budgetSpent {
		return 0, ErrFrameBudget
	}

	remaining := len(s.result) - s.cursor
	if remaining <= 0 {
		return 0, nil
	}

	take := remaining
	if limit > 0 && limit < take {
		take = limit
	}
	if s.cfg.MaxPixels > 0 {
		budgetRemaining := s.cfg.MaxPixels - s.cursor
		if budgetRemaining < take {
			take = budgetRemaining
		}
		if take < 0 {
			take = 0
		}
	}
	if take == 0 {
		s.finishBudget()
		return 0, ErrFrameBudget
	}

	moved := 0
	for moved < take {
		index := s.cursor
		x := index % s.width
		y := index / s.width

		if s.mask[index] == 0 {
			s.result[index] = s.input[index]
			s.stats.MaskedOut++
		} else {
			s.result[index] = s.filterPixel(x, y, index)
		}
		s.updated[index] = true
		s.stats.Processed++
		s.cursor++
		moved++
	}

	if s.cfg.MaxPixels > 0 && s.cursor >= s.cfg.MaxPixels {
		s.finishBudget()
	}
	return moved, nil
}

func (s *BilateralSkinSmoother) finishBudget() {
	if s.budgetSpent {
		return
	}
	s.budgetSpent = true
	remaining := len(s.result) - s.cursor
	if remaining > 0 {
		s.stats.Kept += remaining
	}
}

func (s *BilateralSkinSmoother) filterPixel(x, y, index int) byte {
	radius := s.cfg.Radius
	var sum float64
	var weightSum float64

	for dy := -radius; dy <= radius; dy++ {
		ny := y + dy
		if ny < 0 || ny >= s.height {
			continue
		}
		for dx := -radius; dx <= radius; dx++ {
			nx := x + dx
			if nx < 0 || nx >= s.width {
				continue
			}
			neighbor := ny*s.width + nx
			if s.mask[neighbor] == 0 {
				continue
			}

			difference := absInt(int(s.input[index]) - int(s.input[neighbor]))
			colorWeight := s.cfg.ColorTable[difference]
			if difference == 0 {
				colorWeight = 1
			}
			weight := spatialWeight(dx, dy) * colorWeight
			if weight <= 0 || math.IsNaN(weight) || math.IsInf(weight, 0) {
				continue
			}
			sum += float64(s.input[neighbor]) * weight
			weightSum += weight
		}
	}

	if weightSum <= 0 || math.IsNaN(weightSum) || math.IsInf(weightSum, 0) {
		return s.input[index]
	}
	value := math.Round(sum / weightSum)
	if value < 0 {
		return 0
	}
	if value > 255 {
		return 255
	}
	return byte(value)
}

func spatialWeight(dx, dy int) float64 {
	distanceSquared := dx*dx + dy*dy
	return 1 / float64(1+distanceSquared)
}

func absInt(value int) int {
	if value < 0 {
		return -value
	}
	return value
}

// Done reports whether the current frame run has finished.
func (s *BilateralSkinSmoother) Done() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.hasFrame && (s.budgetSpent || s.cursor >= len(s.result))
}

// Result returns a copy of the current filtered frame.
func (s *BilateralSkinSmoother) Result() (SmoothResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.hasFrame {
		return SmoothResult{}, ErrNoFrame
	}
	return SmoothResult{
		Width:   s.width,
		Height:  s.height,
		Pixels:  append([]byte(nil), s.result...),
		Updated: append([]bool(nil), s.updated...),
	}, nil
}

// Pixel returns the filtered value of one pixel of the current frame.
func (s *BilateralSkinSmoother) Pixel(x, y int) (byte, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.hasFrame || x < 0 || y < 0 || x >= s.width || y >= s.height {
		return 0, false
	}
	return s.result[y*s.width+x], true
}

// Updated reports whether one pixel was visited in the current frame run.
func (s *BilateralSkinSmoother) Updated(x, y int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.hasFrame || x < 0 || y < 0 || x >= s.width || y >= s.height {
		return false
	}
	return s.updated[y*s.width+x]
}

const snapshotVersion = uint32(1)

var snapshotMagic = []byte{'B', 'S', 'K', 'N', 'S', 'M', 'T', 'H'}

// Snapshot exports the configuration, the active frame run and the previous
// result buffer.
func (s *BilateralSkinSmoother) Snapshot() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	data := append([]byte(nil), snapshotMagic...)
	data = binary.LittleEndian.AppendUint32(data, snapshotVersion)
	data = binary.LittleEndian.AppendUint64(data, uint64(int64(s.cfg.Radius)))
	data = binary.LittleEndian.AppendUint64(data, uint64(int64(s.cfg.MaxPixels)))
	for _, value := range s.cfg.ColorTable {
		data = binary.LittleEndian.AppendUint64(data, math.Float64bits(value))
	}
	data = binary.LittleEndian.AppendUint64(data, uint64(int64(s.generation)))
	data = binary.LittleEndian.AppendUint64(data, uint64(int64(s.stats.Processed)))
	data = binary.LittleEndian.AppendUint64(data, uint64(int64(s.stats.MaskedOut)))
	data = binary.LittleEndian.AppendUint64(data, uint64(int64(s.stats.Kept)))
	data = binary.LittleEndian.AppendUint64(data, uint64(int64(s.stats.Frames)))

	if !s.hasFrame {
		data = append(data, 0)
	} else {
		data = append(data, 1)
		data = binary.LittleEndian.AppendUint64(data, uint64(int64(s.width)))
		data = binary.LittleEndian.AppendUint64(data, uint64(int64(s.height)))
		data = binary.LittleEndian.AppendUint64(data, uint64(int64(s.cursor)))
		if s.budgetSpent {
			data = append(data, 1)
		} else {
			data = append(data, 0)
		}
		data = append(data, s.input...)
		data = append(data, s.mask...)
		data = append(data, s.result...)
		for _, value := range s.updated {
			if value {
				data = append(data, 1)
			} else {
				data = append(data, 0)
			}
		}
	}

	checksum := crc32.ChecksumIEEE(data)
	return binary.LittleEndian.AppendUint32(data, checksum), nil
}

// Restore replaces the smoother state from a snapshot produced by Snapshot.
func (s *BilateralSkinSmoother) Restore(data []byte) error {
	restored, err := decodeSnapshot(data)
	if err != nil {
		return ErrBadSnapshot
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.cfg = restored.cfg
	s.generation = restored.generation
	s.stats = restored.stats
	s.hasFrame = restored.hasFrame
	s.width = restored.width
	s.height = restored.height
	s.input = restored.input
	s.mask = restored.mask
	s.result = restored.result
	s.updated = restored.updated
	s.cursor = restored.cursor
	s.budgetSpent = restored.budgetSpent
	return nil
}

type smootherState struct {
	cfg         SmoothConfig
	generation  int
	stats       SmoothStats
	hasFrame    bool
	width       int
	height      int
	input       []byte
	mask        []byte
	result      []byte
	updated     []bool
	cursor      int
	budgetSpent bool
}

type snapshotReader struct {
	data   []byte
	offset int
}

func decodeSnapshot(data []byte) (smootherState, error) {
	const minimumSize = 12 + 8 + 8 + 256*8 + 8*5 + 1 + 4
	if len(data) < minimumSize {
		return smootherState{}, ErrBadSnapshot
	}
	if string(data[:len(snapshotMagic)]) != string(snapshotMagic) {
		return smootherState{}, ErrBadSnapshot
	}
	version := binary.LittleEndian.Uint32(data[len(snapshotMagic):])
	if version != snapshotVersion {
		return smootherState{}, ErrBadSnapshot
	}
	bodyEnd := len(data) - 4
	wantChecksum := binary.LittleEndian.Uint32(data[bodyEnd:])
	if crc32.ChecksumIEEE(data[:bodyEnd]) != wantChecksum {
		return smootherState{}, ErrBadSnapshot
	}

	reader := snapshotReader{
		data:   data[len(snapshotMagic):bodyEnd],
		offset: 4,
	}
	radius, ok := reader.int64()
	if !ok {
		return smootherState{}, ErrBadSnapshot
	}
	maxPixels, ok := reader.int64()
	if !ok {
		return smootherState{}, ErrBadSnapshot
	}
	var table [256]float64
	for i := range table {
		bits, valid := reader.uint64()
		if !valid {
			return smootherState{}, ErrBadSnapshot
		}
		table[i] = math.Float64frombits(bits)
	}
	generation, ok := reader.int64()
	if !ok || generation < 0 {
		return smootherState{}, ErrBadSnapshot
	}
	processed, ok := reader.int64()
	if !ok || processed < 0 {
		return smootherState{}, ErrBadSnapshot
	}
	maskedOut, ok := reader.int64()
	if !ok || maskedOut < 0 {
		return smootherState{}, ErrBadSnapshot
	}
	kept, ok := reader.int64()
	if !ok || kept < 0 {
		return smootherState{}, ErrBadSnapshot
	}
	frames, ok := reader.int64()
	if !ok || frames < 0 {
		return smootherState{}, ErrBadSnapshot
	}
	hasFrameByte, ok := reader.byte()
	if !ok || hasFrameByte > 1 {
		return smootherState{}, ErrBadSnapshot
	}

	state := smootherState{
		cfg: SmoothConfig{
			Radius:     int(radius),
			MaxPixels:  int(maxPixels),
			ColorTable: table,
		},
		generation: int(generation),
		stats: SmoothStats{
			Processed:  int(processed),
			MaskedOut:  int(maskedOut),
			Kept:       int(kept),
			Frames:     int(frames),
			Generation: int(generation),
		},
		hasFrame: hasFrameByte == 1,
	}
	if !state.hasFrame {
		if reader.offset != len(reader.data) {
			return smootherState{}, ErrBadSnapshot
		}
		return state, nil
	}

	width, ok := reader.int64()
	if !ok || width <= 0 {
		return smootherState{}, ErrBadSnapshot
	}
	height, ok := reader.int64()
	if !ok || height <= 0 {
		return smootherState{}, ErrBadSnapshot
	}
	const maxInt = int(^uint(0) >> 1)
	if width > int64(maxInt) || height > int64(maxInt) || width > int64(maxInt)/height {
		return smootherState{}, ErrBadSnapshot
	}
	size := int(width * height)
	if size <= 0 {
		return smootherState{}, ErrBadSnapshot
	}
	cursor, ok := reader.int64()
	if !ok || cursor < 0 || cursor > int64(size) {
		return smootherState{}, ErrBadSnapshot
	}
	budgetByte, ok := reader.byte()
	if !ok || budgetByte > 1 {
		return smootherState{}, ErrBadSnapshot
	}
	budgetSpent := budgetByte == 1

	input, ok := reader.bytes(size)
	if !ok {
		return smootherState{}, ErrBadSnapshot
	}
	mask, ok := reader.bytes(size)
	if !ok {
		return smootherState{}, ErrBadSnapshot
	}
	for _, value := range mask {
		if value != 0 && value != 1 {
			return smootherState{}, ErrBadSnapshot
		}
	}
	result, ok := reader.bytes(size)
	if !ok {
		return smootherState{}, ErrBadSnapshot
	}
	updated, ok := reader.bytes(size)
	if !ok {
		return smootherState{}, ErrBadSnapshot
	}
	updatedFlags := make([]bool, size)
	for i, value := range updated {
		if value != 0 && value != 1 {
			return smootherState{}, ErrBadSnapshot
		}
		updatedFlags[i] = value == 1
	}
	if reader.offset != len(reader.data) {
		return smootherState{}, ErrBadSnapshot
	}

	state.width = int(width)
	state.height = int(height)
	state.input = append([]byte(nil), input...)
	state.mask = append([]byte(nil), mask...)
	state.result = append([]byte(nil), result...)
	state.updated = updatedFlags
	state.cursor = int(cursor)
	state.budgetSpent = budgetSpent
	return state, nil
}

func (r *snapshotReader) uint64() (uint64, bool) {
	if r.offset < 0 || len(r.data)-r.offset < 8 {
		return 0, false
	}
	value := binary.LittleEndian.Uint64(r.data[r.offset : r.offset+8])
	r.offset += 8
	return value, true
}

func (r *snapshotReader) int64() (int64, bool) {
	value, ok := r.uint64()
	if !ok {
		return 0, false
	}
	return int64(value), true
}

func (r *snapshotReader) byte() (byte, bool) {
	if r.offset < 0 || len(r.data)-r.offset < 1 {
		return 0, false
	}
	value := r.data[r.offset]
	r.offset++
	return value, true
}

func (r *snapshotReader) bytes(size int) ([]byte, bool) {
	if size < 0 || r.offset < 0 || len(r.data)-r.offset < size {
		return nil, false
	}
	value := r.data[r.offset : r.offset+size]
	r.offset += size
	return value, true
}

// Stats reports cumulative processed, mask-out, kept and frame counts.
func (s *BilateralSkinSmoother) Stats() SmoothStats {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stats
}

// Reset drops the submitted frame and all statistics; the kernel stays.
func (s *BilateralSkinSmoother) Reset() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.hasFrame = false
	s.width = 0
	s.height = 0
	s.input = nil
	s.mask = nil
	s.result = nil
	s.updated = nil
	s.cursor = 0
	s.budgetSpent = false
	s.stats = SmoothStats{Generation: s.generation}
	return nil
}
