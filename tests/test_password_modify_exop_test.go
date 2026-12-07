package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	impl "gsb/batch66-go-safety-auth-14"
)

var pwdNow = time.Date(2026, 10, 12, 9, 30, 0, 0, time.UTC)

const oldPassword = "OldPassw0rd!"

func newExop(maxPolicies int) *impl.PasswordModifyExop {
	m := impl.NewPasswordModifyExop(impl.ExopConfig{MaxPolicies: maxPolicies})
	m.SetNow(pwdNow)
	return m
}

func strictPolicy() impl.PasswordPolicy {
	return impl.PasswordPolicy{
		Name:          "directory-strict",
		MinLength:     10,
		RequireUpper:  true,
		RequireDigit:  true,
		RequireSymbol: true,
	}
}

func createSubject(t *testing.T, m *impl.PasswordModifyExop, subject, password string) {
	t.Helper()
	if err := m.CreateSubject(subject, password); err != nil {
		t.Fatalf("CreateSubject(%q) failed: %v", subject, err)
	}
}

func definePolicy(t *testing.T, m *impl.PasswordModifyExop, policy impl.PasswordPolicy) {
	t.Helper()
	if err := m.DefinePolicy(policy); err != nil {
		t.Fatalf("DefinePolicy(%q) failed: %v", policy.Name, err)
	}
}

func modifyRequest(subject, requestID, oldPwd, newPwd, policyRef string) impl.PasswordModifyRequest {
	return impl.PasswordModifyRequest{
		Subject:     subject,
		RequestID:   requestID,
		OldPassword: oldPwd,
		NewPassword: newPwd,
		PolicyRef:   policyRef,
	}
}

func TestCreateSubjectStoresInitialRecord(t *testing.T) {
	m := newExop(4)
	createSubject(t, m, "subject-1", oldPassword)
	record, ok := m.Record("subject-1")
	if !ok || record.Subject != "subject-1" || record.Generation != 1 {
		t.Fatalf("record = %+v/%v, want subject-1 at generation 1", record, ok)
	}
	if !record.UpdatedAt.Equal(pwdNow) {
		t.Fatalf("record updated at = %v, want %v", record.UpdatedAt, pwdNow)
	}
	if !m.Verify("subject-1", oldPassword) {
		t.Fatal("initial password does not verify")
	}
	if m.Verify("subject-1", "OtherPassw0rd!") {
		t.Fatal("unrelated password verified")
	}
	if err := m.CreateSubject("subject-1", oldPassword); !errors.Is(err, impl.ErrSubjectExists) {
		t.Fatalf("duplicate subject error = %v, want ErrSubjectExists", err)
	}
	if err := m.CreateSubject("", oldPassword); !errors.Is(err, impl.ErrInvalidModifyRequest) {
		t.Fatalf("blank subject error = %v, want ErrInvalidModifyRequest", err)
	}
	if err := m.CreateSubject("subject-2", ""); !errors.Is(err, impl.ErrInvalidModifyRequest) {
		t.Fatalf("blank password error = %v, want ErrInvalidModifyRequest", err)
	}
	if stats := m.Stats(); stats.Subjects != 1 {
		t.Fatalf("subject count = %d, want 1", stats.Subjects)
	}
}

func TestDefinePolicyValidatesAndCaps(t *testing.T) {
	m := newExop(1)
	definePolicy(t, m, strictPolicy())
	policy, ok := m.Policy("directory-strict")
	if !ok || policy.MinLength != 10 || !policy.RequireUpper || !policy.RequireDigit || !policy.RequireSymbol {
		t.Fatalf("policy = %+v/%v, want the strict policy", policy, ok)
	}
	if err := m.DefinePolicy(strictPolicy()); !errors.Is(err, impl.ErrPolicyExists) {
		t.Fatalf("duplicate policy error = %v, want ErrPolicyExists", err)
	}
	if err := m.DefinePolicy(impl.PasswordPolicy{Name: "", MinLength: 10}); !errors.Is(err, impl.ErrInvalidPolicy) {
		t.Fatalf("blank policy name error = %v, want ErrInvalidPolicy", err)
	}
	if err := m.DefinePolicy(impl.PasswordPolicy{Name: "no-minimum", MinLength: 0}); !errors.Is(err, impl.ErrInvalidPolicy) {
		t.Fatalf("zero minimum error = %v, want ErrInvalidPolicy", err)
	}
	if err := m.DefinePolicy(impl.PasswordPolicy{Name: "second-policy", MinLength: 8}); !errors.Is(err, impl.ErrPolicyBudget) {
		t.Fatalf("policy budget error = %v, want ErrPolicyBudget", err)
	}
	if stats := m.Stats(); stats.Policies != 1 {
		t.Fatalf("policy count = %d, want 1", stats.Policies)
	}
}

func TestModifyReplacesPasswordAndAdvancesGeneration(t *testing.T) {
	m := newExop(4)
	createSubject(t, m, "subject-1", oldPassword)
	definePolicy(t, m, strictPolicy())
	result, err := m.Modify(modifyRequest("subject-1", "req-1", oldPassword, "NewPassw0rd!", "directory-strict"))
	if err != nil {
		t.Fatalf("Modify failed: %v", err)
	}
	if !result.Applied || result.Generation != 2 || result.Subject != "subject-1" {
		t.Fatalf("modify result = %+v, want an applied change at generation 2", result)
	}
	if !result.UpdatedAt.Equal(pwdNow) {
		t.Fatalf("result updated at = %v, want %v", result.UpdatedAt, pwdNow)
	}
	if !m.Verify("subject-1", "NewPassw0rd!") {
		t.Fatal("new password does not verify")
	}
	if m.Verify("subject-1", oldPassword) {
		t.Fatal("old password still verifies after a successful change")
	}
	record, ok := m.Record("subject-1")
	if !ok || record.Generation != 2 || record.PolicyRef != "directory-strict" {
		t.Fatalf("record = %+v/%v, want generation 2 with the referenced policy", record, ok)
	}
	if stats := m.Stats(); stats.Applied != 1 || stats.Rejected != 0 || stats.ProofFailures != 0 {
		t.Fatalf("stats = %+v, want one applied change and no rejection", stats)
	}
}

func TestModifyWithWrongOldPasswordChangesNothing(t *testing.T) {
	m := newExop(4)
	createSubject(t, m, "subject-1", oldPassword)
	definePolicy(t, m, strictPolicy())
	if _, err := m.Modify(modifyRequest("subject-1", "req-1", "WrongPassw0rd!", "NewPassw0rd!", "directory-strict")); !errors.Is(err, impl.ErrOldPasswordMismatch) {
		t.Fatalf("wrong old password error = %v, want ErrOldPasswordMismatch", err)
	}
	if !m.Verify("subject-1", oldPassword) || m.Verify("subject-1", "NewPassw0rd!") {
		t.Fatal("old or new password state changed after a rejected proof")
	}
	record, ok := m.Record("subject-1")
	if !ok || record.Generation != 1 || !record.UpdatedAt.Equal(pwdNow) {
		t.Fatalf("record after rejected proof = %+v/%v, want generation 1 unchanged", record, ok)
	}
	if stats := m.Stats(); stats.Applied != 0 || stats.Rejected != 1 || stats.ProofFailures != 1 {
		t.Fatalf("stats after rejected proof = %+v, want one rejection and one proof failure", stats)
	}
}

func TestModifyWithoutOldProofRejected(t *testing.T) {
	m := newExop(4)
	createSubject(t, m, "subject-1", oldPassword)
	definePolicy(t, m, strictPolicy())
	if _, err := m.Modify(modifyRequest("subject-1", "req-1", "", "NewPassw0rd!", "directory-strict")); !errors.Is(err, impl.ErrMissingProof) {
		t.Fatalf("missing proof error = %v, want ErrMissingProof", err)
	}
	if !m.Verify("subject-1", oldPassword) {
		t.Fatal("old password stopped verifying after a missing proof")
	}
	if record, ok := m.Record("subject-1"); !ok || record.Generation != 1 {
		t.Fatalf("record after missing proof = %+v/%v, want generation 1", record, ok)
	}
}

func TestModifyUnknownSubjectRejected(t *testing.T) {
	m := newExop(4)
	definePolicy(t, m, strictPolicy())
	if _, err := m.Modify(modifyRequest("subject-ghost", "req-1", oldPassword, "NewPassw0rd!", "directory-strict")); !errors.Is(err, impl.ErrUnknownSubject) {
		t.Fatalf("unknown subject error = %v, want ErrUnknownSubject", err)
	}
	if _, ok := m.Record("subject-ghost"); ok {
		t.Fatal("rejected modify created a subject record")
	}
	if stats := m.Stats(); stats.Applied != 0 || stats.Rejected != 1 {
		t.Fatalf("stats after unknown subject = %+v, want one rejection", stats)
	}
}

func TestModifyPolicyViolationRejected(t *testing.T) {
	cases := []struct {
		name     string
		password string
	}{
		{name: "too-short", password: "Sh0rt!"},
		{name: "no-upper", password: "newpassw0rd!"},
		{name: "no-digit", password: "NewPassword!"},
		{name: "no-symbol", password: "NewPassw0rd"},
	}
	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := newExop(4)
			createSubject(t, m, "subject-1", oldPassword)
			definePolicy(t, m, strictPolicy())
			requestID := fmt.Sprintf("req-%d", i)
			if _, err := m.Modify(modifyRequest("subject-1", requestID, oldPassword, tc.password, "directory-strict")); !errors.Is(err, impl.ErrPolicyViolation) {
				t.Fatalf("policy violation error = %v, want ErrPolicyViolation", err)
			}
			if !m.Verify("subject-1", oldPassword) {
				t.Fatal("old password stopped verifying after a policy violation")
			}
			if record, ok := m.Record("subject-1"); !ok || record.Generation != 1 {
				t.Fatalf("record after policy violation = %+v/%v, want generation 1", record, ok)
			}
			if stats := m.Stats(); stats.Applied != 0 || stats.Rejected != 1 {
				t.Fatalf("stats after policy violation = %+v, want one rejection", stats)
			}
		})
	}
}

func TestModifyValidatesRequestFields(t *testing.T) {
	m := newExop(4)
	createSubject(t, m, "subject-1", oldPassword)
	definePolicy(t, m, strictPolicy())
	requests := []impl.PasswordModifyRequest{
		modifyRequest("", "req-1", oldPassword, "NewPassw0rd!", "directory-strict"),
		modifyRequest("subject-1", "", oldPassword, "NewPassw0rd!", "directory-strict"),
		modifyRequest("subject-1", "req-2", oldPassword, "", "directory-strict"),
	}
	for _, req := range requests {
		if _, err := m.Modify(req); !errors.Is(err, impl.ErrInvalidModifyRequest) {
			t.Fatalf("Modify(%+v) error = %v, want ErrInvalidModifyRequest", req, err)
		}
	}
	if !m.Verify("subject-1", oldPassword) {
		t.Fatal("old password stopped verifying after invalid requests")
	}
	if record, ok := m.Record("subject-1"); !ok || record.Generation != 1 {
		t.Fatalf("record after invalid requests = %+v/%v, want generation 1", record, ok)
	}
}

func TestModifyIsAtomicAcrossFailedAttempts(t *testing.T) {
	m := newExop(4)
	createSubject(t, m, "subject-1", oldPassword)
	definePolicy(t, m, strictPolicy())
	if _, err := m.Modify(modifyRequest("subject-1", "req-1", "WrongPassw0rd!", "NewPassw0rd!", "directory-strict")); !errors.Is(err, impl.ErrOldPasswordMismatch) {
		t.Fatalf("wrong proof error = %v, want ErrOldPasswordMismatch", err)
	}
	if _, err := m.Modify(modifyRequest("subject-1", "req-2", oldPassword, "weak", "directory-strict")); !errors.Is(err, impl.ErrPolicyViolation) {
		t.Fatalf("policy violation error = %v, want ErrPolicyViolation", err)
	}
	result, err := m.Modify(modifyRequest("subject-1", "req-3", oldPassword, "FinalPassw0rd!", "directory-strict"))
	if err != nil {
		t.Fatalf("final Modify failed: %v", err)
	}
	if result.Generation != 2 {
		t.Fatalf("generation after failed attempts = %d, want exactly 2", result.Generation)
	}
	if !m.Verify("subject-1", "FinalPassw0rd!") || m.Verify("subject-1", oldPassword) {
		t.Fatal("final password state is wrong after failed attempts")
	}
	if stats := m.Stats(); stats.Applied != 1 || stats.Rejected != 2 {
		t.Fatalf("stats after mixed attempts = %+v, want one applied and two rejected", stats)
	}
}

func TestSubjectsAndPoliciesAreIsolated(t *testing.T) {
	m := newExop(4)
	createSubject(t, m, "subject-1", oldPassword)
	createSubject(t, m, "subject-2", oldPassword)
	definePolicy(t, m, strictPolicy())
	definePolicy(t, m, impl.PasswordPolicy{Name: "directory-lenient", MinLength: 6})
	if _, err := m.Modify(modifyRequest("subject-1", "req-1", oldPassword, "FirstPassw0rd!", "directory-strict")); err != nil {
		t.Fatalf("subject-1 Modify failed: %v", err)
	}
	if _, err := m.Modify(modifyRequest("subject-2", "req-2", oldPassword, "simple1", "directory-lenient")); err != nil {
		t.Fatalf("subject-2 Modify failed: %v", err)
	}
	if !m.Verify("subject-1", "FirstPassw0rd!") || !m.Verify("subject-2", "simple1") {
		t.Fatal("subject passwords are not isolated")
	}
	if m.Verify("subject-1", "simple1") || m.Verify("subject-2", "FirstPassw0rd!") {
		t.Fatal("one subject accepted the other subject's password")
	}
	first, ok := m.Record("subject-1")
	if !ok || first.Generation != 2 || first.PolicyRef != "directory-strict" {
		t.Fatalf("subject-1 record = %+v/%v, want generation 2 under the strict policy", first, ok)
	}
	second, ok := m.Record("subject-2")
	if !ok || second.Generation != 2 || second.PolicyRef != "directory-lenient" {
		t.Fatalf("subject-2 record = %+v/%v, want generation 2 under the lenient policy", second, ok)
	}
	if err := m.RetirePolicy("directory-strict"); err != nil {
		t.Fatalf("RetirePolicy failed: %v", err)
	}
	if _, err := m.Modify(modifyRequest("subject-2", "req-3", "simple1", "simple2", "directory-lenient")); err != nil {
		t.Fatalf("subject-2 Modify after retiring another policy failed: %v", err)
	}
	if !m.Verify("subject-2", "simple2") {
		t.Fatal("subject-2 password did not change after retiring another policy")
	}
}

func TestSnapshotRestorePreservesPasswordState(t *testing.T) {
	m := newExop(4)
	createSubject(t, m, "subject-1", oldPassword)
	definePolicy(t, m, strictPolicy())
	if _, err := m.Modify(modifyRequest("subject-1", "req-1", oldPassword, "NewPassw0rd!", "directory-strict")); err != nil {
		t.Fatalf("Modify failed: %v", err)
	}
	data, err := m.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newExop(4)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if !restored.Verify("subject-1", "NewPassw0rd!") || restored.Verify("subject-1", oldPassword) {
		t.Fatal("restored credential state is wrong")
	}
	record, ok := restored.Record("subject-1")
	if !ok || record.Generation != 2 || record.PolicyRef != "directory-strict" {
		t.Fatalf("restored record = %+v/%v, want generation 2 under the strict policy", record, ok)
	}
	if policy, ok := restored.Policy("directory-strict"); !ok || policy.MinLength != 10 {
		t.Fatalf("restored policy = %+v/%v, want the strict policy", policy, ok)
	}
	result, err := restored.Modify(modifyRequest("subject-1", "req-2", "NewPassw0rd!", "ThirdPassw0rd!", "directory-strict"))
	if err != nil {
		t.Fatalf("Modify after restore failed: %v", err)
	}
	if result.Generation != 3 {
		t.Fatalf("generation after restore = %d, want 3", result.Generation)
	}
	if !restored.Verify("subject-1", "ThirdPassw0rd!") {
		t.Fatal("third password does not verify after restore")
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	m := newExop(4)
	createSubject(t, m, "subject-1", oldPassword)
	if err := m.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := m.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if !m.Verify("subject-1", oldPassword) {
		t.Fatal("bad restore damaged the current credential")
	}
	if record, ok := m.Record("subject-1"); !ok || record.Generation != 1 {
		t.Fatalf("record after bad restore = %+v/%v, want generation 1", record, ok)
	}
}

func TestConfigAndClockStampModifications(t *testing.T) {
	m := impl.NewPasswordModifyExop(impl.ExopConfig{MaxPolicies: 6})
	if m.Config().MaxPolicies != 6 {
		t.Fatalf("config = %+v, want the constructor bound", m.Config())
	}
	m.SetNow(pwdNow)
	createSubject(t, m, "subject-1", oldPassword)
	definePolicy(t, m, strictPolicy())
	later := pwdNow.Add(20 * time.Minute)
	m.SetNow(later)
	result, err := m.Modify(modifyRequest("subject-1", "req-1", oldPassword, "NewPassw0rd!", "directory-strict"))
	if err != nil {
		t.Fatalf("Modify failed: %v", err)
	}
	if !result.UpdatedAt.Equal(later) {
		t.Fatalf("result updated at = %v, want %v", result.UpdatedAt, later)
	}
	if record, ok := m.Record("subject-1"); !ok || !record.UpdatedAt.Equal(later) {
		t.Fatalf("record updated at = %v, want %v", record.UpdatedAt, later)
	}
}

func TestStatsCountAppliedAndRejected(t *testing.T) {
	m := newExop(4)
	createSubject(t, m, "subject-1", oldPassword)
	definePolicy(t, m, strictPolicy())
	if _, err := m.Modify(modifyRequest("subject-1", "req-1", "WrongPassw0rd!", "NewPassw0rd!", "directory-strict")); !errors.Is(err, impl.ErrOldPasswordMismatch) {
		t.Fatalf("wrong proof error = %v, want ErrOldPasswordMismatch", err)
	}
	if _, err := m.Modify(modifyRequest("subject-1", "req-2", oldPassword, "weak", "directory-strict")); !errors.Is(err, impl.ErrPolicyViolation) {
		t.Fatalf("policy violation error = %v, want ErrPolicyViolation", err)
	}
	if _, err := m.Modify(modifyRequest("subject-ghost", "req-3", oldPassword, "NewPassw0rd!", "directory-strict")); !errors.Is(err, impl.ErrUnknownSubject) {
		t.Fatalf("unknown subject error = %v, want ErrUnknownSubject", err)
	}
	if _, err := m.Modify(modifyRequest("subject-1", "req-4", oldPassword, "NewPassw0rd!", "directory-strict")); err != nil {
		t.Fatalf("successful Modify failed: %v", err)
	}
	stats := m.Stats()
	if stats.Subjects != 1 || stats.Policies != 1 {
		t.Fatalf("stats counts = %+v, want one subject and one policy", stats)
	}
	if stats.Applied != 1 || stats.Rejected != 3 || stats.ProofFailures != 1 {
		t.Fatalf("stats counters = %+v, want one applied, three rejected and one proof failure", stats)
	}
}

func TestConcurrentModifyOnlyOneSucceeds(t *testing.T) {
	m := newExop(4)
	createSubject(t, m, "subject-1", oldPassword)
	definePolicy(t, m, strictPolicy())
	const workers = 16
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		newPassword := fmt.Sprintf("NewPass%02d!x", i)
		requestID := fmt.Sprintf("req-%d", i)
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := m.Modify(modifyRequest("subject-1", requestID, oldPassword, newPassword, "directory-strict"))
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	okCount, mismatchCount := 0, 0
	for err := range errs {
		switch {
		case err == nil:
			okCount++
		case errors.Is(err, impl.ErrOldPasswordMismatch):
			mismatchCount++
		default:
			t.Fatalf("concurrent modify error = %v, want nil or ErrOldPasswordMismatch", err)
		}
	}
	if okCount != 1 || mismatchCount != workers-1 {
		t.Fatalf("concurrent modifies = %d ok and %d rejected, want 1 and %d", okCount, mismatchCount, workers-1)
	}
	record, ok := m.Record("subject-1")
	if !ok || record.Generation != 2 {
		t.Fatalf("record after concurrent modifies = %+v/%v, want generation 2", record, ok)
	}
	valid := 0
	for i := 0; i < workers; i++ {
		if m.Verify("subject-1", fmt.Sprintf("NewPass%02d!x", i)) {
			valid++
		}
	}
	if valid != 1 {
		t.Fatalf("valid new passwords = %d, want exactly 1", valid)
	}
	if m.Verify("subject-1", oldPassword) {
		t.Fatal("old password still verifies after a successful concurrent change")
	}
	if stats := m.Stats(); stats.Applied != 1 || stats.Rejected != workers-1 {
		t.Fatalf("stats after concurrent modifies = %+v, want one applied", stats)
	}
}
