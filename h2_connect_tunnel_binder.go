package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"sync"
)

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

const (
	snapshotMagic   = "gsb-batch66-go-safety-net-14-h2-connect-tunnel-binder"
	snapshotVersion = 1
)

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

// bindingState is the mutable, reference-counted binding for one authority.
type bindingState struct {
	Authority string
	Addresses []string
	RefCount  int
	Released  bool
}

// tunnelState holds the live runtime state of one stream.
type tunnelState struct {
	streamID  uint32
	protocol  string
	authority string
	addresses []string
	state     string
	forwarded int
	window    int
	preface   []byte
	pending   []byte
	binding   *bindingState
}

func (t *tunnelState) dto() Tunnel {
	return Tunnel{
		StreamID:  t.streamID,
		Protocol:  t.protocol,
		Authority: t.authority,
		Addresses: cloneStrings(t.addresses),
		State:     t.state,
		Forwarded: t.forwarded,
		Window:    t.window,
	}
}

// H2ConnectTunnelBinder owns registered protocols, resolved authority bindings
// and the tunnels bound to them.
type H2ConnectTunnelBinder struct {
	cfg         TunnelConfig
	mu          sync.Mutex
	protocols   map[string][]byte
	resolutions map[string][]string
	bindings    map[string]*bindingState
	tunnels     map[uint32]*tunnelState
	stats       TunnelStats
}

// NewH2ConnectTunnelBinder builds an empty binder with the given bounds.
func NewH2ConnectTunnelBinder(cfg TunnelConfig) *H2ConnectTunnelBinder {
	return &H2ConnectTunnelBinder{
		cfg:         cfg,
		protocols:   make(map[string][]byte),
		resolutions: make(map[string][]string),
		bindings:    make(map[string]*bindingState),
		tunnels:     make(map[uint32]*tunnelState),
	}
}

// Config returns the bounds the binder was built with.
func (b *H2ConnectTunnelBinder) Config() TunnelConfig {
	return b.cfg
}

func cloneBytes(in []byte) []byte {
	if len(in) == 0 {
		return nil
	}
	out := make([]byte, len(in))
	copy(out, in)
	return out
}

func cloneStrings(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	out := make([]string, len(in))
	copy(out, in)
	return out
}

// parseAuthority validates the explicit host:port form. It returns the parsed
// port and reports whether a user-info segment (user[:pass]@) is present.
func parseAuthority(authority string) (port int, userInfo bool, err error) {
	hostPort := authority
	if at := strings.LastIndex(authority, "@"); at >= 0 {
		userInfo = true
		hostPort = authority[at+1:]
	}

	portText := ""
	if strings.HasPrefix(hostPort, "[") {
		closing := strings.Index(hostPort, "]")
		if closing < 0 {
			return 0, userInfo, ErrAuthorityPort
		}
		rest := hostPort[closing+1:]
		if !strings.HasPrefix(rest, ":") {
			return 0, userInfo, ErrAuthorityPort
		}
		portText = rest[1:]
	} else {
		colon := strings.LastIndex(hostPort, ":")
		if colon < 0 {
			return 0, userInfo, ErrAuthorityPort
		}
		if strings.Contains(hostPort[:colon], ":") {
			return 0, userInfo, ErrAuthorityPort
		}
		portText = hostPort[colon+1:]
	}

	if portText == "" {
		return 0, userInfo, ErrAuthorityPort
	}
	parsed, convErr := strconv.Atoi(portText)
	if convErr != nil || parsed < 1 || parsed > 65535 {
		return 0, userInfo, ErrAuthorityPort
	}
	return parsed, userInfo, nil
}

func initialWindow(cfg TunnelConfig) int {
	window := cfg.InitialWindow
	if window < 0 {
		window = 0
	}
	if cfg.MaxWindow > 0 && window > cfg.MaxWindow {
		window = cfg.MaxWindow
	}
	return window
}

// RegisterProtocol records the preface expected from the upstream peer.
func (b *H2ConnectTunnelBinder) RegisterProtocol(name string, preface []byte) error {
	if name == "" || len(preface) == 0 {
		return ErrInvalidArgument
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	if _, exists := b.protocols[name]; exists {
		return ErrProtocolExists
	}
	if b.cfg.MaxProtocols > 0 && len(b.protocols) >= b.cfg.MaxProtocols {
		return ErrProtocolBudget
	}
	b.protocols[name] = cloneBytes(preface)
	return nil
}

// ProtocolRegistered reports whether a protocol name is registered.
func (b *H2ConnectTunnelBinder) ProtocolRegistered(name string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	_, ok := b.protocols[name]
	return ok
}

// RegisterAuthority records or replaces the address set of one authority.
func (b *H2ConnectTunnelBinder) RegisterAuthority(authority string, addresses []string) error {
	if _, _, err := parseAuthority(authority); err != nil {
		return err
	}
	if len(addresses) == 0 {
		return ErrInvalidArgument
	}
	if b.cfg.MaxAddresses > 0 && len(addresses) > b.cfg.MaxAddresses {
		return ErrInvalidArgument
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	b.resolutions[authority] = cloneStrings(addresses)
	return nil
}

// OpenTunnel validates one extended CONNECT request and binds it to the
// current resolution of its authority.
func (b *H2ConnectTunnelBinder) OpenTunnel(streamID uint32, req ConnectRequest) (Tunnel, error) {
	if req.Method != "CONNECT" {
		return Tunnel{}, ErrMethodNotAllowed
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	preface, ok := b.protocols[req.Protocol]
	if !ok {
		return Tunnel{}, ErrProtocolUnknown
	}
	if req.Scheme != "" || req.Path != "" {
		return Tunnel{}, ErrForbiddenField
	}

	if _, userInfo, err := parseAuthority(req.Authority); err != nil {
		return Tunnel{}, ErrInvalidArgument
	} else if userInfo {
		return Tunnel{}, ErrInvalidArgument
	}

	if streamID == 0 {
		return Tunnel{}, ErrInvalidArgument
	}
	if _, occupied := b.tunnels[streamID]; occupied {
		return Tunnel{}, ErrTunnelExists
	}
	if b.cfg.MaxTunnels > 0 && b.stats.Open >= b.cfg.MaxTunnels {
		return Tunnel{}, ErrTunnelBudget
	}

	addresses, resolved := b.resolutions[req.Authority]
	if !resolved {
		return Tunnel{}, ErrResolveFailed
	}

	addressSnapshot := cloneStrings(addresses)

	// Binding lookup/creation, refcount increment and tunnel registration
	// happen in this single critical section so a tunnel can never exist
	// without its binding.
	binding, shared := b.bindings[req.Authority]
	if !shared {
		binding = &bindingState{
			Authority: req.Authority,
			Addresses: cloneStrings(addressSnapshot),
		}
		b.bindings[req.Authority] = binding
	}
	binding.RefCount++

	tunnel := &tunnelState{
		streamID:  streamID,
		protocol:  req.Protocol,
		authority: req.Authority,
		addresses: addressSnapshot,
		state:     StateAwaitingFirstFrame,
		window:    initialWindow(b.cfg),
		preface:   cloneBytes(preface),
		binding:   binding,
	}
	b.tunnels[streamID] = tunnel

	b.stats.Open++
	b.stats.Bindings = len(b.bindings)

	return tunnel.dto(), nil
}

// deliverLocked forwards bytes under the per-tunnel window and the binder-wide
// cumulative forward budget. It must be called with b.mu held. A budget breach
// returns ErrForwardBudget without mutating any state.
func (b *H2ConnectTunnelBinder) deliverLocked(tunnel *tunnelState, data []byte) (int, bool, error) {
	requested := len(data)

	credits := tunnel.window
	if credits < 0 {
		credits = 0
	}
	forwarded := requested
	if forwarded > credits {
		forwarded = credits
	}

	if b.cfg.MaxForwardBytes > 0 {
		remaining := b.cfg.MaxForwardBytes - b.stats.ForwardedBytes
		if remaining < 0 {
			remaining = 0
		}
		if forwarded > remaining {
			return 0, false, ErrForwardBudget
		}
	}

	if forwarded > 0 {
		tunnel.window -= forwarded
		tunnel.forwarded += forwarded
		b.stats.ForwardedBytes += forwarded
	}
	paused := forwarded < requested
	return forwarded, paused, nil
}

// UpstreamFrame feeds upstream bytes to a tunnel and checks its first frame.
func (b *H2ConnectTunnelBinder) UpstreamFrame(streamID uint32, data []byte) (FrameVerdict, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	tunnel, ok := b.tunnels[streamID]
	if !ok {
		return FrameVerdict{}, ErrTunnelNotFound
	}
	if tunnel.state == StateClosed {
		return FrameVerdict{Closed: true}, ErrTunnelClosed
	}

	if tunnel.state == StateForwarding {
		forwarded, paused, err := b.deliverLocked(tunnel, data)
		if err != nil {
			return FrameVerdict{Accepted: true}, err
		}
		return FrameVerdict{
			Accepted:  true,
			Forwarded: forwarded,
			Paused:    paused,
			Closed:    false,
		}, nil
	}

	// Accumulate the first frame until the registered prefix is complete or
	// a divergence proves the prefix cannot match.
	tunnel.pending = append(tunnel.pending, data...)
	preface := tunnel.preface
	prefaceLength := len(preface)

	if len(tunnel.pending) < prefaceLength {
		if bytes.HasPrefix(preface, tunnel.pending) {
			return FrameVerdict{Waiting: true}, nil
		}
		return b.rejectFirstFrameLocked(tunnel)
	}

	if !bytes.Equal(tunnel.pending[:prefaceLength], preface) {
		return b.rejectFirstFrameLocked(tunnel)
	}

	tunnel.state = StateForwarding
	excess := cloneBytes(tunnel.pending[prefaceLength:])
	tunnel.pending = nil

	verdict := FrameVerdict{Accepted: true}
	if len(excess) > 0 {
		forwarded, paused, err := b.deliverLocked(tunnel, excess)
		if err != nil {
			return verdict, err
		}
		verdict.Forwarded = forwarded
		verdict.Paused = paused
	}
	return verdict, nil
}

func (b *H2ConnectTunnelBinder) rejectFirstFrameLocked(tunnel *tunnelState) (FrameVerdict, error) {
	b.stats.FirstFrameMismatches++
	b.closeTunnelLocked(tunnel)
	return FrameVerdict{
		Accepted:  false,
		Forwarded: 0,
		Closed:    true,
		Reason:    ReasonFirstFrameMismatch,
	}, ErrFirstFrameMismatch
}

// Write forwards tunnel bytes within the current flow-control window.
func (b *H2ConnectTunnelBinder) Write(streamID uint32, data []byte) (WriteResult, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	tunnel, ok := b.tunnels[streamID]
	if !ok {
		return WriteResult{}, ErrTunnelNotFound
	}
	if tunnel.state == StateClosed {
		return WriteResult{}, ErrTunnelClosed
	}
	if tunnel.state != StateForwarding {
		return WriteResult{}, ErrNotForwarding
	}

	forwarded, paused, err := b.deliverLocked(tunnel, data)
	if err != nil {
		return WriteResult{}, err
	}
	if paused {
		b.stats.PausedWrites++
	}
	return WriteResult{
		Forwarded: forwarded,
		Paused:    paused,
		Window:    tunnel.window,
	}, nil
}

// GrantWindow adds flow-control credit to a tunnel.
func (b *H2ConnectTunnelBinder) GrantWindow(streamID uint32, n int) error {
	if n <= 0 {
		return ErrInvalidArgument
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	tunnel, ok := b.tunnels[streamID]
	if !ok {
		return ErrTunnelNotFound
	}
	if tunnel.state == StateClosed {
		return ErrTunnelClosed
	}

	window := tunnel.window + n
	if b.cfg.MaxWindow > 0 && window > b.cfg.MaxWindow {
		window = b.cfg.MaxWindow
	}
	tunnel.window = window
	return nil
}

// closeTunnelLocked transitions a tunnel to closed exactly once and releases
// its binding reference. It must be called with b.mu held.
func (b *H2ConnectTunnelBinder) closeTunnelLocked(tunnel *tunnelState) {
	if tunnel.state == StateClosed {
		return
	}

	tunnel.state = StateClosed
	if b.stats.Open > 0 {
		b.stats.Open--
	}
	b.stats.Closed++

	if tunnel.binding != nil {
		tunnel.binding.RefCount--
		if tunnel.binding.RefCount <= 0 {
			tunnel.binding.RefCount = 0
			tunnel.binding.Released = true
			delete(b.bindings, tunnel.binding.Authority)
		}
		tunnel.binding = nil
	}
	b.stats.Bindings = len(b.bindings)
}

// CloseTunnel releases a tunnel and its binding reference. Repeated closes
// are idempotent and report success.
func (b *H2ConnectTunnelBinder) CloseTunnel(streamID uint32) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	tunnel, ok := b.tunnels[streamID]
	if !ok {
		return ErrTunnelNotFound
	}
	b.closeTunnelLocked(tunnel)
	return nil
}

// Lookup returns one tunnel. Closed tunnels remain queryable in closed state.
func (b *H2ConnectTunnelBinder) Lookup(streamID uint32) (Tunnel, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()

	tunnel, ok := b.tunnels[streamID]
	if !ok {
		return Tunnel{}, false
	}
	return tunnel.dto(), true
}

// Binding returns the active binding of one authority.
func (b *H2ConnectTunnelBinder) Binding(authority string) (Binding, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()

	binding, ok := b.bindings[authority]
	if !ok {
		return Binding{}, false
	}
	return Binding{
		Authority: binding.Authority,
		Addresses: cloneStrings(binding.Addresses),
		RefCount:  binding.RefCount,
		Released:  binding.Released,
	}, true
}

// Stats reports the counters of the binder.
func (b *H2ConnectTunnelBinder) Stats() TunnelStats {
	b.mu.Lock()
	defer b.mu.Unlock()

	stats := b.stats
	stats.Bindings = len(b.bindings)
	return stats
}

type tunnelRecord struct {
	StreamID  uint32   `json:"stream_id"`
	Protocol  string   `json:"protocol"`
	Authority string   `json:"authority"`
	Addresses []string `json:"addresses"`
	State     string   `json:"state"`
	Forwarded int      `json:"forwarded"`
	Window    int      `json:"window"`
	Pending   []byte   `json:"pending,omitempty"`
}

type snapshotEnvelope struct {
	Magic       string              `json:"magic"`
	Version     int                 `json:"version"`
	Config      TunnelConfig        `json:"config"`
	Stats       TunnelStats         `json:"stats"`
	Protocols   map[string][]byte   `json:"protocols"`
	Resolutions map[string][]string `json:"resolutions"`
	Bindings    map[string]Binding  `json:"bindings"`
	Tunnels     []tunnelRecord      `json:"tunnels"`
}

// Snapshot exports protocols, resolutions, bindings, tunnels and counters.
func (b *H2ConnectTunnelBinder) Snapshot() ([]byte, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	snapshot := snapshotEnvelope{
		Magic:       snapshotMagic,
		Version:     snapshotVersion,
		Config:      b.cfg,
		Stats:       b.stats,
		Protocols:   make(map[string][]byte, len(b.protocols)),
		Resolutions: make(map[string][]string, len(b.resolutions)),
		Bindings:    make(map[string]Binding, len(b.bindings)),
		Tunnels:     make([]tunnelRecord, 0, len(b.tunnels)),
	}

	for name, preface := range b.protocols {
		snapshot.Protocols[name] = cloneBytes(preface)
	}
	for authority, addresses := range b.resolutions {
		snapshot.Resolutions[authority] = cloneStrings(addresses)
	}
	for authority, binding := range b.bindings {
		snapshot.Bindings[authority] = Binding{
			Authority: binding.Authority,
			Addresses: cloneStrings(binding.Addresses),
			RefCount:  binding.RefCount,
			Released:  binding.Released,
		}
	}
	for _, tunnel := range b.tunnels {
		snapshot.Tunnels = append(snapshot.Tunnels, tunnelRecord{
			StreamID:  tunnel.streamID,
			Protocol:  tunnel.protocol,
			Authority: tunnel.authority,
			Addresses: cloneStrings(tunnel.addresses),
			State:     tunnel.state,
			Forwarded: tunnel.forwarded,
			Window:    tunnel.window,
			Pending:   cloneBytes(tunnel.pending),
		})
	}

	return json.Marshal(snapshot)
}

// Restore replaces the whole binder state with a snapshot. Malformed or
// unrecognized payloads are rejected with ErrBadSnapshot and leave the current
// state untouched.
func (b *H2ConnectTunnelBinder) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var snapshot snapshotEnvelope
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if snapshot.Magic != snapshotMagic || snapshot.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	protocols := make(map[string][]byte, len(snapshot.Protocols))
	for name, preface := range snapshot.Protocols {
		protocols[name] = cloneBytes(preface)
	}

	resolutions := make(map[string][]string, len(snapshot.Resolutions))
	for authority, addresses := range snapshot.Resolutions {
		resolutions[authority] = cloneStrings(addresses)
	}

	bindings := make(map[string]*bindingState, len(snapshot.Bindings))
	for authority, binding := range snapshot.Bindings {
		bindings[authority] = &bindingState{
			Authority: binding.Authority,
			Addresses: cloneStrings(binding.Addresses),
			RefCount:  binding.RefCount,
			Released:  binding.Released,
		}
	}

	tunnels := make(map[uint32]*tunnelState, len(snapshot.Tunnels))
	for _, record := range snapshot.Tunnels {
		tunnel := &tunnelState{
			streamID:  record.StreamID,
			protocol:  record.Protocol,
			authority: record.Authority,
			addresses: cloneStrings(record.Addresses),
			state:     record.State,
			forwarded: record.Forwarded,
			window:    record.Window,
			pending:   cloneBytes(record.Pending),
			preface:   cloneBytes(protocols[record.Protocol]),
		}
		if record.State != StateClosed {
			if binding, ok := bindings[record.Authority]; ok {
				tunnel.binding = binding
			}
		}
		tunnels[record.StreamID] = tunnel
	}

	stats := snapshot.Stats
	stats.Bindings = len(bindings)
	openTunnels := 0
	for _, tunnel := range tunnels {
		if tunnel.state != StateClosed {
			openTunnels++
		}
	}
	stats.Open = openTunnels

	b.mu.Lock()
	defer b.mu.Unlock()
	b.protocols = protocols
	b.resolutions = resolutions
	b.bindings = bindings
	b.tunnels = tunnels
	b.stats = stats
	return nil
}
