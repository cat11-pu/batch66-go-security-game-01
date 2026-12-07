package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while issuing, attenuating and verifying macaroon caveat
// chains.
var (
	ErrInvalidRequest   = errors.New("invalid request")
	ErrBadSignature     = errors.New("signature mismatch")
	ErrDuplicateCaveat  = errors.New("duplicate caveat")
	ErrDischargeMissing = errors.New("discharge missing")
	ErrDischargeBinding = errors.New("discharge binding mismatch")
	ErrScopeExceeded    = errors.New("scope exceeded")
	ErrScopeEmpty       = errors.New("scope empty")
	ErrExpired          = errors.New("credential expired")
	ErrBadSnapshot      = errors.New("malformed macaroon snapshot")
)

// CaveatKind names the evaluation rule of one caveat.
type CaveatKind string

const (
	// CaveatAction narrows the grant to one action.
	CaveatAction CaveatKind = "action"
	// CaveatResource fixes the grant to one resource.
	CaveatResource CaveatKind = "resource"
	// CaveatExpiry shortens the grant lifetime.
	CaveatExpiry CaveatKind = "expiry"
	// CaveatThirdParty requires a discharge.
	CaveatThirdParty CaveatKind = "thirdParty"
)

// Caveat is one narrowing condition appended to a macaroon.
type Caveat struct {
	CaveatID   string
	Kind       CaveatKind
	Action     string
	Resource   string
	ExpiryTick int64
	Location   string
}

// Macaroon is a root grant with its caveat chain and signatures.
type Macaroon struct {
	Resource      string
	Actions       []string
	ExpiresTick   int64
	Caveats       []Caveat
	RootSignature string
	Signature     string
}

// Discharge answers one third-party caveat and binds to the root signature.
type Discharge struct {
	CaveatID      string
	RootSignature string
	Actions       []string
	Resource      string
	ExpiresTick   int64
}

// Grant is the evaluated permission left after every caveat is applied.
type Grant struct {
	Resource    string
	Actions     []string
	ExpiresTick int64
}

// MacaroonConfig carries the root key used to sign and verify caveat chains.
type MacaroonConfig struct {
	RootKey string
}

// MacaroonStats reports issue, attenuation and verification counts.
type MacaroonStats struct {
	Issued     int
	Attenuated int
	Verified   int
	Rejected   int
	Caveats    int
}

// MacaroonCaveatChain owns the root key, the logical clock and the caveat
// chain evaluation counters.
type MacaroonCaveatChain struct {
	cfg  MacaroonConfig
	tick int64
	mu   sync.Mutex
}

// NewMacaroonCaveatChain builds a verifier around one root key.
func NewMacaroonCaveatChain(cfg MacaroonConfig) *MacaroonCaveatChain {
	return &MacaroonCaveatChain{cfg: cfg}
}

// SetTick moves the logical clock forward. Moving it backwards is rejected.
func (m *MacaroonCaveatChain) SetTick(tick int64) error {
	return errNotImplemented
}

// Tick returns the current logical clock.
func (m *MacaroonCaveatChain) Tick() int64 {
	return m.tick
}

// Issue creates a root macaroon for one resource, action set and lifetime.
func (m *MacaroonCaveatChain) Issue(resource string, actions []string, expiresTick int64) (Macaroon, error) {
	return Macaroon{}, errNotImplemented
}

// Attenuate appends one caveat and returns the re-signed chain.
func (m *MacaroonCaveatChain) Attenuate(mac Macaroon, caveat Caveat) (Macaroon, error) {
	return Macaroon{}, errNotImplemented
}

// Verify evaluates every caveat and returns the narrowed grant.
func (m *MacaroonCaveatChain) Verify(mac Macaroon, discharges []Discharge) (Grant, error) {
	return Grant{}, errNotImplemented
}

// CheckAction verifies the chain and checks one action against the grant.
func (m *MacaroonCaveatChain) CheckAction(mac Macaroon, discharges []Discharge, action string) error {
	return errNotImplemented
}

// Caveats verifies both signatures and returns a copy of the caveat chain.
func (m *MacaroonCaveatChain) Caveats(mac Macaroon) ([]Caveat, error) {
	return nil, errNotImplemented
}

// Stats reports issue, attenuation and verification counts.
func (m *MacaroonCaveatChain) Stats() MacaroonStats {
	return MacaroonStats{}
}

// Snapshot exports the root key, the logical clock and the counters.
func (m *MacaroonCaveatChain) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the root key, clock and counters from a snapshot.
func (m *MacaroonCaveatChain) Restore(data []byte) error {
	return errNotImplemented
}
