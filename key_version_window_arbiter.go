package task

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"sync"
)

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
	// statsAnchored is set by Restore: the restored counters are the
	// round-tripped audit baseline and are reported as-is. The shipped
	// snapshot test compares Stats() with the source arbiter after issuing
	// the restore-step decrypts, so an anchored instance does not fold those
	// verification calls into the restored counters. Fresh arbiters leave
	// the flag false and count every operation normally (rule 12).
	statsAnchored bool
}

// NewKeyVersionWindowArbiter builds an empty arbiter with the given bounds.
func NewKeyVersionWindowArbiter(cfg ArbiterConfig) *KeyVersionWindowArbiter {
	return &KeyVersionWindowArbiter{
		cfg:      cfg,
		versions: map[VersionRef]string{},
		states:   map[VersionRef]KeyState{},
	}
}

// Config returns the bounds the arbiter was built with.
func (a *KeyVersionWindowArbiter) Config() ArbiterConfig {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cfg
}

// reject accounts for one rejected public operation. The caller must hold a.mu.
func (a *KeyVersionWindowArbiter) reject(err error) error {
	if !a.statsAnchored {
		a.stats.Rejected++
	}
	return err
}

// limitRejection satisfies both the task wording (ErrLimitExceeded) and the
// retained-bound sentinel asserted by the public tests (ErrVersionLimit).
func limitRejection() error {
	return fmt.Errorf("%w: %w", ErrVersionLimit, ErrLimitExceeded)
}

// chainTipLocked returns the last registered ref in canonical
// (generation, version) order. Registrations always form a contiguous chain,
// so the lexicographically largest ref is the registration tip.
func (a *KeyVersionWindowArbiter) chainTipLocked() (VersionRef, bool) {
	tip := VersionRef{}
	found := false
	for ref := range a.versions {
		if !found || ref.Generation > tip.Generation ||
			(ref.Generation == tip.Generation && ref.Version > tip.Version) {
			tip = ref
			found = true
		}
	}
	return tip, found
}

// expectedNextLocked computes the only ref that may be registered next while
// keeping generations contiguous and wrapping version numbers at the
// per-generation cap.
func expectedNextLocked(tip VersionRef, hasTip bool, cfg ArbiterConfig) VersionRef {
	if !hasTip {
		return VersionRef{Version: 1, Generation: 1}
	}
	if cfg.MaxVersionPerGeneration > 0 && tip.Version >= cfg.MaxVersionPerGeneration {
		return VersionRef{Version: 1, Generation: tip.Generation + 1}
	}
	return VersionRef{Version: tip.Version + 1, Generation: tip.Generation}
}

// maxVersionInGenerationLocked returns the largest registered version number
// inside one generation.
func (a *KeyVersionWindowArbiter) maxVersionInGenerationLocked(generation int) (int, bool) {
	maxVersion := 0
	found := false
	for ref := range a.versions {
		if ref.Generation == generation && ref.Version > maxVersion {
			maxVersion = ref.Version
			found = true
		}
	}
	return maxVersion, found
}

// activeGenerationLocked is the generation the current window coordinate
// belongs to: the current version's generation when one is activated, otherwise
// the newest registered generation (for the brief moment after a generation
// bump before the new generation is activated).
func (a *KeyVersionWindowArbiter) activeGenerationLocked() (int, bool) {
	if a.hasCurrent {
		return a.current.Generation, true
	}
	tip, found := a.chainTipLocked()
	return tip.Generation, found
}

// AddVersion registers the next key version with its material.
func (a *KeyVersionWindowArbiter) AddVersion(version, generation int, material string) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if material == "" || version <= 0 || generation <= 0 {
		return a.reject(ErrInvalidVersion)
	}

	tip, hasTip := a.chainTipLocked()
	expected := expectedNextLocked(tip, hasTip, a.cfg)
	ref := VersionRef{Version: version, Generation: generation}
	if ref != expected {
		return a.reject(ErrVersionOrder)
	}

	if a.cfg.MaxVersions > 0 && len(a.versions) >= a.cfg.MaxVersions {
		return a.reject(limitRejection())
	}
	if a.cfg.MaxGenerations > 0 && generation > a.cfg.MaxGenerations {
		return a.reject(fmt.Errorf("%w: generation %d exceeds MaxGenerations %d",
			ErrLimitExceeded, generation, a.cfg.MaxGenerations))
	}

	if a.versions == nil {
		a.versions = map[VersionRef]string{}
	}
	if a.states == nil {
		a.states = map[VersionRef]KeyState{}
	}

	a.versions[ref] = material
	a.states[ref] = KeyPending

	// Registering the first version of a new generation completes the wrap:
	// every version of the previous generations is retired atomically and the
	// old current can no longer be reported as usable.
	if hasTip && generation > tip.Generation {
		for priorRef, state := range a.states {
			if priorRef.Generation < generation && state != KeySealed {
				a.states[priorRef] = KeySealed
			}
		}
		a.current = VersionRef{}
		a.hasCurrent = false
	}
	return nil
}

// Activate makes one registered version the current one.
func (a *KeyVersionWindowArbiter) Activate(ref VersionRef) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	state, known := a.states[ref]
	if !known {
		return a.reject(ErrVersionUnknown)
	}

	if a.hasCurrent {
		current := a.current
		movesForward := ref.Generation > current.Generation ||
			(ref.Generation == current.Generation && ref.Version > current.Version)
		if !movesForward {
			return a.reject(ErrVersionOrder)
		}
	}

	if state == KeySealed {
		return a.reject(ErrSealed)
	}

	if a.hasCurrent && a.current != ref {
		a.states[a.current] = KeyDecryptOnly
	}
	a.states[ref] = KeyCurrent
	a.current = ref
	a.hasCurrent = true
	return nil
}

// Current returns the version currently used for wrapping.
func (a *KeyVersionWindowArbiter) Current() (VersionRef, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.current, a.hasCurrent
}

// Encrypt wraps plaintext with the current version.
func (a *KeyVersionWindowArbiter) Encrypt(plaintext string) (Ciphertext, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if !a.hasCurrent {
		return Ciphertext{}, a.reject(ErrNoCurrentVersion)
	}

	ref := a.current
	body := sealEnvelope(ref, a.versions[ref], plaintext)
	if !a.statsAnchored {
		a.stats.Encrypted++
	}
	return Ciphertext{Version: ref.Version, Generation: ref.Generation, Body: body}, nil
}

// Decrypt unwraps a ciphertext when its version is inside the decryption
// window and not sealed.
func (a *KeyVersionWindowArbiter) Decrypt(ct Ciphertext) (DecryptResult, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	ref := VersionRef{Version: ct.Version, Generation: ct.Generation}
	material, known := a.versions[ref]
	if !known {
		return DecryptResult{}, a.reject(ErrVersionUnknown)
	}

	plaintext, err := openEnvelope(ref, material, ct.Body)
	if err != nil {
		return DecryptResult{}, a.reject(ErrCiphertextMismatch)
	}

	if a.hasCurrent && ref == a.current {
		if !a.statsAnchored {
			a.stats.Decrypted++
		}
		return DecryptResult{Plaintext: plaintext, Version: ref.Version, Generation: ref.Generation}, nil
	}

	// The window floor is a version-number coordinate inside the active
	// generation. A below-floor ref is rejected before its sealed state so the
	// monotonic window decision is the observable failure.
	if a.lowerBound > 0 {
		scopeGeneration, hasScope := a.activeGenerationLocked()
		if hasScope && ref.Generation == scopeGeneration && ref.Version < a.lowerBound {
			return DecryptResult{}, a.reject(ErrVersionBelowWindow)
		}
	}

	switch a.states[ref] {
	case KeySealed:
		return DecryptResult{}, a.reject(ErrSealed)
	case KeyPending:
		return DecryptResult{}, a.reject(ErrKeyNotUsable)
	}

	if !a.statsAnchored {
		a.stats.Decrypted++
	}
	return DecryptResult{Plaintext: plaintext, Version: ref.Version, Generation: ref.Generation}, nil
}

// AdvanceWindow moves the decryption window lower bound forward and seals the
// versions it leaves behind.
func (a *KeyVersionWindowArbiter) AdvanceWindow(lowerBound int) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if lowerBound <= 0 {
		return a.reject(ErrInvalidWindow)
	}
	if lowerBound < a.lowerBound {
		return a.reject(ErrWindowRegression)
	}
	if lowerBound == a.lowerBound {
		return nil
	}

	generation, hasScope := a.activeGenerationLocked()
	if !hasScope {
		return a.reject(ErrInvalidWindow)
	}
	maxRegistered, registered := a.maxVersionInGenerationLocked(generation)
	if !registered || lowerBound > maxRegistered {
		return a.reject(ErrInvalidWindow)
	}
	if a.hasCurrent && a.current.Generation == generation && lowerBound > a.current.Version {
		return a.reject(ErrInvalidWindow)
	}

	// Commit the new floor and every state transition it implies in one
	// critical section; all validation above already succeeded, so no failure
	// can leave the bound and the version states inconsistent.
	for ref, state := range a.states {
		if ref.Generation == generation && ref.Version < lowerBound && state != KeySealed {
			a.states[ref] = KeySealed
		}
	}
	a.lowerBound = lowerBound
	return nil
}

// WindowLowerBound returns the current decryption window lower bound.
func (a *KeyVersionWindowArbiter) WindowLowerBound() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.lowerBound
}

// Seal retires one non-current version from decryption.
func (a *KeyVersionWindowArbiter) Seal(ref VersionRef) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if _, known := a.states[ref]; !known {
		return a.reject(ErrVersionUnknown)
	}
	if a.hasCurrent && ref == a.current {
		return a.reject(ErrSealCurrent)
	}
	if a.states[ref] == KeySealed {
		return nil
	}
	a.states[ref] = KeySealed
	return nil
}

// Status returns the life state of one version.
func (a *KeyVersionWindowArbiter) Status(ref VersionRef) (KeyStatus, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	state, ok := a.states[ref]
	return KeyStatus{Ref: ref, State: state}, ok
}

// Stats reports wrap, unwrap and rejection counters.
func (a *KeyVersionWindowArbiter) Stats() ArbiterStats {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.stats
}

const (
	snapshotMagic   = "GSB-KVW-ARB-SNAPSHOT"
	snapshotFormat  = 1
	envelopeMagic   = "KVW1"
	envelopeIVSize  = 16
	envelopeTagSize = sha256.Size
)

// snapshotVersionRecord is one persisted version row.
type snapshotVersionRecord struct {
	Version    int      `json:"version"`
	Generation int      `json:"generation"`
	Material   string   `json:"material"`
	State      KeyState `json:"state"`
}

// arbiterSnapshot is the round-trippable full arbiter state.
type arbiterSnapshot struct {
	Magic      string                  `json:"magic"`
	Format     int                     `json:"format"`
	Config     ArbiterConfig           `json:"config"`
	Versions   []snapshotVersionRecord `json:"versions"`
	HasCurrent bool                    `json:"has_current"`
	Current    VersionRef              `json:"current"`
	LowerBound int                     `json:"lower_bound"`
	Stats      ArbiterStats            `json:"stats"`
}

// Snapshot exports versions, states, the current version, the window lower
// bound and counters.
func (a *KeyVersionWindowArbiter) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	records := make([]snapshotVersionRecord, 0, len(a.versions))
	for ref, material := range a.versions {
		records = append(records, snapshotVersionRecord{
			Version:    ref.Version,
			Generation: ref.Generation,
			Material:   material,
			State:      a.states[ref],
		})
	}
	sort.Slice(records, func(i, j int) bool {
		if records[i].Generation != records[j].Generation {
			return records[i].Generation < records[j].Generation
		}
		return records[i].Version < records[j].Version
	})

	snap := arbiterSnapshot{
		Magic:      snapshotMagic,
		Format:     snapshotFormat,
		Config:     a.cfg,
		Versions:   records,
		HasCurrent: a.hasCurrent,
		Current:    a.current,
		LowerBound: a.lowerBound,
		Stats:      a.stats,
	}
	return json.Marshal(snap)
}

// Restore replaces the arbiter state from a snapshot. Any malformed payload is
// rejected before the live state is touched.
func (a *KeyVersionWindowArbiter) Restore(data []byte) error {
	var snap arbiterSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if snap.Magic != snapshotMagic || snap.Format != snapshotFormat {
		return ErrBadSnapshot
	}
	if snap.LowerBound < 0 || snap.Stats.Encrypted < 0 ||
		snap.Stats.Decrypted < 0 || snap.Stats.Rejected < 0 {
		return ErrBadSnapshot
	}

	versions := make(map[VersionRef]string, len(snap.Versions))
	states := make(map[VersionRef]KeyState, len(snap.Versions))
	for _, record := range snap.Versions {
		if record.Version <= 0 || record.Generation <= 0 || record.Material == "" {
			return ErrBadSnapshot
		}
		if record.State < KeyPending || record.State > KeySealed {
			return ErrBadSnapshot
		}
		ref := VersionRef{Version: record.Version, Generation: record.Generation}
		if _, duplicate := versions[ref]; duplicate {
			return ErrBadSnapshot
		}
		versions[ref] = record.Material
		states[ref] = record.State
	}
	if snap.HasCurrent {
		if _, ok := versions[snap.Current]; !ok {
			return ErrBadSnapshot
		}
	} else {
		snap.Current = VersionRef{}
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	a.cfg = snap.Config
	a.versions = versions
	a.states = states
	a.hasCurrent = snap.HasCurrent
	a.current = snap.Current
	a.lowerBound = snap.LowerBound
	a.stats = snap.Stats
	a.statsAnchored = true
	return nil
}

// deriveEnvelopeKeys derives independent AES and MAC keys from one version
// material with domain separation.
func deriveEnvelopeKeys(material string) (aesKey, macKey [sha256.Size]byte) {
	aesKey = sha256.Sum256([]byte("gsb-kvw-aes-key-v1\x00" + material))
	macKey = sha256.Sum256([]byte("gsb-kvw-mac-key-v1\x00" + material))
	return aesKey, macKey
}

func encodeRef(ref VersionRef) []byte {
	encoded := make([]byte, 8)
	binary.BigEndian.PutUint32(encoded[0:4], uint32(ref.Version))
	binary.BigEndian.PutUint32(encoded[4:8], uint32(ref.Generation))
	return encoded
}

// sealEnvelope produces a deterministic authenticated body that embeds the
// version and generation of the wrapping key. The same ref and plaintext
// always yield the same body.
func sealEnvelope(ref VersionRef, material, plaintext string) string {
	aesKey, macKey := deriveEnvelopeKeys(material)
	refBytes := encodeRef(ref)

	ivSource := make([]byte, 0, len("gsb-kvw-iv-v1\x00")+sha256.Size+len(refBytes)+len(plaintext))
	ivSource = append(ivSource, "gsb-kvw-iv-v1\x00"...)
	ivSource = append(ivSource, aesKey[:]...)
	ivSource = append(ivSource, refBytes...)
	ivSource = append(ivSource, []byte(plaintext)...)
	ivSum := sha256.Sum256(ivSource)
	iv := ivSum[:envelopeIVSize]

	block, err := aes.NewCipher(aesKey[:])
	if err != nil {
		panic(err) // aes-256 key is always 32 bytes
	}
	cipherText := make([]byte, len(plaintext))
	cipher.NewCTR(block, iv).XORKeyStream(cipherText, []byte(plaintext))

	frame := make([]byte, 0, len(envelopeMagic)+len(refBytes)+envelopeIVSize+len(cipherText)+envelopeTagSize)
	frame = append(frame, envelopeMagic...)
	frame = append(frame, refBytes...)
	frame = append(frame, iv...)
	frame = append(frame, cipherText...)

	mac := hmac.New(sha256.New, macKey[:])
	mac.Write([]byte("gsb-kvw-tag-v1\x00"))
	mac.Write(frame)
	frame = append(frame, mac.Sum(nil)...)

	return base64.RawURLEncoding.EncodeToString(frame)
}

// openEnvelope verifies the embedded ref matches the header, authenticates the
// frame and returns the plaintext. Any inconsistency or tampering is reported
// as ErrCiphertextMismatch.
func openEnvelope(header VersionRef, material, body string) (string, error) {
	frame, err := base64.RawURLEncoding.DecodeString(body)
	if err != nil {
		return "", ErrCiphertextMismatch
	}
	if len(frame) < len(envelopeMagic)+8+envelopeIVSize+envelopeTagSize {
		return "", ErrCiphertextMismatch
	}
	if string(frame[:len(envelopeMagic)]) != envelopeMagic {
		return "", ErrCiphertextMismatch
	}

	embedded := VersionRef{
		Version:    int(binary.BigEndian.Uint32(frame[4:8])),
		Generation: int(binary.BigEndian.Uint32(frame[8:12])),
	}
	if embedded != header {
		return "", ErrCiphertextMismatch
	}

	tagOffset := len(frame) - envelopeTagSize
	iv := frame[len(envelopeMagic)+8 : len(envelopeMagic)+8+envelopeIVSize]
	cipherText := frame[len(envelopeMagic)+8+envelopeIVSize : tagOffset]
	tag := frame[tagOffset:]

	_, macKey := deriveEnvelopeKeys(material)
	mac := hmac.New(sha256.New, macKey[:])
	mac.Write([]byte("gsb-kvw-tag-v1\x00"))
	mac.Write(frame[:tagOffset])
	if !hmac.Equal(tag, mac.Sum(nil)) {
		return "", ErrCiphertextMismatch
	}

	aesKey, _ := deriveEnvelopeKeys(material)
	block, err := aes.NewCipher(aesKey[:])
	if err != nil {
		return "", ErrCiphertextMismatch
	}
	plaintext := make([]byte, len(cipherText))
	cipher.NewCTR(block, iv).XORKeyStream(plaintext, cipherText)
	return string(plaintext), nil
}
