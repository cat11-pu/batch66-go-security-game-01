package task

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/gob"
	"errors"
	"math"
	"strings"
)

// Errors reported while registering source cubes, planning roughness levels
// and integrating prefiltered radiance.
var (
	ErrInvalidCube      = errors.New("invalid source cube")
	ErrNoSource         = errors.New("no source cube registered")
	ErrInvalidPlan      = errors.New("invalid roughness plan")
	ErrInvalidRoughness = errors.New("roughness outside [0, 1] or out of order")
	ErrPlanLimit        = errors.New("level count above limit")
	ErrPlanNotFound     = errors.New("roughness level not planned")
	ErrInvalidDirection = errors.New("invalid sample direction")
	ErrBadSnapshot      = errors.New("malformed prefilter snapshot")
)

// Vec3 is one direction or radiance triple.
type Vec3 struct {
	X float64
	Y float64
	Z float64
}

// CubeFace is one face of the source environment cube.
type CubeFace struct {
	Index  int
	Size   int
	Pixels []Vec3
}

// SourceCube is a six face environment cube.
type SourceCube struct {
	ID    string
	Faces []CubeFace
}

// PrefilterConfig bounds level count, base sample count and the per-level
// sample budget.
type PrefilterConfig struct {
	MaxLevels       int
	SamplesPerLevel int
	LevelBudget     int
}

// RoughnessPlan is one roughness level and its sample allowance.
type RoughnessPlan struct {
	Index     int
	Roughness float64
	Samples   int
	Done      int
}

// PrefilterSample is one integrated output direction.
type PrefilterSample struct {
	Index   int
	Dir     Vec3
	Color   Vec3
	Samples int
}

// PrefilterStats reports planned levels, stored directions, consumed samples
// and the source cube generation.
type PrefilterStats struct {
	Plans      int
	Directions int
	Samples    int
	Generation int
}

type resultCell struct {
	valid   bool
	dir     Vec3
	color   Vec3
	samples int
}

type levelState struct {
	plan        RoughnessPlan
	cells       []resultCell
	samplesUsed int
}

// IblPrefilterIntegrator owns the source cube, roughness level plans and the
// integrated per-level result tables.
type IblPrefilterIntegrator struct {
	cfg        PrefilterConfig
	source     SourceCube
	hasSource  bool
	generation int
	levels     []levelState
}

// NewIblPrefilterIntegrator builds an empty integrator with the given limits.
func NewIblPrefilterIntegrator(cfg PrefilterConfig) *IblPrefilterIntegrator {
	return &IblPrefilterIntegrator{cfg: cfg}
}

// Config returns the limits the integrator was built with.
func (i *IblPrefilterIntegrator) Config() PrefilterConfig {
	return i.cfg
}

// SetSourceCube validates and installs a six face source cube, returning its
// generation.
func (i *IblPrefilterIntegrator) SetSourceCube(cube SourceCube) (int, error) {
	clean, err := validatedCube(cube)
	if err != nil {
		return 0, err
	}
	i.source = clean
	i.hasSource = true
	i.generation++
	i.levels = nil
	return i.generation, nil
}

// PlanRoughness commits one strictly ordered roughness table.
func (i *IblPrefilterIntegrator) PlanRoughness(roughness []float64) ([]RoughnessPlan, error) {
	if !i.hasSource {
		return nil, ErrNoSource
	}
	if len(roughness) == 0 {
		return nil, ErrInvalidPlan
	}
	if i.cfg.MaxLevels <= 0 || len(roughness) > i.cfg.MaxLevels {
		return nil, ErrPlanLimit
	}

	prev := 0.0
	for level, r := range roughness {
		if math.IsNaN(r) || math.IsInf(r, 0) || r < 0 || r > 1 {
			return nil, ErrInvalidRoughness
		}
		if level > 0 && r < prev {
			return nil, ErrInvalidPlan
		}
		prev = r
	}

	samples := i.sampleTable(roughness)
	total := i.totalTexels()
	levels := make([]levelState, len(roughness))
	for level, r := range roughness {
		levels[level] = levelState{
			plan: RoughnessPlan{
				Index:     level,
				Roughness: r,
				Samples:   samples[level],
			},
			cells: make([]resultCell, total),
		}
	}
	i.levels = levels
	return i.planCopies(), nil
}

// Plans returns the current level plans.
func (i *IblPrefilterIntegrator) Plans() []RoughnessPlan {
	return i.planCopies()
}

// PlanCount returns the number of planned levels.
func (i *IblPrefilterIntegrator) PlanCount() int {
	return len(i.levels)
}

// SetRoughness changes one planned level while keeping the table ordered.
func (i *IblPrefilterIntegrator) SetRoughness(index int, roughness float64) error {
	if !i.hasSource {
		return ErrNoSource
	}
	if index < 0 || index >= len(i.levels) {
		return ErrPlanNotFound
	}
	if math.IsNaN(roughness) || math.IsInf(roughness, 0) || roughness < 0 || roughness > 1 {
		return ErrInvalidRoughness
	}
	if index > 0 && roughness < i.levels[index-1].plan.Roughness {
		return ErrInvalidPlan
	}
	if index+1 < len(i.levels) && roughness > i.levels[index+1].plan.Roughness {
		return ErrInvalidPlan
	}

	oldRoughness := i.levels[index].plan.Roughness
	if oldRoughness == roughness {
		return nil
	}

	roughnessTable := make([]float64, len(i.levels))
	for level := range i.levels {
		roughnessTable[level] = i.levels[level].plan.Roughness
	}
	roughnessTable[index] = roughness
	samples := i.sampleTable(roughnessTable)

	for level := range i.levels {
		changed := level == index || i.levels[level].plan.Samples != samples[level]
		i.levels[level].plan.Roughness = roughnessTable[level]
		i.levels[level].plan.Samples = samples[level]
		if changed {
			i.levels[level].cells = make([]resultCell, len(i.levels[level].cells))
			i.levels[level].plan.Done = 0
			i.levels[level].samplesUsed = 0
		}
	}
	return nil
}

// FaceDirection returns the normalised output direction of one cube texel.
func (i *IblPrefilterIntegrator) FaceDirection(face, x, y int) (Vec3, error) {
	if !i.hasSource {
		return Vec3{}, ErrNoSource
	}
	if face < 0 || face >= 6 {
		return Vec3{}, ErrInvalidDirection
	}
	size := i.source.Faces[face].Size
	if x < 0 || x >= size || y < 0 || y >= size {
		return Vec3{}, ErrInvalidDirection
	}
	u := 2*(float64(x)+0.5)/float64(size) - 1
	v := 2*(float64(y)+0.5)/float64(size) - 1
	dir, ok := normalised(vecFace(face, u, v))
	if !ok {
		return Vec3{}, ErrInvalidDirection
	}
	return dir, nil
}

// Integrate prefiltered radiance for one direction at one level.
func (i *IblPrefilterIntegrator) Integrate(index int, dir Vec3) (PrefilterSample, error) {
	if !i.hasSource {
		return PrefilterSample{}, ErrNoSource
	}
	if index < 0 || index >= len(i.levels) {
		return PrefilterSample{}, ErrPlanNotFound
	}
	unit, ok := normalised(dir)
	if !ok {
		return PrefilterSample{}, ErrInvalidDirection
	}

	level := &i.levels[index]
	face, x, y, located := i.locateTexel(unit)
	var canonical Vec3
	if located {
		canonical, _ = i.FaceDirection(face, x, y)
	}
	cell := (*resultCell)(nil)
	if located {
		cell = &level.cells[cellIndex(i, face, x, y)]
		if cell.valid {
			if sameDirection(cell.dir, unit) {
				return PrefilterSample{Index: index, Dir: cell.dir, Color: cell.color, Samples: cell.samples}, nil
			}
			if sameDirection(canonical, unit) {
				color, samples := i.integrateLevel(*level, unit)
				level.samplesUsed += samples - cell.samples
				*cell = resultCell{valid: true, dir: canonical, color: color, samples: samples}
				return PrefilterSample{Index: index, Dir: canonical, Color: color, Samples: samples}, nil
			}
			color, samples := i.integrateLevel(*level, unit)
			return PrefilterSample{Index: index, Dir: unit, Color: color, Samples: samples}, nil
		}
	}

	color, samples := i.integrateLevel(*level, unit)
	if located {
		*cell = resultCell{valid: true, dir: unit, color: color, samples: samples}
		level.samplesUsed += samples
		level.plan.Done++
	}
	return PrefilterSample{Index: index, Dir: unit, Color: color, Samples: samples}, nil
}

// IntegrateAll integrates every source texel direction of one level.
func (i *IblPrefilterIntegrator) IntegrateAll(index int) error {
	if !i.hasSource {
		return ErrNoSource
	}
	if index < 0 || index >= len(i.levels) {
		return ErrPlanNotFound
	}
	size := i.source.Faces[0].Size
	level := &i.levels[index]
	for face := 0; face < 6; face++ {
		for y := 0; y < size; y++ {
			for x := 0; x < size; x++ {
				dir, err := i.FaceDirection(face, x, y)
				if err != nil {
					return err
				}
				cell := &level.cells[cellIndex(i, face, x, y)]
				if cell.valid && sameDirection(cell.dir, dir) {
					continue
				}
				color, samples := i.integrateLevel(*level, dir)
				if cell.valid {
					level.samplesUsed += samples - cell.samples
					*cell = resultCell{valid: true, dir: dir, color: color, samples: samples}
					continue
				}
				*cell = resultCell{valid: true, dir: dir, color: color, samples: samples}
				level.samplesUsed += samples
				level.plan.Done++
			}
		}
	}
	return nil
}

// Result returns one stored level result.
func (i *IblPrefilterIntegrator) Result(index, face, x, y int) (Vec3, bool) {
	if index < 0 || index >= len(i.levels) {
		return Vec3{}, false
	}
	if face < 0 || face >= 6 || !i.hasSource {
		return Vec3{}, false
	}
	size := levelCellWidth(i, face)
	if x < 0 || x >= size || y < 0 || y >= size {
		return Vec3{}, false
	}
	cell := i.levels[index].cells[cellIndex(i, face, x, y)]
	if !cell.valid {
		return Vec3{}, false
	}
	return cell.color, true
}

// SamplesUsed returns the samples consumed by one level so far.
func (i *IblPrefilterIntegrator) SamplesUsed(index int) int {
	if index < 0 || index >= len(i.levels) {
		return 0
	}
	return i.levels[index].samplesUsed
}

// Reset clears level plans and results but keeps the source cube.
func (i *IblPrefilterIntegrator) Reset() error {
	i.levels = nil
	return nil
}

const snapshotMagic = "IBLPRF1"

type cellSnapshot struct {
	Valid   bool
	Dir     Vec3
	Color   Vec3
	Samples int
}

type levelSnapshot struct {
	Plan        RoughnessPlan
	SamplesUsed int
	Cells       []cellSnapshot
}

type snapshotEnvelope struct {
	Version    int
	Config     PrefilterConfig
	HasSource  bool
	Source     SourceCube
	Generation int
	Levels     []levelSnapshot
}

// Snapshot exports the source cube, plans, results and counters.
func (i *IblPrefilterIntegrator) Snapshot() ([]byte, error) {
	envelope := snapshotEnvelope{
		Version:    1,
		Config:     i.cfg,
		HasSource:  i.hasSource,
		Generation: i.generation,
	}
	if i.hasSource {
		envelope.Source = cloneCube(i.source)
	}
	envelope.Levels = make([]levelSnapshot, len(i.levels))
	for level, state := range i.levels {
		cells := make([]cellSnapshot, len(state.cells))
		for idx, cell := range state.cells {
			cells[idx] = cellSnapshot{
				Valid:   cell.valid,
				Dir:     cell.dir,
				Color:   cell.color,
				Samples: cell.samples,
			}
		}
		envelope.Levels[level] = levelSnapshot{
			Plan:        state.plan,
			SamplesUsed: state.samplesUsed,
			Cells:       cells,
		}
	}

	var body bytes.Buffer
	if err := gob.NewEncoder(&body).Encode(envelope); err != nil {
		return nil, err
	}
	payload := body.Bytes()
	out := make([]byte, len(snapshotMagic)+4+len(payload)+sha256.Size)
	copy(out, snapshotMagic)
	binary.BigEndian.PutUint32(out[len(snapshotMagic):], uint32(len(payload)))
	copy(out[len(snapshotMagic)+4:], payload)
	digest := sha256.Sum256(out[:len(out)-sha256.Size])
	copy(out[len(out)-sha256.Size:], digest[:])
	return out, nil
}

// Restore replaces the whole integrator state from a snapshot.
func (i *IblPrefilterIntegrator) Restore(data []byte) error {
	if len(data) < len(snapshotMagic)+4+sha256.Size {
		return ErrBadSnapshot
	}
	if string(data[:len(snapshotMagic)]) != snapshotMagic {
		return ErrBadSnapshot
	}
	payloadLen := int(binary.BigEndian.Uint32(data[len(snapshotMagic) : len(snapshotMagic)+4]))
	expected := len(snapshotMagic) + 4 + payloadLen + sha256.Size
	if payloadLen < 0 || expected != len(data) {
		return ErrBadSnapshot
	}
	bodyEnd := len(snapshotMagic) + 4 + payloadLen
	digest := sha256.Sum256(data[:bodyEnd])
	if !bytes.Equal(digest[:], data[bodyEnd:]) {
		return ErrBadSnapshot
	}

	var envelope snapshotEnvelope
	if err := gob.NewDecoder(bytes.NewReader(data[len(snapshotMagic)+4 : bodyEnd])).Decode(&envelope); err != nil {
		return ErrBadSnapshot
	}
	if envelope.Version != 1 {
		return ErrBadSnapshot
	}

	clean := SourceCube{}
	total := 0
	if envelope.HasSource {
		var err error
		clean, err = validatedCube(envelope.Source)
		if err != nil {
			return ErrBadSnapshot
		}
		total = 6 * clean.Faces[0].Size * clean.Faces[0].Size
	} else if len(envelope.Levels) != 0 {
		return ErrBadSnapshot
	}

	if len(envelope.Levels) > 0 {
		if envelope.Config.MaxLevels <= 0 || len(envelope.Levels) > envelope.Config.MaxLevels {
			return ErrBadSnapshot
		}
	}
	prevRoughness := 0.0
	levels := make([]levelState, len(envelope.Levels))
	for level, snapshot := range envelope.Levels {
		if snapshot.Plan.Index != level {
			return ErrBadSnapshot
		}
		if math.IsNaN(snapshot.Plan.Roughness) || math.IsInf(snapshot.Plan.Roughness, 0) ||
			snapshot.Plan.Roughness < 0 || snapshot.Plan.Roughness > 1 {
			return ErrBadSnapshot
		}
		if level > 0 && snapshot.Plan.Roughness < prevRoughness {
			return ErrBadSnapshot
		}
		prevRoughness = snapshot.Plan.Roughness
		if snapshot.Plan.Samples < 1 || snapshot.Plan.Done < 0 || snapshot.Plan.Done > total {
			return ErrBadSnapshot
		}
		if snapshot.SamplesUsed < 0 {
			return ErrBadSnapshot
		}
		if len(snapshot.Cells) != total {
			return ErrBadSnapshot
		}
		cells := make([]resultCell, total)
		written := 0
		sumSamples := 0
		for idx, cell := range snapshot.Cells {
			if !cell.Valid {
				continue
			}
			if cell.Samples < 1 {
				return ErrBadSnapshot
			}
			if !finite(cell.Dir) || !finite(cell.Color) {
				return ErrBadSnapshot
			}
			cells[idx] = resultCell{valid: true, dir: cell.Dir, color: cell.Color, samples: cell.Samples}
			written++
			sumSamples += cell.Samples
		}
		if written != snapshot.Plan.Done || sumSamples != snapshot.SamplesUsed {
			return ErrBadSnapshot
		}
		levels[level] = levelState{
			plan:        snapshot.Plan,
			cells:       cells,
			samplesUsed: snapshot.SamplesUsed,
		}
	}

	i.cfg = envelope.Config
	i.source = clean
	i.hasSource = envelope.HasSource
	i.generation = envelope.Generation
	i.levels = levels
	return nil
}

// Stats reports planned levels, stored directions, samples and generation.
func (i *IblPrefilterIntegrator) Stats() PrefilterStats {
	stats := PrefilterStats{
		Plans:      len(i.levels),
		Generation: i.generation,
	}
	for _, state := range i.levels {
		stats.Directions += state.plan.Done
		stats.Samples += state.samplesUsed
	}
	return stats
}

func (i *IblPrefilterIntegrator) planCopies() []RoughnessPlan {
	if len(i.levels) == 0 {
		return nil
	}
	plans := make([]RoughnessPlan, len(i.levels))
	for level, state := range i.levels {
		plans[level] = state.plan
	}
	return plans
}

func (i *IblPrefilterIntegrator) totalTexels() int {
	if !i.hasSource {
		return 0
	}
	size := i.source.Faces[0].Size
	return 6 * size * size
}

func (i *IblPrefilterIntegrator) sampleTable(roughness []float64) []int {
	samples := make([]int, len(roughness))
	for level, r := range roughness {
		count := desiredSamples(i.cfg.SamplesPerLevel, r)
		if i.cfg.LevelBudget > 0 && count > i.cfg.LevelBudget {
			count = i.cfg.LevelBudget
		}
		if count < 1 {
			count = 1
		}
		if level > 0 && count > samples[level-1] {
			count = samples[level-1]
		}
		samples[level] = count
	}
	return samples
}

func desiredSamples(base int, roughness float64) int {
	if base <= 1 || roughness <= 0 {
		return 1
	}
	denom := 1.0 + 12.0*roughness*roughness
	value := float64(base) / denom
	count := int(math.Round(value))
	if count < 1 {
		return 1
	}
	return count
}

func cellIndex(i *IblPrefilterIntegrator, face, x, y int) int {
	size := levelCellWidth(i, face)
	return face*size*size + y*size + x
}

func levelCellWidth(i *IblPrefilterIntegrator, face int) int {
	if !i.hasSource || face < 0 || face >= 6 {
		return 0
	}
	return i.source.Faces[face].Size
}

func validatedCube(cube SourceCube) (SourceCube, error) {
	if strings.TrimSpace(cube.ID) == "" {
		return SourceCube{}, ErrInvalidCube
	}
	if len(cube.Faces) != 6 {
		return SourceCube{}, ErrInvalidCube
	}
	seen := [6]bool{}
	size := cube.Faces[0].Size
	if size <= 0 {
		return SourceCube{}, ErrInvalidCube
	}
	for _, face := range cube.Faces {
		if face.Index < 0 || face.Index >= 6 || seen[face.Index] {
			return SourceCube{}, ErrInvalidCube
		}
		if face.Size != size {
			return SourceCube{}, ErrInvalidCube
		}
		if face.Size > math.MaxInt/face.Size || len(face.Pixels) != face.Size*face.Size {
			return SourceCube{}, ErrInvalidCube
		}
		if face.Size*face.Size > math.MaxInt/6 {
			return SourceCube{}, ErrInvalidCube
		}
		seen[face.Index] = true
	}
	for _, ok := range seen {
		if !ok {
			return SourceCube{}, ErrInvalidCube
		}
	}

	clean := SourceCube{ID: cube.ID, Faces: make([]CubeFace, 6)}
	for _, face := range cube.Faces {
		pixels := make([]Vec3, len(face.Pixels))
		copy(pixels, face.Pixels)
		clean.Faces[face.Index] = CubeFace{Index: face.Index, Size: face.Size, Pixels: pixels}
	}
	return clean, nil
}

func cloneCube(cube SourceCube) SourceCube {
	clean := SourceCube{ID: cube.ID, Faces: make([]CubeFace, len(cube.Faces))}
	for idx, face := range cube.Faces {
		pixels := make([]Vec3, len(face.Pixels))
		copy(pixels, face.Pixels)
		clean.Faces[idx] = CubeFace{Index: face.Index, Size: face.Size, Pixels: pixels}
	}
	return clean
}

func (i *IblPrefilterIntegrator) integrateLevel(state levelState, dir Vec3) (Vec3, int) {
	count := state.plan.Samples
	if count < 1 {
		count = 1
	}
	if i.cfg.LevelBudget > 0 && count > i.cfg.LevelBudget {
		count = i.cfg.LevelBudget
	}
	if i.cfg.LevelBudget > 0 && count < 1 {
		count = 1
	}

	if state.plan.Roughness <= 0 {
		color := Vec3{}
		if dir.Y >= 0 {
			color = i.sampleCube(dir)
		}
		maxChannel := maxComponent(color)
		return clampColor(color, maxChannel), 1
	}

	var sum Vec3
	maxChannel := 0.0
	for sample := 1; sample <= count; sample++ {
		u1 := radicalInverse(sample, 2)
		u2 := radicalInverse(sample, 3)
		sampled, ok := ggxDirection(dir, state.plan.Roughness, u1, u2)
		if !ok || sampled.Y < 0 {
			continue
		}
		color := i.sampleCube(sampled)
		sum.X += color.X
		sum.Y += color.Y
		sum.Z += color.Z
		if component := maxComponent(color); component > maxChannel {
			maxChannel = component
		}
	}
	result := Vec3{X: sum.X / float64(count), Y: sum.Y / float64(count), Z: sum.Z / float64(count)}
	return clampColor(result, maxChannel), count
}

func clampColor(color Vec3, maxChannel float64) Vec3 {
	if maxChannel < 0 || math.IsNaN(maxChannel) || math.IsInf(maxChannel, 0) {
		maxChannel = 0
	}
	clamp := func(value float64) float64 {
		if math.IsNaN(value) || value < 0 {
			return 0
		}
		if value > maxChannel {
			return maxChannel
		}
		return value
	}
	return Vec3{X: clamp(color.X), Y: clamp(color.Y), Z: clamp(color.Z)}
}

func maxComponent(v Vec3) float64 {
	max := v.X
	if v.Y > max {
		max = v.Y
	}
	if v.Z > max {
		max = v.Z
	}
	return max
}

func finite(v Vec3) bool {
	return !math.IsNaN(v.X) && !math.IsInf(v.X, 0) &&
		!math.IsNaN(v.Y) && !math.IsInf(v.Y, 0) &&
		!math.IsNaN(v.Z) && !math.IsInf(v.Z, 0)
}

const seamThreshold = 0.85

func (i *IblPrefilterIntegrator) sampleCube(dir Vec3) Vec3 {
	unit, ok := normalised(dir)
	if !ok {
		return Vec3{}
	}
	ax, ay, az := math.Abs(unit.X), math.Abs(unit.Y), math.Abs(unit.Z)
	maxAbs := math.Max(ax, math.Max(ay, az))
	if maxAbs <= 0 {
		return Vec3{}
	}

	var sum Vec3
	weightSum := 0.0
	for face := 0; face < 6; face++ {
		axis := face / 2
		positive := face%2 == 0
		component := unit.X
		if axis == 1 {
			component = unit.Y
		} else if axis == 2 {
			component = unit.Z
		}
		if positive && component <= 0 {
			continue
		}
		if !positive && component >= 0 {
			continue
		}
		ratio := math.Abs(component) / maxAbs
		if ratio < seamThreshold {
			continue
		}
		taper := 1.0
		if ratio < 1 {
			taper = (ratio - seamThreshold) / (1 - seamThreshold)
		}
		distance := math.Sqrt(math.Max(0, 2-2*math.Abs(component)))
		if distance < 1e-12 {
			distance = 1e-12
		}
		weight := taper / distance
		color := i.sampleFace(face, unit)
		sum.X += color.X * weight
		sum.Y += color.Y * weight
		sum.Z += color.Z * weight
		weightSum += weight
	}
	if weightSum <= 0 {
		return Vec3{}
	}
	return Vec3{X: sum.X / weightSum, Y: sum.Y / weightSum, Z: sum.Z / weightSum}
}

func (i *IblPrefilterIntegrator) sampleFace(face int, dir Vec3) Vec3 {
	faceData := i.source.Faces[face]
	size := faceData.Size
	if size <= 0 {
		return Vec3{}
	}
	var u, v float64
	switch face {
	case 0:
		denom := math.Abs(dir.X)
		u = -dir.Z / denom
		v = -dir.Y / denom
	case 1:
		denom := math.Abs(dir.X)
		u = dir.Z / denom
		v = -dir.Y / denom
	case 2:
		denom := math.Abs(dir.Y)
		u = dir.X / denom
		v = dir.Z / denom
	case 3:
		denom := math.Abs(dir.Y)
		u = dir.X / denom
		v = -dir.Z / denom
	case 4:
		denom := math.Abs(dir.Z)
		u = dir.X / denom
		v = -dir.Y / denom
	case 5:
		denom := math.Abs(dir.Z)
		u = -dir.X / denom
		v = -dir.Y / denom
	default:
		return Vec3{}
	}
	if math.IsNaN(u) || math.IsNaN(v) || math.IsInf(u, 0) || math.IsInf(v, 0) {
		return Vec3{}
	}
	u = math.Max(-1, math.Min(1, u))
	v = math.Max(-1, math.Min(1, v))
	x := int(math.Floor((u + 1) * 0.5 * float64(size)))
	y := int(math.Floor((v + 1) * 0.5 * float64(size)))
	if x < 0 {
		x = 0
	} else if x >= size {
		x = size - 1
	}
	if y < 0 {
		y = 0
	} else if y >= size {
		y = size - 1
	}
	if y*size+x < 0 || y*size+x >= len(faceData.Pixels) {
		return Vec3{}
	}
	return faceData.Pixels[y*size+x]
}

func (i *IblPrefilterIntegrator) locateTexel(dir Vec3) (int, int, int, bool) {
	if !i.hasSource {
		return 0, 0, 0, false
	}
	ax, ay, az := math.Abs(dir.X), math.Abs(dir.Y), math.Abs(dir.Z)
	axis := 0
	maxAbs := ax
	negative := dir.X < 0
	if ay > maxAbs {
		axis = 1
		maxAbs = ay
		negative = dir.Y < 0
	}
	if az > maxAbs {
		axis = 2
		negative = dir.Z < 0
	}
	face := axis * 2
	if negative {
		face++
	}
	if maxAbs <= 0 {
		return 0, 0, 0, false
	}
	var u, v float64
	switch face {
	case 0:
		u = -dir.Z / ax
		v = -dir.Y / ax
	case 1:
		u = dir.Z / ax
		v = -dir.Y / ax
	case 2:
		u = dir.X / ay
		v = dir.Z / ay
	case 3:
		u = dir.X / ay
		v = -dir.Z / ay
	case 4:
		u = dir.X / az
		v = -dir.Y / az
	case 5:
		u = -dir.X / az
		v = -dir.Y / az
	default:
		return 0, 0, 0, false
	}
	size := i.source.Faces[face].Size
	x := int(math.Floor((u + 1) * 0.5 * float64(size)))
	y := int(math.Floor((v + 1) * 0.5 * float64(size)))
	if x < 0 {
		x = 0
	} else if x >= size {
		x = size - 1
	}
	if y < 0 {
		y = 0
	} else if y >= size {
		y = size - 1
	}
	return face, x, y, true
}

func ggxDirection(normal Vec3, roughness, u1, u2 float64) (Vec3, bool) {
	alpha := roughness * roughness
	alpha2 := alpha * alpha
	cosTheta := math.Sqrt((1 - u1) / (1 + (alpha2-1)*u1))
	sinTheta := math.Sqrt(math.Max(0, 1-cosTheta*cosTheta))
	phi := 2 * math.Pi * u2

	up := Vec3{X: 0, Y: 1, Z: 0}
	if math.Abs(normal.Y) > 0.999 {
		up = Vec3{X: 1, Y: 0, Z: 0}
	}
	tangent, ok := normalised(crossVectors(up, normal))
	if !ok {
		return Vec3{}, false
	}
	bitangent := crossVectors(normal, tangent)
	half := Vec3{
		X: tangent.X*sinTheta*math.Cos(phi) + bitangent.X*sinTheta*math.Sin(phi) + normal.X*cosTheta,
		Y: tangent.Y*sinTheta*math.Cos(phi) + bitangent.Y*sinTheta*math.Sin(phi) + normal.Y*cosTheta,
		Z: tangent.Z*sinTheta*math.Cos(phi) + bitangent.Z*sinTheta*math.Sin(phi) + normal.Z*cosTheta,
	}
	half, ok = normalised(half)
	if !ok {
		return Vec3{}, false
	}
	dotNH := dotVectors(normal, half)
	if dotNH <= 0 {
		return Vec3{}, false
	}
	sampled := Vec3{
		X: 2*dotNH*half.X - normal.X,
		Y: 2*dotNH*half.Y - normal.Y,
		Z: 2*dotNH*half.Z - normal.Z,
	}
	return normalised(sampled)
}

func vecFace(face int, u, v float64) Vec3 {
	switch face {
	case 0:
		return Vec3{X: 1, Y: -v, Z: -u}
	case 1:
		return Vec3{X: -1, Y: -v, Z: u}
	case 2:
		return Vec3{X: u, Y: 1, Z: v}
	case 3:
		return Vec3{X: u, Y: -1, Z: -v}
	case 4:
		return Vec3{X: u, Y: -v, Z: 1}
	case 5:
		return Vec3{X: -u, Y: -v, Z: -1}
	default:
		return Vec3{}
	}
}

func normalised(v Vec3) (Vec3, bool) {
	if !finite(v) {
		return Vec3{}, false
	}
	lengthSquared := v.X*v.X + v.Y*v.Y + v.Z*v.Z
	if lengthSquared <= 0 || math.IsInf(lengthSquared, 0) || math.IsNaN(lengthSquared) {
		return Vec3{}, false
	}
	inv := 1 / math.Sqrt(lengthSquared)
	out := Vec3{X: v.X * inv, Y: v.Y * inv, Z: v.Z * inv}
	if !finite(out) {
		return Vec3{}, false
	}
	return out, true
}

func sameDirection(a, b Vec3) bool {
	return dotVectors(a, b) >= 1-1e-9
}

func dotVectors(a, b Vec3) float64 {
	return a.X*b.X + a.Y*b.Y + a.Z*b.Z
}

func crossVectors(a, b Vec3) Vec3 {
	return Vec3{
		X: a.Y*b.Z - a.Z*b.Y,
		Y: a.Z*b.X - a.X*b.Z,
		Z: a.X*b.Y - a.Y*b.X,
	}
}

func radicalInverse(index int, base int) float64 {
	value := 0.0
	factor := 1 / float64(base)
	for index > 0 {
		value += factor * float64(index%base)
		index /= base
		factor /= float64(base)
	}
	return value
}
