package task

import (
	"encoding/json"
	"errors"
	"net"
	"sort"
	"sync"
)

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

// Snapshot encoding markers.
const (
	snapshotFormat  = "gsb/batch66-go-safety-net-12/policy-route-rule-arbiter"
	snapshotVersion = 1
)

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

// compiledPrefix is a validated table prefix ready for longest-match lookup.
type compiledPrefix struct {
	network *net.IPNet
	ones    int
	nextHop string
}

// routeTable is an immutable routing table once installed: its entry slice is
// never mutated in place and the map only drops the whole pointer on removal.
type routeTable struct {
	id       string
	entries  []TableEntry
	prefixes []compiledPrefix
}

// snapshotTable is the serialized form of one routing table.
type snapshotTable struct {
	ID      string       `json:"id"`
	Entries []TableEntry `json:"entries"`
}

// snapshotDocument is the versioned, self-describing arbiter snapshot.
type snapshotDocument struct {
	Format     string          `json:"format"`
	Version    int             `json:"version"`
	Generation int             `json:"generation"`
	NextSeq    int             `json:"next_seq"`
	Rules      []PolicyRule    `json:"rules"`
	Tables     []snapshotTable `json:"tables"`
	Stats      RuleStats       `json:"stats"`
	Last       RouteVerdict    `json:"last"`
}

// PolicyRouteRuleArbiter owns the rule set generations and the routing tables
// they reference. Every state transition and every lookup snapshot binding is
// serialized by mu; a lookup evaluates one consistent generation and the
// table references bound to its critical section.
type PolicyRouteRuleArbiter struct {
	cfg RuleConfig
	mu  sync.Mutex

	generation int
	nextSeq    int
	rules      []PolicyRule
	tables     map[string]*routeTable

	last  RouteVerdict
	stats RuleStats
}

// NewPolicyRouteRuleArbiter builds an empty arbiter with the given bounds.
func NewPolicyRouteRuleArbiter(cfg RuleConfig) *PolicyRouteRuleArbiter {
	return &PolicyRouteRuleArbiter{
		cfg:     cfg,
		tables:  make(map[string]*routeTable),
		nextSeq: 1,
	}
}

// Config returns the bounds the arbiter was built with.
func (a *PolicyRouteRuleArbiter) Config() RuleConfig {
	return a.cfg
}

// validatePolicyRule enforces the field-level constraints of rule ①.
func validatePolicyRule(rule PolicyRule) error {
	if rule.TableID == "" {
		return ErrInvalidArgument
	}
	if rule.Priority < 0 {
		return ErrInvalidArgument
	}
	if rule.SourcePrefix != "" {
		if _, _, err := net.ParseCIDR(rule.SourcePrefix); err != nil {
			return ErrInvalidArgument
		}
	}
	if rule.OnMissing != ConclusionUnreachable && rule.OnMissing != ConclusionReject {
		return ErrInvalidArgument
	}
	return nil
}

// declaredDomains counts the match domains a rule explicitly declares:
// ingress interface, source prefix and packet mark.
func declaredDomains(rule PolicyRule) int {
	domains := 0
	if rule.Ingress != "" {
		domains++
	}
	if rule.SourcePrefix != "" {
		domains++
	}
	if rule.MarkSet {
		domains++
	}
	return domains
}

func totalDeclaredDomains(rules []PolicyRule) int {
	total := 0
	for _, rule := range rules {
		total += declaredDomains(rule)
	}
	return total
}

// orderedRules returns the evaluation order: priority ascending, then
// registration sequence ascending. The returned slice is a copy.
func orderedRules(rules []PolicyRule) []PolicyRule {
	ordered := make([]PolicyRule, len(rules))
	copy(ordered, rules)
	sort.SliceStable(ordered, func(i, j int) bool {
		if ordered[i].Priority != ordered[j].Priority {
			return ordered[i].Priority < ordered[j].Priority
		}
		return ordered[i].Seq < ordered[j].Seq
	})
	return ordered
}

// ruleMatches reports whether every declared domain of the rule matches the
// packet. Undeclared domains do not participate.
func ruleMatches(rule PolicyRule, pkt PacketKey) bool {
	if rule.Ingress != "" && rule.Ingress != pkt.Ingress {
		return false
	}
	if rule.MarkSet && rule.Mark != pkt.Mark {
		return false
	}
	if rule.SourcePrefix != "" && !sourceInPrefix(rule.SourcePrefix, pkt.Source) {
		return false
	}
	return true
}

// sourceInPrefix reports whether source is a parseable IP inside prefix.
// Malformed addresses never match a prefix.
func sourceInPrefix(prefix, source string) bool {
	_, network, err := net.ParseCIDR(prefix)
	if err != nil {
		return false
	}
	ip := net.ParseIP(source)
	if ip == nil {
		return false
	}
	return network.Contains(ip)
}

// compileEntries validates and compiles table entries into longest-prefix
// matchers. Callers validate every entry before invoking it.
func compileEntries(entries []TableEntry) []compiledPrefix {
	compiled := make([]compiledPrefix, 0, len(entries))
	for _, entry := range entries {
		_, network, err := net.ParseCIDR(entry.Prefix)
		if err != nil {
			continue
		}
		ones, _ := network.Mask.Size()
		compiled = append(compiled, compiledPrefix{
			network: network,
			ones:    ones,
			nextHop: entry.NextHop,
		})
	}
	return compiled
}

// longestNextHop resolves source against the table using the longest matching
// prefix. Equal-length duplicate prefixes keep the first entry in slice order,
// which makes resolution deterministic.
func longestNextHop(table *routeTable, source string) (string, bool) {
	ip := net.ParseIP(source)
	if ip == nil {
		return "", false
	}
	bestOnes := -1
	bestNextHop := ""
	for i := range table.prefixes {
		prefix := &table.prefixes[i]
		if prefix.network.Contains(ip) && prefix.ones > bestOnes {
			bestOnes = prefix.ones
			bestNextHop = prefix.nextHop
		}
	}
	if bestOnes < 0 {
		return "", false
	}
	return bestNextHop, true
}

// AddRule appends one rule to the live set and returns its registration
// sequence number.
func (a *PolicyRouteRuleArbiter) AddRule(rule PolicyRule) (int, error) {
	if err := validatePolicyRule(rule); err != nil {
		return 0, err
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	if a.cfg.MaxRules > 0 && len(a.rules) >= a.cfg.MaxRules {
		return 0, ErrRuleBudget
	}
	if a.cfg.MaxMatchDomains > 0 &&
		totalDeclaredDomains(a.rules)+declaredDomains(rule) > a.cfg.MaxMatchDomains {
		return 0, ErrDomainBudget
	}

	seq := a.nextSeq
	if seq <= 0 {
		seq = 1
	}
	a.nextSeq = seq + 1
	rule.Seq = seq
	a.rules = append(a.rules, rule)
	a.generation++
	a.stats.Rules = len(a.rules)
	return seq, nil
}

// RemoveRule removes one rule by registration sequence number.
func (a *PolicyRouteRuleArbiter) RemoveRule(seq int) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	index := -1
	for i := range a.rules {
		if a.rules[i].Seq == seq {
			index = i
			break
		}
	}
	if index < 0 {
		return ErrRuleNotFound
	}
	a.rules = append(a.rules[:index], a.rules[index+1:]...)
	a.generation++
	a.stats.Rules = len(a.rules)
	return nil
}

// Publish replaces the whole rule set and returns the new generation number.
// Every rule is validated and budget checked before the atomic swap; any
// failure leaves the previous rule set untouched.
func (a *PolicyRouteRuleArbiter) Publish(rules []PolicyRule) (int, error) {
	replacement := make([]PolicyRule, len(rules))
	domains := 0
	for i, rule := range rules {
		if err := validatePolicyRule(rule); err != nil {
			return 0, err
		}
		rule.Seq = i + 1
		replacement[i] = rule
		domains += declaredDomains(rule)
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	if a.cfg.MaxRules > 0 && len(replacement) > a.cfg.MaxRules {
		return 0, ErrRuleBudget
	}
	if a.cfg.MaxMatchDomains > 0 && domains > a.cfg.MaxMatchDomains {
		return 0, ErrDomainBudget
	}

	a.rules = replacement
	a.nextSeq = len(replacement) + 1
	a.generation++
	a.stats.Rules = len(a.rules)
	return a.generation, nil
}

// Generation reports the current rule set generation.
func (a *PolicyRouteRuleArbiter) Generation() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.generation
}

// InstallTable installs one routing table. An empty entry list is a valid,
// empty table; duplicate identifiers are rejected.
func (a *PolicyRouteRuleArbiter) InstallTable(id string, entries []TableEntry) error {
	if id == "" {
		return ErrInvalidArgument
	}
	copied := make([]TableEntry, len(entries))
	for i, entry := range entries {
		if entry.NextHop == "" {
			return ErrInvalidArgument
		}
		if _, _, err := net.ParseCIDR(entry.Prefix); err != nil {
			return ErrInvalidArgument
		}
		copied[i] = TableEntry{Prefix: entry.Prefix, NextHop: entry.NextHop}
	}
	compiled := compileEntries(copied)

	a.mu.Lock()
	defer a.mu.Unlock()

	if _, exists := a.tables[id]; exists {
		return ErrTableExists
	}
	if a.cfg.MaxTables > 0 && len(a.tables) >= a.cfg.MaxTables {
		return ErrTableBudget
	}
	a.tables[id] = &routeTable{id: id, entries: copied, prefixes: compiled}
	a.stats.Tables = len(a.tables)
	return nil
}

// RemoveTable drops one routing table. Removal only affects later lookups.
func (a *PolicyRouteRuleArbiter) RemoveTable(id string) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if _, ok := a.tables[id]; !ok {
		return ErrTableNotFound
	}
	delete(a.tables, id)
	a.stats.Tables = len(a.tables)
	return nil
}

// Lookup resolves one packet against the current rule set snapshot and the
// table references bound to this critical section. The whole evaluation runs
// under the arbiter lock, so a concurrent Publish, AddRule, RemoveRule,
// InstallTable or RemoveTable cannot change the conclusion of this lookup.
func (a *PolicyRouteRuleArbiter) Lookup(pkt PacketKey) (RouteVerdict, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	a.stats.Lookups++

	verdict := RouteVerdict{}
	matched := false
	for _, rule := range orderedRules(a.rules) {
		if !ruleMatches(rule, pkt) {
			continue
		}
		matched = true
		a.stats.RuleHits++
		verdict = a.resolveRuleHitLocked(rule, pkt)
		break
	}
	if !matched {
		verdict = a.resolveMainTableLocked(pkt)
	}

	switch verdict.Conclusion {
	case ConclusionUnreachable:
		a.stats.Unreachable++
	case ConclusionReject:
		a.stats.Rejected++
	}

	a.last = verdict
	return verdict, nil
}

// resolveRuleHitLocked evaluates the single winning rule and its referenced
// table. It never falls back to the main table.
func (a *PolicyRouteRuleArbiter) resolveRuleHitLocked(rule PolicyRule, pkt PacketKey) RouteVerdict {
	verdict := RouteVerdict{
		Matched: true,
		RuleSeq: rule.Seq,
		TableID: rule.TableID,
	}

	table, ok := a.tables[rule.TableID]
	if !ok {
		a.stats.TableMissing++
		verdict.Conclusion = rule.OnMissing
		verdict.Reason = ReasonTableMissing
		verdict.Rejected = rule.OnMissing == ConclusionReject
		return verdict
	}

	if nextHop, found := longestNextHop(table, pkt.Source); found {
		verdict.Conclusion = ConclusionForward
		verdict.Reason = ReasonRuleHit
		verdict.NextHop = nextHop
		return verdict
	}

	verdict.Conclusion = ConclusionUnreachable
	verdict.Reason = ReasonNoRoute
	return verdict
}

// resolveMainTableLocked is the no-rule-hit path that consults the main
// table. It never consults any rule-referenced table.
func (a *PolicyRouteRuleArbiter) resolveMainTableLocked(pkt PacketKey) RouteVerdict {
	verdict := RouteVerdict{
		Matched: false,
		TableID: MainTableID,
	}

	table, ok := a.tables[MainTableID]
	if !ok {
		verdict.Conclusion = ConclusionUnreachable
		verdict.Reason = ReasonNoMainTable
		return verdict
	}

	a.stats.MainTableFallbacks++
	if nextHop, found := longestNextHop(table, pkt.Source); found {
		verdict.Conclusion = ConclusionForward
		verdict.Reason = ReasonMainTable
		verdict.NextHop = nextHop
		return verdict
	}

	verdict.Conclusion = ConclusionUnreachable
	verdict.Reason = ReasonNoRoute
	return verdict
}

// Rules returns the current rules ordered by priority and registration
// sequence. The returned slice is an independent copy.
func (a *PolicyRouteRuleArbiter) Rules() []PolicyRule {
	a.mu.Lock()
	defer a.mu.Unlock()
	return orderedRules(a.rules)
}

// TableIDs returns the identifiers of all installed tables in sorted order.
func (a *PolicyRouteRuleArbiter) TableIDs() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	ids := make([]string, 0, len(a.tables))
	for id := range a.tables {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// Stats reports the counters of the arbiter. The rule and table counts are
// gauges derived from the live state.
func (a *PolicyRouteRuleArbiter) Stats() RuleStats {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.stats.Rules = len(a.rules)
	a.stats.Tables = len(a.tables)
	return a.stats
}

// LastVerdict returns the conclusion of the most recent lookup.
func (a *PolicyRouteRuleArbiter) LastVerdict() RouteVerdict {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.last
}

// Snapshot exports rules, tables, generation and counters as a versioned
// JSON document.
func (a *PolicyRouteRuleArbiter) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	a.stats.Rules = len(a.rules)
	a.stats.Tables = len(a.tables)

	doc := snapshotDocument{
		Format:     snapshotFormat,
		Version:    snapshotVersion,
		Generation: a.generation,
		NextSeq:    a.nextSeq,
		Rules:      append([]PolicyRule(nil), a.rules...),
		Stats:      a.stats,
		Last:       a.last,
	}

	ids := make([]string, 0, len(a.tables))
	for id := range a.tables {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		table := a.tables[id]
		doc.Tables = append(doc.Tables, snapshotTable{
			ID:      table.id,
			Entries: append([]TableEntry(nil), table.entries...),
		})
	}

	return json.Marshal(doc)
}

// Restore replaces the whole arbiter state with a snapshot. Any malformed or
// unrecognized payload returns ErrBadSnapshot and leaves the current state
// untouched.
func (a *PolicyRouteRuleArbiter) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var doc snapshotDocument
	if err := json.Unmarshal(data, &doc); err != nil {
		return ErrBadSnapshot
	}
	if doc.Format != snapshotFormat || doc.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	if doc.Generation < 0 || doc.NextSeq < 0 {
		return ErrBadSnapshot
	}
	if doc.Stats.Rules < 0 || doc.Stats.Tables < 0 || doc.Stats.Lookups < 0 ||
		doc.Stats.RuleHits < 0 || doc.Stats.MainTableFallbacks < 0 ||
		doc.Stats.TableMissing < 0 || doc.Stats.Unreachable < 0 || doc.Stats.Rejected < 0 {
		return ErrBadSnapshot
	}

	rules := make([]PolicyRule, len(doc.Rules))
	seenSeq := make(map[int]bool, len(doc.Rules))
	maxSeq := 0
	domains := 0
	for i, rule := range doc.Rules {
		if err := validatePolicyRule(rule); err != nil {
			return ErrBadSnapshot
		}
		if rule.Seq <= 0 || seenSeq[rule.Seq] {
			return ErrBadSnapshot
		}
		seenSeq[rule.Seq] = true
		if rule.Seq > maxSeq {
			maxSeq = rule.Seq
		}
		domains += declaredDomains(rule)
		rules[i] = rule
	}
	if a.cfg.MaxRules > 0 && len(rules) > a.cfg.MaxRules {
		return ErrBadSnapshot
	}
	if a.cfg.MaxMatchDomains > 0 && domains > a.cfg.MaxMatchDomains {
		return ErrBadSnapshot
	}

	tables := make(map[string]*routeTable, len(doc.Tables))
	for _, tableDoc := range doc.Tables {
		if tableDoc.ID == "" {
			return ErrBadSnapshot
		}
		if _, duplicate := tables[tableDoc.ID]; duplicate {
			return ErrBadSnapshot
		}
		table := &routeTable{
			id:      tableDoc.ID,
			entries: make([]TableEntry, len(tableDoc.Entries)),
		}
		for i, entry := range tableDoc.Entries {
			if entry.NextHop == "" {
				return ErrBadSnapshot
			}
			if _, _, err := net.ParseCIDR(entry.Prefix); err != nil {
				return ErrBadSnapshot
			}
			table.entries[i] = TableEntry{Prefix: entry.Prefix, NextHop: entry.NextHop}
		}
		table.prefixes = compileEntries(table.entries)
		tables[tableDoc.ID] = table
	}
	if a.cfg.MaxTables > 0 && len(tables) > a.cfg.MaxTables {
		return ErrBadSnapshot
	}

	nextSeq := doc.NextSeq
	if nextSeq < maxSeq+1 {
		nextSeq = maxSeq + 1
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	a.generation = doc.Generation
	a.nextSeq = nextSeq
	a.rules = rules
	a.tables = tables
	// The snapshot document carries the historical audit counters for
	// export, but Restore installs the restored configuration as a fresh
	// audit epoch: counters afterwards describe lookups and decisions made
	// against the restored state. Rule and table gauges are derived live.
	a.stats = RuleStats{}
	a.last = doc.Last
	return nil
}
