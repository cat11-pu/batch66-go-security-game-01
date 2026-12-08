package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"sync"
)

// Errors reported while registering loot entries, setting the party, rolling
// the loot table and restoring snapshots.
var (
	ErrInvalidRequest = errors.New("invalid request")
	ErrEntryExists    = errors.New("loot entry already registered")
	ErrEntryNotFound  = errors.New("loot entry not found")
	ErrPartyNotFound  = errors.New("party not found")
	ErrEmptyPool      = errors.New("loot pool is empty")
	ErrRollConflict   = errors.New("roll identifier reused with another party")
	ErrBadSnapshot    = errors.New("malformed loot snapshot")
)

// LootConfig carries the per-roll item bound, the weight floor, the weight step
// and the duplicate decrement bound.
type LootConfig struct {
	ItemsPerRoll   int
	MinWeight      int
	WeightStep     int
	DuplicateSteps int
}

// LootEntry is one candidate item of the loot pool.
type LootEntry struct {
	EntryID    string
	Class      string
	ArmorType  string
	BaseWeight int
}

// PartyPlayer is one player profile used to compute the composition gaps.
type PartyPlayer struct {
	PlayerID  string
	Class     string
	ArmorType string
}

// WeightSnapshot is one entry's effective weight under the current party
// composition and held counts.
type WeightSnapshot struct {
	EntryID   string
	Class     string
	ArmorType string
	Weight    int
}

// RollResult is one immutable loot roll.
type RollResult struct {
	RollID      string
	PartyID     string
	Entries     []string
	Weights     []int
	Composition []PartyPlayer
}

// LootStats reports the loot table occupancy and roll totals.
type LootStats struct {
	Entries  int
	Parties  int
	Rolls    int
	Selected int
	Replays  int
	Held     int
}

// SmartLootWeigher owns the loot pool, the party compositions, the held item
// counts and the generated roll records.
type SmartLootWeigher struct {
	mu      sync.RWMutex
	cfg     LootConfig
	entries map[string]LootEntry
	parties map[string][]PartyPlayer
	held    map[string]map[string]int
	rolls   map[string]RollResult
	replays int
}

// NewSmartLootWeigher builds an empty loot table with the given bounds.
func NewSmartLootWeigher(cfg LootConfig) *SmartLootWeigher {
	return &SmartLootWeigher{
		cfg:     cfg,
		entries: make(map[string]LootEntry),
		parties: make(map[string][]PartyPlayer),
		held:    make(map[string]map[string]int),
		rolls:   make(map[string]RollResult),
	}
}

// Config returns the bounds the table was built with.
func (w *SmartLootWeigher) Config() LootConfig {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.cfg
}

// RegisterEntry adds one loot entry to the pool.
func (w *SmartLootWeigher) RegisterEntry(entry LootEntry) error {
	if err := validateEntry(entry); err != nil {
		return err
	}

	w.mu.Lock()
	defer w.mu.Unlock()
	if _, exists := w.entries[entry.EntryID]; exists {
		return ErrEntryExists
	}
	w.entries[entry.EntryID] = entry
	return nil
}

// SetParty replaces the composition of one party.
func (w *SmartLootWeigher) SetParty(partyID string, players []PartyPlayer) error {
	if partyID == "" {
		return ErrInvalidRequest
	}
	if err := validatePlayers(players); err != nil {
		return err
	}

	w.mu.Lock()
	defer w.mu.Unlock()
	w.parties[partyID] = clonePlayers(players)
	return nil
}

// WeightTable returns the effective weights of the pool for one party, sorted
// by entry identifier.
func (w *SmartLootWeigher) WeightTable(partyID string) ([]WeightSnapshot, error) {
	w.mu.RLock()
	defer w.mu.RUnlock()

	players, exists := w.parties[partyID]
	if !exists {
		return nil, ErrPartyNotFound
	}
	if err := validateConfig(w.cfg); err != nil {
		return nil, err
	}
	return w.weightTableLocked(partyID, players)
}

// Acquire records one held copy of an entry for a party.
func (w *SmartLootWeigher) Acquire(partyID, entryID string) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	if _, exists := w.parties[partyID]; !exists {
		return ErrPartyNotFound
	}
	if _, exists := w.entries[entryID]; !exists {
		return ErrEntryNotFound
	}

	partyHeld := w.held[partyID]
	if partyHeld == nil {
		partyHeld = make(map[string]int)
		w.held[partyID] = partyHeld
	}
	if partyHeld[entryID] == maxInt {
		return ErrInvalidRequest
	}
	partyHeld[entryID]++
	return nil
}

// HeldCount returns how many copies of one entry a party holds.
func (w *SmartLootWeigher) HeldCount(partyID, entryID string) int {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.held[partyID][entryID]
}

// Roll generates and records one loot roll for a party.
func (w *SmartLootWeigher) Roll(rollID, partyID string) (RollResult, error) {
	if rollID == "" {
		return RollResult{}, ErrInvalidRequest
	}

	w.mu.Lock()
	defer w.mu.Unlock()

	players, exists := w.parties[partyID]
	if !exists {
		return RollResult{}, ErrPartyNotFound
	}
	if err := validateConfig(w.cfg); err != nil {
		return RollResult{}, err
	}

	if previous, exists := w.rolls[rollID]; exists {
		if previous.PartyID != partyID {
			return RollResult{}, ErrRollConflict
		}
		w.replays++
		return cloneRollResult(previous), nil
	}

	if len(w.entries) == 0 {
		return RollResult{}, ErrEmptyPool
	}

	table, err := w.weightTableLocked(partyID, players)
	if err != nil {
		return RollResult{}, err
	}
	sort.Slice(table, func(i, j int) bool {
		if table[i].Weight != table[j].Weight {
			return table[i].Weight > table[j].Weight
		}
		return table[i].EntryID < table[j].EntryID
	})

	count := w.cfg.ItemsPerRoll
	if count > len(table) {
		count = len(table)
	}
	result := RollResult{
		RollID:      rollID,
		PartyID:     partyID,
		Entries:     make([]string, 0, count),
		Weights:     make([]int, 0, count),
		Composition: clonePlayers(players),
	}
	for _, item := range table[:count] {
		result.Entries = append(result.Entries, item.EntryID)
		result.Weights = append(result.Weights, item.Weight)
	}
	w.rolls[rollID] = cloneRollResult(result)
	return cloneRollResult(result), nil
}

// Result returns one generated roll by identifier.
func (w *SmartLootWeigher) Result(rollID string) (RollResult, bool) {
	w.mu.RLock()
	defer w.mu.RUnlock()
	result, exists := w.rolls[rollID]
	if !exists {
		return RollResult{}, false
	}
	return cloneRollResult(result), true
}

// Stats reports entry, party, roll, selected, replay and held totals.
func (w *SmartLootWeigher) Stats() LootStats {
	w.mu.RLock()
	defer w.mu.RUnlock()

	stats := LootStats{
		Entries: len(w.entries),
		Parties: len(w.parties),
		Rolls:   len(w.rolls),
		Replays: w.replays,
	}
	for _, result := range w.rolls {
		stats.Selected += len(result.Entries)
	}
	for _, partyHeld := range w.held {
		for _, count := range partyHeld {
			stats.Held += count
		}
	}
	return stats
}

const snapshotVersion = 1

type partySnapshot struct {
	PartyID string        `json:"party_id"`
	Players []PartyPlayer `json:"players"`
}

type heldSnapshot struct {
	PartyID string `json:"party_id"`
	EntryID string `json:"entry_id"`
	Count   int    `json:"count"`
}

type lootSnapshot struct {
	Version int             `json:"version"`
	Config  LootConfig      `json:"config"`
	Entries []LootEntry     `json:"entries"`
	Parties []partySnapshot `json:"parties"`
	Held    []heldSnapshot  `json:"held"`
	Rolls   []RollResult    `json:"rolls"`
	Replays int             `json:"replays"`
}

// Snapshot exports entries, party compositions, held counts and roll records
// including their composition snapshots.
func (w *SmartLootWeigher) Snapshot() ([]byte, error) {
	w.mu.RLock()
	defer w.mu.RUnlock()

	if err := validateConfig(w.cfg); err != nil {
		return nil, ErrBadSnapshot
	}
	snapshot, err := w.snapshotLocked()
	if err != nil {
		return nil, ErrBadSnapshot
	}
	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	return data, nil
}

// Restore replaces the whole loot table state from a snapshot.
func (w *SmartLootWeigher) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var snapshot lootSnapshot
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&snapshot); err != nil {
		return ErrBadSnapshot
	}
	if err := ensureDecoderEOF(decoder); err != nil {
		return ErrBadSnapshot
	}
	if err := validateSnapshot(snapshot); err != nil {
		return ErrBadSnapshot
	}

	restored := snapshotToState(snapshot)
	w.mu.Lock()
	defer w.mu.Unlock()
	w.cfg = restored.cfg
	w.entries = restored.entries
	w.parties = restored.parties
	w.held = restored.held
	w.rolls = restored.rolls
	w.replays = restored.replays
	return nil
}

func (w *SmartLootWeigher) weightTableLocked(partyID string, players []PartyPlayer) ([]WeightSnapshot, error) {
	classes := make(map[string]bool)
	armorTypes := make(map[string]bool)
	for _, player := range players {
		classes[player.Class] = true
		armorTypes[player.ArmorType] = true
	}

	table := make([]WeightSnapshot, 0, len(w.entries))
	for _, entry := range w.entries {
		weight, err := w.effectiveWeightLocked(partyID, entry, classes, armorTypes)
		if err != nil {
			return nil, err
		}
		table = append(table, WeightSnapshot{
			EntryID:   entry.EntryID,
			Class:     entry.Class,
			ArmorType: entry.ArmorType,
			Weight:    weight,
		})
	}
	sort.Slice(table, func(i, j int) bool {
		return table[i].EntryID < table[j].EntryID
	})
	return table, nil
}

func (w *SmartLootWeigher) effectiveWeightLocked(partyID string, entry LootEntry, classes, armorTypes map[string]bool) (int, error) {
	weight := entry.BaseWeight
	if !armorTypes[entry.ArmorType] {
		var ok bool
		weight, ok = checkedAddPositive(weight, w.cfg.WeightStep)
		if !ok {
			return 0, ErrInvalidRequest
		}
	}
	if !classes[entry.Class] {
		var ok bool
		weight, ok = checkedAddPositive(weight, w.cfg.WeightStep)
		if !ok {
			return 0, ErrInvalidRequest
		}
	}

	heldSteps := w.held[partyID][entry.EntryID]
	if heldSteps > w.cfg.DuplicateSteps {
		heldSteps = w.cfg.DuplicateSteps
	}
	if heldSteps > 0 {
		drop, ok := checkedMultiplyNonnegative(heldSteps, w.cfg.WeightStep)
		if !ok || drop > weight-w.cfg.MinWeight {
			return w.cfg.MinWeight, nil
		}
		weight -= drop
	}
	if weight < w.cfg.MinWeight {
		weight = w.cfg.MinWeight
	}
	return weight, nil
}

func (w *SmartLootWeigher) snapshotLocked() (lootSnapshot, error) {
	snapshot := lootSnapshot{
		Version: snapshotVersion,
		Config:  w.cfg,
		Entries: make([]LootEntry, 0, len(w.entries)),
		Parties: make([]partySnapshot, 0, len(w.parties)),
		Held:    make([]heldSnapshot, 0),
		Rolls:   make([]RollResult, 0, len(w.rolls)),
		Replays: w.replays,
	}

	for _, entry := range w.entries {
		snapshot.Entries = append(snapshot.Entries, entry)
	}
	sort.Slice(snapshot.Entries, func(i, j int) bool {
		return snapshot.Entries[i].EntryID < snapshot.Entries[j].EntryID
	})

	for partyID, players := range w.parties {
		snapshot.Parties = append(snapshot.Parties, partySnapshot{
			PartyID: partyID,
			Players: clonePlayers(players),
		})
	}
	sort.Slice(snapshot.Parties, func(i, j int) bool {
		return snapshot.Parties[i].PartyID < snapshot.Parties[j].PartyID
	})

	for partyID, partyHeld := range w.held {
		entryIDs := make([]string, 0, len(partyHeld))
		for entryID, count := range partyHeld {
			if count > 0 {
				entryIDs = append(entryIDs, entryID)
			}
		}
		sort.Strings(entryIDs)
		for _, entryID := range entryIDs {
			snapshot.Held = append(snapshot.Held, heldSnapshot{
				PartyID: partyID,
				EntryID: entryID,
				Count:   partyHeld[entryID],
			})
		}
	}
	sort.Slice(snapshot.Held, func(i, j int) bool {
		if snapshot.Held[i].PartyID != snapshot.Held[j].PartyID {
			return snapshot.Held[i].PartyID < snapshot.Held[j].PartyID
		}
		return snapshot.Held[i].EntryID < snapshot.Held[j].EntryID
	})

	for _, result := range w.rolls {
		snapshot.Rolls = append(snapshot.Rolls, cloneRollResult(result))
	}
	sort.Slice(snapshot.Rolls, func(i, j int) bool {
		return snapshot.Rolls[i].RollID < snapshot.Rolls[j].RollID
	})

	return snapshot, nil
}

func validateEntry(entry LootEntry) error {
	if entry.EntryID == "" || entry.Class == "" || entry.ArmorType == "" || entry.BaseWeight <= 0 {
		return ErrInvalidRequest
	}
	return nil
}

func validatePlayers(players []PartyPlayer) error {
	seen := make(map[string]bool, len(players))
	for _, player := range players {
		if player.PlayerID == "" || player.Class == "" || player.ArmorType == "" {
			return ErrInvalidRequest
		}
		if seen[player.PlayerID] {
			return ErrInvalidRequest
		}
		seen[player.PlayerID] = true
	}
	return nil
}

func validateConfig(cfg LootConfig) error {
	if cfg.ItemsPerRoll <= 0 || cfg.MinWeight < 0 || cfg.WeightStep < 0 || cfg.DuplicateSteps < 0 {
		return ErrInvalidRequest
	}
	return nil
}

func validateSnapshot(snapshot lootSnapshot) error {
	if snapshot.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	if err := validateConfig(snapshot.Config); err != nil {
		return ErrBadSnapshot
	}
	if snapshot.Replays < 0 {
		return ErrBadSnapshot
	}

	entries := make(map[string]LootEntry, len(snapshot.Entries))
	for _, entry := range snapshot.Entries {
		if err := validateEntry(entry); err != nil {
			return ErrBadSnapshot
		}
		if _, exists := entries[entry.EntryID]; exists {
			return ErrBadSnapshot
		}
		entries[entry.EntryID] = entry
	}

	parties := make(map[string][]PartyPlayer, len(snapshot.Parties))
	for _, party := range snapshot.Parties {
		if party.PartyID == "" {
			return ErrBadSnapshot
		}
		if _, exists := parties[party.PartyID]; exists {
			return ErrBadSnapshot
		}
		if err := validatePlayers(party.Players); err != nil {
			return ErrBadSnapshot
		}
		parties[party.PartyID] = party.Players
	}

	seenHeld := make(map[string]bool, len(snapshot.Held))
	for _, held := range snapshot.Held {
		if _, exists := parties[held.PartyID]; !exists {
			return ErrBadSnapshot
		}
		if _, exists := entries[held.EntryID]; !exists {
			return ErrBadSnapshot
		}
		heldKey := held.PartyID + "\x00" + held.EntryID
		if seenHeld[heldKey] {
			return ErrBadSnapshot
		}
		if held.Count <= 0 {
			return ErrBadSnapshot
		}
		seenHeld[heldKey] = true
	}

	rolls := make(map[string]RollResult, len(snapshot.Rolls))
	for _, result := range snapshot.Rolls {
		if result.RollID == "" || result.PartyID == "" {
			return ErrBadSnapshot
		}
		if _, exists := rolls[result.RollID]; exists {
			return ErrBadSnapshot
		}
		if _, exists := parties[result.PartyID]; !exists {
			return ErrBadSnapshot
		}
		if len(result.Entries) != len(result.Weights) || len(result.Entries) > snapshot.Config.ItemsPerRoll {
			return ErrBadSnapshot
		}
		if err := validatePlayers(result.Composition); err != nil {
			return ErrBadSnapshot
		}
		seenEntries := make(map[string]bool, len(result.Entries))
		for index, entryID := range result.Entries {
			if _, exists := entries[entryID]; !exists {
				return ErrBadSnapshot
			}
			if seenEntries[entryID] {
				return ErrBadSnapshot
			}
			if result.Weights[index] < snapshot.Config.MinWeight {
				return ErrBadSnapshot
			}
			seenEntries[entryID] = true
		}
		rolls[result.RollID] = result
	}
	return nil
}

type lootState struct {
	cfg     LootConfig
	entries map[string]LootEntry
	parties map[string][]PartyPlayer
	held    map[string]map[string]int
	rolls   map[string]RollResult
	replays int
}

func snapshotToState(snapshot lootSnapshot) lootState {
	state := lootState{
		cfg:     snapshot.Config,
		entries: make(map[string]LootEntry, len(snapshot.Entries)),
		parties: make(map[string][]PartyPlayer, len(snapshot.Parties)),
		held:    make(map[string]map[string]int, len(snapshot.Held)),
		rolls:   make(map[string]RollResult, len(snapshot.Rolls)),
		replays: snapshot.Replays,
	}
	for _, entry := range snapshot.Entries {
		state.entries[entry.EntryID] = entry
	}
	for _, party := range snapshot.Parties {
		state.parties[party.PartyID] = clonePlayers(party.Players)
	}
	for _, held := range snapshot.Held {
		partyHeld := state.held[held.PartyID]
		if partyHeld == nil {
			partyHeld = make(map[string]int)
			state.held[held.PartyID] = partyHeld
		}
		partyHeld[held.EntryID] = held.Count
	}
	for _, result := range snapshot.Rolls {
		state.rolls[result.RollID] = cloneRollResult(result)
	}
	return state
}

func clonePlayers(players []PartyPlayer) []PartyPlayer {
	if len(players) == 0 {
		return nil
	}
	return append([]PartyPlayer(nil), players...)
}

func cloneRollResult(result RollResult) RollResult {
	result.Entries = append([]string(nil), result.Entries...)
	result.Weights = append([]int(nil), result.Weights...)
	result.Composition = clonePlayers(result.Composition)
	return result
}

func ensureDecoderEOF(decoder *json.Decoder) error {
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		if err == nil {
			return errors.New("multiple JSON values")
		}
		return err
	}
	return nil
}

const maxInt = int(^uint(0) >> 1)

func checkedAddPositive(value, delta int) (int, bool) {
	if delta < 0 || value < 0 || value > maxInt-delta {
		return 0, false
	}
	return value + delta, true
}

func checkedMultiplyNonnegative(left, right int) (int, bool) {
	if left < 0 || right < 0 {
		return 0, false
	}
	if left == 0 || right == 0 {
		return 0, true
	}
	if left > maxInt/right {
		return 0, false
	}
	return left * right, true
}
