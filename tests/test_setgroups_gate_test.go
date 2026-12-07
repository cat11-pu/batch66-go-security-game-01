package task

import (
	"errors"
	"reflect"
	"testing"

	impl "gsb/batch66-go-safety-sys-09"
)

func newSetgroupsGate(maxEntries int, maxRange uint32) *impl.SetgroupsGate {
	return impl.NewSetgroupsGate(impl.GateConfig{
		MaxMapEntries:  maxEntries,
		MaxRangeLength: maxRange,
	})
}

func mustNamespace(t *testing.T, g *impl.SetgroupsGate, nsID, parentID string) impl.Namespace {
	t.Helper()
	ns, err := g.CreateNamespace(nsID, parentID)
	if err != nil {
		t.Fatalf("CreateNamespace(%q, %q) failed: %v", nsID, parentID, err)
	}
	return ns
}

func mustDisableSetgroups(t *testing.T, g *impl.SetgroupsGate, nsID string) {
	t.Helper()
	if err := g.DisableSetgroups(nsID); err != nil {
		t.Fatalf("DisableSetgroups(%q) failed: %v", nsID, err)
	}
}

func mustWriteUIDMap(t *testing.T, g *impl.SetgroupsGate, nsID string, entries []impl.IDMap) {
	t.Helper()
	if err := g.WriteUIDMap(nsID, entries); err != nil {
		t.Fatalf("WriteUIDMap(%q) failed: %v", nsID, err)
	}
}

func mustWriteGIDMap(t *testing.T, g *impl.SetgroupsGate, nsID string, entries []impl.IDMap) {
	t.Helper()
	if err := g.WriteGIDMap(nsID, entries); err != nil {
		t.Fatalf("WriteGIDMap(%q) failed: %v", nsID, err)
	}
}

func idRange(inside, outside, length uint32) impl.IDMap {
	return impl.IDMap{Inside: inside, Outside: outside, Length: length}
}

func TestCreateNamespaceValidatesTree(t *testing.T) {
	g := newSetgroupsGate(4, 100)
	if _, err := g.CreateNamespace("", ""); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank namespace error = %v, want ErrInvalidRequest", err)
	}
	if _, err := g.CreateNamespace("ns-a", "ns-ghost"); !errors.Is(err, impl.ErrNamespaceNotFound) {
		t.Fatalf("unknown parent error = %v, want ErrNamespaceNotFound", err)
	}
	root := mustNamespace(t, g, "host-ns", "")
	if root.Parent != "" || root.SetgroupsDisabled || root.UIDMapped || root.GIDMapped {
		t.Fatalf("new root = %+v, want an unmapped namespace with no parent", root)
	}
	if _, err := g.CreateNamespace("host-ns", ""); !errors.Is(err, impl.ErrNamespaceExists) {
		t.Fatalf("duplicate namespace error = %v, want ErrNamespaceExists", err)
	}
	child := mustNamespace(t, g, "child-ns", "host-ns")
	if child.Parent != "host-ns" || child.ID != "child-ns" {
		t.Fatalf("child namespace = %+v, want child-ns under host-ns", child)
	}
	if _, err := g.Namespace("ns-ghost"); !errors.Is(err, impl.ErrNamespaceNotFound) {
		t.Fatalf("lookup of unknown namespace error = %v, want ErrNamespaceNotFound", err)
	}
}

func TestGIDMapRequiresDisabledSetgroups(t *testing.T) {
	g := newSetgroupsGate(4, 100)
	mustNamespace(t, g, "host-ns", "")
	if err := g.WriteGIDMap("host-ns", []impl.IDMap{idRange(0, 1000, 10)}); !errors.Is(err, impl.ErrSetgroupsNotDisabled) {
		t.Fatalf("gid map before disable error = %v, want ErrSetgroupsNotDisabled", err)
	}
	maps, err := g.GIDMap("host-ns")
	if err != nil || len(maps) != 0 {
		t.Fatalf("gid maps after rejection = %+v/%v, want empty", maps, err)
	}
	ns, err := g.Namespace("host-ns")
	if err != nil || ns.GIDMapped || ns.SetgroupsDisabled {
		t.Fatalf("namespace after rejection = %+v/%v, want no marker and no gid map", ns, err)
	}
	if id, ok := g.ToHost("host-ns", 0, impl.KindGID); ok || id != impl.OverflowID {
		t.Fatalf("gid conversion after rejection = %d/%v, want overflow", id, ok)
	}
}

func TestDisableMarkerAllowsGIDMapExactlyOnce(t *testing.T) {
	g := newSetgroupsGate(4, 100)
	mustNamespace(t, g, "host-ns", "")
	mustDisableSetgroups(t, g, "host-ns")
	if disabled, err := g.SetgroupsDisabled("host-ns"); err != nil || !disabled {
		t.Fatalf("disabled marker = %v/%v, want true", disabled, err)
	}
	if err := g.DisableSetgroups("host-ns"); err != nil {
		t.Fatalf("repeated disable failed: %v", err)
	}
	want := []impl.IDMap{idRange(0, 1000, 10), idRange(100, 3000, 5)}
	mustWriteGIDMap(t, g, "host-ns", want)
	maps, err := g.GIDMap("host-ns")
	if err != nil || !reflect.DeepEqual(maps, want) {
		t.Fatalf("gid maps = %+v/%v, want %+v", maps, err, want)
	}
	if err := g.WriteGIDMap("host-ns", []impl.IDMap{idRange(500, 9000, 1)}); !errors.Is(err, impl.ErrMapAlreadyWritten) {
		t.Fatalf("second gid map error = %v, want ErrMapAlreadyWritten", err)
	}
	if maps, err := g.GIDMap("host-ns"); err != nil || !reflect.DeepEqual(maps, want) {
		t.Fatalf("gid maps after second write = %+v/%v, want the first maps", maps, err)
	}
}

func TestEnableSetgroupsBeforeDisableIsNoop(t *testing.T) {
	g := newSetgroupsGate(4, 100)
	mustNamespace(t, g, "host-ns", "")
	if err := g.EnableSetgroups("host-ns"); err != nil {
		t.Fatalf("enable on a fresh namespace failed: %v", err)
	}
	if disabled, err := g.SetgroupsDisabled("host-ns"); err != nil || disabled {
		t.Fatalf("disabled marker after noop enable = %v/%v, want false", disabled, err)
	}
	if err := g.EnableSetgroups("ns-ghost"); !errors.Is(err, impl.ErrNamespaceNotFound) {
		t.Fatalf("enable on unknown namespace error = %v, want ErrNamespaceNotFound", err)
	}
}

func TestUIDMapIsIndependentOfSetgroups(t *testing.T) {
	g := newSetgroupsGate(4, 100)
	mustNamespace(t, g, "host-ns", "")
	want := []impl.IDMap{idRange(0, 1000, 10)}
	mustWriteUIDMap(t, g, "host-ns", want)
	maps, err := g.UIDMap("host-ns")
	if err != nil || !reflect.DeepEqual(maps, want) {
		t.Fatalf("uid maps = %+v/%v, want %+v", maps, err, want)
	}
	if err := g.WriteUIDMap("host-ns", []impl.IDMap{idRange(0, 2000, 1)}); !errors.Is(err, impl.ErrMapAlreadyWritten) {
		t.Fatalf("second uid map error = %v, want ErrMapAlreadyWritten", err)
	}
	gidMaps, err := g.GIDMap("host-ns")
	if err != nil || len(gidMaps) != 0 {
		t.Fatalf("gid maps alongside uid map = %+v/%v, want empty", gidMaps, err)
	}
	ns, err := g.Namespace("host-ns")
	if err != nil || !ns.UIDMapped || ns.GIDMapped || ns.SetgroupsDisabled {
		t.Fatalf("namespace after uid map = %+v/%v, want only the uid map", ns, err)
	}
}

func TestInvalidMapLeavesNoPartialContent(t *testing.T) {
	g := newSetgroupsGate(4, 100)
	mustNamespace(t, g, "host-ns", "")
	mustDisableSetgroups(t, g, "host-ns")
	cases := [][]impl.IDMap{
		{},
		{idRange(0, 0, 0)},
		{idRange(^uint32(0)-1, 0, 3)},
		{idRange(0, ^uint32(0)-1, 3)},
		{idRange(0, 0, 10), idRange(5, 100, 10)},
		{idRange(0, 0, 10), idRange(100, 5, 10)},
	}
	for index, entries := range cases {
		if err := g.WriteGIDMap("host-ns", entries); !errors.Is(err, impl.ErrInvalidMap) {
			t.Fatalf("case %d error = %v, want ErrInvalidMap", index, err)
		}
		maps, err := g.GIDMap("host-ns")
		if err != nil || len(maps) != 0 {
			t.Fatalf("case %d left maps %+v/%v, want empty", index, maps, err)
		}
	}
	want := []impl.IDMap{idRange(0, 1000, 10)}
	mustWriteGIDMap(t, g, "host-ns", want)
	if maps, err := g.GIDMap("host-ns"); err != nil || !reflect.DeepEqual(maps, want) {
		t.Fatalf("valid map after failures = %+v/%v, want %+v", maps, err, want)
	}
}

func TestMapBudgetCapsEntryCountAndRangeLength(t *testing.T) {
	g := newSetgroupsGate(2, 10)
	mustNamespace(t, g, "host-ns", "")
	mustDisableSetgroups(t, g, "host-ns")
	tooMany := []impl.IDMap{idRange(0, 0, 1), idRange(10, 10, 1), idRange(20, 20, 1)}
	if err := g.WriteGIDMap("host-ns", tooMany); !errors.Is(err, impl.ErrMapBudget) {
		t.Fatalf("too many ranges error = %v, want ErrMapBudget", err)
	}
	if err := g.WriteGIDMap("host-ns", []impl.IDMap{idRange(0, 0, 11)}); !errors.Is(err, impl.ErrMapBudget) {
		t.Fatalf("long range error = %v, want ErrMapBudget", err)
	}
	if maps, err := g.GIDMap("host-ns"); err != nil || len(maps) != 0 {
		t.Fatalf("gid maps after budget rejections = %+v/%v, want empty", maps, err)
	}
	want := []impl.IDMap{idRange(0, 0, 10), idRange(20, 20, 10)}
	mustWriteGIDMap(t, g, "host-ns", want)
	if maps, err := g.GIDMap("host-ns"); err != nil || !reflect.DeepEqual(maps, want) {
		t.Fatalf("gid maps at budget = %+v/%v, want %+v", maps, err, want)
	}
}

func TestSecondMapWriteKeepsFirstContent(t *testing.T) {
	g := newSetgroupsGate(4, 100)
	mustNamespace(t, g, "host-ns", "")
	mustDisableSetgroups(t, g, "host-ns")
	first := []impl.IDMap{idRange(0, 1000, 10)}
	mustWriteGIDMap(t, g, "host-ns", first)
	if err := g.WriteGIDMap("host-ns", []impl.IDMap{idRange(50, 2000, 10)}); !errors.Is(err, impl.ErrMapAlreadyWritten) {
		t.Fatalf("replacement write error = %v, want ErrMapAlreadyWritten", err)
	}
	maps, err := g.GIDMap("host-ns")
	if err != nil || !reflect.DeepEqual(maps, first) {
		t.Fatalf("gid maps after replacement attempt = %+v/%v, want %+v", maps, err, first)
	}
}

func TestToHostMapsSingleLayer(t *testing.T) {
	g := newSetgroupsGate(4, 100)
	mustNamespace(t, g, "host-ns", "")
	mustWriteUIDMap(t, g, "host-ns", []impl.IDMap{idRange(0, 1000, 10)})
	for inside, wantHost := range map[uint32]uint32{0: 1000, 5: 1005, 9: 1009} {
		host, ok := g.ToHost("host-ns", inside, impl.KindUID)
		if !ok || host != wantHost {
			t.Fatalf("ToHost(%d) = %d/%v, want %d/true", inside, host, ok, wantHost)
		}
	}
	if host, ok := g.ToHost("host-ns", 10, impl.KindUID); ok || host != impl.OverflowID {
		t.Fatalf("ToHost outside the range = %d/%v, want overflow", host, ok)
	}
	if host, ok := g.ToHost("host-ns", 0, impl.KindGID); ok || host != impl.OverflowID {
		t.Fatalf("gid conversion without a gid map = %d/%v, want overflow", host, ok)
	}
}

func TestToHostUnmappedIDDoesNotFallBackToHostValue(t *testing.T) {
	g := newSetgroupsGate(4, 100)
	mustNamespace(t, g, "host-ns", "")
	mustWriteUIDMap(t, g, "host-ns", []impl.IDMap{idRange(0, 0, 10)})
	if host, ok := g.ToHost("host-ns", 42, impl.KindUID); ok || host != impl.OverflowID {
		t.Fatalf("unmapped id = %d/%v, want overflow", host, ok)
	}
	if host, ok := g.ToHost("host-ns", impl.OverflowID, impl.KindUID); ok || host != impl.OverflowID {
		t.Fatalf("overflow id conversion = %d/%v, want overflow without a host fallback", host, ok)
	}
	if _, ok := g.ToHost("ns-ghost", 1, impl.KindUID); ok {
		t.Fatal("unknown namespace conversion reported success")
	}
}

func TestToHostConvertsNestedNamespaces(t *testing.T) {
	g := newSetgroupsGate(4, 100)
	mustNamespace(t, g, "host-ns", "")
	mustNamespace(t, g, "child-ns", "host-ns")
	mustWriteUIDMap(t, g, "host-ns", []impl.IDMap{idRange(0, 1000, 10)})
	mustWriteUIDMap(t, g, "child-ns", []impl.IDMap{idRange(0, 0, 10)})
	if host, ok := g.ToHost("child-ns", 5, impl.KindUID); !ok || host != 1005 {
		t.Fatalf("nested ToHost(5) = %d/%v, want 1005/true", host, ok)
	}
	if host, ok := g.ToHost("child-ns", 0, impl.KindUID); !ok || host != 1000 {
		t.Fatalf("nested ToHost(0) = %d/%v, want 1000/true", host, ok)
	}
}

func TestToHostWalksThreeNestedLayers(t *testing.T) {
	g := newSetgroupsGate(4, 100)
	mustNamespace(t, g, "host-ns", "")
	mustNamespace(t, g, "child-ns", "host-ns")
	mustNamespace(t, g, "grandchild-ns", "child-ns")
	mustWriteUIDMap(t, g, "host-ns", []impl.IDMap{idRange(0, 1000, 100)})
	mustWriteUIDMap(t, g, "child-ns", []impl.IDMap{idRange(100, 0, 100)})
	mustWriteUIDMap(t, g, "grandchild-ns", []impl.IDMap{idRange(0, 100, 100)})
	if host, ok := g.ToHost("grandchild-ns", 5, impl.KindUID); !ok || host != 1005 {
		t.Fatalf("three-layer ToHost(5) = %d/%v, want 1005/true", host, ok)
	}
}

func TestMapWriteKeepsExistingProcessCredentials(t *testing.T) {
	g := newSetgroupsGate(4, 100)
	mustNamespace(t, g, "host-ns", "")
	mustDisableSetgroups(t, g, "host-ns")
	if err := g.AddProcess("host-ns", "pid-1", impl.Credential{UID: 1000, GID: 2000}); err != nil {
		t.Fatalf("AddProcess failed: %v", err)
	}
	mustWriteGIDMap(t, g, "host-ns", []impl.IDMap{idRange(0, 5000, 10)})
	cred, ok := g.Credential("pid-1")
	if !ok || cred != (impl.Credential{UID: 1000, GID: 2000}) {
		t.Fatalf("credential after map write = %+v/%v, want 1000/2000", cred, ok)
	}
	if err := g.AddProcess("host-ns", "pid-1", impl.Credential{}); !errors.Is(err, impl.ErrProcessExists) {
		t.Fatalf("duplicate process error = %v, want ErrProcessExists", err)
	}
	if err := g.AddProcess("ns-ghost", "pid-2", impl.Credential{}); !errors.Is(err, impl.ErrNamespaceNotFound) {
		t.Fatalf("process in unknown namespace error = %v, want ErrNamespaceNotFound", err)
	}
	if _, ok := g.Credential("pid-ghost"); ok {
		t.Fatal("unknown process reported credentials")
	}
}

func TestStatsCountNamespacesMapsAndProcesses(t *testing.T) {
	g := newSetgroupsGate(4, 100)
	mustNamespace(t, g, "host-ns", "")
	mustNamespace(t, g, "child-ns", "host-ns")
	mustDisableSetgroups(t, g, "host-ns")
	mustWriteUIDMap(t, g, "host-ns", []impl.IDMap{idRange(0, 1000, 10)})
	mustWriteGIDMap(t, g, "host-ns", []impl.IDMap{idRange(0, 2000, 10)})
	mustWriteUIDMap(t, g, "child-ns", []impl.IDMap{idRange(0, 0, 10)})
	if err := g.AddProcess("host-ns", "pid-1", impl.Credential{UID: 1, GID: 2}); err != nil {
		t.Fatalf("AddProcess(host-ns) failed: %v", err)
	}
	if err := g.AddProcess("child-ns", "pid-2", impl.Credential{UID: 3, GID: 4}); err != nil {
		t.Fatalf("AddProcess(child-ns) failed: %v", err)
	}
	stats := g.Stats()
	if stats.Namespaces != 2 || stats.UIDMaps != 2 || stats.GIDMaps != 1 || stats.Disabled != 1 || stats.Processes != 2 {
		t.Fatalf("stats = %+v, want two namespaces, two uid maps, one gid map, one marker and two processes", stats)
	}
}

func TestSnapshotRestorePreservesGateState(t *testing.T) {
	g := newSetgroupsGate(4, 100)
	mustNamespace(t, g, "host-ns", "")
	mustNamespace(t, g, "child-ns", "host-ns")
	mustDisableSetgroups(t, g, "host-ns")
	mustWriteUIDMap(t, g, "host-ns", []impl.IDMap{idRange(0, 1000, 10)})
	mustWriteGIDMap(t, g, "host-ns", []impl.IDMap{idRange(0, 2000, 10)})
	mustWriteUIDMap(t, g, "child-ns", []impl.IDMap{idRange(0, 0, 10)})
	if err := g.AddProcess("host-ns", "pid-1", impl.Credential{UID: 1000, GID: 2000}); err != nil {
		t.Fatalf("AddProcess failed: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newSetgroupsGate(4, 100)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != g.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), g.Config())
	}
	if disabled, err := restored.SetgroupsDisabled("host-ns"); err != nil || !disabled {
		t.Fatalf("restored disable marker = %v/%v, want true", disabled, err)
	}
	uidMaps, err := restored.UIDMap("host-ns")
	if err != nil || !reflect.DeepEqual(uidMaps, []impl.IDMap{idRange(0, 1000, 10)}) {
		t.Fatalf("restored uid maps = %+v/%v, want 0->1000", uidMaps, err)
	}
	gidMaps, err := restored.GIDMap("host-ns")
	if err != nil || !reflect.DeepEqual(gidMaps, []impl.IDMap{idRange(0, 2000, 10)}) {
		t.Fatalf("restored gid maps = %+v/%v, want 0->2000", gidMaps, err)
	}
	if host, ok := restored.ToHost("child-ns", 5, impl.KindUID); !ok || host != 1005 {
		t.Fatalf("restored nested conversion = %d/%v, want 1005", host, ok)
	}
	cred, ok := restored.Credential("pid-1")
	if !ok || cred != (impl.Credential{UID: 1000, GID: 2000}) {
		t.Fatalf("restored credential = %+v/%v, want 1000/2000", cred, ok)
	}
	if restored.Stats() != g.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), g.Stats())
	}
	before := restored.Stats()
	if err := restored.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := restored.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if after := restored.Stats(); after != before {
		t.Fatalf("stats after rejected restore = %+v, want %+v", after, before)
	}
}
