package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"sort"
	"strings"
	"sync"
)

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

const opponentAvoidSnapshotVersion = 1

type opponentAvoidSnapshot struct {
	Version      int                    `json:"version"`
	NextRank     int                    `json:"next_rank"`
	Entries      []AvoidEntry           `json:"entries"`
	MatchEntries map[string]AvoidEntry  `json:"match_entries"`
	Searches     map[string]SearchState `json:"searches"`
	Recorded     int                    `json:"recorded"`
	Evicted      int                    `json:"evicted"`
	Relaxed      int                    `json:"relaxed"`
	Rejected     int                    `json:"rejected"`
}

// OpponentAvoidRegistry owns the avoid list, the search waits and the entry
// budget of the matchmaker.
type OpponentAvoidRegistry struct {
	cfg          AvoidConfig
	mu           sync.Mutex
	entries      map[string]AvoidEntry
	matchEntries map[string]AvoidEntry
	searches     map[string]SearchState
	nextRank     int
	recorded     int
	evicted      int
	relaxed      int
	rejected     int
}

// NewOpponentAvoidRegistry builds an empty registry with the given bounds.
func NewOpponentAvoidRegistry(cfg AvoidConfig) *OpponentAvoidRegistry {
	return &OpponentAvoidRegistry{
		cfg:          cfg,
		entries:      make(map[string]AvoidEntry),
		matchEntries: make(map[string]AvoidEntry),
		searches:     make(map[string]SearchState),
		nextRank:     1,
	}
}

// Config returns the bounds the registry was built with.
func (r *OpponentAvoidRegistry) Config() AvoidConfig {
	return r.cfg
}

func (cfg AvoidConfig) valid() bool {
	return cfg.ListBudget > 0 && cfg.RelaxAfter >= 0 && cfg.RelaxStep > 0
}

func validIdentifier(identifier string) bool {
	return strings.TrimSpace(identifier) != ""
}

// RecordMatch writes one finished match into the avoid list.
func (r *OpponentAvoidRegistry) RecordMatch(match MatchRecord) (AvoidEntry, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if !r.cfg.valid() {
		return AvoidEntry{}, ErrInvalidConfig
	}
	if !validIdentifier(match.MatchID) || !validIdentifier(match.OpponentID) ||
		match.EndFrame < 0 || match.AvoidFrames <= 0 {
		r.rejected++
		return AvoidEntry{}, ErrInvalidRequest
	}

	if first, ok := r.matchEntries[match.MatchID]; ok {
		return first, nil
	}

	expireFrame := match.EndFrame + match.AvoidFrames
	if entry, ok := r.entries[match.OpponentID]; ok {
		entry.ExpireFrame = expireFrame
		entry.Active = true
		r.entries[match.OpponentID] = entry
		r.matchEntries[match.MatchID] = entry
		r.recorded++
		return entry, nil
	}

	if len(r.entries) >= r.cfg.ListBudget {
		victim := r.minRankEntryLocked()
		delete(r.entries, victim.OpponentID)
		r.evicted++
	}

	entry := AvoidEntry{
		OpponentID:  match.OpponentID,
		ExpireFrame: expireFrame,
		Rank:        r.nextRank,
		Active:      true,
	}
	r.nextRank++
	r.entries[match.OpponentID] = entry
	r.matchEntries[match.MatchID] = entry
	r.recorded++
	return entry, nil
}

func (r *OpponentAvoidRegistry) minRankEntryLocked() AvoidEntry {
	var victim AvoidEntry
	found := false
	for _, entry := range r.entries {
		if !found || entry.Rank < victim.Rank {
			victim = entry
			found = true
		}
	}
	return victim
}

// Entry returns one active avoid entry.
func (r *OpponentAvoidRegistry) Entry(opponentID string) (AvoidEntry, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	entry, ok := r.entries[opponentID]
	if !ok {
		return AvoidEntry{}, false
	}
	entry.Active = true
	return entry, true
}

// Entries returns every active avoid entry ordered by entry rank.
func (r *OpponentAvoidRegistry) Entries() []AvoidEntry {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.sortedEntriesLocked()
}

func (r *OpponentAvoidRegistry) sortedEntriesLocked() []AvoidEntry {
	entries := make([]AvoidEntry, 0, len(r.entries))
	for _, entry := range r.entries {
		entry.Active = true
		entries = append(entries, entry)
	}
	sort.SliceStable(entries, func(i, j int) bool {
		return entries[i].Rank < entries[j].Rank
	})
	return entries
}

// BeginSearch starts waiting for one search.
func (r *OpponentAvoidRegistry) BeginSearch(searchID string, frame int) (SearchState, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if !r.cfg.valid() {
		return SearchState{}, ErrInvalidConfig
	}
	if !validIdentifier(searchID) || frame < 0 {
		return SearchState{}, ErrInvalidRequest
	}

	if state, ok := r.searches[searchID]; ok {
		return state, nil
	}

	state := SearchState{
		SearchID:   searchID,
		StartFrame: frame,
	}
	r.searches[searchID] = state
	return state, nil
}

// Relax releases at most one avoid entry for one waiting search.
func (r *OpponentAvoidRegistry) Relax(searchID string, frame int) (AvoidEntry, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if !r.cfg.valid() {
		return AvoidEntry{}, ErrInvalidConfig
	}

	search, ok := r.searches[searchID]
	if !ok {
		return AvoidEntry{}, ErrSearchNotFound
	}

	if frame < search.StartFrame+r.cfg.RelaxAfter {
		return AvoidEntry{}, ErrRelaxTooEarly
	}
	if search.Relaxed > 0 && frame < search.LastRelaxFrame+r.cfg.RelaxStep {
		return AvoidEntry{}, ErrRelaxTooEarly
	}
	if len(r.entries) == 0 {
		return AvoidEntry{}, ErrNoAvoidEntries
	}

	selected := r.selectRelaxEntryLocked()
	if selected.ExpireFrame > frame {
		return AvoidEntry{}, ErrRelaxNotDue
	}

	released := r.entries[selected.OpponentID]
	delete(r.entries, released.OpponentID)

	search.Relaxed++
	search.LastRelaxFrame = frame
	r.searches[searchID] = search
	r.relaxed++

	released.Active = false
	return released, nil
}

func (r *OpponentAvoidRegistry) selectRelaxEntryLocked() AvoidEntry {
	var selected AvoidEntry
	found := false
	for _, entry := range r.entries {
		if !found ||
			entry.ExpireFrame < selected.ExpireFrame ||
			(entry.ExpireFrame == selected.ExpireFrame && entry.Rank < selected.Rank) {
			selected = entry
			found = true
		}
	}
	return selected
}

// Filter removes active avoid entries from the candidate list.
func (r *OpponentAvoidRegistry) Filter(candidateIDs []string) (FilterResult, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	for _, candidateID := range candidateIDs {
		if !validIdentifier(candidateID) {
			return FilterResult{}, ErrInvalidRequest
		}
	}

	excluded := make(map[string]struct{}, len(r.entries))
	for opponentID := range r.entries {
		excluded[opponentID] = struct{}{}
	}

	result := FilterResult{
		Allowed:  make([]string, 0, len(candidateIDs)),
		Excluded: make([]string, 0),
	}
	for _, candidateID := range candidateIDs {
		if _, isExcluded := excluded[candidateID]; isExcluded {
			result.Excluded = append(result.Excluded, candidateID)
		} else {
			result.Allowed = append(result.Allowed, candidateID)
		}
	}
	return result, nil
}

// EndSearch finishes one search wait.
func (r *OpponentAvoidRegistry) EndSearch(searchID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if _, ok := r.searches[searchID]; !ok {
		return ErrSearchNotFound
	}
	delete(r.searches, searchID)
	return nil
}

// Stats reports avoid list counters.
func (r *OpponentAvoidRegistry) Stats() AvoidStats {
	r.mu.Lock()
	defer r.mu.Unlock()

	return AvoidStats{
		Recorded: r.recorded,
		Evicted:  r.evicted,
		Relaxed:  r.relaxed,
		Rejected: r.rejected,
		Active:   len(r.entries),
	}
}

// Snapshot exports entries, search waits and counters.
func (r *OpponentAvoidRegistry) Snapshot() ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	snapshot := opponentAvoidSnapshot{
		Version:      opponentAvoidSnapshotVersion,
		NextRank:     r.nextRank,
		Entries:      r.sortedEntriesLocked(),
		MatchEntries: maps.Clone(r.matchEntries),
		Searches:     maps.Clone(r.searches),
		Recorded:     r.recorded,
		Evicted:      r.evicted,
		Relaxed:      r.relaxed,
		Rejected:     r.rejected,
	}
	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, fmt.Errorf("marshal opponent avoid registry snapshot: %w", err)
	}
	return data, nil
}

// Restore replaces the whole registry state from a snapshot.
func (r *OpponentAvoidRegistry) Restore(data []byte) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	var snapshot opponentAvoidSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return fmt.Errorf("%w: invalid JSON: %v", ErrBadSnapshot, err)
	}
	if snapshot.Entries == nil {
		snapshot.Entries = make([]AvoidEntry, 0)
	}
	if snapshot.MatchEntries == nil {
		snapshot.MatchEntries = make(map[string]AvoidEntry)
	}
	if snapshot.Searches == nil {
		snapshot.Searches = make(map[string]SearchState)
	}
	if err := validateOpponentAvoidSnapshot(&snapshot, r.cfg); err != nil {
		return err
	}

	entries := make(map[string]AvoidEntry, len(snapshot.Entries))
	for _, entry := range snapshot.Entries {
		entries[entry.OpponentID] = entry
	}

	r.entries = entries
	r.matchEntries = snapshot.MatchEntries
	r.searches = snapshot.Searches
	r.nextRank = snapshot.NextRank
	r.recorded = snapshot.Recorded
	r.evicted = snapshot.Evicted
	r.relaxed = snapshot.Relaxed
	r.rejected = snapshot.Rejected
	return nil
}

func validateOpponentAvoidSnapshot(snapshot *opponentAvoidSnapshot, cfg AvoidConfig) error {
	if snapshot.Version != opponentAvoidSnapshotVersion ||
		snapshot.NextRank <= 0 ||
		snapshot.Recorded < 0 ||
		snapshot.Evicted < 0 ||
		snapshot.Relaxed < 0 ||
		snapshot.Rejected < 0 {
		return ErrBadSnapshot
	}
	if !cfg.valid() || len(snapshot.Entries) > cfg.ListBudget {
		return ErrBadSnapshot
	}

	ranks := make(map[int]struct{}, len(snapshot.Entries))
	opponents := make(map[string]struct{}, len(snapshot.Entries))
	maxRank := 0
	for _, entry := range snapshot.Entries {
		if !validIdentifier(entry.OpponentID) || entry.Rank <= 0 ||
			entry.ExpireFrame < 0 || !entry.Active {
			return ErrBadSnapshot
		}
		if _, exists := ranks[entry.Rank]; exists {
			return ErrBadSnapshot
		}
		if _, exists := opponents[entry.OpponentID]; exists {
			return ErrBadSnapshot
		}
		ranks[entry.Rank] = struct{}{}
		opponents[entry.OpponentID] = struct{}{}
		if entry.Rank > maxRank {
			maxRank = entry.Rank
		}
	}
	if snapshot.NextRank <= maxRank {
		return ErrBadSnapshot
	}
	if snapshot.Recorded != len(snapshot.MatchEntries) {
		return ErrBadSnapshot
	}

	for matchID, entry := range snapshot.MatchEntries {
		if !validIdentifier(matchID) || !validIdentifier(entry.OpponentID) ||
			entry.Rank <= 0 || entry.ExpireFrame < 0 {
			return ErrBadSnapshot
		}
	}

	searchRelaxed := 0
	for searchID, state := range snapshot.Searches {
		if !validIdentifier(searchID) || state.SearchID != searchID ||
			state.StartFrame < 0 || state.LastRelaxFrame < 0 || state.Relaxed < 0 {
			return ErrBadSnapshot
		}
		if state.Relaxed > 0 && state.LastRelaxFrame < state.StartFrame {
			return ErrBadSnapshot
		}
		searchRelaxed += state.Relaxed
	}
	if snapshot.Relaxed < searchRelaxed {
		return ErrBadSnapshot
	}
	return nil
}
