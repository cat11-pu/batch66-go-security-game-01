package task

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"sort"
	"strings"
	"sync"
)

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

type registeredLayer struct {
	octave  int
	samples []float64
}

type registeredTone struct {
	name          string
	baseFrequency float64
	layers        []registeredLayer
}

type activeVoice struct {
	id        string
	toneName  string
	frequency float64
	phase     float64
	age       int
}

// WavetableOscillatorBank owns registered tones, active voices and their
// phase accumulators.
type WavetableOscillatorBank struct {
	cfg OscillatorConfig
	mu  sync.Mutex

	tones     map[string]*registeredTone
	toneOrder []string

	voices     map[string]*activeVoice
	voiceOrder []string

	renderedSamples int
	rejectedNoteOns int
}

// NewWavetableOscillatorBank builds an empty bank with the given limits.
func NewWavetableOscillatorBank(cfg OscillatorConfig) *WavetableOscillatorBank {
	return &WavetableOscillatorBank{
		cfg:    cfg,
		tones:  make(map[string]*registeredTone),
		voices: make(map[string]*activeVoice),
	}
}

// Config returns the limits the bank was built with.
func (b *WavetableOscillatorBank) Config() OscillatorConfig {
	return b.cfg
}

// RegisterTone registers one tone with its octave layers.
func (b *WavetableOscillatorBank) RegisterTone(name string, baseFrequency float64, layers []WavetableLayer) error {
	if strings.TrimSpace(name) == "" || !(baseFrequency > 0) || len(layers) == 0 {
		return ErrInvalidRequest
	}

	tableLength := 0
	octaves := make(map[int]struct{}, len(layers))
	normalized := make([]registeredLayer, 0, len(layers))
	for _, layer := range layers {
		length := len(layer.Samples)
		if length < 2 || length > b.cfg.MaxWavetableSamples {
			return ErrInvalidRequest
		}
		if tableLength == 0 {
			tableLength = length
		} else if length != tableLength {
			return ErrInvalidRequest
		}
		if layer.Octave < 0 {
			return ErrInvalidRequest
		}
		if _, duplicated := octaves[layer.Octave]; duplicated {
			return ErrInvalidRequest
		}
		octaves[layer.Octave] = struct{}{}

		samples := make([]float64, length)
		copy(samples, layer.Samples)
		normalized = append(normalized, registeredLayer{octave: layer.Octave, samples: samples})
	}
	sort.SliceStable(normalized, func(i, j int) bool {
		return normalized[i].octave < normalized[j].octave
	})

	b.mu.Lock()
	defer b.mu.Unlock()
	if _, exists := b.tones[name]; exists {
		return ErrToneExists
	}
	b.tones[name] = &registeredTone{
		name:          name,
		baseFrequency: baseFrequency,
		layers:        normalized,
	}
	b.toneOrder = append(b.toneOrder, name)
	return nil
}

// ToneInfo returns the description of one registered tone.
func (b *WavetableOscillatorBank) ToneInfo(name string) (ToneInfo, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	tone, ok := b.tones[name]
	if !ok {
		return ToneInfo{}, false
	}
	return ToneInfo{
		Name:          tone.name,
		BaseFrequency: tone.baseFrequency,
		Layers:        len(tone.layers),
	}, true
}

// NoteOn starts one voice for a registered tone and returns its initial state.
func (b *WavetableOscillatorBank) NoteOn(toneName, voiceID string, frequency float64) (VoiceInfo, error) {
	if strings.TrimSpace(voiceID) == "" || !(frequency > 0) || frequency > b.cfg.SampleRate/2 {
		return VoiceInfo{}, ErrInvalidRequest
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	_, ok := b.tones[toneName]
	if !ok {
		return VoiceInfo{}, ErrToneNotFound
	}
	if _, exists := b.voices[voiceID]; exists {
		return VoiceInfo{}, ErrVoiceExists
	}
	if len(b.voices) >= b.cfg.MaxVoices {
		b.rejectedNoteOns++
		return VoiceInfo{}, ErrPolyphonyExceeded
	}

	voice := &activeVoice{
		id:        voiceID,
		toneName:  toneName,
		frequency: frequency,
		phase:     0,
		age:       0,
	}
	b.voices[voiceID] = voice
	b.voiceOrder = append(b.voiceOrder, voiceID)
	return VoiceInfo{
		VoiceID:    voice.id,
		Tone:       voice.toneName,
		Frequency:  voice.frequency,
		Phase:      voice.phase,
		AgeSamples: voice.age,
	}, nil
}

// NoteOff removes one active voice and frees its polyphony slot.
func (b *WavetableOscillatorBank) NoteOff(voiceID string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if _, ok := b.voices[voiceID]; !ok {
		return ErrVoiceNotFound
	}
	delete(b.voices, voiceID)
	for index, id := range b.voiceOrder {
		if id == voiceID {
			b.voiceOrder = append(b.voiceOrder[:index], b.voiceOrder[index+1:]...)
			break
		}
	}
	return nil
}

// Render produces the given number of mixed samples and advances all phases.
func (b *WavetableOscillatorBank) Render(samples int) ([]float64, error) {
	if samples <= 0 {
		return nil, ErrInvalidRequest
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	output := make([]float64, samples)
	for sampleIndex := 0; sampleIndex < samples; sampleIndex++ {
		mixed := 0.0
		for _, voiceID := range b.voiceOrder {
			voice := b.voices[voiceID]
			tone := b.tones[voice.toneName]
			mixed += b.renderVoiceSample(tone, voice)

			tableLength := len(tone.layers[0].samples)
			voice.phase = advancePhase(voice.phase, voice.frequency, tableLength, b.cfg.SampleRate)
			voice.age++
		}
		output[sampleIndex] = mixed
	}
	b.renderedSamples += samples
	return output, nil
}

// VoiceInfo returns the current state of one active voice.
func (b *WavetableOscillatorBank) VoiceInfo(voiceID string) (VoiceInfo, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	voice, ok := b.voices[voiceID]
	if !ok {
		return VoiceInfo{}, false
	}
	return VoiceInfo{
		VoiceID:    voice.id,
		Tone:       voice.toneName,
		Frequency:  voice.frequency,
		Phase:      voice.phase,
		AgeSamples: voice.age,
	}, true
}

// ActiveVoices returns active voices in note-on order.
func (b *WavetableOscillatorBank) ActiveVoices() []VoiceInfo {
	b.mu.Lock()
	defer b.mu.Unlock()
	voices := make([]VoiceInfo, 0, len(b.voiceOrder))
	for _, voiceID := range b.voiceOrder {
		voice := b.voices[voiceID]
		voices = append(voices, VoiceInfo{
			VoiceID:    voice.id,
			Tone:       voice.toneName,
			Frequency:  voice.frequency,
			Phase:      voice.phase,
			AgeSamples: voice.age,
		})
	}
	return voices
}

// Stats reports tones, active voices, rendered samples and rejected note-ons.
func (b *WavetableOscillatorBank) Stats() OscillatorStats {
	b.mu.Lock()
	defer b.mu.Unlock()
	return OscillatorStats{
		Tones:           len(b.tones),
		ActiveVoices:    len(b.voices),
		RenderedSamples: b.renderedSamples,
		RejectedNoteOns: b.rejectedNoteOns,
	}
}

// renderVoiceSample synthesizes one sample of one voice. The layer pair is
// chosen solely from the logarithmic position of the voice frequency against
// the tone base frequency; both layers share the voice phase accumulator.
func (b *WavetableOscillatorBank) renderVoiceSample(tone *registeredTone, voice *activeVoice) float64 {
	lower, upper, weight := resolveLayerPair(tone, voice.frequency)
	lowerValue := interpolateWavetable(lower.samples, voice.phase)
	if upper != nil && b.cfg.ReadBudgetPerSample >= 2 {
		upperValue := interpolateWavetable(upper.samples, voice.phase)
		return lowerValue*(1-weight) + upperValue*weight
	}
	return lowerValue
}

// resolveLayerPair brackets the logarithmic position between layer octave
// anchors. The returned weight is the upper layer contribution in [0, 1].
// An exact anchor resolves to that anchor layer as the lower member of the
// next bracket with weight zero, so a boundary always selects the lower layer.
func resolveLayerPair(tone *registeredTone, frequency float64) (*registeredLayer, *registeredLayer, float64) {
	layers := tone.layers
	count := len(layers)
	position := math.Log2(frequency / tone.baseFrequency)

	insert := sort.Search(count, func(index int) bool {
		return float64(layers[index].octave) > position
	})
	switch {
	case insert == 0:
		return &layers[0], nil, 0
	case insert == count:
		return &layers[count-1], nil, 0
	default:
		lower := &layers[insert-1]
		upper := &layers[insert]
		lowerAnchor := float64(lower.octave)
		upperAnchor := float64(upper.octave)
		weight := (position - lowerAnchor) / (upperAnchor - lowerAnchor)
		if weight < 0 {
			weight = 0
		} else if weight > 1 {
			weight = 1
		}
		return lower, upper, weight
	}
}

// advancePhase moves the phase in wavetable-index units by frequency times
// table length over the sample rate and wraps modulo the real table length,
// keeping the fractional remainder. Non-power-of-two lengths are handled
// identically.
func advancePhase(phase, frequency float64, tableLength int, sampleRate float64) float64 {
	length := float64(tableLength)
	phase += frequency * length / sampleRate
	if phase >= length {
		phase = math.Mod(phase, length)
	}
	if phase < 0 {
		phase += length
	}
	return phase
}

// interpolateWavetable reads the floor index and its wrapped next index and
// linearly interpolates by the fractional phase.
func interpolateWavetable(table []float64, phase float64) float64 {
	length := len(table)
	floor := math.Floor(phase)
	index := int(floor)
	fraction := phase - floor
	if index < 0 {
		index = 0
	} else if index >= length {
		index = length - 1
	}
	next := index + 1
	if next >= length {
		next = 0
	}
	return table[index]*(1-fraction) + table[next]*fraction
}

const snapshotMagic = "GSBWTB"
const snapshotVersion uint16 = 1

type snapshotState struct {
	renderedSamples int
	rejectedNoteOns int
	tones           map[string]*registeredTone
	toneOrder       []string
	voices          map[string]*activeVoice
	voiceOrder      []string
}

type snapshotWriter struct {
	buffer *bytes.Buffer
}

func (w *snapshotWriter) writeUint16(value uint16) {
	var encoded [2]byte
	binary.LittleEndian.PutUint16(encoded[:], value)
	w.buffer.Write(encoded[:])
}

func (w *snapshotWriter) writeUint32(value uint32) {
	var encoded [4]byte
	binary.LittleEndian.PutUint32(encoded[:], value)
	w.buffer.Write(encoded[:])
}

func (w *snapshotWriter) writeUint64(value uint64) {
	var encoded [8]byte
	binary.LittleEndian.PutUint64(encoded[:], value)
	w.buffer.Write(encoded[:])
}

func (w *snapshotWriter) writeInt64(value int64) {
	w.writeUint64(uint64(value))
}

func (w *snapshotWriter) writeFloat64(value float64) {
	w.writeUint64(math.Float64bits(value))
}

func (w *snapshotWriter) writeText(value string) {
	w.writeUint32(uint32(len(value)))
	w.buffer.WriteString(value)
}

// Snapshot exports tones, voices, phases and render counters.
func (b *WavetableOscillatorBank) Snapshot() ([]byte, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	writer := &snapshotWriter{buffer: &bytes.Buffer{}}
	writer.buffer.WriteString(snapshotMagic)
	writer.writeUint16(snapshotVersion)
	writer.writeInt64(int64(b.renderedSamples))
	writer.writeInt64(int64(b.rejectedNoteOns))

	writer.writeUint32(uint32(len(b.toneOrder)))
	for _, toneName := range b.toneOrder {
		tone := b.tones[toneName]
		writer.writeText(tone.name)
		writer.writeFloat64(tone.baseFrequency)
		writer.writeUint32(uint32(len(tone.layers)))
		for _, layer := range tone.layers {
			writer.writeInt64(int64(layer.octave))
			writer.writeUint32(uint32(len(layer.samples)))
			for _, sample := range layer.samples {
				writer.writeFloat64(sample)
			}
		}
	}

	writer.writeUint32(uint32(len(b.voiceOrder)))
	for _, voiceID := range b.voiceOrder {
		voice := b.voices[voiceID]
		writer.writeText(voice.id)
		writer.writeText(voice.toneName)
		writer.writeFloat64(voice.frequency)
		writer.writeFloat64(voice.phase)
		writer.writeInt64(int64(voice.age))
	}

	return writer.buffer.Bytes(), nil
}

type snapshotReader struct {
	reader *bytes.Reader
}

func (r *snapshotReader) readFull(length int) ([]byte, error) {
	buffer := make([]byte, length)
	if _, err := io.ReadFull(r.reader, buffer); err != nil {
		return nil, err
	}
	return buffer, nil
}

func (r *snapshotReader) readUint16() (uint16, error) {
	buffer, err := r.readFull(2)
	if err != nil {
		return 0, err
	}
	return binary.LittleEndian.Uint16(buffer), nil
}

func (r *snapshotReader) readUint32() (uint32, error) {
	buffer, err := r.readFull(4)
	if err != nil {
		return 0, err
	}
	return binary.LittleEndian.Uint32(buffer), nil
}

func (r *snapshotReader) readUint64() (uint64, error) {
	buffer, err := r.readFull(8)
	if err != nil {
		return 0, err
	}
	return binary.LittleEndian.Uint64(buffer), nil
}

func (r *snapshotReader) readInt64() (int64, error) {
	value, err := r.readUint64()
	return int64(value), err
}

func (r *snapshotReader) readFloat64() (float64, error) {
	value, err := r.readUint64()
	return math.Float64frombits(value), err
}

func (r *snapshotReader) readText() (string, error) {
	length, err := r.readUint32()
	if err != nil {
		return "", err
	}
	if length > 1<<20 {
		return "", ErrBadSnapshot
	}
	buffer, err := r.readFull(int(length))
	if err != nil {
		return "", err
	}
	return string(buffer), nil
}

func decodeSnapshot(data []byte, cfg OscillatorConfig) (*snapshotState, error) {
	reader := &snapshotReader{reader: bytes.NewReader(data)}

	magic, err := reader.readFull(len(snapshotMagic))
	if err != nil || string(magic) != snapshotMagic {
		return nil, ErrBadSnapshot
	}
	version, err := reader.readUint16()
	if err != nil || version != snapshotVersion {
		return nil, ErrBadSnapshot
	}

	rendered, err := reader.readInt64()
	if err != nil || rendered < 0 {
		return nil, ErrBadSnapshot
	}
	rejected, err := reader.readInt64()
	if err != nil || rejected < 0 {
		return nil, ErrBadSnapshot
	}

	state := &snapshotState{
		tones:  make(map[string]*registeredTone),
		voices: make(map[string]*activeVoice),
	}

	toneCount, err := reader.readUint32()
	if err != nil || toneCount > 1<<20 {
		return nil, ErrBadSnapshot
	}
	for toneIndex := uint32(0); toneIndex < toneCount; toneIndex++ {
		name, err := reader.readText()
		if err != nil || strings.TrimSpace(name) == "" {
			return nil, ErrBadSnapshot
		}
		baseFrequency, err := reader.readFloat64()
		if err != nil || !(baseFrequency > 0) {
			return nil, ErrBadSnapshot
		}
		layerCount, err := reader.readUint32()
		if err != nil || layerCount == 0 || layerCount > 1<<16 {
			return nil, ErrBadSnapshot
		}

		tone := &registeredTone{name: name, baseFrequency: baseFrequency}
		tableLength := 0
		octaves := make(map[int]struct{}, layerCount)
		for layerIndex := uint32(0); layerIndex < layerCount; layerIndex++ {
			octaveValue, err := reader.readInt64()
			if err != nil || octaveValue < 0 {
				return nil, ErrBadSnapshot
			}
			sampleCount32, err := reader.readUint32()
			if err != nil {
				return nil, ErrBadSnapshot
			}
			sampleCount := int(sampleCount32)
			if sampleCount < 2 || sampleCount > 1<<24 {
				return nil, ErrBadSnapshot
			}
			if cfg.MaxWavetableSamples > 0 && sampleCount > cfg.MaxWavetableSamples {
				return nil, ErrBadSnapshot
			}
			if tableLength == 0 {
				tableLength = sampleCount
			} else if sampleCount != tableLength {
				return nil, ErrBadSnapshot
			}
			octave := int(octaveValue)
			if _, duplicated := octaves[octave]; duplicated {
				return nil, ErrBadSnapshot
			}
			octaves[octave] = struct{}{}

			samples := make([]float64, sampleCount)
			for sampleIndex := range samples {
				samples[sampleIndex], err = reader.readFloat64()
				if err != nil {
					return nil, ErrBadSnapshot
				}
			}
			tone.layers = append(tone.layers, registeredLayer{octave: octave, samples: samples})
		}
		sort.SliceStable(tone.layers, func(i, j int) bool {
			return tone.layers[i].octave < tone.layers[j].octave
		})
		if _, exists := state.tones[name]; exists {
			return nil, ErrBadSnapshot
		}
		state.tones[name] = tone
		state.toneOrder = append(state.toneOrder, name)
	}

	voiceCount, err := reader.readUint32()
	if err != nil || voiceCount > 1<<20 {
		return nil, ErrBadSnapshot
	}
	for voiceIndex := uint32(0); voiceIndex < voiceCount; voiceIndex++ {
		voiceID, err := reader.readText()
		if err != nil || strings.TrimSpace(voiceID) == "" {
			return nil, ErrBadSnapshot
		}
		toneName, err := reader.readText()
		if err != nil {
			return nil, ErrBadSnapshot
		}
		tone, ok := state.tones[toneName]
		if !ok {
			return nil, ErrBadSnapshot
		}
		frequency, err := reader.readFloat64()
		if err != nil || !(frequency > 0) || frequency > cfg.SampleRate/2 {
			return nil, ErrBadSnapshot
		}
		phase, err := reader.readFloat64()
		if err != nil || math.IsNaN(phase) || math.IsInf(phase, 0) || phase < 0 || phase >= float64(len(tone.layers[0].samples)) {
			return nil, ErrBadSnapshot
		}
		age, err := reader.readInt64()
		if err != nil || age < 0 {
			return nil, ErrBadSnapshot
		}
		if _, duplicated := state.voices[voiceID]; duplicated {
			return nil, ErrBadSnapshot
		}
		state.voices[voiceID] = &activeVoice{
			id:        voiceID,
			toneName:  toneName,
			frequency: frequency,
			phase:     phase,
			age:       int(age),
		}
		state.voiceOrder = append(state.voiceOrder, voiceID)
	}

	if reader.reader.Len() != 0 {
		return nil, ErrBadSnapshot
	}
	if cfg.MaxVoices > 0 && len(state.voices) > cfg.MaxVoices {
		return nil, ErrBadSnapshot
	}

	state.renderedSamples = int(rendered)
	state.rejectedNoteOns = int(rejected)
	return state, nil
}

// Restore replaces the whole bank state from a snapshot. A malformed or
// unrecognized payload leaves the current state untouched.
func (b *WavetableOscillatorBank) Restore(data []byte) error {
	state, err := decodeSnapshot(data, b.cfg)
	if err != nil {
		return ErrBadSnapshot
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	b.tones = state.tones
	b.toneOrder = state.toneOrder
	b.voices = state.voices
	b.voiceOrder = state.voiceOrder
	b.renderedSamples = state.renderedSamples
	b.rejectedNoteOns = state.rejectedNoteOns
	return nil
}
