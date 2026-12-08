package task

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sort"
	"strconv"
	"sync"
)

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
	return &PolicyBundleRollbackGuard{
		cfg:   cfg,
		roots: make(map[string]int),
	}
}

// Config returns the bounds the guard was built with.
func (g *PolicyBundleRollbackGuard) Config() GuardConfig {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.cfg
}

// RegisterTrustRoot adds one signing key of one trust generation.
func (g *PolicyBundleRollbackGuard) RegisterTrustRoot(keyID string, generation int) error {
	if keyID == "" || generation <= 0 {
		return ErrInvalidTrustRoot
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	if registered, ok := g.roots[keyID]; ok {
		if registered == generation {
			return nil
		}
		return ErrTrustRootConflict
	}
	if g.cfg.MaxTrustRoots > 0 && len(g.roots) >= g.cfg.MaxTrustRoots {
		return ErrLimitExceeded
	}
	g.roots[keyID] = generation
	return nil
}

// RotateTrustRoots moves the current trust generation forward.
func (g *PolicyBundleRollbackGuard) RotateTrustRoots(generation int) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if generation < g.generation {
		return ErrGenerationRegression
	}
	g.generation = generation
	return nil
}

// TrustedKeys returns the registered trust roots in key identifier order.
func (g *PolicyBundleRollbackGuard) TrustedKeys() []TrustRoot {
	g.mu.Lock()
	defer g.mu.Unlock()

	keys := make([]string, 0, len(g.roots))
	for keyID := range g.roots {
		keys = append(keys, keyID)
	}
	sort.Strings(keys)

	roots := make([]TrustRoot, 0, len(keys))
	for _, keyID := range keys {
		roots = append(roots, TrustRoot{KeyID: keyID, Generation: g.roots[keyID]})
	}
	return roots
}

// Load validates a policy bundle and applies it when it is newer and properly
// signed.
func (g *PolicyBundleRollbackGuard) Load(bundle PolicyBundle) (LoadResult, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if err := validateBundleShape(bundle, g.cfg.MaxBundleSize); err != nil {
		g.recordLoadFailure(err)
		return LoadResult{}, err
	}

	sum := sha256.Sum256([]byte(bundle.Content))
	digest, ok := decodeDigest(bundle.Digest)
	if !ok || subtle.ConstantTimeCompare(digest, sum[:]) != 1 {
		g.recordLoadFailure(ErrDigestMismatch)
		return LoadResult{}, ErrDigestMismatch
	}

	expectedSignature := sha256.Sum256([]byte(signaturePayload(bundle.SignerKey, bundle.Version, bundle.Digest)))
	signature, ok := decodeDigest(bundle.Signature)
	if !ok || subtle.ConstantTimeCompare(signature, expectedSignature[:]) != 1 {
		g.recordLoadFailure(ErrBadSignature)
		return LoadResult{}, ErrBadSignature
	}

	rootGeneration, registered := g.roots[bundle.SignerKey]
	if !registered || rootGeneration > g.generation || g.generation-rootGeneration > maxOverlap(g.cfg.OverlapGenerations) {
		g.recordLoadFailure(ErrUntrustedSigner)
		return LoadResult{}, ErrUntrustedSigner
	}

	if bundle.Version < g.watermark {
		g.recordLoadFailure(ErrRollback)
		return LoadResult{}, ErrRollback
	}
	if bundle.Version == g.watermark {
		currentDigest, validCurrentDigest := decodeDigest(g.current.Digest)
		if g.hasCurrent && validCurrentDigest && subtle.ConstantTimeCompare(currentDigest, digest) == 1 {
			return LoadResult{
				Accepted: true,
				Version:  bundle.Version,
				Digest:   bundle.Digest,
				Signer:   bundle.SignerKey,
			}, nil
		}

		g.recordLoadFailure(ErrVersionConflict)
		return LoadResult{}, ErrVersionConflict
	}

	g.current = PolicyView{
		Version: bundle.Version,
		Digest:  bundle.Digest,
		Content: bundle.Content,
	}
	g.hasCurrent = true
	g.watermark = bundle.Version
	g.stats.Accepted++
	return LoadResult{
		Accepted: true,
		Version:  bundle.Version,
		Digest:   bundle.Digest,
		Signer:   bundle.SignerKey,
	}, nil
}

// Current returns the policy currently in force.
func (g *PolicyBundleRollbackGuard) Current() (PolicyView, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.current, g.hasCurrent
}

// Watermark returns the highest accepted policy version.
func (g *PolicyBundleRollbackGuard) Watermark() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.watermark
}

// Stats reports accept, reject, rollback and conflict counters.
func (g *PolicyBundleRollbackGuard) Stats() GuardStats {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.stats
}

// Snapshot exports trust roots, the trust generation, the watermark, the
// current policy and counters.
func (g *PolicyBundleRollbackGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	payload := guardSnapshotPayload{
		Config:     g.cfg,
		Roots:      rootsForSnapshot(g.roots),
		Generation: g.generation,
		Watermark:  g.watermark,
		Current:    g.current,
		HasCurrent: g.hasCurrent,
		Stats:      g.stats,
	}
	payloadBytes, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	checksum := sha256.Sum256(payloadBytes)
	envelope := guardSnapshotEnvelope{
		Magic:    guardSnapshotMagic,
		Payload:  json.RawMessage(payloadBytes),
		Checksum: hex.EncodeToString(checksum[:]),
	}
	return json.Marshal(envelope)
}

// Restore replaces the guard state from a snapshot.
func (g *PolicyBundleRollbackGuard) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var envelope guardSnapshotEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil || envelope.Magic != guardSnapshotMagic || len(envelope.Payload) == 0 {
		return ErrBadSnapshot
	}
	checksum, ok := decodeDigest(envelope.Checksum)
	if !ok {
		return ErrBadSnapshot
	}
	actualChecksum := sha256.Sum256(envelope.Payload)
	if subtle.ConstantTimeCompare(checksum, actualChecksum[:]) != 1 {
		return ErrBadSnapshot
	}
	if !hasSnapshotFields(envelope.Payload) {
		return ErrBadSnapshot
	}

	var payload guardSnapshotPayload
	if err := json.Unmarshal(envelope.Payload, &payload); err != nil {
		return ErrBadSnapshot
	}
	roots, err := validateSnapshotPayload(payload)
	if err != nil {
		return ErrBadSnapshot
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.cfg = payload.Config
	g.roots = roots
	g.generation = payload.Generation
	g.watermark = payload.Watermark
	g.current = payload.Current
	g.hasCurrent = payload.HasCurrent
	g.stats = payload.Stats
	return nil
}

const guardSnapshotMagic = "gsb-policy-bundle-rollback-guard-v1"

type guardSnapshotEnvelope struct {
	Magic    string          `json:"magic"`
	Payload  json.RawMessage `json:"payload"`
	Checksum string          `json:"checksum"`
}

type guardSnapshotPayload struct {
	Config     GuardConfig `json:"config"`
	Roots      []TrustRoot `json:"roots"`
	Generation int         `json:"generation"`
	Watermark  int         `json:"watermark"`
	Current    PolicyView  `json:"current"`
	HasCurrent bool        `json:"hasCurrent"`
	Stats      GuardStats  `json:"stats"`
}

func validateBundleShape(bundle PolicyBundle, maxBundleSize int) error {
	if bundle.Version <= 0 || bundle.Content == "" || bundle.SignerKey == "" || bundle.Signature == "" {
		return ErrBadBundle
	}
	if _, ok := decodeDigest(bundle.Digest); !ok {
		return ErrBadBundle
	}
	if maxBundleSize > 0 && len([]byte(bundle.Content)) > maxBundleSize {
		return ErrLimitExceeded
	}
	return nil
}

func signaturePayload(keyID string, version int, digest string) string {
	return keyID + "\n" + strconv.Itoa(version) + "\n" + digest
}

func decodeDigest(value string) ([]byte, bool) {
	if len(value) != sha256.Size*2 {
		return nil, false
	}
	decoded, err := hex.DecodeString(value)
	if err != nil || len(decoded) != sha256.Size {
		return nil, false
	}
	return decoded, true
}

func maxOverlap(overlap int) int {
	if overlap < 0 {
		return 0
	}
	return overlap
}

func rootsForSnapshot(roots map[string]int) []TrustRoot {
	keys := make([]string, 0, len(roots))
	for keyID := range roots {
		keys = append(keys, keyID)
	}
	sort.Strings(keys)
	result := make([]TrustRoot, 0, len(keys))
	for _, keyID := range keys {
		result = append(result, TrustRoot{KeyID: keyID, Generation: roots[keyID]})
	}
	return result
}

func hasSnapshotFields(data json.RawMessage) bool {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil || fields == nil {
		return false
	}
	required := [...]string{"config", "roots", "generation", "watermark", "current", "hasCurrent", "stats"}
	for _, name := range required {
		if _, ok := fields[name]; !ok {
			return false
		}
	}
	return true
}

func validateSnapshotPayload(payload guardSnapshotPayload) (map[string]int, error) {
	if payload.Generation < 0 || payload.Watermark < 0 ||
		payload.Stats.Accepted < 0 || payload.Stats.Rejected < 0 ||
		payload.Stats.Rollbacks < 0 || payload.Stats.Conflicts < 0 {
		return nil, ErrBadSnapshot
	}
	if payload.Config.MaxTrustRoots > 0 && len(payload.Roots) > payload.Config.MaxTrustRoots {
		return nil, ErrBadSnapshot
	}

	roots := make(map[string]int, len(payload.Roots))
	for _, root := range payload.Roots {
		if root.KeyID == "" || root.Generation <= 0 {
			return nil, ErrBadSnapshot
		}
		if _, exists := roots[root.KeyID]; exists {
			return nil, ErrBadSnapshot
		}
		roots[root.KeyID] = root.Generation
	}

	if payload.HasCurrent {
		if payload.Watermark != payload.Current.Version || payload.Current.Version <= 0 || payload.Current.Content == "" {
			return nil, ErrBadSnapshot
		}
		digest, ok := decodeDigest(payload.Current.Digest)
		if !ok {
			return nil, ErrBadSnapshot
		}
		contentDigest := sha256.Sum256([]byte(payload.Current.Content))
		if subtle.ConstantTimeCompare(digest, contentDigest[:]) != 1 {
			return nil, ErrBadSnapshot
		}
	} else if payload.Watermark != 0 || payload.Current != (PolicyView{}) {
		return nil, ErrBadSnapshot
	}

	return roots, nil
}

func (g *PolicyBundleRollbackGuard) recordLoadFailure(err error) {
	g.stats.Rejected++
	switch {
	case errors.Is(err, ErrRollback):
		g.stats.Rollbacks++
	case errors.Is(err, ErrVersionConflict):
		g.stats.Conflicts++
	}
}
