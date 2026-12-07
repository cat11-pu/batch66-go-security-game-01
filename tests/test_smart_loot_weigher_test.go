package task

import (
	"errors"
	"testing"

	impl "gsb/batch66-go-game-dev-10"
)

func newLootWeigher(items, minWeight, step, duplicateSteps int) *impl.SmartLootWeigher {
	return impl.NewSmartLootWeigher(impl.LootConfig{
		ItemsPerRoll:   items,
		MinWeight:      minWeight,
		WeightStep:     step,
		DuplicateSteps: duplicateSteps,
	})
}

func mustRegisterLoot(t *testing.T, w *impl.SmartLootWeigher, entryID, class, armor string, base int) {
	t.Helper()
	if err := w.RegisterEntry(impl.LootEntry{
		EntryID:    entryID,
		Class:      class,
		ArmorType:  armor,
		BaseWeight: base,
	}); err != nil {
		t.Fatalf("RegisterEntry(%q) failed: %v", entryID, err)
	}
}

func mustSetLootParty(t *testing.T, w *impl.SmartLootWeigher, partyID string, players ...impl.PartyPlayer) {
	t.Helper()
	if err := w.SetParty(partyID, players); err != nil {
		t.Fatalf("SetParty(%q) failed: %v", partyID, err)
	}
}

func findWeight(t *testing.T, table []impl.WeightSnapshot, entryID string) impl.WeightSnapshot {
	t.Helper()
	for _, snapshot := range table {
		if snapshot.EntryID == entryID {
			return snapshot
		}
	}
	t.Fatalf("entry %q not found in weight table %+v", entryID, table)
	return impl.WeightSnapshot{}
}

func sameStrings(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

func sameInts(got, want []int) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

func TestRegisterEntryValidatesAndRejectsDuplicates(t *testing.T) {
	w := newLootWeigher(2, 2, 5, 3)
	cfg := w.Config()
	if cfg.ItemsPerRoll != 2 || cfg.MinWeight != 2 || cfg.WeightStep != 5 || cfg.DuplicateSteps != 3 {
		t.Fatalf("Config = %+v, want the bounds passed in", cfg)
	}
	if err := w.RegisterEntry(impl.LootEntry{EntryID: "", Class: "warrior", ArmorType: "plate", BaseWeight: 10}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank entry error = %v, want ErrInvalidRequest", err)
	}
	if err := w.RegisterEntry(impl.LootEntry{EntryID: "entry-1", Class: "", ArmorType: "plate", BaseWeight: 10}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank class error = %v, want ErrInvalidRequest", err)
	}
	if err := w.RegisterEntry(impl.LootEntry{EntryID: "entry-1", Class: "warrior", ArmorType: "", BaseWeight: 10}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank armor error = %v, want ErrInvalidRequest", err)
	}
	if err := w.RegisterEntry(impl.LootEntry{EntryID: "entry-1", Class: "warrior", ArmorType: "plate", BaseWeight: 0}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero weight error = %v, want ErrInvalidRequest", err)
	}
	mustRegisterLoot(t, w, "entry-1", "warrior", "plate", 10)
	if err := w.RegisterEntry(impl.LootEntry{EntryID: "entry-1", Class: "mage", ArmorType: "cloth", BaseWeight: 10}); !errors.Is(err, impl.ErrEntryExists) {
		t.Fatalf("duplicate entry error = %v, want ErrEntryExists", err)
	}
}

func TestSetPartyValidatesAndOverwrites(t *testing.T) {
	w := newLootWeigher(2, 2, 5, 3)
	mustRegisterLoot(t, w, "entry-1", "warrior", "plate", 10)
	if err := w.SetParty("", nil); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank party error = %v, want ErrInvalidRequest", err)
	}
	if err := w.SetParty("party-1", []impl.PartyPlayer{{PlayerID: "", Class: "warrior", ArmorType: "plate"}}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank player error = %v, want ErrInvalidRequest", err)
	}
	if err := w.SetParty("party-1", []impl.PartyPlayer{{PlayerID: "p1", Class: "", ArmorType: "plate"}}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank player class error = %v, want ErrInvalidRequest", err)
	}
	if err := w.SetParty("party-1", []impl.PartyPlayer{{PlayerID: "p1", Class: "warrior", ArmorType: ""}}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank player armor error = %v, want ErrInvalidRequest", err)
	}
	if err := w.SetParty("party-1", []impl.PartyPlayer{
		{PlayerID: "p1", Class: "warrior", ArmorType: "plate"},
		{PlayerID: "p1", Class: "mage", ArmorType: "cloth"},
	}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("duplicate player error = %v, want ErrInvalidRequest", err)
	}
	if _, err := w.WeightTable("party-1"); !errors.Is(err, impl.ErrPartyNotFound) {
		t.Fatalf("unknown party weight error = %v, want ErrPartyNotFound", err)
	}
	if _, err := w.Roll("roll-1", "party-1"); !errors.Is(err, impl.ErrPartyNotFound) {
		t.Fatalf("unknown party roll error = %v, want ErrPartyNotFound", err)
	}
	mustSetLootParty(t, w, "party-1",
		impl.PartyPlayer{PlayerID: "p1", Class: "warrior", ArmorType: "plate"},
		impl.PartyPlayer{PlayerID: "p2", Class: "mage", ArmorType: "cloth"},
	)
	table, err := w.WeightTable("party-1")
	if err != nil {
		t.Fatalf("WeightTable failed: %v", err)
	}
	if len(table) != 1 || table[0].EntryID != "entry-1" {
		t.Fatalf("weight table = %+v, want entry-1", table)
	}
	mustSetLootParty(t, w, "party-1", impl.PartyPlayer{PlayerID: "p1", Class: "warrior", ArmorType: "plate"})
	if stats := w.Stats(); stats.Parties != 1 {
		t.Fatalf("Parties = %d, want 1", stats.Parties)
	}
}

func TestWeightTableSortsByEntryID(t *testing.T) {
	w := newLootWeigher(2, 2, 5, 3)
	mustRegisterLoot(t, w, "entry-2", "warrior", "plate", 10)
	mustRegisterLoot(t, w, "entry-1", "mage", "cloth", 10)
	mustSetLootParty(t, w, "party-1",
		impl.PartyPlayer{PlayerID: "p1", Class: "warrior", ArmorType: "plate"},
		impl.PartyPlayer{PlayerID: "p2", Class: "mage", ArmorType: "cloth"},
	)
	table, err := w.WeightTable("party-1")
	if err != nil {
		t.Fatalf("WeightTable failed: %v", err)
	}
	if len(table) != 2 || table[0].EntryID != "entry-1" || table[1].EntryID != "entry-2" {
		t.Fatalf("weight table order = %+v, want entry-1 before entry-2", table)
	}
	if table[0].Weight != 10 || table[1].Weight != 10 {
		t.Fatalf("weights = %d/%d, want 10/10", table[0].Weight, table[1].Weight)
	}
}

func TestWeightTableAppliesArmorGap(t *testing.T) {
	w := newLootWeigher(2, 2, 5, 3)
	mustRegisterLoot(t, w, "entry-1", "warrior", "plate", 10)
	mustRegisterLoot(t, w, "entry-2", "mage", "cloth", 10)
	mustSetLootParty(t, w, "party-1",
		impl.PartyPlayer{PlayerID: "p1", Class: "warrior", ArmorType: "plate"},
		impl.PartyPlayer{PlayerID: "p2", Class: "mage", ArmorType: "leather"},
	)
	table, err := w.WeightTable("party-1")
	if err != nil {
		t.Fatalf("WeightTable failed: %v", err)
	}
	if got := findWeight(t, table, "entry-1").Weight; got != 10 {
		t.Fatalf("entry-1 weight = %d, want 10", got)
	}
	if got := findWeight(t, table, "entry-2").Weight; got != 15 {
		t.Fatalf("entry-2 weight = %d, want 15 after the armor gap bonus", got)
	}
}

func TestWeightTableAppliesClassGap(t *testing.T) {
	w := newLootWeigher(2, 2, 5, 3)
	mustRegisterLoot(t, w, "entry-1", "warrior", "plate", 10)
	mustRegisterLoot(t, w, "entry-2", "mage", "plate", 10)
	mustSetLootParty(t, w, "party-1",
		impl.PartyPlayer{PlayerID: "p1", Class: "warrior", ArmorType: "plate"},
		impl.PartyPlayer{PlayerID: "p2", Class: "warrior", ArmorType: "leather"},
	)
	table, err := w.WeightTable("party-1")
	if err != nil {
		t.Fatalf("WeightTable failed: %v", err)
	}
	if got := findWeight(t, table, "entry-1").Weight; got != 10 {
		t.Fatalf("entry-1 weight = %d, want 10", got)
	}
	if got := findWeight(t, table, "entry-2").Weight; got != 15 {
		t.Fatalf("entry-2 weight = %d, want 15 after the class gap bonus", got)
	}
}

func TestWeightTableAppliesDuplicateDecrement(t *testing.T) {
	w := newLootWeigher(2, 2, 5, 3)
	mustRegisterLoot(t, w, "entry-1", "warrior", "plate", 20)
	mustRegisterLoot(t, w, "entry-2", "mage", "cloth", 20)
	mustSetLootParty(t, w, "party-1",
		impl.PartyPlayer{PlayerID: "p1", Class: "warrior", ArmorType: "plate"},
		impl.PartyPlayer{PlayerID: "p2", Class: "mage", ArmorType: "cloth"},
	)
	steps := []struct {
		held int
		want int
	}{
		{1, 15},
		{2, 10},
		{4, 5},
	}
	for _, step := range steps {
		for w.HeldCount("party-1", "entry-1") < step.held {
			if err := w.Acquire("party-1", "entry-1"); err != nil {
				t.Fatalf("Acquire failed: %v", err)
			}
		}
		table, err := w.WeightTable("party-1")
		if err != nil {
			t.Fatalf("WeightTable failed: %v", err)
		}
		if got := findWeight(t, table, "entry-1").Weight; got != step.want {
			t.Fatalf("entry-1 weight with %d held = %d, want %d", step.held, got, step.want)
		}
	}
}

func TestWeightTableClampsAtFloor(t *testing.T) {
	w := newLootWeigher(2, 2, 5, 3)
	mustRegisterLoot(t, w, "entry-1", "warrior", "plate", 10)
	mustSetLootParty(t, w, "party-1", impl.PartyPlayer{PlayerID: "p1", Class: "warrior", ArmorType: "plate"})
	for i := 0; i < 3; i++ {
		if err := w.Acquire("party-1", "entry-1"); err != nil {
			t.Fatalf("Acquire failed: %v", err)
		}
	}
	table, err := w.WeightTable("party-1")
	if err != nil {
		t.Fatalf("WeightTable failed: %v", err)
	}
	if got := findWeight(t, table, "entry-1").Weight; got != 2 {
		t.Fatalf("entry-1 weight = %d, want the floor 2", got)
	}
}

func TestRollSelectsByWeightThenEntryID(t *testing.T) {
	w := newLootWeigher(3, 2, 5, 3)
	mustRegisterLoot(t, w, "entry-1", "warrior", "plate", 10)
	mustRegisterLoot(t, w, "entry-2", "warrior", "leather", 10)
	mustRegisterLoot(t, w, "entry-3", "rogue", "plate", 10)
	mustRegisterLoot(t, w, "entry-4", "mage", "cloth", 10)
	mustSetLootParty(t, w, "party-1", impl.PartyPlayer{PlayerID: "p1", Class: "warrior", ArmorType: "plate"})
	result, err := w.Roll("roll-1", "party-1")
	if err != nil {
		t.Fatalf("Roll failed: %v", err)
	}
	if !sameStrings(result.Entries, []string{"entry-4", "entry-2", "entry-3"}) {
		t.Fatalf("roll entries = %v, want [entry-4 entry-2 entry-3]", result.Entries)
	}
	if !sameInts(result.Weights, []int{20, 15, 15}) {
		t.Fatalf("roll weights = %v, want [20 15 15]", result.Weights)
	}
	seen := map[string]bool{}
	for _, entryID := range result.Entries {
		if seen[entryID] {
			t.Fatalf("roll repeated entry %q", entryID)
		}
		seen[entryID] = true
	}
	if stats := w.Stats(); stats.Rolls != 1 || stats.Selected != 3 {
		t.Fatalf("Stats = %+v, want one roll and three selected entries", stats)
	}
}

func TestRollTakesWholePoolWhenSmaller(t *testing.T) {
	w := newLootWeigher(5, 2, 5, 3)
	mustRegisterLoot(t, w, "entry-1", "warrior", "plate", 10)
	mustRegisterLoot(t, w, "entry-2", "mage", "cloth", 10)
	mustSetLootParty(t, w, "party-1",
		impl.PartyPlayer{PlayerID: "p1", Class: "warrior", ArmorType: "plate"},
		impl.PartyPlayer{PlayerID: "p2", Class: "mage", ArmorType: "cloth"},
	)
	result, err := w.Roll("roll-1", "party-1")
	if err != nil {
		t.Fatalf("Roll failed: %v", err)
	}
	if !sameStrings(result.Entries, []string{"entry-1", "entry-2"}) {
		t.Fatalf("roll entries = %v, want the whole pool", result.Entries)
	}
	if stats := w.Stats(); stats.Selected != 2 {
		t.Fatalf("selected = %d, want 2", stats.Selected)
	}
}

func TestRollRejectsUnknownPartyAndEmptyPool(t *testing.T) {
	empty := newLootWeigher(2, 2, 5, 3)
	mustSetLootParty(t, empty, "party-1", impl.PartyPlayer{PlayerID: "p1", Class: "warrior", ArmorType: "plate"})
	if _, err := empty.Roll("roll-1", "party-1"); !errors.Is(err, impl.ErrEmptyPool) {
		t.Fatalf("empty pool error = %v, want ErrEmptyPool", err)
	}
	loaded := newLootWeigher(2, 2, 5, 3)
	mustRegisterLoot(t, loaded, "entry-1", "warrior", "plate", 10)
	if _, err := loaded.Roll("roll-1", "party-ghost"); !errors.Is(err, impl.ErrPartyNotFound) {
		t.Fatalf("unknown party error = %v, want ErrPartyNotFound", err)
	}
}

func TestRollReplayReturnsFirstResult(t *testing.T) {
	w := newLootWeigher(2, 2, 5, 3)
	mustRegisterLoot(t, w, "entry-1", "warrior", "plate", 10)
	mustRegisterLoot(t, w, "entry-2", "mage", "cloth", 10)
	mustSetLootParty(t, w, "party-1",
		impl.PartyPlayer{PlayerID: "p1", Class: "warrior", ArmorType: "plate"},
		impl.PartyPlayer{PlayerID: "p2", Class: "mage", ArmorType: "cloth"},
	)
	first, err := w.Roll("roll-1", "party-1")
	if err != nil {
		t.Fatalf("Roll failed: %v", err)
	}
	replay, err := w.Roll("roll-1", "party-1")
	if err != nil {
		t.Fatalf("replayed Roll failed: %v", err)
	}
	if !sameStrings(replay.Entries, first.Entries) || !sameInts(replay.Weights, first.Weights) {
		t.Fatalf("replayed roll = %+v, want the first result %+v", replay, first)
	}
	stats := w.Stats()
	if stats.Rolls != 1 || stats.Replays != 1 || stats.Selected != 2 {
		t.Fatalf("Stats after replay = %+v, want one roll, one replay and two selected entries", stats)
	}
}

func TestRollConflictOnDifferentParty(t *testing.T) {
	w := newLootWeigher(1, 2, 5, 3)
	mustRegisterLoot(t, w, "entry-1", "warrior", "plate", 10)
	mustSetLootParty(t, w, "party-a", impl.PartyPlayer{PlayerID: "p1", Class: "warrior", ArmorType: "plate"})
	mustSetLootParty(t, w, "party-b", impl.PartyPlayer{PlayerID: "p2", Class: "mage", ArmorType: "cloth"})
	if _, err := w.Roll("roll-1", "party-a"); err != nil {
		t.Fatalf("Roll(party-a) failed: %v", err)
	}
	if _, err := w.Roll("roll-1", "party-b"); !errors.Is(err, impl.ErrRollConflict) {
		t.Fatalf("conflicting roll error = %v, want ErrRollConflict", err)
	}
	if stats := w.Stats(); stats.Rolls != 1 {
		t.Fatalf("rolls after conflict = %d, want 1", stats.Rolls)
	}
}

func TestAcquireUpdatesHeldCount(t *testing.T) {
	w := newLootWeigher(2, 2, 5, 3)
	mustRegisterLoot(t, w, "entry-1", "warrior", "plate", 10)
	mustSetLootParty(t, w, "party-1", impl.PartyPlayer{PlayerID: "p1", Class: "warrior", ArmorType: "plate"})
	if err := w.Acquire("party-1", "entry-1"); err != nil {
		t.Fatalf("Acquire failed: %v", err)
	}
	if err := w.Acquire("party-1", "entry-1"); err != nil {
		t.Fatalf("second Acquire failed: %v", err)
	}
	if count := w.HeldCount("party-1", "entry-1"); count != 2 {
		t.Fatalf("HeldCount = %d, want 2", count)
	}
	if err := w.Acquire("party-ghost", "entry-1"); !errors.Is(err, impl.ErrPartyNotFound) {
		t.Fatalf("unknown party acquire error = %v, want ErrPartyNotFound", err)
	}
	if err := w.Acquire("party-1", "entry-ghost"); !errors.Is(err, impl.ErrEntryNotFound) {
		t.Fatalf("unknown entry acquire error = %v, want ErrEntryNotFound", err)
	}
	if stats := w.Stats(); stats.Held != 2 {
		t.Fatalf("held total = %d, want 2", stats.Held)
	}
}

func TestSnapshotRestorePreservesHeldAndRolls(t *testing.T) {
	w := newLootWeigher(2, 2, 5, 3)
	mustRegisterLoot(t, w, "entry-1", "warrior", "plate", 10)
	mustRegisterLoot(t, w, "entry-2", "mage", "cloth", 10)
	mustSetLootParty(t, w, "party-1",
		impl.PartyPlayer{PlayerID: "p1", Class: "warrior", ArmorType: "plate"},
		impl.PartyPlayer{PlayerID: "p2", Class: "mage", ArmorType: "cloth"},
	)
	if err := w.Acquire("party-1", "entry-1"); err != nil {
		t.Fatalf("Acquire failed: %v", err)
	}
	first, err := w.Roll("roll-1", "party-1")
	if err != nil {
		t.Fatalf("Roll failed: %v", err)
	}
	before, err := w.WeightTable("party-1")
	if err != nil {
		t.Fatalf("WeightTable failed: %v", err)
	}
	data, err := w.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newLootWeigher(2, 2, 5, 3)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != w.Config() {
		t.Fatalf("restored Config = %+v, want %+v", restored.Config(), w.Config())
	}
	if count := restored.HeldCount("party-1", "entry-1"); count != 1 {
		t.Fatalf("restored HeldCount = %d, want 1", count)
	}
	after, err := restored.WeightTable("party-1")
	if err != nil {
		t.Fatalf("restored WeightTable failed: %v", err)
	}
	if len(after) != len(before) {
		t.Fatalf("restored weight table length = %d, want %d", len(after), len(before))
	}
	for i := range before {
		if after[i] != before[i] {
			t.Fatalf("restored weight[%d] = %+v, want %+v", i, after[i], before[i])
		}
	}
	if restored.Stats() != w.Stats() {
		t.Fatalf("restored Stats = %+v, want %+v", restored.Stats(), w.Stats())
	}
	replay, err := restored.Roll("roll-1", "party-1")
	if err != nil {
		t.Fatalf("replayed roll failed: %v", err)
	}
	if !sameStrings(replay.Entries, first.Entries) || !sameInts(replay.Weights, first.Weights) {
		t.Fatalf("restored replay = %+v, want the first result %+v", replay, first)
	}
}

func TestRestoreRejectsMalformedAndKeepsState(t *testing.T) {
	w := newLootWeigher(2, 2, 5, 3)
	mustRegisterLoot(t, w, "entry-1", "warrior", "plate", 10)
	mustSetLootParty(t, w, "party-1", impl.PartyPlayer{PlayerID: "p1", Class: "warrior", ArmorType: "plate"})
	if err := w.Acquire("party-1", "entry-1"); err != nil {
		t.Fatalf("Acquire failed: %v", err)
	}
	if _, err := w.Roll("roll-1", "party-1"); err != nil {
		t.Fatalf("Roll failed: %v", err)
	}
	if err := w.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if err := w.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("garbage restore error = %v, want ErrBadSnapshot", err)
	}
	if count := w.HeldCount("party-1", "entry-1"); count != 1 {
		t.Fatalf("HeldCount after failed restore = %d, want 1", count)
	}
	if _, found := w.Result("roll-1"); !found {
		t.Fatal("roll disappeared after failed restore")
	}
	table, err := w.WeightTable("party-1")
	if err != nil {
		t.Fatalf("WeightTable after failed restore failed: %v", err)
	}
	if got := findWeight(t, table, "entry-1").Weight; got != 5 {
		t.Fatalf("entry-1 weight after failed restore = %d, want 5", got)
	}
}
