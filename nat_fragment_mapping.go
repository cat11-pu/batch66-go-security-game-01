package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering public addresses and rewriting fragments.
var (
	ErrInvalidRequest  = errors.New("invalid request")
	ErrPublicExists    = errors.New("public address already registered")
	ErrPublicNotFound  = errors.New("public address not registered")
	ErrBadOffset       = errors.New("fragment offset out of range")
	ErrNoMapping       = errors.New("fragment mapping not found")
	ErrMappingBudget   = errors.New("mapping count exceeds limit")
	ErrIDBudget        = errors.New("no external fragment identifier available")
	ErrMappingNotFound = errors.New("mapping not found")
	ErrBadSnapshot     = errors.New("malformed fragment snapshot")
)

// FragmentConfig carries mapping budget, lifetime, the first external
// identifier and the highest accepted fragment offset.
type FragmentConfig struct {
	MaxMappings int
	MappingTTL  int64
	FirstID     uint16
	MaxOffset   int
}

// FragmentKey identifies one outbound fragment stream.
type FragmentKey struct {
	SrcIP    string
	DstIP    string
	Protocol string
	ID       uint16
}

// Fragment is one received fragment of an outbound datagram.
type Fragment struct {
	SrcIP    string
	DstIP    string
	Protocol string
	ID       uint16
	Offset   int
	More     bool
	Payload  []byte
	Checksum uint16
}

// Mapping is the translation state created by the first fragment of a stream.
type Mapping struct {
	Key        FragmentKey
	PublicIP   string
	ExternalID uint16
	InternalIP string
	CreatedAt  int64
	ExpiresAt  int64
	Fragments  int
}

// RewriteResult is one fragment after address and identifier rewriting.
type RewriteResult struct {
	SrcIP    string
	DstIP    string
	ID       uint16
	Offset   int
	More     bool
	Checksum uint16
}

// FragmentStats reports registered public addresses and translation counters.
type FragmentStats struct {
	Publics   int
	Mappings  int
	Fragments int
	Released  int
}

// NatFragmentMapping owns public addresses and fragment mappings.
type NatFragmentMapping struct {
	cfg FragmentConfig
	now int64
	mu  sync.Mutex
}

// NewNatFragmentMapping builds an empty translator with the given limits.
func NewNatFragmentMapping(cfg FragmentConfig) *NatFragmentMapping {
	return &NatFragmentMapping{cfg: cfg}
}

// Config returns the limits the translator was built with.
func (m *NatFragmentMapping) Config() FragmentConfig {
	return m.cfg
}

// SetNow moves the logical clock used for mapping expiry.
func (m *NatFragmentMapping) SetNow(now int64) {
	m.now = now
}

// RegisterPublic registers one public address that fragments may use.
func (m *NatFragmentMapping) RegisterPublic(ip string) error {
	return errNotImplemented
}

// Translate rewrites one fragment, creating a mapping for the first fragment.
func (m *NatFragmentMapping) Translate(publicIP string, frag Fragment) (RewriteResult, error) {
	return RewriteResult{}, errNotImplemented
}

// Lookup returns the active mapping of one fragment key.
func (m *NatFragmentMapping) Lookup(key FragmentKey) (Mapping, bool) {
	return Mapping{}, false
}

// Release removes one mapping.
func (m *NatFragmentMapping) Release(key FragmentKey) error {
	return errNotImplemented
}

// ReleaseEndpoint removes every active mapping of one internal endpoint.
func (m *NatFragmentMapping) ReleaseEndpoint(internalIP string) int {
	return 0
}

// Sweep reclaims all expired mappings and returns how many were removed.
func (m *NatFragmentMapping) Sweep() int {
	return 0
}

// Checksum computes the transport checksum for one datagram.
func (m *NatFragmentMapping) Checksum(srcIP, dstIP string, payload []byte) uint16 {
	return 0
}

// VerifyChecksum reports whether a checksum matches the datagram content.
func (m *NatFragmentMapping) VerifyChecksum(sum uint16, srcIP, dstIP string, payload []byte) bool {
	return false
}

// RewriteChecksum adjusts a checksum after one address is replaced.
func (m *NatFragmentMapping) RewriteChecksum(sum uint16, oldIP, newIP string) uint16 {
	return 0
}

// Stats reports public addresses, active mappings and counters.
func (m *NatFragmentMapping) Stats() FragmentStats {
	return FragmentStats{}
}

// Snapshot exports public addresses, mappings, the logical clock and counters.
func (m *NatFragmentMapping) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole translator state from a snapshot.
func (m *NatFragmentMapping) Restore(data []byte) error {
	return errNotImplemented
}
