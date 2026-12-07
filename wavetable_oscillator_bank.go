package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering tones, starting voices and moving state
// through snapshots.
var (
	ErrInvalidRequest    = errors.New("invalid request")
	ErrToneExists        = errors.New("tone already registered")
	ErrToneNotFound      = errors.New("tone not found")
	ErrVoiceExists       = errors.New("voice already active")
	ErrVoiceNotFound     = errors.New("voice not found")
	ErrPolyphonyExceeded = errors.New("polyphony limit reached")
	ErrBadSnapshot       = errors.New("malformed oscillator snapshot")
)

// WavetableLayer is one band-limited octave layer of a tone.
type WavetableLayer struct {
	Octave  int
	Samples []float64
}

// OscillatorConfig carries the sample rate, polyphony and read bounds.
type OscillatorConfig struct {
	SampleRate          float64
	MaxVoices           int
	MaxWavetableSamples int
	ReadBudgetPerSample int
}

// ToneInfo describes a registered tone.
type ToneInfo struct {
	Name          string
	BaseFrequency float64
	Layers        int
}

// VoiceInfo describes one active voice.
type VoiceInfo struct {
	VoiceID    string
	Tone       string
	Frequency  float64
	Phase      float64
	AgeSamples int
}

// OscillatorStats reports registers and render work.
type OscillatorStats struct {
	Tones           int
	ActiveVoices    int
	RenderedSamples int
	RejectedNoteOns int
}

// WavetableOscillatorBank owns registered tones, active voices and their
// phase accumulators.
type WavetableOscillatorBank struct {
	cfg OscillatorConfig
	mu  sync.Mutex
}

// NewWavetableOscillatorBank builds an empty bank with the given limits.
func NewWavetableOscillatorBank(cfg OscillatorConfig) *WavetableOscillatorBank {
	return &WavetableOscillatorBank{cfg: cfg}
}

// Config returns the limits the bank was built with.
func (b *WavetableOscillatorBank) Config() OscillatorConfig {
	return b.cfg
}

// RegisterTone registers one tone with its octave layers.
func (b *WavetableOscillatorBank) RegisterTone(name string, baseFrequency float64, layers []WavetableLayer) error {
	return errNotImplemented
}

// ToneInfo returns the description of one registered tone.
func (b *WavetableOscillatorBank) ToneInfo(name string) (ToneInfo, bool) {
	return ToneInfo{}, false
}

// NoteOn starts one voice for a registered tone and returns its initial state.
func (b *WavetableOscillatorBank) NoteOn(tone, voiceID string, frequency float64) (VoiceInfo, error) {
	return VoiceInfo{}, errNotImplemented
}

// NoteOff removes one active voice and frees its polyphony slot.
func (b *WavetableOscillatorBank) NoteOff(voiceID string) error {
	return errNotImplemented
}

// Render produces the given number of mixed samples and advances all phases.
func (b *WavetableOscillatorBank) Render(samples int) ([]float64, error) {
	return nil, errNotImplemented
}

// VoiceInfo returns the current state of one active voice.
func (b *WavetableOscillatorBank) VoiceInfo(voiceID string) (VoiceInfo, bool) {
	return VoiceInfo{}, false
}

// ActiveVoices returns active voices in note-on order.
func (b *WavetableOscillatorBank) ActiveVoices() []VoiceInfo {
	return nil
}

// Stats reports tones, active voices, rendered samples and rejected note-ons.
func (b *WavetableOscillatorBank) Stats() OscillatorStats {
	return OscillatorStats{}
}

// Snapshot exports tones, voices, phases and render counters.
func (b *WavetableOscillatorBank) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole bank state from a snapshot.
func (b *WavetableOscillatorBank) Restore(data []byte) error {
	return errNotImplemented
}
