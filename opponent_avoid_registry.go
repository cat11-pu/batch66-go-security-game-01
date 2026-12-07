package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while recording matches into the avoid list, while waiting
// for relaxation and while filtering match candidates.
var (
	ErrInvalidConfig  = errors.New("invalid avoid list config")
	ErrInvalidRequest = errors.New("invalid avoid list request")
	ErrSearchNotFound = errors.New("search not found")
	ErrNoAvoidEntries = errors.New("no avoid entries left")
	ErrRelaxTooEarly  = errors.New("relaxation not due yet")
	ErrRelaxNotDue    = errors.New("avoid entry has not expired")
	ErrBadSnapshot    = errors.New("malformed avoid list snapshot")
)

// AvoidConfig carries the entry budget, the wait frames before relaxation and
// the spacing between two relaxations.
type AvoidConfig struct {
	ListBudget int
	RelaxAfter int
	RelaxStep  int
}

// MatchRecord is one finished match against one opponent.
type MatchRecord struct {
	MatchID     string
	OpponentID  string
	EndFrame    int
	AvoidFrames int
}

// AvoidEntry is one opponent kept out of match candidates.
type AvoidEntry struct {
	OpponentID  string
	ExpireFrame int
	Rank        int
	Active      bool
}

// SearchState is the wait state of one search.
type SearchState struct {
	SearchID       string
	StartFrame     int
	LastRelaxFrame int
	Relaxed        int
}

// FilterResult splits candidates into allowed and excluded identifiers.
type FilterResult struct {
	Allowed  []string
	Excluded []string
}

// AvoidStats reports avoid list activity.
type AvoidStats struct {
	Recorded int
	Evicted  int
	Relaxed  int
	Rejected int
	Active   int
}

// OpponentAvoidRegistry owns the avoid list, the search waits and the entry
// budget of the matchmaker.
type OpponentAvoidRegistry struct {
	cfg AvoidConfig
	mu  sync.Mutex
}

// NewOpponentAvoidRegistry builds an empty registry with the given bounds.
func NewOpponentAvoidRegistry(cfg AvoidConfig) *OpponentAvoidRegistry {
	return &OpponentAvoidRegistry{cfg: cfg}
}

// Config returns the bounds the registry was built with.
func (r *OpponentAvoidRegistry) Config() AvoidConfig {
	return r.cfg
}

// RecordMatch writes one finished match into the avoid list.
func (r *OpponentAvoidRegistry) RecordMatch(match MatchRecord) (AvoidEntry, error) {
	return AvoidEntry{}, errNotImplemented
}

// Entry returns one active avoid entry.
func (r *OpponentAvoidRegistry) Entry(opponentID string) (AvoidEntry, bool) {
	return AvoidEntry{}, false
}

// Entries returns every active avoid entry ordered by entry rank.
func (r *OpponentAvoidRegistry) Entries() []AvoidEntry {
	return nil
}

// BeginSearch starts waiting for one search.
func (r *OpponentAvoidRegistry) BeginSearch(searchID string, frame int) (SearchState, error) {
	return SearchState{}, errNotImplemented
}

// Relax releases at most one avoid entry for one waiting search.
func (r *OpponentAvoidRegistry) Relax(searchID string, frame int) (AvoidEntry, error) {
	return AvoidEntry{}, errNotImplemented
}

// Filter removes active avoid entries from the candidate list.
func (r *OpponentAvoidRegistry) Filter(candidateIDs []string) (FilterResult, error) {
	return FilterResult{}, errNotImplemented
}

// EndSearch finishes one search wait.
func (r *OpponentAvoidRegistry) EndSearch(searchID string) error {
	return errNotImplemented
}

// Stats reports avoid list counters.
func (r *OpponentAvoidRegistry) Stats() AvoidStats {
	return AvoidStats{}
}

// Snapshot exports entries, search waits and counters.
func (r *OpponentAvoidRegistry) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole registry state from a snapshot.
func (r *OpponentAvoidRegistry) Restore(data []byte) error {
	return errNotImplemented
}
