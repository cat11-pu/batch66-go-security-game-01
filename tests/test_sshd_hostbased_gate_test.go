package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch66-go-safety-auth-18"
)

var hostNow = time.Date(2026, 9, 14, 9, 0, 0, 0, time.UTC)

const (
	hostFP      = "SHA256:hostkey-1"
	hostName    = "host-a"
	hostAddr    = "10.20.0.5"
	hostAccount = "deploy"
)

func newHostGate(maxFailures int) *impl.SshdHostbasedGate {
	g := impl.NewSshdHostbasedGate(impl.HostbasedConfig{MaxFailuresPerSource: maxFailures})
	g.SetNow(hostNow)
	return g
}

func hostKey(fp, name string, addrs ...string) impl.HostKey {
	return impl.HostKey{Fingerprint: fp, HostName: name, Addresses: addrs}
}

func hostRequest(fp, name, addr, account string) impl.HostbasedRequest {
	return impl.HostbasedRequest{
		Fingerprint:      fp,
		SignatureValid:   true,
		DeclaredHostName: name,
		SourceAddress:    addr,
		Account:          account,
	}
}

func setupHost(t *testing.T, g *impl.SshdHostbasedGate, fp, name, addr, account string) {
	t.Helper()
	if err := g.RegisterHostKey(hostKey(fp, name, addr)); err != nil {
		t.Fatalf("RegisterHostKey(%q) failed: %v", fp, err)
	}
	if err := g.AllowAccount(name, account); err != nil {
		t.Fatalf("AllowAccount(%q, %q) failed: %v", name, account, err)
	}
}

func TestRegisterHostKeyValidatesFields(t *testing.T) {
	g := newHostGate(0)
	bad := []impl.HostKey{
		{Fingerprint: "", HostName: hostName, Addresses: []string{hostAddr}},
		{Fingerprint: hostFP, HostName: "", Addresses: []string{hostAddr}},
		{Fingerprint: hostFP, HostName: hostName},
		{Fingerprint: hostFP, HostName: hostName, Addresses: []string{" "}},
	}
	for _, key := range bad {
		if err := g.RegisterHostKey(key); !errors.Is(err, impl.ErrInvalidRequest) {
			t.Fatalf("RegisterHostKey(%+v) = %v, want ErrInvalidRequest", key, err)
		}
	}
	if err := g.RegisterHostKey(hostKey(hostFP, hostName, hostAddr)); err != nil {
		t.Fatalf("RegisterHostKey failed: %v", err)
	}
	stored, ok := g.LookupHostKey(hostFP)
	if !ok || stored.HostName != hostName || len(stored.Addresses) != 1 || stored.Revoked {
		t.Fatalf("LookupHostKey = %+v/%v, want the registered host key", stored, ok)
	}
	if err := g.RegisterHostKey(hostKey(hostFP, hostName, "10.20.0.6")); !errors.Is(err, impl.ErrHostKeyExists) {
		t.Fatalf("duplicate host key error = %v, want ErrHostKeyExists", err)
	}
	if stats := g.Stats(); stats.HostKeys != 1 {
		t.Fatalf("stats = %+v, want one host key", stats)
	}
}

func TestRegisterHostKeyBindsAddressesPerKey(t *testing.T) {
	g := newHostGate(0)
	if err := g.RegisterHostKey(hostKey("SHA256:key-1", hostName, "10.20.0.5")); err != nil {
		t.Fatalf("first host key failed: %v", err)
	}
	if err := g.RegisterHostKey(hostKey("SHA256:key-2", hostName, "10.20.0.6")); err != nil {
		t.Fatalf("second host key failed: %v", err)
	}
	if err := g.AllowAccount(hostName, hostAccount); err != nil {
		t.Fatalf("AllowAccount failed: %v", err)
	}
	stored, ok := g.LookupHostKey("SHA256:key-2")
	if !ok || len(stored.Addresses) != 1 || stored.Addresses[0] != "10.20.0.6" {
		t.Fatalf("LookupHostKey(key-2) = %+v/%v", stored, ok)
	}
	if _, err := g.Authenticate(hostRequest("SHA256:key-1", hostName, "10.20.0.5", hostAccount)); err != nil {
		t.Fatalf("first key authentication failed: %v", err)
	}
	if _, err := g.Authenticate(hostRequest("SHA256:key-2", hostName, "10.20.0.6", hostAccount)); err != nil {
		t.Fatalf("second key authentication failed: %v", err)
	}
	if stats := g.Stats(); stats.HostKeys != 2 || stats.Accepted != 2 {
		t.Fatalf("stats = %+v, want two host keys and two acceptances", stats)
	}
}

func TestRevokeHostKeyValidatesAndIsIdempotent(t *testing.T) {
	g := newHostGate(0)
	if err := g.RevokeHostKey("SHA256:ghost"); !errors.Is(err, impl.ErrHostKeyNotFound) {
		t.Fatalf("unknown revoke error = %v, want ErrHostKeyNotFound", err)
	}
	if err := g.RegisterHostKey(hostKey(hostFP, hostName, hostAddr)); err != nil {
		t.Fatalf("RegisterHostKey failed: %v", err)
	}
	if err := g.RevokeHostKey(hostFP); err != nil {
		t.Fatalf("RevokeHostKey failed: %v", err)
	}
	stored, ok := g.LookupHostKey(hostFP)
	if !ok || !stored.Revoked {
		t.Fatalf("LookupHostKey after revoke = %+v/%v, want a revoked key", stored, ok)
	}
	if err := g.RevokeHostKey(hostFP); err != nil {
		t.Fatalf("idempotent revoke failed: %v", err)
	}
	if stats := g.Stats(); stats.Revoked != 1 {
		t.Fatalf("stats = %+v, want one revoked key", stats)
	}
}

func TestAllowAccountValidatesAndIsIdempotent(t *testing.T) {
	g := newHostGate(0)
	if err := g.AllowAccount("", hostAccount); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank host error = %v, want ErrInvalidRequest", err)
	}
	if err := g.AllowAccount(hostName, " "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank account error = %v, want ErrInvalidRequest", err)
	}
	if err := g.AllowAccount(hostName, hostAccount); !errors.Is(err, impl.ErrHostNotFound) {
		t.Fatalf("unknown host error = %v, want ErrHostNotFound", err)
	}
	if err := g.RegisterHostKey(hostKey(hostFP, hostName, hostAddr)); err != nil {
		t.Fatalf("RegisterHostKey failed: %v", err)
	}
	if err := g.AllowAccount(hostName, "deploy"); err != nil {
		t.Fatalf("AllowAccount(deploy) failed: %v", err)
	}
	if err := g.AllowAccount(hostName, "deploy"); err != nil {
		t.Fatalf("idempotent AllowAccount failed: %v", err)
	}
	if err := g.AllowAccount(hostName, "ops"); err != nil {
		t.Fatalf("AllowAccount(ops) failed: %v", err)
	}
	entry, ok := g.LookupAllow(hostName)
	if !ok || len(entry.Accounts) != 2 || entry.Accounts[0] != "deploy" || entry.Accounts[1] != "ops" {
		t.Fatalf("LookupAllow = %+v/%v, want deploy and ops", entry, ok)
	}
	if stats := g.Stats(); stats.AllowEntries != 1 {
		t.Fatalf("stats = %+v, want one allow entry", stats)
	}
}

func TestAuthenticateAcceptsRegisteredHost(t *testing.T) {
	g := newHostGate(0)
	setupHost(t, g, hostFP, hostName, hostAddr, hostAccount)
	result, err := g.Authenticate(hostRequest(hostFP, hostName, hostAddr, hostAccount))
	if err != nil {
		t.Fatalf("Authenticate failed: %v", err)
	}
	if result.Fingerprint != hostFP || result.HostName != hostName || result.Account != hostAccount {
		t.Fatalf("result = %+v, want the authenticated host identity", result)
	}
	if !result.AcceptedAt.Equal(hostNow) {
		t.Fatalf("accepted at = %v, want %v", result.AcceptedAt, hostNow)
	}
	if result.FallbackAllowed {
		t.Fatal("successful host based authentication offered a fallback")
	}
	if stats := g.Stats(); stats.Accepted != 1 || stats.Rejected != 0 {
		t.Fatalf("stats = %+v, want one acceptance", stats)
	}
}

func TestAuthenticateRejectsInvalidSignature(t *testing.T) {
	g := newHostGate(0)
	setupHost(t, g, hostFP, hostName, hostAddr, hostAccount)
	req := hostRequest(hostFP, hostName, hostAddr, hostAccount)
	req.SignatureValid = false
	result, err := g.Authenticate(req)
	if !errors.Is(err, impl.ErrSignatureInvalid) {
		t.Fatalf("invalid signature error = %v, want ErrSignatureInvalid", err)
	}
	if result.FallbackAllowed {
		t.Fatal("invalid signature offered a fallback")
	}
	if stats := g.Stats(); stats.Rejected != 1 || stats.Accepted != 0 {
		t.Fatalf("stats = %+v, want one rejection", stats)
	}
}

func TestAuthenticateRejectsUnknownHostKey(t *testing.T) {
	g := newHostGate(0)
	setupHost(t, g, hostFP, hostName, hostAddr, hostAccount)
	result, err := g.Authenticate(hostRequest("SHA256:ghost", hostName, hostAddr, hostAccount))
	if !errors.Is(err, impl.ErrHostKeyNotFound) {
		t.Fatalf("unknown host key error = %v, want ErrHostKeyNotFound", err)
	}
	if result.FallbackAllowed {
		t.Fatal("unknown host key offered a fallback")
	}
}

func TestAuthenticateRejectsHostNameMismatch(t *testing.T) {
	g := newHostGate(0)
	setupHost(t, g, hostFP, hostName, hostAddr, hostAccount)
	result, err := g.Authenticate(hostRequest(hostFP, "host-b", hostAddr, hostAccount))
	if !errors.Is(err, impl.ErrHostNameMismatch) {
		t.Fatalf("host name mismatch error = %v, want ErrHostNameMismatch", err)
	}
	if result.FallbackAllowed {
		t.Fatal("host name mismatch offered a fallback")
	}
	if stats := g.Stats(); stats.Rejected != 1 || stats.Accepted != 0 {
		t.Fatalf("stats = %+v, want one rejection", stats)
	}
}

func TestAuthenticateRejectsSourceAddressMismatch(t *testing.T) {
	g := newHostGate(0)
	setupHost(t, g, hostFP, hostName, hostAddr, hostAccount)
	if _, err := g.Authenticate(hostRequest(hostFP, hostName, "10.20.0.6", hostAccount)); !errors.Is(err, impl.ErrSourceMismatch) {
		t.Fatalf("source mismatch error = %v, want ErrSourceMismatch", err)
	}
	if stats := g.Stats(); stats.Rejected != 1 {
		t.Fatalf("stats = %+v, want one rejection", stats)
	}
}

func TestAuthenticateRejectsAccountNotAllowed(t *testing.T) {
	g := newHostGate(0)
	setupHost(t, g, hostFP, hostName, hostAddr, hostAccount)
	if _, err := g.Authenticate(hostRequest(hostFP, hostName, hostAddr, "root")); !errors.Is(err, impl.ErrAccountNotAllowed) {
		t.Fatalf("disallowed account error = %v, want ErrAccountNotAllowed", err)
	}
	if _, err := g.Authenticate(hostRequest(hostFP, hostName, hostAddr, hostAccount)); err != nil {
		t.Fatalf("allowed account failed: %v", err)
	}
}

func TestFailureNeverOffersFallback(t *testing.T) {
	g := newHostGate(0)
	setupHost(t, g, hostFP, hostName, hostAddr, hostAccount)
	result, err := g.Authenticate(hostRequest(hostFP, "host-b", hostAddr, hostAccount))
	if !errors.Is(err, impl.ErrHostNameMismatch) {
		t.Fatalf("failure error = %v, want ErrHostNameMismatch", err)
	}
	if result.FallbackAllowed {
		t.Fatal("failure offered a weaker fallback method")
	}
	if result.Fingerprint != "" || result.Account != "" || result.HostName != "" || !result.AcceptedAt.IsZero() {
		t.Fatalf("failure returned partial identity %+v", result)
	}
	if _, err := g.Authenticate(hostRequest(hostFP, hostName, hostAddr, hostAccount)); err != nil {
		t.Fatalf("gate did not accept a correct retry: %v", err)
	}
}

func TestFailureBudgetLocksSourceAndSuccessResets(t *testing.T) {
	g := newHostGate(2)
	if err := g.RegisterHostKey(hostKey(hostFP, hostName, "10.20.0.5", "10.20.0.6")); err != nil {
		t.Fatalf("RegisterHostKey failed: %v", err)
	}
	if err := g.AllowAccount(hostName, hostAccount); err != nil {
		t.Fatalf("AllowAccount failed: %v", err)
	}
	fail := func(addr string) error {
		_, err := g.Authenticate(hostRequest(hostFP, "host-b", addr, hostAccount))
		return err
	}
	ok := func(addr string) error {
		_, err := g.Authenticate(hostRequest(hostFP, hostName, addr, hostAccount))
		return err
	}
	if err := fail("10.20.0.5"); !errors.Is(err, impl.ErrHostNameMismatch) {
		t.Fatalf("first failure = %v, want ErrHostNameMismatch", err)
	}
	if err := fail("10.20.0.5"); !errors.Is(err, impl.ErrHostNameMismatch) {
		t.Fatalf("second failure = %v, want ErrHostNameMismatch", err)
	}
	if err := ok("10.20.0.5"); !errors.Is(err, impl.ErrSourceLocked) {
		t.Fatalf("locked source error = %v, want ErrSourceLocked", err)
	}
	if err := fail("10.20.0.6"); !errors.Is(err, impl.ErrHostNameMismatch) {
		t.Fatalf("other source first failure = %v, want ErrHostNameMismatch", err)
	}
	if err := ok("10.20.0.6"); err != nil {
		t.Fatalf("other source success failed: %v", err)
	}
	if err := fail("10.20.0.6"); !errors.Is(err, impl.ErrHostNameMismatch) {
		t.Fatalf("other source failure after reset = %v, want ErrHostNameMismatch", err)
	}
	if err := ok("10.20.0.6"); err != nil {
		t.Fatalf("other source retry after one failure failed: %v", err)
	}
	if stats := g.Stats(); stats.Accepted != 2 || stats.Rejected != 4 || stats.LockedSources != 1 {
		t.Fatalf("stats = %+v, want two acceptances, four rejections and one lock", stats)
	}
}

func TestConcurrentAuthenticateCounts(t *testing.T) {
	g := newHostGate(0)
	setupHost(t, g, hostFP, hostName, hostAddr, hostAccount)

	const workers = 32
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := g.Authenticate(hostRequest(hostFP, hostName, hostAddr, hostAccount))
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent authenticate error = %v, want nil", err)
		}
	}
	if stats := g.Stats(); stats.Accepted != workers || stats.Rejected != 0 || stats.LockedSources != 0 {
		t.Fatalf("stats = %+v, want %d acceptances", stats, workers)
	}
}

func TestSnapshotRestorePreservesHostState(t *testing.T) {
	g := newHostGate(2)
	if err := g.RegisterHostKey(hostKey(hostFP, hostName, "10.20.0.5", "10.20.0.9")); err != nil {
		t.Fatalf("RegisterHostKey failed: %v", err)
	}
	if err := g.AllowAccount(hostName, hostAccount); err != nil {
		t.Fatalf("AllowAccount failed: %v", err)
	}
	if _, err := g.Authenticate(hostRequest(hostFP, "host-b", "10.20.0.9", hostAccount)); !errors.Is(err, impl.ErrHostNameMismatch) {
		t.Fatalf("first failure = %v, want ErrHostNameMismatch", err)
	}
	before := g.Stats()
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newHostGate(2)
	restored.SetNow(hostNow.Add(time.Minute))
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != g.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), g.Config())
	}
	if restored.Stats() != before {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), before)
	}
	if _, ok := restored.LookupHostKey(hostFP); !ok {
		t.Fatal("restored host key lookup failed")
	}
	if entry, ok := restored.LookupAllow(hostName); !ok || len(entry.Accounts) != 1 {
		t.Fatalf("restored allow entry = %+v/%v", entry, ok)
	}
	if _, err := restored.Authenticate(hostRequest(hostFP, "host-b", "10.20.0.9", hostAccount)); !errors.Is(err, impl.ErrHostNameMismatch) {
		t.Fatalf("second failure after restore = %v, want ErrHostNameMismatch", err)
	}
	if _, err := restored.Authenticate(hostRequest(hostFP, hostName, "10.20.0.9", hostAccount)); !errors.Is(err, impl.ErrSourceLocked) {
		t.Fatalf("restored lock error = %v, want ErrSourceLocked", err)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	g := newHostGate(0)
	setupHost(t, g, hostFP, hostName, hostAddr, hostAccount)
	before := g.Stats()
	for _, data := range [][]byte{[]byte("not-a-snapshot"), nil} {
		if err := g.Restore(data); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(%q) error = %v, want ErrBadSnapshot", data, err)
		}
	}
	if g.Stats() != before {
		t.Fatalf("stats after bad restore = %+v, want %+v", g.Stats(), before)
	}
	if _, err := g.Authenticate(hostRequest(hostFP, hostName, hostAddr, hostAccount)); err != nil {
		t.Fatalf("authentication after bad restore failed: %v", err)
	}
}
