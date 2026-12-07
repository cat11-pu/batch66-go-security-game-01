package task

import (
	"bytes"
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch66-go-safety-auth-05"
)

var fedcmNow = time.Date(2026, 10, 7, 13, 0, 0, 0, time.UTC)

const fedcmOrigin = "https://app.example.test"

func fedcmMetadata() impl.RequestMetadata {
	return impl.RequestMetadata{ClientID: "client-1", ReturnURL: fedcmOrigin + "/callback"}
}

func newFedcmBroker(t *testing.T, maxPending int) *impl.FedcmAssertionBroker {
	t.Helper()
	b := impl.NewFedcmAssertionBroker(impl.FedcmConfig{
		MaxPendingSelections: maxPending,
		AssertionTTL:         5 * time.Minute,
	})
	b.SetNow(fedcmNow)
	if err := b.RegisterIssuer("issuer-1", []byte("issuer-key-one")); err != nil {
		t.Fatalf("RegisterIssuer failed: %v", err)
	}
	if err := b.RegisterOrigin(fedcmOrigin, "issuer-1"); err != nil {
		t.Fatalf("RegisterOrigin failed: %v", err)
	}
	if err := b.RegisterAccount("issuer-1", "acct-1"); err != nil {
		t.Fatalf("RegisterAccount failed: %v", err)
	}
	return b
}

func fedcmBegin(t *testing.T, b *impl.FedcmAssertionBroker) impl.Selection {
	t.Helper()
	selection, err := b.BeginSelection(fedcmOrigin, fedcmMetadata())
	if err != nil {
		t.Fatalf("BeginSelection failed: %v", err)
	}
	return selection
}

func fedcmSelect(t *testing.T, b *impl.FedcmAssertionBroker, selectionID, accountID string) impl.AssertionRequest {
	t.Helper()
	req, err := b.SelectAccount(selectionID, accountID)
	if err != nil {
		t.Fatalf("SelectAccount failed: %v", err)
	}
	return req
}

func fedcmIssue(t *testing.T, b *impl.FedcmAssertionBroker, req impl.AssertionRequest) impl.Assertion {
	t.Helper()
	assertion, err := b.IssueAssertion(req)
	if err != nil {
		t.Fatalf("IssueAssertion failed: %v", err)
	}
	return assertion
}

func fedcmAssertion(t *testing.T, b *impl.FedcmAssertionBroker) impl.Assertion {
	t.Helper()
	selection := fedcmBegin(t, b)
	req := fedcmSelect(t, b, selection.SelectionID, "acct-1")
	return fedcmIssue(t, b, req)
}

func TestRegistrationValidatesInputs(t *testing.T) {
	b := impl.NewFedcmAssertionBroker(impl.FedcmConfig{MaxPendingSelections: 4, AssertionTTL: time.Minute})
	b.SetNow(fedcmNow)
	if err := b.RegisterIssuer(" ", []byte("key")); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank issuer error = %v, want ErrInvalidRequest", err)
	}
	if err := b.RegisterIssuer("issuer-1", nil); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty issuer key error = %v, want ErrInvalidRequest", err)
	}
	if err := b.RegisterIssuer("issuer-1", []byte("key")); err != nil {
		t.Fatalf("first RegisterIssuer failed: %v", err)
	}
	if err := b.RegisterIssuer("issuer-1", []byte("other")); !errors.Is(err, impl.ErrIssuerExists) {
		t.Fatalf("duplicate issuer error = %v, want ErrIssuerExists", err)
	}
	if err := b.RegisterOrigin(" ", "issuer-1"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank origin error = %v, want ErrInvalidRequest", err)
	}
	if err := b.RegisterOrigin(fedcmOrigin, "issuer-ghost"); !errors.Is(err, impl.ErrIssuerNotFound) {
		t.Fatalf("unknown issuer origin error = %v, want ErrIssuerNotFound", err)
	}
	if err := b.RegisterOrigin(fedcmOrigin, "issuer-1"); err != nil {
		t.Fatalf("first RegisterOrigin failed: %v", err)
	}
	if err := b.RegisterOrigin(fedcmOrigin, "issuer-1"); !errors.Is(err, impl.ErrOriginExists) {
		t.Fatalf("duplicate origin error = %v, want ErrOriginExists", err)
	}
	if err := b.RegisterAccount(" ", "acct-1"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank account issuer error = %v, want ErrInvalidRequest", err)
	}
	if err := b.RegisterAccount("issuer-1", " "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank account id error = %v, want ErrInvalidRequest", err)
	}
	if err := b.RegisterAccount("issuer-ghost", "acct-1"); !errors.Is(err, impl.ErrIssuerNotFound) {
		t.Fatalf("unknown account issuer error = %v, want ErrIssuerNotFound", err)
	}
	if err := b.RegisterAccount("issuer-1", "acct-1"); err != nil {
		t.Fatalf("first RegisterAccount failed: %v", err)
	}
	if err := b.RegisterAccount("issuer-1", "acct-1"); !errors.Is(err, impl.ErrAccountExists) {
		t.Fatalf("duplicate account error = %v, want ErrAccountExists", err)
	}
	if err := b.RevokeAccount("issuer-1", "acct-ghost"); !errors.Is(err, impl.ErrAccountNotFound) {
		t.Fatalf("unknown revoke error = %v, want ErrAccountNotFound", err)
	}
	if err := b.RevokeAccount("issuer-1", "acct-1"); err != nil {
		t.Fatalf("first RevokeAccount failed: %v", err)
	}
	if err := b.RevokeAccount("issuer-1", "acct-1"); err != nil {
		t.Fatalf("repeated RevokeAccount failed: %v", err)
	}
}

func TestBeginSelectionRequiresExactOrigin(t *testing.T) {
	b := newFedcmBroker(t, 4)
	if got := b.Config().AssertionTTL; got != 5*time.Minute {
		t.Fatalf("config assertion ttl = %v, want 5m", got)
	}
	selection := fedcmBegin(t, b)
	if selection.SelectionID == "" || selection.Origin != fedcmOrigin || selection.IssuerID != "issuer-1" {
		t.Fatalf("selection = %+v, want the registered origin and issuer", selection)
	}
	if len(selection.Challenge) != 16 {
		t.Fatalf("challenge length = %d, want 16", len(selection.Challenge))
	}
	if !selection.CreatedAt.Equal(fedcmNow) {
		t.Fatalf("created at = %v, want %v", selection.CreatedAt, fedcmNow)
	}
	rejected := []string{
		"https://sub.app.example.test",
		"https://app.example.test.evil.test",
		"https://app.example.test/",
		"https://APP.EXAMPLE.TEST",
	}
	for _, origin := range rejected {
		if _, err := b.BeginSelection(origin, fedcmMetadata()); !errors.Is(err, impl.ErrEmptyResult) {
			t.Fatalf("origin %q error = %v, want ErrEmptyResult", origin, err)
		}
	}
	stats := b.Stats()
	if stats.Issuers != 1 || stats.Origins != 1 || stats.Accounts != 1 || stats.Selections != 1 || stats.PendingSelections != 1 {
		t.Fatalf("stats = %+v, want one selection pending", stats)
	}
}

func TestBeginSelectionHonorsBudget(t *testing.T) {
	b := newFedcmBroker(t, 1)
	first := fedcmBegin(t, b)
	if _, err := b.BeginSelection(fedcmOrigin, fedcmMetadata()); !errors.Is(err, impl.ErrSelectionBudget) {
		t.Fatalf("over budget error = %v, want ErrSelectionBudget", err)
	}
	req := fedcmSelect(t, b, first.SelectionID, "acct-1")
	if _, err := b.IssueAssertion(req); err != nil {
		t.Fatalf("IssueAssertion failed: %v", err)
	}
	if stats := b.Stats(); stats.PendingSelections != 0 {
		t.Fatalf("pending selections = %d, want 0", stats.PendingSelections)
	}
	second := fedcmBegin(t, b)
	if second.SelectionID == first.SelectionID {
		t.Fatalf("selection id %q was reused", second.SelectionID)
	}
}

func TestSelectAccountBindsIssuer(t *testing.T) {
	b := newFedcmBroker(t, 4)
	selection := fedcmBegin(t, b)
	req := fedcmSelect(t, b, selection.SelectionID, "acct-1")
	if req.SelectionID != selection.SelectionID || req.Origin != fedcmOrigin || req.IssuerID != "issuer-1" {
		t.Fatalf("assertion request = %+v, want the selection origin and issuer", req)
	}
	if req.AccountID != "acct-1" || !bytes.Equal(req.Challenge, selection.Challenge) {
		t.Fatalf("assertion request account/challenge = %q/%v", req.AccountID, req.Challenge)
	}
	if len(req.MetadataDigest) != 32 {
		t.Fatalf("metadata digest length = %d, want 32", len(req.MetadataDigest))
	}
	if _, err := b.SelectAccount(selection.SelectionID, "acct-1"); !errors.Is(err, impl.ErrEmptyResult) {
		t.Fatalf("second selection error = %v, want ErrEmptyResult", err)
	}
	if _, err := b.SelectAccount("selection-ghost", "acct-1"); !errors.Is(err, impl.ErrEmptyResult) {
		t.Fatalf("unknown selection error = %v, want ErrEmptyResult", err)
	}
}

func TestSelectAccountRejectsRevokedAccount(t *testing.T) {
	b := newFedcmBroker(t, 4)
	if err := b.RevokeAccount("issuer-1", "acct-1"); err != nil {
		t.Fatalf("RevokeAccount failed: %v", err)
	}
	revoked := fedcmBegin(t, b)
	if _, err := b.SelectAccount(revoked.SelectionID, "acct-1"); !errors.Is(err, impl.ErrEmptyResult) {
		t.Fatalf("revoked account error = %v, want ErrEmptyResult", err)
	}
	unknown := fedcmBegin(t, b)
	if _, err := b.SelectAccount(unknown.SelectionID, "acct-never"); !errors.Is(err, impl.ErrEmptyResult) {
		t.Fatalf("unknown account error = %v, want ErrEmptyResult", err)
	}

	active := newFedcmBroker(t, 4)
	selection := fedcmBegin(t, active)
	req := fedcmSelect(t, active, selection.SelectionID, "acct-1")
	if err := active.RevokeAccount("issuer-1", "acct-1"); err != nil {
		t.Fatalf("second RevokeAccount failed: %v", err)
	}
	if _, err := active.IssueAssertion(req); !errors.Is(err, impl.ErrEmptyResult) {
		t.Fatalf("issue after revoke error = %v, want ErrEmptyResult", err)
	}
}

func TestIssueAssertionSignsSelectedAccount(t *testing.T) {
	b := newFedcmBroker(t, 4)
	selection := fedcmBegin(t, b)
	req := fedcmSelect(t, b, selection.SelectionID, "acct-1")
	assertion := fedcmIssue(t, b, req)
	if assertion.AssertionID == "" || assertion.Origin != fedcmOrigin || assertion.IssuerID != "issuer-1" || assertion.AccountID != "acct-1" {
		t.Fatalf("assertion = %+v, want the selected account", assertion)
	}
	if !bytes.Equal(assertion.Challenge, selection.Challenge) {
		t.Fatalf("assertion challenge = %v, want %v", assertion.Challenge, selection.Challenge)
	}
	if !assertion.IssuedAt.Equal(fedcmNow) || !assertion.ExpiresAt.Equal(fedcmNow.Add(5*time.Minute)) {
		t.Fatalf("assertion times = %v/%v", assertion.IssuedAt, assertion.ExpiresAt)
	}
	if len(assertion.Signature) != 32 {
		t.Fatalf("signature length = %d, want 32", len(assertion.Signature))
	}
	stats := b.Stats()
	if stats.Assertions != 1 || stats.PendingSelections != 0 {
		t.Fatalf("stats = %+v, want one assertion and no pending selection", stats)
	}
	if _, err := b.IssueAssertion(req); !errors.Is(err, impl.ErrEmptyResult) {
		t.Fatalf("second issue error = %v, want ErrEmptyResult", err)
	}
}

func TestIssueAssertionRejectsOriginIssuerMismatch(t *testing.T) {
	b := newFedcmBroker(t, 4)
	selection := fedcmBegin(t, b)
	req := fedcmSelect(t, b, selection.SelectionID, "acct-1")
	originMismatch := req
	originMismatch.Origin = "https://other.example.test"
	if _, err := b.IssueAssertion(originMismatch); !errors.Is(err, impl.ErrEmptyResult) {
		t.Fatalf("origin mismatch error = %v, want ErrEmptyResult", err)
	}
	issuerMismatch := req
	issuerMismatch.IssuerID = "issuer-ghost"
	if _, err := b.IssueAssertion(issuerMismatch); !errors.Is(err, impl.ErrEmptyResult) {
		t.Fatalf("issuer mismatch error = %v, want ErrEmptyResult", err)
	}
	accountMismatch := req
	accountMismatch.AccountID = "acct-ghost"
	if _, err := b.IssueAssertion(accountMismatch); !errors.Is(err, impl.ErrEmptyResult) {
		t.Fatalf("account mismatch error = %v, want ErrEmptyResult", err)
	}
	if _, err := b.IssueAssertion(req); err != nil {
		t.Fatalf("valid issue after mismatches failed: %v", err)
	}
}

func TestIssueAssertionRejectsMetadataAndChallengeMismatch(t *testing.T) {
	b := newFedcmBroker(t, 4)
	selection := fedcmBegin(t, b)
	req := fedcmSelect(t, b, selection.SelectionID, "acct-1")
	digestMismatch := req
	digestMismatch.MetadataDigest = bytes.Repeat([]byte{0x00}, len(req.MetadataDigest))
	if _, err := b.IssueAssertion(digestMismatch); !errors.Is(err, impl.ErrEmptyResult) {
		t.Fatalf("metadata mismatch error = %v, want ErrEmptyResult", err)
	}
	challengeMismatch := req
	challengeMismatch.Challenge = append([]byte(nil), req.Challenge...)
	challengeMismatch.Challenge[0] ^= 0xff
	if _, err := b.IssueAssertion(challengeMismatch); !errors.Is(err, impl.ErrEmptyResult) {
		t.Fatalf("challenge mismatch error = %v, want ErrEmptyResult", err)
	}
	if _, err := b.IssueAssertion(req); err != nil {
		t.Fatalf("valid issue after mismatches failed: %v", err)
	}
}

func TestRedeemAssertionCreatesSession(t *testing.T) {
	b := newFedcmBroker(t, 4)
	assertion := fedcmAssertion(t, b)
	session, err := b.RedeemAssertion(assertion, fedcmOrigin)
	if err != nil {
		t.Fatalf("RedeemAssertion failed: %v", err)
	}
	if session.SessionID == "" || session.Origin != fedcmOrigin || session.IssuerID != "issuer-1" || session.AccountID != "acct-1" {
		t.Fatalf("session = %+v, want the assertion identity", session)
	}
	if !session.CreatedAt.Equal(fedcmNow) {
		t.Fatalf("session created at = %v, want %v", session.CreatedAt, fedcmNow)
	}
	if stats := b.Stats(); stats.Redeemed != 1 || stats.Rejected != 0 {
		t.Fatalf("stats = %+v, want one redemption", stats)
	}
}

func TestRedeemAssertionReplayRejected(t *testing.T) {
	b := newFedcmBroker(t, 4)
	assertion := fedcmAssertion(t, b)
	if _, err := b.RedeemAssertion(assertion, "https://other.example.test"); !errors.Is(err, impl.ErrEmptyResult) {
		t.Fatalf("wrong origin error = %v, want ErrEmptyResult", err)
	}
	if _, err := b.RedeemAssertion(assertion, fedcmOrigin); err != nil {
		t.Fatalf("first redemption failed: %v", err)
	}
	if _, err := b.RedeemAssertion(assertion, fedcmOrigin); !errors.Is(err, impl.ErrEmptyResult) {
		t.Fatalf("replayed assertion error = %v, want ErrEmptyResult", err)
	}
	stats := b.Stats()
	if stats.Redeemed != 1 || stats.Rejected != 2 {
		t.Fatalf("stats = %+v, want one redeemed and two rejected", stats)
	}
}

func TestRevokeAfterIssueBlocksRedemption(t *testing.T) {
	b := newFedcmBroker(t, 4)
	assertion := fedcmAssertion(t, b)
	if err := b.RevokeAccount("issuer-1", "acct-1"); err != nil {
		t.Fatalf("RevokeAccount failed: %v", err)
	}
	if _, err := b.RedeemAssertion(assertion, fedcmOrigin); !errors.Is(err, impl.ErrEmptyResult) {
		t.Fatalf("redeem after revoke error = %v, want ErrEmptyResult", err)
	}
	if stats := b.Stats(); stats.Redeemed != 0 || stats.Rejected != 1 {
		t.Fatalf("stats = %+v, want zero redeemed and one rejected", stats)
	}
}

func TestAssertionExpires(t *testing.T) {
	b := newFedcmBroker(t, 4)
	assertion := fedcmAssertion(t, b)
	if !assertion.ExpiresAt.Equal(fedcmNow.Add(5 * time.Minute)) {
		t.Fatalf("expiry = %v, want %v", assertion.ExpiresAt, fedcmNow.Add(5*time.Minute))
	}
	b.SetNow(fedcmNow.Add(6 * time.Minute))
	if _, err := b.RedeemAssertion(assertion, fedcmOrigin); !errors.Is(err, impl.ErrEmptyResult) {
		t.Fatalf("expired assertion error = %v, want ErrEmptyResult", err)
	}
}

func TestSnapshotRestorePreservesState(t *testing.T) {
	b := newFedcmBroker(t, 4)
	first := fedcmAssertion(t, b)
	if _, err := b.RedeemAssertion(first, fedcmOrigin); err != nil {
		t.Fatalf("first redemption failed: %v", err)
	}
	secondSelection := fedcmBegin(t, b)
	second := fedcmIssue(t, b, fedcmSelect(t, b, secondSelection.SelectionID, "acct-1"))
	if err := b.RevokeAccount("issuer-1", "acct-1"); err != nil {
		t.Fatalf("RevokeAccount failed: %v", err)
	}
	pending := fedcmBegin(t, b)
	before := b.Stats()
	data, err := b.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewFedcmAssertionBroker(impl.FedcmConfig{MaxPendingSelections: 9, AssertionTTL: 9 * time.Minute})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != b.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), b.Config())
	}
	if after := restored.Stats(); after != before {
		t.Fatalf("restored stats = %+v, want %+v", after, before)
	}
	if _, err := restored.RedeemAssertion(first, fedcmOrigin); !errors.Is(err, impl.ErrEmptyResult) {
		t.Fatalf("redeemed assertion after restore error = %v, want ErrEmptyResult", err)
	}
	if _, err := restored.RedeemAssertion(second, fedcmOrigin); !errors.Is(err, impl.ErrEmptyResult) {
		t.Fatalf("revoked account after restore error = %v, want ErrEmptyResult", err)
	}
	if _, err := restored.SelectAccount(pending.SelectionID, "acct-1"); !errors.Is(err, impl.ErrEmptyResult) {
		t.Fatalf("revoked selection after restore error = %v, want ErrEmptyResult", err)
	}
	if err := restored.RegisterOrigin(fedcmOrigin, "issuer-1"); !errors.Is(err, impl.ErrOriginExists) {
		t.Fatalf("origin after restore error = %v, want ErrOriginExists", err)
	}
	const secondOrigin = "https://second.example.test"
	if err := restored.RegisterIssuer("issuer-2", []byte("issuer-key-two")); err != nil {
		t.Fatalf("new issuer after restore failed: %v", err)
	}
	if err := restored.RegisterOrigin(secondOrigin, "issuer-2"); err != nil {
		t.Fatalf("new origin after restore failed: %v", err)
	}
	if err := restored.RegisterAccount("issuer-2", "acct-2"); err != nil {
		t.Fatalf("new account after restore failed: %v", err)
	}
	fresh, err := restored.BeginSelection(secondOrigin, fedcmMetadata())
	if err != nil {
		t.Fatalf("BeginSelection after restore failed: %v", err)
	}
	freshReq, err := restored.SelectAccount(fresh.SelectionID, "acct-2")
	if err != nil {
		t.Fatalf("SelectAccount after restore failed: %v", err)
	}
	freshAssertion, err := restored.IssueAssertion(freshReq)
	if err != nil {
		t.Fatalf("IssueAssertion after restore failed: %v", err)
	}
	if _, err := restored.RedeemAssertion(freshAssertion, secondOrigin); err != nil {
		t.Fatalf("fresh redemption after restore failed: %v", err)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	b := newFedcmBroker(t, 4)
	assertion := fedcmAssertion(t, b)
	if err := b.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil snapshot error = %v, want ErrBadSnapshot", err)
	}
	if err := b.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("garbage snapshot error = %v, want ErrBadSnapshot", err)
	}
	if _, err := b.RedeemAssertion(assertion, fedcmOrigin); err != nil {
		t.Fatalf("redemption after failed restore failed: %v", err)
	}
}

func TestConcurrentRedeemCreatesOneSession(t *testing.T) {
	b := newFedcmBroker(t, 4)
	assertion := fedcmAssertion(t, b)

	const workers = 16
	var wg sync.WaitGroup
	sessions := make(chan impl.BrokerSession, workers)
	results := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			session, err := b.RedeemAssertion(assertion, fedcmOrigin)
			sessions <- session
			results <- err
		}()
	}
	wg.Wait()
	close(sessions)
	close(results)
	success := 0
	rejected := 0
	for err := range results {
		switch {
		case err == nil:
			success++
		case errors.Is(err, impl.ErrEmptyResult):
			rejected++
		default:
			t.Fatalf("unexpected concurrent error = %v", err)
		}
	}
	if success != 1 || rejected != workers-1 {
		t.Fatalf("success/rejected = %d/%d, want 1/%d", success, rejected, workers-1)
	}
	created := 0
	for session := range sessions {
		if session.SessionID != "" {
			created++
		}
	}
	if created != 1 {
		t.Fatalf("created sessions = %d, want 1", created)
	}
	stats := b.Stats()
	if stats.Redeemed != 1 || stats.Rejected != workers-1 {
		t.Fatalf("stats = %+v, want one redeemed and %d rejected", stats, workers-1)
	}
}
