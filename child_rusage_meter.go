package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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
	return Usage{}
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
}

// NewChildRusageMeter builds a meter with the root process registered.
func NewChildRusageMeter(cfg RusageConfig) *ChildRusageMeter {
	return &ChildRusageMeter{cfg: cfg}
}

// Config returns the bounds the meter was built with.
func (m *ChildRusageMeter) Config() RusageConfig {
	return m.cfg
}

// Spawn registers childID under parentID with the usage the child consumed on
// its own.
func (m *ChildRusageMeter) Spawn(parentID, childID string, own Usage) error {
	return errNotImplemented
}

// Stop moves a running child to the stopped state.
func (m *ChildRusageMeter) Stop(pid string) error {
	return errNotImplemented
}

// Reap folds a stopped child's own usage and its accumulated child usage into
// the recorded parent.
func (m *ChildRusageMeter) Reap(parentID, childID string) (ReapResult, error) {
	return ReapResult{}, errNotImplemented
}

// Account returns the usage accumulated from reaped children of one process.
func (m *ChildRusageMeter) Account(pid string) (Usage, error) {
	return Usage{}, errNotImplemented
}

// ChildUsage returns the usage a process consumes on its own.
func (m *ChildRusageMeter) ChildUsage(pid string) (Usage, bool) {
	return Usage{}, false
}

// State returns the lifecycle position of one process.
func (m *ChildRusageMeter) State(pid string) (ChildState, error) {
	return "", errNotImplemented
}

// Exec records that a process replaced its image while keeping its accumulated
// account and child links.
func (m *ChildRusageMeter) Exec(pid string) error {
	return errNotImplemented
}

// Exit removes a process and the accumulated account that belongs to it.
func (m *ChildRusageMeter) Exit(pid string) error {
	return errNotImplemented
}

// Children returns the child identifiers recorded for one parent in spawn
// order.
func (m *ChildRusageMeter) Children(pid string) ([]string, error) {
	return nil, errNotImplemented
}

// Stats reports process counts, reap records and the root accumulated account.
func (m *ChildRusageMeter) Stats() RusageStats {
	return RusageStats{}
}

// Snapshot exports processes, links, states, own usage, accounts and reap
// records.
func (m *ChildRusageMeter) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole meter state from a snapshot.
func (m *ChildRusageMeter) Restore(data []byte) error {
	return errNotImplemented
}
