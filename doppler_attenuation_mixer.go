package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
)

// Errors reported while registering sources, updating poses and moving state
// through snapshots.
var (
	ErrInvalidRequest = errors.New("invalid request")
	ErrSourceExists   = errors.New("source already registered")
	ErrSourceNotFound = errors.New("source not found")
	ErrBadSnapshot    = errors.New("malformed mixer snapshot")
)

const (
	dopplerSnapshotMagic   = "gsb/batch66-go-game-av-01/doppler-mixer-snapshot"
	dopplerSnapshotVersion = 1
)

// Vec3 is a position or velocity in world units.
type Vec3 struct {
	X float64
	Y float64
	Z float64
}

// MixerConfig carries the acoustic limits, ramp shape and per-frame budget.
type MixerConfig struct {
	SpeedOfSound    float64
	MinDoppler      float64
	MaxDoppler      float64
	NearFieldRadius float64
	AbsorbPerMeter  float64
	RampStep        float64
	UpdateThreshold float64
	FrameBudget     int
}

// SourceState is the per-source playback state kept between frames.
type SourceState struct {
	ID             string
	Position       Vec3
	Velocity       Vec3
	RefGain        float64
	Rate           float64
	TargetRate     float64
	Gain           float64
	TargetGain     float64
	HighBandGain   float64
	TargetHighBand float64
	RampSteps      int
	UpdatedFrame   uint64
}

// FrameReport summarises one UpdateFrame call.
type FrameReport struct {
	Frame     uint64
	Updated   int
	Skipped   int
	BudgetHit bool
}

// MixerStats reports the occupancy and work done so far.
type MixerStats struct {
	Sources    int
	Frames     uint64
	Updates    int
	Pending    int
	BudgetHits int
}

type dopplerSnapshot struct {
	Magic            string        `json:"magic"`
	Version          int           `json:"version"`
	Frame            uint64        `json:"frame"`
	Cursor           int           `json:"cursor"`
	TotalUpdates     int           `json:"total_updates"`
	BudgetHits       int           `json:"budget_hits"`
	Listener         Vec3          `json:"listener"`
	ListenerVelocity Vec3          `json:"listener_velocity"`
	Sources          []SourceState `json:"sources"`
}

// DopplerAttenuationMixer owns registered sources, the listener pose and the
// per-frame rate and gain ramp state.
type DopplerAttenuationMixer struct {
	cfg              MixerConfig
	mu               sync.Mutex
	listener         Vec3
	listenerVelocity Vec3
	frame            uint64
	cursor           int
	totalUpdates     int
	budgetHits       int
	sources          map[string]*SourceState
	order            []string
}

// NewDopplerAttenuationMixer builds an empty mixer with the given limits.
func NewDopplerAttenuationMixer(cfg MixerConfig) *DopplerAttenuationMixer {
	return &DopplerAttenuationMixer{
		cfg:     cfg,
		sources: make(map[string]*SourceState),
	}
}

// Config returns the limits the mixer was built with.
func (m *DopplerAttenuationMixer) Config() MixerConfig {
	return m.cfg
}

// SetListener moves the listener to the given pose without advancing a frame.
func (m *DopplerAttenuationMixer) SetListener(pos, vel Vec3) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.listener = pos
	m.listenerVelocity = vel
	return nil
}

// RegisterSource adds one source with a reference gain.
func (m *DopplerAttenuationMixer) RegisterSource(id string, pos, vel Vec3, refGain float64) error {
	if strings.TrimSpace(id) == "" || !isPositiveFinite(refGain) {
		return ErrInvalidRequest
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	if _, exists := m.sources[id]; exists {
		return ErrSourceExists
	}

	state := &SourceState{
		ID:             id,
		Position:       pos,
		Velocity:       vel,
		RefGain:        refGain,
		Rate:           1,
		TargetRate:     1,
		Gain:           refGain,
		TargetGain:     refGain,
		HighBandGain:   1,
		TargetHighBand: 1,
		RampSteps:      0,
		UpdatedFrame:   0,
	}
	m.sources[id] = state
	m.order = append(m.order, id)
	return nil
}

// SetSourcePose rewrites the pose of a registered source.
func (m *DopplerAttenuationMixer) SetSourcePose(id string, pos, vel Vec3) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	source, ok := m.sources[id]
	if !ok {
		return ErrSourceNotFound
	}

	source.Position = pos
	source.Velocity = vel
	return nil
}

// RemoveSource removes a registered source.
func (m *DopplerAttenuationMixer) RemoveSource(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	index := -1
	for i, currentID := range m.order {
		if currentID == id {
			index = i
			break
		}
	}
	if index < 0 {
		return ErrSourceNotFound
	}

	delete(m.sources, id)
	m.order = append(m.order[:index], m.order[index+1:]...)

	if len(m.order) == 0 {
		m.cursor = 0
		return nil
	}
	if index < m.cursor {
		m.cursor--
	}
	if m.cursor >= len(m.order) {
		m.cursor = 0
	}
	return nil
}

// UpdateFrame advances one frame and ramps the sources selected by the budget.
func (m *DopplerAttenuationMixer) UpdateFrame() (FrameReport, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.frame++
	report := FrameReport{Frame: m.frame}
	sourceCount := len(m.order)
	if sourceCount == 0 {
		return report, nil
	}

	for _, id := range m.order {
		m.refreshTargetsLocked(m.sources[id])
	}

	start := m.cursor
	if start < 0 || start >= sourceCount {
		start = 0
		m.cursor = 0
	}

	budget := m.cfg.FrameBudget
	if budget < 0 {
		budget = 0
	}

	type pendingSource struct {
		index int
		state *SourceState
	}

	pending := make([]pendingSource, 0, sourceCount)
	for offset := 0; offset < sourceCount; offset++ {
		index := (start + offset) % sourceCount
		source := m.sources[m.order[index]]
		if m.needsUpdateLocked(source) {
			pending = append(pending, pendingSource{index: index, state: source})
		} else {
			report.Skipped++
		}
	}

	selectedCount := len(pending)
	if selectedCount > budget {
		selectedCount = budget
	}

	for i := 0; i < selectedCount; i++ {
		selection := pending[i]
		m.rampSourceLocked(selection.state)
		selection.state.RampSteps++
		selection.state.UpdatedFrame = m.frame

		report.Updated++
		m.totalUpdates++
		m.cursor = (selection.index + 1) % sourceCount
	}

	if budget > 0 && len(pending) >= budget {
		report.BudgetHit = true
		m.budgetHits++
	}

	return report, nil
}

// SourceState returns the current state of one source.
func (m *DopplerAttenuationMixer) SourceState(id string) (SourceState, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()

	source, ok := m.sources[id]
	if !ok {
		return SourceState{}, false
	}
	return *source, true
}

// Sources returns the sources in registration order.
func (m *DopplerAttenuationMixer) Sources() []SourceState {
	m.mu.Lock()
	defer m.mu.Unlock()

	states := make([]SourceState, 0, len(m.order))
	for _, id := range m.order {
		states = append(states, *m.sources[id])
	}
	return states
}

// Stats reports sources, frames, updates, pending sources and budget hits.
func (m *DopplerAttenuationMixer) Stats() MixerStats {
	m.mu.Lock()
	defer m.mu.Unlock()

	return MixerStats{
		Sources:    len(m.order),
		Frames:     m.frame,
		Updates:    m.totalUpdates,
		Pending:    m.countPendingLocked(),
		BudgetHits: m.budgetHits,
	}
}

// Frame returns the number of frames advanced so far.
func (m *DopplerAttenuationMixer) Frame() uint64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.frame
}

// Snapshot exports the listener, source states and frame counter.
func (m *DopplerAttenuationMixer) Snapshot() ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	sources := make([]SourceState, 0, len(m.order))
	for _, id := range m.order {
		sources = append(sources, *m.sources[id])
	}

	snapshot := dopplerSnapshot{
		Magic:            dopplerSnapshotMagic,
		Version:          dopplerSnapshotVersion,
		Frame:            m.frame,
		Cursor:           m.cursor,
		TotalUpdates:     m.totalUpdates,
		BudgetHits:       m.budgetHits,
		Listener:         m.listener,
		ListenerVelocity: m.listenerVelocity,
		Sources:          sources,
	}

	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, fmt.Errorf("marshal doppler mixer snapshot: %w", err)
	}
	return data, nil
}

// Restore replaces the whole mixer state from a snapshot.
func (m *DopplerAttenuationMixer) Restore(data []byte) error {
	snapshot, cursor, err := decodeDopplerSnapshot(data)
	if err != nil {
		return err
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	sources := make(map[string]*SourceState, len(snapshot.Sources))
	order := make([]string, 0, len(snapshot.Sources))
	for i := range snapshot.Sources {
		state := snapshot.Sources[i]
		sources[state.ID] = &state
		order = append(order, state.ID)
	}

	m.listener = snapshot.Listener
	m.listenerVelocity = snapshot.ListenerVelocity
	m.frame = snapshot.Frame
	m.cursor = cursor
	m.totalUpdates = snapshot.TotalUpdates
	m.budgetHits = snapshot.BudgetHits
	m.sources = sources
	m.order = order
	return nil
}

func decodeDopplerSnapshot(data []byte) (dopplerSnapshot, int, error) {
	var snapshot dopplerSnapshot
	if len(data) == 0 {
		return dopplerSnapshot{}, 0, fmt.Errorf("%w: empty snapshot", ErrBadSnapshot)
	}
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return dopplerSnapshot{}, 0, fmt.Errorf("%w: invalid JSON: %v", ErrBadSnapshot, err)
	}
	if snapshot.Magic != dopplerSnapshotMagic || snapshot.Version != dopplerSnapshotVersion {
		return dopplerSnapshot{}, 0, fmt.Errorf("%w: unrecognized snapshot", ErrBadSnapshot)
	}
	if snapshot.TotalUpdates < 0 || snapshot.BudgetHits < 0 || snapshot.Cursor < 0 {
		return dopplerSnapshot{}, 0, fmt.Errorf("%w: invalid counters", ErrBadSnapshot)
	}
	if !allFiniteVec3(snapshot.Listener) || !allFiniteVec3(snapshot.ListenerVelocity) {
		return dopplerSnapshot{}, 0, fmt.Errorf("%w: invalid listener pose", ErrBadSnapshot)
	}

	seen := make(map[string]struct{}, len(snapshot.Sources))
	for i := range snapshot.Sources {
		state := &snapshot.Sources[i]
		if strings.TrimSpace(state.ID) == "" {
			return dopplerSnapshot{}, 0, fmt.Errorf("%w: empty source id", ErrBadSnapshot)
		}
		if _, exists := seen[state.ID]; exists {
			return dopplerSnapshot{}, 0, fmt.Errorf("%w: duplicate source id", ErrBadSnapshot)
		}
		seen[state.ID] = struct{}{}
		if !isPositiveFinite(state.RefGain) {
			return dopplerSnapshot{}, 0, fmt.Errorf("%w: invalid reference gain", ErrBadSnapshot)
		}
		if !allFiniteVec3(state.Position) || !allFiniteVec3(state.Velocity) {
			return dopplerSnapshot{}, 0, fmt.Errorf("%w: invalid source pose", ErrBadSnapshot)
		}
		if !isFiniteNumber(state.Rate) || !isFiniteNumber(state.TargetRate) ||
			!isFiniteNumber(state.Gain) || !isFiniteNumber(state.TargetGain) ||
			!isFiniteNumber(state.HighBandGain) || !isFiniteNumber(state.TargetHighBand) {
			return dopplerSnapshot{}, 0, fmt.Errorf("%w: invalid source values", ErrBadSnapshot)
		}
		if state.RampSteps < 0 {
			return dopplerSnapshot{}, 0, fmt.Errorf("%w: invalid ramp progress", ErrBadSnapshot)
		}
	}

	cursor := snapshot.Cursor
	if cursor < 0 || cursor > len(snapshot.Sources) || (len(snapshot.Sources) > 0 && cursor == len(snapshot.Sources)) {
		return dopplerSnapshot{}, 0, fmt.Errorf("%w: invalid budget cursor", ErrBadSnapshot)
	}
	if len(snapshot.Sources) == 0 {
		cursor = 0
	}
	return snapshot, cursor, nil
}

func (m *DopplerAttenuationMixer) refreshTargetsLocked(source *SourceState) {
	source.TargetRate = m.dopplerTargetLocked(source)
	source.TargetGain = distanceGainTarget(m.cfg, m.listener, source)
	source.TargetHighBand = absorptionTarget(m.cfg, m.listener, source)
}

func (m *DopplerAttenuationMixer) dopplerTargetLocked(source *SourceState) float64 {
	approachSpeed := m.approachSpeedLocked(source)
	if approachSpeed == 0 {
		return clampFinite(1, m.cfg.MinDoppler, m.cfg.MaxDoppler)
	}
	target := 1 + approachSpeed/m.cfg.SpeedOfSound
	return clampFinite(target, m.cfg.MinDoppler, m.cfg.MaxDoppler)
}

func (m *DopplerAttenuationMixer) approachSpeedLocked(source *SourceState) float64 {
	dx := source.Position.X - m.listener.X
	dy := source.Position.Y - m.listener.Y
	dz := source.Position.Z - m.listener.Z
	distanceSquared := dx*dx + dy*dy + dz*dz
	if distanceSquared == 0 {
		return 0
	}

	distance := math.Sqrt(distanceSquared)
	directionX := dx / distance
	directionY := dy / distance
	directionZ := dz / distance

	relativeVX := source.Velocity.X - m.listenerVelocity.X
	relativeVY := source.Velocity.Y - m.listenerVelocity.Y
	relativeVZ := source.Velocity.Z - m.listenerVelocity.Z

	lineVelocity := relativeVX*directionX + relativeVY*directionY + relativeVZ*directionZ
	return -lineVelocity
}

func distanceGainTarget(cfg MixerConfig, listener Vec3, source *SourceState) float64 {
	distance := vecDistance(source.Position, listener)
	effectiveDistance := math.Max(distance, cfg.NearFieldRadius)
	if effectiveDistance <= 0 {
		return source.RefGain
	}

	nearRatio := cfg.NearFieldRadius / effectiveDistance
	if nearRatio > 1 {
		nearRatio = 1
	}
	if nearRatio < 0 {
		nearRatio = 0
	}
	target := source.RefGain * nearRatio * nearRatio
	return clampFinite(target, 0, source.RefGain)
}

func absorptionTarget(cfg MixerConfig, listener Vec3, source *SourceState) float64 {
	distance := vecDistance(source.Position, listener)
	excessDistance := distance - cfg.NearFieldRadius
	if excessDistance <= 0 || cfg.AbsorbPerMeter <= 0 || math.IsNaN(cfg.AbsorbPerMeter) {
		return 1
	}
	target := math.Exp(-cfg.AbsorbPerMeter * excessDistance)
	return clampFinite(target, 0, 1)
}

func vecDistance(a, b Vec3) float64 {
	dx := a.X - b.X
	dy := a.Y - b.Y
	dz := a.Z - b.Z
	return math.Sqrt(dx*dx + dy*dy + dz*dz)
}

func (m *DopplerAttenuationMixer) needsUpdateLocked(source *SourceState) bool {
	threshold := m.cfg.UpdateThreshold
	if math.IsNaN(threshold) || threshold < 0 {
		threshold = 0
	}
	return math.Abs(source.Rate-source.TargetRate) > threshold ||
		math.Abs(source.Gain-source.TargetGain) > threshold ||
		math.Abs(source.HighBandGain-source.TargetHighBand) > threshold
}

func (m *DopplerAttenuationMixer) rampSourceLocked(source *SourceState) {
	step := m.cfg.RampStep
	if math.IsNaN(step) || math.IsInf(step, 0) || step == 0 {
		source.Rate = source.TargetRate
		source.Gain = source.TargetGain
		source.HighBandGain = source.TargetHighBand
		return
	}
	if step < 0 {
		step = -step
	}

	source.Rate = moveToward(source.Rate, source.TargetRate, step)
	source.Gain = moveToward(source.Gain, source.TargetGain, step)
	source.HighBandGain = moveToward(source.HighBandGain, source.TargetHighBand, step)
}

func moveToward(current, target, step float64) float64 {
	delta := target - current
	if math.Abs(delta) <= step {
		return target
	}
	if delta > 0 {
		next := current + step
		if next > target {
			return target
		}
		return next
	}
	next := current - step
	if next < target {
		return target
	}
	return next
}

func (m *DopplerAttenuationMixer) countPendingLocked() int {
	pending := 0
	for _, id := range m.order {
		if m.needsUpdateLocked(m.sources[id]) {
			pending++
		}
	}
	return pending
}

func clampFinite(value, minimum, maximum float64) float64 {
	if math.IsNaN(value) {
		return minimum
	}
	if minimum > maximum {
		minimum, maximum = maximum, minimum
	}
	if value < minimum {
		return minimum
	}
	if value > maximum {
		return maximum
	}
	return value
}

func isPositiveFinite(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0) && value > 0
}

func isFiniteNumber(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0)
}

func allFiniteVec3(value Vec3) bool {
	return isFiniteNumber(value.X) && isFiniteNumber(value.Y) && isFiniteNumber(value.Z)
}
