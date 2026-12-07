package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while beginning frames, submitting draw items, sorting
// buckets and exchanging snapshots.
var (
	ErrInvalidFrame  = errors.New("invalid sort frame")
	ErrInvalidConfig = errors.New("invalid sort config")
	ErrNoFrame       = errors.New("sort frame not begun")
	ErrFrameLocked   = errors.New("sort frame locked")
	ErrInvalidItem   = errors.New("invalid draw item")
	ErrDuplicateItem = errors.New("duplicate draw item")
	ErrNoItems       = errors.New("no draw items")
	ErrNotSorted     = errors.New("draw items not sorted")
	ErrBadSnapshot   = errors.New("malformed draw sorter snapshot")
)

// SortConfig carries the depth bucket width, bucket bound, per-frame commit
// budget and state switch budget.
type SortConfig struct {
	BucketWidth      float64
	MaxBuckets       int
	SubmitBudget     int
	MaxStateSwitches int
}

// DrawItem is one opaque draw candidate with its camera-space depth range.
type DrawItem struct {
	ID          int
	Shader      string
	Material    string
	MinDepth    float64
	MaxDepth    float64
	Transparent bool
}

// DepthBucket is one depth bucket with its items in commit order.
type DepthBucket struct {
	Index int
	Items []int
}

// DrawList is the per-frame committed draw list.
type DrawList struct {
	FrameID   int
	Items     []int
	Committed int
	Total     int
	Sealed    bool
}

// SortStats reports frames, submitted items, buckets, executed state switches,
// pending items and rejected submissions.
type SortStats struct {
	Frames        int
	Items         int
	Buckets       int
	StateSwitches int
	Deferred      int
	Rejected      int
}

// EarlyZDrawSorter owns the submitted items, depth buckets, flattened commit
// order and draw list cursor of one frame.
type EarlyZDrawSorter struct {
	cfg SortConfig
	mu  sync.Mutex

	begun   bool
	frameID int
	items   []DrawItem

	sorted  bool
	buckets []DepthBucket
	order   []int
	cursor  int

	list     DrawList
	previous DrawList
	havePrev bool

	switches int
	rejected int
}

// NewEarlyZDrawSorter builds an empty sorter with the given limits.
func NewEarlyZDrawSorter(cfg SortConfig) *EarlyZDrawSorter {
	return &EarlyZDrawSorter{cfg: cfg}
}

// Config returns the limits the sorter was built with.
func (s *EarlyZDrawSorter) Config() SortConfig {
	return s.cfg
}

// BeginFrame opens one frame and resets the submitted items and commit cursor.
func (s *EarlyZDrawSorter) BeginFrame(frameID int) error {
	return errNotImplemented
}

// Submit registers the opaque and transparent draw items of the current frame.
func (s *EarlyZDrawSorter) Submit(items []DrawItem) error {
	return errNotImplemented
}

// Sort assigns items to depth buckets and groups them by pipeline state key.
func (s *EarlyZDrawSorter) Sort() ([]DepthBucket, error) {
	return nil, errNotImplemented
}

// Commit writes the next segment of the sorted order into the frame draw list.
func (s *EarlyZDrawSorter) Commit() (DrawList, error) {
	return DrawList{}, errNotImplemented
}

// Current returns the most recently committed draw list.
func (s *EarlyZDrawSorter) Current() (DrawList, bool) {
	return DrawList{}, false
}

// Pending returns how many sorted items are still waiting to be written.
func (s *EarlyZDrawSorter) Pending() int {
	return 0
}

// Stats reports frames, items, buckets, switches, pending items and rejects.
func (s *EarlyZDrawSorter) Stats() SortStats {
	return SortStats{}
}

// Snapshot exports config, frame, items, buckets, order, cursor and draw lists.
func (s *EarlyZDrawSorter) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole sorter state from a snapshot.
func (s *EarlyZDrawSorter) Restore(data []byte) error {
	return errNotImplemented
}

// Reset drops the frame, items, buckets and draw lists but keeps the config.
func (s *EarlyZDrawSorter) Reset() {}
