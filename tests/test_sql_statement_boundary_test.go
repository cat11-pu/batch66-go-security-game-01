package task

import (
	"errors"
	"strings"
	"testing"

	impl "gsb/batch66-go-safety-vuln-05"
)

func TestNewBoundaryConfig(t *testing.T) {
	b := impl.NewSqlStatementBoundary(impl.BoundaryConfig{MaxLength: 128, MaxTokens: 16, MaxPlaceholders: 4})
	if got := b.Config(); got.MaxLength != 128 || got.MaxTokens != 16 || got.MaxPlaceholders != 4 {
		t.Fatalf("Config() = %+v, want the construction budgets", got)
	}
	if _, err := b.Analyze("SELECT 1"); err != nil {
		t.Fatalf("Analyze() error = %v, want nil", err)
	}
	if stats := b.Stats(); stats.Parsed != 1 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want one parsed statement", stats)
	}
}

func TestTokenizeBasicKinds(t *testing.T) {
	b := impl.NewSqlStatementBoundary(impl.BoundaryConfig{MaxLength: 128})
	tokens, err := b.Tokenize("SELECT a1, 42 FROM t")
	if err != nil {
		t.Fatalf("Tokenize() error = %v, want nil", err)
	}
	if len(tokens) != 6 {
		t.Fatalf("Tokenize() returned %d tokens, want 6: %+v", len(tokens), tokens)
	}
	wantKinds := []string{impl.TokenIdentifier, impl.TokenIdentifier, impl.TokenPunct, impl.TokenNumber, impl.TokenIdentifier, impl.TokenIdentifier}
	for i, want := range wantKinds {
		if tokens[i].Kind != want {
			t.Fatalf("token %d kind = %q, want %q", i, tokens[i].Kind, want)
		}
	}
	if tokens[3].Text != "42" || tokens[3].Pos != 11 {
		t.Fatalf("number token = %+v, want text 42 at offset 11", tokens[3])
	}
}

func TestTokenizeQuotedSeparators(t *testing.T) {
	b := impl.NewSqlStatementBoundary(impl.BoundaryConfig{MaxLength: 128})
	tokens, err := b.Tokenize(`SELECT 'a;b', "c?d"`)
	if err != nil {
		t.Fatalf("Tokenize() error = %v, want nil", err)
	}
	if len(tokens) != 4 {
		t.Fatalf("Tokenize() returned %d tokens, want 4: %+v", len(tokens), tokens)
	}
	if tokens[1].Kind != impl.TokenString || tokens[1].Text != "a;b" {
		t.Fatalf("string token = %+v, want a;b preserved inside the literal", tokens[1])
	}
	if tokens[3].Kind != impl.TokenQuotedIdent || tokens[3].Text != "c?d" {
		t.Fatalf("quoted identifier token = %+v, want c?d preserved", tokens[3])
	}
	for _, token := range tokens {
		if token.Kind == impl.TokenPlaceholder {
			t.Fatalf("quoted content produced a placeholder token: %+v", token)
		}
	}
}

func TestTokenizeRejectsUnterminatedString(t *testing.T) {
	b := impl.NewSqlStatementBoundary(impl.BoundaryConfig{MaxLength: 128})
	if _, err := b.Tokenize("SELECT 'abc"); !errors.Is(err, impl.ErrUnterminatedString) {
		t.Fatalf("Tokenize() error = %v, want ErrUnterminatedString", err)
	}
}

func TestStripCommentsPreservesOffsets(t *testing.T) {
	b := impl.NewSqlStatementBoundary(impl.BoundaryConfig{MaxLength: 128})
	input := "SELECT 1 -- tail\nFROM/*x*/t"
	got, err := b.StripComments(input)
	if err != nil {
		t.Fatalf("StripComments() error = %v, want nil", err)
	}
	if len(got) != len(input) {
		t.Fatalf("StripComments() length = %d, want %d", len(got), len(input))
	}
	if strings.Contains(got, "tail") || strings.Contains(got, "/*") {
		t.Fatalf("StripComments() kept comment text: %q", got)
	}
	if !strings.Contains(got, "SELECT 1") || !strings.Contains(got, "FROM") || !strings.HasSuffix(got, "t") {
		t.Fatalf("StripComments() damaged the statement text: %q", got)
	}
}

func TestStripCommentsRejectsUnterminatedBlock(t *testing.T) {
	b := impl.NewSqlStatementBoundary(impl.BoundaryConfig{MaxLength: 128})
	if _, err := b.StripComments("SELECT 1 /* open"); !errors.Is(err, impl.ErrUnterminatedComment) {
		t.Fatalf("StripComments() error = %v, want ErrUnterminatedComment", err)
	}
}

func TestAnalyzeSingleStatement(t *testing.T) {
	b := impl.NewSqlStatementBoundary(impl.BoundaryConfig{MaxLength: 128})
	info, err := b.Analyze("SELECT ? FROM t WHERE name = ?")
	if err != nil {
		t.Fatalf("Analyze() error = %v, want nil", err)
	}
	if info.Placeholders != 2 {
		t.Fatalf("Placeholders = %d, want 2", info.Placeholders)
	}
	if !info.CommentFree {
		t.Fatal("CommentFree = false, want true for an accepted statement")
	}
	if info.Text != "SELECT ? FROM t WHERE name = ?" {
		t.Fatalf("Text = %q, want the original statement", info.Text)
	}
	if len(info.Tokens) != 8 {
		t.Fatalf("Tokens = %d, want 8: %+v", len(info.Tokens), info.Tokens)
	}
	if info.Tokens[7].Kind != impl.TokenPlaceholder {
		t.Fatalf("last token = %+v, want the second placeholder", info.Tokens[7])
	}
}

func TestAnalyzeRejectsMultipleStatements(t *testing.T) {
	b := impl.NewSqlStatementBoundary(impl.BoundaryConfig{MaxLength: 128})
	info, err := b.Analyze("SELECT 1; SELECT 2")
	if !errors.Is(err, impl.ErrMultipleStatements) {
		t.Fatalf("Analyze() error = %v, want ErrMultipleStatements", err)
	}
	if info.Text != "" || info.Tokens != nil {
		t.Fatalf("Analyze() returned a fragment on rejection: %+v", info)
	}
	if stats := b.Stats(); stats.Parsed != 0 || stats.Rejected != 1 {
		t.Fatalf("Stats() = %+v, want one rejection", stats)
	}
}

func TestAnalyzeHandlesTrailingSemicolon(t *testing.T) {
	b := impl.NewSqlStatementBoundary(impl.BoundaryConfig{MaxLength: 128})
	info, err := b.Analyze("SELECT 1;  ")
	if err != nil {
		t.Fatalf("Analyze() error = %v, want nil", err)
	}
	if info.Text != "SELECT 1" {
		t.Fatalf("Text = %q, want SELECT 1 without the trailing semicolon", info.Text)
	}
	if len(info.Tokens) != 2 {
		t.Fatalf("Tokens = %d, want 2", len(info.Tokens))
	}
	if info.Placeholders != 0 {
		t.Fatalf("Placeholders = %d, want 0", info.Placeholders)
	}
}

func TestAnalyzeRejectsEmptyStatement(t *testing.T) {
	b := impl.NewSqlStatementBoundary(impl.BoundaryConfig{MaxLength: 128})
	inputs := []string{"", "   ", "-- only a comment", "SELECT 1;;"}
	for _, input := range inputs {
		if _, err := b.Analyze(input); !errors.Is(err, impl.ErrEmptyStatement) {
			t.Fatalf("Analyze(%q) error = %v, want ErrEmptyStatement", input, err)
		}
	}
}

func TestPlaceholderCountIgnoresQuotedText(t *testing.T) {
	b := impl.NewSqlStatementBoundary(impl.BoundaryConfig{MaxLength: 128})
	got, err := b.PlaceholderCount(`SELECT '?', "?", ? FROM t`)
	if err != nil {
		t.Fatalf("PlaceholderCount() error = %v, want nil", err)
	}
	if got != 1 {
		t.Fatalf("PlaceholderCount() = %d, want 1", got)
	}
}

func TestBindSubstitutesCount(t *testing.T) {
	b := impl.NewSqlStatementBoundary(impl.BoundaryConfig{MaxLength: 128})
	bound, err := b.Bind("UPDATE t SET x = ?, y = ? AND z = '?';", []string{"one", "two"})
	if err != nil {
		t.Fatalf("Bind() error = %v, want nil", err)
	}
	if bound.SQL != "UPDATE t SET x = ?, y = ? AND z = '?'" {
		t.Fatalf("Bound SQL = %q, want the comment-free statement without the trailing semicolon", bound.SQL)
	}
	if len(bound.Args) != 2 || bound.Args[0] != "one" || bound.Args[1] != "two" {
		t.Fatalf("Bound args = %+v, want one and two in order", bound.Args)
	}
	if stats := b.Stats(); stats.Bound != 1 {
		t.Fatalf("Bound counter = %d, want 1", stats.Bound)
	}
}

func TestBindRejectsMismatch(t *testing.T) {
	b := impl.NewSqlStatementBoundary(impl.BoundaryConfig{MaxLength: 128})
	if _, err := b.Bind("SELECT ? , ?", []string{"only"}); !errors.Is(err, impl.ErrArgCountMismatch) {
		t.Fatalf("Bind() with too few args error = %v, want ErrArgCountMismatch", err)
	}
	if _, err := b.Bind("SELECT ? , ?", []string{"a", "b", "c"}); !errors.Is(err, impl.ErrArgCountMismatch) {
		t.Fatalf("Bind() with too many args error = %v, want ErrArgCountMismatch", err)
	}
	if stats := b.Stats(); stats.Bound != 0 {
		t.Fatalf("Bound counter after mismatches = %d, want 0", stats.Bound)
	}
}

func TestBoundaryHonorsBudgets(t *testing.T) {
	long := impl.NewSqlStatementBoundary(impl.BoundaryConfig{MaxLength: 4})
	if _, err := long.Tokenize("SELECT 1"); !errors.Is(err, impl.ErrStatementTooLong) {
		t.Fatalf("length budget error = %v, want ErrStatementTooLong", err)
	}
	tokens := impl.NewSqlStatementBoundary(impl.BoundaryConfig{MaxTokens: 2})
	if _, err := tokens.Analyze("SELECT 1 2"); !errors.Is(err, impl.ErrTokenBudget) {
		t.Fatalf("token budget error = %v, want ErrTokenBudget", err)
	}
	marks := impl.NewSqlStatementBoundary(impl.BoundaryConfig{MaxPlaceholders: 1})
	if _, err := marks.Analyze("SELECT ? , ?"); !errors.Is(err, impl.ErrPlaceholderBudget) {
		t.Fatalf("placeholder budget error = %v, want ErrPlaceholderBudget", err)
	}
}

func TestStatsAndSnapshotRestore(t *testing.T) {
	cfg := impl.BoundaryConfig{MaxLength: 128}
	b := impl.NewSqlStatementBoundary(cfg)
	if _, err := b.Analyze("SELECT 1"); err != nil {
		t.Fatalf("Analyze() error = %v, want nil", err)
	}
	if _, err := b.Analyze("SELECT 1; SELECT 2"); !errors.Is(err, impl.ErrMultipleStatements) {
		t.Fatalf("Analyze() error = %v, want ErrMultipleStatements", err)
	}
	before := b.Stats()
	if before.Parsed != 1 || before.Rejected != 1 {
		t.Fatalf("Stats() = %+v, want one parsed and one rejected statement", before)
	}
	data, err := b.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot() error = %v, want nil", err)
	}
	restored := impl.NewSqlStatementBoundary(cfg)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore() error = %v, want nil", err)
	}
	if got := restored.Stats(); got != before {
		t.Fatalf("restored Stats() = %+v, want %+v", got, before)
	}
	if err := restored.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(nil) error = %v, want ErrBadSnapshot", err)
	}
	if got := restored.Stats(); got != before {
		t.Fatalf("Stats() after a bad restore = %+v, want %+v", got, before)
	}
}
