package task

import (
	"encoding/json"
	"errors"
	"math"
	"sort"
	"sync"
)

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

	begun       bool
	frameID     int
	items       []DrawItem
	transparent []DrawItem

	sorted  bool
	buckets []DepthBucket
	order   []int
	cursor  int

	list     DrawList
	previous DrawList
	havePrev bool
	haveCur  bool

	frames   int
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

func validateConfig(cfg SortConfig) error {
	if math.IsNaN(cfg.BucketWidth) || math.IsInf(cfg.BucketWidth, 0) || cfg.BucketWidth <= 0 {
		return ErrInvalidConfig
	}
	if cfg.MaxBuckets <= 0 || cfg.SubmitBudget <= 0 || cfg.MaxStateSwitches < 0 {
		return ErrInvalidConfig
	}
	return nil
}

func validItem(it DrawItem) bool {
	if it.ID <= 0 || it.Shader == "" || it.Material == "" {
		return false
	}
	if math.IsNaN(it.MinDepth) || math.IsInf(it.MinDepth, 0) || it.MinDepth < 0 {
		return false
	}
	if math.IsNaN(it.MaxDepth) || math.IsInf(it.MaxDepth, 0) || it.MaxDepth < 0 {
		return false
	}
	return it.MinDepth <= it.MaxDepth
}

// BeginFrame opens one frame and resets the submitted items and commit cursor.
func (s *EarlyZDrawSorter) BeginFrame(frameID int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if frameID < 0 {
		return ErrInvalidFrame
	}
	if err := validateConfig(s.cfg); err != nil {
		return err
	}
	s.frames++
	s.begun = true
	s.frameID = frameID
	s.items = nil
	s.transparent = nil
	s.sorted = false
	s.buckets = nil
	s.order = nil
	s.cursor = 0
	s.switches = 0
	if s.haveCur {
		s.previous = cloneDrawList(s.list)
		s.havePrev = true
	} else {
		s.previous = DrawList{}
		s.havePrev = false
	}
	s.list = DrawList{}
	s.haveCur = false
	return nil
}

// Submit registers the opaque and transparent draw items of the current frame.
func (s *EarlyZDrawSorter) Submit(items []DrawItem) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.begun {
		return ErrNoFrame
	}
	if s.sorted {
		return ErrFrameLocked
	}
	for _, it := range items {
		if !validItem(it) {
			s.rejected++
			return ErrInvalidItem
		}
	}
	seen := make(map[int]struct{}, len(s.items)+len(s.transparent)+len(items))
	for _, it := range s.items {
		seen[it.ID] = struct{}{}
	}
	for _, it := range s.transparent {
		seen[it.ID] = struct{}{}
	}
	for _, it := range items {
		if _, dup := seen[it.ID]; dup {
			s.rejected++
			return ErrDuplicateItem
		}
		seen[it.ID] = struct{}{}
	}
	for _, it := range items {
		if it.Transparent {
			s.transparent = append(s.transparent, it)
		} else {
			s.items = append(s.items, it)
		}
	}
	return nil
}

// stateKey groups draw items that share one pipeline state.
type stateKey struct {
	shader   string
	material string
}

// Sort assigns items to depth buckets and groups them by pipeline state key.
func (s *EarlyZDrawSorter) Sort() ([]DepthBucket, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.begun {
		return nil, ErrNoFrame
	}
	if len(s.items) == 0 {
		return nil, ErrNoItems
	}
	byBucket := make(map[int][]DrawItem)
	for _, it := range s.items {
		idx := int(math.Floor(it.MinDepth / s.cfg.BucketWidth))
		if idx < 0 {
			idx = 0
		}
		if idx >= s.cfg.MaxBuckets {
			idx = s.cfg.MaxBuckets - 1
		}
		byBucket[idx] = append(byBucket[idx], it)
	}
	indices := make([]int, 0, len(byBucket))
	for idx := range byBucket {
		indices = append(indices, idx)
	}
	sort.Ints(indices)

	budget := s.cfg.MaxStateSwitches
	switches := 0
	buckets := make([]DepthBucket, 0, len(indices))
	order := make([]int, 0, len(s.items))
	for _, idx := range indices {
		groups := make(map[stateKey][]int)
		for _, it := range byBucket[idx] {
			key := stateKey{shader: it.Shader, material: it.Material}
			groups[key] = append(groups[key], it.ID)
		}
		keys := make([]stateKey, 0, len(groups))
		for key := range groups {
			keys = append(keys, key)
		}
		sort.Slice(keys, func(i, j int) bool {
			if keys[i].shader != keys[j].shader {
				return keys[i].shader < keys[j].shader
			}
			return keys[i].material < keys[j].material
		})

		ids := make([]int, 0, len(byBucket[idx]))
		var last []int
		for i, key := range keys {
			group := groups[key]
			sort.Ints(group)
			switch {
			case i == 0:
				last = group
			case budget > 0:
				budget--
				switches++
				ids = append(ids, last...)
				last = group
			default:
				last = append(last, group...)
				sort.Ints(last)
			}
		}
		ids = append(ids, last...)
		buckets = append(buckets, DepthBucket{Index: idx, Items: ids})
		order = append(order, ids...)
	}

	s.switches = switches
	s.buckets = buckets
	s.order = order
	s.cursor = 0
	s.sorted = true

	base := make([]int, len(order))
	if s.havePrev {
		copy(base, s.previous.Items)
	}
	s.list = DrawList{FrameID: s.frameID, Items: base, Total: len(order)}

	out := make([]DepthBucket, len(buckets))
	copy(out, buckets)
	return out, nil
}

// Commit writes the next segment of the sorted order into the frame draw list.
func (s *EarlyZDrawSorter) Commit() (DrawList, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.sorted {
		return DrawList{}, ErrNotSorted
	}
	if s.list.Sealed {
		return cloneDrawList(s.list), nil
	}
	n := s.cfg.SubmitBudget
	if rem := len(s.order) - s.cursor; n > rem {
		n = rem
	}
	copy(s.list.Items[s.cursor:s.cursor+n], s.order[s.cursor:s.cursor+n])
	s.cursor += n
	s.list.Committed = s.cursor
	if s.cursor == len(s.order) {
		s.list.Sealed = true
	}
	s.haveCur = true
	return cloneDrawList(s.list), nil
}

// Current returns the most recently committed draw list.
func (s *EarlyZDrawSorter) Current() (DrawList, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.haveCur {
		return DrawList{}, false
	}
	return cloneDrawList(s.list), true
}

// Pending returns how many sorted items are still waiting to be written.
func (s *EarlyZDrawSorter) Pending() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.order) - s.cursor
}

// Stats reports frames, items, buckets, switches, pending items and rejects.
func (s *EarlyZDrawSorter) Stats() SortStats {
	s.mu.Lock()
	defer s.mu.Unlock()
	return SortStats{
		Frames:        s.frames,
		Items:         len(s.items),
		Buckets:       len(s.buckets),
		StateSwitches: s.switches,
		Deferred:      len(s.order) - s.cursor,
		Rejected:      s.rejected,
	}
}

func cloneDrawList(list DrawList) DrawList {
	out := list
	if list.Items != nil {
		out.Items = make([]int, len(list.Items))
		copy(out.Items, list.Items)
	}
	return out
}

const snapshotMagic = "early-z-draw-sorter/v1"

type sorterSnapshot struct {
	Magic       string        `json:"magic"`
	Config      SortConfig    `json:"config"`
	Begun       bool          `json:"begun"`
	FrameID     int           `json:"frame_id"`
	Items       []DrawItem    `json:"items"`
	Transparent []DrawItem    `json:"transparent"`
	Sorted      bool          `json:"sorted"`
	Buckets     []DepthBucket `json:"buckets"`
	Order       []int         `json:"order"`
	Cursor      int           `json:"cursor"`
	List        DrawList      `json:"list"`
	Previous    DrawList      `json:"previous"`
	HavePrev    bool          `json:"have_prev"`
	HaveCur     bool          `json:"have_cur"`
	Frames      int           `json:"frames"`
	Switches    int           `json:"switches"`
	Rejected    int           `json:"rejected"`
}

// Snapshot exports config, frame, items, buckets, order, cursor and draw lists.
func (s *EarlyZDrawSorter) Snapshot() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	snap := sorterSnapshot{
		Magic:       snapshotMagic,
		Config:      s.cfg,
		Begun:       s.begun,
		FrameID:     s.frameID,
		Items:       s.items,
		Transparent: s.transparent,
		Sorted:      s.sorted,
		Buckets:     s.buckets,
		Order:       s.order,
		Cursor:      s.cursor,
		List:        s.list,
		Previous:    s.previous,
		HavePrev:    s.havePrev,
		HaveCur:     s.haveCur,
		Frames:      s.frames,
		Switches:    s.switches,
		Rejected:    s.rejected,
	}
	return json.Marshal(snap)
}

// Restore replaces the whole sorter state from a snapshot.
func (s *EarlyZDrawSorter) Restore(data []byte) error {
	var snap sorterSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if snap.Magic != snapshotMagic {
		return ErrBadSnapshot
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cfg = snap.Config
	s.begun = snap.Begun
	s.frameID = snap.FrameID
	s.items = snap.Items
	s.transparent = snap.Transparent
	s.sorted = snap.Sorted
	s.buckets = snap.Buckets
	s.order = snap.Order
	s.cursor = snap.Cursor
	s.list = snap.List
	s.previous = snap.Previous
	s.havePrev = snap.HavePrev
	s.haveCur = snap.HaveCur
	s.frames = snap.Frames
	s.switches = snap.Switches
	s.rejected = snap.Rejected
	return nil
}

// Reset drops the frame, items, buckets and draw lists but keeps the config.
func (s *EarlyZDrawSorter) Reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	cfg := s.cfg
	*s = EarlyZDrawSorter{cfg: cfg}
}
