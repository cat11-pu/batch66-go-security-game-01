package task

import (
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported while building rule sets and resolving packets.
var (
	ErrInvalidArgument = errors.New("invalid argument")
	ErrRuleBudget      = errors.New("rule budget exhausted")
	ErrDomainBudget    = errors.New("match domain budget exhausted")
	ErrRuleNotFound    = errors.New("rule not found")
	ErrTableBudget     = errors.New("table budget exhausted")
	ErrTableExists     = errors.New("table already exists")
	ErrTableNotFound   = errors.New("table not found")
	ErrBadSnapshot     = errors.New("malformed policy rule snapshot")
)

// Conclusions a lookup can reach.
const (
	ConclusionForward     = "forward"
	ConclusionUnreachable = "unreachable"
	ConclusionReject      = "reject"
)

// Reasons recorded on a lookup verdict.
const (
	ReasonRuleHit      = "rule-hit"
	ReasonMainTable    = "main-table"
	ReasonTableMissing = "table-missing"
	ReasonNoRoute      = "no-route"
	ReasonNoMainTable  = "no-main-table"
	ReasonNoRule       = "no-rule"
)

// MainTableID names the table used when no rule matches.
const MainTableID = "main"

// RuleConfig bounds one arbiter. A non-positive bound means unlimited.
type RuleConfig struct {
	MaxRules        int
	MaxMatchDomains int
	MaxTables       int
}

// PolicyRule is one routing rule. Empty Ingress and SourcePrefix together with
// MarkSet false mean the domain does not participate in matching. OnMissing is
// either ConclusionUnreachable or ConclusionReject.
type PolicyRule struct {
	Seq          int
	Priority     int
	Ingress      string
	SourcePrefix string
	MarkSet      bool
	Mark         uint32
	TableID      string
	OnMissing    string
}

// PacketKey is the part of a packet the rules may inspect.
type PacketKey struct {
	Ingress string
	Source  string
	Mark    uint32
}

// TableEntry is one prefix route inside a table.
type TableEntry struct {
	Prefix  string
	NextHop string
}

// RouteVerdict is the single conclusion of one lookup.
type RouteVerdict struct {
	Matched    bool
	RuleSeq    int
	TableID    string
	NextHop    string
	Conclusion string
	Reason     string
	Rejected   bool
}

// RuleStats counts the activity of one arbiter.
type RuleStats struct {
	Rules              int
	Tables             int
	Lookups            int
	RuleHits           int
	MainTableFallbacks int
	TableMissing       int
	Unreachable        int
	Rejected           int
}

// PolicyRouteRuleArbiter owns the rule set generations and the routing tables
// they reference.
type PolicyRouteRuleArbiter struct {
	cfg RuleConfig
	mu  sync.Mutex
}

// NewPolicyRouteRuleArbiter builds an empty arbiter with the given bounds.
func NewPolicyRouteRuleArbiter(cfg RuleConfig) *PolicyRouteRuleArbiter {
	return &PolicyRouteRuleArbiter{cfg: cfg}
}

// Config returns the bounds the arbiter was built with.
func (a *PolicyRouteRuleArbiter) Config() RuleConfig {
	return a.cfg
}

// AddRule appends one rule to the live set and returns its registration
// sequence number.
func (a *PolicyRouteRuleArbiter) AddRule(rule PolicyRule) (int, error) {
	return 0, errNotImplemented
}

// RemoveRule removes one rule by registration sequence number.
func (a *PolicyRouteRuleArbiter) RemoveRule(seq int) error {
	return errNotImplemented
}

// Publish replaces the whole rule set and returns the new generation number.
func (a *PolicyRouteRuleArbiter) Publish(rules []PolicyRule) (int, error) {
	return 0, errNotImplemented
}

// Generation reports the current rule set generation.
func (a *PolicyRouteRuleArbiter) Generation() int {
	return 0
}

// InstallTable installs or replaces one routing table. An empty entry list is
// a valid, empty table.
func (a *PolicyRouteRuleArbiter) InstallTable(id string, entries []TableEntry) error {
	return errNotImplemented
}

// RemoveTable drops one routing table.
func (a *PolicyRouteRuleArbiter) RemoveTable(id string) error {
	return errNotImplemented
}

// Lookup resolves one packet against the current rule set snapshot and the
// table it references.
func (a *PolicyRouteRuleArbiter) Lookup(pkt PacketKey) (RouteVerdict, error) {
	return RouteVerdict{}, errNotImplemented
}

// Rules returns the current rules ordered by priority and registration
// sequence.
func (a *PolicyRouteRuleArbiter) Rules() []PolicyRule {
	return nil
}

// TableIDs returns the identifiers of all installed tables.
func (a *PolicyRouteRuleArbiter) TableIDs() []string {
	return nil
}

// Stats reports the counters of the arbiter.
func (a *PolicyRouteRuleArbiter) Stats() RuleStats {
	return RuleStats{}
}

// LastVerdict returns the conclusion of the most recent lookup.
func (a *PolicyRouteRuleArbiter) LastVerdict() RouteVerdict {
	return RouteVerdict{}
}

// Snapshot exports rules, tables, generation and counters.
func (a *PolicyRouteRuleArbiter) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole arbiter state with a snapshot.
func (a *PolicyRouteRuleArbiter) Restore(data []byte) error {
	return errNotImplemented
}
