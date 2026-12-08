package task

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"
)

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

const (
	snapshotPrefix  = "gsb-batch66-go-safety-auth-04/caller-passport-snapshot/v1\n"
	snapshotMagic   = "gsb/batch66-go-safety-auth-04/caller-passport"
	snapshotVersion = 1
)

// snapshotEnvelope is the versioned JSON document carried after the snapshot
// prefix. Trust anchors, issuer keys, diversion party keys, number scopes,
// the injected clock, limits and counters are all round-tripped.
type snapshotEnvelope struct {
	Magic    string               `json:"magic"`
	Version  int                  `json:"version"`
	Config   CallerConfig         `json:"config"`
	Now      time.Time            `json:"now"`
	Anchors  map[string]ChainCert `json:"anchors"`
	Issuers  map[string][]byte    `json:"issuers"`
	Parties  map[string][]byte    `json:"parties"`
	Scopes   map[string][]string  `json:"scopes"`
	Issued   int                  `json:"issued"`
	Trusted  int                  `json:"trusted"`
	Rejected int                  `json:"rejected"`
}

// CallerAttestationPassport owns trust anchors, issuer keys, diversion party
// keys, number scopes and the tokens issued from them.
type CallerAttestationPassport struct {
	cfg      CallerConfig
	now      time.Time
	mu       sync.Mutex
	anchors  map[string]ChainCert
	issuers  map[string][]byte
	parties  map[string][]byte
	scopes   map[string][]string
	issued   int
	trusted  int
	rejected int
}

// NewCallerAttestationPassport builds an empty passport registry.
func NewCallerAttestationPassport(cfg CallerConfig) *CallerAttestationPassport {
	return &CallerAttestationPassport{
		cfg:     cfg,
		anchors: make(map[string]ChainCert),
		issuers: make(map[string][]byte),
		parties: make(map[string][]byte),
		scopes:  make(map[string][]string),
	}
}

// Config returns the limits the registry was built with.
func (p *CallerAttestationPassport) Config() CallerConfig {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.cfg
}

// SetNow moves the module clock used for diversion declarations and expiry
// checks.
func (p *CallerAttestationPassport) SetNow(now time.Time) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.now = now
}

// RegisterTrustAnchor registers one root certificate under an anchor
// identifier.
func (p *CallerAttestationPassport) RegisterTrustAnchor(anchorID string, cert ChainCert) error {
	if strings.TrimSpace(anchorID) == "" || strings.TrimSpace(cert.Subject) == "" {
		return ErrInvalidRequest
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if _, exists := p.anchors[anchorID]; exists {
		return ErrAnchorExists
	}
	p.anchors[anchorID] = cert
	return nil
}

// RegisterIssuer registers the signing key of one certificate subject.
func (p *CallerAttestationPassport) RegisterIssuer(subject string, key []byte) error {
	if strings.TrimSpace(subject) == "" || len(key) == 0 {
		return ErrInvalidRequest
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if _, exists := p.issuers[subject]; exists {
		return ErrIssuerExists
	}
	p.issuers[subject] = append([]byte(nil), key...)
	return nil
}

// RegisterDiversionParty registers one entity allowed to append transit
// declarations.
func (p *CallerAttestationPassport) RegisterDiversionParty(entity string, key []byte) error {
	if strings.TrimSpace(entity) == "" || len(key) == 0 {
		return ErrInvalidRequest
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if _, exists := p.parties[entity]; exists {
		return ErrPartyExists
	}
	p.parties[entity] = append([]byte(nil), key...)
	return nil
}

// RegisterNumberScope records the caller numbers one certificate subject may
// present. A later registration for the same subject replaces the previous
// list.
func (p *CallerAttestationPassport) RegisterNumberScope(subject string, numbers []string) error {
	if strings.TrimSpace(subject) == "" || len(numbers) == 0 {
		return ErrInvalidRequest
	}
	copied := make([]string, len(numbers))
	copy(copied, numbers)
	p.mu.Lock()
	defer p.mu.Unlock()
	p.scopes[subject] = copied
	return nil
}

// Issue validates the certificate chain and signs one caller identity token.
func (p *CallerAttestationPassport) Issue(req IssueRequest, chain []ChainCert) (CallerToken, error) {
	if strings.TrimSpace(req.Subject) == "" ||
		strings.TrimSpace(req.Caller) == "" ||
		strings.TrimSpace(req.Callee) == "" {
		return CallerToken{}, ErrInvalidRequest
	}
	if req.Level != LevelPartial && req.Level != LevelFull {
		return CallerToken{}, ErrInvalidRequest
	}
	if !req.ExpiresAt.After(req.IssuedAt) {
		return CallerToken{}, ErrInvalidRequest
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	issuerKey, ok := p.issuers[req.Subject]
	if !ok {
		return CallerToken{}, ErrIssuerNotFound
	}
	if err := p.validateChainLocked(chain, req.Subject, p.now); err != nil {
		return CallerToken{}, ErrUntrusted
	}

	token := CallerToken{
		TokenID:     newTokenID(),
		Subject:     req.Subject,
		Caller:      req.Caller,
		Callee:      req.Callee,
		Level:       req.Level,
		IssuedAt:    req.IssuedAt,
		ExpiresAt:   req.ExpiresAt,
		ChainDigest: chainDigest(chain),
	}
	token.Signature = hmacSHA256(issuerKey, coreSigningMessage(&token))

	p.issued++
	return token, nil
}

// AppendDiversion appends one transit declaration and signs it with the party
// key. The attestation level may be kept or lowered but never raised.
func (p *CallerAttestationPassport) AppendDiversion(token CallerToken, entity string, level AttestationLevel) (CallerToken, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if err := p.verifySignaturesLocked(token); err != nil {
		return CallerToken{}, ErrUntrusted
	}
	partyKey, ok := p.parties[entity]
	if !ok {
		return CallerToken{}, ErrUntrusted
	}
	if (level != LevelPartial && level != LevelFull) || level > token.Level {
		return CallerToken{}, ErrLevelEscalation
	}
	if p.cfg.MaxDiversions > 0 && len(token.Diversions) >= p.cfg.MaxDiversions {
		return CallerToken{}, ErrDiversionLimit
	}

	declaration := Diversion{
		Entity:     entity,
		Level:      level,
		DeclaredAt: p.now,
	}
	previousSignature := token.Signature
	if count := len(token.Diversions); count > 0 {
		previousSignature = token.Diversions[count-1].Signature
	}
	declaration.Signature = hmacSHA256(
		partyKey,
		diversionSigningMessage(token.Signature, len(token.Diversions), declaration, previousSignature),
	)

	extended := token
	extended.Diversions = make([]Diversion, 0, len(token.Diversions)+1)
	extended.Diversions = append(extended.Diversions, token.Diversions...)
	extended.Diversions = append(extended.Diversions, declaration)
	return extended, nil
}

// Verify checks the chain, signature, number scope and diversion chain of one
// token. Every check is recomputed on every call; no cross-callee conclusion
// is cached.
func (p *CallerAttestationPassport) Verify(token CallerToken, chain []ChainCert) (CallerVerdict, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if err := p.verifyLocked(token, chain); err != nil {
		p.rejected++
		return CallerVerdict{}, ErrUntrusted
	}
	p.trusted++
	return CallerVerdict{
		Trusted:    true,
		Subject:    token.Subject,
		Caller:     token.Caller,
		Callee:     token.Callee,
		Level:      token.Level,
		Diversions: len(token.Diversions),
	}, nil
}

// Stats reports registry, issue and verification counters.
func (p *CallerAttestationPassport) Stats() CallerStats {
	p.mu.Lock()
	defer p.mu.Unlock()
	return CallerStats{
		Anchors:  len(p.anchors),
		Issuers:  len(p.issuers),
		Parties:  len(p.parties),
		Scopes:   len(p.scopes),
		Issued:   p.issued,
		Trusted:  p.trusted,
		Rejected: p.rejected,
	}
}

// Snapshot exports trust material, number scopes, the clock, limits and
// counters as an opaque versioned byte payload.
func (p *CallerAttestationPassport) Snapshot() ([]byte, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	envelope := snapshotEnvelope{
		Magic:    snapshotMagic,
		Version:  snapshotVersion,
		Config:   p.cfg,
		Now:      p.now,
		Anchors:  make(map[string]ChainCert, len(p.anchors)),
		Issuers:  make(map[string][]byte, len(p.issuers)),
		Parties:  make(map[string][]byte, len(p.parties)),
		Scopes:   make(map[string][]string, len(p.scopes)),
		Issued:   p.issued,
		Trusted:  p.trusted,
		Rejected: p.rejected,
	}
	for anchorID, cert := range p.anchors {
		envelope.Anchors[anchorID] = cert
	}
	for subject, key := range p.issuers {
		envelope.Issuers[subject] = append([]byte(nil), key...)
	}
	for entity, key := range p.parties {
		envelope.Parties[entity] = append([]byte(nil), key...)
	}
	for subject, numbers := range p.scopes {
		envelope.Scopes[subject] = append([]string(nil), numbers...)
	}
	payload, err := json.Marshal(envelope)
	if err != nil {
		return nil, err
	}
	return append([]byte(snapshotPrefix), payload...), nil
}

// Restore replaces the whole registry state from a snapshot. An empty or
// unrecognized payload returns ErrBadSnapshot and leaves the current
// registry unchanged.
func (p *CallerAttestationPassport) Restore(data []byte) error {
	if len(data) == 0 || !bytes.HasPrefix(data, []byte(snapshotPrefix)) {
		return ErrBadSnapshot
	}
	var envelope snapshotEnvelope
	if err := json.Unmarshal(data[len(snapshotPrefix):], &envelope); err != nil {
		return ErrBadSnapshot
	}
	if envelope.Magic != snapshotMagic || envelope.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	if err := validateSnapshotEnvelope(envelope); err != nil {
		return ErrBadSnapshot
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	p.cfg = envelope.Config
	p.now = envelope.Now
	p.anchors = envelope.Anchors
	p.issuers = envelope.Issuers
	p.parties = envelope.Parties
	p.scopes = envelope.Scopes
	p.issued = envelope.Issued
	p.trusted = envelope.Trusted
	p.rejected = envelope.Rejected
	return nil
}

// verifyLocked runs the complete trust decision for one presented token and
// chain. The caller must hold p.mu.
func (p *CallerAttestationPassport) verifyLocked(token CallerToken, chain []ChainCert) error {
	if err := p.verifySignaturesLocked(token); err != nil {
		return err
	}
	if err := p.validateChainLocked(chain, token.Subject, p.now); err != nil {
		return err
	}
	if !hmac.Equal(chainDigest(chain), token.ChainDigest) {
		return errors.New("chain digest does not match the signed record")
	}
	if !p.now.Before(token.ExpiresAt) {
		return errors.New("token has expired")
	}
	if token.IssuedAt.After(p.now.Add(p.cfg.ClockSkew)) {
		return errors.New("token was issued too far in the future")
	}
	numbers, ok := p.scopes[token.Subject]
	if !ok {
		return errors.New("no number scope registered for the token subject")
	}
	for _, number := range numbers {
		if number == token.Caller {
			return nil
		}
	}
	return errors.New("caller number is outside the registered scope")
}

// verifySignaturesLocked checks the issuer signature over every signed core
// claim and each diversion declaration in append order, with each declaration
// chained to the previous signature. The caller must hold p.mu.
func (p *CallerAttestationPassport) verifySignaturesLocked(token CallerToken) error {
	issuerKey, ok := p.issuers[token.Subject]
	if !ok {
		return errors.New("issuer is not registered")
	}
	if !hmac.Equal(hmacSHA256(issuerKey, coreSigningMessage(&token)), token.Signature) {
		return errors.New("issuer signature mismatch")
	}
	if token.Level != LevelPartial && token.Level != LevelFull {
		return errors.New("token carries an unknown attestation level")
	}
	if p.cfg.MaxDiversions > 0 && len(token.Diversions) > p.cfg.MaxDiversions {
		return errors.New("diversion chain exceeds the configured limit")
	}
	previousSignature := token.Signature
	for index, declaration := range token.Diversions {
		partyKey, ok := p.parties[declaration.Entity]
		if !ok {
			return errors.New("diversion party is not registered")
		}
		if (declaration.Level != LevelPartial && declaration.Level != LevelFull) ||
			declaration.Level > token.Level {
			return errors.New("diversion level is unknown or raises the attestation")
		}
		expected := hmacSHA256(
			partyKey,
			diversionSigningMessage(token.Signature, index, declaration, previousSignature),
		)
		if !hmac.Equal(expected, declaration.Signature) {
			return errors.New("diversion signature mismatch")
		}
		previousSignature = declaration.Signature
	}
	return nil
}

// validateChainLocked checks purpose, the validity window at the supplied
// clock, adjacent issuer links, the leaf subject and termination at a
// registered trust root matched by its full certificate value. Matching the
// whole certificate means a same-name self-signed replacement root is never
// accepted as the registered anchor. The caller must hold p.mu.
func (p *CallerAttestationPassport) validateChainLocked(chain []ChainCert, leafSubject string, now time.Time) error {
	if len(chain) == 0 {
		return errors.New("certificate chain is empty")
	}
	if p.cfg.MaxChainLength > 0 && len(chain) > p.cfg.MaxChainLength {
		return errors.New("certificate chain exceeds MaxChainLength")
	}
	for index, cert := range chain {
		if cert.Purpose != CertPurposeCaller {
			return errors.New("certificate purpose is not caller-attestation")
		}
		if now.Before(cert.NotBefore) || !now.Before(cert.NotAfter) {
			return errors.New("certificate is outside its validity window")
		}
		if index+1 < len(chain) && cert.Issuer != chain[index+1].Subject {
			return errors.New("certificate chain link does not connect")
		}
	}
	if chain[0].Subject != leafSubject {
		return errors.New("leaf certificate subject does not match the token subject")
	}
	root := chain[len(chain)-1]
	for _, anchor := range p.anchors {
		if chainCertEqual(root, anchor) {
			return nil
		}
	}
	return errors.New("chain does not terminate at a registered trust anchor")
}

func validateSnapshotEnvelope(envelope snapshotEnvelope) error {
	for anchorID, cert := range envelope.Anchors {
		if strings.TrimSpace(anchorID) == "" || strings.TrimSpace(cert.Subject) == "" {
			return errors.New("invalid anchor in snapshot")
		}
	}
	for subject, key := range envelope.Issuers {
		if strings.TrimSpace(subject) == "" || len(key) == 0 {
			return errors.New("invalid issuer in snapshot")
		}
	}
	for entity, key := range envelope.Parties {
		if strings.TrimSpace(entity) == "" || len(key) == 0 {
			return errors.New("invalid diversion party in snapshot")
		}
	}
	for subject, numbers := range envelope.Scopes {
		if strings.TrimSpace(subject) == "" || len(numbers) == 0 {
			return errors.New("invalid number scope in snapshot")
		}
	}
	return nil
}

func chainCertEqual(left, right ChainCert) bool {
	return left.Subject == right.Subject &&
		left.Issuer == right.Issuer &&
		left.Purpose == right.Purpose &&
		left.NotBefore.Equal(right.NotBefore) &&
		left.NotAfter.Equal(right.NotAfter)
}

func chainDigest(chain []ChainCert) []byte {
	sum := sha256.Sum256(chainCanonicalMessage(chain))
	return sum[:]
}

func chainCanonicalMessage(chain []ChainCert) []byte {
	var buffer bytes.Buffer
	writeLengthPrefixedString(&buffer, "caller-attestation/chain/v1")
	writeInt64(&buffer, int64(len(chain)))
	for _, cert := range chain {
		writeLengthPrefixedString(&buffer, cert.Subject)
		writeLengthPrefixedString(&buffer, cert.Issuer)
		writeLengthPrefixedString(&buffer, cert.Purpose)
		writeInt64(&buffer, cert.NotBefore.UTC().UnixNano())
		writeInt64(&buffer, cert.NotAfter.UTC().UnixNano())
	}
	return buffer.Bytes()
}

func coreSigningMessage(token *CallerToken) []byte {
	var buffer bytes.Buffer
	writeLengthPrefixedString(&buffer, "caller-attestation/core/v1")
	writeLengthPrefixedString(&buffer, token.Subject)
	writeLengthPrefixedString(&buffer, token.Caller)
	writeLengthPrefixedString(&buffer, token.Callee)
	writeInt64(&buffer, int64(token.Level))
	writeInt64(&buffer, token.IssuedAt.UTC().UnixNano())
	writeInt64(&buffer, token.ExpiresAt.UTC().UnixNano())
	writeLengthPrefixedBytes(&buffer, token.ChainDigest)
	return buffer.Bytes()
}

func diversionSigningMessage(coreSignature []byte, index int, declaration Diversion, previousSignature []byte) []byte {
	var buffer bytes.Buffer
	writeLengthPrefixedString(&buffer, "caller-attestation/diversion/v1")
	writeLengthPrefixedBytes(&buffer, coreSignature)
	writeInt64(&buffer, int64(index))
	writeLengthPrefixedString(&buffer, declaration.Entity)
	writeInt64(&buffer, int64(declaration.Level))
	writeInt64(&buffer, declaration.DeclaredAt.UTC().UnixNano())
	writeLengthPrefixedBytes(&buffer, previousSignature)
	return buffer.Bytes()
}

func hmacSHA256(key, message []byte) []byte {
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write(message)
	return mac.Sum(nil)
}

func newTokenID() string {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		var fallback [16]byte
		binary.BigEndian.PutUint64(fallback[:8], uint64(time.Now().UnixNano()))
		binary.BigEndian.PutUint64(fallback[8:], ^uint64(0))
		return hex.EncodeToString(fallback[:])
	}
	return hex.EncodeToString(raw[:])
}

func writeInt64(buffer *bytes.Buffer, value int64) {
	var encoded [8]byte
	binary.BigEndian.PutUint64(encoded[:], uint64(value))
	buffer.Write(encoded[:])
}

func writeLengthPrefixedString(buffer *bytes.Buffer, value string) {
	writeInt64(buffer, int64(len(value)))
	buffer.WriteString(value)
}

func writeLengthPrefixedBytes(buffer *bytes.Buffer, value []byte) {
	writeInt64(buffer, int64(len(value)))
	buffer.Write(value)
}
