package task

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"sync"
)

// Errors reported while registering signer keys and checking one secure path.
var (
	ErrInvalidRequest = errors.New("invalid request")
	ErrKeyExists      = errors.New("signer key already registered")
	ErrKeyNotFound    = errors.New("signer key not registered")
	ErrSegmentOrder   = errors.New("segment order invalid")
	ErrDuplicateAS    = errors.New("autonomous system repeated in path")
	ErrDigestMismatch = errors.New("segment digest mismatch")
	ErrBadSignature   = errors.New("segment signature invalid")
	ErrSignerMismatch = errors.New("signer does not match segment")
	ErrSegmentBudget  = errors.New("segment count exceeds limit")
	ErrExpired        = errors.New("segment signature expired")
	ErrBadSnapshot    = errors.New("malformed bgpsec snapshot")
)

const (
	bgpsecDigestDomain    = "gsb/batch66-go-safety-net-01:segment-digest:v1"
	bgpsecSnapshotMagic   = "gsb/batch66-go-safety-net-01:bgpsec-snapshot"
	bgpsecSnapshotVersion = 1
)

// BgpsecConfig carries the neighbor anchor, the segment bound and the single
// signature algorithm accepted for a secure path.
type BgpsecConfig struct {
	NeighborAS  uint32
	MaxSegments int
	Algorithm   string
}

// PathSegment is one per-autonomous-system hop of a secure path. The digest of
// a segment covers the previous digest, so the chain can be recomputed hop by
// hop from the registered neighbor anchor.
type PathSegment struct {
	Index      int
	ASN        uint32
	SignerASN  uint32
	Algorithm  string
	PrevDigest string
	Digest     string
	Signature  string
	ExpiresAt  int64
}

// PathVerdict reports the accepted chain length, the last autonomous system
// and the digests recomputed during verification.
type PathVerdict struct {
	Segments    int
	TerminalASN uint32
	Digests     []string
}

// BgpsecStats reports registered keys and verification counters.
type BgpsecStats struct {
	Keys            int
	PathsValid      int
	PathsRejected   int
	SegmentsChecked int
}

// bgpsecSnapshot is the versioned, self-describing on-disk/byte encoding of
// the whole validator state.
type bgpsecSnapshot struct {
	Magic   string              `json:"magic"`
	Version int                 `json:"version"`
	Config  BgpsecConfig        `json:"config"`
	Now     int64               `json:"now"`
	Keys    []bgpsecSnapshotKey `json:"keys"`
	Stats   BgpsecStats         `json:"stats"`
}

type bgpsecSnapshotKey struct {
	ASN uint32 `json:"asn"`
	Key string `json:"key"`
}

// BgpsecPathValidation owns the registered signer keys and verifies secure
// path segments hop by hop. Every exported operation takes the same mutex so
// concurrent verification, registration and snapshotting are serialized and
// the counters can never be lost or double counted.
type BgpsecPathValidation struct {
	cfg   BgpsecConfig
	now   int64
	mu    sync.Mutex
	keys  map[uint32]string
	stats BgpsecStats
}

// NewBgpsecPathValidation builds an empty validator with the given limits.
func NewBgpsecPathValidation(cfg BgpsecConfig) *BgpsecPathValidation {
	return &BgpsecPathValidation{
		cfg:  cfg,
		keys: make(map[uint32]string),
	}
}

// Config returns the limits the validator was built with.
func (v *BgpsecPathValidation) Config() BgpsecConfig {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.cfg
}

// SetNow moves the logical clock used for signature expiry checks.
func (v *BgpsecPathValidation) SetNow(now int64) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.now = now
}

// anchorDigest is the trust anchor every first segment must chain to. It is a
// deterministic function of the configured neighbor and accepted algorithm so
// building and verifying always derive the same root.
func anchorDigest(cfg BgpsecConfig) string {
	raw := fmt.Sprintf("%s|anchor|algorithm=%s|neighbor-asn=%d",
		bgpsecDigestDomain, cfg.Algorithm, cfg.NeighborAS)
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

// AnchorDigest returns the digest the first segment must chain to.
func (v *BgpsecPathValidation) AnchorDigest() string {
	v.mu.Lock()
	defer v.mu.Unlock()
	return anchorDigest(v.cfg)
}

// RegisterKey registers the signing key of one autonomous system. A blank key
// is an invalid request and registering an ASN that already has a key fails
// with ErrKeyExists.
func (v *BgpsecPathValidation) RegisterKey(asn uint32, key string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if key == "" {
		return ErrInvalidRequest
	}
	if _, exists := v.keys[asn]; exists {
		return ErrKeyExists
	}
	v.keys[asn] = key
	v.stats.Keys = len(v.keys)
	return nil
}

// RemoveKey removes the signing key of one autonomous system. Removing an ASN
// without a registered key returns ErrKeyNotFound.
func (v *BgpsecPathValidation) RemoveKey(asn uint32) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if _, exists := v.keys[asn]; !exists {
		return ErrKeyNotFound
	}
	delete(v.keys, asn)
	v.stats.Keys = len(v.keys)
	return nil
}

// segmentDigest computes the chain digest of one segment. The digest is
// determined solely by the previous digest and the ASN declared by the
// segment, which is what makes the chain recomputable hop by hop.
func segmentDigest(seg PathSegment) string {
	hasher := sha256.New()
	fmt.Fprintf(hasher, "%s\n", bgpsecDigestDomain)
	fmt.Fprintf(hasher, "asn=%d\n", seg.ASN)
	fmt.Fprintf(hasher, "prev=%s\n", seg.PrevDigest)
	return hex.EncodeToString(hasher.Sum(nil))
}

// SegmentDigest recomputes the digest of one segment.
func (v *BgpsecPathValidation) SegmentDigest(seg PathSegment) string {
	return segmentDigest(seg)
}

// signDigest produces the HMAC-SHA256 signature of a recomputed digest using
// the key of the segment's declared autonomous system.
func signDigest(key, digest string) string {
	mac := hmac.New(sha256.New, []byte(key))
	_, _ = mac.Write([]byte(digest))
	return hex.EncodeToString(mac.Sum(nil))
}

// BuildSegment assembles one signed segment for an autonomous system. The
// index must start at 1, the previous digest must be non-empty and the ASN
// must have a registered signing key. The signature is produced by that
// ASN's own key.
func (v *BgpsecPathValidation) BuildSegment(asn uint32, index int, prevDigest string, expiresAt int64) (PathSegment, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.buildSegmentLocked(asn, index, prevDigest, expiresAt)
}

func (v *BgpsecPathValidation) buildSegmentLocked(asn uint32, index int, prevDigest string, expiresAt int64) (PathSegment, error) {
	if index < 1 {
		return PathSegment{}, ErrInvalidRequest
	}
	if prevDigest == "" {
		return PathSegment{}, ErrInvalidRequest
	}
	key, registered := v.keys[asn]
	if !registered {
		return PathSegment{}, ErrKeyNotFound
	}
	seg := PathSegment{
		Index:      index,
		ASN:        asn,
		SignerASN:  asn,
		Algorithm:  v.cfg.Algorithm,
		PrevDigest: prevDigest,
		ExpiresAt:  expiresAt,
	}
	seg.Digest = segmentDigest(seg)
	seg.Signature = signDigest(key, seg.Digest)
	return seg, nil
}

// BuildPath assembles the whole segment chain for the given autonomous
// systems in order. An empty ASN list is an invalid request and a list longer
// than MaxSegments fails closed with ErrSegmentBudget without returning any
// segment.
func (v *BgpsecPathValidation) BuildPath(asns []uint32, expiresAt int64) ([]PathSegment, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	if len(asns) == 0 {
		return nil, ErrInvalidRequest
	}
	if len(asns) > v.cfg.MaxSegments {
		return nil, ErrSegmentBudget
	}

	segments := make([]PathSegment, 0, len(asns))
	prevDigest := anchorDigest(v.cfg)
	for position, asn := range asns {
		seg, err := v.buildSegmentLocked(asn, position+1, prevDigest, expiresAt)
		if err != nil {
			return nil, err
		}
		segments = append(segments, seg)
		prevDigest = seg.Digest
	}
	return segments, nil
}

// ValidateShape checks segment count, contiguous indexes starting at 1, the
// accepted algorithm, signer/ASN identity and duplicate ASNs without
// recomputing digests or verifying signatures. It never reorders segments.
func (v *BgpsecPathValidation) ValidateShape(segments []PathSegment) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.validateShapeLocked(segments)
}

func (v *BgpsecPathValidation) validateShapeLocked(segments []PathSegment) error {
	if len(segments) == 0 {
		return ErrInvalidRequest
	}
	if len(segments) > v.cfg.MaxSegments {
		return ErrSegmentBudget
	}
	seenASN := make(map[uint32]struct{}, len(segments))
	for position, seg := range segments {
		if seg.Index != position+1 {
			return ErrSegmentOrder
		}
		if seg.Algorithm != v.cfg.Algorithm {
			return ErrInvalidRequest
		}
		if seg.SignerASN != seg.ASN {
			return ErrSignerMismatch
		}
		if _, repeated := seenASN[seg.ASN]; repeated {
			return ErrDuplicateAS
		}
		seenASN[seg.ASN] = struct{}{}
	}
	return nil
}

// VerifyPath treats the supplied segments as one atomic secure path. It first
// validates shape (count, order, algorithm, signer, duplicate ASN), then
// recomputes the digest chain hop by hop from the neighbor anchor, and only
// then checks expiry, signer keys and signatures. Any single failure rejects
// the whole path; no partial verdict or reusable conclusion is returned.
//
// Every call accounts for exactly one path in the valid/rejected counters and
// adds the number of segment records presented to SegmentsChecked, all under
// the validator mutex so concurrent calls cannot lose or duplicate counts.
func (v *BgpsecPathValidation) VerifyPath(segments []PathSegment) (PathVerdict, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	v.stats.SegmentsChecked += len(segments)

	verdict, err := v.verifyLocked(segments)
	if err != nil {
		v.stats.PathsRejected++
		return PathVerdict{}, err
	}
	v.stats.PathsValid++
	return verdict, nil
}

func (v *BgpsecPathValidation) verifyLocked(segments []PathSegment) (PathVerdict, error) {
	if err := v.validateShapeLocked(segments); err != nil {
		return PathVerdict{}, err
	}

	// Phase 1: recompute the digest chain in original order. The root previous
	// digest must be the configured neighbor anchor and every later previous
	// digest must be the recomputed digest of the preceding segment.
	digests := make([]string, 0, len(segments))
	expectedPrev := anchorDigest(v.cfg)
	for _, seg := range segments {
		if seg.PrevDigest != expectedPrev {
			return PathVerdict{}, ErrDigestMismatch
		}
		digest := segmentDigest(seg)
		if digest != seg.Digest {
			return PathVerdict{}, ErrDigestMismatch
		}
		digests = append(digests, digest)
		expectedPrev = digest
	}

	// Phase 2: expiry, registered signer key and signature for every hop.
	for i, seg := range segments {
		if v.now > seg.ExpiresAt {
			return PathVerdict{}, ErrExpired
		}
		key, registered := v.keys[seg.SignerASN]
		if !registered {
			return PathVerdict{}, ErrKeyNotFound
		}
		digest := digests[i]
		expectedSignature := signDigest(key, digest)
		if !hmac.Equal([]byte(expectedSignature), []byte(seg.Signature)) {
			return PathVerdict{}, ErrBadSignature
		}
	}

	return PathVerdict{
		Segments:    len(segments),
		TerminalASN: segments[len(segments)-1].ASN,
		Digests:     digests,
	}, nil
}

// Stats reports registered keys and verification counters.
func (v *BgpsecPathValidation) Stats() BgpsecStats {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.stats
}

// Snapshot exports the config, logical clock, registered keys and all
// counters as one versioned byte payload.
func (v *BgpsecPathValidation) Snapshot() ([]byte, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	snap := bgpsecSnapshot{
		Magic:   bgpsecSnapshotMagic,
		Version: bgpsecSnapshotVersion,
		Config:  v.cfg,
		Now:     v.now,
		Stats:   v.stats,
		Keys:    make([]bgpsecSnapshotKey, 0, len(v.keys)),
	}
	for asn, key := range v.keys {
		snap.Keys = append(snap.Keys, bgpsecSnapshotKey{ASN: asn, Key: key})
	}
	sort.Slice(snap.Keys, func(i, j int) bool {
		return snap.Keys[i].ASN < snap.Keys[j].ASN
	})

	data, err := json.Marshal(&snap)
	if err != nil {
		return nil, fmt.Errorf("encode bgpsec snapshot: %w", err)
	}
	return data, nil
}

// Restore replaces the whole validator state from a snapshot. The payload is
// fully parsed and validated before any state is touched, so an empty or
// unrecognizable payload returns ErrBadSnapshot and leaves the existing
// state unchanged.
func (v *BgpsecPathValidation) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var snap bgpsecSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if snap.Magic != bgpsecSnapshotMagic || snap.Version != bgpsecSnapshotVersion {
		return ErrBadSnapshot
	}

	keys := make(map[uint32]string, len(snap.Keys))
	for _, entry := range snap.Keys {
		if entry.Key == "" {
			return ErrBadSnapshot
		}
		if _, exists := keys[entry.ASN]; exists {
			return ErrBadSnapshot
		}
		keys[entry.ASN] = entry.Key
	}
	if snap.Stats.Keys < 0 || snap.Stats.PathsValid < 0 ||
		snap.Stats.PathsRejected < 0 || snap.Stats.SegmentsChecked < 0 {
		return ErrBadSnapshot
	}

	v.mu.Lock()
	defer v.mu.Unlock()
	v.cfg = snap.Config
	v.now = snap.Now
	v.keys = keys
	v.stats = snap.Stats
	v.stats.Keys = len(keys)
	return nil
}
