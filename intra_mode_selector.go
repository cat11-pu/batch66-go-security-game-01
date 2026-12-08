package task

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"sync"
)

// Errors reported while loading frames, walking blocks and moving state
// through snapshots.
var (
	ErrInvalidRequest = errors.New("invalid request")
	ErrNoFrame        = errors.New("no frame loaded")
	ErrFrameComplete  = errors.New("frame complete")
	ErrBadSnapshot    = errors.New("malformed selector snapshot")
)

// IntraMode is one prediction mode of the fixed candidate order.
type IntraMode int

// Candidate modes in the fixed tie-break order.
const (
	ModeDC IntraMode = iota
	ModeHorizontal
	ModeVertical
	ModeDiagonalDownRight
	ModeDiagonalDownLeft
)

// IntraSelectorConfig carries the block size, mode penalty and frame budget.
type IntraSelectorConfig struct {
	BlockSize            int
	ModePenalty          int
	MaxDecisionsPerFrame int
}

// BlockDecision is the chosen prediction mode and its cost for one block.
type BlockDecision struct {
	BlockX        int
	BlockY        int
	Mode          IntraMode
	Cost          int
	Candidates    int
	BudgetSkipped bool
}

// FrameReport summarises one RunFrame call.
type FrameReport struct {
	Blocks        int
	Decided       int
	BudgetSkipped int
	Completed     bool
}

// SelectorStats reports loaded frames and decision work.
type SelectorStats struct {
	Frames        int
	Blocks        int
	Decided       int
	BudgetSkipped int
}

// IntraModeSelector owns one loaded frame, the block cursor and the decided
// modes.
type IntraModeSelector struct {
	cfg IntraSelectorConfig
	mu  sync.Mutex

	loaded    bool
	width     int
	height    int
	cols      int
	rows      int
	pixels    []int
	coded     []bool
	cursor    int
	decisions []BlockDecision
	index     map[int]BlockDecision
	analyzed  int
	skipped   int
	stats     SelectorStats
}

// NewIntraModeSelector builds an empty selector with the given limits.
func NewIntraModeSelector(cfg IntraSelectorConfig) *IntraModeSelector {
	return &IntraModeSelector{
		cfg:   cfg,
		index: make(map[int]BlockDecision),
	}
}

// Config returns the limits the selector was built with.
func (s *IntraModeSelector) Config() IntraSelectorConfig {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg
}

// LoadFrame loads one luma frame and its coded-block mask.
func (s *IntraModeSelector) LoadFrame(pixels []int, width, height int, coded []bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	blockSize := s.cfg.BlockSize
	if blockSize <= 0 || width <= 0 || height <= 0 {
		return ErrInvalidRequest
	}
	if width%blockSize != 0 || height%blockSize != 0 {
		return ErrInvalidRequest
	}
	maxInt := int(^uint(0) >> 1)
	if width > maxInt/height || len(pixels) != width*height {
		return ErrInvalidRequest
	}

	cols := width / blockSize
	rows := height / blockSize
	if cols > maxInt/rows {
		return ErrInvalidRequest
	}
	blockCount := cols * rows

	mask := make([]bool, blockCount)
	if len(coded) == 0 {
		for i := range mask {
			mask[i] = true
		}
	} else {
		if len(coded) != blockCount {
			return ErrInvalidRequest
		}
		copy(mask, coded)
	}

	loadedPixels := append([]int(nil), pixels...)
	codedBlocks := 0
	for _, available := range mask {
		if available {
			codedBlocks++
		}
	}

	s.loaded = true
	s.width = width
	s.height = height
	s.cols = cols
	s.rows = rows
	s.pixels = loadedPixels
	s.coded = mask
	s.cursor = 0
	s.decisions = nil
	s.index = make(map[int]BlockDecision)
	s.analyzed = 0
	s.skipped = 0
	s.stats.Frames++
	s.stats.Blocks += codedBlocks
	return nil
}

// BlockGrid returns the block grid size of the loaded frame.
func (s *IntraModeSelector) BlockGrid() (cols, rows int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.loaded {
		return 0, 0
	}
	return s.cols, s.rows
}

// AvailableModes returns the candidate modes of one block in fixed order.
func (s *IntraModeSelector) AvailableModes(blockX, blockY int) []IntraMode {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.availableModesLocked(blockX, blockY)
}

func (s *IntraModeSelector) availableModesLocked(blockX, blockY int) []IntraMode {
	if !s.loaded || blockX < 0 || blockX >= s.cols || blockY < 0 || blockY >= s.rows {
		return nil
	}
	up, left, upperLeft := s.neighborAvailability(blockX, blockY)
	return candidateModes(up, left, upperLeft)
}

func (s *IntraModeSelector) neighborAvailability(blockX, blockY int) (up, left, upperLeft bool) {
	if blockY > 0 {
		up = s.coded[(blockY-1)*s.cols+blockX]
	}
	if blockX > 0 {
		left = s.coded[blockY*s.cols+blockX-1]
	}
	if blockX > 0 && blockY > 0 {
		upperLeft = s.coded[(blockY-1)*s.cols+blockX-1]
	}
	return up, left, upperLeft
}

func candidateModes(up, left, upperLeft bool) []IntraMode {
	modes := []IntraMode{ModeDC}
	if left {
		modes = append(modes, ModeHorizontal)
	}
	if up {
		modes = append(modes, ModeVertical)
	}
	if up && left && upperLeft {
		modes = append(modes, ModeDiagonalDownRight, ModeDiagonalDownLeft)
	}
	return modes
}

// NextBlock decides the block at the cursor and advances the cursor.
func (s *IntraModeSelector) NextBlock() (BlockDecision, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.nextBlockLocked()
}

func (s *IntraModeSelector) nextBlockLocked() (BlockDecision, error) {
	if !s.loaded {
		return BlockDecision{}, ErrNoFrame
	}

	blockCount := s.cols * s.rows
	for s.cursor < blockCount && !s.coded[s.cursor] {
		s.cursor++
	}
	if s.cursor >= blockCount {
		return BlockDecision{}, ErrFrameComplete
	}

	blockIndex := s.cursor
	blockX := blockIndex % s.cols
	blockY := blockIndex / s.cols
	s.cursor++

	var decision BlockDecision
	budget := s.cfg.MaxDecisionsPerFrame
	if budget < 0 {
		budget = 0
	}
	if s.analyzed >= budget {
		decision = BlockDecision{
			BlockX:        blockX,
			BlockY:        blockY,
			Mode:          ModeDC,
			Cost:          0,
			Candidates:    1,
			BudgetSkipped: true,
		}
		s.skipped++
		s.stats.BudgetSkipped++
	} else {
		decision = s.analyzeBlock(blockX, blockY)
		s.analyzed++
		s.stats.Decided++
	}

	s.decisions = append(s.decisions, decision)
	s.index[blockIndex] = decision
	return decision, nil
}

func (s *IntraModeSelector) analyzeBlock(blockX, blockY int) BlockDecision {
	up, left, upperLeft := s.neighborAvailability(blockX, blockY)
	modes := candidateModes(up, left, upperLeft)
	above, leftBoundary, corner := s.boundarySamples(blockX, blockY, up, left, upperLeft)

	bestMode := modes[0]
	bestCost := s.modeCost(blockX, blockY, bestMode, above, leftBoundary, corner)
	for _, mode := range modes[1:] {
		cost := s.modeCost(blockX, blockY, mode, above, leftBoundary, corner)
		if cost < bestCost {
			bestMode = mode
			bestCost = cost
		}
	}

	return BlockDecision{
		BlockX:     blockX,
		BlockY:     blockY,
		Mode:       bestMode,
		Cost:       bestCost,
		Candidates: len(modes),
	}
}

func (s *IntraModeSelector) boundarySamples(blockX, blockY int, up, left, upperLeft bool) ([]int, []int, int) {
	n := s.cfg.BlockSize
	baseX := blockX * n
	baseY := blockY * n
	var above []int
	var leftBoundary []int
	var corner int

	if up {
		above = make([]int, n)
		row := (baseY - 1) * s.width
		for x := 0; x < n; x++ {
			above[x] = s.pixels[row+baseX+x]
		}
	}
	if left {
		leftBoundary = make([]int, n)
		for y := 0; y < n; y++ {
			leftBoundary[y] = s.pixels[(baseY+y)*s.width+baseX-1]
		}
	}
	if upperLeft {
		corner = s.pixels[(baseY-1)*s.width+baseX-1]
	}
	return above, leftBoundary, corner
}

func (s *IntraModeSelector) modeCost(blockX, blockY int, mode IntraMode, above, leftBoundary []int, corner int) int {
	n := s.cfg.BlockSize
	baseX := blockX * n
	baseY := blockY * n
	dc := 128
	if mode == ModeDC {
		sum, count := 0, 0
		for _, sample := range above {
			sum += sample
			count++
		}
		for _, sample := range leftBoundary {
			sum += sample
			count++
		}
		if count > 0 {
			dc = roundDivision(sum, count)
		}
	}

	cost := s.modePenaltyUnits(mode) * s.cfg.ModePenalty
	for y := 0; y < n; y++ {
		for x := 0; x < n; x++ {
			predicted := dc
			switch mode {
			case ModeHorizontal:
				predicted = leftBoundary[y]
			case ModeVertical:
				predicted = above[x]
			case ModeDiagonalDownRight:
				predicted = roundDivision(above[x]+leftBoundary[y]+corner, 3)
			case ModeDiagonalDownLeft:
				predicted = roundDivision(above[n-1-x]+leftBoundary[n-1-y]+corner, 3)
			}
			actual := s.pixels[(baseY+y)*s.width+baseX+x]
			cost += absInt(actual - predicted)
		}
	}
	return cost
}

func (s *IntraModeSelector) modePenaltyUnits(mode IntraMode) int {
	switch mode {
	case ModeDC:
		return 0
	case ModeHorizontal, ModeVertical:
		return 1
	case ModeDiagonalDownRight:
		return 3
	case ModeDiagonalDownLeft:
		return 4
	default:
		return int(mode)
	}
}

func roundDivision(sum, count int) int {
	if sum >= 0 {
		return (sum + count/2) / count
	}
	return -((-sum + count/2) / count)
}

func absInt(value int) int {
	if value < 0 {
		return -value
	}
	return value
}

// RunFrame decides every remaining coded block within the frame budget.
func (s *IntraModeSelector) RunFrame() (FrameReport, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !s.loaded {
		return FrameReport{}, ErrNoFrame
	}

	report := FrameReport{}
	for {
		decision, err := s.nextBlockLocked()
		if errors.Is(err, ErrFrameComplete) {
			break
		}
		if err != nil {
			return report, err
		}
		report.Blocks++
		if decision.BudgetSkipped {
			report.BudgetSkipped++
		} else {
			report.Decided++
		}
	}
	report.Completed = s.cursor >= s.cols*s.rows
	return report, nil
}

// Decision returns the stored decision of one block.
func (s *IntraModeSelector) Decision(blockX, blockY int) (BlockDecision, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.loaded || blockX < 0 || blockX >= s.cols || blockY < 0 || blockY >= s.rows {
		return BlockDecision{}, false
	}
	decision, ok := s.index[blockY*s.cols+blockX]
	return decision, ok
}

// Decisions returns all stored decisions in decision order.
func (s *IntraModeSelector) Decisions() []BlockDecision {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]BlockDecision(nil), s.decisions...)
}

// Stats reports loaded frames, coded blocks, decided blocks and budget skips.
func (s *IntraModeSelector) Stats() SelectorStats {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stats
}

const (
	snapshotVersion = 1
	snapshotPrefix  = "IMSNAP1\n"
)

type snapshotState struct {
	Version   int                 `json:"version"`
	Config    IntraSelectorConfig `json:"config"`
	Loaded    bool                `json:"loaded"`
	Width     int                 `json:"width"`
	Height    int                 `json:"height"`
	Pixels    []int               `json:"pixels"`
	Coded     []bool              `json:"coded"`
	Cursor    int                 `json:"cursor"`
	Decisions []BlockDecision     `json:"decisions"`
	Analyzed  int                 `json:"analyzed"`
	Skipped   int                 `json:"skipped"`
	Stats     SelectorStats       `json:"stats"`
}

// Snapshot exports the frame, mask, cursor and decided modes.
func (s *IntraModeSelector) Snapshot() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	state := snapshotState{
		Version:   snapshotVersion,
		Config:    s.cfg,
		Loaded:    s.loaded,
		Width:     s.width,
		Height:    s.height,
		Pixels:    append([]int(nil), s.pixels...),
		Coded:     append([]bool(nil), s.coded...),
		Cursor:    s.cursor,
		Decisions: append([]BlockDecision(nil), s.decisions...),
		Analyzed:  s.analyzed,
		Skipped:   s.skipped,
		Stats:     s.stats,
	}
	body, err := json.Marshal(state)
	if err != nil {
		return nil, err
	}
	digest := sha256.Sum256(body)
	result := make([]byte, 0, len(snapshotPrefix)+len(digest)+len(body))
	result = append(result, snapshotPrefix...)
	result = append(result, digest[:]...)
	result = append(result, body...)
	return result, nil
}

// Restore replaces the whole selector state from a snapshot.
func (s *IntraModeSelector) Restore(data []byte) error {
	prefixLength := len(snapshotPrefix)
	digestLength := sha256.Size
	if len(data) < prefixLength+digestLength || !bytes.HasPrefix(data, []byte(snapshotPrefix)) {
		return ErrBadSnapshot
	}
	body := data[prefixLength+digestLength:]
	digest := sha256.Sum256(body)
	if !bytes.Equal(data[prefixLength:prefixLength+digestLength], digest[:]) {
		return ErrBadSnapshot
	}

	var state snapshotState
	if err := json.Unmarshal(body, &state); err != nil {
		return ErrBadSnapshot
	}
	if state.Version != snapshotVersion || !validSnapshot(&state) {
		return ErrBadSnapshot
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.cfg = state.Config
	s.loaded = state.Loaded
	s.width = state.Width
	s.height = state.Height
	s.pixels = append([]int(nil), state.Pixels...)
	s.coded = append([]bool(nil), state.Coded...)
	s.cursor = state.Cursor
	s.decisions = append([]BlockDecision(nil), state.Decisions...)
	s.analyzed = state.Analyzed
	s.skipped = state.Skipped
	s.stats = state.Stats
	s.index = make(map[int]BlockDecision, len(s.decisions))
	if s.loaded {
		s.cols = s.width / s.cfg.BlockSize
		s.rows = s.height / s.cfg.BlockSize
		for _, decision := range s.decisions {
			s.index[decision.BlockY*s.cols+decision.BlockX] = decision
		}
	} else {
		s.cols = 0
		s.rows = 0
	}
	return nil
}

func validSnapshot(state *snapshotState) bool {
	if state.Config.BlockSize <= 0 {
		return false
	}
	if state.Stats.Frames < 0 || state.Stats.Blocks < 0 || state.Stats.Decided < 0 || state.Stats.BudgetSkipped < 0 {
		return false
	}
	if state.Analyzed < 0 || state.Skipped < 0 || state.Analyzed+state.Skipped != len(state.Decisions) {
		return false
	}

	if !state.Loaded {
		return state.Width == 0 && state.Height == 0 &&
			len(state.Pixels) == 0 && len(state.Coded) == 0 && state.Cursor == 0 &&
			len(state.Decisions) == 0 && state.Analyzed == 0 && state.Skipped == 0 &&
			state.Stats == (SelectorStats{})
	}
	if state.Width <= 0 || state.Height <= 0 ||
		state.Width%state.Config.BlockSize != 0 || state.Height%state.Config.BlockSize != 0 {
		return false
	}
	maxInt := int(^uint(0) >> 1)
	if state.Width > maxInt/state.Height || len(state.Pixels) != state.Width*state.Height {
		return false
	}

	cols := state.Width / state.Config.BlockSize
	rows := state.Height / state.Config.BlockSize
	if cols > maxInt/rows {
		return false
	}
	blockCount := cols * rows
	if len(state.Coded) != blockCount || state.Cursor < 0 || state.Cursor > blockCount {
		return false
	}
	if state.Stats.Frames < 1 || state.Stats.Blocks < blockCount ||
		state.Stats.Decided < state.Analyzed || state.Stats.BudgetSkipped < state.Skipped {
		return false
	}

	decisionIndex := 0
	for block := 0; block < state.Cursor; block++ {
		if !state.Coded[block] {
			continue
		}
		if decisionIndex >= len(state.Decisions) {
			return false
		}
		decision := state.Decisions[decisionIndex]
		blockX := block % cols
		blockY := block / cols
		if decision.BlockX != blockX || decision.BlockY != blockY {
			return false
		}
		if decision.Mode < ModeDC || decision.Mode > ModeDiagonalDownLeft || decision.Candidates < 1 || decision.Candidates > 5 {
			return false
		}
		if decision.BudgetSkipped && (decision.Mode != ModeDC || decision.Candidates != 1 || decision.Cost != 0) {
			return false
		}
		decisionIndex++
	}
	return decisionIndex == len(state.Decisions)
}
