package task

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sort"
	"strconv"
	"sync"
)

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

const (
	snapshotMagic   = "gsb/batch66-go-safety-auth-10/macaroon-caveat-chain"
	snapshotVersion = 1
)

// snapshotPayload is the versioned on-disk representation of the verifier
// state exported by Snapshot.
type snapshotPayload struct {
	Magic   string        `json:"magic"`
	Version int           `json:"version"`
	RootKey string        `json:"rootKey"`
	Tick    int64         `json:"tick"`
	Stats   MacaroonStats `json:"stats"`
}

// MacaroonCaveatChain owns the root key, the logical clock and the caveat
// chain evaluation counters.
type MacaroonCaveatChain struct {
	cfg   MacaroonConfig
	tick  int64
	stats MacaroonStats
	mu    sync.Mutex
}

// NewMacaroonCaveatChain builds a verifier around one root key.
func NewMacaroonCaveatChain(cfg MacaroonConfig) *MacaroonCaveatChain {
	return &MacaroonCaveatChain{cfg: cfg}
}

// SetTick moves the logical clock forward. Moving it backwards is rejected.
func (m *MacaroonCaveatChain) SetTick(tick int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if tick < m.tick {
		return ErrInvalidRequest
	}
	m.tick = tick
	return nil
}

// Tick returns the current logical clock.
func (m *MacaroonCaveatChain) Tick() int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.tick
}

// Issue creates a root macaroon for one resource, action set and lifetime.
//
// The root signature commits to the resource, the sorted action set and the
// expiry tick. The chain signature of a caveat-free macaroon equals the root
// signature.
func (m *MacaroonCaveatChain) Issue(resource string, actions []string, expiresTick int64) (Macaroon, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.cfg.RootKey == "" || resource == "" || len(actions) == 0 {
		return Macaroon{}, ErrInvalidRequest
	}

	normalizedActions := make([]string, len(actions))
	seen := make(map[string]struct{}, len(actions))
	for index, action := range actions {
		if action == "" {
			return Macaroon{}, ErrInvalidRequest
		}
		if _, duplicate := seen[action]; duplicate {
			return Macaroon{}, ErrInvalidRequest
		}
		seen[action] = struct{}{}
		normalizedActions[index] = action
	}
	sort.Strings(normalizedActions)

	if expiresTick <= m.tick {
		return Macaroon{}, ErrExpired
	}

	mac := Macaroon{
		Resource:    resource,
		Actions:     normalizedActions,
		ExpiresTick: expiresTick,
		Caveats:     []Caveat{},
	}
	mac.RootSignature = computeRootSignature(m.cfg.RootKey, mac)
	mac.Signature = mac.RootSignature

	m.stats.Issued++
	return mac, nil
}

// Attenuate appends one caveat and returns the re-signed chain. The input
// macaroon is never modified.
func (m *MacaroonCaveatChain) Attenuate(mac Macaroon, caveat Caveat) (Macaroon, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if err := m.verifySignatures(mac); err != nil {
		return Macaroon{}, err
	}
	if err := validateCaveat(caveat); err != nil {
		return Macaroon{}, err
	}
	for _, existing := range mac.Caveats {
		if existing.CaveatID == caveat.CaveatID {
			return Macaroon{}, ErrDuplicateCaveat
		}
	}

	next := Macaroon{
		Resource:      mac.Resource,
		Actions:       append([]string(nil), mac.Actions...),
		ExpiresTick:   mac.ExpiresTick,
		Caveats:       make([]Caveat, 0, len(mac.Caveats)+1),
		RootSignature: mac.RootSignature,
	}
	next.Caveats = append(next.Caveats, mac.Caveats...)
	next.Caveats = append(next.Caveats, caveat)
	next.Signature = computeChainSignature(next.RootSignature, next.Caveats)

	m.stats.Attenuated++
	m.stats.Caveats++
	return next, nil
}

// Verify evaluates every caveat and returns the narrowed grant. Every failed
// verification is counted as a rejection.
func (m *MacaroonCaveatChain) Verify(mac Macaroon, discharges []Discharge) (Grant, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	grant, err := m.evaluate(mac, discharges)
	if err != nil {
		m.stats.Rejected++
		return Grant{}, err
	}
	m.stats.Verified++
	return grant, nil
}

// CheckAction verifies the whole chain and checks one action against the
// remaining grant.
func (m *MacaroonCaveatChain) CheckAction(mac Macaroon, discharges []Discharge, action string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	grant, err := m.evaluate(mac, discharges)
	if err != nil {
		return err
	}
	for _, allowed := range grant.Actions {
		if allowed == action {
			return nil
		}
	}
	return ErrScopeExceeded
}

// Caveats verifies both signatures and returns an independent copy of the
// caveat chain.
func (m *MacaroonCaveatChain) Caveats(mac Macaroon) ([]Caveat, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if err := m.verifySignatures(mac); err != nil {
		return nil, err
	}
	view := make([]Caveat, len(mac.Caveats))
	copy(view, mac.Caveats)
	return view, nil
}

// Stats reports issue, attenuation and verification counts.
func (m *MacaroonCaveatChain) Stats() MacaroonStats {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.stats
}

// Snapshot exports the root key, the logical clock and the counters.
func (m *MacaroonCaveatChain) Snapshot() ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	payload := snapshotPayload{
		Magic:   snapshotMagic,
		Version: snapshotVersion,
		RootKey: m.cfg.RootKey,
		Tick:    m.tick,
		Stats:   m.stats,
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the root key, clock and counters from a snapshot. A
// missing or unrecognizable payload is rejected with ErrBadSnapshot and the
// current state is left untouched.
func (m *MacaroonCaveatChain) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrBadSnapshot
	}
	if payload.Magic != snapshotMagic || payload.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	m.cfg = MacaroonConfig{RootKey: payload.RootKey}
	m.tick = payload.Tick
	m.stats = payload.Stats
	return nil
}

// evaluate runs the integrity checks and applies every caveat in chain order.
// The caller must hold m.mu.
func (m *MacaroonCaveatChain) evaluate(mac Macaroon, discharges []Discharge) (Grant, error) {
	if err := m.verifySignatures(mac); err != nil {
		return Grant{}, err
	}

	rootActionSet := make(map[string]struct{}, len(mac.Actions))
	for _, action := range mac.Actions {
		rootActionSet[action] = struct{}{}
	}

	actions := append([]string(nil), mac.Actions...)
	resource := mac.Resource
	expiry := mac.ExpiresTick
	usedDischarge := make(map[int]struct{})

	for _, caveat := range mac.Caveats {
		switch caveat.Kind {
		case CaveatAction:
			// A first-party action caveat may only name an action inside the
			// root grant; it intersects the effective set down to that action.
			if _, withinRoot := rootActionSet[caveat.Action]; !withinRoot {
				return Grant{}, ErrScopeExceeded
			}
			actions = keepAction(actions, caveat.Action)
			if len(actions) == 0 {
				return Grant{}, ErrScopeEmpty
			}

		case CaveatResource:
			// The resource caveat must be verbatim equal to the root resource.
			if caveat.Resource != mac.Resource {
				return Grant{}, ErrScopeExceeded
			}

		case CaveatExpiry:
			// An expiry caveat can only shorten the root lifetime.
			if caveat.ExpiryTick > mac.ExpiresTick {
				return Grant{}, ErrScopeExceeded
			}
			if caveat.ExpiryTick < expiry {
				expiry = caveat.ExpiryTick
			}

		case CaveatThirdParty:
			dischargeIndex, err := matchDischarge(caveat, mac, discharges, usedDischarge)
			if err != nil {
				return Grant{}, err
			}
			discharge := discharges[dischargeIndex]

			// A discharge may only assert the same root resource; an empty
			// resource field imposes no extra resource claim.
			if discharge.Resource != "" && discharge.Resource != mac.Resource {
				return Grant{}, ErrScopeExceeded
			}
			// Every discharged action must stay inside the root action set.
			for _, action := range discharge.Actions {
				if _, withinRoot := rootActionSet[action]; !withinRoot {
					return Grant{}, ErrScopeExceeded
				}
			}
			// The discharge deadline cannot extend the root deadline.
			if discharge.ExpiresTick > mac.ExpiresTick {
				return Grant{}, ErrScopeExceeded
			}

			actions = intersectActions(actions, discharge.Actions)
			if len(actions) == 0 {
				return Grant{}, ErrScopeEmpty
			}
			if discharge.ExpiresTick < expiry {
				expiry = discharge.ExpiresTick
			}

		default:
			// A signed chain can only contain registered kinds, but an
			// unknown condition can never be evaluated safely.
			return Grant{}, ErrBadSignature
		}
	}

	if len(actions) == 0 {
		return Grant{}, ErrScopeEmpty
	}
	if m.tick >= expiry {
		return Grant{}, ErrExpired
	}

	sort.Strings(actions)
	actions = dedupeSorted(actions)
	return Grant{Resource: resource, Actions: actions, ExpiresTick: expiry}, nil
}

// validateCaveat checks the shape of one caveat before it is appended.
func validateCaveat(caveat Caveat) error {
	if caveat.CaveatID == "" {
		return ErrInvalidRequest
	}
	switch caveat.Kind {
	case CaveatAction:
		if caveat.Action == "" {
			return ErrInvalidRequest
		}
	case CaveatResource:
		if caveat.Resource == "" {
			return ErrInvalidRequest
		}
	case CaveatExpiry:
		if caveat.ExpiryTick == 0 {
			return ErrInvalidRequest
		}
	case CaveatThirdParty:
		if caveat.Location == "" {
			return ErrInvalidRequest
		}
	default:
		return ErrInvalidRequest
	}
	return nil
}

// matchDischarge finds the unique discharge bound to both the caveat id and
// the macaroon root signature. A missing match is ErrDischargeMissing and
// ambiguous or reused bindings are ErrDischargeBinding.
func matchDischarge(caveat Caveat, mac Macaroon, discharges []Discharge, used map[int]struct{}) (int, error) {
	matches := make([]int, 0, 2)
	for index, discharge := range discharges {
		if discharge.CaveatID == caveat.CaveatID && discharge.RootSignature == mac.RootSignature {
			matches = append(matches, index)
		}
	}

	if len(matches) == 0 {
		return -1, ErrDischargeMissing
	}
	if len(matches) > 1 {
		return -1, ErrDischargeBinding
	}

	index := matches[0]
	if _, reused := used[index]; reused {
		return -1, ErrDischargeBinding
	}
	used[index] = struct{}{}
	return index, nil
}

// verifySignatures checks the root signature over the root grant fields and
// the chained signature over the root signature plus every caveat in order.
func (m *MacaroonCaveatChain) verifySignatures(mac Macaroon) error {
	expectedRoot := computeRootSignature(m.cfg.RootKey, mac)
	if !signaturesEqual(expectedRoot, mac.RootSignature) {
		return ErrBadSignature
	}
	expectedChain := computeChainSignature(mac.RootSignature, mac.Caveats)
	if !signaturesEqual(expectedChain, mac.Signature) {
		return ErrBadSignature
	}
	return nil
}

// computeRootSignature binds the root key to the resource, action set and
// expiry tick.
func computeRootSignature(rootKey string, mac Macaroon) string {
	return hmacSHA256Hex([]byte(rootKey), encodeRootBinding(mac.Resource, mac.Actions, mac.ExpiresTick))
}

// computeChainSignature builds a chained HMAC on top of the root signature,
// one step per caveat, so any field change, deletion or reordering breaks it.
// A chain without caveats carries the root signature itself.
func computeChainSignature(rootSignature string, caveats []Caveat) string {
	if len(caveats) == 0 {
		return rootSignature
	}
	current := []byte(rootSignature)
	for _, caveat := range caveats {
		mac := hmac.New(sha256.New, current)
		mac.Write(encodeCaveatBinding(caveat))
		current = mac.Sum(nil)
	}
	return hex.EncodeToString(current)
}

func hmacSHA256Hex(key, message []byte) string {
	mac := hmac.New(sha256.New, key)
	mac.Write(message)
	return hex.EncodeToString(mac.Sum(nil))
}

func signaturesEqual(expected, actual string) bool {
	return hmac.Equal([]byte(expected), []byte(actual))
}

// encodeRootBinding produces an unambiguous length-prefixed encoding of the
// fields covered by the root signature.
func encodeRootBinding(resource string, actions []string, expiresTick int64) []byte {
	var buffer bytes.Buffer
	writeLengthPrefixed(&buffer, "macaroon-root-v1")
	writeLengthPrefixed(&buffer, resource)
	writeLengthPrefixed(&buffer, strconv.FormatInt(expiresTick, 10))
	writeLengthPrefixed(&buffer, strconv.Itoa(len(actions)))
	for _, action := range actions {
		writeLengthPrefixed(&buffer, action)
	}
	return buffer.Bytes()
}

// encodeCaveatBinding produces an unambiguous length-prefixed encoding of all
// caveat fields covered by the chain signature.
func encodeCaveatBinding(caveat Caveat) []byte {
	var buffer bytes.Buffer
	writeLengthPrefixed(&buffer, "caveat-v1")
	writeLengthPrefixed(&buffer, caveat.CaveatID)
	writeLengthPrefixed(&buffer, string(caveat.Kind))
	writeLengthPrefixed(&buffer, caveat.Action)
	writeLengthPrefixed(&buffer, caveat.Resource)
	writeLengthPrefixed(&buffer, strconv.FormatInt(caveat.ExpiryTick, 10))
	writeLengthPrefixed(&buffer, caveat.Location)
	return buffer.Bytes()
}

func writeLengthPrefixed(buffer *bytes.Buffer, value string) {
	buffer.WriteString(strconv.Itoa(len(value)))
	buffer.WriteByte(':')
	buffer.WriteString(value)
	buffer.WriteByte(';')
}

// keepAction narrows a sorted unique action set to the single wanted action.
func keepAction(actions []string, wanted string) []string {
	filtered := make([]string, 0, 1)
	for _, action := range actions {
		if action == wanted {
			filtered = append(filtered, action)
		}
	}
	return filtered
}

// intersectActions keeps the actions that are also present in allowed. The
// input actions are sorted and unique, so the result stays ordered.
func intersectActions(actions []string, allowed []string) []string {
	allowedSet := make(map[string]struct{}, len(allowed))
	for _, action := range allowed {
		allowedSet[action] = struct{}{}
	}
	filtered := make([]string, 0, len(actions))
	for _, action := range actions {
		if _, ok := allowedSet[action]; ok {
			filtered = append(filtered, action)
		}
	}
	return filtered
}

func dedupeSorted(actions []string) []string {
	if len(actions) <= 1 {
		return actions
	}
	deduped := actions[:1]
	for _, action := range actions[1:] {
		if action != deduped[len(deduped)-1] {
			deduped = append(deduped, action)
		}
	}
	return deduped
}
