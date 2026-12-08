package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"math"
	"sort"
	"strings"
	"sync"
)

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

const (
	snapshotMagic   = "mlock-budget-arbiter"
	snapshotVersion = 1
)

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

type mlockUser struct {
	id          string
	limitBytes  int
	lockedBytes int
	processes   int
	// pageRefs counts the processes currently charged for each page. The byte
	// ledger is charged once while the first reference is present.
	pageRefs map[string]int
}

type mlockProcess struct {
	id          string
	userID      string
	limitBytes  int
	lockedBytes int
	parentID    string
	// pages maps each locked page to the user that was charged when the page
	// was locked. The charge survives SwitchUser for existing pages.
	pages map[string]string
}

type mlockSnapshot struct {
	Magic     string                 `json:"magic"`
	Version   int                    `json:"version"`
	PageSize  int                    `json:"page_size"`
	Users     []mlockSnapshotUser    `json:"users"`
	Processes []mlockSnapshotProcess `json:"processes"`
}

type mlockSnapshotUser struct {
	UserID      string `json:"user_id"`
	LimitBytes  int    `json:"limit_bytes"`
	LockedBytes int    `json:"locked_bytes"`
	Processes   int    `json:"processes"`
}

type mlockSnapshotProcess struct {
	ProcessID   string              `json:"process_id"`
	UserID      string              `json:"user_id"`
	LimitBytes  int                 `json:"limit_bytes"`
	LockedBytes int                 `json:"locked_bytes"`
	ParentID    string              `json:"parent_id"`
	Pages       []mlockSnapshotPage `json:"pages"`
}

type mlockSnapshotPage struct {
	PageID string `json:"page_id"`
	UserID string `json:"user_id"`
}

// MlockBudgetArbiter owns users, processes, page locks and the two level byte
// budgets.
type MlockBudgetArbiter struct {
	cfg MlockConfig
	mu  sync.Mutex

	users     map[string]*mlockUser
	processes map[string]*mlockProcess
}

// NewMlockBudgetArbiter builds an empty arbiter with the given page size.
func NewMlockBudgetArbiter(cfg MlockConfig) *MlockBudgetArbiter {
	if cfg.PageSize <= 0 {
		cfg.PageSize = DefaultPageSize
	}
	return &MlockBudgetArbiter{
		cfg:       cfg,
		users:     make(map[string]*mlockUser),
		processes: make(map[string]*mlockProcess),
	}
}

// Config returns the effective page size in force.
func (m *MlockBudgetArbiter) Config() MlockConfig {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.cfg
}

// RegisterUser adds one user with a byte budget.
func (m *MlockBudgetArbiter) RegisterUser(userID string, limitBytes int) (UserInfo, error) {
	if !validID(userID) {
		return UserInfo{}, ErrInvalidRequest
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.users[userID]; ok {
		return UserInfo{}, ErrUserExists
	}
	if limitBytes <= 0 {
		return UserInfo{}, ErrInvalidRequest
	}

	user := &mlockUser{
		id:         userID,
		limitBytes: limitBytes,
		pageRefs:   make(map[string]int),
	}
	m.users[userID] = user
	return userInfo(user), nil
}

// RegisterProcess adds one process owned by an existing user.
func (m *MlockBudgetArbiter) RegisterProcess(processID, userID string, limitBytes int) (ProcessInfo, error) {
	if !validID(processID) {
		return ProcessInfo{}, ErrInvalidRequest
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.processes[processID]; ok {
		return ProcessInfo{}, ErrProcessExists
	}
	if !validID(userID) || limitBytes <= 0 {
		return ProcessInfo{}, ErrInvalidRequest
	}
	user, ok := m.users[userID]
	if !ok {
		return ProcessInfo{}, ErrUserNotFound
	}

	process := &mlockProcess{
		id:         processID,
		userID:     userID,
		limitBytes: limitBytes,
		pages:      make(map[string]string),
	}
	m.processes[processID] = process
	user.processes++
	return processInfo(process), nil
}

// ForkProcess derives a child process that inherits the parent's locked pages
// and process budget.
func (m *MlockBudgetArbiter) ForkProcess(parentID, childID string) (ProcessInfo, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	parent, ok := m.processes[parentID]
	if !ok {
		return ProcessInfo{}, ErrProcessNotFound
	}
	if !validID(childID) {
		return ProcessInfo{}, ErrInvalidRequest
	}
	if _, ok := m.processes[childID]; ok {
		return ProcessInfo{}, ErrProcessExists
	}

	child := &mlockProcess{
		id:          childID,
		userID:      parent.userID,
		limitBytes:  parent.limitBytes,
		lockedBytes: parent.lockedBytes,
		parentID:    parent.id,
		pages:       make(map[string]string, len(parent.pages)),
	}
	for pageID, ownerID := range parent.pages {
		child.pages[pageID] = ownerID
		// The inherited page has already been charged to its owner. A second
		// reference only keeps the shared page alive without increasing bytes.
		m.users[ownerID].pageRefs[pageID]++
	}

	m.processes[childID] = child
	m.users[child.userID].processes++
	return processInfo(child), nil
}

// Lock locks every page of one request or rejects the whole request.
func (m *MlockBudgetArbiter) Lock(processID string, pageIDs []string) (LockResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	process, ok := m.processes[processID]
	if !ok {
		return LockResult{}, ErrProcessNotFound
	}
	if err := validateLockPages(pageIDs); err != nil {
		return LockResult{}, err
	}

	for _, pageID := range pageIDs {
		if _, locked := process.pages[pageID]; locked {
			return LockResult{}, ErrPageLocked
		}
	}

	pageSize := int64(m.cfg.PageSize)
	remainingProcess := int64(process.limitBytes) - int64(process.lockedBytes)
	newBytes := int64(len(pageIDs)) * pageSize
	if newBytes > remainingProcess {
		return LockResult{}, ErrProcessBudget
	}

	user := m.users[process.userID]
	var userNewPages []string
	for _, pageID := range pageIDs {
		if user.pageRefs[pageID] == 0 {
			userNewPages = append(userNewPages, pageID)
		}
	}
	remainingUser := int64(user.limitBytes) - int64(user.lockedBytes)
	userNewBytes := int64(len(userNewPages)) * pageSize
	if userNewBytes > remainingUser {
		return LockResult{}, ErrUserBudget
	}

	// All checks succeeded; commit the request as one indivisible state change.
	for _, pageID := range pageIDs {
		process.pages[pageID] = user.id
	}
	process.lockedBytes += int(newBytes)
	for _, pageID := range pageIDs {
		if user.pageRefs[pageID] == 0 {
			user.lockedBytes += m.cfg.PageSize
		}
		user.pageRefs[pageID]++
	}

	return LockResult{
		ProcessID:   process.id,
		UserID:      user.id,
		Pages:       len(pageIDs),
		LockedBytes: int(newBytes),
		ProcessUsed: process.lockedBytes,
		UserUsed:    user.lockedBytes,
	}, nil
}

// Unlock releases the listed pages. Releasing an unlocked page is a no-op.
func (m *MlockBudgetArbiter) Unlock(processID string, pageIDs []string) (UnlockResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	process, ok := m.processes[processID]
	if !ok {
		return UnlockResult{}, ErrProcessNotFound
	}
	if err := validateUnlockPages(pageIDs); err != nil {
		return UnlockResult{}, err
	}

	releasedPages := 0
	for _, pageID := range pageIDs {
		ownerID, locked := process.pages[pageID]
		if !locked {
			continue
		}
		delete(process.pages, pageID)
		process.lockedBytes -= m.cfg.PageSize
		releasedPages++

		owner := m.users[ownerID]
		owner.pageRefs[pageID]--
		if owner.pageRefs[pageID] == 0 {
			delete(owner.pageRefs, pageID)
			owner.lockedBytes -= m.cfg.PageSize
		}
	}

	user := m.users[process.userID]
	return UnlockResult{
		ProcessID:     process.id,
		ReleasedPages: releasedPages,
		ReleasedBytes: releasedPages * m.cfg.PageSize,
		ProcessUsed:   process.lockedBytes,
		UserUsed:      user.lockedBytes,
	}, nil
}

// ExecImage keeps the process locks across an image replacement.
func (m *MlockBudgetArbiter) ExecImage(processID string) (ProcessInfo, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	process, ok := m.processes[processID]
	if !ok {
		return ProcessInfo{}, ErrProcessNotFound
	}
	return processInfo(process), nil
}

// SwitchUser changes the user charged for future locks of one process.
func (m *MlockBudgetArbiter) SwitchUser(processID, userID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	process, ok := m.processes[processID]
	if !ok {
		return ErrProcessNotFound
	}
	if !validID(userID) {
		return ErrInvalidRequest
	}
	user, ok := m.users[userID]
	if !ok {
		return ErrUserNotFound
	}
	if process.userID == userID {
		return nil
	}

	oldUser := m.users[process.userID]
	oldUser.processes--
	user.processes++
	process.userID = userID
	return nil
}

// UserUsage reports one user's budget and locked bytes.
func (m *MlockBudgetArbiter) UserUsage(userID string) (UserUsage, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	user, ok := m.users[userID]
	if !ok {
		return UserUsage{}, ErrUserNotFound
	}
	return UserUsage{
		UserID:      user.id,
		LimitBytes:  user.limitBytes,
		LockedBytes: user.lockedBytes,
		Processes:   user.processes,
	}, nil
}

// ProcessUsage reports one process's budget, pages and locked bytes.
func (m *MlockBudgetArbiter) ProcessUsage(processID string) (ProcessUsage, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	process, ok := m.processes[processID]
	if !ok {
		return ProcessUsage{}, ErrProcessNotFound
	}
	return ProcessUsage{
		ProcessID:   process.id,
		UserID:      process.userID,
		LimitBytes:  process.limitBytes,
		LockedBytes: process.lockedBytes,
		Pages:       len(process.pages),
	}, nil
}

// ExitProcess releases every lock of one process and returns the freed bytes.
func (m *MlockBudgetArbiter) ExitProcess(processID string) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	process, ok := m.processes[processID]
	if !ok {
		return 0, ErrProcessNotFound
	}
	for pageID, ownerID := range process.pages {
		owner := m.users[ownerID]
		owner.pageRefs[pageID]--
		if owner.pageRefs[pageID] == 0 {
			delete(owner.pageRefs, pageID)
			owner.lockedBytes -= m.cfg.PageSize
		}
	}
	process.pages = make(map[string]string)
	freed := process.lockedBytes
	process.lockedBytes = 0
	m.users[process.userID].processes--
	delete(m.processes, processID)
	return freed, nil
}

// PageState reports whether one page is locked by one process.
func (m *MlockBudgetArbiter) PageState(processID, pageID string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	process, ok := m.processes[processID]
	if !ok {
		return false, ErrProcessNotFound
	}
	if !validID(pageID) {
		return false, ErrInvalidRequest
	}
	_, locked := process.pages[pageID]
	return locked, nil
}

// Stats reports users, processes, locked pages and locked bytes.
func (m *MlockBudgetArbiter) Stats() MlockStats {
	m.mu.Lock()
	defer m.mu.Unlock()
	stats := MlockStats{
		Users:     len(m.users),
		Processes: len(m.processes),
	}
	for _, process := range m.processes {
		stats.LockedPages += len(process.pages)
		stats.LockedBytes += process.lockedBytes
	}
	return stats
}

// Snapshot exports users, processes, locks and both budget dimensions.
func (m *MlockBudgetArbiter) Snapshot() ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	snap := mlockSnapshot{
		Magic:     snapshotMagic,
		Version:   snapshotVersion,
		PageSize:  m.cfg.PageSize,
		Users:     make([]mlockSnapshotUser, 0, len(m.users)),
		Processes: make([]mlockSnapshotProcess, 0, len(m.processes)),
	}
	for _, user := range m.users {
		snap.Users = append(snap.Users, mlockSnapshotUser{
			UserID:      user.id,
			LimitBytes:  user.limitBytes,
			LockedBytes: user.lockedBytes,
			Processes:   user.processes,
		})
	}
	for _, process := range m.processes {
		entry := mlockSnapshotProcess{
			ProcessID:   process.id,
			UserID:      process.userID,
			LimitBytes:  process.limitBytes,
			LockedBytes: process.lockedBytes,
			ParentID:    process.parentID,
			Pages:       make([]mlockSnapshotPage, 0, len(process.pages)),
		}
		for pageID, ownerID := range process.pages {
			entry.Pages = append(entry.Pages, mlockSnapshotPage{PageID: pageID, UserID: ownerID})
		}
		snap.Processes = append(snap.Processes, entry)
	}
	sort.Slice(snap.Users, func(i, j int) bool { return snap.Users[i].UserID < snap.Users[j].UserID })
	sort.Slice(snap.Processes, func(i, j int) bool {
		return snap.Processes[i].ProcessID < snap.Processes[j].ProcessID
	})
	for i := range snap.Processes {
		sort.Slice(snap.Processes[i].Pages, func(a, b int) bool {
			return snap.Processes[i].Pages[a].PageID < snap.Processes[i].Pages[b].PageID
		})
	}
	return json.Marshal(snap)
}

// Restore replaces the whole state from a snapshot.
func (m *MlockBudgetArbiter) Restore(data []byte) error {
	if len(bytes.TrimSpace(data)) == 0 {
		return ErrBadSnapshot
	}

	var snap mlockSnapshot
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&snap); err != nil {
		return ErrBadSnapshot
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return ErrBadSnapshot
	}
	if snap.Magic != snapshotMagic || snap.Version != snapshotVersion || snap.PageSize <= 0 ||
		snap.Users == nil || snap.Processes == nil {
		return ErrBadSnapshot
	}

	users, processes, ok := rebuildSnapshot(snap)
	if !ok {
		return ErrBadSnapshot
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	m.cfg.PageSize = snap.PageSize
	m.users = users
	m.processes = processes
	return nil
}

func userInfo(user *mlockUser) UserInfo {
	return UserInfo{
		UserID:      user.id,
		LimitBytes:  user.limitBytes,
		LockedBytes: user.lockedBytes,
	}
}

func processInfo(process *mlockProcess) ProcessInfo {
	return ProcessInfo{
		ProcessID:   process.id,
		UserID:      process.userID,
		LimitBytes:  process.limitBytes,
		LockedBytes: process.lockedBytes,
		ParentID:    process.parentID,
	}
}

func validID(id string) bool {
	return strings.TrimSpace(id) != ""
}

func validateLockPages(pageIDs []string) error {
	if len(pageIDs) == 0 {
		return ErrInvalidRequest
	}
	seen := make(map[string]struct{}, len(pageIDs))
	for _, pageID := range pageIDs {
		if !validID(pageID) {
			return ErrInvalidRequest
		}
		if _, ok := seen[pageID]; ok {
			return ErrInvalidRequest
		}
		seen[pageID] = struct{}{}
	}
	return nil
}

func validateUnlockPages(pageIDs []string) error {
	if len(pageIDs) == 0 {
		return ErrInvalidRequest
	}
	for _, pageID := range pageIDs {
		if !validID(pageID) {
			return ErrInvalidRequest
		}
	}
	return nil
}

func rebuildSnapshot(snap mlockSnapshot) (map[string]*mlockUser, map[string]*mlockProcess, bool) {
	users := make(map[string]*mlockUser, len(snap.Users))
	processes := make(map[string]*mlockProcess, len(snap.Processes))
	pageSize := int64(snap.PageSize)

	if pageSize <= 0 || pageSize > int64(math.MaxInt) {
		return nil, nil, false
	}
	for _, entry := range snap.Users {
		if !validID(entry.UserID) || entry.LimitBytes <= 0 || entry.LockedBytes < 0 || entry.LockedBytes > entry.LimitBytes {
			return nil, nil, false
		}
		if _, exists := users[entry.UserID]; exists {
			return nil, nil, false
		}
		users[entry.UserID] = &mlockUser{
			id:          entry.UserID,
			limitBytes:  entry.LimitBytes,
			lockedBytes: entry.LockedBytes,
			pageRefs:    make(map[string]int),
		}
	}

	for _, entry := range snap.Processes {
		if !validID(entry.ProcessID) || !validID(entry.UserID) || entry.LimitBytes <= 0 ||
			entry.LockedBytes < 0 || entry.LockedBytes > entry.LimitBytes {
			return nil, nil, false
		}
		if _, exists := processes[entry.ProcessID]; exists {
			return nil, nil, false
		}
		if _, exists := users[entry.UserID]; !exists {
			return nil, nil, false
		}
		process := &mlockProcess{
			id:          entry.ProcessID,
			userID:      entry.UserID,
			limitBytes:  entry.LimitBytes,
			lockedBytes: entry.LockedBytes,
			parentID:    entry.ParentID,
			pages:       make(map[string]string, len(entry.Pages)),
		}
		for _, page := range entry.Pages {
			if !validID(page.PageID) || !validID(page.UserID) {
				return nil, nil, false
			}
			if _, exists := process.pages[page.PageID]; exists {
				return nil, nil, false
			}
			if _, exists := users[page.UserID]; !exists {
				return nil, nil, false
			}
			process.pages[page.PageID] = page.UserID
			users[page.UserID].pageRefs[page.PageID]++
		}
		if int64(len(process.pages))*pageSize != int64(process.lockedBytes) {
			return nil, nil, false
		}
		processes[entry.ProcessID] = process
		users[process.userID].processes++
	}

	for _, entry := range snap.Users {
		user := users[entry.UserID]
		if entry.Processes != user.processes {
			return nil, nil, false
		}
		if int64(len(user.pageRefs))*pageSize != int64(user.lockedBytes) {
			return nil, nil, false
		}
	}
	return users, processes, true
}
