package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"unicode/utf8"
)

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

const snapshotMagic = "gsb-replay-identity-exporter/v1"

// ExportConfig carries the mapping entry bound, the replacement alias length
// bound and the exported event bound of one replay.
type ExportConfig struct {
	MaxMappingEntries int
	MaxAliasLen       int
	MaxEvents         int
}

// ReplayEvent is one chat line or kill record of a replay.
type ReplayEvent struct {
	Kind   string `json:"kind"`
	Actor  string `json:"actor"`
	Target string `json:"target,omitempty"`
	Text   string `json:"text,omitempty"`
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

type replayState struct {
	record     ReplayRecord
	generation int
}

type requestState struct {
	result ExportResult
}

// ReplayIdentityExporter owns alias registrations, ingested replays and the
// per-request export mappings.
type ReplayIdentityExporter struct {
	cfg ExportConfig
	mu  sync.Mutex

	aliases  map[string]string
	replays  map[string]*replayState
	requests map[string]*requestState
	rejected int
}

// NewReplayIdentityExporter builds an empty exporter with the given bounds.
func NewReplayIdentityExporter(cfg ExportConfig) *ReplayIdentityExporter {
	return &ReplayIdentityExporter{
		cfg:      cfg,
		aliases:  make(map[string]string),
		replays:  make(map[string]*replayState),
		requests: make(map[string]*requestState),
	}
}

// Config returns the limits the exporter was built with.
func (e *ReplayIdentityExporter) Config() ExportConfig {
	return e.cfg
}

// RegisterAlias registers or replaces the replacement alias of one player.
func (e *ReplayIdentityExporter) RegisterAlias(playerID, alias string) error {
	if strings.TrimSpace(playerID) == "" || strings.TrimSpace(alias) == "" {
		return ErrInvalidRequest
	}
	if utf8.RuneCountInString(alias) > e.cfg.MaxAliasLen {
		return ErrAliasTooLong
	}

	e.mu.Lock()
	defer e.mu.Unlock()
	e.ensureState()
	e.aliases[playerID] = alias
	return nil
}

// IngestReplay stores one original replay with its players and events.
func (e *ReplayIdentityExporter) IngestReplay(replayID string, players []string, events []ReplayEvent) error {
	if strings.TrimSpace(replayID) == "" {
		return ErrInvalidRequest
	}

	e.mu.Lock()
	defer e.mu.Unlock()
	e.ensureState()

	if _, exists := e.replays[replayID]; exists {
		return ErrReplayExists
	}
	if len(players) == 0 {
		return ErrInvalidRequest
	}
	if len(players) > e.cfg.MaxMappingEntries {
		return ErrMappingBudget
	}
	if len(events) > e.cfg.MaxEvents {
		return ErrEventBudget
	}

	seenPlayers := make(map[string]struct{}, len(players))
	for _, playerID := range players {
		if strings.TrimSpace(playerID) == "" {
			return ErrInvalidRequest
		}
		if _, exists := seenPlayers[playerID]; exists {
			return ErrInvalidRequest
		}
		seenPlayers[playerID] = struct{}{}
	}
	for _, event := range events {
		if event.Kind != "chat" && event.Kind != "kill" {
			return ErrInvalidRequest
		}
	}

	e.replays[replayID] = &replayState{
		record: ReplayRecord{
			ReplayID: replayID,
			Players:  cloneStrings(players),
			Events:   cloneEvents(events),
		},
	}
	return nil
}

// Export builds one identity mapping, rewrites every reference and validates
// integrity before producing a result.
func (e *ReplayIdentityExporter) Export(replayID, requestID string) (ExportResult, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.ensureState()

	replay, ok := e.replays[replayID]
	if !ok {
		e.rejected++
		return ExportResult{}, ErrReplayUnknown
	}
	if strings.TrimSpace(requestID) == "" {
		e.rejected++
		return ExportResult{}, ErrInvalidRequest
	}
	if request, exists := e.requests[requestID]; exists {
		if request.result.ReplayID != replayID {
			e.rejected++
			return ExportResult{}, ErrRequestConflict
		}
		return cloneExportResult(request.result), nil
	}
	if len(replay.record.Players) > e.cfg.MaxMappingEntries {
		e.rejected++
		return ExportResult{}, ErrMappingBudget
	}
	if len(replay.record.Events) > e.cfg.MaxEvents {
		e.rejected++
		return ExportResult{}, ErrEventBudget
	}

	players := cloneStrings(replay.record.Players)
	sort.Strings(players)

	nextGeneration := replay.generation + 1
	entries := make([]MappingEntry, 0, len(players))
	aliases := make(map[string]string, len(players))
	for index, playerID := range players {
		alias, exists := e.aliases[playerID]
		anonymous := !exists
		if anonymous {
			alias = makeAnonymousAlias(nextGeneration, index+1, e.cfg.MaxAliasLen)
		}
		entries = append(entries, MappingEntry{
			PlayerID:  playerID,
			Alias:     alias,
			Anonymous: anonymous,
		})
		aliases[playerID] = alias
	}

	for _, event := range replay.record.Events {
		if _, ok := aliases[event.Actor]; !ok {
			e.rejected++
			return ExportResult{}, ErrUnmappedIdentity
		}
		if event.Kind == "kill" || event.Target != "" {
			if _, ok := aliases[event.Target]; !ok {
				e.rejected++
				return ExportResult{}, ErrUnmappedIdentity
			}
		}
	}

	rewritten := make([]ReplayEvent, len(replay.record.Events))
	for index, event := range replay.record.Events {
		rewritten[index] = event
		rewritten[index].Actor = aliases[event.Actor]
		if event.Kind == "kill" || event.Target != "" {
			rewritten[index].Target = aliases[event.Target]
		}
	}

	payload, err := json.Marshal(struct {
		ReplayID   string        `json:"replay_id"`
		Generation int           `json:"generation"`
		Events     []ReplayEvent `json:"events"`
	}{
		ReplayID:   replayID,
		Generation: nextGeneration,
		Events:     rewritten,
	})
	if err != nil {
		e.rejected++
		return ExportResult{}, err
	}

	result := ExportResult{
		RequestID:  requestID,
		ReplayID:   replayID,
		Generation: nextGeneration,
		FileID:     exportFileID(replayID, nextGeneration),
		Payload:    payload,
		Mapping:    entries,
	}

	replay.generation = nextGeneration
	replay.record.ExportCount++
	e.requests[requestID] = &requestState{result: cloneExportResult(result)}
	return cloneExportResult(result), nil
}

// Mapping returns the mapping entries of one export request in player order.
func (e *ReplayIdentityExporter) Mapping(requestID string) ([]MappingEntry, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.ensureState()

	request, ok := e.requests[requestID]
	if !ok {
		return nil, false
	}
	return cloneMapping(request.result.Mapping), true
}

// AliasOf returns the replacement alias of one player inside one export.
func (e *ReplayIdentityExporter) AliasOf(requestID, playerID string) (string, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.ensureState()

	request, ok := e.requests[requestID]
	if !ok {
		return "", false
	}
	for _, entry := range request.result.Mapping {
		if entry.PlayerID == playerID {
			return entry.Alias, true
		}
	}
	return "", false
}

// ReplayOf returns the original replay record.
func (e *ReplayIdentityExporter) ReplayOf(replayID string) (ReplayRecord, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.ensureState()

	replay, ok := e.replays[replayID]
	if !ok {
		return ReplayRecord{}, false
	}
	record := replay.record
	record.Players = cloneStrings(record.Players)
	record.Events = cloneEvents(record.Events)
	return record, true
}

// Stats reports replay, alias and export counters.
func (e *ReplayIdentityExporter) Stats() ExportStats {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.ensureState()

	stats := ExportStats{
		Replays:  len(e.replays),
		Aliases:  len(e.aliases),
		Exports:  len(e.requests),
		Rejected: e.rejected,
	}
	for _, replay := range e.replays {
		stats.Players += len(replay.record.Players)
	}
	return stats
}

type snapshotReplay struct {
	Players     []string      `json:"players"`
	Events      []ReplayEvent `json:"events"`
	ExportCount int           `json:"export_count"`
	Generation  int           `json:"generation"`
}

type snapshotEnvelope struct {
	Magic    string                    `json:"magic"`
	Aliases  map[string]string         `json:"aliases"`
	Replays  map[string]snapshotReplay `json:"replays"`
	Requests map[string]ExportResult   `json:"requests"`
	Rejected int                       `json:"rejected"`
}

// Snapshot exports aliases, replays, request results and generation counters.
func (e *ReplayIdentityExporter) Snapshot() ([]byte, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.ensureState()

	state := snapshotEnvelope{
		Magic:    snapshotMagic,
		Aliases:  make(map[string]string, len(e.aliases)),
		Replays:  make(map[string]snapshotReplay, len(e.replays)),
		Requests: make(map[string]ExportResult, len(e.requests)),
		Rejected: e.rejected,
	}
	for playerID, alias := range e.aliases {
		state.Aliases[playerID] = alias
	}
	for replayID, replay := range e.replays {
		state.Replays[replayID] = snapshotReplay{
			Players:     cloneStrings(replay.record.Players),
			Events:      cloneEvents(replay.record.Events),
			ExportCount: replay.record.ExportCount,
			Generation:  replay.generation,
		}
	}
	for requestID, request := range e.requests {
		state.Requests[requestID] = cloneExportResult(request.result)
	}

	return json.Marshal(state)
}

// Restore replaces the whole exporter state from a snapshot.
func (e *ReplayIdentityExporter) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var state snapshotEnvelope
	if err := json.Unmarshal(data, &state); err != nil {
		return ErrBadSnapshot
	}
	if err := validateSnapshot(&state); err != nil {
		return ErrBadSnapshot
	}

	aliases := make(map[string]string, len(state.Aliases))
	for playerID, alias := range state.Aliases {
		aliases[playerID] = alias
	}
	replays := make(map[string]*replayState, len(state.Replays))
	for replayID, replay := range state.Replays {
		replays[replayID] = &replayState{
			record: ReplayRecord{
				ReplayID:    replayID,
				Players:     cloneStrings(replay.Players),
				Events:      cloneEvents(replay.Events),
				ExportCount: replay.ExportCount,
			},
			generation: replay.Generation,
		}
	}
	requests := make(map[string]*requestState, len(state.Requests))
	for requestID, result := range state.Requests {
		requests[requestID] = &requestState{result: cloneExportResult(result)}
	}

	e.mu.Lock()
	defer e.mu.Unlock()
	e.aliases = aliases
	e.replays = replays
	e.requests = requests
	e.rejected = state.Rejected
	return nil
}

func (e *ReplayIdentityExporter) ensureState() {
	if e.aliases == nil {
		e.aliases = make(map[string]string)
	}
	if e.replays == nil {
		e.replays = make(map[string]*replayState)
	}
	if e.requests == nil {
		e.requests = make(map[string]*requestState)
	}
}

func validateSnapshot(state *snapshotEnvelope) error {
	if state == nil || state.Magic != snapshotMagic {
		return ErrBadSnapshot
	}
	if state.Aliases == nil || state.Replays == nil || state.Requests == nil || state.Rejected < 0 {
		return ErrBadSnapshot
	}

	for playerID, alias := range state.Aliases {
		if strings.TrimSpace(playerID) == "" || strings.TrimSpace(alias) == "" {
			return ErrBadSnapshot
		}
	}

	generationRequests := make(map[string]map[int]struct{}, len(state.Replays))
	for replayID, replay := range state.Replays {
		if strings.TrimSpace(replayID) == "" || len(replay.Players) == 0 {
			return ErrBadSnapshot
		}
		if replay.Generation < 0 || replay.ExportCount != replay.Generation {
			return ErrBadSnapshot
		}

		seenPlayers := make(map[string]struct{}, len(replay.Players))
		for _, playerID := range replay.Players {
			if strings.TrimSpace(playerID) == "" {
				return ErrBadSnapshot
			}
			if _, exists := seenPlayers[playerID]; exists {
				return ErrBadSnapshot
			}
			seenPlayers[playerID] = struct{}{}
		}
		for _, event := range replay.Events {
			if event.Kind != "chat" && event.Kind != "kill" {
				return ErrBadSnapshot
			}
		}
		generationRequests[replayID] = make(map[int]struct{}, replay.Generation)
	}

	sortedPlayers := make(map[string][]string, len(state.Replays))
	for replayID, replay := range state.Replays {
		sortedPlayers[replayID] = cloneStrings(replay.Players)
		sort.Strings(sortedPlayers[replayID])
	}

	for requestID, result := range state.Requests {
		if strings.TrimSpace(requestID) == "" || result.RequestID != requestID {
			return ErrBadSnapshot
		}
		replay, exists := state.Replays[result.ReplayID]
		if !exists || result.Generation < 1 || result.Generation > replay.Generation {
			return ErrBadSnapshot
		}
		if result.FileID != exportFileID(result.ReplayID, result.Generation) {
			return ErrBadSnapshot
		}
		if len(result.Payload) == 0 || len(result.Mapping) != len(replay.Players) {
			return ErrBadSnapshot
		}
		for index, entry := range result.Mapping {
			if strings.TrimSpace(entry.PlayerID) == "" || strings.TrimSpace(entry.Alias) == "" {
				return ErrBadSnapshot
			}
			if entry.PlayerID != sortedPlayers[result.ReplayID][index] {
				return ErrBadSnapshot
			}
		}
		if _, exists := generationRequests[result.ReplayID][result.Generation]; exists {
			return ErrBadSnapshot
		}
		generationRequests[result.ReplayID][result.Generation] = struct{}{}
	}

	for replayID, replay := range state.Replays {
		if len(generationRequests[replayID]) != replay.Generation {
			return ErrBadSnapshot
		}
		for generation := 1; generation <= replay.Generation; generation++ {
			if _, exists := generationRequests[replayID][generation]; !exists {
				return ErrBadSnapshot
			}
		}
	}
	return nil
}

func exportFileID(replayID string, generation int) string {
	return fmt.Sprintf("%s#%d", replayID, generation)
}

func makeAnonymousAlias(generation, ordinal, maxLen int) string {
	if maxLen < 1 {
		maxLen = 1
	}
	candidates := []string{
		fmt.Sprintf("anon%d_%d", generation, ordinal),
		fmt.Sprintf("a%d_%d", generation, ordinal),
		fmt.Sprintf("%d_%d", generation, ordinal),
		fmt.Sprintf("%d%d", generation, ordinal),
		fmt.Sprintf("a%d", generation),
		fmt.Sprintf("%d", generation),
		"a",
	}
	for _, candidate := range candidates {
		if utf8.RuneCountInString(candidate) <= maxLen {
			return candidate
		}
	}
	return "a"
}

func cloneStrings(values []string) []string {
	if values == nil {
		return nil
	}
	cloned := make([]string, len(values))
	copy(cloned, values)
	return cloned
}

func cloneEvents(events []ReplayEvent) []ReplayEvent {
	if events == nil {
		return nil
	}
	cloned := make([]ReplayEvent, len(events))
	copy(cloned, events)
	return cloned
}

func cloneMapping(mapping []MappingEntry) []MappingEntry {
	if mapping == nil {
		return nil
	}
	cloned := make([]MappingEntry, len(mapping))
	copy(cloned, mapping)
	return cloned
}

func cloneExportResult(result ExportResult) ExportResult {
	cloned := result
	cloned.Payload = append([]byte(nil), result.Payload...)
	cloned.Mapping = cloneMapping(result.Mapping)
	return cloned
}
