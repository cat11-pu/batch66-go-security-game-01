package task

import (
	"errors"
	"testing"

	impl "gsb/batch66-go-game-other-03"
)

func wheelConfig(slotCount int, cooldowns map[string]int64) impl.WheelConfig {
	return impl.WheelConfig{SlotCount: slotCount, Cooldowns: cooldowns, MaxGenerations: 2}
}

func newWarden(slotCount int) *impl.EmoteWheelWarden {
	return impl.NewEmoteWheelWarden(wheelConfig(slotCount, map[string]int64{"wave": 10, "dance": 5}))
}

func mustBind(t *testing.T, warden *impl.EmoteWheelWarden, playerID string, slot int, emoteID, category string) {
	t.Helper()
	if err := warden.Bind(playerID, slot, emoteID, category); err != nil {
		t.Fatalf("Bind(%q, %d, %q) failed: %v", playerID, slot, emoteID, err)
	}
}

func TestBindValidatesSlotAndIDs(t *testing.T) {
	warden := newWarden(4)
	if err := warden.Bind("", 0, "emote-1", "wave"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank player error = %v, want ErrInvalidRequest", err)
	}
	if err := warden.Bind("player-1", 0, "", "wave"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank emote error = %v, want ErrInvalidRequest", err)
	}
	if err := warden.Bind("player-1", 0, "emote-1", ""); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank category error = %v, want ErrInvalidRequest", err)
	}
	if err := warden.Bind("player-1", -1, "emote-1", "wave"); !errors.Is(err, impl.ErrSlotRange) {
		t.Fatalf("negative slot error = %v, want ErrSlotRange", err)
	}
	if err := warden.Bind("player-1", 4, "emote-1", "wave"); !errors.Is(err, impl.ErrSlotRange) {
		t.Fatalf("slot above count error = %v, want ErrSlotRange", err)
	}
	mustBind(t, warden, "player-1", 0, "emote-1", "wave")
	binding, ok := warden.LookupSlot("player-1", 0)
	if !ok || binding.EmoteID != "emote-1" || binding.Category != "wave" {
		t.Fatalf("binding = %+v/%v, want emote-1 in wave", binding, ok)
	}
	bindings := warden.Bindings("player-1")
	if len(bindings) != 1 || bindings[0].Slot != 0 {
		t.Fatalf("bindings = %+v, want one slot 0 entry", bindings)
	}
	if stats := warden.Stats(); stats.Bound != 1 {
		t.Fatalf("bound count = %d, want 1", stats.Bound)
	}
}

func TestSameEmoteMovesBetweenSlots(t *testing.T) {
	warden := newWarden(4)
	mustBind(t, warden, "player-1", 0, "emote-1", "wave")
	mustBind(t, warden, "player-1", 2, "emote-1", "wave")
	if _, ok := warden.LookupSlot("player-1", 0); ok {
		t.Fatal("the old slot still holds the moved emote")
	}
	binding, ok := warden.LookupSlot("player-1", 2)
	if !ok || binding.EmoteID != "emote-1" {
		t.Fatalf("new slot = %+v/%v, want emote-1", binding, ok)
	}
	if bindings := warden.Bindings("player-1"); len(bindings) != 1 {
		t.Fatalf("bindings = %+v, want exactly one", bindings)
	}
}

func TestBindingOccupiedSlotReplacesEmote(t *testing.T) {
	warden := newWarden(4)
	mustBind(t, warden, "player-1", 0, "emote-1", "wave")
	mustBind(t, warden, "player-1", 0, "emote-2", "dance")
	binding, ok := warden.LookupSlot("player-1", 0)
	if !ok || binding.EmoteID != "emote-2" || binding.Category != "dance" {
		t.Fatalf("slot 0 = %+v/%v, want emote-2 in dance", binding, ok)
	}
	if bindings := warden.Bindings("player-1"); len(bindings) != 1 {
		t.Fatalf("bindings = %+v, want exactly one", bindings)
	}
}

func TestUnbindRequiresBinding(t *testing.T) {
	warden := newWarden(4)
	if err := warden.Unbind("player-1", 0); !errors.Is(err, impl.ErrSlotEmpty) {
		t.Fatalf("unbind empty slot error = %v, want ErrSlotEmpty", err)
	}
	if err := warden.Unbind("player-1", 9); !errors.Is(err, impl.ErrSlotRange) {
		t.Fatalf("unbind out of range error = %v, want ErrSlotRange", err)
	}
	mustBind(t, warden, "player-1", 1, "emote-1", "wave")
	if err := warden.Unbind("player-1", 1); err != nil {
		t.Fatalf("Unbind error = %v, want nil", err)
	}
	if _, ok := warden.LookupSlot("player-1", 1); ok {
		t.Fatal("slot still holds a binding after Unbind")
	}
	if err := warden.Unbind("player-1", 1); !errors.Is(err, impl.ErrSlotEmpty) {
		t.Fatalf("second Unbind error = %v, want ErrSlotEmpty", err)
	}
}

func TestSendRequiresBinding(t *testing.T) {
	warden := newWarden(4)
	if _, err := warden.Send("player-1", 0, 100); !errors.Is(err, impl.ErrSlotEmpty) {
		t.Fatalf("send empty slot error = %v, want ErrSlotEmpty", err)
	}
	if _, err := warden.Send("", 0, 100); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("send blank player error = %v, want ErrInvalidRequest", err)
	}
	if _, err := warden.Send("player-1", 4, 100); !errors.Is(err, impl.ErrSlotRange) {
		t.Fatalf("send out of range error = %v, want ErrSlotRange", err)
	}
	if _, err := warden.Send("player-1", 0, -1); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("send negative frame error = %v, want ErrInvalidRequest", err)
	}
	mustBind(t, warden, "player-1", 0, "emote-1", "wave")
	result, err := warden.Send("player-1", 0, 100)
	if err != nil {
		t.Fatalf("Send error = %v, want nil", err)
	}
	if !result.Accepted || result.EmoteID != "emote-1" || result.Category != "wave" || result.Slot != 0 {
		t.Fatalf("send result = %+v, want an accepted emote-1 wave in slot 0", result)
	}
}

func TestSendStartsCategoryCooldown(t *testing.T) {
	warden := newWarden(4)
	mustBind(t, warden, "player-1", 0, "emote-1", "wave")
	if _, err := warden.Send("player-1", 0, 100); err != nil {
		t.Fatalf("first send error = %v, want nil", err)
	}
	if _, err := warden.Send("player-1", 0, 105); !errors.Is(err, impl.ErrCooldown) {
		t.Fatalf("send inside cooldown error = %v, want ErrCooldown", err)
	}
	remaining, err := warden.CooldownRemaining("player-1", 0, 106)
	if err != nil || remaining != 4 {
		t.Fatalf("cooldown remaining = %d/%v, want 4/nil", remaining, err)
	}
	if _, err := warden.Send("player-1", 0, 90); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("send with older frame error = %v, want ErrFrameOrder", err)
	}
	if _, err := warden.Send("player-1", 0, 110); err != nil {
		t.Fatalf("send at cooldown end error = %v, want nil", err)
	}
	remaining, err = warden.CooldownRemaining("player-1", 0, 115)
	if err != nil || remaining != 5 {
		t.Fatalf("cooldown remaining at 115 = %d/%v, want 5/nil", remaining, err)
	}
	if stats := warden.Stats(); stats.Sent != 2 || stats.Cooled != 1 {
		t.Fatalf("stats = %+v, want two sends and one cooldown rejection", stats)
	}
}

func TestRejectedSendDoesNotExtendCooldown(t *testing.T) {
	warden := newWarden(4)
	mustBind(t, warden, "player-1", 0, "emote-1", "wave")
	if _, err := warden.Send("player-1", 0, 100); err != nil {
		t.Fatalf("first send error = %v, want nil", err)
	}
	if _, err := warden.Send("player-1", 0, 103); !errors.Is(err, impl.ErrCooldown) {
		t.Fatalf("second send error = %v, want ErrCooldown", err)
	}
	if _, err := warden.Send("player-1", 0, 104); !errors.Is(err, impl.ErrCooldown) {
		t.Fatalf("third send error = %v, want ErrCooldown", err)
	}
	if _, err := warden.Send("player-1", 0, 110); err != nil {
		t.Fatalf("send after cooldown error = %v, want nil", err)
	}
}

func TestSameCategoryAcrossSlotsSharesCooldown(t *testing.T) {
	warden := newWarden(4)
	mustBind(t, warden, "player-1", 0, "emote-1", "wave")
	mustBind(t, warden, "player-1", 1, "emote-2", "wave")
	if _, err := warden.Send("player-1", 0, 100); err != nil {
		t.Fatalf("first send error = %v, want nil", err)
	}
	if _, err := warden.Send("player-1", 1, 105); !errors.Is(err, impl.ErrCooldown) {
		t.Fatalf("second slot send error = %v, want ErrCooldown", err)
	}
	if _, err := warden.Send("player-1", 1, 110); err != nil {
		t.Fatalf("second slot send at cooldown end error = %v, want nil", err)
	}
}

func TestBlockedEmoteRejectsSend(t *testing.T) {
	warden := newWarden(4)
	mustBind(t, warden, "player-1", 0, "emote-1", "wave")
	if err := warden.Block("player-1", "emote-1"); err != nil {
		t.Fatalf("Block error = %v, want nil", err)
	}
	if !warden.IsBlocked("player-1", "emote-1") {
		t.Fatal("IsBlocked = false after Block")
	}
	if _, err := warden.Send("player-1", 0, 100); !errors.Is(err, impl.ErrEmoteBlocked) {
		t.Fatalf("blocked send error = %v, want ErrEmoteBlocked", err)
	}
	if err := warden.Unblock("player-1", "emote-1"); err != nil {
		t.Fatalf("Unblock error = %v, want nil", err)
	}
	if warden.IsBlocked("player-1", "emote-1") {
		t.Fatal("IsBlocked = true after Unblock")
	}
	if stats := warden.Stats(); stats.Blocked != 1 {
		t.Fatalf("blocked count = %d, want 1", stats.Blocked)
	}
}

func TestBlockOnlyAffectsOneEmote(t *testing.T) {
	warden := newWarden(4)
	mustBind(t, warden, "player-1", 0, "emote-1", "wave")
	mustBind(t, warden, "player-1", 1, "emote-2", "dance")
	if err := warden.Block("player-1", "emote-1"); err != nil {
		t.Fatalf("Block error = %v, want nil", err)
	}
	if _, err := warden.Send("player-1", 1, 100); err != nil {
		t.Fatalf("send of unblocked emote error = %v, want nil", err)
	}
	if _, err := warden.Send("player-1", 0, 100); !errors.Is(err, impl.ErrEmoteBlocked) {
		t.Fatalf("send of blocked emote error = %v, want ErrEmoteBlocked", err)
	}
	if err := warden.Block("", "emote-1"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank player block error = %v, want ErrInvalidRequest", err)
	}
	if err := warden.Block("player-1", ""); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank emote block error = %v, want ErrInvalidRequest", err)
	}
}

func TestSendBatchOrdersBySlot(t *testing.T) {
	warden := newWarden(4)
	mustBind(t, warden, "player-1", 0, "emote-1", "wave")
	mustBind(t, warden, "player-1", 2, "emote-2", "dance")
	results, err := warden.SendBatch("player-1", []int{2, 0}, 100)
	if err != nil {
		t.Fatalf("SendBatch error = %v, want nil", err)
	}
	if len(results) != 2 {
		t.Fatalf("results = %+v, want two", results)
	}
	if results[0].Slot != 0 || results[1].Slot != 2 {
		t.Fatalf("result slots = %d,%d, want 0,2", results[0].Slot, results[1].Slot)
	}
	if !results[0].Accepted || !results[1].Accepted {
		t.Fatalf("results = %+v, want both accepted", results)
	}
	if stats := warden.Stats(); stats.Sent != 2 {
		t.Fatalf("sent count = %d, want 2", stats.Sent)
	}
}

func TestSendBatchStopsAtCooldown(t *testing.T) {
	warden := newWarden(4)
	mustBind(t, warden, "player-1", 0, "emote-1", "wave")
	mustBind(t, warden, "player-1", 1, "emote-2", "wave")
	results, err := warden.SendBatch("player-1", []int{1, 0}, 100)
	if !errors.Is(err, impl.ErrCooldown) {
		t.Fatalf("SendBatch error = %v, want ErrCooldown", err)
	}
	if len(results) != 1 || results[0].Slot != 0 {
		t.Fatalf("partial results = %+v, want only slot 0", results)
	}
	if stats := warden.Stats(); stats.Sent != 1 || stats.Cooled != 1 {
		t.Fatalf("stats = %+v, want one send and one cooldown rejection", stats)
	}
}

func TestStaleConfigGenerationRejected(t *testing.T) {
	warden := newWarden(4)
	if warden.ConfigGeneration() != 0 {
		t.Fatalf("initial generation = %d, want 0", warden.ConfigGeneration())
	}
	if err := warden.SubmitConfig(0, wheelConfig(4, map[string]int64{"wave": 10})); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("generation 0 error = %v, want ErrStaleGeneration", err)
	}
	if err := warden.SubmitConfig(1, wheelConfig(4, map[string]int64{"wave": 10})); err != nil {
		t.Fatalf("generation 1 error = %v, want nil", err)
	}
	if warden.ConfigGeneration() != 1 {
		t.Fatalf("generation = %d, want 1", warden.ConfigGeneration())
	}
	if err := warden.SubmitConfig(1, wheelConfig(4, map[string]int64{"wave": 10})); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("repeated generation error = %v, want ErrStaleGeneration", err)
	}
	if err := warden.SubmitConfig(0, wheelConfig(4, map[string]int64{"wave": 10})); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("older generation error = %v, want ErrStaleGeneration", err)
	}
}

func TestConfigSubmitValidatesSlots(t *testing.T) {
	warden := newWarden(4)
	if err := warden.SubmitConfig(1, wheelConfig(0, map[string]int64{"wave": 10})); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero slots error = %v, want ErrInvalidRequest", err)
	}
	if err := warden.SubmitConfig(1, wheelConfig(4, map[string]int64{"wave": -1})); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative cooldown error = %v, want ErrInvalidRequest", err)
	}
	if err := warden.SubmitConfig(1, wheelConfig(13, map[string]int64{"wave": 10})); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("too many slots error = %v, want ErrInvalidRequest", err)
	}
	if err := warden.SubmitConfig(10, wheelConfig(2, map[string]int64{"wave": 7})); err != nil {
		t.Fatalf("valid config error = %v, want nil", err)
	}
	if warden.ConfigGeneration() != 10 {
		t.Fatalf("generation = %d, want 10", warden.ConfigGeneration())
	}
	if warden.Config().SlotCount != 2 {
		t.Fatalf("slot count = %d, want 2", warden.Config().SlotCount)
	}
	if warden.RetainedGenerations() < 1 {
		t.Fatalf("retained generations = %d, want at least 1", warden.RetainedGenerations())
	}
}

func TestSnapshotRestorePreservesBindingsAndCooldowns(t *testing.T) {
	warden := newWarden(4)
	mustBind(t, warden, "player-1", 0, "emote-1", "wave")
	mustBind(t, warden, "player-1", 1, "emote-2", "dance")
	if _, err := warden.Send("player-1", 0, 100); err != nil {
		t.Fatalf("Send error = %v, want nil", err)
	}
	if err := warden.Block("player-1", "emote-2"); err != nil {
		t.Fatalf("Block error = %v, want nil", err)
	}
	data, err := warden.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot error = %v, want nil", err)
	}
	restored := impl.NewEmoteWheelWarden(impl.WheelConfig{})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore error = %v, want nil", err)
	}
	binding, ok := restored.LookupSlot("player-1", 0)
	if !ok || binding.EmoteID != "emote-1" {
		t.Fatalf("restored slot 0 = %+v/%v, want emote-1", binding, ok)
	}
	if bindings := restored.Bindings("player-1"); len(bindings) != 2 {
		t.Fatalf("restored bindings = %+v, want two", bindings)
	}
	remaining, err := restored.CooldownRemaining("player-1", 0, 105)
	if err != nil || remaining != 5 {
		t.Fatalf("restored cooldown = %d/%v, want 5/nil", remaining, err)
	}
	if !restored.IsBlocked("player-1", "emote-2") {
		t.Fatal("restored block mark is missing")
	}
	if stats := restored.Stats(); stats.Sent != 1 {
		t.Fatalf("restored sent count = %d, want 1", stats.Sent)
	}
	if _, err := restored.Send("player-1", 0, 110); err != nil {
		t.Fatalf("send after restore error = %v, want nil", err)
	}
	if stats := restored.Stats(); stats.Sent != 2 {
		t.Fatalf("sent count after restore = %d, want 2", stats.Sent)
	}
}
