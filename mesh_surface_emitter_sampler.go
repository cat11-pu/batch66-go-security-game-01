package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"math"
	"math/bits"
	"sort"
	"sync"
)

// Errors reported while binding meshes, setting the emit direction, beginning
// frames, sampling surfaces and exchanging snapshots.
var (
	ErrInvalidConfig    = errors.New("invalid emitter config")
	ErrInvalidMesh      = errors.New("invalid emitter mesh")
	ErrInvalidDirection = errors.New("invalid emit direction")
	ErrInvalidFrame     = errors.New("invalid emitter frame")
	ErrNoFrame          = errors.New("emitter frame not begun")
	ErrNoMesh           = errors.New("emitter mesh missing")
	ErrNoDirection      = errors.New("emit direction missing")
	ErrNoArea           = errors.New("mesh has no positive area")
	ErrBadSnapshot      = errors.New("malformed emitter snapshot")
)

const (
	snapshotMagic   = "GSB-MESH-EMITTER-SNAPSHOT-v1\n"
	snapshotVersion = 1

	randomBaryStream    uint64 = 1
	randomStratumOffset uint64 = 2
)

// EmitConfig carries the per-frame sample budget, per-sample redraw bound,
// maximum normal angle in degrees and deterministic seed.
type EmitConfig struct {
	MaxSamplesPerFrame  int
	MaxRetriesPerSample int
	MaxNormalAngle      float64
	Seed                uint64
}

// Vec3 is one position, direction or normal vector.
type Vec3 struct {
	X float64
	Y float64
	Z float64
}

// Triangle is one mesh triangle with its three vertex normals.
type Triangle struct {
	A  Vec3
	B  Vec3
	C  Vec3
	NA Vec3
	NB Vec3
	NC Vec3
}

// SurfaceSample is one emitted point on the mesh.
type SurfaceSample struct {
	FrameID  int
	Index    int
	Triangle int
	Bary     Vec3
	Position Vec3
	Normal   Vec3
}

// EmitStats reports begun frames, emitted samples, deferred samples, filtered
// triangles and redraw attempts.
type EmitStats struct {
	Frames   int
	Samples  int
	Deferred int
	Filtered int
	Retries  int
}

type pointKey struct {
	x uint64
	y uint64
	z uint64
}

// MeshSurfaceEmitterSampler owns the bound mesh, cumulative area table, emit
// direction, frame cursor and emitted samples.
type MeshSurfaceEmitterSampler struct {
	cfg EmitConfig
	mu  sync.Mutex

	mesh          []Triangle
	direction     Vec3
	haveDirection bool

	rawAreas   []float64
	weights    []float64
	cumulative []float64
	totalArea  float64
	generation int
	prepared   bool
	filtered   int
	fallback   bool

	begun        bool
	frameID      int
	pending      int
	emittedTotal uint64
	stats        EmitStats
	samples      []SurfaceSample
	seenPoints   map[pointKey]struct{}
}

type snapshotPayload struct {
	Version       int
	Config        EmitConfig
	Mesh          []Triangle
	Direction     Vec3
	HaveDirection bool

	RawAreas   []float64
	Weights    []float64
	Cumulative []float64
	TotalArea  float64
	Generation int
	Prepared   bool
	Filtered   int
	Fallback   bool

	Begun        bool
	FrameID      int
	Pending      int
	EmittedTotal uint64
	Stats        EmitStats
	Samples      []SurfaceSample
}

// NewMeshSurfaceEmitterSampler builds an empty sampler with the given limits.
func NewMeshSurfaceEmitterSampler(cfg EmitConfig) *MeshSurfaceEmitterSampler {
	return &MeshSurfaceEmitterSampler{
		cfg:        cfg,
		seenPoints: make(map[pointKey]struct{}),
	}
}

// Config returns the limits the sampler was built with.
func (s *MeshSurfaceEmitterSampler) Config() EmitConfig {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg
}

// SetMesh binds the triangle mesh used for surface sampling.
func (s *MeshSurfaceEmitterSampler) SetMesh(triangles []Triangle) error {
	if len(triangles) == 0 {
		return ErrInvalidMesh
	}
	for _, triangle := range triangles {
		if !finiteVec(triangle.A) || !finiteVec(triangle.B) || !finiteVec(triangle.C) ||
			!finiteVec(triangle.NA) || !finiteVec(triangle.NB) || !finiteVec(triangle.NC) {
			return ErrInvalidMesh
		}
	}

	mesh := append([]Triangle(nil), triangles...)

	s.mu.Lock()
	defer s.mu.Unlock()
	s.mesh = mesh
	s.buildAreaTable()
	return nil
}

// SetDirection sets and normalizes the emit direction.
func (s *MeshSurfaceEmitterSampler) SetDirection(dir Vec3) error {
	if !finiteVec(dir) {
		return ErrInvalidDirection
	}
	length := vecLength(dir)
	if length <= 0 || !finiteFloat(length) {
		return ErrInvalidDirection
	}
	dir = Vec3{X: dir.X / length, Y: dir.Y / length, Z: dir.Z / length}
	if !finiteVec(dir) || vecLength(dir) <= 0 {
		return ErrInvalidDirection
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.direction = dir
	s.haveDirection = true
	if len(s.mesh) > 0 {
		s.buildAreaTable()
	}
	return nil
}

// BeginFrame opens one frame with the requested number of samples.
func (s *MeshSurfaceEmitterSampler) BeginFrame(frameID, count int) error {
	if frameID < 0 || count < 0 {
		return ErrInvalidFrame
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if count > int(^uint(0)>>1)-s.pending {
		return ErrInvalidFrame
	}
	if !validConfig(s.cfg) {
		return ErrInvalidConfig
	}

	s.begun = true
	s.frameID = frameID
	s.pending += count
	s.stats.Frames++
	s.stats.Deferred = s.pending
	return nil
}

// Emit takes up to the per-frame sample budget and returns the samples.
func (s *MeshSurfaceEmitterSampler) Emit() ([]SurfaceSample, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !s.begun {
		return nil, ErrNoFrame
	}
	if len(s.mesh) == 0 {
		return nil, ErrNoMesh
	}
	if !s.haveDirection {
		return nil, ErrNoDirection
	}
	if !s.prepared || s.totalArea <= 0 {
		return nil, ErrNoArea
	}

	count := s.pending
	if count > s.cfg.MaxSamplesPerFrame {
		count = s.cfg.MaxSamplesPerFrame
	}
	out := make([]SurfaceSample, 0, count)
	for len(out) < count {
		sample := s.sampleOne(s.emittedTotal)
		out = append(out, sample)
		s.samples = append(s.samples, sample)
		s.emittedTotal++
		s.pending--
		s.stats.Samples++
	}
	s.stats.Deferred = s.pending
	return out, nil
}

// Pending returns how many requested samples are still waiting.
func (s *MeshSurfaceEmitterSampler) Pending() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.pending
}

// Stats reports frames, samples, deferred samples, filtered triangles and
// retries.
func (s *MeshSurfaceEmitterSampler) Stats() EmitStats {
	s.mu.Lock()
	defer s.mu.Unlock()
	stats := s.stats
	stats.Samples = len(s.samples)
	stats.Deferred = s.pending
	stats.Filtered = s.filtered
	return stats
}

// Snapshot exports config, mesh, direction, cumulative table, frame cursor and
// emitted samples.
func (s *MeshSurfaceEmitterSampler) Snapshot() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	stats := s.stats
	stats.Samples = len(s.samples)
	stats.Deferred = s.pending
	stats.Filtered = s.filtered
	payload := snapshotPayload{
		Version:       snapshotVersion,
		Config:        s.cfg,
		Mesh:          append([]Triangle(nil), s.mesh...),
		Direction:     s.direction,
		HaveDirection: s.haveDirection,
		RawAreas:      append([]float64(nil), s.rawAreas...),
		Weights:       append([]float64(nil), s.weights...),
		Cumulative:    append([]float64(nil), s.cumulative...),
		TotalArea:     s.totalArea,
		Generation:    s.generation,
		Prepared:      s.prepared,
		Filtered:      s.filtered,
		Fallback:      s.fallback,
		Begun:         s.begun,
		FrameID:       s.frameID,
		Pending:       s.pending,
		EmittedTotal:  s.emittedTotal,
		Stats:         stats,
		Samples:       append([]SurfaceSample(nil), s.samples...),
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	result := make([]byte, 0, len(snapshotMagic)+len(data))
	result = append(result, snapshotMagic...)
	result = append(result, data...)
	return result, nil
}

// Restore replaces the whole sampler state from a snapshot.
func (s *MeshSurfaceEmitterSampler) Restore(data []byte) error {
	if len(data) <= len(snapshotMagic) || !bytes.HasPrefix(data, []byte(snapshotMagic)) {
		return ErrBadSnapshot
	}

	var payload snapshotPayload
	if err := json.Unmarshal(data[len(snapshotMagic):], &payload); err != nil {
		return ErrBadSnapshot
	}
	if !validSnapshot(&payload) {
		return ErrBadSnapshot
	}

	seen := make(map[pointKey]struct{}, len(payload.Samples))
	for _, sample := range payload.Samples {
		seen[makePointKey(sample.Position)] = struct{}{}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.cfg = payload.Config
	s.mesh = append([]Triangle(nil), payload.Mesh...)
	s.direction = payload.Direction
	s.haveDirection = payload.HaveDirection
	s.rawAreas = append([]float64(nil), payload.RawAreas...)
	s.weights = append([]float64(nil), payload.Weights...)
	s.cumulative = append([]float64(nil), payload.Cumulative...)
	s.totalArea = payload.TotalArea
	s.generation = payload.Generation
	s.prepared = payload.Prepared
	s.filtered = payload.Filtered
	s.fallback = payload.Fallback
	s.begun = payload.Begun
	s.frameID = payload.FrameID
	s.pending = payload.Pending
	s.emittedTotal = payload.EmittedTotal
	s.stats = payload.Stats
	s.samples = append([]SurfaceSample(nil), payload.Samples...)
	s.seenPoints = seen
	return nil
}

// Reset drops the mesh, direction, frame and samples but keeps the config.
func (s *MeshSurfaceEmitterSampler) Reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.mesh = nil
	s.direction = Vec3{}
	s.haveDirection = false
	s.rawAreas = nil
	s.weights = nil
	s.cumulative = nil
	s.totalArea = 0
	s.generation = 0
	s.prepared = false
	s.filtered = 0
	s.fallback = false
	s.begun = false
	s.frameID = 0
	s.pending = 0
	s.emittedTotal = 0
	s.stats = EmitStats{}
	s.samples = nil
	s.seenPoints = make(map[pointKey]struct{})
}

func (s *MeshSurfaceEmitterSampler) buildAreaTable() {
	count := len(s.mesh)
	rawAreas := make([]float64, count)
	weights := make([]float64, count)
	cumulative := make([]float64, count+1)

	var rawTotal float64
	for i, triangle := range s.mesh {
		area := triangleArea(triangle)
		if !finiteFloat(area) || area < 0 {
			area = 0
		}
		rawAreas[i] = area
		rawTotal += area
	}

	filtered := 0
	weightedTotal := rawTotal
	fallback := false
	if s.haveDirection {
		weightedTotal = 0
		for i, triangle := range s.mesh {
			area := rawAreas[i]
			if area <= 0 {
				continue
			}
			normal, ok := faceNormal(triangle)
			if !ok || s.exceedsNormalAngle(normal) {
				filtered++
				continue
			}
			weights[i] = area
			weightedTotal += area
		}
		if weightedTotal <= 0 && rawTotal > 0 {
			copy(weights, rawAreas)
			weightedTotal = rawTotal
			filtered = countPositive(rawAreas)
			fallback = true
		}
	} else {
		copy(weights, rawAreas)
	}

	for i, weight := range weights {
		cumulative[i+1] = cumulative[i] + weight
	}

	s.rawAreas = rawAreas
	s.weights = weights
	s.cumulative = cumulative
	s.totalArea = weightedTotal
	s.filtered = filtered
	s.fallback = fallback
	s.prepared = true
	s.generation++
}

func (s *MeshSurfaceEmitterSampler) exceedsNormalAngle(normal Vec3) bool {
	cosine := dot(normal, s.direction)
	if cosine < -1 {
		cosine = -1
	} else if cosine > 1 {
		cosine = 1
	}
	angle := math.Acos(cosine) * 180 / math.Pi
	return angle > s.cfg.MaxNormalAngle
}

func (s *MeshSurfaceEmitterSampler) sampleOne(ordinal uint64) SurfaceSample {
	if s.seenPoints == nil {
		s.seenPoints = make(map[pointKey]struct{})
	}
	stratum := stratifiedUnit(s.cfg.Seed, ordinal)
	if stratum <= 0 {
		stratum = math.SmallestNonzeroFloat64
	} else if stratum >= 1 {
		stratum = math.Nextafter(1, 0)
	}
	triangle := s.locateTriangle(stratum)

	retries := 0
	forcedScans := 0
	for {
		if s.sampleableTriangle(triangle) {
			sample := s.makeSample(triangle, ordinal, uint64(retries+forcedScans))
			if _, duplicate := s.seenPoints[makePointKey(sample.Position)]; !duplicate {
				s.seenPoints[makePointKey(sample.Position)] = struct{}{}
				return sample
			}
			if retries < s.cfg.MaxRetriesPerSample {
				retries++
				s.stats.Retries++
				triangle = s.nextSampleableTriangle(triangle)
				continue
			}
		} else if retries < s.cfg.MaxRetriesPerSample {
			retries++
			s.stats.Retries++
			triangle = s.nextSampleableTriangle(triangle)
			continue
		}

		triangle = s.nextSampleableTriangle(triangle)
		forcedScans++
		if forcedScans > len(s.mesh) {
			return s.makeSample(triangle, ordinal, uint64(retries+forcedScans))
		}
	}
}

func (s *MeshSurfaceEmitterSampler) locateTriangle(stratum float64) int {
	target := stratum * s.totalArea
	if !finiteFloat(target) || target >= s.totalArea {
		target = math.Nextafter(s.totalArea, 0)
	}
	index := sort.Search(len(s.weights), func(i int) bool {
		return s.cumulative[i+1] > target
	})
	if index >= len(s.weights) {
		index = s.previousSampleableTriangle(len(s.weights) - 1)
	}
	return index
}

func (s *MeshSurfaceEmitterSampler) previousSampleableTriangle(from int) int {
	if len(s.mesh) == 0 {
		return 0
	}
	for offset := 0; offset < len(s.mesh); offset++ {
		index := (from - offset + len(s.mesh)) % len(s.mesh)
		if s.sampleableTriangle(index) {
			return index
		}
	}
	return 0
}

func (s *MeshSurfaceEmitterSampler) nextSampleableTriangle(from int) int {
	if len(s.mesh) == 0 {
		return 0
	}
	for offset := 1; offset <= len(s.mesh); offset++ {
		index := (from + offset) % len(s.mesh)
		if s.sampleableTriangle(index) {
			return index
		}
	}
	return from
}

func (s *MeshSurfaceEmitterSampler) sampleableTriangle(index int) bool {
	if index < 0 || index >= len(s.mesh) || index >= len(s.weights) || s.weights[index] <= 0 {
		return false
	}
	_, ok := faceNormal(s.mesh[index])
	return ok
}

func (s *MeshSurfaceEmitterSampler) makeSample(triangleIndex int, ordinal uint64, attempt uint64) SurfaceSample {
	triangle := s.mesh[triangleIndex]
	bary := reflectedBary(
		randomUnit(s.cfg.Seed, ordinal, randomBaryStream, attempt*2),
		randomUnit(s.cfg.Seed, ordinal, randomBaryStream, attempt*2+1),
	)
	position := interpolate(triangle.A, triangle.B, triangle.C, bary)
	normal := normalizedIfPossible(interpolate(triangle.NA, triangle.NB, triangle.NC, bary))

	if adjacent, nextBary, ok := s.adjacentEdgeSample(triangleIndex, bary, position); ok {
		triangleIndex = adjacent
		triangle = s.mesh[triangleIndex]
		bary = nextBary
		position = interpolate(triangle.A, triangle.B, triangle.C, bary)
		normal = normalizedIfPossible(interpolate(triangle.NA, triangle.NB, triangle.NC, bary))
	}

	return SurfaceSample{
		FrameID:  s.frameID,
		Index:    int(ordinal),
		Triangle: triangleIndex,
		Bary:     bary,
		Position: position,
		Normal:   normal,
	}
}

func (s *MeshSurfaceEmitterSampler) adjacentEdgeSample(index int, bary Vec3, position Vec3) (int, Vec3, bool) {
	zeroCount := 0
	zeroIndex := -1
	for i, value := range [3]float64{bary.X, bary.Y, bary.Z} {
		if value == 0 {
			zeroCount++
			zeroIndex = i
		}
	}
	if zeroCount != 1 {
		return 0, Vec3{}, false
	}

	edgeA, edgeB := oppositeEdge(s.mesh[index], zeroIndex)
	for offset := 1; offset < len(s.mesh); offset++ {
		candidate := (index + offset) % len(s.mesh)
		if candidate == index || !s.sampleableTriangle(candidate) {
			continue
		}
		if !sharesEdge(s.mesh[candidate], edgeA, edgeB) {
			continue
		}
		candidateBary, ok := barycentricForPoint(position, s.mesh[candidate])
		if !ok {
			continue
		}
		return candidate, candidateBary, true
	}
	return 0, Vec3{}, false
}

func finiteFloat(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0)
}

func finiteVec(value Vec3) bool {
	return finiteFloat(value.X) && finiteFloat(value.Y) && finiteFloat(value.Z)
}

func validConfig(cfg EmitConfig) bool {
	return cfg.MaxSamplesPerFrame > 0 &&
		cfg.MaxRetriesPerSample >= 0 &&
		cfg.MaxNormalAngle >= 0 &&
		cfg.MaxNormalAngle <= 180 &&
		finiteFloat(cfg.MaxNormalAngle)
}

func vecLength(value Vec3) float64 {
	return math.Hypot(math.Hypot(value.X, value.Y), value.Z)
}

func sub(left, right Vec3) Vec3 {
	return Vec3{X: left.X - right.X, Y: left.Y - right.Y, Z: left.Z - right.Z}
}

func cross(left, right Vec3) Vec3 {
	return Vec3{
		X: left.Y*right.Z - left.Z*right.Y,
		Y: left.Z*right.X - left.X*right.Z,
		Z: left.X*right.Y - left.Y*right.X,
	}
}

func dot(left, right Vec3) float64 {
	return left.X*right.X + left.Y*right.Y + left.Z*right.Z
}

func triangleArea(triangle Triangle) float64 {
	normal := cross(sub(triangle.B, triangle.A), sub(triangle.C, triangle.A))
	return 0.5 * vecLength(normal)
}

func faceNormal(triangle Triangle) (Vec3, bool) {
	normal := cross(sub(triangle.B, triangle.A), sub(triangle.C, triangle.A))
	length := vecLength(normal)
	if length <= 0 || !finiteFloat(length) {
		return Vec3{}, false
	}
	normal = Vec3{X: normal.X / length, Y: normal.Y / length, Z: normal.Z / length}
	if !finiteVec(normal) {
		return Vec3{}, false
	}
	return normal, true
}

func countPositive(values []float64) int {
	count := 0
	for _, value := range values {
		if value > 0 {
			count++
		}
	}
	return count
}

func reflectedBary(u, v float64) Vec3 {
	if u+v > 1 {
		u = 1 - u
		v = 1 - v
	}
	return Vec3{X: 1 - u - v, Y: u, Z: v}
}

func interpolate(a, b, c Vec3, bary Vec3) Vec3 {
	return Vec3{
		X: a.X*bary.X + b.X*bary.Y + c.X*bary.Z,
		Y: a.Y*bary.X + b.Y*bary.Y + c.Y*bary.Z,
		Z: a.Z*bary.X + b.Z*bary.Y + c.Z*bary.Z,
	}
}

func normalizedIfPossible(value Vec3) Vec3 {
	length := vecLength(value)
	if length <= 0 || !finiteFloat(length) {
		return value
	}
	return Vec3{X: value.X / length, Y: value.Y / length, Z: value.Z / length}
}

func randomUnit(seed, ordinal, stream, draw uint64) float64 {
	value := mix64(seed ^ mix64(ordinal+0x9e3779b97f4a7c15) ^ mix64(stream+draw*0xbf58476d1ce4e5b9))
	return float64(value>>11) / float64(uint64(1)<<53)
}

func stratifiedUnit(seed, ordinal uint64) float64 {
	sequence := float64(bits.Reverse64(ordinal)>>11) / float64(uint64(1)<<53)
	offset := randomUnit(seed, 0, randomStratumOffset, 0)
	value := sequence + offset
	value -= math.Floor(value)
	return value
}

func mix64(value uint64) uint64 {
	value += 0x9e3779b97f4a7c15
	value = (value ^ (value >> 30)) * 0xbf58476d1ce4e5b9
	value = (value ^ (value >> 27)) * 0x94d049bb133111eb
	return value ^ (value >> 31)
}

func oppositeEdge(triangle Triangle, zeroIndex int) (Vec3, Vec3) {
	switch zeroIndex {
	case 0:
		return triangle.B, triangle.C
	case 1:
		return triangle.A, triangle.C
	default:
		return triangle.A, triangle.B
	}
}

func sharesEdge(triangle Triangle, edgeA, edgeB Vec3) bool {
	vertices := [3]Vec3{triangle.A, triangle.B, triangle.C}
	foundA, foundB := false, false
	for _, vertex := range vertices {
		if samePoint(vertex, edgeA) {
			foundA = true
		}
		if samePoint(vertex, edgeB) {
			foundB = true
		}
	}
	return foundA && foundB
}

func samePoint(left, right Vec3) bool {
	scale := math.Max(1, math.Max(math.Abs(left.X), math.Abs(right.X)))
	scale = math.Max(scale, math.Max(math.Abs(left.Y), math.Abs(right.Y)))
	scale = math.Max(scale, math.Max(math.Abs(left.Z), math.Abs(right.Z)))
	const tolerance = 1e-12
	return math.Abs(left.X-right.X) <= tolerance*scale &&
		math.Abs(left.Y-right.Y) <= tolerance*scale &&
		math.Abs(left.Z-right.Z) <= tolerance*scale
}

func barycentricForPoint(point Vec3, triangle Triangle) (Vec3, bool) {
	v0 := sub(triangle.B, triangle.A)
	v1 := sub(triangle.C, triangle.A)
	v2 := sub(point, triangle.A)
	d00 := dot(v0, v0)
	d01 := dot(v0, v1)
	d11 := dot(v1, v1)
	d20 := dot(v2, v0)
	d21 := dot(v2, v1)
	denominator := d00*d11 - d01*d01
	if denominator == 0 || !finiteFloat(denominator) {
		return Vec3{}, false
	}
	y := (d11*d20 - d01*d21) / denominator
	z := (d00*d21 - d01*d20) / denominator
	x := 1 - y - z
	const tolerance = 1e-9
	if x < -tolerance || y < -tolerance || z < -tolerance ||
		x > 1+tolerance || y > 1+tolerance || z > 1+tolerance {
		return Vec3{}, false
	}
	if x < 0 {
		x = 0
	}
	if y < 0 {
		y = 0
	}
	if z < 0 {
		z = 0
	}
	return Vec3{X: x, Y: y, Z: z}, true
}

func makePointKey(point Vec3) pointKey {
	if point.X == 0 {
		point.X = 0
	}
	if point.Y == 0 {
		point.Y = 0
	}
	if point.Z == 0 {
		point.Z = 0
	}
	return pointKey{
		x: math.Float64bits(point.X),
		y: math.Float64bits(point.Y),
		z: math.Float64bits(point.Z),
	}
}

func validSnapshot(payload *snapshotPayload) bool {
	if payload.Version != snapshotVersion {
		return false
	}
	if payload.Pending < 0 || payload.Filtered < 0 || payload.Begun && payload.FrameID < 0 {
		return false
	}
	if payload.Begun && !validConfig(payload.Config) {
		return false
	}
	if payload.Stats.Frames < 0 || payload.Stats.Samples < 0 ||
		payload.Stats.Deferred < 0 || payload.Stats.Filtered < 0 ||
		payload.Stats.Retries < 0 {
		return false
	}
	if payload.Stats.Samples != len(payload.Samples) ||
		payload.Stats.Deferred != payload.Pending ||
		payload.EmittedTotal != uint64(len(payload.Samples)) {
		return false
	}
	for i, sample := range payload.Samples {
		if sample.Index != i || sample.FrameID < 0 || sample.Triangle < 0 || !finiteVec(sample.Bary) ||
			!finiteVec(sample.Position) || !finiteVec(sample.Normal) {
			return false
		}
	}
	if payload.HaveDirection && (!finiteVec(payload.Direction) || vecLength(payload.Direction) <= 0) {
		return false
	}
	if len(payload.Mesh) == 0 {
		return !payload.Prepared && len(payload.RawAreas) == 0 && len(payload.Weights) == 0 &&
			len(payload.Cumulative) == 0 && payload.TotalArea == 0 && payload.Generation == 0
	}
	for _, triangle := range payload.Mesh {
		if !finiteVec(triangle.A) || !finiteVec(triangle.B) || !finiteVec(triangle.C) ||
			!finiteVec(triangle.NA) || !finiteVec(triangle.NB) || !finiteVec(triangle.NC) {
			return false
		}
	}
	if !payload.Prepared || len(payload.RawAreas) != len(payload.Mesh) ||
		len(payload.Weights) != len(payload.Mesh) ||
		len(payload.Cumulative) != len(payload.Mesh)+1 ||
		payload.Generation < 0 || !finiteFloat(payload.TotalArea) || payload.TotalArea < 0 {
		return false
	}
	if payload.Cumulative[0] != 0 {
		return false
	}
	for i := range payload.Mesh {
		if !finiteFloat(payload.RawAreas[i]) || payload.RawAreas[i] < 0 ||
			!finiteFloat(payload.Weights[i]) || payload.Weights[i] < 0 ||
			!finiteFloat(payload.Cumulative[i]) || !finiteFloat(payload.Cumulative[i+1]) ||
			payload.Cumulative[i+1] < payload.Cumulative[i] ||
			payload.Cumulative[i+1] != payload.Cumulative[i]+payload.Weights[i] {
			return false
		}
	}
	return payload.Cumulative[len(payload.Cumulative)-1] == payload.TotalArea
}
