package task

import (
	"encoding/json"
	"errors"
	"path"
	"sort"
	"sync"
	"time"
)

// Errors reported while planning and applying one cleanup round.
var (
	ErrInvalidConfig = errors.New("invalid reaper config")
	ErrBadSnapshot   = errors.New("malformed reaper snapshot")
)

const (
	maxPatternLen   = 64
	snapshotVersion = 1
)

// ReaperConfig carries the cleanup pattern, the owner, the age threshold and
// the per-round budget.
type ReaperConfig struct {
	Pattern       string
	Owner         string
	MinAge        time.Duration
	MaxEntries    int
	ReclaimSuffix string
}

// FsEntry is one directory entry as seen by one snapshot.
type FsEntry struct {
	Name     string
	Dev      uint64
	Ino      uint64
	Owner    string
	ChangeAt time.Time
	Symlink  bool
	Target   string
	Open     bool
	Size     int64
}

// ReapPlan is the ordered candidate set together with the identities that
// were observed when the plan was built.
type ReapPlan struct {
	Candidates []string
	Entries    []FsEntry
}

// SkipRecord explains why one planned entry was not reclaimed.
type SkipRecord struct {
	Name   string
	Reason string
}

// ReapResult reports the outcome of one cleanup round.
type ReapResult struct {
	Deleted   []string
	Reclaimed []string
	Skipped   []SkipRecord
	LinksOnly []string
}

// ReapStats reports the counters of the most recent round.
type ReapStats struct {
	Scanned    int
	Candidates int
	Deleted    int
	Skipped    int
	Conflicts  int
	Open       int
}

// TmpReaperIdentityGuard plans and applies one cleanup round against a
// snapshot, checking identity before renaming any entry.
type TmpReaperIdentityGuard struct {
	mu    sync.Mutex
	cfg   ReaperConfig
	now   time.Time
	stats ReapStats
}

// NewTmpReaperIdentityGuard builds an empty guard with the given rules.
func NewTmpReaperIdentityGuard(cfg ReaperConfig) *TmpReaperIdentityGuard {
	return &TmpReaperIdentityGuard{cfg: cfg, now: time.Now()}
}

// Config returns the rules the guard was built with.
func (r *TmpReaperIdentityGuard) Config() ReaperConfig {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.cfg
}

// SetNow moves the module clock used for the age threshold.
func (r *TmpReaperIdentityGuard) SetNow(now time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.now = now
}

func validateConfig(cfg ReaperConfig) error {
	if cfg.Pattern == "" || len(cfg.Pattern) > maxPatternLen {
		return ErrInvalidConfig
	}
	if cfg.Owner == "" || cfg.ReclaimSuffix == "" {
		return ErrInvalidConfig
	}
	return nil
}

// Plan builds the ordered candidate set for one directory snapshot.
func (r *TmpReaperIdentityGuard) Plan(entries []FsEntry) (ReapPlan, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := validateConfig(r.cfg); err != nil {
		return ReapPlan{}, err
	}
	stats := ReapStats{Scanned: len(entries)}
	matched := make([]FsEntry, 0, len(entries))
	for _, entry := range entries {
		if entry.Owner != r.cfg.Owner {
			continue
		}
		ok, err := path.Match(r.cfg.Pattern, entry.Name)
		if err != nil || !ok {
			continue
		}
		if r.now.Sub(entry.ChangeAt) < r.cfg.MinAge {
			continue
		}
		if entry.Open {
			stats.Open++
			continue
		}
		matched = append(matched, entry)
	}
	sort.Slice(matched, func(i, j int) bool {
		if matched[i].Name != matched[j].Name {
			return matched[i].Name < matched[j].Name
		}
		if matched[i].Dev != matched[j].Dev {
			return matched[i].Dev < matched[j].Dev
		}
		return matched[i].Ino < matched[j].Ino
	})
	if r.cfg.MaxEntries > 0 && len(matched) > r.cfg.MaxEntries {
		matched = matched[:r.cfg.MaxEntries]
	}
	plan := ReapPlan{
		Candidates: make([]string, 0, len(matched)),
		Entries:    matched,
	}
	for _, entry := range matched {
		plan.Candidates = append(plan.Candidates, entry.Name)
	}
	stats.Candidates = len(matched)
	r.stats = stats
	return plan, nil
}

// Apply checks identities against the current listing and reclaims the
// planned entries.
func (r *TmpReaperIdentityGuard) Apply(plan ReapPlan, current []FsEntry) (ReapResult, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := validateConfig(r.cfg); err != nil {
		return ReapResult{}, err
	}
	planned := make(map[string]FsEntry, len(plan.Entries))
	for _, entry := range plan.Entries {
		planned[entry.Name] = entry
	}
	byName := make(map[string]FsEntry, len(current))
	for _, entry := range current {
		if _, ok := byName[entry.Name]; !ok {
			byName[entry.Name] = entry
		}
	}
	usedReclaim := make(map[string]bool, len(plan.Candidates))
	result := ReapResult{}
	for _, name := range plan.Candidates {
		want, ok := planned[name]
		if !ok {
			result.Skipped = append(result.Skipped, SkipRecord{Name: name, Reason: "entry not recorded in the plan snapshot"})
			continue
		}
		cur, ok := byName[name]
		if !ok {
			result.Skipped = append(result.Skipped, SkipRecord{Name: name, Reason: "entry missing from the current listing"})
			continue
		}
		if cur.Dev != want.Dev || cur.Ino != want.Ino {
			result.Skipped = append(result.Skipped, SkipRecord{Name: name, Reason: "identity changed: entry was replaced, replacement left untouched"})
			continue
		}
		if cur.Owner != r.cfg.Owner {
			result.Skipped = append(result.Skipped, SkipRecord{Name: name, Reason: "owner changed since the plan was built"})
			continue
		}
		if cur.Open {
			result.Skipped = append(result.Skipped, SkipRecord{Name: name, Reason: "entry is still open"})
			continue
		}
		reclaim := name + r.cfg.ReclaimSuffix
		if _, taken := byName[reclaim]; taken || usedReclaim[reclaim] {
			r.stats.Conflicts++
			result.Skipped = append(result.Skipped, SkipRecord{Name: name, Reason: "reclaim name already occupied, entry left in place"})
			continue
		}
		usedReclaim[reclaim] = true
		result.Reclaimed = append(result.Reclaimed, reclaim)
		if cur.Symlink {
			result.LinksOnly = append(result.LinksOnly, name)
			continue
		}
		result.Deleted = append(result.Deleted, name)
	}
	r.stats.Deleted = len(result.Deleted)
	r.stats.Skipped = len(result.Skipped)
	return result, nil
}

// Reap plans and applies one round over the same snapshot.
func (r *TmpReaperIdentityGuard) Reap(entries []FsEntry) (ReapResult, error) {
	plan, err := r.Plan(entries)
	if err != nil {
		return ReapResult{}, err
	}
	return r.Apply(plan, entries)
}

// ReclaimName returns the temporary name used before deletion.
func (r *TmpReaperIdentityGuard) ReclaimName(name string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return name + r.cfg.ReclaimSuffix
}

// Stats reports the counters of the most recent round.
func (r *TmpReaperIdentityGuard) Stats() ReapStats {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.stats
}

type snapshotPayload struct {
	Version int          `json:"version"`
	Now     time.Time    `json:"now"`
	Config  ReaperConfig `json:"config"`
	Stats   ReapStats    `json:"stats"`
}

// Snapshot exports the clock, the config and the last round counters.
func (r *TmpReaperIdentityGuard) Snapshot() ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return json.Marshal(snapshotPayload{
		Version: snapshotVersion,
		Now:     r.now,
		Config:  r.cfg,
		Stats:   r.stats,
	})
}

// Restore replaces the clock and counters from a snapshot.
func (r *TmpReaperIdentityGuard) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}
	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrBadSnapshot
	}
	if payload.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.cfg = payload.Config
	r.now = payload.Now
	r.stats = payload.Stats
	return nil
}
