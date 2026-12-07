package task

import (
	"errors"
	"testing"

	impl "gsb/batch66-go-game-dev-09"
)

func newRuneSequencer(sockets, attempts int) *impl.RunewordSequencer {
	return impl.NewRunewordSequencer(impl.RuneConfig{
		MaxSocketsPerItem: sockets,
		MaxMatchAttempts:  attempts,
	})
}

func mustRegisterTemplate(t *testing.T, s *impl.RunewordSequencer, wordID string, runes []string, affix string) {
	t.Helper()
	if err := s.RegisterTemplate(impl.RunewordTemplate{WordID: wordID, Runes: runes, Affix: affix}); err != nil {
		t.Fatalf("RegisterTemplate(%q, %v) failed: %v", wordID, runes, err)
	}
}

func mustCreateRuneItem(t *testing.T, s *impl.RunewordSequencer, itemID string, sockets int) {
	t.Helper()
	if err := s.CreateEquipment(itemID, sockets); err != nil {
		t.Fatalf("CreateEquipment(%q, %d) failed: %v", itemID, sockets, err)
	}
}

func mustSocketRune(t *testing.T, s *impl.RunewordSequencer, itemID string, index int, runeID string) {
	t.Helper()
	if err := s.SocketRune(itemID, index, runeID); err != nil {
		t.Fatalf("SocketRune(%q, %d, %q) failed: %v", itemID, index, runeID, err)
	}
}

func mustActivateRuneword(t *testing.T, s *impl.RunewordSequencer, itemID string) impl.Activation {
	t.Helper()
	activation, err := s.Activate(itemID)
	if err != nil {
		t.Fatalf("Activate(%q) failed: %v", itemID, err)
	}
	return activation
}

func sameSocketIndexes(got, want []int) bool {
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

func TestRegisterTemplateValidatesAndRejectsDuplicates(t *testing.T) {
	s := newRuneSequencer(3, 4)
	cfg := s.Config()
	if cfg.MaxSocketsPerItem != 3 || cfg.MaxMatchAttempts != 4 {
		t.Fatalf("Config = %+v, want the bounds passed in", cfg)
	}
	if err := s.RegisterTemplate(impl.RunewordTemplate{WordID: "", Runes: []string{"el", "sol"}, Affix: "ember"}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank word error = %v, want ErrInvalidRequest", err)
	}
	if err := s.RegisterTemplate(impl.RunewordTemplate{WordID: "word-1", Runes: []string{"el", "sol"}}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank affix error = %v, want ErrInvalidRequest", err)
	}
	if err := s.RegisterTemplate(impl.RunewordTemplate{WordID: "word-1", Affix: "ember"}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty rune list error = %v, want ErrInvalidRequest", err)
	}
	if err := s.RegisterTemplate(impl.RunewordTemplate{WordID: "word-1", Runes: []string{"el"}, Affix: "ember"}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("single rune error = %v, want ErrInvalidRequest", err)
	}
	if err := s.RegisterTemplate(impl.RunewordTemplate{WordID: "word-1", Runes: []string{"a", "b", "c", "d"}, Affix: "ember"}); !errors.Is(err, impl.ErrTemplateTooLong) {
		t.Fatalf("long template error = %v, want ErrTemplateTooLong", err)
	}
	mustRegisterTemplate(t, s, "word-1", []string{"el", "sol"}, "ember")
	if err := s.RegisterTemplate(impl.RunewordTemplate{WordID: "word-1", Runes: []string{"el", "sol"}, Affix: "frost"}); !errors.Is(err, impl.ErrTemplateExists) {
		t.Fatalf("duplicate template error = %v, want ErrTemplateExists", err)
	}
}

func TestCreateEquipmentValidatesSocketBound(t *testing.T) {
	s := newRuneSequencer(3, 4)
	if err := s.CreateEquipment("", 2); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank item error = %v, want ErrInvalidRequest", err)
	}
	if err := s.CreateEquipment("item-1", 0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero sockets error = %v, want ErrInvalidRequest", err)
	}
	if err := s.CreateEquipment("item-1", 4); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("over socket bound error = %v, want ErrInvalidRequest", err)
	}
	mustCreateRuneItem(t, s, "item-1", 3)
	if err := s.CreateEquipment("item-1", 2); !errors.Is(err, impl.ErrItemExists) {
		t.Fatalf("duplicate item error = %v, want ErrItemExists", err)
	}
	if _, ok := s.Equipment("item-ghost"); ok {
		t.Fatal("Equipment reported an unknown item")
	}
	info, ok := s.Equipment("item-1")
	if !ok || info.SocketCount != 3 || info.Filled != 0 || info.Locked != 0 || info.ActiveWord != "" {
		t.Fatalf("Equipment = %+v/%v, want an empty three-socket item", info, ok)
	}
}

func TestSocketRuneValidatesIndexAndOccupancy(t *testing.T) {
	s := newRuneSequencer(3, 4)
	mustCreateRuneItem(t, s, "item-1", 3)
	if err := s.SocketRune("item-1", 1, ""); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank rune error = %v, want ErrInvalidRequest", err)
	}
	if err := s.SocketRune("item-1", 0, "el"); !errors.Is(err, impl.ErrSocketIndex) {
		t.Fatalf("zero index error = %v, want ErrSocketIndex", err)
	}
	if err := s.SocketRune("item-1", 4, "el"); !errors.Is(err, impl.ErrSocketIndex) {
		t.Fatalf("over index error = %v, want ErrSocketIndex", err)
	}
	if err := s.SocketRune("item-ghost", 1, "el"); !errors.Is(err, impl.ErrItemNotFound) {
		t.Fatalf("unknown item error = %v, want ErrItemNotFound", err)
	}
	mustSocketRune(t, s, "item-1", 1, "el")
	if err := s.SocketRune("item-1", 1, "sol"); !errors.Is(err, impl.ErrSocketOccupied) {
		t.Fatalf("occupied socket error = %v, want ErrSocketOccupied", err)
	}
	sockets, err := s.Sockets("item-1")
	if err != nil {
		t.Fatalf("Sockets failed: %v", err)
	}
	if len(sockets) != 3 || sockets[0].Index != 1 || sockets[0].RuneID != "el" || sockets[0].Locked {
		t.Fatalf("Sockets = %+v, want three sockets with el in socket 1", sockets)
	}
}

func TestSocketRuneFillsSocketsInIndexOrder(t *testing.T) {
	s := newRuneSequencer(3, 4)
	mustCreateRuneItem(t, s, "item-1", 3)
	mustSocketRune(t, s, "item-1", 3, "dol")
	mustSocketRune(t, s, "item-1", 1, "el")
	mustSocketRune(t, s, "item-1", 2, "sol")
	sockets, err := s.Sockets("item-1")
	if err != nil {
		t.Fatalf("Sockets failed: %v", err)
	}
	if len(sockets) != 3 {
		t.Fatalf("sockets = %d, want 3", len(sockets))
	}
	want := []string{"el", "sol", "dol"}
	for i, socket := range sockets {
		if socket.Index != i+1 || socket.RuneID != want[i] || socket.Locked {
			t.Fatalf("socket %d = %+v, want index %d rune %q unlocked", i, socket, i+1, want[i])
		}
	}
	info, _ := s.Equipment("item-1")
	if info.Filled != 3 || info.Locked != 0 {
		t.Fatalf("Equipment = %+v, want three filled and no locked sockets", info)
	}
}

func TestActivateMatchesExactSocketSequence(t *testing.T) {
	s := newRuneSequencer(3, 4)
	mustRegisterTemplate(t, s, "word-1", []string{"el", "sol", "dol"}, "ember")
	mustCreateRuneItem(t, s, "item-1", 3)
	mustSocketRune(t, s, "item-1", 1, "el")
	mustSocketRune(t, s, "item-1", 2, "sol")
	mustSocketRune(t, s, "item-1", 3, "dol")
	activation := mustActivateRuneword(t, s, "item-1")
	if activation.WordID != "word-1" || activation.ItemID != "item-1" || activation.Affix != "ember" {
		t.Fatalf("activation = %+v, want word-1 on item-1 with ember", activation)
	}
	if !sameSocketIndexes(activation.Sockets, []int{1, 2, 3}) {
		t.Fatalf("activation sockets = %v, want [1 2 3]", activation.Sockets)
	}
	active, ok := s.ActiveWord("item-1")
	if !ok || active.WordID != "word-1" {
		t.Fatalf("ActiveWord = %+v/%v, want word-1", active, ok)
	}
	info, _ := s.Equipment("item-1")
	if info.ActiveWord != "word-1" || info.Locked != 3 || info.Filled != 3 {
		t.Fatalf("Equipment = %+v, want word-1 with three locked sockets", info)
	}
	sockets, _ := s.Sockets("item-1")
	for _, socket := range sockets {
		if !socket.Locked {
			t.Fatalf("socket %d is not locked after activation", socket.Index)
		}
	}
}

func TestActivateRejectsUnrelatedSequence(t *testing.T) {
	s := newRuneSequencer(3, 4)
	mustRegisterTemplate(t, s, "word-1", []string{"el", "sol"}, "ember")
	mustCreateRuneItem(t, s, "item-1", 3)
	mustSocketRune(t, s, "item-1", 1, "tal")
	mustSocketRune(t, s, "item-1", 2, "ith")
	if _, err := s.Activate("item-1"); !errors.Is(err, impl.ErrNoMatch) {
		t.Fatalf("unrelated sequence error = %v, want ErrNoMatch", err)
	}
	if _, ok := s.ActiveWord("item-1"); ok {
		t.Fatal("unrelated sequence wrote an active word")
	}
	info, _ := s.Equipment("item-1")
	if info.Filled != 2 || info.Locked != 0 {
		t.Fatalf("Equipment after rejected activation = %+v, want two filled and no locked sockets", info)
	}
	sockets, _ := s.Sockets("item-1")
	if sockets[0].RuneID != "tal" || sockets[1].RuneID != "ith" {
		t.Fatalf("runes after rejected activation = %+v, want tal/ith kept", sockets)
	}
}

func TestActivateRespectsMatchAttemptBudget(t *testing.T) {
	s := newRuneSequencer(3, 1)
	mustRegisterTemplate(t, s, "word-1", []string{"el", "sol"}, "ember")
	mustRegisterTemplate(t, s, "word-2", []string{"tal", "ith"}, "frost")
	mustCreateRuneItem(t, s, "item-1", 3)
	mustSocketRune(t, s, "item-1", 1, "tal")
	mustSocketRune(t, s, "item-1", 2, "ith")
	if _, err := s.Activate("item-1"); !errors.Is(err, impl.ErrNoMatch) {
		t.Fatalf("over budget activation error = %v, want ErrNoMatch", err)
	}
	if stats := s.Stats(); stats.Comparisons != 1 {
		t.Fatalf("comparisons = %d, want 1", stats.Comparisons)
	}
	mustCreateRuneItem(t, s, "item-2", 3)
	mustSocketRune(t, s, "item-2", 1, "el")
	mustSocketRune(t, s, "item-2", 2, "sol")
	activation := mustActivateRuneword(t, s, "item-2")
	if activation.WordID != "word-1" {
		t.Fatalf("activation after budget reset = %+v, want word-1", activation)
	}
	if stats := s.Stats(); stats.Comparisons != 2 {
		t.Fatalf("comparisons after second activation = %d, want 2", stats.Comparisons)
	}
}

func TestActivateRejectsIncompleteRunes(t *testing.T) {
	s := newRuneSequencer(3, 4)
	mustRegisterTemplate(t, s, "word-1", []string{"el", "sol"}, "ember")
	mustCreateRuneItem(t, s, "item-1", 3)
	if _, err := s.Activate("item-1"); !errors.Is(err, impl.ErrNoMatch) {
		t.Fatalf("empty item activation error = %v, want ErrNoMatch", err)
	}
	mustSocketRune(t, s, "item-1", 1, "el")
	if _, err := s.Activate("item-1"); !errors.Is(err, impl.ErrNoMatch) {
		t.Fatalf("single rune activation error = %v, want ErrNoMatch", err)
	}
	if _, ok := s.ActiveWord("item-1"); ok {
		t.Fatal("incomplete sequence wrote an active word")
	}
}

func TestActivateLocksOnlyParticipatingSockets(t *testing.T) {
	s := newRuneSequencer(4, 4)
	mustRegisterTemplate(t, s, "word-1", []string{"el", "sol"}, "ember")
	mustCreateRuneItem(t, s, "item-1", 4)
	mustSocketRune(t, s, "item-1", 1, "el")
	mustSocketRune(t, s, "item-1", 2, "sol")
	mustActivateRuneword(t, s, "item-1")
	mustSocketRune(t, s, "item-1", 3, "dol")
	info, _ := s.Equipment("item-1")
	if info.Filled != 3 || info.Locked != 2 || info.ActiveWord != "word-1" {
		t.Fatalf("Equipment = %+v, want word-1 with two locked sockets", info)
	}
	sockets, _ := s.Sockets("item-1")
	if !sockets[0].Locked || !sockets[1].Locked {
		t.Fatalf("participating sockets = %+v, want both locked", sockets[:2])
	}
	if sockets[2].Locked || sockets[2].RuneID != "dol" {
		t.Fatalf("socket 3 = %+v, want unlocked with dol", sockets[2])
	}
}

func TestRemoveParticipatingRuneClearsWord(t *testing.T) {
	s := newRuneSequencer(3, 4)
	mustRegisterTemplate(t, s, "word-1", []string{"el", "sol", "dol"}, "ember")
	mustCreateRuneItem(t, s, "item-1", 3)
	mustSocketRune(t, s, "item-1", 1, "el")
	mustSocketRune(t, s, "item-1", 2, "sol")
	mustSocketRune(t, s, "item-1", 3, "dol")
	mustActivateRuneword(t, s, "item-1")
	removal, err := s.RemoveRune("item-1", 2)
	if err != nil {
		t.Fatalf("RemoveRune failed: %v", err)
	}
	if removal.RuneID != "sol" || !removal.WordRemoved || removal.WordID != "word-1" {
		t.Fatalf("removal = %+v, want sol and word-1 removed", removal)
	}
	if _, ok := s.ActiveWord("item-1"); ok {
		t.Fatal("active word survived removal of a participating rune")
	}
	info, _ := s.Equipment("item-1")
	if info.Filled != 2 || info.Locked != 0 || info.ActiveWord != "" {
		t.Fatalf("Equipment after removal = %+v, want two filled, no locks and no word", info)
	}
	sockets, _ := s.Sockets("item-1")
	if sockets[0].RuneID != "el" || sockets[0].Locked {
		t.Fatalf("socket 1 = %+v, want el unlocked", sockets[0])
	}
	if sockets[1].RuneID != "" || sockets[1].Locked {
		t.Fatalf("socket 2 = %+v, want empty and unlocked", sockets[1])
	}
	if sockets[2].RuneID != "dol" || sockets[2].Locked {
		t.Fatalf("socket 3 = %+v, want dol unlocked", sockets[2])
	}
	if stats := s.Stats(); stats.Removed != 1 {
		t.Fatalf("removed count = %d, want 1", stats.Removed)
	}
}

func TestRemoveRuneValidatesSocketState(t *testing.T) {
	s := newRuneSequencer(3, 4)
	mustCreateRuneItem(t, s, "item-1", 2)
	if _, err := s.RemoveRune("item-1", 1); !errors.Is(err, impl.ErrSocketEmpty) {
		t.Fatalf("empty socket error = %v, want ErrSocketEmpty", err)
	}
	if _, err := s.RemoveRune("item-1", 0); !errors.Is(err, impl.ErrSocketIndex) {
		t.Fatalf("zero index error = %v, want ErrSocketIndex", err)
	}
	if _, err := s.RemoveRune("item-1", 3); !errors.Is(err, impl.ErrSocketIndex) {
		t.Fatalf("over index error = %v, want ErrSocketIndex", err)
	}
	if _, err := s.RemoveRune("item-ghost", 1); !errors.Is(err, impl.ErrItemNotFound) {
		t.Fatalf("unknown item error = %v, want ErrItemNotFound", err)
	}
	mustSocketRune(t, s, "item-1", 1, "el")
	removal, err := s.RemoveRune("item-1", 1)
	if err != nil {
		t.Fatalf("RemoveRune failed: %v", err)
	}
	if removal.RuneID != "el" || removal.WordRemoved {
		t.Fatalf("removal = %+v, want el removed without a word", removal)
	}
	info, _ := s.Equipment("item-1")
	if info.Filled != 0 {
		t.Fatalf("filled after removal = %d, want 0", info.Filled)
	}
}

func TestSocketLockedRuneRejected(t *testing.T) {
	s := newRuneSequencer(3, 4)
	mustRegisterTemplate(t, s, "word-1", []string{"el", "sol"}, "ember")
	mustCreateRuneItem(t, s, "item-1", 3)
	mustSocketRune(t, s, "item-1", 1, "el")
	mustSocketRune(t, s, "item-1", 2, "sol")
	mustActivateRuneword(t, s, "item-1")
	if err := s.SocketRune("item-1", 1, "dol"); !errors.Is(err, impl.ErrSocketLocked) {
		t.Fatalf("locked socket error = %v, want ErrSocketLocked", err)
	}
	if err := s.SocketRune("item-1", 2, "dol"); !errors.Is(err, impl.ErrSocketLocked) {
		t.Fatalf("second locked socket error = %v, want ErrSocketLocked", err)
	}
	sockets, _ := s.Sockets("item-1")
	if sockets[0].RuneID != "el" || sockets[1].RuneID != "sol" {
		t.Fatalf("sockets after rejected socketing = %+v, want el/sol kept", sockets)
	}
}

func TestRemoveThenReactivate(t *testing.T) {
	s := newRuneSequencer(3, 4)
	mustRegisterTemplate(t, s, "word-1", []string{"el", "sol"}, "ember")
	mustCreateRuneItem(t, s, "item-1", 2)
	mustSocketRune(t, s, "item-1", 1, "el")
	mustSocketRune(t, s, "item-1", 2, "sol")
	mustActivateRuneword(t, s, "item-1")
	if _, err := s.RemoveRune("item-1", 1); err != nil {
		t.Fatalf("RemoveRune failed: %v", err)
	}
	mustSocketRune(t, s, "item-1", 1, "el")
	activation := mustActivateRuneword(t, s, "item-1")
	if activation.WordID != "word-1" || !sameSocketIndexes(activation.Sockets, []int{1, 2}) {
		t.Fatalf("reactivation = %+v, want word-1 on sockets 1 and 2", activation)
	}
	info, _ := s.Equipment("item-1")
	if info.Locked != 2 || info.ActiveWord != "word-1" {
		t.Fatalf("Equipment after reactivation = %+v, want both sockets locked", info)
	}
}

func TestSnapshotRestorePreservesSocketsAndWord(t *testing.T) {
	s := newRuneSequencer(3, 4)
	mustRegisterTemplate(t, s, "word-1", []string{"el", "sol", "dol"}, "ember")
	mustCreateRuneItem(t, s, "item-1", 3)
	mustSocketRune(t, s, "item-1", 1, "el")
	mustSocketRune(t, s, "item-1", 2, "sol")
	mustSocketRune(t, s, "item-1", 3, "dol")
	mustActivateRuneword(t, s, "item-1")
	data, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newRuneSequencer(1, 1)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != s.Config() {
		t.Fatalf("restored Config = %+v, want %+v", restored.Config(), s.Config())
	}
	active, ok := restored.ActiveWord("item-1")
	if !ok || active.WordID != "word-1" || !sameSocketIndexes(active.Sockets, []int{1, 2, 3}) {
		t.Fatalf("restored ActiveWord = %+v/%v, want word-1 on sockets 1-3", active, ok)
	}
	info, _ := restored.Equipment("item-1")
	if info.Locked != 3 || info.Filled != 3 || info.ActiveWord != "word-1" {
		t.Fatalf("restored Equipment = %+v, want three locked sockets and word-1", info)
	}
	removal, err := restored.RemoveRune("item-1", 2)
	if err != nil {
		t.Fatalf("RemoveRune after restore failed: %v", err)
	}
	if !removal.WordRemoved {
		t.Fatalf("removal after restore = %+v, want the restored word removed", removal)
	}
	if _, ok := restored.ActiveWord("item-1"); ok {
		t.Fatal("restored word survived removal of a participating rune")
	}
	sockets, _ := restored.Sockets("item-1")
	if sockets[0].Locked || sockets[2].Locked {
		t.Fatalf("sockets after restored removal = %+v, want unlocked", sockets)
	}
}

func TestRestoreRejectsMalformedAndKeepsState(t *testing.T) {
	s := newRuneSequencer(3, 4)
	mustRegisterTemplate(t, s, "word-1", []string{"el", "sol"}, "ember")
	mustCreateRuneItem(t, s, "item-1", 3)
	mustSocketRune(t, s, "item-1", 1, "el")
	mustSocketRune(t, s, "item-1", 2, "sol")
	mustActivateRuneword(t, s, "item-1")
	if err := s.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if err := s.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("garbage restore error = %v, want ErrBadSnapshot", err)
	}
	active, ok := s.ActiveWord("item-1")
	if !ok || active.WordID != "word-1" {
		t.Fatalf("active word after failed restore = %+v/%v, want word-1", active, ok)
	}
	sockets, _ := s.Sockets("item-1")
	if !sockets[0].Locked || !sockets[1].Locked {
		t.Fatalf("sockets after failed restore = %+v, want locked", sockets)
	}
}
