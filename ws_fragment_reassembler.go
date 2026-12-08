package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
	"unicode/utf8"
)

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

// Internal close reasons that have no dedicated exported constant.
const (
	reasonCloseFrame    = "close-frame"
	reasonClosedByAPI   = "closed"
	reasonUnknownOpcode = "unknown-opcode"
)

// snapshotMagic prefixes every snapshot so empty or foreign payloads are
// rejected as ErrBadSnapshot before any JSON decoding is attempted.
const (
	snapshotMagic   = "GSB/WS-FRAGMENT-REASSEMBLER/SNAPSHOT/v1\n"
	snapshotVersion = 1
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

// pendingMessage is the in-flight reassembly state of one connection.
type pendingMessage struct {
	Opcode    uint8
	Payload   []byte
	Fragments int
}

// connSession holds all state that belongs to a single connection. Sessions
// are never shared between connIDs.
type connSession struct {
	ID          string
	Closed      bool
	CloseReason string
	Pending     *pendingMessage
	Stats       ConnStats
}

func newConnSession(id string) *connSession {
	return &connSession{ID: id}
}

// discardPending drops the unfinished message and accounts for the bytes
// that never reached the upper layer.
func (c *connSession) discardPending() int {
	if c.Pending == nil {
		return 0
	}
	dropped := len(c.Pending.Payload)
	c.Stats.DroppedBytes += dropped
	c.Pending = nil
	return dropped
}

func clonePayload(src []byte) []byte {
	if len(src) == 0 {
		return nil
	}
	dst := make([]byte, len(src))
	copy(dst, src)
	return dst
}

func isControlOpcode(opcode uint8) bool {
	switch opcode {
	case OpClose, OpPing, OpPong:
		return true
	default:
		return false
	}
}

// WsFragmentReassembler owns the per-connection fragment buffers and the
// counters of every connection.
type WsFragmentReassembler struct {
	cfg   FragmentConfig
	mu    sync.Mutex
	conns map[string]*connSession
}

// NewWsFragmentReassembler builds an empty reassembler with the given bounds.
func NewWsFragmentReassembler(cfg FragmentConfig) *WsFragmentReassembler {
	return &WsFragmentReassembler{
		cfg:   cfg,
		conns: make(map[string]*connSession),
	}
}

// Config returns the bounds the reassembler was built with.
func (r *WsFragmentReassembler) Config() FragmentConfig {
	return r.cfg
}

// Open registers one connection. A closed connID may be reopened as a fresh
// session; an open connID is a duplicate.
func (r *WsFragmentReassembler) Open(connID string) error {
	if strings.TrimSpace(connID) == "" {
		return ErrInvalidArgument
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	if r.conns == nil {
		r.conns = make(map[string]*connSession)
	}

	if existing, ok := r.conns[connID]; ok {
		if !existing.Closed {
			return ErrConnExists
		}
		// Reopen as a brand new session: previous buffers and counters are
		// not carried over.
		r.conns[connID] = newConnSession(connID)
		return nil
	}

	if r.cfg.MaxConnections > 0 && len(r.conns) >= r.cfg.MaxConnections {
		return ErrConnBudget
	}
	r.conns[connID] = newConnSession(connID)
	return nil
}

// Close drops one connection and any pending partial message. Closing an
// already closed connection is idempotent; an unknown connID is an error.
func (r *WsFragmentReassembler) Close(connID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	session, ok := r.conns[connID]
	if !ok {
		return ErrConnNotFound
	}
	if session.Closed {
		return nil
	}
	session.discardPending()
	session.Closed = true
	session.CloseReason = reasonClosedByAPI
	return nil
}

// Ingest feeds one frame to the connection and returns its disposition.
func (r *WsFragmentReassembler) Ingest(connID string, frame Frame) (IngestResult, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	session, ok := r.conns[connID]
	if !ok {
		return IngestResult{}, ErrConnNotFound
	}
	if session.Closed {
		return IngestResult{Closed: true}, ErrConnClosed
	}

	if isControlOpcode(frame.Opcode) {
		return r.ingestControl(session, frame)
	}
	return r.ingestData(session, frame)
}

// failSession terminates a connection after a protocol, budget or encoding
// failure. The partial message is discarded and never delivered.
func (r *WsFragmentReassembler) failSession(session *connSession, reason string, cause error) (IngestResult, error) {
	session.Stats.ProtocolErrors++
	session.discardPending()
	session.Closed = true
	session.CloseReason = reason
	return IngestResult{
		Closed:        true,
		ProtocolError: true,
		Reason:        reason,
	}, cause
}

// ingestControl validates and disposes of a close, ping or pong frame.
// Control frames must be unfragmented and within the control payload budget;
// they never touch the pending data message.
func (r *WsFragmentReassembler) ingestControl(session *connSession, frame Frame) (IngestResult, error) {
	if !frame.Fin {
		return r.failSession(session, ReasonControlFragmented, ErrProtocolViolation)
	}
	if r.cfg.MaxControlPayload > 0 && len(frame.Payload) > r.cfg.MaxControlPayload {
		return r.failSession(session, ReasonControlBudget, ErrControlBudget)
	}

	session.Stats.Controls++
	result := IngestResult{Control: true, Opcode: frame.Opcode}

	switch frame.Opcode {
	case OpPing:
		// The peer expects a pong echoing the ping payload.
		result.Reply = clonePayload(frame.Payload)
	case OpClose:
		// A valid close frame acknowledges the closure and tears the
		// session down, discarding any unfinished data message.
		result.Reply = clonePayload(frame.Payload)
		session.discardPending()
		session.Closed = true
		session.CloseReason = reasonCloseFrame
		result.Closed = true
	case OpPong:
		// A pong carries no reply.
	}

	return result, nil
}

// ingestData handles text, binary and continuation frames. Reassembly state
// is mutated only for the session named by the frame.
func (r *WsFragmentReassembler) ingestData(session *connSession, frame Frame) (IngestResult, error) {
	switch frame.Opcode {
	case OpText, OpBinary:
		// Any data frame carrying a message type while a message is still
		// incomplete is a new first fragment and therefore a protocol error.
		if session.Pending != nil {
			return r.failSession(session, ReasonNewFirstFragment, ErrProtocolViolation)
		}

		pending := &pendingMessage{
			Opcode:    frame.Opcode,
			Payload:   clonePayload(frame.Payload),
			Fragments: 1,
		}
		session.Pending = pending
		session.Stats.Fragments++

		if r.cfg.MaxMessageBytes > 0 && len(pending.Payload) > r.cfg.MaxMessageBytes {
			return r.failSession(session, ReasonMessageBudget, ErrMessageBudget)
		}
		if frame.Fin {
			return r.completeMessage(session, pending)
		}
		return IngestResult{Opcode: frame.Opcode}, nil

	case OpContinuation:
		pending := session.Pending
		if pending == nil {
			return r.failSession(session, ReasonUnexpectedContinuation, ErrProtocolViolation)
		}

		session.Stats.Fragments++
		pending.Fragments++
		pending.Payload = append(pending.Payload, frame.Payload...)

		// Fragment quota counts every data fragment, including zero-length
		// continuations; control frames never consume a slot.
		if r.cfg.MaxFragments > 0 && pending.Fragments > r.cfg.MaxFragments {
			return r.failSession(session, ReasonFragmentBudget, ErrFragmentBudget)
		}
		if r.cfg.MaxMessageBytes > 0 && len(pending.Payload) > r.cfg.MaxMessageBytes {
			return r.failSession(session, ReasonMessageBudget, ErrMessageBudget)
		}
		if frame.Fin {
			return r.completeMessage(session, pending)
		}
		return IngestResult{}, nil

	default:
		return r.failSession(session, reasonUnknownOpcode, ErrProtocolViolation)
	}
}

// completeMessage validates the assembled payload when required and delivers
// the whole message exactly once. The first fragment's opcode is preserved.
func (r *WsFragmentReassembler) completeMessage(session *connSession, pending *pendingMessage) (IngestResult, error) {
	if pending.Opcode == OpText && !utf8.Valid(pending.Payload) {
		session.Stats.ProtocolErrors++
		session.discardPending()
		session.Closed = true
		session.CloseReason = ReasonInvalidText
		return IngestResult{
			Closed:        true,
			ProtocolError: true,
			Reason:        ReasonInvalidText,
		}, ErrInvalidText
	}

	message := pending.Payload
	session.Pending = nil
	session.Stats.Messages++
	if pending.Opcode == OpText {
		session.Stats.TextMessages++
	} else {
		session.Stats.BinaryMessages++
	}

	return IngestResult{
		Delivered: true,
		Message:   message,
		Opcode:    pending.Opcode,
	}, nil
}

// Pending reports the message currently being reassembled on one connection.
func (r *WsFragmentReassembler) Pending(connID string) (PendingMessage, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	session := r.conns[connID]
	if session == nil || session.Pending == nil {
		return PendingMessage{}, false
	}
	return PendingMessage{
		Opcode:    session.Pending.Opcode,
		Bytes:     len(session.Pending.Payload),
		Fragments: session.Pending.Fragments,
	}, true
}

// Fragments reports how many data fragments the pending message has collected.
func (r *WsFragmentReassembler) Fragments(connID string) int {
	r.mu.Lock()
	defer r.mu.Unlock()

	session := r.conns[connID]
	if session == nil || session.Pending == nil {
		return 0
	}
	return session.Pending.Fragments
}

// Buffered reports how many message bytes the pending message has collected.
func (r *WsFragmentReassembler) Buffered(connID string) int {
	r.mu.Lock()
	defer r.mu.Unlock()

	session := r.conns[connID]
	if session == nil || session.Pending == nil {
		return 0
	}
	return len(session.Pending.Payload)
}

// Closed reports whether the connection was closed by the reassembler or by a
// close control frame.
func (r *WsFragmentReassembler) Closed(connID string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	session := r.conns[connID]
	return session != nil && session.Closed
}

// Stats reports the counters of one connection.
func (r *WsFragmentReassembler) Stats(connID string) (ConnStats, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	session, ok := r.conns[connID]
	if !ok {
		return ConnStats{}, ErrConnNotFound
	}
	return session.Stats, nil
}

// snapshotEnvelope is the byte representation of the whole reassembler. IDs
// are sorted so identical state serializes deterministically.
type snapshotEnvelope struct {
	Magic   string         `json:"magic"`
	Version int            `json:"version"`
	Conns   []snapshotConn `json:"conns"`
}

type snapshotConn struct {
	ID          string           `json:"id"`
	Closed      bool             `json:"closed"`
	CloseReason string           `json:"close_reason,omitempty"`
	Stats       ConnStats        `json:"stats"`
	Pending     *snapshotPending `json:"pending,omitempty"`
}

type snapshotPending struct {
	Opcode    uint8  `json:"opcode"`
	Payload   []byte `json:"payload"`
	Fragments int    `json:"fragments"`
}

// Snapshot exports connections, pending messages and counters.
func (r *WsFragmentReassembler) Snapshot() ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	ids := make([]string, 0, len(r.conns))
	for id := range r.conns {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	envelope := snapshotEnvelope{Magic: snapshotMagic, Version: snapshotVersion}
	for _, id := range ids {
		session := r.conns[id]
		entry := snapshotConn{
			ID:          session.ID,
			Closed:      session.Closed,
			CloseReason: session.CloseReason,
			Stats:       session.Stats,
		}
		if session.Pending != nil {
			entry.Pending = &snapshotPending{
				Opcode:    session.Pending.Opcode,
				Payload:   clonePayload(session.Pending.Payload),
				Fragments: session.Pending.Fragments,
			}
		}
		envelope.Conns = append(envelope.Conns, entry)
	}

	encoded, err := json.Marshal(envelope)
	if err != nil {
		return nil, err
	}
	out := make([]byte, 0, len(snapshotMagic)+len(encoded))
	out = append(out, snapshotMagic...)
	out = append(out, encoded...)
	return out, nil
}

// Restore replaces the whole reassembler state with a snapshot. Empty or
// unrecognized payloads return ErrBadSnapshot and leave the current state
// untouched.
func (r *WsFragmentReassembler) Restore(data []byte) error {
	if len(data) == 0 || !bytes.HasPrefix(data, []byte(snapshotMagic)) {
		return ErrBadSnapshot
	}

	var envelope snapshotEnvelope
	if err := json.Unmarshal(data[len(snapshotMagic):], &envelope); err != nil {
		return ErrBadSnapshot
	}
	if envelope.Magic != snapshotMagic || envelope.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	restored := make(map[string]*connSession, len(envelope.Conns))
	for _, entry := range envelope.Conns {
		if strings.TrimSpace(entry.ID) == "" {
			return ErrBadSnapshot
		}
		if _, duplicated := restored[entry.ID]; duplicated {
			return ErrBadSnapshot
		}

		session := &connSession{
			ID:          entry.ID,
			Closed:      entry.Closed,
			CloseReason: entry.CloseReason,
			Stats:       entry.Stats,
		}
		if entry.Pending != nil {
			if entry.Pending.Opcode != OpText && entry.Pending.Opcode != OpBinary {
				return ErrBadSnapshot
			}
			if entry.Pending.Fragments < 1 {
				return ErrBadSnapshot
			}
			session.Pending = &pendingMessage{
				Opcode:    entry.Pending.Opcode,
				Payload:   clonePayload(entry.Pending.Payload),
				Fragments: entry.Pending.Fragments,
			}
		}
		restored[entry.ID] = session
	}

	r.mu.Lock()
	r.conns = restored
	r.mu.Unlock()
	return nil
}
