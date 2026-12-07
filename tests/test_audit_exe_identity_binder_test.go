package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch66-go-safety-sys-13"
)

var (
	exeOld   = impl.ExeIdentity{Device: 2049, Inode: 1201, Generation: 3}
	exeNew   = impl.ExeIdentity{Device: 2049, Inode: 4402, Generation: 1}
	exeOther = impl.ExeIdentity{Device: 2049, Inode: 8877, Generation: 9}
)

func newBinder(cfg impl.BinderConfig) *impl.AuditExeIdentityBinder {
	return impl.NewAuditExeIdentityBinder(cfg)
}

func defaultBinder() *impl.AuditExeIdentityBinder {
	return newBinder(impl.BinderConfig{
		MaxRulesPerIdentity: 8,
		MaxBindings:         64,
		MaxGenerations:      64,
	})
}

func mustBind(t *testing.T, b *impl.AuditExeIdentityBinder, ruleID, path string, id impl.ExeIdentity) {
	t.Helper()
	if err := b.Bind(ruleID, path, id); err != nil {
		t.Fatalf("Bind(%q, %q) failed: %v", ruleID, path, err)
	}
}

func TestBindValidatesInputAndRejectsDuplicateRule(t *testing.T) {
	b := defaultBinder()
	if err := b.Bind("", "/bin/tool", exeOld); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank rule error = %v, want ErrInvalidRequest", err)
	}
	if err := b.Bind("r1", " ", exeOld); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank path error = %v, want ErrInvalidRequest", err)
	}
	if err := b.Bind("r1", "/bin/tool", impl.ExeIdentity{}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero identity error = %v, want ErrInvalidRequest", err)
	}
	mustBind(t, b, "r1", "/bin/tool", exeOld)
	if err := b.Bind("r1", "/bin/tool", exeOld); !errors.Is(err, impl.ErrRuleExists) {
		t.Fatalf("duplicate rule error = %v, want ErrRuleExists", err)
	}
	rule, ok := b.Rule("r1")
	if !ok || !rule.Valid || rule.Path != "/bin/tool" || rule.Identity != exeOld {
		t.Fatalf("Rule(r1) = %+v/%v, want a valid binding to exeOld", rule, ok)
	}
	if _, ok := b.Rule("r-missing"); ok {
		t.Fatal("unknown rule reported as bound")
	}
}

func TestSameIdentityCarriesMultipleRules(t *testing.T) {
	b := defaultBinder()
	mustBind(t, b, "r2", "/bin/tool", exeOld)
	mustBind(t, b, "r1", "/opt/tool", exeOld)
	got := b.RulesFor(exeOld)
	if len(got) != 2 || got[0] != "r1" || got[1] != "r2" {
		t.Fatalf("RulesFor(exeOld) = %v, want [r1 r2]", got)
	}
	if stats := b.Stats(); stats.Rules != 2 || stats.ValidRules != 2 || stats.Identities != 1 {
		t.Fatalf("stats = %+v, want two valid rules on one identity", stats)
	}
}

func TestMatchComparesIdentityNotPath(t *testing.T) {
	b := defaultBinder()
	mustBind(t, b, "r1", "/bin/tool", exeOld)
	samePathOtherIdentity := exeOld
	samePathOtherIdentity.Inode = 1202
	report, err := b.Match(impl.AuditEvent{EventID: "e1", Path: "/bin/tool", Identity: &samePathOtherIdentity})
	if err != nil {
		t.Fatalf("Match failed: %v", err)
	}
	if report.Matched != 0 || len(report.Matches) != 1 {
		t.Fatalf("report = %+v, want no match and one verdict", report)
	}
	if report.Matches[0].Reason != impl.ReasonIdentityMismatch {
		t.Fatalf("reason = %q, want %q", report.Matches[0].Reason, impl.ReasonIdentityMismatch)
	}
	otherPathSameIdentity := exeOld
	report, err = b.Match(impl.AuditEvent{EventID: "e2", Path: "/moved/tool", Identity: &otherPathSameIdentity})
	if err != nil {
		t.Fatalf("Match failed: %v", err)
	}
	if report.Matched != 1 || report.Matches[0].Reason != impl.ReasonMatched {
		t.Fatalf("report = %+v, want the identity to match regardless of path", report)
	}
}

func TestMatchRequiresMatchingGeneration(t *testing.T) {
	b := defaultBinder()
	mustBind(t, b, "r1", "/bin/tool", exeOld)
	stale := exeOld
	stale.Generation = exeOld.Generation + 1
	report, err := b.Match(impl.AuditEvent{EventID: "e1", Path: "/bin/tool", Identity: &stale})
	if err != nil {
		t.Fatalf("Match failed: %v", err)
	}
	if report.Matched != 0 || report.Matches[0].Reason != impl.ReasonIdentityMismatch {
		t.Fatalf("report = %+v, want a generation mismatch", report)
	}
	fresh := exeOld
	report, err = b.Match(impl.AuditEvent{EventID: "e2", Path: "/bin/tool", Identity: &fresh})
	if err != nil || report.Matched != 1 {
		t.Fatalf("Match = %+v/%v, want one match", report, err)
	}
}

func TestReplaceIdentityInvalidatesOldBindings(t *testing.T) {
	b := defaultBinder()
	mustBind(t, b, "r1", "/bin/tool", exeOld)
	mustBind(t, b, "r2", "/bin/tool", exeOld)
	mustBind(t, b, "r3", "/bin/other", exeOther)
	invalidated, err := b.ReplaceIdentity("/bin/tool", exeNew)
	if err != nil || invalidated != 2 {
		t.Fatalf("ReplaceIdentity = %d/%v, want 2", invalidated, err)
	}
	for _, ruleID := range []string{"r1", "r2"} {
		rule, ok := b.Rule(ruleID)
		if !ok || rule.Valid || rule.InvalidReason == "" {
			t.Fatalf("Rule(%q) = %+v/%v, want invalid with a reason", ruleID, rule, ok)
		}
	}
	if rule, ok := b.Rule("r3"); !ok || !rule.Valid {
		t.Fatalf("Rule(r3) = %+v/%v, want the other path untouched", rule, ok)
	}
	if stats := b.Stats(); stats.InvalidRules != 2 || stats.ValidRules != 1 || stats.Invalidated != 2 {
		t.Fatalf("stats = %+v, want two invalid rules", stats)
	}
	same := defaultBinder()
	mustBind(t, same, "r1", "/bin/tool", exeOld)
	if _, err := same.ReplaceIdentity("/bin/tool", exeOld); !errors.Is(err, impl.ErrSameIdentity) {
		t.Fatalf("same identity replace error = %v, want ErrSameIdentity", err)
	}
	if _, err := b.ReplaceIdentity("/bin/missing", exeNew); !errors.Is(err, impl.ErrIdentityNotFound) {
		t.Fatalf("unbound path replace error = %v, want ErrIdentityNotFound", err)
	}
}

func TestRebindRestoresValidity(t *testing.T) {
	b := defaultBinder()
	mustBind(t, b, "r1", "/bin/tool", exeOld)
	mustBind(t, b, "r2", "/bin/tool", exeOld)
	if _, err := b.ReplaceIdentity("/bin/tool", exeNew); err != nil {
		t.Fatalf("ReplaceIdentity failed: %v", err)
	}
	if err := b.Rebind("r1", exeNew); err != nil {
		t.Fatalf("Rebind failed: %v", err)
	}
	rule, ok := b.Rule("r1")
	if !ok || !rule.Valid || rule.InvalidReason != "" || rule.Identity != exeNew {
		t.Fatalf("Rule(r1) = %+v/%v, want a valid binding to exeNew", rule, ok)
	}
	if err := b.Rebind("r1", exeNew); err != nil {
		t.Fatalf("idempotent Rebind failed: %v", err)
	}
	if err := b.Rebind("r-missing", exeNew); !errors.Is(err, impl.ErrRuleNotFound) {
		t.Fatalf("unknown rebind error = %v, want ErrRuleNotFound", err)
	}
	if err := b.Rebind("r2", impl.ExeIdentity{}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("invalid identity rebind error = %v, want ErrInvalidRequest", err)
	}
	report, err := b.Match(impl.AuditEvent{EventID: "e1", Path: "/bin/tool", Identity: &exeNew})
	if err != nil {
		t.Fatalf("Match failed: %v", err)
	}
	if report.Matched != 1 || report.Matches[0].RuleID != "r1" {
		t.Fatalf("report = %+v, want only the rebound rule to match", report)
	}
}

func TestInvalidBindingsDoNotMatch(t *testing.T) {
	b := defaultBinder()
	mustBind(t, b, "r1", "/bin/tool", exeOld)
	if _, err := b.ReplaceIdentity("/bin/tool", exeNew); err != nil {
		t.Fatalf("ReplaceIdentity failed: %v", err)
	}
	oldIdentity := exeOld
	report, err := b.Match(impl.AuditEvent{EventID: "e1", Path: "/bin/tool", Identity: &oldIdentity})
	if err != nil {
		t.Fatalf("Match failed: %v", err)
	}
	if report.Matched != 0 || report.Matches[0].Reason != impl.ReasonBindingInvalid {
		t.Fatalf("report = %+v, want the invalid binding skipped", report)
	}
	if got := b.RulesFor(exeOld); len(got) != 0 {
		t.Fatalf("RulesFor(exeOld) = %v, want no valid rules", got)
	}
}

func TestMatchRejectsMalformedEvent(t *testing.T) {
	b := defaultBinder()
	mustBind(t, b, "r1", "/bin/tool", exeOld)
	if _, err := b.Match(impl.AuditEvent{EventID: "", Path: "/bin/tool", Identity: &exeOld}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank event id error = %v, want ErrInvalidRequest", err)
	}
	if _, err := b.Match(impl.AuditEvent{EventID: "e1", Path: " ", Identity: &exeOld}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank path error = %v, want ErrInvalidRequest", err)
	}
	if stats := b.Stats(); stats.MissingIdentityEvents != 0 || stats.Rules != 1 {
		t.Fatalf("stats after rejected events = %+v, want unchanged counters", stats)
	}
}

func TestRuleAndRulesForExactIdentity(t *testing.T) {
	b := defaultBinder()
	mustBind(t, b, "r2", "/bin/tool", exeOld)
	mustBind(t, b, "r1", "/opt/tool", exeOld)
	mustBind(t, b, "r9", "/bin/other", exeOther)
	if got := b.RulesFor(exeOld); len(got) != 2 || got[0] != "r1" || got[1] != "r2" {
		t.Fatalf("RulesFor(exeOld) = %v, want [r1 r2]", got)
	}
	if got := b.RulesFor(exeOther); len(got) != 1 || got[0] != "r9" {
		t.Fatalf("RulesFor(exeOther) = %v, want [r9]", got)
	}
	sameInodeNextGeneration := exeOld
	sameInodeNextGeneration.Generation++
	if got := b.RulesFor(sameInodeNextGeneration); len(got) != 0 {
		t.Fatalf("RulesFor(next generation) = %v, want empty", got)
	}
	rule, ok := b.Rule("r2")
	if !ok || rule.RuleID != "r2" || rule.Path != "/bin/tool" || rule.BindingGeneration == 0 {
		t.Fatalf("Rule(r2) = %+v/%v, want the recorded path and generation", rule, ok)
	}
}

func TestRulesPerIdentityBudget(t *testing.T) {
	b := newBinder(impl.BinderConfig{MaxRulesPerIdentity: 2, MaxBindings: 16, MaxGenerations: 16})
	mustBind(t, b, "r1", "/bin/tool", exeOld)
	mustBind(t, b, "r2", "/opt/tool", exeOld)
	if err := b.Bind("r3", "/usr/tool", exeOld); !errors.Is(err, impl.ErrIdentityRuleLimit) {
		t.Fatalf("third rule error = %v, want ErrIdentityRuleLimit", err)
	}
	mustBind(t, b, "r4", "/bin/other", exeOther)
	if stats := b.Stats(); stats.Rules != 3 || stats.Generations != 3 {
		t.Fatalf("stats = %+v, want three bindings and three generations", stats)
	}
}

func TestBindingAndGenerationBudgets(t *testing.T) {
	limited := newBinder(impl.BinderConfig{MaxRulesPerIdentity: 8, MaxBindings: 2, MaxGenerations: 16})
	mustBind(t, limited, "r1", "/bin/a", exeOld)
	mustBind(t, limited, "r2", "/bin/b", exeOther)
	if err := limited.Bind("r3", "/bin/c", exeNew); !errors.Is(err, impl.ErrBindingBudget) {
		t.Fatalf("third binding error = %v, want ErrBindingBudget", err)
	}
	bounded := newBinder(impl.BinderConfig{MaxRulesPerIdentity: 8, MaxBindings: 8, MaxGenerations: 2})
	mustBind(t, bounded, "r1", "/bin/a", exeOld)
	mustBind(t, bounded, "r2", "/bin/b", exeOther)
	if err := bounded.Bind("r3", "/bin/c", exeNew); !errors.Is(err, impl.ErrGenerationBudget) {
		t.Fatalf("third generation error = %v, want ErrGenerationBudget", err)
	}
	if stats := bounded.Stats(); stats.Rules != 2 || stats.Generations != 2 {
		t.Fatalf("stats = %+v, want two bindings and two generations", stats)
	}
}

func TestStatsCountsValidAndInvalid(t *testing.T) {
	b := defaultBinder()
	mustBind(t, b, "r1", "/bin/tool", exeOld)
	mustBind(t, b, "r2", "/opt/tool", exeOld)
	mustBind(t, b, "r3", "/bin/other", exeOther)
	if _, err := b.ReplaceIdentity("/bin/tool", exeNew); err != nil {
		t.Fatalf("ReplaceIdentity failed: %v", err)
	}
	stats := b.Stats()
	if stats.Rules != 3 || stats.ValidRules != 1 || stats.InvalidRules != 2 {
		t.Fatalf("stats = %+v, want one valid rule, two invalid rules", stats)
	}
	if stats.Identities != 2 || stats.Generations != 4 || stats.Invalidated != 2 || stats.MissingIdentityEvents != 0 {
		t.Fatalf("stats = %+v, want two identities, four generations and two invalidations", stats)
	}
}

func TestConcurrentBindAndMatch(t *testing.T) {
	b := newBinder(impl.BinderConfig{MaxRulesPerIdentity: 64, MaxBindings: 64, MaxGenerations: 64})
	identity := exeOld
	const workers = 16
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			errs <- b.Bind(ruleName(n), "/bin/tool", identity)
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent Bind failed: %v", err)
		}
	}
	if stats := b.Stats(); stats.Rules != workers || stats.Generations != workers {
		t.Fatalf("stats after concurrent binds = %+v, want %d rules and generations", stats, workers)
	}

	reports := make(chan impl.MatchReport, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			report, err := b.Match(impl.AuditEvent{EventID: "e1", Path: "/bin/tool", Identity: &identity})
			if err != nil {
				t.Errorf("concurrent Match failed: %v", err)
				return
			}
			reports <- report
		}()
	}
	wg.Wait()
	close(reports)
	for report := range reports {
		if report.Matched != workers || len(report.Matches) != workers {
			t.Fatalf("report = %+v, want %d matches", report, workers)
		}
		for _, verdict := range report.Matches {
			if !verdict.Matched || verdict.Reason != impl.ReasonMatched {
				t.Fatalf("verdict = %+v, want every rule matched", verdict)
			}
		}
	}
}

func ruleName(n int) string {
	const digits = "0123456789"
	if n < 10 {
		return "r" + digits[n:n+1]
	}
	return "r" + digits[n/10:n/10+1] + digits[n%10:n%10+1]
}

func TestSnapshotRestorePreservesInvalidationsAndGenerations(t *testing.T) {
	b := defaultBinder()
	mustBind(t, b, "r1", "/bin/tool", exeOld)
	mustBind(t, b, "r2", "/opt/tool", exeOld)
	mustBind(t, b, "r3", "/bin/other", exeOther)
	if _, err := b.ReplaceIdentity("/bin/tool", exeNew); err != nil {
		t.Fatalf("ReplaceIdentity failed: %v", err)
	}
	data, err := b.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := defaultBinder()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != b.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), b.Config())
	}
	if restored.Stats() != b.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), b.Stats())
	}
	rule, ok := restored.Rule("r1")
	if !ok || rule.Valid || rule.InvalidReason == "" {
		t.Fatalf("restored Rule(r1) = %+v/%v, want it still invalid", rule, ok)
	}
	if err := restored.Rebind("r1", exeNew); err != nil {
		t.Fatalf("Rebind after restore failed: %v", err)
	}
	if stats := restored.Stats(); stats.Generations != b.Stats().Generations+1 {
		t.Fatalf("generations after rebind = %d, want %d", stats.Generations, b.Stats().Generations+1)
	}
	if got := restored.RulesFor(exeNew); len(got) != 1 || got[0] != "r1" {
		t.Fatalf("RulesFor(exeNew) = %v, want [r1]", got)
	}
}

func TestRestoreRejectsMalformedAndKeepsBindings(t *testing.T) {
	b := defaultBinder()
	mustBind(t, b, "r1", "/bin/tool", exeOld)
	before := b.Stats()
	if err := b.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if err := b.Restore([]byte("not a binder snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if after := b.Stats(); after != before {
		t.Fatalf("stats after failed restore = %+v, want %+v", after, before)
	}
	rule, ok := b.Rule("r1")
	if !ok || !rule.Valid || rule.Identity != exeOld {
		t.Fatalf("Rule(r1) after failed restore = %+v/%v, want the original binding", rule, ok)
	}
	report, err := b.Match(impl.AuditEvent{EventID: "e1", Path: "/bin/tool", Identity: &exeOld})
	if err != nil || report.Matched != 1 {
		t.Fatalf("Match after failed restore = %+v/%v, want one match", report, err)
	}
}
