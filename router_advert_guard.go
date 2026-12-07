package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while trusting ports and admitting router advertisements.
var (
	ErrInvalidRequest     = errors.New("invalid request")
	ErrPortExists         = errors.New("port already trusted")
	ErrPortNotFound       = errors.New("trusted port not found")
	ErrPrefixOwned        = errors.New("prefix registered to another port")
	ErrPrefixNotFound     = errors.New("prefix not registered")
	ErrUntrustedPort      = errors.New("untrusted ingress port")
	ErrSourceNotLinkLocal = errors.New("source is not link local")
	ErrHopLimit           = errors.New("hop limit is not the protocol maximum")
	ErrPrefixLength       = errors.New("prefix length out of range")
	ErrPrefixTiming       = errors.New("prefix timings are inconsistent")
	ErrPrefixConflict     = errors.New("prefix conflicts with a registered prefix")
	ErrPrefixDuplicate    = errors.New("prefix repeated in one advert")
	ErrPreference         = errors.New("reserved route preference")
	ErrFlagConflict       = errors.New("managed flag without prefixes")
	ErrPrefixBudget       = errors.New("prefix count exceeds limit")
	ErrBadSnapshot        = errors.New("malformed router advert snapshot")
)

// GuardConfig carries the prefix budget, the required hop limit and the
// per-port record budget.
type GuardConfig struct {
	MaxPrefixesPerAdvert int
	RequiredHopLimit     int
	MaxRecordsPerPort    int
}

// PrefixInfo is one prefix option carried by a router advertisement.
type PrefixInfo struct {
	Prefix       string
	OnLink       bool
	Autonomous   bool
	ValidFor     int64
	PreferredFor int64
}

// RouteAdvert is one received router advertisement.
type RouteAdvert struct {
	Source         string
	IngressPort    string
	HopLimit       int
	Managed        bool
	Other          bool
	Preference     int
	RouterLifetime int64
	Prefixes       []PrefixInfo
	ReceivedAt     int64
}

// AdvertRecord is the audit trail entry of one processed advertisement.
type AdvertRecord struct {
	Seq         int64
	Source      string
	IngressPort string
	HopLimit    int
	Managed     bool
	Other       bool
	Preference  int
	Prefixes    int
	Accepted    bool
	Reason      string
}

// GuardStats reports trusted ports, registered prefixes and counters.
type GuardStats struct {
	TrustedPorts       int
	RegisteredPrefixes int
	Accepted           int
	Discarded          int
}

// RouterAdvertGuard owns trusted ports, registered prefixes and the admission
// audit trail.
type RouterAdvertGuard struct {
	cfg GuardConfig
	now int64
	mu  sync.Mutex
}

// NewRouterAdvertGuard builds an empty guard with the given limits.
func NewRouterAdvertGuard(cfg GuardConfig) *RouterAdvertGuard {
	return &RouterAdvertGuard{cfg: cfg}
}

// Config returns the limits the guard was built with.
func (g *RouterAdvertGuard) Config() GuardConfig {
	return g.cfg
}

// SetNow moves the logical clock stored with processed records.
func (g *RouterAdvertGuard) SetNow(now int64) {
	g.now = now
}

// TrustPort marks one ingress port as trusted.
func (g *RouterAdvertGuard) TrustPort(port string) error {
	return errNotImplemented
}

// RevokePort removes one trusted ingress port.
func (g *RouterAdvertGuard) RevokePort(port string) error {
	return errNotImplemented
}

// RegisterPrefix records the port that owns one unicast prefix.
func (g *RouterAdvertGuard) RegisterPrefix(cidr, port string) error {
	return errNotImplemented
}

// UnregisterPrefix removes one registered prefix.
func (g *RouterAdvertGuard) UnregisterPrefix(cidr string) error {
	return errNotImplemented
}

// ValidateAdvert checks source, ingress port, hop limit, flags, preference,
// prefix ranges and prefix conflicts.
func (g *RouterAdvertGuard) ValidateAdvert(advert RouteAdvert) error {
	return errNotImplemented
}

// Process validates one advertisement and appends an accept or discard record.
func (g *RouterAdvertGuard) Process(advert RouteAdvert) (AdvertRecord, error) {
	return AdvertRecord{}, errNotImplemented
}

// Accepted returns accepted records, filtered by ingress port when non-empty.
func (g *RouterAdvertGuard) Accepted(port string) []AdvertRecord {
	return nil
}

// Discarded returns discarded records, filtered by ingress port when non-empty.
func (g *RouterAdvertGuard) Discarded(port string) []AdvertRecord {
	return nil
}

// Stats reports trusted ports, registered prefixes and counters.
func (g *RouterAdvertGuard) Stats() GuardStats {
	return GuardStats{}
}

// Snapshot exports trusted ports, registered prefixes, records and counters.
func (g *RouterAdvertGuard) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole guard state from a snapshot.
func (g *RouterAdvertGuard) Restore(data []byte) error {
	return errNotImplemented
}
