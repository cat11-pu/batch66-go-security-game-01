package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch66-go-safety-auth-06"
)

func newRotation(overlap int64) *impl.DidVerificationRotation {
	return impl.NewDidVerificationRotation(impl.RotationConfig{OverlapTicks: overlap})
}

func authMethod(id, key string) impl.MethodSpec {
	return impl.MethodSpec{
		MethodID:    id,
		KeyMaterial: key,
		Purposes:    []impl.Purpose{impl.PurposeAuthentication},
	}
}

func mustPublish(t *testing.T, r *impl.DidVerificationRotation, docID string, version uint64, predecessor string, methods ...impl.MethodSpec) string {
	t.Helper()
	digest, err := r.PublishVersion(docID, version, predecessor, methods)
	if err != nil {
		t.Fatalf("PublishVersion(%q, %d) failed: %v", docID, version, err)
	}
	if digest == "" {
		t.Fatalf("PublishVersion(%q, %d) returned an empty digest", docID, version)
	}
	return digest
}

func mustTick(t *testing.T, r *impl.DidVerificationRotation, tick int64) {
	t.Helper()
	if err := r.SetTick(tick); err != nil {
		t.Fatalf("SetTick(%d) failed: %v", tick, err)
	}
}

func TestPublishFirstVersionRequiresOrderAndPredecessor(t *testing.T) {
	r := newRotation(100)
	if _, err := r.PublishVersion(" ", 1, "", []impl.MethodSpec{authMethod("m1", "k1")}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank document error = %v, want ErrInvalidRequest", err)
	}
	if _, err := r.PublishVersion("doc", 0, "", []impl.MethodSpec{authMethod("m1", "k1")}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("version zero error = %v, want ErrInvalidRequest", err)
	}
	if _, err := r.PublishVersion("doc", 5, "", []impl.MethodSpec{authMethod("m1", "k1")}); !errors.Is(err, impl.ErrVersionOrder) {
		t.Fatalf("first version five error = %v, want ErrVersionOrder", err)
	}
	if _, err := r.PublishVersion("doc", 1, "stale", []impl.MethodSpec{authMethod("m1", "k1")}); !errors.Is(err, impl.ErrPredecessorMismatch) {
		t.Fatalf("first version predecessor error = %v, want ErrPredecessorMismatch", err)
	}
	mustPublish(t, r, "doc", 1, "", authMethod("m1", "k1"))
	if _, err := r.PublishVersion("doc", 1, "", []impl.MethodSpec{authMethod("m2", "k2")}); !errors.Is(err, impl.ErrVersionOrder) {
		t.Fatalf("republished version error = %v, want ErrVersionOrder", err)
	}
	stats := r.Stats()
	if stats.Documents != 1 || stats.Versions != 1 || stats.ActiveMethods != 1 {
		t.Fatalf("stats = %+v, want one document with one active method", stats)
	}
}

func TestPublishRejectsDuplicateMethodIdentifiers(t *testing.T) {
	r := newRotation(100)
	duplicate := []impl.MethodSpec{authMethod("m1", "k1"), authMethod("m1", "k2")}
	if _, err := r.PublishVersion("doc", 1, "", duplicate); !errors.Is(err, impl.ErrDuplicateMethod) {
		t.Fatalf("duplicate method error = %v, want ErrDuplicateMethod", err)
	}
	if stats := r.Stats(); stats.Documents != 0 || stats.Versions != 0 || stats.ActiveMethods != 0 {
		t.Fatalf("stats after rejected version = %+v, want an empty registry", stats)
	}
	first := mustPublish(t, r, "doc", 1, "", authMethod("m1", "k1"))
	if _, err := r.PublishVersion("doc", 2, first, []impl.MethodSpec{authMethod("m1", "k9")}); !errors.Is(err, impl.ErrDuplicateMethod) {
		t.Fatalf("cross-version duplicate error = %v, want ErrDuplicateMethod", err)
	}
	if stats := r.Stats(); stats.Versions != 1 {
		t.Fatalf("versions after rejected rotation = %d, want 1", stats.Versions)
	}
}

func TestPublishRejectsVersionGapsAndWrongPredecessor(t *testing.T) {
	r := newRotation(100)
	first := mustPublish(t, r, "doc", 1, "", authMethod("m1", "k1"))
	if _, err := r.PublishVersion("doc", 3, first, []impl.MethodSpec{authMethod("m2", "k2")}); !errors.Is(err, impl.ErrVersionOrder) {
		t.Fatalf("version gap error = %v, want ErrVersionOrder", err)
	}
	if _, err := r.PublishVersion("doc", 2, "deadbeef", []impl.MethodSpec{authMethod("m2", "k2")}); !errors.Is(err, impl.ErrPredecessorMismatch) {
		t.Fatalf("wrong predecessor error = %v, want ErrPredecessorMismatch", err)
	}
	second := mustPublish(t, r, "doc", 2, first, authMethod("m2", "k2"))
	if second == first {
		t.Fatalf("version digests collided: %q", second)
	}
	if _, err := r.PublishVersion("doc", 2, first, []impl.MethodSpec{authMethod("m3", "k3")}); !errors.Is(err, impl.ErrVersionOrder) {
		t.Fatalf("replayed version error = %v, want ErrVersionOrder", err)
	}
	if _, err := r.PublishVersion("ghost", 2, first, []impl.MethodSpec{authMethod("m3", "k3")}); !errors.Is(err, impl.ErrDocumentNotFound) {
		t.Fatalf("unknown document error = %v, want ErrDocumentNotFound", err)
	}
}

func TestResolveMethodHonoursValidityWindow(t *testing.T) {
	r := newRotation(100)
	spec := impl.MethodSpec{
		MethodID:    "m1",
		KeyMaterial: "k1",
		Purposes:    []impl.Purpose{impl.PurposeAuthentication},
		NotBefore:   10,
		NotAfter:    100,
	}
	mustPublish(t, r, "doc", 1, "", spec)
	mustTick(t, r, 20)
	if _, err := r.ResolveMethod("doc", "m1", 5); !errors.Is(err, impl.ErrMethodNotYetValid) {
		t.Fatalf("early resolve error = %v, want ErrMethodNotYetValid", err)
	}
	if _, err := r.ResolveMethod("doc", "m1", 21); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("future resolve error = %v, want ErrInvalidRequest", err)
	}
	method, err := r.ResolveMethod("doc", "m1", 20)
	if err != nil {
		t.Fatalf("ResolveMethod at 20 failed: %v", err)
	}
	if method.Version != 1 || method.DocumentID != "doc" || method.KeyMaterial != "k1" || len(method.Purposes) != 1 {
		t.Fatalf("method = %+v, want the stored method", method)
	}
	if err := r.SetTick(10); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("backward SetTick error = %v, want ErrInvalidRequest", err)
	}
	mustTick(t, r, 100)
	if _, err := r.ResolveMethod("doc", "m1", 100); !errors.Is(err, impl.ErrMethodExpired) {
		t.Fatalf("expired resolve error = %v, want ErrMethodExpired", err)
	}
}

func TestResolveRejectsUnknownDocumentsAndMethods(t *testing.T) {
	r := newRotation(100)
	if _, err := r.ResolveMethod("", "m1", 0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank document error = %v, want ErrInvalidRequest", err)
	}
	if _, err := r.ResolveMethod("doc", "", 0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank method error = %v, want ErrInvalidRequest", err)
	}
	if _, err := r.ResolveMethod("doc", "m1", 0); !errors.Is(err, impl.ErrDocumentNotFound) {
		t.Fatalf("unknown document error = %v, want ErrDocumentNotFound", err)
	}
	mustPublish(t, r, "doc", 1, "", authMethod("m1", "k1"))
	if _, err := r.ResolveMethod("doc", "m2", 0); !errors.Is(err, impl.ErrMethodNotFound) {
		t.Fatalf("unknown method error = %v, want ErrMethodNotFound", err)
	}
	if _, err := r.ResolveMethod("doc", "m1", -1); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative instant error = %v, want ErrInvalidRequest", err)
	}
}

func TestVerifySignatureBindsPurposeAndKeyMaterial(t *testing.T) {
	r := newRotation(100)
	mustPublish(t, r, "doc", 1, "",
		impl.MethodSpec{MethodID: "sign", KeyMaterial: "key-sign", Purposes: []impl.Purpose{impl.PurposeAuthentication, impl.PurposeAssertion}},
		impl.MethodSpec{MethodID: "agree", KeyMaterial: "key-agree", Purposes: []impl.Purpose{impl.PurposeKeyAgreement}},
	)
	if err := r.VerifySignature("doc", "sign", impl.PurposeAuthentication, "key-sign", 0); err != nil {
		t.Fatalf("authentication verify failed: %v", err)
	}
	if err := r.VerifySignature("doc", "sign", impl.PurposeAssertion, "key-sign", 0); err != nil {
		t.Fatalf("assertion verify failed: %v", err)
	}
	if err := r.VerifySignature("doc", "sign", impl.PurposeKeyAgreement, "key-sign", 0); !errors.Is(err, impl.ErrPurposeMismatch) {
		t.Fatalf("key agreement verify error = %v, want ErrPurposeMismatch", err)
	}
	if err := r.VerifySignature("doc", "agree", impl.PurposeAuthentication, "key-agree", 0); !errors.Is(err, impl.ErrPurposeMismatch) {
		t.Fatalf("cross purpose verify error = %v, want ErrPurposeMismatch", err)
	}
	if err := r.VerifySignature("doc", "sign", impl.PurposeAuthentication, "key-other", 0); !errors.Is(err, impl.ErrKeyMismatch) {
		t.Fatalf("wrong key error = %v, want ErrKeyMismatch", err)
	}
	if err := r.VerifySignature("doc", "sign", impl.Purpose("bogus"), "key-sign", 0); !errors.Is(err, impl.ErrPurposeMismatch) {
		t.Fatalf("unknown purpose error = %v, want ErrPurposeMismatch", err)
	}
}

func TestOverlapWindowKeepsPreviousVersionUsable(t *testing.T) {
	r := newRotation(100)
	first := mustPublish(t, r, "doc", 1, "", authMethod("m1", "k1"))
	mustTick(t, r, 100)
	mustPublish(t, r, "doc", 2, first, authMethod("m2", "k2"))
	info, ok := r.Overlap("doc")
	if !ok || info.OldVersion != 1 || info.NewVersion != 2 || info.StartsAt != 100 || info.EndsAt != 200 {
		t.Fatalf("overlap = %+v/%v, want version 1 to 2 from 100 to 200", info, ok)
	}
	mustTick(t, r, 150)
	if _, err := r.ResolveMethod("doc", "m1", 150); err != nil {
		t.Fatalf("old method inside overlap failed: %v", err)
	}
	if _, err := r.ResolveMethod("doc", "m2", 150); err != nil {
		t.Fatalf("new method inside overlap failed: %v", err)
	}
	mustTick(t, r, 199)
	if _, err := r.ResolveMethod("doc", "m1", 199); err != nil {
		t.Fatalf("old method at overlap end minus one failed: %v", err)
	}
	mustTick(t, r, 200)
	if _, err := r.ResolveMethod("doc", "m1", 200); !errors.Is(err, impl.ErrMethodNotInOverlap) {
		t.Fatalf("old method at overlap end error = %v, want ErrMethodNotInOverlap", err)
	}
	if _, err := r.ResolveMethod("doc", "m2", 200); err != nil {
		t.Fatalf("new method at overlap end failed: %v", err)
	}
}

func TestSecondRotationEndsTheFirstOverlap(t *testing.T) {
	r := newRotation(100)
	first := mustPublish(t, r, "doc", 1, "", authMethod("m1", "k1"))
	mustTick(t, r, 100)
	second := mustPublish(t, r, "doc", 2, first, authMethod("m2", "k2"))
	mustTick(t, r, 150)
	mustPublish(t, r, "doc", 3, second, authMethod("m3", "k3"))
	mustTick(t, r, 160)
	if _, err := r.ResolveMethod("doc", "m1", 160); !errors.Is(err, impl.ErrMethodNotInOverlap) {
		t.Fatalf("two versions back error = %v, want ErrMethodNotInOverlap", err)
	}
	if _, err := r.ResolveMethod("doc", "m2", 160); err != nil {
		t.Fatalf("previous version method failed: %v", err)
	}
	if _, err := r.ResolveMethod("doc", "m3", 160); err != nil {
		t.Fatalf("latest version method failed: %v", err)
	}
	mustTick(t, r, 250)
	if _, err := r.ResolveMethod("doc", "m2", 250); !errors.Is(err, impl.ErrMethodNotInOverlap) {
		t.Fatalf("second overlap end error = %v, want ErrMethodNotInOverlap", err)
	}
}

func TestRetireMethodBlocksLaterVerification(t *testing.T) {
	r := newRotation(100)
	mustPublish(t, r, "doc", 1, "", authMethod("m1", "k1"), authMethod("m2", "k2"))
	if err := r.RetireMethod("doc", "m1"); err != nil {
		t.Fatalf("RetireMethod failed: %v", err)
	}
	if _, err := r.ResolveMethod("doc", "m1", 0); !errors.Is(err, impl.ErrMethodRetired) {
		t.Fatalf("retired resolve error = %v, want ErrMethodRetired", err)
	}
	if err := r.VerifySignature("doc", "m1", impl.PurposeAuthentication, "k1", 0); !errors.Is(err, impl.ErrMethodRetired) {
		t.Fatalf("retired verify error = %v, want ErrMethodRetired", err)
	}
	if err := r.RetireMethod("doc", "m1"); !errors.Is(err, impl.ErrMethodRetired) {
		t.Fatalf("repeated retire error = %v, want ErrMethodRetired", err)
	}
	if err := r.RetireMethod("doc", "ghost"); !errors.Is(err, impl.ErrMethodNotFound) {
		t.Fatalf("unknown retire error = %v, want ErrMethodNotFound", err)
	}
	if err := r.VerifySignature("doc", "m2", impl.PurposeAuthentication, "k2", 0); err != nil {
		t.Fatalf("untouched method verify failed: %v", err)
	}
}

func TestDeactivateDocumentIsTerminal(t *testing.T) {
	r := newRotation(100)
	first := mustPublish(t, r, "doc", 1, "", authMethod("m1", "k1"))
	if err := r.DeactivateDocument("doc"); err != nil {
		t.Fatalf("DeactivateDocument failed: %v", err)
	}
	if _, err := r.ResolveMethod("doc", "m1", 0); !errors.Is(err, impl.ErrDocumentDeactivated) {
		t.Fatalf("resolve after deactivation error = %v, want ErrDocumentDeactivated", err)
	}
	if err := r.VerifySignature("doc", "m1", impl.PurposeAuthentication, "k1", 0); !errors.Is(err, impl.ErrDocumentDeactivated) {
		t.Fatalf("verify after deactivation error = %v, want ErrDocumentDeactivated", err)
	}
	if err := r.AddMethod("doc", 1, authMethod("m2", "k2")); !errors.Is(err, impl.ErrDocumentDeactivated) {
		t.Fatalf("add after deactivation error = %v, want ErrDocumentDeactivated", err)
	}
	if _, err := r.PublishVersion("doc", 2, first, []impl.MethodSpec{authMethod("m2", "k2")}); !errors.Is(err, impl.ErrDocumentDeactivated) {
		t.Fatalf("publish after deactivation error = %v, want ErrDocumentDeactivated", err)
	}
	if _, err := r.PublishVersion("doc", 1, "", []impl.MethodSpec{authMethod("m1", "k4")}); !errors.Is(err, impl.ErrDocumentDeactivated) {
		t.Fatalf("same identifier after deactivation error = %v, want ErrDocumentDeactivated", err)
	}
	if err := r.DeactivateDocument("doc"); !errors.Is(err, impl.ErrDocumentDeactivated) {
		t.Fatalf("repeated deactivation error = %v, want ErrDocumentDeactivated", err)
	}
	if err := r.DeactivateDocument("ghost"); !errors.Is(err, impl.ErrDocumentNotFound) {
		t.Fatalf("unknown deactivation error = %v, want ErrDocumentNotFound", err)
	}
	stats := r.Stats()
	if stats.Deactivated != 1 || stats.Versions != 1 || stats.ActiveMethods != 0 {
		t.Fatalf("stats after deactivation = %+v, want one deactivated document", stats)
	}
}

func TestAddMethodIsRestrictedToLatestVersion(t *testing.T) {
	r := newRotation(100)
	first := mustPublish(t, r, "doc", 1, "", authMethod("m1", "k1"))
	mustTick(t, r, 10)
	mustPublish(t, r, "doc", 2, first, authMethod("m2", "k2"))
	if err := r.AddMethod("doc", 1, authMethod("m3", "k3")); !errors.Is(err, impl.ErrNotLatestVersion) {
		t.Fatalf("old version add error = %v, want ErrNotLatestVersion", err)
	}
	if err := r.AddMethod("doc", 9, authMethod("m3", "k3")); !errors.Is(err, impl.ErrNotLatestVersion) {
		t.Fatalf("unknown version add error = %v, want ErrNotLatestVersion", err)
	}
	if err := r.AddMethod("doc", 2, authMethod("m2", "k9")); !errors.Is(err, impl.ErrDuplicateMethod) {
		t.Fatalf("duplicate add error = %v, want ErrDuplicateMethod", err)
	}
	if err := r.AddMethod("doc", 2, impl.MethodSpec{MethodID: "", KeyMaterial: "k3", Purposes: []impl.Purpose{impl.PurposeAuthentication}}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank method add error = %v, want ErrInvalidRequest", err)
	}
	if err := r.AddMethod("doc", 2, authMethod("m3", "k3")); err != nil {
		t.Fatalf("latest version add failed: %v", err)
	}
	if _, err := r.ResolveMethod("doc", "m3", 10); err != nil {
		t.Fatalf("added method resolve failed: %v", err)
	}
	if err := r.AddMethod("ghost", 1, authMethod("m4", "k4")); !errors.Is(err, impl.ErrDocumentNotFound) {
		t.Fatalf("unknown document add error = %v, want ErrDocumentNotFound", err)
	}
}

func TestAddPurposeExtendsOnlyTheLatestMethod(t *testing.T) {
	r := newRotation(100)
	mustPublish(t, r, "doc", 1, "", authMethod("m1", "k1"))
	if err := r.AddPurpose("doc", "m1", impl.PurposeAssertion); err != nil {
		t.Fatalf("AddPurpose failed: %v", err)
	}
	if err := r.VerifySignature("doc", "m1", impl.PurposeAssertion, "k1", 0); err != nil {
		t.Fatalf("added purpose verify failed: %v", err)
	}
	if err := r.AddPurpose("doc", "m1", impl.PurposeAssertion); !errors.Is(err, impl.ErrPurposeExists) {
		t.Fatalf("repeated purpose error = %v, want ErrPurposeExists", err)
	}
	if err := r.AddPurpose("doc", "m1", impl.Purpose("bogus")); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("unknown purpose error = %v, want ErrInvalidRequest", err)
	}
	if err := r.AddPurpose("doc", "ghost", impl.PurposeAssertion); !errors.Is(err, impl.ErrMethodNotFound) {
		t.Fatalf("unknown method purpose error = %v, want ErrMethodNotFound", err)
	}
}

func TestStatsCountVersionsMethodsAndDeactivation(t *testing.T) {
	r := newRotation(100)
	first := mustPublish(t, r, "doc-a", 1, "", authMethod("a1", "k1"))
	mustTick(t, r, 10)
	mustPublish(t, r, "doc-a", 2, first, authMethod("a2", "k2"))
	stats := r.Stats()
	if stats.Documents != 1 || stats.Versions != 2 || stats.ActiveMethods != 1 || stats.Overlapping != 1 || stats.RetiredMethods != 0 || stats.Deactivated != 0 {
		t.Fatalf("stats = %+v, want one active and one overlapping method", stats)
	}
	if err := r.RetireMethod("doc-a", "a2"); err != nil {
		t.Fatalf("RetireMethod failed: %v", err)
	}
	stats = r.Stats()
	if stats.ActiveMethods != 0 || stats.RetiredMethods != 1 || stats.Overlapping != 1 {
		t.Fatalf("stats after retirement = %+v, want one retired and one overlapping method", stats)
	}
	if err := r.DeactivateDocument("doc-a"); err != nil {
		t.Fatalf("DeactivateDocument failed: %v", err)
	}
	stats = r.Stats()
	if stats.Deactivated != 1 || stats.ActiveMethods != 0 || stats.Overlapping != 0 || stats.RetiredMethods != 1 || stats.Versions != 2 {
		t.Fatalf("stats after deactivation = %+v, want one deactivated document", stats)
	}
}

func TestConcurrentAddMethodRegistersOneMethod(t *testing.T) {
	r := newRotation(100)
	mustPublish(t, r, "doc", 1, "", authMethod("m1", "k1"))
	const workers = 24
	var wg sync.WaitGroup
	var mu sync.Mutex
	success := 0
	var unexpected error
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := r.AddMethod("doc", 1, authMethod("m2", "k2"))
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				success++
			case errors.Is(err, impl.ErrDuplicateMethod):
			case unexpected == nil:
				unexpected = err
			}
		}()
	}
	wg.Wait()
	if unexpected != nil {
		t.Fatalf("concurrent add error = %v, want nil or ErrDuplicateMethod", unexpected)
	}
	if success != 1 {
		t.Fatalf("successful registrations = %d, want exactly 1", success)
	}
	if _, err := r.ResolveMethod("doc", "m2", 0); err != nil {
		t.Fatalf("concurrently added method resolve failed: %v", err)
	}
	if stats := r.Stats(); stats.ActiveMethods != 2 {
		t.Fatalf("active methods = %d, want 2", stats.ActiveMethods)
	}
}

func TestSnapshotRestorePreservesRotationState(t *testing.T) {
	r := newRotation(100)
	first := mustPublish(t, r, "doc-a", 1, "", authMethod("a1", "k1"))
	mustTick(t, r, 100)
	mustPublish(t, r, "doc-a", 2, first, authMethod("a2", "k2"))
	if err := r.RetireMethod("doc-a", "a2"); err != nil {
		t.Fatalf("RetireMethod failed: %v", err)
	}
	mustPublish(t, r, "doc-b", 1, "", authMethod("b1", "k1"))
	if err := r.DeactivateDocument("doc-b"); err != nil {
		t.Fatalf("DeactivateDocument failed: %v", err)
	}
	data, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newRotation(100)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Tick() != 100 {
		t.Fatalf("restored tick = %d, want 100", restored.Tick())
	}
	info, ok := restored.Overlap("doc-a")
	if !ok || info.EndsAt != 200 || info.OldVersion != 1 || info.NewVersion != 2 {
		t.Fatalf("restored overlap = %+v/%v, want 1 to 2 ending at 200", info, ok)
	}
	mustTick(t, restored, 150)
	if _, err := restored.ResolveMethod("doc-a", "a1", 150); err != nil {
		t.Fatalf("restored overlap method failed: %v", err)
	}
	if _, err := restored.ResolveMethod("doc-a", "a2", 150); !errors.Is(err, impl.ErrMethodRetired) {
		t.Fatalf("restored retired method error = %v, want ErrMethodRetired", err)
	}
	if _, err := restored.ResolveMethod("doc-b", "b1", 150); !errors.Is(err, impl.ErrDocumentDeactivated) {
		t.Fatalf("restored deactivated document error = %v, want ErrDocumentDeactivated", err)
	}
	if err := restored.Restore([]byte("garbage")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if restored.Tick() != 150 {
		t.Fatalf("tick after malformed restore = %d, want 150", restored.Tick())
	}
	if _, err := restored.ResolveMethod("doc-a", "a1", 150); err != nil {
		t.Fatalf("state after malformed restore failed: %v", err)
	}
}
