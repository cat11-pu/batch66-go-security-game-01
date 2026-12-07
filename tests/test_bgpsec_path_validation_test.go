package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch66-go-safety-net-01"
)

const (
	bgpsecNow       = int64(1_800_000_000)
	bgpsecAlgorithm = "hmac-sha256"
)

func newBgpsecValidator(maxSegments int) *impl.BgpsecPathValidation {
	v := impl.NewBgpsecPathValidation(impl.BgpsecConfig{
		NeighborAS:  64500,
		MaxSegments: maxSegments,
		Algorithm:   bgpsecAlgorithm,
	})
	v.SetNow(bgpsecNow)
	return v
}

func mustBgpsecKey(t *testing.T, v *impl.BgpsecPathValidation, asn uint32, key string) {
	t.Helper()
	if err := v.RegisterKey(asn, key); err != nil {
		t.Fatalf("RegisterKey(%d) failed: %v", asn, err)
	}
}

func mustBgpsecPath(t *testing.T, v *impl.BgpsecPathValidation, asns []uint32) []impl.PathSegment {
	t.Helper()
	segments, err := v.BuildPath(asns, bgpsecNow+3600)
	if err != nil {
		t.Fatalf("BuildPath(%v) failed: %v", asns, err)
	}
	return segments
}

func TestRegisterKeyValidatesAndRemoves(t *testing.T) {
	v := newBgpsecValidator(4)
	if v.Config().MaxSegments != 4 || v.Config().NeighborAS != 64500 || v.Config().Algorithm != bgpsecAlgorithm {
		t.Fatalf("Config = %+v, want the configured limits", v.Config())
	}
	if err := v.RegisterKey(64500, ""); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank key error = %v, want ErrInvalidRequest", err)
	}
	mustBgpsecKey(t, v, 64500, "anchor-secret")
	if err := v.RegisterKey(64500, "other-secret"); !errors.Is(err, impl.ErrKeyExists) {
		t.Fatalf("duplicate key error = %v, want ErrKeyExists", err)
	}
	if err := v.RemoveKey(64500); err != nil {
		t.Fatalf("RemoveKey failed: %v", err)
	}
	if err := v.RemoveKey(64500); !errors.Is(err, impl.ErrKeyNotFound) {
		t.Fatalf("second RemoveKey error = %v, want ErrKeyNotFound", err)
	}
	if stats := v.Stats(); stats.Keys != 0 || stats.PathsValid != 0 || stats.PathsRejected != 0 {
		t.Fatalf("Stats = %+v, want empty counters", stats)
	}
}

func TestBuildSegmentRequiresRegisteredKey(t *testing.T) {
	v := newBgpsecValidator(4)
	anchor := v.AnchorDigest()
	if anchor == "" {
		t.Fatal("AnchorDigest returned an empty digest")
	}
	if _, err := v.BuildSegment(64501, 1, anchor, bgpsecNow+600); !errors.Is(err, impl.ErrKeyNotFound) {
		t.Fatalf("unregistered build error = %v, want ErrKeyNotFound", err)
	}
	mustBgpsecKey(t, v, 64501, "as-64501")
	if _, err := v.BuildSegment(64501, 0, anchor, bgpsecNow+600); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero index error = %v, want ErrInvalidRequest", err)
	}
	if _, err := v.BuildSegment(64501, 1, "", bgpsecNow+600); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank previous digest error = %v, want ErrInvalidRequest", err)
	}
	segment, err := v.BuildSegment(64501, 1, anchor, bgpsecNow+600)
	if err != nil {
		t.Fatalf("BuildSegment failed: %v", err)
	}
	if segment.Index != 1 || segment.ASN != 64501 || segment.SignerASN != 64501 {
		t.Fatalf("segment identity = %+v, want index 1 signed by 64501", segment)
	}
	if segment.Algorithm != bgpsecAlgorithm || segment.PrevDigest != anchor {
		t.Fatalf("segment chain fields = %+v", segment)
	}
	if segment.Digest == "" || segment.Signature == "" {
		t.Fatalf("segment digest or signature is empty: %+v", segment)
	}
	if segment.ExpiresAt != bgpsecNow+600 {
		t.Fatalf("ExpiresAt = %d, want %d", segment.ExpiresAt, bgpsecNow+600)
	}
}

func TestBuildPathProducesContiguousChain(t *testing.T) {
	v := newBgpsecValidator(4)
	for _, asn := range []uint32{64500, 64501, 64502, 64503} {
		mustBgpsecKey(t, v, asn, fmt.Sprintf("key-%d", asn))
	}
	segments := mustBgpsecPath(t, v, []uint32{64501, 64502, 64503})
	if len(segments) != 3 {
		t.Fatalf("segments = %d, want 3", len(segments))
	}
	if segments[0].PrevDigest != v.AnchorDigest() {
		t.Fatalf("first previous digest = %q, want anchor %q", segments[0].PrevDigest, v.AnchorDigest())
	}
	for i, segment := range segments {
		if segment.Index != i+1 {
			t.Fatalf("segment %d index = %d, want %d", i, segment.Index, i+1)
		}
		if segment.ASN != uint32(64501+i) {
			t.Fatalf("segment %d ASN = %d, want %d", i, segment.ASN, 64501+i)
		}
		if segment.Digest == "" || segment.Signature == "" {
			t.Fatalf("segment %d is missing digest or signature: %+v", i, segment)
		}
		if segment.Digest != v.SegmentDigest(segment) {
			t.Fatalf("segment %d digest is not reproducible", i)
		}
		if i > 0 && segment.PrevDigest != segments[i-1].Digest {
			t.Fatalf("segment %d previous digest does not chain to segment %d", i, i-1)
		}
	}
}

func TestBuildPathEnforcesSegmentBudget(t *testing.T) {
	v := newBgpsecValidator(2)
	for _, asn := range []uint32{64500, 64501, 64502, 64503} {
		mustBgpsecKey(t, v, asn, fmt.Sprintf("key-%d", asn))
	}
	if _, err := v.BuildPath([]uint32{64501, 64502, 64503}, bgpsecNow+600); !errors.Is(err, impl.ErrSegmentBudget) {
		t.Fatalf("oversized build error = %v, want ErrSegmentBudget", err)
	}
	segments := mustBgpsecPath(t, v, []uint32{64501, 64502})
	if len(segments) != 2 {
		t.Fatalf("segments = %d, want 2 at the limit", len(segments))
	}
	if _, err := v.BuildPath(nil, bgpsecNow+600); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty build error = %v, want ErrInvalidRequest", err)
	}
}

func TestVerifyPathAcceptsBuiltPath(t *testing.T) {
	v := newBgpsecValidator(4)
	for _, asn := range []uint32{64500, 64501, 64502, 64503} {
		mustBgpsecKey(t, v, asn, fmt.Sprintf("key-%d", asn))
	}
	segments := mustBgpsecPath(t, v, []uint32{64501, 64502, 64503})
	verdict, err := v.VerifyPath(segments)
	if err != nil {
		t.Fatalf("VerifyPath failed: %v", err)
	}
	if verdict.Segments != 3 || verdict.TerminalASN != 64503 || len(verdict.Digests) != 3 {
		t.Fatalf("verdict = %+v, want three segments ending at 64503", verdict)
	}
	stats := v.Stats()
	if stats.Keys != 4 || stats.PathsValid != 1 || stats.PathsRejected != 0 || stats.SegmentsChecked != 3 {
		t.Fatalf("stats = %+v, want four keys and one accepted path", stats)
	}
}

func TestVerifyPathRejectsEmptyPath(t *testing.T) {
	v := newBgpsecValidator(4)
	if _, err := v.VerifyPath(nil); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("nil path error = %v, want ErrInvalidRequest", err)
	}
	if _, err := v.VerifyPath([]impl.PathSegment{}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty path error = %v, want ErrInvalidRequest", err)
	}
	if stats := v.Stats(); stats.PathsRejected != 2 || stats.PathsValid != 0 {
		t.Fatalf("stats = %+v, want two rejected paths", stats)
	}
}

func TestVerifyPathRejectsIndexGap(t *testing.T) {
	v := newBgpsecValidator(4)
	for _, asn := range []uint32{64500, 64501, 64502, 64503} {
		mustBgpsecKey(t, v, asn, fmt.Sprintf("key-%d", asn))
	}
	segments := mustBgpsecPath(t, v, []uint32{64501, 64502, 64503})
	broken := []impl.PathSegment{segments[0], segments[2]}
	if err := v.ValidateShape(broken); !errors.Is(err, impl.ErrSegmentOrder) {
		t.Fatalf("shape error = %v, want ErrSegmentOrder", err)
	}
	if _, err := v.VerifyPath(broken); !errors.Is(err, impl.ErrSegmentOrder) {
		t.Fatalf("gap verification error = %v, want ErrSegmentOrder", err)
	}
	if stats := v.Stats(); stats.PathsValid != 0 || stats.PathsRejected != 1 {
		t.Fatalf("stats = %+v, want one rejected path", stats)
	}
}

func TestVerifyPathRejectsReorderedSegments(t *testing.T) {
	v := newBgpsecValidator(4)
	for _, asn := range []uint32{64500, 64501, 64502, 64503} {
		mustBgpsecKey(t, v, asn, fmt.Sprintf("key-%d", asn))
	}
	segments := mustBgpsecPath(t, v, []uint32{64501, 64502, 64503})
	broken := []impl.PathSegment{segments[1], segments[0], segments[2]}
	if _, err := v.VerifyPath(broken); !errors.Is(err, impl.ErrSegmentOrder) {
		t.Fatalf("reordered verification error = %v, want ErrSegmentOrder", err)
	}
}

func TestVerifyPathRejectsTamperedASN(t *testing.T) {
	v := newBgpsecValidator(4)
	for _, asn := range []uint32{64500, 64501, 64502, 64510} {
		mustBgpsecKey(t, v, asn, fmt.Sprintf("key-%d", asn))
	}
	segments := mustBgpsecPath(t, v, []uint32{64501, 64502})
	segments[1].ASN = 64510
	segments[1].SignerASN = 64510
	if _, err := v.VerifyPath(segments); !errors.Is(err, impl.ErrDigestMismatch) {
		t.Fatalf("tampered ASN error = %v, want ErrDigestMismatch", err)
	}
}

func TestVerifyPathRejectsTamperedSignature(t *testing.T) {
	v := newBgpsecValidator(4)
	for _, asn := range []uint32{64500, 64501, 64502} {
		mustBgpsecKey(t, v, asn, fmt.Sprintf("key-%d", asn))
	}
	segments := mustBgpsecPath(t, v, []uint32{64501, 64502})
	segments[1].Signature = segments[1].Signature + "00"
	if _, err := v.VerifyPath(segments); !errors.Is(err, impl.ErrBadSignature) {
		t.Fatalf("tampered signature error = %v, want ErrBadSignature", err)
	}
}

func TestVerifyPathRejectsSignerMismatch(t *testing.T) {
	v := newBgpsecValidator(4)
	for _, asn := range []uint32{64500, 64501, 64502} {
		mustBgpsecKey(t, v, asn, fmt.Sprintf("key-%d", asn))
	}
	segments := mustBgpsecPath(t, v, []uint32{64501, 64502})
	segments[1].SignerASN = 64501
	if err := v.ValidateShape(segments); !errors.Is(err, impl.ErrSignerMismatch) {
		t.Fatalf("shape error = %v, want ErrSignerMismatch", err)
	}
	if _, err := v.VerifyPath(segments); !errors.Is(err, impl.ErrSignerMismatch) {
		t.Fatalf("verification error = %v, want ErrSignerMismatch", err)
	}
}

func TestVerifyPathRejectsUnknownSignerKey(t *testing.T) {
	v := newBgpsecValidator(4)
	for _, asn := range []uint32{64500, 64501, 64502} {
		mustBgpsecKey(t, v, asn, fmt.Sprintf("key-%d", asn))
	}
	segments := mustBgpsecPath(t, v, []uint32{64501, 64502})
	if err := v.RemoveKey(64502); err != nil {
		t.Fatalf("RemoveKey failed: %v", err)
	}
	if _, err := v.VerifyPath(segments); !errors.Is(err, impl.ErrKeyNotFound) {
		t.Fatalf("unknown signer error = %v, want ErrKeyNotFound", err)
	}
}

func TestVerifyPathRejectsBrokenDigestChain(t *testing.T) {
	v := newBgpsecValidator(4)
	for _, asn := range []uint32{64500, 64501, 64502, 64503} {
		mustBgpsecKey(t, v, asn, fmt.Sprintf("key-%d", asn))
	}
	segments := mustBgpsecPath(t, v, []uint32{64501, 64502, 64503})
	segments[2].PrevDigest = segments[0].Digest
	if _, err := v.VerifyPath(segments); !errors.Is(err, impl.ErrDigestMismatch) {
		t.Fatalf("broken chain error = %v, want ErrDigestMismatch", err)
	}
}

func TestConcurrentVerifyIsAtomic(t *testing.T) {
	v := newBgpsecValidator(4)
	for _, asn := range []uint32{64500, 64501, 64502} {
		mustBgpsecKey(t, v, asn, fmt.Sprintf("key-%d", asn))
	}
	segments := mustBgpsecPath(t, v, []uint32{64501, 64502})

	const workers = 24
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			verdict, err := v.VerifyPath(segments)
			if err != nil {
				errs <- err
				return
			}
			if verdict.Segments != 2 || verdict.TerminalASN != 64502 {
				errs <- fmt.Errorf("verdict = %+v", verdict)
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent verification error: %v", err)
	}
	stats := v.Stats()
	if stats.PathsValid != workers || stats.PathsRejected != 0 || stats.SegmentsChecked != workers*2 {
		t.Fatalf("stats = %+v, want %d accepted paths and %d segments", stats, workers, workers*2)
	}
}

func TestSnapshotRestorePreservesKeysAndCounters(t *testing.T) {
	v := newBgpsecValidator(4)
	for _, asn := range []uint32{64500, 64501, 64502} {
		mustBgpsecKey(t, v, asn, fmt.Sprintf("key-%d", asn))
	}
	segments := mustBgpsecPath(t, v, []uint32{64501, 64502})
	before := v.Stats()
	data, err := v.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newBgpsecValidator(4)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != v.Config() {
		t.Fatalf("restored Config = %+v, want %+v", restored.Config(), v.Config())
	}
	if restored.Stats().Keys != 3 {
		t.Fatalf("restored keys = %d, want 3", restored.Stats().Keys)
	}
	verdict, err := restored.VerifyPath(segments)
	if err != nil {
		t.Fatalf("verification after restore failed: %v", err)
	}
	if verdict.TerminalASN != 64502 {
		t.Fatalf("verdict after restore = %+v", verdict)
	}
	if restored.Stats().PathsValid != before.PathsValid+1 {
		t.Fatalf("restored valid counter = %d, want %d", restored.Stats().PathsValid, before.PathsValid+1)
	}
	if err := restored.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := restored.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if _, err := restored.VerifyPath(segments); err != nil {
		t.Fatalf("state after rejected restore is broken: %v", err)
	}
}
