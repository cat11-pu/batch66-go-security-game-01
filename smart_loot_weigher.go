package task

import "errors"

var errNotImplemented = errors.New("not implemented")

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
	cfg LootConfig
}

// NewSmartLootWeigher builds an empty loot table with the given bounds.
func NewSmartLootWeigher(cfg LootConfig) *SmartLootWeigher {
	return &SmartLootWeigher{cfg: cfg}
}

// Config returns the bounds the table was built with.
func (w *SmartLootWeigher) Config() LootConfig {
	return w.cfg
}

// RegisterEntry adds one loot entry to the pool.
func (w *SmartLootWeigher) RegisterEntry(entry LootEntry) error {
	return errNotImplemented
}

// SetParty replaces the composition of one party.
func (w *SmartLootWeigher) SetParty(partyID string, players []PartyPlayer) error {
	return errNotImplemented
}

// WeightTable returns the effective weights of the pool for one party, sorted
// by entry identifier.
func (w *SmartLootWeigher) WeightTable(partyID string) ([]WeightSnapshot, error) {
	return nil, errNotImplemented
}

// Acquire records one held copy of an entry for a party.
func (w *SmartLootWeigher) Acquire(partyID, entryID string) error {
	return errNotImplemented
}

// HeldCount returns how many copies of one entry a party holds.
func (w *SmartLootWeigher) HeldCount(partyID, entryID string) int {
	return 0
}

// Roll generates and records one loot roll for a party.
func (w *SmartLootWeigher) Roll(rollID, partyID string) (RollResult, error) {
	return RollResult{}, errNotImplemented
}

// Result returns one generated roll by identifier.
func (w *SmartLootWeigher) Result(rollID string) (RollResult, bool) {
	return RollResult{}, false
}

// Stats reports entry, party, roll, selected, replay and held totals.
func (w *SmartLootWeigher) Stats() LootStats {
	return LootStats{}
}

// Snapshot exports entries, party compositions, held counts and roll records
// including their composition snapshots.
func (w *SmartLootWeigher) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole loot table state from a snapshot.
func (w *SmartLootWeigher) Restore(data []byte) error {
	return errNotImplemented
}
