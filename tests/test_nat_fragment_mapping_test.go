package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch66-go-safety-net-04"
)

const (
	fragNow    = int64(1_000_000)
	fragPublic = "203.0.113.5"
	fragDst    = "198.51.100.9"
)

func newFragmentMapper() *impl.NatFragmentMapping {
	m := impl.NewNatFragmentMapping(impl.FragmentConfig{
		MaxMappings: 4,
		MappingTTL:  60,
		FirstID:     100,
		MaxOffset:   60000,
	})
	m.SetNow(fragNow)
	return m
}

func newFragmentMapperWith(cfg impl.FragmentConfig) *impl.NatFragmentMapping {
	m := impl.NewNatFragmentMapping(cfg)
	m.SetNow(fragNow)
	return m
}

func mustFragmentPublic(t *testing.T, m *impl.NatFragmentMapping, ip string) {
	t.Helper()
	if err := m.RegisterPublic(ip); err != nil {
		t.Fatalf("RegisterPublic(%q) failed: %v", ip, err)
	}
}

func firstFragment(m *impl.NatFragmentMapping, src, payload string) impl.Fragment {
	body := []byte(payload)
	return impl.Fragment{
		SrcIP:    src,
		DstIP:    fragDst,
		Protocol: "udp",
		ID:       7,
		Offset:   0,
		More:     true,
		Payload:  body,
		Checksum: m.Checksum(src, fragDst, body),
	}
}

func fragmentKey(src string) impl.FragmentKey {
	return impl.FragmentKey{SrcIP: src, DstIP: fragDst, Protocol: "udp", ID: 7}
}

func TestRegisterPublicLifecycle(t *testing.T) {
	m := newFragmentMapper()
	if err := m.RegisterPublic(" "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank public error = %v, want ErrInvalidRequest", err)
	}
	if err := m.RegisterPublic("300.1.2.3"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("invalid public error = %v, want ErrInvalidRequest", err)
	}
	mustFragmentPublic(t, m, fragPublic)
	if err := m.RegisterPublic(fragPublic); !errors.Is(err, impl.ErrPublicExists) {
		t.Fatalf("duplicate public error = %v, want ErrPublicExists", err)
	}
	if stats := m.Stats(); stats.Publics != 1 || stats.Mappings != 0 {
		t.Fatalf("stats = %+v, want one public address", stats)
	}
}

func TestTranslateRequiresRegisteredPublic(t *testing.T) {
	m := newFragmentMapper()
	if _, err := m.Translate("203.0.113.9", firstFragment(m, "192.0.2.10", "hello")); !errors.Is(err, impl.ErrPublicNotFound) {
		t.Fatalf("unknown public error = %v, want ErrPublicNotFound", err)
	}
	if _, err := m.Translate(" ", firstFragment(m, "192.0.2.10", "hello")); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank public error = %v, want ErrInvalidRequest", err)
	}
	mustFragmentPublic(t, m, fragPublic)
	if _, err := m.Translate(fragPublic, firstFragment(m, "192.0.2.10", "hello")); err != nil {
		t.Fatalf("translation with a registered public address failed: %v", err)
	}
}

func TestFirstFragmentCreatesMapping(t *testing.T) {
	m := newFragmentMapper()
	mustFragmentPublic(t, m, fragPublic)
	result, err := m.Translate(fragPublic, firstFragment(m, "192.0.2.10", "hello"))
	if err != nil {
		t.Fatalf("Translate failed: %v", err)
	}
	if result.SrcIP != fragPublic || result.DstIP != fragDst || result.ID != 100 {
		t.Fatalf("result = %+v, want source %q and identifier 100", result, fragPublic)
	}
	if result.Offset != 0 || !result.More {
		t.Fatalf("result flags = %+v, want the first fragment", result)
	}
	mapping, ok := m.Lookup(fragmentKey("192.0.2.10"))
	if !ok {
		t.Fatal("Lookup missed the new mapping")
	}
	if mapping.InternalIP != "192.0.2.10" || mapping.ExternalID != 100 || mapping.PublicIP != fragPublic {
		t.Fatalf("mapping = %+v", mapping)
	}
	if mapping.Fragments != 1 || mapping.ExpiresAt != fragNow+60 || mapping.CreatedAt != fragNow {
		t.Fatalf("mapping counters = %+v, want one fragment and a fresh lifetime", mapping)
	}
	if stats := m.Stats(); stats.Mappings != 1 || stats.Fragments != 1 || stats.Publics != 1 {
		t.Fatalf("stats = %+v, want one public address and one mapping", stats)
	}
}

func TestFirstFragmentRewritesChecksum(t *testing.T) {
	m := newFragmentMapper()
	mustFragmentPublic(t, m, fragPublic)
	frag := firstFragment(m, "192.0.2.10", "hello-fragment")
	if !m.VerifyChecksum(frag.Checksum, frag.SrcIP, frag.DstIP, frag.Payload) {
		t.Fatal("input checksum does not verify")
	}
	result, err := m.Translate(fragPublic, frag)
	if err != nil {
		t.Fatalf("Translate failed: %v", err)
	}
	if !m.VerifyChecksum(result.Checksum, result.SrcIP, result.DstIP, frag.Payload) {
		t.Fatalf("rewritten checksum %#x does not verify with source %q", result.Checksum, result.SrcIP)
	}
	if m.VerifyChecksum(result.Checksum, frag.SrcIP, frag.DstIP, frag.Payload) {
		t.Fatal("rewritten checksum still verifies with the original source")
	}
}

func TestLaterFragmentReusesMapping(t *testing.T) {
	m := newFragmentMapper()
	mustFragmentPublic(t, m, fragPublic)
	first, err := m.Translate(fragPublic, firstFragment(m, "192.0.2.10", "head"))
	if err != nil {
		t.Fatalf("first fragment failed: %v", err)
	}
	second := impl.Fragment{
		SrcIP:    "192.0.2.10",
		DstIP:    fragDst,
		Protocol: "udp",
		ID:       7,
		Offset:   64,
		More:     false,
		Payload:  []byte("tail"),
		Checksum: 0x1234,
	}
	result, err := m.Translate(fragPublic, second)
	if err != nil {
		t.Fatalf("later fragment failed: %v", err)
	}
	if result.SrcIP != fragPublic || result.ID != first.ID || result.Offset != 64 {
		t.Fatalf("result = %+v, want the existing mapping rewritten", result)
	}
	if result.Checksum != 0x1234 {
		t.Fatalf("later fragment checksum = %#x, want it passed through", result.Checksum)
	}
	mapping, ok := m.Lookup(fragmentKey("192.0.2.10"))
	if !ok || mapping.Fragments != 2 {
		t.Fatalf("mapping = %+v/%v, want two translated fragments", mapping, ok)
	}
	if mapping.ExpiresAt != fragNow+60 {
		t.Fatalf("lifetime = %d, want the first fragment to keep its expiry", mapping.ExpiresAt)
	}
}

func TestExternalIDUniqueAcrossEndpoints(t *testing.T) {
	m := newFragmentMapper()
	mustFragmentPublic(t, m, fragPublic)
	first, err := m.Translate(fragPublic, firstFragment(m, "192.0.2.10", "a"))
	if err != nil {
		t.Fatalf("first endpoint failed: %v", err)
	}
	second, err := m.Translate(fragPublic, firstFragment(m, "192.0.2.11", "b"))
	if err != nil {
		t.Fatalf("second endpoint failed: %v", err)
	}
	if first.ID != 100 || second.ID != 101 {
		t.Fatalf("identifiers = %d/%d, want 100/101", first.ID, second.ID)
	}
	if first.ID == second.ID {
		t.Fatal("two internal endpoints share one external identifier")
	}
	mappingA, ok := m.Lookup(fragmentKey("192.0.2.10"))
	if !ok || mappingA.InternalIP != "192.0.2.10" {
		t.Fatalf("endpoint A mapping = %+v/%v", mappingA, ok)
	}
	mappingB, ok := m.Lookup(fragmentKey("192.0.2.11"))
	if !ok || mappingB.InternalIP != "192.0.2.11" {
		t.Fatalf("endpoint B mapping = %+v/%v", mappingB, ok)
	}
}

func TestMappingBudgetRejectsNewKeys(t *testing.T) {
	m := newFragmentMapperWith(impl.FragmentConfig{MaxMappings: 1, MappingTTL: 60, FirstID: 100, MaxOffset: 60000})
	mustFragmentPublic(t, m, fragPublic)
	if _, err := m.Translate(fragPublic, firstFragment(m, "192.0.2.10", "a")); err != nil {
		t.Fatalf("first mapping failed: %v", err)
	}
	if _, err := m.Translate(fragPublic, firstFragment(m, "192.0.2.11", "b")); !errors.Is(err, impl.ErrMappingBudget) {
		t.Fatalf("second mapping error = %v, want ErrMappingBudget", err)
	}
	if stats := m.Stats(); stats.Mappings != 1 || stats.Fragments != 1 {
		t.Fatalf("stats = %+v, want one mapping and one fragment", stats)
	}
}

func TestBadOffsetRejected(t *testing.T) {
	m := newFragmentMapper()
	mustFragmentPublic(t, m, fragPublic)
	misaligned := firstFragment(m, "192.0.2.10", "a")
	misaligned.Offset = 4
	if _, err := m.Translate(fragPublic, misaligned); !errors.Is(err, impl.ErrBadOffset) {
		t.Fatalf("misaligned offset error = %v, want ErrBadOffset", err)
	}
	tooFar := firstFragment(m, "192.0.2.10", "a")
	tooFar.Offset = 80000
	if _, err := m.Translate(fragPublic, tooFar); !errors.Is(err, impl.ErrBadOffset) {
		t.Fatalf("oversized offset error = %v, want ErrBadOffset", err)
	}
	negative := firstFragment(m, "192.0.2.10", "a")
	negative.Offset = -8
	if _, err := m.Translate(fragPublic, negative); !errors.Is(err, impl.ErrBadOffset) {
		t.Fatalf("negative offset error = %v, want ErrBadOffset", err)
	}
	if stats := m.Stats(); stats.Mappings != 0 {
		t.Fatalf("mappings = %d, want none after rejected offsets", stats.Mappings)
	}
}

func TestExpiredMappingIsNotReused(t *testing.T) {
	m := newFragmentMapper()
	mustFragmentPublic(t, m, fragPublic)
	first, err := m.Translate(fragPublic, firstFragment(m, "192.0.2.10", "a"))
	if err != nil {
		t.Fatalf("first translation failed: %v", err)
	}
	m.SetNow(fragNow + 61)
	if _, ok := m.Lookup(fragmentKey("192.0.2.10")); ok {
		t.Fatal("expired mapping is still visible")
	}
	again, err := m.Translate(fragPublic, firstFragment(m, "192.0.2.10", "b"))
	if err != nil {
		t.Fatalf("first fragment after expiry failed: %v", err)
	}
	if again.ID != first.ID {
		t.Fatalf("identifier after expiry = %d, want the freed %d", again.ID, first.ID)
	}
	mapping, ok := m.Lookup(fragmentKey("192.0.2.10"))
	if !ok || mapping.Fragments != 1 {
		t.Fatalf("mapping after expiry = %+v/%v, want a fresh mapping", mapping, ok)
	}
	if stats := m.Stats(); stats.Mappings != 1 || stats.Fragments != 2 {
		t.Fatalf("stats = %+v, want one active mapping and two translations", stats)
	}
}

func TestSweepReclaimsExpiredMappings(t *testing.T) {
	m := newFragmentMapper()
	mustFragmentPublic(t, m, fragPublic)
	for _, src := range []string{"192.0.2.10", "192.0.2.11"} {
		if _, err := m.Translate(fragPublic, firstFragment(m, src, "x")); err != nil {
			t.Fatalf("translation for %q failed: %v", src, err)
		}
	}
	m.SetNow(fragNow + 61)
	if removed := m.Sweep(); removed != 2 {
		t.Fatalf("Sweep = %d, want 2", removed)
	}
	if removed := m.Sweep(); removed != 0 {
		t.Fatalf("second Sweep = %d, want 0", removed)
	}
	stats := m.Stats()
	if stats.Mappings != 0 || stats.Released != 2 || stats.Fragments != 2 {
		t.Fatalf("stats = %+v, want two released mappings", stats)
	}
}

func TestReleaseMappingAndEndpoint(t *testing.T) {
	m := newFragmentMapper()
	mustFragmentPublic(t, m, fragPublic)
	for _, id := range []uint16{7, 8} {
		frag := firstFragment(m, "192.0.2.10", "a")
		frag.ID = id
		if _, err := m.Translate(fragPublic, frag); err != nil {
			t.Fatalf("translation for identifier %d failed: %v", id, err)
		}
	}
	if _, err := m.Translate(fragPublic, firstFragment(m, "192.0.2.11", "b")); err != nil {
		t.Fatalf("second endpoint failed: %v", err)
	}
	if err := m.Release(fragmentKey("192.0.2.10")); err != nil {
		t.Fatalf("Release failed: %v", err)
	}
	if err := m.Release(fragmentKey("192.0.2.10")); !errors.Is(err, impl.ErrMappingNotFound) {
		t.Fatalf("second Release error = %v, want ErrMappingNotFound", err)
	}
	if removed := m.ReleaseEndpoint("192.0.2.10"); removed != 1 {
		t.Fatalf("ReleaseEndpoint = %d, want 1", removed)
	}
	if removed := m.ReleaseEndpoint("192.0.2.99"); removed != 0 {
		t.Fatalf("unknown endpoint release = %d, want 0", removed)
	}
	stats := m.Stats()
	if stats.Mappings != 1 || stats.Released != 2 {
		t.Fatalf("stats = %+v, want one mapping and two releases", stats)
	}
}

func TestChecksumRoundTrip(t *testing.T) {
	m := newFragmentMapper()
	payload := []byte("checksum-body")
	original := m.Checksum("192.0.2.10", fragDst, payload)
	if !m.VerifyChecksum(original, "192.0.2.10", fragDst, payload) {
		t.Fatal("original checksum does not verify")
	}
	if m.VerifyChecksum(original, "192.0.2.11", fragDst, payload) {
		t.Fatal("checksum verifies with a different source address")
	}
	if same := m.RewriteChecksum(original, "192.0.2.10", "192.0.2.10"); same != original {
		t.Fatalf("same address rewrite = %#x, want %#x", same, original)
	}
	rewritten := m.RewriteChecksum(original, "192.0.2.10", fragPublic)
	if !m.VerifyChecksum(rewritten, fragPublic, fragDst, payload) {
		t.Fatalf("rewritten checksum %#x does not verify with the new source", rewritten)
	}
	if m.VerifyChecksum(rewritten, "192.0.2.10", fragDst, payload) {
		t.Fatal("rewritten checksum still verifies with the old source")
	}
}

func TestConcurrentTranslateCreatesOneMapping(t *testing.T) {
	m := newFragmentMapper()
	mustFragmentPublic(t, m, fragPublic)
	frag := firstFragment(m, "192.0.2.10", "concurrent")

	const workers = 20
	var wg sync.WaitGroup
	results := make(chan impl.RewriteResult, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			result, err := m.Translate(fragPublic, frag)
			if err != nil {
				errs <- err
				return
			}
			results <- result
		}()
	}
	wg.Wait()
	close(results)
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent translation error: %v", err)
	}
	var identifier uint16
	for result := range results {
		if identifier == 0 {
			identifier = result.ID
		}
		if result.ID != identifier {
			t.Fatalf("identifiers diverged: %d vs %d", result.ID, identifier)
		}
	}
	mapping, ok := m.Lookup(fragmentKey("192.0.2.10"))
	if !ok || mapping.ExternalID != identifier || mapping.Fragments != workers {
		t.Fatalf("mapping = %+v/%v, want one mapping with %d fragments", mapping, ok, workers)
	}
	if stats := m.Stats(); stats.Mappings != 1 || stats.Fragments != workers {
		t.Fatalf("stats = %+v, want one mapping", stats)
	}
}

func TestSnapshotRestorePreservesMappings(t *testing.T) {
	m := newFragmentMapper()
	mustFragmentPublic(t, m, fragPublic)
	first, err := m.Translate(fragPublic, firstFragment(m, "192.0.2.10", "a"))
	if err != nil {
		t.Fatalf("first translation failed: %v", err)
	}
	second, err := m.Translate(fragPublic, firstFragment(m, "192.0.2.11", "b"))
	if err != nil {
		t.Fatalf("second translation failed: %v", err)
	}
	before := m.Stats()
	data, err := m.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newFragmentMapper()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != m.Config() {
		t.Fatalf("restored Config = %+v, want %+v", restored.Config(), m.Config())
	}
	if restored.Stats() != before {
		t.Fatalf("restored Stats = %+v, want %+v", restored.Stats(), before)
	}
	mappingA, ok := restored.Lookup(fragmentKey("192.0.2.10"))
	if !ok || mappingA.ExternalID != first.ID || mappingA.InternalIP != "192.0.2.10" {
		t.Fatalf("restored mapping A = %+v/%v", mappingA, ok)
	}
	mappingB, ok := restored.Lookup(fragmentKey("192.0.2.11"))
	if !ok || mappingB.ExternalID != second.ID {
		t.Fatalf("restored mapping B = %+v/%v", mappingB, ok)
	}
	later := impl.Fragment{SrcIP: "192.0.2.10", DstIP: fragDst, Protocol: "udp", ID: 7, Offset: 64, Checksum: 0x2222}
	if result, err := restored.Translate(fragPublic, later); err != nil || result.ID != first.ID {
		t.Fatalf("later fragment after restore = %+v/%v, want identifier %d", result, err, first.ID)
	}
	if err := restored.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := restored.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if _, ok := restored.Lookup(fragmentKey("192.0.2.11")); !ok {
		t.Fatal("state after rejected restore is broken")
	}
}

func TestProtocolSeparatesMappings(t *testing.T) {
	m := newFragmentMapper()
	mustFragmentPublic(t, m, fragPublic)
	tcpFrag := firstFragment(m, "192.0.2.10", "tcp-body")
	tcpFrag.Protocol = "tcp"
	udpFrag := firstFragment(m, "192.0.2.10", "udp-body")
	tcpResult, err := m.Translate(fragPublic, tcpFrag)
	if err != nil {
		t.Fatalf("tcp translation failed: %v", err)
	}
	udpResult, err := m.Translate(fragPublic, udpFrag)
	if err != nil {
		t.Fatalf("udp translation failed: %v", err)
	}
	if tcpResult.ID == udpResult.ID {
		t.Fatalf("protocols share identifier %d", tcpResult.ID)
	}
	tcpKey := fragmentKey("192.0.2.10")
	tcpKey.Protocol = "tcp"
	udpKey := fragmentKey("192.0.2.10")
	if _, ok := m.Lookup(tcpKey); !ok {
		t.Fatal("tcp mapping is missing")
	}
	if _, ok := m.Lookup(udpKey); !ok {
		t.Fatal("udp mapping is missing")
	}
	if stats := m.Stats(); stats.Mappings != 2 {
		t.Fatalf("mappings = %d, want 2", stats.Mappings)
	}
}
