package task

import (
	"encoding/json"
	"errors"
	"math"
	"sort"
	"strings"
	"sync"
)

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

const (
	minSlotCount = 1
	maxSlotCount = 12

	// defaultRetainedGenerations is used when a config does not declare a
	// positive retention budget.
	defaultRetainedGenerations = 2

	snapshotFormatVersion = 1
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

// generationRecord keeps one committed layout generation for retention.
type generationRecord struct {
	generation int
	cfg        WheelConfig
}

// playerWheel holds all per-player wheel state. Every field is guarded by the
// warden mutex.
type playerWheel struct {
	// slots maps a slot index to its current binding.
	slots map[int]WheelBinding
	// emoteToSlot is the uniqueness index enforcing one emote per wheel.
	emoteToSlot map[string]int
	// blocked is the set of emote IDs blocked for this player.
	blocked map[string]struct{}
	// cooldowns maps a category to the frame of its last accepted send.
	cooldowns map[string]int64
	// lastFrame is the high-water mark of observed send frames.
	lastFrame int64
	hasFrame  bool
}

// EmoteWheelWarden owns per-player wheel bindings, blocked emotes and category
// cooldown clocks.
type EmoteWheelWarden struct {
	cfg        WheelConfig
	mu         sync.Mutex
	generation int
	players    map[string]*playerWheel
	retained   []generationRecord
	stats      WheelStats
}

// NewEmoteWheelWarden builds an empty warden with the given wheel layout.
func NewEmoteWheelWarden(cfg WheelConfig) *EmoteWheelWarden {
	baseline := cloneWheelConfig(cfg)
	return &EmoteWheelWarden{
		cfg:        cloneWheelConfig(cfg),
		generation: 0,
		players:    make(map[string]*playerWheel),
		retained: []generationRecord{
			{generation: 0, cfg: baseline},
		},
	}
}

// Config returns a copy of the active wheel layout.
func (w *EmoteWheelWarden) Config() WheelConfig {
	w.mu.Lock()
	defer w.mu.Unlock()
	return cloneWheelConfig(w.cfg)
}

// Bind places one emote in one slot. The emote leaves any slot it occupied
// before, and the target slot loses its previous emote. The uniqueness move
// and the target replacement are committed in a single locked step so the same
// emote can never occupy two slots observably.
func (w *EmoteWheelWarden) Bind(playerID string, slot int, emoteID, category string) error {
	if !nonBlank(playerID) || !nonBlank(emoteID) || !nonBlank(category) {
		return ErrInvalidRequest
	}

	w.mu.Lock()
	defer w.mu.Unlock()

	if slot < 0 || slot >= w.cfg.SlotCount {
		return ErrSlotRange
	}

	player := w.playerLocked(playerID)

	// Move the emote out of its previous slot when that slot differs from
	// the target. Dropping the old uniqueness index entry first keeps the
	// one-emote-one-slot invariant throughout the operation.
	if previousSlot, exists := player.emoteToSlot[emoteID]; exists && previousSlot != slot {
		delete(player.slots, previousSlot)
		delete(player.emoteToSlot, emoteID)
	}

	// Replace the emote currently occupying the target slot.
	if current, occupied := player.slots[slot]; occupied {
		if current.EmoteID != emoteID {
			delete(player.emoteToSlot, current.EmoteID)
		}
		delete(player.slots, slot)
	}

	binding := WheelBinding{
		PlayerID: playerID,
		Slot:     slot,
		EmoteID:  emoteID,
		Category: category,
	}
	player.slots[slot] = binding
	player.emoteToSlot[emoteID] = slot
	w.stats.Bound++
	return nil
}

// Unbind removes the binding of one slot.
func (w *EmoteWheelWarden) Unbind(playerID string, slot int) error {
	if !nonBlank(playerID) {
		return ErrInvalidRequest
	}

	w.mu.Lock()
	defer w.mu.Unlock()

	if slot < 0 || slot >= w.cfg.SlotCount {
		return ErrSlotRange
	}

	player := w.players[playerID]
	if player == nil {
		return ErrSlotEmpty
	}
	binding, occupied := player.slots[slot]
	if !occupied {
		return ErrSlotEmpty
	}

	delete(player.slots, slot)
	delete(player.emoteToSlot, binding.EmoteID)
	return nil
}

// LookupSlot returns the binding of one slot.
func (w *EmoteWheelWarden) LookupSlot(playerID string, slot int) (WheelBinding, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if slot < 0 || slot >= w.cfg.SlotCount {
		return WheelBinding{}, false
	}
	player := w.players[playerID]
	if player == nil {
		return WheelBinding{}, false
	}
	binding, ok := player.slots[slot]
	return binding, ok
}

// Bindings lists the player wheel bindings ordered by slot.
func (w *EmoteWheelWarden) Bindings(playerID string) []WheelBinding {
	w.mu.Lock()
	defer w.mu.Unlock()

	player := w.players[playerID]
	if player == nil || len(player.slots) == 0 {
		return nil
	}

	bindings := make([]WheelBinding, 0, len(player.slots))
	for slot := 0; slot < w.cfg.SlotCount; slot++ {
		if binding, ok := player.slots[slot]; ok {
			bindings = append(bindings, binding)
		}
	}
	return bindings
}

// Block marks one emote as blocked for one player. Blocking only affects
// sends and never releases the slot binding.
func (w *EmoteWheelWarden) Block(playerID, emoteID string) error {
	if !nonBlank(playerID) || !nonBlank(emoteID) {
		return ErrInvalidRequest
	}

	w.mu.Lock()
	defer w.mu.Unlock()

	player := w.playerLocked(playerID)
	player.blocked[emoteID] = struct{}{}
	return nil
}

// Unblock clears the blocked mark of one emote, restoring send eligibility.
func (w *EmoteWheelWarden) Unblock(playerID, emoteID string) error {
	if !nonBlank(playerID) || !nonBlank(emoteID) {
		return ErrInvalidRequest
	}

	w.mu.Lock()
	defer w.mu.Unlock()

	player := w.players[playerID]
	if player != nil {
		delete(player.blocked, emoteID)
	}
	return nil
}

// IsBlocked reports whether an emote is blocked for a player.
func (w *EmoteWheelWarden) IsBlocked(playerID, emoteID string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()

	player := w.players[playerID]
	if player == nil {
		return false
	}
	_, blocked := player.blocked[emoteID]
	return blocked
}

// Send attempts to send the emote bound to one slot at the given frame.
func (w *EmoteWheelWarden) Send(playerID string, slot int, frame int64) (EmoteSendResult, error) {
	if !nonBlank(playerID) {
		return EmoteSendResult{}, ErrInvalidRequest
	}
	if frame < 0 {
		return EmoteSendResult{}, ErrInvalidRequest
	}

	w.mu.Lock()
	defer w.mu.Unlock()

	return w.sendLocked(playerID, slot, frame)
}

// SendBatch attempts to send several slots of one player at the same frame,
// visiting the slots in ascending order and stopping at the first rejection.
func (w *EmoteWheelWarden) SendBatch(playerID string, slots []int, frame int64) ([]EmoteSendResult, error) {
	if !nonBlank(playerID) {
		return nil, ErrInvalidRequest
	}
	if frame < 0 {
		return nil, ErrInvalidRequest
	}

	ordered := append(make([]int, 0, len(slots)), slots...)
	sort.Ints(ordered)

	w.mu.Lock()
	defer w.mu.Unlock()

	results := make([]EmoteSendResult, 0, len(ordered))
	for _, slot := range ordered {
		result, err := w.sendLocked(playerID, slot, frame)
		if err != nil {
			return results, err
		}
		results = append(results, result)
	}
	return results, nil
}

// CooldownRemaining returns the frames left before the slot category can be
// sent again at the given frame.
func (w *EmoteWheelWarden) CooldownRemaining(playerID string, slot int, frame int64) (int64, error) {
	if !nonBlank(playerID) {
		return 0, ErrInvalidRequest
	}
	if frame < 0 {
		return 0, ErrInvalidRequest
	}

	w.mu.Lock()
	defer w.mu.Unlock()

	if slot < 0 || slot >= w.cfg.SlotCount {
		return 0, ErrSlotRange
	}
	player := w.players[playerID]
	if player == nil {
		return 0, ErrSlotEmpty
	}
	binding, ok := player.slots[slot]
	if !ok {
		return 0, ErrSlotEmpty
	}

	cooldownFrames := w.cfg.Cooldowns[binding.Category]
	lastFrame, cooling := player.cooldowns[binding.Category]
	if !cooling || cooldownFrames <= 0 {
		return 0, nil
	}
	return remainingCooldownFrames(lastFrame, cooldownFrames, frame), nil
}

// SubmitConfig replaces the whole wheel layout under a new generation. The
// generation code must be strictly greater than the active one and every
// validation rule must pass; on any failure the previous generation remains
// fully active.
func (w *EmoteWheelWarden) SubmitConfig(generation int, cfg WheelConfig) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	if generation <= w.generation {
		return ErrStaleGeneration
	}
	if err := validateWheelConfig(cfg); err != nil {
		return err
	}

	next := cloneWheelConfig(cfg)

	// A shrinking layout drops bindings outside the new slot range for every
	// player, along with their emote uniqueness index entries.
	for _, player := range w.players {
		for slot, binding := range player.slots {
			if slot >= next.SlotCount {
				delete(player.slots, slot)
				delete(player.emoteToSlot, binding.EmoteID)
			}
		}
	}

	w.cfg = next
	w.generation = generation
	w.stats.Generation = generation

	w.retained = append(w.retained, generationRecord{
		generation: generation,
		cfg:        cloneWheelConfig(next),
	})
	budget := retentionBudget(next.MaxGenerations)
	if len(w.retained) > budget {
		w.retained = w.retained[len(w.retained)-budget:]
	}
	return nil
}

// ConfigGeneration reports the active config generation.
func (w *EmoteWheelWarden) ConfigGeneration() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.generation
}

// RetainedGenerations reports how many config generations are retained,
// including the active generation.
func (w *EmoteWheelWarden) RetainedGenerations() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return len(w.retained)
}

// Snapshot exports the layout, generation code, retention history, bindings,
// blocked marks, category cooldown clocks and cumulative statistics.
func (w *EmoteWheelWarden) Snapshot() ([]byte, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	payload := snapshotPayload{
		Version:    snapshotFormatVersion,
		Generation: w.generation,
		Config:     cloneWheelConfig(w.cfg),
		Retained:   make([]snapshotGeneration, 0, len(w.retained)),
		Players:    make(map[string]snapshotPlayer, len(w.players)),
		Stats:      w.stats,
	}

	for _, record := range w.retained {
		payload.Retained = append(payload.Retained, snapshotGeneration{
			Generation: record.generation,
			Config:     cloneWheelConfig(record.cfg),
		})
	}

	for playerID, player := range w.players {
		snap := snapshotPlayer{
			Slots:       make(map[int]WheelBinding, len(player.slots)),
			EmoteToSlot: make(map[string]int, len(player.emoteToSlot)),
			Blocked:     make([]string, 0, len(player.blocked)),
			Cooldowns:   make(map[string]int64, len(player.cooldowns)),
			LastFrame:   player.lastFrame,
			HasFrame:    player.hasFrame,
		}
		for slot, binding := range player.slots {
			snap.Slots[slot] = binding
		}
		for emoteID, slot := range player.emoteToSlot {
			snap.EmoteToSlot[emoteID] = slot
		}
		for emoteID := range player.blocked {
			snap.Blocked = append(snap.Blocked, emoteID)
		}
		for category, frame := range player.cooldowns {
			snap.Cooldowns[category] = frame
		}
		payload.Players[playerID] = snap
	}

	data, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the whole warden state from a snapshot produced by
// Snapshot. Empty or unrecognizable payloads return ErrBadSnapshot and leave
// the existing warden content unchanged.
func (w *EmoteWheelWarden) Restore(data []byte) error {
	if len(strings.TrimSpace(string(data))) == 0 {
		return ErrBadSnapshot
	}

	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrBadSnapshot
	}
	if payload.Version != snapshotFormatVersion {
		return ErrBadSnapshot
	}
	if payload.Config.SlotCount < minSlotCount || payload.Config.SlotCount > maxSlotCount {
		return ErrBadSnapshot
	}
	for _, frames := range payload.Config.Cooldowns {
		if frames < 0 {
			return ErrBadSnapshot
		}
	}
	for playerID, snap := range payload.Players {
		for slot, binding := range snap.Slots {
			if slot < 0 || slot >= payload.Config.SlotCount {
				return ErrBadSnapshot
			}
			if binding.PlayerID != "" && binding.PlayerID != playerID {
				return ErrBadSnapshot
			}
			if !nonBlank(binding.EmoteID) || !nonBlank(binding.Category) {
				return ErrBadSnapshot
			}
		}
	}

	w.mu.Lock()
	defer w.mu.Unlock()

	w.cfg = cloneWheelConfig(payload.Config)
	w.generation = payload.Generation
	w.stats = payload.Stats

	w.retained = make([]generationRecord, 0, len(payload.Retained)+1)
	if len(payload.Retained) == 0 {
		w.retained = append(w.retained, generationRecord{
			generation: w.generation,
			cfg:        cloneWheelConfig(w.cfg),
		})
	} else {
		for _, record := range payload.Retained {
			w.retained = append(w.retained, generationRecord{
				generation: record.Generation,
				cfg:        cloneWheelConfig(record.Config),
			})
		}
	}

	w.players = make(map[string]*playerWheel, len(payload.Players))
	for playerID, snap := range payload.Players {
		player := &playerWheel{
			slots:       make(map[int]WheelBinding, len(snap.Slots)),
			emoteToSlot: make(map[string]int, len(snap.EmoteToSlot)),
			blocked:     make(map[string]struct{}, len(snap.Blocked)),
			cooldowns:   make(map[string]int64, len(snap.Cooldowns)),
			lastFrame:   snap.LastFrame,
			hasFrame:    snap.HasFrame,
		}
		for slot, binding := range snap.Slots {
			player.slots[slot] = binding
			if binding.EmoteID != "" {
				player.emoteToSlot[binding.EmoteID] = slot
			}
		}
		for _, emoteID := range snap.Blocked {
			player.blocked[emoteID] = struct{}{}
		}
		for category, frame := range snap.Cooldowns {
			player.cooldowns[category] = frame
		}
		w.players[playerID] = player
	}
	return nil
}

// Stats reports cumulative send, cooldown and block counters.
func (w *EmoteWheelWarden) Stats() WheelStats {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.stats
}

// snapshotPayload is the on-disk/byte representation of the warden state.
type snapshotPayload struct {
	Version    int                       `json:"version"`
	Generation int                       `json:"generation"`
	Config     WheelConfig               `json:"config"`
	Retained   []snapshotGeneration      `json:"retained,omitempty"`
	Players    map[string]snapshotPlayer `json:"players"`
	Stats      WheelStats                `json:"stats"`
}

type snapshotGeneration struct {
	Generation int         `json:"generation"`
	Config     WheelConfig `json:"config"`
}

type snapshotPlayer struct {
	Slots       map[int]WheelBinding `json:"slots"`
	EmoteToSlot map[string]int       `json:"emoteToSlot,omitempty"`
	Blocked     []string             `json:"blocked,omitempty"`
	Cooldowns   map[string]int64     `json:"cooldowns,omitempty"`
	LastFrame   int64                `json:"lastFrame,omitempty"`
	HasFrame    bool                 `json:"hasFrame,omitempty"`
}

func nonBlank(value string) bool {
	return strings.TrimSpace(value) != ""
}

func cloneWheelConfig(cfg WheelConfig) WheelConfig {
	cloned := WheelConfig{
		SlotCount:      cfg.SlotCount,
		MaxGenerations: cfg.MaxGenerations,
		Cooldowns:      make(map[string]int64, len(cfg.Cooldowns)),
	}
	for category, frames := range cfg.Cooldowns {
		cloned.Cooldowns[category] = frames
	}
	return cloned
}

func validateWheelConfig(cfg WheelConfig) error {
	if cfg.SlotCount < minSlotCount || cfg.SlotCount > maxSlotCount {
		return ErrInvalidRequest
	}
	for _, frames := range cfg.Cooldowns {
		if frames < 0 {
			return ErrInvalidRequest
		}
	}
	return nil
}

func retentionBudget(maxGenerations int) int {
	if maxGenerations <= 0 {
		return defaultRetainedGenerations
	}
	return maxGenerations
}

// playerLocked returns the per-player state, creating it on first use. The
// caller must hold w.mu.
func (w *EmoteWheelWarden) playerLocked(playerID string) *playerWheel {
	player := w.players[playerID]
	if player == nil {
		player = &playerWheel{
			slots:       make(map[int]WheelBinding),
			emoteToSlot: make(map[string]int),
			blocked:     make(map[string]struct{}),
			cooldowns:   make(map[string]int64),
		}
		w.players[playerID] = player
	}
	return player
}

// sendLocked runs one send attempt. The caller must hold w.mu and have already
// validated the request shape (non-blank player and non-negative frame).
func (w *EmoteWheelWarden) sendLocked(playerID string, slot int, frame int64) (EmoteSendResult, error) {
	if slot < 0 || slot >= w.cfg.SlotCount {
		return EmoteSendResult{}, ErrSlotRange
	}

	player := w.playerLocked(playerID)
	binding, occupied := player.slots[slot]
	if !occupied {
		return EmoteSendResult{}, ErrSlotEmpty
	}

	if player.hasFrame && frame < player.lastFrame {
		return EmoteSendResult{}, ErrFrameOrder
	}
	// Advance the frame high-water mark for every non-backwards attempt; a
	// rejected send still observes the caller's clock.
	player.lastFrame = frame
	player.hasFrame = true

	if _, blocked := player.blocked[binding.EmoteID]; blocked {
		w.stats.Blocked++
		return EmoteSendResult{}, ErrEmoteBlocked
	}

	cooldownFrames := w.cfg.Cooldowns[binding.Category]
	lastFrame, cooling := player.cooldowns[binding.Category]
	if cooling && cooldownFrames > 0 &&
		remainingCooldownFrames(lastFrame, cooldownFrames, frame) > 0 {
		w.stats.Cooled++
		return EmoteSendResult{}, ErrCooldown
	}

	// Only an accepted send arms (or refreshes) the category cooldown clock;
	// rejected attempts never extend it.
	player.cooldowns[binding.Category] = frame
	w.stats.Sent++
	return EmoteSendResult{
		PlayerID: playerID,
		Slot:     slot,
		EmoteID:  binding.EmoteID,
		Category: binding.Category,
		Frame:    frame,
		Accepted: true,
	}, nil
}

// cooldownExpiry returns the frame at which the category becomes sendable
// again, saturating at math.MaxInt64 to avoid overflow.
func cooldownExpiry(lastFrame, cooldownFrames int64) int64 {
	if cooldownFrames <= 0 {
		return lastFrame
	}
	if lastFrame > math.MaxInt64-cooldownFrames {
		return math.MaxInt64
	}
	return lastFrame + cooldownFrames
}

func remainingCooldownFrames(lastFrame, cooldownFrames, frame int64) int64 {
	expiry := cooldownExpiry(lastFrame, cooldownFrames)
	if frame >= expiry {
		return 0
	}
	return expiry - frame
}
