package task

import (
	"errors"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	impl "gsb/batch66-go-safety-net-06"
)

func newAllowlist() *impl.PushReplyAllowlist {
	return impl.NewPushReplyAllowlist(impl.PushConfig{
		MaxRoutes:     8,
		MaxResolvers:  4,
		MaxStateBytes: 4096,
	})
}

func registerBaseline(t *testing.T, list *impl.PushReplyAllowlist) {
	t.Helper()
	specs := []impl.OptionSpec{
		{Key: "mtu", Kind: impl.KindUint, SingleValue: true, MinUint: 1280, MaxUint: 1500},
		{Key: "profile", Kind: impl.KindString, SingleValue: true},
		{Key: "keepalive", Kind: impl.KindBool, SingleValue: true},
		{Key: "route", Kind: impl.KindPrefixList},
		{Key: "dns", Kind: impl.KindResolverList},
	}
	for _, spec := range specs {
		if err := list.RegisterOption(spec); err != nil {
			t.Fatalf("RegisterOption(%q) failed: %v", spec.Key, err)
		}
	}
	for _, prefix := range []string{"10.0.0.0/8", "192.168.0.0/16"} {
		if err := list.RegisterPrefix(prefix); err != nil {
			t.Fatalf("RegisterPrefix(%q) failed: %v", prefix, err)
		}
	}
	for _, addr := range []string{"10.0.0.53", "10.0.0.54", "10.0.0.55", "10.0.0.56", "10.0.0.57"} {
		if err := list.RegisterResolver(addr); err != nil {
			t.Fatalf("RegisterResolver(%q) failed: %v", addr, err)
		}
	}
}

const baselinePayload = "mtu=1400\nprofile=fast\nkeepalive=true\nroute=10.1.0.0/16,10.2.0.0/16\ndns=10.0.0.53,10.0.0.54\n"

func TestRegisterOptionRejectsBadSpec(t *testing.T) {
	list := newAllowlist()
	if err := list.RegisterOption(impl.OptionSpec{Key: " ", Kind: impl.KindString}); !errors.Is(err, impl.ErrInvalidOption) {
		t.Fatalf("blank key error = %v, want ErrInvalidOption", err)
	}
	if err := list.RegisterOption(impl.OptionSpec{Key: "mtu", Kind: impl.KindUint, MinUint: 1500, MaxUint: 1280}); !errors.Is(err, impl.ErrInvalidOption) {
		t.Fatalf("inverted uint range error = %v, want ErrInvalidOption", err)
	}
	if err := list.RegisterOption(impl.OptionSpec{Key: "odd", Kind: impl.ValueKind(99)}); !errors.Is(err, impl.ErrInvalidOption) {
		t.Fatalf("unknown kind error = %v, want ErrInvalidOption", err)
	}
	spec := impl.OptionSpec{Key: "mtu", Kind: impl.KindUint, MinUint: 1280, MaxUint: 1500}
	if err := list.RegisterOption(spec); err != nil {
		t.Fatalf("first register failed: %v", err)
	}
	if err := list.RegisterOption(spec); !errors.Is(err, impl.ErrOptionExists) {
		t.Fatalf("duplicate register error = %v, want ErrOptionExists", err)
	}
}

func TestRegisterPrefixAndResolver(t *testing.T) {
	list := newAllowlist()
	if err := list.RegisterPrefix("10.0.0.0/33"); !errors.Is(err, impl.ErrInvalidOption) {
		t.Fatalf("bad prefix error = %v, want ErrInvalidOption", err)
	}
	if err := list.RegisterResolver("10.0.0"); !errors.Is(err, impl.ErrInvalidOption) {
		t.Fatalf("bad resolver error = %v, want ErrInvalidOption", err)
	}
	if err := list.RegisterPrefix("10.0.0.0/8"); err != nil {
		t.Fatalf("first prefix register failed: %v", err)
	}
	if err := list.RegisterPrefix("10.0.0.0/8"); err != nil {
		t.Fatalf("duplicate prefix register failed: %v", err)
	}
	if err := list.RegisterResolver("10.0.0.53"); err != nil {
		t.Fatalf("first resolver register failed: %v", err)
	}
	if err := list.RegisterResolver("10.0.0.53"); err != nil {
		t.Fatalf("duplicate resolver register failed: %v", err)
	}
}

func TestParseHandlesPayloadLines(t *testing.T) {
	list := newAllowlist()
	registerBaseline(t, list)
	if _, err := list.Parse(""); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("empty payload error = %v, want ErrInvalidConfig", err)
	}
	if _, err := list.Parse("# only a comment\n\n"); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("comment-only payload error = %v, want ErrInvalidConfig", err)
	}
	if _, err := list.Parse("mtu\n"); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("line without equals error = %v, want ErrInvalidConfig", err)
	}
	options, err := list.Parse("# tunnel push\n\nmtu=1400\nroute=10.1.0.0/16\n")
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	if len(options) != 2 || options[0].Key != "mtu" || options[0].Value != "1400" || options[1].Key != "route" {
		t.Fatalf("parsed options = %+v, want mtu then route", options)
	}
}

func TestParseKeepsRepeatedKeysForValidation(t *testing.T) {
	list := newAllowlist()
	registerBaseline(t, list)
	options, err := list.Parse("mtu=1400\nmtu=1300\n")
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	if len(options) != 2 {
		t.Fatalf("parsed option count = %d, want 2", len(options))
	}
	if options[0].Value != "1400" || options[1].Value != "1300" {
		t.Fatalf("parsed values = %q/%q, want 1400/1300", options[0].Value, options[1].Value)
	}
}

func TestApplyRejectsUnknownOption(t *testing.T) {
	list := newAllowlist()
	registerBaseline(t, list)
	if _, err := list.Apply("route=10.3.0.0/16\nproxy=10.0.0.53\n"); !errors.Is(err, impl.ErrOptionNotFound) {
		t.Fatalf("unknown option error = %v, want ErrOptionNotFound", err)
	}
	if list.Revision() != 0 {
		t.Fatalf("revision after rejected apply = %d, want 0", list.Revision())
	}
	if state := list.Current(); state.Revision != 0 || len(state.Routes) != 0 {
		t.Fatalf("state after rejected apply = %+v, want empty state", state)
	}
	if stats := list.Stats(); stats.Rejected != 1 {
		t.Fatalf("rejected count = %d, want 1", stats.Rejected)
	}
}

func TestApplyRejectsRepeatedSingleValue(t *testing.T) {
	list := newAllowlist()
	registerBaseline(t, list)
	if _, err := list.Apply("mtu=1400\nmtu=1400\n"); !errors.Is(err, impl.ErrDuplicateSingle) {
		t.Fatalf("repeated single value error = %v, want ErrDuplicateSingle", err)
	}
	if list.Revision() != 0 {
		t.Fatalf("revision after duplicate single = %d, want 0", list.Revision())
	}
}

func TestApplyValidatesUintBounds(t *testing.T) {
	list := newAllowlist()
	registerBaseline(t, list)
	for _, payload := range []string{"mtu=1200\n", "mtu=1600\n", "mtu=fast\n"} {
		if _, err := list.Apply(payload); !errors.Is(err, impl.ErrInvalidValue) {
			t.Fatalf("Apply(%q) error = %v, want ErrInvalidValue", payload, err)
		}
	}
	if _, err := list.Apply("mtu=1500\n"); err != nil {
		t.Fatalf("valid uint apply failed: %v", err)
	}
	if list.Revision() != 1 {
		t.Fatalf("revision = %d, want 1", list.Revision())
	}
	values := list.Current().Options["mtu"]
	if len(values) != 1 || values[0] != "1500" {
		t.Fatalf("mtu values = %v, want [1500]", values)
	}
}

func TestApplyValidatesBoolAndString(t *testing.T) {
	list := newAllowlist()
	registerBaseline(t, list)
	for _, payload := range []string{"keepalive=yes\n", "profile=\n"} {
		if _, err := list.Apply(payload); !errors.Is(err, impl.ErrInvalidValue) {
			t.Fatalf("Apply(%q) error = %v, want ErrInvalidValue", payload, err)
		}
	}
	if _, err := list.Apply("keepalive=false\nprofile=fast\n"); err != nil {
		t.Fatalf("valid bool and string apply failed: %v", err)
	}
	state := list.Current()
	if len(state.Options["keepalive"]) != 1 || state.Options["keepalive"][0] != "false" {
		t.Fatalf("keepalive values = %v, want [false]", state.Options["keepalive"])
	}
	if len(state.Options["profile"]) != 1 || state.Options["profile"][0] != "fast" {
		t.Fatalf("profile values = %v, want [fast]", state.Options["profile"])
	}
}

func TestApplyRejectsBadRoutePrefix(t *testing.T) {
	list := newAllowlist()
	registerBaseline(t, list)
	if _, err := list.Apply("route=172.16.0.0/16\n"); !errors.Is(err, impl.ErrPrefixOutOfRange) {
		t.Fatalf("out of range prefix error = %v, want ErrPrefixOutOfRange", err)
	}
	if _, err := list.Apply("route=10.1.1.1/16\n"); !errors.Is(err, impl.ErrInvalidValue) {
		t.Fatalf("unmasked prefix error = %v, want ErrInvalidValue", err)
	}
	if list.Revision() != 0 {
		t.Fatalf("revision after bad prefix = %d, want 0", list.Revision())
	}
}

func TestApplyRejectsUnregisteredResolver(t *testing.T) {
	list := newAllowlist()
	registerBaseline(t, list)
	if _, err := list.Apply("dns=10.9.9.9\n"); !errors.Is(err, impl.ErrResolverNotAllowed) {
		t.Fatalf("unregistered resolver error = %v, want ErrResolverNotAllowed", err)
	}
	if state := list.Current(); len(state.Resolvers) != 0 {
		t.Fatalf("resolvers after rejected apply = %v, want none", state.Resolvers)
	}
}

func TestApplyEnforcesRouteBudget(t *testing.T) {
	list := newAllowlist()
	registerBaseline(t, list)
	if _, err := list.Apply(baselinePayload); err != nil {
		t.Fatalf("baseline apply failed: %v", err)
	}
	routes := make([]string, 0, 9)
	for i := 0; i < 9; i++ {
		routes = append(routes, "10."+strconv.Itoa(i)+".0.0/16")
	}
	payload := "route=" + strings.Join(routes, ",") + "\n"
	if _, err := list.Apply(payload); !errors.Is(err, impl.ErrOverBudget) {
		t.Fatalf("route budget error = %v, want ErrOverBudget", err)
	}
	if list.Revision() != 1 {
		t.Fatalf("revision after budget rejection = %d, want 1", list.Revision())
	}
	if got := list.Current().Routes; !slices.Equal(got, []string{"10.1.0.0/16", "10.2.0.0/16"}) {
		t.Fatalf("routes after budget rejection = %v, want the previous two", got)
	}
}

func TestApplyEnforcesResolverBudget(t *testing.T) {
	list := newAllowlist()
	registerBaseline(t, list)
	payload := "dns=10.0.0.53,10.0.0.54,10.0.0.55,10.0.0.56,10.0.0.57\n"
	if _, err := list.Apply(payload); !errors.Is(err, impl.ErrOverBudget) {
		t.Fatalf("resolver budget error = %v, want ErrOverBudget", err)
	}
	if list.Revision() != 0 {
		t.Fatalf("revision after resolver budget = %d, want 0", list.Revision())
	}
}

func TestApplyPublishesStateRevisionAndOrder(t *testing.T) {
	list := newAllowlist()
	registerBaseline(t, list)
	result, err := list.Apply(baselinePayload)
	if err != nil {
		t.Fatalf("baseline apply failed: %v", err)
	}
	if result.Revision != 1 || list.Revision() != 1 {
		t.Fatalf("revision = %d/%d, want 1", result.Revision, list.Revision())
	}
	state := list.Current()
	if !slices.Equal(state.Routes, []string{"10.1.0.0/16", "10.2.0.0/16"}) {
		t.Fatalf("routes = %v, want declaration order", state.Routes)
	}
	if !slices.Equal(state.Resolvers, []string{"10.0.0.53", "10.0.0.54"}) {
		t.Fatalf("resolvers = %v, want declaration order", state.Resolvers)
	}
	if values := state.Options["mtu"]; len(values) != 1 || values[0] != "1400" {
		t.Fatalf("mtu values = %v, want [1400]", values)
	}
	stats := list.Stats()
	if stats.Revision != 1 || stats.Routes != 2 || stats.Resolvers != 2 || stats.Options != 5 {
		t.Fatalf("stats = %+v, want revision 1 with five options, two routes and two resolvers", stats)
	}
	if _, err := list.Apply("mtu=1300\nroute=192.168.1.0/24\n"); err != nil {
		t.Fatalf("second apply failed: %v", err)
	}
	state = list.Current()
	if state.Revision != 2 {
		t.Fatalf("second revision = %d, want 2", state.Revision)
	}
	if !slices.Equal(state.Routes, []string{"192.168.1.0/24"}) {
		t.Fatalf("routes after replacement = %v, want only the new route", state.Routes)
	}
	if len(state.Options) != 2 {
		t.Fatalf("option keys after replacement = %d, want 2", len(state.Options))
	}
	if len(state.Options["profile"]) != 0 {
		t.Fatalf("profile survived a full replacement: %v", state.Options["profile"])
	}
}

func TestConcurrentApplyIsAtomic(t *testing.T) {
	list := newAllowlist()
	registerBaseline(t, list)
	payloads := []string{
		baselinePayload,
		"mtu=1300\nroute=192.168.1.0/24,192.168.2.0/24\n",
	}
	const workers = 16
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		payload := payloads[i%len(payloads)]
		wg.Add(1)
		go func(p string) {
			defer wg.Done()
			_, err := list.Apply(p)
			errs <- err
		}(payload)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent apply error = %v", err)
		}
	}
	if list.Revision() != workers {
		t.Fatalf("revision = %d, want %d", list.Revision(), workers)
	}
	routes := list.Current().Routes
	wantA := []string{"10.1.0.0/16", "10.2.0.0/16"}
	wantB := []string{"192.168.1.0/24", "192.168.2.0/24"}
	if !slices.Equal(routes, wantA) && !slices.Equal(routes, wantB) {
		t.Fatalf("routes = %v, want one complete configuration", routes)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	list := newAllowlist()
	registerBaseline(t, list)
	if _, err := list.Apply(baselinePayload); err != nil {
		t.Fatalf("baseline apply failed: %v", err)
	}
	data, err := list.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newAllowlist()
	registerBaseline(t, restored)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if !reflect.DeepEqual(restored.Current(), list.Current()) {
		t.Fatalf("restored state = %+v, want %+v", restored.Current(), list.Current())
	}
	if restored.Revision() != list.Revision() {
		t.Fatalf("restored revision = %d, want %d", restored.Revision(), list.Revision())
	}
	if err := restored.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := restored.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if !reflect.DeepEqual(restored.Current(), list.Current()) {
		t.Fatalf("bad restore changed state to %+v", restored.Current())
	}
}
