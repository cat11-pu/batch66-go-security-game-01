package task

import (
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported while validating extended requests and driving tunnels.
var (
	ErrInvalidArgument    = errors.New("invalid argument")
	ErrProtocolExists     = errors.New("protocol already registered")
	ErrProtocolBudget     = errors.New("protocol budget exhausted")
	ErrProtocolUnknown    = errors.New("protocol not registered")
	ErrMethodNotAllowed   = errors.New("method not allowed")
	ErrForbiddenField     = errors.New("forbidden connect field")
	ErrAuthorityPort      = errors.New("authority requires an explicit port")
	ErrResolveFailed      = errors.New("authority resolution failed")
	ErrTunnelExists       = errors.New("tunnel already exists")
	ErrTunnelNotFound     = errors.New("tunnel not found")
	ErrTunnelClosed       = errors.New("tunnel closed")
	ErrTunnelBudget       = errors.New("tunnel budget exhausted")
	ErrNotForwarding      = errors.New("tunnel is not forwarding")
	ErrFirstFrameMismatch = errors.New("upstream first frame mismatch")
	ErrForwardBudget      = errors.New("forward budget exhausted")
	ErrBadSnapshot        = errors.New("malformed tunnel snapshot")
)

// Tunnel states.
const (
	StateAwaitingFirstFrame = "awaiting-first-frame"
	StateForwarding         = "forwarding"
	StateClosed             = "closed"
)

// ReasonFirstFrameMismatch is recorded when the upstream preface does not
// match the registered protocol.
const ReasonFirstFrameMismatch = "first-frame-mismatch"

// TunnelConfig bounds one binder. A non-positive bound means unlimited.
type TunnelConfig struct {
	MaxTunnels      int
	MaxProtocols    int
	MaxAddresses    int
	MaxForwardBytes int
	InitialWindow   int
	MaxWindow       int
}

// ConnectRequest is the extended CONNECT request presented for one stream.
type ConnectRequest struct {
	Method    string
	Protocol  string
	Scheme    string
	Path      string
	Authority string
}

// Binding is one resolved authority shared by the tunnels that use it.
type Binding struct {
	Authority string
	Addresses []string
	RefCount  int
	Released  bool
}

// Tunnel is one established or attempted tunnel.
type Tunnel struct {
	StreamID  uint32
	Protocol  string
	Authority string
	Addresses []string
	State     string
	Forwarded int
	Window    int
}

// FrameVerdict is the disposition of one upstream frame.
type FrameVerdict struct {
	Accepted  bool
	Waiting   bool
	Forwarded int
	Paused    bool
	Closed    bool
	Reason    string
}

// WriteResult reports how many tunnel bytes were forwarded.
type WriteResult struct {
	Forwarded int
	Paused    bool
	Window    int
}

// TunnelStats counts the activity of one binder.
type TunnelStats struct {
	Open                 int
	Closed               int
	Bindings             int
	FirstFrameMismatches int
	PausedWrites         int
	ForwardedBytes       int
}

// H2ConnectTunnelBinder owns registered protocols, resolved authority bindings
// and the tunnels bound to them.
type H2ConnectTunnelBinder struct {
	cfg TunnelConfig
	mu  sync.Mutex
}

// NewH2ConnectTunnelBinder builds an empty binder with the given bounds.
func NewH2ConnectTunnelBinder(cfg TunnelConfig) *H2ConnectTunnelBinder {
	return &H2ConnectTunnelBinder{cfg: cfg}
}

// Config returns the bounds the binder was built with.
func (b *H2ConnectTunnelBinder) Config() TunnelConfig {
	return b.cfg
}

// RegisterProtocol records the preface expected from the upstream peer.
func (b *H2ConnectTunnelBinder) RegisterProtocol(name string, preface []byte) error {
	return errNotImplemented
}

// ProtocolRegistered reports whether a protocol name is registered.
func (b *H2ConnectTunnelBinder) ProtocolRegistered(name string) bool {
	return false
}

// RegisterAuthority records or replaces the address set of one authority.
func (b *H2ConnectTunnelBinder) RegisterAuthority(authority string, addresses []string) error {
	return errNotImplemented
}

// OpenTunnel validates one extended CONNECT request and binds it to the
// current resolution of its authority.
func (b *H2ConnectTunnelBinder) OpenTunnel(streamID uint32, req ConnectRequest) (Tunnel, error) {
	return Tunnel{}, errNotImplemented
}

// UpstreamFrame feeds upstream bytes to a tunnel and checks its first frame.
func (b *H2ConnectTunnelBinder) UpstreamFrame(streamID uint32, data []byte) (FrameVerdict, error) {
	return FrameVerdict{}, errNotImplemented
}

// Write forwards tunnel bytes within the current flow-control window.
func (b *H2ConnectTunnelBinder) Write(streamID uint32, data []byte) (WriteResult, error) {
	return WriteResult{}, errNotImplemented
}

// GrantWindow adds flow-control credit to a tunnel.
func (b *H2ConnectTunnelBinder) GrantWindow(streamID uint32, n int) error {
	return errNotImplemented
}

// CloseTunnel releases a tunnel and its binding reference.
func (b *H2ConnectTunnelBinder) CloseTunnel(streamID uint32) error {
	return errNotImplemented
}

// Lookup returns one tunnel.
func (b *H2ConnectTunnelBinder) Lookup(streamID uint32) (Tunnel, bool) {
	return Tunnel{}, false
}

// Binding returns the active binding of one authority.
func (b *H2ConnectTunnelBinder) Binding(authority string) (Binding, bool) {
	return Binding{}, false
}

// Stats reports the counters of the binder.
func (b *H2ConnectTunnelBinder) Stats() TunnelStats {
	return TunnelStats{}
}

// Snapshot exports protocols, bindings, tunnels and counters.
func (b *H2ConnectTunnelBinder) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole binder state with a snapshot.
func (b *H2ConnectTunnelBinder) Restore(data []byte) error {
	return errNotImplemented
}
