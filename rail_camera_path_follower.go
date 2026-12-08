package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"math"
	"sort"
)

// Errors reported while building a camera path and advancing its cursor.
var (
	ErrNoPath       = errors.New("no camera path loaded")
	ErrInvalidPath  = errors.New("invalid camera path")
	ErrPathGap      = errors.New("path segments are not joined")
	ErrInvalidParam = errors.New("invalid path parameter")
	ErrInvalidStep  = errors.New("invalid advance step")
	ErrBadSnapshot  = errors.New("malformed camera path snapshot")
)

// Vec3 is one point or direction in camera space.
type Vec3 struct {
	X float64
	Y float64
	Z float64
}

// PathSegment is one cubic Bezier span of the camera path.
type PathSegment struct {
	P0 Vec3
	P1 Vec3
	P2 Vec3
	P3 Vec3
}

// PathFollowerConfig carries the constant speed, look-ahead arc distance,
// roll gain, roll cap, per-call step cap and arc table sampling density.
type PathFollowerConfig struct {
	Speed             float64
	LookAhead         float64
	RollGain          float64
	MaxRollDeg        float64
	MaxStep           float64
	SamplesPerSegment int
}

// Pose is the camera state at one arc length.
type Pose struct {
	Pos     Vec3
	Tangent Vec3
	RollDeg float64
	Arc     float64
	Segment int
}

// PathInfo summarises the loaded path and its arc table.
type PathInfo struct {
	ID       string
	Segments int
	Skipped  int
	Length   float64
}

// PathStats reports path segments, arc table samples, cursor advances and
// end-of-path hits.
type PathStats struct {
	Segments int
	Samples  int
	Advances int
	EndHits  int
}

// sampledSegment is one non-zero Bezier span and its sampled arc table.
type sampledSegment struct {
	Index   int
	Path    PathSegment
	Samples int
	Arc     []float64
	Length  float64
	Start   float64
	End     float64
}

// RailCameraPathFollower owns one camera path, its arc length table and the
// arc cursor advanced at constant speed.
type RailCameraPathFollower struct {
	cfg PathFollowerConfig

	loaded     bool
	info       PathInfo
	generation uint64
	segments   []sampledSegment
	emptyPose  Pose

	cursor      float64
	pose        Pose
	lastTangent Vec3
	advances    int
	endHits     int
}

// NewRailCameraPathFollower builds a follower with the given motion config.
func NewRailCameraPathFollower(cfg PathFollowerConfig) *RailCameraPathFollower {
	return &RailCameraPathFollower{cfg: cfg}
}

// Config returns the motion config the follower was built with.
func (f *RailCameraPathFollower) Config() PathFollowerConfig {
	return f.cfg
}

// BuildPath replaces the current path, samples every segment and commits the
// arc length table.
func (f *RailCameraPathFollower) BuildPath(pathID string, segments []PathSegment) (PathInfo, error) {
	if pathID == "" || len(segments) == 0 {
		return PathInfo{}, ErrInvalidPath
	}
	for i := 1; i < len(segments); i++ {
		if !equalVec(segments[i-1].P3, segments[i].P0) {
			return PathInfo{}, ErrPathGap
		}
	}

	intervals := f.cfg.SamplesPerSegment
	if intervals < 1 {
		intervals = 1
	}

	sampled := make([]sampledSegment, 0, len(segments))
	total := 0.0
	skipped := 0
	for index, segment := range segments {
		cumulative := make([]float64, intervals+1)
		previous := bezierPoint(segment, 0)
		length := 0.0
		for i := 1; i <= intervals; i++ {
			t := float64(i) / float64(intervals)
			point := bezierPoint(segment, t)
			length += distance(previous, point)
			cumulative[i] = length
			previous = point
		}
		if length == 0 {
			skipped++
			continue
		}

		start := total
		total += length
		sampled = append(sampled, sampledSegment{
			Index:   index,
			Path:    segment,
			Samples: intervals,
			Arc:     cumulative,
			Length:  length,
			Start:   start,
			End:     total,
		})
	}

	info := PathInfo{
		ID:       pathID,
		Segments: len(segments),
		Skipped:  skipped,
		Length:   total,
	}
	emptyPose := Pose{
		Pos:     segments[len(segments)-1].P3,
		Tangent: segmentEndTangent(segments[len(segments)-1]),
		Arc:     0,
		Segment: len(segments) - 1,
	}

	f.loaded = true
	f.info = info
	f.generation++
	f.segments = sampled
	f.emptyPose = emptyPose
	f.cursor = 0
	f.advances = 0
	f.endHits = 0
	f.refreshPose()
	return info, nil
}

// CurrentPath reports the loaded path summary.
func (f *RailCameraPathFollower) CurrentPath() (PathInfo, bool) {
	if !f.loaded {
		return PathInfo{}, false
	}
	return f.info, true
}

// SetSpeed changes the constant line speed used by Advance.
func (f *RailCameraPathFollower) SetSpeed(speed float64) error {
	if math.IsNaN(speed) || speed <= 0 {
		return ErrInvalidParam
	}
	f.cfg.Speed = speed
	return nil
}

// SetLookAhead changes the arc distance used for the tangent.
func (f *RailCameraPathFollower) SetLookAhead(distance float64) error {
	if math.IsNaN(distance) || distance < 0 {
		return ErrInvalidParam
	}
	f.cfg.LookAhead = distance
	return nil
}

// SetRollGain changes the coefficient applied to the signed curvature.
func (f *RailCameraPathFollower) SetRollGain(gain float64) error {
	if math.IsNaN(gain) || gain < 0 {
		return ErrInvalidParam
	}
	f.cfg.RollGain = gain
	return nil
}

// Seek clamps the given arc length to the path and moves the cursor there.
func (f *RailCameraPathFollower) Seek(arc float64) (Pose, error) {
	if !f.loaded {
		return Pose{}, ErrNoPath
	}
	if math.IsNaN(arc) {
		return Pose{}, ErrInvalidParam
	}
	f.cursor = clampArc(arc, f.info.Length)
	f.refreshPose()
	return f.pose, nil
}

// Advance moves the cursor by speed times dt, capped by MaxStep.
func (f *RailCameraPathFollower) Advance(dt float64) (Pose, error) {
	if !f.loaded {
		return Pose{}, ErrNoPath
	}
	if math.IsNaN(dt) || dt <= 0 {
		return Pose{}, ErrInvalidStep
	}
	if math.IsNaN(f.cfg.Speed) || f.cfg.Speed <= 0 {
		return Pose{}, ErrInvalidParam
	}

	step := f.cfg.Speed * dt
	limit := f.cfg.MaxStep
	if math.IsNaN(limit) || limit < 0 {
		limit = 0
	}
	if step > limit {
		step = limit
	}
	if math.IsInf(step, 1) {
		step = math.MaxFloat64
	}

	next := f.cursor + step
	if math.IsInf(next, 1) || next > f.info.Length {
		next = f.info.Length
	}
	if next <= f.cursor {
		if f.cursor >= f.info.Length {
			f.endHits++
		}
		return f.pose, nil
	}

	f.advances++
	f.cursor = next
	f.refreshPose()
	return f.pose, nil
}

// Pose returns the current pose.
func (f *RailCameraPathFollower) Pose() (Pose, bool) {
	if !f.loaded {
		return Pose{}, false
	}
	return f.pose, true
}

// Cursor returns the current arc length.
func (f *RailCameraPathFollower) Cursor() float64 {
	if !f.loaded {
		return 0
	}
	return f.cursor
}

// TotalLength returns the arc length of the loaded path.
func (f *RailCameraPathFollower) TotalLength() float64 {
	if !f.loaded {
		return 0
	}
	return f.info.Length
}

// Reset returns the cursor to the path start and clears motion counters.
func (f *RailCameraPathFollower) Reset() error {
	if !f.loaded {
		return ErrNoPath
	}
	f.cursor = 0
	f.advances = 0
	f.endHits = 0
	f.refreshPose()
	return nil
}

const snapshotVersion = 1

type pathSnapshot struct {
	Version     int                `json:"version"`
	Generation  uint64             `json:"generation"`
	Config      PathFollowerConfig `json:"config"`
	Info        PathInfo           `json:"info"`
	Segments    []sampledSegment   `json:"segments"`
	Cursor      float64            `json:"cursor"`
	Pose        Pose               `json:"pose"`
	LastTangent Vec3               `json:"lastTangent"`
	Advances    int                `json:"advances"`
	EndHits     int                `json:"endHits"`
	EmptyPose   Pose               `json:"emptyPose"`
}

// Snapshot exports the path, arc table, cursor and counters.
func (f *RailCameraPathFollower) Snapshot() ([]byte, error) {
	if !f.loaded {
		return nil, ErrNoPath
	}
	snapshot := pathSnapshot{
		Version:     snapshotVersion,
		Generation:  f.generation,
		Config:      f.cfg,
		Info:        f.info,
		Segments:    f.segments,
		Cursor:      f.cursor,
		Pose:        f.pose,
		LastTangent: f.lastTangent,
		Advances:    f.advances,
		EndHits:     f.endHits,
		EmptyPose:   f.emptyPose,
	}
	return json.Marshal(snapshot)
}

// Restore replaces the whole follower state from a snapshot.
func (f *RailCameraPathFollower) Restore(data []byte) error {
	snapshot, err := decodeSnapshot(data)
	if err != nil {
		return ErrBadSnapshot
	}
	if f.loaded &&
		(f.info.ID != snapshot.Info.ID ||
			f.generation != snapshot.Generation ||
			f.info.Length != snapshot.Info.Length) {
		return ErrBadSnapshot
	}

	f.cfg = snapshot.Config
	f.loaded = true
	f.info = snapshot.Info
	f.generation = snapshot.Generation
	f.segments = snapshot.Segments
	f.emptyPose = snapshot.EmptyPose
	f.cursor = snapshot.Cursor
	f.pose = snapshot.Pose
	f.lastTangent = snapshot.LastTangent
	f.advances = snapshot.Advances
	f.endHits = snapshot.EndHits
	return nil
}

// Stats reports segments, samples, advances and end-of-path hits.
func (f *RailCameraPathFollower) Stats() PathStats {
	if !f.loaded {
		return PathStats{}
	}
	samples := 0
	for i := range f.segments {
		samples += f.segments[i].Samples + 1
	}
	return PathStats{
		Segments: f.info.Segments,
		Samples:  samples,
		Advances: f.advances,
		EndHits:  f.endHits,
	}
}

func (f *RailCameraPathFollower) refreshPose() {
	f.pose = f.poseAt(f.cursor)
	f.lastTangent = f.pose.Tangent
}

func (f *RailCameraPathFollower) poseAt(arc float64) Pose {
	arc = clampArc(arc, f.info.Length)
	if len(f.segments) == 0 {
		pose := f.emptyPose
		pose.Arc = arc
		return pose
	}

	index, parameter := f.locate(arc)
	segment := &f.segments[index]
	pose := Pose{
		Pos:     bezierPoint(segment.Path, parameter),
		Tangent: f.tangentAt(arc, index),
		RollDeg: f.rollAt(arc, index, parameter),
		Arc:     arc,
		Segment: segment.Index,
	}
	return pose
}

func (f *RailCameraPathFollower) locate(arc float64) (int, float64) {
	if len(f.segments) == 0 {
		return -1, 0
	}
	if arc >= f.info.Length {
		last := len(f.segments) - 1
		return last, 1
	}

	index := sort.Search(len(f.segments), func(i int) bool {
		return arc < f.segments[i].End
	})
	if index >= len(f.segments) {
		index = len(f.segments) - 1
	}
	segment := &f.segments[index]
	local := arc - segment.Start
	if local < 0 {
		local = 0
	}
	if local > segment.Length {
		local = segment.Length
	}
	return index, segmentParameter(segment, local)
}

func (f *RailCameraPathFollower) tangentAt(arc float64, index int) Vec3 {
	if f.info.Length <= 0 {
		return f.emptyPose.Tangent
	}
	if arc >= f.info.Length {
		return f.lastEndTangent()
	}

	segment := &f.segments[index]
	if arc == segment.Start {
		return segmentStartTangent(segment.Path)
	}

	lookAhead := f.cfg.LookAhead
	if math.IsNaN(lookAhead) || lookAhead < 0 {
		lookAhead = 0
	}
	target := arc + lookAhead
	if math.IsInf(target, 1) || target > f.info.Length {
		target = f.info.Length
	}
	if target <= arc {
		return f.lastEndTangent()
	}

	delta := subtract(f.pointAt(target), f.pointAt(arc))
	if normSquared(delta) == 0 {
		return f.lastEndTangent()
	}
	return normalize(delta)
}

func (f *RailCameraPathFollower) lastEndTangent() Vec3 {
	if len(f.segments) == 0 {
		return f.emptyPose.Tangent
	}
	return segmentEndTangent(f.segments[len(f.segments)-1].Path)
}

func (f *RailCameraPathFollower) pointAt(arc float64) Vec3 {
	if len(f.segments) == 0 {
		return f.emptyPose.Pos
	}
	arc = clampArc(arc, f.info.Length)
	index, parameter := f.locate(arc)
	return bezierPoint(f.segments[index].Path, parameter)
}

func (f *RailCameraPathFollower) rollAt(arc float64, index int, parameter float64) float64 {
	if f.cfg.RollGain == 0 || f.info.Length <= 0 {
		return 0
	}
	capDegrees := math.Abs(f.cfg.MaxRollDeg)
	if math.IsNaN(capDegrees) || capDegrees <= 0 {
		return 0
	}

	segment := &f.segments[index]
	first := bezierFirstDerivative(segment.Path, parameter)
	if normSquared(first) == 0 {
		return 0
	}
	second := bezierSecondDerivative(segment.Path, parameter)
	speedSquared := dot(first, first)
	tangent := normalize(first)
	curvature := scale(
		subtract(second, scale(first, dot(first, second)/speedSquared)),
		1/speedSquared,
	)
	signed := dot(curvature, cross(tangent, Vec3{Y: 1}))
	if math.Abs(signed) < 1e-12 || math.IsNaN(signed) {
		return 0
	}

	roll := signed * f.cfg.RollGain
	if math.IsNaN(roll) {
		return 0
	}
	if roll > capDegrees {
		return capDegrees
	}
	if roll < -capDegrees {
		return -capDegrees
	}
	return roll
}

func segmentParameter(segment *sampledSegment, local float64) float64 {
	intervals := segment.Samples
	if intervals < 1 {
		return 0
	}
	cumulative := segment.Arc
	index := sort.Search(len(cumulative), func(i int) bool {
		return cumulative[i] > local
	}) - 1
	if index < 0 {
		index = 0
	}
	if index >= len(cumulative)-1 {
		index = len(cumulative) - 2
	}

	span := cumulative[index+1] - cumulative[index]
	fraction := 0.0
	if span > 0 {
		fraction = (local - cumulative[index]) / span
	}
	if fraction < 0 {
		fraction = 0
	}
	if fraction > 1 {
		fraction = 1
	}
	parameter := (float64(index) + fraction) / float64(intervals)
	if parameter < 0 {
		return 0
	}
	if parameter > 1 {
		return 1
	}
	return parameter
}

func bezierPoint(segment PathSegment, t float64) Vec3 {
	u := 1 - t
	return add(
		add(scale(segment.P0, u*u*u), scale(segment.P1, 3*u*u*t)),
		add(scale(segment.P2, 3*u*t*t), scale(segment.P3, t*t*t)),
	)
}

func bezierFirstDerivative(segment PathSegment, t float64) Vec3 {
	u := 1 - t
	return add(
		add(scale(subtract(segment.P1, segment.P0), 3*u*u), scale(subtract(segment.P2, segment.P1), 6*u*t)),
		scale(subtract(segment.P3, segment.P2), 3*t*t),
	)
}

func bezierSecondDerivative(segment PathSegment, t float64) Vec3 {
	return add(
		scale(subtract(segment.P2, segment.P0), 6*(1-t)),
		scale(subtract(segment.P3, segment.P1), 6*t),
	)
}

func segmentStartTangent(segment PathSegment) Vec3 {
	if tangent := normalize(bezierFirstDerivative(segment, 0)); normSquared(tangent) != 0 {
		return tangent
	}
	for _, point := range []Vec3{segment.P1, segment.P2, segment.P3} {
		if delta := subtract(point, segment.P0); normSquared(delta) != 0 {
			return normalize(delta)
		}
	}
	return Vec3{}
}

func segmentEndTangent(segment PathSegment) Vec3 {
	if tangent := normalize(bezierFirstDerivative(segment, 1)); normSquared(tangent) != 0 {
		return tangent
	}
	for _, point := range []Vec3{segment.P2, segment.P1, segment.P0} {
		if delta := subtract(segment.P3, point); normSquared(delta) != 0 {
			return normalize(delta)
		}
	}
	return Vec3{}
}

func decodeSnapshot(data []byte) (pathSnapshot, error) {
	var snapshot pathSnapshot
	if len(data) == 0 {
		return snapshot, ErrBadSnapshot
	}

	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&snapshot); err != nil {
		return pathSnapshot{}, err
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return pathSnapshot{}, ErrBadSnapshot
	}
	if err := validateSnapshot(snapshot); err != nil {
		return pathSnapshot{}, err
	}
	return snapshot, nil
}

func validateSnapshot(snapshot pathSnapshot) error {
	if snapshot.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	if snapshot.Info.ID == "" || snapshot.Info.Segments <= 0 {
		return ErrBadSnapshot
	}
	if snapshot.Info.Skipped < 0 || snapshot.Info.Skipped > snapshot.Info.Segments {
		return ErrBadSnapshot
	}
	if len(snapshot.Segments) != snapshot.Info.Segments-snapshot.Info.Skipped {
		return ErrBadSnapshot
	}
	if math.IsNaN(snapshot.Info.Length) || math.IsInf(snapshot.Info.Length, 0) || snapshot.Info.Length < 0 {
		return ErrBadSnapshot
	}
	if math.IsNaN(snapshot.Cursor) || math.IsInf(snapshot.Cursor, 0) ||
		snapshot.Cursor < 0 || snapshot.Cursor > snapshot.Info.Length {
		return ErrBadSnapshot
	}
	if snapshot.Advances < 0 || snapshot.EndHits < 0 {
		return ErrBadSnapshot
	}
	if snapshot.Pose.Arc != snapshot.Cursor {
		return ErrBadSnapshot
	}

	expectedStart := 0.0
	previousIndex := -1
	for i := range snapshot.Segments {
		segment := &snapshot.Segments[i]
		if segment.Index < 0 || segment.Index >= snapshot.Info.Segments || segment.Index <= previousIndex {
			return ErrBadSnapshot
		}
		previousIndex = segment.Index
		if segment.Samples < 1 || len(segment.Arc) != segment.Samples+1 {
			return ErrBadSnapshot
		}
		if segment.Length <= 0 || math.IsNaN(segment.Length) || math.IsInf(segment.Length, 0) {
			return ErrBadSnapshot
		}
		if segment.Start != expectedStart || segment.End != segment.Start+segment.Length {
			return ErrBadSnapshot
		}
		if segment.Arc[0] != 0 || segment.Arc[len(segment.Arc)-1] != segment.Length {
			return ErrBadSnapshot
		}
		for j := 1; j < len(segment.Arc); j++ {
			if segment.Arc[j] < segment.Arc[j-1] || math.IsNaN(segment.Arc[j]) || math.IsInf(segment.Arc[j], 0) {
				return ErrBadSnapshot
			}
		}
		expectedStart = segment.End
	}
	if snapshot.Info.Length != expectedStart {
		return ErrBadSnapshot
	}
	return nil
}

func clampArc(arc, total float64) float64 {
	if arc < 0 {
		return 0
	}
	if arc > total {
		return total
	}
	return arc
}

func equalVec(a, b Vec3) bool {
	return a.X == b.X && a.Y == b.Y && a.Z == b.Z
}

func add(a, b Vec3) Vec3 {
	return Vec3{X: a.X + b.X, Y: a.Y + b.Y, Z: a.Z + b.Z}
}

func subtract(a, b Vec3) Vec3 {
	return Vec3{X: a.X - b.X, Y: a.Y - b.Y, Z: a.Z - b.Z}
}

func scale(v Vec3, factor float64) Vec3 {
	return Vec3{X: v.X * factor, Y: v.Y * factor, Z: v.Z * factor}
}

func dot(a, b Vec3) float64 {
	return a.X*b.X + a.Y*b.Y + a.Z*b.Z
}

func cross(a, b Vec3) Vec3 {
	return Vec3{
		X: a.Y*b.Z - a.Z*b.Y,
		Y: a.Z*b.X - a.X*b.Z,
		Z: a.X*b.Y - a.Y*b.X,
	}
}

func normSquared(v Vec3) float64 {
	return dot(v, v)
}

func distance(a, b Vec3) float64 {
	return math.Sqrt(normSquared(subtract(a, b)))
}

func normalize(v Vec3) Vec3 {
	length := math.Sqrt(normSquared(v))
	if length == 0 {
		return Vec3{}
	}
	return scale(v, 1/length)
}
