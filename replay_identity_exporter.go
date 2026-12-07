package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering aliases, ingesting replays and exporting
// identity substituted copies.
var (
	ErrInvalidRequest   = errors.New("invalid request")
	ErrAliasTooLong     = errors.New("replacement alias too long")
	ErrReplayExists     = errors.New("replay already ingested")
	ErrReplayUnknown    = errors.New("replay unknown")
	ErrMappingBudget    = errors.New("mapping entry budget exceeded")
	ErrEventBudget      = errors.New("event budget exceeded")
	ErrUnmappedIdentity = errors.New("player identity has no mapping entry")
	ErrRequestConflict  = errors.New("export request already used for another replay")
	ErrBadSnapshot      = errors.New("malformed export snapshot")
)

// ExportConfig carries the mapping entry bound, the replacement alias length
// bound and the exported event bound of one replay.
type ExportConfig struct {
	MaxMappingEntries int
	MaxAliasLen       int
	MaxEvents         int
}

// ReplayEvent is one chat line or kill record of a replay.
type ReplayEvent struct {
	Kind   string
	Actor  string
	Target string
	Text   string
}

// ReplayRecord is the original replay as ingested.
type ReplayRecord struct {
	ReplayID    string
	Players     []string
	Events      []ReplayEvent
	ExportCount int
}

// MappingEntry is one player identity of one export.
type MappingEntry struct {
	PlayerID  string
	Alias     string
	Anonymous bool
}

// ExportResult is the outcome of one export request.
type ExportResult struct {
	RequestID  string
	ReplayID   string
	Generation int
	FileID     string
	Payload    []byte
	Mapping    []MappingEntry
}

// ExportStats reports replay, alias, export and rejection counters.
type ExportStats struct {
	Replays  int
	Players  int
	Aliases  int
	Exports  int
	Rejected int
}

// ReplayIdentityExporter owns alias registrations, ingested replays and the
// per-request export mappings.
type ReplayIdentityExporter struct {
	cfg ExportConfig
	mu  sync.Mutex
}

// NewReplayIdentityExporter builds an empty exporter with the given bounds.
func NewReplayIdentityExporter(cfg ExportConfig) *ReplayIdentityExporter {
	return &ReplayIdentityExporter{cfg: cfg}
}

// Config returns the limits the exporter was built with.
func (e *ReplayIdentityExporter) Config() ExportConfig {
	return e.cfg
}

// RegisterAlias registers or replaces the replacement alias of one player.
func (e *ReplayIdentityExporter) RegisterAlias(playerID, alias string) error {
	return errNotImplemented
}

// IngestReplay stores one original replay with its players and events.
func (e *ReplayIdentityExporter) IngestReplay(replayID string, players []string, events []ReplayEvent) error {
	return errNotImplemented
}

// Export builds one identity mapping, rewrites every reference and validates
// integrity before producing a result.
func (e *ReplayIdentityExporter) Export(replayID, requestID string) (ExportResult, error) {
	return ExportResult{}, errNotImplemented
}

// Mapping returns the mapping entries of one export request in player order.
func (e *ReplayIdentityExporter) Mapping(requestID string) ([]MappingEntry, bool) {
	return nil, false
}

// AliasOf returns the replacement alias of one player inside one export.
func (e *ReplayIdentityExporter) AliasOf(requestID, playerID string) (string, bool) {
	return "", false
}

// ReplayOf returns the original replay record.
func (e *ReplayIdentityExporter) ReplayOf(replayID string) (ReplayRecord, bool) {
	return ReplayRecord{}, false
}

// Stats reports replay, alias and export counters.
func (e *ReplayIdentityExporter) Stats() ExportStats {
	return ExportStats{}
}

// Snapshot exports aliases, replays, request results and generation counters.
func (e *ReplayIdentityExporter) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole exporter state from a snapshot.
func (e *ReplayIdentityExporter) Restore(data []byte) error {
	return errNotImplemented
}
