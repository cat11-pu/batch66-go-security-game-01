package task

import (
	"errors"
	"testing"
	"time"

	impl "gsb/batch66-go-game-other-01"
)

var vaultNow = time.Date(2026, 11, 3, 10, 0, 0, 0, time.UTC)

func newVault(window time.Duration, maxEvidence int) *impl.ReportEvidenceVault {
	vault := impl.NewReportEvidenceVault(impl.VaultConfig{ReviewWindow: window, MaxEvidence: maxEvidence})
	vault.SetNow(vaultNow)
	return vault
}

func mustOpen(t *testing.T, vault *impl.ReportEvidenceVault, reportID, reporter string) {
	t.Helper()
	if err := vault.Open(reportID, reporter); err != nil {
		t.Fatalf("Open(%q) failed: %v", reportID, err)
	}
}

func mustEvidence(t *testing.T, vault *impl.ReportEvidenceVault, reportID, entryID, category, content string) {
	t.Helper()
	if err := vault.AddEvidence(reportID, impl.EvidenceEntry{ID: entryID, Category: category, Content: content}); err != nil {
		t.Fatalf("AddEvidence(%q, %q) failed: %v", reportID, entryID, err)
	}
}

func mustSeal(t *testing.T, vault *impl.ReportEvidenceVault, reportID string) impl.Seal {
	t.Helper()
	seal, err := vault.Seal(reportID)
	if err != nil {
		t.Fatalf("Seal(%q) failed: %v", reportID, err)
	}
	return seal
}

func TestOpenValidatesAndRejectsDuplicates(t *testing.T) {
	vault := newVault(30*time.Minute, 4)
	if err := vault.Open("", "reporter"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank report error = %v, want ErrInvalidRequest", err)
	}
	if err := vault.Open("report-1", " "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank reporter error = %v, want ErrInvalidRequest", err)
	}
	mustOpen(t, vault, "report-1", "reporter")
	if err := vault.Open("report-1", "reporter"); !errors.Is(err, impl.ErrReportExists) {
		t.Fatalf("duplicate open error = %v, want ErrReportExists", err)
	}
	if _, err := vault.Status("report-missing"); !errors.Is(err, impl.ErrReportNotFound) {
		t.Fatalf("missing status error = %v, want ErrReportNotFound", err)
	}
	state, err := vault.Status("report-1")
	if err != nil || state != impl.StateDraft {
		t.Fatalf("draft status = %q/%v, want draft/nil", state, err)
	}
}

func TestAddEvidenceRequiresDraftAndUniqueEntryIDs(t *testing.T) {
	vault := newVault(30*time.Minute, 4)
	entry := impl.EvidenceEntry{ID: "e1", Category: "chat", Content: "hello"}
	if err := vault.AddEvidence("report-missing", entry); !errors.Is(err, impl.ErrReportNotFound) {
		t.Fatalf("evidence on missing report error = %v, want ErrReportNotFound", err)
	}
	mustOpen(t, vault, "report-1", "reporter")
	if err := vault.AddEvidence("report-1", impl.EvidenceEntry{ID: "", Category: "chat"}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank entry id error = %v, want ErrInvalidRequest", err)
	}
	if err := vault.AddEvidence("report-1", impl.EvidenceEntry{ID: "e1", Category: ""}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank category error = %v, want ErrInvalidRequest", err)
	}
	mustEvidence(t, vault, "report-1", "e1", "chat", "hello")
	if err := vault.AddEvidence("report-1", impl.EvidenceEntry{ID: "e1", Category: "voice", Content: "again"}); !errors.Is(err, impl.ErrDuplicateEvidence) {
		t.Fatalf("duplicate entry error = %v, want ErrDuplicateEvidence", err)
	}
	mustEvidence(t, vault, "report-1", "e2", "voice", "world")
	entries, err := vault.Entries("report-1")
	if err != nil {
		t.Fatalf("Entries error = %v, want nil", err)
	}
	if len(entries) != 2 || entries[0].ID != "e1" || entries[1].ID != "e2" {
		t.Fatalf("entries = %+v, want e1 then e2", entries)
	}
}

func TestEvidenceBudgetLimitsEntries(t *testing.T) {
	vault := newVault(30*time.Minute, 2)
	mustOpen(t, vault, "report-1", "reporter")
	mustEvidence(t, vault, "report-1", "e1", "chat", "one")
	mustEvidence(t, vault, "report-1", "e2", "chat", "two")
	if err := vault.AddEvidence("report-1", impl.EvidenceEntry{ID: "e3", Category: "chat", Content: "three"}); !errors.Is(err, impl.ErrEvidenceBudget) {
		t.Fatalf("third entry error = %v, want ErrEvidenceBudget", err)
	}
	entries, err := vault.Entries("report-1")
	if err != nil || len(entries) != 2 {
		t.Fatalf("entries = %d/%v, want two entries and nil", len(entries), err)
	}
	if stats := vault.Stats(); stats.Entries != 2 {
		t.Fatalf("entry count = %d, want 2", stats.Entries)
	}
}

func TestSealRequiresAtLeastOneEntry(t *testing.T) {
	vault := newVault(30*time.Minute, 4)
	mustOpen(t, vault, "report-1", "reporter")
	if _, err := vault.Seal("report-1"); !errors.Is(err, impl.ErrEmptyReport) {
		t.Fatalf("seal empty report error = %v, want ErrEmptyReport", err)
	}
	state, err := vault.Status("report-1")
	if err != nil || state != impl.StateDraft {
		t.Fatalf("state after empty seal = %q/%v, want draft/nil", state, err)
	}
}

func TestSealComputesStableRootDigest(t *testing.T) {
	window := 30 * time.Minute
	first := newVault(window, 4)
	mustOpen(t, first, "report-a", "reporter-a")
	mustEvidence(t, first, "report-a", "e1", "chat", "alpha")
	mustEvidence(t, first, "report-a", "e2", "voice", "beta")
	sealA := mustSeal(t, first, "report-a")

	second := newVault(window, 4)
	mustOpen(t, second, "report-b", "reporter-b")
	mustEvidence(t, second, "report-b", "e1", "chat", "alpha")
	mustEvidence(t, second, "report-b", "e2", "voice", "beta")
	sealB := mustSeal(t, second, "report-b")

	if sealA.RootDigest == "" || sealA.RootDigest != sealB.RootDigest {
		t.Fatalf("root digests = %q and %q, want one stable value", sealA.RootDigest, sealB.RootDigest)
	}
	if sealA.ReportID != "report-a" || !sealA.SealedAt.Equal(vaultNow) {
		t.Fatalf("seal = %+v, want report-a sealed at %v", sealA, vaultNow)
	}
	if !sealA.Deadline.Equal(vaultNow.Add(window)) {
		t.Fatalf("deadline = %v, want %v", sealA.Deadline, vaultNow.Add(window))
	}
	state, err := first.Status("report-a")
	if err != nil || state != impl.StateReview {
		t.Fatalf("state after seal = %q/%v, want under_review/nil", state, err)
	}
	if stats := first.Stats(); stats.UnderReview != 1 || stats.Sealed != 1 {
		t.Fatalf("stats after seal = %+v, want one sealed report under review", stats)
	}

	third := newVault(window, 4)
	mustOpen(t, third, "report-c", "reporter-c")
	mustEvidence(t, third, "report-c", "e1", "chat", "alpha")
	mustEvidence(t, third, "report-c", "e2", "voice", "gamma")
	sealC := mustSeal(t, third, "report-c")
	if sealC.RootDigest == sealA.RootDigest {
		t.Fatal("different content produced the same root digest")
	}
}

func TestSealIsIdempotentAndLocksEntries(t *testing.T) {
	vault := newVault(30*time.Minute, 4)
	mustOpen(t, vault, "report-1", "reporter")
	mustEvidence(t, vault, "report-1", "e1", "chat", "alpha")
	first := mustSeal(t, vault, "report-1")
	vault.SetNow(vaultNow.Add(5 * time.Minute))
	second := mustSeal(t, vault, "report-1")
	if second.RootDigest != first.RootDigest || !second.SealedAt.Equal(first.SealedAt) || !second.Deadline.Equal(first.Deadline) {
		t.Fatalf("repeated seal = %+v, want %+v", second, first)
	}
	if err := vault.AddEvidence("report-1", impl.EvidenceEntry{ID: "e2", Category: "chat", Content: "beta"}); !errors.Is(err, impl.ErrSealedImmutable) {
		t.Fatalf("append after seal error = %v, want ErrSealedImmutable", err)
	}
	entries, err := vault.Entries("report-1")
	if err != nil || len(entries) != 1 || entries[0].ID != "e1" {
		t.Fatalf("entries after seal = %+v/%v, want only e1", entries, err)
	}
}

func TestRootDigestDependsOnRegistrationOrder(t *testing.T) {
	vault := newVault(30*time.Minute, 4)
	mustOpen(t, vault, "report-a", "reporter")
	mustEvidence(t, vault, "report-a", "e1", "chat", "alpha")
	mustEvidence(t, vault, "report-a", "e2", "voice", "beta")
	sealA := mustSeal(t, vault, "report-a")

	mustOpen(t, vault, "report-b", "reporter")
	mustEvidence(t, vault, "report-b", "e2", "voice", "beta")
	mustEvidence(t, vault, "report-b", "e1", "chat", "alpha")
	sealB := mustSeal(t, vault, "report-b")

	if sealA.RootDigest == sealB.RootDigest {
		t.Fatal("swapped registration order produced the same root digest")
	}
}

func TestVerdictRequiresSealedReport(t *testing.T) {
	vault := newVault(30*time.Minute, 4)
	mustOpen(t, vault, "report-1", "reporter")
	mustEvidence(t, vault, "report-1", "e1", "chat", "alpha")
	if _, err := vault.SubmitVerdict("report-1", "digest", "upheld"); !errors.Is(err, impl.ErrNotSealed) {
		t.Fatalf("verdict on draft error = %v, want ErrNotSealed", err)
	}
	seal := mustSeal(t, vault, "report-1")
	if _, err := vault.SubmitVerdict("report-1", seal.RootDigest, " "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank outcome error = %v, want ErrInvalidRequest", err)
	}
	state, err := vault.Status("report-1")
	if err != nil || state != impl.StateReview {
		t.Fatalf("state after invalid verdict = %q/%v, want under_review/nil", state, err)
	}
}

func TestVerdictLocksOutcomeAndReplays(t *testing.T) {
	vault := newVault(30*time.Minute, 4)
	mustOpen(t, vault, "report-1", "reporter")
	mustEvidence(t, vault, "report-1", "e1", "chat", "alpha")
	seal := mustSeal(t, vault, "report-1")

	first, err := vault.SubmitVerdict("report-1", seal.RootDigest, "upheld")
	if err != nil {
		t.Fatalf("first verdict error = %v, want nil", err)
	}
	if first.ReportID != "report-1" || first.RootDigest != seal.RootDigest || first.Outcome != "upheld" || !first.DecidedAt.Equal(vaultNow) {
		t.Fatalf("first verdict = %+v, want report-1 upheld at %v", first, vaultNow)
	}
	replay, err := vault.SubmitVerdict("report-1", seal.RootDigest, "upheld")
	if err != nil || replay != first {
		t.Fatalf("replay = %+v/%v, want the first verdict and nil", replay, err)
	}
	conflict, err := vault.SubmitVerdict("report-1", seal.RootDigest, "dismissed")
	if !errors.Is(err, impl.ErrVerdictLocked) {
		t.Fatalf("conflicting verdict error = %v, want ErrVerdictLocked", err)
	}
	if conflict != first {
		t.Fatalf("conflicting verdict = %+v, want the locked first verdict %+v", conflict, first)
	}
	state, err := vault.Status("report-1")
	if err != nil || state != impl.StateDecided {
		t.Fatalf("state after verdict = %q/%v, want decided/nil", state, err)
	}
	if stats := vault.Stats(); stats.Decided != 1 {
		t.Fatalf("decided count = %d, want 1", stats.Decided)
	}
}

func TestWithdrawTransitionsToTerminal(t *testing.T) {
	vault := newVault(30*time.Minute, 4)
	mustOpen(t, vault, "report-1", "reporter")
	mustEvidence(t, vault, "report-1", "e1", "chat", "alpha")
	seal := mustSeal(t, vault, "report-1")
	if err := vault.Withdraw("report-1", "reporter"); err != nil {
		t.Fatalf("Withdraw error = %v, want nil", err)
	}
	state, err := vault.Status("report-1")
	if err != nil || state != impl.StateWithdrawn {
		t.Fatalf("state after withdraw = %q/%v, want withdrawn/nil", state, err)
	}
	if err := vault.Withdraw("report-1", "reporter"); !errors.Is(err, impl.ErrTerminal) {
		t.Fatalf("second withdraw error = %v, want ErrTerminal", err)
	}
	if err := vault.AddEvidence("report-1", impl.EvidenceEntry{ID: "e2", Category: "chat", Content: "beta"}); !errors.Is(err, impl.ErrSealedImmutable) {
		t.Fatalf("append after withdraw error = %v, want ErrSealedImmutable", err)
	}
	if _, err := vault.SubmitVerdict("report-1", seal.RootDigest, "upheld"); !errors.Is(err, impl.ErrTerminal) {
		t.Fatalf("verdict after withdraw error = %v, want ErrTerminal", err)
	}
	if stats := vault.Stats(); stats.Withdrawn != 1 {
		t.Fatalf("withdrawn count = %d, want 1", stats.Withdrawn)
	}
}

func TestWithdrawRequiresReporter(t *testing.T) {
	vault := newVault(30*time.Minute, 4)
	mustOpen(t, vault, "report-1", "reporter")
	mustEvidence(t, vault, "report-1", "e1", "chat", "alpha")
	mustSeal(t, vault, "report-1")
	if err := vault.Withdraw("report-1", "someone-else"); !errors.Is(err, impl.ErrNotReporter) {
		t.Fatalf("foreign withdraw error = %v, want ErrNotReporter", err)
	}
	state, err := vault.Status("report-1")
	if err != nil || state != impl.StateReview {
		t.Fatalf("state after foreign withdraw = %q/%v, want under_review/nil", state, err)
	}
	if err := vault.Withdraw("report-missing", "reporter"); !errors.Is(err, impl.ErrReportNotFound) {
		t.Fatalf("withdraw missing report error = %v, want ErrReportNotFound", err)
	}
}

func TestWithdrawAfterVerdictIsRejected(t *testing.T) {
	vault := newVault(30*time.Minute, 4)
	mustOpen(t, vault, "report-1", "reporter")
	mustEvidence(t, vault, "report-1", "e1", "chat", "alpha")
	seal := mustSeal(t, vault, "report-1")
	verdict, err := vault.SubmitVerdict("report-1", seal.RootDigest, "upheld")
	if err != nil {
		t.Fatalf("verdict error = %v, want nil", err)
	}
	if err := vault.Withdraw("report-1", "reporter"); !errors.Is(err, impl.ErrTerminal) {
		t.Fatalf("withdraw after verdict error = %v, want ErrTerminal", err)
	}
	state, err := vault.Status("report-1")
	if err != nil || state != impl.StateDecided {
		t.Fatalf("state after rejected withdraw = %q/%v, want decided/nil", state, err)
	}
	replay, err := vault.SubmitVerdict("report-1", seal.RootDigest, "upheld")
	if err != nil || replay != verdict {
		t.Fatalf("verdict after rejected withdraw = %+v/%v, want the original", replay, err)
	}
}

func TestWindowExpiryClosesUndecidedReport(t *testing.T) {
	window := 30 * time.Minute
	vault := newVault(window, 4)
	mustOpen(t, vault, "report-1", "reporter")
	mustEvidence(t, vault, "report-1", "e1", "chat", "alpha")
	seal := mustSeal(t, vault, "report-1")
	vault.SetNow(seal.Deadline.Add(time.Nanosecond))

	state, err := vault.Status("report-1")
	if err != nil || state != impl.StateClosed {
		t.Fatalf("state after expiry = %q/%v, want window_closed/nil", state, err)
	}
	if _, err := vault.SubmitVerdict("report-1", seal.RootDigest, "upheld"); !errors.Is(err, impl.ErrWindowClosed) {
		t.Fatalf("verdict after expiry error = %v, want ErrWindowClosed", err)
	}
	if err := vault.Withdraw("report-1", "reporter"); !errors.Is(err, impl.ErrWindowClosed) {
		t.Fatalf("withdraw after expiry error = %v, want ErrWindowClosed", err)
	}
	remaining, err := vault.Remaining("report-1")
	if remaining != 0 || !errors.Is(err, impl.ErrWindowClosed) {
		t.Fatalf("remaining after expiry = %v/%v, want 0/ErrWindowClosed", remaining, err)
	}
	if stats := vault.Stats(); stats.Closed != 1 {
		t.Fatalf("closed count = %d, want 1", stats.Closed)
	}
}

func TestSnapshotRestorePreservesAbsoluteDeadline(t *testing.T) {
	window := 30 * time.Minute
	vault := newVault(window, 4)
	mustOpen(t, vault, "report-1", "reporter")
	mustEvidence(t, vault, "report-1", "e1", "chat", "alpha")
	mustEvidence(t, vault, "report-1", "e2", "voice", "beta")
	seal := mustSeal(t, vault, "report-1")
	data, err := vault.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot error = %v, want nil", err)
	}

	restored := newVault(window, 4)
	restored.SetNow(vaultNow.Add(29 * time.Minute))
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore error = %v, want nil", err)
	}
	restored.SetNow(vaultNow.Add(29 * time.Minute))
	remaining, err := restored.Remaining("report-1")
	if err != nil || remaining != time.Minute {
		t.Fatalf("restored remaining = %v/%v, want 1m/nil", remaining, err)
	}
	info, ok := restored.SealInfo("report-1")
	if !ok || info.RootDigest != seal.RootDigest || !info.Deadline.Equal(seal.Deadline) {
		t.Fatalf("restored seal = %+v/%v, want %+v", info, ok, seal)
	}
	if err := restored.Withdraw("report-1", "reporter"); err != nil {
		t.Fatalf("withdraw after restore error = %v, want nil", err)
	}

	expired := newVault(window, 4)
	if err := expired.Restore(data); err != nil {
		t.Fatalf("second Restore error = %v, want nil", err)
	}
	expired.SetNow(seal.Deadline.Add(time.Nanosecond))
	state, err := expired.Status("report-1")
	if err != nil || state != impl.StateClosed {
		t.Fatalf("restored expired state = %q/%v, want window_closed/nil", state, err)
	}
	if _, err := expired.SubmitVerdict("report-1", seal.RootDigest, "upheld"); !errors.Is(err, impl.ErrWindowClosed) {
		t.Fatalf("restored expired verdict error = %v, want ErrWindowClosed", err)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	vault := newVault(30*time.Minute, 4)
	mustOpen(t, vault, "report-1", "reporter")
	mustEvidence(t, vault, "report-1", "e1", "chat", "alpha")
	mustSeal(t, vault, "report-1")
	beforeStats := vault.Stats()
	if err := vault.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(garbage) error = %v, want ErrBadSnapshot", err)
	}
	if err := vault.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(nil) error = %v, want ErrBadSnapshot", err)
	}
	if err := vault.Restore([]byte("{}")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(empty object) error = %v, want ErrBadSnapshot", err)
	}
	state, err := vault.Status("report-1")
	if err != nil || state != impl.StateReview {
		t.Fatalf("state after bad restore = %q/%v, want under_review/nil", state, err)
	}
	if after := vault.Stats(); after != beforeStats {
		t.Fatalf("stats after bad restore = %+v, want %+v", after, beforeStats)
	}
	if _, ok := vault.SealInfo("report-1"); !ok {
		t.Fatal("seal disappeared after bad restore")
	}
}
