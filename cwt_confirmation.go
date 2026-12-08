package task

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

// Errors reported while registering holder keys, issuing challenges and
// verifying holder presentations.
var (
	ErrInvalidConfirmationConfig = errors.New("invalid confirmation configuration")
	ErrInvalidHolderKey          = errors.New("invalid holder key")
	ErrKeyConflict               = errors.New("holder key already registered with different material")
	ErrKeyUnknown                = errors.New("holder key not registered")
	ErrKeyRevoked                = errors.New("holder key revoked")
	ErrInvalidToken              = errors.New("invalid cwt token")
	ErrConfirmationMissing       = errors.New("token carries no confirmation claim")
	ErrConfirmationInvalid       = errors.New("confirmation claim is incomplete")
	ErrModeRejected              = errors.New("confirmation mode not accepted")
	ErrDuplicateConfirmation     = errors.New("confirmation key appears more than once")
	ErrChallengeUnknown          = errors.New("challenge not outstanding")
	ErrChallengeUsed             = errors.New("challenge already used")
	ErrChallengeExpired          = errors.New("challenge outside its window")
	ErrChallengeMismatch         = errors.New("challenge bound to another token or subject")
	ErrSignatureKeyMismatch      = errors.New("signature key does not match the confirmation claim")
	ErrSignatureInvalid          = errors.New("holder signature is empty")
	ErrDigestMismatch            = errors.New("token digest does not match the signed digest")
	ErrSignatureCoverage         = errors.New("signature does not cover challenge and token digest")
	ErrBadSnapshot               = errors.New("malformed confirmation snapshot")
)

// ConfirmationMode is the confirmation method carried by a token.
type ConfirmationMode string

// Confirmation modes.
const (
	ModeHolder ConfirmationMode = "holder"
	ModeBearer ConfirmationMode = "bearer"
	ModeMAC    ConfirmationMode = "mac"
)

// Covered values a holder signature must name.
const (
	CoverChallenge   = "challenge"
	CoverTokenDigest = "token_digest"
)

// ConfirmationConfig carries the challenge window and the modes the service
// accepts. An empty mode list accepts holder confirmation only.
type ConfirmationConfig struct {
	ChallengeWindow time.Duration
	AcceptedModes   []ConfirmationMode
}

// ConfirmationClaim is one parsed confirmation claim of a token.
type ConfirmationClaim struct {
	Mode              ConfirmationMode
	KeyID             string
	PublicKey         string
	ChallengeRequired bool
}

// CwtToken is the structured form of one CWT presented for verification.
type CwtToken struct {
	TokenID       string
	Subject       string
	IssuedAt      time.Time
	Confirmations []ConfirmationClaim
}

// HolderKey is one registered holder key.
type HolderKey struct {
	KeyID     string
	Subject   string
	PublicKey string
}

// Challenge is the value handed to a holder before presentation.
type Challenge struct {
	Value     string
	Subject   string
	TokenID   string
	IssuedAt  time.Time
	ExpiresAt time.Time
	Used      bool
}

// HolderSignature is the proof presented together with a token.
type HolderSignature struct {
	KeyID       string
	Challenge   string
	TokenDigest string
	Covered     []string
	Value       string
}

// Presentation is one token plus its holder signature.
type Presentation struct {
	Token     CwtToken
	Signature HolderSignature
}

// VerifyResult reports the outcome of one presentation.
type VerifyResult struct {
	Allowed  bool
	Reason   string
	Subject  string
	TokenID  string
	KeyID    string
	Verified bool
}

// ConfirmationStats reports holder keys, challenges and verification counters.
type ConfirmationStats struct {
	Keys              int
	RevokedKeys       int
	Challenges        int
	PendingChallenges int
	Allowed           int
	Denied            int
}

type holderKeyRecord struct {
	key     HolderKey
	revoked bool
}

// CwtConfirmation parses confirmation claims, issues challenges and verifies
// holder signatures over the challenge and the complete token digest.
type CwtConfirmation struct {
	cfg ConfirmationConfig
	now time.Time
	mu  sync.Mutex

	keys           map[string]holderKeyRecord
	challenges     map[string]Challenge
	tokenChallenge map[string]string
	sequence       uint64
	allowed        int
	denied         int
}

// NewCwtConfirmation builds an empty confirmation service.
func NewCwtConfirmation(cfg ConfirmationConfig) *CwtConfirmation {
	stored := cfg
	if cfg.AcceptedModes != nil {
		stored.AcceptedModes = make([]ConfirmationMode, len(cfg.AcceptedModes))
		copy(stored.AcceptedModes, cfg.AcceptedModes)
	}
	return &CwtConfirmation{
		cfg:            stored,
		keys:           make(map[string]holderKeyRecord),
		challenges:     make(map[string]Challenge),
		tokenChallenge: make(map[string]string),
	}
}

// Config returns the challenge window and modes the service was built with.
func (c *CwtConfirmation) Config() ConfirmationConfig {
	c.mu.Lock()
	defer c.mu.Unlock()

	out := c.cfg
	if c.cfg.AcceptedModes != nil {
		out.AcceptedModes = make([]ConfirmationMode, len(c.cfg.AcceptedModes))
		copy(out.AcceptedModes, c.cfg.AcceptedModes)
	}
	return out
}

// SetNow moves the module clock used for challenge timestamps.
func (c *CwtConfirmation) SetNow(now time.Time) {
	c.mu.Lock()
	c.now = now
	c.mu.Unlock()
}

// RegisterHolderKey adds one holder key to the registry.
func (c *CwtConfirmation) RegisterHolderKey(key HolderKey) error {
	if strings.TrimSpace(key.KeyID) == "" || strings.TrimSpace(key.PublicKey) == "" {
		return ErrInvalidHolderKey
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	existing, ok := c.keys[key.KeyID]
	if !ok {
		c.keys[key.KeyID] = holderKeyRecord{key: key}
		return nil
	}
	if existing.key.PublicKey != key.PublicKey {
		return ErrKeyConflict
	}
	// Registration is idempotent for identical material. A previously revoked
	// key stays revoked; registration must not revive it.
	return nil
}

// RevokeHolderKey retires one holder key.
func (c *CwtConfirmation) RevokeHolderKey(keyID string) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	record, ok := c.keys[keyID]
	if !ok {
		return ErrKeyUnknown
	}
	if record.revoked {
		return nil
	}
	record.revoked = true
	c.keys[keyID] = record
	return nil
}

// Digest returns the canonical digest of the complete token.
func (c *CwtConfirmation) Digest(token CwtToken) (string, error) {
	if err := validateToken(token); err != nil {
		return "", err
	}
	canonical, err := json.Marshal(token)
	if err != nil {
		return "", ErrInvalidToken
	}
	sum := sha256.Sum256(canonical)
	return hex.EncodeToString(sum[:]), nil
}

// IssueChallenge resolves the confirmation claim and issues one challenge for
// the token.
func (c *CwtConfirmation) IssueChallenge(token CwtToken) (Challenge, error) {
	if err := validateToken(token); err != nil {
		return Challenge{}, err
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	if err := c.validateConfirmationsLocked(token); err != nil {
		return Challenge{}, err
	}

	claim := token.Confirmations[0]
	record, ok := c.keys[claim.KeyID]
	if !ok {
		return Challenge{}, ErrKeyUnknown
	}
	if record.revoked {
		return Challenge{}, ErrKeyRevoked
	}

	now := c.currentTimeLocked()
	if value, ok := c.tokenChallenge[token.TokenID]; ok {
		if existing, found := c.challenges[value]; found && !existing.Used && now.Before(existing.ExpiresAt) {
			return existing, nil
		}
	}

	challenge := Challenge{
		Value:     c.nextChallengeValueLocked(),
		Subject:   token.Subject,
		TokenID:   token.TokenID,
		IssuedAt:  now,
		ExpiresAt: now.Add(c.cfg.ChallengeWindow),
	}
	c.challenges[challenge.Value] = challenge
	c.tokenChallenge[token.TokenID] = challenge.Value
	return challenge, nil
}

// Present verifies the confirmation claim, the holder signature and consumes
// the challenge.
func (c *CwtConfirmation) Present(p Presentation) (VerifyResult, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	result, err := c.presentLocked(p)
	if err != nil {
		c.denied++
		result.Allowed = false
		result.Verified = false
		result.Reason = err.Error()
		return result, err
	}
	c.allowed++
	return result, nil
}

// PendingChallenge returns the outstanding challenge of one token.
func (c *CwtConfirmation) PendingChallenge(tokenID string) (Challenge, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	value, ok := c.tokenChallenge[tokenID]
	if !ok {
		return Challenge{}, false
	}
	challenge, ok := c.challenges[value]
	if !ok {
		return Challenge{}, false
	}
	now := c.currentTimeLocked()
	if challenge.Used || !now.Before(challenge.ExpiresAt) {
		return Challenge{}, false
	}
	return challenge, true
}

// Stats reports keys, challenges and verification counters.
func (c *CwtConfirmation) Stats() ConfirmationStats {
	c.mu.Lock()
	defer c.mu.Unlock()

	stats := ConfirmationStats{
		Keys:       len(c.keys),
		Challenges: len(c.challenges),
		Allowed:    c.allowed,
		Denied:     c.denied,
	}
	for _, record := range c.keys {
		if record.revoked {
			stats.RevokedKeys++
		}
	}
	now := c.currentTimeLocked()
	for _, value := range c.tokenChallenge {
		challenge, ok := c.challenges[value]
		if ok && !challenge.Used && now.Before(challenge.ExpiresAt) {
			stats.PendingChallenges++
		}
	}
	return stats
}

type snapshotKey struct {
	KeyID     string `json:"key_id"`
	Subject   string `json:"subject"`
	PublicKey string `json:"public_key"`
	Revoked   bool   `json:"revoked"`
}

type snapshotChallenge struct {
	Value     string    `json:"value"`
	Subject   string    `json:"subject"`
	TokenID   string    `json:"token_id"`
	IssuedAt  time.Time `json:"issued_at"`
	ExpiresAt time.Time `json:"expires_at"`
	Used      bool      `json:"used"`
}

type snapshotDocument struct {
	Version         int                 `json:"version"`
	Keys            []snapshotKey       `json:"keys"`
	Challenges      []snapshotChallenge `json:"challenges"`
	TokenChallenges map[string]string   `json:"token_challenges"`
	Sequence        uint64              `json:"sequence"`
	Allowed         int                 `json:"allowed"`
	Denied          int                 `json:"denied"`
}

// Snapshot exports holder keys, challenge state and counters.
func (c *CwtConfirmation) Snapshot() ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	doc := snapshotDocument{
		Version:         1,
		TokenChallenges: make(map[string]string, len(c.tokenChallenge)),
		Sequence:        c.sequence,
		Allowed:         c.allowed,
		Denied:          c.denied,
	}

	keyIDs := make([]string, 0, len(c.keys))
	for keyID := range c.keys {
		keyIDs = append(keyIDs, keyID)
	}
	sort.Strings(keyIDs)
	for _, keyID := range keyIDs {
		record := c.keys[keyID]
		doc.Keys = append(doc.Keys, snapshotKey{
			KeyID:     record.key.KeyID,
			Subject:   record.key.Subject,
			PublicKey: record.key.PublicKey,
			Revoked:   record.revoked,
		})
	}

	values := make([]string, 0, len(c.challenges))
	for value := range c.challenges {
		values = append(values, value)
	}
	sort.Strings(values)
	for _, value := range values {
		challenge := c.challenges[value]
		doc.Challenges = append(doc.Challenges, snapshotChallenge{
			Value:     challenge.Value,
			Subject:   challenge.Subject,
			TokenID:   challenge.TokenID,
			IssuedAt:  challenge.IssuedAt,
			ExpiresAt: challenge.ExpiresAt,
			Used:      challenge.Used,
		})
	}
	for tokenID, value := range c.tokenChallenge {
		doc.TokenChallenges[tokenID] = value
	}

	data, err := json.Marshal(doc)
	if err != nil {
		return nil, ErrBadSnapshot
	}
	return data, nil
}

// Restore replaces the whole confirmation state from a snapshot.
func (c *CwtConfirmation) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var doc snapshotDocument
	if err := json.Unmarshal(data, &doc); err != nil {
		return ErrBadSnapshot
	}
	if doc.Version != 1 || doc.Allowed < 0 || doc.Denied < 0 {
		return ErrBadSnapshot
	}

	keys := make(map[string]holderKeyRecord, len(doc.Keys))
	for _, key := range doc.Keys {
		if strings.TrimSpace(key.KeyID) == "" || strings.TrimSpace(key.PublicKey) == "" {
			return ErrBadSnapshot
		}
		if _, exists := keys[key.KeyID]; exists {
			return ErrBadSnapshot
		}
		keys[key.KeyID] = holderKeyRecord{
			key: HolderKey{
				KeyID:     key.KeyID,
				Subject:   key.Subject,
				PublicKey: key.PublicKey,
			},
			revoked: key.Revoked,
		}
	}

	challenges := make(map[string]Challenge, len(doc.Challenges))
	for _, challenge := range doc.Challenges {
		if challenge.Value == "" || challenge.TokenID == "" {
			return ErrBadSnapshot
		}
		if _, exists := challenges[challenge.Value]; exists {
			return ErrBadSnapshot
		}
		challenges[challenge.Value] = Challenge{
			Value:     challenge.Value,
			Subject:   challenge.Subject,
			TokenID:   challenge.TokenID,
			IssuedAt:  challenge.IssuedAt,
			ExpiresAt: challenge.ExpiresAt,
			Used:      challenge.Used,
		}
	}

	tokenChallenges := make(map[string]string, len(doc.TokenChallenges))
	for tokenID, value := range doc.TokenChallenges {
		if _, exists := challenges[value]; !exists {
			return ErrBadSnapshot
		}
		tokenChallenges[tokenID] = value
	}

	c.mu.Lock()
	c.keys = keys
	c.challenges = challenges
	c.tokenChallenge = tokenChallenges
	c.sequence = doc.Sequence
	c.allowed = doc.Allowed
	c.denied = doc.Denied
	c.mu.Unlock()
	return nil
}

func validateToken(token CwtToken) error {
	if strings.TrimSpace(token.TokenID) == "" ||
		strings.TrimSpace(token.Subject) == "" ||
		token.IssuedAt.IsZero() {
		return ErrInvalidToken
	}
	return nil
}

func (c *CwtConfirmation) validateConfirmationsLocked(token CwtToken) error {
	if len(token.Confirmations) == 0 {
		return ErrConfirmationMissing
	}

	seen := make(map[string]struct{}, len(token.Confirmations))
	for _, claim := range token.Confirmations {
		if !c.modeAcceptedLocked(claim.Mode) {
			return ErrModeRejected
		}
		if strings.TrimSpace(claim.KeyID) == "" || strings.TrimSpace(claim.PublicKey) == "" {
			return ErrConfirmationInvalid
		}
		if _, exists := seen[claim.KeyID]; exists {
			return ErrDuplicateConfirmation
		}
		seen[claim.KeyID] = struct{}{}
	}
	return nil
}

func (c *CwtConfirmation) modeAcceptedLocked(mode ConfirmationMode) bool {
	if len(c.cfg.AcceptedModes) == 0 {
		return mode == ModeHolder
	}
	for _, accepted := range c.cfg.AcceptedModes {
		if mode == accepted {
			return true
		}
	}
	return false
}

func (c *CwtConfirmation) presentLocked(p Presentation) (VerifyResult, error) {
	token := p.Token
	signature := p.Signature
	result := VerifyResult{
		Subject: token.Subject,
		TokenID: token.TokenID,
		KeyID:   signature.KeyID,
	}

	if err := validateToken(token); err != nil {
		return result, err
	}
	if err := c.validateConfirmationsLocked(token); err != nil {
		return result, err
	}

	claim, ok := findClaim(token, signature.KeyID)
	if !ok {
		return result, ErrSignatureKeyMismatch
	}

	challenge, ok := c.challenges[signature.Challenge]
	if !ok {
		return result, ErrChallengeUnknown
	}
	if challenge.Used {
		return result, ErrChallengeUsed
	}
	now := c.currentTimeLocked()
	if !now.Before(challenge.ExpiresAt) {
		return result, ErrChallengeExpired
	}
	if challenge.TokenID != token.TokenID || challenge.Subject != token.Subject {
		return result, ErrChallengeMismatch
	}

	record, ok := c.keys[claim.KeyID]
	if !ok {
		return result, ErrKeyUnknown
	}
	if record.revoked {
		return result, ErrKeyRevoked
	}

	coveredChallenge := false
	coveredDigest := false
	for _, covered := range signature.Covered {
		switch covered {
		case CoverChallenge:
			coveredChallenge = true
		case CoverTokenDigest:
			coveredDigest = true
		}
	}
	if !coveredChallenge || !coveredDigest {
		return result, ErrSignatureCoverage
	}

	expectedDigest, err := c.Digest(token)
	if err != nil {
		return result, err
	}
	if signature.TokenDigest != expectedDigest {
		return result, ErrDigestMismatch
	}
	if strings.TrimSpace(signature.Value) == "" {
		return result, ErrSignatureInvalid
	}

	challenge.Used = true
	c.challenges[challenge.Value] = challenge

	result.Allowed = true
	result.Verified = true
	result.Reason = "ok"
	result.Subject = token.Subject
	result.TokenID = token.TokenID
	result.KeyID = claim.KeyID
	return result, nil
}

func findClaim(token CwtToken, keyID string) (ConfirmationClaim, bool) {
	for _, claim := range token.Confirmations {
		if claim.KeyID == keyID {
			return claim, true
		}
	}
	return ConfirmationClaim{}, false
}

func (c *CwtConfirmation) currentTimeLocked() time.Time {
	if c.now.IsZero() {
		return time.Now()
	}
	return c.now
}

func (c *CwtConfirmation) nextChallengeValueLocked() string {
	for {
		c.sequence++
		var raw [24]byte
		if _, err := rand.Read(raw[:]); err == nil {
			value := hex.EncodeToString(raw[:])
			if _, exists := c.challenges[value]; !exists {
				return value
			}
		}
		value := fmt.Sprintf("challenge-%d", c.sequence)
		if _, exists := c.challenges[value]; !exists {
			return value
		}
	}
}
