package task

import (
	"errors"
	"strings"
	"sync"
	"testing"

	impl "gsb/batch66-go-safety-net-05"
)

const (
	scopeNow    = int64(5_000_000)
	scopePeer   = "peer-a"
	scopeSecret = "secret-a"
	scopeMethod = "GET"
)

func newProxyScope() *impl.ProxyCredentialScope {
	s := impl.NewProxyCredentialScope(impl.ScopeConfig{MaxHops: 4, ChallengeTTL: 30, GrantTTL: 300})
	s.SetNow(scopeNow)
	return s
}

func newProxyScopeWith(cfg impl.ScopeConfig) *impl.ProxyCredentialScope {
	s := impl.NewProxyCredentialScope(cfg)
	s.SetNow(scopeNow)
	return s
}

func mustProxyHop(t *testing.T, s *impl.ProxyCredentialScope, name string, kind impl.HopKind, realm string) {
	t.Helper()
	if err := s.RegisterHop(name, kind, realm); err != nil {
		t.Fatalf("RegisterHop(%q) failed: %v", name, err)
	}
}

func mustProxyCredential(t *testing.T, s *impl.ProxyCredentialScope, hop, peer, secret string) {
	t.Helper()
	if err := s.RegisterCredential(hop, peer, secret); err != nil {
		t.Fatalf("RegisterCredential(%q, %q) failed: %v", hop, peer, err)
	}
}

func mustProxyChallenge(t *testing.T, s *impl.ProxyCredentialScope, hop, method string) impl.Challenge {
	t.Helper()
	challenge, err := s.IssueChallenge(hop, method)
	if err != nil {
		t.Fatalf("IssueChallenge(%q, %q) failed: %v", hop, method, err)
	}
	return challenge
}

func TestRegisterHopValidatesOrderAndBudget(t *testing.T) {
	s := newProxyScope()
	if err := s.RegisterHop(" ", impl.HopProxy, "edge"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank hop error = %v, want ErrInvalidRequest", err)
	}
	if err := s.RegisterHop("edge", impl.HopKind("sidecar"), "edge"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("unknown kind error = %v, want ErrInvalidRequest", err)
	}
	if err := s.RegisterHop("edge", impl.HopProxy, " "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank realm error = %v, want ErrInvalidRequest", err)
	}
	mustProxyHop(t, s, "edge", impl.HopProxy, "edge-realm")
	mustProxyHop(t, s, "inner", impl.HopProxy, "inner-realm")
	if err := s.RegisterHop("edge", impl.HopProxy, "edge-realm"); !errors.Is(err, impl.ErrHopExists) {
		t.Fatalf("duplicate hop error = %v, want ErrHopExists", err)
	}
	if stats := s.Stats(); stats.Hops != 2 {
		t.Fatalf("hops = %d, want 2", stats.Hops)
	}
	mustProxyHop(t, s, "origin", impl.HopOrigin, "origin-realm")
	if err := s.RegisterHop("late", impl.HopProxy, "late-realm"); !errors.Is(err, impl.ErrHopOrder) {
		t.Fatalf("proxy after origin error = %v, want ErrHopOrder", err)
	}
	if err := s.RegisterHop("origin-2", impl.HopOrigin, "origin-realm"); !errors.Is(err, impl.ErrHopOrder) {
		t.Fatalf("second origin error = %v, want ErrHopOrder", err)
	}
	tight := newProxyScopeWith(impl.ScopeConfig{MaxHops: 1, ChallengeTTL: 30, GrantTTL: 300})
	mustProxyHop(t, tight, "edge", impl.HopProxy, "edge-realm")
	if err := tight.RegisterHop("inner", impl.HopProxy, "inner-realm"); !errors.Is(err, impl.ErrHopBudget) {
		t.Fatalf("hop budget error = %v, want ErrHopBudget", err)
	}
}

func TestRegisterCredentialScopedToProxyHop(t *testing.T) {
	s := newProxyScope()
	mustProxyHop(t, s, "edge", impl.HopProxy, "edge-realm")
	mustProxyHop(t, s, "origin", impl.HopOrigin, "origin-realm")
	if err := s.RegisterCredential("origin", scopePeer, scopeSecret); !errors.Is(err, impl.ErrOriginHop) {
		t.Fatalf("origin credential error = %v, want ErrOriginHop", err)
	}
	if err := s.RegisterCredential("ghost", scopePeer, scopeSecret); !errors.Is(err, impl.ErrHopNotFound) {
		t.Fatalf("unknown hop error = %v, want ErrHopNotFound", err)
	}
	if err := s.RegisterCredential("edge", " ", scopeSecret); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank peer error = %v, want ErrInvalidRequest", err)
	}
	if err := s.RegisterCredential("edge", scopePeer, " "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank secret error = %v, want ErrInvalidRequest", err)
	}
}

func TestRegisterCredentialIdempotentAndConflicting(t *testing.T) {
	s := newProxyScope()
	mustProxyHop(t, s, "edge", impl.HopProxy, "edge-realm")
	mustProxyCredential(t, s, "edge", scopePeer, scopeSecret)
	if err := s.RegisterCredential("edge", scopePeer, scopeSecret); err != nil {
		t.Fatalf("idempotent credential registration failed: %v", err)
	}
	if err := s.RegisterCredential("edge", scopePeer, "other-secret"); !errors.Is(err, impl.ErrCredentialExists) {
		t.Fatalf("conflicting secret error = %v, want ErrCredentialExists", err)
	}
	if stats := s.Stats(); stats.Credentials != 1 {
		t.Fatalf("credentials = %d, want 1", stats.Credentials)
	}
	mustProxyHop(t, s, "inner", impl.HopProxy, "inner-realm")
	mustProxyCredential(t, s, "inner", scopePeer, scopeSecret)
	if stats := s.Stats(); stats.Credentials != 2 {
		t.Fatalf("credentials = %d, want 2", stats.Credentials)
	}
}

func TestIssueChallengeRequiresProxyHop(t *testing.T) {
	s := newProxyScope()
	mustProxyHop(t, s, "edge", impl.HopProxy, "edge-realm")
	mustProxyHop(t, s, "origin", impl.HopOrigin, "origin-realm")
	if _, err := s.IssueChallenge("ghost", scopeMethod); !errors.Is(err, impl.ErrHopNotFound) {
		t.Fatalf("unknown hop challenge error = %v, want ErrHopNotFound", err)
	}
	if _, err := s.IssueChallenge("origin", scopeMethod); !errors.Is(err, impl.ErrOriginHop) {
		t.Fatalf("origin challenge error = %v, want ErrOriginHop", err)
	}
	if _, err := s.IssueChallenge("edge", " "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank method error = %v, want ErrInvalidRequest", err)
	}
	challenge := mustProxyChallenge(t, s, "edge", scopeMethod)
	if challenge.Hop != "edge" || challenge.Method != scopeMethod || challenge.Nonce == "" {
		t.Fatalf("challenge = %+v", challenge)
	}
	if challenge.IssuedAt != scopeNow || challenge.ExpiresAt != scopeNow+30 {
		t.Fatalf("challenge times = %d/%d, want %d/%d", challenge.IssuedAt, challenge.ExpiresAt, scopeNow, scopeNow+30)
	}
	if stats := s.Stats(); stats.PendingChallenges != 1 {
		t.Fatalf("pending challenges = %d, want 1", stats.PendingChallenges)
	}
}

func TestIssueChallengeRotatesPendingChallenge(t *testing.T) {
	s := newProxyScope()
	mustProxyHop(t, s, "edge", impl.HopProxy, "edge-realm")
	mustProxyCredential(t, s, "edge", scopePeer, scopeSecret)
	first := mustProxyChallenge(t, s, "edge", "GET")
	second := mustProxyChallenge(t, s, "edge", "POST")
	if first.Nonce == second.Nonce {
		t.Fatal("rotated challenge reused the previous nonce")
	}
	if err := s.Authenticate("edge", "GET", scopePeer, scopeSecret); !errors.Is(err, impl.ErrMethodMismatch) {
		t.Fatalf("stale method error = %v, want ErrMethodMismatch", err)
	}
	if err := s.Authenticate("edge", "POST", scopePeer, scopeSecret); err != nil {
		t.Fatalf("current method authentication failed: %v", err)
	}
}

func TestAuthenticateRequiresPendingChallenge(t *testing.T) {
	s := newProxyScope()
	mustProxyHop(t, s, "edge", impl.HopProxy, "edge-realm")
	mustProxyCredential(t, s, "edge", scopePeer, scopeSecret)
	if err := s.Authenticate("edge", scopeMethod, scopePeer, scopeSecret); !errors.Is(err, impl.ErrChallengeMissing) {
		t.Fatalf("missing challenge error = %v, want ErrChallengeMissing", err)
	}
	if stats := s.Stats(); stats.Authentications != 0 || stats.Grants != 0 {
		t.Fatalf("stats = %+v, want no grants", stats)
	}
}

func TestAuthenticateRejectsMethodMismatch(t *testing.T) {
	s := newProxyScope()
	mustProxyHop(t, s, "edge", impl.HopProxy, "edge-realm")
	mustProxyCredential(t, s, "edge", scopePeer, scopeSecret)
	mustProxyChallenge(t, s, "edge", "GET")
	if err := s.Authenticate("edge", "POST", scopePeer, scopeSecret); !errors.Is(err, impl.ErrMethodMismatch) {
		t.Fatalf("method mismatch error = %v, want ErrMethodMismatch", err)
	}
	if stats := s.Stats(); stats.Authentications != 0 || stats.PendingChallenges != 1 {
		t.Fatalf("stats = %+v, want the challenge to stay pending", stats)
	}
}

func TestAuthenticateRejectsCredentialFromAnotherHop(t *testing.T) {
	s := newProxyScope()
	mustProxyHop(t, s, "edge", impl.HopProxy, "edge-realm")
	mustProxyHop(t, s, "inner", impl.HopProxy, "inner-realm")
	mustProxyCredential(t, s, "edge", scopePeer, scopeSecret)
	mustProxyChallenge(t, s, "inner", scopeMethod)
	if err := s.Authenticate("inner", scopeMethod, scopePeer, scopeSecret); !errors.Is(err, impl.ErrCredentialScope) {
		t.Fatalf("cross hop credential error = %v, want ErrCredentialScope", err)
	}
	if stats := s.Stats(); stats.Authentications != 0 || stats.Grants != 0 {
		t.Fatalf("stats = %+v, want no grant", stats)
	}
}

func TestAuthenticateCreatesGrant(t *testing.T) {
	s := newProxyScope()
	mustProxyHop(t, s, "edge", impl.HopProxy, "edge-realm")
	mustProxyCredential(t, s, "edge", scopePeer, scopeSecret)
	mustProxyChallenge(t, s, "edge", scopeMethod)
	if err := s.Authenticate("edge", scopeMethod, scopePeer, scopeSecret); err != nil {
		t.Fatalf("Authenticate failed: %v", err)
	}
	grant, ok := s.GrantFor("edge")
	if !ok {
		t.Fatal("GrantFor missed the new grant")
	}
	if grant.Hop != "edge" || grant.Method != scopeMethod || grant.Peer != scopePeer {
		t.Fatalf("grant = %+v", grant)
	}
	if grant.IssuedAt != scopeNow || grant.ExpiresAt != scopeNow+300 {
		t.Fatalf("grant times = %d/%d, want %d/%d", grant.IssuedAt, grant.ExpiresAt, scopeNow, scopeNow+300)
	}
	stats := s.Stats()
	if stats.Grants != 1 || stats.Authentications != 1 || stats.PendingChallenges != 0 {
		t.Fatalf("stats = %+v, want one grant and no pending challenge", stats)
	}
}

func TestAuthenticateConsumesChallenge(t *testing.T) {
	s := newProxyScope()
	mustProxyHop(t, s, "edge", impl.HopProxy, "edge-realm")
	mustProxyCredential(t, s, "edge", scopePeer, scopeSecret)
	mustProxyChallenge(t, s, "edge", scopeMethod)
	if err := s.Authenticate("edge", scopeMethod, scopePeer, scopeSecret); err != nil {
		t.Fatalf("first authentication failed: %v", err)
	}
	if err := s.Authenticate("edge", scopeMethod, scopePeer, scopeSecret); !errors.Is(err, impl.ErrChallengeMissing) {
		t.Fatalf("replayed authentication error = %v, want ErrChallengeMissing", err)
	}
	if stats := s.Stats(); stats.Authentications != 1 || stats.Grants != 1 {
		t.Fatalf("stats = %+v, want one authentication", stats)
	}
}

func TestGrantExpires(t *testing.T) {
	s := newProxyScope()
	mustProxyHop(t, s, "edge", impl.HopProxy, "edge-realm")
	mustProxyCredential(t, s, "edge", scopePeer, scopeSecret)
	mustProxyChallenge(t, s, "edge", scopeMethod)
	if err := s.Authenticate("edge", scopeMethod, scopePeer, scopeSecret); err != nil {
		t.Fatalf("Authenticate failed: %v", err)
	}
	s.SetNow(scopeNow + 301)
	if _, ok := s.GrantFor("edge"); ok {
		t.Fatal("expired grant is still reported")
	}
	if _, _, err := s.PrepareForward("edge", map[string]string{"X-Trace": "t-1"}); !errors.Is(err, impl.ErrNoGrant) {
		t.Fatalf("forward with expired grant error = %v, want ErrNoGrant", err)
	}
	if stats := s.Stats(); stats.Grants != 0 {
		t.Fatalf("grants = %d, want 0", stats.Grants)
	}
}

func TestPrepareForwardRequiresGrant(t *testing.T) {
	s := newProxyScope()
	mustProxyHop(t, s, "edge", impl.HopProxy, "edge-realm")
	mustProxyCredential(t, s, "edge", scopePeer, scopeSecret)
	if _, _, err := s.PrepareForward("edge", map[string]string{"X-Trace": "t-1"}); !errors.Is(err, impl.ErrNoGrant) {
		t.Fatalf("forward without grant error = %v, want ErrNoGrant", err)
	}
	if _, _, err := s.PrepareForward("ghost", map[string]string{"X-Trace": "t-1"}); !errors.Is(err, impl.ErrHopNotFound) {
		t.Fatalf("unknown forward hop error = %v, want ErrHopNotFound", err)
	}
	mustProxyChallenge(t, s, "edge", scopeMethod)
	if err := s.Authenticate("edge", scopeMethod, scopePeer, scopeSecret); err != nil {
		t.Fatalf("Authenticate failed: %v", err)
	}
	headers, stripped, err := s.PrepareForward("edge", map[string]string{"X-Trace": "t-1"})
	if err != nil {
		t.Fatalf("PrepareForward failed: %v", err)
	}
	if headers["X-Trace"] != "t-1" || len(stripped) != 0 {
		t.Fatalf("forward headers = %+v, stripped = %v", headers, stripped)
	}
}

func TestPrepareForwardStripsRequestCredential(t *testing.T) {
	s := newProxyScope()
	mustProxyHop(t, s, "edge", impl.HopProxy, "edge-realm")
	mustProxyCredential(t, s, "edge", scopePeer, scopeSecret)
	mustProxyChallenge(t, s, "edge", scopeMethod)
	if err := s.Authenticate("edge", scopeMethod, scopePeer, scopeSecret); err != nil {
		t.Fatalf("Authenticate failed: %v", err)
	}
	original := map[string]string{
		"Proxy-Authorization": "Basic abc",
		"proxy-authorization": "Basic def",
		"X-Trace":             "t-1",
	}
	headers, stripped, err := s.PrepareForward("edge", original)
	if err != nil {
		t.Fatalf("PrepareForward failed: %v", err)
	}
	if len(headers) != 1 || headers["X-Trace"] != "t-1" {
		t.Fatalf("forward headers = %+v, want only X-Trace", headers)
	}
	if len(stripped) != 2 {
		t.Fatalf("stripped = %v, want both credential headers", stripped)
	}
	for _, name := range stripped {
		if strings.ToLower(name) != "proxy-authorization" {
			t.Fatalf("stripped header %q is not a proxy credential", name)
		}
	}
	if len(original) != 3 {
		t.Fatalf("original headers were mutated: %+v", original)
	}
}

func TestConcurrentAuthenticateSingleWinner(t *testing.T) {
	s := newProxyScope()
	mustProxyHop(t, s, "edge", impl.HopProxy, "edge-realm")
	mustProxyCredential(t, s, "edge", scopePeer, scopeSecret)
	mustProxyChallenge(t, s, "edge", scopeMethod)

	const workers = 16
	var wg sync.WaitGroup
	results := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results <- s.Authenticate("edge", scopeMethod, scopePeer, scopeSecret)
		}()
	}
	wg.Wait()
	close(results)
	success := 0
	for err := range results {
		if err == nil {
			success++
			continue
		}
		if !errors.Is(err, impl.ErrChallengeMissing) {
			t.Fatalf("concurrent authentication error = %v, want ErrChallengeMissing", err)
		}
	}
	if success != 1 {
		t.Fatalf("successful authentications = %d, want 1", success)
	}
	stats := s.Stats()
	if stats.Authentications != 1 || stats.Grants != 1 || stats.PendingChallenges != 0 {
		t.Fatalf("stats = %+v, want exactly one accepted authentication", stats)
	}
}

func TestSnapshotRestorePreservesScope(t *testing.T) {
	s := newProxyScope()
	mustProxyHop(t, s, "edge", impl.HopProxy, "edge-realm")
	mustProxyHop(t, s, "inner", impl.HopProxy, "inner-realm")
	mustProxyHop(t, s, "origin", impl.HopOrigin, "origin-realm")
	mustProxyCredential(t, s, "edge", scopePeer, scopeSecret)
	mustProxyCredential(t, s, "inner", scopePeer, scopeSecret)
	mustProxyChallenge(t, s, "edge", scopeMethod)
	if err := s.Authenticate("edge", scopeMethod, scopePeer, scopeSecret); err != nil {
		t.Fatalf("edge authentication failed: %v", err)
	}
	mustProxyChallenge(t, s, "inner", scopeMethod)
	before := s.Stats()
	data, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newProxyScope()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != s.Config() {
		t.Fatalf("restored Config = %+v, want %+v", restored.Config(), s.Config())
	}
	if restored.Stats() != before {
		t.Fatalf("restored Stats = %+v, want %+v", restored.Stats(), before)
	}
	if _, ok := restored.GrantFor("edge"); !ok {
		t.Fatal("grant did not survive the snapshot")
	}
	if err := restored.Authenticate("inner", scopeMethod, scopePeer, scopeSecret); err != nil {
		t.Fatalf("pending inner challenge did not survive the snapshot: %v", err)
	}
	if err := restored.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := restored.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if _, ok := restored.GrantFor("edge"); !ok {
		t.Fatal("state after rejected restore is broken")
	}
}
