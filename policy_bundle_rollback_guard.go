package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering trust roots, rotating trust generations
// and loading policy bundles.
var (
	ErrInvalidTrustRoot     = errors.New("invalid trust root")
	ErrTrustRootConflict    = errors.New("trust root generation conflict")
	ErrLimitExceeded        = errors.New("policy guard limit exceeded")
	ErrBadBundle            = errors.New("malformed policy bundle")
	ErrDigestMismatch       = errors.New("policy bundle digest mismatch")
	ErrUntrustedSigner      = errors.New("policy bundle signer is not trusted")
	ErrBadSignature         = errors.New("policy bundle signature mismatch")
	ErrRollback             = errors.New("policy bundle version below the watermark")
	ErrVersionConflict      = errors.New("policy bundle version already accepted with another digest")
	ErrGenerationRegression = errors.New("trust generation would move backwards")
	ErrBadSnapshot          = errors.New("malformed policy guard snapshot")
)

// GuardConfig carries the hard bounds. A non-positive bound means no bound.
type GuardConfig struct {
	MaxTrustRoots      int
	OverlapGenerations int
	MaxBundleSize      int
}

// TrustRoot is one registered signing key of one trust generation.
type TrustRoot struct {
	KeyID      string
	Generation int
}

// PolicyBundle is one candidate policy package.
type PolicyBundle struct {
	Version       int
	Content       string
	Digest        string
	SignerKey     string
	Signature     string
	DeclaredRoots []string
}

// PolicyView is the policy currently in force.
type PolicyView struct {
	Version int
	Digest  string
	Content string
}

// LoadResult reports the outcome of one bundle load.
type LoadResult struct {
	Accepted bool
	Version  int
	Digest   string
	Signer   string
}

// GuardStats reports counters kept by the guard.
type GuardStats struct {
	Accepted  int
	Rejected  int
	Rollbacks int
	Conflicts int
}

// PolicyBundleRollbackGuard owns the trust root set, the trust generation and
// the watermark of accepted policy versions.
type PolicyBundleRollbackGuard struct {
	cfg        GuardConfig
	mu         sync.Mutex
	roots      map[string]int
	generation int
	watermark  int
	current    PolicyView
	hasCurrent bool
	stats      GuardStats
}

// NewPolicyBundleRollbackGuard builds an empty guard with the given bounds.
func NewPolicyBundleRollbackGuard(cfg GuardConfig) *PolicyBundleRollbackGuard {
	return &PolicyBundleRollbackGuard{cfg: cfg}
}

// Config returns the bounds the guard was built with.
func (g *PolicyBundleRollbackGuard) Config() GuardConfig {
	return g.cfg
}

// RegisterTrustRoot adds one signing key of one trust generation.
func (g *PolicyBundleRollbackGuard) RegisterTrustRoot(keyID string, generation int) error {
	return errNotImplemented
}

// RotateTrustRoots moves the current trust generation forward.
func (g *PolicyBundleRollbackGuard) RotateTrustRoots(generation int) error {
	return errNotImplemented
}

// TrustedKeys returns the registered trust roots in key identifier order.
func (g *PolicyBundleRollbackGuard) TrustedKeys() []TrustRoot {
	return nil
}

// Load validates a policy bundle and applies it when it is newer and properly
// signed.
func (g *PolicyBundleRollbackGuard) Load(bundle PolicyBundle) (LoadResult, error) {
	return LoadResult{}, errNotImplemented
}

// Current returns the policy currently in force.
func (g *PolicyBundleRollbackGuard) Current() (PolicyView, bool) {
	return PolicyView{}, false
}

// Watermark returns the highest accepted policy version.
func (g *PolicyBundleRollbackGuard) Watermark() int {
	return 0
}

// Stats reports accept, reject, rollback and conflict counters.
func (g *PolicyBundleRollbackGuard) Stats() GuardStats {
	return GuardStats{}
}

// Snapshot exports trust roots, the trust generation, the watermark, the
// current policy and counters.
func (g *PolicyBundleRollbackGuard) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the guard state from a snapshot.
func (g *PolicyBundleRollbackGuard) Restore(data []byte) error {
	return errNotImplemented
}
