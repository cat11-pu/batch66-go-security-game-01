package task

import (
	"errors"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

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

// CwtConfirmation parses confirmation claims, issues challenges and verifies
// holder signatures over the challenge and the complete token digest.
type CwtConfirmation struct {
	cfg ConfirmationConfig
	now time.Time
	mu  sync.Mutex
}

// NewCwtConfirmation builds an empty confirmation service.
func NewCwtConfirmation(cfg ConfirmationConfig) *CwtConfirmation {
	return &CwtConfirmation{cfg: cfg}
}

// Config returns the challenge window and modes the service was built with.
func (c *CwtConfirmation) Config() ConfirmationConfig {
	return c.cfg
}

// SetNow moves the module clock used for challenge timestamps.
func (c *CwtConfirmation) SetNow(now time.Time) {
	c.now = now
}

// RegisterHolderKey adds one holder key to the registry.
func (c *CwtConfirmation) RegisterHolderKey(key HolderKey) error {
	return errNotImplemented
}

// RevokeHolderKey retires one holder key.
func (c *CwtConfirmation) RevokeHolderKey(keyID string) error {
	return errNotImplemented
}

// Digest returns the canonical digest of the complete token.
func (c *CwtConfirmation) Digest(token CwtToken) (string, error) {
	return "", errNotImplemented
}

// IssueChallenge resolves the confirmation claim and issues one challenge for
// the token.
func (c *CwtConfirmation) IssueChallenge(token CwtToken) (Challenge, error) {
	return Challenge{}, errNotImplemented
}

// Present verifies the confirmation claim, the holder signature and consumes
// the challenge.
func (c *CwtConfirmation) Present(p Presentation) (VerifyResult, error) {
	return VerifyResult{}, errNotImplemented
}

// PendingChallenge returns the outstanding challenge of one token.
func (c *CwtConfirmation) PendingChallenge(tokenID string) (Challenge, bool) {
	return Challenge{}, false
}

// Stats reports keys, challenges and verification counters.
func (c *CwtConfirmation) Stats() ConfirmationStats {
	return ConfirmationStats{}
}

// Snapshot exports holder keys, challenge state and counters.
func (c *CwtConfirmation) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole confirmation state from a snapshot.
func (c *CwtConfirmation) Restore(data []byte) error {
	return errNotImplemented
}
