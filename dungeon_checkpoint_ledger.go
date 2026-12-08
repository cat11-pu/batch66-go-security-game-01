package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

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

// snapshotVersion tags the on-the-wire snapshot layout.
const snapshotVersion = 1

// snapshotData is the serializable state of a DungeonCheckpointLedger.
type snapshotData struct {
	Version   int             `json:"version"`
	Epoch     int             `json:"epoch"`
	Prefix    int             `json:"prefix"`
	Paused    bool            `json:"paused"`
	Aggregate Aggregate       `json:"aggregate"`
	Stats     LedgerStats     `json:"stats"`
	Segments  []SegmentRecord `json:"segments"`
}

// DungeonCheckpointLedger owns the segmented progress ledger, the settled
// prefix and the rollback epoch.
//
// Every public method serializes on mu, so a segment's score, items and flags
// are always observed as one whole unit: the draft is fully validated and
// copied at Stage time, and Commit only flips the record status, advances the
// prefix and rebuilds the aggregate inside the same critical section.
type DungeonCheckpointLedger struct {
	cfg     LedgerConfig
	mu      sync.Mutex
	epoch   int
	prefix  int
	paused  bool
	records map[int]*SegmentRecord
	agg     Aggregate
	stats   LedgerStats
}

// NewDungeonCheckpointLedger builds an empty ledger with the given budget.
// The initial epoch is one and the settled prefix is zero.
func NewDungeonCheckpointLedger(cfg LedgerConfig) *DungeonCheckpointLedger {
	return &DungeonCheckpointLedger{
		cfg:     cfg,
		epoch:   1,
		records: make(map[int]*SegmentRecord),
	}
}

// Config returns the budget the ledger was built with.
func (l *DungeonCheckpointLedger) Config() LedgerConfig {
	return l.cfg
}

// Epoch returns the current rollback epoch.
func (l *DungeonCheckpointLedger) Epoch() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.epoch
}

// SettledPrefix returns the last segment number in the settled prefix.
func (l *DungeonCheckpointLedger) SettledPrefix() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.prefix
}

// IssueToken issues a write token for the next segment number. Only the
// segment immediately after the settled prefix is accepted.
func (l *DungeonCheckpointLedger) IssueToken(segmentNo int) (SegmentToken, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.cfg.MaxItemsPerSegment <= 0 {
		l.stats.Rejected++
		return SegmentToken{}, ErrInvalidConfig
	}
	if segmentNo != l.prefix+1 {
		l.stats.Rejected++
		return SegmentToken{}, ErrOutOfOrder
	}
	return SegmentToken{Epoch: l.epoch, SegmentNo: segmentNo}, nil
}

// Stage validates one segment and keeps it staged after the settled prefix.
// A repeated stage for the same segment number returns the first record and
// never overwrites it or bumps the staged counter.
func (l *DungeonCheckpointLedger) Stage(draft SegmentDraft) (SegmentRecord, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.cfg.MaxItemsPerSegment <= 0 {
		l.stats.Rejected++
		return SegmentRecord{}, ErrInvalidConfig
	}
	if draft.Token.Epoch != l.epoch {
		l.stats.Rejected++
		return SegmentRecord{}, ErrEpochStale
	}
	segmentNo := draft.Token.SegmentNo
	if segmentNo != l.prefix+1 {
		l.stats.Rejected++
		return SegmentRecord{}, ErrOutOfOrder
	}
	if existing, ok := l.records[segmentNo]; ok && existing.Status == SegmentStaged {
		return cloneSegmentRecord(existing), nil
	}
	if draft.ScoreDelta < 0 {
		l.stats.Rejected++
		return SegmentRecord{}, ErrInvalidRequest
	}
	if len(draft.Items) > l.cfg.MaxItemsPerSegment {
		l.stats.Rejected++
		return SegmentRecord{}, ErrItemBudget
	}
	withinSegment := make(map[string]struct{}, len(draft.Items))
	for _, item := range draft.Items {
		if strings.TrimSpace(item) == "" {
			l.stats.Rejected++
			return SegmentRecord{}, ErrInvalidRequest
		}
		if _, duplicated := withinSegment[item]; duplicated {
			l.stats.Rejected++
			return SegmentRecord{}, ErrItemConflict
		}
		withinSegment[item] = struct{}{}
	}
	prefixItems := make(map[string]struct{}, len(l.agg.Items))
	for _, item := range l.agg.Items {
		prefixItems[item] = struct{}{}
	}
	for _, item := range draft.Items {
		if _, conflict := prefixItems[item]; conflict {
			l.stats.Rejected++
			return SegmentRecord{}, ErrItemConflict
		}
	}
	record := &SegmentRecord{
		SegmentNo:  segmentNo,
		Epoch:      l.epoch,
		ScoreDelta: draft.ScoreDelta,
		Items:      cloneStrings(draft.Items),
		Flags:      cloneStrings(draft.Flags),
		Status:     SegmentStaged,
	}
	l.records[segmentNo] = record
	l.stats.Staged++
	return cloneSegmentRecord(record), nil
}

// Commit writes one staged segment into the ledger as a whole. A repeated
// commit of an already committed segment in the same epoch replays the first
// result with Replayed set and never accumulates the score twice.
func (l *DungeonCheckpointLedger) Commit(segmentNo int, token SegmentToken) (CommitResult, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.cfg.MaxItemsPerSegment <= 0 {
		l.stats.Rejected++
		return CommitResult{}, ErrInvalidConfig
	}
	// A stale credential can never touch the ledger, even when its segment
	// number happens to line up with the next prefix slot.
	if token.Epoch != l.epoch {
		l.stats.Rejected++
		return CommitResult{}, ErrEpochStale
	}
	if segmentNo != token.SegmentNo {
		l.stats.Rejected++
		return CommitResult{}, ErrOutOfOrder
	}
	record, exists := l.records[segmentNo]
	if exists && record.Status == SegmentCommitted && record.Epoch == l.epoch {
		l.stats.Replayed++
		return CommitResult{
			SegmentNo: segmentNo,
			Epoch:     l.epoch,
			Aggregate: foldAggregate(l.records, segmentNo),
			Replayed:  true,
		}, nil
	}
	if exists && record.Status == SegmentSettled {
		l.stats.Rejected++
		return CommitResult{}, ErrAlreadySettled
	}
	if !exists || record.Status != SegmentStaged {
		l.stats.Rejected++
		return CommitResult{}, ErrSegmentNotStaged
	}
	if record.Epoch != token.Epoch {
		l.stats.Rejected++
		return CommitResult{}, ErrEpochStale
	}
	if segmentNo != l.prefix+1 {
		l.stats.Rejected++
		return CommitResult{}, ErrOutOfOrder
	}
	record.Status = SegmentCommitted
	l.prefix = segmentNo
	l.agg = foldAggregate(l.records, l.prefix)
	l.stats.Committed++
	return CommitResult{
		SegmentNo: segmentNo,
		Epoch:     l.epoch,
		Aggregate: cloneAggregate(l.agg),
		Replayed:  false,
	}, nil
}

// Rollback discards the segments after one checkpoint, advances the epoch and
// replays the settled prefix from scratch.
func (l *DungeonCheckpointLedger) Rollback(checkpoint int) (Aggregate, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.cfg.MaxItemsPerSegment <= 0 {
		l.stats.Rejected++
		return Aggregate{}, ErrInvalidConfig
	}
	if checkpoint < 0 {
		l.stats.Rejected++
		return Aggregate{}, ErrInvalidRequest
	}
	if checkpoint > l.prefix {
		l.stats.Rejected++
		return Aggregate{}, ErrCheckpointAhead
	}
	voided := 0
	for segmentNo, record := range l.records {
		if segmentNo > checkpoint {
			delete(l.records, segmentNo)
			voided++
			continue
		}
		record.Status = SegmentSettled
	}
	l.prefix = checkpoint
	l.epoch++
	l.paused = true
	l.agg = foldAggregate(l.records, l.prefix)
	l.stats.RolledBack++
	l.stats.Voided += voided
	return cloneAggregate(l.agg), nil
}

// Reenter resumes a run paused by a rollback and returns the replayed prefix.
// Calling it without a pending rollback is an error.
func (l *DungeonCheckpointLedger) Reenter() (Aggregate, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.paused {
		l.stats.Rejected++
		return Aggregate{}, ErrNoRollback
	}
	l.paused = false
	return cloneAggregate(l.agg), nil
}

// Aggregate returns the current replayed progress.
func (l *DungeonCheckpointLedger) Aggregate() Aggregate {
	l.mu.Lock()
	defer l.mu.Unlock()
	return cloneAggregate(l.agg)
}

// Segment returns one retained segment.
func (l *DungeonCheckpointLedger) Segment(segmentNo int) (SegmentRecord, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	record, ok := l.records[segmentNo]
	if !ok {
		return SegmentRecord{}, false
	}
	return cloneSegmentRecord(record), true
}

// Segments returns every retained segment ordered by segment number.
func (l *DungeonCheckpointLedger) Segments() []SegmentRecord {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.orderedRecordsLocked()
}

// Stats reports checkpoint ledger counters.
func (l *DungeonCheckpointLedger) Stats() LedgerStats {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.stats
}

// Snapshot exports the epoch, the settled prefix, the paused flag, the
// segments, the aggregate and the counters.
func (l *DungeonCheckpointLedger) Snapshot() ([]byte, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	snapshot := snapshotData{
		Version:   snapshotVersion,
		Epoch:     l.epoch,
		Prefix:    l.prefix,
		Paused:    l.paused,
		Aggregate: cloneAggregate(l.agg),
		Stats:     l.stats,
		Segments:  l.orderedRecordsLocked(),
	}
	return json.Marshal(snapshot)
}

// Restore replaces the whole ledger state from a snapshot. A missing or
// malformed payload returns ErrBadSnapshot and leaves the current state
// untouched.
func (l *DungeonCheckpointLedger) Restore(data []byte) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(data) == 0 {
		return ErrBadSnapshot
	}
	var snapshot snapshotData
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	records, err := decodeSnapshot(snapshot)
	if err != nil {
		return ErrBadSnapshot
	}
	// All validation succeeded: swap the state in one step.
	l.epoch = snapshot.Epoch
	l.prefix = snapshot.Prefix
	l.paused = snapshot.Paused
	l.records = records
	l.stats = snapshot.Stats
	l.agg = foldAggregate(l.records, l.prefix)
	return nil
}

func (l *DungeonCheckpointLedger) orderedRecordsLocked() []SegmentRecord {
	numbers := make([]int, 0, len(l.records))
	for segmentNo := range l.records {
		numbers = append(numbers, segmentNo)
	}
	sort.Ints(numbers)
	records := make([]SegmentRecord, 0, len(numbers))
	for _, segmentNo := range numbers {
		records = append(records, cloneSegmentRecord(l.records[segmentNo]))
	}
	return records
}

// foldAggregate replays segments 1..prefix in order, summing scores, keeping
// item order and de-duplicating flags by first occurrence.
func foldAggregate(records map[int]*SegmentRecord, prefix int) Aggregate {
	aggregate := Aggregate{}
	seenFlags := make(map[string]struct{})
	for segmentNo := 1; segmentNo <= prefix; segmentNo++ {
		record := records[segmentNo]
		if record == nil {
			continue
		}
		aggregate.Score += record.ScoreDelta
		aggregate.Items = append(aggregate.Items, record.Items...)
		for _, flag := range record.Flags {
			if _, seen := seenFlags[flag]; seen {
				continue
			}
			seenFlags[flag] = struct{}{}
			aggregate.Flags = append(aggregate.Flags, flag)
		}
	}
	return aggregate
}

func decodeSnapshot(snapshot snapshotData) (map[int]*SegmentRecord, error) {
	if snapshot.Version != snapshotVersion || snapshot.Epoch < 1 || snapshot.Prefix < 0 {
		return nil, ErrBadSnapshot
	}
	stats := snapshot.Stats
	if stats.Committed < 0 || stats.Replayed < 0 || stats.RolledBack < 0 ||
		stats.Rejected < 0 || stats.Staged < 0 || stats.Voided < 0 {
		return nil, ErrBadSnapshot
	}
	records := make(map[int]*SegmentRecord, len(snapshot.Segments))
	maxSegmentNo := 0
	for index := range snapshot.Segments {
		record := snapshot.Segments[index]
		if record.SegmentNo < 1 || record.Epoch < 1 {
			return nil, ErrBadSnapshot
		}
		if record.Status != SegmentStaged && record.Status != SegmentCommitted &&
			record.Status != SegmentSettled {
			return nil, ErrBadSnapshot
		}
		if _, exists := records[record.SegmentNo]; exists {
			return nil, ErrBadSnapshot
		}
		recordCopy := cloneSegmentRecord(&record)
		records[record.SegmentNo] = &recordCopy
		if record.SegmentNo > maxSegmentNo {
			maxSegmentNo = record.SegmentNo
		}
	}
	if maxSegmentNo > snapshot.Prefix+1 {
		return nil, ErrBadSnapshot
	}
	for segmentNo := 1; segmentNo <= snapshot.Prefix; segmentNo++ {
		record, ok := records[segmentNo]
		if !ok || record.Status == SegmentStaged {
			return nil, ErrBadSnapshot
		}
	}
	if maxSegmentNo == snapshot.Prefix+1 {
		record, ok := records[snapshot.Prefix+1]
		if !ok || record.Status != SegmentStaged {
			return nil, ErrBadSnapshot
		}
	}
	return records, nil
}

func cloneStrings(values []string) []string {
	if values == nil {
		return nil
	}
	return append(make([]string, 0, len(values)), values...)
}

func cloneSegmentRecord(record *SegmentRecord) SegmentRecord {
	return SegmentRecord{
		SegmentNo:  record.SegmentNo,
		Epoch:      record.Epoch,
		ScoreDelta: record.ScoreDelta,
		Items:      cloneStrings(record.Items),
		Flags:      cloneStrings(record.Flags),
		Status:     record.Status,
	}
}

func cloneAggregate(aggregate Aggregate) Aggregate {
	return Aggregate{
		Score: aggregate.Score,
		Items: cloneStrings(aggregate.Items),
		Flags: cloneStrings(aggregate.Flags),
	}
}
