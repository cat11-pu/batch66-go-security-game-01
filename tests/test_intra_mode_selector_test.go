package task

import (
	"errors"
	"slices"
	"testing"

	impl "gsb/batch66-go-game-av-03"
)

func baseSelectorConfig() impl.IntraSelectorConfig {
	return impl.IntraSelectorConfig{
		BlockSize:            2,
		ModePenalty:          1,
		MaxDecisionsPerFrame: 8,
	}
}

func flatPixels(width, height int) []int {
	pixels := make([]int, width*height)
	for i := range pixels {
		pixels[i] = 128
	}
	return pixels
}

func setPixel(pixels []int, width, x, y, value int) {
	pixels[y*width+x] = value
}

func mustLoad(t *testing.T, s *impl.IntraModeSelector, pixels []int, width, height int, coded []bool) {
	t.Helper()
	if err := s.LoadFrame(pixels, width, height, coded); err != nil {
		t.Fatalf("LoadFrame(%dx%d) failed: %v", width, height, err)
	}
}

func mustRun(t *testing.T, s *impl.IntraModeSelector) impl.FrameReport {
	t.Helper()
	report, err := s.RunFrame()
	if err != nil {
		t.Fatalf("RunFrame failed: %v", err)
	}
	return report
}

func mustDecision(t *testing.T, s *impl.IntraModeSelector, x, y int) impl.BlockDecision {
	t.Helper()
	decision, ok := s.Decision(x, y)
	if !ok {
		t.Fatalf("Decision(%d, %d) not found", x, y)
	}
	return decision
}

func TestLoadFrameValidation(t *testing.T) {
	s := impl.NewIntraModeSelector(baseSelectorConfig())
	if err := s.LoadFrame(make([]int, 16), 3, 4, nil); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("non-divisible width error = %v, want ErrInvalidRequest", err)
	}
	if err := s.LoadFrame(make([]int, 15), 4, 4, nil); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("pixel count error = %v, want ErrInvalidRequest", err)
	}
	if err := s.LoadFrame(make([]int, 16), 4, 4, make([]bool, 3)); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("mask length error = %v, want ErrInvalidRequest", err)
	}
	if err := s.LoadFrame(make([]int, 16), 0, 4, nil); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero width error = %v, want ErrInvalidRequest", err)
	}
	mustLoad(t, s, flatPixels(4, 4), 4, 4, nil)
	cols, rows := s.BlockGrid()
	if cols != 2 || rows != 2 {
		t.Fatalf("block grid = %dx%d, want 2x2", cols, rows)
	}
	stats := s.Stats()
	if stats.Frames != 1 || stats.Blocks != 4 {
		t.Fatalf("stats after load = %+v, want one frame with four blocks", stats)
	}
}

func TestNextBlockRequiresFrame(t *testing.T) {
	s := impl.NewIntraModeSelector(baseSelectorConfig())
	if _, err := s.NextBlock(); !errors.Is(err, impl.ErrNoFrame) {
		t.Fatalf("next without frame error = %v, want ErrNoFrame", err)
	}
	if _, err := s.RunFrame(); !errors.Is(err, impl.ErrNoFrame) {
		t.Fatalf("run without frame error = %v, want ErrNoFrame", err)
	}
	mustLoad(t, s, flatPixels(4, 4), 4, 4, nil)
	decision, err := s.NextBlock()
	if err != nil {
		t.Fatalf("first NextBlock failed: %v", err)
	}
	if decision.BlockX != 0 || decision.BlockY != 0 {
		t.Fatalf("first block = (%d,%d), want (0,0)", decision.BlockX, decision.BlockY)
	}
	report := mustRun(t, s)
	if report.Decided != 3 || !report.Completed {
		t.Fatalf("remaining report = %+v, want three more decisions and completion", report)
	}
}

func TestTopLeftBlockUsesDC(t *testing.T) {
	s := impl.NewIntraModeSelector(baseSelectorConfig())
	mustLoad(t, s, flatPixels(4, 4), 4, 4, nil)
	mustRun(t, s)
	decision := mustDecision(t, s, 0, 0)
	if decision.Mode != impl.ModeDC || decision.Cost != 0 || decision.Candidates != 1 {
		t.Fatalf("top-left decision = %+v, want DC with zero cost and one candidate", decision)
	}
	if decision.BudgetSkipped {
		t.Fatal("top-left block was marked budget skipped")
	}
}

func TestTopRowBlockPrefersHorizontal(t *testing.T) {
	s := impl.NewIntraModeSelector(baseSelectorConfig())
	pixels := flatPixels(4, 4)
	setPixel(pixels, 4, 1, 0, 0)
	setPixel(pixels, 4, 1, 1, 10)
	setPixel(pixels, 4, 2, 0, 0)
	setPixel(pixels, 4, 3, 0, 0)
	setPixel(pixels, 4, 2, 1, 10)
	setPixel(pixels, 4, 3, 1, 10)
	mustLoad(t, s, pixels, 4, 4, nil)
	mustRun(t, s)
	decision := mustDecision(t, s, 1, 0)
	if decision.Mode != impl.ModeHorizontal || decision.Candidates != 2 {
		t.Fatalf("top-row decision = %+v, want horizontal with two candidates", decision)
	}
}

func TestLeftColumnBlockPrefersVertical(t *testing.T) {
	s := impl.NewIntraModeSelector(baseSelectorConfig())
	pixels := flatPixels(4, 4)
	setPixel(pixels, 4, 0, 1, 0)
	setPixel(pixels, 4, 1, 1, 10)
	setPixel(pixels, 4, 0, 2, 0)
	setPixel(pixels, 4, 1, 2, 10)
	setPixel(pixels, 4, 0, 3, 0)
	setPixel(pixels, 4, 1, 3, 10)
	mustLoad(t, s, pixels, 4, 4, nil)
	mustRun(t, s)
	decision := mustDecision(t, s, 0, 1)
	if decision.Mode != impl.ModeVertical || decision.Candidates != 2 {
		t.Fatalf("left-column decision = %+v, want vertical with two candidates", decision)
	}
}

func TestInteriorBlockHasFiveCandidates(t *testing.T) {
	s := impl.NewIntraModeSelector(baseSelectorConfig())
	mustLoad(t, s, flatPixels(4, 4), 4, 4, nil)
	mustRun(t, s)
	want := []impl.IntraMode{impl.ModeDC, impl.ModeHorizontal, impl.ModeVertical, impl.ModeDiagonalDownRight, impl.ModeDiagonalDownLeft}
	if got := s.AvailableModes(1, 1); !slices.Equal(got, want) {
		t.Fatalf("interior candidates = %v, want %v", got, want)
	}
	if got := s.AvailableModes(0, 0); !slices.Equal(got, []impl.IntraMode{impl.ModeDC}) {
		t.Fatalf("corner candidates = %v, want only DC", got)
	}
	if got := s.AvailableModes(1, 0); !slices.Equal(got, []impl.IntraMode{impl.ModeDC, impl.ModeHorizontal}) {
		t.Fatalf("top-row candidates = %v, want DC and horizontal", got)
	}
	if got := s.AvailableModes(0, 1); !slices.Equal(got, []impl.IntraMode{impl.ModeDC, impl.ModeVertical}) {
		t.Fatalf("left-column candidates = %v, want DC and vertical", got)
	}
}

func TestInteriorHorizontalStripesChooseHorizontal(t *testing.T) {
	s := impl.NewIntraModeSelector(baseSelectorConfig())
	pixels := flatPixels(4, 4)
	setPixel(pixels, 4, 1, 1, 0)
	setPixel(pixels, 4, 2, 1, 0)
	setPixel(pixels, 4, 3, 1, 0)
	setPixel(pixels, 4, 1, 2, 0)
	setPixel(pixels, 4, 1, 3, 10)
	setPixel(pixels, 4, 2, 2, 0)
	setPixel(pixels, 4, 3, 2, 0)
	setPixel(pixels, 4, 2, 3, 10)
	setPixel(pixels, 4, 3, 3, 10)
	mustLoad(t, s, pixels, 4, 4, nil)
	mustRun(t, s)
	decision := mustDecision(t, s, 1, 1)
	if decision.Mode != impl.ModeHorizontal || decision.Cost != 1 {
		t.Fatalf("horizontal interior decision = %+v, want horizontal at cost 1", decision)
	}
}

func TestInteriorVerticalStripesChooseVertical(t *testing.T) {
	s := impl.NewIntraModeSelector(baseSelectorConfig())
	pixels := flatPixels(4, 4)
	setPixel(pixels, 4, 2, 1, 0)
	setPixel(pixels, 4, 3, 1, 10)
	setPixel(pixels, 4, 1, 2, 0)
	setPixel(pixels, 4, 1, 3, 0)
	setPixel(pixels, 4, 2, 2, 0)
	setPixel(pixels, 4, 3, 2, 10)
	setPixel(pixels, 4, 2, 3, 0)
	setPixel(pixels, 4, 3, 3, 10)
	mustLoad(t, s, pixels, 4, 4, nil)
	mustRun(t, s)
	decision := mustDecision(t, s, 1, 1)
	if decision.Mode != impl.ModeVertical || decision.Cost != 1 {
		t.Fatalf("vertical interior decision = %+v, want vertical at cost 1", decision)
	}
}

func TestInteriorDiagonalPatternChoosesDiagonal(t *testing.T) {
	s := impl.NewIntraModeSelector(baseSelectorConfig())
	pixels := flatPixels(4, 4)
	setPixel(pixels, 4, 2, 1, 0)
	setPixel(pixels, 4, 3, 1, 30)
	setPixel(pixels, 4, 1, 1, 0)
	setPixel(pixels, 4, 1, 2, 30)
	setPixel(pixels, 4, 1, 3, 0)
	setPixel(pixels, 4, 2, 2, 10)
	setPixel(pixels, 4, 3, 2, 20)
	setPixel(pixels, 4, 2, 3, 0)
	setPixel(pixels, 4, 3, 3, 10)
	mustLoad(t, s, pixels, 4, 4, nil)
	mustRun(t, s)
	decision := mustDecision(t, s, 1, 1)
	if decision.Mode != impl.ModeDiagonalDownRight || decision.Cost != 3 {
		t.Fatalf("diagonal interior decision = %+v, want down-right at cost 3", decision)
	}
}

func TestUncodedBlocksAreSkipped(t *testing.T) {
	s := impl.NewIntraModeSelector(baseSelectorConfig())
	coded := []bool{true, false, true, true}
	mustLoad(t, s, flatPixels(4, 4), 4, 4, coded)
	report := mustRun(t, s)
	if report.Blocks != 3 || report.Decided != 3 || report.BudgetSkipped != 0 || !report.Completed {
		t.Fatalf("report = %+v, want three analysed blocks", report)
	}
	if _, ok := s.Decision(1, 0); ok {
		t.Fatal("uncoded block produced a decision")
	}
	if decisions := s.Decisions(); len(decisions) != 3 {
		t.Fatalf("decisions = %d, want 3", len(decisions))
	}
	if stats := s.Stats(); stats.Blocks != 3 || stats.Decided != 3 {
		t.Fatalf("stats = %+v, want three coded blocks", stats)
	}
}

func TestFrameBudgetForcesDC(t *testing.T) {
	cfg := baseSelectorConfig()
	cfg.MaxDecisionsPerFrame = 2
	s := impl.NewIntraModeSelector(cfg)
	mustLoad(t, s, flatPixels(4, 4), 4, 4, nil)
	report := mustRun(t, s)
	if report.Blocks != 4 || report.Decided != 2 || report.BudgetSkipped != 2 || !report.Completed {
		t.Fatalf("report = %+v, want two analysed and two skipped blocks", report)
	}
	decisions := s.Decisions()
	if len(decisions) != 4 {
		t.Fatalf("decisions = %d, want 4", len(decisions))
	}
	for i := 0; i < 2; i++ {
		if decisions[i].BudgetSkipped {
			t.Fatalf("decision %d inside budget marked skipped", i)
		}
	}
	for i := 2; i < 4; i++ {
		got := decisions[i]
		if !got.BudgetSkipped || got.Mode != impl.ModeDC || got.Candidates != 1 || got.Cost != 0 {
			t.Fatalf("decision %d = %+v, want forced DC", i, got)
		}
	}
	stats := s.Stats()
	if stats.Decided != 2 || stats.BudgetSkipped != 2 {
		t.Fatalf("stats = %+v, want two analysed and two skipped", stats)
	}
}

func TestDecisionsAreDeterministic(t *testing.T) {
	first := impl.NewIntraModeSelector(baseSelectorConfig())
	second := impl.NewIntraModeSelector(baseSelectorConfig())
	pixels := flatPixels(4, 4)
	for i := range pixels {
		pixels[i] = (i*37 + 11) % 256
	}
	mustLoad(t, first, pixels, 4, 4, nil)
	mustLoad(t, second, pixels, 4, 4, nil)
	mustRun(t, first)
	mustRun(t, second)
	left := first.Decisions()
	right := second.Decisions()
	if len(left) != len(right) {
		t.Fatalf("decision counts = %d/%d, want equal", len(left), len(right))
	}
	for i := range left {
		if left[i] != right[i] {
			t.Fatalf("decision %d diverged: %+v vs %+v", i, left[i], right[i])
		}
	}
}

func TestSnapshotRestoreContinuesAtCursor(t *testing.T) {
	cfg := baseSelectorConfig()
	source := impl.NewIntraModeSelector(cfg)
	mustLoad(t, source, flatPixels(4, 4), 4, 4, nil)
	if _, err := source.NextBlock(); err != nil {
		t.Fatalf("NextBlock failed: %v", err)
	}
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewIntraModeSelector(cfg)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	report := mustRun(t, restored)
	if report.Decided != 3 {
		t.Fatalf("restored run decided = %d, want 3", report.Decided)
	}
	control := impl.NewIntraModeSelector(cfg)
	mustLoad(t, control, flatPixels(4, 4), 4, 4, nil)
	mustRun(t, control)
	got := restored.Decisions()
	want := control.Decisions()
	if len(got) != len(want) {
		t.Fatalf("restored decisions = %d, want %d", len(got), len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("restored decision %d = %+v, want %+v", i, got[i], want[i])
		}
	}
	if restored.Stats() != control.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), control.Stats())
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	s := impl.NewIntraModeSelector(baseSelectorConfig())
	mustLoad(t, s, flatPixels(4, 4), 4, 4, nil)
	if _, err := s.NextBlock(); err != nil {
		t.Fatalf("NextBlock failed: %v", err)
	}
	if err := s.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if err := s.Restore([]byte("junk")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if decisions := s.Decisions(); len(decisions) != 1 {
		t.Fatalf("decisions after bad restore = %d, want 1", len(decisions))
	}
	report := mustRun(t, s)
	if report.Decided != 3 {
		t.Fatalf("run after bad restore decided = %d, want 3", report.Decided)
	}
	if decisions := s.Decisions(); len(decisions) != 4 {
		t.Fatalf("decisions after completing = %d, want 4", len(decisions))
	}
}

func TestStatsConfigAndDecisionLookup(t *testing.T) {
	cfg := baseSelectorConfig()
	s := impl.NewIntraModeSelector(cfg)
	if s.Config() != cfg {
		t.Fatalf("config = %+v, want %+v", s.Config(), cfg)
	}
	mustLoad(t, s, flatPixels(4, 4), 4, 4, nil)
	mustRun(t, s)
	stats := s.Stats()
	if stats.Frames != 1 || stats.Blocks != 4 || stats.Decided != 4 || stats.BudgetSkipped != 0 {
		t.Fatalf("stats = %+v, want four decided blocks", stats)
	}
	decision := mustDecision(t, s, 1, 1)
	if decision.BlockX != 1 || decision.BlockY != 1 {
		t.Fatalf("decision coordinates = (%d,%d), want (1,1)", decision.BlockX, decision.BlockY)
	}
	if _, ok := s.Decision(2, 0); ok {
		t.Fatal("Decision reported an out-of-range block")
	}
	if decisions := s.Decisions(); len(decisions) != 4 {
		t.Fatalf("decisions = %d, want 4", len(decisions))
	}
}
