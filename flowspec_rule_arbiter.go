package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering targets and arbitrating flow rules.
var (
	ErrInvalidRequest      = errors.New("invalid request")
	ErrTargetExists        = errors.New("target already registered")
	ErrTargetNotFound      = errors.New("target not registered")
	ErrRuleExists          = errors.New("rule already registered")
	ErrRuleNotFound        = errors.New("rule not registered")
	ErrComponentOrder      = errors.New("match components out of order")
	ErrInvalidComponent    = errors.New("invalid match component")
	ErrComponentBudget     = errors.New("match component count exceeds limit")
	ErrActionConflict      = errors.New("rule must carry exactly one action")
	ErrActionInvalid       = errors.New("invalid rule action")
	ErrRateBudget          = errors.New("rate exceeds the registered cap")
	ErrRuleBudget          = errors.New("rule count exceeds limit")
	ErrNoRule              = errors.New("no rule matches the flow")
	ErrArbitrationConflict = errors.New("overlapping rules cannot be arbitrated")
	ErrBadSnapshot         = errors.New("malformed flowspec snapshot")
)

// ComponentKind names one ordered match component of a flow rule.
type ComponentKind string

// Match component kinds in the only order they may appear in a rule.
const (
	DestinationPrefix ComponentKind = "destination-prefix"
	SourcePrefix      ComponentKind = "source-prefix"
	ProtocolMatch     ComponentKind = "protocol"
	PortMatch         ComponentKind = "port"
	PacketLengthMatch ComponentKind = "packet-length"
)

// ActionKind names the single effective disposition of a rule.
type ActionKind string

// Rule action kinds.
const (
	ActionDiscard   ActionKind = "discard"
	ActionRateLimit ActionKind = "rate-limit"
	ActionRedirect  ActionKind = "redirect"
	ActionMark      ActionKind = "mark"
)

// MatchComponent carries one kind of match condition and its values.
type MatchComponent struct {
	Kind   ComponentKind
	Values []string
}

// RuleAction is one disposition candidate of a flow rule.
type RuleAction struct {
	Kind   ActionKind
	Target string
	Rate   uint64
}

// FlowRule is one ordered set of match components with exactly one action.
type FlowRule struct {
	ID         string
	Priority   int
	Components []MatchComponent
	Actions    []RuleAction
	ExpiresAt  int64
}

// FlowKey is the traffic tuple a decision is requested for.
type FlowKey struct {
	DstPrefix string
	SrcPrefix string
	Protocol  string
	Port      int
	Length    int
}

// Decision is the winning rule and the action it applies.
type Decision struct {
	RuleID string
	Action ActionKind
	Target string
	Rate   uint64
}

// RuleSummary is a compact view of one registered rule.
type RuleSummary struct {
	ID         string
	Priority   int
	Components int
	Action     ActionKind
}

// ArbiterConfig carries the registered caps used during validation.
type ArbiterConfig struct {
	MaxRate       uint64
	MaxComponents int
	MaxRules      int
}

// ArbiterStats reports registration and decision counters.
type ArbiterStats struct {
	Targets   int
	Rules     int
	Decisions int
	Conflicts int
}

// FlowspecRuleArbiter owns targets and flow rules and arbitrates them by
// priority and specificity.
type FlowspecRuleArbiter struct {
	cfg ArbiterConfig
	now int64
	mu  sync.Mutex
}

// NewFlowspecRuleArbiter builds an empty arbiter with the given caps.
func NewFlowspecRuleArbiter(cfg ArbiterConfig) *FlowspecRuleArbiter {
	return &FlowspecRuleArbiter{cfg: cfg}
}

// Config returns the caps the arbiter was built with.
func (a *FlowspecRuleArbiter) Config() ArbiterConfig {
	return a.cfg
}

// SetNow moves the logical clock used for rule expiry.
func (a *FlowspecRuleArbiter) SetNow(now int64) {
	a.now = now
}

// RegisterTarget registers one redirect or rate-limit target and its cap.
func (a *FlowspecRuleArbiter) RegisterTarget(id string, maxRate uint64) error {
	return errNotImplemented
}

// RemoveTarget removes a registered target.
func (a *FlowspecRuleArbiter) RemoveTarget(id string) error {
	return errNotImplemented
}

// AddRule validates and registers one flow rule.
func (a *FlowspecRuleArbiter) AddRule(rule FlowRule) error {
	return errNotImplemented
}

// RemoveRule removes one registered flow rule.
func (a *FlowspecRuleArbiter) RemoveRule(id string) error {
	return errNotImplemented
}

// ValidateRule checks component order, values, actions and caps without
// registering the rule.
func (a *FlowspecRuleArbiter) ValidateRule(rule FlowRule) error {
	return errNotImplemented
}

// Decide returns the effective rule and action for one flow key.
func (a *FlowspecRuleArbiter) Decide(key FlowKey) (Decision, error) {
	return Decision{}, errNotImplemented
}

// Rules returns a deterministic summary of all registered rules.
func (a *FlowspecRuleArbiter) Rules() []RuleSummary {
	return nil
}

// Stats reports target, rule and decision counters.
func (a *FlowspecRuleArbiter) Stats() ArbiterStats {
	return ArbiterStats{}
}

// Snapshot exports targets, rules, the logical clock and counters.
func (a *FlowspecRuleArbiter) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole arbiter state from a snapshot.
func (a *FlowspecRuleArbiter) Restore(data []byte) error {
	return errNotImplemented
}
