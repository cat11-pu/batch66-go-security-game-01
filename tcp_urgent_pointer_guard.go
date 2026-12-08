package task

import (
	"encoding/json"
	"errors"
	"strings"
	"sync"
)

// Errors reported while driving the send and receive sequence spaces of one
// connection.
var (
	ErrInvalidArgument = errors.New("invalid argument")
	ErrConnExists      = errors.New("connection already exists")
	ErrConnNotFound    = errors.New("connection not found")
	ErrConnBudget      = errors.New("connection budget exhausted")
	ErrSequenceGap     = errors.New("sequence gap")
	ErrSendBudget      = errors.New("send budget exhausted")
	ErrBadAck          = errors.New("acknowledgement out of range")
	ErrReceiveBudget   = errors.New("receive budget exhausted")
	ErrBadSnapshot     = errors.New("malformed urgent pointer snapshot")
)

// Reasons recorded on a pointer verdict.
const (
	ReasonStale      = "stale"
	ReasonAcked      = "acked"
	ReasonBeyondSend = "beyond-send"
	ReasonRecvBuffer = "receive-buffer"
)

// UrgentConfig bounds one guard. A non-positive bound means unlimited, except
// MaxOutOfBandBytes where a value below one keeps the single-byte slot.
type UrgentConfig struct {
	MaxConnections    int
	MaxOutstanding    int
	MaxReceiveBuffer  int
	MaxOutOfBandBytes int
}

// SendState is the send-side view of one connection.
type SendState struct {
	SndUna        uint32
	SndNxt        uint32
	Outstanding   int
	UrgentPointer uint32
	HasUrgent     bool
}

// PointerVerdict is the disposition of one urgent pointer update.
type PointerVerdict struct {
	Advanced bool
	Ignored  bool
	Invalid  bool
	Pointer  uint32
	Reason   string
}

// ReceiveVerdict is the disposition of one received segment.
type ReceiveVerdict struct {
	Accepted  int
	OutOfBand bool
	Dropped   bool
	Hole      bool
	Next      uint32
}

// OutOfBandByte is the single unread byte kept in the out-of-band slot.
type OutOfBandByte struct {
	ConnID string
	Seq    uint32
	Data   []byte
}

// HoleMark records a sequence range that was skipped because the receive
// budget was exhausted.
type HoleMark struct {
	Seq    uint32
	Length int
	Reason string
}

// ConnStats counts the activity of one connection.
type ConnStats struct {
	Sent             int
	Acked            int
	PointerAdvances  int
	OutOfBandDropped int
	OutOfBandRead    int
	Holes            int
}

// GuardStats reports the aggregate occupancy of the guard.
type GuardStats struct {
	Connections      int
	OutOfBandPending int
}

// connState is the per-connection book-keeping owned by the guard.
type connState struct {
	sndUna        uint32
	sndNxt        uint32
	rcvNxt        uint32
	buffered      int
	hasUrgent     bool
	urgentPointer uint32
	hasSlot       bool
	slotSeq       uint32
	slotData      byte
	holes         []HoleMark
	stats         ConnStats
}

// TcpUrgentPointerGuard owns the send and receive sequence spaces of every
// connection together with the urgent pointer and the single out-of-band
// byte slot.
type TcpUrgentPointerGuard struct {
	cfg   UrgentConfig
	mu    sync.Mutex
	conns map[string]*connState
}

// NewTcpUrgentPointerGuard builds an empty guard with the given bounds.
func NewTcpUrgentPointerGuard(cfg UrgentConfig) *TcpUrgentPointerGuard {
	return &TcpUrgentPointerGuard{cfg: cfg, conns: make(map[string]*connState)}
}

// Config returns the bounds the guard was built with.
func (g *TcpUrgentPointerGuard) Config() UrgentConfig {
	return g.cfg
}

func validConnID(connID string) bool {
	return strings.TrimSpace(connID) != ""
}

// Open registers one connection with its initial send and receive sequence
// numbers.
func (g *TcpUrgentPointerGuard) Open(connID string, iss, irs uint32) error {
	if !validConnID(connID) {
		return ErrInvalidArgument
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if _, ok := g.conns[connID]; ok {
		return ErrConnExists
	}
	if g.cfg.MaxConnections > 0 && len(g.conns) >= g.cfg.MaxConnections {
		return ErrConnBudget
	}
	g.conns[connID] = &connState{sndUna: iss, sndNxt: iss, rcvNxt: irs}
	return nil
}

// Close drops one connection and its out-of-band slot.
func (g *TcpUrgentPointerGuard) Close(connID string) error {
	if !validConnID(connID) {
		return ErrInvalidArgument
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if _, ok := g.conns[connID]; !ok {
		return ErrConnNotFound
	}
	delete(g.conns, connID)
	return nil
}

func (g *TcpUrgentPointerGuard) lookup(connID string) (*connState, error) {
	if !validConnID(connID) {
		return nil, ErrInvalidArgument
	}
	conn, ok := g.conns[connID]
	if !ok {
		return nil, ErrConnNotFound
	}
	return conn, nil
}

// Send records newly sent bytes starting at seq.
func (g *TcpUrgentPointerGuard) Send(connID string, seq uint32, length int) error {
	if length <= 0 {
		return ErrInvalidArgument
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	conn, err := g.lookup(connID)
	if err != nil {
		return err
	}
	if seq != conn.sndNxt {
		return ErrSequenceGap
	}
	outstanding := int(conn.sndNxt - conn.sndUna)
	if g.cfg.MaxOutstanding > 0 && outstanding+length > g.cfg.MaxOutstanding {
		return ErrSendBudget
	}
	conn.sndNxt += uint32(length)
	conn.stats.Sent += length
	return nil
}

// Ack advances the acknowledged send sequence number.
func (g *TcpUrgentPointerGuard) Ack(connID string, ack uint32) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	conn, err := g.lookup(connID)
	if err != nil {
		return err
	}
	if ack < conn.sndUna || ack > conn.sndNxt {
		return ErrBadAck
	}
	if ack == conn.sndUna {
		return nil
	}
	conn.stats.Acked += int(ack - conn.sndUna)
	conn.sndUna = ack
	if conn.hasUrgent && ack >= conn.urgentPointer {
		conn.hasUrgent = false
		conn.urgentPointer = 0
	}
	return nil
}

// SetUrgentPointer applies one urgent pointer update.
func (g *TcpUrgentPointerGuard) SetUrgentPointer(connID string, pointer uint32) (PointerVerdict, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	conn, err := g.lookup(connID)
	if err != nil {
		return PointerVerdict{}, err
	}
	if conn.hasUrgent && pointer <= conn.urgentPointer {
		return PointerVerdict{
			Ignored: true,
			Pointer: conn.urgentPointer,
			Reason:  ReasonStale,
		}, nil
	}
	if pointer < conn.sndUna {
		return PointerVerdict{
			Invalid: true,
			Pointer: currentPointer(conn),
			Reason:  ReasonAcked,
		}, nil
	}
	if pointer >= conn.sndNxt {
		return PointerVerdict{
			Invalid: true,
			Pointer: currentPointer(conn),
			Reason:  ReasonBeyondSend,
		}, nil
	}
	conn.hasUrgent = true
	conn.urgentPointer = pointer
	conn.stats.PointerAdvances++
	return PointerVerdict{Advanced: true, Pointer: pointer}, nil
}

func currentPointer(conn *connState) uint32 {
	if conn.hasUrgent {
		return conn.urgentPointer
	}
	return 0
}

// UrgentPointer reports the current urgent pointer of one connection.
func (g *TcpUrgentPointerGuard) UrgentPointer(connID string) (uint32, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	conn, err := g.lookup(connID)
	if err != nil || !conn.hasUrgent {
		return 0, false
	}
	return conn.urgentPointer, true
}

// SendState reports the send sequence numbers of one connection.
func (g *TcpUrgentPointerGuard) SendState(connID string) (SendState, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	conn, err := g.lookup(connID)
	if err != nil {
		return SendState{}, err
	}
	return SendState{
		SndUna:        conn.sndUna,
		SndNxt:        conn.sndNxt,
		Outstanding:   int(conn.sndNxt - conn.sndUna),
		UrgentPointer: currentPointer(conn),
		HasUrgent:     conn.hasUrgent,
	}, nil
}

// Receive delivers one in-order segment; urgentAt selects the out-of-band byte
// inside data and a negative value means the segment carries no urgent byte.
func (g *TcpUrgentPointerGuard) Receive(connID string, seq uint32, data []byte, urgentAt int) (ReceiveVerdict, error) {
	if len(data) == 0 || urgentAt < -1 || urgentAt >= len(data) {
		return ReceiveVerdict{}, ErrInvalidArgument
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	conn, err := g.lookup(connID)
	if err != nil {
		return ReceiveVerdict{}, err
	}
	if seq != conn.rcvNxt {
		return ReceiveVerdict{}, ErrSequenceGap
	}
	hasUrgentByte := urgentAt >= 0
	normalBytes := len(data)
	if hasUrgentByte {
		normalBytes--
	}
	next := conn.rcvNxt + uint32(len(data))
	if g.receiveLimited() && conn.buffered+normalBytes > g.cfg.MaxReceiveBuffer {
		conn.rcvNxt = next
		conn.holes = append(conn.holes, HoleMark{Seq: seq, Length: len(data), Reason: ReasonRecvBuffer})
		conn.stats.Holes++
		if hasUrgentByte {
			conn.stats.OutOfBandDropped++
		}
		return ReceiveVerdict{Dropped: true, Hole: true, Next: next}, ErrReceiveBudget
	}
	conn.buffered += normalBytes
	conn.rcvNxt = next
	verdict := ReceiveVerdict{Accepted: normalBytes, Next: next}
	if hasUrgentByte {
		if conn.hasSlot {
			conn.stats.OutOfBandDropped++
		}
		conn.hasSlot = true
		conn.slotSeq = seq + uint32(urgentAt)
		conn.slotData = data[urgentAt]
		verdict.OutOfBand = true
	}
	return verdict, nil
}

// receiveLimited reports whether the receive buffer has a hard cap. A zero
// cap means the buffer is always full; a negative cap means unlimited.
func (g *TcpUrgentPointerGuard) receiveLimited() bool {
	return g.cfg.MaxReceiveBuffer >= 0
}

// ReadOutOfBand consumes the unread out-of-band byte of one connection.
func (g *TcpUrgentPointerGuard) ReadOutOfBand(connID string) (OutOfBandByte, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	conn, err := g.lookup(connID)
	if err != nil || !conn.hasSlot {
		return OutOfBandByte{}, false
	}
	oob := OutOfBandByte{ConnID: connID, Seq: conn.slotSeq, Data: []byte{conn.slotData}}
	conn.hasSlot = false
	conn.slotSeq = 0
	conn.slotData = 0
	conn.stats.OutOfBandRead++
	return oob, true
}

// Holes returns the sequence holes recorded for one connection.
func (g *TcpUrgentPointerGuard) Holes(connID string) []HoleMark {
	g.mu.Lock()
	defer g.mu.Unlock()
	conn, err := g.lookup(connID)
	if err != nil || len(conn.holes) == 0 {
		return nil
	}
	holes := make([]HoleMark, len(conn.holes))
	copy(holes, conn.holes)
	return holes
}

// BufferedBytes reports how many normal bytes are held in the receive buffer.
func (g *TcpUrgentPointerGuard) BufferedBytes(connID string) (int, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	conn, err := g.lookup(connID)
	if err != nil {
		return 0, err
	}
	return conn.buffered, nil
}

// Stats reports the counters of one connection.
func (g *TcpUrgentPointerGuard) Stats(connID string) (ConnStats, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	conn, err := g.lookup(connID)
	if err != nil {
		return ConnStats{}, err
	}
	return conn.stats, nil
}

// Summary reports how many connections exist and how many out-of-band slots
// are occupied.
func (g *TcpUrgentPointerGuard) Summary() GuardStats {
	g.mu.Lock()
	defer g.mu.Unlock()
	summary := GuardStats{Connections: len(g.conns)}
	for _, conn := range g.conns {
		if conn.hasSlot {
			summary.OutOfBandPending++
		}
	}
	return summary
}

const (
	snapshotMagic   = "tcp-urgent-pointer-guard"
	snapshotVersion = 1
)

type snapshotConn struct {
	ID            string     `json:"id"`
	SndUna        uint32     `json:"snd_una"`
	SndNxt        uint32     `json:"snd_nxt"`
	RcvNxt        uint32     `json:"rcv_nxt"`
	Buffered      int        `json:"buffered"`
	HasUrgent     bool       `json:"has_urgent"`
	UrgentPointer uint32     `json:"urgent_pointer"`
	HasSlot       bool       `json:"has_slot"`
	SlotSeq       uint32     `json:"slot_seq"`
	SlotData      []byte     `json:"slot_data"`
	Holes         []HoleMark `json:"holes"`
	Stats         ConnStats  `json:"stats"`
}

type snapshotFile struct {
	Magic       string         `json:"magic"`
	Version     int            `json:"version"`
	Connections []snapshotConn `json:"connections"`
}

// Snapshot exports every connection, pointer, slot, hole and counter.
func (g *TcpUrgentPointerGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	file := snapshotFile{
		Magic:       snapshotMagic,
		Version:     snapshotVersion,
		Connections: make([]snapshotConn, 0, len(g.conns)),
	}
	for id, conn := range g.conns {
		entry := snapshotConn{
			ID:            id,
			SndUna:        conn.sndUna,
			SndNxt:        conn.sndNxt,
			RcvNxt:        conn.rcvNxt,
			Buffered:      conn.buffered,
			HasUrgent:     conn.hasUrgent,
			UrgentPointer: conn.urgentPointer,
			HasSlot:       conn.hasSlot,
			SlotSeq:       conn.slotSeq,
			Holes:         append([]HoleMark(nil), conn.holes...),
			Stats:         conn.stats,
		}
		if conn.hasSlot {
			entry.SlotData = []byte{conn.slotData}
		}
		file.Connections = append(file.Connections, entry)
	}
	return json.Marshal(file)
}

// Restore replaces the whole guard state with a snapshot.
func (g *TcpUrgentPointerGuard) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}
	var file snapshotFile
	if err := json.Unmarshal(data, &file); err != nil {
		return ErrBadSnapshot
	}
	if file.Magic != snapshotMagic || file.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	conns := make(map[string]*connState, len(file.Connections))
	for _, entry := range file.Connections {
		conn, err := decodeSnapshotConn(entry)
		if err != nil {
			return err
		}
		if _, dup := conns[entry.ID]; dup {
			return ErrBadSnapshot
		}
		conns[entry.ID] = conn
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.conns = conns
	return nil
}

func decodeSnapshotConn(entry snapshotConn) (*connState, error) {
	if !validConnID(entry.ID) || entry.SndNxt < entry.SndUna || entry.Buffered < 0 {
		return nil, ErrBadSnapshot
	}
	stats := entry.Stats
	if stats.Sent < 0 || stats.Acked < 0 || stats.PointerAdvances < 0 ||
		stats.OutOfBandDropped < 0 || stats.OutOfBandRead < 0 || stats.Holes < 0 {
		return nil, ErrBadSnapshot
	}
	if stats.Holes != len(entry.Holes) {
		return nil, ErrBadSnapshot
	}
	for _, hole := range entry.Holes {
		if hole.Length < 0 {
			return nil, ErrBadSnapshot
		}
	}
	conn := &connState{
		sndUna:        entry.SndUna,
		sndNxt:        entry.SndNxt,
		rcvNxt:        entry.RcvNxt,
		buffered:      entry.Buffered,
		hasUrgent:     entry.HasUrgent,
		urgentPointer: entry.UrgentPointer,
		holes:         append([]HoleMark(nil), entry.Holes...),
		stats:         stats,
	}
	if entry.HasSlot {
		if len(entry.SlotData) != 1 {
			return nil, ErrBadSnapshot
		}
		conn.hasSlot = true
		conn.slotSeq = entry.SlotSeq
		conn.slotData = entry.SlotData[0]
	}
	return conn, nil
}
