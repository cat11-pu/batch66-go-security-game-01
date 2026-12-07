package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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

// CnameChainResolver owns zones, records and alias chain resolution.
type CnameChainResolver struct {
	cfg ResolverConfig
	mu  sync.Mutex
}

// NewCnameChainResolver builds an empty resolver with the given limits.
func NewCnameChainResolver(cfg ResolverConfig) *CnameChainResolver {
	return &CnameChainResolver{cfg: cfg}
}

// Config returns the limits the resolver was built with.
func (r *CnameChainResolver) Config() ResolverConfig {
	return r.cfg
}

// AddZone registers one zone and the zones it may alias into.
func (r *CnameChainResolver) AddZone(name string, authorizedTargets []string) error {
	return errNotImplemented
}

// AddRecord registers one address or alias record.
func (r *CnameChainResolver) AddRecord(rec Record) error {
	return errNotImplemented
}

// Lookup returns the record registered for a name.
func (r *CnameChainResolver) Lookup(name string) (Record, bool) {
	return Record{}, false
}

// ZoneOf returns the most specific registered zone that contains a name.
func (r *CnameChainResolver) ZoneOf(name string) (string, bool) {
	return "", false
}

// Resolve follows alias records until an address record of the requested type
// is reached.
func (r *CnameChainResolver) Resolve(name, queryType string) (ResolveResult, error) {
	return ResolveResult{}, errNotImplemented
}

// Chain returns the alias hops that lead from a name to its terminal name.
func (r *CnameChainResolver) Chain(name string) ([]ChainHop, error) {
	return nil, errNotImplemented
}

// Stats reports zone, record and query counters.
func (r *CnameChainResolver) Stats() ResolverStats {
	return ResolverStats{}
}

// Snapshot exports zones, records and query counters.
func (r *CnameChainResolver) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole resolver state from a snapshot.
func (r *CnameChainResolver) Restore(data []byte) error {
	return errNotImplemented
}
