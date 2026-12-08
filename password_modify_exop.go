package task

import (
	"encoding/json"
	"errors"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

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
	cfg      ExopConfig
	now      time.Time
	mu       sync.Mutex
	subjects map[string]*subjectState
	policies map[string]PasswordPolicy
	applied  map[string]ModifyResult
	stats    ExopStats
}

type subjectState struct {
	password   string
	generation int
	policyRef  string
	updatedAt  time.Time
}

// NewPasswordModifyExop builds an empty directory with the given bound.
func NewPasswordModifyExop(cfg ExopConfig) *PasswordModifyExop {
	return &PasswordModifyExop{
		cfg:      cfg,
		now:      time.Now(),
		subjects: make(map[string]*subjectState),
		policies: make(map[string]PasswordPolicy),
		applied:  make(map[string]ModifyResult),
	}
}

// Config returns the limits the directory was built with.
func (m *PasswordModifyExop) Config() ExopConfig {
	return m.cfg
}

// SetNow moves the module clock used for update timestamps.
func (m *PasswordModifyExop) SetNow(now time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.now = now
}

// CreateSubject adds one subject with an initial credential.
func (m *PasswordModifyExop) CreateSubject(subject, password string) error {
	if subject == "" || password == "" {
		return ErrInvalidModifyRequest
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.subjects[subject]; ok {
		return ErrSubjectExists
	}
	m.subjects[subject] = &subjectState{
		password:   password,
		generation: 1,
		updatedAt:  m.now,
	}
	return nil
}

// DefinePolicy adds one password policy.
func (m *PasswordModifyExop) DefinePolicy(policy PasswordPolicy) error {
	if policy.Name == "" || policy.MinLength <= 0 {
		return ErrInvalidPolicy
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.policies[policy.Name]; ok {
		return ErrPolicyExists
	}
	if m.cfg.MaxPolicies > 0 && len(m.policies) >= m.cfg.MaxPolicies {
		return ErrPolicyBudget
	}
	m.policies[policy.Name] = policy
	return nil
}

// RetirePolicy removes one password policy.
func (m *PasswordModifyExop) RetirePolicy(name string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.policies[name]; !ok {
		return ErrPolicyNotFound
	}
	delete(m.policies, name)
	return nil
}

// Policy returns one defined policy.
func (m *PasswordModifyExop) Policy(name string) (PasswordPolicy, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	policy, ok := m.policies[name]
	return policy, ok
}

// Modify applies one password modify request.
func (m *PasswordModifyExop) Modify(req PasswordModifyRequest) (ModifyResult, error) {
	if req.Subject == "" || req.RequestID == "" || req.NewPassword == "" {
		return ModifyResult{}, ErrInvalidModifyRequest
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if result, ok := m.applied[req.RequestID]; ok {
		return result, nil
	}
	state, ok := m.subjects[req.Subject]
	if !ok {
		m.stats.Rejected++
		return ModifyResult{}, ErrUnknownSubject
	}
	if req.OldPassword == "" {
		m.stats.Rejected++
		m.stats.ProofFailures++
		return ModifyResult{}, ErrMissingProof
	}
	if req.OldPassword != state.password {
		m.stats.Rejected++
		m.stats.ProofFailures++
		return ModifyResult{}, ErrOldPasswordMismatch
	}
	policy, ok := m.policies[req.PolicyRef]
	if req.PolicyRef == "" || !ok {
		m.stats.Rejected++
		return ModifyResult{}, ErrPolicyNotFound
	}
	if !policyAccepts(policy, req.NewPassword) {
		m.stats.Rejected++
		return ModifyResult{}, ErrPolicyViolation
	}
	if req.NewPassword == state.password {
		m.stats.Rejected++
		return ModifyResult{}, ErrPasswordReused
	}
	state.password = req.NewPassword
	state.generation++
	state.policyRef = req.PolicyRef
	state.updatedAt = m.now
	result := ModifyResult{
		Subject:    req.Subject,
		RequestID:  req.RequestID,
		Generation: state.generation,
		UpdatedAt:  state.updatedAt,
		Applied:    true,
	}
	m.applied[req.RequestID] = result
	m.stats.Applied++
	return result, nil
}

func policyAccepts(policy PasswordPolicy, password string) bool {
	if utf8.RuneCountInString(password) < policy.MinLength {
		return false
	}
	var hasUpper, hasDigit, hasSymbol bool
	for _, r := range password {
		switch {
		case unicode.IsUpper(r):
			hasUpper = true
		case unicode.IsDigit(r):
			hasDigit = true
		case unicode.IsPunct(r) || unicode.IsSymbol(r):
			hasSymbol = true
		}
	}
	if policy.RequireUpper && !hasUpper {
		return false
	}
	if policy.RequireDigit && !hasDigit {
		return false
	}
	if policy.RequireSymbol && !hasSymbol {
		return false
	}
	return true
}

// Verify reports whether the password currently stored for a subject matches.
func (m *PasswordModifyExop) Verify(subject, password string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	state, ok := m.subjects[subject]
	return ok && state.password == password
}

// Record returns the credential state of one subject.
func (m *PasswordModifyExop) Record(subject string) (PasswordRecord, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	state, ok := m.subjects[subject]
	if !ok {
		return PasswordRecord{}, false
	}
	return PasswordRecord{
		Subject:    subject,
		Generation: state.generation,
		PolicyRef:  state.policyRef,
		UpdatedAt:  state.updatedAt,
	}, true
}

// Stats reports subjects, policies and modify counters.
func (m *PasswordModifyExop) Stats() ExopStats {
	m.mu.Lock()
	defer m.mu.Unlock()
	stats := m.stats
	stats.Subjects = len(m.subjects)
	stats.Policies = len(m.policies)
	return stats
}

type snapshotState struct {
	Config   ExopConfig                 `json:"config"`
	Now      time.Time                  `json:"now"`
	Subjects map[string]snapshotSubject `json:"subjects"`
	Policies map[string]PasswordPolicy  `json:"policies"`
	Applied  map[string]ModifyResult    `json:"applied"`
	Stats    ExopStats                  `json:"stats"`
}

type snapshotSubject struct {
	Password   string    `json:"password"`
	Generation int       `json:"generation"`
	PolicyRef  string    `json:"policy_ref"`
	UpdatedAt  time.Time `json:"updated_at"`
}

// Snapshot exports subjects, credentials, policies and applied results.
func (m *PasswordModifyExop) Snapshot() ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	snap := snapshotState{
		Config:   m.cfg,
		Now:      m.now,
		Subjects: make(map[string]snapshotSubject, len(m.subjects)),
		Policies: make(map[string]PasswordPolicy, len(m.policies)),
		Applied:  make(map[string]ModifyResult, len(m.applied)),
		Stats:    m.stats,
	}
	for subject, state := range m.subjects {
		snap.Subjects[subject] = snapshotSubject{
			Password:   state.password,
			Generation: state.generation,
			PolicyRef:  state.policyRef,
			UpdatedAt:  state.updatedAt,
		}
	}
	for name, policy := range m.policies {
		snap.Policies[name] = policy
	}
	for id, result := range m.applied {
		snap.Applied[id] = result
	}
	return json.Marshal(snap)
}

// Restore replaces the whole directory state from a snapshot.
func (m *PasswordModifyExop) Restore(data []byte) error {
	var snap snapshotState
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if snap.Subjects == nil || snap.Policies == nil || snap.Applied == nil {
		return ErrBadSnapshot
	}
	subjects := make(map[string]*subjectState, len(snap.Subjects))
	for subject, state := range snap.Subjects {
		if subject == "" || state.Password == "" || state.Generation < 1 {
			return ErrBadSnapshot
		}
		subjects[subject] = &subjectState{
			password:   state.Password,
			generation: state.Generation,
			policyRef:  state.PolicyRef,
			updatedAt:  state.UpdatedAt,
		}
	}
	for name, policy := range snap.Policies {
		if name == "" || policy.Name != name || policy.MinLength <= 0 {
			return ErrBadSnapshot
		}
	}
	for id, result := range snap.Applied {
		if id == "" || !result.Applied {
			return ErrBadSnapshot
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.cfg = snap.Config
	m.now = snap.Now
	m.subjects = subjects
	m.policies = snap.Policies
	m.applied = snap.Applied
	m.stats = snap.Stats
	return nil
}
