package task

import (
	"errors"
	"testing"

	impl "gsb/batch66-go-safety-vuln-07"
)

func newFence(cfg impl.FenceConfig) *impl.SymlinkChainFence {
	return impl.NewSymlinkChainFence(cfg)
}

func mustRoot(t *testing.T, f *impl.SymlinkChainFence, root string) {
	t.Helper()
	if err := f.RegisterRoot(root); err != nil {
		t.Fatalf("RegisterRoot(%q) error = %v, want nil", root, err)
	}
}

func mustLink(t *testing.T, f *impl.SymlinkChainFence, path, target string) {
	t.Helper()
	if err := f.AddLink(path, target); err != nil {
		t.Fatalf("AddLink(%q, %q) error = %v, want nil", path, target, err)
	}
}

func TestNewFenceConfigAndStats(t *testing.T) {
	f := newFence(impl.FenceConfig{MaxExpansions: 8, MaxSegments: 16, MaxTargetBytes: 64})
	if got := f.Config(); got.MaxExpansions != 8 || got.MaxSegments != 16 || got.MaxTargetBytes != 64 {
		t.Fatalf("Config() = %+v, want the construction budgets", got)
	}
	mustRoot(t, f, "/srv/app")
	if stats := f.Stats(); stats.Roots != 1 || stats.Links != 0 {
		t.Fatalf("Stats() = %+v, want one root", stats)
	}
}

func TestRegisterRootNormalizesAndResolveWithin(t *testing.T) {
	f := newFence(impl.FenceConfig{MaxExpansions: 8, MaxSegments: 16, MaxTargetBytes: 64})
	mustRoot(t, f, "/srv/app/")
	roots := f.Roots()
	if len(roots) != 1 || roots[0] != "/srv/app" {
		t.Fatalf("Roots() = %+v, want the normalized root", roots)
	}
	if err := f.RegisterRoot("/srv/app"); err != nil {
		t.Fatalf("duplicate RegisterRoot() error = %v, want nil", err)
	}
	if len(f.Roots()) != 1 {
		t.Fatalf("Roots() = %+v, want one deduplicated root", f.Roots())
	}
	got, err := f.ResolveWithin("/srv/app", "x/y")
	if err != nil {
		t.Fatalf("ResolveWithin() error = %v, want nil", err)
	}
	if got.Path != "/srv/app/x/y" || got.Depth != 3 {
		t.Fatalf("ResolveWithin() = %+v, want /srv/app/x/y with depth 3", got)
	}
	if _, err := f.ResolveWithin("/srv/app", "../other"); !errors.Is(err, impl.ErrOutsideRoot) {
		t.Fatalf("escaping ResolveWithin() error = %v, want ErrOutsideRoot", err)
	}
}

func TestResolvePlainPath(t *testing.T) {
	f := newFence(impl.FenceConfig{MaxExpansions: 8, MaxSegments: 16, MaxTargetBytes: 64})
	mustRoot(t, f, "/srv/app")
	got, err := f.Resolve("/srv/app/a/b")
	if err != nil {
		t.Fatalf("Resolve() error = %v, want nil", err)
	}
	if got.Path != "/srv/app/a/b" || got.Expansions != 0 || got.Depth != 4 {
		t.Fatalf("Resolve() = %+v, want /srv/app/a/b with no expansion and depth 4", got)
	}
	if stats := f.Stats(); stats.Resolved != 1 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want one resolution", stats)
	}
}

func TestResolveFoldsDotSegments(t *testing.T) {
	f := newFence(impl.FenceConfig{MaxExpansions: 8, MaxSegments: 16, MaxTargetBytes: 64})
	mustRoot(t, f, "/srv/app")
	got, err := f.Resolve("/srv/app/./a/../b")
	if err != nil {
		t.Fatalf("Resolve() error = %v, want nil", err)
	}
	if got.Path != "/srv/app/b" || got.Depth != 3 {
		t.Fatalf("Resolve() = %+v, want /srv/app/b with depth 3", got)
	}
}

func TestResolveRejectsOutsideRoot(t *testing.T) {
	f := newFence(impl.FenceConfig{MaxExpansions: 8, MaxSegments: 16, MaxTargetBytes: 64})
	mustRoot(t, f, "/srv/app")
	got, err := f.Resolve("/srv/other/x")
	if !errors.Is(err, impl.ErrOutsideRoot) {
		t.Fatalf("Resolve() error = %v, want ErrOutsideRoot", err)
	}
	if got.Path != "" || got.Expansions != 0 || got.Depth != 0 {
		t.Fatalf("Resolve() = %+v, want the zero result", got)
	}
	if stats := f.Stats(); stats.Rejected != 1 || stats.Resolved != 0 {
		t.Fatalf("Stats() = %+v, want one rejection", stats)
	}
}

func TestResolveRejectsParentEscape(t *testing.T) {
	f := newFence(impl.FenceConfig{MaxExpansions: 8, MaxSegments: 16, MaxTargetBytes: 64})
	mustRoot(t, f, "/srv/app")
	if _, err := f.Resolve("/srv/app/../other"); !errors.Is(err, impl.ErrOutsideRoot) {
		t.Fatalf("parent escape error = %v, want ErrOutsideRoot", err)
	}
	if _, err := f.Resolve("/srv/app/a/../../etc"); !errors.Is(err, impl.ErrOutsideRoot) {
		t.Fatalf("deep parent escape error = %v, want ErrOutsideRoot", err)
	}
}

func TestAddLinkValidatesTarget(t *testing.T) {
	f := newFence(impl.FenceConfig{MaxExpansions: 8, MaxSegments: 16, MaxTargetBytes: 8})
	if err := f.AddLink("/srv/app/l1", ""); !errors.Is(err, impl.ErrInvalidPath) {
		t.Fatalf("empty target error = %v, want ErrInvalidPath", err)
	}
	if err := f.AddLink("/srv/app/l1", "0123456789"); !errors.Is(err, impl.ErrTargetTooLong) {
		t.Fatalf("long target error = %v, want ErrTargetTooLong", err)
	}
	if err := f.AddLink("/srv/app/l1", "ok"); err != nil {
		t.Fatalf("valid AddLink() error = %v, want nil", err)
	}
	if stats := f.Stats(); stats.Links != 1 {
		t.Fatalf("Stats().Links = %d, want 1", stats.Links)
	}
}

func TestAddLinkDuplicateAndRemove(t *testing.T) {
	f := newFence(impl.FenceConfig{MaxExpansions: 8, MaxSegments: 16, MaxTargetBytes: 64})
	mustLink(t, f, "/srv/app/l1", "sub")
	if err := f.AddLink("/srv/app/l1", "other"); !errors.Is(err, impl.ErrLinkExists) {
		t.Fatalf("duplicate AddLink() error = %v, want ErrLinkExists", err)
	}
	if err := f.RemoveLink("/srv/app/l1"); err != nil {
		t.Fatalf("RemoveLink() error = %v, want nil", err)
	}
	if err := f.RemoveLink("/srv/app/l1"); !errors.Is(err, impl.ErrInvalidPath) {
		t.Fatalf("unknown RemoveLink() error = %v, want ErrInvalidPath", err)
	}
	if stats := f.Stats(); stats.Links != 0 {
		t.Fatalf("Stats().Links = %d, want 0", stats.Links)
	}
}

func TestResolveRelativeLinkTarget(t *testing.T) {
	f := newFence(impl.FenceConfig{MaxExpansions: 8, MaxSegments: 16, MaxTargetBytes: 64})
	mustRoot(t, f, "/srv/app")
	mustLink(t, f, "/srv/app/link", "sub/target")
	got, err := f.Resolve("/srv/app/link")
	if err != nil {
		t.Fatalf("Resolve() error = %v, want nil", err)
	}
	if got.Path != "/srv/app/sub/target" || got.Expansions != 1 || got.Depth != 4 {
		t.Fatalf("Resolve() = %+v, want /srv/app/sub/target with one expansion", got)
	}
}

func TestResolveAbsoluteLinkTarget(t *testing.T) {
	f := newFence(impl.FenceConfig{MaxExpansions: 8, MaxSegments: 16, MaxTargetBytes: 64})
	mustRoot(t, f, "/srv/app")
	mustLink(t, f, "/srv/app/abs", "/srv/app/data/file")
	got, err := f.Resolve("/srv/app/abs")
	if err != nil {
		t.Fatalf("Resolve() error = %v, want nil", err)
	}
	if got.Path != "/srv/app/data/file" || got.Expansions != 1 {
		t.Fatalf("Resolve() = %+v, want /srv/app/data/file with one expansion", got)
	}
}

func TestResolveChainExpansion(t *testing.T) {
	f := newFence(impl.FenceConfig{MaxExpansions: 8, MaxSegments: 16, MaxTargetBytes: 64})
	mustRoot(t, f, "/srv/app")
	mustLink(t, f, "/srv/app/a", "b")
	mustLink(t, f, "/srv/app/b", "c/file")
	got, err := f.Resolve("/srv/app/a")
	if err != nil {
		t.Fatalf("Resolve() error = %v, want nil", err)
	}
	if got.Path != "/srv/app/c/file" || got.Expansions != 2 {
		t.Fatalf("Resolve() = %+v, want /srv/app/c/file with two expansions", got)
	}
}

func TestResolveDetectsCycle(t *testing.T) {
	f := newFence(impl.FenceConfig{MaxExpansions: 8, MaxSegments: 16, MaxTargetBytes: 64})
	mustRoot(t, f, "/srv/app")
	mustLink(t, f, "/srv/app/a", "b")
	mustLink(t, f, "/srv/app/b", "a")
	got, err := f.Resolve("/srv/app/a")
	if !errors.Is(err, impl.ErrCycle) {
		t.Fatalf("Resolve() error = %v, want ErrCycle", err)
	}
	if got.Path != "" {
		t.Fatalf("Resolve() = %+v, want no path on a cycle", got)
	}
}

func TestResolveHonorsExpansionBudget(t *testing.T) {
	f := newFence(impl.FenceConfig{MaxExpansions: 1, MaxSegments: 16, MaxTargetBytes: 64})
	mustRoot(t, f, "/srv/app")
	mustLink(t, f, "/srv/app/a", "b")
	mustLink(t, f, "/srv/app/b", "c/file")
	if _, err := f.Resolve("/srv/app/a"); !errors.Is(err, impl.ErrExpansionBudget) {
		t.Fatalf("Resolve() error = %v, want ErrExpansionBudget", err)
	}
}

func TestResolveHonorsSegmentBudget(t *testing.T) {
	f := newFence(impl.FenceConfig{MaxExpansions: 8, MaxSegments: 2, MaxTargetBytes: 64})
	mustRoot(t, f, "/srv/app")
	if _, err := f.Resolve("/srv/app/a/b/c"); !errors.Is(err, impl.ErrPathTooDeep) {
		t.Fatalf("Resolve() error = %v, want ErrPathTooDeep", err)
	}
}

func TestSnapshotRestoreAndStats(t *testing.T) {
	cfg := impl.FenceConfig{MaxExpansions: 8, MaxSegments: 16, MaxTargetBytes: 64}
	f := newFence(cfg)
	mustRoot(t, f, "/srv/app")
	mustLink(t, f, "/srv/app/link", "data/file")
	first, err := f.Resolve("/srv/app/link")
	if err != nil {
		t.Fatalf("Resolve() error = %v, want nil", err)
	}
	data, err := f.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot() error = %v, want nil", err)
	}
	restored := newFence(cfg)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore() error = %v, want nil", err)
	}
	if roots := restored.Roots(); len(roots) != 1 || roots[0] != "/srv/app" {
		t.Fatalf("restored Roots() = %+v, want the registered root", roots)
	}
	second, err := restored.Resolve("/srv/app/link")
	if err != nil {
		t.Fatalf("Resolve() after restore error = %v, want nil", err)
	}
	if second != first {
		t.Fatalf("Resolve() after restore = %+v, want %+v", second, first)
	}
	if err := restored.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(nil) error = %v, want ErrBadSnapshot", err)
	}
	if roots := restored.Roots(); len(roots) != 1 {
		t.Fatalf("Roots() after a bad restore = %+v, want one root", roots)
	}
}
