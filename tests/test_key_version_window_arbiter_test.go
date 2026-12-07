package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch66-go-safety-other-01"
)

func versionRef(version, generation int) impl.VersionRef {
	return impl.VersionRef{Version: version, Generation: generation}
}

func mustAddVersion(t *testing.T, a *impl.KeyVersionWindowArbiter, version, generation int, material string) {
	t.Helper()
	if err := a.AddVersion(version, generation, material); err != nil {
		t.Fatalf("AddVersion(%d, %d) failed: %v", version, generation, err)
	}
}

func mustActivate(t *testing.T, a *impl.KeyVersionWindowArbiter, version, generation int) {
	t.Helper()
	if err := a.Activate(versionRef(version, generation)); err != nil {
		t.Fatalf("Activate(%d, %d) failed: %v", version, generation, err)
	}
}

func mustEncrypt(t *testing.T, a *impl.KeyVersionWindowArbiter, plaintext string) impl.Ciphertext {
	t.Helper()
	ct, err := a.Encrypt(plaintext)
	if err != nil {
		t.Fatalf("Encrypt(%q) failed: %v", plaintext, err)
	}
	return ct
}

func TestAddVersionSequence(t *testing.T) {
	a := impl.NewKeyVersionWindowArbiter(impl.ArbiterConfig{})
	mustAddVersion(t, a, 1, 1, "material-1")
	mustAddVersion(t, a, 2, 1, "material-2")
	if err := a.AddVersion(4, 1, "material-4"); !errors.Is(err, impl.ErrVersionOrder) {
		t.Fatalf("skipped version error = %v, want ErrVersionOrder", err)
	}
	if err := a.AddVersion(2, 1, "material-2b"); !errors.Is(err, impl.ErrVersionOrder) {
		t.Fatalf("duplicate version error = %v, want ErrVersionOrder", err)
	}
	if err := a.AddVersion(0, 1, "material-0"); !errors.Is(err, impl.ErrInvalidVersion) {
		t.Fatalf("zero version error = %v, want ErrInvalidVersion", err)
	}
	if err := a.AddVersion(3, 0, "material-3"); !errors.Is(err, impl.ErrInvalidVersion) {
		t.Fatalf("zero generation error = %v, want ErrInvalidVersion", err)
	}
	if _, ok := a.Status(versionRef(4, 1)); ok {
		t.Fatal("rejected version 4 is present in the table")
	}
}

func TestAddVersionRequiresMaterialAndFirstPair(t *testing.T) {
	a := impl.NewKeyVersionWindowArbiter(impl.ArbiterConfig{})
	if err := a.AddVersion(1, 1, ""); !errors.Is(err, impl.ErrInvalidVersion) {
		t.Fatalf("empty material error = %v, want ErrInvalidVersion", err)
	}
	if err := a.AddVersion(1, 2, "material-1"); !errors.Is(err, impl.ErrVersionOrder) {
		t.Fatalf("first generation error = %v, want ErrVersionOrder", err)
	}
	mustAddVersion(t, a, 1, 1, "material-1")
}

func TestActivateOnlyMovesForward(t *testing.T) {
	a := impl.NewKeyVersionWindowArbiter(impl.ArbiterConfig{})
	mustAddVersion(t, a, 1, 1, "material-1")
	mustAddVersion(t, a, 2, 1, "material-2")
	mustActivate(t, a, 1, 1)
	if current, ok := a.Current(); !ok || current != versionRef(1, 1) {
		t.Fatalf("current = %+v/%v, want version 1 generation 1", current, ok)
	}
	mustActivate(t, a, 2, 1)
	status, ok := a.Status(versionRef(1, 1))
	if !ok || status.State != impl.KeyDecryptOnly {
		t.Fatalf("version 1 status = %+v/%v, want decrypt-only", status, ok)
	}
	if err := a.Activate(versionRef(1, 1)); !errors.Is(err, impl.ErrVersionOrder) {
		t.Fatalf("backwards activation error = %v, want ErrVersionOrder", err)
	}
	if err := a.Activate(versionRef(9, 1)); !errors.Is(err, impl.ErrVersionUnknown) {
		t.Fatalf("unknown activation error = %v, want ErrVersionUnknown", err)
	}
}

func TestEncryptRequiresCurrentVersion(t *testing.T) {
	a := impl.NewKeyVersionWindowArbiter(impl.ArbiterConfig{})
	if _, err := a.Encrypt("alpha"); !errors.Is(err, impl.ErrNoCurrentVersion) {
		t.Fatalf("encrypt without current error = %v, want ErrNoCurrentVersion", err)
	}
	mustAddVersion(t, a, 1, 1, "material-1")
	mustActivate(t, a, 1, 1)
	ct := mustEncrypt(t, a, "alpha")
	if ct.Version != 1 || ct.Generation != 1 || ct.Body == "" {
		t.Fatalf("ciphertext = %+v, want version 1 generation 1 with a body", ct)
	}
	if stats := a.Stats(); stats.Encrypted != 1 {
		t.Fatalf("encrypted counter = %d, want 1", stats.Encrypted)
	}
}

func TestDecryptRoundTrip(t *testing.T) {
	a := impl.NewKeyVersionWindowArbiter(impl.ArbiterConfig{})
	mustAddVersion(t, a, 1, 1, "material-1")
	mustActivate(t, a, 1, 1)
	ct := mustEncrypt(t, a, "secret-value")
	result, err := a.Decrypt(ct)
	if err != nil {
		t.Fatalf("Decrypt failed: %v", err)
	}
	if result.Plaintext != "secret-value" || result.Version != 1 || result.Generation != 1 {
		t.Fatalf("decrypt result = %+v, want secret-value from version 1", result)
	}
	if stats := a.Stats(); stats.Decrypted != 1 {
		t.Fatalf("decrypted counter = %d, want 1", stats.Decrypted)
	}
}

func TestDecryptBelowWindowRejected(t *testing.T) {
	a := impl.NewKeyVersionWindowArbiter(impl.ArbiterConfig{})
	for version := 1; version <= 4; version++ {
		mustAddVersion(t, a, version, 1, "material")
	}
	mustActivate(t, a, 1, 1)
	old := mustEncrypt(t, a, "old-value")
	mustActivate(t, a, 4, 1)
	if err := a.AdvanceWindow(2); err != nil {
		t.Fatalf("AdvanceWindow failed: %v", err)
	}
	if _, err := a.Decrypt(old); !errors.Is(err, impl.ErrVersionBelowWindow) {
		t.Fatalf("below window decrypt error = %v, want ErrVersionBelowWindow", err)
	}
	if stats := a.Stats(); stats.Decrypted != 0 {
		t.Fatalf("decrypted counter after rejection = %d, want 0", stats.Decrypted)
	}
}

func TestDecryptInsideWindowAllowed(t *testing.T) {
	a := impl.NewKeyVersionWindowArbiter(impl.ArbiterConfig{})
	for version := 1; version <= 4; version++ {
		mustAddVersion(t, a, version, 1, "material")
	}
	mustActivate(t, a, 3, 1)
	inside := mustEncrypt(t, a, "inside-value")
	mustActivate(t, a, 4, 1)
	if err := a.AdvanceWindow(2); err != nil {
		t.Fatalf("AdvanceWindow failed: %v", err)
	}
	result, err := a.Decrypt(inside)
	if err != nil {
		t.Fatalf("inside-window decrypt failed: %v", err)
	}
	if result.Plaintext != "inside-value" || result.Version != 3 {
		t.Fatalf("decrypt result = %+v, want inside-value from version 3", result)
	}
}

func TestDecryptUnknownVersionRejected(t *testing.T) {
	a := impl.NewKeyVersionWindowArbiter(impl.ArbiterConfig{})
	mustAddVersion(t, a, 1, 1, "material-1")
	mustActivate(t, a, 1, 1)
	ghost := impl.Ciphertext{Version: 99, Generation: 1, Body: "ghost-body"}
	if _, err := a.Decrypt(ghost); !errors.Is(err, impl.ErrVersionUnknown) {
		t.Fatalf("unknown ciphertext version error = %v, want ErrVersionUnknown", err)
	}
}

func TestAdvanceWindowMonotonic(t *testing.T) {
	a := impl.NewKeyVersionWindowArbiter(impl.ArbiterConfig{})
	for version := 1; version <= 4; version++ {
		mustAddVersion(t, a, version, 1, "material")
	}
	mustActivate(t, a, 4, 1)
	if err := a.AdvanceWindow(2); err != nil {
		t.Fatalf("AdvanceWindow(2) failed: %v", err)
	}
	if err := a.AdvanceWindow(2); err != nil {
		t.Fatalf("idempotent window advance failed: %v", err)
	}
	if err := a.AdvanceWindow(1); !errors.Is(err, impl.ErrWindowRegression) {
		t.Fatalf("backwards window error = %v, want ErrWindowRegression", err)
	}
	if err := a.AdvanceWindow(5); !errors.Is(err, impl.ErrInvalidWindow) {
		t.Fatalf("window beyond current error = %v, want ErrInvalidWindow", err)
	}
	if err := a.AdvanceWindow(0); !errors.Is(err, impl.ErrInvalidWindow) {
		t.Fatalf("zero window error = %v, want ErrInvalidWindow", err)
	}
	if bound := a.WindowLowerBound(); bound != 2 {
		t.Fatalf("window lower bound = %d, want 2", bound)
	}
}

func TestAdvanceWindowSealsBelowBound(t *testing.T) {
	a := impl.NewKeyVersionWindowArbiter(impl.ArbiterConfig{})
	for version := 1; version <= 4; version++ {
		mustAddVersion(t, a, version, 1, "material")
	}
	mustActivate(t, a, 4, 1)
	if err := a.AdvanceWindow(3); err != nil {
		t.Fatalf("AdvanceWindow failed: %v", err)
	}
	for _, version := range []int{1, 2} {
		status, ok := a.Status(versionRef(version, 1))
		if !ok || status.State != impl.KeySealed {
			t.Fatalf("version %d status = %+v/%v, want sealed", version, status, ok)
		}
	}
	status, ok := a.Status(versionRef(4, 1))
	if !ok || status.State != impl.KeyCurrent {
		t.Fatalf("version 4 status = %+v/%v, want current", status, ok)
	}
}

func TestSealVersion(t *testing.T) {
	a := impl.NewKeyVersionWindowArbiter(impl.ArbiterConfig{})
	for version := 1; version <= 3; version++ {
		mustAddVersion(t, a, version, 1, "material")
	}
	mustActivate(t, a, 2, 1)
	retired := mustEncrypt(t, a, "retired-value")
	mustActivate(t, a, 3, 1)
	if err := a.Seal(versionRef(1, 1)); err != nil {
		t.Fatalf("Seal pending version failed: %v", err)
	}
	if err := a.Seal(versionRef(2, 1)); err != nil {
		t.Fatalf("Seal decrypt-only version failed: %v", err)
	}
	if err := a.Seal(versionRef(2, 1)); err != nil {
		t.Fatalf("repeated Seal failed: %v", err)
	}
	if _, err := a.Decrypt(retired); !errors.Is(err, impl.ErrSealed) {
		t.Fatalf("sealed decrypt error = %v, want ErrSealed", err)
	}
	if err := a.Seal(versionRef(3, 1)); !errors.Is(err, impl.ErrSealCurrent) {
		t.Fatalf("seal current error = %v, want ErrSealCurrent", err)
	}
	if err := a.Seal(versionRef(9, 1)); !errors.Is(err, impl.ErrVersionUnknown) {
		t.Fatalf("seal unknown error = %v, want ErrVersionUnknown", err)
	}
}

func TestRetainedVersionLimit(t *testing.T) {
	a := impl.NewKeyVersionWindowArbiter(impl.ArbiterConfig{MaxVersions: 2})
	mustAddVersion(t, a, 1, 1, "material")
	mustAddVersion(t, a, 2, 1, "material")
	mustActivate(t, a, 2, 1)
	if err := a.AddVersion(3, 1, "material"); !errors.Is(err, impl.ErrVersionLimit) {
		t.Fatalf("retained bound error = %v, want ErrVersionLimit", err)
	}
	if _, ok := a.Status(versionRef(3, 1)); ok {
		t.Fatal("rejected version 3 is present in the table")
	}
	if current, ok := a.Current(); !ok || current != versionRef(2, 1) {
		t.Fatalf("current after rejected add = %+v/%v, want version 2", current, ok)
	}
}

func TestGenerationBumpSealsPreviousGeneration(t *testing.T) {
	a := impl.NewKeyVersionWindowArbiter(impl.ArbiterConfig{MaxVersionPerGeneration: 2})
	mustAddVersion(t, a, 1, 1, "material")
	mustAddVersion(t, a, 2, 1, "material")
	mustActivate(t, a, 2, 1)
	old := mustEncrypt(t, a, "old-generation")
	mustAddVersion(t, a, 1, 2, "material-next")
	if _, ok := a.Current(); ok {
		t.Fatal("generation bump kept the old current version usable")
	}
	status, ok := a.Status(versionRef(2, 1))
	if !ok || status.State != impl.KeySealed {
		t.Fatalf("previous generation status = %+v/%v, want sealed", status, ok)
	}
	if _, err := a.Decrypt(old); !errors.Is(err, impl.ErrSealed) {
		t.Fatalf("previous generation decrypt error = %v, want ErrSealed", err)
	}
	mustActivate(t, a, 1, 2)
	fresh := mustEncrypt(t, a, "fresh-generation")
	if fresh.Generation != 2 || fresh.Version != 1 {
		t.Fatalf("fresh ciphertext = %+v, want version 1 of generation 2", fresh)
	}
}

func TestSnapshotRestoreKeepsWindow(t *testing.T) {
	a := impl.NewKeyVersionWindowArbiter(impl.ArbiterConfig{MaxVersions: 8})
	for version := 1; version <= 4; version++ {
		mustAddVersion(t, a, version, 1, "material")
	}
	mustActivate(t, a, 1, 1)
	old := mustEncrypt(t, a, "old-value")
	mustActivate(t, a, 4, 1)
	inside := mustEncrypt(t, a, "window-value")
	if err := a.AdvanceWindow(2); err != nil {
		t.Fatalf("AdvanceWindow failed: %v", err)
	}
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewKeyVersionWindowArbiter(impl.ArbiterConfig{})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != a.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), a.Config())
	}
	if current, ok := restored.Current(); !ok || current != versionRef(4, 1) {
		t.Fatalf("restored current = %+v/%v, want version 4", current, ok)
	}
	if bound := restored.WindowLowerBound(); bound != 2 {
		t.Fatalf("restored window lower bound = %d, want 2", bound)
	}
	if _, err := restored.Decrypt(inside); err != nil {
		t.Fatalf("restored inside-window decrypt failed: %v", err)
	}
	if _, err := restored.Decrypt(old); !errors.Is(err, impl.ErrVersionBelowWindow) {
		t.Fatalf("restored below-window decrypt error = %v, want ErrVersionBelowWindow", err)
	}
	if restored.Stats() != a.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), a.Stats())
	}
	if err := restored.Restore([]byte("broken-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if current, ok := restored.Current(); !ok || current != versionRef(4, 1) {
		t.Fatalf("current after malformed restore = %+v/%v, want version 4", current, ok)
	}
}

func TestConcurrentEncryptDecrypt(t *testing.T) {
	a := impl.NewKeyVersionWindowArbiter(impl.ArbiterConfig{})
	mustAddVersion(t, a, 1, 1, "material")
	mustActivate(t, a, 1, 1)

	const workers = 32
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ct, err := a.Encrypt("concurrent-value")
			if err != nil {
				errs <- err
				return
			}
			result, err := a.Decrypt(ct)
			if err != nil {
				errs <- err
				return
			}
			if result.Plaintext != "concurrent-value" {
				errs <- errors.New("plaintext diverged")
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent encrypt/decrypt error = %v, want nil", err)
	}
	stats := a.Stats()
	if stats.Encrypted != workers || stats.Decrypted != workers {
		t.Fatalf("stats = %+v, want %d wrapped and unwrapped", stats, workers)
	}
}
