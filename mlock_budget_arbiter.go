package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering users and processes, locking pages and
// restoring accounting state.
var (
	ErrInvalidRequest  = errors.New("invalid mlock request")
	ErrUserExists      = errors.New("user already registered")
	ErrUserNotFound    = errors.New("user not found")
	ErrProcessExists   = errors.New("process already registered")
	ErrProcessNotFound = errors.New("process not found")
	ErrPageLocked      = errors.New("page already locked")
	ErrProcessBudget   = errors.New("process lock budget exhausted")
	ErrUserBudget      = errors.New("user lock budget exhausted")
	ErrBadSnapshot     = errors.New("malformed mlock snapshot")
)

// DefaultPageSize is used when MlockConfig carries a non-positive page size.
const DefaultPageSize = 4096

// MlockConfig carries the accounting page size.
type MlockConfig struct {
	PageSize int `json:"page_size"`
}

// UserInfo is one registered user and its lock budget.
type UserInfo struct {
	UserID      string `json:"user_id"`
	LimitBytes  int    `json:"limit_bytes"`
	LockedBytes int    `json:"locked_bytes"`
}

// ProcessInfo is one registered process and its lock budget.
type ProcessInfo struct {
	ProcessID   string `json:"process_id"`
	UserID      string `json:"user_id"`
	LimitBytes  int    `json:"limit_bytes"`
	LockedBytes int    `json:"locked_bytes"`
	ParentID    string `json:"parent_id"`
}

// LockResult reports one committed page lock request.
type LockResult struct {
	ProcessID   string `json:"process_id"`
	UserID      string `json:"user_id"`
	Pages       int    `json:"pages"`
	LockedBytes int    `json:"locked_bytes"`
	ProcessUsed int    `json:"process_used"`
	UserUsed    int    `json:"user_used"`
}

// UnlockResult reports one page unlock request.
type UnlockResult struct {
	ProcessID     string `json:"process_id"`
	ReleasedPages int    `json:"released_pages"`
	ReleasedBytes int    `json:"released_bytes"`
	ProcessUsed   int    `json:"process_used"`
	UserUsed      int    `json:"user_used"`
}

// UserUsage reports one user's budget and current locked bytes.
type UserUsage struct {
	UserID      string `json:"user_id"`
	LimitBytes  int    `json:"limit_bytes"`
	LockedBytes int    `json:"locked_bytes"`
	Processes   int    `json:"processes"`
}

// ProcessUsage reports one process's budget, pages and locked bytes.
type ProcessUsage struct {
	ProcessID   string `json:"process_id"`
	UserID      string `json:"user_id"`
	LimitBytes  int    `json:"limit_bytes"`
	LockedBytes int    `json:"locked_bytes"`
	Pages       int    `json:"pages"`
}

// MlockStats reports global occupancy.
type MlockStats struct {
	Users       int `json:"users"`
	Processes   int `json:"processes"`
	LockedPages int `json:"locked_pages"`
	LockedBytes int `json:"locked_bytes"`
}

// MlockBudgetArbiter owns users, processes, page locks and the two level byte
// budgets.
type MlockBudgetArbiter struct {
	cfg MlockConfig
	mu  sync.Mutex
}

// NewMlockBudgetArbiter builds an empty arbiter with the given page size.
func NewMlockBudgetArbiter(cfg MlockConfig) *MlockBudgetArbiter {
	return &MlockBudgetArbiter{cfg: cfg}
}

// Config returns the effective page size in force.
func (m *MlockBudgetArbiter) Config() MlockConfig {
	return m.cfg
}

// RegisterUser adds one user with a byte budget.
func (m *MlockBudgetArbiter) RegisterUser(userID string, limitBytes int) (UserInfo, error) {
	return UserInfo{}, errNotImplemented
}

// RegisterProcess adds one process owned by an existing user.
func (m *MlockBudgetArbiter) RegisterProcess(processID, userID string, limitBytes int) (ProcessInfo, error) {
	return ProcessInfo{}, errNotImplemented
}

// ForkProcess derives a child process that inherits the parent's locked pages
// and process budget.
func (m *MlockBudgetArbiter) ForkProcess(parentID, childID string) (ProcessInfo, error) {
	return ProcessInfo{}, errNotImplemented
}

// Lock locks every page of one request or rejects the whole request.
func (m *MlockBudgetArbiter) Lock(processID string, pageIDs []string) (LockResult, error) {
	return LockResult{}, errNotImplemented
}

// Unlock releases the listed pages. Releasing an unlocked page is a no-op.
func (m *MlockBudgetArbiter) Unlock(processID string, pageIDs []string) (UnlockResult, error) {
	return UnlockResult{}, errNotImplemented
}

// ExecImage keeps the process locks across an image replacement.
func (m *MlockBudgetArbiter) ExecImage(processID string) (ProcessInfo, error) {
	return ProcessInfo{}, errNotImplemented
}

// SwitchUser changes the user charged for future locks of one process.
func (m *MlockBudgetArbiter) SwitchUser(processID, userID string) error {
	return errNotImplemented
}

// UserUsage reports one user's budget and locked bytes.
func (m *MlockBudgetArbiter) UserUsage(userID string) (UserUsage, error) {
	return UserUsage{}, errNotImplemented
}

// ProcessUsage reports one process's budget, pages and locked bytes.
func (m *MlockBudgetArbiter) ProcessUsage(processID string) (ProcessUsage, error) {
	return ProcessUsage{}, errNotImplemented
}

// ExitProcess releases every lock of one process and returns the freed bytes.
func (m *MlockBudgetArbiter) ExitProcess(processID string) (int, error) {
	return 0, errNotImplemented
}

// PageState reports whether one page is locked by one process.
func (m *MlockBudgetArbiter) PageState(processID, pageID string) (bool, error) {
	return false, errNotImplemented
}

// Stats reports users, processes, locked pages and locked bytes.
func (m *MlockBudgetArbiter) Stats() MlockStats {
	return MlockStats{}
}

// Snapshot exports users, processes, locks and both budget dimensions.
func (m *MlockBudgetArbiter) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole state from a snapshot.
func (m *MlockBudgetArbiter) Restore(data []byte) error {
	return errNotImplemented
}
