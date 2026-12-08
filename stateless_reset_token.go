package task

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/binary"
	"encoding/json"
	"errors"
	"sort"
	"sync"
)

// Actions reported for one short header packet.
const (
	ActionReset  = "reset"
	ActionDrop   = "drop"
	ActionIgnore = "ignore"
	ActionClosed = "closed"
)

// Errors reported while registering connections and while judging short
// header packets.
var (
	ErrInvalidConfig    = errors.New("invalid reset config")
	ErrInvalidConnID    = errors.New("invalid connection id")
	ErrConnExists       = errors.New("connection id already registered")
	ErrConnNotFound     = errors.New("connection id not registered")
	ErrNotPending       = errors.New("connection id not pending migration")
	ErrMigrationExpired = errors.New("migration window expired")
	ErrInvalidWindow    = errors.New("invalid migration window")
	ErrBadSnapshot      = errors.New("malformed reset snapshot")
)

const (
	snapshotMagic   = "gsb-batch66-go-safety-net-09/stateless-reset-token"
	snapshotVersion = 1

	tokenDerivationLabel = "gsb/batch66-go-safety-net-09/stateless-reset-token/v1"
	initialGeneration    = 1
)

// ResetConfig carries the derivation secret and the packet layout limits.
type ResetConfig struct {
	Secret       []byte
	TokenLen     int
	ConnIDLen    int
	MinPacketLen int
}

// ResetStats reports connection, reset and drop counters.
type ResetStats struct {
	Connections int
	Pending     int
	Resets      int
	Closed      int
	Dropped     int
	Advances    int
}

// ResetDecision is the outcome of one short header packet.
type ResetDecision struct {
	Action string
	ConnID string
	Token  []byte
	Length int
	Reason string
}

type connectionState struct {
	id         string
	generation int
}

type snapshotEnvelope struct {
	Magic   string            `json:"magic"`
	Version int               `json:"version"`
	Config  snapshotConfig    `json:"config"`
	Conns   []snapshotConn    `json:"conns"`
	Pending []snapshotPending `json:"pending"`
	Counts  ResetStats        `json:"counts"`
}

type snapshotConfig struct {
	SecretLen    int `json:"secret_len"`
	TokenLen     int `json:"token_len"`
	ConnIDLen    int `json:"conn_id_len"`
	MinPacketLen int `json:"min_packet_len"`
}

type snapshotConn struct {
	ID         string `json:"id"`
	Generation int    `json:"generation"`
}

type snapshotPending struct {
	ID        string `json:"id"`
	UntilTick int    `json:"until_tick"`
}

// StatelessResetToken derives reset tokens from connection identifiers and
// judges short header packets against them.
type StatelessResetToken struct {
	cfg     ResetConfig
	mu      sync.Mutex
	conns   map[string]*connectionState
	pending map[string]int
	counts  ResetStats
}

// NewStatelessResetToken builds an empty endpoint with the given config.
func NewStatelessResetToken(cfg ResetConfig) *StatelessResetToken {
	return &StatelessResetToken{
		cfg:     cfg,
		conns:   make(map[string]*connectionState),
		pending: make(map[string]int),
	}
}

// Config returns the config the endpoint was built with.
func (s *StatelessResetToken) Config() ResetConfig {
	return s.cfg
}

// valid reports whether the configuration satisfies every derivation and
// packet layout floor.
func (c ResetConfig) valid() bool {
	return len(c.Secret) >= 8 &&
		c.TokenLen >= 16 && c.TokenLen <= 32 &&
		c.ConnIDLen >= 4 && c.ConnIDLen <= 20 &&
		c.MinPacketLen >= 1+c.ConnIDLen+c.TokenLen
}

func validConnID(connID string, connIDLen int) bool {
	return len(connID) == connIDLen
}

// deriveToken deterministically derives the reset token for one connection
// identifier at one generation. The label and length-framed fields keep the
// identifier and generation unambiguous, so identical inputs always produce
// identical bytes regardless of call order.
func deriveToken(secret []byte, connID string, generation, tokenLen int) []byte {
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(tokenDerivationLabel))

	var lengthBytes [4]byte
	binary.BigEndian.PutUint32(lengthBytes[:], uint32(len(connID)))
	mac.Write(lengthBytes[:])
	mac.Write([]byte(connID))

	var generationBytes [8]byte
	binary.BigEndian.PutUint64(generationBytes[:], uint64(generation))
	mac.Write(generationBytes[:])

	sum := mac.Sum(nil)
	token := make([]byte, tokenLen)
	copy(token, sum[:tokenLen])
	return token
}

func tokensEqual(a, b []byte) bool {
	return subtle.ConstantTimeCompare(a, b) == 1
}

// Register adds one connection identifier at its first generation.
func (s *StatelessResetToken) Register(connID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !s.cfg.valid() {
		return ErrInvalidConfig
	}
	if !validConnID(connID, s.cfg.ConnIDLen) {
		return ErrInvalidConnID
	}
	if _, exists := s.conns[connID]; exists {
		return ErrConnExists
	}
	// A direct registration supersedes any earlier migration pending marker.
	delete(s.pending, connID)
	s.conns[connID] = &connectionState{id: connID, generation: initialGeneration}
	return nil
}

// Generation returns the current derivation generation of a connection.
func (s *StatelessResetToken) Generation(connID string) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !s.cfg.valid() {
		return 0, ErrInvalidConfig
	}
	conn, ok := s.conns[connID]
	if !ok {
		return 0, ErrConnNotFound
	}
	return conn.generation, nil
}

// Token returns the current reset token of a registered connection.
func (s *StatelessResetToken) Token(connID string) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !s.cfg.valid() {
		return nil, ErrInvalidConfig
	}
	conn, ok := s.conns[connID]
	if !ok {
		return nil, ErrConnNotFound
	}
	return deriveToken(s.cfg.Secret, conn.id, conn.generation, s.cfg.TokenLen), nil
}

// VerifyToken reports whether a token matches the current generation.
// Tokens from retired generations never verify.
func (s *StatelessResetToken) VerifyToken(connID string, token []byte) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !s.cfg.valid() {
		return false, ErrInvalidConfig
	}
	conn, ok := s.conns[connID]
	if !ok {
		return false, ErrConnNotFound
	}
	if len(token) != s.cfg.TokenLen {
		return false, nil
	}
	expected := deriveToken(s.cfg.Secret, conn.id, conn.generation, s.cfg.TokenLen)
	return tokensEqual(token, expected), nil
}

// AdvanceGeneration retires the current token and starts the next generation.
func (s *StatelessResetToken) AdvanceGeneration(connID string) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !s.cfg.valid() {
		return 0, ErrInvalidConfig
	}
	conn, ok := s.conns[connID]
	if !ok {
		return 0, ErrConnNotFound
	}
	conn.generation++
	s.counts.Advances++
	return conn.generation, nil
}

// BeginMigration records a pending connection identifier with the logical tick
// at which its migration window closes.
func (s *StatelessResetToken) BeginMigration(connID string, untilTick int) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !s.cfg.valid() {
		return ErrInvalidConfig
	}
	if !validConnID(connID, s.cfg.ConnIDLen) {
		return ErrInvalidConnID
	}
	if untilTick <= 0 {
		return ErrInvalidWindow
	}
	if _, registered := s.conns[connID]; registered {
		return ErrConnExists
	}
	if _, pending := s.pending[connID]; pending {
		return ErrConnExists
	}
	s.pending[connID] = untilTick
	return nil
}

// ConfirmPath completes path validation and registers a pending identifier at
// its first generation. An expired window removes the pending marker and never
// registers the identifier.
func (s *StatelessResetToken) ConfirmPath(connID string, now int) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !s.cfg.valid() {
		return ErrInvalidConfig
	}
	untilTick, ok := s.pending[connID]
	if !ok {
		return ErrNotPending
	}
	if now >= untilTick {
		delete(s.pending, connID)
		return ErrMigrationExpired
	}
	delete(s.pending, connID)
	s.conns[connID] = &connectionState{id: connID, generation: initialGeneration}
	return nil
}

// HandleShortHeader judges one short header packet. Every unrecognized or
// unauthenticated packet is silently dropped; only a token that matches a
// registered connection's current generation closes that connection.
func (s *StatelessResetToken) HandleShortHeader(packet []byte, now int) (ResetDecision, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !s.cfg.valid() {
		return ResetDecision{}, ErrInvalidConfig
	}

	// The floor already covers the flags byte, the destination identifier and
	// the token tail, so every slice below stays in bounds.
	if len(packet) < s.cfg.MinPacketLen {
		s.counts.Dropped++
		return ResetDecision{Action: ActionDrop, Reason: "packet-too-short"}, nil
	}

	// Long header packets have a different layout and are ignored entirely.
	if packet[0]&0x80 != 0 {
		return ResetDecision{Action: ActionIgnore, Reason: "long-header"}, nil
	}

	connID := string(packet[1 : 1+s.cfg.ConnIDLen])
	tail := packet[len(packet)-s.cfg.TokenLen:]

	// Registered target: only the current-generation token for this exact
	// identifier can authorize a reset and close the connection.
	if conn, ok := s.conns[connID]; ok {
		expected := deriveToken(s.cfg.Secret, conn.id, conn.generation, s.cfg.TokenLen)
		if tokensEqual(tail, expected) {
			delete(s.conns, connID)
			s.counts.Closed++
			return ResetDecision{
				Action: ActionClosed,
				ConnID: connID,
				Token:  expected,
				Length: len(packet),
				Reason: "reset-token-matched",
			}, nil
		}
		s.counts.Dropped++
		return ResetDecision{
			Action: ActionDrop,
			ConnID: connID,
			Reason: "token-mismatch",
		}, nil
	}

	// Active migration window: never answer with a reset while path validation
	// is still in progress.
	if untilTick, ok := s.pending[connID]; ok && now < untilTick {
		s.counts.Dropped++
		return ResetDecision{
			Action: ActionDrop,
			ConnID: connID,
			Reason: "migration",
		}, nil
	}

	// The window has closed without confirmation: the identifier is now treated
	// as unknown and the stale pending marker is removed.
	if _, ok := s.pending[connID]; ok {
		delete(s.pending, connID)
	}

	// A tail that authenticates a token of any registered connection must not
	// provoke a reset for the unknown destination.
	for registeredID, conn := range s.conns {
		expected := deriveToken(s.cfg.Secret, registeredID, conn.generation, s.cfg.TokenLen)
		if tokensEqual(tail, expected) {
			s.counts.Dropped++
			return ResetDecision{
				Action: ActionDrop,
				ConnID: connID,
				Reason: "token-matches-registered",
			}, nil
		}
	}

	// A reset must be strictly shorter than the triggering packet while still
	// meeting the minimum wire length. With the floor check this only fails when
	// the packet is exactly at the floor, where no shorter reset can exist.
	resetLength := len(packet) - 1
	if resetLength < s.cfg.MinPacketLen {
		s.counts.Dropped++
		return ResetDecision{
			Action: ActionDrop,
			ConnID: connID,
			Reason: "reset-length-unavailable",
		}, nil
	}

	resetToken := deriveToken(s.cfg.Secret, connID, initialGeneration, s.cfg.TokenLen)
	s.counts.Resets++
	return ResetDecision{
		Action: ActionReset,
		ConnID: connID,
		Token:  resetToken,
		Length: resetLength,
		Reason: "stateless-reset",
	}, nil
}

// Stats reports connection, reset and drop counters.
func (s *StatelessResetToken) Stats() ResetStats {
	s.mu.Lock()
	defer s.mu.Unlock()

	return ResetStats{
		Connections: len(s.conns),
		Pending:     len(s.pending),
		Resets:      s.counts.Resets,
		Closed:      s.counts.Closed,
		Dropped:     s.counts.Dropped,
		Advances:    s.counts.Advances,
	}
}

// Snapshot exports connections, pending identifiers and cumulative counters.
func (s *StatelessResetToken) Snapshot() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !s.cfg.valid() {
		return nil, ErrInvalidConfig
	}

	env := snapshotEnvelope{
		Magic:   snapshotMagic,
		Version: snapshotVersion,
		Config: snapshotConfig{
			SecretLen:    len(s.cfg.Secret),
			TokenLen:     s.cfg.TokenLen,
			ConnIDLen:    s.cfg.ConnIDLen,
			MinPacketLen: s.cfg.MinPacketLen,
		},
		Conns:   make([]snapshotConn, 0, len(s.conns)),
		Pending: make([]snapshotPending, 0, len(s.pending)),
		Counts:  s.counts,
	}

	connIDs := make([]string, 0, len(s.conns))
	for connID := range s.conns {
		connIDs = append(connIDs, connID)
	}
	sort.Strings(connIDs)
	for _, connID := range connIDs {
		env.Conns = append(env.Conns, snapshotConn{
			ID:         connID,
			Generation: s.conns[connID].generation,
		})
	}

	pendingIDs := make([]string, 0, len(s.pending))
	for connID := range s.pending {
		pendingIDs = append(pendingIDs, connID)
	}
	sort.Strings(pendingIDs)
	for _, connID := range pendingIDs {
		env.Pending = append(env.Pending, snapshotPending{
			ID:        connID,
			UntilTick: s.pending[connID],
		})
	}

	data, err := json.Marshal(env)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the whole endpoint state from a snapshot. Any unrecognized
// or inconsistent payload is rejected with ErrBadSnapshot and leaves the
// current state untouched. The receiver keeps its own Secret and config.
func (s *StatelessResetToken) Restore(data []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !s.cfg.valid() {
		return ErrInvalidConfig
	}
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var env snapshotEnvelope
	if err := json.Unmarshal(data, &env); err != nil {
		return ErrBadSnapshot
	}
	if env.Magic != snapshotMagic || env.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	if env.Config.SecretLen != len(s.cfg.Secret) ||
		env.Config.TokenLen != s.cfg.TokenLen ||
		env.Config.ConnIDLen != s.cfg.ConnIDLen ||
		env.Config.MinPacketLen != s.cfg.MinPacketLen {
		return ErrBadSnapshot
	}
	if env.Counts.Resets < 0 || env.Counts.Closed < 0 ||
		env.Counts.Dropped < 0 || env.Counts.Advances < 0 {
		return ErrBadSnapshot
	}

	newConns := make(map[string]*connectionState, len(env.Conns))
	for _, entry := range env.Conns {
		if len(entry.ID) != s.cfg.ConnIDLen || entry.Generation < initialGeneration {
			return ErrBadSnapshot
		}
		if _, duplicate := newConns[entry.ID]; duplicate {
			return ErrBadSnapshot
		}
		newConns[entry.ID] = &connectionState{id: entry.ID, generation: entry.Generation}
	}

	newPending := make(map[string]int, len(env.Pending))
	for _, entry := range env.Pending {
		if len(entry.ID) != s.cfg.ConnIDLen || entry.UntilTick <= 0 {
			return ErrBadSnapshot
		}
		if _, duplicate := newPending[entry.ID]; duplicate {
			return ErrBadSnapshot
		}
		if _, registered := newConns[entry.ID]; registered {
			return ErrBadSnapshot
		}
		newPending[entry.ID] = entry.UntilTick
	}

	// All validation succeeded: commit the replacement atomically.
	s.conns = newConns
	s.pending = newPending
	s.counts = ResetStats{
		Resets:   env.Counts.Resets,
		Closed:   env.Counts.Closed,
		Dropped:  env.Counts.Dropped,
		Advances: env.Counts.Advances,
	}
	return nil
}
