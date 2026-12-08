package task

import (
	"encoding/json"
	"errors"
	"net/netip"
	"sort"
	"strings"
	"sync"
)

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
	cfg        GuardConfig
	now        int64
	mu         sync.Mutex
	trusted    map[string]struct{}
	prefixes   map[string]string
	prefixBest map[string]int
	records    map[string][]AdvertRecord
	seq        int64
	accepted   int
	discarded  int
}

// NewRouterAdvertGuard builds an empty guard with the given limits.
func NewRouterAdvertGuard(cfg GuardConfig) *RouterAdvertGuard {
	return &RouterAdvertGuard{
		cfg:        cfg,
		trusted:    make(map[string]struct{}),
		prefixes:   make(map[string]string),
		prefixBest: make(map[string]int),
		records:    make(map[string][]AdvertRecord),
	}
}

// Config returns the limits the guard was built with.
func (g *RouterAdvertGuard) Config() GuardConfig {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.cfg
}

// SetNow moves the logical clock stored with processed records.
func (g *RouterAdvertGuard) SetNow(now int64) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.now = now
}

// TrustPort marks one ingress port as trusted.
func (g *RouterAdvertGuard) TrustPort(port string) error {
	port = strings.TrimSpace(port)
	if port == "" {
		return ErrInvalidRequest
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if _, ok := g.trusted[port]; ok {
		return ErrPortExists
	}
	g.trusted[port] = struct{}{}
	return nil
}

// RevokePort removes one trusted ingress port.
func (g *RouterAdvertGuard) RevokePort(port string) error {
	port = strings.TrimSpace(port)
	g.mu.Lock()
	defer g.mu.Unlock()
	if _, ok := g.trusted[port]; !ok {
		return ErrPortNotFound
	}
	delete(g.trusted, port)
	return nil
}

// canonicalRegisteredPrefix normalizes a CIDR for the prefix registry and
// rejects anything that is not a legal IPv6 unicast network.
func canonicalRegisteredPrefix(cidr string) (string, error) {
	prefix, err := netip.ParsePrefix(strings.TrimSpace(cidr))
	if err != nil {
		return "", ErrInvalidRequest
	}
	addr := prefix.Addr()
	if !addr.Is6() || addr.Is4In6() || addr.IsMulticast() {
		return "", ErrInvalidRequest
	}
	return prefix.Masked().String(), nil
}

// RegisterPrefix records the port that owns one unicast prefix.
func (g *RouterAdvertGuard) RegisterPrefix(cidr, port string) error {
	canonical, err := canonicalRegisteredPrefix(cidr)
	if err != nil {
		return err
	}
	port = strings.TrimSpace(port)
	g.mu.Lock()
	defer g.mu.Unlock()
	if _, ok := g.trusted[port]; !ok {
		return ErrPortNotFound
	}
	if owner, ok := g.prefixes[canonical]; ok {
		if owner != port {
			return ErrPrefixOwned
		}
		return nil
	}
	g.prefixes[canonical] = port
	return nil
}

// UnregisterPrefix removes one registered prefix.
func (g *RouterAdvertGuard) UnregisterPrefix(cidr string) error {
	canonical, err := canonicalRegisteredPrefix(cidr)
	if err != nil {
		return err
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if _, ok := g.prefixes[canonical]; !ok {
		return ErrPrefixNotFound
	}
	delete(g.prefixes, canonical)
	return nil
}

// canonicalAdvertPrefix validates one advertised prefix option: it must be a
// legal IPv6 unicast network whose length stays inside the unicast range.
func canonicalAdvertPrefix(cidr string) (string, error) {
	prefix, err := netip.ParsePrefix(strings.TrimSpace(cidr))
	if err != nil {
		return "", ErrInvalidRequest
	}
	addr := prefix.Addr()
	if !addr.Is6() || addr.Is4In6() || addr.IsMulticast() {
		return "", ErrPrefixLength
	}
	if prefix.Bits() < 1 || prefix.Bits() > 64 {
		return "", ErrPrefixLength
	}
	return prefix.Masked().String(), nil
}

// validateLocked runs the deterministic admission checklist. Source and
// ingress port always come first; prefix options are only inspected after
// every earlier gate has passed.
func (g *RouterAdvertGuard) validateLocked(advert RouteAdvert) error {
	source, err := netip.ParseAddr(strings.TrimSpace(advert.Source))
	if err != nil {
		return ErrInvalidRequest
	}
	if !source.IsLinkLocalUnicast() {
		return ErrSourceNotLinkLocal
	}
	if _, ok := g.trusted[strings.TrimSpace(advert.IngressPort)]; !ok {
		return ErrUntrustedPort
	}
	if advert.HopLimit != g.cfg.RequiredHopLimit {
		return ErrHopLimit
	}
	if advert.Managed && len(advert.Prefixes) == 0 {
		return ErrFlagConflict
	}
	if advert.Preference < 0 || advert.Preference > 2 {
		return ErrPreference
	}
	seen := make(map[string]struct{}, len(advert.Prefixes))
	canonical := make([]string, 0, len(advert.Prefixes))
	for _, option := range advert.Prefixes {
		name, err := canonicalAdvertPrefix(option.Prefix)
		if err != nil {
			return err
		}
		if _, dup := seen[name]; dup {
			return ErrPrefixDuplicate
		}
		seen[name] = struct{}{}
		if option.ValidFor <= 0 || option.PreferredFor < 0 || option.PreferredFor > option.ValidFor {
			return ErrPrefixTiming
		}
		canonical = append(canonical, name)
	}
	if len(advert.Prefixes) > g.cfg.MaxPrefixesPerAdvert {
		return ErrPrefixBudget
	}
	port := strings.TrimSpace(advert.IngressPort)
	for _, name := range canonical {
		if owner, ok := g.prefixes[name]; ok && owner != port {
			return ErrPrefixConflict
		}
	}
	return nil
}

// ValidateAdvert checks source, ingress port, hop limit, flags, preference,
// prefix ranges and prefix conflicts.
func (g *RouterAdvertGuard) ValidateAdvert(advert RouteAdvert) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.validateLocked(advert)
}

// preferenceConflictLocked reports whether the advert would overturn an
// earlier, higher-preference conclusion for any of its prefixes.
func (g *RouterAdvertGuard) preferenceConflictLocked(advert RouteAdvert) bool {
	for _, option := range advert.Prefixes {
		name, err := canonicalAdvertPrefix(option.Prefix)
		if err != nil {
			continue
		}
		if best, ok := g.prefixBest[name]; ok && advert.Preference < best {
			return true
		}
	}
	return false
}

// rememberPreferenceLocked folds the accepted advert into the per-prefix
// preference conclusions.
func (g *RouterAdvertGuard) rememberPreferenceLocked(advert RouteAdvert) {
	for _, option := range advert.Prefixes {
		name, err := canonicalAdvertPrefix(option.Prefix)
		if err != nil {
			continue
		}
		if best, ok := g.prefixBest[name]; !ok || advert.Preference > best {
			g.prefixBest[name] = advert.Preference
		}
	}
}

// appendRecordLocked stores the record under its ingress port and trims the
// per-port trail to the configured budget, keeping the newest entries.
func (g *RouterAdvertGuard) appendRecordLocked(record AdvertRecord) {
	port := record.IngressPort
	trail := append(g.records[port], record)
	if budget := g.cfg.MaxRecordsPerPort; budget >= 0 && len(trail) > budget {
		trail = trail[len(trail)-budget:]
	}
	g.records[port] = trail
}

// Process validates one advertisement and appends an accept or discard record.
func (g *RouterAdvertGuard) Process(advert RouteAdvert) (AdvertRecord, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	admitErr := g.validateLocked(advert)
	if admitErr == nil && g.preferenceConflictLocked(advert) {
		admitErr = ErrPrefixConflict
	}

	g.seq++
	record := AdvertRecord{
		Seq:         g.seq,
		Source:      advert.Source,
		IngressPort: advert.IngressPort,
		HopLimit:    advert.HopLimit,
		Managed:     advert.Managed,
		Other:       advert.Other,
		Preference:  advert.Preference,
		Prefixes:    len(advert.Prefixes),
	}
	if admitErr != nil {
		record.Accepted = false
		record.Reason = admitErr.Error()
		g.discarded++
	} else {
		record.Accepted = true
		g.accepted++
		g.rememberPreferenceLocked(advert)
	}
	g.appendRecordLocked(record)
	return record, admitErr
}

// filterRecords returns the records matching accepted state, scoped to one
// ingress port when port is non-empty, ordered by sequence number.
func (g *RouterAdvertGuard) filterRecords(port string, accepted bool) []AdvertRecord {
	g.mu.Lock()
	defer g.mu.Unlock()
	port = strings.TrimSpace(port)
	var out []AdvertRecord
	appendMatching := func(trail []AdvertRecord) {
		for _, record := range trail {
			if record.Accepted == accepted {
				out = append(out, record)
			}
		}
	}
	if port != "" {
		appendMatching(g.records[port])
	} else {
		ports := make([]string, 0, len(g.records))
		for name := range g.records {
			ports = append(ports, name)
		}
		sort.Strings(ports)
		for _, name := range ports {
			appendMatching(g.records[name])
		}
		sort.Slice(out, func(i, j int) bool { return out[i].Seq < out[j].Seq })
	}
	return out
}

// Accepted returns accepted records, filtered by ingress port when non-empty.
func (g *RouterAdvertGuard) Accepted(port string) []AdvertRecord {
	return g.filterRecords(port, true)
}

// Discarded returns discarded records, filtered by ingress port when non-empty.
func (g *RouterAdvertGuard) Discarded(port string) []AdvertRecord {
	return g.filterRecords(port, false)
}

// Stats reports trusted ports, registered prefixes and counters.
func (g *RouterAdvertGuard) Stats() GuardStats {
	g.mu.Lock()
	defer g.mu.Unlock()
	return GuardStats{
		TrustedPorts:       len(g.trusted),
		RegisteredPrefixes: len(g.prefixes),
		Accepted:           g.accepted,
		Discarded:          g.discarded,
	}
}

const snapshotVersion = 1

type snapshotFile struct {
	Version      int                       `json:"version"`
	Config       GuardConfig               `json:"config"`
	Now          int64                     `json:"now"`
	Seq          int64                     `json:"seq"`
	TrustedPorts []string                  `json:"trusted_ports"`
	Prefixes     map[string]string         `json:"prefixes"`
	PrefixBest   map[string]int            `json:"prefix_best"`
	Records      map[string][]AdvertRecord `json:"records"`
	Accepted     int                       `json:"accepted"`
	Discarded    int                       `json:"discarded"`
}

// Snapshot exports trusted ports, registered prefixes, records and counters.
func (g *RouterAdvertGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	ports := make([]string, 0, len(g.trusted))
	for port := range g.trusted {
		ports = append(ports, port)
	}
	sort.Strings(ports)
	prefixes := make(map[string]string, len(g.prefixes))
	for name, owner := range g.prefixes {
		prefixes[name] = owner
	}
	best := make(map[string]int, len(g.prefixBest))
	for name, preference := range g.prefixBest {
		best[name] = preference
	}
	records := make(map[string][]AdvertRecord, len(g.records))
	for port, trail := range g.records {
		copied := make([]AdvertRecord, len(trail))
		copy(copied, trail)
		records[port] = copied
	}
	file := snapshotFile{
		Version:      snapshotVersion,
		Config:       g.cfg,
		Now:          g.now,
		Seq:          g.seq,
		TrustedPorts: ports,
		Prefixes:     prefixes,
		PrefixBest:   best,
		Records:      records,
		Accepted:     g.accepted,
		Discarded:    g.discarded,
	}
	return json.Marshal(file)
}

// Restore replaces the whole guard state from a snapshot. A malformed
// snapshot leaves the current state untouched.
func (g *RouterAdvertGuard) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}
	var file snapshotFile
	if err := json.Unmarshal(data, &file); err != nil {
		return ErrBadSnapshot
	}
	if file.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	if file.Prefixes == nil {
		file.Prefixes = map[string]string{}
	}
	if file.PrefixBest == nil {
		file.PrefixBest = map[string]int{}
	}
	if file.Records == nil {
		file.Records = map[string][]AdvertRecord{}
	}
	trusted := make(map[string]struct{}, len(file.TrustedPorts))
	for _, port := range file.TrustedPorts {
		if strings.TrimSpace(port) == "" {
			return ErrBadSnapshot
		}
		trusted[port] = struct{}{}
	}
	for name, owner := range file.Prefixes {
		canonical, err := canonicalRegisteredPrefix(name)
		if err != nil || canonical != name || strings.TrimSpace(owner) == "" {
			return ErrBadSnapshot
		}
	}
	for name := range file.PrefixBest {
		canonical, err := canonicalAdvertPrefix(name)
		if err != nil || canonical != name {
			return ErrBadSnapshot
		}
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.cfg = file.Config
	g.now = file.Now
	g.seq = file.Seq
	g.trusted = trusted
	g.prefixes = file.Prefixes
	g.prefixBest = file.PrefixBest
	g.records = file.Records
	g.accepted = file.Accepted
	g.discarded = file.Discarded
	return nil
}
