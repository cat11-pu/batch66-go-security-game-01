package task

import (
	"errors"
	"reflect"
	"testing"

	impl "gsb/batch66-go-safety-net-12"
)

func newArbiter(cfg impl.RuleConfig) *impl.PolicyRouteRuleArbiter {
	return impl.NewPolicyRouteRuleArbiter(cfg)
}

func addRule(t *testing.T, a *impl.PolicyRouteRuleArbiter, rule impl.PolicyRule) int {
	t.Helper()
	seq, err := a.AddRule(rule)
	if err != nil {
		t.Fatalf("AddRule(%+v) failed: %v", rule, err)
	}
	return seq
}

func installTable(t *testing.T, a *impl.PolicyRouteRuleArbiter, id string, entries []impl.TableEntry) {
	t.Helper()
	if err := a.InstallTable(id, entries); err != nil {
		t.Fatalf("InstallTable(%q) failed: %v", id, err)
	}
}

func mustLookup(t *testing.T, a *impl.PolicyRouteRuleArbiter, pkt impl.PacketKey) impl.RouteVerdict {
	t.Helper()
	verdict, err := a.Lookup(pkt)
	if err != nil {
		t.Fatalf("Lookup(%+v) failed: %v", pkt, err)
	}
	return verdict
}

func TestAddRuleValidatesFields(t *testing.T) {
	a := newArbiter(impl.RuleConfig{MaxRules: 8, MaxMatchDomains: 8, MaxTables: 8})
	if _, err := a.AddRule(impl.PolicyRule{Priority: 10, OnMissing: impl.ConclusionUnreachable}); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty table error = %v, want ErrInvalidArgument", err)
	}
	if _, err := a.AddRule(impl.PolicyRule{Priority: -1, TableID: "t", OnMissing: impl.ConclusionUnreachable}); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("negative priority error = %v, want ErrInvalidArgument", err)
	}
	if _, err := a.AddRule(impl.PolicyRule{Priority: 1, SourcePrefix: "10.0.0.0/33", TableID: "t", OnMissing: impl.ConclusionUnreachable}); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("bad prefix error = %v, want ErrInvalidArgument", err)
	}
	if _, err := a.AddRule(impl.PolicyRule{Priority: 1, TableID: "t", OnMissing: "drop"}); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("bad conclusion error = %v, want ErrInvalidArgument", err)
	}
	if stats := a.Stats(); stats.Rules != 0 {
		t.Fatalf("stats after rejected rules = %+v, want no rules", stats)
	}
}

func TestAddRuleAssignsIncreasingSequence(t *testing.T) {
	a := newArbiter(impl.RuleConfig{MaxRules: 8, MaxMatchDomains: 8, MaxTables: 8})
	first := addRule(t, a, impl.PolicyRule{Priority: 20, Ingress: "eth0", TableID: "t", OnMissing: impl.ConclusionUnreachable})
	second := addRule(t, a, impl.PolicyRule{Priority: 10, Ingress: "eth1", TableID: "t", OnMissing: impl.ConclusionUnreachable})
	if first != 1 || second != 2 {
		t.Fatalf("registration sequences = %d/%d, want 1/2", first, second)
	}
	if generation := a.Generation(); generation != 2 {
		t.Fatalf("generation = %d, want 2 after two additions", generation)
	}
	rules := a.Rules()
	if len(rules) != 2 || rules[0].Seq != 2 || rules[1].Seq != 1 {
		t.Fatalf("rules = %+v, want two rules ordered by priority", rules)
	}
}

func TestRulePriorityOrderDecidesMatch(t *testing.T) {
	a := newArbiter(impl.RuleConfig{MaxRules: 8, MaxMatchDomains: 8, MaxTables: 8})
	installTable(t, a, "table-a", []impl.TableEntry{{Prefix: "0.0.0.0/0", NextHop: "hop-a"}})
	installTable(t, a, "table-b", []impl.TableEntry{{Prefix: "0.0.0.0/0", NextHop: "hop-b"}})
	addRule(t, a, impl.PolicyRule{Priority: 20, Ingress: "eth0", TableID: "table-a", OnMissing: impl.ConclusionUnreachable})
	addRule(t, a, impl.PolicyRule{Priority: 10, Ingress: "eth0", TableID: "table-b", OnMissing: impl.ConclusionUnreachable})

	verdict := mustLookup(t, a, impl.PacketKey{Ingress: "eth0", Source: "10.1.2.3"})
	if !verdict.Matched || verdict.NextHop != "hop-b" || verdict.RuleSeq != 2 {
		t.Fatalf("verdict = %+v, want the lower priority rule to win with hop-b", verdict)
	}
	if verdict.Conclusion != impl.ConclusionForward || verdict.Reason != impl.ReasonRuleHit {
		t.Fatalf("verdict = %+v, want a rule hit forwarding", verdict)
	}
}

func TestUndeclaredDomainsAreIgnored(t *testing.T) {
	a := newArbiter(impl.RuleConfig{MaxRules: 8, MaxMatchDomains: 8, MaxTables: 8})
	installTable(t, a, impl.MainTableID, []impl.TableEntry{{Prefix: "0.0.0.0/0", NextHop: "hop-main"}})
	installTable(t, a, "table-mark", []impl.TableEntry{{Prefix: "0.0.0.0/0", NextHop: "hop-mark"}})
	rule := impl.PolicyRule{Priority: 10, MarkSet: true, Mark: 7, TableID: "table-mark", OnMissing: impl.ConclusionUnreachable}
	addRule(t, a, rule)

	hit := mustLookup(t, a, impl.PacketKey{Ingress: "eth9", Source: "172.16.0.9", Mark: 7})
	if hit.NextHop != "hop-mark" || hit.RuleSeq != 1 {
		t.Fatalf("marked verdict = %+v, want the rule on table-mark", hit)
	}
	miss := mustLookup(t, a, impl.PacketKey{Ingress: "eth9", Source: "172.16.0.9", Mark: 8})
	if miss.NextHop != "hop-main" || miss.Reason != impl.ReasonMainTable {
		t.Fatalf("unmarked verdict = %+v, want the main table", miss)
	}
}

func TestDeclaredDomainsMustAllMatch(t *testing.T) {
	a := newArbiter(impl.RuleConfig{MaxRules: 8, MaxMatchDomains: 8, MaxTables: 8})
	installTable(t, a, impl.MainTableID, []impl.TableEntry{{Prefix: "0.0.0.0/0", NextHop: "hop-main"}})
	installTable(t, a, "table-routed", []impl.TableEntry{{Prefix: "0.0.0.0/0", NextHop: "hop-routed"}})
	addRule(t, a, impl.PolicyRule{
		Priority: 10, Ingress: "eth0", MarkSet: true, Mark: 7,
		TableID: "table-routed", OnMissing: impl.ConclusionUnreachable,
	})

	wrongMark := mustLookup(t, a, impl.PacketKey{Ingress: "eth0", Source: "10.0.0.1", Mark: 8})
	if wrongMark.NextHop != "hop-main" {
		t.Fatalf("wrong mark verdict = %+v, want the main table", wrongMark)
	}
	wrongIngress := mustLookup(t, a, impl.PacketKey{Ingress: "eth1", Source: "10.0.0.1", Mark: 7})
	if wrongIngress.NextHop != "hop-main" {
		t.Fatalf("wrong ingress verdict = %+v, want the main table", wrongIngress)
	}
	both := mustLookup(t, a, impl.PacketKey{Ingress: "eth0", Source: "10.0.0.1", Mark: 7})
	if both.NextHop != "hop-routed" || both.RuleSeq != 1 {
		t.Fatalf("matching verdict = %+v, want the rule on table-routed", both)
	}
}

func TestMissingRuleTableDoesNotFallBack(t *testing.T) {
	a := newArbiter(impl.RuleConfig{MaxRules: 8, MaxMatchDomains: 8, MaxTables: 8})
	installTable(t, a, impl.MainTableID, []impl.TableEntry{{Prefix: "0.0.0.0/0", NextHop: "hop-main"}})
	addRule(t, a, impl.PolicyRule{Priority: 10, Ingress: "eth0", TableID: "table-missing", OnMissing: impl.ConclusionUnreachable})

	verdict := mustLookup(t, a, impl.PacketKey{Ingress: "eth0", Source: "10.0.0.1"})
	if verdict.Conclusion != impl.ConclusionUnreachable || verdict.Reason != impl.ReasonTableMissing {
		t.Fatalf("verdict = %+v, want unreachable table-missing", verdict)
	}
	if verdict.NextHop != "" || !verdict.Matched {
		t.Fatalf("verdict = %+v, want a rule hit without a next hop", verdict)
	}
	stats := a.Stats()
	if stats.MainTableFallbacks != 0 || stats.TableMissing != 1 {
		t.Fatalf("stats = %+v, want no main fallback and one missing table", stats)
	}
}

func TestOnMissingReject(t *testing.T) {
	a := newArbiter(impl.RuleConfig{MaxRules: 8, MaxMatchDomains: 8, MaxTables: 8})
	installTable(t, a, impl.MainTableID, []impl.TableEntry{{Prefix: "0.0.0.0/0", NextHop: "hop-main"}})
	addRule(t, a, impl.PolicyRule{Priority: 10, Ingress: "eth0", TableID: "table-missing", OnMissing: impl.ConclusionReject})

	verdict := mustLookup(t, a, impl.PacketKey{Ingress: "eth0", Source: "10.0.0.1"})
	if !verdict.Rejected || verdict.Conclusion != impl.ConclusionReject || verdict.Reason != impl.ReasonTableMissing {
		t.Fatalf("verdict = %+v, want a rejection with table-missing", verdict)
	}
	if stats := a.Stats(); stats.Rejected != 1 || stats.MainTableFallbacks != 0 {
		t.Fatalf("stats = %+v, want one rejection and no main fallback", stats)
	}
}

func TestTableLongestPrefixWins(t *testing.T) {
	a := newArbiter(impl.RuleConfig{MaxRules: 8, MaxMatchDomains: 8, MaxTables: 8})
	installTable(t, a, "table-routed", []impl.TableEntry{
		{Prefix: "10.0.0.0/8", NextHop: "hop-wide"},
		{Prefix: "10.1.0.0/16", NextHop: "hop-narrow"},
	})
	addRule(t, a, impl.PolicyRule{Priority: 10, Ingress: "eth0", TableID: "table-routed", OnMissing: impl.ConclusionUnreachable})

	narrow := mustLookup(t, a, impl.PacketKey{Ingress: "eth0", Source: "10.1.2.3"})
	if narrow.NextHop != "hop-narrow" {
		t.Fatalf("narrow verdict = %+v, want the /16 next hop", narrow)
	}
	wide := mustLookup(t, a, impl.PacketKey{Ingress: "eth0", Source: "10.2.3.4"})
	if wide.NextHop != "hop-wide" {
		t.Fatalf("wide verdict = %+v, want the /8 next hop", wide)
	}
}

func TestTableWithoutMatchingEntryIsUnreachable(t *testing.T) {
	a := newArbiter(impl.RuleConfig{MaxRules: 8, MaxMatchDomains: 8, MaxTables: 8})
	installTable(t, a, impl.MainTableID, []impl.TableEntry{{Prefix: "0.0.0.0/0", NextHop: "hop-main"}})
	installTable(t, a, "table-routed", []impl.TableEntry{{Prefix: "192.168.0.0/16", NextHop: "hop-lan"}})
	addRule(t, a, impl.PolicyRule{Priority: 10, Ingress: "eth0", TableID: "table-routed", OnMissing: impl.ConclusionUnreachable})

	verdict := mustLookup(t, a, impl.PacketKey{Ingress: "eth0", Source: "10.0.0.1"})
	if verdict.Conclusion != impl.ConclusionUnreachable || verdict.Reason != impl.ReasonNoRoute {
		t.Fatalf("verdict = %+v, want unreachable no-route", verdict)
	}
	if verdict.NextHop != "" || !verdict.Matched {
		t.Fatalf("verdict = %+v, want a rule hit without a next hop", verdict)
	}
	if stats := a.Stats(); stats.MainTableFallbacks != 0 {
		t.Fatalf("stats = %+v, want no main table fallback", stats)
	}
}

func TestNoRuleFallsBackToMainTable(t *testing.T) {
	a := newArbiter(impl.RuleConfig{MaxRules: 8, MaxMatchDomains: 8, MaxTables: 8})
	installTable(t, a, impl.MainTableID, []impl.TableEntry{{Prefix: "0.0.0.0/0", NextHop: "hop-main"}})

	verdict := mustLookup(t, a, impl.PacketKey{Ingress: "eth0", Source: "203.0.113.9"})
	if verdict.Matched || verdict.Conclusion != impl.ConclusionForward || verdict.NextHop != "hop-main" {
		t.Fatalf("verdict = %+v, want a main table forward", verdict)
	}
	if verdict.Reason != impl.ReasonMainTable || verdict.TableID != impl.MainTableID {
		t.Fatalf("verdict = %+v, want main-table reason and identifier", verdict)
	}
	if stats := a.Stats(); stats.MainTableFallbacks != 1 {
		t.Fatalf("stats = %+v, want one main table fallback", stats)
	}
}

func TestMissingMainTableIsUnreachable(t *testing.T) {
	a := newArbiter(impl.RuleConfig{MaxRules: 8, MaxMatchDomains: 8, MaxTables: 8})
	verdict := mustLookup(t, a, impl.PacketKey{Ingress: "eth0", Source: "203.0.113.9"})
	if verdict.Conclusion != impl.ConclusionUnreachable || verdict.Reason != impl.ReasonNoMainTable {
		t.Fatalf("verdict = %+v, want unreachable no-main-table", verdict)
	}
	if stats := a.Stats(); stats.Unreachable != 1 || stats.MainTableFallbacks != 0 {
		t.Fatalf("stats = %+v, want one unreachable conclusion", stats)
	}
}

func TestPublishReplacesRuleSet(t *testing.T) {
	a := newArbiter(impl.RuleConfig{MaxRules: 8, MaxMatchDomains: 8, MaxTables: 8})
	installTable(t, a, "table-routed", []impl.TableEntry{{Prefix: "0.0.0.0/0", NextHop: "hop-routed"}})
	addRule(t, a, impl.PolicyRule{Priority: 99, Ingress: "eth9", TableID: "table-routed", OnMissing: impl.ConclusionUnreachable})
	before := a.Generation()

	generation, err := a.Publish([]impl.PolicyRule{
		{Priority: 5, Ingress: "eth0", TableID: "table-routed", OnMissing: impl.ConclusionUnreachable},
		{Priority: 6, Ingress: "eth1", TableID: "table-routed", OnMissing: impl.ConclusionUnreachable},
	})
	if err != nil {
		t.Fatalf("Publish failed: %v", err)
	}
	if generation <= before || a.Generation() != generation {
		t.Fatalf("generation = %d (was %d), want a new generation", generation, before)
	}
	rules := a.Rules()
	if len(rules) != 2 || rules[0].Seq != 1 || rules[1].Seq != 2 || rules[0].Ingress != "eth0" {
		t.Fatalf("rules after publish = %+v, want the two new rules", rules)
	}
	if err := a.RemoveRule(99); !errors.Is(err, impl.ErrRuleNotFound) {
		t.Fatalf("remove old sequence error = %v, want ErrRuleNotFound", err)
	}
}

func TestRuleAndDomainBudgets(t *testing.T) {
	a := newArbiter(impl.RuleConfig{MaxRules: 2, MaxMatchDomains: 8, MaxTables: 8})
	addRule(t, a, impl.PolicyRule{Priority: 10, Ingress: "eth0", TableID: "t", OnMissing: impl.ConclusionUnreachable})
	addRule(t, a, impl.PolicyRule{Priority: 20, Ingress: "eth1", TableID: "t", OnMissing: impl.ConclusionUnreachable})
	if _, err := a.AddRule(impl.PolicyRule{Priority: 30, Ingress: "eth2", TableID: "t", OnMissing: impl.ConclusionUnreachable}); !errors.Is(err, impl.ErrRuleBudget) {
		t.Fatalf("rule budget error = %v, want ErrRuleBudget", err)
	}
	if stats := a.Stats(); stats.Rules != 2 {
		t.Fatalf("stats = %+v, want two rules", stats)
	}

	b := newArbiter(impl.RuleConfig{MaxRules: 8, MaxMatchDomains: 1, MaxTables: 8})
	addRule(t, b, impl.PolicyRule{Priority: 10, Ingress: "eth0", TableID: "t", OnMissing: impl.ConclusionUnreachable})
	if _, err := b.AddRule(impl.PolicyRule{Priority: 20, MarkSet: true, Mark: 3, TableID: "t", OnMissing: impl.ConclusionUnreachable}); !errors.Is(err, impl.ErrDomainBudget) {
		t.Fatalf("domain budget error = %v, want ErrDomainBudget", err)
	}
}

func TestTableBudgetsAndRemoval(t *testing.T) {
	a := newArbiter(impl.RuleConfig{MaxRules: 8, MaxMatchDomains: 8, MaxTables: 2})
	installTable(t, a, impl.MainTableID, []impl.TableEntry{{Prefix: "0.0.0.0/0", NextHop: "hop-main"}})
	installTable(t, a, "table-routed", []impl.TableEntry{{Prefix: "10.0.0.0/8", NextHop: "hop-routed"}})
	if err := a.InstallTable("table-extra", nil); !errors.Is(err, impl.ErrTableBudget) {
		t.Fatalf("table budget error = %v, want ErrTableBudget", err)
	}
	if err := a.InstallTable(impl.MainTableID, nil); !errors.Is(err, impl.ErrTableExists) {
		t.Fatalf("duplicate table error = %v, want ErrTableExists", err)
	}
	if err := a.RemoveTable("table-routed"); err != nil {
		t.Fatalf("RemoveTable failed: %v", err)
	}
	if err := a.RemoveTable("table-routed"); !errors.Is(err, impl.ErrTableNotFound) {
		t.Fatalf("second remove error = %v, want ErrTableNotFound", err)
	}
	if ids := a.TableIDs(); len(ids) != 1 || ids[0] != impl.MainTableID {
		t.Fatalf("table identifiers = %v, want only the main table", ids)
	}
	addRule(t, a, impl.PolicyRule{Priority: 10, Ingress: "eth0", TableID: "table-routed", OnMissing: impl.ConclusionUnreachable})
	verdict := mustLookup(t, a, impl.PacketKey{Ingress: "eth0", Source: "10.0.0.1"})
	if verdict.Reason != impl.ReasonTableMissing {
		t.Fatalf("verdict after table removal = %+v, want table-missing", verdict)
	}
}

func TestSnapshotRestorePreservesRulesAndTables(t *testing.T) {
	cfg := impl.RuleConfig{MaxRules: 8, MaxMatchDomains: 8, MaxTables: 8}
	a := newArbiter(cfg)
	installTable(t, a, impl.MainTableID, []impl.TableEntry{{Prefix: "0.0.0.0/0", NextHop: "hop-main"}})
	installTable(t, a, "table-routed", []impl.TableEntry{{Prefix: "10.0.0.0/8", NextHop: "hop-routed"}})
	addRule(t, a, impl.PolicyRule{Priority: 10, Ingress: "eth0", TableID: "table-routed", OnMissing: impl.ConclusionUnreachable})
	before := mustLookup(t, a, impl.PacketKey{Ingress: "eth0", Source: "10.1.2.3"})

	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newArbiter(cfg)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Generation() != a.Generation() {
		t.Fatalf("restored generation = %d, want %d", restored.Generation(), a.Generation())
	}
	if !reflect.DeepEqual(restored.Rules(), a.Rules()) {
		t.Fatalf("restored rules = %+v, want %+v", restored.Rules(), a.Rules())
	}
	if !reflect.DeepEqual(restored.TableIDs(), a.TableIDs()) {
		t.Fatalf("restored tables = %v, want %v", restored.TableIDs(), a.TableIDs())
	}
	after := mustLookup(t, restored, impl.PacketKey{Ingress: "eth0", Source: "10.1.2.3"})
	if after != before {
		t.Fatalf("restored verdict = %+v, want %+v", after, before)
	}
	if restored.Stats() != a.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), a.Stats())
	}
	if err := restored.RemoveRule(1); err != nil {
		t.Fatalf("RemoveRule after restore failed: %v", err)
	}
	if err := restored.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if len(restored.Rules()) != 0 {
		t.Fatalf("rules after rejected restore = %+v, want the post-removal set", restored.Rules())
	}
}
