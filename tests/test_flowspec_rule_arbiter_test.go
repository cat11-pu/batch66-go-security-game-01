package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch66-go-safety-net-02"
)

const flowspecNow = int64(1_700_000_000)

func newFlowspecArbiter() *impl.FlowspecRuleArbiter {
	a := impl.NewFlowspecRuleArbiter(impl.ArbiterConfig{MaxRate: 10000, MaxComponents: 5, MaxRules: 8})
	a.SetNow(flowspecNow)
	return a
}

func newFlowspecArbiterWith(cfg impl.ArbiterConfig) *impl.FlowspecRuleArbiter {
	a := impl.NewFlowspecRuleArbiter(cfg)
	a.SetNow(flowspecNow)
	return a
}

func mustFlowspecTarget(t *testing.T, a *impl.FlowspecRuleArbiter, id string, maxRate uint64) {
	t.Helper()
	if err := a.RegisterTarget(id, maxRate); err != nil {
		t.Fatalf("RegisterTarget(%q) failed: %v", id, err)
	}
}

func mustFlowspecRule(t *testing.T, a *impl.FlowspecRuleArbiter, rule impl.FlowRule) {
	t.Helper()
	if err := a.AddRule(rule); err != nil {
		t.Fatalf("AddRule(%q) failed: %v", rule.ID, err)
	}
}

func flowRule(id string) impl.FlowRule {
	return impl.FlowRule{
		ID:       id,
		Priority: 100,
		Components: []impl.MatchComponent{
			{Kind: impl.DestinationPrefix, Values: []string{"10.0.0.0/8"}},
		},
		Actions:   []impl.RuleAction{{Kind: impl.ActionDiscard}},
		ExpiresAt: flowspecNow + 3600,
	}
}

func flowKey() impl.FlowKey {
	return impl.FlowKey{
		DstPrefix: "10.1.2.0/24",
		SrcPrefix: "192.0.2.0/24",
		Protocol:  "tcp",
		Port:      443,
		Length:    1200,
	}
}

func TestRegisterTargetLifecycle(t *testing.T) {
	a := newFlowspecArbiter()
	if err := a.RegisterTarget(" ", 100); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank target error = %v, want ErrInvalidRequest", err)
	}
	if err := a.RegisterTarget("scrub-1", 0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero cap error = %v, want ErrInvalidRequest", err)
	}
	if err := a.RegisterTarget("scrub-1", 20000); !errors.Is(err, impl.ErrRateBudget) {
		t.Fatalf("cap above global limit error = %v, want ErrRateBudget", err)
	}
	mustFlowspecTarget(t, a, "scrub-1", 5000)
	if err := a.RegisterTarget("scrub-1", 5000); !errors.Is(err, impl.ErrTargetExists) {
		t.Fatalf("duplicate target error = %v, want ErrTargetExists", err)
	}
	if stats := a.Stats(); stats.Targets != 1 {
		t.Fatalf("targets = %d, want 1", stats.Targets)
	}
	if err := a.RemoveTarget("scrub-2"); !errors.Is(err, impl.ErrTargetNotFound) {
		t.Fatalf("unknown removal error = %v, want ErrTargetNotFound", err)
	}
	if err := a.RemoveTarget("scrub-1"); err != nil {
		t.Fatalf("target removal failed: %v", err)
	}
	if stats := a.Stats(); stats.Targets != 0 {
		t.Fatalf("targets after removal = %d, want 0", stats.Targets)
	}
}

func TestAddRuleValidatesIdentity(t *testing.T) {
	a := newFlowspecArbiter()
	if err := a.AddRule(impl.FlowRule{ID: " ", Priority: 10}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank rule id error = %v, want ErrInvalidRequest", err)
	}
	negative := flowRule("rule-a")
	negative.Priority = -1
	if err := a.AddRule(negative); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative priority error = %v, want ErrInvalidRequest", err)
	}
	empty := flowRule("rule-b")
	empty.Components = nil
	if err := a.AddRule(empty); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty component list error = %v, want ErrInvalidRequest", err)
	}
	mustFlowspecRule(t, a, flowRule("rule-a"))
	if err := a.AddRule(flowRule("rule-a")); !errors.Is(err, impl.ErrRuleExists) {
		t.Fatalf("duplicate rule error = %v, want ErrRuleExists", err)
	}
	if err := a.RemoveRule("rule-ghost"); !errors.Is(err, impl.ErrRuleNotFound) {
		t.Fatalf("unknown rule removal error = %v, want ErrRuleNotFound", err)
	}
}

func TestAddRuleRejectsUnorderedComponents(t *testing.T) {
	a := newFlowspecArbiter()
	reordered := flowRule("rule-a")
	reordered.Components = []impl.MatchComponent{
		{Kind: impl.SourcePrefix, Values: []string{"192.0.2.0/24"}},
		{Kind: impl.DestinationPrefix, Values: []string{"10.0.0.0/8"}},
	}
	if err := a.AddRule(reordered); !errors.Is(err, impl.ErrComponentOrder) {
		t.Fatalf("reordered components error = %v, want ErrComponentOrder", err)
	}
	duplicated := flowRule("rule-b")
	duplicated.Components = []impl.MatchComponent{
		{Kind: impl.PortMatch, Values: []string{"443"}},
		{Kind: impl.PortMatch, Values: []string{"8443"}},
	}
	if err := a.AddRule(duplicated); !errors.Is(err, impl.ErrComponentOrder) {
		t.Fatalf("duplicate component error = %v, want ErrComponentOrder", err)
	}
	unknown := flowRule("rule-c")
	unknown.Components = []impl.MatchComponent{
		{Kind: impl.ComponentKind("dscp"), Values: []string{"46"}},
	}
	if err := a.AddRule(unknown); !errors.Is(err, impl.ErrComponentOrder) {
		t.Fatalf("unknown component kind error = %v, want ErrComponentOrder", err)
	}
	if err := a.AddRule(flowRule("rule-d")); err != nil {
		t.Fatalf("ordered component rule failed: %v", err)
	}
}

func TestAddRuleRejectsBadNumericValues(t *testing.T) {
	a := newFlowspecArbiter()
	badOperator := flowRule("rule-a")
	badOperator.Components = append(badOperator.Components, impl.MatchComponent{Kind: impl.PortMatch, Values: []string{">=abc"}})
	if err := a.AddRule(badOperator); !errors.Is(err, impl.ErrInvalidComponent) {
		t.Fatalf("bad operator error = %v, want ErrInvalidComponent", err)
	}
	badRange := flowRule("rule-b")
	badRange.Components = append(badRange.Components, impl.MatchComponent{Kind: impl.PortMatch, Values: []string{"200-100"}})
	if err := a.AddRule(badRange); !errors.Is(err, impl.ErrInvalidComponent) {
		t.Fatalf("reversed range error = %v, want ErrInvalidComponent", err)
	}
	outOfRange := flowRule("rule-c")
	outOfRange.Components = append(outOfRange.Components, impl.MatchComponent{Kind: impl.PacketLengthMatch, Values: []string{"70000"}})
	if err := a.AddRule(outOfRange); !errors.Is(err, impl.ErrInvalidComponent) {
		t.Fatalf("out of range value error = %v, want ErrInvalidComponent", err)
	}
	valid := flowRule("rule-d")
	valid.Components = append(valid.Components, impl.MatchComponent{Kind: impl.PortMatch, Values: []string{">=1024", "1000-2000"}})
	if err := a.AddRule(valid); err != nil {
		t.Fatalf("valid numeric component failed: %v", err)
	}
}

func TestAddRuleRejectsBadPrefixes(t *testing.T) {
	a := newFlowspecArbiter()
	longPrefix := flowRule("rule-a")
	longPrefix.Components = []impl.MatchComponent{{Kind: impl.DestinationPrefix, Values: []string{"10.0.0.0/33"}}}
	if err := a.AddRule(longPrefix); !errors.Is(err, impl.ErrInvalidComponent) {
		t.Fatalf("long prefix error = %v, want ErrInvalidComponent", err)
	}
	garbage := flowRule("rule-b")
	garbage.Components = []impl.MatchComponent{{Kind: impl.SourcePrefix, Values: []string{"not-a-prefix"}}}
	if err := a.AddRule(garbage); !errors.Is(err, impl.ErrInvalidComponent) {
		t.Fatalf("garbage prefix error = %v, want ErrInvalidComponent", err)
	}
	ipv6 := flowRule("rule-c")
	ipv6.Components = []impl.MatchComponent{{Kind: impl.DestinationPrefix, Values: []string{"2001:db8::/32"}}}
	if err := a.AddRule(ipv6); !errors.Is(err, impl.ErrInvalidComponent) {
		t.Fatalf("ipv6 prefix error = %v, want ErrInvalidComponent", err)
	}
}

func TestAddRuleRejectsActionConflict(t *testing.T) {
	a := newFlowspecArbiter()
	mustFlowspecTarget(t, a, "scrub-1", 5000)
	conflicting := flowRule("rule-a")
	conflicting.Actions = []impl.RuleAction{
		{Kind: impl.ActionDiscard},
		{Kind: impl.ActionRateLimit, Target: "scrub-1", Rate: 1000},
	}
	if err := a.AddRule(conflicting); !errors.Is(err, impl.ErrActionConflict) {
		t.Fatalf("mutually exclusive actions error = %v, want ErrActionConflict", err)
	}
	empty := flowRule("rule-b")
	empty.Actions = nil
	if err := a.AddRule(empty); !errors.Is(err, impl.ErrActionConflict) {
		t.Fatalf("empty actions error = %v, want ErrActionConflict", err)
	}
}

func TestAddRuleRejectsUnregisteredTarget(t *testing.T) {
	a := newFlowspecArbiter()
	redirect := flowRule("rule-a")
	redirect.Actions = []impl.RuleAction{{Kind: impl.ActionRedirect, Target: "mirror-1"}}
	if err := a.AddRule(redirect); !errors.Is(err, impl.ErrTargetNotFound) {
		t.Fatalf("redirect to unknown target error = %v, want ErrTargetNotFound", err)
	}
	limited := flowRule("rule-b")
	limited.Actions = []impl.RuleAction{{Kind: impl.ActionRateLimit, Target: "scrub-1", Rate: 1000}}
	if err := a.AddRule(limited); !errors.Is(err, impl.ErrTargetNotFound) {
		t.Fatalf("rate limit to unknown target error = %v, want ErrTargetNotFound", err)
	}
}

func TestAddRuleRejectsRateOverBudget(t *testing.T) {
	a := newFlowspecArbiter()
	mustFlowspecTarget(t, a, "scrub-1", 1000)
	over := flowRule("rule-a")
	over.Actions = []impl.RuleAction{{Kind: impl.ActionRateLimit, Target: "scrub-1", Rate: 1001}}
	if err := a.AddRule(over); !errors.Is(err, impl.ErrRateBudget) {
		t.Fatalf("rate above target cap error = %v, want ErrRateBudget", err)
	}
	atCap := flowRule("rule-b")
	atCap.Actions = []impl.RuleAction{{Kind: impl.ActionRateLimit, Target: "scrub-1", Rate: 1000}}
	if err := a.AddRule(atCap); err != nil {
		t.Fatalf("rate at target cap failed: %v", err)
	}
}

func TestAddRuleEnforcesComponentBudget(t *testing.T) {
	a := newFlowspecArbiterWith(impl.ArbiterConfig{MaxRate: 10000, MaxComponents: 2, MaxRules: 8})
	over := flowRule("rule-a")
	over.Components = []impl.MatchComponent{
		{Kind: impl.DestinationPrefix, Values: []string{"10.0.0.0/8"}},
		{Kind: impl.ProtocolMatch, Values: []string{"tcp"}},
		{Kind: impl.PortMatch, Values: []string{"443"}},
	}
	if err := a.AddRule(over); !errors.Is(err, impl.ErrComponentBudget) {
		t.Fatalf("component budget error = %v, want ErrComponentBudget", err)
	}
	fits := flowRule("rule-b")
	fits.Components = []impl.MatchComponent{
		{Kind: impl.DestinationPrefix, Values: []string{"10.0.0.0/8"}},
		{Kind: impl.ProtocolMatch, Values: []string{"tcp"}},
	}
	if err := a.AddRule(fits); err != nil {
		t.Fatalf("rule at component limit failed: %v", err)
	}
}

func TestDecidePrefersHigherPriority(t *testing.T) {
	a := newFlowspecArbiter()
	mustFlowspecTarget(t, a, "scrub-1", 5000)
	low := flowRule("rule-low")
	low.Priority = 100
	mustFlowspecRule(t, a, low)
	high := flowRule("rule-high")
	high.Priority = 200
	high.Actions = []impl.RuleAction{{Kind: impl.ActionRateLimit, Target: "scrub-1", Rate: 1000}}
	mustFlowspecRule(t, a, high)
	decision, err := a.Decide(flowKey())
	if err != nil {
		t.Fatalf("Decide failed: %v", err)
	}
	if decision.RuleID != "rule-high" || decision.Action != impl.ActionRateLimit || decision.Target != "scrub-1" || decision.Rate != 1000 {
		t.Fatalf("decision = %+v, want rule-high with rate limiting", decision)
	}
	if stats := a.Stats(); stats.Decisions != 1 || stats.Conflicts != 0 || stats.Rules != 2 {
		t.Fatalf("stats = %+v, want one decision and two rules", stats)
	}
}

func TestDecideRejectsTiedOverlap(t *testing.T) {
	a := newFlowspecArbiter()
	first := flowRule("rule-a")
	second := flowRule("rule-b")
	second.Actions = []impl.RuleAction{{Kind: impl.ActionMark}}
	mustFlowspecRule(t, a, first)
	mustFlowspecRule(t, a, second)
	if _, err := a.Decide(flowKey()); !errors.Is(err, impl.ErrArbitrationConflict) {
		t.Fatalf("tied overlap error = %v, want ErrArbitrationConflict", err)
	}
	if stats := a.Stats(); stats.Conflicts != 1 || stats.Decisions != 0 {
		t.Fatalf("stats = %+v, want one conflict and no decision", stats)
	}
}

func TestDecideMatchesOrderedComponents(t *testing.T) {
	a := newFlowspecArbiter()
	rule := flowRule("rule-a")
	rule.Components = []impl.MatchComponent{
		{Kind: impl.DestinationPrefix, Values: []string{"10.0.0.0/8"}},
		{Kind: impl.ProtocolMatch, Values: []string{"tcp"}},
		{Kind: impl.PortMatch, Values: []string{">=1024"}},
		{Kind: impl.PacketLengthMatch, Values: []string{"1000-2000"}},
	}
	rule.Actions = []impl.RuleAction{{Kind: impl.ActionMark}}
	mustFlowspecRule(t, a, rule)
	key := flowKey()
	key.Port = 2048
	key.Length = 1500
	decision, err := a.Decide(key)
	if err != nil {
		t.Fatalf("Decide failed: %v", err)
	}
	if decision.RuleID != "rule-a" || decision.Action != impl.ActionMark {
		t.Fatalf("decision = %+v, want rule-a with mark", decision)
	}
	miss := key
	miss.Port = 80
	if _, err := a.Decide(miss); !errors.Is(err, impl.ErrNoRule) {
		t.Fatalf("non-matching port error = %v, want ErrNoRule", err)
	}
}

func TestRemoveRuleResetsDecision(t *testing.T) {
	a := newFlowspecArbiter()
	mustFlowspecRule(t, a, flowRule("rule-a"))
	if _, err := a.Decide(flowKey()); err != nil {
		t.Fatalf("Decide before removal failed: %v", err)
	}
	if err := a.RemoveRule("rule-a"); err != nil {
		t.Fatalf("RemoveRule failed: %v", err)
	}
	if _, err := a.Decide(flowKey()); !errors.Is(err, impl.ErrNoRule) {
		t.Fatalf("decision after removal error = %v, want ErrNoRule", err)
	}
	if err := a.RemoveRule("rule-a"); !errors.Is(err, impl.ErrRuleNotFound) {
		t.Fatalf("second removal error = %v, want ErrRuleNotFound", err)
	}
	if stats := a.Stats(); stats.Rules != 0 || stats.Decisions != 1 {
		t.Fatalf("stats = %+v, want zero rules and one decision", stats)
	}
}

func TestConcurrentDecideIsDeterministic(t *testing.T) {
	a := newFlowspecArbiter()
	mustFlowspecRule(t, a, flowRule("rule-a"))

	const workers = 24
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			decision, err := a.Decide(flowKey())
			if err != nil {
				errs <- err
				return
			}
			if decision.RuleID != "rule-a" || decision.Action != impl.ActionDiscard {
				errs <- errors.New("unexpected decision")
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent decision error: %v", err)
	}
	if stats := a.Stats(); stats.Decisions != workers || stats.Conflicts != 0 {
		t.Fatalf("stats = %+v, want %d decisions", stats, workers)
	}
}

func TestSnapshotRestorePreservesArbiter(t *testing.T) {
	a := newFlowspecArbiter()
	mustFlowspecTarget(t, a, "scrub-1", 5000)
	rule := flowRule("rule-a")
	rule.Actions = []impl.RuleAction{{Kind: impl.ActionRateLimit, Target: "scrub-1", Rate: 1000}}
	mustFlowspecRule(t, a, rule)
	mustFlowspecRule(t, a, flowRule("rule-b"))
	if _, err := a.Decide(flowKey()); err != nil {
		t.Fatalf("Decide before snapshot failed: %v", err)
	}
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newFlowspecArbiter()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != a.Config() {
		t.Fatalf("restored Config = %+v, want %+v", restored.Config(), a.Config())
	}
	if restored.Stats() != a.Stats() {
		t.Fatalf("restored Stats = %+v, want %+v", restored.Stats(), a.Stats())
	}
	if len(restored.Rules()) != 2 {
		t.Fatalf("restored rules = %d, want 2", len(restored.Rules()))
	}
	decision, err := restored.Decide(flowKey())
	if err != nil {
		t.Fatalf("Decide after restore failed: %v", err)
	}
	if decision.RuleID != "rule-a" || decision.Rate != 1000 {
		t.Fatalf("decision after restore = %+v, want rule-a at rate 1000", decision)
	}
	if err := restored.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := restored.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if _, err := restored.Decide(flowKey()); err != nil {
		t.Fatalf("state after rejected restore is broken: %v", err)
	}
}
