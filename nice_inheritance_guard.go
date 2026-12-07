package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while spawning processes, adjusting nice values and changing
// scheduling policy.
var (
	ErrInvalidRequest       = errors.New("invalid request")
	ErrProcessExists        = errors.New("process already exists")
	ErrProcessNotFound      = errors.New("process not found")
	ErrThreadExists         = errors.New("thread already exists")
	ErrThreadNotFound       = errors.New("thread not found")
	ErrNiceOutOfRange       = errors.New("nice value out of range")
	ErrNiceDecreaseRejected = errors.New("unprivileged nice decrease rejected")
	ErrInvalidPolicy        = errors.New("invalid scheduling policy")
	ErrBadSnapshot          = errors.New("malformed nice snapshot")
)

// NiceConfig bounds the accepted nice values.
type NiceConfig struct {
	MinNice int
	MaxNice int
}

// Actor is the subject requesting one nice adjustment.
type Actor struct {
	ID         string
	Privileged bool
}

// AdjustResult reports the committed nice value and its commit sequence.
type AdjustResult struct {
	Nice     int
	Sequence uint64
	Restored bool
}

// ProcessNice is the recorded state of one process.
type ProcessNice struct {
	PID        string
	Nice       int
	Policy     string
	Privileged bool
	Execs      int
	Threads    []string
}

// NiceStats reports process, thread and adjustment counters.
type NiceStats struct {
	Processes    int
	Threads      int
	Adjustments  int
	Rejections   int
	Restores     int
	Execs        int
	LastSequence uint64
}

// NiceInheritanceGuard owns process nice values, thread membership, scheduling
// policy, privilege flags and adjustment sequences.
type NiceInheritanceGuard struct {
	cfg NiceConfig

	mu sync.Mutex
}

// NewNiceInheritanceGuard builds a guard with the root process registered.
func NewNiceInheritanceGuard(cfg NiceConfig) *NiceInheritanceGuard {
	return &NiceInheritanceGuard{cfg: cfg}
}

// Config returns the bounds the guard was built with.
func (g *NiceInheritanceGuard) Config() NiceConfig {
	return g.cfg
}

// Spawn registers a child process inheriting the parent's current nice value.
func (g *NiceInheritanceGuard) Spawn(parentPID, pid string, privileged bool) error {
	return errNotImplemented
}

// Process returns the recorded state of one process.
func (g *NiceInheritanceGuard) Process(pid string) (ProcessNice, error) {
	return ProcessNice{}, errNotImplemented
}

// AddThread adds one thread to a process.
func (g *NiceInheritanceGuard) AddThread(pid, threadID string) error {
	return errNotImplemented
}

// Threads returns the thread identifiers of one process in registration order.
func (g *NiceInheritanceGuard) Threads(pid string) ([]string, error) {
	return nil, errNotImplemented
}

// SetNice adjusts the process nice value from the calling thread and reports
// the committed value and sequence.
func (g *NiceInheritanceGuard) SetNice(pid, threadID string, value int, actor Actor) (AdjustResult, error) {
	return AdjustResult{}, errNotImplemented
}

// GetNice returns the process nice value.
func (g *NiceInheritanceGuard) GetNice(pid string) (int, error) {
	return 0, errNotImplemented
}

// ThreadNice returns the nice value visible to one thread.
func (g *NiceInheritanceGuard) ThreadNice(pid, threadID string) (int, error) {
	return 0, errNotImplemented
}

// SetPolicy records a scheduling policy without touching the nice value.
func (g *NiceInheritanceGuard) SetPolicy(pid, policy string) (string, error) {
	return "", errNotImplemented
}

// Policy returns the recorded scheduling policy.
func (g *NiceInheritanceGuard) Policy(pid string) (string, error) {
	return "", errNotImplemented
}

// Exec records that a process replaced its image while keeping its nice value.
func (g *NiceInheritanceGuard) Exec(pid string) error {
	return errNotImplemented
}

// Stats reports process, thread, adjustment and execution counters.
func (g *NiceInheritanceGuard) Stats() NiceStats {
	return NiceStats{}
}

// Snapshot exports processes, threads, nice values, policies and counters.
func (g *NiceInheritanceGuard) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole guard state from a snapshot.
func (g *NiceInheritanceGuard) Restore(data []byte) error {
	return errNotImplemented
}
