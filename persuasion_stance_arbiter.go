package task

import "errors"

var errNotImplemented = errors.New("not implemented")

// Errors reported while opening a persuasion and submitting arguments.
var (
	ErrInvalidRequest   = errors.New("invalid request")
	ErrSessionActive    = errors.New("persuasion already active")
	ErrNoSession        = errors.New("no active persuasion")
	ErrSessionClosed    = errors.New("persuasion already closed")
	ErrDuplicateRequest = errors.New("duplicate request")
	ErrArgumentUsed     = errors.New("argument already used")
	ErrArgumentBudget   = errors.New("argument budget exhausted")
	ErrBadSnapshot      = errors.New("bad persuasion snapshot")
)

// StanceRule maps one stance to the argument kinds that move it.
type StanceRule struct {
	Stance       int
	AdvanceKinds []string
	RegressKinds []string
}

// PersuasionConfig carries the stance bounds, patience budget and argument
// rules of one target.
type PersuasionConfig struct {
	MinStance    int
	MaxStance    int
	TargetStance int
	PatienceMax  int
	CostAdvance  int
	CostHold     int
	CostRegress  int
	MaxArguments int
	Rules        []StanceRule
}

// ArgumentRequest submits one argument in one persuasion.
type ArgumentRequest struct {
	RequestID  string
	ArgumentID string
	Kind       string
}

// ArgumentOutcome reports how one argument moved the stance and patience.
type ArgumentOutcome struct {
	RequestID    string
	ArgumentID   string
	Motion       string
	FromStance   int
	ToStance     int
	PatienceCost int
	PatienceLeft int
	Closed       bool
	Success      bool
}

// SessionInfo reports one opened persuasion.
type SessionInfo struct {
	TargetID      string
	Stance        int
	Patience      int
	ArgumentsLeft int
	Attempt       int
}

// ExitReport reports what a mid-way exit leaves behind.
type ExitReport struct {
	TargetID      string
	Stance        int
	UsedArguments []string
	Attempt       int
}

// PersuasionStats reports cumulative counters.
type PersuasionStats struct {
	Attempts    int
	Arguments   int
	Advances    int
	Regressions int
	Holds       int
	Successes   int
	Failures    int
	Rejections  int
}

// PersuasionStanceArbiter owns persuasion sessions, stance ranks, patience and
// the used-argument set.
type PersuasionStanceArbiter struct {
	cfg           PersuasionConfig
	active        bool
	closed        bool
	targetID      string
	stance        int
	patience      int
	used          map[string]bool
	seen          map[string]bool
	argumentCount int
	attempt       int
	preserved     map[string]int
	attempts      int
	arguments     int
	advances      int
	regressions   int
	holds         int
	successes     int
	failures      int
	rejections    int
}

// NewPersuasionStanceArbiter builds an idle arbiter with the given rules.
func NewPersuasionStanceArbiter(cfg PersuasionConfig) *PersuasionStanceArbiter {
	return &PersuasionStanceArbiter{
		cfg:       cfg,
		used:      make(map[string]bool),
		seen:      make(map[string]bool),
		preserved: make(map[string]int),
	}
}

// Config returns the stance bounds and rules the arbiter was built with.
func (a *PersuasionStanceArbiter) Config() PersuasionConfig {
	return a.cfg
}

// Active reports whether a persuasion session exists.
func (a *PersuasionStanceArbiter) Active() bool {
	return a.active
}

// Closed reports whether the active persuasion has already ended.
func (a *PersuasionStanceArbiter) Closed() bool {
	return a.closed
}

// Stance returns the current stance rank.
func (a *PersuasionStanceArbiter) Stance() int {
	return a.stance
}

// Patience returns the patience left in the current persuasion.
func (a *PersuasionStanceArbiter) Patience() int {
	return a.patience
}

// ArgumentsLeft returns how many distinct arguments may still be submitted.
func (a *PersuasionStanceArbiter) ArgumentsLeft() int {
	return a.cfg.MaxArguments - a.argumentCount
}

// UsedArguments returns the arguments already submitted in this persuasion.
func (a *PersuasionStanceArbiter) UsedArguments() []string {
	return nil
}

// Stats reports cumulative counters.
func (a *PersuasionStanceArbiter) Stats() PersuasionStats {
	return PersuasionStats{
		Attempts:    a.attempts,
		Arguments:   a.arguments,
		Advances:    a.advances,
		Regressions: a.regressions,
		Holds:       a.holds,
		Successes:   a.successes,
		Failures:    a.failures,
		Rejections:  a.rejections,
	}
}

// Begin opens one persuasion against a target.
func (a *PersuasionStanceArbiter) Begin(targetID string) (SessionInfo, error) {
	return SessionInfo{}, errNotImplemented
}

// SubmitArgument submits one argument and settles its stance and patience
// effects.
func (a *PersuasionStanceArbiter) SubmitArgument(req ArgumentRequest) (ArgumentOutcome, error) {
	return ArgumentOutcome{}, errNotImplemented
}

// Exit ends the current persuasion and reports its leftovers.
func (a *PersuasionStanceArbiter) Exit() (ExitReport, error) {
	return ExitReport{}, errNotImplemented
}

// Snapshot exports the full arbiter state.
func (a *PersuasionStanceArbiter) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the full arbiter state from a snapshot.
func (a *PersuasionStanceArbiter) Restore(data []byte) error {
	return errNotImplemented
}
