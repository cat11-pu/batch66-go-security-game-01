package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch66-go-safety-net-03"
)

const guardNow = int64(1_750_000_000)

func newRouterGuard() *impl.RouterAdvertGuard {
	g := impl.NewRouterAdvertGuard(impl.GuardConfig{
		MaxPrefixesPerAdvert: 4,
		RequiredHopLimit:     255,
		MaxRecordsPerPort:    8,
	})
	g.SetNow(guardNow)
	return g
}

func newRouterGuardWith(cfg impl.GuardConfig) *impl.RouterAdvertGuard {
	g := impl.NewRouterAdvertGuard(cfg)
	g.SetNow(guardNow)
	return g
}

func mustGuardPort(t *testing.T, g *impl.RouterAdvertGuard, port string) {
	t.Helper()
	if err := g.TrustPort(port); err != nil {
		t.Fatalf("TrustPort(%q) failed: %v", port, err)
	}
}

func validAdvert(port, prefix string) impl.RouteAdvert {
	return impl.RouteAdvert{
		Source:         "fe80::1",
		IngressPort:    port,
		HopLimit:       255,
		Managed:        false,
		Other:          false,
		Preference:     2,
		RouterLifetime: 1800,
		Prefixes: []impl.PrefixInfo{
			{Prefix: prefix, OnLink: true, Autonomous: true, ValidFor: 86400, PreferredFor: 14400},
		},
		ReceivedAt: guardNow,
	}
}

func TestTrustPortLifecycle(t *testing.T) {
	g := newRouterGuard()
	if err := g.TrustPort(" "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank port error = %v, want ErrInvalidRequest", err)
	}
	mustGuardPort(t, g, "lan0")
	mustGuardPort(t, g, "lan1")
	if err := g.TrustPort("lan0"); !errors.Is(err, impl.ErrPortExists) {
		t.Fatalf("duplicate port error = %v, want ErrPortExists", err)
	}
	if stats := g.Stats(); stats.TrustedPorts != 2 {
		t.Fatalf("trusted ports = %d, want 2", stats.TrustedPorts)
	}
	if err := g.RevokePort("lan2"); !errors.Is(err, impl.ErrPortNotFound) {
		t.Fatalf("unknown revoke error = %v, want ErrPortNotFound", err)
	}
	if err := g.RevokePort("lan0"); err != nil {
		t.Fatalf("revoke failed: %v", err)
	}
	if stats := g.Stats(); stats.TrustedPorts != 1 {
		t.Fatalf("trusted ports after revoke = %d, want 1", stats.TrustedPorts)
	}
}

func TestValidateRejectsUntrustedPort(t *testing.T) {
	g := newRouterGuard()
	if err := g.ValidateAdvert(validAdvert("wan0", "2001:db8:1::/64")); !errors.Is(err, impl.ErrUntrustedPort) {
		t.Fatalf("untrusted port error = %v, want ErrUntrustedPort", err)
	}
}

func TestValidateRejectsNonLinkLocalSource(t *testing.T) {
	g := newRouterGuard()
	mustGuardPort(t, g, "lan0")
	global := validAdvert("lan0", "2001:db8:1::/64")
	global.Source = "2001:db8::1"
	if err := g.ValidateAdvert(global); !errors.Is(err, impl.ErrSourceNotLinkLocal) {
		t.Fatalf("global source error = %v, want ErrSourceNotLinkLocal", err)
	}
	garbage := validAdvert("lan0", "2001:db8:1::/64")
	garbage.Source = "not-an-ip"
	if err := g.ValidateAdvert(garbage); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("garbage source error = %v, want ErrInvalidRequest", err)
	}
}

func TestValidateRejectsDecrementedHopLimit(t *testing.T) {
	g := newRouterGuard()
	mustGuardPort(t, g, "lan0")
	decremented := validAdvert("lan0", "2001:db8:1::/64")
	decremented.HopLimit = 254
	if err := g.ValidateAdvert(decremented); !errors.Is(err, impl.ErrHopLimit) {
		t.Fatalf("decremented hop limit error = %v, want ErrHopLimit", err)
	}
	raised := validAdvert("lan0", "2001:db8:1::/64")
	raised.HopLimit = 256
	if err := g.ValidateAdvert(raised); !errors.Is(err, impl.ErrHopLimit) {
		t.Fatalf("raised hop limit error = %v, want ErrHopLimit", err)
	}
}

func TestValidateRejectsBadPrefixLength(t *testing.T) {
	g := newRouterGuard()
	mustGuardPort(t, g, "lan0")
	tooLong := validAdvert("lan0", "2001:db8::/65")
	if err := g.ValidateAdvert(tooLong); !errors.Is(err, impl.ErrPrefixLength) {
		t.Fatalf("long prefix error = %v, want ErrPrefixLength", err)
	}
	tooShort := validAdvert("lan0", "2001:db8::/0")
	if err := g.ValidateAdvert(tooShort); !errors.Is(err, impl.ErrPrefixLength) {
		t.Fatalf("short prefix error = %v, want ErrPrefixLength", err)
	}
}

func TestValidateRejectsReservedPreference(t *testing.T) {
	g := newRouterGuard()
	mustGuardPort(t, g, "lan0")
	reserved := validAdvert("lan0", "2001:db8:1::/64")
	reserved.Preference = 3
	if err := g.ValidateAdvert(reserved); !errors.Is(err, impl.ErrPreference) {
		t.Fatalf("reserved preference error = %v, want ErrPreference", err)
	}
	negative := validAdvert("lan0", "2001:db8:1::/64")
	negative.Preference = -1
	if err := g.ValidateAdvert(negative); !errors.Is(err, impl.ErrPreference) {
		t.Fatalf("negative preference error = %v, want ErrPreference", err)
	}
}

func TestValidateRejectsBadPrefixTiming(t *testing.T) {
	g := newRouterGuard()
	mustGuardPort(t, g, "lan0")
	zeroValid := validAdvert("lan0", "2001:db8:1::/64")
	zeroValid.Prefixes[0].ValidFor = 0
	if err := g.ValidateAdvert(zeroValid); !errors.Is(err, impl.ErrPrefixTiming) {
		t.Fatalf("zero valid time error = %v, want ErrPrefixTiming", err)
	}
	inverted := validAdvert("lan0", "2001:db8:1::/64")
	inverted.Prefixes[0].ValidFor = 10000
	inverted.Prefixes[0].PreferredFor = 20000
	if err := g.ValidateAdvert(inverted); !errors.Is(err, impl.ErrPrefixTiming) {
		t.Fatalf("preferred above valid error = %v, want ErrPrefixTiming", err)
	}
}

func TestValidateRejectsPrefixBudget(t *testing.T) {
	g := newRouterGuardWith(impl.GuardConfig{MaxPrefixesPerAdvert: 1, RequiredHopLimit: 255, MaxRecordsPerPort: 8})
	mustGuardPort(t, g, "lan0")
	over := validAdvert("lan0", "2001:db8:1::/64")
	over.Prefixes = append(over.Prefixes, impl.PrefixInfo{Prefix: "2001:db8:2::/64", OnLink: true, ValidFor: 86400, PreferredFor: 14400})
	if err := g.ValidateAdvert(over); !errors.Is(err, impl.ErrPrefixBudget) {
		t.Fatalf("prefix budget error = %v, want ErrPrefixBudget", err)
	}
}

func TestValidateAcceptsWellFormedAdvert(t *testing.T) {
	g := newRouterGuard()
	mustGuardPort(t, g, "lan0")
	if err := g.ValidateAdvert(validAdvert("lan0", "2001:db8:1::/64")); err != nil {
		t.Fatalf("well formed advert rejected: %v", err)
	}
	if stats := g.Stats(); stats.Accepted != 0 || stats.Discarded != 0 {
		t.Fatalf("stats = %+v, want no processed adverts", stats)
	}
}

func TestProcessRecordsAcceptedAdvert(t *testing.T) {
	g := newRouterGuard()
	mustGuardPort(t, g, "lan0")
	record, err := g.Process(validAdvert("lan0", "2001:db8:1::/64"))
	if err != nil {
		t.Fatalf("Process failed: %v", err)
	}
	if !record.Accepted || record.Seq != 1 || record.Prefixes != 1 || record.IngressPort != "lan0" || record.Reason != "" {
		t.Fatalf("record = %+v, want the first accepted advert", record)
	}
	accepted := g.Accepted("lan0")
	if len(accepted) != 1 || accepted[0].Seq != 1 {
		t.Fatalf("accepted records = %+v, want one record", accepted)
	}
	if len(g.Accepted("lan1")) != 0 {
		t.Fatal("accepted records leaked to another port")
	}
	if stats := g.Stats(); stats.Accepted != 1 || stats.Discarded != 0 {
		t.Fatalf("stats = %+v, want one accepted advert", stats)
	}
}

func TestProcessRecordsDiscardedAdvert(t *testing.T) {
	g := newRouterGuard()
	mustGuardPort(t, g, "lan0")
	bad := validAdvert("lan0", "2001:db8:1::/64")
	bad.HopLimit = 254
	record, err := g.Process(bad)
	if !errors.Is(err, impl.ErrHopLimit) {
		t.Fatalf("discard error = %v, want ErrHopLimit", err)
	}
	if record.Accepted || record.Seq != 1 || record.Reason == "" {
		t.Fatalf("record = %+v, want the first discarded advert with a reason", record)
	}
	if len(g.Accepted("lan0")) != 0 {
		t.Fatal("discarded advert was recorded as accepted")
	}
	discarded := g.Discarded("lan0")
	if len(discarded) != 1 || discarded[0].Seq != 1 {
		t.Fatalf("discarded records = %+v, want one record", discarded)
	}
	if stats := g.Stats(); stats.Accepted != 0 || stats.Discarded != 1 {
		t.Fatalf("stats = %+v, want one discarded advert", stats)
	}
}

func TestRegisterPrefixConflict(t *testing.T) {
	g := newRouterGuard()
	mustGuardPort(t, g, "lan0")
	mustGuardPort(t, g, "lan1")
	if err := g.RegisterPrefix("2001:db8:1::/64", "wan0"); !errors.Is(err, impl.ErrPortNotFound) {
		t.Fatalf("untrusted prefix owner error = %v, want ErrPortNotFound", err)
	}
	if err := g.RegisterPrefix("2001:db8:1::/64", "lan0"); err != nil {
		t.Fatalf("RegisterPrefix failed: %v", err)
	}
	if err := g.ValidateAdvert(validAdvert("lan1", "2001:db8:1::/64")); !errors.Is(err, impl.ErrPrefixConflict) {
		t.Fatalf("foreign prefix error = %v, want ErrPrefixConflict", err)
	}
	if err := g.ValidateAdvert(validAdvert("lan0", "2001:db8:1::/64")); err != nil {
		t.Fatalf("owner advert rejected: %v", err)
	}
	if err := g.UnregisterPrefix("2001:db8:9::/64"); !errors.Is(err, impl.ErrPrefixNotFound) {
		t.Fatalf("unknown prefix error = %v, want ErrPrefixNotFound", err)
	}
	if err := g.UnregisterPrefix("2001:db8:1::/64"); err != nil {
		t.Fatalf("UnregisterPrefix failed: %v", err)
	}
	if stats := g.Stats(); stats.RegisteredPrefixes != 0 {
		t.Fatalf("registered prefixes = %d, want 0", stats.RegisteredPrefixes)
	}
}

func TestRecordBudgetKeepsNewest(t *testing.T) {
	g := newRouterGuardWith(impl.GuardConfig{MaxPrefixesPerAdvert: 4, RequiredHopLimit: 255, MaxRecordsPerPort: 2})
	mustGuardPort(t, g, "lan0")
	for _, prefix := range []string{"2001:db8:10::/64", "2001:db8:11::/64", "2001:db8:12::/64"} {
		if _, err := g.Process(validAdvert("lan0", prefix)); err != nil {
			t.Fatalf("Process(%q) failed: %v", prefix, err)
		}
	}
	accepted := g.Accepted("lan0")
	if len(accepted) != 2 {
		t.Fatalf("accepted records = %d, want 2", len(accepted))
	}
	if accepted[0].Seq != 2 || accepted[1].Seq != 3 {
		t.Fatalf("kept records = %d/%d, want the newest two", accepted[0].Seq, accepted[1].Seq)
	}
	if stats := g.Stats(); stats.Accepted != 3 {
		t.Fatalf("accepted counter = %d, want 3", stats.Accepted)
	}
}

func TestConcurrentProcessIsAtomic(t *testing.T) {
	g := newRouterGuardWith(impl.GuardConfig{MaxPrefixesPerAdvert: 4, RequiredHopLimit: 255, MaxRecordsPerPort: 64})
	mustGuardPort(t, g, "lan0")

	const workers = 24
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := g.Process(validAdvert("lan0", "2001:db8:1::/64")); err != nil {
				errs <- err
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent process error: %v", err)
	}
	if stats := g.Stats(); stats.Accepted != workers || stats.Discarded != 0 {
		t.Fatalf("stats = %+v, want %d accepted adverts", stats, workers)
	}
	seen := make(map[int64]bool, workers)
	for _, record := range g.Accepted("lan0") {
		if seen[record.Seq] {
			t.Fatalf("duplicate record sequence %d", record.Seq)
		}
		seen[record.Seq] = true
	}
	if len(seen) != workers {
		t.Fatalf("record sequences = %d, want %d", len(seen), workers)
	}
}

func TestSnapshotRestorePreservesGuard(t *testing.T) {
	g := newRouterGuard()
	mustGuardPort(t, g, "lan0")
	if err := g.RegisterPrefix("2001:db8:1::/64", "lan0"); err != nil {
		t.Fatalf("RegisterPrefix failed: %v", err)
	}
	if _, err := g.Process(validAdvert("lan0", "2001:db8:1::/64")); err != nil {
		t.Fatalf("accepted Process failed: %v", err)
	}
	bad := validAdvert("lan0", "2001:db8:2::/64")
	bad.HopLimit = 254
	if _, err := g.Process(bad); !errors.Is(err, impl.ErrHopLimit) {
		t.Fatalf("discarded Process error = %v, want ErrHopLimit", err)
	}
	before := g.Stats()
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newRouterGuard()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != g.Config() {
		t.Fatalf("restored Config = %+v, want %+v", restored.Config(), g.Config())
	}
	if restored.Stats() != before {
		t.Fatalf("restored Stats = %+v, want %+v", restored.Stats(), before)
	}
	if len(restored.Accepted("lan0")) != 1 || len(restored.Discarded("lan0")) != 1 {
		t.Fatalf("restored records = %d/%d, want one each", len(restored.Accepted("lan0")), len(restored.Discarded("lan0")))
	}
	if err := restored.ValidateAdvert(validAdvert("lan0", "2001:db8:1::/64")); err != nil {
		t.Fatalf("registered prefix did not survive restore: %v", err)
	}
	if err := restored.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := restored.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if _, err := restored.Process(validAdvert("lan0", "2001:db8:1::/64")); err != nil {
		t.Fatalf("state after rejected restore is broken: %v", err)
	}
}
