package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

// Errors reported while registering zones and records and while following an
// alias chain.
var (
	ErrInvalidInput    = errors.New("invalid input")
	ErrInvalidQuery    = errors.New("invalid query")
	ErrZoneExists      = errors.New("zone already exists")
	ErrZoneNotFound    = errors.New("zone not found")
	ErrRecordExists    = errors.New("record already exists")
	ErrRecordBudget    = errors.New("record budget exceeded")
	ErrNoRecord        = errors.New("no record for name")
	ErrLoopDetected    = errors.New("alias loop detected")
	ErrDepthExceeded   = errors.New("alias chain too deep")
	ErrCrossZoneDenied = errors.New("cross-zone alias not authorized")
	ErrTerminalType    = errors.New("terminal record type does not match query")
	ErrBadSnapshot     = errors.New("malformed alias snapshot")
)

// ResolverConfig carries the limits of one resolver.
type ResolverConfig struct {
	MaxDepth   int
	MaxRecords int
}

// ZoneInfo describes one zone and the zones it may alias into.
type ZoneInfo struct {
	Name              string
	AuthorizedTargets []string
}

// Record is one address or alias record.
type Record struct {
	Name   string
	Zone   string
	Type   string
	Target string
}

// ChainHop is one followed alias.
type ChainHop struct {
	From  string
	To    string
	Zone  string
	Depth int
}

// ResolveResult is the outcome of a successful resolution.
type ResolveResult struct {
	Query    string
	Terminal string
	Zone     string
	Type     string
	Hops     []ChainHop
	Depth    int
}

// ResolverStats reports zone, record and query counters.
type ResolverStats struct {
	Zones    int
	Records  int
	Queries  int
	Failures int
}

const (
	recordTypeA     = "A"
	recordTypeAAAA  = "AAAA"
	recordTypeCNAME = "CNAME"

	snapshotFormat  = "gsb/batch66-go-safety-net-07/cname-chain-resolver"
	snapshotVersion = 1
)

type zoneState struct {
	Name              string
	AuthorizedTargets []string
}

type snapshotZone struct {
	Name              string   `json:"name"`
	AuthorizedTargets []string `json:"authorized_targets"`
}

type snapshotFile struct {
	Format   string         `json:"format"`
	Version  int            `json:"version"`
	Config   ResolverConfig `json:"config"`
	Zones    []snapshotZone `json:"zones"`
	Records  []Record       `json:"records"`
	Queries  int            `json:"queries"`
	Failures int            `json:"failures"`
}

type chainTrace struct {
	Hops     []ChainHop
	Terminal Record
}

// CnameChainResolver owns zones, records and alias chain resolution.
type CnameChainResolver struct {
	cfg         ResolverConfig
	mu          sync.Mutex
	zones       map[string]*zoneState
	records     map[string]map[string]Record
	recordCount int
	queries     int
	failures    int
}

// NewCnameChainResolver builds an empty resolver with the given limits.
func NewCnameChainResolver(cfg ResolverConfig) *CnameChainResolver {
	return &CnameChainResolver{
		cfg:     cfg,
		zones:   make(map[string]*zoneState),
		records: make(map[string]map[string]Record),
	}
}

// Config returns the limits the resolver was built with.
func (r *CnameChainResolver) Config() ResolverConfig {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.cfg
}

func normalizeDomain(value string) string {
	return strings.TrimRight(strings.ToLower(value), ".")
}

func isValidRecordType(recordType string) bool {
	switch recordType {
	case recordTypeA, recordTypeAAAA, recordTypeCNAME:
		return true
	default:
		return false
	}
}

func domainContains(name, zone string) bool {
	return name == zone || strings.HasSuffix(name, "."+zone)
}

// AddZone registers one zone and the zones it may alias into.
func (r *CnameChainResolver) AddZone(name string, authorizedTargets []string) error {
	zoneName := normalizeDomain(name)
	if zoneName == "" {
		return ErrInvalidInput
	}

	targets := make([]string, 0, len(authorizedTargets))
	for _, target := range authorizedTargets {
		normalizedTarget := normalizeDomain(target)
		if normalizedTarget == "" {
			return ErrInvalidInput
		}
		targets = append(targets, normalizedTarget)
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.zones[zoneName]; exists {
		return ErrZoneExists
	}

	r.zones[zoneName] = &zoneState{Name: zoneName, AuthorizedTargets: targets}
	return nil
}

// AddRecord registers one address or alias record.
func (r *CnameChainResolver) AddRecord(rec Record) error {
	name := normalizeDomain(rec.Name)
	if name == "" {
		return ErrInvalidInput
	}
	zoneName := normalizeDomain(rec.Zone)

	r.mu.Lock()
	defer r.mu.Unlock()

	if _, exists := r.zones[zoneName]; !exists {
		return ErrZoneNotFound
	}

	recordType := strings.ToUpper(rec.Type)
	if !isValidRecordType(recordType) {
		return ErrInvalidInput
	}
	if rec.Target == "" {
		return ErrInvalidInput
	}

	target := rec.Target
	if recordType == recordTypeCNAME {
		target = normalizeDomain(target)
		if target == "" {
			return ErrInvalidInput
		}
	}

	if !domainContains(name, zoneName) {
		return ErrInvalidInput
	}

	byType := r.records[name]
	if _, exists := byType[recordType]; exists {
		return ErrRecordExists
	}
	if recordType == recordTypeCNAME {
		if _, exists := byType[recordTypeA]; exists {
			return ErrRecordExists
		}
		if _, exists := byType[recordTypeAAAA]; exists {
			return ErrRecordExists
		}
	} else if _, exists := byType[recordTypeCNAME]; exists {
		return ErrRecordExists
	}

	if r.recordCount >= r.cfg.MaxRecords {
		return ErrRecordBudget
	}

	if byType == nil {
		byType = make(map[string]Record)
		r.records[name] = byType
	}
	byType[recordType] = Record{
		Name:   name,
		Zone:   zoneName,
		Type:   recordType,
		Target: target,
	}
	r.recordCount++
	return nil
}

// Lookup returns the record registered for a name.
func (r *CnameChainResolver) Lookup(name string) (Record, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	byType := r.records[normalizeDomain(name)]
	if len(byType) == 0 {
		return Record{}, false
	}
	if record, ok := byType[recordTypeCNAME]; ok {
		return record, true
	}
	for _, recordType := range []string{recordTypeA, recordTypeAAAA} {
		if record, ok := byType[recordType]; ok {
			return record, true
		}
	}
	return Record{}, false
}

// ZoneOf returns the most specific registered zone that contains a name.
func (r *CnameChainResolver) ZoneOf(name string) (string, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.zoneOfLocked(normalizeDomain(name))
}

func (r *CnameChainResolver) zoneOfLocked(name string) (string, bool) {
	bestZone := ""
	bestLabelCount := 0
	for zoneName := range r.zones {
		if !domainContains(name, zoneName) {
			continue
		}
		labelCount := strings.Count(zoneName, ".") + 1
		if labelCount > bestLabelCount || (labelCount == bestLabelCount && len(zoneName) > len(bestZone)) {
			bestZone = zoneName
			bestLabelCount = labelCount
		}
	}
	return bestZone, bestZone != ""
}

// Resolve follows alias records until an address record of the requested type
// is reached.
func (r *CnameChainResolver) Resolve(name, queryType string) (ResolveResult, error) {
	requestedType := strings.ToUpper(queryType)

	r.mu.Lock()
	defer r.mu.Unlock()

	r.queries++
	if name == "" || (requestedType != recordTypeA && requestedType != recordTypeAAAA) {
		r.failures++
		return ResolveResult{}, ErrInvalidQuery
	}

	trace, err := r.followChainLocked(normalizeDomain(name), requestedType)
	if err != nil {
		r.failures++
		return ResolveResult{}, err
	}

	return ResolveResult{
		Query:    requestedType,
		Terminal: trace.Terminal.Name,
		Zone:     trace.Terminal.Zone,
		Type:     trace.Terminal.Type,
		Hops:     trace.Hops,
		Depth:    len(trace.Hops),
	}, nil
}

// Chain returns the alias hops that lead from a name to its terminal name.
func (r *CnameChainResolver) Chain(name string) ([]ChainHop, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	trace, err := r.followChainLocked(normalizeDomain(name), "")
	if err != nil {
		return nil, err
	}

	hops := make([]ChainHop, len(trace.Hops))
	copy(hops, trace.Hops)
	return hops, nil
}

func (r *CnameChainResolver) followChainLocked(start string, requestedType string) (*chainTrace, error) {
	maxDepth := r.cfg.MaxDepth
	visited := make(map[string]struct{})
	hops := make([]ChainHop, 0)
	current := start

	for {
		if _, seen := visited[current]; seen {
			return nil, ErrLoopDetected
		}
		visited[current] = struct{}{}

		byType := r.records[current]
		cname, isCNAME := byType[recordTypeCNAME]
		if !isCNAME {
			if requestedType != "" {
				if terminal, ok := byType[requestedType]; ok {
					return &chainTrace{Hops: hops, Terminal: terminal}, nil
				}
				if len(byType) > 0 {
					return nil, ErrTerminalType
				}
				return nil, ErrNoRecord
			}
			if terminal, ok := byType[recordTypeA]; ok {
				return &chainTrace{Hops: hops, Terminal: terminal}, nil
			}
			if terminal, ok := byType[recordTypeAAAA]; ok {
				return &chainTrace{Hops: hops, Terminal: terminal}, nil
			}
			return nil, ErrNoRecord
		}

		depth := len(hops) + 1
		if depth > maxDepth {
			return nil, ErrDepthExceeded
		}

		next := normalizeDomain(cname.Target)
		if next == "" {
			return nil, ErrInvalidInput
		}
		if err := r.authorizeHopLocked(cname.Zone, next); err != nil {
			return nil, err
		}

		hops = append(hops, ChainHop{
			From:  current,
			To:    next,
			Zone:  cname.Zone,
			Depth: depth,
		})
		current = next
	}
}

func (r *CnameChainResolver) authorizeHopLocked(sourceZoneName, target string) error {
	sourceZone := r.zones[sourceZoneName]
	if sourceZone == nil {
		return ErrCrossZoneDenied
	}

	destinationZone, destinationRegistered := r.zoneOfLocked(target)
	if destinationRegistered {
		if destinationZone == sourceZone.Name {
			return nil
		}
		for _, authorizedZone := range sourceZone.AuthorizedTargets {
			if authorizedZone == destinationZone {
				return nil
			}
		}
		return ErrCrossZoneDenied
	}

	if domainContains(target, sourceZone.Name) {
		return nil
	}

	for _, authorizedZone := range sourceZone.AuthorizedTargets {
		if domainContains(target, authorizedZone) {
			return nil
		}
	}
	return ErrCrossZoneDenied
}

// Stats reports zone, record and query counters.
func (r *CnameChainResolver) Stats() ResolverStats {
	r.mu.Lock()
	defer r.mu.Unlock()
	return ResolverStats{
		Zones:    len(r.zones),
		Records:  r.recordCount,
		Queries:  r.queries,
		Failures: r.failures,
	}
}

// Snapshot exports zones, records and query counters.
func (r *CnameChainResolver) Snapshot() ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	snapshot := snapshotFile{
		Format:   snapshotFormat,
		Version:  snapshotVersion,
		Config:   r.cfg,
		Zones:    make([]snapshotZone, 0, len(r.zones)),
		Records:  make([]Record, 0, r.recordCount),
		Queries:  r.queries,
		Failures: r.failures,
	}

	for _, zone := range r.zones {
		targets := append([]string(nil), zone.AuthorizedTargets...)
		snapshot.Zones = append(snapshot.Zones, snapshotZone{
			Name:              zone.Name,
			AuthorizedTargets: targets,
		})
	}
	sort.Slice(snapshot.Zones, func(i, j int) bool {
		return snapshot.Zones[i].Name < snapshot.Zones[j].Name
	})

	for _, recordsByType := range r.records {
		for _, record := range recordsByType {
			snapshot.Records = append(snapshot.Records, record)
		}
	}
	sort.Slice(snapshot.Records, func(i, j int) bool {
		if snapshot.Records[i].Name != snapshot.Records[j].Name {
			return snapshot.Records[i].Name < snapshot.Records[j].Name
		}
		return snapshot.Records[i].Type < snapshot.Records[j].Type
	})

	return json.Marshal(snapshot)
}

// Restore replaces the whole resolver state from a snapshot.
func (r *CnameChainResolver) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var snapshot snapshotFile
	if err := json.Unmarshal(data, &snapshot); err != nil || snapshot.Format != snapshotFormat || snapshot.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	if snapshot.Queries < 0 || snapshot.Failures < 0 {
		return ErrBadSnapshot
	}

	zones := make(map[string]*zoneState, len(snapshot.Zones))
	for _, item := range snapshot.Zones {
		zoneName := normalizeDomain(item.Name)
		if zoneName == "" {
			return ErrBadSnapshot
		}
		if _, exists := zones[zoneName]; exists {
			return ErrBadSnapshot
		}

		targets := make([]string, 0, len(item.AuthorizedTargets))
		for _, target := range item.AuthorizedTargets {
			normalizedTarget := normalizeDomain(target)
			if normalizedTarget == "" {
				return ErrBadSnapshot
			}
			targets = append(targets, normalizedTarget)
		}
		zones[zoneName] = &zoneState{Name: zoneName, AuthorizedTargets: targets}
	}

	records := make(map[string]map[string]Record)
	recordCount := 0
	for _, record := range snapshot.Records {
		name := normalizeDomain(record.Name)
		zoneName := normalizeDomain(record.Zone)
		recordType := strings.ToUpper(record.Type)
		if name == "" || zoneName == "" || record.Target == "" || !isValidRecordType(recordType) {
			return ErrBadSnapshot
		}
		zone, exists := zones[zoneName]
		if !exists || !domainContains(name, zone.Name) {
			return ErrBadSnapshot
		}

		target := record.Target
		if recordType == recordTypeCNAME {
			target = normalizeDomain(target)
			if target == "" {
				return ErrBadSnapshot
			}
		}

		recordsByType := records[name]
		if recordsByType == nil {
			recordsByType = make(map[string]Record)
			records[name] = recordsByType
		}
		if _, exists := recordsByType[recordType]; exists {
			return ErrBadSnapshot
		}
		if recordType == recordTypeCNAME && len(recordsByType) > 0 {
			return ErrBadSnapshot
		}
		if recordType != recordTypeCNAME {
			if _, exists := recordsByType[recordTypeCNAME]; exists {
				return ErrBadSnapshot
			}
		}

		recordsByType[recordType] = Record{
			Name:   name,
			Zone:   zoneName,
			Type:   recordType,
			Target: target,
		}
		recordCount++
	}

	r.mu.Lock()
	r.cfg = snapshot.Config
	r.zones = zones
	r.records = records
	r.recordCount = recordCount
	r.queries = snapshot.Queries
	r.failures = snapshot.Failures
	r.mu.Unlock()
	return nil
}
