package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch66-go-safety-auth-07"
)

func newCombiner(maxSigners int) *impl.ThresholdApprovalCombiner {
	return impl.NewThresholdApprovalCombiner(impl.ThresholdConfig{MaxSigners: maxSigners})
}

func opSpec(id, digest string, threshold int, signers []string, notBefore, notAfter int64) impl.OperationSpec {
	return impl.OperationSpec{
		OperationID: id,
		Digest:      digest,
		Threshold:   threshold,
		Signers:     signers,
		NotBefore:   notBefore,
		NotAfter:    notAfter,
	}
}

func mustRegister(t *testing.T, c *impl.ThresholdApprovalCombiner, spec impl.OperationSpec) {
	t.Helper()
	if err := c.RegisterOperation(spec); err != nil {
		t.Fatalf("RegisterOperation(%q) failed: %v", spec.OperationID, err)
	}
}

func shareOf(opID, signer, digest string, at int64, payload string) impl.Share {
	return impl.Share{
		OperationID: opID,
		SignerID:    signer,
		Digest:      digest,
		KeyID:       "key-" + signer,
		IssuedAt:    at,
		Payload:     payload,
	}
}

func TestRegisterOperationValidatesSpec(t *testing.T) {
	c := newCombiner(8)
	signers := []string{"s1", "s2"}
	if err := c.RegisterOperation(opSpec("", "digest-a", 1, signers, 0, 0)); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank operation error = %v, want ErrInvalidRequest", err)
	}
	if err := c.RegisterOperation(opSpec("op1", "", 1, signers, 0, 0)); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank digest error = %v, want ErrInvalidRequest", err)
	}
	if err := c.RegisterOperation(opSpec("op1", "digest-a", 1, nil, 0, 0)); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty signer set error = %v, want ErrInvalidRequest", err)
	}
	if err := c.RegisterOperation(opSpec("op1", "digest-a", 1, []string{"s1", "s1"}, 0, 0)); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("duplicate signer error = %v, want ErrInvalidRequest", err)
	}
	if err := c.RegisterOperation(opSpec("op1", "digest-a", 1, []string{"s1", " "}, 0, 0)); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank signer error = %v, want ErrInvalidRequest", err)
	}
	if err := c.RegisterOperation(opSpec("op1", "digest-a", 0, signers, 0, 0)); !errors.Is(err, impl.ErrInvalidThreshold) {
		t.Fatalf("zero threshold error = %v, want ErrInvalidThreshold", err)
	}
	if err := c.RegisterOperation(opSpec("op1", "digest-a", 3, signers, 0, 0)); !errors.Is(err, impl.ErrInvalidThreshold) {
		t.Fatalf("threshold above signer count error = %v, want ErrInvalidThreshold", err)
	}
	if err := c.RegisterOperation(opSpec("op1", "digest-a", 1, signers, -1, 0)); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative start error = %v, want ErrInvalidRequest", err)
	}
	if err := c.RegisterOperation(opSpec("op1", "digest-a", 1, signers, 10, 5)); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("reversed window error = %v, want ErrInvalidRequest", err)
	}
	if err := c.RegisterOperation(opSpec("op1", "digest-a", 2, signers, 0, 0)); err != nil {
		t.Fatalf("valid registration failed: %v", err)
	}
	op, err := c.Operation("op1")
	if err != nil {
		t.Fatalf("Operation failed: %v", err)
	}
	if op.Digest != "digest-a" || op.Threshold != 2 || len(op.Signers) != 2 || op.Sealed {
		t.Fatalf("operation = %+v, want digest-a threshold 2 with two signers", op)
	}
	capped := newCombiner(2)
	if err := capped.RegisterOperation(opSpec("op2", "digest-b", 1, []string{"s1", "s2", "s3"}, 0, 0)); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("signer cap error = %v, want ErrInvalidRequest", err)
	}
}

func TestRegisterOperationRejectsDuplicate(t *testing.T) {
	c := newCombiner(8)
	mustRegister(t, c, opSpec("op1", "digest-a", 2, []string{"s1", "s2"}, 0, 0))
	if err := c.RegisterOperation(opSpec("op1", "digest-b", 1, []string{"s1"}, 0, 0)); !errors.Is(err, impl.ErrOperationExists) {
		t.Fatalf("duplicate operation error = %v, want ErrOperationExists", err)
	}
	op, err := c.Operation("op1")
	if err != nil {
		t.Fatalf("Operation failed: %v", err)
	}
	if op.Digest != "digest-a" || op.Threshold != 2 {
		t.Fatalf("operation after duplicate = %+v, want the original digest and threshold", op)
	}
	if _, err := c.Operation("ghost"); !errors.Is(err, impl.ErrOperationNotFound) {
		t.Fatalf("unknown operation error = %v, want ErrOperationNotFound", err)
	}
}

func TestSetThresholdStaysFixed(t *testing.T) {
	c := newCombiner(8)
	mustRegister(t, c, opSpec("op1", "digest-a", 2, []string{"s1", "s2", "s3"}, 0, 0))
	if err := c.SetThreshold("op1", 2); err != nil {
		t.Fatalf("same threshold failed: %v", err)
	}
	if err := c.SetThreshold("op1", 1); !errors.Is(err, impl.ErrThresholdFixed) {
		t.Fatalf("lower threshold error = %v, want ErrThresholdFixed", err)
	}
	if err := c.SetThreshold("op1", 3); !errors.Is(err, impl.ErrThresholdFixed) {
		t.Fatalf("raised threshold error = %v, want ErrThresholdFixed", err)
	}
	if err := c.SetThreshold("ghost", 2); !errors.Is(err, impl.ErrOperationNotFound) {
		t.Fatalf("unknown threshold error = %v, want ErrOperationNotFound", err)
	}
	op, err := c.Operation("op1")
	if err != nil {
		t.Fatalf("Operation failed: %v", err)
	}
	if op.Threshold != 2 {
		t.Fatalf("threshold = %d, want 2", op.Threshold)
	}
}

func TestAddShareValidatesBinding(t *testing.T) {
	c := newCombiner(8)
	mustRegister(t, c, opSpec("op1", "digest-a", 2, []string{"s1", "s2"}, 0, 100))
	if err := c.SetTick(10); err != nil {
		t.Fatalf("SetTick failed: %v", err)
	}
	valid := shareOf("op1", "s1", "digest-a", 10, "payload-1")
	if err := c.AddShare("ghost", valid); !errors.Is(err, impl.ErrOperationNotFound) {
		t.Fatalf("unknown operation share error = %v, want ErrOperationNotFound", err)
	}
	blankSigner := valid
	blankSigner.SignerID = " "
	if err := c.AddShare("op1", blankSigner); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank signer share error = %v, want ErrInvalidRequest", err)
	}
	otherOperation := valid
	otherOperation.OperationID = "op2"
	if err := c.AddShare("op1", otherOperation); !errors.Is(err, impl.ErrOperationMismatch) {
		t.Fatalf("foreign operation share error = %v, want ErrOperationMismatch", err)
	}
	otherDigest := valid
	otherDigest.Digest = "digest-b"
	if err := c.AddShare("op1", otherDigest); !errors.Is(err, impl.ErrDigestMismatch) {
		t.Fatalf("foreign digest share error = %v, want ErrDigestMismatch", err)
	}
	unknownSigner := valid
	unknownSigner.SignerID = "s9"
	if err := c.AddShare("op1", unknownSigner); !errors.Is(err, impl.ErrUnknownSigner) {
		t.Fatalf("unknown signer share error = %v, want ErrUnknownSigner", err)
	}
	future := valid
	future.IssuedAt = 20
	if err := c.AddShare("op1", future); !errors.Is(err, impl.ErrShareNotYetValid) {
		t.Fatalf("future share error = %v, want ErrShareNotYetValid", err)
	}
	if err := c.SetTick(110); err != nil {
		t.Fatalf("SetTick failed: %v", err)
	}
	expired := valid
	expired.IssuedAt = 100
	if err := c.AddShare("op1", expired); !errors.Is(err, impl.ErrShareExpired) {
		t.Fatalf("expired share error = %v, want ErrShareExpired", err)
	}
	if stats := c.Stats(); stats.RejectedShares != 7 || stats.AcceptedShares != 0 {
		t.Fatalf("stats after rejected shares = %+v, want seven rejections", stats)
	}
	if err := c.AddShare("op1", valid); err != nil {
		t.Fatalf("valid share failed: %v", err)
	}
	shares, err := c.Shares("op1")
	if err != nil {
		t.Fatalf("Shares failed: %v", err)
	}
	if len(shares) != 1 || shares[0].SignerID != "s1" || shares[0].Payload != "payload-1" {
		t.Fatalf("shares = %+v, want one share from s1", shares)
	}
}

func TestShareWindowBoundsCollection(t *testing.T) {
	c := newCombiner(8)
	mustRegister(t, c, opSpec("op1", "digest-a", 1, []string{"s1"}, 10, 20))
	if err := c.SetTick(25); err != nil {
		t.Fatalf("SetTick failed: %v", err)
	}
	early := shareOf("op1", "s1", "digest-a", 9, "early")
	if err := c.AddShare("op1", early); !errors.Is(err, impl.ErrShareNotYetValid) {
		t.Fatalf("early share error = %v, want ErrShareNotYetValid", err)
	}
	late := shareOf("op1", "s1", "digest-a", 20, "late")
	if err := c.AddShare("op1", late); !errors.Is(err, impl.ErrShareExpired) {
		t.Fatalf("late share error = %v, want ErrShareExpired", err)
	}
	mustRegister(t, c, opSpec("op2", "digest-b", 1, []string{"s1"}, 0, 100))
	future := shareOf("op2", "s1", "digest-b", 26, "future")
	if err := c.AddShare("op2", future); !errors.Is(err, impl.ErrShareNotYetValid) {
		t.Fatalf("future share error = %v, want ErrShareNotYetValid", err)
	}
	inside := shareOf("op1", "s1", "digest-a", 15, "inside")
	if err := c.AddShare("op1", inside); err != nil {
		t.Fatalf("inside share failed: %v", err)
	}
	if stats := c.Stats(); stats.AcceptedShares != 1 || stats.RejectedShares != 3 {
		t.Fatalf("stats after window checks = %+v, want one accepted and three rejected", stats)
	}
}

func TestAddShareRejectsDuplicateSigner(t *testing.T) {
	c := newCombiner(8)
	mustRegister(t, c, opSpec("op1", "digest-a", 2, []string{"s1", "s2"}, 0, 0))
	first := shareOf("op1", "s1", "digest-a", 0, "payload-first")
	if err := c.AddShare("op1", first); err != nil {
		t.Fatalf("first share failed: %v", err)
	}
	second := shareOf("op1", "s1", "digest-a", 0, "payload-second")
	if err := c.AddShare("op1", second); !errors.Is(err, impl.ErrDuplicateShare) {
		t.Fatalf("duplicate share error = %v, want ErrDuplicateShare", err)
	}
	stored, ok := c.LookupShare("op1", "s1")
	if !ok || stored.Payload != "payload-first" {
		t.Fatalf("stored share = %+v/%v, want the first payload", stored, ok)
	}
	if _, err := c.Combine("op1"); !errors.Is(err, impl.ErrThresholdNotMet) {
		t.Fatalf("combine with one signer error = %v, want ErrThresholdNotMet", err)
	}
	if err := c.AddShare("op1", shareOf("op1", "s2", "digest-a", 0, "payload-2")); err != nil {
		t.Fatalf("second signer share failed: %v", err)
	}
	combined, err := c.Combine("op1")
	if err != nil {
		t.Fatalf("Combine failed: %v", err)
	}
	if len(combined.Signers) != 2 || combined.Signers[0] != "s1" || combined.Signers[1] != "s2" {
		t.Fatalf("combined signers = %v, want [s1 s2]", combined.Signers)
	}
}

func TestCombineRequiresDistinctSigners(t *testing.T) {
	c := newCombiner(8)
	mustRegister(t, c, opSpec("op1", "digest-a", 3, []string{"s1", "s2", "s3", "s4"}, 0, 0))
	if err := c.SetTick(10); err != nil {
		t.Fatalf("SetTick failed: %v", err)
	}
	if err := c.AddShare("op1", shareOf("op1", "s1", "digest-a", 5, "p1")); err != nil {
		t.Fatalf("share s1 failed: %v", err)
	}
	if err := c.AddShare("op1", shareOf("op1", "s2", "digest-a", 5, "p2")); err != nil {
		t.Fatalf("share s2 failed: %v", err)
	}
	if _, err := c.Combine("op1"); !errors.Is(err, impl.ErrThresholdNotMet) {
		t.Fatalf("combine below threshold error = %v, want ErrThresholdNotMet", err)
	}
	if err := c.AddShare("op1", shareOf("op1", "s3", "digest-a", 5, "p3")); err != nil {
		t.Fatalf("share s3 failed: %v", err)
	}
	combined, err := c.Combine("op1")
	if err != nil {
		t.Fatalf("Combine failed: %v", err)
	}
	if combined.OperationID != "op1" || combined.Digest != "digest-a" || combined.Threshold != 3 || combined.CombinedAt != 10 {
		t.Fatalf("combined = %+v, want op1 digest-a threshold 3 at 10", combined)
	}
	if len(combined.Signers) != 3 || combined.Signers[0] != "s1" || combined.Signers[1] != "s2" || combined.Signers[2] != "s3" {
		t.Fatalf("combined signers = %v, want [s1 s2 s3]", combined.Signers)
	}
	if combined.Signature == "" {
		t.Fatal("combined signature is empty")
	}
}

func TestCombineIsIdempotent(t *testing.T) {
	c := newCombiner(8)
	mustRegister(t, c, opSpec("op1", "digest-a", 1, []string{"s1"}, 0, 0))
	if err := c.SetTick(5); err != nil {
		t.Fatalf("SetTick failed: %v", err)
	}
	if err := c.AddShare("op1", shareOf("op1", "s1", "digest-a", 5, "p1")); err != nil {
		t.Fatalf("share failed: %v", err)
	}
	first, err := c.Combine("op1")
	if err != nil {
		t.Fatalf("first Combine failed: %v", err)
	}
	second, err := c.Combine("op1")
	if err != nil {
		t.Fatalf("second Combine failed: %v", err)
	}
	if second.Signature != first.Signature || second.CombinedAt != first.CombinedAt {
		t.Fatalf("second combined = %+v, want the first signature and instant", second)
	}
	stats := c.Stats()
	if stats.CombinedSignatures != 1 || stats.Sealed != 1 {
		t.Fatalf("stats after repeated combine = %+v, want one combined signature", stats)
	}
}

func TestSharesFromDifferentOperationsStaySeparate(t *testing.T) {
	c := newCombiner(8)
	mustRegister(t, c, opSpec("op-a", "digest-x", 2, []string{"s1", "s2"}, 0, 0))
	mustRegister(t, c, opSpec("op-b", "digest-x", 2, []string{"s1", "s2"}, 0, 0))
	if err := c.AddShare("op-a", shareOf("op-a", "s1", "digest-x", 0, "a1")); err != nil {
		t.Fatalf("share a1 failed: %v", err)
	}
	if err := c.AddShare("op-a", shareOf("op-a", "s2", "digest-x", 0, "a2")); err != nil {
		t.Fatalf("share a2 failed: %v", err)
	}
	if _, err := c.Combine("op-b"); !errors.Is(err, impl.ErrThresholdNotMet) {
		t.Fatalf("foreign operation combine error = %v, want ErrThresholdNotMet", err)
	}
	if err := c.AddShare("op-b", shareOf("op-a", "s1", "digest-x", 0, "a1")); !errors.Is(err, impl.ErrOperationMismatch) {
		t.Fatalf("foreign share error = %v, want ErrOperationMismatch", err)
	}
	shares, err := c.Shares("op-b")
	if err != nil {
		t.Fatalf("Shares failed: %v", err)
	}
	if len(shares) != 0 {
		t.Fatalf("operation b shares = %+v, want none", shares)
	}
	if _, err := c.Combine("op-a"); err != nil {
		t.Fatalf("Combine op-a failed: %v", err)
	}
}

func TestOperationSealedAfterCombine(t *testing.T) {
	c := newCombiner(8)
	mustRegister(t, c, opSpec("op1", "digest-a", 1, []string{"s1", "s2"}, 0, 0))
	if err := c.AddShare("op1", shareOf("op1", "s1", "digest-a", 0, "p1")); err != nil {
		t.Fatalf("share failed: %v", err)
	}
	first, err := c.Combine("op1")
	if err != nil {
		t.Fatalf("Combine failed: %v", err)
	}
	if err := c.AddShare("op1", shareOf("op1", "s2", "digest-a", 0, "p2")); !errors.Is(err, impl.ErrOperationSealed) {
		t.Fatalf("share after combine error = %v, want ErrOperationSealed", err)
	}
	if err := c.SetThreshold("op1", 1); !errors.Is(err, impl.ErrOperationSealed) {
		t.Fatalf("threshold after combine error = %v, want ErrOperationSealed", err)
	}
	again, err := c.Combine("op1")
	if err != nil {
		t.Fatalf("repeated Combine failed: %v", err)
	}
	if again.Signature != first.Signature {
		t.Fatalf("repeated signature = %q, want %q", again.Signature, first.Signature)
	}
}

func TestSharesReportsSortedAcceptedShares(t *testing.T) {
	c := newCombiner(8)
	mustRegister(t, c, opSpec("op1", "digest-a", 3, []string{"s1", "s2", "s3"}, 0, 0))
	for _, signer := range []string{"s3", "s1", "s2"} {
		if err := c.AddShare("op1", shareOf("op1", signer, "digest-a", 0, "payload-"+signer)); err != nil {
			t.Fatalf("share %s failed: %v", signer, err)
		}
	}
	shares, err := c.Shares("op1")
	if err != nil {
		t.Fatalf("Shares failed: %v", err)
	}
	if len(shares) != 3 {
		t.Fatalf("share count = %d, want 3", len(shares))
	}
	for i, want := range []string{"s1", "s2", "s3"} {
		if shares[i].SignerID != want || shares[i].Payload != "payload-"+want {
			t.Fatalf("share %d = %+v, want %s", i, shares[i], want)
		}
	}
}

func TestCombinedSignatureIsDeterministicAcrossCollectionOrder(t *testing.T) {
	left := newCombiner(8)
	right := newCombiner(8)
	spec := opSpec("op1", "digest-a", 2, []string{"s1", "s2"}, 0, 0)
	mustRegister(t, left, spec)
	mustRegister(t, right, spec)
	if err := left.AddShare("op1", shareOf("op1", "s1", "digest-a", 0, "p1")); err != nil {
		t.Fatalf("left share s1 failed: %v", err)
	}
	if err := left.AddShare("op1", shareOf("op1", "s2", "digest-a", 0, "p2")); err != nil {
		t.Fatalf("left share s2 failed: %v", err)
	}
	if err := right.AddShare("op1", shareOf("op1", "s2", "digest-a", 0, "p2")); err != nil {
		t.Fatalf("right share s2 failed: %v", err)
	}
	if err := right.AddShare("op1", shareOf("op1", "s1", "digest-a", 0, "p1")); err != nil {
		t.Fatalf("right share s1 failed: %v", err)
	}
	leftResult, err := left.Combine("op1")
	if err != nil {
		t.Fatalf("left Combine failed: %v", err)
	}
	rightResult, err := right.Combine("op1")
	if err != nil {
		t.Fatalf("right Combine failed: %v", err)
	}
	if leftResult.Signature != rightResult.Signature {
		t.Fatalf("signatures diverged across collection order: %q vs %q", leftResult.Signature, rightResult.Signature)
	}
}

func TestStatsReflectAcceptedAndRejected(t *testing.T) {
	c := newCombiner(8)
	mustRegister(t, c, opSpec("op1", "digest-a", 2, []string{"s1", "s2"}, 0, 0))
	if err := c.AddShare("op1", shareOf("op1", "s1", "digest-a", 0, "p1")); err != nil {
		t.Fatalf("share s1 failed: %v", err)
	}
	if err := c.AddShare("op1", shareOf("op1", "s1", "digest-a", 0, "p1-again")); !errors.Is(err, impl.ErrDuplicateShare) {
		t.Fatalf("duplicate share error = %v, want ErrDuplicateShare", err)
	}
	if err := c.AddShare("op1", shareOf("op1", "s9", "digest-a", 0, "p9")); !errors.Is(err, impl.ErrUnknownSigner) {
		t.Fatalf("unknown signer error = %v, want ErrUnknownSigner", err)
	}
	if _, err := c.Combine("op1"); !errors.Is(err, impl.ErrThresholdNotMet) {
		t.Fatalf("below threshold error = %v, want ErrThresholdNotMet", err)
	}
	stats := c.Stats()
	if stats.Operations != 1 || stats.Sealed != 0 || stats.AcceptedShares != 1 || stats.RejectedShares != 2 || stats.CombinedSignatures != 0 {
		t.Fatalf("stats = %+v, want one operation with one accepted and two rejected shares", stats)
	}
	if err := c.AddShare("op1", shareOf("op1", "s2", "digest-a", 0, "p2")); err != nil {
		t.Fatalf("share s2 failed: %v", err)
	}
	if _, err := c.Combine("op1"); err != nil {
		t.Fatalf("Combine failed: %v", err)
	}
	stats = c.Stats()
	if stats.Sealed != 1 || stats.CombinedSignatures != 1 || stats.AcceptedShares != 2 {
		t.Fatalf("stats after combine = %+v, want one sealed operation and two accepted shares", stats)
	}
}

func TestConcurrentAddShareKeepsOnePerSigner(t *testing.T) {
	c := newCombiner(8)
	mustRegister(t, c, opSpec("op1", "digest-a", 2, []string{"s1", "s2"}, 0, 0))
	const workers = 24
	var wg sync.WaitGroup
	var mu sync.Mutex
	success := 0
	var unexpected error
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := c.AddShare("op1", shareOf("op1", "s1", "digest-a", 0, "payload"))
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				success++
			case errors.Is(err, impl.ErrDuplicateShare):
			case unexpected == nil:
				unexpected = err
			}
		}()
	}
	wg.Wait()
	if unexpected != nil {
		t.Fatalf("concurrent share error = %v, want nil or ErrDuplicateShare", unexpected)
	}
	if success != 1 {
		t.Fatalf("successful shares = %d, want exactly 1", success)
	}
	if stats := c.Stats(); stats.AcceptedShares != 1 {
		t.Fatalf("accepted shares = %d, want 1", stats.AcceptedShares)
	}
	if err := c.AddShare("op1", shareOf("op1", "s2", "digest-a", 0, "payload-2")); err != nil {
		t.Fatalf("second signer share failed: %v", err)
	}
	if _, err := c.Combine("op1"); err != nil {
		t.Fatalf("Combine failed: %v", err)
	}
}

func TestSnapshotRestorePreservesApprovalState(t *testing.T) {
	c := newCombiner(8)
	if err := c.SetTick(10); err != nil {
		t.Fatalf("SetTick failed: %v", err)
	}
	mustRegister(t, c, opSpec("op-a", "digest-a", 2, []string{"s1", "s2"}, 0, 100))
	if err := c.AddShare("op-a", shareOf("op-a", "s1", "digest-a", 5, "a1")); err != nil {
		t.Fatalf("share a1 failed: %v", err)
	}
	if err := c.AddShare("op-a", shareOf("op-a", "s2", "digest-a", 5, "a2")); err != nil {
		t.Fatalf("share a2 failed: %v", err)
	}
	combined, err := c.Combine("op-a")
	if err != nil {
		t.Fatalf("Combine failed: %v", err)
	}
	mustRegister(t, c, opSpec("op-b", "digest-b", 3, []string{"s1", "s2", "s3"}, 0, 100))
	if err := c.AddShare("op-b", shareOf("op-b", "s1", "digest-b", 6, "b1")); err != nil {
		t.Fatalf("share b1 failed: %v", err)
	}
	before := c.Stats()
	data, err := c.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newCombiner(8)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	op, err := restored.Operation("op-a")
	if err != nil {
		t.Fatalf("restored Operation failed: %v", err)
	}
	if !op.Sealed || op.Threshold != 2 || op.Digest != "digest-a" {
		t.Fatalf("restored operation = %+v, want a sealed threshold 2 operation", op)
	}
	shares, err := restored.Shares("op-b")
	if err != nil {
		t.Fatalf("restored Shares failed: %v", err)
	}
	if len(shares) != 1 || shares[0].SignerID != "s1" || shares[0].Payload != "b1" {
		t.Fatalf("restored shares = %+v, want one share from s1", shares)
	}
	again, err := restored.Combine("op-a")
	if err != nil {
		t.Fatalf("restored Combine failed: %v", err)
	}
	if again.Signature != combined.Signature {
		t.Fatalf("restored signature = %q, want %q", again.Signature, combined.Signature)
	}
	if restored.Stats() != before {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), before)
	}
	if err := restored.Restore([]byte("garbage")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if restored.Stats() != before {
		t.Fatalf("stats after malformed restore = %+v, want %+v", restored.Stats(), before)
	}
	last, err := restored.Combine("op-a")
	if err != nil || last.Signature != combined.Signature {
		t.Fatalf("signature after malformed restore = %+v/%v, want %q", last, err, combined.Signature)
	}
}
