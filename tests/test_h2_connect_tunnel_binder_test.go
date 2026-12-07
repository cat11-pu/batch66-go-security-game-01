package task

import (
	"errors"
	"reflect"
	"testing"

	impl "gsb/batch66-go-safety-net-14"
)

var testPreface = []byte("PRI * HTTP/2.0\r\n\r\n")

func newBinder(cfg impl.TunnelConfig) *impl.H2ConnectTunnelBinder {
	return impl.NewH2ConnectTunnelBinder(cfg)
}

func registerProtocol(t *testing.T, b *impl.H2ConnectTunnelBinder, name string, preface []byte) {
	t.Helper()
	if err := b.RegisterProtocol(name, preface); err != nil {
		t.Fatalf("RegisterProtocol(%q) failed: %v", name, err)
	}
}

func registerAuthority(t *testing.T, b *impl.H2ConnectTunnelBinder, authority string, addresses []string) {
	t.Helper()
	if err := b.RegisterAuthority(authority, addresses); err != nil {
		t.Fatalf("RegisterAuthority(%q) failed: %v", authority, err)
	}
}

func connectRequest(authority string) impl.ConnectRequest {
	return impl.ConnectRequest{Method: "CONNECT", Protocol: "h2", Authority: authority}
}

func openTunnel(t *testing.T, b *impl.H2ConnectTunnelBinder, streamID uint32, req impl.ConnectRequest) impl.Tunnel {
	t.Helper()
	tunnel, err := b.OpenTunnel(streamID, req)
	if err != nil {
		t.Fatalf("OpenTunnel(%d, %+v) failed: %v", streamID, req, err)
	}
	return tunnel
}

func TestRegisterProtocolValidates(t *testing.T) {
	b := newBinder(impl.TunnelConfig{MaxTunnels: 4, MaxProtocols: 1, MaxAddresses: 4, InitialWindow: 10, MaxWindow: 20})
	if err := b.RegisterProtocol("", testPreface); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("blank protocol error = %v, want ErrInvalidArgument", err)
	}
	if err := b.RegisterProtocol("h2", nil); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty preface error = %v, want ErrInvalidArgument", err)
	}
	registerProtocol(t, b, "h2", testPreface)
	if !b.ProtocolRegistered("h2") {
		t.Fatal("registered protocol is reported missing")
	}
	if err := b.RegisterProtocol("h2", testPreface); !errors.Is(err, impl.ErrProtocolExists) {
		t.Fatalf("duplicate protocol error = %v, want ErrProtocolExists", err)
	}
	if err := b.RegisterProtocol("h2c", testPreface); !errors.Is(err, impl.ErrProtocolBudget) {
		t.Fatalf("protocol budget error = %v, want ErrProtocolBudget", err)
	}
}

func TestRegisterAuthorityRequiresPort(t *testing.T) {
	b := newBinder(impl.TunnelConfig{MaxTunnels: 4, MaxProtocols: 4, MaxAddresses: 4, InitialWindow: 10, MaxWindow: 20})
	addresses := []string{"10.0.0.1"}
	if err := b.RegisterAuthority("example.com", addresses); !errors.Is(err, impl.ErrAuthorityPort) {
		t.Fatalf("missing port error = %v, want ErrAuthorityPort", err)
	}
	if err := b.RegisterAuthority("example.com:0", addresses); !errors.Is(err, impl.ErrAuthorityPort) {
		t.Fatalf("zero port error = %v, want ErrAuthorityPort", err)
	}
	if err := b.RegisterAuthority("example.com:70000", addresses); !errors.Is(err, impl.ErrAuthorityPort) {
		t.Fatalf("oversized port error = %v, want ErrAuthorityPort", err)
	}
	if err := b.RegisterAuthority("example.com:443", nil); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty address set error = %v, want ErrInvalidArgument", err)
	}
	registerAuthority(t, b, "example.com:443", addresses)
	registerAuthority(t, b, "example.com:443", []string{"10.0.0.2"})
}

func TestOpenTunnelRequiresConnectMethod(t *testing.T) {
	b := newBinder(impl.TunnelConfig{MaxTunnels: 4, MaxProtocols: 4, MaxAddresses: 4, InitialWindow: 10, MaxWindow: 20})
	registerProtocol(t, b, "h2", testPreface)
	registerAuthority(t, b, "example.com:443", []string{"10.0.0.1"})

	req := connectRequest("example.com:443")
	req.Method = "GET"
	if _, err := b.OpenTunnel(1, req); !errors.Is(err, impl.ErrMethodNotAllowed) {
		t.Fatalf("non-connect method error = %v, want ErrMethodNotAllowed", err)
	}
	if _, ok := b.Lookup(1); ok {
		t.Fatal("rejected request created a tunnel")
	}
}

func TestOpenTunnelRequiresRegisteredProtocol(t *testing.T) {
	b := newBinder(impl.TunnelConfig{MaxTunnels: 4, MaxProtocols: 4, MaxAddresses: 4, InitialWindow: 10, MaxWindow: 20})
	registerProtocol(t, b, "h2", testPreface)
	registerAuthority(t, b, "example.com:443", []string{"10.0.0.1"})

	req := connectRequest("example.com:443")
	req.Protocol = "h2c"
	if _, err := b.OpenTunnel(1, req); !errors.Is(err, impl.ErrProtocolUnknown) {
		t.Fatalf("unknown protocol error = %v, want ErrProtocolUnknown", err)
	}
}

func TestOpenTunnelRejectsSchemeAndPath(t *testing.T) {
	b := newBinder(impl.TunnelConfig{MaxTunnels: 4, MaxProtocols: 4, MaxAddresses: 4, InitialWindow: 10, MaxWindow: 20})
	registerProtocol(t, b, "h2", testPreface)
	registerAuthority(t, b, "example.com:443", []string{"10.0.0.1"})

	withScheme := connectRequest("example.com:443")
	withScheme.Scheme = "https"
	if _, err := b.OpenTunnel(1, withScheme); !errors.Is(err, impl.ErrForbiddenField) {
		t.Fatalf("scheme error = %v, want ErrForbiddenField", err)
	}
	withPath := connectRequest("example.com:443")
	withPath.Path = "/"
	if _, err := b.OpenTunnel(1, withPath); !errors.Is(err, impl.ErrForbiddenField) {
		t.Fatalf("path error = %v, want ErrForbiddenField", err)
	}
}

func TestOpenTunnelRequiresResolution(t *testing.T) {
	b := newBinder(impl.TunnelConfig{MaxTunnels: 4, MaxProtocols: 4, MaxAddresses: 4, InitialWindow: 10, MaxWindow: 20})
	registerProtocol(t, b, "h2", testPreface)

	if _, err := b.OpenTunnel(1, connectRequest("unknown.example:443")); !errors.Is(err, impl.ErrResolveFailed) {
		t.Fatalf("unresolved authority error = %v, want ErrResolveFailed", err)
	}
	if stats := b.Stats(); stats.Open != 0 || stats.Bindings != 0 {
		t.Fatalf("stats after failed resolution = %+v, want no tunnel and no binding", stats)
	}
}

func TestOpenTunnelBindsAddressSnapshot(t *testing.T) {
	b := newBinder(impl.TunnelConfig{MaxTunnels: 4, MaxProtocols: 4, MaxAddresses: 4, InitialWindow: 10, MaxWindow: 20})
	registerProtocol(t, b, "h2", testPreface)
	registerAuthority(t, b, "example.com:443", []string{"10.0.0.1", "10.0.0.2"})

	tunnel := openTunnel(t, b, 1, connectRequest("example.com:443"))
	if tunnel.StreamID != 1 || tunnel.Protocol != "h2" || tunnel.Authority != "example.com:443" {
		t.Fatalf("tunnel identity = %+v, want stream 1 on h2", tunnel)
	}
	if tunnel.State != impl.StateAwaitingFirstFrame || tunnel.Window != 10 {
		t.Fatalf("tunnel state = %+v, want awaiting first frame with window 10", tunnel)
	}
	if !reflect.DeepEqual(tunnel.Addresses, []string{"10.0.0.1", "10.0.0.2"}) {
		t.Fatalf("tunnel addresses = %v, want the resolved set", tunnel.Addresses)
	}
	binding, ok := b.Binding("example.com:443")
	if !ok || binding.RefCount != 1 || binding.Released || len(binding.Addresses) != 2 {
		t.Fatalf("binding = %+v/%v, want one reference to two addresses", binding, ok)
	}
	stats := b.Stats()
	if stats.Open != 1 || stats.Bindings != 1 {
		t.Fatalf("stats = %+v, want one open tunnel and one binding", stats)
	}
}

func TestResolutionChangeDoesNotAffectLiveTunnel(t *testing.T) {
	b := newBinder(impl.TunnelConfig{MaxTunnels: 4, MaxProtocols: 4, MaxAddresses: 4, InitialWindow: 10, MaxWindow: 20})
	registerProtocol(t, b, "h2", testPreface)
	registerAuthority(t, b, "example.com:443", []string{"10.0.0.1"})
	openTunnel(t, b, 1, connectRequest("example.com:443"))

	registerAuthority(t, b, "example.com:443", []string{"10.0.0.2", "10.0.0.3"})
	tunnel, ok := b.Lookup(1)
	if !ok || !reflect.DeepEqual(tunnel.Addresses, []string{"10.0.0.1"}) {
		t.Fatalf("tunnel after re-resolution = %+v/%v, want the original address", tunnel, ok)
	}
	binding, ok := b.Binding("example.com:443")
	if !ok || !reflect.DeepEqual(binding.Addresses, []string{"10.0.0.1"}) {
		t.Fatalf("binding after re-resolution = %+v/%v, want the original address", binding, ok)
	}
}

func TestFirstFrameMustMatchPreface(t *testing.T) {
	b := newBinder(impl.TunnelConfig{MaxTunnels: 4, MaxProtocols: 4, MaxAddresses: 4, InitialWindow: 10, MaxWindow: 20})
	registerProtocol(t, b, "h2", testPreface)
	registerAuthority(t, b, "example.com:443", []string{"10.0.0.1"})
	openTunnel(t, b, 1, connectRequest("example.com:443"))

	wrong := []byte("PRI * HTTP/1.1\r\n\r\n")
	verdict, err := b.UpstreamFrame(1, wrong)
	if !errors.Is(err, impl.ErrFirstFrameMismatch) {
		t.Fatalf("mismatched preface error = %v, want ErrFirstFrameMismatch", err)
	}
	if !verdict.Closed || verdict.Forwarded != 0 || verdict.Reason != impl.ReasonFirstFrameMismatch {
		t.Fatalf("verdict = %+v, want a closed tunnel with no forwarding", verdict)
	}
	if tunnel, ok := b.Lookup(1); !ok || tunnel.State != impl.StateClosed {
		t.Fatalf("tunnel after mismatch = %+v/%v, want closed", tunnel, ok)
	}
	if stats := b.Stats(); stats.FirstFrameMismatches != 1 {
		t.Fatalf("stats = %+v, want one first frame mismatch", stats)
	}
	if _, err := b.Write(1, []byte("x")); !errors.Is(err, impl.ErrTunnelClosed) {
		t.Fatalf("write after mismatch error = %v, want ErrTunnelClosed", err)
	}
}

func TestFirstFrameMatchMovesToForwarding(t *testing.T) {
	b := newBinder(impl.TunnelConfig{MaxTunnels: 4, MaxProtocols: 4, MaxAddresses: 4, InitialWindow: 10, MaxWindow: 20})
	registerProtocol(t, b, "h2", testPreface)
	registerAuthority(t, b, "example.com:443", []string{"10.0.0.1"})
	openTunnel(t, b, 1, connectRequest("example.com:443"))

	verdict, err := b.UpstreamFrame(1, testPreface)
	if err != nil {
		t.Fatalf("matching preface failed: %v", err)
	}
	if !verdict.Accepted || verdict.Closed || verdict.Forwarded != 0 {
		t.Fatalf("verdict = %+v, want an accepted preface with no forwarded bytes", verdict)
	}
	if tunnel, ok := b.Lookup(1); !ok || tunnel.State != impl.StateForwarding {
		t.Fatalf("tunnel after preface = %+v/%v, want forwarding", tunnel, ok)
	}
	result, err := b.Write(1, []byte("data"))
	if err != nil {
		t.Fatalf("Write failed: %v", err)
	}
	if result.Forwarded != 4 || result.Paused || result.Window != 6 {
		t.Fatalf("write result = %+v, want four bytes forwarded with six left", result)
	}
	if stats := b.Stats(); stats.ForwardedBytes != 4 {
		t.Fatalf("stats = %+v, want four forwarded bytes", stats)
	}
}

func TestWritePausesWhenWindowExhausted(t *testing.T) {
	b := newBinder(impl.TunnelConfig{MaxTunnels: 4, MaxProtocols: 4, MaxAddresses: 4, InitialWindow: 4, MaxWindow: 20})
	registerProtocol(t, b, "h2", testPreface)
	registerAuthority(t, b, "example.com:443", []string{"10.0.0.1"})
	openTunnel(t, b, 1, connectRequest("example.com:443"))
	if _, err := b.UpstreamFrame(1, testPreface); err != nil {
		t.Fatalf("UpstreamFrame failed: %v", err)
	}

	first, err := b.Write(1, []byte("abcdef"))
	if err != nil {
		t.Fatalf("Write failed: %v", err)
	}
	if first.Forwarded != 4 || !first.Paused || first.Window != 0 {
		t.Fatalf("first write = %+v, want four bytes forwarded and paused", first)
	}
	second, err := b.Write(1, []byte("g"))
	if err != nil {
		t.Fatalf("paused write failed: %v", err)
	}
	if second.Forwarded != 0 || !second.Paused {
		t.Fatalf("second write = %+v, want a paused write", second)
	}
	if err := b.GrantWindow(1, 2); err != nil {
		t.Fatalf("GrantWindow failed: %v", err)
	}
	third, err := b.Write(1, []byte("ghi"))
	if err != nil {
		t.Fatalf("Write after grant failed: %v", err)
	}
	if third.Forwarded != 2 || !third.Paused || third.Window != 0 {
		t.Fatalf("third write = %+v, want two bytes forwarded and paused", third)
	}
	if stats := b.Stats(); stats.PausedWrites != 3 || stats.ForwardedBytes != 6 {
		t.Fatalf("stats = %+v, want three paused writes and six bytes", stats)
	}
}

func TestWriteRequiresForwardingState(t *testing.T) {
	b := newBinder(impl.TunnelConfig{MaxTunnels: 4, MaxProtocols: 4, MaxAddresses: 4, InitialWindow: 10, MaxWindow: 20})
	registerProtocol(t, b, "h2", testPreface)
	registerAuthority(t, b, "example.com:443", []string{"10.0.0.1"})
	openTunnel(t, b, 1, connectRequest("example.com:443"))

	if _, err := b.Write(1, []byte("x")); !errors.Is(err, impl.ErrNotForwarding) {
		t.Fatalf("write before preface error = %v, want ErrNotForwarding", err)
	}
	if tunnel, ok := b.Lookup(1); !ok || tunnel.Window != 10 || tunnel.Forwarded != 0 {
		t.Fatalf("tunnel after rejected write = %+v/%v, want an untouched window", tunnel, ok)
	}
}

func TestCloseReleasesBindingAndIsIdempotent(t *testing.T) {
	b := newBinder(impl.TunnelConfig{MaxTunnels: 4, MaxProtocols: 4, MaxAddresses: 4, InitialWindow: 10, MaxWindow: 20})
	registerProtocol(t, b, "h2", testPreface)
	registerAuthority(t, b, "example.com:443", []string{"10.0.0.1"})
	openTunnel(t, b, 1, connectRequest("example.com:443"))

	if err := b.CloseTunnel(1); err != nil {
		t.Fatalf("CloseTunnel failed: %v", err)
	}
	if tunnel, ok := b.Lookup(1); !ok || tunnel.State != impl.StateClosed {
		t.Fatalf("tunnel after close = %+v/%v, want closed", tunnel, ok)
	}
	if _, ok := b.Binding("example.com:443"); ok {
		t.Fatal("binding survived the last tunnel close")
	}
	if err := b.CloseTunnel(1); err != nil {
		t.Fatalf("second close failed: %v", err)
	}
	if _, err := b.Write(1, []byte("x")); !errors.Is(err, impl.ErrTunnelClosed) {
		t.Fatalf("write after close error = %v, want ErrTunnelClosed", err)
	}
	stats := b.Stats()
	if stats.Open != 0 || stats.Closed != 1 || stats.Bindings != 0 {
		t.Fatalf("stats after close = %+v, want no open tunnel and no binding", stats)
	}
}

func TestTunnelAndForwardBudgets(t *testing.T) {
	limited := newBinder(impl.TunnelConfig{MaxTunnels: 1, MaxProtocols: 4, MaxAddresses: 4, InitialWindow: 10, MaxWindow: 20})
	registerProtocol(t, limited, "h2", testPreface)
	registerAuthority(t, limited, "one.example:443", []string{"10.0.0.1"})
	registerAuthority(t, limited, "two.example:443", []string{"10.0.0.2"})
	openTunnel(t, limited, 1, connectRequest("one.example:443"))
	if _, err := limited.OpenTunnel(2, connectRequest("two.example:443")); !errors.Is(err, impl.ErrTunnelBudget) {
		t.Fatalf("tunnel budget error = %v, want ErrTunnelBudget", err)
	}

	small := newBinder(impl.TunnelConfig{MaxTunnels: 4, MaxProtocols: 4, MaxAddresses: 4, MaxForwardBytes: 4, InitialWindow: 100, MaxWindow: 200})
	registerProtocol(t, small, "h2", testPreface)
	registerAuthority(t, small, "example.com:443", []string{"10.0.0.1"})
	openTunnel(t, small, 1, connectRequest("example.com:443"))
	if _, err := small.UpstreamFrame(1, testPreface); err != nil {
		t.Fatalf("UpstreamFrame failed: %v", err)
	}
	if _, err := small.Write(1, []byte("abcde")); !errors.Is(err, impl.ErrForwardBudget) {
		t.Fatalf("forward budget error = %v, want ErrForwardBudget", err)
	}
	if stats := small.Stats(); stats.ForwardedBytes != 0 {
		t.Fatalf("stats after forward budget = %+v, want no forwarded bytes", stats)
	}
	if tunnel, ok := small.Lookup(1); !ok || tunnel.Window != 100 || tunnel.Forwarded != 0 {
		t.Fatalf("tunnel after forward budget = %+v/%v, want an unchanged window", tunnel, ok)
	}
}

func TestSnapshotRestorePreservesTunnels(t *testing.T) {
	cfg := impl.TunnelConfig{MaxTunnels: 4, MaxProtocols: 4, MaxAddresses: 4, InitialWindow: 10, MaxWindow: 20}
	b := newBinder(cfg)
	registerProtocol(t, b, "h2", testPreface)
	registerAuthority(t, b, "example.com:443", []string{"10.0.0.1"})
	openTunnel(t, b, 1, connectRequest("example.com:443"))
	if _, err := b.UpstreamFrame(1, testPreface); err != nil {
		t.Fatalf("UpstreamFrame failed: %v", err)
	}
	if _, err := b.Write(1, []byte("ab")); err != nil {
		t.Fatalf("Write failed: %v", err)
	}

	data, err := b.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newBinder(cfg)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	tunnel, ok := restored.Lookup(1)
	if !ok || tunnel.State != impl.StateForwarding || tunnel.Forwarded != 2 || tunnel.Window != 8 {
		t.Fatalf("restored tunnel = %+v/%v, want forwarding with two bytes sent", tunnel, ok)
	}
	if !reflect.DeepEqual(tunnel.Addresses, []string{"10.0.0.1"}) {
		t.Fatalf("restored addresses = %v, want the bound set", tunnel.Addresses)
	}
	binding, ok := restored.Binding("example.com:443")
	if !ok || binding.RefCount != 1 {
		t.Fatalf("restored binding = %+v/%v, want one reference", binding, ok)
	}
	if _, err := restored.Write(1, []byte("cde")); err != nil {
		t.Fatalf("write after restore failed: %v", err)
	}
	if tunnel, ok := restored.Lookup(1); !ok || tunnel.Forwarded != 5 || tunnel.Window != 5 {
		t.Fatalf("tunnel after restored write = %+v/%v, want five bytes sent", tunnel, ok)
	}
	if err := restored.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if tunnel, ok := restored.Lookup(1); !ok || tunnel.Forwarded != 5 {
		t.Fatalf("tunnel after rejected restore = %+v/%v, want the previous state", tunnel, ok)
	}
}
