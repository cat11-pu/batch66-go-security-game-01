package task

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"sort"
	"strconv"
	"strings"
	"sync"
)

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

const (
	snapshotMagic   = "gsb/batch66-go-safety-net-04/nat-fragment-mapping"
	snapshotVersion = 1
)

// NatFragmentMapping owns public addresses and fragment mappings.
type NatFragmentMapping struct {
	cfg       FragmentConfig
	now       int64
	mu        sync.Mutex
	publics   map[string]struct{}
	mappings  map[FragmentKey]Mapping
	fragments int
	released  int
}

// NewNatFragmentMapping builds an empty translator with the given limits.
func NewNatFragmentMapping(cfg FragmentConfig) *NatFragmentMapping {
	return &NatFragmentMapping{
		cfg:      cfg,
		publics:  make(map[string]struct{}),
		mappings: make(map[FragmentKey]Mapping),
	}
}

// Config returns the limits the translator was built with.
func (m *NatFragmentMapping) Config() FragmentConfig {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.cfg
}

// SetNow moves the logical clock used for mapping expiry.
func (m *NatFragmentMapping) SetNow(now int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.now = now
}

// RegisterPublic registers one public address that fragments may use.
func (m *NatFragmentMapping) RegisterPublic(ip string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if !isValidIPv4(ip) {
		return ErrInvalidRequest
	}
	if _, exists := m.publics[ip]; exists {
		return ErrPublicExists
	}
	m.publics[ip] = struct{}{}
	return nil
}

// Translate rewrites one fragment, creating a mapping for the first fragment.
func (m *NatFragmentMapping) Translate(publicIP string, frag Fragment) (RewriteResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if !isValidIPv4(publicIP) {
		return RewriteResult{}, ErrInvalidRequest
	}
	if _, registered := m.publics[publicIP]; !registered {
		return RewriteResult{}, ErrPublicNotFound
	}
	if !isValidIPv4(frag.SrcIP) || !isValidIPv4(frag.DstIP) || !isValidProtocol(frag.Protocol) {
		return RewriteResult{}, ErrInvalidRequest
	}
	if frag.Offset < 0 || frag.Offset%8 != 0 || frag.Offset > m.cfg.MaxOffset {
		return RewriteResult{}, ErrBadOffset
	}

	key := FragmentKey{
		SrcIP:    frag.SrcIP,
		DstIP:    frag.DstIP,
		Protocol: frag.Protocol,
		ID:       frag.ID,
	}
	now := m.now

	if existing, ok := m.mappings[key]; ok {
		if isActive(existing, now) {
			existing.Fragments++
			m.mappings[key] = existing
			m.fragments++
			return buildRewriteResult(existing, frag), nil
		}
	}

	// Only an offset-zero first fragment may establish a mapping.
	if frag.Offset != 0 {
		return RewriteResult{}, ErrNoMapping
	}

	activeMappings := 0
	usedIDs := make(map[uint16]struct{})
	for _, mapping := range m.mappings {
		if !isActive(mapping, now) {
			continue
		}
		activeMappings++
		if mapping.PublicIP == publicIP {
			usedIDs[mapping.ExternalID] = struct{}{}
		}
	}
	if activeMappings >= m.cfg.MaxMappings {
		return RewriteResult{}, ErrMappingBudget
	}

	externalID, err := allocateExternalID(m.cfg.FirstID, usedIDs)
	if err != nil {
		return RewriteResult{}, err
	}

	mapping := Mapping{
		Key:        key,
		PublicIP:   publicIP,
		ExternalID: externalID,
		InternalIP: frag.SrcIP,
		CreatedAt:  now,
		ExpiresAt:  now + m.cfg.MappingTTL,
		Fragments:  1,
	}
	m.mappings[key] = mapping
	m.fragments++
	return buildRewriteResult(mapping, frag), nil
}

// Lookup returns the active mapping of one fragment key.
func (m *NatFragmentMapping) Lookup(key FragmentKey) (Mapping, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()

	mapping, ok := m.mappings[key]
	if !ok || !isActive(mapping, m.now) {
		return Mapping{}, false
	}
	return mapping, true
}

// Release removes one mapping.
func (m *NatFragmentMapping) Release(key FragmentKey) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if _, ok := m.mappings[key]; !ok {
		return ErrMappingNotFound
	}
	delete(m.mappings, key)
	m.released++
	return nil
}

// ReleaseEndpoint removes every mapping of one internal endpoint.
func (m *NatFragmentMapping) ReleaseEndpoint(internalIP string) int {
	m.mu.Lock()
	defer m.mu.Unlock()

	removed := 0
	for key, mapping := range m.mappings {
		if mapping.InternalIP == internalIP {
			delete(m.mappings, key)
			removed++
		}
	}
	m.released += removed
	return removed
}

// Sweep reclaims all expired mappings and returns how many were removed.
func (m *NatFragmentMapping) Sweep() int {
	m.mu.Lock()
	defer m.mu.Unlock()

	removed := 0
	for key, mapping := range m.mappings {
		if !isActive(mapping, m.now) {
			delete(m.mappings, key)
			removed++
		}
	}
	m.released += removed
	return removed
}

// Checksum computes the transport checksum for one datagram.
func (m *NatFragmentMapping) Checksum(srcIP, dstIP string, payload []byte) uint16 {
	return computeChecksum(srcIP, dstIP, payload)
}

// VerifyChecksum reports whether a checksum matches the datagram content.
func (m *NatFragmentMapping) VerifyChecksum(sum uint16, srcIP, dstIP string, payload []byte) bool {
	return computeChecksum(srcIP, dstIP, payload) == sum
}

// RewriteChecksum adjusts a checksum after one address is replaced.
func (m *NatFragmentMapping) RewriteChecksum(sum uint16, oldIP, newIP string) uint16 {
	return rewriteChecksum(sum, oldIP, newIP)
}

// Stats reports public addresses, active mappings and counters.
func (m *NatFragmentMapping) Stats() FragmentStats {
	m.mu.Lock()
	defer m.mu.Unlock()

	activeMappings := 0
	for _, mapping := range m.mappings {
		if isActive(mapping, m.now) {
			activeMappings++
		}
	}
	return FragmentStats{
		Publics:   len(m.publics),
		Mappings:  activeMappings,
		Fragments: m.fragments,
		Released:  m.released,
	}
}

type snapshotMapping struct {
	Key        FragmentKey `json:"key"`
	PublicIP   string      `json:"public_ip"`
	ExternalID uint16      `json:"external_id"`
	InternalIP string      `json:"internal_ip"`
	CreatedAt  int64       `json:"created_at"`
	ExpiresAt  int64       `json:"expires_at"`
	Fragments  int         `json:"fragments"`
}

type snapshotData struct {
	Magic     string            `json:"magic"`
	Version   int               `json:"version"`
	Config    FragmentConfig    `json:"config"`
	Now       int64             `json:"now"`
	Publics   []string          `json:"publics"`
	Fragments int               `json:"fragments"`
	Released  int               `json:"released"`
	Mappings  []snapshotMapping `json:"mappings"`
}

// Snapshot exports public addresses, mappings, the logical clock and counters.
func (m *NatFragmentMapping) Snapshot() ([]byte, error) {
	m.mu.Lock()
	data := snapshotData{
		Magic:     snapshotMagic,
		Version:   snapshotVersion,
		Config:    m.cfg,
		Now:       m.now,
		Publics:   make([]string, 0, len(m.publics)),
		Fragments: m.fragments,
		Released:  m.released,
		Mappings:  make([]snapshotMapping, 0, len(m.mappings)),
	}
	for ip := range m.publics {
		data.Publics = append(data.Publics, ip)
	}
	for _, mapping := range m.mappings {
		data.Mappings = append(data.Mappings, snapshotMapping{
			Key:        mapping.Key,
			PublicIP:   mapping.PublicIP,
			ExternalID: mapping.ExternalID,
			InternalIP: mapping.InternalIP,
			CreatedAt:  mapping.CreatedAt,
			ExpiresAt:  mapping.ExpiresAt,
			Fragments:  mapping.Fragments,
		})
	}
	m.mu.Unlock()

	sort.Strings(data.Publics)
	sort.Slice(data.Mappings, func(i, j int) bool {
		return fragmentKeyString(data.Mappings[i].Key) < fragmentKeyString(data.Mappings[j].Key)
	})
	return json.Marshal(data)
}

// Restore replaces the whole translator state from a snapshot.
func (m *NatFragmentMapping) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var snapshot snapshotData
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if snapshot.Magic != snapshotMagic || snapshot.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	if snapshot.Fragments < 0 || snapshot.Released < 0 || snapshot.Config.MaxMappings < 0 {
		return ErrBadSnapshot
	}

	publics := make(map[string]struct{}, len(snapshot.Publics))
	for _, ip := range snapshot.Publics {
		if !isValidIPv4(ip) {
			return ErrBadSnapshot
		}
		if _, duplicate := publics[ip]; duplicate {
			return ErrBadSnapshot
		}
		publics[ip] = struct{}{}
	}

	mappings := make(map[FragmentKey]Mapping, len(snapshot.Mappings))
	for _, item := range snapshot.Mappings {
		if !isValidIPv4(item.Key.SrcIP) || !isValidIPv4(item.Key.DstIP) || !isValidProtocol(item.Key.Protocol) {
			return ErrBadSnapshot
		}
		if !isValidIPv4(item.PublicIP) || item.InternalIP != item.Key.SrcIP {
			return ErrBadSnapshot
		}
		if _, registered := publics[item.PublicIP]; !registered {
			return ErrBadSnapshot
		}
		if item.Fragments < 1 {
			return ErrBadSnapshot
		}
		key := item.Key
		if _, duplicate := mappings[key]; duplicate {
			return ErrBadSnapshot
		}
		mappings[key] = Mapping{
			Key:        key,
			PublicIP:   item.PublicIP,
			ExternalID: item.ExternalID,
			InternalIP: item.InternalIP,
			CreatedAt:  item.CreatedAt,
			ExpiresAt:  item.ExpiresAt,
			Fragments:  item.Fragments,
		}
	}

	m.mu.Lock()
	m.cfg = snapshot.Config
	m.now = snapshot.Now
	m.publics = publics
	m.mappings = mappings
	m.fragments = snapshot.Fragments
	m.released = snapshot.Released
	m.mu.Unlock()
	return nil
}

func isActive(mapping Mapping, now int64) bool {
	return now < mapping.ExpiresAt
}

func isValidProtocol(protocol string) bool {
	switch protocol {
	case "tcp", "udp", "icmp":
		return true
	default:
		return false
	}
}

func isValidIPv4(ip string) bool {
	if ip == "" {
		return false
	}
	parts := strings.Split(ip, ".")
	if len(parts) != 4 {
		return false
	}
	for _, part := range parts {
		if part == "" || len(part) > 3 {
			return false
		}
		for _, char := range part {
			if char < '0' || char > '9' {
				return false
			}
		}
		value, err := strconv.Atoi(part)
		if err != nil || value > 255 {
			return false
		}
	}
	return true
}

func ipv4Words(ip string) (uint16, uint16, bool) {
	parts := strings.Split(ip, ".")
	if len(parts) != 4 {
		return 0, 0, false
	}
	var octets [4]byte
	for index, part := range parts {
		value, err := strconv.Atoi(part)
		if err != nil || value < 0 || value > 255 {
			return 0, 0, false
		}
		octets[index] = byte(value)
	}
	return binary.BigEndian.Uint16(octets[0:2]), binary.BigEndian.Uint16(octets[2:4]), true
}

func allocateExternalID(first uint16, used map[uint16]struct{}) (uint16, error) {
	candidate := first
	for attempt := 0; attempt < 1<<16; attempt++ {
		if _, occupied := used[candidate]; !occupied {
			return candidate, nil
		}
		candidate++
	}
	return 0, ErrIDBudget
}

func buildRewriteResult(mapping Mapping, frag Fragment) RewriteResult {
	result := RewriteResult{
		SrcIP:    mapping.PublicIP,
		DstIP:    frag.DstIP,
		ID:       mapping.ExternalID,
		Offset:   frag.Offset,
		More:     frag.More,
		Checksum: frag.Checksum,
	}
	if frag.Offset == 0 {
		result.Checksum = rewriteChecksum(frag.Checksum, frag.SrcIP, mapping.PublicIP)
	}
	return result
}

func foldOnesComplement(sum uint64) uint16 {
	for sum>>16 != 0 {
		sum = (sum & 0xffff) + (sum >> 16)
	}
	return uint16(sum)
}

// computeChecksum folds the 16-bit big-endian words of the source address,
// destination address and payload (odd payload bytes are zero-padded).
func computeChecksum(srcIP, dstIP string, payload []byte) uint16 {
	var sum uint64
	addAddress := func(ip string) {
		if first, second, ok := ipv4Words(ip); ok {
			sum += uint64(first) + uint64(second)
			return
		}
		for index := 0; index < len(ip); index += 2 {
			if index+1 < len(ip) {
				sum += uint64(ip[index])<<8 | uint64(ip[index+1])
			} else {
				sum += uint64(ip[index]) << 8
			}
		}
	}
	addAddress(srcIP)
	addAddress(dstIP)
	for index := 0; index < len(payload); index += 2 {
		if index+1 < len(payload) {
			sum += uint64(payload[index])<<8 | uint64(payload[index+1])
		} else {
			sum += uint64(payload[index]) << 8
		}
	}
	return ^foldOnesComplement(sum)
}

// rewriteChecksum applies the RFC 1624 incremental one's-complement update
// for the two 16-bit words of the replaced source address.
func rewriteChecksum(sum uint16, oldIP, newIP string) uint16 {
	if oldIP == newIP {
		return sum
	}
	oldFirst, oldSecond, oldOK := ipv4Words(oldIP)
	newFirst, newSecond, newOK := ipv4Words(newIP)
	if !oldOK || !newOK {
		return sum
	}
	checksum := sum
	wordPairs := [][2]uint16{
		{oldFirst, newFirst},
		{oldSecond, newSecond},
	}
	for _, pair := range wordPairs {
		oldWord, newWord := pair[0], pair[1]
		checksum = foldOnesComplement(uint64(checksum) + uint64(oldWord) + uint64(^newWord))
	}
	return checksum
}

func fragmentKeyString(key FragmentKey) string {
	return strings.Join([]string{key.SrcIP, key.DstIP, key.Protocol, strconv.Itoa(int(key.ID))}, "|")
}
