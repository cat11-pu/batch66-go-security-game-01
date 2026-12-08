package task

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"
)

const (
	snapshotMagic   = "gsb-batch66-go-safety-auth-11-cae"
	snapshotVersion = 1
	sessionKeySep   = "\x00"
	challengePrefix = "cae-ch-"
	challengeBytes  = 24
)

// Errors reported while registering critical events and while evaluating or
// answering access challenges.
var (
	ErrInvalidClaims      = errors.New("invalid token claims")
	ErrInvalidEvent       = errors.New("invalid critical event")
	ErrEventBudget        = errors.New("critical event budget exhausted")
	ErrStaleEventSequence = errors.New("critical event sequence must advance")
	ErrChallengeInvalid   = errors.New("challenge does not match subject or session")
	ErrChallengeUsed      = errors.New("challenge already used")
	ErrChallengeExpired   = errors.New("challenge outside its window")
	ErrNoChallenge        = errors.New("no outstanding challenge")
	ErrTokenStillStale    = errors.New("token predates the latest critical event")
	ErrBadSnapshot        = errors.New("malformed evaluation snapshot")
)

// EvaluationConfig carries the challenge window and the per-subject bound on
// retained critical events. A non-positive event bound means no bound.
type EvaluationConfig struct {
	ChallengeWindow     time.Duration
	MaxEventsPerSubject int
}

// TokenClaims is the subset of an access token that the evaluation point uses
// to decide whether the token is still fresh.
type TokenClaims struct {
	Subject  string
	Session  string
	TokenID  string
	IssuedAt time.Time
	Claims   []string
}

// CriticalEvent is one registered key event that makes older tokens stale.
type CriticalEvent struct {
	Subject    string
	Session    string
	Sequence   int
	Claim      string
	RecordedAt time.Time
}

// Challenge is the one-time value handed back with an unauthorized decision.
type Challenge struct {
	Value     string
	Subject   string
	Session   string
	IssuedAt  time.Time
	ExpiresAt time.Time
	Used      bool
}

// Decision reports whether a presentation was allowed and, when it was not,
// the challenge the caller must answer.
type Decision struct {
	Allowed   bool
	Reason    string
	Challenge Challenge
}

// EvaluationStats reports the counters kept by the evaluation point.
type EvaluationStats struct {
	Subjects          int
	Sessions          int
	Events            int
	PendingChallenges int
	ChallengesIssued  int
	Allowed           int
	Denied            int
}

// SessionState summarizes the last event and challenge seen for one session.
type SessionState struct {
	Subject      string
	Session      string
	LastSequence int
	LastEventAt  time.Time
	Pending      bool
	LastTokenID  string
}

// ContinuousAccessEvaluation tracks critical events and forces token holders
// through a fresh challenge after each event that affects their session.
type ContinuousAccessEvaluation struct {
	cfg EvaluationConfig
	now time.Time
	mu  sync.Mutex
	st  *evaluationStore
}

// NewContinuousAccessEvaluation builds an empty evaluation point.
func NewContinuousAccessEvaluation(cfg EvaluationConfig) *ContinuousAccessEvaluation {
	return &ContinuousAccessEvaluation{cfg: cfg, st: newEvaluationStore()}
}

// Config returns the limits the evaluation point was built with.
func (c *ContinuousAccessEvaluation) Config() EvaluationConfig {
	return c.cfg
}

// SetNow moves the module clock used for event and challenge timestamps.
func (c *ContinuousAccessEvaluation) SetNow(now time.Time) {
	c.mu.Lock()
	c.now = now
	c.mu.Unlock()
}

// sessionRecord holds the per-session bookkeeping that is not derivable from
// the registered events or outstanding challenges.
type sessionRecord struct {
	Subject     string `json:"subject"`
	Session     string `json:"session"`
	LastTokenID string `json:"last_token_id"`
}

// evaluationStore is the serializable state of one evaluation point. All of
// its maps are guarded by ContinuousAccessEvaluation.mu.
type evaluationStore struct {
	Magic        string                     `json:"magic"`
	Version      int                        `json:"version"`
	Subjects     map[string]bool            `json:"subjects"`
	Sessions     map[string]*sessionRecord  `json:"sessions"`
	Events       map[string][]CriticalEvent `json:"events"`
	MaxSequence  map[string]int             `json:"max_sequence"`
	Challenges   map[string]*Challenge      `json:"challenges"`
	Pending      map[string]string          `json:"pending"`
	IssuedCount  int                        `json:"issued_count"`
	AllowedCount int                        `json:"allowed_count"`
	DeniedCount  int                        `json:"denied_count"`
	ChallengeSeq uint64                     `json:"challenge_seq"`
}

func newEvaluationStore() *evaluationStore {
	return &evaluationStore{
		Magic:       snapshotMagic,
		Version:     snapshotVersion,
		Subjects:    make(map[string]bool),
		Sessions:    make(map[string]*sessionRecord),
		Events:      make(map[string][]CriticalEvent),
		MaxSequence: make(map[string]int),
		Challenges:  make(map[string]*Challenge),
		Pending:     make(map[string]string),
	}
}

func sessionKey(subject, session string) string {
	return subject + sessionKeySep + session
}

// clock returns the injected clock when one was set and the wall clock
// otherwise. The caller must hold c.mu.
func (c *ContinuousAccessEvaluation) clock() time.Time {
	if c.now.IsZero() {
		return time.Now()
	}
	return c.now
}

func validTokenClaims(claims TokenClaims) bool {
	return claims.Subject != "" && claims.Session != "" &&
		claims.TokenID != "" && !claims.IssuedAt.IsZero()
}

// latestVisibleEvent returns the most recently recorded critical event that
// affects the given session. An event with an empty session targets every
// session of the subject; a named-session event targets only that session.
// Ties on recorded time are broken by the higher sequence so the boundary
// sequence is deterministic.
func (s *evaluationStore) latestVisibleEvent(subject, session string) (CriticalEvent, bool) {
	var latest CriticalEvent
	found := false
	for _, event := range s.Events[subject] {
		if event.Session != "" && event.Session != session {
			continue
		}
		if !found || event.RecordedAt.After(latest.RecordedAt) ||
			(event.RecordedAt.Equal(latest.RecordedAt) && event.Sequence > latest.Sequence) {
			latest = event
			found = true
		}
	}
	return latest, found
}

func (s *evaluationStore) ensureSession(subject, session string) *sessionRecord {
	key := sessionKey(subject, session)
	record := s.Sessions[key]
	if record == nil {
		record = &sessionRecord{Subject: subject, Session: session}
		s.Sessions[key] = record
	}
	return record
}

// livePendingChallengeLocked returns the session's current challenge when it
// is still unused and inside its validity window. The caller holds c.mu.
func (c *ContinuousAccessEvaluation) livePendingChallengeLocked(key string, now time.Time) *Challenge {
	value, ok := c.st.Pending[key]
	if !ok {
		return nil
	}
	challenge := c.st.Challenges[value]
	if challenge == nil || challenge.Used || !now.Before(challenge.ExpiresAt) {
		return nil
	}
	return challenge
}

// mintChallengeLocked creates a fresh one-time challenge bound to the
// subject and session. The caller holds c.mu.
func (c *ContinuousAccessEvaluation) mintChallengeLocked(subject, session string, now time.Time) *Challenge {
	store := c.st
	store.ChallengeSeq++
	for {
		value := newChallengeValue(store.ChallengeSeq)
		if _, exists := store.Challenges[value]; exists {
			continue
		}
		challenge := &Challenge{
			Value:     value,
			Subject:   subject,
			Session:   session,
			IssuedAt:  now,
			ExpiresAt: now.Add(c.cfg.ChallengeWindow),
		}
		store.Challenges[value] = challenge
		return challenge
	}
}

func newChallengeValue(seq uint64) string {
	var raw [challengeBytes]byte
	if _, err := rand.Read(raw[:]); err == nil {
		return challengePrefix + hex.EncodeToString(raw[:])
	}
	return fmt.Sprintf("%sfallback-%d-%d", challengePrefix, seq, time.Now().UnixNano())
}

// RegisterCriticalEvent records one key event for a subject. An empty session
// applies the event to every session of the subject.
func (c *ContinuousAccessEvaluation) RegisterCriticalEvent(subject, session string, sequence int, claim string) (CriticalEvent, error) {
	if subject == "" || sequence <= 0 || claim == "" {
		return CriticalEvent{}, ErrInvalidEvent
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	store := c.st
	maxSequence := store.MaxSequence[subject]
	if sequence <= maxSequence {
		// Sequences may only advance strictly. An equal sequence is not an
		// advance and must not overwrite the event already registered.
		return CriticalEvent{}, ErrStaleEventSequence
	}

	if c.cfg.MaxEventsPerSubject > 0 && len(store.Events[subject]) >= c.cfg.MaxEventsPerSubject {
		return CriticalEvent{}, ErrEventBudget
	}

	event := CriticalEvent{
		Subject:    subject,
		Session:    session,
		Sequence:   sequence,
		Claim:      claim,
		RecordedAt: c.clock(),
	}
	store.Events[subject] = append(store.Events[subject], event)
	store.MaxSequence[subject] = sequence
	store.Subjects[subject] = true
	if session != "" {
		store.ensureSession(subject, session)
	}
	return event, nil
}

// Evaluate decides whether claims may proceed or must answer a challenge.
func (c *ContinuousAccessEvaluation) Evaluate(claims TokenClaims) (Decision, error) {
	if !validTokenClaims(claims) {
		return Decision{}, ErrInvalidClaims
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	store := c.st
	now := c.clock()
	store.Subjects[claims.Subject] = true
	sessionRecord := store.ensureSession(claims.Subject, claims.Session)
	sessionRecord.LastTokenID = claims.TokenID

	latest, hasEvent := store.latestVisibleEvent(claims.Subject, claims.Session)
	if !hasEvent || claims.IssuedAt.After(latest.RecordedAt) {
		store.AllowedCount++
		return Decision{Allowed: true}, nil
	}

	key := sessionKey(claims.Subject, claims.Session)
	challenge := c.livePendingChallengeLocked(key, now)
	if challenge == nil {
		challenge = c.mintChallengeLocked(claims.Subject, claims.Session, now)
		store.Pending[key] = challenge.Value
		store.IssuedCount++
	}

	store.DeniedCount++
	return Decision{
		Allowed:   false,
		Reason:    "token is not newer than the latest visible critical event; answer the one-time challenge",
		Challenge: *challenge,
	}, nil
}

// Answer consumes a challenge with a fresh token and reports the outcome.
func (c *ContinuousAccessEvaluation) Answer(subject, session, challenge string, claims TokenClaims) (Decision, error) {
	if !validTokenClaims(claims) {
		return Decision{}, ErrInvalidClaims
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	store := c.st
	now := c.clock()

	recorded, ok := store.Challenges[challenge]
	if !ok {
		return Decision{}, ErrNoChallenge
	}
	if subject != recorded.Subject || session != recorded.Session ||
		claims.Subject != recorded.Subject || claims.Session != recorded.Session {
		return Decision{}, ErrChallengeInvalid
	}
	if recorded.Used {
		return Decision{}, ErrChallengeUsed
	}
	if !now.Before(recorded.ExpiresAt) {
		return Decision{}, ErrChallengeExpired
	}

	latest, hasEvent := store.latestVisibleEvent(recorded.Subject, recorded.Session)
	if hasEvent && !claims.IssuedAt.After(latest.RecordedAt) {
		// The answer token is still stale. The challenge stays unused and
		// pending so the caller can retry with a token past the boundary.
		return Decision{}, ErrTokenStillStale
	}

	recorded.Used = true
	key := sessionKey(recorded.Subject, recorded.Session)
	if store.Pending[key] == recorded.Value {
		delete(store.Pending, key)
	}
	if sessionRecord := store.Sessions[key]; sessionRecord != nil {
		sessionRecord.LastTokenID = claims.TokenID
	}
	store.AllowedCount++

	return Decision{
		Allowed:   true,
		Reason:    "challenge consumed with a token newer than the latest critical event",
		Challenge: *recorded,
	}, nil
}

// PendingChallenge returns the outstanding challenge of one session.
func (c *ContinuousAccessEvaluation) PendingChallenge(subject, session string) (Challenge, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	challenge := c.livePendingChallengeLocked(sessionKey(subject, session), c.clock())
	if challenge == nil {
		return Challenge{}, false
	}
	return *challenge, true
}

// SessionState returns the recorded state of one session.
func (c *ContinuousAccessEvaluation) SessionState(subject, session string) (SessionState, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	record, ok := c.st.Sessions[sessionKey(subject, session)]
	if !ok {
		return SessionState{}, false
	}
	state := SessionState{
		Subject:     record.Subject,
		Session:     record.Session,
		LastTokenID: record.LastTokenID,
	}
	if latest, found := c.st.latestVisibleEvent(subject, session); found {
		state.LastSequence = latest.Sequence
		state.LastEventAt = latest.RecordedAt
	}
	if c.livePendingChallengeLocked(sessionKey(subject, session), c.clock()) != nil {
		state.Pending = true
	}
	return state, true
}

// AdvancedSequence returns the largest critical event sequence of a subject.
func (c *ContinuousAccessEvaluation) AdvancedSequence(subject string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.st.MaxSequence[subject]
}

// Stats reports subjects, sessions, events, challenges and decisions.
func (c *ContinuousAccessEvaluation) Stats() EvaluationStats {
	c.mu.Lock()
	defer c.mu.Unlock()

	store := c.st
	now := c.clock()
	pending := 0
	for _, challenge := range store.Challenges {
		if !challenge.Used && now.Before(challenge.ExpiresAt) {
			pending++
		}
	}
	events := 0
	for _, eventList := range store.Events {
		events += len(eventList)
	}
	return EvaluationStats{
		Subjects:          len(store.Subjects),
		Sessions:          len(store.Sessions),
		Events:            events,
		PendingChallenges: pending,
		ChallengesIssued:  store.IssuedCount,
		Allowed:           store.AllowedCount,
		Denied:            store.DeniedCount,
	}
}

// Snapshot exports events, sequence marks, challenges and counters.
func (c *ContinuousAccessEvaluation) Snapshot() ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return json.Marshal(c.st)
}

// Restore replaces the whole evaluation state from a snapshot.
func (c *ContinuousAccessEvaluation) Restore(data []byte) error {
	snapshot := newEvaluationStore()
	if err := json.Unmarshal(data, snapshot); err != nil {
		return ErrBadSnapshot
	}
	if snapshot.Magic != snapshotMagic || snapshot.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	if snapshot.Subjects == nil {
		snapshot.Subjects = make(map[string]bool)
	}
	if snapshot.Sessions == nil {
		snapshot.Sessions = make(map[string]*sessionRecord)
	}
	if snapshot.Events == nil {
		snapshot.Events = make(map[string][]CriticalEvent)
	}
	if snapshot.MaxSequence == nil {
		snapshot.MaxSequence = make(map[string]int)
	}
	if snapshot.Challenges == nil {
		snapshot.Challenges = make(map[string]*Challenge)
	}
	if snapshot.Pending == nil {
		snapshot.Pending = make(map[string]string)
	}

	c.mu.Lock()
	c.st = snapshot
	c.mu.Unlock()
	return nil
}
