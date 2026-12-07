package task

import "errors"

var errNotImplemented = errors.New("not implemented")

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
	cfg BoundaryConfig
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
	return nil, errNotImplemented
}

// StripComments blanks every comment character while keeping offsets stable.
func (b *SqlStatementBoundary) StripComments(sql string) (string, error) {
	return "", errNotImplemented
}

// Analyze checks that the input is exactly one top-level statement.
func (b *SqlStatementBoundary) Analyze(sql string) (StatementInfo, error) {
	return StatementInfo{}, errNotImplemented
}

// PlaceholderCount reports the bindable placeholder count of one statement.
func (b *SqlStatementBoundary) PlaceholderCount(sql string) (int, error) {
	return 0, errNotImplemented
}

// Bind attaches one argument to every placeholder of one statement.
func (b *SqlStatementBoundary) Bind(sql string, args []string) (BoundStatement, error) {
	return BoundStatement{}, errNotImplemented
}

// Stats reports parsed, rejected and bound counters.
func (b *SqlStatementBoundary) Stats() BoundaryStats {
	return BoundaryStats{}
}

// ResetStats clears the counters.
func (b *SqlStatementBoundary) ResetStats() {}

// Snapshot exports the counters.
func (b *SqlStatementBoundary) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the counters from a snapshot.
func (b *SqlStatementBoundary) Restore(data []byte) error {
	return errNotImplemented
}
