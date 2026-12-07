package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while publishing document versions and resolving
// verification methods.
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

// Purpose names one allowed use of a verification method.
type Purpose string

const (
	// PurposeAuthentication marks a method that may authenticate a signer.
	PurposeAuthentication Purpose = "authentication"
	// PurposeAssertion marks a method that may sign assertions.
	PurposeAssertion Purpose = "assertion"
	// PurposeKeyAgreement marks a method that may only negotiate keys.
	PurposeKeyAgreement Purpose = "keyAgreement"
	// PurposeCapabilityInvoke marks a method that may invoke capabilities.
	PurposeCapabilityInvoke Purpose = "capabilityInvocation"
)

// RotationConfig carries the overlap window applied when a new document
// version replaces the previous one.
type RotationConfig struct {
	OverlapTicks int64
}

// MethodSpec is the registration form of one verification method.
type MethodSpec struct {
	MethodID    string
	KeyMaterial string
	Purposes    []Purpose
	NotBefore   int64
	NotAfter    int64
}

// VerificationMethod is a stored verification method together with the
// version anchor it was registered under.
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

// OverlapInfo describes the live overlap window between two document
// versions.
type OverlapInfo struct {
	DocumentID string
	OldVersion uint64
	NewVersion uint64
	StartsAt   int64
	EndsAt     int64
}

// RotationStats reports document, version and method counts.
type RotationStats struct {
	Documents      int
	Versions       int
	ActiveMethods  int
	RetiredMethods int
	Overlapping    int
	Deactivated    int
}

// DidVerificationRotation owns document versions, their verification methods
// and the overlap windows between consecutive versions.
type DidVerificationRotation struct {
	cfg  RotationConfig
	tick int64
	mu   sync.Mutex
}

// NewDidVerificationRotation builds an empty rotation registry.
func NewDidVerificationRotation(cfg RotationConfig) *DidVerificationRotation {
	return &DidVerificationRotation{cfg: cfg}
}

// Config returns the overlap window the registry was built with.
func (r *DidVerificationRotation) Config() RotationConfig {
	return r.cfg
}

// SetTick moves the logical clock forward. Moving it backwards is rejected.
func (r *DidVerificationRotation) SetTick(tick int64) error {
	return errNotImplemented
}

// Tick returns the current logical clock.
func (r *DidVerificationRotation) Tick() int64 {
	return r.tick
}

// PublishVersion publishes one document version and returns the digest that
// binds it to the next version.
func (r *DidVerificationRotation) PublishVersion(docID string, version uint64, predecessorDigest string, methods []MethodSpec) (string, error) {
	return "", errNotImplemented
}

// AddMethod registers one verification method under the latest document
// version.
func (r *DidVerificationRotation) AddMethod(docID string, version uint64, spec MethodSpec) error {
	return errNotImplemented
}

// AddPurpose binds one additional purpose to a method of the latest version.
func (r *DidVerificationRotation) AddPurpose(docID, methodID string, purpose Purpose) error {
	return errNotImplemented
}

// RetireMethod retires one verification method immediately.
func (r *DidVerificationRotation) RetireMethod(docID, methodID string) error {
	return errNotImplemented
}

// DeactivateDocument moves a document into the terminal deactivated state.
func (r *DidVerificationRotation) DeactivateDocument(docID string) error {
	return errNotImplemented
}

// ResolveMethod returns the method as usable at the given instant.
func (r *DidVerificationRotation) ResolveMethod(docID, methodID string, at int64) (VerificationMethod, error) {
	return VerificationMethod{}, errNotImplemented
}

// VerifySignature checks that a signature purpose and key material match the
// method resolved for the given document.
func (r *DidVerificationRotation) VerifySignature(docID, methodID string, purpose Purpose, keyMaterial string, at int64) error {
	return errNotImplemented
}

// Overlap reports the live overlap window of the latest version transition.
func (r *DidVerificationRotation) Overlap(docID string) (OverlapInfo, bool) {
	return OverlapInfo{}, false
}

// Stats reports document, version and method counts.
func (r *DidVerificationRotation) Stats() RotationStats {
	return RotationStats{}
}

// Snapshot exports versions, methods, overlap windows, retired and
// deactivated markers plus the logical clock.
func (r *DidVerificationRotation) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole registry state from a snapshot.
func (r *DidVerificationRotation) Restore(data []byte) error {
	return errNotImplemented
}
