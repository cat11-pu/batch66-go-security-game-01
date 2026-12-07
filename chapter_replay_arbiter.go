package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while opening, mutating and settling replay contexts.
var (
	ErrInvalidRequest = errors.New("invalid request")
	ErrNoReplay       = errors.New("chapter replay context not active")
	ErrCarryBudget    = errors.New("carry back budget exceeded")
	ErrBadSnapshot    = errors.New("malformed chapter replay snapshot")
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

// ChapterReplayArbiter owns the read-only mainline and the independent replay
// contexts of the active chapters.
type ChapterReplayArbiter struct {
	cfg      ReplayConfig
	mainline MainlineState
	mu       sync.Mutex
}

// NewChapterReplayArbiter builds an arbiter over the given mainline state.
func NewChapterReplayArbiter(cfg ReplayConfig, mainline MainlineState) *ChapterReplayArbiter {
	return &ChapterReplayArbiter{cfg: cfg, mainline: mainline}
}

// Config returns the limits the arbiter was built with.
func (a *ChapterReplayArbiter) Config() ReplayConfig {
	return a.cfg
}

// StartReplay creates the replay context of one chapter from its checkpoint.
// Starting the same chapter again returns the existing context.
func (a *ChapterReplayArbiter) StartReplay(chapterID string, checkpoint ReplayCheckpoint) (ReplayView, error) {
	return ReplayView{}, errNotImplemented
}

// ApplyRank adds rank progress to one replay context only.
func (a *ChapterReplayArbiter) ApplyRank(chapterID string, delta int) error {
	return errNotImplemented
}

// ApplyCurrency adds currency to one replay context only.
func (a *ChapterReplayArbiter) ApplyCurrency(chapterID string, delta int) error {
	return errNotImplemented
}

// ApplyQuest marks one quest as completed inside one replay context.
func (a *ChapterReplayArbiter) ApplyQuest(chapterID, questID string) error {
	return errNotImplemented
}

// MarkCarryBack marks one collectible as allowed to return to the mainline.
func (a *ChapterReplayArbiter) MarkCarryBack(chapterID, itemID string, count int) error {
	return errNotImplemented
}

// SettleReplay merges the carry back list into the mainline and removes the
// context.
func (a *ChapterReplayArbiter) SettleReplay(chapterID string) (Settlement, error) {
	return Settlement{}, errNotImplemented
}

// AbandonReplay drops one context without any merge.
func (a *ChapterReplayArbiter) AbandonReplay(chapterID string) error {
	return errNotImplemented
}

// Tick ages every context and expires the ones beyond the retention bound. It
// returns the number of expired contexts.
func (a *ChapterReplayArbiter) Tick(frames int) int {
	return 0
}

// MainlineState returns a copy of the mainline state.
func (a *ChapterReplayArbiter) MainlineState() MainlineState {
	return MainlineState{}
}

// ContextOf returns the view of one active replay context.
func (a *ChapterReplayArbiter) ContextOf(chapterID string) (ReplayView, bool) {
	return ReplayView{}, false
}

// Stats reports context, settlement and merge counters.
func (a *ChapterReplayArbiter) Stats() ReplayStats {
	return ReplayStats{}
}

// Snapshot exports the mainline and every active replay context.
func (a *ChapterReplayArbiter) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole arbiter state from a snapshot.
func (a *ChapterReplayArbiter) Restore(data []byte) error {
	return errNotImplemented
}
