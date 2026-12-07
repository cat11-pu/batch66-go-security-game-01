package task

import (
	"errors"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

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

// CodeCertificateBinding binds every authorization code to the caller
// certificate thumbprint and token endpoint and re-verifies the chain when the
// code is redeemed.
type CodeCertificateBinding struct {
	cfg BindingConfig
	now time.Time
	mu  sync.Mutex
}

// NewCodeCertificateBinding builds an empty binding store with the given bound.
func NewCodeCertificateBinding(cfg BindingConfig) *CodeCertificateBinding {
	return &CodeCertificateBinding{cfg: cfg}
}

// Config returns the limits the store was built with.
func (b *CodeCertificateBinding) Config() BindingConfig {
	return b.cfg
}

// SetNow moves the module clock used for code timestamps.
func (b *CodeCertificateBinding) SetNow(now time.Time) {
	b.now = now
}

// TrustIssuer adds one issuer to the trusted set used at redemption time.
func (b *CodeCertificateBinding) TrustIssuer(issuer string) error {
	return errNotImplemented
}

// RevokeIssuer removes one issuer from the trusted set.
func (b *CodeCertificateBinding) RevokeIssuer(issuer string) error {
	return errNotImplemented
}

// RegisterRequest records the caller binding and issues one authorization code.
func (b *CodeCertificateBinding) RegisterRequest(req AuthorizationRequest) (AuthorizationCode, error) {
	return AuthorizationCode{}, errNotImplemented
}

// Redeem re-verifies the certificate chain and thumbprint and exchanges the
// code for a token.
func (b *CodeCertificateBinding) Redeem(code string, cert CertInfo, endpoint string) (TokenGrant, error) {
	return TokenGrant{}, errNotImplemented
}

// Lookup returns one pending code binding.
func (b *CodeCertificateBinding) Lookup(code string) (AuthorizationCode, bool) {
	return AuthorizationCode{}, false
}

// RevokeClient deletes every pending code of one client and reports how many
// records were removed.
func (b *CodeCertificateBinding) RevokeClient(clientID string) int {
	return 0
}

// Stats reports clients, pending codes, issuers and counters.
func (b *CodeCertificateBinding) Stats() BindingStats {
	return BindingStats{}
}

// Snapshot exports pending bindings, consumed marks, trusted issuers and
// counters.
func (b *CodeCertificateBinding) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole binding state from a snapshot.
func (b *CodeCertificateBinding) Restore(data []byte) error {
	return errNotImplemented
}
