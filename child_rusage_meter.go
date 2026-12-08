package task

import (
	"encoding/json"
	"errors"
	"math"
	"sort"
	"sync"
)

// Errors reported while spawning processes and folding reaped child usage into
// parent accounts.
var (
	ErrInvalidRequest   = errors.New("invalid request")
	ErrProcessExists    = errors.New("process already exists")
	ErrProcessNotFound  = errors.New("process not found")
	ErrParentNotFound   = errors.New("parent process not found")
	ErrChildNotFound    = errors.New("child process not found")
	ErrNotParent        = errors.New("process is not the recorded parent")
	ErrChildRunning     = errors.New("child process is still running")
	ErrAlreadyReaped    = errors.New("process already reaped")
	ErrReapRecordBudget = errors.New("reap record budget exhausted")
	ErrBadSnapshot      = errors.New("malformed rusage snapshot")
)

// RusageConfig bounds one accumulated field and the reap records kept for one
// parent. A non-positive bound means no limit.
type RusageConfig struct {
	MaxUsageField  int64
	MaxReapRecords int
}

// Usage is the resource total folded from one process.
type Usage struct {
	UserTime int64
	SysTime  int64
	MaxRSS   int64
}

// Add returns the field-wise sum of u and other.
func (u Usage) Add(other Usage) Usage {
	return Usage{
		UserTime: u.UserTime + other.UserTime,
		SysTime:  u.SysTime + other.SysTime,
		MaxRSS:   u.MaxRSS + other.MaxRSS,
	}
}

// ChildState is the lifecycle position of a registered process.
type ChildState string

// Process states.
const (
	ChildRunning ChildState = "running"
	ChildStopped ChildState = "stopped"
	ChildReaped  ChildState = "reaped"
)

// ReapResult reports one reap attempt.
type ReapResult struct {
	Parent        string
	Child         string
	Added         Usage
	Total         Usage
	AlreadyReaped bool
}

// RusageStats reports registered processes and the root accumulated account.
type RusageStats struct {
	Processes        int
	Children         int
	RunningChildren  int
	StoppedChildren  int
	ReapedChildren   int
	ReapRecords      int
	TotalAccumulated Usage
}

// ChildRusageMeter owns process records, child links, reap records and the
// per-process accumulated child usage.
type ChildRusageMeter struct {
	cfg RusageConfig

	mu sync.Mutex

	root  string
	procs map[string]*process
}

// NewChildRusageMeter builds a meter with the root process registered.
func NewChildRusageMeter(cfg RusageConfig) *ChildRusageMeter {
	meter := &ChildRusageMeter{
		cfg:   cfg,
		root:  rootProcessID,
		procs: make(map[string]*process),
	}
	meter.procs[rootProcessID] = &process{
		ID:       rootProcessID,
		State:    ChildRunning,
		Children: []string{},
		Records:  []reapRecord{},
	}
	return meter
}

const rootProcessID = "init"

const (
	snapshotMagic   = "gsb/batch66-go-safety-sys-08/rusage-meter"
	snapshotVersion = 1
)

// reapRecord is the audit entry kept for one successful fresh reap folded
// into its registered parent.
type reapRecord struct {
	Child string
	Added Usage
	Total Usage
}

// process holds the mutable state of one registered process.
type process struct {
	ID       string
	Parent   string
	Own      Usage
	Account  Usage
	State    ChildState
	Executed bool
	Children []string
	Records  []reapRecord
}

// snapshotEnvelope is the versioned representation exported by Snapshot.
type snapshotEnvelope struct {
	Magic   string            `json:"magic"`
	Version int               `json:"version"`
	Root    string            `json:"root"`
	Procs   []snapshotProcess `json:"procs"`
}

type snapshotProcess struct {
	ID       string           `json:"id"`
	Parent   string           `json:"parent"`
	Own      Usage            `json:"own"`
	Account  Usage            `json:"account"`
	State    ChildState       `json:"state"`
	Executed bool             `json:"executed"`
	Children []string         `json:"children"`
	Records  []snapshotRecord `json:"records"`
}

type snapshotRecord struct {
	Child string `json:"child"`
	Added Usage  `json:"added"`
	Total Usage  `json:"total"`
}

func nonNegativeUsage(value Usage) bool {
	return value.UserTime >= 0 && value.SysTime >= 0 && value.MaxRSS >= 0
}

func validChildState(state ChildState) bool {
	switch state {
	case ChildRunning, ChildStopped, ChildReaped:
		return true
	default:
		return false
	}
}

// cappedFold adds add to current while enforcing the MaxUsageField bound and
// returns the resulting total together with the actual delta. A non-positive
// bound means the field is unlimited.
func cappedFold(current, add, maxField int64) (total, added int64) {
	if maxField > 0 {
		if current > maxField {
			current = maxField
		}
		room := maxField - current
		if add >= room {
			return maxField, room
		}
		return current + add, add
	}
	if add > 0 && current > math.MaxInt64-add {
		return math.MaxInt64, math.MaxInt64 - current
	}
	return current + add, add
}

// foldUsage applies the per-field cap to a fold and returns both the new
// parent total and the actual (post-cap) increment.
func foldUsage(current, fold Usage, maxField int64) (total Usage, added Usage) {
	total.UserTime, added.UserTime = cappedFold(current.UserTime, fold.UserTime, maxField)
	total.SysTime, added.SysTime = cappedFold(current.SysTime, fold.SysTime, maxField)
	total.MaxRSS, added.MaxRSS = cappedFold(current.MaxRSS, fold.MaxRSS, maxField)
	return total, added
}

func removeString(values []string, wanted string) []string {
	out := make([]string, 0, len(values))
	for _, value := range values {
		if value != wanted {
			out = append(out, value)
		}
	}
	return out
}

// Config returns the bounds the meter was built with.
func (m *ChildRusageMeter) Config() RusageConfig {
	return m.cfg
}

// Spawn registers childID under parentID with the usage the child consumed on
// its own.
func (m *ChildRusageMeter) Spawn(parentID, childID string, own Usage) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if parentID == "" || childID == "" {
		return ErrInvalidRequest
	}
	if parentID == childID {
		return ErrInvalidRequest
	}
	if !nonNegativeUsage(own) {
		return ErrInvalidRequest
	}
	parent, ok := m.procs[parentID]
	if !ok {
		return ErrParentNotFound
	}
	if _, exists := m.procs[childID]; exists {
		return ErrProcessExists
	}

	m.procs[childID] = &process{
		ID:       childID,
		Parent:   parentID,
		Own:      own,
		State:    ChildRunning,
		Children: []string{},
		Records:  []reapRecord{},
	}
	parent.Children = append(parent.Children, childID)
	return nil
}

// Stop moves a running child to the stopped state.
func (m *ChildRusageMeter) Stop(pid string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	target, ok := m.procs[pid]
	if !ok {
		return ErrProcessNotFound
	}
	switch target.State {
	case ChildRunning:
		target.State = ChildStopped
	case ChildStopped:
		// Repeated Stop is success and changes nothing.
	case ChildReaped:
		return ErrAlreadyReaped
	default:
		return ErrProcessNotFound
	}
	return nil
}

// Reap folds a stopped child's own usage and its accumulated child usage into
// the recorded parent.
func (m *ChildRusageMeter) Reap(parentID, childID string) (ReapResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	parent, ok := m.procs[parentID]
	if !ok {
		return ReapResult{}, ErrParentNotFound
	}
	child, ok := m.procs[childID]
	if !ok {
		return ReapResult{}, ErrChildNotFound
	}
	if child.Parent != parentID {
		return ReapResult{}, ErrNotParent
	}

	// A child is folded into its parent exactly once. A concurrent or repeated
	// reap observes the reaped terminal state and reports a zero increment.
	if child.State == ChildReaped {
		return ReapResult{
			Parent:        parentID,
			Child:         childID,
			Added:         Usage{},
			Total:         parent.Account,
			AlreadyReaped: true,
		}, nil
	}
	if child.State == ChildRunning {
		return ReapResult{}, ErrChildRunning
	}

	// The record budget gates only fresh reaps; a repeated reap never spends
	// a record and a budget failure leaves the child stopped and the account
	// untouched.
	if m.cfg.MaxReapRecords > 0 && len(parent.Records) >= m.cfg.MaxReapRecords {
		return ReapResult{}, ErrReapRecordBudget
	}

	// The fold is the child's own usage plus everything already rolled up
	// from its reaped children. No grandchild is ever folded directly into a
	// grandparent: each layer is folded only when that layer is reaped.
	fold := child.Own.Add(child.Account)
	total, added := foldUsage(parent.Account, fold, m.cfg.MaxUsageField)

	parent.Account = total
	parent.Records = append(parent.Records, reapRecord{
		Child: childID,
		Added: added,
		Total: total,
	})
	child.State = ChildReaped

	return ReapResult{
		Parent:        parentID,
		Child:         childID,
		Added:         added,
		Total:         total,
		AlreadyReaped: false,
	}, nil
}

// Account returns the usage accumulated from reaped children of one process.
func (m *ChildRusageMeter) Account(pid string) (Usage, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	target, ok := m.procs[pid]
	if !ok {
		return Usage{}, ErrProcessNotFound
	}
	return target.Account, nil
}

// ChildUsage returns the usage a process consumes on its own.
func (m *ChildRusageMeter) ChildUsage(pid string) (Usage, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()

	target, ok := m.procs[pid]
	if !ok {
		return Usage{}, false
	}
	return target.Own, true
}

// State returns the lifecycle position of one process.
func (m *ChildRusageMeter) State(pid string) (ChildState, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	target, ok := m.procs[pid]
	if !ok {
		return "", ErrProcessNotFound
	}
	return target.State, nil
}

// Exec records that a process replaced its image while keeping its accumulated
// account and child links.
func (m *ChildRusageMeter) Exec(pid string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	target, ok := m.procs[pid]
	if !ok {
		return ErrProcessNotFound
	}
	target.Executed = true
	return nil
}

// Exit removes a process and the accumulated account that belongs to it.
func (m *ChildRusageMeter) Exit(pid string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if pid == m.root {
		return ErrInvalidRequest
	}
	target, ok := m.procs[pid]
	if !ok {
		return ErrProcessNotFound
	}
	if parent, ok := m.procs[target.Parent]; ok {
		parent.Children = removeString(parent.Children, pid)
	}
	delete(m.procs, pid)
	return nil
}

// Children returns the child identifiers recorded for one parent in spawn
// order.
func (m *ChildRusageMeter) Children(pid string) ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	target, ok := m.procs[pid]
	if !ok {
		return nil, ErrProcessNotFound
	}
	children := make([]string, len(target.Children))
	copy(children, target.Children)
	return children, nil
}

// Stats reports process counts, reap records and the root accumulated account.
func (m *ChildRusageMeter) Stats() RusageStats {
	m.mu.Lock()
	defer m.mu.Unlock()

	stats := RusageStats{Processes: len(m.procs)}
	if root, ok := m.procs[m.root]; ok {
		stats.TotalAccumulated = root.Account
	}
	for id, target := range m.procs {
		stats.ReapRecords += len(target.Records)
		if id == m.root {
			continue
		}
		stats.Children++
		switch target.State {
		case ChildRunning:
			stats.RunningChildren++
		case ChildStopped:
			stats.StoppedChildren++
		case ChildReaped:
			stats.ReapedChildren++
		}
	}
	return stats
}

// Snapshot exports processes, links, states, own usage, accounts and reap
// records.
func (m *ChildRusageMeter) Snapshot() ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	ids := make([]string, 0, len(m.procs))
	for id := range m.procs {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	envelope := snapshotEnvelope{
		Magic:   snapshotMagic,
		Version: snapshotVersion,
		Root:    m.root,
		Procs:   make([]snapshotProcess, 0, len(ids)),
	}
	for _, id := range ids {
		target := m.procs[id]
		item := snapshotProcess{
			ID:       target.ID,
			Parent:   target.Parent,
			Own:      target.Own,
			Account:  target.Account,
			State:    target.State,
			Executed: target.Executed,
			Children: append([]string(nil), target.Children...),
			Records:  make([]snapshotRecord, 0, len(target.Records)),
		}
		for _, record := range target.Records {
			item.Records = append(item.Records, snapshotRecord{
				Child: record.Child,
				Added: record.Added,
				Total: record.Total,
			})
		}
		envelope.Procs = append(envelope.Procs, item)
	}

	return json.Marshal(envelope)
}

// Restore replaces the whole meter state from a snapshot.
func (m *ChildRusageMeter) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var envelope snapshotEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return ErrBadSnapshot
	}
	if envelope.Magic != snapshotMagic || envelope.Version != snapshotVersion || envelope.Root == "" {
		return ErrBadSnapshot
	}

	// Decode and validate into a fresh graph before touching the live meter so
	// that any rejected payload leaves every process, account and record in
	// place.
	procs := make(map[string]*process, len(envelope.Procs))
	for index := range envelope.Procs {
		item := &envelope.Procs[index]
		if item.ID == "" || !validChildState(item.State) {
			return ErrBadSnapshot
		}
		if _, exists := procs[item.ID]; exists {
			return ErrBadSnapshot
		}
		if !nonNegativeUsage(item.Own) || !nonNegativeUsage(item.Account) {
			return ErrBadSnapshot
		}
		if item.ID == envelope.Root && item.Parent != "" {
			return ErrBadSnapshot
		}
		records := make([]reapRecord, 0, len(item.Records))
		for _, record := range item.Records {
			if record.Child == "" || !nonNegativeUsage(record.Added) || !nonNegativeUsage(record.Total) {
				return ErrBadSnapshot
			}
			records = append(records, reapRecord{
				Child: record.Child,
				Added: record.Added,
				Total: record.Total,
			})
		}
		procs[item.ID] = &process{
			ID:       item.ID,
			Parent:   item.Parent,
			Own:      item.Own,
			Account:  item.Account,
			State:    item.State,
			Executed: item.Executed,
			Children: append([]string(nil), item.Children...),
			Records:  records,
		}
	}

	root, ok := procs[envelope.Root]
	if !ok || root.Parent != "" {
		return ErrBadSnapshot
	}
	for _, target := range procs {
		for _, childID := range target.Children {
			child, exists := procs[childID]
			if !exists || child.Parent != target.ID {
				return ErrBadSnapshot
			}
		}
	}

	m.mu.Lock()
	m.root = envelope.Root
	m.procs = procs
	m.mu.Unlock()
	return nil
}
