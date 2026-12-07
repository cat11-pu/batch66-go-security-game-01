package task

import (
	"errors"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while opening links, registering challenges and checking
// challenge responses.
var (
	ErrInvalidRequest     = errors.New("invalid chap request")
	ErrLinkExists         = errors.New("link already opened")
	ErrLinkNotFound       = errors.New("link not found")
	ErrLinkClosed         = errors.New("link closed")
	ErrChallengeNotFound  = errors.New("challenge not found")
	ErrChallengeDuplicate = errors.New("challenge identifier already used")
	ErrChallengeBudget    = errors.New("challenge budget exhausted")
	ErrChallengeReplayed  = errors.New("challenge already consumed")
	ErrDigestMismatch     = errors.New("challenge response digest mismatch")
	ErrResponderMismatch  = errors.New("responder does not match challenge")
	ErrBadSnapshot        = errors.New("malformed chap snapshot")
)

// ChapConfig carries the minimum challenge random length and the per link
// challenge budget. Non-positive values fall back to 16 bytes and 255
// challenges.
type ChapConfig struct {
	MinRandomBytes       int
	MaxChallengesPerLink int
}

// Challenge is one challenge sent by one peer to the other.
type Challenge struct {
	ID        uint8
	Random    []byte
	From      string
	To        string
	CreatedAt time.Time
	Consumed  bool
}

// ChapLinkInfo is the public view of one point to point link.
type ChapLinkInfo struct {
	LinkID    string
	LocalName string
	PeerName  string
	Open      bool
	Failed    bool
	Ready     bool
}

// ChapStats reports links, challenges and authentication outcomes.
type ChapStats struct {
	Links      int
	Open       int
	Challenges int
	Consumed   int
	Ready      int
	Failed     int
}

// PppChapBinding owns links, shared secrets, challenges and the per
// direction authentication state of each link.
type PppChapBinding struct {
	cfg ChapConfig
	now time.Time
	mu  sync.Mutex
}

// NewPppChapBinding builds an empty binding with the given configuration.
func NewPppChapBinding(cfg ChapConfig) *PppChapBinding {
	return &PppChapBinding{cfg: cfg}
}

// Config returns the limits the binding was built with.
func (b *PppChapBinding) Config() ChapConfig {
	return b.cfg
}

// SetNow moves the module clock used for challenge records.
func (b *PppChapBinding) SetNow(now time.Time) {
	b.now = now
}

// OpenLink creates one point to point link with its local name, peer name and
// shared secret.
func (b *PppChapBinding) OpenLink(linkID, localName, peerName string, secret []byte) error {
	return errNotImplemented
}

// CloseLink closes one open link.
func (b *PppChapBinding) CloseLink(linkID string) error {
	return errNotImplemented
}

// LookupLink returns the public view of one link.
func (b *PppChapBinding) LookupLink(linkID string) (ChapLinkInfo, bool) {
	return ChapLinkInfo{}, false
}

// InitiateChallenge creates one local challenge for a link.
func (b *PppChapBinding) InitiateChallenge(linkID, from string) (Challenge, error) {
	return Challenge{}, errNotImplemented
}

// AcceptChallenge registers one challenge received from the peer.
func (b *PppChapBinding) AcceptChallenge(linkID string, ch Challenge) error {
	return errNotImplemented
}

// LookupChallenge returns one challenge registered on a link.
func (b *PppChapBinding) LookupChallenge(linkID string, id uint8) (Challenge, bool) {
	return Challenge{}, false
}

// Respond checks one response against a challenge, consumes the challenge and
// marks the responding peer as authenticated in its direction.
func (b *PppChapBinding) Respond(linkID string, challengeID uint8, responder string, response []byte) error {
	return errNotImplemented
}

// PeerAuthenticated reports whether one peer has completed its direction.
func (b *PppChapBinding) PeerAuthenticated(linkID, peer string) bool {
	return false
}

// NetworkReady reports whether both directions of a link have completed.
func (b *PppChapBinding) NetworkReady(linkID string) bool {
	return false
}

// ComputeResponse returns the digest a responder must send for one challenge.
func (b *PppChapBinding) ComputeResponse(challengeID uint8, random []byte, initiator, responder string, secret []byte) ([]byte, error) {
	return nil, errNotImplemented
}

// Stats reports links, challenges, consumptions and readiness.
func (b *PppChapBinding) Stats() ChapStats {
	return ChapStats{}
}

// Snapshot exports links, secrets, challenges, direction state and counters.
func (b *PppChapBinding) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole binding state from a snapshot.
func (b *PppChapBinding) Restore(data []byte) error {
	return errNotImplemented
}
