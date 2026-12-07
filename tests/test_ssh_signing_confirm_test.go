package task

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch66-go-safety-auth-19"
)

var signNow = time.Date(2026, 9, 14, 11, 0, 0, 0, time.UTC)

func signingDigest(label string) string {
	sum := sha256.Sum256([]byte(label))
	return hex.EncodeToString(sum[:])
}

func testSigningKey() impl.SigningKey {
	return impl.SigningKey{
		KeyID:       "key-1",
		Fingerprint: "SHA256:sign-1",
		NotBefore:   signNow.Add(-time.Hour),
		NotAfter:    signNow.Add(2 * time.Hour),
		MaxUses:     0,
	}
}

func newSigner(window time.Duration, maxPerKey int) *impl.SshSigningConfirm {
	s := impl.NewSshSigningConfirm(impl.SigningConfig{ConfirmWindow: window, MaxSignaturesPerKey: maxPerKey})
	s.SetNow(signNow)
	return s
}

func signingRequest(id, session, digest string) impl.SignRequest {
	return impl.SignRequest{RequestID: id, KeyID: "key-1", SessionID: session, Digest: digest}
}

func TestRegisterKeyValidatesFields(t *testing.T) {
	s := newSigner(0, 0)
	valid := testSigningKey()
	bad := make([]impl.SigningKey, 0, 4)
	key := valid
	key.KeyID = ""
	bad = append(bad, key)
	key = valid
	key.Fingerprint = " "
	bad = append(bad, key)
	key = valid
	key.MaxUses = -1
	bad = append(bad, key)
	key = valid
	key.NotAfter = valid.NotBefore.Add(-time.Minute)
	bad = append(bad, key)
	for _, candidate := range bad {
		if err := s.RegisterKey(candidate); !errors.Is(err, impl.ErrInvalidRequest) {
			t.Fatalf("RegisterKey(%+v) = %v, want ErrInvalidRequest", candidate, err)
		}
	}
	if err := s.RegisterKey(valid); err != nil {
		t.Fatalf("RegisterKey(valid) failed: %v", err)
	}
	if err := s.RegisterKey(valid); !errors.Is(err, impl.ErrKeyExists) {
		t.Fatalf("duplicate key error = %v, want ErrKeyExists", err)
	}
	stored, ok := s.LookupKey("key-1")
	if !ok || stored.Fingerprint != "SHA256:sign-1" {
		t.Fatalf("LookupKey = %+v/%v, want the registered key", stored, ok)
	}
	if stats := s.Stats(); stats.Keys != 1 {
		t.Fatalf("stats = %+v, want one key", stats)
	}
}

func TestSubmitValidatesRequestAndKey(t *testing.T) {
	s := newSigner(0, 0)
	if err := s.RegisterKey(testSigningKey()); err != nil {
		t.Fatalf("RegisterKey failed: %v", err)
	}
	digest := signingDigest("data-1")
	bad := []impl.SignRequest{
		{KeyID: "key-1", SessionID: "sess-1", Digest: digest},
		{RequestID: "r1", KeyID: "key-1", Digest: digest},
		{RequestID: "r1", KeyID: "key-1", SessionID: "sess-1", Digest: "abc"},
		{RequestID: "r1", KeyID: "key-missing", SessionID: "sess-1", Digest: digest},
	}
	for _, req := range bad {
		if _, err := s.Submit(req); !errors.Is(err, impl.ErrInvalidRequest) && !errors.Is(err, impl.ErrKeyNotFound) {
			t.Fatalf("Submit(%+v) = %v, want ErrInvalidRequest or ErrKeyNotFound", req, err)
		}
	}
	expired := newSigner(0, 0)
	expiredKey := testSigningKey()
	expiredKey.NotBefore = signNow.Add(-2 * time.Hour)
	expiredKey.NotAfter = signNow.Add(-time.Minute)
	if err := expired.RegisterKey(expiredKey); err != nil {
		t.Fatalf("RegisterKey(expired) failed: %v", err)
	}
	if _, err := expired.Submit(signingRequest("r1", "sess-1", digest)); !errors.Is(err, impl.ErrKeyExpired) {
		t.Fatalf("expired key submit error = %v, want ErrKeyExpired", err)
	}
	pending, err := s.Submit(signingRequest("r1", "sess-1", digest))
	if err != nil {
		t.Fatalf("Submit failed: %v", err)
	}
	if pending.RequestID != "r1" || pending.SessionID != "sess-1" || pending.Digest != digest || pending.Signed {
		t.Fatalf("pending = %+v, want the stored request", pending)
	}
	if !pending.SubmittedAt.Equal(signNow) {
		t.Fatalf("submitted at = %v, want %v", pending.SubmittedAt, signNow)
	}
	if stats := s.Stats(); stats.Requests != 1 || stats.Pending != 1 {
		t.Fatalf("stats = %+v, want one pending request", stats)
	}
}

func TestSubmitRejectsDuplicateRequest(t *testing.T) {
	s := newSigner(0, 0)
	if err := s.RegisterKey(testSigningKey()); err != nil {
		t.Fatalf("RegisterKey failed: %v", err)
	}
	digest := signingDigest("data-1")
	if _, err := s.Submit(signingRequest("r1", "sess-1", digest)); err != nil {
		t.Fatalf("first Submit failed: %v", err)
	}
	if _, err := s.Submit(signingRequest("r1", "sess-1", signingDigest("data-2"))); !errors.Is(err, impl.ErrRequestExists) {
		t.Fatalf("duplicate submit error = %v, want ErrRequestExists", err)
	}
	if stats := s.Stats(); stats.Requests != 1 || stats.Pending != 1 {
		t.Fatalf("stats = %+v, want one pending request", stats)
	}
}

func TestLookupRequestOnlyReportsUnsigned(t *testing.T) {
	s := newSigner(0, 0)
	if err := s.RegisterKey(testSigningKey()); err != nil {
		t.Fatalf("RegisterKey failed: %v", err)
	}
	if _, ok := s.LookupRequest("r-missing"); ok {
		t.Fatal("LookupRequest reported an unknown request")
	}
	digest := signingDigest("data-1")
	if _, err := s.Submit(signingRequest("r1", "sess-1", digest)); err != nil {
		t.Fatalf("Submit failed: %v", err)
	}
	pending, ok := s.LookupRequest("r1")
	if !ok || pending.Digest != digest {
		t.Fatalf("LookupRequest = %+v/%v, want the pending request", pending, ok)
	}
	confirmation, err := s.Confirm("r1", "sess-1", digest)
	if err != nil {
		t.Fatalf("Confirm failed: %v", err)
	}
	if _, err := s.Sign("r1", confirmation.ConfirmID); err != nil {
		t.Fatalf("Sign failed: %v", err)
	}
	if _, ok := s.LookupRequest("r1"); ok {
		t.Fatal("signed request is still reported as pending")
	}
}

func TestConfirmBindsSessionAndDigest(t *testing.T) {
	s := newSigner(0, 0)
	if err := s.RegisterKey(testSigningKey()); err != nil {
		t.Fatalf("RegisterKey failed: %v", err)
	}
	if _, err := s.Confirm("r-missing", "sess-1", signingDigest("data-1")); !errors.Is(err, impl.ErrRequestNotFound) {
		t.Fatalf("unknown request confirm error = %v, want ErrRequestNotFound", err)
	}
	digest := signingDigest("data-1")
	if _, err := s.Submit(signingRequest("r1", "sess-1", digest)); err != nil {
		t.Fatalf("Submit failed: %v", err)
	}
	if _, err := s.Confirm("r1", "sess-2", digest); !errors.Is(err, impl.ErrConfirmBinding) {
		t.Fatalf("wrong session confirm error = %v, want ErrConfirmBinding", err)
	}
	if _, err := s.Confirm("r1", "sess-1", signingDigest("data-2")); !errors.Is(err, impl.ErrConfirmBinding) {
		t.Fatalf("wrong digest confirm error = %v, want ErrConfirmBinding", err)
	}
	confirmation, err := s.Confirm("r1", "sess-1", digest)
	if err != nil {
		t.Fatalf("matching confirm failed: %v", err)
	}
	if confirmation.ConfirmID == "" || confirmation.RequestID != "r1" || confirmation.Consumed {
		t.Fatalf("confirmation = %+v, want an unused confirmation for r1", confirmation)
	}
	if !confirmation.ConfirmedAt.Equal(signNow) {
		t.Fatalf("confirmed at = %v, want %v", confirmation.ConfirmedAt, signNow)
	}
	if stats := s.Stats(); stats.Confirmations != 1 {
		t.Fatalf("stats = %+v, want one confirmation", stats)
	}
}

func TestConfirmValidatesInputAndSignedState(t *testing.T) {
	s := newSigner(0, 0)
	if err := s.RegisterKey(testSigningKey()); err != nil {
		t.Fatalf("RegisterKey failed: %v", err)
	}
	if _, err := s.Confirm("", "sess-1", signingDigest("data-1")); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank request confirm error = %v, want ErrInvalidRequest", err)
	}
	digest := signingDigest("data-1")
	if _, err := s.Submit(signingRequest("r1", "sess-1", digest)); err != nil {
		t.Fatalf("Submit failed: %v", err)
	}
	confirmation, err := s.Confirm("r1", "sess-1", digest)
	if err != nil {
		t.Fatalf("Confirm failed: %v", err)
	}
	if _, err := s.Sign("r1", confirmation.ConfirmID); err != nil {
		t.Fatalf("Sign failed: %v", err)
	}
	if _, err := s.Confirm("r1", "sess-1", digest); !errors.Is(err, impl.ErrRequestSigned) {
		t.Fatalf("confirm after signing error = %v, want ErrRequestSigned", err)
	}
}

func TestSignRequiresConfirmation(t *testing.T) {
	s := newSigner(0, 0)
	if err := s.RegisterKey(testSigningKey()); err != nil {
		t.Fatalf("RegisterKey failed: %v", err)
	}
	if _, err := s.Sign("", ""); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank sign error = %v, want ErrInvalidRequest", err)
	}
	if _, err := s.Sign("r-missing", "c-missing"); !errors.Is(err, impl.ErrRequestNotFound) {
		t.Fatalf("unknown sign request error = %v, want ErrRequestNotFound", err)
	}
	digest := signingDigest("data-1")
	if _, err := s.Submit(signingRequest("r1", "sess-1", digest)); err != nil {
		t.Fatalf("Submit failed: %v", err)
	}
	if _, err := s.Sign("r1", "c-missing"); !errors.Is(err, impl.ErrConfirmNotFound) {
		t.Fatalf("unknown confirmation error = %v, want ErrConfirmNotFound", err)
	}
}

func TestSignConsumesOneConfirmation(t *testing.T) {
	s := newSigner(0, 0)
	if err := s.RegisterKey(testSigningKey()); err != nil {
		t.Fatalf("RegisterKey failed: %v", err)
	}
	digest := signingDigest("data-1")
	if _, err := s.Submit(signingRequest("r1", "sess-1", digest)); err != nil {
		t.Fatalf("Submit failed: %v", err)
	}
	confirmation, err := s.Confirm("r1", "sess-1", digest)
	if err != nil {
		t.Fatalf("Confirm failed: %v", err)
	}
	signature, err := s.Sign("r1", confirmation.ConfirmID)
	if err != nil {
		t.Fatalf("Sign failed: %v", err)
	}
	if signature.RequestID != "r1" || signature.KeyID != "key-1" || signature.SessionID != "sess-1" || signature.Digest != digest {
		t.Fatalf("signature = %+v, want the request binding", signature)
	}
	if signature.Blob == "" || !signature.CreatedAt.Equal(signNow) {
		t.Fatalf("signature = %+v, want a blob created at %v", signature, signNow)
	}
	if _, err := s.Sign("r1", confirmation.ConfirmID); !errors.Is(err, impl.ErrRequestSigned) {
		t.Fatalf("second sign error = %v, want ErrRequestSigned", err)
	}
	if stats := s.Stats(); stats.Signed != 1 || stats.Pending != 0 {
		t.Fatalf("stats = %+v, want one signature and no pending request", stats)
	}
}

func TestSignRejectsConfirmationForAnotherRequest(t *testing.T) {
	s := newSigner(0, 0)
	if err := s.RegisterKey(testSigningKey()); err != nil {
		t.Fatalf("RegisterKey failed: %v", err)
	}
	firstDigest := signingDigest("data-1")
	secondDigest := signingDigest("data-2")
	if _, err := s.Submit(signingRequest("r1", "sess-1", firstDigest)); err != nil {
		t.Fatalf("Submit(r1) failed: %v", err)
	}
	if _, err := s.Submit(signingRequest("r2", "sess-1", secondDigest)); err != nil {
		t.Fatalf("Submit(r2) failed: %v", err)
	}
	confirmation, err := s.Confirm("r1", "sess-1", firstDigest)
	if err != nil {
		t.Fatalf("Confirm(r1) failed: %v", err)
	}
	if _, err := s.Sign("r2", confirmation.ConfirmID); !errors.Is(err, impl.ErrConfirmBinding) {
		t.Fatalf("cross request sign error = %v, want ErrConfirmBinding", err)
	}
	if _, ok := s.LookupRequest("r2"); !ok {
		t.Fatal("rejected cross request sign consumed r2")
	}
	if _, err := s.Sign("r1", confirmation.ConfirmID); err != nil {
		t.Fatalf("original request sign failed: %v", err)
	}
}

func TestSignRejectsConfirmationForAnotherSession(t *testing.T) {
	s := newSigner(0, 0)
	if err := s.RegisterKey(testSigningKey()); err != nil {
		t.Fatalf("RegisterKey failed: %v", err)
	}
	digest := signingDigest("data-1")
	if _, err := s.Submit(signingRequest("r1", "sess-1", digest)); err != nil {
		t.Fatalf("Submit(r1) failed: %v", err)
	}
	if _, err := s.Submit(signingRequest("r2", "sess-2", digest)); err != nil {
		t.Fatalf("Submit(r2) failed: %v", err)
	}
	confirmation, err := s.Confirm("r1", "sess-1", digest)
	if err != nil {
		t.Fatalf("Confirm(r1) failed: %v", err)
	}
	if _, err := s.Sign("r2", confirmation.ConfirmID); !errors.Is(err, impl.ErrConfirmBinding) {
		t.Fatalf("cross session sign error = %v, want ErrConfirmBinding", err)
	}
	if stats := s.Stats(); stats.Signed != 0 {
		t.Fatalf("stats after rejected sign = %+v, want no signature", stats)
	}
}

func TestSignRejectsExpiredKey(t *testing.T) {
	s := newSigner(0, 0)
	key := testSigningKey()
	key.NotAfter = signNow.Add(time.Hour)
	if err := s.RegisterKey(key); err != nil {
		t.Fatalf("RegisterKey failed: %v", err)
	}
	digest := signingDigest("data-1")
	if _, err := s.Submit(signingRequest("r1", "sess-1", digest)); err != nil {
		t.Fatalf("Submit failed: %v", err)
	}
	confirmation, err := s.Confirm("r1", "sess-1", digest)
	if err != nil {
		t.Fatalf("Confirm failed: %v", err)
	}
	s.SetNow(signNow.Add(2 * time.Hour))
	if _, err := s.Sign("r1", confirmation.ConfirmID); !errors.Is(err, impl.ErrKeyExpired) {
		t.Fatalf("expired key sign error = %v, want ErrKeyExpired", err)
	}
	if stats := s.Stats(); stats.Signed != 0 {
		t.Fatalf("stats = %+v, want no signature", stats)
	}
}

func TestSignHonorsUseBudget(t *testing.T) {
	s := newSigner(0, 0)
	key := testSigningKey()
	key.MaxUses = 2
	if err := s.RegisterKey(key); err != nil {
		t.Fatalf("RegisterKey failed: %v", err)
	}
	signOne := func(requestID, sessionID string) error {
		digest := signingDigest(requestID)
		if _, err := s.Submit(signingRequest(requestID, sessionID, digest)); err != nil {
			return err
		}
		confirmation, err := s.Confirm(requestID, sessionID, digest)
		if err != nil {
			return err
		}
		_, err = s.Sign(requestID, confirmation.ConfirmID)
		return err
	}
	if err := signOne("r1", "sess-1"); err != nil {
		t.Fatalf("first signature failed: %v", err)
	}
	if err := signOne("r2", "sess-1"); err != nil {
		t.Fatalf("second signature failed: %v", err)
	}
	if err := signOne("r3", "sess-1"); !errors.Is(err, impl.ErrKeyBudget) {
		t.Fatalf("third signature error = %v, want ErrKeyBudget", err)
	}
	if stats := s.Stats(); stats.Signed != 2 || stats.Pending != 1 {
		t.Fatalf("stats = %+v, want two signatures and one pending request", stats)
	}
}

func TestConcurrentSignConsumesOneConfirmation(t *testing.T) {
	s := newSigner(0, 0)
	if err := s.RegisterKey(testSigningKey()); err != nil {
		t.Fatalf("RegisterKey failed: %v", err)
	}
	digest := signingDigest("data-1")
	if _, err := s.Submit(signingRequest("r1", "sess-1", digest)); err != nil {
		t.Fatalf("Submit failed: %v", err)
	}
	confirmation, err := s.Confirm("r1", "sess-1", digest)
	if err != nil {
		t.Fatalf("Confirm failed: %v", err)
	}

	const workers = 16
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := s.Sign("r1", confirmation.ConfirmID)
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	successes := 0
	for err := range errs {
		if err == nil {
			successes++
			continue
		}
		if !errors.Is(err, impl.ErrRequestSigned) && !errors.Is(err, impl.ErrConfirmConsumed) {
			t.Fatalf("concurrent sign error = %v, want a benign rejection", err)
		}
	}
	if successes != 1 {
		t.Fatalf("successful signatures = %d, want exactly 1", successes)
	}
	if stats := s.Stats(); stats.Signed != 1 {
		t.Fatalf("stats = %+v, want one signature", stats)
	}
}

func TestSnapshotRestorePreservesSigningState(t *testing.T) {
	s := newSigner(0, 0)
	if err := s.RegisterKey(testSigningKey()); err != nil {
		t.Fatalf("RegisterKey failed: %v", err)
	}
	firstDigest := signingDigest("data-1")
	if _, err := s.Submit(signingRequest("r1", "sess-1", firstDigest)); err != nil {
		t.Fatalf("Submit(r1) failed: %v", err)
	}
	firstConfirmation, err := s.Confirm("r1", "sess-1", firstDigest)
	if err != nil {
		t.Fatalf("Confirm(r1) failed: %v", err)
	}
	if _, err := s.Sign("r1", firstConfirmation.ConfirmID); err != nil {
		t.Fatalf("Sign(r1) failed: %v", err)
	}
	secondDigest := signingDigest("data-2")
	if _, err := s.Submit(signingRequest("r2", "sess-2", secondDigest)); err != nil {
		t.Fatalf("Submit(r2) failed: %v", err)
	}
	secondConfirmation, err := s.Confirm("r2", "sess-2", secondDigest)
	if err != nil {
		t.Fatalf("Confirm(r2) failed: %v", err)
	}
	before := s.Stats()
	data, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newSigner(0, 0)
	restored.SetNow(signNow.Add(time.Minute))
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != s.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), s.Config())
	}
	if restored.Stats() != before {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), before)
	}
	pending, ok := restored.LookupRequest("r2")
	if !ok || pending.Digest != secondDigest {
		t.Fatalf("restored LookupRequest(r2) = %+v/%v, want the pending request", pending, ok)
	}
	if _, ok := restored.LookupRequest("r1"); ok {
		t.Fatal("restored service revived the signed request r1")
	}
	if _, err := restored.Sign("r2", secondConfirmation.ConfirmID); err != nil {
		t.Fatalf("restored sign failed: %v", err)
	}
	if stats := restored.Stats(); stats.Signed != 2 {
		t.Fatalf("stats after restored sign = %+v, want two signatures", stats)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	s := newSigner(0, 0)
	if err := s.RegisterKey(testSigningKey()); err != nil {
		t.Fatalf("RegisterKey failed: %v", err)
	}
	digest := signingDigest("data-1")
	if _, err := s.Submit(signingRequest("r1", "sess-1", digest)); err != nil {
		t.Fatalf("Submit failed: %v", err)
	}
	confirmation, err := s.Confirm("r1", "sess-1", digest)
	if err != nil {
		t.Fatalf("Confirm failed: %v", err)
	}
	before := s.Stats()
	for _, data := range [][]byte{[]byte("not-a-snapshot"), nil} {
		if err := s.Restore(data); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(%q) error = %v, want ErrBadSnapshot", data, err)
		}
	}
	if s.Stats() != before {
		t.Fatalf("stats after bad restore = %+v, want %+v", s.Stats(), before)
	}
	if _, ok := s.LookupRequest("r1"); !ok {
		t.Fatal("bad restore dropped the pending request")
	}
	if _, err := s.Sign("r1", confirmation.ConfirmID); err != nil {
		t.Fatalf("sign after bad restore failed: %v", err)
	}
}
