package task

import (
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported while reassembling fragmented messages.
var (
	ErrInvalidArgument   = errors.New("invalid argument")
	ErrConnExists        = errors.New("connection already exists")
	ErrConnNotFound      = errors.New("connection not found")
	ErrConnBudget        = errors.New("connection budget exhausted")
	ErrConnClosed        = errors.New("connection closed")
	ErrProtocolViolation = errors.New("protocol violation")
	ErrControlBudget     = errors.New("control frame budget exhausted")
	ErrMessageBudget     = errors.New("message buffer budget exhausted")
	ErrFragmentBudget    = errors.New("fragment budget exhausted")
	ErrInvalidText       = errors.New("invalid text payload")
	ErrBadSnapshot       = errors.New("malformed fragment snapshot")
)

// Opcodes understood by the reassembler.
const (
	OpContinuation uint8 = 0
	OpText         uint8 = 1
	OpBinary       uint8 = 2
	OpClose        uint8 = 8
	OpPing         uint8 = 9
	OpPong         uint8 = 10
)

// Reasons recorded when a connection is closed by the reassembler.
const (
	ReasonControlFragmented      = "control-fragmented"
	ReasonControlBudget          = "control-budget"
	ReasonMessageBudget          = "message-budget"
	ReasonFragmentBudget         = "fragment-budget"
	ReasonInvalidText            = "invalid-text"
	ReasonUnexpectedContinuation = "unexpected-continuation"
	ReasonNewFirstFragment       = "new-first-fragment"
)

// FragmentConfig bounds one reassembler. A non-positive bound means unlimited.
type FragmentConfig struct {
	MaxConnections    int
	MaxMessageBytes   int
	MaxControlPayload int
	MaxFragments      int
}

// Frame is one websocket frame presented to the reassembler.
type Frame struct {
	Opcode  uint8
	Payload []byte
	Fin     bool
}

// IngestResult is the disposition of one frame.
type IngestResult struct {
	Delivered     bool
	Message       []byte
	Opcode        uint8
	Control       bool
	Reply         []byte
	Closed        bool
	ProtocolError bool
	Reason        string
}

// PendingMessage describes the message currently being reassembled.
type PendingMessage struct {
	Opcode    uint8
	Bytes     int
	Fragments int
}

// ConnStats counts the activity of one connection.
type ConnStats struct {
	Messages       int
	TextMessages   int
	BinaryMessages int
	Fragments      int
	Controls       int
	ProtocolErrors int
	DroppedBytes   int
}

// WsFragmentReassembler owns the per-connection fragment buffers and the
// counters of every connection.
type WsFragmentReassembler struct {
	cfg FragmentConfig
	mu  sync.Mutex
}

// NewWsFragmentReassembler builds an empty reassembler with the given bounds.
func NewWsFragmentReassembler(cfg FragmentConfig) *WsFragmentReassembler {
	return &WsFragmentReassembler{cfg: cfg}
}

// Config returns the bounds the reassembler was built with.
func (r *WsFragmentReassembler) Config() FragmentConfig {
	return r.cfg
}

// Open registers one connection.
func (r *WsFragmentReassembler) Open(connID string) error {
	return errNotImplemented
}

// Close drops one connection and any pending partial message.
func (r *WsFragmentReassembler) Close(connID string) error {
	return errNotImplemented
}

// Ingest feeds one frame to the connection and returns its disposition.
func (r *WsFragmentReassembler) Ingest(connID string, frame Frame) (IngestResult, error) {
	return IngestResult{}, errNotImplemented
}

// Pending reports the message currently being reassembled on one connection.
func (r *WsFragmentReassembler) Pending(connID string) (PendingMessage, bool) {
	return PendingMessage{}, false
}

// Fragments reports how many fragments the pending message has collected.
func (r *WsFragmentReassembler) Fragments(connID string) int {
	return 0
}

// Buffered reports how many message bytes the pending message has collected.
func (r *WsFragmentReassembler) Buffered(connID string) int {
	return 0
}

// Closed reports whether the connection was closed by the reassembler.
func (r *WsFragmentReassembler) Closed(connID string) bool {
	return false
}

// Stats reports the counters of one connection.
func (r *WsFragmentReassembler) Stats(connID string) (ConnStats, error) {
	return ConnStats{}, errNotImplemented
}

// Snapshot exports connections, pending messages and counters.
func (r *WsFragmentReassembler) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole reassembler state with a snapshot.
func (r *WsFragmentReassembler) Restore(data []byte) error {
	return errNotImplemented
}
