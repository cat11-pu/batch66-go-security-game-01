package task

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"
)

// Errors reported while registering authorization requests, trusting issuers
// and redeeming authorization codes.
var (
	ErrInvalidBindingRequest = errors.New("invalid authorization request")
	ErrInvalidTrust          = errors.New("invalid trust registration")
	ErrCodeBudget            = errors.New("authorization code budget exhausted")
	ErrCodeUnknown           = errors.New("authorization code not found")
	ErrCodeConsumed          = errors.New("authorization code already consumed")
	ErrThumbprintMismatch    = errors.New("certificate thumbprint does not match the binding")
	ErrEndpointMismatch      = errors.New("token endpoint does not match the binding")
	ErrChainUntrusted        = errors.New("certificate chain is not trusted")
	ErrChainMalformed        = errors.New("certificate chain is malformed")
	ErrBadSnapshot           = errors.New("malformed binding snapshot")
)

// BindingConfig carries the per-client bound on pending authorization codes. A
// non-positive value means no bound.
type BindingConfig struct {
	MaxPendingPerClient int
}

// AuthorizationRequest is the caller registration that produces one code.
type AuthorizationRequest struct {
	ClientID              string
	CertificateThumbprint string
	Endpoint              string
	Scopes                []string
}

// AuthorizationCode is one code and the values it is bound to.
type AuthorizationCode struct {
	Code       string
	ClientID   string
	Thumbprint string
	Endpoint   string
	Scopes     []string
	IssuedAt   time.Time
}

// CertInfo is the certificate material presented at redemption time.
type CertInfo struct {
	Thumbprint string
	Issuer     string
	Chain      []string
}

// TokenGrant is the token issued after a code has been consumed.
type TokenGrant struct {
	AccessToken string
	ClientID    string
	Scopes      []string
	Endpoint    string
	IssuedAt    time.Time
}

// BindingStats reports the counters kept for codes, clients and issuers.
type BindingStats struct {
	Clients        int
	PendingCodes   int
	Issued         int
	Redeemed       int
	Revoked        int
	TrustedIssuers int
}

// bindingRecord is one pending authorization code together with the caller,
// certificate thumbprint and token endpoint it is bound to.
type bindingRecord struct {
	Code       string    `json:"code"`
	ClientID   string    `json:"client_id"`
	Thumbprint string    `json:"thumbprint"`
	Endpoint   string    `json:"endpoint"`
	Scopes     []string  `json:"scopes,omitempty"`
	IssuedAt   time.Time `json:"issued_at"`
}

// snapshotState is the serialized form of the whole binding store.
type snapshotState struct {
	Pending  []bindingRecord `json:"pending"`
	Consumed []string        `json:"consumed"`
	Issuers  []string        `json:"issuers"`
	Clients  []string        `json:"clients"`
	Issued   int             `json:"issued"`
	Redeemed int             `json:"redeemed"`
	Revoked  int             `json:"revoked"`
}

// CodeCertificateBinding binds every authorization code to the caller
// certificate thumbprint and token endpoint and re-verifies the chain when the
// code is redeemed.
type CodeCertificateBinding struct {
	cfg BindingConfig
	now time.Time
	mu  sync.Mutex

	pending  map[string]*bindingRecord
	consumed map[string]struct{}
	issuers  map[string]struct{}
	clients  map[string]struct{}

	issued   int
	redeemed int
	revoked  int
}

// NewCodeCertificateBinding builds an empty binding store with the given bound.
func NewCodeCertificateBinding(cfg BindingConfig) *CodeCertificateBinding {
	return &CodeCertificateBinding{
		cfg:      cfg,
		pending:  make(map[string]*bindingRecord),
		consumed: make(map[string]struct{}),
		issuers:  make(map[string]struct{}),
		clients:  make(map[string]struct{}),
	}
}

// Config returns the limits the store was built with.
func (b *CodeCertificateBinding) Config() BindingConfig {
	return b.cfg
}

// SetNow moves the module clock used for code and token timestamps.
func (b *CodeCertificateBinding) SetNow(now time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.now = now
}

// clock returns the fixed clock when one was set, otherwise the current time.
func (b *CodeCertificateBinding) clock() time.Time {
	if b.now.IsZero() {
		return time.Now().UTC()
	}
	return b.now
}

// TrustIssuer adds one issuer to the trusted set used at redemption time.
func (b *CodeCertificateBinding) TrustIssuer(issuer string) error {
	if strings.TrimSpace(issuer) == "" {
		return ErrInvalidTrust
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.issuers[issuer] = struct{}{}
	return nil
}

// RevokeIssuer removes one issuer from the trusted set.
func (b *CodeCertificateBinding) RevokeIssuer(issuer string) error {
	if strings.TrimSpace(issuer) == "" {
		return ErrInvalidTrust
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.issuers, issuer)
	return nil
}

// validThumbprint reports whether value is 64 lowercase or uppercase
// hexadecimal characters (a SHA-256 fingerprint).
func validThumbprint(value string) bool {
	if len(value) != 64 {
		return false
	}
	for _, r := range value {
		switch {
		case r >= '0' && r <= '9':
		case r >= 'a' && r <= 'f':
		case r >= 'A' && r <= 'F':
		default:
			return false
		}
	}
	return true
}

// pendingForClient counts the not-yet-redeemed codes held by one caller.
func (b *CodeCertificateBinding) pendingForClient(clientID string) int {
	count := 0
	for _, record := range b.pending {
		if record.ClientID == clientID {
			count++
		}
	}
	return count
}

// randomToken returns a fresh unpredictable hexadecimal identifier.
func randomToken(byteLen int) (string, error) {
	buf := make([]byte, byteLen)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

// RegisterRequest records the caller binding and issues one authorization code.
func (b *CodeCertificateBinding) RegisterRequest(req AuthorizationRequest) (AuthorizationCode, error) {
	if strings.TrimSpace(req.ClientID) == "" ||
		strings.TrimSpace(req.Endpoint) == "" ||
		!validThumbprint(req.CertificateThumbprint) {
		return AuthorizationCode{}, ErrInvalidBindingRequest
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	if b.cfg.MaxPendingPerClient > 0 && b.pendingForClient(req.ClientID) >= b.cfg.MaxPendingPerClient {
		return AuthorizationCode{}, ErrCodeBudget
	}

	code, err := randomToken(32)
	if err != nil {
		return AuthorizationCode{}, err
	}
	for {
		if _, taken := b.pending[code]; !taken {
			if _, used := b.consumed[code]; !used {
				break
			}
		}
		code, err = randomToken(32)
		if err != nil {
			return AuthorizationCode{}, err
		}
	}

	scopes := append([]string(nil), req.Scopes...)
	record := &bindingRecord{
		Code:       code,
		ClientID:   req.ClientID,
		Thumbprint: req.CertificateThumbprint,
		Endpoint:   req.Endpoint,
		Scopes:     scopes,
		IssuedAt:   b.clock(),
	}
	b.pending[code] = record
	b.issued++
	b.clients[req.ClientID] = struct{}{}

	return AuthorizationCode{
		Code:       record.Code,
		ClientID:   record.ClientID,
		Thumbprint: record.Thumbprint,
		Endpoint:   record.Endpoint,
		Scopes:     append([]string(nil), record.Scopes...),
		IssuedAt:   record.IssuedAt,
	}, nil
}

// chainWellFormed re-checks the certificate chain presented at redemption:
// the chain must be non-empty, start at the certificate issuer and contain no
// blank segments.
func chainWellFormed(cert CertInfo) bool {
	if len(cert.Chain) == 0 || cert.Issuer == "" {
		return false
	}
	if cert.Chain[0] != cert.Issuer {
		return false
	}
	for _, segment := range cert.Chain {
		if segment == "" {
			return false
		}
	}
	return true
}

// Redeem re-verifies the certificate chain and thumbprint and exchanges the
// code for a token. Every check runs under the store lock so a code can only be
// consumed once and consumption plus binding deletion happen atomically.
func (b *CodeCertificateBinding) Redeem(code string, cert CertInfo, endpoint string) (TokenGrant, error) {
	if strings.TrimSpace(code) == "" {
		return TokenGrant{}, ErrCodeUnknown
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	record, pending := b.pending[code]
	if !pending {
		if _, consumed := b.consumed[code]; consumed {
			return TokenGrant{}, ErrCodeConsumed
		}
		return TokenGrant{}, ErrCodeUnknown
	}

	if endpoint != record.Endpoint {
		return TokenGrant{}, ErrEndpointMismatch
	}
	if !chainWellFormed(cert) {
		return TokenGrant{}, ErrChainMalformed
	}
	if _, trusted := b.issuers[cert.Issuer]; !trusted {
		return TokenGrant{}, ErrChainUntrusted
	}
	if cert.Thumbprint != record.Thumbprint {
		return TokenGrant{}, ErrThumbprintMismatch
	}

	token, err := randomToken(32)
	if err != nil {
		return TokenGrant{}, err
	}

	delete(b.pending, code)
	b.consumed[code] = struct{}{}
	b.redeemed++

	return TokenGrant{
		AccessToken: token,
		ClientID:    record.ClientID,
		Scopes:      append([]string(nil), record.Scopes...),
		Endpoint:    record.Endpoint,
		IssuedAt:    b.clock(),
	}, nil
}

// Lookup returns one pending code binding. Unknown and already consumed codes
// report false.
func (b *CodeCertificateBinding) Lookup(code string) (AuthorizationCode, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	record, ok := b.pending[code]
	if !ok {
		return AuthorizationCode{}, false
	}
	return AuthorizationCode{
		Code:       record.Code,
		ClientID:   record.ClientID,
		Thumbprint: record.Thumbprint,
		Endpoint:   record.Endpoint,
		Scopes:     append([]string(nil), record.Scopes...),
		IssuedAt:   record.IssuedAt,
	}, true
}

// RevokeClient deletes every pending code of one client and reports how many
// records were removed. Other callers are untouched.
func (b *CodeCertificateBinding) RevokeClient(clientID string) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	removed := 0
	for code, record := range b.pending {
		if record.ClientID == clientID {
			delete(b.pending, code)
			removed++
		}
	}
	b.revoked += removed
	return removed
}

// Stats reports clients, pending codes, issuers and counters.
func (b *CodeCertificateBinding) Stats() BindingStats {
	b.mu.Lock()
	defer b.mu.Unlock()
	return BindingStats{
		Clients:        len(b.clients),
		PendingCodes:   len(b.pending),
		Issued:         b.issued,
		Redeemed:       b.redeemed,
		Revoked:        b.revoked,
		TrustedIssuers: len(b.issuers),
	}
}

// Snapshot exports pending bindings, consumed marks, trusted issuers and
// counters.
func (b *CodeCertificateBinding) Snapshot() ([]byte, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	state := snapshotState{
		Pending:  make([]bindingRecord, 0, len(b.pending)),
		Consumed: make([]string, 0, len(b.consumed)),
		Issuers:  make([]string, 0, len(b.issuers)),
		Clients:  make([]string, 0, len(b.clients)),
		Issued:   b.issued,
		Redeemed: b.redeemed,
		Revoked:  b.revoked,
	}
	for _, record := range b.pending {
		state.Pending = append(state.Pending, bindingRecord{
			Code:       record.Code,
			ClientID:   record.ClientID,
			Thumbprint: record.Thumbprint,
			Endpoint:   record.Endpoint,
			Scopes:     append([]string(nil), record.Scopes...),
			IssuedAt:   record.IssuedAt,
		})
	}
	for code := range b.consumed {
		state.Consumed = append(state.Consumed, code)
	}
	for issuer := range b.issuers {
		state.Issuers = append(state.Issuers, issuer)
	}
	for client := range b.clients {
		state.Clients = append(state.Clients, client)
	}

	data, err := json.Marshal(&state)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the whole binding state from a snapshot. A malformed
// snapshot leaves the current state untouched.
func (b *CodeCertificateBinding) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}
	var state snapshotState
	if err := json.Unmarshal(data, &state); err != nil {
		return ErrBadSnapshot
	}

	pending := make(map[string]*bindingRecord, len(state.Pending))
	for i := range state.Pending {
		record := state.Pending[i]
		pending[record.Code] = &bindingRecord{
			Code:       record.Code,
			ClientID:   record.ClientID,
			Thumbprint: record.Thumbprint,
			Endpoint:   record.Endpoint,
			Scopes:     append([]string(nil), record.Scopes...),
			IssuedAt:   record.IssuedAt,
		}
	}
	consumed := make(map[string]struct{}, len(state.Consumed))
	for _, code := range state.Consumed {
		consumed[code] = struct{}{}
	}
	issuers := make(map[string]struct{}, len(state.Issuers))
	for _, issuer := range state.Issuers {
		issuers[issuer] = struct{}{}
	}
	clients := make(map[string]struct{}, len(state.Clients))
	for _, client := range state.Clients {
		clients[client] = struct{}{}
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	b.pending = pending
	b.consumed = consumed
	b.issuers = issuers
	b.clients = clients
	b.issued = state.Issued
	b.redeemed = state.Redeemed
	b.revoked = state.Revoked
	return nil
}
