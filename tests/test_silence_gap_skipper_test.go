package task

import (
	"errors"
	"testing"

	impl "gsb/batch66-go-game-av-04"
)

func baseSilenceConfig() impl.SilenceConfig {
	return impl.SilenceConfig{
		WindowSize:        100,
		SilenceThreshold:  0.01,
		ResumeThreshold:   0.5,
		MinSilenceSamples: 1000,
		EdgeMargin:        100,
		MaxWindowsPerScan: 1000,
		MaxRemoved:        1000000,
	}
}

func windowBlock(windows int, value float64) []float64 {
	out := make([]float64, windows*100)
	for i := range out {
		out[i] = value
	}
	return out
}

func joinAudio(parts ...[]float64) []float64 {
	total := 0
	for _, part := range parts {
		total += len(part)
	}
	out := make([]float64, 0, total)
	for _, part := range parts {
		out = append(out, part...)
	}
	return out
}

func mustLoadAudio(t *testing.T, s *impl.SilenceGapSkipper, samples []float64, sampleRate int) {
	t.Helper()
	if err := s.Load(samples, sampleRate); err != nil {
		t.Fatalf("Load failed: %v", err)
	}
}

func mustScan(t *testing.T, s *impl.SilenceGapSkipper) impl.ScanReport {
	t.Helper()
	report, err := s.Scan()
	if err != nil {
		t.Fatalf("Scan failed: %v", err)
	}
	return report
}

func mustRemap(t *testing.T, s *impl.SilenceGapSkipper, timestamp int) int {
	t.Helper()
	out, err := s.Remap(timestamp)
	if err != nil {
		t.Fatalf("Remap(%d) failed: %v", timestamp, err)
	}
	return out
}

func TestLoadValidation(t *testing.T) {
	audio := windowBlock(4, 1)
	cases := []struct {
		name    string
		config  impl.SilenceConfig
		samples []float64
		rate    int
	}{
		{"zero sample rate", baseSilenceConfig(), audio, 0},
		{"empty audio", baseSilenceConfig(), nil, 1000},
		{"zero window", func() impl.SilenceConfig { c := baseSilenceConfig(); c.WindowSize = 0; return c }(), audio, 1000},
		{"threshold order", func() impl.SilenceConfig {
			c := baseSilenceConfig()
			c.SilenceThreshold = 0.5
			c.ResumeThreshold = 0.5
			return c
		}(), audio, 1000},
		{"negative minimum", func() impl.SilenceConfig { c := baseSilenceConfig(); c.MinSilenceSamples = -1; return c }(), audio, 1000},
		{"negative margin", func() impl.SilenceConfig { c := baseSilenceConfig(); c.EdgeMargin = -1; return c }(), audio, 1000},
		{"zero scan budget", func() impl.SilenceConfig { c := baseSilenceConfig(); c.MaxWindowsPerScan = 0; return c }(), audio, 1000},
		{"negative removed bound", func() impl.SilenceConfig { c := baseSilenceConfig(); c.MaxRemoved = -1; return c }(), audio, 1000},
	}
	for _, tc := range cases {
		s := impl.NewSilenceGapSkipper(tc.config)
		if err := s.Load(tc.samples, tc.rate); !errors.Is(err, impl.ErrInvalidRequest) {
			t.Fatalf("%s error = %v, want ErrInvalidRequest", tc.name, err)
		}
	}
	s := impl.NewSilenceGapSkipper(baseSilenceConfig())
	mustLoadAudio(t, s, windowBlock(20, 1), 1000)
	if stats := s.Stats(); stats.Windows != 20 {
		t.Fatalf("windows = %d, want 20", stats.Windows)
	}
}

func TestScanRequiresLoadedAudio(t *testing.T) {
	s := impl.NewSilenceGapSkipper(baseSilenceConfig())
	if _, err := s.Scan(); !errors.Is(err, impl.ErrNoAudio) {
		t.Fatalf("scan without audio error = %v, want ErrNoAudio", err)
	}
	if _, err := s.Remap(0); !errors.Is(err, impl.ErrNoAudio) {
		t.Fatalf("remap without audio error = %v, want ErrNoAudio", err)
	}
	if s.Duration() != 0 || s.Cursor() != 0 {
		t.Fatalf("empty skipper duration/cursor = %d/%d, want 0/0", s.Duration(), s.Cursor())
	}
}

func TestCleanAudioKeepsTimeline(t *testing.T) {
	s := impl.NewSilenceGapSkipper(baseSilenceConfig())
	mustLoadAudio(t, s, windowBlock(20, 1), 1000)
	report := mustScan(t, s)
	if report.WindowsScanned != 20 || report.WindowsRemaining != 0 || report.GapsConfirmed != 0 || report.Removed != 0 {
		t.Fatalf("clean report = %+v, want twenty windows and no removal", report)
	}
	if !report.Completed || report.Incomplete {
		t.Fatalf("clean completion = %+v, want completed and not incomplete", report)
	}
	if gaps := s.Gaps(); len(gaps) != 0 {
		t.Fatalf("gaps = %+v, want none", gaps)
	}
	if s.RemovedTotal() != 0 || mustRemap(t, s, 1500) != 1500 {
		t.Fatalf("clean timeline changed: removed=%d", s.RemovedTotal())
	}
}

func TestSingleLongSilenceTrimsBothEdges(t *testing.T) {
	s := impl.NewSilenceGapSkipper(baseSilenceConfig())
	audio := joinAudio(windowBlock(10, 1), windowBlock(20, 0), windowBlock(10, 1))
	mustLoadAudio(t, s, audio, 1000)
	report := mustScan(t, s)
	if report.GapsConfirmed != 1 || report.Removed != 1800 || !report.Completed {
		t.Fatalf("report = %+v, want one gap and 1800 removed samples", report)
	}
	gaps := s.Gaps()
	if len(gaps) != 1 {
		t.Fatalf("gaps = %d, want 1", len(gaps))
	}
	gap := gaps[0]
	if gap.StartSample != 1000 || gap.EndSample != 3000 {
		t.Fatalf("gap bounds = %d..%d, want 1000..3000", gap.StartSample, gap.EndSample)
	}
	if gap.RemovedFrom != 1100 || gap.RemovedTo != 2900 || gap.Removed != 1800 {
		t.Fatalf("gap trim = %+v, want 1100..2900 removing 1800", gap)
	}
	if s.RemovedTotal() != 1800 {
		t.Fatalf("removed total = %d, want 1800", s.RemovedTotal())
	}
}

func TestHysteresisKeepsOneGap(t *testing.T) {
	s := impl.NewSilenceGapSkipper(baseSilenceConfig())
	audio := joinAudio(
		windowBlock(10, 1),
		windowBlock(5, 0),
		windowBlock(2, 0.1),
		windowBlock(3, 0),
		windowBlock(10, 1),
	)
	mustLoadAudio(t, s, audio, 1000)
	mustScan(t, s)
	gaps := s.Gaps()
	if len(gaps) != 1 {
		t.Fatalf("gaps = %+v, want one gap across the low-noise windows", gaps)
	}
	if gaps[0].StartSample != 1000 || gaps[0].EndSample != 2000 || gaps[0].Removed != 800 {
		t.Fatalf("gap = %+v, want 1000..2000 removing 800", gaps[0])
	}
}

func TestTwoGapsAccumulateRemoval(t *testing.T) {
	s := impl.NewSilenceGapSkipper(baseSilenceConfig())
	audio := joinAudio(
		windowBlock(10, 1), windowBlock(20, 0),
		windowBlock(10, 1), windowBlock(20, 0),
		windowBlock(10, 1),
	)
	mustLoadAudio(t, s, audio, 1000)
	mustScan(t, s)
	gaps := s.Gaps()
	if len(gaps) != 2 {
		t.Fatalf("gaps = %d, want 2", len(gaps))
	}
	if gaps[1].StartSample != 4000 || gaps[1].EndSample != 6000 || gaps[1].Removed != 1800 {
		t.Fatalf("second gap = %+v, want 4000..6000 removing 1800", gaps[1])
	}
	if s.RemovedTotal() != 3600 {
		t.Fatalf("removed total = %d, want 3600", s.RemovedTotal())
	}
	if got := mustRemap(t, s, 7000); got != 3400 {
		t.Fatalf("remap(7000) = %d, want 3400", got)
	}
	if got := mustRemap(t, s, 4500); got != 2300 {
		t.Fatalf("remap(4500) = %d, want 2300", got)
	}
}

func TestRemapHandlesBoundaries(t *testing.T) {
	s := impl.NewSilenceGapSkipper(baseSilenceConfig())
	audio := joinAudio(windowBlock(10, 1), windowBlock(20, 0), windowBlock(10, 1))
	mustLoadAudio(t, s, audio, 1000)
	mustScan(t, s)
	cases := []struct{ in, want int }{
		{0, 0},
		{1000, 1000},
		{1100, 1100},
		{2000, 1100},
		{2900, 1100},
		{3000, 1200},
		{4000, 2200},
	}
	for _, tc := range cases {
		if got := mustRemap(t, s, tc.in); got != tc.want {
			t.Fatalf("remap(%d) = %d, want %d", tc.in, got, tc.want)
		}
	}
	if _, err := s.Remap(-1); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative remap error = %v, want ErrInvalidRequest", err)
	}
	if _, err := s.Remap(4001); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("past-end remap error = %v, want ErrInvalidRequest", err)
	}
}

func TestRemapIsMonotonic(t *testing.T) {
	s := impl.NewSilenceGapSkipper(baseSilenceConfig())
	audio := joinAudio(windowBlock(10, 1), windowBlock(20, 0), windowBlock(10, 1))
	mustLoadAudio(t, s, audio, 1000)
	mustScan(t, s)
	previous := -1
	for timestamp := 0; timestamp <= 4000; timestamp += 25 {
		got := mustRemap(t, s, timestamp)
		if got < previous {
			t.Fatalf("remap(%d) = %d dropped below %d", timestamp, got, previous)
		}
		previous = got
	}
	if previous != 2200 {
		t.Fatalf("final remap = %d, want 2200", previous)
	}
}

func TestScanBudgetAdvancesCursor(t *testing.T) {
	cfg := baseSilenceConfig()
	cfg.MaxWindowsPerScan = 3
	budgeted := impl.NewSilenceGapSkipper(cfg)
	audio := joinAudio(windowBlock(10, 1), windowBlock(20, 0), windowBlock(10, 1))
	mustLoadAudio(t, budgeted, audio, 1000)
	calls := 0
	for {
		report := mustScan(t, budgeted)
		calls++
		if report.WindowsScanned > 3 {
			t.Fatalf("scan processed %d windows, budget is 3", report.WindowsScanned)
		}
		if report.Completed {
			break
		}
		if calls > 100 {
			t.Fatal("budgeted scan did not complete")
		}
	}
	if budgeted.Cursor() != 40 {
		t.Fatalf("cursor = %d, want 40", budgeted.Cursor())
	}
	control := impl.NewSilenceGapSkipper(baseSilenceConfig())
	mustLoadAudio(t, control, audio, 1000)
	mustScan(t, control)
	left := budgeted.Gaps()
	right := control.Gaps()
	if len(left) != len(right) {
		t.Fatalf("budgeted gaps = %d, want %d", len(left), len(right))
	}
	for i := range left {
		if left[i] != right[i] {
			t.Fatalf("gap %d = %+v, want %+v", i, left[i], right[i])
		}
	}
	if got, want := mustRemap(t, budgeted, 5000), mustRemap(t, control, 5000); got != want {
		t.Fatalf("budgeted remap = %d, want %d", got, want)
	}
}

func TestRemovalBoundStopsCompression(t *testing.T) {
	cfg := baseSilenceConfig()
	cfg.MaxRemoved = 1000
	s := impl.NewSilenceGapSkipper(cfg)
	audio := joinAudio(windowBlock(10, 1), windowBlock(20, 0), windowBlock(10, 1))
	mustLoadAudio(t, s, audio, 1000)
	report := mustScan(t, s)
	if !report.Incomplete || report.Completed {
		t.Fatalf("capped report = %+v, want incomplete and not completed", report)
	}
	if report.Removed != 1000 || report.WindowsRemaining <= 0 {
		t.Fatalf("capped report = %+v, want 1000 removed with remaining windows", report)
	}
	if s.RemovedTotal() != 1000 {
		t.Fatalf("removed total = %d, want 1000", s.RemovedTotal())
	}
	gaps := s.Gaps()
	if len(gaps) != 1 || gaps[0].Removed != 1000 {
		t.Fatalf("gaps = %+v, want one capped gap", gaps)
	}
	again := mustScan(t, s)
	if again.WindowsScanned != 0 || !again.Incomplete {
		t.Fatalf("scan after cap = %+v, want no progress and incomplete", again)
	}
	if stats := s.Stats(); !stats.Incomplete {
		t.Fatalf("stats = %+v, want the incomplete flag", stats)
	}
}

func TestSnapshotRestoreMidCandidate(t *testing.T) {
	cfg := baseSilenceConfig()
	cfg.MaxWindowsPerScan = 15
	audio := joinAudio(windowBlock(10, 1), windowBlock(20, 0), windowBlock(10, 1))
	source := impl.NewSilenceGapSkipper(cfg)
	mustLoadAudio(t, source, audio, 1000)
	mustScan(t, source)
	if source.Cursor() != 15 {
		t.Fatalf("cursor before snapshot = %d, want 15", source.Cursor())
	}
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewSilenceGapSkipper(cfg)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	for {
		report := mustScan(t, source)
		if report.Completed || report.Incomplete {
			break
		}
	}
	for {
		report := mustScan(t, restored)
		if report.Completed || report.Incomplete {
			break
		}
	}
	control := impl.NewSilenceGapSkipper(baseSilenceConfig())
	mustLoadAudio(t, control, audio, 1000)
	mustScan(t, control)
	got := restored.Gaps()
	want := control.Gaps()
	if len(got) != len(want) {
		t.Fatalf("restored gaps = %d, want %d", len(got), len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("restored gap %d = %+v, want %+v", i, got[i], want[i])
		}
	}
	if mustRemap(t, restored, 5000) != mustRemap(t, control, 5000) {
		t.Fatalf("restored remap = %d, want %d", mustRemap(t, restored, 5000), mustRemap(t, control, 5000))
	}
	if source.Gaps()[0] != restored.Gaps()[0] {
		t.Fatalf("split scans diverged: %+v vs %+v", source.Gaps()[0], restored.Gaps()[0])
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	cfg := baseSilenceConfig()
	cfg.MaxWindowsPerScan = 15
	s := impl.NewSilenceGapSkipper(cfg)
	audio := joinAudio(windowBlock(10, 1), windowBlock(20, 0), windowBlock(10, 1))
	mustLoadAudio(t, s, audio, 1000)
	mustScan(t, s)
	if err := s.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if err := s.Restore([]byte("junk")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if s.Cursor() != 15 {
		t.Fatalf("cursor after bad restore = %d, want 15", s.Cursor())
	}
	for {
		report := mustScan(t, s)
		if report.Completed || report.Incomplete {
			break
		}
	}
	if len(s.Gaps()) != 1 || s.Gaps()[0].Removed != 1800 {
		t.Fatalf("gaps after continuing = %+v, want one gap removing 1800", s.Gaps())
	}
}

func TestStatsAfterFullScan(t *testing.T) {
	s := impl.NewSilenceGapSkipper(baseSilenceConfig())
	audio := joinAudio(windowBlock(10, 1), windowBlock(20, 0), windowBlock(10, 1))
	mustLoadAudio(t, s, audio, 1000)
	mustScan(t, s)
	stats := s.Stats()
	if stats.Windows != 40 || stats.Scanned != 40 || stats.Scans != 1 {
		t.Fatalf("stats = %+v, want forty windows in one scan", stats)
	}
	if stats.Gaps != 1 || stats.RemovedTotal != 1800 || stats.Incomplete {
		t.Fatalf("stats = %+v, want one gap and 1800 removed", stats)
	}
}

func TestConfigDurationCursorAndRemovedTotal(t *testing.T) {
	cfg := baseSilenceConfig()
	s := impl.NewSilenceGapSkipper(cfg)
	if s.Config() != cfg {
		t.Fatalf("config = %+v, want %+v", s.Config(), cfg)
	}
	audio := joinAudio(windowBlock(10, 1), windowBlock(20, 0), windowBlock(10, 1))
	mustLoadAudio(t, s, audio, 1000)
	if s.Duration() != 4000 {
		t.Fatalf("duration = %d, want 4000", s.Duration())
	}
	mustScan(t, s)
	if s.Cursor() != 40 {
		t.Fatalf("cursor = %d, want 40", s.Cursor())
	}
	if s.RemovedTotal() != 1800 {
		t.Fatalf("removed total = %d, want 1800", s.RemovedTotal())
	}
}

func TestGapsReturnsCopy(t *testing.T) {
	s := impl.NewSilenceGapSkipper(baseSilenceConfig())
	audio := joinAudio(windowBlock(10, 1), windowBlock(20, 0), windowBlock(10, 1))
	mustLoadAudio(t, s, audio, 1000)
	mustScan(t, s)
	first := s.Gaps()
	if len(first) != 1 {
		t.Fatalf("gaps = %d, want 1", len(first))
	}
	first[0].Removed = -1
	first[0].StartSample = -1
	second := s.Gaps()
	if len(second) != 1 || second[0].Removed != 1800 || second[0].StartSample != 1000 {
		t.Fatalf("gaps after caller mutation = %+v, want the original interval", second)
	}
}
