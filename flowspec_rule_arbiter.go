package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/netip"
	"sort"
	"strconv"
	"strings"
	"sync"
)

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

type numericOperator uint8

const (
	numericExact numericOperator = iota
	numericAtLeast
	numericAtMost
	numericGreater
	numericLess
	numericRange
)

type numericCondition struct {
	op numericOperator
	lo int
	hi int
}

type compiledComponent struct {
	kind      ComponentKind
	prefixes  []netip.Prefix
	protocols []string
	numeric   []numericCondition
}

type compiledRule struct {
	rule       FlowRule
	components []compiledComponent
}

const snapshotVersion = 1

type snapshotTarget struct {
	ID      string `json:"id"`
	MaxRate uint64 `json:"max_rate"`
}

type snapshotState struct {
	Version   int              `json:"version"`
	Config    ArbiterConfig    `json:"config"`
	Now       int64            `json:"now"`
	Targets   []snapshotTarget `json:"targets"`
	Rules     []FlowRule       `json:"rules"`
	Decisions int              `json:"decisions"`
	Conflicts int              `json:"conflicts"`
}

// FlowspecRuleArbiter owns targets and flow rules and arbitrates them by
// priority and specificity.
type FlowspecRuleArbiter struct {
	cfg ArbiterConfig
	now int64
	mu  sync.Mutex

	targets   map[string]uint64
	rules     map[string]FlowRule
	compiled  map[string]*compiledRule
	ruleOrder []string
	decisions int
	conflicts int
}

// NewFlowspecRuleArbiter builds an empty arbiter with the given caps.
func NewFlowspecRuleArbiter(cfg ArbiterConfig) *FlowspecRuleArbiter {
	return &FlowspecRuleArbiter{
		cfg:      cfg,
		targets:  make(map[string]uint64),
		rules:    make(map[string]FlowRule),
		compiled: make(map[string]*compiledRule),
	}
}

// Config returns the caps the arbiter was built with.
func (a *FlowspecRuleArbiter) Config() ArbiterConfig {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cfg
}

// SetNow moves the logical clock used for rule expiry.
func (a *FlowspecRuleArbiter) SetNow(now int64) {
	a.mu.Lock()
	a.now = now
	a.mu.Unlock()
}

// RegisterTarget registers one redirect or rate-limit target and its cap.
func (a *FlowspecRuleArbiter) RegisterTarget(id string, maxRate uint64) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if strings.TrimSpace(id) == "" || maxRate == 0 {
		return ErrInvalidRequest
	}
	if maxRate > a.cfg.MaxRate {
		return ErrRateBudget
	}
	if _, exists := a.targets[id]; exists {
		return ErrTargetExists
	}
	a.targets[id] = maxRate
	return nil
}

// RemoveTarget removes a registered target. A target still referenced by a
// registered rule cannot be removed because that would leave a dangling
// redirect or rate-limit disposition.
func (a *FlowspecRuleArbiter) RemoveTarget(id string) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if _, exists := a.targets[id]; !exists {
		return ErrTargetNotFound
	}
	for _, rule := range a.rules {
		if len(rule.Actions) == 1 && rule.Actions[0].Target == id {
			return ErrInvalidRequest
		}
	}
	delete(a.targets, id)
	return nil
}

// AddRule validates and registers one flow rule.
func (a *FlowspecRuleArbiter) AddRule(rule FlowRule) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	rule = cloneFlowRule(rule)
	compiled, err := validateRule(rule, a.targets, a.cfg, a.rules, true)
	if err != nil {
		return err
	}
	a.rules[rule.ID] = rule
	a.compiled[rule.ID] = compiled
	a.ruleOrder = append(a.ruleOrder, rule.ID)
	return nil
}

// RemoveRule removes one registered flow rule.
func (a *FlowspecRuleArbiter) RemoveRule(id string) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if _, exists := a.rules[id]; !exists {
		return ErrRuleNotFound
	}
	delete(a.rules, id)
	delete(a.compiled, id)
	for i, ruleID := range a.ruleOrder {
		if ruleID == id {
			a.ruleOrder = append(a.ruleOrder[:i], a.ruleOrder[i+1:]...)
			break
		}
	}
	return nil
}

// ValidateRule checks component order, values, actions and caps without
// registering the rule.
func (a *FlowspecRuleArbiter) ValidateRule(rule FlowRule) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	_, err := validateRule(rule, a.targets, a.cfg, a.rules, true)
	return err
}

// Decide returns the effective rule and action for one flow key.
func (a *FlowspecRuleArbiter) Decide(key FlowKey) (Decision, error) {
	dst, dstOK, err := parseFlowPrefix(key.DstPrefix)
	if err != nil {
		return Decision{}, ErrInvalidRequest
	}
	src, srcOK, err := parseFlowPrefix(key.SrcPrefix)
	if err != nil {
		return Decision{}, ErrInvalidRequest
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	var winner Decision
	found := false
	bestPriority := 0
	bestSpecificity := 0
	bestActionRank := 0
	topCandidates := 0

	for _, id := range a.ruleOrder {
		compiled, exists := a.compiled[id]
		if !exists || ruleExpired(compiled.rule, a.now) {
			continue
		}
		if !matchesRule(compiled, key, dst, dstOK, src, srcOK) {
			continue
		}

		priority := compiled.rule.Priority
		specificity := len(compiled.rule.Components)
		actionRank := actionTieRank(compiled.rule.Actions[0])
		switch {
		case !found || priority > bestPriority ||
			(priority == bestPriority && specificity > bestSpecificity) ||
			(priority == bestPriority && specificity == bestSpecificity && actionRank > bestActionRank):
			winner = decisionFor(compiled.rule)
			found = true
			bestPriority = priority
			bestSpecificity = specificity
			bestActionRank = actionRank
			topCandidates = 1
		case priority == bestPriority && specificity == bestSpecificity && actionRank == bestActionRank:
			topCandidates++
		}
	}

	if !found {
		return Decision{}, ErrNoRule
	}
	if topCandidates > 1 {
		a.conflicts++
		return Decision{}, ErrArbitrationConflict
	}
	if winner.Target != "" {
		if _, exists := a.targets[winner.Target]; !exists {
			return Decision{}, ErrTargetNotFound
		}
	}
	a.decisions++
	return winner, nil
}

// Rules returns a deterministic summary of all registered rules.
func (a *FlowspecRuleArbiter) Rules() []RuleSummary {
	a.mu.Lock()
	defer a.mu.Unlock()

	summaries := make([]RuleSummary, 0, len(a.rules))
	for _, id := range a.ruleOrder {
		rule, exists := a.rules[id]
		if !exists {
			continue
		}
		action := ActionKind("")
		if len(rule.Actions) == 1 {
			action = rule.Actions[0].Kind
		}
		summaries = append(summaries, RuleSummary{
			ID:         rule.ID,
			Priority:   rule.Priority,
			Components: len(rule.Components),
			Action:     action,
		})
	}
	sort.Slice(summaries, func(i, j int) bool {
		return summaries[i].ID < summaries[j].ID
	})
	return summaries
}

// Stats reports target, rule and decision counters.
func (a *FlowspecRuleArbiter) Stats() ArbiterStats {
	a.mu.Lock()
	defer a.mu.Unlock()
	return ArbiterStats{
		Targets:   len(a.targets),
		Rules:     len(a.rules),
		Decisions: a.decisions,
		Conflicts: a.conflicts,
	}
}

// Snapshot exports targets, rules, the logical clock and counters.
func (a *FlowspecRuleArbiter) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	targetIDs := make([]string, 0, len(a.targets))
	for id := range a.targets {
		targetIDs = append(targetIDs, id)
	}
	sort.Strings(targetIDs)
	targets := make([]snapshotTarget, 0, len(targetIDs))
	for _, id := range targetIDs {
		targets = append(targets, snapshotTarget{ID: id, MaxRate: a.targets[id]})
	}

	rules := make([]FlowRule, 0, len(a.ruleOrder))
	for _, id := range a.ruleOrder {
		rule, exists := a.rules[id]
		if exists {
			rules = append(rules, cloneFlowRule(rule))
		}
	}

	state := snapshotState{
		Version:   snapshotVersion,
		Config:    a.cfg,
		Now:       a.now,
		Targets:   targets,
		Rules:     rules,
		Decisions: a.decisions,
		Conflicts: a.conflicts,
	}
	return json.Marshal(state)
}

// Restore replaces the whole arbiter state from a snapshot.
func (a *FlowspecRuleArbiter) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var state snapshotState
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&state); err != nil {
		return ErrBadSnapshot
	}
	var trailing json.RawMessage
	if err := dec.Decode(&trailing); err != io.EOF {
		return ErrBadSnapshot
	}
	if state.Version != snapshotVersion || state.Decisions < 0 || state.Conflicts < 0 {
		return ErrBadSnapshot
	}

	targets := make(map[string]uint64, len(state.Targets))
	for _, target := range state.Targets {
		if strings.TrimSpace(target.ID) == "" || target.MaxRate == 0 || target.MaxRate > state.Config.MaxRate {
			return ErrBadSnapshot
		}
		if _, exists := targets[target.ID]; exists {
			return ErrBadSnapshot
		}
		targets[target.ID] = target.MaxRate
	}

	if len(state.Rules) > state.Config.MaxRules {
		return ErrBadSnapshot
	}
	rules := make(map[string]FlowRule, len(state.Rules))
	compiled := make(map[string]*compiledRule, len(state.Rules))
	order := make([]string, 0, len(state.Rules))
	for _, rule := range state.Rules {
		rule = cloneFlowRule(rule)
		compiledRule, err := validateRule(rule, targets, state.Config, rules, true)
		if err != nil {
			return ErrBadSnapshot
		}
		rules[rule.ID] = rule
		compiled[rule.ID] = compiledRule
		order = append(order, rule.ID)
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	a.cfg = state.Config
	a.now = state.Now
	a.targets = targets
	a.rules = rules
	a.compiled = compiled
	a.ruleOrder = order
	a.decisions = state.Decisions
	a.conflicts = state.Conflicts
	return nil
}

func validateRule(rule FlowRule, targets map[string]uint64, cfg ArbiterConfig, existing map[string]FlowRule, registration bool) (*compiledRule, error) {
	if strings.TrimSpace(rule.ID) == "" {
		return nil, ErrInvalidRequest
	}
	if rule.Priority < 0 || rule.Priority > 10000 {
		return nil, ErrInvalidRequest
	}
	if len(rule.Components) == 0 {
		return nil, ErrInvalidRequest
	}
	if registration {
		if _, exists := existing[rule.ID]; exists {
			return nil, ErrRuleExists
		}
		if len(existing) >= cfg.MaxRules {
			return nil, ErrRuleBudget
		}
	}
	if len(rule.Components) > cfg.MaxComponents {
		return nil, ErrComponentBudget
	}

	components := make([]compiledComponent, 0, len(rule.Components))
	lastOrder := -1
	for _, component := range rule.Components {
		order, known := componentOrder(component.Kind)
		if !known || order <= lastOrder {
			return nil, ErrComponentOrder
		}
		lastOrder = order
		if len(component.Values) == 0 {
			return nil, ErrInvalidComponent
		}

		compiled := compiledComponent{kind: component.Kind}
		for _, value := range component.Values {
			switch component.Kind {
			case DestinationPrefix, SourcePrefix:
				prefix, err := parseIPv4Prefix(value)
				if err != nil {
					return nil, ErrInvalidComponent
				}
				compiled.prefixes = append(compiled.prefixes, prefix)
			case ProtocolMatch:
				protocol, ok := normalizeProtocol(value)
				if !ok {
					return nil, ErrInvalidComponent
				}
				compiled.protocols = append(compiled.protocols, protocol)
			case PortMatch, PacketLengthMatch:
				condition, err := parseNumericValue(value)
				if err != nil {
					return nil, ErrInvalidComponent
				}
				compiled.numeric = append(compiled.numeric, condition)
			}
		}
		components = append(components, compiled)
	}

	if len(rule.Actions) != 1 {
		return nil, ErrActionConflict
	}
	action := rule.Actions[0]
	switch action.Kind {
	case ActionDiscard, ActionMark:
		if strings.TrimSpace(action.Target) != "" || action.Rate != 0 {
			return nil, ErrActionInvalid
		}
	case ActionRateLimit:
		if strings.TrimSpace(action.Target) == "" {
			return nil, ErrTargetNotFound
		}
		maxRate, exists := targets[action.Target]
		if !exists {
			return nil, ErrTargetNotFound
		}
		if action.Rate == 0 || action.Rate > maxRate {
			return nil, ErrRateBudget
		}
	case ActionRedirect:
		if strings.TrimSpace(action.Target) == "" {
			return nil, ErrTargetNotFound
		}
		if _, exists := targets[action.Target]; !exists {
			return nil, ErrTargetNotFound
		}
		if action.Rate != 0 {
			return nil, ErrActionInvalid
		}
	default:
		return nil, ErrActionInvalid
	}

	return &compiledRule{rule: cloneFlowRule(rule), components: components}, nil
}

func componentOrder(kind ComponentKind) (int, bool) {
	switch kind {
	case DestinationPrefix:
		return 0, true
	case SourcePrefix:
		return 1, true
	case ProtocolMatch:
		return 2, true
	case PortMatch:
		return 3, true
	case PacketLengthMatch:
		return 4, true
	default:
		return 0, false
	}
}

func parseIPv4Prefix(raw string) (netip.Prefix, error) {
	value := strings.TrimSpace(raw)
	prefix, err := netip.ParsePrefix(value)
	if err != nil || !prefix.Addr().Is4() || prefix.Bits() < 0 || prefix.Bits() > 32 {
		return netip.Prefix{}, ErrInvalidComponent
	}
	return prefix.Masked(), nil
}

func normalizeProtocol(raw string) (string, bool) {
	value := strings.ToLower(strings.TrimSpace(raw))
	switch value {
	case "tcp", "udp", "icmp":
		return value, true
	default:
		return "", false
	}
}

func parseNumericValue(raw string) (numericCondition, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return numericCondition{}, ErrInvalidComponent
	}

	op := numericExact
	number := value
	switch {
	case strings.HasPrefix(value, ">="):
		op = numericAtLeast
		number = strings.TrimSpace(value[2:])
	case strings.HasPrefix(value, "<="):
		op = numericAtMost
		number = strings.TrimSpace(value[2:])
	case strings.HasPrefix(value, ">"):
		op = numericGreater
		number = strings.TrimSpace(value[1:])
	case strings.HasPrefix(value, "<"):
		op = numericLess
		number = strings.TrimSpace(value[1:])
	default:
		if strings.Count(value, "-") > 0 {
			parts := strings.Split(value, "-")
			if len(parts) != 2 {
				return numericCondition{}, ErrInvalidComponent
			}
			low, err := parseBoundedNumber(parts[0])
			if err != nil {
				return numericCondition{}, ErrInvalidComponent
			}
			high, err := parseBoundedNumber(parts[1])
			if err != nil || low > high {
				return numericCondition{}, ErrInvalidComponent
			}
			return numericCondition{op: numericRange, lo: low, hi: high}, nil
		}
	}

	parsed, err := parseBoundedNumber(number)
	if err != nil {
		return numericCondition{}, ErrInvalidComponent
	}
	return numericCondition{op: op, lo: parsed, hi: parsed}, nil
}

func parseBoundedNumber(raw string) (int, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return 0, ErrInvalidComponent
	}
	for _, char := range value {
		if char < '0' || char > '9' {
			return 0, ErrInvalidComponent
		}
	}
	number, err := strconv.ParseUint(value, 10, 64)
	if err != nil || number > 65535 {
		return 0, ErrInvalidComponent
	}
	return int(number), nil
}

func parseFlowPrefix(raw string) (netip.Prefix, bool, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return netip.Prefix{}, false, nil
	}
	if strings.Contains(value, "/") {
		prefix, err := netip.ParsePrefix(value)
		if err != nil {
			return netip.Prefix{}, false, err
		}
		if !prefix.Addr().Is4() {
			return netip.Prefix{}, false, nil
		}
		return prefix.Masked(), true, nil
	}
	addr, err := netip.ParseAddr(value)
	if err != nil {
		return netip.Prefix{}, false, err
	}
	if !addr.Is4() {
		return netip.Prefix{}, false, nil
	}
	return netip.PrefixFrom(addr, 32), true, nil
}

func matchesRule(rule *compiledRule, key FlowKey, dst netip.Prefix, dstOK bool, src netip.Prefix, srcOK bool) bool {
	for _, component := range rule.components {
		switch component.kind {
		case DestinationPrefix:
			if !dstOK || !anyPrefixContains(component.prefixes, dst) {
				return false
			}
		case SourcePrefix:
			if !srcOK || !anyPrefixContains(component.prefixes, src) {
				return false
			}
		case ProtocolMatch:
			protocol := strings.ToLower(strings.TrimSpace(key.Protocol))
			if !containsString(component.protocols, protocol) {
				return false
			}
		case PortMatch:
			if !anyNumericMatches(component.numeric, key.Port) {
				return false
			}
		case PacketLengthMatch:
			if !anyNumericMatches(component.numeric, key.Length) {
				return false
			}
		default:
			return false
		}
	}
	return true
}

func anyPrefixContains(prefixes []netip.Prefix, key netip.Prefix) bool {
	for _, prefix := range prefixes {
		if prefixContains(prefix, key) {
			return true
		}
	}
	return false
}

func prefixContains(rule netip.Prefix, key netip.Prefix) bool {
	if rule.Bits() > key.Bits() || rule.Addr().BitLen() != 32 || key.Addr().BitLen() != 32 {
		return false
	}
	return netip.PrefixFrom(key.Addr(), rule.Bits()).Masked().Addr() == rule.Addr()
}

func containsString(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

func anyNumericMatches(conditions []numericCondition, value int) bool {
	for _, condition := range conditions {
		if numericMatches(condition, value) {
			return true
		}
	}
	return false
}

func numericMatches(condition numericCondition, value int) bool {
	switch condition.op {
	case numericExact:
		return value == condition.lo
	case numericAtLeast:
		return value >= condition.lo
	case numericAtMost:
		return value <= condition.lo
	case numericGreater:
		return value > condition.lo
	case numericLess:
		return value < condition.lo
	case numericRange:
		return value >= condition.lo && value <= condition.hi
	default:
		return false
	}
}

func ruleExpired(rule FlowRule, now int64) bool {
	return rule.ExpiresAt != 0 && now >= rule.ExpiresAt
}

func decisionFor(rule FlowRule) Decision {
	action := rule.Actions[0]
	return Decision{
		RuleID: rule.ID,
		Action: action.Kind,
		Target: action.Target,
		Rate:   action.Rate,
	}
}

func actionTieRank(action RuleAction) int {
	// A target-bound disposition is more concrete than a general
	// discard/mark disposition when priority and component specificity tie.
	if strings.TrimSpace(action.Target) != "" {
		return 1
	}
	return 0
}

func cloneFlowRule(rule FlowRule) FlowRule {
	out := rule
	if rule.Components != nil {
		out.Components = make([]MatchComponent, len(rule.Components))
		for i, component := range rule.Components {
			out.Components[i] = component
			if component.Values != nil {
				out.Components[i].Values = append([]string(nil), component.Values...)
			}
		}
	}
	if rule.Actions != nil {
		out.Actions = append([]RuleAction(nil), rule.Actions...)
	}
	return out
}
