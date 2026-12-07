package task

import (
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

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

// TcpUrgentPointerGuard owns the send and receive sequence spaces of every
// connection together with the urgent pointer and the single out-of-band
// byte slot.
type TcpUrgentPointerGuard struct {
	cfg UrgentConfig
	mu  sync.Mutex
}

// NewTcpUrgentPointerGuard builds an empty guard with the given bounds.
func NewTcpUrgentPointerGuard(cfg UrgentConfig) *TcpUrgentPointerGuard {
	return &TcpUrgentPointerGuard{cfg: cfg}
}

// Config returns the bounds the guard was built with.
func (g *TcpUrgentPointerGuard) Config() UrgentConfig {
	return g.cfg
}

// Open registers one connection with its initial send and receive sequence
// numbers.
func (g *TcpUrgentPointerGuard) Open(connID string, iss, irs uint32) error {
	return errNotImplemented
}

// Close drops one connection and its out-of-band slot.
func (g *TcpUrgentPointerGuard) Close(connID string) error {
	return errNotImplemented
}

// Send records newly sent bytes starting at seq.
func (g *TcpUrgentPointerGuard) Send(connID string, seq uint32, length int) error {
	return errNotImplemented
}

// Ack advances the acknowledged send sequence number.
func (g *TcpUrgentPointerGuard) Ack(connID string, ack uint32) error {
	return errNotImplemented
}

// SetUrgentPointer applies one urgent pointer update.
func (g *TcpUrgentPointerGuard) SetUrgentPointer(connID string, pointer uint32) (PointerVerdict, error) {
	return PointerVerdict{}, errNotImplemented
}

// UrgentPointer reports the current urgent pointer of one connection.
func (g *TcpUrgentPointerGuard) UrgentPointer(connID string) (uint32, bool) {
	return 0, false
}

// SendState reports the send sequence numbers of one connection.
func (g *TcpUrgentPointerGuard) SendState(connID string) (SendState, error) {
	return SendState{}, errNotImplemented
}

// Receive delivers one in-order segment; urgentAt selects the out-of-band byte
// inside data and a negative value means the segment carries no urgent byte.
func (g *TcpUrgentPointerGuard) Receive(connID string, seq uint32, data []byte, urgentAt int) (ReceiveVerdict, error) {
	return ReceiveVerdict{}, errNotImplemented
}

// ReadOutOfBand consumes the unread out-of-band byte of one connection.
func (g *TcpUrgentPointerGuard) ReadOutOfBand(connID string) (OutOfBandByte, bool) {
	return OutOfBandByte{}, false
}

// Holes returns the sequence holes recorded for one connection.
func (g *TcpUrgentPointerGuard) Holes(connID string) []HoleMark {
	return nil
}

// BufferedBytes reports how many normal bytes are held in the receive buffer.
func (g *TcpUrgentPointerGuard) BufferedBytes(connID string) (int, error) {
	return 0, errNotImplemented
}

// Stats reports the counters of one connection.
func (g *TcpUrgentPointerGuard) Stats(connID string) (ConnStats, error) {
	return ConnStats{}, errNotImplemented
}

// Summary reports how many connections exist and how many out-of-band slots
// are occupied.
func (g *TcpUrgentPointerGuard) Summary() GuardStats {
	return GuardStats{}
}

// Snapshot exports every connection, pointer, slot, hole and counter.
func (g *TcpUrgentPointerGuard) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole guard state with a snapshot.
func (g *TcpUrgentPointerGuard) Restore(data []byte) error {
	return errNotImplemented
}
