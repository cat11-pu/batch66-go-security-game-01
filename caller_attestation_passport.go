package task

import (
	"errors"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering trust material and while issuing,
// extending and verifying caller identity tokens.
var (
	ErrInvalidRequest  = errors.New("invalid request")
	ErrAnchorExists    = errors.New("trust anchor already registered")
	ErrIssuerExists    = errors.New("issuer already registered")
	ErrPartyExists     = errors.New("diversion party already registered")
	ErrIssuerNotFound  = errors.New("issuer not registered")
	ErrUntrusted       = errors.New("caller identity is not trustworthy")
	ErrLevelEscalation = errors.New("diversion may not raise the attestation level")
	ErrDiversionLimit  = errors.New("diversion chain limit reached")
	ErrBadSnapshot     = errors.New("malformed caller passport snapshot")
)

// CertPurposeCaller is the certificate purpose accepted for caller
// attestation chains.
const CertPurposeCaller = "caller-attestation"

// CallerConfig carries the clock tolerance and the chain limits.
type CallerConfig struct {
	ClockSkew      time.Duration
	MaxChainLength int
	MaxDiversions  int
}

// AttestationLevel is the strength claimed by the issuer. Diversion parties may
// keep or lower it but never raise it.
type AttestationLevel int

const (
	// LevelUnknown is not a usable level.
	LevelUnknown AttestationLevel = iota
	// LevelPartial is a partially attested caller identity.
	LevelPartial
	// LevelFull is a fully attested caller identity.
	LevelFull
)

// ChainCert is one certificate of a caller attestation chain.
type ChainCert struct {
	Subject   string
	Issuer    string
	Purpose   string
	NotBefore time.Time
	NotAfter  time.Time
}

// Diversion is one appended transit declaration.
type Diversion struct {
	Entity     string
	Level      AttestationLevel
	DeclaredAt time.Time
	Signature  []byte
}

// CallerToken is the signed caller identity token.
type CallerToken struct {
	TokenID     string
	Subject     string
	Caller      string
	Callee      string
	Level       AttestationLevel
	IssuedAt    time.Time
	ExpiresAt   time.Time
	ChainDigest []byte
	Diversions  []Diversion
	Signature   []byte
}

// IssueRequest carries the fields the issuer signs into one token.
type IssueRequest struct {
	Subject   string
	Caller    string
	Callee    string
	Level     AttestationLevel
	IssuedAt  time.Time
	ExpiresAt time.Time
}

// CallerVerdict is the result of a successful verification.
type CallerVerdict struct {
	Trusted    bool
	Subject    string
	Caller     string
	Callee     string
	Level      AttestationLevel
	Diversions int
}

// CallerStats reports registry and verification counters.
type CallerStats struct {
	Anchors  int
	Issuers  int
	Parties  int
	Scopes   int
	Issued   int
	Trusted  int
	Rejected int
}

// CallerAttestationPassport owns trust anchors, issuer keys, diversion party
// keys, number scopes and the tokens issued from them.
type CallerAttestationPassport struct {
	cfg CallerConfig
	now time.Time
	mu  sync.Mutex
}

// NewCallerAttestationPassport builds an empty passport registry.
func NewCallerAttestationPassport(cfg CallerConfig) *CallerAttestationPassport {
	return &CallerAttestationPassport{cfg: cfg}
}

// Config returns the limits the registry was built with.
func (p *CallerAttestationPassport) Config() CallerConfig {
	return p.cfg
}

// SetNow moves the module clock used for diversion declarations and expiry
// checks.
func (p *CallerAttestationPassport) SetNow(now time.Time) {
	p.now = now
}

// RegisterTrustAnchor registers one root certificate under an anchor
// identifier.
func (p *CallerAttestationPassport) RegisterTrustAnchor(anchorID string, cert ChainCert) error {
	return errNotImplemented
}

// RegisterIssuer registers the signing key of one certificate subject.
func (p *CallerAttestationPassport) RegisterIssuer(subject string, key []byte) error {
	return errNotImplemented
}

// RegisterDiversionParty registers one entity allowed to append transit
// declarations.
func (p *CallerAttestationPassport) RegisterDiversionParty(entity string, key []byte) error {
	return errNotImplemented
}

// RegisterNumberScope records the caller numbers one certificate subject may
// present.
func (p *CallerAttestationPassport) RegisterNumberScope(subject string, numbers []string) error {
	return errNotImplemented
}

// Issue validates the certificate chain and signs one caller identity token.
func (p *CallerAttestationPassport) Issue(req IssueRequest, chain []ChainCert) (CallerToken, error) {
	return CallerToken{}, errNotImplemented
}

// AppendDiversion appends one transit declaration and signs it with the party
// key. The attestation level may not be raised.
func (p *CallerAttestationPassport) AppendDiversion(token CallerToken, entity string, level AttestationLevel) (CallerToken, error) {
	return CallerToken{}, errNotImplemented
}

// Verify checks the chain, signature, number scope and diversion chain of one
// token.
func (p *CallerAttestationPassport) Verify(token CallerToken, chain []ChainCert) (CallerVerdict, error) {
	return CallerVerdict{}, errNotImplemented
}

// Stats reports registry, issue and verification counters.
func (p *CallerAttestationPassport) Stats() CallerStats {
	return CallerStats{}
}

// Snapshot exports trust material, number scopes and counters.
func (p *CallerAttestationPassport) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole registry state from a snapshot.
func (p *CallerAttestationPassport) Restore(data []byte) error {
	return errNotImplemented
}
