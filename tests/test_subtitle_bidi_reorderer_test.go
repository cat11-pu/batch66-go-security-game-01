package task

import (
	"errors"
	"testing"

	impl "gsb/batch66-go-game-av-05"
)

const (
	rle = "\u202B"
	pdf = "\u202C"
	lre = "\u202A"
)

func baseBidiConfig() impl.BidiConfig {
	return impl.BidiConfig{MaxDepth: 8, MaxRunesPerLine: 200}
}

func mustLoadLine(t *testing.T, r *impl.SubtitleBidiReorderer, line string) {
	t.Helper()
	if err := r.LoadLine(line); err != nil {
		t.Fatalf("LoadLine(%q) failed: %v", line, err)
	}
}

func mustFinish(t *testing.T, r *impl.SubtitleBidiReorderer) impl.ReorderResult {
	t.Helper()
	result, err := r.Finish()
	if err != nil {
		t.Fatalf("Finish failed: %v", err)
	}
	return result
}

func stepToEnd(t *testing.T, r *impl.SubtitleBidiReorderer) {
	t.Helper()
	for i := 0; i < 1000; i++ {
		report, err := r.Step()
		if err != nil {
			t.Fatalf("Step failed: %v", err)
		}
		if report.Done {
			return
		}
	}
	t.Fatal("line did not finish stepping")
}

func mustReorder(t *testing.T, r *impl.SubtitleBidiReorderer, line string) impl.ReorderResult {
	t.Helper()
	result, err := r.ReorderLine(line)
	if err != nil {
		t.Fatalf("ReorderLine(%q) failed: %v", line, err)
	}
	return result
}

func TestClassifyRuneClasses(t *testing.T) {
	r := impl.NewSubtitleBidiReorderer(baseBidiConfig())
	cases := []struct {
		ch   rune
		want impl.CharClass
	}{
		{'a', impl.ClassLTR},
		{'Z', impl.ClassLTR},
		{'א', impl.ClassRTL},
		{'ا', impl.ClassRTL},
		{'1', impl.ClassDigit},
		{'٠', impl.ClassDigit},
		{' ', impl.ClassNeutral},
		{',', impl.ClassNeutral},
		{'/', impl.ClassNeutral},
		{'\u202B', impl.ClassControl},
		{'\u202C', impl.ClassControl},
		{'\u202D', impl.ClassControl},
	}
	for _, tc := range cases {
		if got := r.ClassifyRune(tc.ch); got != tc.want {
			t.Fatalf("ClassifyRune(%q) = %v, want %v", tc.ch, got, tc.want)
		}
	}
}

func TestMirrorRunePairs(t *testing.T) {
	r := impl.NewSubtitleBidiReorderer(baseBidiConfig())
	pairs := []struct{ in, out rune }{
		{'(', ')'},
		{')', '('},
		{'[', ']'},
		{']', '['},
		{'{', '}'},
		{'}', '{'},
		{'<', '>'},
		{'>', '<'},
	}
	for _, pair := range pairs {
		got, ok := r.MirrorRune(pair.in)
		if !ok || got != pair.out {
			t.Fatalf("MirrorRune(%q) = %q/%v, want %q/true", pair.in, got, ok, pair.out)
		}
	}
	if _, ok := r.MirrorRune('a'); ok {
		t.Fatal("MirrorRune reported a mirror for a plain letter")
	}
	if _, ok := r.MirrorRune('א'); ok {
		t.Fatal("MirrorRune reported a mirror for a Hebrew letter")
	}
}

func TestStepAndFinishRequireLine(t *testing.T) {
	cfg := baseBidiConfig()
	r := impl.NewSubtitleBidiReorderer(cfg)
	if r.Config() != cfg {
		t.Fatalf("config = %+v, want %+v", r.Config(), cfg)
	}
	if _, err := r.Step(); !errors.Is(err, impl.ErrNoLine) {
		t.Fatalf("step without line error = %v, want ErrNoLine", err)
	}
	if _, err := r.Finish(); !errors.Is(err, impl.ErrNoLine) {
		t.Fatalf("finish without line error = %v, want ErrNoLine", err)
	}
}

func TestFinishRequiresAllRunes(t *testing.T) {
	r := impl.NewSubtitleBidiReorderer(baseBidiConfig())
	mustLoadLine(t, r, "abc")
	if _, err := r.Step(); err != nil {
		t.Fatalf("first Step failed: %v", err)
	}
	if _, err := r.Finish(); !errors.Is(err, impl.ErrLineIncomplete) {
		t.Fatalf("early finish error = %v, want ErrLineIncomplete", err)
	}
	stepToEnd(t, r)
	result := mustFinish(t, r)
	if result.Visual != "abc" || result.Base != impl.DirLTR {
		t.Fatalf("result = %+v, want abc in LTR", result)
	}
}

func TestPureLTRLineUnchanged(t *testing.T) {
	r := impl.NewSubtitleBidiReorderer(baseBidiConfig())
	result := mustReorder(t, r, "abc def")
	if result.Visual != "abc def" || result.Base != impl.DirLTR {
		t.Fatalf("result = %+v, want the original LTR line", result)
	}
	if result.Runes != 7 || result.Mirrored != 0 || result.MaxDepth != 0 {
		t.Fatalf("result = %+v, want seven runes and no mirrors", result)
	}
	stats := r.Stats()
	if stats.Lines != 1 || stats.Runes != 7 {
		t.Fatalf("stats = %+v, want one line with seven runes", stats)
	}
}

func TestLTRBaseMixedLine(t *testing.T) {
	r := impl.NewSubtitleBidiReorderer(baseBidiConfig())
	result := mustReorder(t, r, "abc אבג")
	if result.Visual != "abc גבא" {
		t.Fatalf("visual = %q, want %q", result.Visual, "abc גבא")
	}
	if result.Base != impl.DirLTR {
		t.Fatalf("base = %v, want LTR", result.Base)
	}
}

func TestRTLBaseMixedLine(t *testing.T) {
	r := impl.NewSubtitleBidiReorderer(baseBidiConfig())
	result := mustReorder(t, r, "אבג abc")
	if result.Visual != "abc גבא" {
		t.Fatalf("visual = %q, want %q", result.Visual, "abc גבא")
	}
	if result.Base != impl.DirRTL {
		t.Fatalf("base = %v, want RTL", result.Base)
	}
}

func TestDigitsKeepOrderInRTL(t *testing.T) {
	r := impl.NewSubtitleBidiReorderer(baseBidiConfig())
	result := mustReorder(t, r, "אבג 123")
	if result.Visual != "123 גבא" {
		t.Fatalf("visual = %q, want %q", result.Visual, "123 גבא")
	}
	if result.Base != impl.DirRTL {
		t.Fatalf("base = %v, want RTL", result.Base)
	}
}

func TestBracketsMirrorInRTL(t *testing.T) {
	r := impl.NewSubtitleBidiReorderer(baseBidiConfig())
	result := mustReorder(t, r, "אב(גד)")
	if result.Visual != "(דג)בא" {
		t.Fatalf("visual = %q, want %q", result.Visual, "(דג)בא")
	}
	if result.Mirrored != 2 {
		t.Fatalf("mirrored = %d, want 2", result.Mirrored)
	}
	if stats := r.Stats(); stats.Mirrored != 2 {
		t.Fatalf("stats mirrored = %d, want 2", stats.Mirrored)
	}
}

func TestEmbeddingChangesDirection(t *testing.T) {
	r := impl.NewSubtitleBidiReorderer(baseBidiConfig())
	line := "abc " + rle + "אבג" + pdf + " def"
	result := mustReorder(t, r, line)
	if result.Visual != "abc גבא def" {
		t.Fatalf("visual = %q, want %q", result.Visual, "abc גבא def")
	}
	if result.Base != impl.DirLTR {
		t.Fatalf("base = %v, want LTR", result.Base)
	}
	if result.MaxDepth != 1 {
		t.Fatalf("max depth = %d, want 1", result.MaxDepth)
	}
}

func TestNestedEmbeddingOrder(t *testing.T) {
	r := impl.NewSubtitleBidiReorderer(baseBidiConfig())
	line := "x" + rle + "אב" + lre + "cd" + pdf + "ג" + pdf + "!"
	result := mustReorder(t, r, line)
	if result.Visual != "xגcdבא!" {
		t.Fatalf("visual = %q, want %q", result.Visual, "xגcdבא!")
	}
	if result.Base != impl.DirLTR {
		t.Fatalf("base = %v, want LTR", result.Base)
	}
}

func TestUnpairedTerminatorIgnored(t *testing.T) {
	r := impl.NewSubtitleBidiReorderer(baseBidiConfig())
	result := mustReorder(t, r, "abc"+pdf+"def")
	if result.Visual != "abcdef" {
		t.Fatalf("visual = %q, want %q", result.Visual, "abcdef")
	}
	if result.Base != impl.DirLTR {
		t.Fatalf("base = %v, want LTR", result.Base)
	}
}

func TestDepthBoundTreatsControlAsNeutral(t *testing.T) {
	cfg := baseBidiConfig()
	cfg.MaxDepth = 1
	r := impl.NewSubtitleBidiReorderer(cfg)
	line := rle + "א" + rle + "ב" + pdf + pdf
	result := mustReorder(t, r, line)
	if result.MaxDepth != 1 {
		t.Fatalf("max depth = %d, want 1", result.MaxDepth)
	}
	if result.Runes != 6 {
		t.Fatalf("runes = %d, want 6", result.Runes)
	}
	if stats := r.Stats(); stats.Lines != 1 {
		t.Fatalf("stats = %+v, want one finished line", stats)
	}
}

func TestLineLengthBound(t *testing.T) {
	cfg := baseBidiConfig()
	cfg.MaxRunesPerLine = 4
	r := impl.NewSubtitleBidiReorderer(cfg)
	if err := r.LoadLine("abcde"); !errors.Is(err, impl.ErrLineTooLong) {
		t.Fatalf("overlong load error = %v, want ErrLineTooLong", err)
	}
	if stats := r.Stats(); stats.Rejected != 1 {
		t.Fatalf("rejected = %d, want 1", stats.Rejected)
	}
	mustLoadLine(t, r, "abcd")
	stepToEnd(t, r)
	if result := mustFinish(t, r); result.Visual != "abcd" {
		t.Fatalf("visual = %q, want abcd", result.Visual)
	}
	if _, err := r.ReorderLine("abcde"); !errors.Is(err, impl.ErrLineTooLong) {
		t.Fatalf("overlong reorder error = %v, want ErrLineTooLong", err)
	}
}

func TestSnapshotRestoreMidLine(t *testing.T) {
	cfg := baseBidiConfig()
	line := "abc " + rle + "אבג" + pdf + " def"
	source := impl.NewSubtitleBidiReorderer(cfg)
	mustLoadLine(t, source, line)
	for i := 0; i < 6; i++ {
		if _, err := source.Step(); err != nil {
			t.Fatalf("Step %d failed: %v", i, err)
		}
	}
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewSubtitleBidiReorderer(cfg)
	if err := restored.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if err := restored.Restore([]byte("junk")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	stepToEnd(t, restored)
	got := mustFinish(t, restored)
	control := impl.NewSubtitleBidiReorderer(cfg)
	want := mustReorder(t, control, line)
	if got.Visual != want.Visual || got.Base != want.Base || got.Mirrored != want.Mirrored {
		t.Fatalf("restored result = %+v, want %+v", got, want)
	}
	if len(got.Runs) != len(want.Runs) {
		t.Fatalf("restored runs = %d, want %d", len(got.Runs), len(want.Runs))
	}
	if got.Runes != want.Runes || got.MaxDepth != want.MaxDepth {
		t.Fatalf("restored shape = %+v, want %+v", got, want)
	}
}
