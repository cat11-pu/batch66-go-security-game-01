package task

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"sync"
)

var (
	ErrInvalidRequest      = errors.New("invalid request")
	ErrDocumentNotFound    = errors.New("document not found")
	ErrDocumentDeactivated = errors.New("document deactivated")
	ErrVersionOrder        = errors.New("version order violated")
	ErrPredecessorMismatch = errors.New("predecessor digest mismatch")
	ErrNotLatestVersion    = errors.New("not the latest version")
	ErrDuplicateMethod     = errors.New("duplicate verification method")
	ErrMethodNotFound      = errors.New("verification method not found")
	ErrMethodRetired       = errors.New("verification method retired")
	ErrMethodExpired       = errors.New("verification method expired")
	ErrMethodNotYetValid   = errors.New("verification method not yet valid")
	ErrMethodNotInOverlap  = errors.New("verification method outside the overlap window")
	ErrPurposeMismatch     = errors.New("purpose mismatch")
	ErrPurposeExists       = errors.New("purpose already bound")
	ErrKeyMismatch         = errors.New("key material mismatch")
	ErrBadSnapshot         = errors.New("malformed rotation snapshot")
)

type Purpose string

const (
	PurposeAuthentication   Purpose = "authentication"
	PurposeAssertion        Purpose = "assertion"
	PurposeKeyAgreement     Purpose = "keyAgreement"
	PurposeCapabilityInvoke Purpose = "capabilityInvocation"
)

type RotationConfig struct {
	OverlapTicks int64
}

type MethodSpec struct {
	MethodID    string
	KeyMaterial string
	Purposes    []Purpose
	NotBefore   int64
	NotAfter    int64
}

type VerificationMethod struct {
	MethodID     string
	DocumentID   string
	Version      uint64
	KeyMaterial  string
	Purposes     []Purpose
	NotBefore    int64
	NotAfter     int64
	Predecessor  string
	Retired      bool
	RegisteredAt int64
}

type OverlapInfo struct {
	DocumentID string
	OldVersion uint64
	NewVersion uint64
	StartsAt   int64
	EndsAt     int64
}

type RotationStats struct {
	Documents      int
	Versions       int
	ActiveMethods  int
	RetiredMethods int
	Overlapping    int
	Deactivated    int
}

const snapshotMagic = "gsb/batch66-go-safety-auth-06/did-verification-rotation"
const snapshotFormatVersion = 1

type methodRecord struct {
	spec         MethodSpec
	version      uint64
	registeredAt int64
	retired      bool
}

type versionRecord struct {
	number      uint64
	digest      string
	predecessor string
	publishedAt int64
	methods     []*methodRecord
}

type overlapWindow struct {
	oldVersion uint64
	newVersion uint64
	startsAt   int64
	endsAt     int64
}

type documentState struct {
	id          string
	deactivated bool
	versions    []*versionRecord
	methods     map[string]*methodRecord
	overlap     *overlapWindow
}

type snapshotFile struct {
	Magic     string             `json:"magic"`
	Version   int                `json:"version"`
	Tick      int64              `json:"tick"`
	Documents []documentSnapshot `json:"documents"`
}

type documentSnapshot struct {
	ID          string            `json:"id"`
	Deactivated bool              `json:"deactivated"`
	Versions    []versionSnapshot `json:"versions"`
	Overlap     *overlapSnapshot  `json:"overlap,omitempty"`
}

type versionSnapshot struct {
	Number      uint64           `json:"number"`
	Digest      string           `json:"digest"`
	Predecessor string           `json:"predecessor"`
	PublishedAt int64            `json:"published_at"`
	Methods     []methodSnapshot `json:"methods"`
}

type methodSnapshot struct {
	MethodID     string    `json:"method_id"`
	KeyMaterial  string    `json:"key_material"`
	Purposes     []Purpose `json:"purposes"`
	NotBefore    int64     `json:"not_before"`
	NotAfter     int64     `json:"not_after"`
	Version      uint64    `json:"version"`
	RegisteredAt int64     `json:"registered_at"`
	Retired      bool      `json:"retired"`
}

type overlapSnapshot struct {
	OldVersion uint64 `json:"old_version"`
	NewVersion uint64 `json:"new_version"`
	StartsAt   int64  `json:"starts_at"`
	EndsAt     int64  `json:"ends_at"`
}

func nonBlank(value string) bool { return strings.TrimSpace(value) != "" }

func isKnownPurpose(purpose Purpose) bool {
	switch purpose {
	case PurposeAuthentication, PurposeAssertion, PurposeKeyAgreement, PurposeCapabilityInvoke:
		return true
	default:
		return false
	}
}

func isVerifiablePurpose(purpose Purpose) bool {
	switch purpose {
	case PurposeAuthentication, PurposeAssertion, PurposeCapabilityInvoke:
		return true
	default:
		return false
	}
}

func validateMethodSpec(spec MethodSpec) error {
	if !nonBlank(spec.MethodID) || !nonBlank(spec.KeyMaterial) {
		return ErrInvalidRequest
	}
	if len(spec.Purposes) == 0 {
		return ErrInvalidRequest
	}
	for _, purpose := range spec.Purposes {
		if !isKnownPurpose(purpose) {
			return ErrInvalidRequest
		}
	}
	if spec.NotBefore < 0 {
		return ErrInvalidRequest
	}
	return nil
}

func cloneMethodSpec(spec MethodSpec) MethodSpec {
	spec.Purposes = append([]Purpose(nil), spec.Purposes...)
	return spec
}

func purposeContains(purposes []Purpose, wanted Purpose) bool {
	for _, purpose := range purposes {
		if purpose == wanted {
			return true
		}
	}
	return false
}

func overlapContains(window *overlapWindow, at int64) bool {
	return window != nil && at >= window.startsAt && at < window.endsAt
}

type digestMethod struct {
	MethodID    string    `json:"method_id"`
	KeyMaterial string    `json:"key_material"`
	Purposes    []Purpose `json:"purposes"`
	NotBefore   int64     `json:"not_before"`
	NotAfter    int64     `json:"not_after"`
}

type digestEnvelope struct {
	Domain      string         `json:"domain"`
	DocumentID  string         `json:"document_id"`
	Version     uint64         `json:"version"`
	Predecessor string         `json:"predecessor"`
	PublishedAt int64          `json:"published_at"`
	Methods     []digestMethod `json:"methods"`
}

func computeVersionDigest(documentID string, version uint64, predecessor string, publishedAt int64, methods []MethodSpec) string {
	digestMethods := make([]digestMethod, 0, len(methods))
	for _, spec := range methods {
		digestMethods = append(digestMethods, digestMethod{
			MethodID:    spec.MethodID,
			KeyMaterial: spec.KeyMaterial,
			Purposes:    append([]Purpose(nil), spec.Purposes...),
			NotBefore:   spec.NotBefore,
			NotAfter:    spec.NotAfter,
		})
	}
	payload := digestEnvelope{
		Domain:      "did-verification-rotation-v1",
		DocumentID:  documentID,
		Version:     version,
		Predecessor: predecessor,
		PublishedAt: publishedAt,
		Methods:     digestMethods,
	}
	raw, _ := json.Marshal(payload)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

type DidVerificationRotation struct {
	cfg           RotationConfig
	tick          int64
	mu            sync.Mutex
	documents     map[string]*documentState
	documentOrder []string
}

func NewDidVerificationRotation(cfg RotationConfig) *DidVerificationRotation {
	return &DidVerificationRotation{cfg: cfg, documents: make(map[string]*documentState)}
}

func (r *DidVerificationRotation) Config() RotationConfig {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.cfg
}

func (r *DidVerificationRotation) SetTick(tick int64) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if tick < r.tick {
		return ErrInvalidRequest
	}
	r.tick = tick
	return nil
}

func (r *DidVerificationRotation) Tick() int64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.tick
}

func (r *DidVerificationRotation) PublishVersion(documentID string, version uint64, predecessorDigest string, methods []MethodSpec) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if !nonBlank(documentID) || version == 0 {
		return "", ErrInvalidRequest
	}

	document, exists := r.documents[documentID]
	if exists && document.deactivated {
		return "", ErrDocumentDeactivated
	}

	if !exists {
		if version != 1 {
			if predecessorDigest == "" {
				return "", ErrVersionOrder
			}
			return "", ErrDocumentNotFound
		}
		if predecessorDigest != "" {
			return "", ErrPredecessorMismatch
		}
	} else {
		latest := document.versions[len(document.versions)-1]
		if version != latest.number+1 {
			return "", ErrVersionOrder
		}
		if predecessorDigest != latest.digest {
			return "", ErrPredecessorMismatch
		}
	}

	for _, spec := range methods {
		if err := validateMethodSpec(spec); err != nil {
			return "", err
		}
	}

	batchIDs := make(map[string]struct{}, len(methods))
	records := make([]*methodRecord, 0, len(methods))
	for _, spec := range methods {
		methodID := spec.MethodID
		if document != nil {
			if _, duplicate := document.methods[methodID]; duplicate {
				return "", ErrDuplicateMethod
			}
		}
		if _, duplicate := batchIDs[methodID]; duplicate {
			return "", ErrDuplicateMethod
		}
		batchIDs[methodID] = struct{}{}
		records = append(records, &methodRecord{
			spec:         cloneMethodSpec(spec),
			version:      version,
			registeredAt: r.tick,
		})
	}

	if document == nil {
		document = &documentState{id: documentID, methods: make(map[string]*methodRecord)}
		r.documents[documentID] = document
		r.documentOrder = append(r.documentOrder, documentID)
	}

	digest := computeVersionDigest(documentID, version, predecessorDigest, r.tick, methods)
	versionRecord := &versionRecord{
		number:      version,
		digest:      digest,
		predecessor: predecessorDigest,
		publishedAt: r.tick,
		methods:     records,
	}
	document.versions = append(document.versions, versionRecord)
	for _, record := range records {
		document.methods[record.spec.MethodID] = record
	}

	if len(document.versions) >= 2 {
		previous := document.versions[len(document.versions)-2]
		document.overlap = &overlapWindow{
			oldVersion: previous.number,
			newVersion: version,
			startsAt:   r.tick,
			endsAt:     r.tick + r.cfg.OverlapTicks,
		}
	}

	return digest, nil
}

func (r *DidVerificationRotation) AddMethod(documentID string, version uint64, spec MethodSpec) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if !nonBlank(documentID) {
		return ErrInvalidRequest
	}
	document, exists := r.documents[documentID]
	if !exists {
		return ErrDocumentNotFound
	}
	if document.deactivated {
		return ErrDocumentDeactivated
	}

	latest := document.versions[len(document.versions)-1]
	if version != latest.number {
		return ErrNotLatestVersion
	}
	if err := validateMethodSpec(spec); err != nil {
		return err
	}
	if _, exists := document.methods[spec.MethodID]; exists {
		return ErrDuplicateMethod
	}

	record := &methodRecord{
		spec:         cloneMethodSpec(spec),
		version:      latest.number,
		registeredAt: r.tick,
	}
	latest.methods = append(latest.methods, record)
	document.methods[spec.MethodID] = record
	return nil
}

func (r *DidVerificationRotation) AddPurpose(documentID, methodID string, purpose Purpose) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if !nonBlank(documentID) || !nonBlank(methodID) {
		return ErrInvalidRequest
	}
	document, exists := r.documents[documentID]
	if !exists {
		return ErrDocumentNotFound
	}
	if document.deactivated {
		return ErrDocumentDeactivated
	}
	method, exists := document.methods[methodID]
	if !exists {
		return ErrMethodNotFound
	}
	latest := document.versions[len(document.versions)-1]
	if method.version != latest.number {
		return ErrNotLatestVersion
	}
	if !isKnownPurpose(purpose) {
		return ErrInvalidRequest
	}
	if purposeContains(method.spec.Purposes, purpose) {
		return ErrPurposeExists
	}
	method.spec.Purposes = append(method.spec.Purposes, purpose)
	return nil
}

func (r *DidVerificationRotation) RetireMethod(documentID, methodID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if !nonBlank(documentID) || !nonBlank(methodID) {
		return ErrInvalidRequest
	}
	document, exists := r.documents[documentID]
	if !exists {
		return ErrDocumentNotFound
	}
	if document.deactivated {
		return ErrDocumentDeactivated
	}
	method, exists := document.methods[methodID]
	if !exists {
		return ErrMethodNotFound
	}
	if method.retired {
		return ErrMethodRetired
	}
	method.retired = true
	return nil
}

func (r *DidVerificationRotation) DeactivateDocument(documentID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if !nonBlank(documentID) {
		return ErrInvalidRequest
	}
	document, exists := r.documents[documentID]
	if !exists {
		return ErrDocumentNotFound
	}
	if document.deactivated {
		return ErrDocumentDeactivated
	}
	document.deactivated = true
	return nil
}

func methodView(document *documentState, version *versionRecord, method *methodRecord) VerificationMethod {
	predecessor := ""
	if version != nil {
		predecessor = version.predecessor
	}
	return VerificationMethod{
		MethodID:     method.spec.MethodID,
		DocumentID:   document.id,
		Version:      method.version,
		KeyMaterial:  method.spec.KeyMaterial,
		Purposes:     append([]Purpose(nil), method.spec.Purposes...),
		NotBefore:    method.spec.NotBefore,
		NotAfter:     method.spec.NotAfter,
		Predecessor:  predecessor,
		Retired:      method.retired,
		RegisteredAt: method.registeredAt,
	}
}

func (r *DidVerificationRotation) resolveLocked(documentID, methodID string, at int64) (VerificationMethod, error) {
	if !nonBlank(documentID) || !nonBlank(methodID) {
		return VerificationMethod{}, ErrInvalidRequest
	}
	if at < 0 || at > r.tick {
		return VerificationMethod{}, ErrInvalidRequest
	}

	document := r.documents[documentID]
	if document == nil {
		return VerificationMethod{}, ErrDocumentNotFound
	}
	method := document.methods[methodID]
	if method == nil {
		return VerificationMethod{}, ErrMethodNotFound
	}
	if document.deactivated {
		return VerificationMethod{}, ErrDocumentDeactivated
	}
	if method.retired {
		return VerificationMethod{}, ErrMethodRetired
	}
	if at < method.spec.NotBefore {
		return VerificationMethod{}, ErrMethodNotYetValid
	}
	if method.spec.NotAfter != 0 && at >= method.spec.NotAfter {
		return VerificationMethod{}, ErrMethodExpired
	}

	latest := document.versions[len(document.versions)-1]
	if method.version != latest.number {
		previousIndex := len(document.versions) - 2
		isPrevious := previousIndex >= 0 && method.version == document.versions[previousIndex].number
		if !isPrevious || !overlapContains(document.overlap, at) {
			return VerificationMethod{}, ErrMethodNotInOverlap
		}
	}

	var version *versionRecord
	for _, candidate := range document.versions {
		if candidate.number == method.version {
			version = candidate
			break
		}
	}
	return methodView(document, version, method), nil
}

func (r *DidVerificationRotation) ResolveMethod(documentID, methodID string, at int64) (VerificationMethod, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.resolveLocked(documentID, methodID, at)
}

func (r *DidVerificationRotation) VerifySignature(documentID, methodID string, purpose Purpose, keyMaterial string, at int64) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	method, err := r.resolveLocked(documentID, methodID, at)
	if err != nil {
		return err
	}
	if !isVerifiablePurpose(purpose) || !purposeContains(method.Purposes, purpose) {
		return ErrPurposeMismatch
	}
	if method.KeyMaterial != keyMaterial {
		return ErrKeyMismatch
	}
	return nil
}

func (r *DidVerificationRotation) Overlap(documentID string) (OverlapInfo, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	document := r.documents[documentID]
	if document == nil || document.overlap == nil {
		return OverlapInfo{}, false
	}
	return OverlapInfo{
		DocumentID: document.id,
		OldVersion: document.overlap.oldVersion,
		NewVersion: document.overlap.newVersion,
		StartsAt:   document.overlap.startsAt,
		EndsAt:     document.overlap.endsAt,
	}, true
}

func (r *DidVerificationRotation) Stats() RotationStats {
	r.mu.Lock()
	defer r.mu.Unlock()

	stats := RotationStats{Documents: len(r.documents)}
	for _, document := range r.documents {
		stats.Versions += len(document.versions)
		if document.deactivated {
			stats.Deactivated++
		}
		for _, method := range document.methods {
			if method.retired {
				stats.RetiredMethods++
			}
		}
		if document.deactivated {
			continue
		}

		latest := document.versions[len(document.versions)-1]
		for _, method := range latest.methods {
			if !method.retired {
				stats.ActiveMethods++
			}
		}

		if len(document.versions) >= 2 && overlapContains(document.overlap, r.tick) {
			previous := document.versions[len(document.versions)-2]
			for _, method := range previous.methods {
				if !method.retired {
					stats.Overlapping++
				}
			}
		}
	}
	return stats
}

func (r *DidVerificationRotation) Snapshot() ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	snapshot := snapshotFile{
		Magic:     snapshotMagic,
		Version:   snapshotFormatVersion,
		Tick:      r.tick,
		Documents: make([]documentSnapshot, 0, len(r.documentOrder)),
	}

	for _, documentID := range r.documentOrder {
		document := r.documents[documentID]
		entry := documentSnapshot{
			ID:          document.id,
			Deactivated: document.deactivated,
			Versions:    make([]versionSnapshot, 0, len(document.versions)),
		}
		for _, version := range document.versions {
			versionEntry := versionSnapshot{
				Number:      version.number,
				Digest:      version.digest,
				Predecessor: version.predecessor,
				PublishedAt: version.publishedAt,
				Methods:     make([]methodSnapshot, 0, len(version.methods)),
			}
			for _, method := range version.methods {
				versionEntry.Methods = append(versionEntry.Methods, methodSnapshot{
					MethodID:     method.spec.MethodID,
					KeyMaterial:  method.spec.KeyMaterial,
					Purposes:     append([]Purpose(nil), method.spec.Purposes...),
					NotBefore:    method.spec.NotBefore,
					NotAfter:     method.spec.NotAfter,
					Version:      method.version,
					RegisteredAt: method.registeredAt,
					Retired:      method.retired,
				})
			}
			entry.Versions = append(entry.Versions, versionEntry)
		}
		if document.overlap != nil {
			entry.Overlap = &overlapSnapshot{
				OldVersion: document.overlap.oldVersion,
				NewVersion: document.overlap.newVersion,
				StartsAt:   document.overlap.startsAt,
				EndsAt:     document.overlap.endsAt,
			}
		}
		snapshot.Documents = append(snapshot.Documents, entry)
	}

	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, ErrBadSnapshot
	}
	return data, nil
}

func buildSnapshotState(snapshot *snapshotFile) (map[string]*documentState, []string, error) {
	if snapshot.Tick < 0 {
		return nil, nil, errors.New("negative snapshot clock")
	}

	documents := make(map[string]*documentState, len(snapshot.Documents))
	order := make([]string, 0, len(snapshot.Documents))
	for _, entry := range snapshot.Documents {
		if !nonBlank(entry.ID) {
			return nil, nil, errors.New("blank snapshot document")
		}
		if _, duplicate := documents[entry.ID]; duplicate {
			return nil, nil, errors.New("duplicate snapshot document")
		}
		if len(entry.Versions) == 0 {
			return nil, nil, errors.New("snapshot document without versions")
		}

		document := &documentState{id: entry.ID, deactivated: entry.Deactivated, methods: make(map[string]*methodRecord)}
		var previousDigest string
		for index, versionEntry := range entry.Versions {
			expectedVersion := uint64(index + 1)
			if versionEntry.Number != expectedVersion || versionEntry.Digest == "" {
				return nil, nil, errors.New("invalid snapshot version chain")
			}
			if index == 0 {
				if versionEntry.Predecessor != "" {
					return nil, nil, errors.New("invalid first snapshot predecessor")
				}
			} else if versionEntry.Predecessor != previousDigest {
				return nil, nil, errors.New("snapshot predecessor mismatch")
			}
			if versionEntry.PublishedAt < 0 || versionEntry.PublishedAt > snapshot.Tick {
				return nil, nil, errors.New("invalid snapshot publication time")
			}

			version := &versionRecord{
				number:      versionEntry.Number,
				digest:      versionEntry.Digest,
				predecessor: versionEntry.Predecessor,
				publishedAt: versionEntry.PublishedAt,
				methods:     make([]*methodRecord, 0, len(versionEntry.Methods)),
			}
			batchMethods := make(map[string]struct{}, len(versionEntry.Methods))
			for _, methodEntry := range versionEntry.Methods {
				spec := MethodSpec{
					MethodID:    methodEntry.MethodID,
					KeyMaterial: methodEntry.KeyMaterial,
					Purposes:    append([]Purpose(nil), methodEntry.Purposes...),
					NotBefore:   methodEntry.NotBefore,
					NotAfter:    methodEntry.NotAfter,
				}
				if err := validateMethodSpec(spec); err != nil {
					return nil, nil, err
				}
				if methodEntry.Version != versionEntry.Number {
					return nil, nil, errors.New("snapshot method version mismatch")
				}
				if _, exists := document.methods[spec.MethodID]; exists {
					return nil, nil, errors.New("duplicate snapshot method")
				}
				if _, exists := batchMethods[spec.MethodID]; exists {
					return nil, nil, errors.New("duplicate snapshot version method")
				}
				if methodEntry.RegisteredAt < 0 || methodEntry.RegisteredAt > snapshot.Tick {
					return nil, nil, errors.New("invalid snapshot registration time")
				}

				record := &methodRecord{
					spec:         spec,
					version:      versionEntry.Number,
					registeredAt: methodEntry.RegisteredAt,
					retired:      methodEntry.Retired,
				}
				version.methods = append(version.methods, record)
				document.methods[spec.MethodID] = record
				batchMethods[spec.MethodID] = struct{}{}
			}
			document.versions = append(document.versions, version)
			previousDigest = versionEntry.Digest
		}

		if len(document.versions) >= 2 {
			if entry.Overlap == nil {
				return nil, nil, errors.New("missing snapshot overlap")
			}
			expectedOld := document.versions[len(document.versions)-2].number
			expectedNew := document.versions[len(document.versions)-1].number
			overlap := entry.Overlap
			if overlap.OldVersion != expectedOld || overlap.NewVersion != expectedNew ||
				overlap.StartsAt != document.versions[len(document.versions)-1].publishedAt {
				return nil, nil, errors.New("invalid snapshot overlap")
			}
			document.overlap = &overlapWindow{
				oldVersion: overlap.OldVersion,
				newVersion: overlap.NewVersion,
				startsAt:   overlap.StartsAt,
				endsAt:     overlap.EndsAt,
			}
		} else if entry.Overlap != nil {
			return nil, nil, errors.New("unexpected snapshot overlap")
		}

		documents[entry.ID] = document
		order = append(order, entry.ID)
	}
	return documents, order, nil
}

func (r *DidVerificationRotation) Restore(data []byte) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if len(strings.TrimSpace(string(data))) == 0 {
		return ErrBadSnapshot
	}

	var snapshot snapshotFile
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if snapshot.Magic != snapshotMagic || snapshot.Version != snapshotFormatVersion {
		return ErrBadSnapshot
	}

	documents, order, err := buildSnapshotState(&snapshot)
	if err != nil {
		return ErrBadSnapshot
	}

	r.documents = documents
	r.documentOrder = order
	r.tick = snapshot.Tick
	return nil
}
