package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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

// BgpsecPathValidation owns the registered signer keys and verifies secure
// path segments hop by hop.
type BgpsecPathValidation struct {
	cfg BgpsecConfig
	now int64
	mu  sync.Mutex
}

// NewBgpsecPathValidation builds an empty validator with the given limits.
func NewBgpsecPathValidation(cfg BgpsecConfig) *BgpsecPathValidation {
	return &BgpsecPathValidation{cfg: cfg}
}

// Config returns the limits the validator was built with.
func (v *BgpsecPathValidation) Config() BgpsecConfig {
	return v.cfg
}

// SetNow moves the logical clock used for signature expiry checks.
func (v *BgpsecPathValidation) SetNow(now int64) {
	v.now = now
}

// AnchorDigest returns the digest the first segment must chain to.
func (v *BgpsecPathValidation) AnchorDigest() string {
	return ""
}

// RegisterKey registers the signing key of one autonomous system.
func (v *BgpsecPathValidation) RegisterKey(asn uint32, key string) error {
	return errNotImplemented
}

// RemoveKey removes the signing key of one autonomous system.
func (v *BgpsecPathValidation) RemoveKey(asn uint32) error {
	return errNotImplemented
}

// BuildSegment assembles one signed segment for an autonomous system.
func (v *BgpsecPathValidation) BuildSegment(asn uint32, index int, prevDigest string, expiresAt int64) (PathSegment, error) {
	return PathSegment{}, errNotImplemented
}

// BuildPath assembles the whole segment chain for the given autonomous systems.
func (v *BgpsecPathValidation) BuildPath(asns []uint32, expiresAt int64) ([]PathSegment, error) {
	return nil, errNotImplemented
}

// SegmentDigest recomputes the digest of one segment.
func (v *BgpsecPathValidation) SegmentDigest(seg PathSegment) string {
	return ""
}

// ValidateShape checks indexes, algorithm and signer consistency without
// verifying digests or signatures.
func (v *BgpsecPathValidation) ValidateShape(segments []PathSegment) error {
	return errNotImplemented
}

// VerifyPath recomputes the digest chain and verifies every signature.
func (v *BgpsecPathValidation) VerifyPath(segments []PathSegment) (PathVerdict, error) {
	return PathVerdict{}, errNotImplemented
}

// Stats reports registered keys and verification counters.
func (v *BgpsecPathValidation) Stats() BgpsecStats {
	return BgpsecStats{}
}

// Snapshot exports keys, the logical clock and counters.
func (v *BgpsecPathValidation) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole validator state from a snapshot.
func (v *BgpsecPathValidation) Restore(data []byte) error {
	return errNotImplemented
}
