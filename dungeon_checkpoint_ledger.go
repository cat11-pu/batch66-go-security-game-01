package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while staging, committing and rolling back dungeon progress
// segments.
var (
	ErrInvalidConfig    = errors.New("invalid checkpoint ledger config")
	ErrInvalidRequest   = errors.New("invalid checkpoint ledger request")
	ErrOutOfOrder       = errors.New("segment out of order")
	ErrEpochStale       = errors.New("segment token epoch is stale")
	ErrSegmentNotStaged = errors.New("segment not staged")
	ErrAlreadySettled   = errors.New("segment already settled")
	ErrItemConflict     = errors.New("segment item conflicts with the settled prefix")
	ErrItemBudget       = errors.New("segment item budget exceeded")
	ErrNotRunning       = errors.New("dungeon run is not running")
	ErrNoRollback       = errors.New("no rollback to re-enter")
	ErrCheckpointAhead  = errors.New("checkpoint is ahead of the settled prefix")
	ErrBadSnapshot      = errors.New("malformed checkpoint ledger snapshot")
)

// LedgerConfig carries the item budget of one segment.
type LedgerConfig struct {
	MaxItemsPerSegment int
}

// SegmentToken is the write credential issued for one segment number in one
// ledger epoch.
type SegmentToken struct {
	Epoch     int
	SegmentNo int
}

// SegmentDraft is one whole segment waiting to be committed.
type SegmentDraft struct {
	Token      SegmentToken
	ScoreDelta int
	Items      []string
	Flags      []string
}

// SegmentStatus is the ledger stage of one segment.
type SegmentStatus int

const (
	// SegmentStaged means the segment is staged but not committed.
	SegmentStaged SegmentStatus = iota + 1
	// SegmentCommitted means the segment was committed in the current epoch.
	SegmentCommitted
	// SegmentSettled means the segment survived a rollback as part of the
	// settled prefix.
	SegmentSettled
)

// SegmentRecord is one accepted segment of dungeon progress.
type SegmentRecord struct {
	SegmentNo  int
	Epoch      int
	ScoreDelta int
	Items      []string
	Flags      []string
	Status     SegmentStatus
}

// Aggregate is the progress replayed from the settled prefix.
type Aggregate struct {
	Score int
	Items []string
	Flags []string
}

// CommitResult is the immutable result of committing one segment.
type CommitResult struct {
	SegmentNo int
	Epoch     int
	Aggregate Aggregate
	Replayed  bool
}

// LedgerStats reports checkpoint ledger activity.
type LedgerStats struct {
	Committed  int
	Replayed   int
	RolledBack int
	Rejected   int
	Staged     int
	Voided     int
}

// DungeonCheckpointLedger owns the segmented progress ledger, the settled
// prefix and the rollback epoch.
type DungeonCheckpointLedger struct {
	cfg LedgerConfig
	mu  sync.Mutex
}

// NewDungeonCheckpointLedger builds an empty ledger with the given budget.
func NewDungeonCheckpointLedger(cfg LedgerConfig) *DungeonCheckpointLedger {
	return &DungeonCheckpointLedger{cfg: cfg}
}

// Config returns the budget the ledger was built with.
func (l *DungeonCheckpointLedger) Config() LedgerConfig {
	return l.cfg
}

// Epoch returns the current rollback epoch.
func (l *DungeonCheckpointLedger) Epoch() int {
	return 0
}

// SettledPrefix returns the last segment number in the settled prefix.
func (l *DungeonCheckpointLedger) SettledPrefix() int {
	return 0
}

// IssueToken issues a write token for the next segment number.
func (l *DungeonCheckpointLedger) IssueToken(segmentNo int) (SegmentToken, error) {
	return SegmentToken{}, errNotImplemented
}

// Stage validates one segment and keeps it staged after the settled prefix.
func (l *DungeonCheckpointLedger) Stage(draft SegmentDraft) (SegmentRecord, error) {
	return SegmentRecord{}, errNotImplemented
}

// Commit writes one staged segment into the ledger as a whole.
func (l *DungeonCheckpointLedger) Commit(segmentNo int, token SegmentToken) (CommitResult, error) {
	return CommitResult{}, errNotImplemented
}

// Rollback discards the segments after one checkpoint, advances the epoch and
// replays the settled prefix.
func (l *DungeonCheckpointLedger) Rollback(checkpoint int) (Aggregate, error) {
	return Aggregate{}, errNotImplemented
}

// Reenter resumes a rolled back run from the settled prefix.
func (l *DungeonCheckpointLedger) Reenter() (Aggregate, error) {
	return Aggregate{}, errNotImplemented
}

// Aggregate returns the current replayed progress.
func (l *DungeonCheckpointLedger) Aggregate() Aggregate {
	return Aggregate{}
}

// Segment returns one retained segment.
func (l *DungeonCheckpointLedger) Segment(segmentNo int) (SegmentRecord, bool) {
	return SegmentRecord{}, false
}

// Segments returns every retained segment ordered by segment number.
func (l *DungeonCheckpointLedger) Segments() []SegmentRecord {
	return nil
}

// Stats reports checkpoint ledger counters.
func (l *DungeonCheckpointLedger) Stats() LedgerStats {
	return LedgerStats{}
}

// Snapshot exports the epoch, the settled prefix, the segments, the aggregate
// and the counters.
func (l *DungeonCheckpointLedger) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole ledger state from a snapshot.
func (l *DungeonCheckpointLedger) Restore(data []byte) error {
	return errNotImplemented
}
