package task

import (
	"errors"
	"math"
	"testing"

	impl "gsb/batch66-go-game-av-02"
)

func baseOscConfig() impl.OscillatorConfig {
	return impl.OscillatorConfig{
		SampleRate:          32000,
		MaxVoices:           4,
		MaxWavetableSamples: 64,
		ReadBudgetPerSample: 2,
	}
}

func mustTone(t *testing.T, b *impl.WavetableOscillatorBank, name string, base float64, layers []impl.WavetableLayer) {
	t.Helper()
	if err := b.RegisterTone(name, base, layers); err != nil {
		t.Fatalf("RegisterTone(%q) failed: %v", name, err)
	}
}

func mustVoice(t *testing.T, b *impl.WavetableOscillatorBank, tone, voiceID string, frequency float64) impl.VoiceInfo {
	t.Helper()
	info, err := b.NoteOn(tone, voiceID, frequency)
	if err != nil {
		t.Fatalf("NoteOn(%q, %q, %v) failed: %v", tone, voiceID, frequency, err)
	}
	return info
}

func mustRender(t *testing.T, b *impl.WavetableOscillatorBank, samples int) []float64 {
	t.Helper()
	out, err := b.Render(samples)
	if err != nil {
		t.Fatalf("Render(%d) failed: %v", samples, err)
	}
	if len(out) != samples {
		t.Fatalf("Render(%d) returned %d samples", samples, len(out))
	}
	return out
}

func TestRegisterToneValidation(t *testing.T) {
	b := impl.NewWavetableOscillatorBank(baseOscConfig())
	good := []impl.WavetableLayer{{Octave: 0, Samples: []float64{1, 1, 1, 1}}}
	if err := b.RegisterTone(" ", 100, good); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank name error = %v, want ErrInvalidRequest", err)
	}
	if err := b.RegisterTone("tone", 0, good); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero base error = %v, want ErrInvalidRequest", err)
	}
	if err := b.RegisterTone("tone", 100, nil); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty layers error = %v, want ErrInvalidRequest", err)
	}
	if err := b.RegisterTone("tone", 100, []impl.WavetableLayer{{Octave: 0, Samples: []float64{1}}}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("short layer error = %v, want ErrInvalidRequest", err)
	}
	mismatch := []impl.WavetableLayer{
		{Octave: 0, Samples: []float64{1, 1}},
		{Octave: 1, Samples: []float64{1, 1, 1}},
	}
	if err := b.RegisterTone("tone", 100, mismatch); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("mismatched layer error = %v, want ErrInvalidRequest", err)
	}
	duplicateOctave := []impl.WavetableLayer{
		{Octave: 0, Samples: []float64{1, 1}},
		{Octave: 0, Samples: []float64{1, 1}},
	}
	if err := b.RegisterTone("tone", 100, duplicateOctave); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("duplicate octave error = %v, want ErrInvalidRequest", err)
	}
	if err := b.RegisterTone("tone", 100, []impl.WavetableLayer{{Octave: -1, Samples: []float64{1, 1}}}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative octave error = %v, want ErrInvalidRequest", err)
	}
	long := make([]float64, 65)
	for i := range long {
		long[i] = 1
	}
	if err := b.RegisterTone("tone", 100, []impl.WavetableLayer{{Octave: 0, Samples: long}}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("oversized layer error = %v, want ErrInvalidRequest", err)
	}
	mustTone(t, b, "tone", 100, good)
	if err := b.RegisterTone("tone", 100, good); !errors.Is(err, impl.ErrToneExists) {
		t.Fatalf("duplicate tone error = %v, want ErrToneExists", err)
	}
	if stats := b.Stats(); stats.Tones != 1 {
		t.Fatalf("tones = %d, want 1", stats.Tones)
	}
}

func TestToneInfoAndConfig(t *testing.T) {
	cfg := baseOscConfig()
	b := impl.NewWavetableOscillatorBank(cfg)
	if b.Config() != cfg {
		t.Fatalf("config = %+v, want %+v", b.Config(), cfg)
	}
	layers := []impl.WavetableLayer{
		{Octave: 0, Samples: []float64{1, 1, 1, 1}},
		{Octave: 1, Samples: []float64{1, -1, 1, -1}},
	}
	mustTone(t, b, "saw", 220, layers)
	info, ok := b.ToneInfo("saw")
	if !ok || info.Name != "saw" || info.BaseFrequency != 220 || info.Layers != 2 {
		t.Fatalf("ToneInfo = %+v/%v, want saw with two layers at 220", info, ok)
	}
	if _, ok := b.ToneInfo("ghost"); ok {
		t.Fatal("ToneInfo reported an unregistered tone")
	}
}

func TestNoteOnValidation(t *testing.T) {
	b := impl.NewWavetableOscillatorBank(baseOscConfig())
	mustTone(t, b, "quad", 100, []impl.WavetableLayer{{Octave: 0, Samples: []float64{0, 1, 0, -1}}})
	if _, err := b.NoteOn("ghost", "v1", 1000); !errors.Is(err, impl.ErrToneNotFound) {
		t.Fatalf("unknown tone error = %v, want ErrToneNotFound", err)
	}
	if _, err := b.NoteOn("quad", " ", 1000); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank voice error = %v, want ErrInvalidRequest", err)
	}
	for _, frequency := range []float64{0, -1, 16001} {
		if _, err := b.NoteOn("quad", "v1", frequency); !errors.Is(err, impl.ErrInvalidRequest) {
			t.Fatalf("frequency %v error = %v, want ErrInvalidRequest", frequency, err)
		}
	}
	info := mustVoice(t, b, "quad", "v1", 1000)
	if info.VoiceID != "v1" || info.Tone != "quad" || info.Frequency != 1000 {
		t.Fatalf("note-on info = %+v, want v1 on quad at 1000", info)
	}
	if info.Phase != 0 || info.AgeSamples != 0 {
		t.Fatalf("new voice phase/age = %v/%d, want zero", info.Phase, info.AgeSamples)
	}
	if _, err := b.NoteOn("quad", "v1", 1000); !errors.Is(err, impl.ErrVoiceExists) {
		t.Fatalf("duplicate voice error = %v, want ErrVoiceExists", err)
	}
}

func TestPolyphonyRejection(t *testing.T) {
	cfg := baseOscConfig()
	cfg.MaxVoices = 2
	b := impl.NewWavetableOscillatorBank(cfg)
	mustTone(t, b, "const", 100, []impl.WavetableLayer{{Octave: 0, Samples: []float64{1, 1, 1, 1}}})
	mustVoice(t, b, "const", "v1", 1000)
	mustVoice(t, b, "const", "v2", 1000)
	if _, err := b.NoteOn("const", "v3", 1000); !errors.Is(err, impl.ErrPolyphonyExceeded) {
		t.Fatalf("third voice error = %v, want ErrPolyphonyExceeded", err)
	}
	if voices := b.ActiveVoices(); len(voices) != 2 {
		t.Fatalf("active voices = %d, want the original two", len(voices))
	}
	if err := b.NoteOff("v1"); err != nil {
		t.Fatalf("NoteOff failed: %v", err)
	}
	mustVoice(t, b, "const", "v3", 1000)
	if voices := b.ActiveVoices(); len(voices) != 2 || voices[1].VoiceID != "v3" {
		t.Fatalf("voices after slot release = %+v, want v2 and v3", voices)
	}
	if stats := b.Stats(); stats.RejectedNoteOns != 1 {
		t.Fatalf("rejected note-ons = %d, want 1", stats.RejectedNoteOns)
	}
}

func TestNoteOffFreesVoice(t *testing.T) {
	b := impl.NewWavetableOscillatorBank(baseOscConfig())
	if err := b.NoteOff("ghost"); !errors.Is(err, impl.ErrVoiceNotFound) {
		t.Fatalf("unknown voice error = %v, want ErrVoiceNotFound", err)
	}
	mustTone(t, b, "const", 100, []impl.WavetableLayer{{Octave: 0, Samples: []float64{1, 1, 1, 1}}})
	mustVoice(t, b, "const", "v1", 1000)
	mustVoice(t, b, "const", "v2", 1000)
	if err := b.NoteOff("v1"); err != nil {
		t.Fatalf("NoteOff failed: %v", err)
	}
	voices := b.ActiveVoices()
	if len(voices) != 1 || voices[0].VoiceID != "v2" {
		t.Fatalf("voices after note-off = %+v, want only v2", voices)
	}
	if err := b.NoteOff("v1"); !errors.Is(err, impl.ErrVoiceNotFound) {
		t.Fatalf("second note-off error = %v, want ErrVoiceNotFound", err)
	}
	if stats := b.Stats(); stats.ActiveVoices != 1 {
		t.Fatalf("active voices = %d, want 1", stats.ActiveVoices)
	}
}

func TestPhaseAdvanceWraps(t *testing.T) {
	b := impl.NewWavetableOscillatorBank(baseOscConfig())
	mustTone(t, b, "quad", 100, []impl.WavetableLayer{{Octave: 0, Samples: []float64{0, 1, 0, -1}}})
	mustVoice(t, b, "quad", "v1", 8000)
	out := mustRender(t, b, 5)
	want := []float64{0, 1, 0, -1, 0}
	for i := range want {
		if math.Abs(out[i]-want[i]) > 1e-12 {
			t.Fatalf("sample %d = %v, want %v (full output %v)", i, out[i], want[i], out)
		}
	}
}

func TestPhaseInterpolation(t *testing.T) {
	b := impl.NewWavetableOscillatorBank(baseOscConfig())
	mustTone(t, b, "ramp", 100, []impl.WavetableLayer{{Octave: 0, Samples: []float64{0, 10, 0, -10}}})
	mustVoice(t, b, "ramp", "v1", 4000)
	out := mustRender(t, b, 9)
	want := []float64{0, 5, 10, 5, 0, -5, -10, -5, 0}
	for i := range want {
		if math.Abs(out[i]-want[i]) > 1e-12 {
			t.Fatalf("sample %d = %v, want %v (full output %v)", i, out[i], want[i], out)
		}
	}
}

func TestVoicesMixBySum(t *testing.T) {
	b := impl.NewWavetableOscillatorBank(baseOscConfig())
	mustTone(t, b, "const", 100, []impl.WavetableLayer{{Octave: 0, Samples: []float64{1, 1, 1, 1}}})
	mustVoice(t, b, "const", "v1", 1000)
	mustVoice(t, b, "const", "v2", 1000)
	out := mustRender(t, b, 4)
	for i, value := range out {
		if math.Abs(value-2) > 1e-12 {
			t.Fatalf("sample %d = %v, want 2 for two identical voices", i, value)
		}
	}
}

func TestLayerCrossfadeMidpoint(t *testing.T) {
	b := impl.NewWavetableOscillatorBank(baseOscConfig())
	layers := []impl.WavetableLayer{
		{Octave: 0, Samples: []float64{1, 1, 1, 1}},
		{Octave: 1, Samples: []float64{-1, -1, -1, -1}},
	}
	mustTone(t, b, "cross", 1000, layers)
	mustVoice(t, b, "cross", "v1", 1000*math.Sqrt2)
	out := mustRender(t, b, 1)
	if math.Abs(out[0]) > 1e-6 {
		t.Fatalf("midpoint crossfade sample = %v, want near zero", out[0])
	}
}

func TestReadBudgetUsesLowerLayer(t *testing.T) {
	cfg := baseOscConfig()
	cfg.ReadBudgetPerSample = 1
	b := impl.NewWavetableOscillatorBank(cfg)
	layers := []impl.WavetableLayer{
		{Octave: 0, Samples: []float64{1, 1, 1, 1}},
		{Octave: 1, Samples: []float64{-1, -1, -1, -1}},
	}
	mustTone(t, b, "cross", 1000, layers)
	mustVoice(t, b, "cross", "v1", 1000*math.Sqrt2)
	out := mustRender(t, b, 1)
	if math.Abs(out[0]-1) > 1e-12 {
		t.Fatalf("budget-limited sample = %v, want the lower layer value 1", out[0])
	}
}

func TestRenderValidationAndDeterminism(t *testing.T) {
	first := impl.NewWavetableOscillatorBank(baseOscConfig())
	second := impl.NewWavetableOscillatorBank(baseOscConfig())
	for _, b := range []*impl.WavetableOscillatorBank{first, second} {
		mustTone(t, b, "quad", 100, []impl.WavetableLayer{{Octave: 0, Samples: []float64{0, 1, 0, -1}}})
		mustVoice(t, b, "quad", "v1", 3000)
	}
	left := mustRender(t, first, 16)
	right := mustRender(t, second, 16)
	for i := range left {
		if math.Abs(left[i]-right[i]) > 1e-12 {
			t.Fatalf("sample %d diverged: %v vs %v", i, left[i], right[i])
		}
	}
	if _, err := first.Render(0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero render error = %v, want ErrInvalidRequest", err)
	}
	if _, err := first.Render(-2); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative render error = %v, want ErrInvalidRequest", err)
	}
	if stats := first.Stats(); stats.RenderedSamples != 16 {
		t.Fatalf("rendered samples = %d, want 16", stats.RenderedSamples)
	}
}

func TestSnapshotRestoreContinuesPhase(t *testing.T) {
	cfg := baseOscConfig()
	source := impl.NewWavetableOscillatorBank(cfg)
	mustTone(t, source, "quad", 100, []impl.WavetableLayer{{Octave: 0, Samples: []float64{0, 1, 0, -1}}})
	mustVoice(t, source, "quad", "v1", 8000)
	mustRender(t, source, 3)
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewWavetableOscillatorBank(cfg)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	info, ok := restored.VoiceInfo("v1")
	if !ok || info.Phase != 3 {
		t.Fatalf("restored voice = %+v/%v, want phase 3", info, ok)
	}
	if _, ok := restored.ToneInfo("quad"); !ok {
		t.Fatal("restored bank lost the registered tone")
	}
	left := mustRender(t, source, 5)
	right := mustRender(t, restored, 5)
	for i := range left {
		if math.Abs(left[i]-right[i]) > 1e-12 {
			t.Fatalf("sample %d after restore = %v, want %v", i, right[i], left[i])
		}
	}
	if source.Stats() != restored.Stats() {
		t.Fatalf("stats = %+v/%+v, want equal", source.Stats(), restored.Stats())
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	b := impl.NewWavetableOscillatorBank(baseOscConfig())
	mustTone(t, b, "quad", 100, []impl.WavetableLayer{{Octave: 0, Samples: []float64{0, 1, 0, -1}}})
	mustVoice(t, b, "quad", "v1", 8000)
	mustRender(t, b, 2)
	if err := b.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if err := b.Restore([]byte("junk")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	info, ok := b.VoiceInfo("v1")
	if !ok || info.Phase != 2 || info.AgeSamples != 2 {
		t.Fatalf("voice after bad restore = %+v/%v, want phase 2 and age 2", info, ok)
	}
	out := mustRender(t, b, 2)
	want := []float64{0, -1}
	for i := range want {
		if math.Abs(out[i]-want[i]) > 1e-12 {
			t.Fatalf("sample %d after bad restore = %v, want %v", i, out[i], want[i])
		}
	}
}

func TestStatsAndActiveVoiceOrder(t *testing.T) {
	b := impl.NewWavetableOscillatorBank(baseOscConfig())
	mustTone(t, b, "alpha", 100, []impl.WavetableLayer{{Octave: 0, Samples: []float64{1, 1, 1, 1}}})
	mustTone(t, b, "beta", 200, []impl.WavetableLayer{{Octave: 0, Samples: []float64{1, 1, 1, 1}}})
	mustVoice(t, b, "beta", "v1", 800)
	mustVoice(t, b, "alpha", "v2", 400)
	voices := b.ActiveVoices()
	if len(voices) != 2 || voices[0].VoiceID != "v1" || voices[1].VoiceID != "v2" {
		t.Fatalf("active voices = %+v, want note-on order v1 then v2", voices)
	}
	stats := b.Stats()
	if stats.Tones != 2 || stats.ActiveVoices != 2 || stats.RenderedSamples != 0 || stats.RejectedNoteOns != 0 {
		t.Fatalf("stats = %+v, want two tones and two voices", stats)
	}
	mustRender(t, b, 4)
	if stats := b.Stats(); stats.RenderedSamples != 4 {
		t.Fatalf("rendered samples = %d, want 4", stats.RenderedSamples)
	}
	if err := b.NoteOff("v1"); err != nil {
		t.Fatalf("NoteOff failed: %v", err)
	}
	if stats := b.Stats(); stats.ActiveVoices != 1 {
		t.Fatalf("active voices = %d, want 1", stats.ActiveVoices)
	}
}

func TestVoiceInfoTracksPhaseAndAge(t *testing.T) {
	b := impl.NewWavetableOscillatorBank(baseOscConfig())
	mustTone(t, b, "quad", 100, []impl.WavetableLayer{{Octave: 0, Samples: []float64{0, 1, 0, -1}}})
	mustVoice(t, b, "quad", "v1", 8000)
	mustRender(t, b, 3)
	info, ok := b.VoiceInfo("v1")
	if !ok {
		t.Fatal("VoiceInfo missed the active voice")
	}
	if info.Phase != 3 || info.AgeSamples != 3 {
		t.Fatalf("phase/age = %v/%d, want 3/3", info.Phase, info.AgeSamples)
	}
	if info.Frequency != 8000 || info.Tone != "quad" || info.VoiceID != "v1" {
		t.Fatalf("voice identity = %+v, want v1 on quad at 8000", info)
	}
	mustRender(t, b, 1)
	info, _ = b.VoiceInfo("v1")
	if info.Phase != 0 || info.AgeSamples != 4 {
		t.Fatalf("phase/age after wrap = %v/%d, want 0/4", info.Phase, info.AgeSamples)
	}
}
