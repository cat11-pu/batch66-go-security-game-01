package task

import (
	"encoding/json"
	"errors"
	"strings"
	"sync"
)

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

const (
	persuasionSnapshotKind    = "gsb/batch66-go-game-dev-05/persuasion-stance-arbiter"
	persuasionSnapshotVersion = 1
)

// persuasionSnapshot is the JSON round-trip shape of the full arbiter state.
type persuasionSnapshot struct {
	Kind          string          `json:"kind"`
	Version       int             `json:"version"`
	Active        bool            `json:"active"`
	Closed        bool            `json:"closed"`
	TargetID      string          `json:"target_id"`
	Stance        int             `json:"stance"`
	Patience      int             `json:"patience"`
	Attempt       int             `json:"attempt"`
	UsedArguments []string        `json:"used_arguments"`
	SeenRequests  []string        `json:"seen_requests"`
	Preserved     map[string]int  `json:"preserved_stances"`
	Stats         PersuasionStats `json:"stats"`
}

// PersuasionStanceArbiter owns persuasion sessions, stance ranks, patience and
// the used-argument set.
type PersuasionStanceArbiter struct {
	cfg           PersuasionConfig
	mu            sync.Mutex
	active        bool
	closed        bool
	targetID      string
	stance        int
	patience      int
	used          map[string]bool
	usedOrder     []string
	seen          map[string]bool
	seenOrder     []string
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
		stance:    cfg.MinStance,
		used:      make(map[string]bool),
		seen:      make(map[string]bool),
		preserved: make(map[string]int),
	}
}

// Config returns the stance bounds and rules the arbiter was built with.
func (a *PersuasionStanceArbiter) Config() PersuasionConfig {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cfg
}

// Active reports whether a persuasion session exists.
func (a *PersuasionStanceArbiter) Active() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.active
}

// Closed reports whether the active persuasion has already ended.
func (a *PersuasionStanceArbiter) Closed() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.closed
}

// Stance returns the current stance rank.
func (a *PersuasionStanceArbiter) Stance() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.stance
}

// Patience returns the patience left in the current persuasion.
func (a *PersuasionStanceArbiter) Patience() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.patience
}

// ArgumentsLeft returns how many distinct arguments may still be submitted.
func (a *PersuasionStanceArbiter) ArgumentsLeft() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	left := a.cfg.MaxArguments - a.argumentCount
	if left < 0 {
		return 0
	}
	return left
}

// UsedArguments returns the arguments already submitted in this persuasion,
// in submission order.
func (a *PersuasionStanceArbiter) UsedArguments() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]string(nil), a.usedOrder...)
}

// Stats reports cumulative counters.
func (a *PersuasionStanceArbiter) Stats() PersuasionStats {
	a.mu.Lock()
	defer a.mu.Unlock()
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

func isBlank(value string) bool {
	return strings.TrimSpace(value) == ""
}

func clampStance(value, minStance, maxStance int) int {
	if value < minStance {
		return minStance
	}
	if value > maxStance {
		return maxStance
	}
	return value
}

// resolveMotion adjudicates one kind against the rules registered for the
// stance the persuasion currently sits at. An advance rule wins over a
// regression rule when a kind is listed on both; a missing rule or an
// unlisted kind settles as a hold.
func (a *PersuasionStanceArbiter) resolveMotion(kind string, stance int) (motion string, delta int, cost int) {
	for _, rule := range a.cfg.Rules {
		if rule.Stance != stance {
			continue
		}
		for _, candidate := range rule.AdvanceKinds {
			if candidate == kind {
				return "advance", 1, a.cfg.CostAdvance
			}
		}
		for _, candidate := range rule.RegressKinds {
			if candidate == kind {
				return "regress", -1, a.cfg.CostRegress
			}
		}
		return "hold", 0, a.cfg.CostHold
	}
	return "hold", 0, a.cfg.CostHold
}

// Begin opens one persuasion against a target. The opening rank is the rank
// the target retained from an earlier mid-way exit (or the configured minimum
// for a fresh target); patience starts full and the per-session argument set
// is empty.
func (a *PersuasionStanceArbiter) Begin(targetID string) (SessionInfo, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if isBlank(targetID) {
		return SessionInfo{}, ErrInvalidRequest
	}
	if a.active && !a.closed {
		return SessionInfo{}, ErrSessionActive
	}
	if a.used == nil {
		a.used = make(map[string]bool)
	}
	if a.seen == nil {
		a.seen = make(map[string]bool)
	}
	if a.preserved == nil {
		a.preserved = make(map[string]int)
	}

	stance := a.cfg.MinStance
	if retained, ok := a.preserved[targetID]; ok {
		stance = clampStance(retained, a.cfg.MinStance, a.cfg.MaxStance)
	}

	a.active = true
	a.closed = false
	a.targetID = targetID
	a.stance = stance
	a.patience = a.cfg.PatienceMax
	a.used = make(map[string]bool)
	a.usedOrder = nil
	a.argumentCount = 0

	a.attempt++
	a.attempts++

	return SessionInfo{
		TargetID:      targetID,
		Stance:        stance,
		Patience:      a.cfg.PatienceMax,
		ArgumentsLeft: a.cfg.MaxArguments,
		Attempt:       a.attempt,
	}, nil
}

// SubmitArgument submits one argument and settles its stance and patience
// effects as a single atomic step.
func (a *PersuasionStanceArbiter) SubmitArgument(req ArgumentRequest) (ArgumentOutcome, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if isBlank(req.RequestID) || isBlank(req.ArgumentID) || isBlank(req.Kind) {
		return ArgumentOutcome{}, ErrInvalidRequest
	}
	if !a.active {
		return ArgumentOutcome{}, ErrNoSession
	}
	if a.closed {
		// A locked persuasion is frozen: late submissions are rejected and
		// leave stance, patience and every counter untouched.
		return ArgumentOutcome{}, ErrSessionClosed
	}

	if a.seen[req.RequestID] {
		a.rejections++
		return ArgumentOutcome{}, ErrDuplicateRequest
	}
	if a.used[req.ArgumentID] {
		a.rejections++
		return ArgumentOutcome{}, ErrArgumentUsed
	}
	if a.argumentCount >= a.cfg.MaxArguments {
		a.rejections++
		return ArgumentOutcome{}, ErrArgumentBudget
	}

	fromStance := a.stance
	motion, delta, cost := a.resolveMotion(req.Kind, fromStance)
	toStance := clampStance(fromStance+delta, a.cfg.MinStance, a.cfg.MaxStance)
	nextPatience := a.patience - cost
	if nextPatience < 0 {
		nextPatience = 0
	}

	// Commit the rank and the patience balance together from validated
	// locals; no field is written until both results are known.
	a.stance = toStance
	a.patience = nextPatience

	a.used[req.ArgumentID] = true
	a.usedOrder = append(a.usedOrder, req.ArgumentID)
	a.seen[req.RequestID] = true
	a.seenOrder = append(a.seenOrder, req.RequestID)
	a.argumentCount++

	a.arguments++
	switch motion {
	case "advance":
		a.advances++
	case "regress":
		a.regressions++
	default:
		a.holds++
	}

	outcome := ArgumentOutcome{
		RequestID:    req.RequestID,
		ArgumentID:   req.ArgumentID,
		Motion:       motion,
		FromStance:   fromStance,
		ToStance:     toStance,
		PatienceCost: cost,
		PatienceLeft: a.patience,
	}

	switch {
	case toStance >= a.cfg.TargetStance:
		// Reaching the target wins immediately and locks the persuasion.
		a.closed = true
		a.successes++
		outcome.Closed = true
		outcome.Success = true
	case a.patience <= 0:
		// Patience exhausted locks a single failure.
		a.closed = true
		a.failures++
		outcome.Closed = true
		outcome.Success = false
	case a.argumentCount >= a.cfg.MaxArguments:
		// The per-session argument budget is spent and the target was not
		// reached, so the persuasion locks as a failure.
		a.closed = true
		a.failures++
		outcome.Closed = true
		outcome.Success = false
	}

	return outcome, nil
}

// Exit ends the current persuasion mid-way. The target's current rank is
// retained for the next Begin, spent patience is discarded (the next session
// starts at PatienceMax) and the used-argument set is reset so argument ids
// may be used again. Request ids remain settled for the arbiter's lifetime.
func (a *PersuasionStanceArbiter) Exit() (ExitReport, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if !a.active {
		return ExitReport{}, ErrNoSession
	}

	report := ExitReport{
		TargetID:      a.targetID,
		Stance:        a.stance,
		UsedArguments: append([]string(nil), a.usedOrder...),
		Attempt:       a.attempt,
	}

	a.preserved[a.targetID] = a.stance

	a.active = false
	a.closed = false
	a.targetID = ""
	// The retained rank remains the arbiter's current rank and is reused by
	// the next Begin for this target; spent patience is restored to the full
	// budget so no consumption carries across the mid-way exit.
	a.patience = a.cfg.PatienceMax
	a.used = make(map[string]bool)
	a.usedOrder = nil
	a.argumentCount = 0

	return report, nil
}

// Snapshot exports the full arbiter state as deterministic JSON.
func (a *PersuasionStanceArbiter) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	snap := persuasionSnapshot{
		Kind:          persuasionSnapshotKind,
		Version:       persuasionSnapshotVersion,
		Active:        a.active,
		Closed:        a.closed,
		TargetID:      a.targetID,
		Stance:        a.stance,
		Patience:      a.patience,
		Attempt:       a.attempt,
		UsedArguments: append([]string(nil), a.usedOrder...),
		SeenRequests:  append([]string(nil), a.seenOrder...),
		Preserved:     make(map[string]int, len(a.preserved)),
		Stats: PersuasionStats{
			Attempts:    a.attempts,
			Arguments:   a.arguments,
			Advances:    a.advances,
			Regressions: a.regressions,
			Holds:       a.holds,
			Successes:   a.successes,
			Failures:    a.failures,
			Rejections:  a.rejections,
		},
	}
	for targetID, stance := range a.preserved {
		snap.Preserved[targetID] = stance
	}

	return json.Marshal(snap)
}

// Restore replaces the full arbiter state from a snapshot. Any malformed or
// inconsistent payload returns ErrBadSnapshot without mutating the arbiter.
func (a *PersuasionStanceArbiter) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var snap persuasionSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if snap.Kind != persuasionSnapshotKind || snap.Version != persuasionSnapshotVersion {
		return ErrBadSnapshot
	}
	if err := validatePersuasionSnapshot(a.cfg, &snap); err != nil {
		return ErrBadSnapshot
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	used := make(map[string]bool, len(snap.UsedArguments))
	for _, argumentID := range snap.UsedArguments {
		used[argumentID] = true
	}
	seen := make(map[string]bool, len(snap.SeenRequests))
	for _, requestID := range snap.SeenRequests {
		seen[requestID] = true
	}
	preserved := make(map[string]int, len(snap.Preserved))
	for targetID, stance := range snap.Preserved {
		preserved[targetID] = stance
	}

	a.active = snap.Active
	a.closed = snap.Closed
	a.targetID = snap.TargetID
	a.stance = snap.Stance
	a.patience = snap.Patience
	a.attempt = snap.Attempt
	a.used = used
	a.usedOrder = append([]string(nil), snap.UsedArguments...)
	a.seen = seen
	a.seenOrder = append([]string(nil), snap.SeenRequests...)
	a.preserved = preserved
	a.argumentCount = len(snap.UsedArguments)

	a.attempts = snap.Stats.Attempts
	a.arguments = snap.Stats.Arguments
	a.advances = snap.Stats.Advances
	a.regressions = snap.Stats.Regressions
	a.holds = snap.Stats.Holds
	a.successes = snap.Stats.Successes
	a.failures = snap.Stats.Failures
	a.rejections = snap.Stats.Rejections

	return nil
}

func validatePersuasionSnapshot(cfg PersuasionConfig, snap *persuasionSnapshot) error {
	if snap.Stance < cfg.MinStance || snap.Stance > cfg.MaxStance {
		return errors.New("snapshot stance outside configured bounds")
	}
	if snap.Patience < 0 || snap.Patience > cfg.PatienceMax {
		return errors.New("snapshot patience outside configured bounds")
	}
	if snap.Attempt < 0 {
		return errors.New("snapshot attempt is negative")
	}
	if len(snap.UsedArguments) > cfg.MaxArguments {
		return errors.New("snapshot used arguments exceed the budget")
	}
	if snap.Active && snap.Closed {
		// A locked session still occupies the current session slot.
		if snap.TargetID == "" {
			return errors.New("active locked snapshot has no target")
		}
	}
	if snap.Active && !snap.Closed && snap.TargetID == "" {
		return errors.New("active snapshot has no target")
	}
	if !snap.Active && snap.Closed {
		return errors.New("closed snapshot without an active session slot")
	}

	used := make(map[string]bool, len(snap.UsedArguments))
	for _, argumentID := range snap.UsedArguments {
		if isBlank(argumentID) || used[argumentID] {
			return errors.New("snapshot used arguments are empty or duplicated")
		}
		used[argumentID] = true
	}
	seen := make(map[string]bool, len(snap.SeenRequests))
	for _, requestID := range snap.SeenRequests {
		if isBlank(requestID) || seen[requestID] {
			return errors.New("snapshot request ids are empty or duplicated")
		}
		seen[requestID] = true
	}
	for targetID, stance := range snap.Preserved {
		if isBlank(targetID) || stance < cfg.MinStance || stance > cfg.MaxStance {
			return errors.New("snapshot preserved stance is invalid")
		}
	}

	stats := snap.Stats
	if stats.Attempts < 0 || stats.Arguments < 0 || stats.Advances < 0 ||
		stats.Regressions < 0 || stats.Holds < 0 || stats.Successes < 0 ||
		stats.Failures < 0 || stats.Rejections < 0 {
		return errors.New("snapshot stats contain negative counters")
	}
	if stats.Advances+stats.Regressions+stats.Holds > stats.Arguments {
		return errors.New("snapshot motion counters exceed settled arguments")
	}
	return nil
}
