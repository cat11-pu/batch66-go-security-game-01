package task

import (
	"encoding/json"
	"errors"
	"strings"
	"sync"
)

// Errors reported while splitting, lexing and binding one statement.
var (
	ErrEmptyStatement      = errors.New("empty statement")
	ErrMultipleStatements  = errors.New("multiple statements")
	ErrUnterminatedString  = errors.New("unterminated string literal")
	ErrUnterminatedComment = errors.New("unterminated block comment")
	ErrStatementTooLong    = errors.New("statement exceeds length budget")
	ErrTokenBudget         = errors.New("statement exceeds token budget")
	ErrPlaceholderBudget   = errors.New("statement exceeds placeholder budget")
	ErrArgCountMismatch    = errors.New("argument count mismatch")
	ErrBadSnapshot         = errors.New("malformed boundary snapshot")
)

// Lexical token kinds.
const (
	TokenIdentifier  = "identifier"
	TokenNumber      = "number"
	TokenString      = "string"
	TokenQuotedIdent = "quoted_ident"
	TokenPlaceholder = "placeholder"
	TokenPunct       = "punct"
)

const (
	snapshotMagic   = "gsb/batch66-go-safety-vuln-05/sql-statement-boundary"
	snapshotVersion = 1
)

// Token is one lexical unit with its byte offset in the original input.
type Token struct {
	Kind string
	Text string
	Pos  int
}

// StatementInfo describes one accepted top-level statement.
type StatementInfo struct {
	Text         string
	Tokens       []Token
	Placeholders int
	CommentFree  bool
}

// BoundStatement is one statement together with the arguments bound to it.
type BoundStatement struct {
	SQL  string
	Args []string
}

// BoundaryConfig carries the statement budgets. Non-positive values mean no
// bound.
type BoundaryConfig struct {
	MaxLength       int
	MaxTokens       int
	MaxPlaceholders int
}

// BoundaryStats reports how many statements were parsed, rejected and bound.
type BoundaryStats struct {
	Parsed   int
	Rejected int
	Bound    int
}

// SqlStatementBoundary lexes a single SQL statement, strips comments, counts
// placeholders and binds arguments.
type SqlStatementBoundary struct {
	mu    sync.Mutex
	cfg   BoundaryConfig
	stats BoundaryStats
}

// NewSqlStatementBoundary builds a boundary with the given budgets.
func NewSqlStatementBoundary(cfg BoundaryConfig) *SqlStatementBoundary {
	return &SqlStatementBoundary{cfg: cfg}
}

// Config returns the budgets the boundary was built with.
func (b *SqlStatementBoundary) Config() BoundaryConfig {
	return b.cfg
}

// Tokenize splits the input into lexical tokens after comments are blanked.
func (b *SqlStatementBoundary) Tokenize(sql string) ([]Token, error) {
	if err := ensureLengthBudget(b.cfg, sql); err != nil {
		return nil, err
	}
	cleaned, _, err := blankComments(sql)
	if err != nil {
		return nil, err
	}
	return lexTokens(cleaned, b.cfg.MaxTokens)
}

// StripComments blanks every comment character while keeping offsets stable.
func (b *SqlStatementBoundary) StripComments(sql string) (string, error) {
	if err := ensureLengthBudget(b.cfg, sql); err != nil {
		return "", err
	}
	cleaned, _, err := blankComments(sql)
	return cleaned, err
}

// Analyze checks that the input is exactly one top-level statement.
func (b *SqlStatementBoundary) Analyze(sql string) (StatementInfo, error) {
	info, err := analyzeStatement(b.cfg, sql)
	b.mu.Lock()
	if err != nil {
		b.stats.Rejected++
	} else {
		b.stats.Parsed++
	}
	b.mu.Unlock()
	return info, err
}

// PlaceholderCount reports the bindable placeholder count of one statement.
func (b *SqlStatementBoundary) PlaceholderCount(sql string) (int, error) {
	info, err := analyzeStatement(b.cfg, sql)
	if err != nil {
		return 0, err
	}
	return info.Placeholders, nil
}

// Bind attaches one argument to every placeholder of one statement.
func (b *SqlStatementBoundary) Bind(sql string, args []string) (BoundStatement, error) {
	info, err := b.Analyze(sql)
	if err != nil {
		return BoundStatement{}, err
	}
	if len(args) != info.Placeholders {
		return BoundStatement{}, ErrArgCountMismatch
	}

	boundArgs := args
	if args != nil {
		boundArgs = append(make([]string, 0, len(args)), args...)
	}

	b.mu.Lock()
	b.stats.Bound++
	b.mu.Unlock()
	return BoundStatement{SQL: info.Text, Args: boundArgs}, nil
}

// Stats reports parsed, rejected and bound counters.
func (b *SqlStatementBoundary) Stats() BoundaryStats {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.stats
}

// ResetStats clears the counters.
func (b *SqlStatementBoundary) ResetStats() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.stats = BoundaryStats{}
}

// Snapshot exports the counters.
func (b *SqlStatementBoundary) Snapshot() ([]byte, error) {
	b.mu.Lock()
	stats := b.stats
	b.mu.Unlock()

	data, err := json.Marshal(boundarySnapshot{
		Magic:   snapshotMagic,
		Version: snapshotVersion,
		Stats:   stats,
	})
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the counters from a snapshot.
func (b *SqlStatementBoundary) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var snapshot boundarySnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if snapshot.Magic != snapshotMagic || snapshot.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	if snapshot.Stats.Parsed < 0 || snapshot.Stats.Rejected < 0 || snapshot.Stats.Bound < 0 {
		return ErrBadSnapshot
	}

	b.mu.Lock()
	b.stats = snapshot.Stats
	b.mu.Unlock()
	return nil
}

type boundarySnapshot struct {
	Magic   string        `json:"magic"`
	Version int           `json:"version"`
	Stats   BoundaryStats `json:"stats"`
}

func ensureLengthBudget(cfg BoundaryConfig, sql string) error {
	if cfg.MaxLength > 0 && len(sql) > cfg.MaxLength {
		return ErrStatementTooLong
	}
	return nil
}

func analyzeStatement(cfg BoundaryConfig, sql string) (StatementInfo, error) {
	if err := ensureLengthBudget(cfg, sql); err != nil {
		return StatementInfo{}, err
	}

	cleaned, hadComments, err := blankComments(sql)
	if err != nil {
		return StatementInfo{}, err
	}

	bodyEnd, err := statementBodyEnd(cleaned)
	if err != nil {
		return StatementInfo{}, err
	}

	tokens, err := lexTokens(cleaned[:bodyEnd], cfg.MaxTokens)
	if err != nil {
		return StatementInfo{}, err
	}

	placeholders := 0
	for _, token := range tokens {
		if token.Kind == TokenPlaceholder {
			placeholders++
		}
	}
	if cfg.MaxPlaceholders > 0 && placeholders > cfg.MaxPlaceholders {
		return StatementInfo{}, ErrPlaceholderBudget
	}

	return StatementInfo{
		Text:         strings.TrimSpace(cleaned[:bodyEnd]),
		Tokens:       tokens,
		Placeholders: placeholders,
		CommentFree:  !hadComments,
	}, nil
}

func blankComments(sql string) (string, bool, error) {
	masked := []byte(sql)
	hadComments := false

	for i := 0; i < len(sql); {
		switch sql[i] {
		case '\'', '"':
			next, err := skipQuotedLiteral(sql, i, sql[i])
			if err != nil {
				return "", false, err
			}
			i = next
		case '-':
			if i+1 < len(sql) && sql[i+1] == '-' {
				end := i + 2
				for end < len(sql) && sql[end] != '\n' {
					end++
				}
				for j := i; j < end; j++ {
					masked[j] = ' '
				}
				hadComments = true
				i = end
				continue
			}
			i++
		case '/':
			if i+1 < len(sql) && sql[i+1] == '*' {
				end := -1
				for j := i + 2; j+1 < len(sql); j++ {
					if sql[j] == '*' && sql[j+1] == '/' {
						end = j + 2
						break
					}
				}
				if end == -1 {
					return "", false, ErrUnterminatedComment
				}
				for j := i; j < end; j++ {
					masked[j] = ' '
				}
				hadComments = true
				i = end
				continue
			}
			i++
		default:
			i++
		}
	}

	return string(masked), hadComments, nil
}

func skipQuotedLiteral(sql string, start int, quote byte) (int, error) {
	i := start + 1
	for i < len(sql) {
		if sql[i] == quote {
			if i+1 < len(sql) && sql[i+1] == quote {
				i += 2
				continue
			}
			return i + 1, nil
		}
		i++
	}
	return 0, ErrUnterminatedString
}

func statementBodyEnd(sql string) (int, error) {
	semicolons := topLevelSemicolonPositions(sql)
	if len(semicolons) == 0 {
		if strings.TrimSpace(sql) == "" {
			return 0, ErrEmptyStatement
		}
		return len(sql), nil
	}

	start := 0
	for _, position := range semicolons {
		if strings.TrimSpace(sql[start:position]) == "" {
			return 0, ErrEmptyStatement
		}
		start = position + 1
	}

	if strings.TrimSpace(sql[start:]) != "" {
		return 0, ErrMultipleStatements
	}
	if len(semicolons) != 1 {
		return 0, ErrMultipleStatements
	}
	return semicolons[0], nil
}

func topLevelSemicolonPositions(sql string) []int {
	positions := make([]int, 0)
	var quote byte

	for i := 0; i < len(sql); {
		current := sql[i]
		if quote != 0 {
			if current == quote {
				if i+1 < len(sql) && sql[i+1] == quote {
					i += 2
					continue
				}
				quote = 0
			}
			i++
			continue
		}

		if current == '\'' || current == '"' {
			quote = current
		} else if current == ';' {
			positions = append(positions, i)
		}
		i++
	}
	return positions
}

func lexTokens(sql string, maxTokens int) ([]Token, error) {
	tokens := make([]Token, 0)

	for i := 0; i < len(sql); {
		current := sql[i]
		switch {
		case isSQLWhitespace(current):
			i++
		case isIdentifierStart(current):
			start := i
			i++
			for i < len(sql) && isIdentifierPart(sql[i]) {
				i++
			}
			tokens = append(tokens, Token{Kind: TokenIdentifier, Text: sql[start:i], Pos: start})
		case current >= '0' && current <= '9':
			start := i
			for i < len(sql) && sql[i] >= '0' && sql[i] <= '9' {
				i++
			}
			tokens = append(tokens, Token{Kind: TokenNumber, Text: sql[start:i], Pos: start})
		case current == '\'':
			start := i
			text, next, err := lexQuotedLiteral(sql, i, '\'')
			if err != nil {
				return nil, err
			}
			tokens = append(tokens, Token{Kind: TokenString, Text: text, Pos: start})
			i = next
		case current == '"':
			start := i
			text, next, err := lexQuotedLiteral(sql, i, '"')
			if err != nil {
				return nil, err
			}
			tokens = append(tokens, Token{Kind: TokenQuotedIdent, Text: text, Pos: start})
			i = next
		case current == '?':
			tokens = append(tokens, Token{Kind: TokenPlaceholder, Text: "?", Pos: i})
			i++
		default:
			tokens = append(tokens, Token{Kind: TokenPunct, Text: string(current), Pos: i})
			i++
		}

		if maxTokens > 0 && len(tokens) > maxTokens {
			return nil, ErrTokenBudget
		}
	}

	return tokens, nil
}

func lexQuotedLiteral(sql string, start int, quote byte) (string, int, error) {
	var text strings.Builder
	i := start + 1

	for i < len(sql) {
		if sql[i] == quote {
			if i+1 < len(sql) && sql[i+1] == quote {
				text.WriteByte(quote)
				i += 2
				continue
			}
			return text.String(), i + 1, nil
		}
		text.WriteByte(sql[i])
		i++
	}

	return "", 0, ErrUnterminatedString
}

func isSQLWhitespace(current byte) bool {
	switch current {
	case ' ', '\t', '\n', '\r', '\v', '\f':
		return true
	default:
		return false
	}
}

func isIdentifierStart(current byte) bool {
	return current == '_' || current >= 'a' && current <= 'z' || current >= 'A' && current <= 'Z'
}

func isIdentifierPart(current byte) bool {
	return isIdentifierStart(current) || current >= '0' && current <= '9'
}
