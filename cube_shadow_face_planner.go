package task

import (
	"bytes"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"math"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while building the cube face table and planning shadow
// samples.
var (
	ErrInvalidLight     = errors.New("invalid light pose")
	ErrNoLight          = errors.New("no light registered")
	ErrInvalidDirection = errors.New("invalid shadow direction")
	ErrResolutionLimit  = errors.New("face resolution outside limits")
	ErrInvalidFace      = errors.New("invalid cube face")
	ErrInvalidEdge      = errors.New("invalid face edge")
	ErrBadSnapshot      = errors.New("malformed shadow snapshot")
)

// Vec3 is one point or direction in light space.
type Vec3 struct {
	X float64
	Y float64
	Z float64
}

// LightPose is the point light position and its radius.
type LightPose struct {
	Pos    Vec3
	Radius float64
}

// ShadowConfig carries the initial face resolution, its hard cap, the seam
// band width and the per-point sample cap.
type ShadowConfig struct {
	Resolution      int
	MaxResolution   int
	SeamBand        float64
	SamplesPerPoint int
}

// FaceTableInfo describes the current cube face table.
type FaceTableInfo struct {
	Generation int
	Resolution int
	Light      LightPose
	Faces      int
}

// SamplePlan is one receiving point mapped to a cube face, with optional seam
// blending to a neighbour.
type SamplePlan struct {
	Face     int
	U        float64
	V        float64
	Seam     bool
	Neighbor int
	Blend    float64
	Samples  int
}

// ShadowStats reports the face table generation, planned points, seam hits
// and table invalidations.
type ShadowStats struct {
	Generation  int
	Planned     int
	SeamHits    int
	Invalidated int
}

const (
	// snapshotMagic prefixes every planner snapshot and identifies the
	// binary framing used by this implementation.
	snapshotMagic = "CSPLAN05"
	snapshotVer   = uint16(1)

	// hardMaxFaceResolution is the fallback ceiling when a config leaves
	// MaxResolution at its zero value.
	hardMaxFaceResolution = 4096
)

// cubeFaceGeom fixes the orientation of one cube face. Right is the world
// direction of increasing U and Up the direction of increasing V; Forward is
// the outward face normal. With this convention Right x Up equals Forward.
type cubeFaceGeom struct {
	right   Vec3
	up      Vec3
	forward Vec3
	axis    int
}

// cubeFaces is indexed by the spec face numbering:
// 0=+X, 1=-X, 2=+Y, 3=-Y, 4=+Z, 5=-Z.
var cubeFaces = [6]cubeFaceGeom{
	0: {right: Vec3{X: 0, Y: 0, Z: -1}, up: Vec3{X: 0, Y: 1, Z: 0}, forward: Vec3{X: 1, Y: 0, Z: 0}, axis: 0},
	1: {right: Vec3{X: 0, Y: 0, Z: 1}, up: Vec3{X: 0, Y: 1, Z: 0}, forward: Vec3{X: -1, Y: 0, Z: 0}, axis: 0},
	2: {right: Vec3{X: 1, Y: 0, Z: 0}, up: Vec3{X: 0, Y: 0, Z: -1}, forward: Vec3{X: 0, Y: 1, Z: 0}, axis: 1},
	3: {right: Vec3{X: 1, Y: 0, Z: 0}, up: Vec3{X: 0, Y: 0, Z: 1}, forward: Vec3{X: 0, Y: -1, Z: 0}, axis: 1},
	4: {right: Vec3{X: 1, Y: 0, Z: 0}, up: Vec3{X: 0, Y: 1, Z: 0}, forward: Vec3{X: 0, Y: 0, Z: 1}, axis: 2},
	5: {right: Vec3{X: -1, Y: 0, Z: 0}, up: Vec3{X: 0, Y: 1, Z: 0}, forward: Vec3{X: 0, Y: 0, Z: -1}, axis: 2},
}

// cubeNeighbors[face][edge] is the fixed neighbour table. Edge ids follow
// the order 0=U positive, 1=U negative, 2=V positive, 3=V negative.
var cubeNeighbors = [6][4]int{
	0: {5, 4, 2, 3},
	1: {4, 5, 2, 3},
	2: {0, 1, 5, 4},
	3: {0, 1, 4, 5},
	4: {0, 1, 2, 3},
	5: {1, 0, 2, 3},
}

// cubeFaceTable is the generation-scoped six-face table. The face geometry
// and neighbour links are static; the table records the generation and
// resolution a plan was produced under.
type cubeFaceTable struct {
	generation int
	resolution int
	light      LightPose
}

// CubeShadowFacePlanner owns the light pose, the cube face table generation
// and the per-frame receiving point cursor.
type CubeShadowFacePlanner struct {
	cfg ShadowConfig

	resolution int
	light      LightPose
	hasLight   bool
	table      *cubeFaceTable

	generation    int
	cursor        int
	planned       int
	seamHits      int
	invalidations int
}

// NewCubeShadowFacePlanner builds an empty planner with the given config.
func NewCubeShadowFacePlanner(cfg ShadowConfig) *CubeShadowFacePlanner {
	return &CubeShadowFacePlanner{
		cfg:        cfg,
		resolution: cfg.Resolution,
	}
}

// Config returns the config the planner was built with.
func (p *CubeShadowFacePlanner) Config() ShadowConfig {
	return p.cfg
}

// resolutionLimit returns the configured hard resolution cap, falling back
// to the package ceiling when the config leaves MaxResolution unset.
func (p *CubeShadowFacePlanner) resolutionLimit() int {
	if p.cfg.MaxResolution > 0 {
		return p.cfg.MaxResolution
	}
	return hardMaxFaceResolution
}

// sampleBudget returns the effective per-point sample cap; a non-positive
// config value is treated as the minimum budget of one main-face sample.
func (p *CubeShadowFacePlanner) sampleBudget() int {
	if p.cfg.SamplesPerPoint > 0 {
		return p.cfg.SamplesPerPoint
	}
	return 1
}

// SetLight validates the light pose and rebuilds the face table. A rejected
// pose leaves the previously registered table and counters untouched.
func (p *CubeShadowFacePlanner) SetLight(pose LightPose) (int, error) {
	if !(pose.Radius > 0) {
		return 0, ErrInvalidLight
	}
	p.light = pose
	p.hasLight = true
	p.generation++
	p.cursor = 0
	p.table = &cubeFaceTable{
		generation: p.generation,
		resolution: p.resolution,
		light:      pose,
	}
	return p.generation, nil
}

// SetResolution changes the face resolution and rebuilds the face table.
func (p *CubeShadowFacePlanner) SetResolution(resolution int) error {
	if p.table == nil || !p.hasLight {
		return ErrNoLight
	}
	if resolution < 1 || resolution > p.resolutionLimit() {
		return ErrResolutionLimit
	}
	if resolution == p.resolution {
		return nil
	}
	p.resolution = resolution
	p.generation++
	p.cursor = 0
	p.table = &cubeFaceTable{
		generation: p.generation,
		resolution: resolution,
		light:      p.light,
	}
	return nil
}

// FaceTable reports the current face table.
func (p *CubeShadowFacePlanner) FaceTable() (FaceTableInfo, bool) {
	if p.table == nil {
		return FaceTableInfo{}, false
	}
	return FaceTableInfo{
		Generation: p.table.generation,
		Resolution: p.table.resolution,
		Light:      p.table.light,
		Faces:      6,
	}, true
}

// Plan maps one direction from the light to a face, in-face coordinates and
// an optional seam blend.
func (p *CubeShadowFacePlanner) Plan(dir Vec3) (SamplePlan, error) {
	if p.table == nil || !p.hasLight {
		return SamplePlan{}, ErrNoLight
	}
	plan, err := p.buildPlan(dir)
	if err != nil {
		return SamplePlan{}, err
	}
	p.cursor++
	p.planned++
	if plan.Seam {
		p.seamHits++
	}
	return plan, nil
}

// PlanBatch plans several directions atomically and advances the cursor once
// per planned point. An invalid direction aborts the batch before any state
// is committed.
func (p *CubeShadowFacePlanner) PlanBatch(dirs []Vec3) ([]SamplePlan, error) {
	if p.table == nil || !p.hasLight {
		return nil, ErrNoLight
	}
	plans := make([]SamplePlan, 0, len(dirs))
	seamCount := 0
	for _, dir := range dirs {
		plan, err := p.buildPlan(dir)
		if err != nil {
			return nil, err
		}
		if plan.Seam {
			seamCount++
		}
		plans = append(plans, plan)
	}
	p.cursor += len(plans)
	p.planned += len(plans)
	p.seamHits += seamCount
	return plans, nil
}

// Neighbor returns the face sharing one edge of the given face.
func (p *CubeShadowFacePlanner) Neighbor(face, edge int) (int, error) {
	if face < 0 || face > 5 {
		return 0, ErrInvalidFace
	}
	if edge < 0 || edge > 3 {
		return 0, ErrInvalidEdge
	}
	return cubeNeighbors[face][edge], nil
}

// FaceBasis returns the right, up and forward axes of one cube face.
func (p *CubeShadowFacePlanner) FaceBasis(face int) (right, up, forward Vec3, err error) {
	if face < 0 || face > 5 {
		return Vec3{}, Vec3{}, Vec3{}, ErrInvalidFace
	}
	geom := cubeFaces[face]
	return geom.right, geom.up, geom.forward, nil
}

// Cursor returns how many receiving points have been planned in the current
// table generation.
func (p *CubeShadowFacePlanner) Cursor() int {
	return p.cursor
}

// Reset clears the face table and the cursor and returns the generation to
// zero. Cumulative stats are retained as planner-lifetime totals.
func (p *CubeShadowFacePlanner) Reset() error {
	p.table = nil
	p.hasLight = false
	p.light = LightPose{}
	p.generation = 0
	p.cursor = 0
	return nil
}

// Invalidate bumps the face table generation and resets the cursor.
func (p *CubeShadowFacePlanner) Invalidate() int {
	p.invalidations++
	p.generation++
	p.cursor = 0
	if p.hasLight {
		p.table = &cubeFaceTable{
			generation: p.generation,
			resolution: p.resolution,
			light:      p.light,
		}
	}
	return p.generation
}

// Snapshot exports the light pose, resolution, face table generation and
// cursor together with the cumulative counters. The framing is versioned and
// checksummed so truncated or foreign payloads are rejected as
// ErrBadSnapshot.
func (p *CubeShadowFacePlanner) Snapshot() ([]byte, error) {
	return encodeSnapshot(snapshotState{
		HasLight:      p.hasLight,
		LightPos:      p.light.Pos,
		LightRadius:   p.light.Radius,
		Resolution:    int64(p.resolution),
		Generation:    int64(p.generation),
		Cursor:        int64(p.cursor),
		Planned:       int64(p.planned),
		SeamHits:      int64(p.seamHits),
		Invalidations: int64(p.invalidations),
	}), nil
}

// Restore replaces the whole planner state from a snapshot. The payload is
// fully decoded and verified before any field is touched, so a malformed
// snapshot leaves the live table and cursor unchanged.
func (p *CubeShadowFacePlanner) Restore(data []byte) error {
	state, err := decodeSnapshot(data)
	if err != nil {
		return ErrBadSnapshot
	}
	if state.Generation < 0 || state.Cursor < 0 || state.Planned < 0 ||
		state.SeamHits < 0 || state.Invalidations < 0 {
		return ErrBadSnapshot
	}
	if state.HasLight && (!(state.LightRadius > 0) || state.Resolution < 1) {
		return ErrBadSnapshot
	}
	p.hasLight = state.HasLight
	p.light = LightPose{Pos: state.LightPos, Radius: state.LightRadius}
	p.resolution = int(state.Resolution)
	p.generation = int(state.Generation)
	p.cursor = int(state.Cursor)
	p.planned = int(state.Planned)
	p.seamHits = int(state.SeamHits)
	p.invalidations = int(state.Invalidations)
	if state.HasLight {
		p.table = &cubeFaceTable{
			generation: p.generation,
			resolution: p.resolution,
			light:      p.light,
		}
	} else {
		p.table = nil
	}
	return nil
}

// Stats reports generation, planned points, seam hits and invalidations.
func (p *CubeShadowFacePlanner) Stats() ShadowStats {
	return ShadowStats{
		Generation:  p.generation,
		Planned:     p.planned,
		SeamHits:    p.seamHits,
		Invalidated: p.invalidations,
	}
}

// mapDirection resolves a direction to its single primary face and its
// in-face U/V coordinates. Face selection takes the largest absolute
// component with the fixed X, Y, Z tie-break; coordinates are normalized by
// the dominant component and projected on the fixed face basis.
func mapDirection(dir Vec3) (face int, u float64, v float64, err error) {
	if !finiteVec3(dir) {
		return 0, 0, 0, ErrInvalidDirection
	}
	absX := math.Abs(dir.X)
	absY := math.Abs(dir.Y)
	absZ := math.Abs(dir.Z)
	if absX == 0 && absY == 0 && absZ == 0 {
		return 0, 0, 0, ErrInvalidDirection
	}
	axis := 0
	dominant := absX
	if absY > dominant {
		axis = 1
		dominant = absY
	}
	if absZ > dominant {
		axis = 2
		dominant = absZ
	}
	switch axis {
	case 0:
		if dir.X > 0 {
			face = 0
		} else {
			face = 1
		}
	case 1:
		if dir.Y > 0 {
			face = 2
		} else {
			face = 3
		}
	default:
		if dir.Z > 0 {
			face = 4
		} else {
			face = 5
		}
	}
	geom := cubeFaces[face]
	u = clampUnit(dotVec3(dir, geom.right) / dominant)
	v = clampUnit(dotVec3(dir, geom.up) / dominant)
	return face, u, v, nil
}

// seamCandidate picks the one neighbour edge reached by the in-face
// coordinates. A coordinate inside the band (inclusive of the inner boundary)
// activates a blend whose weight ramps from zero at the band boundary to one
// at the cube edge. Overlapping strips resolve to the smallest edge id in the
// fixed U+, U-, V+, V- order.
func seamCandidate(u, v, band float64) (edge int, blend float64, found bool) {
	if band <= 0 {
		return 0, 0, false
	}
	inner := 1 - band
	bestEdge := -1
	bestWeight := 0.0
	consider := func(edgeID int, coord float64) {
		var penetration float64
		switch edgeID {
		case 0, 2: // positive U / positive V side
			if coord < inner {
				return
			}
			penetration = coord - inner
		default: // negative U / negative V side
			if coord > -inner {
				return
			}
			penetration = -coord - inner
		}
		weight := clamp01(penetration / band)
		if bestEdge == -1 || edgeID < bestEdge {
			bestEdge = edgeID
			bestWeight = weight
		}
	}
	consider(0, u)
	consider(1, u)
	consider(2, v)
	consider(3, v)
	if bestEdge == -1 {
		return 0, 0, false
	}
	return bestEdge, bestWeight, true
}

// buildPlan is the pure planning step: it never mutates planner state, so
// PlanBatch can build every plan before committing the cursor and counters.
func (p *CubeShadowFacePlanner) buildPlan(dir Vec3) (SamplePlan, error) {
	face, u, v, err := mapDirection(dir)
	if err != nil {
		return SamplePlan{}, err
	}
	plan := SamplePlan{
		Face:    face,
		U:       u,
		V:       v,
		Samples: 1,
	}
	if edge, blend, seam := seamCandidate(u, v, p.cfg.SeamBand); seam {
		plan.Seam = true
		plan.Neighbor = cubeNeighbors[face][edge]
		plan.Blend = blend
		if p.sampleBudget() >= 2 {
			plan.Samples = 2
		}
	}
	return plan, nil
}

func dotVec3(a, b Vec3) float64 {
	return a.X*b.X + a.Y*b.Y + a.Z*b.Z
}

func finiteVec3(v Vec3) bool {
	return !math.IsNaN(v.X) && !math.IsNaN(v.Y) && !math.IsNaN(v.Z) &&
		!math.IsInf(v.X, 0) && !math.IsInf(v.Y, 0) && !math.IsInf(v.Z, 0)
}

func clampUnit(value float64) float64 {
	if value > 1 {
		return 1
	}
	if value < -1 {
		return -1
	}
	return value
}

func clamp01(value float64) float64 {
	if value >= 1 {
		return 1
	}
	if value <= 0 {
		return 0
	}
	return value
}

// snapshotState is the serialised planner state.
type snapshotState struct {
	HasLight      bool
	LightPos      Vec3
	LightRadius   float64
	Resolution    int64
	Generation    int64
	Cursor        int64
	Planned       int64
	SeamHits      int64
	Invalidations int64
}

func encodeSnapshot(state snapshotState) []byte {
	var buf bytes.Buffer
	buf.WriteString(snapshotMagic)
	_ = binary.Write(&buf, binary.LittleEndian, snapshotVer)
	_ = binary.Write(&buf, binary.LittleEndian, state.HasLight)
	writeFloat := func(value float64) { _ = binary.Write(&buf, binary.LittleEndian, value) }
	writeFloat(state.LightPos.X)
	writeFloat(state.LightPos.Y)
	writeFloat(state.LightPos.Z)
	writeFloat(state.LightRadius)
	writeInt64 := func(value int64) { _ = binary.Write(&buf, binary.LittleEndian, value) }
	writeInt64(state.Resolution)
	writeInt64(state.Generation)
	writeInt64(state.Cursor)
	writeInt64(state.Planned)
	writeInt64(state.SeamHits)
	writeInt64(state.Invalidations)
	checksum := crc32.ChecksumIEEE(buf.Bytes())
	var crcBytes [4]byte
	binary.LittleEndian.PutUint32(crcBytes[:], checksum)
	buf.Write(crcBytes[:])
	return buf.Bytes()
}

func decodeSnapshot(data []byte) (snapshotState, error) {
	var state snapshotState
	headerSize := len(snapshotMagic) + 2 + 4
	if len(data) < headerSize {
		return state, ErrBadSnapshot
	}
	if string(data[:len(snapshotMagic)]) != snapshotMagic {
		return state, ErrBadSnapshot
	}
	bodyEnd := len(data) - 4
	expectedCRC := binary.LittleEndian.Uint32(data[bodyEnd:])
	if crc32.ChecksumIEEE(data[:bodyEnd]) != expectedCRC {
		return state, ErrBadSnapshot
	}
	reader := bytes.NewReader(data[len(snapshotMagic):bodyEnd])
	var version uint16
	if err := binary.Read(reader, binary.LittleEndian, &version); err != nil || version != snapshotVer {
		return state, ErrBadSnapshot
	}
	if err := binary.Read(reader, binary.LittleEndian, &state.HasLight); err != nil {
		return state, ErrBadSnapshot
	}
	readFloat := func(dst *float64) error {
		return binary.Read(reader, binary.LittleEndian, dst)
	}
	if err := readFloat(&state.LightPos.X); err != nil {
		return state, ErrBadSnapshot
	}
	if err := readFloat(&state.LightPos.Y); err != nil {
		return state, ErrBadSnapshot
	}
	if err := readFloat(&state.LightPos.Z); err != nil {
		return state, ErrBadSnapshot
	}
	if err := readFloat(&state.LightRadius); err != nil {
		return state, ErrBadSnapshot
	}
	readInt64 := func(dst *int64) error {
		return binary.Read(reader, binary.LittleEndian, dst)
	}
	if err := readInt64(&state.Resolution); err != nil {
		return state, ErrBadSnapshot
	}
	if err := readInt64(&state.Generation); err != nil {
		return state, ErrBadSnapshot
	}
	if err := readInt64(&state.Cursor); err != nil {
		return state, ErrBadSnapshot
	}
	if err := readInt64(&state.Planned); err != nil {
		return state, ErrBadSnapshot
	}
	if err := readInt64(&state.SeamHits); err != nil {
		return state, ErrBadSnapshot
	}
	if err := readInt64(&state.Invalidations); err != nil {
		return state, ErrBadSnapshot
	}
	if reader.Len() != 0 {
		return state, ErrBadSnapshot
	}
	return state, nil
}
