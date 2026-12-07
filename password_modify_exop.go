package task

import (
	"errors"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while creating subjects, defining policies and applying
// password modify requests.
var (
	ErrInvalidModifyRequest = errors.New("invalid password modify request")
	ErrInvalidPolicy        = errors.New("invalid password policy")
	ErrPolicyExists         = errors.New("password policy already defined")
	ErrPolicyNotFound       = errors.New("password policy not found")
	ErrPolicyBudget         = errors.New("password policy budget exhausted")
	ErrSubjectExists        = errors.New("subject already exists")
	ErrUnknownSubject       = errors.New("subject not found")
	ErrMissingProof         = errors.New("old password proof missing")
	ErrOldPasswordMismatch  = errors.New("old password proof rejected")
	ErrPolicyViolation      = errors.New("new password violates the referenced policy")
	ErrPasswordReused       = errors.New("new password must differ from the old password")
	ErrBadSnapshot          = errors.New("malformed password snapshot")
)

// ExopConfig carries the bound on the number of defined policies. A
// non-positive value means no bound.
type ExopConfig struct {
	MaxPolicies int
}

// PasswordPolicy is one directory policy referenced by a modify request.
type PasswordPolicy struct {
	Name          string
	MinLength     int
	RequireUpper  bool
	RequireDigit  bool
	RequireSymbol bool
}

// PasswordModifyRequest is one password modify operation.
type PasswordModifyRequest struct {
	Subject     string
	RequestID   string
	OldPassword string
	NewPassword string
	PolicyRef   string
}

// PasswordRecord is the stored credential state of one subject.
type PasswordRecord struct {
	Subject    string
	Generation int
	PolicyRef  string
	UpdatedAt  time.Time
}

// ModifyResult reports the outcome of one applied modify request.
type ModifyResult struct {
	Subject    string
	RequestID  string
	Generation int
	UpdatedAt  time.Time
	Applied    bool
}

// ExopStats reports the counters kept for password modify operations.
type ExopStats struct {
	Subjects      int
	Policies      int
	Applied       int
	Rejected      int
	ProofFailures int
}

// PasswordModifyExop verifies the old password proof, checks the new password
// against the referenced policy and replaces the credential atomically.
type PasswordModifyExop struct {
	cfg ExopConfig
	now time.Time
	mu  sync.Mutex
}

// NewPasswordModifyExop builds an empty directory with the given bound.
func NewPasswordModifyExop(cfg ExopConfig) *PasswordModifyExop {
	return &PasswordModifyExop{cfg: cfg}
}

// Config returns the limits the directory was built with.
func (m *PasswordModifyExop) Config() ExopConfig {
	return m.cfg
}

// SetNow moves the module clock used for update timestamps.
func (m *PasswordModifyExop) SetNow(now time.Time) {
	m.now = now
}

// CreateSubject adds one subject with an initial credential.
func (m *PasswordModifyExop) CreateSubject(subject, password string) error {
	return errNotImplemented
}

// DefinePolicy adds one password policy.
func (m *PasswordModifyExop) DefinePolicy(policy PasswordPolicy) error {
	return errNotImplemented
}

// RetirePolicy removes one password policy.
func (m *PasswordModifyExop) RetirePolicy(name string) error {
	return errNotImplemented
}

// Policy returns one defined policy.
func (m *PasswordModifyExop) Policy(name string) (PasswordPolicy, bool) {
	return PasswordPolicy{}, false
}

// Modify applies one password modify request.
func (m *PasswordModifyExop) Modify(req PasswordModifyRequest) (ModifyResult, error) {
	return ModifyResult{}, errNotImplemented
}

// Verify reports whether the password currently stored for a subject matches.
func (m *PasswordModifyExop) Verify(subject, password string) bool {
	return false
}

// Record returns the credential state of one subject.
func (m *PasswordModifyExop) Record(subject string) (PasswordRecord, bool) {
	return PasswordRecord{}, false
}

// Stats reports subjects, policies and modify counters.
func (m *PasswordModifyExop) Stats() ExopStats {
	return ExopStats{}
}

// Snapshot exports subjects, credentials, policies and applied results.
func (m *PasswordModifyExop) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole directory state from a snapshot.
func (m *PasswordModifyExop) Restore(data []byte) error {
	return errNotImplemented
}
