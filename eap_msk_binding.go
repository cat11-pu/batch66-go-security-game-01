package task

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/binary"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"
)

// Errors reported while starting EAP sessions, exporting the extended master
// session key, comparing identities and confirming channel bindings.
var (
	ErrInvalidRequest       = errors.New("invalid request")
	ErrSessionExists        = errors.New("session already exists")
	ErrSessionNotFound      = errors.New("session not found")
	ErrSessionBudget        = errors.New("session budget exhausted")
	ErrAuthenticationFailed = errors.New("authentication failed")
	ErrStateViolation       = errors.New("session state does not allow this operation")
	ErrBindingMismatch      = errors.New("channel binding mismatch")
	ErrBindingStale         = errors.New("channel binding from an older generation")
	ErrBadSnapshot          = errors.New("malformed session snapshot")
)

// EapConfig carries the bound on sessions that have not failed and the outer
// identities registered as anonymous exceptions.
type EapConfig struct {
	MaxSessions         int
	AnonymousIdentities []string
}

// EapState describes how far one EAP session has progressed.
type EapState int

const (
	// EapStarted means the EAP conversation was opened.
	EapStarted EapState = iota + 1
	// EapHandshakeDone means the TLS handshake completed.
	EapHandshakeDone
	// EapBindingReady means the extended master session key was exported, the
	// identity was compared and the binding value is ready for confirmation.
	EapBindingReady
	// EapPassed means the binding was confirmed and the session is usable.
	EapPassed
	// EapFailed means the whole round failed and cannot be recovered.
	EapFailed
)

// TlsHandshake is the terminal handshake information the session consumes.
type TlsHandshake struct {
	PeerSubject string
	CipherSuite string
	HasEMSK     bool
	EMSK        []byte
}

// EapSession is the verifier-visible state of one EAP conversation.
type EapSession struct {
	SessionID     string
	OuterIdentity string
	PeerSubject   string
	Binding       []byte
	Generation    int
	State         EapState
	CreatedAt     time.Time
}

// EapStats reports current session counts.
type EapStats struct {
	Sessions       int
	BindingReady   int
	Passed         int
	Failed         int
	Renegotiations int
}

// EapMskBinding owns EAP sessions, exported binding values and their
// renegotiation generations.
type EapMskBinding struct {
	cfg            EapConfig
	now            time.Time
	mu             sync.Mutex
	sessions       map[string]*eapSessionRecord
	renegotiations int
}

type eapBindingRecord struct {
	Generation    int    `json:"generation"`
	Binding       []byte `json:"binding"`
	OuterIdentity string `json:"outer_identity"`
	PeerSubject   string `json:"peer_subject"`
}

type eapSessionRecord struct {
	SessionID     string             `json:"session_id"`
	OuterIdentity string             `json:"outer_identity"`
	PeerSubject   string             `json:"peer_subject"`
	Binding       []byte             `json:"binding"`
	Generation    int                `json:"generation"`
	State         EapState           `json:"state"`
	CreatedAt     time.Time          `json:"created_at"`
	History       []eapBindingRecord `json:"history"`
}

type eapSnapshot struct {
	Version        int                `json:"version"`
	Config         EapConfig          `json:"config"`
	Now            time.Time          `json:"now"`
	Renegotiations int                `json:"renegotiations"`
	Sessions       []eapSessionRecord `json:"sessions"`
}

const eapSnapshotVersion = 1

var eapSnapshotPrefix = []byte("EAPMSK-BINDING-SNAPSHOT-V1\n")

// NewEapMskBinding builds an empty binding registry.
func NewEapMskBinding(cfg EapConfig) *EapMskBinding {
	return &EapMskBinding{
		cfg:      cloneEapConfig(cfg),
		sessions: make(map[string]*eapSessionRecord),
	}
}

// Config returns the limits and anonymous identities the registry was built
// with.
func (e *EapMskBinding) Config() EapConfig {
	e.mu.Lock()
	defer e.mu.Unlock()
	return cloneEapConfig(e.cfg)
}

// SetNow moves the module clock used for session creation records.
func (e *EapMskBinding) SetNow(now time.Time) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.now = now
}

// StartSession opens one EAP conversation for an outer identity.
func (e *EapMskBinding) StartSession(sessionID, outerIdentity string) (EapSession, error) {
	if strings.TrimSpace(sessionID) == "" || strings.TrimSpace(outerIdentity) == "" {
		return EapSession{}, ErrInvalidRequest
	}

	e.mu.Lock()
	defer e.mu.Unlock()

	if _, ok := e.sessions[sessionID]; ok {
		return EapSession{}, ErrSessionExists
	}

	active := 0
	for _, session := range e.sessions {
		if session.State != EapFailed {
			active++
		}
	}
	if e.cfg.MaxSessions > 0 && active >= e.cfg.MaxSessions {
		return EapSession{}, ErrSessionBudget
	}

	session := &eapSessionRecord{
		SessionID:     sessionID,
		OuterIdentity: outerIdentity,
		State:         EapStarted,
		CreatedAt:     e.now,
	}
	e.sessions[sessionID] = session
	return session.view(), nil
}

// CompleteTLSHandshake consumes a completed handshake, exports the extended
// master session key and compares the outer identity with the peer subject.
func (e *EapMskBinding) CompleteTLSHandshake(sessionID string, hs TlsHandshake) (EapSession, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	session, ok := e.sessions[sessionID]
	if !ok {
		return EapSession{}, ErrSessionNotFound
	}
	if session.State == EapFailed {
		return EapSession{}, ErrAuthenticationFailed
	}
	if session.State != EapStarted {
		return EapSession{}, ErrStateViolation
	}
	if !e.handshakeAuthenticated(session, hs) {
		e.failSession(session)
		return EapSession{}, ErrAuthenticationFailed
	}

	binding := exportBinding(session.SessionID, session.OuterIdentity, hs.PeerSubject, 1, hs.EMSK)
	session.PeerSubject = hs.PeerSubject
	session.Binding = binding
	session.Generation = 1
	session.State = EapBindingReady
	session.History = append(session.History, eapBindingRecord{
		Generation:    1,
		Binding:       cloneBytes(binding),
		OuterIdentity: session.OuterIdentity,
		PeerSubject:   hs.PeerSubject,
	})
	return session.view(), nil
}

// ConfirmBinding accepts the binding value and marks the session as passed.
func (e *EapMskBinding) ConfirmBinding(sessionID string) (EapSession, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	session, ok := e.sessions[sessionID]
	if !ok {
		return EapSession{}, ErrSessionNotFound
	}
	switch session.State {
	case EapFailed:
		return EapSession{}, ErrAuthenticationFailed
	case EapPassed:
		return session.view(), nil
	case EapBindingReady:
		if len(session.Binding) == 0 {
			e.failSession(session)
			return EapSession{}, ErrAuthenticationFailed
		}
		session.State = EapPassed
		return session.view(), nil
	default:
		return EapSession{}, ErrStateViolation
	}
}

// VerifyBinding checks one binding value against the current generation.
func (e *EapMskBinding) VerifyBinding(sessionID string, binding []byte) error {
	e.mu.Lock()
	defer e.mu.Unlock()

	session, ok := e.sessions[sessionID]
	if !ok {
		return ErrSessionNotFound
	}
	if session.State == EapFailed {
		return ErrAuthenticationFailed
	}
	if session.State != EapBindingReady && session.State != EapPassed {
		return ErrStateViolation
	}

	for _, historic := range session.History {
		if historic.Generation < session.Generation && bindingEqual(historic.Binding, binding) {
			return ErrBindingStale
		}
	}
	if !bindingEqual(session.Binding, binding) {
		return ErrBindingMismatch
	}
	return nil
}

// Renegotiate consumes a new handshake, advances the generation and exports a
// fresh binding value.
func (e *EapMskBinding) Renegotiate(sessionID string, hs TlsHandshake) (EapSession, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	session, ok := e.sessions[sessionID]
	if !ok {
		return EapSession{}, ErrSessionNotFound
	}
	if session.State == EapFailed {
		return EapSession{}, ErrAuthenticationFailed
	}
	if session.State != EapPassed {
		return EapSession{}, ErrStateViolation
	}
	if !e.handshakeAuthenticated(session, hs) {
		e.failSession(session)
		return EapSession{}, ErrAuthenticationFailed
	}

	generation := session.Generation + 1
	binding := exportBinding(session.SessionID, session.OuterIdentity, hs.PeerSubject, generation, hs.EMSK)
	session.PeerSubject = hs.PeerSubject
	session.Binding = binding
	session.Generation = generation
	session.State = EapBindingReady
	session.History = append(session.History, eapBindingRecord{
		Generation:    generation,
		Binding:       cloneBytes(binding),
		OuterIdentity: session.OuterIdentity,
		PeerSubject:   hs.PeerSubject,
	})
	e.renegotiations++
	return session.view(), nil
}

// Session returns a copy of one session.
func (e *EapMskBinding) Session(sessionID string) (EapSession, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()

	session, ok := e.sessions[sessionID]
	if !ok {
		return EapSession{}, false
	}
	return session.view(), true
}

// Abort marks one session as failed. Repeated aborts are accepted.
func (e *EapMskBinding) Abort(sessionID string) error {
	e.mu.Lock()
	defer e.mu.Unlock()

	session, ok := e.sessions[sessionID]
	if !ok {
		return ErrSessionNotFound
	}
	if session.State != EapFailed {
		e.failSession(session)
	}
	return nil
}

// Stats reports session and renegotiation counts.
func (e *EapMskBinding) Stats() EapStats {
	e.mu.Lock()
	defer e.mu.Unlock()

	stats := EapStats{
		Sessions:       len(e.sessions),
		Renegotiations: e.renegotiations,
	}
	for _, session := range e.sessions {
		switch session.State {
		case EapBindingReady:
			stats.BindingReady++
		case EapPassed:
			stats.Passed++
		case EapFailed:
			stats.Failed++
		}
	}
	return stats
}

// Snapshot exports sessions, binding histories and renegotiation counters.
func (e *EapMskBinding) Snapshot() ([]byte, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	ids := make([]string, 0, len(e.sessions))
	for sessionID := range e.sessions {
		ids = append(ids, sessionID)
	}
	sort.Strings(ids)

	snapshot := eapSnapshot{
		Version:        eapSnapshotVersion,
		Config:         cloneEapConfig(e.cfg),
		Now:            e.now,
		Renegotiations: e.renegotiations,
		Sessions:       make([]eapSessionRecord, 0, len(ids)),
	}
	for _, sessionID := range ids {
		snapshot.Sessions = append(snapshot.Sessions, e.sessions[sessionID].snapshot())
	}

	payload, err := json.Marshal(snapshot)
	if err != nil {
		return nil, err
	}
	encoded := make([]byte, 0, len(eapSnapshotPrefix)+len(payload))
	encoded = append(encoded, eapSnapshotPrefix...)
	encoded = append(encoded, payload...)
	return encoded, nil
}

// Restore replaces the whole registry state from a snapshot.
func (e *EapMskBinding) Restore(data []byte) error {
	if len(data) == 0 || !bytes.HasPrefix(data, eapSnapshotPrefix) {
		return ErrBadSnapshot
	}
	payload := data[len(eapSnapshotPrefix):]
	if len(bytes.TrimSpace(payload)) == 0 {
		return ErrBadSnapshot
	}

	var snapshot eapSnapshot
	if err := json.Unmarshal(payload, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if snapshot.Version != eapSnapshotVersion || !validSnapshot(&snapshot) {
		return ErrBadSnapshot
	}

	restored := make(map[string]*eapSessionRecord, len(snapshot.Sessions))
	for i := range snapshot.Sessions {
		record := snapshot.Sessions[i].record()
		restored[record.SessionID] = record
	}

	e.mu.Lock()
	defer e.mu.Unlock()
	e.cfg = cloneEapConfig(snapshot.Config)
	e.now = snapshot.Now
	e.renegotiations = snapshot.Renegotiations
	e.sessions = restored
	return nil
}

func (e *EapMskBinding) handshakeAuthenticated(session *eapSessionRecord, hs TlsHandshake) bool {
	if !hs.HasEMSK || len(hs.EMSK) == 0 {
		return false
	}
	if strings.TrimSpace(hs.PeerSubject) == "" || strings.Contains(hs.PeerSubject, "*") {
		return false
	}
	if e.isAnonymousIdentity(session.OuterIdentity) {
		return true
	}
	return session.OuterIdentity == hs.PeerSubject
}

func (e *EapMskBinding) isAnonymousIdentity(identity string) bool {
	for _, anonymous := range e.cfg.AnonymousIdentities {
		if identity == anonymous {
			return true
		}
	}
	return false
}

func (e *EapMskBinding) failSession(session *eapSessionRecord) {
	session.State = EapFailed
	session.Binding = nil
}

func exportBinding(sessionID, outerIdentity, peerSubject string, generation int, emsk []byte) []byte {
	mac := hmac.New(sha256.New, emsk)
	writeBindingPart(mac, []byte("gsb/eap-msk-binding/v1"))
	writeBindingPart(mac, []byte(sessionID))
	writeBindingPart(mac, []byte(outerIdentity))
	writeBindingPart(mac, []byte(peerSubject))
	var generationBytes [8]byte
	binary.BigEndian.PutUint64(generationBytes[:], uint64(generation))
	mac.Write(generationBytes[:])
	return mac.Sum(nil)
}

func writeBindingPart(mac interface{ Write([]byte) (int, error) }, part []byte) {
	var length [8]byte
	binary.BigEndian.PutUint64(length[:], uint64(len(part)))
	mac.Write(length[:])
	mac.Write(part)
}

func (session *eapSessionRecord) view() EapSession {
	return EapSession{
		SessionID:     session.SessionID,
		OuterIdentity: session.OuterIdentity,
		PeerSubject:   session.PeerSubject,
		Binding:       cloneBytes(session.Binding),
		Generation:    session.Generation,
		State:         session.State,
		CreatedAt:     session.CreatedAt,
	}
}

func (session *eapSessionRecord) snapshot() eapSessionRecord {
	return eapSessionRecord{
		SessionID:     session.SessionID,
		OuterIdentity: session.OuterIdentity,
		PeerSubject:   session.PeerSubject,
		Binding:       cloneBytes(session.Binding),
		Generation:    session.Generation,
		State:         session.State,
		CreatedAt:     session.CreatedAt,
		History:       cloneHistory(session.History),
	}
}

func (session eapSessionRecord) record() *eapSessionRecord {
	return &eapSessionRecord{
		SessionID:     session.SessionID,
		OuterIdentity: session.OuterIdentity,
		PeerSubject:   session.PeerSubject,
		Binding:       cloneBytes(session.Binding),
		Generation:    session.Generation,
		State:         session.State,
		CreatedAt:     session.CreatedAt,
		History:       cloneHistory(session.History),
	}
}

func validSnapshot(snapshot *eapSnapshot) bool {
	if snapshot.Renegotiations < 0 || snapshot.Config.MaxSessions < 0 {
		return false
	}

	seen := make(map[string]struct{}, len(snapshot.Sessions))
	active := 0
	for i := range snapshot.Sessions {
		session := &snapshot.Sessions[i]
		if strings.TrimSpace(session.SessionID) == "" || strings.TrimSpace(session.OuterIdentity) == "" {
			return false
		}
		if _, ok := seen[session.SessionID]; ok {
			return false
		}
		seen[session.SessionID] = struct{}{}
		if session.State < EapStarted || session.State > EapFailed || session.Generation < 0 {
			return false
		}
		if session.State != EapFailed {
			active++
		}
		if !validHistory(session.History) {
			return false
		}
		switch session.State {
		case EapStarted:
			if session.Generation != 0 || len(session.Binding) != 0 || len(session.History) != 0 {
				return false
			}
		case EapBindingReady, EapPassed:
			if session.Generation < 1 || len(session.Binding) != sha256.Size {
				return false
			}
			if !historyContains(session.History, session.Generation, session.Binding) {
				return false
			}
		case EapFailed:
			if len(session.Binding) != 0 {
				return false
			}
		}
	}
	if snapshot.Config.MaxSessions > 0 && active > snapshot.Config.MaxSessions {
		return false
	}
	return true
}

func validHistory(history []eapBindingRecord) bool {
	seen := make(map[int]struct{}, len(history))
	lastGeneration := 0
	for _, record := range history {
		if record.Generation < 1 || len(record.Binding) != sha256.Size {
			return false
		}
		if record.Generation <= lastGeneration {
			return false
		}
		if _, ok := seen[record.Generation]; ok {
			return false
		}
		seen[record.Generation] = struct{}{}
		lastGeneration = record.Generation
	}
	return true
}

func historyContains(history []eapBindingRecord, generation int, binding []byte) bool {
	for _, record := range history {
		if record.Generation == generation && bindingEqual(record.Binding, binding) {
			return true
		}
	}
	return false
}

func bindingEqual(left, right []byte) bool {
	if len(left) != len(right) {
		return false
	}
	return subtle.ConstantTimeCompare(left, right) == 1
}

func cloneBytes(value []byte) []byte {
	if value == nil {
		return nil
	}
	cloned := make([]byte, len(value))
	copy(cloned, value)
	return cloned
}

func cloneHistory(history []eapBindingRecord) []eapBindingRecord {
	if history == nil {
		return nil
	}
	cloned := make([]eapBindingRecord, len(history))
	for i, record := range history {
		cloned[i] = record
		cloned[i].Binding = cloneBytes(record.Binding)
	}
	return cloned
}

func cloneEapConfig(config EapConfig) EapConfig {
	cloned := config
	if config.AnonymousIdentities != nil {
		cloned.AnonymousIdentities = make([]string, len(config.AnonymousIdentities))
		copy(cloned.AnonymousIdentities, config.AnonymousIdentities)
	}
	return cloned
}
