package task

import (
	"errors"
	"sync"
)

// errNotImplemented marks behaviour that still has to be supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported while binding, sending and committing wheel configs.
var (
	ErrInvalidRequest  = errors.New("invalid request")
	ErrSlotRange       = errors.New("slot out of range")
	ErrSlotEmpty       = errors.New("slot has no emote")
	ErrEmoteBlocked    = errors.New("emote is blocked")
	ErrCooldown        = errors.New("emote category is cooling down")
	ErrFrameOrder      = errors.New("frame number went backwards")
	ErrStaleGeneration = errors.New("config generation is stale")
	ErrBadSnapshot     = errors.New("malformed wheel snapshot")
)

// WheelConfig is one generation of the emote wheel layout. Cooldowns maps a
// category name to the number of frames that category stays on cooldown after
// an accepted send.
type WheelConfig struct {
	SlotCount      int
	Cooldowns      map[string]int64
	MaxGenerations int
}

// WheelBinding is one emote placed in one wheel slot of one player.
type WheelBinding struct {
	PlayerID string
	Slot     int
	EmoteID  string
	Category string
}

// EmoteSendResult describes one accepted or rejected send attempt.
type EmoteSendResult struct {
	PlayerID string
	Slot     int
	EmoteID  string
	Category string
	Frame    int64
	Accepted bool
}

// WheelStats reports cumulative wheel activity.
type WheelStats struct {
	Bound      int
	Sent       int
	Cooled     int
	Blocked    int
	Generation int
}

// EmoteWheelWarden owns per-player wheel bindings, blocked emotes and category
// cooldown clocks.
type EmoteWheelWarden struct {
	cfg WheelConfig
	mu  sync.Mutex
}

// NewEmoteWheelWarden builds an empty warden with the given wheel layout.
func NewEmoteWheelWarden(cfg WheelConfig) *EmoteWheelWarden {
	return &EmoteWheelWarden{cfg: cfg}
}

// Config returns a copy of the active wheel layout.
func (w *EmoteWheelWarden) Config() WheelConfig {
	w.mu.Lock()
	defer w.mu.Unlock()
	out := WheelConfig{SlotCount: w.cfg.SlotCount, Cooldowns: map[string]int64{}, MaxGenerations: w.cfg.MaxGenerations}
	for category, frames := range w.cfg.Cooldowns {
		out.Cooldowns[category] = frames
	}
	return out
}

// Bind places one emote in one slot. The emote leaves any slot it occupied
// before, and the target slot loses its previous emote.
func (w *EmoteWheelWarden) Bind(playerID string, slot int, emoteID, category string) error {
	return errNotImplemented
}

// Unbind removes the binding of one slot.
func (w *EmoteWheelWarden) Unbind(playerID string, slot int) error {
	return errNotImplemented
}

// LookupSlot returns the binding of one slot.
func (w *EmoteWheelWarden) LookupSlot(playerID string, slot int) (WheelBinding, bool) {
	return WheelBinding{}, false
}

// Bindings lists the player wheel bindings ordered by slot.
func (w *EmoteWheelWarden) Bindings(playerID string) []WheelBinding {
	return nil
}

// Block marks one emote as blocked for one player. Blocking keeps the slot
// binding untouched.
func (w *EmoteWheelWarden) Block(playerID, emoteID string) error {
	return errNotImplemented
}

// Unblock clears the blocked mark of one emote.
func (w *EmoteWheelWarden) Unblock(playerID, emoteID string) error {
	return errNotImplemented
}

// IsBlocked reports whether an emote is blocked for a player.
func (w *EmoteWheelWarden) IsBlocked(playerID, emoteID string) bool {
	return false
}

// Send attempts to send the emote bound to one slot at the given frame.
func (w *EmoteWheelWarden) Send(playerID string, slot int, frame int64) (EmoteSendResult, error) {
	return EmoteSendResult{}, errNotImplemented
}

// SendBatch attempts to send several slots of one player at the same frame,
// visiting the slots in ascending order and stopping at the first rejection.
func (w *EmoteWheelWarden) SendBatch(playerID string, slots []int, frame int64) ([]EmoteSendResult, error) {
	return nil, errNotImplemented
}

// CooldownRemaining returns the frames left before the slot category can be
// sent again.
func (w *EmoteWheelWarden) CooldownRemaining(playerID string, slot int, frame int64) (int64, error) {
	return 0, errNotImplemented
}

// SubmitConfig replaces the whole wheel layout under a new generation.
func (w *EmoteWheelWarden) SubmitConfig(generation int, cfg WheelConfig) error {
	return errNotImplemented
}

// ConfigGeneration reports the active config generation.
func (w *EmoteWheelWarden) ConfigGeneration() int {
	return 0
}

// RetainedGenerations reports how many config generations are retained.
func (w *EmoteWheelWarden) RetainedGenerations() int {
	return 0
}

// Snapshot exports the layout, bindings, blocked emotes and cooldown clocks.
func (w *EmoteWheelWarden) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole warden state from a snapshot produced by
// Snapshot.
func (w *EmoteWheelWarden) Restore(data []byte) error {
	return errNotImplemented
}

// Stats reports cumulative send, cooldown and block counters.
func (w *EmoteWheelWarden) Stats() WheelStats {
	return WheelStats{}
}
