package task

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/binary"
	"encoding/json"
	"errors"
	"sort"
	"sync"
	"time"
)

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

const (
	// defaultMinRandomBytes is used when ChapConfig.MinRandomBytes is non
	// positive.
	defaultMinRandomBytes = 16
	// defaultMaxChallengesPerLink is used when
	// ChapConfig.MaxChallengesPerLink is non positive. The one byte identifier
	// space leaves identifiers 1..255 for the monotonic allocator.
	defaultMaxChallengesPerLink = 255
	// challengeIDSpace is the number of distinct uint8 identifiers.
	challengeIDSpace = 256
	// snapshotVersion marks the on disk snapshot envelope format.
	snapshotVersion = 1

	digestDomain = "gsb/batch66-go-safety-auth-20/ppp-chap/digest/v1"
	randomDomain = "gsb/batch66-go-safety-auth-20/ppp-chap/random/v1"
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

// linkState is the retained mutable state of one point to point link. Links
// are kept for their whole lifetime (including close and failure) so that
// cumulative statistics and lookups stay available.
type linkState struct {
	id         string
	localName  string
	peerName   string
	secret     []byte
	open       bool
	failed     bool
	seq        int
	idCursor   uint8
	challenges map[uint8]*Challenge
	authed     map[string]bool
}

func newLinkState(linkID, localName, peerName string, secret []byte) *linkState {
	return &linkState{
		id:         linkID,
		localName:  localName,
		peerName:   peerName,
		secret:     append([]byte(nil), secret...),
		open:       true,
		idCursor:   1,
		challenges: make(map[uint8]*Challenge),
		authed:     make(map[string]bool),
	}
}

// fail disconnects the link after a security failure. The link stays
// retained for diagnostics and statistics but rejects every further
// operation with ErrLinkClosed.
func (l *linkState) fail() {
	l.open = false
	l.failed = true
}

// ready reports whether both named directions have authenticated.
func (l *linkState) ready() bool {
	return l.open && l.authed[l.localName] && l.authed[l.peerName]
}

// allocID atomically (caller holds the binding mutex) picks a uint8
// identifier that has never been registered on this link. The rotating
// cursor scans the whole one byte space and never reuses a live identifier.
func (l *linkState) allocID() (uint8, bool) {
	for offset := 0; offset < challengeIDSpace; offset++ {
		id := l.idCursor + uint8(offset)
		if _, used := l.challenges[id]; !used {
			l.idCursor = id + 1
			return id, true
		}
	}
	return 0, false
}

func normalizeMinRandom(value int) int {
	if value <= 0 {
		return defaultMinRandomBytes
	}
	return value
}

func normalizeMaxChallenges(value int) int {
	if value <= 0 {
		return defaultMaxChallengesPerLink
	}
	return value
}

// writeField appends one length prefixed field to a hash so that the
// transcript is unambiguous and cannot be confused by field boundaries.
func writeField(h interface{ Write([]byte) (int, error) }, payload []byte) {
	var length [8]byte
	binary.BigEndian.PutUint64(length[:], uint64(len(payload)))
	_, _ = h.Write(length[:])
	_, _ = h.Write(payload)
}

// deriveChallengeRandom deterministically expands (link, initiator, sequence)
// into exactly size bytes through a SHA-256 counter stream. It never uses an
// external random source and never zero pads a short digest: extra blocks are
// generated until the requested length is reached.
func deriveChallengeRandom(linkID, initiator string, sequence, size int) []byte {
	random := make([]byte, 0, size)
	counter := uint32(0)
	var sequenceBytes [8]byte
	binary.BigEndian.PutUint64(sequenceBytes[:], uint64(sequence))
	for len(random) < size {
		digest := sha256.New()
		writeField(digest, []byte(digestDomain+"/random"))
		writeField(digest, []byte(linkID))
		writeField(digest, []byte(initiator))
		_, _ = digest.Write(sequenceBytes[:])
		var counterBytes [4]byte
		binary.BigEndian.PutUint32(counterBytes[:], counter)
		_, _ = digest.Write(counterBytes[:])
		random = append(random, digest.Sum(nil)...)
		counter++
	}
	return random[:size]
}

// computeChapResponse builds the 32 byte CHAP digest. The HMAC key is the
// shared secret and the transcript covers the challenge identifier, the
// random nonce and both party names (initiator and responder).
func computeChapResponse(challengeID uint8, random []byte, initiator, responder string, secret []byte) []byte {
	mac := hmac.New(sha256.New, secret)
	writeField(mac, []byte(digestDomain))
	var idBytes [1]byte
	idBytes[0] = challengeID
	writeField(mac, idBytes[:])
	writeField(mac, random)
	writeField(mac, []byte(initiator))
	writeField(mac, []byte(responder))
	return mac.Sum(nil)
}

func cloneChallenge(challenge *Challenge) Challenge {
	copyValue := *challenge
	if challenge.Random != nil {
		copyValue.Random = append([]byte(nil), challenge.Random...)
	}
	return copyValue
}

// PppChapBinding owns links, shared secrets, challenges and the per
// direction authentication state of each link. All state is guarded by mu so
// concurrent challenge allocation and responses are serialized atomically.
type PppChapBinding struct {
	cfg   ChapConfig
	now   time.Time
	mu    sync.Mutex
	links map[string]*linkState
	order []string
}

// NewPppChapBinding builds an empty binding with the given configuration.
func NewPppChapBinding(cfg ChapConfig) *PppChapBinding {
	return &PppChapBinding{
		cfg:   cfg,
		links: make(map[string]*linkState),
	}
}

// Config returns the limits the binding was built with.
func (b *PppChapBinding) Config() ChapConfig {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.cfg
}

// SetNow moves the module clock used for challenge records.
func (b *PppChapBinding) SetNow(now time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.now = now
}

// currentTimeLocked returns the injected clock or the wall clock when no clock
// was explicitly set. The caller must hold b.mu.
func (b *PppChapBinding) currentTimeLocked() time.Time {
	if b.now.IsZero() {
		return time.Now()
	}
	return b.now
}

// ensureLocked supports zero value bindings and must be called with b.mu held.
func (b *PppChapBinding) ensureLocked() {
	if b.links == nil {
		b.links = make(map[string]*linkState)
	}
}

// OpenLink creates one point to point link with its local name, peer name and
// shared secret.
func (b *PppChapBinding) OpenLink(linkID, localName, peerName string, secret []byte) error {
	if linkID == "" || localName == "" || peerName == "" || len(secret) == 0 {
		return ErrInvalidRequest
	}
	if localName == peerName {
		return ErrInvalidRequest
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	b.ensureLocked()
	if _, exists := b.links[linkID]; exists {
		return ErrLinkExists
	}
	b.links[linkID] = newLinkState(linkID, localName, peerName, secret)
	b.order = append(b.order, linkID)
	return nil
}

// CloseLink closes one open link. Closed and failed links are retained but
// reject further operations.
func (b *PppChapBinding) CloseLink(linkID string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	link, ok := b.links[linkID]
	if !ok {
		return ErrLinkNotFound
	}
	if !link.open {
		return ErrLinkClosed
	}
	link.open = false
	return nil
}

// LookupLink returns the public view of one link.
func (b *PppChapBinding) LookupLink(linkID string) (ChapLinkInfo, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	link, ok := b.links[linkID]
	if !ok {
		return ChapLinkInfo{}, false
	}
	return ChapLinkInfo{
		LinkID:    link.id,
		LocalName: link.localName,
		PeerName:  link.peerName,
		Open:      link.open,
		Failed:    link.failed,
		Ready:     link.ready(),
	}, true
}

// InitiateChallenge creates one local challenge for a link. `from` must name
// either the local or the peer endpoint; the other endpoint is the receiver.
// The identifier is allocated atomically within the link and never reused
// while the link lives.
func (b *PppChapBinding) InitiateChallenge(linkID, from string) (Challenge, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.ensureLocked()

	link, ok := b.links[linkID]
	if !ok {
		return Challenge{}, ErrLinkNotFound
	}
	if !link.open {
		return Challenge{}, ErrLinkClosed
	}
	if from != link.localName && from != link.peerName {
		return Challenge{}, ErrInvalidRequest
	}
	to := link.peerName
	if from == link.peerName {
		to = link.localName
	}

	maxChallenges := normalizeMaxChallenges(b.cfg.MaxChallengesPerLink)
	if len(link.challenges) >= maxChallenges {
		link.fail()
		return Challenge{}, ErrChallengeBudget
	}
	id, ok := link.allocID()
	if !ok {
		link.fail()
		return Challenge{}, ErrChallengeBudget
	}

	link.seq++
	randomSize := normalizeMinRandom(b.cfg.MinRandomBytes)
	challenge := &Challenge{
		ID:        id,
		Random:    deriveChallengeRandom(link.id, from, link.seq, randomSize),
		From:      from,
		To:        to,
		CreatedAt: b.currentTimeLocked(),
		Consumed:  false,
	}
	link.challenges[id] = challenge
	return cloneChallenge(challenge), nil
}

// AcceptChallenge registers one challenge received from the peer. Shape and
// identity checks only reject this registration; budget or identifier
// exhaustion fails the link closed.
func (b *PppChapBinding) AcceptChallenge(linkID string, challenge Challenge) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.ensureLocked()

	link, ok := b.links[linkID]
	if !ok {
		return ErrLinkNotFound
	}
	if !link.open {
		return ErrLinkClosed
	}

	minRandom := normalizeMinRandom(b.cfg.MinRandomBytes)
	if len(challenge.Random) < minRandom {
		return ErrInvalidRequest
	}
	orientationValid := (challenge.From == link.localName && challenge.To == link.peerName) ||
		(challenge.From == link.peerName && challenge.To == link.localName)
	if !orientationValid {
		return ErrInvalidRequest
	}
	if _, used := link.challenges[challenge.ID]; used {
		return ErrChallengeDuplicate
	}

	maxChallenges := normalizeMaxChallenges(b.cfg.MaxChallengesPerLink)
	if len(link.challenges) >= maxChallenges {
		link.fail()
		return ErrChallengeBudget
	}

	stored := &Challenge{
		ID:        challenge.ID,
		Random:    append([]byte(nil), challenge.Random...),
		From:      challenge.From,
		To:        challenge.To,
		CreatedAt: b.currentTimeLocked(),
		Consumed:  false,
	}
	link.challenges[challenge.ID] = stored
	link.seq++
	return nil
}

// LookupChallenge returns one challenge registered on a link.
func (b *PppChapBinding) LookupChallenge(linkID string, id uint8) (Challenge, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	link, ok := b.links[linkID]
	if !ok {
		return Challenge{}, false
	}
	challenge, ok := link.challenges[id]
	if !ok {
		return Challenge{}, false
	}
	return cloneChallenge(challenge), true
}

// Respond checks one response against a challenge, consumes the challenge and
// marks the responding peer as authenticated in its direction. A second
// response to a consumed challenge is a replay and disconnects the link; any
// authentication failure or unknown challenge likewise fails the link.
func (b *PppChapBinding) Respond(linkID string, challengeID uint8, responder string, response []byte) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.ensureLocked()

	link, ok := b.links[linkID]
	if !ok {
		return ErrLinkNotFound
	}
	if !link.open {
		return ErrLinkClosed
	}

	challenge, ok := link.challenges[challengeID]
	if !ok {
		link.fail()
		return ErrChallengeNotFound
	}
	if challenge.Consumed {
		link.fail()
		return ErrChallengeReplayed
	}
	if responder != challenge.To {
		link.fail()
		return ErrResponderMismatch
	}

	expected := computeChapResponse(
		challenge.ID,
		challenge.Random,
		challenge.From,
		challenge.To,
		link.secret,
	)
	if subtle.ConstantTimeCompare(expected, response) != 1 {
		link.fail()
		return ErrDigestMismatch
	}

	challenge.Consumed = true
	link.authed[responder] = true
	return nil
}

// PeerAuthenticated reports whether one named peer has completed its
// authentication direction with a valid challenge response.
func (b *PppChapBinding) PeerAuthenticated(linkID, peer string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	link, ok := b.links[linkID]
	if !ok {
		return false
	}
	return link.authed[peer]
}

// NetworkReady reports whether both the local and peer directions have
// authenticated and the link is still open. A single successful direction
// never opens the network layer.
func (b *PppChapBinding) NetworkReady(linkID string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	link, ok := b.links[linkID]
	if !ok {
		return false
	}
	return link.ready()
}

// ComputeResponse returns the digest a responder must send for one challenge.
// The result is deterministic for identical inputs and changes with the
// secret, identifier, random or party names. Any empty input is rejected.
func (b *PppChapBinding) ComputeResponse(challengeID uint8, random []byte, initiator, responder string, secret []byte) ([]byte, error) {
	if len(random) == 0 || initiator == "" || responder == "" || len(secret) == 0 {
		return nil, ErrInvalidRequest
	}
	return computeChapResponse(challengeID, random, initiator, responder, secret), nil
}

// statsLocked computes the counters from retained state. The caller holds
// b.mu.
func (b *PppChapBinding) statsLocked() ChapStats {
	stats := ChapStats{Links: len(b.order)}
	for _, linkID := range b.order {
		link := b.links[linkID]
		if link == nil {
			continue
		}
		if link.open {
			stats.Open++
		}
		if link.failed {
			stats.Failed++
		}
		stats.Challenges += len(link.challenges)
		for _, challenge := range link.challenges {
			if challenge.Consumed {
				stats.Consumed++
			}
		}
		if link.ready() {
			stats.Ready++
		}
	}
	return stats
}

// Stats reports links, challenges, consumptions and readiness.
func (b *PppChapBinding) Stats() ChapStats {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.ensureLocked()
	return b.statsLocked()
}

// challengeSnapshot is the serializable form of one registered challenge.
type challengeSnapshot struct {
	ID        uint8     `json:"id"`
	Random    []byte    `json:"random"`
	From      string    `json:"from"`
	To        string    `json:"to"`
	CreatedAt time.Time `json:"created_at"`
	Consumed  bool      `json:"consumed"`
}

// linkSnapshot is the serializable form of one link including its secret,
// challenges, consumption markers and direction authentication state.
type linkSnapshot struct {
	LinkID        string              `json:"link_id"`
	LocalName     string              `json:"local_name"`
	PeerName      string              `json:"peer_name"`
	Secret        []byte              `json:"secret"`
	Open          bool                `json:"open"`
	Failed        bool                `json:"failed"`
	Sequence      int                 `json:"sequence"`
	Authenticated map[string]bool     `json:"authenticated"`
	Challenges    []challengeSnapshot `json:"challenges"`
}

// snapshotFile is the versioned snapshot envelope.
type snapshotFile struct {
	Version int            `json:"version"`
	Config  ChapConfig     `json:"config"`
	Stats   ChapStats      `json:"stats"`
	Links   []linkSnapshot `json:"links"`
}

// Snapshot exports links, secrets, challenges, direction state and counters.
func (b *PppChapBinding) Snapshot() ([]byte, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.ensureLocked()

	file := snapshotFile{
		Version: snapshotVersion,
		Config:  b.cfg,
		Stats:   b.statsLocked(),
		Links:   make([]linkSnapshot, 0, len(b.order)),
	}
	for _, linkID := range b.order {
		link := b.links[linkID]
		snapshot := linkSnapshot{
			LinkID:        link.id,
			LocalName:     link.localName,
			PeerName:      link.peerName,
			Secret:        append([]byte(nil), link.secret...),
			Open:          link.open,
			Failed:        link.failed,
			Sequence:      link.seq,
			Authenticated: make(map[string]bool, len(link.authed)),
			Challenges:    make([]challengeSnapshot, 0, len(link.challenges)),
		}
		for name, authenticated := range link.authed {
			snapshot.Authenticated[name] = authenticated
		}
		ids := make([]uint8, 0, len(link.challenges))
		for id := range link.challenges {
			ids = append(ids, id)
		}
		sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
		for _, id := range ids {
			challenge := link.challenges[id]
			snapshot.Challenges = append(snapshot.Challenges, challengeSnapshot{
				ID:        challenge.ID,
				Random:    append([]byte(nil), challenge.Random...),
				From:      challenge.From,
				To:        challenge.To,
				CreatedAt: challenge.CreatedAt,
				Consumed:  challenge.Consumed,
			})
		}
		file.Links = append(file.Links, snapshot)
	}
	return json.Marshal(file)
}

// Restore replaces the whole binding state from a snapshot. The payload is
// fully decoded and validated before the live state is touched, so a
// malformed snapshot leaves the existing binding unchanged.
func (b *PppChapBinding) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}
	var file snapshotFile
	if err := json.Unmarshal(data, &file); err != nil {
		return ErrBadSnapshot
	}
	if file.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	links := make(map[string]*linkState, len(file.Links))
	order := make([]string, 0, len(file.Links))
	for _, snapshot := range file.Links {
		if snapshot.LinkID == "" || snapshot.LocalName == "" || snapshot.PeerName == "" ||
			snapshot.LocalName == snapshot.PeerName || len(snapshot.Secret) == 0 {
			return ErrBadSnapshot
		}
		if snapshot.Open && snapshot.Failed {
			return ErrBadSnapshot
		}
		if _, exists := links[snapshot.LinkID]; exists {
			return ErrBadSnapshot
		}

		link := &linkState{
			id:         snapshot.LinkID,
			localName:  snapshot.LocalName,
			peerName:   snapshot.PeerName,
			secret:     append([]byte(nil), snapshot.Secret...),
			open:       snapshot.Open,
			failed:     snapshot.Failed,
			seq:        snapshot.Sequence,
			idCursor:   1,
			challenges: make(map[uint8]*Challenge, len(snapshot.Challenges)),
			authed:     make(map[string]bool, len(snapshot.Authenticated)),
		}
		for name, authenticated := range snapshot.Authenticated {
			if name == link.localName || name == link.peerName {
				link.authed[name] = authenticated
			}
		}

		seenIDs := make(map[uint8]struct{}, len(snapshot.Challenges))
		for _, entry := range snapshot.Challenges {
			if len(entry.Random) == 0 {
				return ErrBadSnapshot
			}
			if entry.From == entry.To ||
				(entry.From != link.localName && entry.From != link.peerName) ||
				(entry.To != link.localName && entry.To != link.peerName) {
				return ErrBadSnapshot
			}
			if _, duplicate := seenIDs[entry.ID]; duplicate {
				return ErrBadSnapshot
			}
			seenIDs[entry.ID] = struct{}{}
			link.challenges[entry.ID] = &Challenge{
				ID:        entry.ID,
				Random:    append([]byte(nil), entry.Random...),
				From:      entry.From,
				To:        entry.To,
				CreatedAt: entry.CreatedAt,
				Consumed:  entry.Consumed,
			}
		}

		links[snapshot.LinkID] = link
		order = append(order, snapshot.LinkID)
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	b.cfg = file.Config
	b.links = links
	b.order = order
	return nil
}
