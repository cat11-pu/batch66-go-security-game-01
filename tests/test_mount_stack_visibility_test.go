package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch66-go-safety-sys-02"
)

func newMountArbiter(t *testing.T, layers, children int) *impl.MountStackVisibility {
	t.Helper()
	return impl.NewMountStackVisibility(impl.MountConfig{MaxLayersPerPath: layers, MaxChildMounts: children})
}

func mustAttach(t *testing.T, m *impl.MountStackVisibility, path, id string, flags impl.MountFlags) impl.Layer {
	t.Helper()
	layer, err := m.Attach(path, impl.MountSpec{MountID: id, Flags: flags})
	if err != nil {
		t.Fatalf("Attach(%q, %q) failed: %v", path, id, err)
	}
	return layer
}

func mustDetach(t *testing.T, m *impl.MountStackVisibility, path, id string) {
	t.Helper()
	if err := m.Detach(path, id); err != nil {
		t.Fatalf("Detach(%q, %q) failed: %v", path, id, err)
	}
}

func mustResolve(t *testing.T, m *impl.MountStackVisibility, path, mountID, mountPath string) impl.ResolveResult {
	t.Helper()
	result, ok := m.Resolve(path)
	if !ok {
		t.Fatalf("Resolve(%q) reported no mount, want %q", path, mountID)
	}
	if result.MountID != mountID || result.MountPath != mountPath {
		t.Fatalf("Resolve(%q) = %q at %q, want %q at %q", path, result.MountID, result.MountPath, mountID, mountPath)
	}
	return result
}

func TestConfigAndDefaultDepth(t *testing.T) {
	m := newMountArbiter(t, 3, 2)
	cfg := m.Config()
	if cfg.MaxLayersPerPath != 3 || cfg.MaxChildMounts != 2 {
		t.Fatalf("Config() = %+v, want layer bound 3 and child bound 2", cfg)
	}
	d := impl.NewMountStackVisibility(impl.MountConfig{})
	if got := d.Config(); got.MaxLayersPerPath != 1 || got.MaxChildMounts != 0 {
		t.Fatalf("default config = %+v, want one layer and no children", got)
	}
	mustAttach(t, d, "/only", "m-1", impl.MountFlags{ReadOnly: true})
	if _, err := d.Attach("/only", impl.MountSpec{MountID: "m-2"}); !errors.Is(err, impl.ErrStackDepth) {
		t.Fatalf("second attach under default depth error = %v, want ErrStackDepth", err)
	}
}

func TestAttachRejectsMalformedPathsAndSpecs(t *testing.T) {
	m := newMountArbiter(t, 4, 4)
	badPaths := []string{"", "relative/path", "/mnt/../escape", "/mnt/a/", "/mnt//b"}
	for _, path := range badPaths {
		if _, err := m.Attach(path, impl.MountSpec{MountID: "m-1"}); !errors.Is(err, impl.ErrInvalidRequest) {
			t.Fatalf("Attach(%q) error = %v, want ErrInvalidRequest", path, err)
		}
	}
	valid := impl.MountSpec{MountID: "m-1"}
	for _, spec := range []impl.MountSpec{{MountID: ""}, {MountID: "   "}} {
		if _, err := m.Attach("/mnt/a", spec); !errors.Is(err, impl.ErrInvalidRequest) {
			t.Fatalf("Attach with mount id %q error = %v, want ErrInvalidRequest", spec.MountID, err)
		}
	}
	if stats := m.Stats(); stats != (impl.MountStats{}) {
		t.Fatalf("stats after rejected attaches = %+v, want zero", stats)
	}
	if _, ok := m.Resolve("/mnt/a"); ok {
		t.Fatal("rejected attach still has a visible mount")
	}
	mustAttach(t, m, "/mnt/a", valid.MountID, impl.MountFlags{})
}

func TestAttachMakesTopLayerVisible(t *testing.T) {
	m := newMountArbiter(t, 4, 4)
	layer := mustAttach(t, m, "/srv/app", "m-app", impl.MountFlags{ReadOnly: true})
	if layer.MountID != "m-app" || layer.Path != "/srv/app" || layer.Depth != 1 || !layer.Visible {
		t.Fatalf("attached layer = %+v, want visible depth 1 layer m-app", layer)
	}
	if layer.ParentMountID != "" {
		t.Fatalf("top level mount parent = %q, want empty", layer.ParentMountID)
	}
	if _, err := m.UpdateFlags("m-app", impl.MountFlags{ReadOnly: true, NoExec: true}); err != nil {
		t.Fatalf("UpdateFlags failed: %v", err)
	}
	result := mustResolve(t, m, "/srv/app/data/file", "m-app", "/srv/app")
	if result.Depth != 1 || !result.Flags.ReadOnly || !result.Flags.NoExec {
		t.Fatalf("resolved result = %+v, want depth 1 with the updated flags", result)
	}
	if got := m.Depth("/srv/app"); got != 1 {
		t.Fatalf("Depth(/srv/app) = %d, want 1", got)
	}
	info, ok := m.Mount("m-app")
	if !ok || info.MountID != "m-app" || !info.Visible {
		t.Fatalf("Mount(m-app) = %+v/%v, want a visible layer", info, ok)
	}
	if stats := m.Stats(); stats.Paths != 1 || stats.Layers != 1 || stats.Visible != 1 || stats.Hidden != 0 {
		t.Fatalf("stats = %+v, want one visible layer", stats)
	}
}

func TestResolveUsesLongestMountPointAtSegmentBoundary(t *testing.T) {
	m := newMountArbiter(t, 4, 4)
	mustAttach(t, m, "/srv", "m-srv", impl.MountFlags{ReadOnly: true})
	mustAttach(t, m, "/srv/app", "m-app", impl.MountFlags{NoExec: true})
	mustResolve(t, m, "/srv/app/data", "m-app", "/srv/app")
	mustResolve(t, m, "/srv/app", "m-app", "/srv/app")
	mustResolve(t, m, "/srv/appx", "m-srv", "/srv")
	mustResolve(t, m, "/srv", "m-srv", "/srv")
	if _, ok := m.Resolve("/srvx"); ok {
		t.Fatal("Resolve matched /srv for a non-segment path /srvx")
	}
	if _, ok := m.Resolve("/"); ok {
		t.Fatal("Resolve matched an unmounted root path")
	}
}

func TestDetachRevealsPreviousLayerWithItsFlags(t *testing.T) {
	m := newMountArbiter(t, 4, 4)
	mustAttach(t, m, "/data", "m-a", impl.MountFlags{ReadOnly: true})
	mustAttach(t, m, "/data", "m-b", impl.MountFlags{NoExec: true})
	layers := m.Layers("/data")
	if len(layers) != 2 {
		t.Fatalf("Layers(/data) returned %d layers, want 2", len(layers))
	}
	if layers[0].MountID != "m-a" || layers[0].Visible {
		t.Fatalf("bottom layer = %+v, want hidden m-a", layers[0])
	}
	if layers[1].MountID != "m-b" || !layers[1].Visible {
		t.Fatalf("top layer = %+v, want visible m-b", layers[1])
	}
	result := mustResolve(t, m, "/data/file", "m-b", "/data")
	if !result.Flags.NoExec || result.Flags.ReadOnly {
		t.Fatalf("top flags = %+v, want only NoExec", result.Flags)
	}
	mustDetach(t, m, "/data", "m-b")
	revealed := mustResolve(t, m, "/data/file", "m-a", "/data")
	if !revealed.Flags.ReadOnly || revealed.Flags.NoExec {
		t.Fatalf("revealed flags = %+v, want the original ReadOnly flag", revealed.Flags)
	}
	if got := m.Depth("/data"); got != 1 {
		t.Fatalf("Depth(/data) after detach = %d, want 1", got)
	}
	if stats := m.Stats(); stats.Layers != 1 || stats.Visible != 1 || stats.Hidden != 0 {
		t.Fatalf("stats after detach = %+v, want one visible layer", stats)
	}
}

func TestDetachNonTopReportsBusyWithoutChangingStack(t *testing.T) {
	m := newMountArbiter(t, 4, 4)
	mustAttach(t, m, "/stack", "m-a", impl.MountFlags{ReadOnly: true})
	mustAttach(t, m, "/stack", "m-b", impl.MountFlags{NoExec: true})
	mustAttach(t, m, "/stack", "m-c", impl.MountFlags{NoSetID: true})
	for _, id := range []string{"m-a", "m-b"} {
		if err := m.Detach("/stack", id); !errors.Is(err, impl.ErrMountBusy) {
			t.Fatalf("Detach(%q) error = %v, want ErrMountBusy", id, err)
		}
	}
	if got := m.Depth("/stack"); got != 3 {
		t.Fatalf("Depth(/stack) after refused detaches = %d, want 3", got)
	}
	mustResolve(t, m, "/stack/x", "m-c", "/stack")
	mustDetach(t, m, "/stack", "m-c")
	mustDetach(t, m, "/stack", "m-b")
	mustDetach(t, m, "/stack", "m-a")
	if got := m.Depth("/stack"); got != 0 {
		t.Fatalf("Depth(/stack) after full pop = %d, want 0", got)
	}
	if _, ok := m.Resolve("/stack/x"); ok {
		t.Fatal("fully popped path still resolves a mount")
	}
}

func TestDetachUnknownPathAndMismatchedID(t *testing.T) {
	m := newMountArbiter(t, 4, 4)
	if err := m.Detach("/none", "m-x"); !errors.Is(err, impl.ErrMountNotFound) {
		t.Fatalf("Detach on unmounted path error = %v, want ErrMountNotFound", err)
	}
	mustAttach(t, m, "/mnt", "m-a", impl.MountFlags{ReadOnly: true})
	if err := m.Detach("/mnt", "m-ghost"); !errors.Is(err, impl.ErrMountNotFound) {
		t.Fatalf("Detach with unknown id error = %v, want ErrMountNotFound", err)
	}
	if err := m.Detach("/other", "m-a"); !errors.Is(err, impl.ErrMountNotFound) {
		t.Fatalf("Detach on other path error = %v, want ErrMountNotFound", err)
	}
	mustAttach(t, m, "/mnt", "m-b", impl.MountFlags{NoExec: true})
	if err := m.Detach("/mnt", "m-a"); !errors.Is(err, impl.ErrMountBusy) {
		t.Fatalf("Detach of covered layer error = %v, want ErrMountBusy", err)
	}
	mustResolve(t, m, "/mnt/x", "m-b", "/mnt")
	if got := m.Depth("/mnt"); got != 2 {
		t.Fatalf("Depth(/mnt) = %d, want 2", got)
	}
}

func TestStackDepthLimitRejectsWithoutChange(t *testing.T) {
	m := newMountArbiter(t, 2, 4)
	mustAttach(t, m, "/stack", "m-a", impl.MountFlags{ReadOnly: true})
	mustAttach(t, m, "/stack", "m-b", impl.MountFlags{NoExec: true})
	if _, err := m.Attach("/stack", impl.MountSpec{MountID: "m-c"}); !errors.Is(err, impl.ErrStackDepth) {
		t.Fatalf("third attach error = %v, want ErrStackDepth", err)
	}
	if got := m.Depth("/stack"); got != 2 {
		t.Fatalf("Depth(/stack) after depth rejection = %d, want 2", got)
	}
	mustResolve(t, m, "/stack/x", "m-b", "/stack")
	if stats := m.Stats(); stats.Layers != 2 {
		t.Fatalf("stats after depth rejection = %+v, want two layers", stats)
	}
	mustAttach(t, m, "/elsewhere", "m-d", impl.MountFlags{})
	if got := m.Depth("/elsewhere"); got != 1 {
		t.Fatalf("Depth(/elsewhere) = %d, want 1", got)
	}
}

func TestChildMountBelongsToVisibleLayer(t *testing.T) {
	m := newMountArbiter(t, 4, 4)
	mustAttach(t, m, "/opt/app", "p", impl.MountFlags{ReadOnly: true})
	child := mustAttach(t, m, "/opt/app/cache", "c", impl.MountFlags{NoExec: true})
	if child.ParentMountID != "p" {
		t.Fatalf("child parent = %q, want p", child.ParentMountID)
	}
	if child.Depth != 1 {
		t.Fatalf("child stack depth = %d, want 1", child.Depth)
	}
	children := m.Children("p")
	if len(children) != 1 || children[0].MountID != "c" {
		t.Fatalf("Children(p) = %+v, want exactly child c", children)
	}
	mustResolve(t, m, "/opt/app/cache/file", "c", "/opt/app/cache")
	mustResolve(t, m, "/opt/app/bin", "p", "/opt/app")
	stats := m.Stats()
	if stats.Paths != 2 || stats.Layers != 2 || stats.Visible != 2 || stats.Children != 1 {
		t.Fatalf("stats = %+v, want two visible layers and one child", stats)
	}
}

func TestHiddenParentHidesChildrenWithoutUnmounting(t *testing.T) {
	m := newMountArbiter(t, 4, 4)
	mustAttach(t, m, "/opt/app", "p", impl.MountFlags{ReadOnly: true})
	mustAttach(t, m, "/opt/app/cache", "c", impl.MountFlags{NoExec: true})
	mustAttach(t, m, "/opt/app", "b", impl.MountFlags{NoSetID: true})
	result := mustResolve(t, m, "/opt/app/cache/file", "b", "/opt/app")
	if result.Flags.NoSetID != true {
		t.Fatalf("resolve under hidden parent flags = %+v, want the visible parent flags", result.Flags)
	}
	children := m.Children("p")
	if len(children) != 1 || children[0].Visible {
		t.Fatalf("Children(p) while hidden = %+v, want one invisible child", children)
	}
	if stats := m.Stats(); stats.Layers != 3 || stats.Visible != 1 || stats.Hidden != 2 {
		t.Fatalf("stats with hidden parent = %+v, want one visible and two hidden layers", stats)
	}
	mustDetach(t, m, "/opt/app", "b")
	mustResolve(t, m, "/opt/app/cache/file", "c", "/opt/app/cache")
	if children := m.Children("p"); len(children) != 1 || !children[0].Visible {
		t.Fatalf("Children(p) after reveal = %+v, want one visible child", children)
	}
	if stats := m.Stats(); stats.Visible != 2 || stats.Hidden != 1 {
		t.Fatalf("stats after reveal = %+v, want two visible and one hidden", stats)
	}
}

func TestChildMountBudgetRejectsWithoutRegistration(t *testing.T) {
	m := newMountArbiter(t, 4, 2)
	mustAttach(t, m, "/p", "p", impl.MountFlags{})
	mustAttach(t, m, "/p/a", "c1", impl.MountFlags{})
	mustAttach(t, m, "/p/b", "c2", impl.MountFlags{})
	if _, err := m.Attach("/p/c", impl.MountSpec{MountID: "c3"}); !errors.Is(err, impl.ErrChildBudget) {
		t.Fatalf("third child attach error = %v, want ErrChildBudget", err)
	}
	if children := m.Children("p"); len(children) != 2 {
		t.Fatalf("Children(p) = %+v, want two children", children)
	}
	mustResolve(t, m, "/p/c", "p", "/p")
	if stats := m.Stats(); stats.Children != 2 || stats.Paths != 3 {
		t.Fatalf("stats after child rejection = %+v, want two children on three paths", stats)
	}
}

func TestChildAttachesToVisibleTopLayer(t *testing.T) {
	m := newMountArbiter(t, 4, 4)
	mustAttach(t, m, "/opt/app", "p", impl.MountFlags{ReadOnly: true})
	mustAttach(t, m, "/opt/app", "b", impl.MountFlags{NoExec: true})
	child := mustAttach(t, m, "/opt/app/logs", "n", impl.MountFlags{})
	if child.ParentMountID != "b" {
		t.Fatalf("new child parent = %q, want the visible top b", child.ParentMountID)
	}
	if len(m.Children("b")) != 1 || len(m.Children("p")) != 0 {
		t.Fatalf("children split = b:%d p:%d, want the child under b only", len(m.Children("b")), len(m.Children("p")))
	}
	mustResolve(t, m, "/opt/app/logs/x", "n", "/opt/app/logs")
	mustDetach(t, m, "/opt/app", "b")
	mustResolve(t, m, "/opt/app/logs/x", "p", "/opt/app")
	info, ok := m.Mount("n")
	if !ok || info.Visible {
		t.Fatalf("child of popped layer = %+v/%v, want a hidden layer", info, ok)
	}
}

func TestSnapshotRestorePreservesStacksAndChildren(t *testing.T) {
	m := newMountArbiter(t, 4, 4)
	mustAttach(t, m, "/var/lib", "p", impl.MountFlags{ReadOnly: true})
	mustAttach(t, m, "/var/lib/cache", "c", impl.MountFlags{NoExec: true})
	mustAttach(t, m, "/var/lib", "b", impl.MountFlags{ReadOnly: true, NoSetID: true})
	data, err := m.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newMountArbiter(t, 4, 4)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	result := mustResolve(t, restored, "/var/lib/x", "b", "/var/lib")
	if !result.Flags.ReadOnly || !result.Flags.NoSetID {
		t.Fatalf("restored top flags = %+v, want both recorded flags", result.Flags)
	}
	if got := restored.Depth("/var/lib"); got != 2 {
		t.Fatalf("restored depth = %d, want 2", got)
	}
	mustResolve(t, restored, "/var/lib/cache/x", "c", "/var/lib/cache")
	mustDetach(t, restored, "/var/lib", "b")
	mustResolve(t, restored, "/var/lib/x", "p", "/var/lib")
	mustResolve(t, restored, "/var/lib/cache/x", "c", "/var/lib/cache")
	if restored.Stats() != m.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), m.Stats())
	}
}

func TestRestoreRejectsMalformedSnapshotAndKeepsState(t *testing.T) {
	m := newMountArbiter(t, 4, 4)
	mustAttach(t, m, "/mnt", "m-a", impl.MountFlags{ReadOnly: true})
	if err := m.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if err := m.Restore([]byte("not-a-mount-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("garbage restore error = %v, want ErrBadSnapshot", err)
	}
	mustResolve(t, m, "/mnt/x", "m-a", "/mnt")
	if got := m.Depth("/mnt"); got != 1 {
		t.Fatalf("depth after bad restore = %d, want 1", got)
	}
}

func TestConcurrentAttachHonorsDepthLimit(t *testing.T) {
	m := newMountArbiter(t, 4, 4)
	const workers = 32
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, err := m.Attach("/shared", impl.MountSpec{MountID: fmt.Sprintf("m-%02d", n)})
			errs <- err
		}(i)
	}
	wg.Wait()
	close(errs)
	success, depthRejected, other := 0, 0, 0
	for err := range errs {
		switch {
		case err == nil:
			success++
		case errors.Is(err, impl.ErrStackDepth):
			depthRejected++
		default:
			other++
		}
	}
	if success != 4 || depthRejected != workers-4 || other != 0 {
		t.Fatalf("concurrent attach results = success %d, depth %d, other %d; want 4/28/0", success, depthRejected, other)
	}
	if got := m.Depth("/shared"); got != 4 {
		t.Fatalf("Depth(/shared) = %d, want 4", got)
	}
	stats := m.Stats()
	if stats.Paths != 1 || stats.Layers != 4 || stats.Visible != 1 || stats.Hidden != 3 {
		t.Fatalf("stats after concurrent attach = %+v, want one path with four layers", stats)
	}
}
