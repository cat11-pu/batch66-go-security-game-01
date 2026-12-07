package task

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch66-go-safety-auth-17"
)

var scopeNow = time.Date(2026, 9, 14, 10, 0, 0, 0, time.UTC)

func testAccessKey() impl.AccessKey {
	return impl.AccessKey{
		KeyID:         "AKIA-1",
		Regions:       []string{"eu-west-1", "eu-central-1"},
		Services:      []string{"storage", "compute"},
		SignedHeaders: []string{"host", "x-amz-date"},
		NotBefore:     scopeNow.Add(-24 * time.Hour),
		NotAfter:      scopeNow.Add(24 * time.Hour),
	}
}

func newScopeBinder(skew time.Duration) *impl.Sigv4ScopeBinder {
	b := impl.NewSigv4ScopeBinder(impl.ScopeConfig{MaxClockSkew: skew})
	b.SetNow(scopeNow)
	return b
}

func shaHex(body []byte) string {
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:])
}

func scopeRequest(keyID string, body []byte) impl.SignedRequest {
	return impl.SignedRequest{
		KeyID:          keyID,
		Region:         "eu-west-1",
		Service:        "storage",
		ScopeDate:      "20260914",
		Date:           scopeNow,
		SignatureValid: true,
		SignedHeaders:  []string{"host", "x-amz-date"},
		Headers: []impl.Header{
			{Name: "host", Value: "api.example"},
			{Name: "x-amz-date", Value: "20260914T100000Z"},
		},
		PayloadDigest: shaHex(body),
		Body:          body,
	}
}

func TestRegisterKeyValidatesFields(t *testing.T) {
	b := newScopeBinder(5 * time.Minute)
	valid := testAccessKey()
	bad := make([]impl.AccessKey, 0, 6)
	key := valid
	key.KeyID = ""
	bad = append(bad, key)
	key = valid
	key.Regions = nil
	bad = append(bad, key)
	key = valid
	key.Services = []string{""}
	bad = append(bad, key)
	key = valid
	key.SignedHeaders = nil
	bad = append(bad, key)
	key = valid
	key.SignedHeaders = []string{" "}
	bad = append(bad, key)
	key = valid
	key.NotAfter = valid.NotBefore.Add(-time.Hour)
	bad = append(bad, key)
	for _, candidate := range bad {
		if err := b.RegisterKey(candidate); !errors.Is(err, impl.ErrInvalidRequest) {
			t.Fatalf("RegisterKey(%+v) = %v, want ErrInvalidRequest", candidate, err)
		}
	}
	if err := b.RegisterKey(valid); err != nil {
		t.Fatalf("RegisterKey(valid) failed: %v", err)
	}
	stored, ok := b.LookupKey("AKIA-1")
	if !ok || len(stored.Regions) != 2 || stored.Revoked {
		t.Fatalf("LookupKey = %+v/%v, want the registered key", stored, ok)
	}
	if stats := b.Stats(); stats.Keys != 1 {
		t.Fatalf("stats = %+v, want one key", stats)
	}
}

func TestRegisterKeyRejectsDuplicate(t *testing.T) {
	b := newScopeBinder(5 * time.Minute)
	key := testAccessKey()
	if err := b.RegisterKey(key); err != nil {
		t.Fatalf("RegisterKey failed: %v", err)
	}
	key.Services = []string{"storage"}
	if err := b.RegisterKey(key); !errors.Is(err, impl.ErrKeyExists) {
		t.Fatalf("duplicate key error = %v, want ErrKeyExists", err)
	}
	if stats := b.Stats(); stats.Keys != 1 {
		t.Fatalf("stats = %+v, want one key", stats)
	}
}

func TestVerifyRejectsSignatureKeyAndRevocation(t *testing.T) {
	b := newScopeBinder(5 * time.Minute)
	body := []byte("payload")
	if _, err := b.Verify(scopeRequest("AKIA-ghost", body)); !errors.Is(err, impl.ErrKeyNotFound) {
		t.Fatalf("unknown key error = %v, want ErrKeyNotFound", err)
	}
	if err := b.RegisterKey(testAccessKey()); err != nil {
		t.Fatalf("RegisterKey failed: %v", err)
	}
	req := scopeRequest("AKIA-1", body)
	req.SignatureValid = false
	if _, err := b.Verify(req); !errors.Is(err, impl.ErrSignatureInvalid) {
		t.Fatalf("invalid signature error = %v, want ErrSignatureInvalid", err)
	}
	if err := b.RevokeKey("AKIA-ghost"); !errors.Is(err, impl.ErrKeyNotFound) {
		t.Fatalf("unknown revoke error = %v, want ErrKeyNotFound", err)
	}
	if err := b.RevokeKey("AKIA-1"); err != nil {
		t.Fatalf("RevokeKey failed: %v", err)
	}
	if err := b.RevokeKey("AKIA-1"); err != nil {
		t.Fatalf("idempotent revoke failed: %v", err)
	}
	if _, err := b.Verify(scopeRequest("AKIA-1", body)); !errors.Is(err, impl.ErrKeyRevoked) {
		t.Fatalf("revoked key error = %v, want ErrKeyRevoked", err)
	}
	if stored, ok := b.LookupKey("AKIA-1"); !ok || !stored.Revoked {
		t.Fatalf("LookupKey after revoke = %+v/%v, want a revoked key", stored, ok)
	}
	if stats := b.Stats(); stats.Revoked != 1 || stats.Rejected != 3 {
		t.Fatalf("stats = %+v, want one revoked key and three rejections", stats)
	}
}

func TestVerifyRejectsClockSkewAndKeyWindow(t *testing.T) {
	b := newScopeBinder(5 * time.Minute)
	if err := b.RegisterKey(testAccessKey()); err != nil {
		t.Fatalf("RegisterKey failed: %v", err)
	}
	body := []byte("payload")
	req := scopeRequest("AKIA-1", body)
	req.Date = scopeNow.Add(-10 * time.Minute)
	if _, err := b.Verify(req); !errors.Is(err, impl.ErrClockSkew) {
		t.Fatalf("skewed request error = %v, want ErrClockSkew", err)
	}
	req = scopeRequest("AKIA-1", body)
	req.Date = scopeNow.Add(-25 * time.Hour)
	req.ScopeDate = "20260913"
	if _, err := b.Verify(req); !errors.Is(err, impl.ErrKeyWindow) {
		t.Fatalf("request before key window error = %v, want ErrKeyWindow", err)
	}
	req = scopeRequest("AKIA-1", body)
	req.Date = scopeNow.Add(25 * time.Hour)
	req.ScopeDate = "20260915"
	if _, err := b.Verify(req); !errors.Is(err, impl.ErrKeyWindow) {
		t.Fatalf("request after key window error = %v, want ErrKeyWindow", err)
	}
	skewFree := newScopeBinder(0)
	skewFree.SetNow(scopeNow.Add(40 * time.Hour))
	if err := skewFree.RegisterKey(testAccessKey()); err != nil {
		t.Fatalf("RegisterKey on skew free binder failed: %v", err)
	}
	if _, err := skewFree.Verify(scopeRequest("AKIA-1", body)); err != nil {
		t.Fatalf("skew free verification failed: %v", err)
	}
}

func TestVerifyRejectsRegionOutsideKeyScope(t *testing.T) {
	b := newScopeBinder(5 * time.Minute)
	if err := b.RegisterKey(testAccessKey()); err != nil {
		t.Fatalf("RegisterKey failed: %v", err)
	}
	body := []byte("payload")
	req := scopeRequest("AKIA-1", body)
	req.Region = "eu-north-1"
	if _, err := b.Verify(req); !errors.Is(err, impl.ErrRegionOutOfScope) {
		t.Fatalf("outside region error = %v, want ErrRegionOutOfScope", err)
	}
	req = scopeRequest("AKIA-1", body)
	req.Region = "eu-north-1"
	req.Headers = append(req.Headers, impl.Header{Name: "x-scope-region", Value: "eu-west-1"})
	if _, err := b.Verify(req); !errors.Is(err, impl.ErrRegionOutOfScope) {
		t.Fatalf("header declared region error = %v, want ErrRegionOutOfScope", err)
	}
	req = scopeRequest("AKIA-1", body)
	req.Region = "eu-central-1"
	if _, err := b.Verify(req); err != nil {
		t.Fatalf("registered second region failed: %v", err)
	}
}

func TestVerifyRejectsServiceOutsideKeyScope(t *testing.T) {
	b := newScopeBinder(5 * time.Minute)
	if err := b.RegisterKey(testAccessKey()); err != nil {
		t.Fatalf("RegisterKey failed: %v", err)
	}
	body := []byte("payload")
	req := scopeRequest("AKIA-1", body)
	req.Service = "messaging"
	if _, err := b.Verify(req); !errors.Is(err, impl.ErrServiceOutOfScope) {
		t.Fatalf("outside service error = %v, want ErrServiceOutOfScope", err)
	}
	req = scopeRequest("AKIA-1", body)
	req.Service = "compute"
	if _, err := b.Verify(req); err != nil {
		t.Fatalf("registered second service failed: %v", err)
	}
}

func TestVerifyRejectsSignedHeaderMismatch(t *testing.T) {
	b := newScopeBinder(5 * time.Minute)
	if err := b.RegisterKey(testAccessKey()); err != nil {
		t.Fatalf("RegisterKey failed: %v", err)
	}
	body := []byte("payload")
	missing := scopeRequest("AKIA-1", body)
	missing.SignedHeaders = []string{"host"}
	if _, err := b.Verify(missing); !errors.Is(err, impl.ErrSignedHeadersMismatch) {
		t.Fatalf("missing signed header error = %v, want ErrSignedHeadersMismatch", err)
	}
	extra := scopeRequest("AKIA-1", body)
	extra.SignedHeaders = []string{"host", "x-amz-date", "x-extra"}
	extra.Headers = append(extra.Headers, impl.Header{Name: "x-extra", Value: "v"})
	if _, err := b.Verify(extra); !errors.Is(err, impl.ErrSignedHeadersMismatch) {
		t.Fatalf("extra signed header error = %v, want ErrSignedHeadersMismatch", err)
	}
	emptyValue := scopeRequest("AKIA-1", body)
	emptyValue.Headers[0].Value = "   "
	if _, err := b.Verify(emptyValue); !errors.Is(err, impl.ErrSignedHeadersMismatch) {
		t.Fatalf("empty signed header value error = %v, want ErrSignedHeadersMismatch", err)
	}
}

func TestVerifyRejectsPayloadDigestMismatch(t *testing.T) {
	b := newScopeBinder(5 * time.Minute)
	if err := b.RegisterKey(testAccessKey()); err != nil {
		t.Fatalf("RegisterKey failed: %v", err)
	}
	body := []byte("payload")
	tampered := scopeRequest("AKIA-1", body)
	tampered.Body = []byte("tampered")
	if _, err := b.Verify(tampered); !errors.Is(err, impl.ErrPayloadDigestMismatch) {
		t.Fatalf("tampered body error = %v, want ErrPayloadDigestMismatch", err)
	}
	missing := scopeRequest("AKIA-1", body)
	missing.PayloadDigest = ""
	if _, err := b.Verify(missing); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("missing digest error = %v, want ErrInvalidRequest", err)
	}
	emptyBody := scopeRequest("AKIA-1", nil)
	if _, err := b.Verify(emptyBody); err != nil {
		t.Fatalf("empty body with its real digest failed: %v", err)
	}
	emptyWithoutDigest := scopeRequest("AKIA-1", nil)
	emptyWithoutDigest.PayloadDigest = ""
	if _, err := b.Verify(emptyWithoutDigest); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty body without digest error = %v, want ErrInvalidRequest", err)
	}
}

func TestPayloadDigestHelper(t *testing.T) {
	b := newScopeBinder(5 * time.Minute)
	if got := b.PayloadDigest([]byte("hello")); got != "2cf24dba5fb0a30e26e83b2ac5b9e29e1b161e5c1fa7425e73043362938b9824" {
		t.Fatalf("PayloadDigest(hello) = %q", got)
	}
	const emptyDigest = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
	if got := b.PayloadDigest(nil); got != emptyDigest {
		t.Fatalf("PayloadDigest(nil) = %q, want %q", got, emptyDigest)
	}
	if got := b.PayloadDigest([]byte{}); got != emptyDigest {
		t.Fatalf("PayloadDigest(empty) = %q, want %q", got, emptyDigest)
	}
}

func TestSessionTokenMustNarrowScope(t *testing.T) {
	b := newScopeBinder(5 * time.Minute)
	if err := b.RegisterKey(testAccessKey()); err != nil {
		t.Fatalf("RegisterKey failed: %v", err)
	}
	widenedService := impl.SessionToken{
		TokenID:  "tok-1",
		KeyID:    "AKIA-1",
		Services: []string{"messaging"},
		NotAfter: scopeNow.Add(time.Hour),
	}
	if err := b.RegisterToken(widenedService); !errors.Is(err, impl.ErrTokenScopeWiden) {
		t.Fatalf("widened service token error = %v, want ErrTokenScopeWiden", err)
	}
	lateExpiry := impl.SessionToken{
		TokenID:  "tok-1",
		KeyID:    "AKIA-1",
		Regions:  []string{"eu-west-1"},
		Services: []string{"storage"},
		NotAfter: scopeNow.Add(48 * time.Hour),
	}
	if err := b.RegisterToken(lateExpiry); !errors.Is(err, impl.ErrTokenScopeWiden) {
		t.Fatalf("late expiry token error = %v, want ErrTokenScopeWiden", err)
	}
	narrow := impl.SessionToken{
		TokenID:  "tok-1",
		KeyID:    "AKIA-1",
		Regions:  []string{"eu-west-1"},
		Services: []string{"storage"},
		NotAfter: scopeNow.Add(time.Hour),
	}
	if err := b.RegisterToken(narrow); err != nil {
		t.Fatalf("narrowed token registration failed: %v", err)
	}
	body := []byte("payload")
	req := scopeRequest("AKIA-1", body)
	req.TokenID = "tok-1"
	if _, err := b.Verify(req); err != nil {
		t.Fatalf("token verification failed: %v", err)
	}
	req = scopeRequest("AKIA-1", body)
	req.TokenID = "tok-1"
	req.Region = "eu-central-1"
	if _, err := b.Verify(req); !errors.Is(err, impl.ErrRegionOutOfScope) {
		t.Fatalf("token widened region error = %v, want ErrRegionOutOfScope", err)
	}
	req = scopeRequest("AKIA-1", body)
	req.TokenID = "tok-1"
	req.Service = "compute"
	if _, err := b.Verify(req); !errors.Is(err, impl.ErrServiceOutOfScope) {
		t.Fatalf("token widened service error = %v, want ErrServiceOutOfScope", err)
	}
}

func TestVerifyRejectsUnknownOrExpiredToken(t *testing.T) {
	b := newScopeBinder(5 * time.Minute)
	if err := b.RegisterKey(testAccessKey()); err != nil {
		t.Fatalf("RegisterKey failed: %v", err)
	}
	token := impl.SessionToken{
		TokenID:  "tok-1",
		KeyID:    "AKIA-1",
		Regions:  []string{"eu-west-1"},
		Services: []string{"storage"},
		NotAfter: scopeNow.Add(time.Hour),
	}
	if err := b.RegisterToken(token); err != nil {
		t.Fatalf("RegisterToken failed: %v", err)
	}
	body := []byte("payload")
	unknown := scopeRequest("AKIA-1", body)
	unknown.TokenID = "tok-missing"
	if _, err := b.Verify(unknown); !errors.Is(err, impl.ErrTokenNotFound) {
		t.Fatalf("unknown token error = %v, want ErrTokenNotFound", err)
	}
	late := scopeRequest("AKIA-1", body)
	late.TokenID = "tok-1"
	late.Date = scopeNow.Add(2 * time.Hour)
	b.SetNow(late.Date)
	if _, err := b.Verify(late); !errors.Is(err, impl.ErrTokenExpired) {
		t.Fatalf("expired token error = %v, want ErrTokenExpired", err)
	}
}

func TestVerifyAcceptsValidRequest(t *testing.T) {
	b := newScopeBinder(5 * time.Minute)
	if err := b.RegisterKey(testAccessKey()); err != nil {
		t.Fatalf("RegisterKey failed: %v", err)
	}
	body := []byte("payload")
	verdict, err := b.Verify(scopeRequest("AKIA-1", body))
	if err != nil {
		t.Fatalf("Verify failed: %v", err)
	}
	if verdict.KeyID != "AKIA-1" || verdict.Region != "eu-west-1" || verdict.Service != "storage" {
		t.Fatalf("verdict = %+v, want the registered key scope", verdict)
	}
	if verdict.PayloadDigest != shaHex(body) {
		t.Fatalf("verdict digest = %q, want %q", verdict.PayloadDigest, shaHex(body))
	}
	if len(verdict.SignedHeaders) != 2 {
		t.Fatalf("verdict signed headers = %v, want two names", verdict.SignedHeaders)
	}
	if stats := b.Stats(); stats.Keys != 1 || stats.Accepted != 1 || stats.Rejected != 0 {
		t.Fatalf("stats = %+v, want one key and one acceptance", stats)
	}
}

func TestConcurrentVerifyCounts(t *testing.T) {
	b := newScopeBinder(5 * time.Minute)
	if err := b.RegisterKey(testAccessKey()); err != nil {
		t.Fatalf("RegisterKey failed: %v", err)
	}
	body := []byte("payload")

	const workers = 32
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := b.Verify(scopeRequest("AKIA-1", body))
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent verify error = %v, want nil", err)
		}
	}
	if stats := b.Stats(); stats.Accepted != workers || stats.Rejected != 0 {
		t.Fatalf("stats = %+v, want %d acceptances", stats, workers)
	}
}

func TestSnapshotRestorePreservesScopeState(t *testing.T) {
	b := newScopeBinder(5 * time.Minute)
	if err := b.RegisterKey(testAccessKey()); err != nil {
		t.Fatalf("RegisterKey failed: %v", err)
	}
	second := testAccessKey()
	second.KeyID = "AKIA-2"
	if err := b.RegisterKey(second); err != nil {
		t.Fatalf("RegisterKey(AKIA-2) failed: %v", err)
	}
	if err := b.RevokeKey("AKIA-2"); err != nil {
		t.Fatalf("RevokeKey failed: %v", err)
	}
	token := impl.SessionToken{
		TokenID:  "tok-1",
		KeyID:    "AKIA-1",
		Regions:  []string{"eu-west-1"},
		Services: []string{"storage"},
		NotAfter: scopeNow.Add(time.Hour),
	}
	if err := b.RegisterToken(token); err != nil {
		t.Fatalf("RegisterToken failed: %v", err)
	}
	body := []byte("payload")
	req := scopeRequest("AKIA-1", body)
	req.TokenID = "tok-1"
	if _, err := b.Verify(req); err != nil {
		t.Fatalf("Verify with token failed: %v", err)
	}
	before := b.Stats()
	data, err := b.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newScopeBinder(5 * time.Minute)
	restored.SetNow(scopeNow)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != b.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), b.Config())
	}
	if restored.Stats() != before {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), before)
	}
	if stored, ok := restored.LookupKey("AKIA-2"); !ok || !stored.Revoked {
		t.Fatalf("restored AKIA-2 = %+v/%v, want a revoked key", stored, ok)
	}
	if _, err := restored.Verify(scopeRequest("AKIA-2", body)); !errors.Is(err, impl.ErrKeyRevoked) {
		t.Fatalf("restored revoked key error = %v, want ErrKeyRevoked", err)
	}
	again := scopeRequest("AKIA-1", body)
	again.TokenID = "tok-1"
	if _, err := restored.Verify(again); err != nil {
		t.Fatalf("restored token verification failed: %v", err)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	b := newScopeBinder(5 * time.Minute)
	if err := b.RegisterKey(testAccessKey()); err != nil {
		t.Fatalf("RegisterKey failed: %v", err)
	}
	before := b.Stats()
	for _, data := range [][]byte{[]byte("not-a-snapshot"), nil} {
		if err := b.Restore(data); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(%q) error = %v, want ErrBadSnapshot", data, err)
		}
	}
	if b.Stats() != before {
		t.Fatalf("stats after bad restore = %+v, want %+v", b.Stats(), before)
	}
	if _, err := b.Verify(scopeRequest("AKIA-1", []byte("payload"))); err != nil {
		t.Fatalf("verification after bad restore failed: %v", err)
	}
}
