package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"strings"
	"sync"
)

// Errors reported while opening, mutating and settling replay contexts.
var (
	ErrInvalidRequest = errors.New("invalid request")
	ErrNoReplay       = errors.New("chapter replay context not active")
	ErrCarryBudget    = errors.New("carry back budget exceeded")
	ErrBadSnapshot    = errors.New("malformed chapter replay snapshot")
)

const (
	chapterReplaySnapshotMagic   = "gsb/batch66-go-game-dev-19/chapter-replay-arbiter"
	chapterReplaySnapshotVersion = 1
)

// ReplayConfig carries the distinct carry back item bound, the per item merge
// bound and the context retention bound in frames.
type ReplayConfig struct {
	MaxCarryItems   int
	MaxCarryPerItem int
	RetentionFrames int
}

// Collection is one collectible entry of the mainline.
type Collection struct {
	ItemID string
	Count  int
}

// MainlineState is the read-only mainline during a replay.
type MainlineState struct {
	Rank        int
	Currency    int
	Quests      []string
	Collections []Collection
}

// ReplayCheckpoint is the chapter checkpoint a replay context loads from.
type ReplayCheckpoint struct {
	Rank     int
	Currency int
	Quests   []string
}

// CarryItem is one collectible marked as allowed to return to the mainline.
type CarryItem struct {
	ItemID string
	Count  int
}

// ReplayView is the externally visible state of one chapter replay context.
type ReplayView struct {
	ChapterID string
	Rank      int
	Currency  int
	Quests    []string
	Carried   []CarryItem
	Frames    int
}

// Settlement reports what one replay merged into the mainline.
type Settlement struct {
	ChapterID string
	Merged    []Collection
	Dropped   int
}

// ReplayStats reports context and settlement counters.
type ReplayStats struct {
	ActiveContexts int
	Expired        int
	Settled        int
	Abandoned      int
	CarriedItems   int
	MergedItems    int
}

type replayContext struct {
	chapterID  string
	checkpoint ReplayCheckpoint
	rank       int
	currency   int
	quests     []string
	carried    []CarryItem
	carrySeen  map[string]struct{}
	frames     int
}

type replayCounters struct {
	Expired     int
	Settled     int
	Abandoned   int
	MergedItems int
}

type chapterReplaySnapshot struct {
	Magic    string                     `json:"magic"`
	Version  int                        `json:"version"`
	Config   ReplayConfig               `json:"config"`
	Mainline MainlineState              `json:"mainline"`
	Contexts []chapterReplayContextSnap `json:"contexts"`
	Counters replayCounters             `json:"counters"`
}

type chapterReplayContextSnap struct {
	ChapterID  string           `json:"chapter_id"`
	Checkpoint ReplayCheckpoint `json:"checkpoint"`
	Rank       int              `json:"rank"`
	Currency   int              `json:"currency"`
	Quests     []string         `json:"quests"`
	Carried    []CarryItem      `json:"carried"`
	Frames     int              `json:"frames"`
}

// ChapterReplayArbiter owns the read-only mainline and the independent replay
// contexts of the active chapters.
type ChapterReplayArbiter struct {
	cfg      ReplayConfig
	mainline MainlineState
	contexts map[string]*replayContext
	counters replayCounters
	mu       sync.Mutex
}

// NewChapterReplayArbiter builds an arbiter over the given mainline state.
func NewChapterReplayArbiter(cfg ReplayConfig, mainline MainlineState) *ChapterReplayArbiter {
	return &ChapterReplayArbiter{
		cfg:      cfg,
		mainline: cloneMainline(mainline),
		contexts: make(map[string]*replayContext),
	}
}

// Config returns the limits the arbiter was built with.
func (a *ChapterReplayArbiter) Config() ReplayConfig {
	return a.cfg
}

// StartReplay creates the replay context of one chapter from its checkpoint.
// Starting the same chapter again returns the existing context.
func (a *ChapterReplayArbiter) StartReplay(chapterID string, checkpoint ReplayCheckpoint) (ReplayView, error) {
	if !hasNonBlankIdentifier(chapterID) || checkpoint.Rank < 0 || checkpoint.Currency < 0 {
		return ReplayView{}, ErrInvalidRequest
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	if existing, ok := a.contexts[chapterID]; ok {
		return existing.view(), nil
	}

	context := &replayContext{
		chapterID: chapterID,
		checkpoint: ReplayCheckpoint{
			Rank:     checkpoint.Rank,
			Currency: checkpoint.Currency,
			Quests:   cloneStrings(checkpoint.Quests),
		},
		rank:      checkpoint.Rank,
		currency:  checkpoint.Currency,
		quests:    cloneStrings(checkpoint.Quests),
		carried:   make([]CarryItem, 0),
		carrySeen: make(map[string]struct{}),
	}
	a.contexts[chapterID] = context
	return context.view(), nil
}

// ApplyRank adds rank progress to one replay context only.
func (a *ChapterReplayArbiter) ApplyRank(chapterID string, delta int) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	context, ok := a.contexts[chapterID]
	if !ok {
		return ErrNoReplay
	}

	nextRank := context.rank + delta
	if nextRank < 0 {
		return ErrInvalidRequest
	}
	context.rank = nextRank
	return nil
}

// ApplyCurrency adds currency to one replay context only.
func (a *ChapterReplayArbiter) ApplyCurrency(chapterID string, delta int) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	context, ok := a.contexts[chapterID]
	if !ok {
		return ErrNoReplay
	}

	nextCurrency := context.currency + delta
	if nextCurrency < 0 {
		return ErrInvalidRequest
	}
	context.currency = nextCurrency
	return nil
}

// ApplyQuest marks one quest as completed inside one replay context.
func (a *ChapterReplayArbiter) ApplyQuest(chapterID, questID string) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	context, ok := a.contexts[chapterID]
	if !ok {
		return ErrNoReplay
	}
	if !hasNonBlankIdentifier(questID) {
		return ErrInvalidRequest
	}

	for _, completedQuest := range context.quests {
		if completedQuest == questID {
			return nil
		}
	}
	context.quests = append(context.quests, questID)
	return nil
}

// MarkCarryBack marks one collectible as allowed to return to the mainline.
func (a *ChapterReplayArbiter) MarkCarryBack(chapterID, itemID string, count int) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	context, ok := a.contexts[chapterID]
	if !ok {
		return ErrNoReplay
	}
	if !hasNonBlankIdentifier(itemID) || count <= 0 {
		return ErrInvalidRequest
	}

	if _, alreadyMarked := context.carrySeen[itemID]; alreadyMarked {
		return nil
	}
	if len(context.carried) >= a.cfg.MaxCarryItems {
		return ErrCarryBudget
	}

	context.carrySeen[itemID] = struct{}{}
	context.carried = append(context.carried, CarryItem{ItemID: itemID, Count: count})
	return nil
}

// SettleReplay merges the carry back list into the mainline and removes the
// context.
func (a *ChapterReplayArbiter) SettleReplay(chapterID string) (Settlement, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	context, ok := a.contexts[chapterID]
	if !ok {
		return Settlement{}, ErrNoReplay
	}

	settlement := Settlement{
		ChapterID: chapterID,
		Merged:    make([]Collection, 0, len(context.carried)),
	}

	for _, carriedItem := range context.carried {
		mergedCount := capCarryCount(carriedItem.Count, a.cfg.MaxCarryPerItem)
		settlement.Merged = append(settlement.Merged, Collection{
			ItemID: carriedItem.ItemID,
			Count:  mergedCount,
		})
		settlement.Dropped += carriedItem.Count - mergedCount
		mergeCollection(&a.mainline.Collections, carriedItem.ItemID, mergedCount)
		a.counters.MergedItems += mergedCount
	}

	delete(a.contexts, chapterID)
	a.counters.Settled++
	return settlement, nil
}

// AbandonReplay drops one context without any merge.
func (a *ChapterReplayArbiter) AbandonReplay(chapterID string) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if _, ok := a.contexts[chapterID]; !ok {
		return ErrNoReplay
	}
	delete(a.contexts, chapterID)
	a.counters.Abandoned++
	return nil
}

// Tick ages every context and expires the ones beyond the retention bound. It
// returns the number of expired contexts.
func (a *ChapterReplayArbiter) Tick(frames int) int {
	a.mu.Lock()
	defer a.mu.Unlock()

	expiredCount := 0
	for chapterID, context := range a.contexts {
		context.frames += frames
		if context.frames > a.cfg.RetentionFrames {
			delete(a.contexts, chapterID)
			expiredCount++
			a.counters.Expired++
		}
	}
	return expiredCount
}

// MainlineState returns a copy of the mainline state.
func (a *ChapterReplayArbiter) MainlineState() MainlineState {
	a.mu.Lock()
	defer a.mu.Unlock()
	return cloneMainline(a.mainline)
}

// ContextOf returns the view of one active replay context.
func (a *ChapterReplayArbiter) ContextOf(chapterID string) (ReplayView, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	context, ok := a.contexts[chapterID]
	if !ok {
		return ReplayView{}, false
	}
	return context.view(), true
}

// Stats reports context, settlement and merge counters.
func (a *ChapterReplayArbiter) Stats() ReplayStats {
	a.mu.Lock()
	defer a.mu.Unlock()

	stats := ReplayStats{
		ActiveContexts: len(a.contexts),
		Expired:        a.counters.Expired,
		Settled:        a.counters.Settled,
		Abandoned:      a.counters.Abandoned,
		MergedItems:    a.counters.MergedItems,
	}
	for _, context := range a.contexts {
		stats.CarriedItems += len(context.carried)
	}
	return stats
}

// Snapshot exports the mainline and every active replay context.
func (a *ChapterReplayArbiter) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	chapterIDs := make([]string, 0, len(a.contexts))
	for chapterID := range a.contexts {
		chapterIDs = append(chapterIDs, chapterID)
	}
	sort.Strings(chapterIDs)

	contexts := make([]chapterReplayContextSnap, 0, len(chapterIDs))
	for _, chapterID := range chapterIDs {
		context := a.contexts[chapterID]
		contexts = append(contexts, chapterReplayContextSnap{
			ChapterID:  context.chapterID,
			Checkpoint: context.checkpoint,
			Rank:       context.rank,
			Currency:   context.currency,
			Quests:     cloneStrings(context.quests),
			Carried:    cloneCarryItems(context.carried),
			Frames:     context.frames,
		})
	}

	snapshot := chapterReplaySnapshot{
		Magic:    chapterReplaySnapshotMagic,
		Version:  chapterReplaySnapshotVersion,
		Config:   a.cfg,
		Mainline: cloneMainline(a.mainline),
		Contexts: contexts,
		Counters: a.counters,
	}
	return json.Marshal(snapshot)
}

// Restore replaces the whole arbiter state from a snapshot.
func (a *ChapterReplayArbiter) Restore(data []byte) error {
	snapshot, err := decodeChapterReplaySnapshot(data)
	if err != nil {
		return err
	}
	restored, err := buildRestoredReplayState(snapshot)
	if err != nil {
		return ErrBadSnapshot
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	a.mainline = restored.mainline
	a.contexts = restored.contexts
	a.counters = restored.counters
	return nil
}

func (context *replayContext) view() ReplayView {
	return ReplayView{
		ChapterID: context.chapterID,
		Rank:      context.rank,
		Currency:  context.currency,
		Quests:    cloneStrings(context.quests),
		Carried:   cloneCarryItems(context.carried),
		Frames:    context.frames,
	}
}

func decodeChapterReplaySnapshot(data []byte) (*chapterReplaySnapshot, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, ErrBadSnapshot
	}

	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()

	var snapshot chapterReplaySnapshot
	if err := decoder.Decode(&snapshot); err != nil {
		return nil, ErrBadSnapshot
	}

	var trailing json.RawMessage
	if err := decoder.Decode(&trailing); err != io.EOF {
		return nil, ErrBadSnapshot
	}

	if snapshot.Magic != chapterReplaySnapshotMagic ||
		snapshot.Version != chapterReplaySnapshotVersion ||
		snapshot.Contexts == nil {
		return nil, ErrBadSnapshot
	}
	return &snapshot, nil
}

type restoredReplayState struct {
	mainline MainlineState
	contexts map[string]*replayContext
	counters replayCounters
}

func buildRestoredReplayState(snapshot *chapterReplaySnapshot) (*restoredReplayState, error) {
	contexts := make(map[string]*replayContext, len(snapshot.Contexts))
	for _, snapshotContext := range snapshot.Contexts {
		chapterID := snapshotContext.ChapterID
		if !hasNonBlankIdentifier(chapterID) {
			return nil, ErrBadSnapshot
		}
		if _, exists := contexts[chapterID]; exists {
			return nil, ErrBadSnapshot
		}
		if snapshotContext.Checkpoint.Rank < 0 ||
			snapshotContext.Checkpoint.Currency < 0 ||
			snapshotContext.Rank < 0 ||
			snapshotContext.Currency < 0 ||
			snapshotContext.Frames < 0 {
			return nil, ErrBadSnapshot
		}

		carried := make([]CarryItem, 0, len(snapshotContext.Carried))
		carrySeen := make(map[string]struct{}, len(snapshotContext.Carried))
		for _, item := range snapshotContext.Carried {
			if !hasNonBlankIdentifier(item.ItemID) || item.Count <= 0 {
				return nil, ErrBadSnapshot
			}
			if _, duplicate := carrySeen[item.ItemID]; duplicate {
				return nil, ErrBadSnapshot
			}
			carrySeen[item.ItemID] = struct{}{}
			carried = append(carried, CarryItem{ItemID: item.ItemID, Count: item.Count})
		}

		contexts[chapterID] = &replayContext{
			chapterID: chapterID,
			checkpoint: ReplayCheckpoint{
				Rank:     snapshotContext.Checkpoint.Rank,
				Currency: snapshotContext.Checkpoint.Currency,
				Quests:   cloneStrings(snapshotContext.Checkpoint.Quests),
			},
			rank:      snapshotContext.Rank,
			currency:  snapshotContext.Currency,
			quests:    cloneStrings(snapshotContext.Quests),
			carried:   carried,
			carrySeen: carrySeen,
			frames:    snapshotContext.Frames,
		}
	}

	counters := snapshot.Counters
	if counters.Expired < 0 || counters.Settled < 0 || counters.Abandoned < 0 || counters.MergedItems < 0 {
		return nil, ErrBadSnapshot
	}

	return &restoredReplayState{
		mainline: cloneMainline(snapshot.Mainline),
		contexts: contexts,
		counters: counters,
	}, nil
}

func mergeCollection(collections *[]Collection, itemID string, count int) {
	for index := range *collections {
		if (*collections)[index].ItemID == itemID {
			(*collections)[index].Count += count
			return
		}
	}
	*collections = append(*collections, Collection{ItemID: itemID, Count: count})
}

func capCarryCount(count, limit int) int {
	if limit < 0 {
		limit = 0
	}
	if count > limit {
		return limit
	}
	return count
}

func hasNonBlankIdentifier(value string) bool {
	return strings.TrimSpace(value) != ""
}

func cloneMainline(state MainlineState) MainlineState {
	return MainlineState{
		Rank:        state.Rank,
		Currency:    state.Currency,
		Quests:      cloneStrings(state.Quests),
		Collections: cloneCollections(state.Collections),
	}
}

func cloneStrings(values []string) []string {
	if values == nil {
		return nil
	}
	return append([]string(nil), values...)
}

func cloneCollections(values []Collection) []Collection {
	if values == nil {
		return nil
	}
	return append([]Collection(nil), values...)
}

func cloneCarryItems(values []CarryItem) []CarryItem {
	if values == nil {
		return nil
	}
	return append([]CarryItem(nil), values...)
}
