package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch66-go-safety-auth-15"
)

var cwtNow = time.Date(2026, 10, 15, 14, 0, 0, 0, time.UTC)

func newCwt() *impl.CwtConfirmation {
	c := impl.NewCwtConfirmation(impl.ConfirmationConfig{
		ChallengeWindow: 3 * time.Minute,
		AcceptedModes:   []impl.ConfirmationMode{impl.ModeHolder},
	})
	c.SetNow(cwtNow)
	return c
}

func holderToken() impl.CwtToken {
	return impl.CwtToken{
		TokenID:  "cwt-1",
		Subject:  "subject-1",
		IssuedAt: cwtNow,
		Confirmations: []impl.ConfirmationClaim{
			{Mode: impl.ModeHolder, KeyID: "key-1", PublicKey: "pem-1", ChallengeRequired: true},
		},
	}
}

func registerKey(t *testing.T, c *impl.CwtConfirmation, keyID, publicKey string) {
	t.Helper()
	if err := c.RegisterHolderKey(impl.HolderKey{KeyID: keyID, Subject: "subject-1", PublicKey: publicKey}); err != nil {
		t.Fatalf("RegisterHolderKey(%q) failed: %v", keyID, err)
	}
}

func issueChallenge(t *testing.T, c *impl.CwtConfirmation, token impl.CwtToken) impl.Challenge {
	t.Helper()
	challenge, err := c.IssueChallenge(token)
	if err != nil {
		t.Fatalf("IssueChallenge failed: %v", err)
	}
	return challenge
}

func signToken(t *testing.T, c *impl.CwtConfirmation, token impl.CwtToken, challenge string, covered []string) impl.HolderSignature {
	t.Helper()
	digest, err := c.Digest(token)
	if err != nil {
		t.Fatalf("Digest failed: %v", err)
	}
	return impl.HolderSignature{
		KeyID:       "key-1",
		Challenge:   challenge,
		TokenDigest: digest,
		Covered:     covered,
		Value:       "sig-1",
	}
}

func TestRegisterHolderKeyValidatesAndRejectsConflicts(t *testing.T) {
	c := newCwt()
	if err := c.RegisterHolderKey(impl.HolderKey{KeyID: "", PublicKey: "pem-1"}); !errors.Is(err, impl.ErrInvalidHolderKey) {
		t.Fatalf("blank key id error = %v, want ErrInvalidHolderKey", err)
	}
	if err := c.RegisterHolderKey(impl.HolderKey{KeyID: "key-1", PublicKey: ""}); !errors.Is(err, impl.ErrInvalidHolderKey) {
		t.Fatalf("blank public key error = %v, want ErrInvalidHolderKey", err)
	}
	registerKey(t, c, "key-1", "pem-1")
	if err := c.RegisterHolderKey(impl.HolderKey{KeyID: "key-1", Subject: "subject-1", PublicKey: "pem-1"}); err != nil {
		t.Fatalf("idempotent registration failed: %v", err)
	}
	if err := c.RegisterHolderKey(impl.HolderKey{KeyID: "key-1", Subject: "subject-1", PublicKey: "pem-2"}); !errors.Is(err, impl.ErrKeyConflict) {
		t.Fatalf("conflicting registration error = %v, want ErrKeyConflict", err)
	}
	if stats := c.Stats(); stats.Keys != 1 || stats.RevokedKeys != 0 {
		t.Fatalf("stats = %+v, want one key", stats)
	}
}

func TestRevokeHolderKeyBlocksChallenges(t *testing.T) {
	c := newCwt()
	registerKey(t, c, "key-1", "pem-1")
	if err := c.RevokeHolderKey("key-1"); err != nil {
		t.Fatalf("RevokeHolderKey failed: %v", err)
	}
	if err := c.RevokeHolderKey("key-1"); err != nil {
		t.Fatalf("repeated RevokeHolderKey failed: %v", err)
	}
	if _, err := c.IssueChallenge(holderToken()); !errors.Is(err, impl.ErrKeyRevoked) {
		t.Fatalf("challenge with revoked key error = %v, want ErrKeyRevoked", err)
	}
	if err := c.RevokeHolderKey("key-ghost"); !errors.Is(err, impl.ErrKeyUnknown) {
		t.Fatalf("unknown key revocation error = %v, want ErrKeyUnknown", err)
	}
	if stats := c.Stats(); stats.RevokedKeys != 1 || stats.Challenges != 0 {
		t.Fatalf("stats after revocation = %+v, want one revoked key and no challenge", stats)
	}
}

func TestIssueChallengeBindsTokenAndSubject(t *testing.T) {
	c := newCwt()
	registerKey(t, c, "key-1", "pem-1")
	challenge := issueChallenge(t, c, holderToken())
	if challenge.Value == "" || challenge.Subject != "subject-1" || challenge.TokenID != "cwt-1" {
		t.Fatalf("challenge = %+v, want a value bound to cwt-1/subject-1", challenge)
	}
	if !challenge.IssuedAt.Equal(cwtNow) {
		t.Fatalf("challenge issued at = %v, want %v", challenge.IssuedAt, cwtNow)
	}
	if !challenge.ExpiresAt.Equal(cwtNow.Add(3 * time.Minute)) {
		t.Fatalf("challenge expires at = %v, want %v", challenge.ExpiresAt, cwtNow.Add(3*time.Minute))
	}
	pending, ok := c.PendingChallenge("cwt-1")
	if !ok || pending.Value != challenge.Value {
		t.Fatalf("pending challenge = %+v/%v, want %q", pending, ok, challenge.Value)
	}
	if stats := c.Stats(); stats.Challenges != 1 || stats.PendingChallenges != 1 || stats.Allowed != 0 {
		t.Fatalf("stats = %+v, want one pending challenge", stats)
	}
}

func TestIssueChallengeRejectsTokenWithoutConfirmation(t *testing.T) {
	c := newCwt()
	token := holderToken()
	token.Confirmations = nil
	if _, err := c.IssueChallenge(token); !errors.Is(err, impl.ErrConfirmationMissing) {
		t.Fatalf("token without confirmation error = %v, want ErrConfirmationMissing", err)
	}
	if stats := c.Stats(); stats.Challenges != 0 || stats.PendingChallenges != 0 {
		t.Fatalf("stats after bearer token = %+v, want no challenge", stats)
	}
}

func TestIssueChallengeRejectsUnsupportedMode(t *testing.T) {
	c := newCwt()
	registerKey(t, c, "key-1", "pem-1")
	token := holderToken()
	token.Confirmations[0].Mode = impl.ModeMAC
	if _, err := c.IssueChallenge(token); !errors.Is(err, impl.ErrModeRejected) {
		t.Fatalf("rejected mode error = %v, want ErrModeRejected", err)
	}
	if stats := c.Stats(); stats.Challenges != 0 {
		t.Fatalf("challenges issued = %d, want 0", stats.Challenges)
	}
}

func TestIssueChallengeRejectsUnknownKey(t *testing.T) {
	c := newCwt()
	token := holderToken()
	token.Confirmations[0].KeyID = "key-ghost"
	if _, err := c.IssueChallenge(token); !errors.Is(err, impl.ErrKeyUnknown) {
		t.Fatalf("unknown key error = %v, want ErrKeyUnknown", err)
	}
	if stats := c.Stats(); stats.Challenges != 0 {
		t.Fatalf("challenges issued = %d, want 0", stats.Challenges)
	}
}

func TestPresentValidSignatureAllows(t *testing.T) {
	c := newCwt()
	registerKey(t, c, "key-1", "pem-1")
	token := holderToken()
	challenge := issueChallenge(t, c, token)
	signature := signToken(t, c, token, challenge.Value, []string{impl.CoverChallenge, impl.CoverTokenDigest})
	result, err := c.Present(impl.Presentation{Token: token, Signature: signature})
	if err != nil {
		t.Fatalf("Present failed: %v", err)
	}
	if !result.Allowed || !result.Verified {
		t.Fatalf("present result = %+v, want allowed and verified", result)
	}
	if result.Subject != "subject-1" || result.TokenID != "cwt-1" || result.KeyID != "key-1" {
		t.Fatalf("present result = %+v, want subject-1/cwt-1/key-1", result)
	}
	if _, ok := c.PendingChallenge("cwt-1"); ok {
		t.Fatal("successful presentation left the challenge pending")
	}
	if stats := c.Stats(); stats.Allowed != 1 || stats.PendingChallenges != 0 || stats.Challenges != 1 {
		t.Fatalf("stats after presentation = %+v, want one allowed and no pending challenge", stats)
	}
}

func TestPresentRejectsCoverageMissingChallenge(t *testing.T) {
	c := newCwt()
	registerKey(t, c, "key-1", "pem-1")
	token := holderToken()
	challenge := issueChallenge(t, c, token)
	onlyDigest := signToken(t, c, token, challenge.Value, []string{impl.CoverTokenDigest})
	if _, err := c.Present(impl.Presentation{Token: token, Signature: onlyDigest}); !errors.Is(err, impl.ErrSignatureCoverage) {
		t.Fatalf("signature covering only the digest error = %v, want ErrSignatureCoverage", err)
	}
	emptyCover := signToken(t, c, token, challenge.Value, nil)
	if _, err := c.Present(impl.Presentation{Token: token, Signature: emptyCover}); !errors.Is(err, impl.ErrSignatureCoverage) {
		t.Fatalf("empty coverage error = %v, want ErrSignatureCoverage", err)
	}
	if _, ok := c.PendingChallenge("cwt-1"); !ok {
		t.Fatal("rejected presentation consumed the challenge")
	}
	if stats := c.Stats(); stats.Allowed != 0 || stats.PendingChallenges != 1 {
		t.Fatalf("stats after rejected coverage = %+v, want the challenge pending", stats)
	}
}

func TestPresentRejectsDigestMismatch(t *testing.T) {
	c := newCwt()
	registerKey(t, c, "key-1", "pem-1")
	token := holderToken()
	challenge := issueChallenge(t, c, token)
	other := holderToken()
	other.Subject = "subject-2"
	otherDigest, err := c.Digest(other)
	if err != nil {
		t.Fatalf("Digest of the modified token failed: %v", err)
	}
	signature := signToken(t, c, token, challenge.Value, []string{impl.CoverChallenge, impl.CoverTokenDigest})
	signature.TokenDigest = otherDigest
	if _, err := c.Present(impl.Presentation{Token: token, Signature: signature}); !errors.Is(err, impl.ErrDigestMismatch) {
		t.Fatalf("digest mismatch error = %v, want ErrDigestMismatch", err)
	}
	if _, ok := c.PendingChallenge("cwt-1"); !ok {
		t.Fatal("digest mismatch consumed the challenge")
	}
}

func TestPresentRejectsSignatureKeyMismatch(t *testing.T) {
	c := newCwt()
	registerKey(t, c, "key-1", "pem-1")
	registerKey(t, c, "key-2", "pem-2")
	token := holderToken()
	challenge := issueChallenge(t, c, token)
	signature := signToken(t, c, token, challenge.Value, []string{impl.CoverChallenge, impl.CoverTokenDigest})
	signature.KeyID = "key-2"
	if _, err := c.Present(impl.Presentation{Token: token, Signature: signature}); !errors.Is(err, impl.ErrSignatureKeyMismatch) {
		t.Fatalf("signature key mismatch error = %v, want ErrSignatureKeyMismatch", err)
	}
	if _, ok := c.PendingChallenge("cwt-1"); !ok {
		t.Fatal("signature key mismatch consumed the challenge")
	}
}

func TestPresentRejectsUnknownChallenge(t *testing.T) {
	c := newCwt()
	registerKey(t, c, "key-1", "pem-1")
	token := holderToken()
	issueChallenge(t, c, token)
	signature := signToken(t, c, token, "challenge-ghost", []string{impl.CoverChallenge, impl.CoverTokenDigest})
	if _, err := c.Present(impl.Presentation{Token: token, Signature: signature}); !errors.Is(err, impl.ErrChallengeUnknown) {
		t.Fatalf("unknown challenge error = %v, want ErrChallengeUnknown", err)
	}
}

func TestPresentConsumesChallengeOnce(t *testing.T) {
	c := newCwt()
	registerKey(t, c, "key-1", "pem-1")
	token := holderToken()
	challenge := issueChallenge(t, c, token)
	signature := signToken(t, c, token, challenge.Value, []string{impl.CoverChallenge, impl.CoverTokenDigest})
	presentation := impl.Presentation{Token: token, Signature: signature}
	if result, err := c.Present(presentation); err != nil || !result.Allowed {
		t.Fatalf("first presentation = %+v/%v, want allowed", result, err)
	}
	if _, err := c.Present(presentation); !errors.Is(err, impl.ErrChallengeUsed) {
		t.Fatalf("second presentation error = %v, want ErrChallengeUsed", err)
	}
	if stats := c.Stats(); stats.Allowed != 1 || stats.PendingChallenges != 0 {
		t.Fatalf("stats after repeated presentation = %+v, want one allowed and no pending challenge", stats)
	}
}

func TestSnapshotRestorePreservesChallengeState(t *testing.T) {
	c := newCwt()
	registerKey(t, c, "key-1", "pem-1")
	token := holderToken()
	challenge := issueChallenge(t, c, token)
	digest, err := c.Digest(token)
	if err != nil {
		t.Fatalf("Digest failed: %v", err)
	}
	data, err := c.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newCwt()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	pending, ok := restored.PendingChallenge("cwt-1")
	if !ok || pending.Value != challenge.Value {
		t.Fatalf("restored challenge = %+v/%v, want %q", pending, ok, challenge.Value)
	}
	restoredDigest, err := restored.Digest(token)
	if err != nil {
		t.Fatalf("restored Digest failed: %v", err)
	}
	if restoredDigest != digest {
		t.Fatalf("restored digest = %q, want %q", restoredDigest, digest)
	}
	signature := impl.HolderSignature{
		KeyID:       "key-1",
		Challenge:   pending.Value,
		TokenDigest: restoredDigest,
		Covered:     []string{impl.CoverChallenge, impl.CoverTokenDigest},
		Value:       "sig-1",
	}
	result, err := restored.Present(impl.Presentation{Token: token, Signature: signature})
	if err != nil || !result.Allowed {
		t.Fatalf("presentation after restore = %+v/%v, want allowed", result, err)
	}
	if stats := restored.Stats(); stats.Keys != 1 || stats.Challenges != 1 || stats.Allowed != 1 || stats.PendingChallenges != 0 {
		t.Fatalf("stats after restore = %+v, want one key, one challenge and one allowed", stats)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	c := newCwt()
	registerKey(t, c, "key-1", "pem-1")
	token := holderToken()
	challenge := issueChallenge(t, c, token)
	if err := c.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := c.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	pending, ok := c.PendingChallenge("cwt-1")
	if !ok || pending.Value != challenge.Value {
		t.Fatalf("challenge after bad restore = %+v/%v, want %q", pending, ok, challenge.Value)
	}
	signature := signToken(t, c, token, pending.Value, []string{impl.CoverChallenge, impl.CoverTokenDigest})
	if result, err := c.Present(impl.Presentation{Token: token, Signature: signature}); err != nil || !result.Allowed {
		t.Fatalf("presentation after bad restore = %+v/%v, want allowed", result, err)
	}
}

func TestConcurrentPresentConsumesChallengeOnce(t *testing.T) {
	c := newCwt()
	registerKey(t, c, "key-1", "pem-1")
	token := holderToken()
	challenge := issueChallenge(t, c, token)
	signature := signToken(t, c, token, challenge.Value, []string{impl.CoverChallenge, impl.CoverTokenDigest})
	presentation := impl.Presentation{Token: token, Signature: signature}
	const workers = 16
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := c.Present(presentation)
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	okCount, usedCount := 0, 0
	for err := range errs {
		switch {
		case err == nil:
			okCount++
		case errors.Is(err, impl.ErrChallengeUsed):
			usedCount++
		default:
			t.Fatalf("concurrent presentation error = %v, want nil or ErrChallengeUsed", err)
		}
	}
	if okCount != 1 || usedCount != workers-1 {
		t.Fatalf("concurrent presentations = %d allowed and %d used, want 1 and %d", okCount, usedCount, workers-1)
	}
	if stats := c.Stats(); stats.Allowed != 1 || stats.PendingChallenges != 0 {
		t.Fatalf("stats after concurrent presentations = %+v, want one allowed and no pending", stats)
	}
}
