package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported by the key version arbiter while versions are registered,
// activated, used for wrapping and admitted to decryption.
var (
	ErrInvalidVersion     = errors.New("invalid key version request")
	ErrVersionOrder       = errors.New("key version order violated")
	ErrVersionUnknown     = errors.New("key version unknown")
	ErrVersionLimit       = errors.New("retained key version bound reached")
	ErrLimitExceeded      = errors.New("key arbiter limit exceeded")
	ErrNoCurrentVersion   = errors.New("no current key version")
	ErrKeyNotUsable       = errors.New("key version is not usable")
	ErrSealed             = errors.New("key version is sealed")
	ErrVersionBelowWindow = errors.New("key version below the decryption window")
	ErrWindowRegression   = errors.New("decryption window would move backwards")
	ErrInvalidWindow      = errors.New("invalid decryption window bound")
	ErrSealCurrent        = errors.New("current key version cannot be sealed")
	ErrCiphertextMismatch = errors.New("ciphertext header does not match its body")
	ErrBadSnapshot        = errors.New("malformed key arbiter snapshot")
)

// KeyState is the life state of one key version.
type KeyState int

const (
	KeyPending KeyState = iota
	KeyCurrent
	KeyDecryptOnly
	KeySealed
)

// ArbiterConfig carries the hard bounds. A non-positive bound means no bound.
type ArbiterConfig struct {
	MaxVersions             int
	MaxVersionPerGeneration int
	MaxGenerations          int
}

// VersionRef identifies one key version inside one generation.
type VersionRef struct {
	Version    int
	Generation int
}

// KeyStatus is the life state of one registered version.
type KeyStatus struct {
	Ref   VersionRef
	State KeyState
}

// Ciphertext is one wrapped value. The body carries the same version and
// generation as the header.
type Ciphertext struct {
	Version    int
	Generation int
	Body       string
}

// DecryptResult is one unwrapped value together with the version that handled
// it.
type DecryptResult struct {
	Plaintext  string
	Version    int
	Generation int
}

// ArbiterStats reports counters kept by the arbiter.
type ArbiterStats struct {
	Encrypted int
	Decrypted int
	Rejected  int
}

// KeyVersionWindowArbiter owns the key version table, the current version and
// the monotonic decryption window lower bound.
type KeyVersionWindowArbiter struct {
	cfg        ArbiterConfig
	mu         sync.Mutex
	stats      ArbiterStats
	versions   map[VersionRef]string
	states     map[VersionRef]KeyState
	current    VersionRef
	hasCurrent bool
	lowerBound int
}

// NewKeyVersionWindowArbiter builds an empty arbiter with the given bounds.
func NewKeyVersionWindowArbiter(cfg ArbiterConfig) *KeyVersionWindowArbiter {
	return &KeyVersionWindowArbiter{cfg: cfg}
}

// Config returns the bounds the arbiter was built with.
func (a *KeyVersionWindowArbiter) Config() ArbiterConfig {
	return a.cfg
}

// AddVersion registers the next key version with its material.
func (a *KeyVersionWindowArbiter) AddVersion(version, generation int, material string) error {
	return errNotImplemented
}

// Activate makes one registered version the current one.
func (a *KeyVersionWindowArbiter) Activate(ref VersionRef) error {
	return errNotImplemented
}

// Current returns the version currently used for wrapping.
func (a *KeyVersionWindowArbiter) Current() (VersionRef, bool) {
	return VersionRef{}, false
}

// Encrypt wraps plaintext with the current version.
func (a *KeyVersionWindowArbiter) Encrypt(plaintext string) (Ciphertext, error) {
	return Ciphertext{}, errNotImplemented
}

// Decrypt unwraps a ciphertext when its version is inside the decryption
// window and not sealed.
func (a *KeyVersionWindowArbiter) Decrypt(ct Ciphertext) (DecryptResult, error) {
	return DecryptResult{}, errNotImplemented
}

// AdvanceWindow moves the decryption window lower bound forward and seals the
// versions it leaves behind.
func (a *KeyVersionWindowArbiter) AdvanceWindow(lowerBound int) error {
	return errNotImplemented
}

// WindowLowerBound returns the current decryption window lower bound.
func (a *KeyVersionWindowArbiter) WindowLowerBound() int {
	return 0
}

// Seal retires one non-current version from decryption.
func (a *KeyVersionWindowArbiter) Seal(ref VersionRef) error {
	return errNotImplemented
}

// Status returns the life state of one version.
func (a *KeyVersionWindowArbiter) Status(ref VersionRef) (KeyStatus, bool) {
	return KeyStatus{}, false
}

// Stats reports wrap, unwrap and rejection counters.
func (a *KeyVersionWindowArbiter) Stats() ArbiterStats {
	return ArbiterStats{}
}

// Snapshot exports versions, states, the current version, the window lower
// bound and counters.
func (a *KeyVersionWindowArbiter) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the arbiter state from a snapshot.
func (a *KeyVersionWindowArbiter) Restore(data []byte) error {
	return errNotImplemented
}
