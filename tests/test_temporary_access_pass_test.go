package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch66-go-safety-auth-12"
)

var passNow = time.Date(2026, 10, 6, 10, 0, 0, 0, time.UTC)

func newPasses(maxWindow time.Duration) *impl.TemporaryAccessPass {
	p := impl.NewTemporaryAccessPass(impl.PassConfig{MaxWindow: maxWindow})
	p.SetNow(passNow)
	return p
}

func issuePass(t *testing.T, p *impl.TemporaryAccessPass, passID, purpose string, notBefore, notAfter time.Time) impl.PassRecord {
	t.Helper()
	record, err := p.Issue(impl.PassRequest{
		PassID:    passID,
		Subject:   "subject-1",
		Purpose:   purpose,
		NotBefore: notBefore,
		NotAfter:  notAfter,
	})
	if err != nil {
		t.Fatalf("Issue(%q) failed: %v", passID, err)
	}
	return record
}

func redeemPass(t *testing.T, p *impl.TemporaryAccessPass, passID, deviceID, purpose string) impl.Redemption {
	t.Helper()
	redemption, err := p.Redeem(passID, deviceID, purpose)
	if err != nil {
		t.Fatalf("Redeem(%q) failed: %v", passID, err)
	}
	return redemption
}

func TestIssueStoresPassInIssuedState(t *testing.T) {
	p := newPasses(time.Hour)
	record := issuePass(t, p, "pass-1", "device-onboarding", passNow, passNow.Add(30*time.Minute))
	if record.State != impl.PassIssuedState {
		t.Fatalf("issued state = %q, want %q", record.State, impl.PassIssuedState)
	}
	if record.Subject != "subject-1" || record.Purpose != "device-onboarding" {
		t.Fatalf("issued record = %+v, want subject-1 and device-onboarding", record)
	}
	if !record.NotBefore.Equal(passNow) || !record.NotAfter.Equal(passNow.Add(30*time.Minute)) {
		t.Fatalf("issued window = %v..%v, want the requested window", record.NotBefore, record.NotAfter)
	}
	stored, ok := p.Lookup("pass-1")
	if !ok || stored.State != impl.PassIssuedState || stored.PassID != "pass-1" {
		t.Fatalf("Lookup = %+v/%v, want the issued pass", stored, ok)
	}
	stats := p.Stats()
	if stats.Total != 1 || stats.Issued != 1 || stats.Redeemed != 0 || stats.Enrolled != 0 {
		t.Fatalf("stats = %+v, want one issued pass", stats)
	}
}

func TestIssueValidatesRequestAndWindowBound(t *testing.T) {
	p := newPasses(time.Hour)
	if _, err := p.Issue(impl.PassRequest{PassID: "", Subject: "subject-1", Purpose: "onboarding", NotBefore: passNow, NotAfter: passNow.Add(time.Minute)}); !errors.Is(err, impl.ErrInvalidPassRequest) {
		t.Fatalf("blank pass id error = %v, want ErrInvalidPassRequest", err)
	}
	if _, err := p.Issue(impl.PassRequest{PassID: "pass-1", Subject: "subject-1", Purpose: "onboarding", NotBefore: passNow.Add(time.Minute), NotAfter: passNow}); !errors.Is(err, impl.ErrInvalidPassRequest) {
		t.Fatalf("reversed window error = %v, want ErrInvalidPassRequest", err)
	}
	issuePass(t, p, "pass-1", "onboarding", passNow, passNow.Add(30*time.Minute))
	if _, err := p.Issue(impl.PassRequest{PassID: "pass-1", Subject: "subject-1", Purpose: "onboarding", NotBefore: passNow, NotAfter: passNow.Add(time.Minute)}); !errors.Is(err, impl.ErrPassExists) {
		t.Fatalf("duplicate pass error = %v, want ErrPassExists", err)
	}
	if _, err := p.Issue(impl.PassRequest{PassID: "pass-2", Subject: "subject-1", Purpose: "onboarding", NotBefore: passNow, NotAfter: passNow.Add(2 * time.Hour)}); !errors.Is(err, impl.ErrWindowTooLong) {
		t.Fatalf("long window error = %v, want ErrWindowTooLong", err)
	}
	if stats := p.Stats(); stats.Total != 1 {
		t.Fatalf("total passes = %d, want 1", stats.Total)
	}
}

func TestRedeemBeforeActivationWindowRejected(t *testing.T) {
	p := newPasses(time.Hour)
	issuePass(t, p, "pass-1", "onboarding", passNow.Add(5*time.Minute), passNow.Add(35*time.Minute))
	if _, err := p.Redeem("pass-1", "device-1", "onboarding"); !errors.Is(err, impl.ErrPassNotYetActive) {
		t.Fatalf("early redemption error = %v, want ErrPassNotYetActive", err)
	}
	stored, ok := p.Lookup("pass-1")
	if !ok || stored.State != impl.PassIssuedState {
		t.Fatalf("pass after early redemption = %+v/%v, want issued", stored, ok)
	}
	if stats := p.Stats(); stats.Redeemed != 0 || stats.Sessions != 0 {
		t.Fatalf("stats after early redemption = %+v, want no redemption", stats)
	}
}

func TestRedeemAfterActivationWindowRejected(t *testing.T) {
	p := newPasses(time.Hour)
	issuePass(t, p, "pass-1", "onboarding", passNow, passNow.Add(30*time.Minute))
	p.SetNow(passNow.Add(2 * time.Hour))
	if _, err := p.Redeem("pass-1", "device-1", "onboarding"); !errors.Is(err, impl.ErrPassExpired) {
		t.Fatalf("late redemption error = %v, want ErrPassExpired", err)
	}
	if stored, ok := p.Lookup("pass-1"); !ok || stored.State != impl.PassIssuedState {
		t.Fatalf("pass after late redemption = %+v/%v, want issued", stored, ok)
	}
	if _, err := p.EnrollStrongFactor("pass-1", "fido2"); !errors.Is(err, impl.ErrPassNotRedeemed) {
		t.Fatalf("enroll of un-redeemed pass error = %v, want ErrPassNotRedeemed", err)
	}
}

func TestRedeemBindsDeviceAndSession(t *testing.T) {
	p := newPasses(time.Hour)
	issuePass(t, p, "pass-1", "onboarding", passNow, passNow.Add(30*time.Minute))
	p.SetNow(passNow.Add(5 * time.Minute))
	redemption := redeemPass(t, p, "pass-1", "device-7", "onboarding")
	if redemption.SessionID == "" || redemption.PassID != "pass-1" || redemption.Subject != "subject-1" {
		t.Fatalf("redemption = %+v, want a bound session for pass-1", redemption)
	}
	if redemption.DeviceID != "device-7" || redemption.StrongFactor {
		t.Fatalf("redemption = %+v, want device-7 without a strong factor", redemption)
	}
	if !redemption.IssuedAt.Equal(passNow.Add(5 * time.Minute)) {
		t.Fatalf("redemption issued at = %v, want the current clock", redemption.IssuedAt)
	}
	stored, ok := p.Lookup("pass-1")
	if !ok || stored.State != impl.PassRedeemedState || stored.DeviceID != "device-7" {
		t.Fatalf("pass after redemption = %+v/%v, want redeemed and bound to device-7", stored, ok)
	}
	if stored.SessionID != redemption.SessionID || !stored.RedeemedAt.Equal(passNow.Add(5*time.Minute)) {
		t.Fatalf("stored redemption = %+v, want session %q at the current clock", stored, redemption.SessionID)
	}
	if stats := p.Stats(); stats.Redeemed != 1 || stats.Sessions != 1 || stats.Devices != 1 || stats.Issued != 0 {
		t.Fatalf("stats after redemption = %+v, want one redeemed pass, one session and one device", stats)
	}
}

func TestSecondRedeemRejected(t *testing.T) {
	p := newPasses(time.Hour)
	issuePass(t, p, "pass-1", "onboarding", passNow, passNow.Add(30*time.Minute))
	redeemPass(t, p, "pass-1", "device-7", "onboarding")
	before := p.Stats()
	if _, err := p.Redeem("pass-1", "device-7", "onboarding"); !errors.Is(err, impl.ErrPassRedeemed) {
		t.Fatalf("second redemption error = %v, want ErrPassRedeemed", err)
	}
	if after := p.Stats(); after != before {
		t.Fatalf("stats after second redemption = %+v, want %+v", after, before)
	}
	if stored, ok := p.Lookup("pass-1"); !ok || stored.RedemptionCount != 1 {
		t.Fatalf("pass after second redemption = %+v/%v, want one redemption", stored, ok)
	}
}

func TestRedeemPurposeMismatchRejected(t *testing.T) {
	p := newPasses(time.Hour)
	issuePass(t, p, "pass-1", "onboarding", passNow, passNow.Add(30*time.Minute))
	if _, err := p.Redeem("pass-1", "device-7", "password-reset"); !errors.Is(err, impl.ErrPassPurpose) {
		t.Fatalf("purpose mismatch error = %v, want ErrPassPurpose", err)
	}
	if stored, ok := p.Lookup("pass-1"); !ok || stored.State != impl.PassIssuedState {
		t.Fatalf("pass after purpose mismatch = %+v/%v, want issued", stored, ok)
	}
	if stats := p.Stats(); stats.Redeemed != 0 || stats.Sessions != 0 {
		t.Fatalf("stats after purpose mismatch = %+v, want no redemption", stats)
	}
}

func TestLongTermSessionRequiresStrongFactor(t *testing.T) {
	p := newPasses(time.Hour)
	issuePass(t, p, "pass-1", "onboarding", passNow, passNow.Add(30*time.Minute))
	redeemPass(t, p, "pass-1", "device-7", "onboarding")
	if _, err := p.RequestLongTermSession("pass-1"); !errors.Is(err, impl.ErrStrongFactorMissing) {
		t.Fatalf("long-term session without strong factor error = %v, want ErrStrongFactorMissing", err)
	}
	stored, ok := p.Lookup("pass-1")
	if !ok || stored.State != impl.PassRedeemedState {
		t.Fatalf("pass after refused long-term session = %+v/%v, want redeemed", stored, ok)
	}
	if stats := p.Stats(); stats.Enrolled != 0 {
		t.Fatalf("enrolled passes = %d, want 0", stats.Enrolled)
	}
}

func TestEnrollStrongFactorUnlocksLongTermSession(t *testing.T) {
	p := newPasses(time.Hour)
	issuePass(t, p, "pass-1", "onboarding", passNow, passNow.Add(30*time.Minute))
	redemption := redeemPass(t, p, "pass-1", "device-7", "onboarding")
	record, err := p.EnrollStrongFactor("pass-1", "fido2")
	if err != nil {
		t.Fatalf("EnrollStrongFactor failed: %v", err)
	}
	if record.State != impl.PassEnrolledState || record.StrongFactor != "fido2" || !record.StrongFactorAt.Equal(passNow) {
		t.Fatalf("enrolled record = %+v, want fido2 at the current clock", record)
	}
	p.SetNow(passNow.Add(10 * time.Minute))
	again, err := p.EnrollStrongFactor("pass-1", "fido2")
	if err != nil {
		t.Fatalf("repeated EnrollStrongFactor failed: %v", err)
	}
	if !again.StrongFactorAt.Equal(passNow) {
		t.Fatalf("repeated enrollment moved the timestamp to %v, want %v", again.StrongFactorAt, passNow)
	}
	longTerm, err := p.RequestLongTermSession("pass-1")
	if err != nil {
		t.Fatalf("RequestLongTermSession failed: %v", err)
	}
	if !longTerm.StrongFactor || longTerm.SessionID != redemption.SessionID {
		t.Fatalf("long-term session = %+v, want the bound session with a strong factor", longTerm)
	}
	stored, ok := p.Lookup("pass-1")
	if !ok || stored.State != impl.PassVoidedState || stored.StrongFactor != "fido2" {
		t.Fatalf("pass after long-term session = %+v/%v, want voided with the strong factor retained", stored, ok)
	}
	if stats := p.Stats(); stats.Voided != 1 || stats.Enrolled != 0 || stats.Sessions != 1 {
		t.Fatalf("stats after long-term session = %+v, want one voided pass and one session", stats)
	}
	if _, err := p.RequestLongTermSession("pass-1"); !errors.Is(err, impl.ErrPassVoided) {
		t.Fatalf("second long-term session error = %v, want ErrPassVoided", err)
	}
}

func TestVoidBlocksFurtherUse(t *testing.T) {
	p := newPasses(time.Hour)
	issuePass(t, p, "pass-1", "onboarding", passNow, passNow.Add(30*time.Minute))
	redeemPass(t, p, "pass-1", "device-7", "onboarding")
	if err := p.Void("pass-1"); err != nil {
		t.Fatalf("Void failed: %v", err)
	}
	if _, err := p.Redeem("pass-1", "device-7", "onboarding"); !errors.Is(err, impl.ErrPassVoided) {
		t.Fatalf("redeem after void error = %v, want ErrPassVoided", err)
	}
	if _, err := p.EnrollStrongFactor("pass-1", "fido2"); !errors.Is(err, impl.ErrPassVoided) {
		t.Fatalf("enroll after void error = %v, want ErrPassVoided", err)
	}
	if _, err := p.RequestLongTermSession("pass-1"); !errors.Is(err, impl.ErrPassVoided) {
		t.Fatalf("long-term session after void error = %v, want ErrPassVoided", err)
	}
	if err := p.Void("pass-1"); !errors.Is(err, impl.ErrPassVoided) {
		t.Fatalf("second void error = %v, want ErrPassVoided", err)
	}
	if stored, ok := p.Lookup("pass-1"); !ok || stored.State != impl.PassVoidedState {
		t.Fatalf("pass after void = %+v/%v, want voided", stored, ok)
	}
	if stats := p.Stats(); stats.Voided != 1 || stats.Redeemed != 0 || stats.Sessions != 0 {
		t.Fatalf("stats after void = %+v, want one voided pass and no session", stats)
	}
}

func TestCloseSessionKeepsPassState(t *testing.T) {
	p := newPasses(time.Hour)
	issuePass(t, p, "pass-1", "onboarding", passNow, passNow.Add(30*time.Minute))
	redemption := redeemPass(t, p, "pass-1", "device-7", "onboarding")
	if _, err := p.EnrollStrongFactor("pass-1", "fido2"); err != nil {
		t.Fatalf("EnrollStrongFactor failed: %v", err)
	}
	if err := p.CloseSession(redemption.SessionID); err != nil {
		t.Fatalf("CloseSession failed: %v", err)
	}
	if err := p.CloseSession(redemption.SessionID); !errors.Is(err, impl.ErrSessionUnknown) {
		t.Fatalf("second close error = %v, want ErrSessionUnknown", err)
	}
	if stored, ok := p.Lookup("pass-1"); !ok || stored.State != impl.PassEnrolledState {
		t.Fatalf("pass after session close = %+v/%v, want enrolled", stored, ok)
	}
	if stats := p.Stats(); stats.Sessions != 0 || stats.Enrolled != 1 {
		t.Fatalf("stats after session close = %+v, want one enrolled pass and no session", stats)
	}
}

func TestSnapshotRestorePreservesPasses(t *testing.T) {
	p := newPasses(time.Hour)
	issuePass(t, p, "pass-1", "onboarding", passNow, passNow.Add(30*time.Minute))
	redeemPass(t, p, "pass-1", "device-7", "onboarding")
	if _, err := p.EnrollStrongFactor("pass-1", "fido2"); err != nil {
		t.Fatalf("EnrollStrongFactor failed: %v", err)
	}
	data, err := p.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newPasses(time.Hour)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	stored, ok := restored.Lookup("pass-1")
	if !ok || stored.State != impl.PassEnrolledState || stored.DeviceID != "device-7" || stored.StrongFactor != "fido2" {
		t.Fatalf("restored pass = %+v/%v, want enrolled and bound", stored, ok)
	}
	if _, err := restored.Redeem("pass-1", "device-7", "onboarding"); !errors.Is(err, impl.ErrPassRedeemed) {
		t.Fatalf("redeem after restore error = %v, want ErrPassRedeemed", err)
	}
	if _, err := restored.EnrollStrongFactor("pass-1", "fido2"); err != nil {
		t.Fatalf("enroll after restore failed: %v", err)
	}
	if _, err := restored.RequestLongTermSession("pass-1"); err != nil {
		t.Fatalf("long-term session after restore failed: %v", err)
	}
	stats := restored.Stats()
	if stats.Total != 1 || stats.Voided != 1 || stats.Enrolled != 0 || stats.Sessions != 1 || stats.Devices != 0 {
		t.Fatalf("stats after restore = %+v, want one voided pass, one session and no device binding", stats)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	p := newPasses(time.Hour)
	issuePass(t, p, "pass-1", "onboarding", passNow, passNow.Add(30*time.Minute))
	if err := p.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := p.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if stored, ok := p.Lookup("pass-1"); !ok || stored.State != impl.PassIssuedState {
		t.Fatalf("pass after bad restore = %+v/%v, want issued", stored, ok)
	}
	if stats := p.Stats(); stats.Total != 1 || stats.Issued != 1 {
		t.Fatalf("stats after bad restore = %+v, want one issued pass", stats)
	}
}

func TestConfigAndClockStampRedemption(t *testing.T) {
	p := impl.NewTemporaryAccessPass(impl.PassConfig{MaxWindow: 45 * time.Minute})
	if p.Config().MaxWindow != 45*time.Minute {
		t.Fatalf("config = %+v, want the constructor bound", p.Config())
	}
	p.SetNow(passNow)
	issuePass(t, p, "pass-1", "onboarding", passNow, passNow.Add(30*time.Minute))
	later := passNow.Add(12 * time.Minute)
	p.SetNow(later)
	redemption := redeemPass(t, p, "pass-1", "device-7", "onboarding")
	if !redemption.IssuedAt.Equal(later) {
		t.Fatalf("redemption issued at = %v, want %v", redemption.IssuedAt, later)
	}
	stored, ok := p.Lookup("pass-1")
	if !ok || !stored.RedeemedAt.Equal(later) {
		t.Fatalf("stored redemption at = %v, want %v", stored.RedeemedAt, later)
	}
}

func TestConcurrentRedeemOnlyOneSucceeds(t *testing.T) {
	p := newPasses(time.Hour)
	issuePass(t, p, "pass-1", "onboarding", passNow, passNow.Add(30*time.Minute))
	const workers = 16
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	sessions := make(chan string, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			redemption, err := p.Redeem("pass-1", "device-7", "onboarding")
			if err == nil {
				sessions <- redemption.SessionID
			}
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	close(sessions)
	okCount, redeemedCount := 0, 0
	for err := range errs {
		switch {
		case err == nil:
			okCount++
		case errors.Is(err, impl.ErrPassRedeemed):
			redeemedCount++
		default:
			t.Fatalf("concurrent redeem error = %v, want nil or ErrPassRedeemed", err)
		}
	}
	if okCount != 1 || redeemedCount != workers-1 {
		t.Fatalf("concurrent redeems = %d ok and %d rejected, want 1 and %d", okCount, redeemedCount, workers-1)
	}
	if len(sessions) != 1 {
		t.Fatalf("sessions issued = %d, want 1", len(sessions))
	}
	if stats := p.Stats(); stats.Sessions != 1 || stats.Redeemed != 1 || stats.Devices != 1 {
		t.Fatalf("stats after concurrent redeems = %+v, want one session and one device", stats)
	}
}
