package task

import (
	"errors"
	"time"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while planning and applying one cleanup round.
var (
	ErrInvalidConfig = errors.New("invalid reaper config")
	ErrBadSnapshot   = errors.New("malformed reaper snapshot")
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
	cfg ReaperConfig
}

// NewTmpReaperIdentityGuard builds an empty guard with the given rules.
func NewTmpReaperIdentityGuard(cfg ReaperConfig) *TmpReaperIdentityGuard {
	return &TmpReaperIdentityGuard{cfg: cfg}
}

// Config returns the rules the guard was built with.
func (r *TmpReaperIdentityGuard) Config() ReaperConfig {
	return r.cfg
}

// SetNow moves the module clock used for the age threshold.
func (r *TmpReaperIdentityGuard) SetNow(now time.Time) {}

// Plan builds the ordered candidate set for one directory snapshot.
func (r *TmpReaperIdentityGuard) Plan(entries []FsEntry) (ReapPlan, error) {
	return ReapPlan{}, errNotImplemented
}

// Apply checks identities against the current listing and reclaims the
// planned entries.
func (r *TmpReaperIdentityGuard) Apply(plan ReapPlan, current []FsEntry) (ReapResult, error) {
	return ReapResult{}, errNotImplemented
}

// Reap plans and applies one round over the same snapshot.
func (r *TmpReaperIdentityGuard) Reap(entries []FsEntry) (ReapResult, error) {
	return ReapResult{}, errNotImplemented
}

// ReclaimName returns the temporary name used before deletion.
func (r *TmpReaperIdentityGuard) ReclaimName(name string) string {
	return ""
}

// Stats reports the counters of the most recent round.
func (r *TmpReaperIdentityGuard) Stats() ReapStats {
	return ReapStats{}
}

// Snapshot exports the clock, the config and the last round counters.
func (r *TmpReaperIdentityGuard) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the clock and counters from a snapshot.
func (r *TmpReaperIdentityGuard) Restore(data []byte) error {
	return errNotImplemented
}
