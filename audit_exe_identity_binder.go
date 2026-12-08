package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

// Errors reported while binding audit rules to executable identities and while
// matching audit events against the binding table.
var (
	ErrInvalidRequest    = errors.New("invalid request")
	ErrRuleExists        = errors.New("rule already bound")
	ErrRuleNotFound      = errors.New("rule not found")
	ErrIdentityNotFound  = errors.New("no binding for path")
	ErrSameIdentity      = errors.New("identity unchanged")
	ErrIdentityRuleLimit = errors.New("identity rule budget exceeded")
	ErrBindingBudget     = errors.New("binding table budget exceeded")
	ErrGenerationBudget  = errors.New("binding generation budget exceeded")
	ErrBadSnapshot       = errors.New("malformed identity binder snapshot")
)

// Reasons reported for one rule in a match report.
const (
	ReasonMatched          = "identity_matched"
	ReasonIdentityMismatch = "identity_mismatch"
	ReasonBindingInvalid   = "binding_invalid"
	ReasonIdentityMissing  = "identity_missing"
)

// Snapshot envelope markers used to reject unrelated payloads.
const (
	snapshotKind    = "audit_exe_identity_binder"
	snapshotVersion = 1
)

// ExeIdentity is the device, inode and generation triple that identifies one
// executable file independently of its path.
type ExeIdentity struct {
	Device     uint64
	Inode      uint64
	Generation uint64
}

// BinderConfig carries the bounds on rules per identity, bindings in the table
// and binding generations.
type BinderConfig struct {
	MaxRulesPerIdentity int
	MaxBindings         int
	MaxGenerations      int
}

// AuditRule is one rule binding as stored in the binder.
type AuditRule struct {
	RuleID            string
	Path              string
	Identity          ExeIdentity
	BindingGeneration int
	Valid             bool
	InvalidReason     string
}

// AuditEvent is one event delivered by the audit pipeline. Identity is nil
// when the executable identity could not be read.
type AuditEvent struct {
	EventID  string
	Path     string
	Identity *ExeIdentity
}

// RuleMatch is the verdict for one rule.
type RuleMatch struct {
	RuleID  string
	Matched bool
	Reason  string
}

// MatchReport is the verdict for one audit event over the whole binding table.
type MatchReport struct {
	EventID         string
	Matched         int
	MissingIdentity bool
	Matches         []RuleMatch
}

// BinderStats reports the current occupancy of the binding table.
type BinderStats struct {
	Rules                 int
	ValidRules            int
	InvalidRules          int
	Identities            int
	Generations           int
	MissingIdentityEvents int
	Invalidated           int
}

// snapshotEnvelope is the on-disk representation of one binder state.
type snapshotEnvelope struct {
	Kind                  string       `json:"kind"`
	Version               int          `json:"version"`
	Config                BinderConfig `json:"config"`
	Generation            int          `json:"generation"`
	MissingIdentityEvents int          `json:"missing_identity_events"`
	Invalidated           int          `json:"invalidated"`
	Rules                 []AuditRule  `json:"rules"`
}

// AuditExeIdentityBinder owns audit rule bindings keyed by executable
// identity and answers match queries against a consistent snapshot.
type AuditExeIdentityBinder struct {
	cfg                   BinderConfig
	mu                    sync.Mutex
	rules                 map[string]*AuditRule
	generation            int
	missingIdentityEvents int
	invalidated           int
}

// NewAuditExeIdentityBinder builds an empty binder with the given bounds.
func NewAuditExeIdentityBinder(cfg BinderConfig) *AuditExeIdentityBinder {
	return &AuditExeIdentityBinder{
		cfg:   cfg,
		rules: make(map[string]*AuditRule),
	}
}

// Config returns the bounds the binder was built with.
func (b *AuditExeIdentityBinder) Config() BinderConfig {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.cfg
}

// Bind registers one audit rule for the given path and identity.
func (b *AuditExeIdentityBinder) Bind(ruleID, path string, id ExeIdentity) error {
	if !validText(ruleID) || !validText(path) || !validIdentity(id) {
		return ErrInvalidRequest
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if _, exists := b.rules[ruleID]; exists {
		return ErrRuleExists
	}
	if len(b.rules) >= b.cfg.MaxBindings {
		return ErrBindingBudget
	}
	if b.countIdentityLocked(id) >= b.cfg.MaxRulesPerIdentity {
		return ErrIdentityRuleLimit
	}
	if err := b.bumpGenerationLocked(); err != nil {
		return err
	}
	b.rules[ruleID] = &AuditRule{
		RuleID:            ruleID,
		Path:              path,
		Identity:          id,
		BindingGeneration: b.generation,
		Valid:             true,
	}
	return nil
}

// ReplaceIdentity records that the file at path was replaced by next. Rules
// still bound to the old identity are invalidated and the count of newly
// invalidated rules is returned.
func (b *AuditExeIdentityBinder) ReplaceIdentity(path string, next ExeIdentity) (int, error) {
	if !validText(path) || !validIdentity(next) {
		return 0, ErrInvalidRequest
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	atPath := b.rulesAtPathLocked(path)
	if len(atPath) == 0 {
		return 0, ErrIdentityNotFound
	}
	oldIdentities := make(map[ExeIdentity]struct{}, len(atPath))
	for _, rule := range atPath {
		oldIdentities[rule.Identity] = struct{}{}
	}
	if _, alreadyCurrent := oldIdentities[next]; alreadyCurrent && len(oldIdentities) == 1 {
		return 0, ErrSameIdentity
	}

	newlyInvalid := make([]*AuditRule, 0)
	for _, rule := range b.rules {
		_, isOld := oldIdentities[rule.Identity]
		if isOld && rule.Identity != next && rule.Valid {
			newlyInvalid = append(newlyInvalid, rule)
		}
	}
	if err := b.bumpGenerationLocked(); err != nil {
		return 0, err
	}
	for _, rule := range newlyInvalid {
		rule.Valid = false
		rule.InvalidReason = ReasonBindingInvalid
	}
	b.invalidated += len(newlyInvalid)
	return len(newlyInvalid), nil
}

// Rebind points an existing rule at a new identity and clears its invalidity.
func (b *AuditExeIdentityBinder) Rebind(ruleID string, id ExeIdentity) error {
	if !validText(ruleID) || !validIdentity(id) {
		return ErrInvalidRequest
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	rule, exists := b.rules[ruleID]
	if !exists {
		return ErrRuleNotFound
	}
	if rule.Valid && rule.Identity == id {
		return nil
	}
	if b.countIdentityExceptLocked(id, ruleID) >= b.cfg.MaxRulesPerIdentity {
		return ErrIdentityRuleLimit
	}
	if err := b.bumpGenerationLocked(); err != nil {
		return err
	}
	rule.Identity = id
	rule.Valid = true
	rule.InvalidReason = ""
	rule.BindingGeneration = b.generation
	return nil
}

// Rule returns one binding.
func (b *AuditExeIdentityBinder) Rule(ruleID string) (AuditRule, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	rule, exists := b.rules[ruleID]
	if !exists {
		return AuditRule{}, false
	}
	return *rule, true
}

// RulesFor returns the valid rule identifiers bound to exactly id, sorted.
func (b *AuditExeIdentityBinder) RulesFor(id ExeIdentity) []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	ruleIDs := make([]string, 0)
	for ruleID, rule := range b.rules {
		if rule.Valid && rule.Identity == id {
			ruleIDs = append(ruleIDs, ruleID)
		}
	}
	sort.Strings(ruleIDs)
	return ruleIDs
}

// Match evaluates one audit event against a single snapshot of the binding
// table. The table snapshot and the verdict are produced under one lock, so a
// concurrent mutation can never yield a half-old, half-new result.
func (b *AuditExeIdentityBinder) Match(ev AuditEvent) (MatchReport, error) {
	if !validText(ev.EventID) || !validText(ev.Path) {
		return MatchReport{}, ErrInvalidRequest
	}
	b.mu.Lock()
	defer b.mu.Unlock()

	ruleIDs := make([]string, 0, len(b.rules))
	for ruleID := range b.rules {
		ruleIDs = append(ruleIDs, ruleID)
	}
	sort.Strings(ruleIDs)

	report := MatchReport{
		EventID:         ev.EventID,
		MissingIdentity: ev.Identity == nil,
		Matches:         make([]RuleMatch, 0, len(ruleIDs)),
	}
	if ev.Identity == nil {
		b.missingIdentityEvents++
		for _, ruleID := range ruleIDs {
			report.Matches = append(report.Matches, RuleMatch{
				RuleID: ruleID,
				Reason: ReasonIdentityMissing,
			})
		}
		return report, nil
	}
	for _, ruleID := range ruleIDs {
		rule := b.rules[ruleID]
		verdict := RuleMatch{RuleID: ruleID}
		switch {
		case !rule.Valid:
			verdict.Reason = ReasonBindingInvalid
		case rule.Identity != *ev.Identity:
			verdict.Reason = ReasonIdentityMismatch
		default:
			verdict.Matched = true
			verdict.Reason = ReasonMatched
			report.Matched++
		}
		report.Matches = append(report.Matches, verdict)
	}
	return report, nil
}

// Stats reports the current binding table occupancy.
func (b *AuditExeIdentityBinder) Stats() BinderStats {
	b.mu.Lock()
	defer b.mu.Unlock()
	stats := BinderStats{
		Rules:                 len(b.rules),
		Generations:           b.generation,
		MissingIdentityEvents: b.missingIdentityEvents,
		Invalidated:           b.invalidated,
	}
	identities := make(map[ExeIdentity]struct{}, len(b.rules))
	for _, rule := range b.rules {
		identities[rule.Identity] = struct{}{}
		if rule.Valid {
			stats.ValidRules++
		} else {
			stats.InvalidRules++
		}
	}
	stats.Identities = len(identities)
	return stats
}

// Snapshot exports rules, identities, invalidity marks and generation state.
func (b *AuditExeIdentityBinder) Snapshot() ([]byte, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	ruleIDs := make([]string, 0, len(b.rules))
	for ruleID := range b.rules {
		ruleIDs = append(ruleIDs, ruleID)
	}
	sort.Strings(ruleIDs)
	rules := make([]AuditRule, 0, len(ruleIDs))
	for _, ruleID := range ruleIDs {
		rules = append(rules, *b.rules[ruleID])
	}
	envelope := snapshotEnvelope{
		Kind:                  snapshotKind,
		Version:               snapshotVersion,
		Config:                b.cfg,
		Generation:            b.generation,
		MissingIdentityEvents: b.missingIdentityEvents,
		Invalidated:           b.invalidated,
		Rules:                 rules,
	}
	return json.Marshal(envelope)
}

// Restore replaces the whole binder state from a snapshot. Malformed payloads
// are rejected without touching the current binding table.
func (b *AuditExeIdentityBinder) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}
	var envelope snapshotEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return ErrBadSnapshot
	}
	if envelope.Kind != snapshotKind || envelope.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	if envelope.Generation < 0 || envelope.MissingIdentityEvents < 0 || envelope.Invalidated < 0 {
		return ErrBadSnapshot
	}
	rules := make(map[string]*AuditRule, len(envelope.Rules))
	for i := range envelope.Rules {
		rule := envelope.Rules[i]
		if !validText(rule.RuleID) || !validText(rule.Path) || !validIdentity(rule.Identity) {
			return ErrBadSnapshot
		}
		if rule.BindingGeneration <= 0 || rule.BindingGeneration > envelope.Generation {
			return ErrBadSnapshot
		}
		if !rule.Valid && rule.InvalidReason == "" {
			return ErrBadSnapshot
		}
		if _, duplicated := rules[rule.RuleID]; duplicated {
			return ErrBadSnapshot
		}
		stored := rule
		rules[rule.RuleID] = &stored
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.cfg = envelope.Config
	b.rules = rules
	b.generation = envelope.Generation
	b.missingIdentityEvents = envelope.MissingIdentityEvents
	b.invalidated = envelope.Invalidated
	return nil
}

// validText reports whether s contains at least one non-space character.
func validText(s string) bool {
	return strings.TrimSpace(s) != ""
}

// validIdentity reports whether the device, inode and generation triple is
// fully populated.
func validIdentity(id ExeIdentity) bool {
	return id.Device > 0 && id.Inode > 0 && id.Generation > 0
}

// bumpGenerationLocked advances the generation while enforcing its budget.
func (b *AuditExeIdentityBinder) bumpGenerationLocked() error {
	if b.generation >= b.cfg.MaxGenerations {
		return ErrGenerationBudget
	}
	b.generation++
	return nil
}

// countIdentityLocked counts every rule (valid or invalid) bound to id.
func (b *AuditExeIdentityBinder) countIdentityLocked(id ExeIdentity) int {
	count := 0
	for _, rule := range b.rules {
		if rule.Identity == id {
			count++
		}
	}
	return count
}

// countIdentityExceptLocked counts rules bound to id excluding one rule.
func (b *AuditExeIdentityBinder) countIdentityExceptLocked(id ExeIdentity, excludedRuleID string) int {
	count := 0
	for ruleID, rule := range b.rules {
		if ruleID != excludedRuleID && rule.Identity == id {
			count++
		}
	}
	return count
}

// rulesAtPathLocked returns the rules registered against path, in a stable
// order. Paths are recorded at bind time and never rewritten by hard links.
func (b *AuditExeIdentityBinder) rulesAtPathLocked(path string) []*AuditRule {
	ruleIDs := make([]string, 0)
	for ruleID, rule := range b.rules {
		if rule.Path == path {
			ruleIDs = append(ruleIDs, ruleID)
		}
	}
	sort.Strings(ruleIDs)
	rules := make([]*AuditRule, 0, len(ruleIDs))
	for _, ruleID := range ruleIDs {
		rules = append(rules, b.rules[ruleID])
	}
	return rules
}
