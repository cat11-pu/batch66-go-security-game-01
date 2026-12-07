package task

import (
	"errors"
	"reflect"
	"testing"

	impl "gsb/batch66-go-safety-net-07"
)

func newResolver() *impl.CnameChainResolver {
	return impl.NewCnameChainResolver(impl.ResolverConfig{MaxDepth: 4, MaxRecords: 32})
}

func mustZone(t *testing.T, r *impl.CnameChainResolver, name string, targets ...string) {
	t.Helper()
	if err := r.AddZone(name, targets); err != nil {
		t.Fatalf("AddZone(%q) failed: %v", name, err)
	}
}

func mustRecord(t *testing.T, r *impl.CnameChainResolver, rec impl.Record) {
	t.Helper()
	if err := r.AddRecord(rec); err != nil {
		t.Fatalf("AddRecord(%+v) failed: %v", rec, err)
	}
}

func baseResolver(t *testing.T) *impl.CnameChainResolver {
	t.Helper()
	r := newResolver()
	mustZone(t, r, "alpha.test")
	mustZone(t, r, "beta.test")
	mustZone(t, r, "sub.alpha.test")
	return r
}

func TestAddZoneValidatesAndRejectsDuplicates(t *testing.T) {
	r := newResolver()
	if err := r.AddZone("", nil); !errors.Is(err, impl.ErrInvalidInput) {
		t.Fatalf("blank zone error = %v, want ErrInvalidInput", err)
	}
	mustZone(t, r, "alpha.test")
	if err := r.AddZone("alpha.test", nil); !errors.Is(err, impl.ErrZoneExists) {
		t.Fatalf("duplicate zone error = %v, want ErrZoneExists", err)
	}
	if stats := r.Stats(); stats.Zones != 1 {
		t.Fatalf("zone count = %d, want 1", stats.Zones)
	}
}

func TestAddRecordValidatesZoneAndType(t *testing.T) {
	r := baseResolver(t)
	if err := r.AddRecord(impl.Record{Name: "host.missing.test", Zone: "missing.test", Type: "A", Target: "10.0.0.1"}); !errors.Is(err, impl.ErrZoneNotFound) {
		t.Fatalf("unknown zone error = %v, want ErrZoneNotFound", err)
	}
	if err := r.AddRecord(impl.Record{Name: "", Zone: "alpha.test", Type: "A", Target: "10.0.0.1"}); !errors.Is(err, impl.ErrInvalidInput) {
		t.Fatalf("blank name error = %v, want ErrInvalidInput", err)
	}
	if err := r.AddRecord(impl.Record{Name: "host.alpha.test", Zone: "alpha.test", Type: "MX", Target: "10.0.0.1"}); !errors.Is(err, impl.ErrInvalidInput) {
		t.Fatalf("unsupported type error = %v, want ErrInvalidInput", err)
	}
	if err := r.AddRecord(impl.Record{Name: "host.beta.test", Zone: "alpha.test", Type: "A", Target: "10.0.0.1"}); !errors.Is(err, impl.ErrInvalidInput) {
		t.Fatalf("name outside zone error = %v, want ErrInvalidInput", err)
	}
	if err := r.AddRecord(impl.Record{Name: "host.alpha.test", Zone: "alpha.test", Type: "A", Target: ""}); !errors.Is(err, impl.ErrInvalidInput) {
		t.Fatalf("empty target error = %v, want ErrInvalidInput", err)
	}
	mustRecord(t, r, impl.Record{Name: "host.alpha.test", Zone: "alpha.test", Type: "a", Target: "10.0.0.1"})
	if stats := r.Stats(); stats.Records != 1 {
		t.Fatalf("record count = %d, want 1", stats.Records)
	}
}

func TestAddRecordRejectsDuplicateAndMixedCNAME(t *testing.T) {
	r := baseResolver(t)
	addr := impl.Record{Name: "host.alpha.test", Zone: "alpha.test", Type: "A", Target: "10.0.0.1"}
	mustRecord(t, r, addr)
	if err := r.AddRecord(addr); !errors.Is(err, impl.ErrRecordExists) {
		t.Fatalf("duplicate record error = %v, want ErrRecordExists", err)
	}
	if err := r.AddRecord(impl.Record{Name: "host.alpha.test", Zone: "alpha.test", Type: "CNAME", Target: "origin.alpha.test"}); !errors.Is(err, impl.ErrRecordExists) {
		t.Fatalf("CNAME beside address error = %v, want ErrRecordExists", err)
	}
	mustRecord(t, r, impl.Record{Name: "alias.alpha.test", Zone: "alpha.test", Type: "CNAME", Target: "origin.alpha.test"})
	if err := r.AddRecord(impl.Record{Name: "alias.alpha.test", Zone: "alpha.test", Type: "A", Target: "10.0.0.2"}); !errors.Is(err, impl.ErrRecordExists) {
		t.Fatalf("address beside CNAME error = %v, want ErrRecordExists", err)
	}
}

func TestZoneOfUsesLongestSuffix(t *testing.T) {
	r := baseResolver(t)
	cases := []struct {
		name string
		zone string
		ok   bool
	}{
		{"host.sub.alpha.test", "sub.alpha.test", true},
		{"sub.alpha.test", "sub.alpha.test", true},
		{"host.alpha.test", "alpha.test", true},
		{"alpha.test", "alpha.test", true},
		{"notalpha.test", "", false},
		{"host.other.test", "", false},
	}
	for _, tc := range cases {
		zone, ok := r.ZoneOf(tc.name)
		if ok != tc.ok || zone != tc.zone {
			t.Fatalf("ZoneOf(%q) = %q/%v, want %q/%v", tc.name, zone, ok, tc.zone, tc.ok)
		}
	}
}

func TestResolveDirectAddress(t *testing.T) {
	r := baseResolver(t)
	mustRecord(t, r, impl.Record{Name: "origin.alpha.test", Zone: "alpha.test", Type: "A", Target: "10.0.0.1"})
	result, err := r.Resolve("origin.alpha.test", "A")
	if err != nil {
		t.Fatalf("Resolve failed: %v", err)
	}
	if result.Terminal != "origin.alpha.test" || result.Zone != "alpha.test" || result.Type != "A" {
		t.Fatalf("result = %+v, want the queried address record", result)
	}
	if result.Depth != 0 || len(result.Hops) != 0 {
		t.Fatalf("depth/hops = %d/%d, want 0/0", result.Depth, len(result.Hops))
	}
}

func TestResolveSingleAlias(t *testing.T) {
	r := baseResolver(t)
	mustRecord(t, r, impl.Record{Name: "www.alpha.test", Zone: "alpha.test", Type: "CNAME", Target: "origin.alpha.test"})
	mustRecord(t, r, impl.Record{Name: "origin.alpha.test", Zone: "alpha.test", Type: "A", Target: "10.0.0.1"})
	result, err := r.Resolve("www.alpha.test", "A")
	if err != nil {
		t.Fatalf("Resolve failed: %v", err)
	}
	if result.Terminal != "origin.alpha.test" || result.Depth != 1 || len(result.Hops) != 1 {
		t.Fatalf("result = %+v, want one hop to origin.alpha.test", result)
	}
	hop := result.Hops[0]
	if hop.From != "www.alpha.test" || hop.To != "origin.alpha.test" || hop.Zone != "alpha.test" || hop.Depth != 1 {
		t.Fatalf("hop = %+v, want www -> origin at depth 1", hop)
	}
}

func TestResolveMultiHopChain(t *testing.T) {
	r := baseResolver(t)
	mustRecord(t, r, impl.Record{Name: "a.alpha.test", Zone: "alpha.test", Type: "CNAME", Target: "b.alpha.test"})
	mustRecord(t, r, impl.Record{Name: "b.alpha.test", Zone: "alpha.test", Type: "CNAME", Target: "c.alpha.test"})
	mustRecord(t, r, impl.Record{Name: "c.alpha.test", Zone: "alpha.test", Type: "CNAME", Target: "d.alpha.test"})
	mustRecord(t, r, impl.Record{Name: "d.alpha.test", Zone: "alpha.test", Type: "A", Target: "10.0.0.4"})
	result, err := r.Resolve("a.alpha.test", "A")
	if err != nil {
		t.Fatalf("Resolve failed: %v", err)
	}
	if result.Terminal != "d.alpha.test" || result.Depth != 3 || len(result.Hops) != 3 {
		t.Fatalf("result = %+v, want three hops to d.alpha.test", result)
	}
	wantFrom := []string{"a.alpha.test", "b.alpha.test", "c.alpha.test"}
	for i, hop := range result.Hops {
		if hop.From != wantFrom[i] || hop.Depth != i+1 {
			t.Fatalf("hop %d = %+v, want from %q at depth %d", i, hop, wantFrom[i], i+1)
		}
	}
}

func TestResolveDetectsMutualLoop(t *testing.T) {
	r := baseResolver(t)
	mustRecord(t, r, impl.Record{Name: "loop1.alpha.test", Zone: "alpha.test", Type: "CNAME", Target: "loop2.alpha.test"})
	mustRecord(t, r, impl.Record{Name: "loop2.alpha.test", Zone: "alpha.test", Type: "CNAME", Target: "loop1.alpha.test"})
	if _, err := r.Resolve("loop1.alpha.test", "A"); !errors.Is(err, impl.ErrLoopDetected) {
		t.Fatalf("mutual alias error = %v, want ErrLoopDetected", err)
	}
	stats := r.Stats()
	if stats.Queries != 1 || stats.Failures != 1 {
		t.Fatalf("stats after loop = %+v, want one failed query", stats)
	}
}

func TestResolveDetectsSelfLoop(t *testing.T) {
	r := baseResolver(t)
	mustRecord(t, r, impl.Record{Name: "self.alpha.test", Zone: "alpha.test", Type: "CNAME", Target: "self.alpha.test"})
	if _, err := r.Resolve("self.alpha.test", "A"); !errors.Is(err, impl.ErrLoopDetected) {
		t.Fatalf("self alias error = %v, want ErrLoopDetected", err)
	}
}

func TestResolveEnforcesDepthLimit(t *testing.T) {
	r := impl.NewCnameChainResolver(impl.ResolverConfig{MaxDepth: 2, MaxRecords: 32})
	mustZone(t, r, "alpha.test")
	mustRecord(t, r, impl.Record{Name: "a.alpha.test", Zone: "alpha.test", Type: "CNAME", Target: "b.alpha.test"})
	mustRecord(t, r, impl.Record{Name: "b.alpha.test", Zone: "alpha.test", Type: "CNAME", Target: "c.alpha.test"})
	mustRecord(t, r, impl.Record{Name: "c.alpha.test", Zone: "alpha.test", Type: "CNAME", Target: "d.alpha.test"})
	mustRecord(t, r, impl.Record{Name: "d.alpha.test", Zone: "alpha.test", Type: "A", Target: "10.0.0.4"})
	if _, err := r.Resolve("a.alpha.test", "A"); !errors.Is(err, impl.ErrDepthExceeded) {
		t.Fatalf("too deep alias error = %v, want ErrDepthExceeded", err)
	}
	mustRecord(t, r, impl.Record{Name: "e.alpha.test", Zone: "alpha.test", Type: "CNAME", Target: "f.alpha.test"})
	mustRecord(t, r, impl.Record{Name: "f.alpha.test", Zone: "alpha.test", Type: "CNAME", Target: "g.alpha.test"})
	mustRecord(t, r, impl.Record{Name: "g.alpha.test", Zone: "alpha.test", Type: "A", Target: "10.0.0.7"})
	result, err := r.Resolve("e.alpha.test", "A")
	if err != nil {
		t.Fatalf("two-hop resolve failed: %v", err)
	}
	if result.Terminal != "g.alpha.test" || result.Depth != 2 {
		t.Fatalf("two-hop result = %+v, want g.alpha.test at depth 2", result)
	}
}

func TestResolveDeniesUnauthorizedCrossZone(t *testing.T) {
	r := baseResolver(t)
	mustRecord(t, r, impl.Record{Name: "x.alpha.test", Zone: "alpha.test", Type: "CNAME", Target: "y.beta.test"})
	mustRecord(t, r, impl.Record{Name: "y.beta.test", Zone: "beta.test", Type: "A", Target: "10.0.1.1"})
	result, err := r.Resolve("x.alpha.test", "A")
	if !errors.Is(err, impl.ErrCrossZoneDenied) {
		t.Fatalf("cross-zone error = %v, want ErrCrossZoneDenied", err)
	}
	if result.Terminal != "" || len(result.Hops) != 0 {
		t.Fatalf("rejected result = %+v, want no intermediate name", result)
	}
}

func TestResolveAllowsAuthorizedCrossZone(t *testing.T) {
	r := newResolver()
	mustZone(t, r, "alpha.test", "beta.test")
	mustZone(t, r, "beta.test")
	mustRecord(t, r, impl.Record{Name: "x.alpha.test", Zone: "alpha.test", Type: "CNAME", Target: "y.beta.test"})
	mustRecord(t, r, impl.Record{Name: "y.beta.test", Zone: "beta.test", Type: "A", Target: "10.0.1.1"})
	result, err := r.Resolve("x.alpha.test", "A")
	if err != nil {
		t.Fatalf("authorized cross-zone resolve failed: %v", err)
	}
	if result.Terminal != "y.beta.test" || result.Zone != "beta.test" || result.Depth != 1 {
		t.Fatalf("result = %+v, want terminal y.beta.test in beta.test", result)
	}
	if len(result.Hops) != 1 || result.Hops[0].Zone != "alpha.test" || result.Hops[0].To != "y.beta.test" {
		t.Fatalf("hops = %+v, want one hop leaving alpha.test", result.Hops)
	}
}

func TestResolveRejectsBadQuery(t *testing.T) {
	r := baseResolver(t)
	mustRecord(t, r, impl.Record{Name: "origin.alpha.test", Zone: "alpha.test", Type: "A", Target: "10.0.0.1"})
	if _, err := r.Resolve("missing.alpha.test", "A"); !errors.Is(err, impl.ErrNoRecord) {
		t.Fatalf("unknown name error = %v, want ErrNoRecord", err)
	}
	if _, err := r.Resolve("origin.alpha.test", "CNAME"); !errors.Is(err, impl.ErrInvalidQuery) {
		t.Fatalf("CNAME query error = %v, want ErrInvalidQuery", err)
	}
	if _, err := r.Resolve("", "A"); !errors.Is(err, impl.ErrInvalidQuery) {
		t.Fatalf("blank name error = %v, want ErrInvalidQuery", err)
	}
}

func TestChainReportsHopsAndStats(t *testing.T) {
	r := baseResolver(t)
	mustRecord(t, r, impl.Record{Name: "a.alpha.test", Zone: "alpha.test", Type: "CNAME", Target: "b.alpha.test"})
	mustRecord(t, r, impl.Record{Name: "b.alpha.test", Zone: "alpha.test", Type: "CNAME", Target: "c.alpha.test"})
	mustRecord(t, r, impl.Record{Name: "c.alpha.test", Zone: "alpha.test", Type: "A", Target: "10.0.0.3"})
	hops, err := r.Chain("a.alpha.test")
	if err != nil {
		t.Fatalf("Chain failed: %v", err)
	}
	if len(hops) != 2 || hops[0].From != "a.alpha.test" || hops[1].To != "c.alpha.test" {
		t.Fatalf("hops = %+v, want a -> b -> c", hops)
	}
	if empty, err := r.Chain("c.alpha.test"); err != nil || len(empty) != 0 {
		t.Fatalf("terminal chain = %+v/%v, want no hops", empty, err)
	}
	if rec, ok := r.Lookup("a.alpha.test"); !ok || rec.Type != "CNAME" || rec.Target != "b.alpha.test" {
		t.Fatalf("Lookup = %+v/%v, want the CNAME record", rec, ok)
	}
	if _, err := r.Resolve("a.alpha.test", "A"); err != nil {
		t.Fatalf("Resolve failed: %v", err)
	}
	if _, err := r.Resolve("missing.alpha.test", "A"); err == nil {
		t.Fatal("resolving a missing name succeeded")
	}
	stats := r.Stats()
	if stats.Zones != 3 || stats.Records != 3 || stats.Queries != 2 || stats.Failures != 1 {
		t.Fatalf("stats = %+v, want three zones, three records, two queries and one failure", stats)
	}
}

func TestSnapshotRestoreAndMalformed(t *testing.T) {
	r := baseResolver(t)
	mustRecord(t, r, impl.Record{Name: "www.alpha.test", Zone: "alpha.test", Type: "CNAME", Target: "origin.alpha.test"})
	mustRecord(t, r, impl.Record{Name: "origin.alpha.test", Zone: "alpha.test", Type: "A", Target: "10.0.0.1"})
	if _, err := r.Resolve("www.alpha.test", "A"); err != nil {
		t.Fatalf("Resolve failed: %v", err)
	}
	data, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newResolver()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if !reflect.DeepEqual(restored.Stats(), r.Stats()) {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), r.Stats())
	}
	result, err := restored.Resolve("www.alpha.test", "A")
	if err != nil {
		t.Fatalf("resolve after restore failed: %v", err)
	}
	if result.Terminal != "origin.alpha.test" {
		t.Fatalf("terminal after restore = %q, want origin.alpha.test", result.Terminal)
	}
	if err := restored.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if _, ok := restored.ZoneOf("host.alpha.test"); !ok {
		t.Fatal("bad restore dropped the registered zones")
	}
	if _, err := restored.Resolve("www.alpha.test", "A"); err != nil {
		t.Fatalf("resolve after bad restore failed: %v", err)
	}
}
