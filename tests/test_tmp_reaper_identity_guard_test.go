package task

import (
	"errors"
	"reflect"
	"testing"
	"time"

	impl "gsb/batch66-go-safety-vuln-08"
)

var reaperNow = time.Date(2026, 11, 2, 9, 0, 0, 0, time.UTC)

func reaperConfig() impl.ReaperConfig {
	return impl.ReaperConfig{
		Pattern:       "tmp-*",
		Owner:         "reaper",
		MinAge:        time.Hour,
		MaxEntries:    8,
		ReclaimSuffix: ".reclaim",
	}
}

func reaperEntry(name, owner string, ino uint64, age time.Duration) impl.FsEntry {
	return impl.FsEntry{
		Name:     name,
		Dev:      1,
		Ino:      ino,
		Owner:    owner,
		ChangeAt: reaperNow.Add(-age),
		Size:     16,
	}
}

func newReaper(cfg impl.ReaperConfig) *impl.TmpReaperIdentityGuard {
	r := impl.NewTmpReaperIdentityGuard(cfg)
	r.SetNow(reaperNow)
	return r
}

func TestNewReaperConfig(t *testing.T) {
	r := newReaper(reaperConfig())
	if got := r.Config(); got.Pattern != "tmp-*" || got.Owner != "reaper" || got.MinAge != time.Hour || got.ReclaimSuffix != ".reclaim" {
		t.Fatalf("Config() = %+v, want the construction rules", got)
	}
	if got := r.ReclaimName("tmp-a"); got != "tmp-a.reclaim" {
		t.Fatalf("ReclaimName() = %q, want tmp-a.reclaim", got)
	}
	plan, err := r.Plan(nil)
	if err != nil {
		t.Fatalf("Plan(nil) error = %v, want nil", err)
	}
	if len(plan.Candidates) != 0 {
		t.Fatalf("Plan(nil) candidates = %+v, want none", plan.Candidates)
	}
}

func TestPlanMatchesPatternAndOwner(t *testing.T) {
	r := newReaper(reaperConfig())
	plan, err := r.Plan([]impl.FsEntry{
		reaperEntry("tmp-a", "reaper", 1, 2*time.Hour),
		reaperEntry("tmp-b", "other", 2, 2*time.Hour),
		reaperEntry("keep-a", "reaper", 3, 2*time.Hour),
	})
	if err != nil {
		t.Fatalf("Plan() error = %v, want nil", err)
	}
	if !reflect.DeepEqual(plan.Candidates, []string{"tmp-a"}) {
		t.Fatalf("Candidates = %+v, want only tmp-a", plan.Candidates)
	}
	if stats := r.Stats(); stats.Scanned != 3 || stats.Candidates != 1 {
		t.Fatalf("Stats() = %+v, want three scanned and one candidate", stats)
	}
}

func TestPlanHonorsAgeThreshold(t *testing.T) {
	r := newReaper(reaperConfig())
	plan, err := r.Plan([]impl.FsEntry{
		reaperEntry("tmp-old", "reaper", 1, 2*time.Hour),
		reaperEntry("tmp-young", "reaper", 2, 30*time.Minute),
	})
	if err != nil {
		t.Fatalf("Plan() error = %v, want nil", err)
	}
	if !reflect.DeepEqual(plan.Candidates, []string{"tmp-old"}) {
		t.Fatalf("Candidates = %+v, want only tmp-old", plan.Candidates)
	}
}

func TestPlanSkipsOpenEntries(t *testing.T) {
	r := newReaper(reaperConfig())
	open := reaperEntry("tmp-open", "reaper", 1, 2*time.Hour)
	open.Open = true
	plan, err := r.Plan([]impl.FsEntry{
		open,
		reaperEntry("tmp-normal", "reaper", 2, 2*time.Hour),
	})
	if err != nil {
		t.Fatalf("Plan() error = %v, want nil", err)
	}
	if !reflect.DeepEqual(plan.Candidates, []string{"tmp-normal"}) {
		t.Fatalf("Candidates = %+v, want only tmp-normal", plan.Candidates)
	}
	if stats := r.Stats(); stats.Open != 1 {
		t.Fatalf("Stats().Open = %d, want 1", stats.Open)
	}
}

func TestPlanIsDeterministicAndCapped(t *testing.T) {
	cfg := reaperConfig()
	cfg.MaxEntries = 2
	r := newReaper(cfg)
	entries := []impl.FsEntry{
		reaperEntry("tmp-c", "reaper", 3, 2*time.Hour),
		reaperEntry("tmp-a", "reaper", 1, 2*time.Hour),
		reaperEntry("tmp-b", "reaper", 2, 2*time.Hour),
	}
	first, err := r.Plan(entries)
	if err != nil {
		t.Fatalf("first Plan() error = %v, want nil", err)
	}
	second, err := r.Plan(entries)
	if err != nil {
		t.Fatalf("second Plan() error = %v, want nil", err)
	}
	want := []string{"tmp-a", "tmp-b"}
	if !reflect.DeepEqual(first.Candidates, want) {
		t.Fatalf("first Candidates = %+v, want %+v", first.Candidates, want)
	}
	if !reflect.DeepEqual(first.Candidates, second.Candidates) {
		t.Fatalf("second Candidates = %+v, want the same order as %+v", second.Candidates, first.Candidates)
	}
}

func TestApplyDeletesPlannedEntry(t *testing.T) {
	r := newReaper(reaperConfig())
	entries := []impl.FsEntry{reaperEntry("tmp-a", "reaper", 1, 2*time.Hour)}
	plan, err := r.Plan(entries)
	if err != nil {
		t.Fatalf("Plan() error = %v, want nil", err)
	}
	result, err := r.Apply(plan, entries)
	if err != nil {
		t.Fatalf("Apply() error = %v, want nil", err)
	}
	if !reflect.DeepEqual(result.Deleted, []string{"tmp-a"}) {
		t.Fatalf("Deleted = %+v, want tmp-a", result.Deleted)
	}
	if !reflect.DeepEqual(result.Reclaimed, []string{"tmp-a.reclaim"}) {
		t.Fatalf("Reclaimed = %+v, want tmp-a.reclaim", result.Reclaimed)
	}
	if len(result.Skipped) != 0 {
		t.Fatalf("Skipped = %+v, want none", result.Skipped)
	}
}

func TestApplySkipsReplacedIdentity(t *testing.T) {
	r := newReaper(reaperConfig())
	planned := []impl.FsEntry{reaperEntry("tmp-a", "reaper", 1, 2*time.Hour)}
	plan, err := r.Plan(planned)
	if err != nil {
		t.Fatalf("Plan() error = %v, want nil", err)
	}
	replaced := reaperEntry("tmp-a", "reaper", 2, 2*time.Hour)
	result, err := r.Apply(plan, []impl.FsEntry{replaced})
	if err != nil {
		t.Fatalf("Apply() error = %v, want nil", err)
	}
	if len(result.Deleted) != 0 || len(result.Reclaimed) != 0 {
		t.Fatalf("Apply() = %+v, want the replacement left alone", result)
	}
	if len(result.Skipped) != 1 || result.Skipped[0].Name != "tmp-a" || result.Skipped[0].Reason == "" {
		t.Fatalf("Skipped = %+v, want tmp-a with a reason", result.Skipped)
	}
}

func TestApplySkipsMissingEntry(t *testing.T) {
	r := newReaper(reaperConfig())
	entries := []impl.FsEntry{reaperEntry("tmp-a", "reaper", 1, 2*time.Hour)}
	plan, err := r.Plan(entries)
	if err != nil {
		t.Fatalf("Plan() error = %v, want nil", err)
	}
	result, err := r.Apply(plan, nil)
	if err != nil {
		t.Fatalf("Apply() error = %v, want nil", err)
	}
	if len(result.Deleted) != 0 || len(result.Skipped) != 1 || result.Skipped[0].Name != "tmp-a" {
		t.Fatalf("Apply() = %+v, want tmp-a skipped as missing", result)
	}
}

func TestApplySkipsOpenEntry(t *testing.T) {
	r := newReaper(reaperConfig())
	entries := []impl.FsEntry{reaperEntry("tmp-a", "reaper", 1, 2*time.Hour)}
	plan, err := r.Plan(entries)
	if err != nil {
		t.Fatalf("Plan() error = %v, want nil", err)
	}
	current := entries[0]
	current.Open = true
	result, err := r.Apply(plan, []impl.FsEntry{current})
	if err != nil {
		t.Fatalf("Apply() error = %v, want nil", err)
	}
	if len(result.Deleted) != 0 || len(result.Skipped) != 1 || result.Skipped[0].Name != "tmp-a" {
		t.Fatalf("Apply() = %+v, want the open entry skipped", result)
	}
}

func TestApplySymlinkDeletesLinkOnly(t *testing.T) {
	r := newReaper(reaperConfig())
	link := reaperEntry("tmp-link", "reaper", 1, 2*time.Hour)
	link.Symlink = true
	link.Target = "/data/real"
	target := reaperEntry("real", "reaper", 2, 2*time.Hour)
	plan, err := r.Plan([]impl.FsEntry{link, target})
	if err != nil {
		t.Fatalf("Plan() error = %v, want nil", err)
	}
	result, err := r.Apply(plan, []impl.FsEntry{link, target})
	if err != nil {
		t.Fatalf("Apply() error = %v, want nil", err)
	}
	if !reflect.DeepEqual(result.LinksOnly, []string{"tmp-link"}) {
		t.Fatalf("LinksOnly = %+v, want tmp-link", result.LinksOnly)
	}
	for _, name := range result.Deleted {
		if name == "real" {
			t.Fatalf("Deleted = %+v, want the link target untouched", result.Deleted)
		}
	}
	if len(result.Deleted) != 0 {
		t.Fatalf("Deleted = %+v, want only the link itself reported", result.Deleted)
	}
}

func TestReapRunsSingleRound(t *testing.T) {
	r := newReaper(reaperConfig())
	result, err := r.Reap([]impl.FsEntry{
		reaperEntry("tmp-a", "reaper", 1, 2*time.Hour),
		reaperEntry("tmp-b", "other", 2, 2*time.Hour),
		reaperEntry("tmp-c", "reaper", 3, 30*time.Minute),
	})
	if err != nil {
		t.Fatalf("Reap() error = %v, want nil", err)
	}
	if !reflect.DeepEqual(result.Deleted, []string{"tmp-a"}) || !reflect.DeepEqual(result.Reclaimed, []string{"tmp-a.reclaim"}) {
		t.Fatalf("Reap() = %+v, want only tmp-a reclaimed", result)
	}
	stats := r.Stats()
	if stats.Scanned != 3 || stats.Candidates != 1 || stats.Deleted != 1 {
		t.Fatalf("Stats() = %+v, want three scanned, one candidate and one deleted", stats)
	}
}

func TestApplyPreservesCandidateOrder(t *testing.T) {
	r := newReaper(reaperConfig())
	entries := []impl.FsEntry{
		reaperEntry("tmp-c", "reaper", 3, 2*time.Hour),
		reaperEntry("tmp-b", "reaper", 2, 2*time.Hour),
		reaperEntry("tmp-a", "reaper", 1, 2*time.Hour),
	}
	plan, err := r.Plan(entries)
	if err != nil {
		t.Fatalf("Plan() error = %v, want nil", err)
	}
	result, err := r.Apply(plan, entries)
	if err != nil {
		t.Fatalf("Apply() error = %v, want nil", err)
	}
	want := []string{"tmp-a", "tmp-b", "tmp-c"}
	if !reflect.DeepEqual(result.Deleted, want) {
		t.Fatalf("Deleted = %+v, want %+v", result.Deleted, want)
	}
	if !reflect.DeepEqual(result.Reclaimed, []string{"tmp-a.reclaim", "tmp-b.reclaim", "tmp-c.reclaim"}) {
		t.Fatalf("Reclaimed = %+v, want reclaim names in candidate order", result.Reclaimed)
	}
}

func TestStatsAfterReap(t *testing.T) {
	r := newReaper(reaperConfig())
	open := reaperEntry("tmp-b", "reaper", 2, 2*time.Hour)
	open.Open = true
	result, err := r.Reap([]impl.FsEntry{
		reaperEntry("tmp-a", "reaper", 1, 2*time.Hour),
		open,
		reaperEntry("tmp-c", "reaper", 3, 30*time.Minute),
		reaperEntry("tmp-d", "other", 4, 2*time.Hour),
	})
	if err != nil {
		t.Fatalf("Reap() error = %v, want nil", err)
	}
	if len(result.Deleted) != 1 {
		t.Fatalf("Deleted = %+v, want one entry", result.Deleted)
	}
	stats := r.Stats()
	if stats.Scanned != 4 || stats.Candidates != 1 || stats.Deleted != 1 || stats.Skipped != 0 || stats.Open != 1 {
		t.Fatalf("Stats() = %+v, want scanned 4, candidates 1, deleted 1, open 1", stats)
	}
}

func TestSnapshotRestorePreservesState(t *testing.T) {
	cfg := reaperConfig()
	r := newReaper(cfg)
	if _, err := r.Reap([]impl.FsEntry{reaperEntry("tmp-a", "reaper", 1, 2*time.Hour)}); err != nil {
		t.Fatalf("Reap() error = %v, want nil", err)
	}
	before := r.Stats()
	data, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot() error = %v, want nil", err)
	}
	restored := impl.NewTmpReaperIdentityGuard(cfg)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore() error = %v, want nil", err)
	}
	if got := restored.ReclaimName("tmp-z"); got != "tmp-z.reclaim" {
		t.Fatalf("ReclaimName() after restore = %q, want tmp-z.reclaim", got)
	}
	if got := restored.Stats(); got != before {
		t.Fatalf("restored Stats() = %+v, want %+v", got, before)
	}
	plan, err := restored.Plan([]impl.FsEntry{reaperEntry("tmp-a", "reaper", 1, 2*time.Hour)})
	if err != nil {
		t.Fatalf("Plan() after restore error = %v, want nil", err)
	}
	if !reflect.DeepEqual(plan.Candidates, []string{"tmp-a"}) {
		t.Fatalf("Plan() after restore candidates = %+v, want tmp-a", plan.Candidates)
	}
}

func TestRestoreRejectsMalformed(t *testing.T) {
	r := newReaper(reaperConfig())
	if _, err := r.Reap([]impl.FsEntry{reaperEntry("tmp-a", "reaper", 1, 2*time.Hour)}); err != nil {
		t.Fatalf("Reap() error = %v, want nil", err)
	}
	before := r.Stats()
	if err := r.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(nil) error = %v, want ErrBadSnapshot", err)
	}
	if err := r.Restore([]byte("garbage")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(garbage) error = %v, want ErrBadSnapshot", err)
	}
	if got := r.Stats(); got != before {
		t.Fatalf("Stats() after a bad restore = %+v, want %+v", got, before)
	}
}
