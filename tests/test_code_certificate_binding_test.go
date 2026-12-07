package task

import (
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	impl "gsb/batch66-go-safety-auth-13"
)

var bindNow = time.Date(2026, 10, 9, 11, 0, 0, 0, time.UTC)

var (
	thumbA = strings.Repeat("a", 64)
	thumbB = strings.Repeat("b", 64)
)

func newBindings(maxPending int) *impl.CodeCertificateBinding {
	b := impl.NewCodeCertificateBinding(impl.BindingConfig{MaxPendingPerClient: maxPending})
	b.SetNow(bindNow)
	return b
}

func trustIssuer(t *testing.T, b *impl.CodeCertificateBinding, issuer string) {
	t.Helper()
	if err := b.TrustIssuer(issuer); err != nil {
		t.Fatalf("TrustIssuer(%q) failed: %v", issuer, err)
	}
}

func registerCode(t *testing.T, b *impl.CodeCertificateBinding, client, thumbprint, endpoint string, scopes []string) impl.AuthorizationCode {
	t.Helper()
	code, err := b.RegisterRequest(impl.AuthorizationRequest{
		ClientID:              client,
		CertificateThumbprint: thumbprint,
		Endpoint:              endpoint,
		Scopes:                scopes,
	})
	if err != nil {
		t.Fatalf("RegisterRequest(%q) failed: %v", client, err)
	}
	return code
}

func certFor(thumbprint, issuer string) impl.CertInfo {
	return impl.CertInfo{
		Thumbprint: thumbprint,
		Issuer:     issuer,
		Chain:      []string{issuer, "root-ca"},
	}
}

func TestRegisterRequestIssuesBoundCode(t *testing.T) {
	b := newBindings(8)
	code := registerCode(t, b, "client-1", thumbA, "https://auth.example/token", []string{"read", "write"})
	if code.Code == "" || code.ClientID != "client-1" || code.Thumbprint != thumbA {
		t.Fatalf("issued code = %+v, want a code bound to client-1 and thumbprint A", code)
	}
	if code.Endpoint != "https://auth.example/token" || len(code.Scopes) != 2 {
		t.Fatalf("issued binding = %+v, want the requested endpoint and scopes", code)
	}
	if !code.IssuedAt.Equal(bindNow) {
		t.Fatalf("code issued at = %v, want %v", code.IssuedAt, bindNow)
	}
	stored, ok := b.Lookup(code.Code)
	if !ok || stored.Thumbprint != thumbA || stored.ClientID != "client-1" {
		t.Fatalf("Lookup = %+v/%v, want the pending binding", stored, ok)
	}
	stats := b.Stats()
	if stats.Clients != 1 || stats.PendingCodes != 1 || stats.Issued != 1 || stats.Redeemed != 0 {
		t.Fatalf("stats = %+v, want one client and one pending code", stats)
	}
}

func TestRegisterRequestValidatesFields(t *testing.T) {
	b := newBindings(8)
	cases := []impl.AuthorizationRequest{
		{ClientID: "", CertificateThumbprint: thumbA, Endpoint: "https://auth.example/token"},
		{ClientID: "client-1", CertificateThumbprint: "", Endpoint: "https://auth.example/token"},
		{ClientID: "client-1", CertificateThumbprint: thumbA, Endpoint: ""},
		{ClientID: "client-1", CertificateThumbprint: "abc", Endpoint: "https://auth.example/token"},
		{ClientID: "client-1", CertificateThumbprint: strings.Repeat("z", 64), Endpoint: "https://auth.example/token"},
	}
	for _, req := range cases {
		if _, err := b.RegisterRequest(req); !errors.Is(err, impl.ErrInvalidBindingRequest) {
			t.Fatalf("RegisterRequest(%+v) error = %v, want ErrInvalidBindingRequest", req, err)
		}
	}
	if stats := b.Stats(); stats.PendingCodes != 0 || stats.Issued != 0 {
		t.Fatalf("stats after rejected requests = %+v, want no codes", stats)
	}
}

func TestRegisterRequestHonorsPendingBudget(t *testing.T) {
	b := newBindings(2)
	first := registerCode(t, b, "client-1", thumbA, "https://auth.example/token", nil)
	second := registerCode(t, b, "client-1", thumbA, "https://auth.example/token", nil)
	if first.Code == second.Code {
		t.Fatalf("two registrations produced the same code %q", first.Code)
	}
	if _, err := b.RegisterRequest(impl.AuthorizationRequest{ClientID: "client-1", CertificateThumbprint: thumbA, Endpoint: "https://auth.example/token"}); !errors.Is(err, impl.ErrCodeBudget) {
		t.Fatalf("third registration error = %v, want ErrCodeBudget", err)
	}
	if stats := b.Stats(); stats.PendingCodes != 2 || stats.Issued != 2 {
		t.Fatalf("stats at budget = %+v, want two pending codes", stats)
	}
}

func TestRedeemWithMatchingCertificateIssuesToken(t *testing.T) {
	b := newBindings(8)
	trustIssuer(t, b, "issuer-a")
	code := registerCode(t, b, "client-1", thumbA, "https://auth.example/token", []string{"read", "write"})
	grant, err := b.Redeem(code.Code, certFor(thumbA, "issuer-a"), "https://auth.example/token")
	if err != nil {
		t.Fatalf("Redeem failed: %v", err)
	}
	if grant.AccessToken == "" || grant.ClientID != "client-1" || grant.Endpoint != "https://auth.example/token" {
		t.Fatalf("grant = %+v, want a token for client-1 at the bound endpoint", grant)
	}
	if len(grant.Scopes) != 2 || grant.Scopes[0] != "read" || grant.Scopes[1] != "write" {
		t.Fatalf("grant scopes = %+v, want read and write", grant.Scopes)
	}
	if !grant.IssuedAt.Equal(bindNow) {
		t.Fatalf("grant issued at = %v, want %v", grant.IssuedAt, bindNow)
	}
	if _, ok := b.Lookup(code.Code); ok {
		t.Fatal("redeemed code is still pending")
	}
	stats := b.Stats()
	if stats.PendingCodes != 0 || stats.Redeemed != 1 || stats.Clients != 1 {
		t.Fatalf("stats after redemption = %+v, want zero pending and one redeemed", stats)
	}
}

func TestRedeemDifferentThumbprintRejected(t *testing.T) {
	b := newBindings(8)
	trustIssuer(t, b, "issuer-a")
	code := registerCode(t, b, "client-1", thumbA, "https://auth.example/token", nil)
	if _, err := b.Redeem(code.Code, certFor(thumbB, "issuer-a"), "https://auth.example/token"); !errors.Is(err, impl.ErrThumbprintMismatch) {
		t.Fatalf("different thumbprint error = %v, want ErrThumbprintMismatch", err)
	}
	if _, ok := b.Lookup(code.Code); !ok {
		t.Fatal("thumbprint mismatch consumed the pending code")
	}
	if stats := b.Stats(); stats.PendingCodes != 1 || stats.Redeemed != 0 {
		t.Fatalf("stats after thumbprint mismatch = %+v, want the code still pending", stats)
	}
}

func TestRedeemUnknownCodeRejected(t *testing.T) {
	b := newBindings(8)
	trustIssuer(t, b, "issuer-a")
	if _, err := b.Redeem("code-ghost", certFor(thumbA, "issuer-a"), "https://auth.example/token"); !errors.Is(err, impl.ErrCodeUnknown) {
		t.Fatalf("unknown code error = %v, want ErrCodeUnknown", err)
	}
	if stats := b.Stats(); stats.Redeemed != 0 || stats.PendingCodes != 0 {
		t.Fatalf("stats after unknown code = %+v, want no change", stats)
	}
}

func TestRedeemWrongEndpointRejected(t *testing.T) {
	b := newBindings(8)
	trustIssuer(t, b, "issuer-a")
	code := registerCode(t, b, "client-1", thumbA, "https://auth.example/token", nil)
	if _, err := b.Redeem(code.Code, certFor(thumbA, "issuer-a"), "https://other.example/token"); !errors.Is(err, impl.ErrEndpointMismatch) {
		t.Fatalf("wrong endpoint error = %v, want ErrEndpointMismatch", err)
	}
	if _, ok := b.Lookup(code.Code); !ok {
		t.Fatal("endpoint mismatch consumed the pending code")
	}
}

func TestRedeemUntrustedIssuerRejected(t *testing.T) {
	b := newBindings(8)
	code := registerCode(t, b, "client-1", thumbA, "https://auth.example/token", nil)
	if _, err := b.Redeem(code.Code, certFor(thumbA, "issuer-a"), "https://auth.example/token"); !errors.Is(err, impl.ErrChainUntrusted) {
		t.Fatalf("untrusted issuer error = %v, want ErrChainUntrusted", err)
	}
	if _, ok := b.Lookup(code.Code); !ok {
		t.Fatal("untrusted issuer consumed the pending code")
	}
}

func TestRedeemReVerifiesTrustAtRedemption(t *testing.T) {
	b := newBindings(8)
	trustIssuer(t, b, "issuer-a")
	code := registerCode(t, b, "client-1", thumbA, "https://auth.example/token", nil)
	if err := b.RevokeIssuer("issuer-a"); err != nil {
		t.Fatalf("RevokeIssuer failed: %v", err)
	}
	if _, err := b.Redeem(code.Code, certFor(thumbA, "issuer-a"), "https://auth.example/token"); !errors.Is(err, impl.ErrChainUntrusted) {
		t.Fatalf("redeem after trust revocation error = %v, want ErrChainUntrusted", err)
	}
	if stats := b.Stats(); stats.TrustedIssuers != 0 || stats.PendingCodes != 1 || stats.Redeemed != 0 {
		t.Fatalf("stats after trust revocation = %+v, want no trusted issuer and the code pending", stats)
	}
}

func TestRedeemMalformedChainRejected(t *testing.T) {
	b := newBindings(8)
	trustIssuer(t, b, "issuer-a")
	code := registerCode(t, b, "client-1", thumbA, "https://auth.example/token", nil)
	empty := impl.CertInfo{Thumbprint: thumbA, Issuer: "issuer-a"}
	if _, err := b.Redeem(code.Code, empty, "https://auth.example/token"); !errors.Is(err, impl.ErrChainMalformed) {
		t.Fatalf("empty chain error = %v, want ErrChainMalformed", err)
	}
	detached := impl.CertInfo{Thumbprint: thumbA, Issuer: "issuer-a", Chain: []string{"issuer-b", "root-ca"}}
	if _, err := b.Redeem(code.Code, detached, "https://auth.example/token"); !errors.Is(err, impl.ErrChainMalformed) {
		t.Fatalf("chain not starting at issuer error = %v, want ErrChainMalformed", err)
	}
	if _, ok := b.Lookup(code.Code); !ok {
		t.Fatal("malformed chain consumed the pending code")
	}
}

func TestRevokeClientDeletesPendingCodes(t *testing.T) {
	b := newBindings(8)
	trustIssuer(t, b, "issuer-a")
	first := registerCode(t, b, "client-1", thumbA, "https://auth.example/token", nil)
	second := registerCode(t, b, "client-1", thumbA, "https://auth.example/token", nil)
	other := registerCode(t, b, "client-2", thumbA, "https://auth.example/token", nil)
	if removed := b.RevokeClient("client-1"); removed != 2 {
		t.Fatalf("RevokeClient removed %d codes, want 2", removed)
	}
	if _, ok := b.Lookup(first.Code); ok {
		t.Fatal("revoked code is still pending")
	}
	if _, ok := b.Lookup(second.Code); ok {
		t.Fatal("second revoked code is still pending")
	}
	if _, err := b.Redeem(first.Code, certFor(thumbA, "issuer-a"), "https://auth.example/token"); !errors.Is(err, impl.ErrCodeUnknown) {
		t.Fatalf("redeem of revoked code error = %v, want ErrCodeUnknown", err)
	}
	if _, err := b.Redeem(other.Code, certFor(thumbA, "issuer-a"), "https://auth.example/token"); err != nil {
		t.Fatalf("redeem of the other client's code failed: %v", err)
	}
	if stats := b.Stats(); stats.PendingCodes != 0 || stats.Revoked != 2 || stats.Redeemed != 1 {
		t.Fatalf("stats after revoke = %+v, want two revoked and one redeemed", stats)
	}
}

func TestSnapshotRestorePreservesBindings(t *testing.T) {
	b := newBindings(8)
	trustIssuer(t, b, "issuer-a")
	code := registerCode(t, b, "client-1", thumbA, "https://auth.example/token", []string{"read"})
	data, err := b.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newBindings(8)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	stored, ok := restored.Lookup(code.Code)
	if !ok || stored.Thumbprint != thumbA || stored.Endpoint != "https://auth.example/token" {
		t.Fatalf("restored binding = %+v/%v, want the pending code", stored, ok)
	}
	grant, err := restored.Redeem(code.Code, certFor(thumbA, "issuer-a"), "https://auth.example/token")
	if err != nil {
		t.Fatalf("redeem after restore failed: %v", err)
	}
	if grant.AccessToken == "" {
		t.Fatal("redeem after restore returned an empty token")
	}
	if _, ok := restored.Lookup(code.Code); ok {
		t.Fatal("redeemed code is still pending after restore")
	}
	if stats := restored.Stats(); stats.Redeemed != 1 || stats.PendingCodes != 0 || stats.TrustedIssuers != 1 {
		t.Fatalf("stats after restore = %+v, want one redeemed code and one trusted issuer", stats)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	b := newBindings(8)
	code := registerCode(t, b, "client-1", thumbA, "https://auth.example/token", nil)
	if err := b.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := b.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if _, ok := b.Lookup(code.Code); !ok {
		t.Fatal("bad restore removed the pending code")
	}
	if stats := b.Stats(); stats.PendingCodes != 1 || stats.Issued != 1 {
		t.Fatalf("stats after bad restore = %+v, want the code still pending", stats)
	}
}

func TestConfigAndClockStampCodes(t *testing.T) {
	b := impl.NewCodeCertificateBinding(impl.BindingConfig{MaxPendingPerClient: 4})
	if b.Config().MaxPendingPerClient != 4 {
		t.Fatalf("config = %+v, want the constructor bound", b.Config())
	}
	b.SetNow(bindNow)
	first := registerCode(t, b, "client-1", thumbA, "https://auth.example/token", nil)
	later := bindNow.Add(30 * time.Minute)
	b.SetNow(later)
	second := registerCode(t, b, "client-1", thumbA, "https://auth.example/token", nil)
	if !first.IssuedAt.Equal(bindNow) || !second.IssuedAt.Equal(later) {
		t.Fatalf("code timestamps = %v and %v, want %v and %v", first.IssuedAt, second.IssuedAt, bindNow, later)
	}
	if stats := b.Stats(); stats.PendingCodes != 2 || stats.Issued != 2 {
		t.Fatalf("stats = %+v, want two pending codes", stats)
	}
}

func TestConcurrentRedeemConsumesCodeOnce(t *testing.T) {
	b := newBindings(8)
	trustIssuer(t, b, "issuer-a")
	code := registerCode(t, b, "client-1", thumbA, "https://auth.example/token", nil)
	cert := certFor(thumbA, "issuer-a")
	const workers = 16
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	tokens := make(chan string, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			grant, err := b.Redeem(code.Code, cert, "https://auth.example/token")
			if err == nil {
				tokens <- grant.AccessToken
			}
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	close(tokens)
	okCount, failedCount := 0, 0
	for err := range errs {
		switch {
		case err == nil:
			okCount++
		case errors.Is(err, impl.ErrCodeConsumed), errors.Is(err, impl.ErrCodeUnknown):
			failedCount++
		default:
			t.Fatalf("concurrent redeem error = %v, want nil or a consumed/unknown code error", err)
		}
	}
	if okCount != 1 || failedCount != workers-1 {
		t.Fatalf("concurrent redeems = %d ok and %d rejected, want 1 and %d", okCount, failedCount, workers-1)
	}
	if len(tokens) != 1 {
		t.Fatalf("tokens issued = %d, want 1", len(tokens))
	}
	if stats := b.Stats(); stats.Redeemed != 1 || stats.PendingCodes != 0 {
		t.Fatalf("stats after concurrent redeems = %+v, want one redeemed code", stats)
	}
}
