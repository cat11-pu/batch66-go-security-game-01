package task

import (
	"bytes"
	"errors"
	"reflect"
	"sync"
	"testing"
	"time"

	impl "gsb/batch66-go-safety-auth-02"
)

var eapNow = time.Date(2026, 10, 4, 10, 0, 0, 0, time.UTC)

func newEapRegistry(max int) *impl.EapMskBinding {
	b := impl.NewEapMskBinding(impl.EapConfig{MaxSessions: max})
	b.SetNow(eapNow)
	return b
}

func eapHandshake(subject, suite string, emsk []byte) impl.TlsHandshake {
	return impl.TlsHandshake{
		PeerSubject: subject,
		CipherSuite: suite,
		HasEMSK:     true,
		EMSK:        emsk,
	}
}

func mustStartEap(t *testing.T, b *impl.EapMskBinding, sessionID, outer string) impl.EapSession {
	t.Helper()
	session, err := b.StartSession(sessionID, outer)
	if err != nil {
		t.Fatalf("StartSession(%q, %q) failed: %v", sessionID, outer, err)
	}
	return session
}

func mustBindEap(t *testing.T, b *impl.EapMskBinding, sessionID, outer string, hs impl.TlsHandshake) impl.EapSession {
	t.Helper()
	mustStartEap(t, b, sessionID, outer)
	session, err := b.CompleteTLSHandshake(sessionID, hs)
	if err != nil {
		t.Fatalf("CompleteTLSHandshake(%q) failed: %v", sessionID, err)
	}
	return session
}

func mustPassEap(t *testing.T, b *impl.EapMskBinding, sessionID, outer string, hs impl.TlsHandshake) impl.EapSession {
	t.Helper()
	mustBindEap(t, b, sessionID, outer, hs)
	session, err := b.ConfirmBinding(sessionID)
	if err != nil {
		t.Fatalf("ConfirmBinding(%q) failed: %v", sessionID, err)
	}
	if session.State != impl.EapPassed {
		t.Fatalf("session after confirmation = %+v, want passed", session)
	}
	return session
}

func TestStartSessionValidatesAndCaps(t *testing.T) {
	b := newEapRegistry(4)
	if _, err := b.StartSession(" ", "alice@example.test"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank session error = %v, want ErrInvalidRequest", err)
	}
	if _, err := b.StartSession("session-1", " "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank identity error = %v, want ErrInvalidRequest", err)
	}
	session := mustStartEap(t, b, "session-1", "alice@example.test")
	if session.State != impl.EapStarted || session.Generation != 0 {
		t.Fatalf("started session = %+v, want started generation 0", session)
	}
	if !session.CreatedAt.Equal(eapNow) {
		t.Fatalf("created at = %v, want %v", session.CreatedAt, eapNow)
	}
	if _, err := b.StartSession("session-1", "bob@example.test"); !errors.Is(err, impl.ErrSessionExists) {
		t.Fatalf("duplicate session error = %v, want ErrSessionExists", err)
	}

	capped := newEapRegistry(1)
	mustStartEap(t, capped, "session-1", "alice@example.test")
	if _, err := capped.StartSession("session-2", "bob@example.test"); !errors.Is(err, impl.ErrSessionBudget) {
		t.Fatalf("over budget error = %v, want ErrSessionBudget", err)
	}
	if err := capped.Abort("session-1"); err != nil {
		t.Fatalf("Abort failed: %v", err)
	}
	mustStartEap(t, capped, "session-2", "bob@example.test")
}

func TestCompleteHandshakeRequiresEMSK(t *testing.T) {
	b := newEapRegistry(4)
	mustStartEap(t, b, "session-1", "alice@example.test")
	hs := impl.TlsHandshake{PeerSubject: "alice@example.test", CipherSuite: "TLS_AES_128_GCM_SHA256", EMSK: bytes.Repeat([]byte{0x11}, 32)}
	if _, err := b.CompleteTLSHandshake("session-1", hs); !errors.Is(err, impl.ErrAuthenticationFailed) {
		t.Fatalf("handshake without EMSK flag error = %v, want ErrAuthenticationFailed", err)
	}
	if got, _ := b.Session("session-1"); got.State != impl.EapFailed {
		t.Fatalf("session = %+v, want failed", got)
	}
	mustStartEap(t, b, "session-2", "alice@example.test")
	if _, err := b.CompleteTLSHandshake("session-2", eapHandshake("alice@example.test", "TLS_AES_128_GCM_SHA256", nil)); !errors.Is(err, impl.ErrAuthenticationFailed) {
		t.Fatalf("empty EMSK error = %v, want ErrAuthenticationFailed", err)
	}
	if _, err := b.ConfirmBinding("session-1"); !errors.Is(err, impl.ErrAuthenticationFailed) {
		t.Fatalf("confirm after failure error = %v, want ErrAuthenticationFailed", err)
	}
}

func TestCompleteHandshakeBindsIdentity(t *testing.T) {
	b := newEapRegistry(4)
	emsk := bytes.Repeat([]byte{0x22}, 32)
	session := mustBindEap(t, b, "session-1", "alice@example.test", eapHandshake("alice@example.test", "TLS_AES_256_GCM_SHA384", emsk))
	if session.State != impl.EapBindingReady {
		t.Fatalf("session state = %v, want binding ready", session.State)
	}
	if session.Generation != 1 {
		t.Fatalf("generation = %d, want 1", session.Generation)
	}
	if len(session.Binding) != 32 {
		t.Fatalf("binding length = %d, want 32", len(session.Binding))
	}
	if session.PeerSubject != "alice@example.test" || session.OuterIdentity != "alice@example.test" {
		t.Fatalf("session identities = %q/%q", session.OuterIdentity, session.PeerSubject)
	}
	stats := b.Stats()
	if stats.Sessions != 1 || stats.BindingReady != 1 || stats.Passed != 0 || stats.Failed != 0 {
		t.Fatalf("stats = %+v, want one binding-ready session", stats)
	}
}

func TestCompleteHandshakeRejectsIdentityMismatch(t *testing.T) {
	b := newEapRegistry(4)
	mustStartEap(t, b, "session-1", "alice@example.test")
	hs := eapHandshake("bob@example.test", "TLS_AES_128_GCM_SHA256", bytes.Repeat([]byte{0x33}, 32))
	if _, err := b.CompleteTLSHandshake("session-1", hs); !errors.Is(err, impl.ErrAuthenticationFailed) {
		t.Fatalf("identity mismatch error = %v, want ErrAuthenticationFailed", err)
	}
	got, ok := b.Session("session-1")
	if !ok || got.State != impl.EapFailed || len(got.Binding) != 0 {
		t.Fatalf("session after mismatch = %+v/%v, want failed without binding", got, ok)
	}
	if stats := b.Stats(); stats.Failed != 1 || stats.BindingReady != 0 {
		t.Fatalf("stats = %+v, want one failed session", stats)
	}
}

func TestConfirmBindingTransitionsToPassed(t *testing.T) {
	b := newEapRegistry(4)
	session := mustBindEap(t, b, "session-1", "alice@example.test", eapHandshake("alice@example.test", "TLS_AES_128_GCM_SHA256", bytes.Repeat([]byte{0x44}, 32)))
	if err := b.VerifyBinding("session-1", session.Binding); err != nil {
		t.Fatalf("VerifyBinding before confirmation failed: %v", err)
	}
	passed, err := b.ConfirmBinding("session-1")
	if err != nil {
		t.Fatalf("ConfirmBinding failed: %v", err)
	}
	if passed.State != impl.EapPassed {
		t.Fatalf("session state = %v, want passed", passed.State)
	}
	again, err := b.ConfirmBinding("session-1")
	if err != nil || again.State != impl.EapPassed {
		t.Fatalf("idempotent confirmation = %+v/%v, want passed", again, err)
	}
	if stats := b.Stats(); stats.Passed != 1 || stats.BindingReady != 0 {
		t.Fatalf("stats = %+v, want one passed session", stats)
	}
}

func TestVerifyBindingRejectsMismatch(t *testing.T) {
	b := newEapRegistry(4)
	session := mustBindEap(t, b, "session-1", "alice@example.test", eapHandshake("alice@example.test", "TLS_AES_128_GCM_SHA256", bytes.Repeat([]byte{0x55}, 32)))
	if err := b.VerifyBinding("session-1", bytes.Repeat([]byte{0x00}, len(session.Binding))); !errors.Is(err, impl.ErrBindingMismatch) {
		t.Fatalf("wrong binding error = %v, want ErrBindingMismatch", err)
	}
	if err := b.VerifyBinding("session-1", nil); !errors.Is(err, impl.ErrBindingMismatch) {
		t.Fatalf("empty binding error = %v, want ErrBindingMismatch", err)
	}
	if err := b.VerifyBinding("session-1", session.Binding); err != nil {
		t.Fatalf("current binding failed: %v", err)
	}
	if _, err := b.ConfirmBinding("session-1"); err != nil {
		t.Fatalf("ConfirmBinding failed: %v", err)
	}
	if err := b.VerifyBinding("session-1", session.Binding); err != nil {
		t.Fatalf("binding after pass failed: %v", err)
	}
}

func TestConfirmBeforeHandshakeRejected(t *testing.T) {
	b := newEapRegistry(4)
	mustStartEap(t, b, "session-1", "alice@example.test")
	if _, err := b.ConfirmBinding("session-1"); !errors.Is(err, impl.ErrStateViolation) {
		t.Fatalf("early confirmation error = %v, want ErrStateViolation", err)
	}
	if err := b.VerifyBinding("session-1", []byte("binding")); !errors.Is(err, impl.ErrStateViolation) {
		t.Fatalf("early verification error = %v, want ErrStateViolation", err)
	}
	if _, err := b.ConfirmBinding("session-ghost"); !errors.Is(err, impl.ErrSessionNotFound) {
		t.Fatalf("unknown session error = %v, want ErrSessionNotFound", err)
	}
	if err := b.VerifyBinding("session-ghost", []byte("binding")); !errors.Is(err, impl.ErrSessionNotFound) {
		t.Fatalf("unknown session verification error = %v, want ErrSessionNotFound", err)
	}
}

func TestRenegotiateBumpsGenerationAndInvalidatesOldBinding(t *testing.T) {
	b := newEapRegistry(4)
	session := mustPassEap(t, b, "session-1", "alice@example.test", eapHandshake("alice@example.test", "TLS_AES_128_GCM_SHA256", bytes.Repeat([]byte{0x66}, 32)))
	oldBinding := append([]byte(nil), session.Binding...)
	renewed, err := b.Renegotiate("session-1", eapHandshake("alice@example.test", "TLS_AES_256_GCM_SHA384", bytes.Repeat([]byte{0x77}, 32)))
	if err != nil {
		t.Fatalf("Renegotiate failed: %v", err)
	}
	if renewed.Generation != 2 || renewed.State != impl.EapBindingReady {
		t.Fatalf("renewed session = %+v, want generation 2 binding ready", renewed)
	}
	if bytes.Equal(renewed.Binding, oldBinding) {
		t.Fatal("renegotiation reused the old binding value")
	}
	if err := b.VerifyBinding("session-1", oldBinding); !errors.Is(err, impl.ErrBindingStale) {
		t.Fatalf("old binding error = %v, want ErrBindingStale", err)
	}
	if err := b.VerifyBinding("session-1", renewed.Binding); err != nil {
		t.Fatalf("new binding failed: %v", err)
	}
	if _, err := b.ConfirmBinding("session-1"); err != nil {
		t.Fatalf("confirmation after renegotiation failed: %v", err)
	}
	if stats := b.Stats(); stats.Renegotiations != 1 || stats.Passed != 1 {
		t.Fatalf("stats = %+v, want one renegotiation and one passed session", stats)
	}
}

func TestRenegotiateWithoutEMSKFailsSession(t *testing.T) {
	b := newEapRegistry(4)
	session := mustPassEap(t, b, "session-1", "alice@example.test", eapHandshake("alice@example.test", "TLS_AES_128_GCM_SHA256", bytes.Repeat([]byte{0x88}, 32)))
	hs := impl.TlsHandshake{PeerSubject: "alice@example.test", CipherSuite: "TLS_AES_128_GCM_SHA256"}
	if _, err := b.Renegotiate("session-1", hs); !errors.Is(err, impl.ErrAuthenticationFailed) {
		t.Fatalf("renegotiation without EMSK error = %v, want ErrAuthenticationFailed", err)
	}
	if got, _ := b.Session("session-1"); got.State != impl.EapFailed {
		t.Fatalf("session = %+v, want failed", got)
	}
	if err := b.VerifyBinding("session-1", session.Binding); !errors.Is(err, impl.ErrAuthenticationFailed) {
		t.Fatalf("verify after failed renegotiation error = %v, want ErrAuthenticationFailed", err)
	}
	if _, err := b.ConfirmBinding("session-1"); !errors.Is(err, impl.ErrAuthenticationFailed) {
		t.Fatalf("confirm after failed renegotiation error = %v, want ErrAuthenticationFailed", err)
	}
}

func TestAbortIsTerminalAndIdempotent(t *testing.T) {
	b := newEapRegistry(4)
	mustBindEap(t, b, "session-1", "alice@example.test", eapHandshake("alice@example.test", "TLS_AES_128_GCM_SHA256", bytes.Repeat([]byte{0x99}, 32)))
	if err := b.Abort("session-1"); err != nil {
		t.Fatalf("Abort failed: %v", err)
	}
	if err := b.Abort("session-1"); err != nil {
		t.Fatalf("repeated Abort failed: %v", err)
	}
	if _, err := b.ConfirmBinding("session-1"); !errors.Is(err, impl.ErrAuthenticationFailed) {
		t.Fatalf("confirm after abort error = %v, want ErrAuthenticationFailed", err)
	}
	if err := b.VerifyBinding("session-1", []byte("binding")); !errors.Is(err, impl.ErrAuthenticationFailed) {
		t.Fatalf("verify after abort error = %v, want ErrAuthenticationFailed", err)
	}
	if err := b.Abort("session-ghost"); !errors.Is(err, impl.ErrSessionNotFound) {
		t.Fatalf("unknown abort error = %v, want ErrSessionNotFound", err)
	}
	if stats := b.Stats(); stats.Failed != 1 {
		t.Fatalf("stats = %+v, want one failed session", stats)
	}
}

func TestBindingsAreSessionScoped(t *testing.T) {
	b := newEapRegistry(4)
	emsk := bytes.Repeat([]byte{0xab}, 32)
	first := mustBindEap(t, b, "session-1", "alice@example.test", eapHandshake("alice@example.test", "TLS_AES_128_GCM_SHA256", emsk))
	second := mustBindEap(t, b, "session-2", "alice@example.test", eapHandshake("alice@example.test", "TLS_AES_128_GCM_SHA256", emsk))
	if bytes.Equal(first.Binding, second.Binding) {
		t.Fatal("two sessions exported the same binding value")
	}
	if _, err := b.ConfirmBinding("session-1"); err != nil {
		t.Fatalf("ConfirmBinding(session-1) failed: %v", err)
	}
	if _, err := b.ConfirmBinding("session-2"); err != nil {
		t.Fatalf("ConfirmBinding(session-2) failed: %v", err)
	}
	if err := b.VerifyBinding("session-1", second.Binding); !errors.Is(err, impl.ErrBindingMismatch) {
		t.Fatalf("cross-session binding error = %v, want ErrBindingMismatch", err)
	}
	if err := b.VerifyBinding("session-1", first.Binding); err != nil {
		t.Fatalf("own binding failed: %v", err)
	}
}

func TestConcurrentConfirmBinding(t *testing.T) {
	b := newEapRegistry(4)
	mustBindEap(t, b, "session-1", "alice@example.test", eapHandshake("alice@example.test", "TLS_AES_128_GCM_SHA256", bytes.Repeat([]byte{0xcd}, 32)))

	const workers = 16
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := b.ConfirmBinding("session-1")
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent confirmation error = %v, want nil", err)
		}
	}
	if got, _ := b.Session("session-1"); got.State != impl.EapPassed {
		t.Fatalf("session = %+v, want passed", got)
	}
	if stats := b.Stats(); stats.Passed != 1 {
		t.Fatalf("passed count = %d, want 1", stats.Passed)
	}
}

func TestSnapshotRestorePreservesHistory(t *testing.T) {
	b := newEapRegistry(4)
	session := mustPassEap(t, b, "session-1", "alice@example.test", eapHandshake("alice@example.test", "TLS_AES_128_GCM_SHA256", bytes.Repeat([]byte{0xde}, 32)))
	oldBinding := append([]byte(nil), session.Binding...)
	renewed, err := b.Renegotiate("session-1", eapHandshake("alice@example.test", "TLS_AES_256_GCM_SHA384", bytes.Repeat([]byte{0xef}, 32)))
	if err != nil {
		t.Fatalf("Renegotiate failed: %v", err)
	}
	before := b.Stats()
	data, err := b.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewEapMskBinding(impl.EapConfig{MaxSessions: 9})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if !reflect.DeepEqual(restored.Config(), b.Config()) {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), b.Config())
	}
	if after := restored.Stats(); after != before {
		t.Fatalf("restored stats = %+v, want %+v", after, before)
	}
	got, ok := restored.Session("session-1")
	if !ok || got.Generation != 2 || got.State != impl.EapBindingReady {
		t.Fatalf("restored session = %+v/%v, want generation 2 binding ready", got, ok)
	}
	if !bytes.Equal(got.Binding, renewed.Binding) {
		t.Fatalf("restored binding differs from the latest value")
	}
	if err := restored.VerifyBinding("session-1", oldBinding); !errors.Is(err, impl.ErrBindingStale) {
		t.Fatalf("old binding after restore error = %v, want ErrBindingStale", err)
	}
	if err := restored.VerifyBinding("session-1", got.Binding); err != nil {
		t.Fatalf("current binding after restore failed: %v", err)
	}
	if _, err := restored.ConfirmBinding("session-1"); err != nil {
		t.Fatalf("confirmation after restore failed: %v", err)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	b := newEapRegistry(4)
	session := mustBindEap(t, b, "session-1", "alice@example.test", eapHandshake("alice@example.test", "TLS_AES_128_GCM_SHA256", bytes.Repeat([]byte{0xfa}, 32)))
	if err := b.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil snapshot error = %v, want ErrBadSnapshot", err)
	}
	if err := b.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("garbage snapshot error = %v, want ErrBadSnapshot", err)
	}
	got, ok := b.Session("session-1")
	if !ok || got.State != impl.EapBindingReady {
		t.Fatalf("session after failed restore = %+v/%v, want binding ready", got, ok)
	}
	if err := b.VerifyBinding("session-1", session.Binding); err != nil {
		t.Fatalf("binding after failed restore failed: %v", err)
	}
}

func TestStatsAndClock(t *testing.T) {
	b := newEapRegistry(3)
	if got := b.Config().MaxSessions; got != 3 {
		t.Fatalf("config max sessions = %d, want 3", got)
	}
	mustBindEap(t, b, "session-1", "alice@example.test", eapHandshake("alice@example.test", "TLS_AES_128_GCM_SHA256", bytes.Repeat([]byte{0x11}, 32)))
	mustStartEap(t, b, "session-2", "bob@example.test")
	if _, err := b.CompleteTLSHandshake("session-2", eapHandshake("carol@example.test", "TLS_AES_128_GCM_SHA256", bytes.Repeat([]byte{0x12}, 32))); !errors.Is(err, impl.ErrAuthenticationFailed) {
		t.Fatalf("mismatch error = %v, want ErrAuthenticationFailed", err)
	}
	stats := b.Stats()
	if stats.Sessions != 2 || stats.BindingReady != 1 || stats.Failed != 1 || stats.Passed != 0 || stats.Renegotiations != 0 {
		t.Fatalf("stats = %+v, want one ready and one failed session", stats)
	}
	later := eapNow.Add(45 * time.Minute)
	b.SetNow(later)
	session := mustStartEap(t, b, "session-3", "dave@example.test")
	if !session.CreatedAt.Equal(later) {
		t.Fatalf("created at = %v, want %v", session.CreatedAt, later)
	}
}
