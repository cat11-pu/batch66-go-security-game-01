package task

import (
	"bytes"
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch66-go-safety-auth-04"
)

var passportNow = time.Date(2026, 10, 6, 12, 0, 0, 0, time.UTC)

func passportCert(subject, issuer, purpose string, notBefore, notAfter time.Time) impl.ChainCert {
	return impl.ChainCert{
		Subject:   subject,
		Issuer:    issuer,
		Purpose:   purpose,
		NotBefore: notBefore,
		NotAfter:  notAfter,
	}
}

func passportRoot() impl.ChainCert {
	return passportCert("root.example.test", "root.example.test", impl.CertPurposeCaller, passportNow.Add(-24*time.Hour), passportNow.Add(24*time.Hour))
}

func passportChain(leafSubject string) []impl.ChainCert {
	root := passportRoot()
	leaf := passportCert(leafSubject, root.Subject, impl.CertPurposeCaller, passportNow.Add(-time.Hour), passportNow.Add(time.Hour))
	return []impl.ChainCert{leaf, root}
}

func newPassport(t *testing.T) *impl.CallerAttestationPassport {
	t.Helper()
	p := impl.NewCallerAttestationPassport(impl.CallerConfig{
		ClockSkew:      time.Minute,
		MaxChainLength: 4,
		MaxDiversions:  2,
	})
	p.SetNow(passportNow)
	root := passportRoot()
	if err := p.RegisterTrustAnchor("anchor-1", root); err != nil {
		t.Fatalf("RegisterTrustAnchor failed: %v", err)
	}
	if err := p.RegisterIssuer("alice@example.test", []byte("issuer-key-alice")); err != nil {
		t.Fatalf("RegisterIssuer failed: %v", err)
	}
	if err := p.RegisterNumberScope("alice@example.test", []string{"+15550001", "+15550002"}); err != nil {
		t.Fatalf("RegisterNumberScope failed: %v", err)
	}
	if err := p.RegisterDiversionParty("transit-a.example", []byte("party-key-a")); err != nil {
		t.Fatalf("RegisterDiversionParty failed: %v", err)
	}
	return p
}

func passportIssueRequest() impl.IssueRequest {
	return impl.IssueRequest{
		Subject:   "alice@example.test",
		Caller:    "+15550001",
		Callee:    "+15559999",
		Level:     impl.LevelPartial,
		IssuedAt:  passportNow.Add(-time.Minute),
		ExpiresAt: passportNow.Add(time.Hour),
	}
}

func mustIssuePassport(t *testing.T, p *impl.CallerAttestationPassport, req impl.IssueRequest, chain []impl.ChainCert) impl.CallerToken {
	t.Helper()
	token, err := p.Issue(req, chain)
	if err != nil {
		t.Fatalf("Issue failed: %v", err)
	}
	return token
}

func TestRegistrationValidatesInputs(t *testing.T) {
	p := impl.NewCallerAttestationPassport(impl.CallerConfig{ClockSkew: time.Minute, MaxChainLength: 4, MaxDiversions: 2})
	p.SetNow(passportNow)
	root := passportRoot()
	if err := p.RegisterTrustAnchor(" ", root); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank anchor id error = %v, want ErrInvalidRequest", err)
	}
	if err := p.RegisterTrustAnchor("anchor-1", impl.ChainCert{}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank anchor subject error = %v, want ErrInvalidRequest", err)
	}
	if err := p.RegisterTrustAnchor("anchor-1", root); err != nil {
		t.Fatalf("first RegisterTrustAnchor failed: %v", err)
	}
	if err := p.RegisterTrustAnchor("anchor-1", root); !errors.Is(err, impl.ErrAnchorExists) {
		t.Fatalf("duplicate anchor error = %v, want ErrAnchorExists", err)
	}
	if err := p.RegisterIssuer(" ", []byte("key")); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank issuer error = %v, want ErrInvalidRequest", err)
	}
	if err := p.RegisterIssuer("alice@example.test", nil); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty issuer key error = %v, want ErrInvalidRequest", err)
	}
	if err := p.RegisterIssuer("alice@example.test", []byte("key")); err != nil {
		t.Fatalf("first RegisterIssuer failed: %v", err)
	}
	if err := p.RegisterIssuer("alice@example.test", []byte("other")); !errors.Is(err, impl.ErrIssuerExists) {
		t.Fatalf("duplicate issuer error = %v, want ErrIssuerExists", err)
	}
	if err := p.RegisterDiversionParty(" ", []byte("key")); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank party error = %v, want ErrInvalidRequest", err)
	}
	if err := p.RegisterDiversionParty("transit-a.example", nil); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty party key error = %v, want ErrInvalidRequest", err)
	}
	if err := p.RegisterDiversionParty("transit-a.example", []byte("key")); err != nil {
		t.Fatalf("first RegisterDiversionParty failed: %v", err)
	}
	if err := p.RegisterDiversionParty("transit-a.example", []byte("other")); !errors.Is(err, impl.ErrPartyExists) {
		t.Fatalf("duplicate party error = %v, want ErrPartyExists", err)
	}
	if err := p.RegisterNumberScope(" ", []string{"+15550001"}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank scope subject error = %v, want ErrInvalidRequest", err)
	}
	if err := p.RegisterNumberScope("alice@example.test", nil); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty scope error = %v, want ErrInvalidRequest", err)
	}
	if err := p.RegisterNumberScope("alice@example.test", []string{"+15550001"}); err != nil {
		t.Fatalf("RegisterNumberScope failed: %v", err)
	}
}

func TestIssueSignsToken(t *testing.T) {
	p := newPassport(t)
	req := passportIssueRequest()
	chain := passportChain(req.Subject)
	token := mustIssuePassport(t, p, req, chain)
	if token.TokenID == "" || token.Subject != req.Subject || token.Caller != req.Caller || token.Callee != req.Callee {
		t.Fatalf("token = %+v, want the requested identities", token)
	}
	if token.Level != impl.LevelPartial || !token.IssuedAt.Equal(req.IssuedAt) || !token.ExpiresAt.Equal(req.ExpiresAt) {
		t.Fatalf("token claims = %+v, want the requested claims", token)
	}
	if len(token.Signature) != 32 || len(token.ChainDigest) != 32 {
		t.Fatalf("signature length = %d, chain digest length = %d, want 32/32", len(token.Signature), len(token.ChainDigest))
	}
	if len(token.Diversions) != 0 {
		t.Fatalf("fresh token diversions = %d, want 0", len(token.Diversions))
	}
	second := mustIssuePassport(t, p, req, chain)
	if second.TokenID == token.TokenID {
		t.Fatalf("two issues reused token id %q", token.TokenID)
	}
	stats := p.Stats()
	if stats.Anchors != 1 || stats.Issuers != 1 || stats.Parties != 1 || stats.Scopes != 1 || stats.Issued != 2 {
		t.Fatalf("stats = %+v, want one registry entry of each kind and two issues", stats)
	}
}

func TestIssueRejectsUnknownIssuer(t *testing.T) {
	p := newPassport(t)
	req := passportIssueRequest()
	req.Subject = "bob@example.test"
	if _, err := p.Issue(req, passportChain("bob@example.test")); !errors.Is(err, impl.ErrIssuerNotFound) {
		t.Fatalf("unknown issuer error = %v, want ErrIssuerNotFound", err)
	}
	if stats := p.Stats(); stats.Issued != 0 {
		t.Fatalf("issued count = %d, want 0", stats.Issued)
	}
}

func TestIssueRejectsInvalidChain(t *testing.T) {
	p := newPassport(t)
	req := passportIssueRequest()
	cases := []struct {
		name  string
		chain []impl.ChainCert
	}{
		{name: "leaf subject mismatch", chain: passportChain("bob@example.test")},
		{name: "nil chain", chain: nil},
	}
	wrongPurpose := passportChain(req.Subject)
	wrongPurpose[0].Purpose = "server-auth"
	cases = append(cases, struct {
		name  string
		chain []impl.ChainCert
	}{name: "wrong purpose", chain: wrongPurpose})
	expired := passportChain(req.Subject)
	expired[0].NotBefore = passportNow.Add(-3 * time.Hour)
	expired[0].NotAfter = passportNow.Add(-2 * time.Hour)
	cases = append(cases, struct {
		name  string
		chain []impl.ChainCert
	}{name: "expired leaf", chain: expired})
	broken := passportChain(req.Subject)
	broken[0].Issuer = "unlinked-root.example.test"
	cases = append(cases, struct {
		name  string
		chain []impl.ChainCert
	}{name: "broken issuer link", chain: broken})
	rogueRoot := passportCert("rogue-root.example.test", "rogue-root.example.test", impl.CertPurposeCaller, passportNow.Add(-24*time.Hour), passportNow.Add(24*time.Hour))
	rogueLeaf := passportCert(req.Subject, rogueRoot.Subject, impl.CertPurposeCaller, passportNow.Add(-time.Hour), passportNow.Add(time.Hour))
	cases = append(cases, struct {
		name  string
		chain []impl.ChainCert
	}{name: "unregistered root", chain: []impl.ChainCert{rogueLeaf, rogueRoot}})
	for _, tc := range cases {
		if _, err := p.Issue(req, tc.chain); !errors.Is(err, impl.ErrUntrusted) {
			t.Fatalf("%s error = %v, want ErrUntrusted", tc.name, err)
		}
	}
}

func TestVerifyTrustsValidToken(t *testing.T) {
	p := newPassport(t)
	req := passportIssueRequest()
	chain := passportChain(req.Subject)
	token := mustIssuePassport(t, p, req, chain)
	verdict, err := p.Verify(token, chain)
	if err != nil {
		t.Fatalf("Verify failed: %v", err)
	}
	if !verdict.Trusted || verdict.Subject != req.Subject || verdict.Caller != req.Caller || verdict.Callee != req.Callee {
		t.Fatalf("verdict = %+v, want the token claims", verdict)
	}
	if verdict.Level != impl.LevelPartial || verdict.Diversions != 0 {
		t.Fatalf("verdict level/diversions = %v/%d, want partial/0", verdict.Level, verdict.Diversions)
	}
	if stats := p.Stats(); stats.Trusted != 1 || stats.Rejected != 0 {
		t.Fatalf("stats = %+v, want one trusted token", stats)
	}
}

func TestVerifyRejectsTamperedFields(t *testing.T) {
	p := newPassport(t)
	req := passportIssueRequest()
	chain := passportChain(req.Subject)
	token := mustIssuePassport(t, p, req, chain)
	mutations := []func(t *impl.CallerToken){
		func(t *impl.CallerToken) { t.Caller = "+15557777" },
		func(t *impl.CallerToken) { t.Callee = "+15558888" },
		func(t *impl.CallerToken) { t.Level = impl.LevelFull },
		func(t *impl.CallerToken) { t.ExpiresAt = t.ExpiresAt.Add(time.Hour) },
		func(t *impl.CallerToken) { t.ChainDigest = bytes.Repeat([]byte{0x00}, len(t.ChainDigest)) },
	}
	for i, mutate := range mutations {
		tampered := token
		mutate(&tampered)
		if _, err := p.Verify(tampered, chain); !errors.Is(err, impl.ErrUntrusted) {
			t.Fatalf("mutation %d error = %v, want ErrUntrusted", i, err)
		}
	}
	if _, err := p.Verify(token, chain); err != nil {
		t.Fatalf("original token failed after mutations: %v", err)
	}
	stats := p.Stats()
	if stats.Trusted != 1 || stats.Rejected != len(mutations) {
		t.Fatalf("stats = %+v, want one trusted and %d rejected", stats, len(mutations))
	}
}

func TestVerifyRejectsExpiredToken(t *testing.T) {
	p := newPassport(t)
	root := passportRoot()
	leaf := passportCert("alice@example.test", root.Subject, impl.CertPurposeCaller, passportNow.Add(-3*time.Hour), passportNow.Add(time.Hour))
	chain := []impl.ChainCert{leaf, root}
	req := passportIssueRequest()
	req.IssuedAt = passportNow.Add(-2 * time.Hour)
	req.ExpiresAt = passportNow.Add(-time.Hour)
	token := mustIssuePassport(t, p, req, chain)
	if _, err := p.Verify(token, chain); !errors.Is(err, impl.ErrUntrusted) {
		t.Fatalf("expired token error = %v, want ErrUntrusted", err)
	}
	bad := passportIssueRequest()
	bad.ExpiresAt = bad.IssuedAt
	if _, err := p.Issue(bad, passportChain(bad.Subject)); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("non-positive validity error = %v, want ErrInvalidRequest", err)
	}
}

func TestVerifyRejectsOutOfScopeNumber(t *testing.T) {
	p := newPassport(t)
	req := passportIssueRequest()
	req.Caller = "+15559999"
	chain := passportChain(req.Subject)
	token := mustIssuePassport(t, p, req, chain)
	if _, err := p.Verify(token, chain); !errors.Is(err, impl.ErrUntrusted) {
		t.Fatalf("out of scope number error = %v, want ErrUntrusted", err)
	}
	if err := p.RegisterNumberScope(req.Subject, []string{"+15559999"}); err != nil {
		t.Fatalf("RegisterNumberScope update failed: %v", err)
	}
	verdict, err := p.Verify(token, chain)
	if err != nil || !verdict.Trusted {
		t.Fatalf("verdict after scope update = %+v/%v, want trusted", verdict, err)
	}
}

func TestVerifyRejectsMismatchedChain(t *testing.T) {
	p := newPassport(t)
	req := passportIssueRequest()
	chain := passportChain(req.Subject)
	token := mustIssuePassport(t, p, req, chain)
	altered := passportChain(req.Subject)
	altered[0].NotBefore = passportNow.Add(-2 * time.Hour)
	if _, err := p.Verify(token, altered); !errors.Is(err, impl.ErrUntrusted) {
		t.Fatalf("altered chain error = %v, want ErrUntrusted", err)
	}
	if _, err := p.Verify(token, nil); !errors.Is(err, impl.ErrUntrusted) {
		t.Fatalf("nil chain error = %v, want ErrUntrusted", err)
	}
	if _, err := p.Verify(token, passportChain("bob@example.test")); !errors.Is(err, impl.ErrUntrusted) {
		t.Fatalf("foreign leaf error = %v, want ErrUntrusted", err)
	}
	if _, err := p.Verify(token, chain); err != nil {
		t.Fatalf("original chain failed: %v", err)
	}
}

func TestAppendDiversionPreservesLevel(t *testing.T) {
	p := newPassport(t)
	req := passportIssueRequest()
	chain := passportChain(req.Subject)
	token := mustIssuePassport(t, p, req, chain)
	coreSignature := append([]byte(nil), token.Signature...)
	extended, err := p.AppendDiversion(token, "transit-a.example", impl.LevelPartial)
	if err != nil {
		t.Fatalf("AppendDiversion failed: %v", err)
	}
	if len(extended.Diversions) != 1 {
		t.Fatalf("diversion count = %d, want 1", len(extended.Diversions))
	}
	diversion := extended.Diversions[0]
	if diversion.Entity != "transit-a.example" || diversion.Level != impl.LevelPartial {
		t.Fatalf("diversion = %+v, want the appended party and level", diversion)
	}
	if !diversion.DeclaredAt.Equal(passportNow) || len(diversion.Signature) != 32 {
		t.Fatalf("diversion time/signature = %v/%d", diversion.DeclaredAt, len(diversion.Signature))
	}
	if !bytes.Equal(extended.Signature, coreSignature) || extended.Level != impl.LevelPartial {
		t.Fatal("appending a diversion changed the core signature or level")
	}
	if len(token.Diversions) != 0 {
		t.Fatal("AppendDiversion mutated the input token")
	}
	verdict, err := p.Verify(extended, chain)
	if err != nil {
		t.Fatalf("Verify failed: %v", err)
	}
	if !verdict.Trusted || verdict.Diversions != 1 || verdict.Level != impl.LevelPartial {
		t.Fatalf("verdict = %+v, want one diversion at partial level", verdict)
	}
}

func TestAppendDiversionRejectsLevelEscalation(t *testing.T) {
	p := newPassport(t)
	req := passportIssueRequest()
	chain := passportChain(req.Subject)
	token := mustIssuePassport(t, p, req, chain)
	if _, err := p.AppendDiversion(token, "transit-a.example", impl.LevelFull); !errors.Is(err, impl.ErrLevelEscalation) {
		t.Fatalf("level escalation error = %v, want ErrLevelEscalation", err)
	}
	if _, err := p.AppendDiversion(token, "transit-a.example", impl.LevelUnknown); !errors.Is(err, impl.ErrLevelEscalation) {
		t.Fatalf("unknown level error = %v, want ErrLevelEscalation", err)
	}
	fullReq := passportIssueRequest()
	fullReq.Level = impl.LevelFull
	full := mustIssuePassport(t, p, fullReq, chain)
	first, err := p.AppendDiversion(full, "transit-a.example", impl.LevelPartial)
	if err != nil {
		t.Fatalf("partial diversion on full token failed: %v", err)
	}
	second, err := p.AppendDiversion(first, "transit-a.example", impl.LevelFull)
	if err != nil {
		t.Fatalf("full diversion on full token failed: %v", err)
	}
	verdict, err := p.Verify(second, chain)
	if err != nil || !verdict.Trusted || verdict.Level != impl.LevelFull || verdict.Diversions != 2 {
		t.Fatalf("verdict = %+v/%v, want two diversions at full level", verdict, err)
	}
}

func TestAppendDiversionRejectsUnregisteredAndLimit(t *testing.T) {
	p := newPassport(t)
	req := passportIssueRequest()
	chain := passportChain(req.Subject)
	token := mustIssuePassport(t, p, req, chain)
	if _, err := p.AppendDiversion(token, "rogue.example.test", impl.LevelPartial); !errors.Is(err, impl.ErrUntrusted) {
		t.Fatalf("unregistered party error = %v, want ErrUntrusted", err)
	}
	first, err := p.AppendDiversion(token, "transit-a.example", impl.LevelPartial)
	if err != nil {
		t.Fatalf("first diversion failed: %v", err)
	}
	second, err := p.AppendDiversion(first, "transit-a.example", impl.LevelPartial)
	if err != nil {
		t.Fatalf("second diversion failed: %v", err)
	}
	if _, err := p.AppendDiversion(second, "transit-a.example", impl.LevelPartial); !errors.Is(err, impl.ErrDiversionLimit) {
		t.Fatalf("diversion limit error = %v, want ErrDiversionLimit", err)
	}
	broken := token
	broken.Signature = append([]byte(nil), token.Signature...)
	broken.Signature[0] ^= 0xff
	if _, err := p.AppendDiversion(broken, "transit-a.example", impl.LevelPartial); !errors.Is(err, impl.ErrUntrusted) {
		t.Fatalf("tampered core signature error = %v, want ErrUntrusted", err)
	}
	if verdict, err := p.Verify(second, chain); err != nil || !verdict.Trusted || verdict.Diversions != 2 {
		t.Fatalf("two-diversion verdict = %+v/%v, want trusted", verdict, err)
	}
}

func TestVerifyRejectsTamperedDiversion(t *testing.T) {
	p := newPassport(t)
	req := passportIssueRequest()
	chain := passportChain(req.Subject)
	token := mustIssuePassport(t, p, req, chain)
	extended, err := p.AppendDiversion(token, "transit-a.example", impl.LevelPartial)
	if err != nil {
		t.Fatalf("AppendDiversion failed: %v", err)
	}
	levelTampered := extended
	levelTampered.Diversions = append([]impl.Diversion(nil), extended.Diversions...)
	levelTampered.Diversions[0].Level = impl.LevelFull
	if _, err := p.Verify(levelTampered, chain); !errors.Is(err, impl.ErrUntrusted) {
		t.Fatalf("tampered diversion level error = %v, want ErrUntrusted", err)
	}
	entityTampered := extended
	entityTampered.Diversions = append([]impl.Diversion(nil), extended.Diversions...)
	entityTampered.Diversions[0].Entity = "evil.example.test"
	if _, err := p.Verify(entityTampered, chain); !errors.Is(err, impl.ErrUntrusted) {
		t.Fatalf("tampered diversion entity error = %v, want ErrUntrusted", err)
	}
	forged := extended
	forged.Diversions = append(append([]impl.Diversion(nil), extended.Diversions...), impl.Diversion{
		Entity:     "rogue.example.test",
		Level:      impl.LevelPartial,
		DeclaredAt: passportNow,
		Signature:  bytes.Repeat([]byte{0x01}, 32),
	})
	if _, err := p.Verify(forged, chain); !errors.Is(err, impl.ErrUntrusted) {
		t.Fatalf("unregistered diversion error = %v, want ErrUntrusted", err)
	}
	if verdict, err := p.Verify(extended, chain); err != nil || !verdict.Trusted {
		t.Fatalf("original extended token = %+v/%v, want trusted", verdict, err)
	}
}

func TestSnapshotRestorePreservesTrustMaterial(t *testing.T) {
	p := newPassport(t)
	req := passportIssueRequest()
	chain := passportChain(req.Subject)
	token := mustIssuePassport(t, p, req, chain)
	extended, err := p.AppendDiversion(token, "transit-a.example", impl.LevelPartial)
	if err != nil {
		t.Fatalf("AppendDiversion failed: %v", err)
	}
	before := p.Stats()
	data, err := p.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewCallerAttestationPassport(impl.CallerConfig{ClockSkew: 9 * time.Second, MaxChainLength: 9, MaxDiversions: 9})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != p.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), p.Config())
	}
	if after := restored.Stats(); after != before {
		t.Fatalf("restored stats = %+v, want %+v", after, before)
	}
	if verdict, err := restored.Verify(extended, chain); err != nil || !verdict.Trusted || verdict.Diversions != 1 {
		t.Fatalf("verify after restore = %+v/%v, want trusted", verdict, err)
	}
	if err := restored.RegisterTrustAnchor("anchor-1", passportRoot()); !errors.Is(err, impl.ErrAnchorExists) {
		t.Fatalf("anchor after restore error = %v, want ErrAnchorExists", err)
	}
	if err := restored.RegisterIssuer(req.Subject, []byte("again")); !errors.Is(err, impl.ErrIssuerExists) {
		t.Fatalf("issuer after restore error = %v, want ErrIssuerExists", err)
	}
	if _, err := restored.Issue(passportIssueRequest(), chain); err != nil {
		t.Fatalf("Issue after restore failed: %v", err)
	}
	if err := restored.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil snapshot error = %v, want ErrBadSnapshot", err)
	}
	if verdict, err := restored.Verify(extended, chain); err != nil || !verdict.Trusted {
		t.Fatalf("verify after failed restore = %+v/%v, want trusted", verdict, err)
	}
}

func TestConcurrentVerifyIsDeterministic(t *testing.T) {
	p := newPassport(t)
	req := passportIssueRequest()
	chain := passportChain(req.Subject)
	token := mustIssuePassport(t, p, req, chain)

	const workers = 16
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	verdicts := make(chan impl.CallerVerdict, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			verdict, err := p.Verify(token, chain)
			errs <- err
			verdicts <- verdict
		}()
	}
	wg.Wait()
	close(errs)
	close(verdicts)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent Verify error = %v, want nil", err)
		}
	}
	for verdict := range verdicts {
		if !verdict.Trusted || verdict.Caller != req.Caller || verdict.Callee != req.Callee || verdict.Level != impl.LevelPartial {
			t.Fatalf("concurrent verdict = %+v, want the token claims", verdict)
		}
	}
	stats := p.Stats()
	if stats.Trusted != workers || stats.Rejected != 0 {
		t.Fatalf("stats = %+v, want %d trusted", stats, workers)
	}
}
