package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering sources, updating poses and moving state
// through snapshots.
var (
	ErrInvalidRequest = errors.New("invalid request")
	ErrSourceExists   = errors.New("source already registered")
	ErrSourceNotFound = errors.New("source not found")
	ErrBadSnapshot    = errors.New("malformed mixer snapshot")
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

// DopplerAttenuationMixer owns registered sources, the listener pose and the
// per-frame rate and gain ramp state.
type DopplerAttenuationMixer struct {
	cfg MixerConfig
	mu  sync.Mutex
}

// NewDopplerAttenuationMixer builds an empty mixer with the given limits.
func NewDopplerAttenuationMixer(cfg MixerConfig) *DopplerAttenuationMixer {
	return &DopplerAttenuationMixer{cfg: cfg}
}

// Config returns the limits the mixer was built with.
func (m *DopplerAttenuationMixer) Config() MixerConfig {
	return m.cfg
}

// SetListener moves the listener to the given pose without advancing a frame.
func (m *DopplerAttenuationMixer) SetListener(pos, vel Vec3) error {
	return errNotImplemented
}

// RegisterSource adds one source with a reference gain.
func (m *DopplerAttenuationMixer) RegisterSource(id string, pos, vel Vec3, refGain float64) error {
	return errNotImplemented
}

// SetSourcePose rewrites the pose of a registered source.
func (m *DopplerAttenuationMixer) SetSourcePose(id string, pos, vel Vec3) error {
	return errNotImplemented
}

// RemoveSource removes a registered source.
func (m *DopplerAttenuationMixer) RemoveSource(id string) error {
	return errNotImplemented
}

// UpdateFrame advances one frame and ramps the sources selected by the budget.
func (m *DopplerAttenuationMixer) UpdateFrame() (FrameReport, error) {
	return FrameReport{}, errNotImplemented
}

// SourceState returns the current state of one source.
func (m *DopplerAttenuationMixer) SourceState(id string) (SourceState, bool) {
	return SourceState{}, false
}

// Sources returns the sources in registration order.
func (m *DopplerAttenuationMixer) Sources() []SourceState {
	return nil
}

// Stats reports sources, frames, updates, pending sources and budget hits.
func (m *DopplerAttenuationMixer) Stats() MixerStats {
	return MixerStats{}
}

// Frame returns the number of frames advanced so far.
func (m *DopplerAttenuationMixer) Frame() uint64 {
	return 0
}

// Snapshot exports the listener, source states and frame counter.
func (m *DopplerAttenuationMixer) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole mixer state from a snapshot.
func (m *DopplerAttenuationMixer) Restore(data []byte) error {
	return errNotImplemented
}
