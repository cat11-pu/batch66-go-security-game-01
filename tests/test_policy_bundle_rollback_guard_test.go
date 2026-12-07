package task

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch66-go-safety-other-03"
)

func bundleContentDigest(content string) string {
	sum := sha256.Sum256([]byte(content))
	return hex.EncodeToString(sum[:])
}

func bundleSignature(keyID string, version int, digest string) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s\n%d\n%s", keyID, version, digest)))
	return hex.EncodeToString(sum[:])
}

func makeBundle(version int, content, keyID string) impl.PolicyBundle {
	digest := bundleContentDigest(content)
	return impl.PolicyBundle{
		Version:   version,
		Content:   content,
		Digest:    digest,
		SignerKey: keyID,
		Signature: bundleSignature(keyID, version, digest),
	}
}

func newPolicyGuard(overlap int) *impl.PolicyBundleRollbackGuard {
	return impl.NewPolicyBundleRollbackGuard(impl.GuardConfig{
		MaxTrustRoots:      4,
		OverlapGenerations: overlap,
		MaxBundleSize:      4096,
	})
}

func mustTrustRoot(t *testing.T, g *impl.PolicyBundleRollbackGuard, keyID string, generation int) {
	t.Helper()
	if err := g.RegisterTrustRoot(keyID, generation); err != nil {
		t.Fatalf("RegisterTrustRoot(%q, %d) failed: %v", keyID, generation, err)
	}
}

func mustRotate(t *testing.T, g *impl.PolicyBundleRollbackGuard, generation int) {
	t.Helper()
	if err := g.RotateTrustRoots(generation); err != nil {
		t.Fatalf("RotateTrustRoots(%d) failed: %v", generation, err)
	}
}

func guardWithRoot(t *testing.T, keyID string, overlap int) *impl.PolicyBundleRollbackGuard {
	t.Helper()
	g := newPolicyGuard(overlap)
	mustTrustRoot(t, g, keyID, 1)
	mustRotate(t, g, 1)
	return g
}

func TestRegisterTrustRootValidates(t *testing.T) {
	g := newPolicyGuard(0)
	if err := g.RegisterTrustRoot("", 1); !errors.Is(err, impl.ErrInvalidTrustRoot) {
		t.Fatalf("empty key error = %v, want ErrInvalidTrustRoot", err)
	}
	if err := g.RegisterTrustRoot("key-a", 0); !errors.Is(err, impl.ErrInvalidTrustRoot) {
		t.Fatalf("zero generation error = %v, want ErrInvalidTrustRoot", err)
	}
	mustTrustRoot(t, g, "key-a", 1)
	if err := g.RegisterTrustRoot("key-a", 1); err != nil {
		t.Fatalf("idempotent trust root registration failed: %v", err)
	}
	if err := g.RegisterTrustRoot("key-a", 2); !errors.Is(err, impl.ErrTrustRootConflict) {
		t.Fatalf("conflicting generation error = %v, want ErrTrustRootConflict", err)
	}
}

func TestTrustRootLimit(t *testing.T) {
	g := impl.NewPolicyBundleRollbackGuard(impl.GuardConfig{MaxTrustRoots: 1, MaxBundleSize: 4096})
	mustTrustRoot(t, g, "key-a", 1)
	if err := g.RegisterTrustRoot("key-b", 1); !errors.Is(err, impl.ErrLimitExceeded) {
		t.Fatalf("trust root bound error = %v, want ErrLimitExceeded", err)
	}
	if roots := g.TrustedKeys(); len(roots) != 1 || roots[0].KeyID != "key-a" {
		t.Fatalf("trusted keys = %+v, want only key-a", roots)
	}
}

func TestLoadRejectsMalformedAndOversizedBundle(t *testing.T) {
	g := guardWithRoot(t, "key-a", 0)
	valid := makeBundle(1, "policy-one", "key-a")
	emptyDigest := bundleContentDigest("")
	cases := []impl.PolicyBundle{
		{},
		{Version: 0, Content: "policy-one", Digest: valid.Digest, SignerKey: "key-a", Signature: valid.Signature},
		{Version: 1, Content: "", Digest: emptyDigest, SignerKey: "key-a", Signature: bundleSignature("key-a", 1, emptyDigest)},
		{Version: 1, Content: "policy-one", Digest: "not-a-digest", SignerKey: "key-a", Signature: bundleSignature("key-a", 1, "not-a-digest")},
		{Version: 1, Content: "policy-one", Digest: valid.Digest, SignerKey: "", Signature: valid.Signature},
		{Version: 1, Content: "policy-one", Digest: valid.Digest, SignerKey: "key-a", Signature: ""},
	}
	for i, bundle := range cases {
		if _, err := g.Load(bundle); !errors.Is(err, impl.ErrBadBundle) {
			t.Fatalf("malformed bundle %d error = %v, want ErrBadBundle", i, err)
		}
	}
	if g.Watermark() != 0 {
		t.Fatalf("watermark after malformed bundles = %d, want 0", g.Watermark())
	}
	narrow := impl.NewPolicyBundleRollbackGuard(impl.GuardConfig{MaxTrustRoots: 4, MaxBundleSize: 8})
	mustTrustRoot(t, narrow, "key-a", 1)
	mustRotate(t, narrow, 1)
	if _, err := narrow.Load(makeBundle(1, "policy-content-longer-than-eight", "key-a")); !errors.Is(err, impl.ErrLimitExceeded) {
		t.Fatalf("bundle size error = %v, want ErrLimitExceeded", err)
	}
}

func TestLoadRejectsDigestMismatch(t *testing.T) {
	g := guardWithRoot(t, "key-a", 0)
	bundle := makeBundle(1, "policy-one", "key-a")
	bundle.Digest = bundleContentDigest("policy-two")
	bundle.Signature = bundleSignature("key-a", bundle.Version, bundle.Digest)
	if _, err := g.Load(bundle); !errors.Is(err, impl.ErrDigestMismatch) {
		t.Fatalf("digest mismatch error = %v, want ErrDigestMismatch", err)
	}
}

func TestLoadRejectsUntrustedSigner(t *testing.T) {
	g := guardWithRoot(t, "key-a", 0)
	bundle := makeBundle(1, "policy-one", "key-ghost")
	if _, err := g.Load(bundle); !errors.Is(err, impl.ErrUntrustedSigner) {
		t.Fatalf("untrusted signer error = %v, want ErrUntrustedSigner", err)
	}
}

func TestLoadRejectsBadSignature(t *testing.T) {
	g := guardWithRoot(t, "key-a", 0)
	bundle := makeBundle(1, "policy-one", "key-a")
	bundle.Signature = bundleSignature("key-a", 2, bundle.Digest)
	if _, err := g.Load(bundle); !errors.Is(err, impl.ErrBadSignature) {
		t.Fatalf("bad signature error = %v, want ErrBadSignature", err)
	}
}

func TestLoadAcceptsFirstBundle(t *testing.T) {
	g := guardWithRoot(t, "key-a", 0)
	bundle := makeBundle(1, "policy-one", "key-a")
	result, err := g.Load(bundle)
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if !result.Accepted || result.Version != 1 || result.Digest != bundle.Digest || result.Signer != "key-a" {
		t.Fatalf("load result = %+v, want accepted version 1 signed by key-a", result)
	}
	view, ok := g.Current()
	if !ok || view.Version != 1 || view.Content != "policy-one" || view.Digest != bundle.Digest {
		t.Fatalf("current policy = %+v/%v, want version 1 with policy-one", view, ok)
	}
	if g.Watermark() != 1 {
		t.Fatalf("watermark = %d, want 1", g.Watermark())
	}
}

func TestLoadRejectsRollback(t *testing.T) {
	g := guardWithRoot(t, "key-a", 0)
	if _, err := g.Load(makeBundle(5, "policy-five", "key-a")); err != nil {
		t.Fatalf("initial load failed: %v", err)
	}
	if _, err := g.Load(makeBundle(4, "policy-four", "key-a")); !errors.Is(err, impl.ErrRollback) {
		t.Fatalf("rollback error = %v, want ErrRollback", err)
	}
	if g.Watermark() != 5 {
		t.Fatalf("watermark after rollback = %d, want 5", g.Watermark())
	}
	view, ok := g.Current()
	if !ok || view.Version != 5 || view.Content != "policy-five" {
		t.Fatalf("current after rollback = %+v/%v, want version 5", view, ok)
	}
	if stats := g.Stats(); stats.Rollbacks != 1 || stats.Accepted != 1 {
		t.Fatalf("stats after rollback = %+v, want one rollback and one acceptance", stats)
	}
}

func TestLoadRejectsVersionConflict(t *testing.T) {
	g := guardWithRoot(t, "key-a", 0)
	if _, err := g.Load(makeBundle(3, "policy-a", "key-a")); err != nil {
		t.Fatalf("initial load failed: %v", err)
	}
	if _, err := g.Load(makeBundle(3, "policy-b", "key-a")); !errors.Is(err, impl.ErrVersionConflict) {
		t.Fatalf("version conflict error = %v, want ErrVersionConflict", err)
	}
	view, ok := g.Current()
	if !ok || view.Content != "policy-a" {
		t.Fatalf("current after conflict = %+v/%v, want policy-a", view, ok)
	}
	if stats := g.Stats(); stats.Conflicts != 1 {
		t.Fatalf("conflict counter = %d, want 1", stats.Conflicts)
	}
}

func TestLoadAdvancesWatermark(t *testing.T) {
	g := guardWithRoot(t, "key-a", 0)
	if _, err := g.Load(makeBundle(1, "policy-one", "key-a")); err != nil {
		t.Fatalf("first load failed: %v", err)
	}
	if _, err := g.Load(makeBundle(2, "policy-two", "key-a")); err != nil {
		t.Fatalf("second load failed: %v", err)
	}
	if g.Watermark() != 2 {
		t.Fatalf("watermark = %d, want 2", g.Watermark())
	}
	view, ok := g.Current()
	if !ok || view.Version != 2 || view.Content != "policy-two" {
		t.Fatalf("current = %+v/%v, want version 2 with policy-two", view, ok)
	}
	if stats := g.Stats(); stats.Accepted != 2 {
		t.Fatalf("accepted counter = %d, want 2", stats.Accepted)
	}
}

func TestRotateTrustRootsMonotonic(t *testing.T) {
	g := newPolicyGuard(0)
	mustTrustRoot(t, g, "key-a", 1)
	mustTrustRoot(t, g, "key-b", 2)
	mustRotate(t, g, 1)
	mustRotate(t, g, 2)
	if err := g.RotateTrustRoots(2); err != nil {
		t.Fatalf("idempotent rotation failed: %v", err)
	}
	if err := g.RotateTrustRoots(1); !errors.Is(err, impl.ErrGenerationRegression) {
		t.Fatalf("backwards rotation error = %v, want ErrGenerationRegression", err)
	}
	roots := g.TrustedKeys()
	if len(roots) != 2 || roots[0].KeyID != "key-a" || roots[1].KeyID != "key-b" || roots[1].Generation != 2 {
		t.Fatalf("trusted keys = %+v, want key-a and key-b ordered by identifier", roots)
	}
}

func TestOldGenerationSignerExpires(t *testing.T) {
	g := guardWithRoot(t, "key-a", 0)
	if _, err := g.Load(makeBundle(1, "policy-one", "key-a")); err != nil {
		t.Fatalf("load with generation 1 signer failed: %v", err)
	}
	mustTrustRoot(t, g, "key-b", 2)
	mustRotate(t, g, 2)
	if _, err := g.Load(makeBundle(2, "policy-two", "key-a")); !errors.Is(err, impl.ErrUntrustedSigner) {
		t.Fatalf("expired signer error = %v, want ErrUntrustedSigner", err)
	}
	if _, err := g.Load(makeBundle(2, "policy-two", "key-b")); err != nil {
		t.Fatalf("load with current generation signer failed: %v", err)
	}
	if g.Watermark() != 2 {
		t.Fatalf("watermark = %d, want 2", g.Watermark())
	}
}

func TestConcurrentLoadsKeepWatermark(t *testing.T) {
	g := guardWithRoot(t, "key-a", 0)
	const workers = 16
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for version := 1; version <= workers; version++ {
		wg.Add(1)
		go func(v int) {
			defer wg.Done()
			bundle := makeBundle(v, fmt.Sprintf("policy-%02d", v), "key-a")
			if _, err := g.Load(bundle); err != nil && !errors.Is(err, impl.ErrRollback) {
				errs <- err
			}
		}(version)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent load error = %v, want nil or ErrRollback", err)
	}
	if g.Watermark() != workers {
		t.Fatalf("watermark = %d, want %d", g.Watermark(), workers)
	}
	view, ok := g.Current()
	if !ok || view.Version != workers || view.Content != fmt.Sprintf("policy-%02d", workers) {
		t.Fatalf("current = %+v/%v, want version %d", view, ok, workers)
	}
	if stats := g.Stats(); stats.Accepted < 1 {
		t.Fatalf("accepted counter = %d, want at least 1", stats.Accepted)
	}
}

func TestSnapshotRestorePreservesWatermark(t *testing.T) {
	g := guardWithRoot(t, "key-a", 0)
	if _, err := g.Load(makeBundle(3, "policy-three", "key-a")); err != nil {
		t.Fatalf("load failed: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewPolicyBundleRollbackGuard(impl.GuardConfig{})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != g.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), g.Config())
	}
	if restored.Watermark() != 3 {
		t.Fatalf("restored watermark = %d, want 3", restored.Watermark())
	}
	view, ok := restored.Current()
	if !ok || view.Version != 3 || view.Content != "policy-three" {
		t.Fatalf("restored current = %+v/%v, want version 3", view, ok)
	}
	if _, err := restored.Load(makeBundle(2, "policy-two", "key-a")); !errors.Is(err, impl.ErrRollback) {
		t.Fatalf("restored rollback error = %v, want ErrRollback", err)
	}
	if err := restored.Restore([]byte("broken-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if restored.Watermark() != 3 {
		t.Fatalf("watermark after malformed restore = %d, want 3", restored.Watermark())
	}
}

func TestRestoreRejectsMalformedKeepingState(t *testing.T) {
	g := guardWithRoot(t, "key-a", 0)
	if _, err := g.Load(makeBundle(1, "policy-one", "key-a")); err != nil {
		t.Fatalf("load failed: %v", err)
	}
	before := g.Stats()
	if err := g.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if err := g.Restore([]byte("junk")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("junk restore error = %v, want ErrBadSnapshot", err)
	}
	if g.Stats() != before {
		t.Fatalf("stats after malformed restore = %+v, want %+v", g.Stats(), before)
	}
	if g.Watermark() != 1 {
		t.Fatalf("watermark after malformed restore = %d, want 1", g.Watermark())
	}
	if _, err := g.Load(makeBundle(2, "policy-two", "key-a")); err != nil {
		t.Fatalf("load after malformed restore failed: %v", err)
	}
}
