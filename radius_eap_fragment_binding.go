package task

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/gob"
	"encoding/hex"
	"errors"
	"strings"
	"sync"
	"time"
)

// Errors reported while registering clients, opening EAP rounds and
// reassembling fragmented EAP messages from RADIUS requests.
var (
	ErrInvalidRequest   = errors.New("invalid request")
	ErrClientExists     = errors.New("client already registered")
	ErrClientNotFound   = errors.New("client not registered")
	ErrRoundNotFound    = errors.New("round not found")
	ErrRoundClosed      = errors.New("round already closed")
	ErrRoundComplete    = errors.New("round already delivered a message")
	ErrRoundBudget      = errors.New("open round budget exhausted")
	ErrRoundMismatch    = errors.New("state attribute does not belong to this round")
	ErrBadEAPHeader     = errors.New("malformed EAP header")
	ErrFragmentGap      = errors.New("fragment set does not match the EAP length")
	ErrTooManyFragments = errors.New("too many EAP fragments")
	ErrMessageTooLarge  = errors.New("assembled EAP message exceeds the limit")
	ErrBadAuthenticator = errors.New("message authenticator mismatch")
	ErrBadSnapshot      = errors.New("malformed fragment snapshot")
)

// RadiusConfig carries the limits applied to one EAP round and one assembled
// message. Non-positive limits mean no bound.
type RadiusConfig struct {
	MaxFragments    int
	MaxMessageBytes int
	MaxOpenRounds   int
}

// RoundState describes the lifecycle of one EAP round.
type RoundState int

const (
	// RoundOpen accepts exactly one complete EAP message.
	RoundOpen RoundState = iota + 1
	// RoundDelivered means one EAP message was reassembled and handed over.
	RoundDelivered
	// RoundClosed means the round is terminal.
	RoundClosed
)

// RadiusRequest is one RADIUS request carrying EAP fragments, the echoed State
// attributes and the message authenticator.
type RadiusRequest struct {
	RoundID       string
	States        [][]byte
	EAPMessages   [][]byte
	Authenticator []byte
}

// AssembledMessage is the EAP message rebuilt from the fragments of one round.
type AssembledMessage struct {
	RoundID   string
	Code      byte
	ID        byte
	Body      []byte
	Raw       []byte
	Fragments int
}

// EapRound is the server-visible state of one EAP round.
type EapRound struct {
	RoundID     string
	ClientID    string
	State       []byte
	Status      RoundState
	CreatedAt   time.Time
	DeliveredAt time.Time
}

// RadiusStats reports client, round and delivered message counters.
type RadiusStats struct {
	Clients            int
	Rounds             int
	Open               int
	Delivered          int
	Closed             int
	DeliveredMessages  int
	DeliveredFragments int
	DeliveredBytes     int
}

// radiusRound is the mutable internal record behind an EapRound view.
type radiusRound struct {
	ID          string
	ClientID    string
	State       []byte
	Status      RoundState
	CreatedAt   time.Time
	DeliveredAt time.Time
}

// RadiusEapFragmentBinding owns registered clients, EAP rounds, State values
// and the fragment reassembly rules of each round.
type RadiusEapFragmentBinding struct {
	cfg                RadiusConfig
	now                time.Time
	mu                 sync.Mutex
	clients            map[string][]byte
	rounds             map[string]*radiusRound
	deliveredMessages  int
	deliveredFragments int
	deliveredBytes     int
}

// NewRadiusEapFragmentBinding builds an empty fragment registry.
func NewRadiusEapFragmentBinding(cfg RadiusConfig) *RadiusEapFragmentBinding {
	return &RadiusEapFragmentBinding{
		cfg:     cfg,
		now:     time.Now(),
		clients: make(map[string][]byte),
		rounds:  make(map[string]*radiusRound),
	}
}

// Config returns the limits the registry was built with.
func (r *RadiusEapFragmentBinding) Config() RadiusConfig {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.cfg
}

// SetNow moves the module clock used for round records.
func (r *RadiusEapFragmentBinding) SetNow(now time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.now = now
}

// RegisterClient binds one client identifier to the shared secret used for
// message authenticators.
func (r *RadiusEapFragmentBinding) RegisterClient(clientID string, secret []byte) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if strings.TrimSpace(clientID) == "" || len(secret) == 0 {
		return ErrInvalidRequest
	}
	if r.clients == nil {
		r.clients = make(map[string][]byte)
	}
	if _, exists := r.clients[clientID]; exists {
		return ErrClientExists
	}
	r.clients[clientID] = append([]byte(nil), secret...)
	return nil
}

// OpenRound creates a round with a fresh State value for one client.
func (r *RadiusEapFragmentBinding) OpenRound(clientID string) (EapRound, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if strings.TrimSpace(clientID) == "" {
		return EapRound{}, ErrInvalidRequest
	}
	if _, ok := r.clients[clientID]; !ok {
		return EapRound{}, ErrClientNotFound
	}
	if r.cfg.MaxOpenRounds > 0 {
		openRounds := 0
		for _, round := range r.rounds {
			if round.Status == RoundOpen {
				openRounds++
			}
		}
		if openRounds >= r.cfg.MaxOpenRounds {
			return EapRound{}, ErrRoundBudget
		}
	}

	roundID, err := r.newRoundIDLocked()
	if err != nil {
		return EapRound{}, err
	}
	state, err := r.newStateLocked()
	if err != nil {
		return EapRound{}, err
	}

	now := r.now
	if now.IsZero() {
		now = time.Now()
	}
	round := &radiusRound{
		ID:        roundID,
		ClientID:  clientID,
		State:     state,
		Status:    RoundOpen,
		CreatedAt: now,
	}
	r.rounds[roundID] = round
	return roundView(round), nil
}

// Round returns a copy of one round.
func (r *RadiusEapFragmentBinding) Round(roundID string) (EapRound, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	round, ok := r.rounds[roundID]
	if !ok {
		return EapRound{}, false
	}
	return roundView(round), true
}

// AuthenticatorFor computes the message authenticator over the State value and
// every fragment of one request.
func (r *RadiusEapFragmentBinding) AuthenticatorFor(req RadiusRequest) ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	round, ok := r.rounds[req.RoundID]
	if !ok {
		return nil, ErrRoundNotFound
	}
	switch round.Status {
	case RoundClosed:
		return nil, ErrRoundClosed
	case RoundDelivered:
		return nil, ErrRoundComplete
	}
	secret, ok := r.clients[round.ClientID]
	if !ok {
		return nil, ErrClientNotFound
	}
	return computeAuthenticator(secret, req.States, req.EAPMessages), nil
}

// Submit reassembles one EAP message from the fragments of a request and
// delivers it to the round.
func (r *RadiusEapFragmentBinding) Submit(req RadiusRequest) (AssembledMessage, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	round, ok := r.rounds[req.RoundID]
	if !ok {
		return AssembledMessage{}, ErrRoundNotFound
	}
	switch round.Status {
	case RoundClosed:
		return AssembledMessage{}, ErrRoundClosed
	case RoundDelivered:
		return AssembledMessage{}, ErrRoundComplete
	}

	// A request must echo exactly the State attribute bound to this round,
	// byte for byte. Two attributes are rejected instead of picking one.
	if len(req.States) != 1 || !bytes.Equal(req.States[0], round.State) {
		return AssembledMessage{}, ErrRoundMismatch
	}

	if r.cfg.MaxFragments > 0 && len(req.EAPMessages) > r.cfg.MaxFragments {
		return AssembledMessage{}, ErrTooManyFragments
	}

	// Concatenate strictly in wire appearance order. The registry keeps no
	// per-round fragment buffer, so a rejected packet can never leave residue
	// that a later packet could append to.
	raw := assembleFragments(req.EAPMessages)
	if err := validateEAPFragmentSet(req.EAPMessages, raw); err != nil {
		return AssembledMessage{}, err
	}

	if r.cfg.MaxMessageBytes > 0 && len(raw) > r.cfg.MaxMessageBytes {
		return AssembledMessage{}, ErrMessageTooLarge
	}

	secret, ok := r.clients[round.ClientID]
	if !ok {
		return AssembledMessage{}, ErrClientNotFound
	}
	expected := computeAuthenticator(secret, req.States, req.EAPMessages)
	if len(req.Authenticator) != len(expected) || !hmac.Equal(req.Authenticator, expected) {
		return AssembledMessage{}, ErrBadAuthenticator
	}

	// Authentication and all structural checks passed: the message is
	// delivered exactly once and the round leaves the open state atomically.
	now := r.now
	if now.IsZero() {
		now = time.Now()
	}
	round.Status = RoundDelivered
	round.DeliveredAt = now
	r.deliveredMessages++
	r.deliveredFragments += len(req.EAPMessages)
	r.deliveredBytes += len(raw)

	return AssembledMessage{
		RoundID:   round.ID,
		Code:      raw[0],
		ID:        raw[1],
		Body:      append([]byte(nil), raw[4:]...),
		Raw:       raw,
		Fragments: len(req.EAPMessages),
	}, nil
}

// CloseRound closes one round. Repeated closes are accepted.
func (r *RadiusEapFragmentBinding) CloseRound(roundID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	round, ok := r.rounds[roundID]
	if !ok {
		return ErrRoundNotFound
	}
	if round.Status == RoundClosed {
		return nil
	}
	round.Status = RoundClosed
	return nil
}

// Stats reports client, round and delivered message counters.
func (r *RadiusEapFragmentBinding) Stats() RadiusStats {
	r.mu.Lock()
	defer r.mu.Unlock()

	stats := RadiusStats{
		Clients: len(r.clients),
		Rounds:  len(r.rounds),
	}
	for _, round := range r.rounds {
		switch round.Status {
		case RoundOpen:
			stats.Open++
		case RoundDelivered:
			stats.Delivered++
		case RoundClosed:
			stats.Closed++
		}
	}
	stats.DeliveredMessages = r.deliveredMessages
	stats.DeliveredFragments = r.deliveredFragments
	stats.DeliveredBytes = r.deliveredBytes
	return stats
}

// Snapshot exports clients, rounds, State values and delivery counters.
func (r *RadiusEapFragmentBinding) Snapshot() ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	payload := snapshotPayload{
		Config: r.cfg,
		Counts: snapshotCounts{
			Messages:  r.deliveredMessages,
			Fragments: r.deliveredFragments,
			Bytes:     r.deliveredBytes,
		},
		Clients: make([]snapshotClient, 0, len(r.clients)),
		Rounds:  make([]snapshotRound, 0, len(r.rounds)),
	}
	for clientID, secret := range r.clients {
		payload.Clients = append(payload.Clients, snapshotClient{
			ID:     clientID,
			Secret: append([]byte(nil), secret...),
		})
	}
	for _, round := range r.rounds {
		payload.Rounds = append(payload.Rounds, snapshotRound{
			ID:          round.ID,
			ClientID:    round.ClientID,
			State:       append([]byte(nil), round.State...),
			Status:      round.Status,
			CreatedAt:   round.CreatedAt,
			DeliveredAt: round.DeliveredAt,
		})
	}

	var body bytes.Buffer
	if err := gob.NewEncoder(&body).Encode(&payload); err != nil {
		return nil, err
	}
	digest := sha256.Sum256(body.Bytes())
	envelope := snapshotEnvelope{
		Magic:   snapshotMagic,
		Version: snapshotVersion,
		Body:    body.Bytes(),
		SHA256:  digest[:],
	}
	var output bytes.Buffer
	if err := gob.NewEncoder(&output).Encode(&envelope); err != nil {
		return nil, err
	}
	return output.Bytes(), nil
}

// Restore replaces the whole registry state from a snapshot. Any payload that
// is empty, unrecognized or fails validation leaves the current state intact.
func (r *RadiusEapFragmentBinding) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var envelope snapshotEnvelope
	if err := gob.NewDecoder(bytes.NewReader(data)).Decode(&envelope); err != nil {
		return ErrBadSnapshot
	}
	if envelope.Magic != snapshotMagic || envelope.Version != snapshotVersion ||
		len(envelope.Body) == 0 || len(envelope.SHA256) != sha256.Size {
		return ErrBadSnapshot
	}
	digest := sha256.Sum256(envelope.Body)
	if !bytes.Equal(digest[:], envelope.SHA256) {
		return ErrBadSnapshot
	}

	var payload snapshotPayload
	if err := gob.NewDecoder(bytes.NewReader(envelope.Body)).Decode(&payload); err != nil {
		return ErrBadSnapshot
	}
	if !validSnapshotPayload(&payload) {
		return ErrBadSnapshot
	}

	clients := make(map[string][]byte, len(payload.Clients))
	for _, client := range payload.Clients {
		clients[client.ID] = append([]byte(nil), client.Secret...)
	}
	rounds := make(map[string]*radiusRound, len(payload.Rounds))
	for _, record := range payload.Rounds {
		rounds[record.ID] = &radiusRound{
			ID:          record.ID,
			ClientID:    record.ClientID,
			State:       append([]byte(nil), record.State...),
			Status:      record.Status,
			CreatedAt:   record.CreatedAt,
			DeliveredAt: record.DeliveredAt,
		}
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	r.cfg = payload.Config
	r.clients = clients
	r.rounds = rounds
	r.deliveredMessages = payload.Counts.Messages
	r.deliveredFragments = payload.Counts.Fragments
	r.deliveredBytes = payload.Counts.Bytes
	return nil
}

const (
	snapshotMagic   = "gsb/batch66-go-safety-auth-03/radius-eap-fragment-binding"
	snapshotVersion = 1
)

type snapshotPayload struct {
	Config  RadiusConfig
	Clients []snapshotClient
	Rounds  []snapshotRound
	Counts  snapshotCounts
}

type snapshotClient struct {
	ID     string
	Secret []byte
}

type snapshotRound struct {
	ID          string
	ClientID    string
	State       []byte
	Status      RoundState
	CreatedAt   time.Time
	DeliveredAt time.Time
}

type snapshotCounts struct {
	Messages  int
	Fragments int
	Bytes     int
}

type snapshotEnvelope struct {
	Magic   string
	Version int
	Body    []byte
	SHA256  []byte
}

func validSnapshotPayload(payload *snapshotPayload) bool {
	clientIDs := make(map[string]struct{}, len(payload.Clients))
	for _, client := range payload.Clients {
		if client.ID == "" || len(client.Secret) == 0 {
			return false
		}
		if _, duplicate := clientIDs[client.ID]; duplicate {
			return false
		}
		clientIDs[client.ID] = struct{}{}
	}

	roundIDs := make(map[string]struct{}, len(payload.Rounds))
	for _, round := range payload.Rounds {
		if round.ID == "" || round.ClientID == "" || len(round.State) == 0 {
			return false
		}
		if round.Status != RoundOpen && round.Status != RoundDelivered && round.Status != RoundClosed {
			return false
		}
		if _, known := clientIDs[round.ClientID]; !known {
			return false
		}
		if _, duplicate := roundIDs[round.ID]; duplicate {
			return false
		}
		roundIDs[round.ID] = struct{}{}
	}

	return payload.Counts.Messages >= 0 && payload.Counts.Fragments >= 0 && payload.Counts.Bytes >= 0
}

func roundView(round *radiusRound) EapRound {
	return EapRound{
		RoundID:     round.ID,
		ClientID:    round.ClientID,
		State:       append([]byte(nil), round.State...),
		Status:      round.Status,
		CreatedAt:   round.CreatedAt,
		DeliveredAt: round.DeliveredAt,
	}
}

func (r *RadiusEapFragmentBinding) newRoundIDLocked() (string, error) {
	for attempt := 0; attempt < 8; attempt++ {
		identifier, err := randomHex(16)
		if err != nil {
			return "", err
		}
		roundID := "round-" + identifier
		if _, exists := r.rounds[roundID]; !exists {
			return roundID, nil
		}
	}
	return "", errors.New("failed to allocate a unique round identifier")
}

func (r *RadiusEapFragmentBinding) newStateLocked() ([]byte, error) {
	for attempt := 0; attempt < 8; attempt++ {
		state := make([]byte, 24)
		if _, err := rand.Read(state); err != nil {
			return nil, err
		}
		collision := false
		for _, round := range r.rounds {
			if bytes.Equal(round.State, state) {
				collision = true
				break
			}
		}
		if !collision {
			return state, nil
		}
	}
	return nil, errors.New("failed to allocate a unique state attribute")
}

func randomHex(byteLength int) (string, error) {
	buffer := make([]byte, byteLength)
	if _, err := rand.Read(buffer); err != nil {
		return "", err
	}
	return hex.EncodeToString(buffer), nil
}

func assembleFragments(fragments [][]byte) []byte {
	totalLength := 0
	for _, fragment := range fragments {
		totalLength += len(fragment)
	}
	raw := make([]byte, 0, totalLength)
	for _, fragment := range fragments {
		raw = append(raw, fragment...)
	}
	return raw
}

func validateEAPFragmentSet(fragments [][]byte, raw []byte) error {
	if len(fragments) == 0 || len(fragments[0]) < 4 {
		return ErrBadEAPHeader
	}
	declaredLength := int(binary.BigEndian.Uint16(raw[2:4]))
	if declaredLength < 4 {
		return ErrBadEAPHeader
	}
	if declaredLength != len(raw) {
		return ErrFragmentGap
	}
	return nil
}

const authenticatorDomain = "gsb/batch66-go-safety-auth-03/radius-eap-fragment-binding/v1"

// computeAuthenticator builds the HMAC-SHA256 message authenticator over the
// State attribute and every fragment, with length prefixes so fragment
// boundaries and the State value are unambiguously bound.
func computeAuthenticator(secret []byte, states [][]byte, fragments [][]byte) []byte {
	mac := hmac.New(sha256.New, secret)
	mac.Write(authenticatorMaterial(states, fragments))
	return mac.Sum(nil)
}

func authenticatorMaterial(states [][]byte, fragments [][]byte) []byte {
	material := bytes.Buffer{}
	material.WriteString(authenticatorDomain)

	var lengthPrefix [8]byte
	binary.BigEndian.PutUint64(lengthPrefix[:], uint64(len(states)))
	material.Write(lengthPrefix[:])
	for _, state := range states {
		binary.BigEndian.PutUint64(lengthPrefix[:], uint64(len(state)))
		material.Write(lengthPrefix[:])
		material.Write(state)
	}

	binary.BigEndian.PutUint64(lengthPrefix[:], uint64(len(fragments)))
	material.Write(lengthPrefix[:])
	for _, fragment := range fragments {
		binary.BigEndian.PutUint64(lengthPrefix[:], uint64(len(fragment)))
		material.Write(lengthPrefix[:])
		material.Write(fragment)
	}
	return material.Bytes()
}
