// Package task models seccomp filter inheritance across a process tree.
package task

import (
	"errors"
	"sync"
)

// Mode is the seccomp mode of one process.
type Mode int

const (
	// ModeDisabled means no filter has been installed yet.
	ModeDisabled Mode = iota
	// ModeFilter means at least one filter is active.
	ModeFilter
	// ModeStrict means the filter stack is frozen.
	ModeStrict
)

// Action is the verdict a filter returns for a syscall.
type Action int

const (
	// ActionAllow lets the syscall run.
	ActionAllow Action = iota
	// ActionErrno fails the syscall with an errno.
	ActionErrno
	// ActionTrap raises a trap instead of running the syscall.
	ActionTrap
)

// Config bounds the process registry.
type Config struct {
	MaxProcesses    int
	MaxThreads      int
	MaxDepth        int
	MaxInstructions int
}

// Rule overrides the filter default for one syscall.
type Rule struct {
	Syscall string
	Action  Action
	Errno   int
}

// FilterSpec describes one filter to install.
type FilterSpec struct {
	Name         string
	Default      Action
	DefaultErrno int
	Instructions int
	Rules        []Rule
}

// Decision is the outcome of evaluating one syscall.
type Decision struct {
	Action Action
	Errno  int
	Filter string
}

// ThreadState is the observable state of one thread.
type ThreadState struct {
	ID          int
	Stuck       bool
	Depth       int
	FilterNames []string
}

// FilterSnapshot is the portable state of one filter.
type FilterSnapshot struct {
	Name         string
	Default      Action
	DefaultErrno int
	Instructions int
	Rules        []Rule
}

// ThreadSnapshot is the portable state of one thread.
type ThreadSnapshot struct {
	ID      int
	Stuck   bool
	Filters []FilterSnapshot
}

// ProcessSnapshot is the portable state of one process.
type ProcessSnapshot struct {
	PID        string
	Mode       Mode
	NoNewPrivs bool
	Version    uint64
	Threads    []ThreadSnapshot
}

// Snapshot is the portable state of the whole registry.
type Snapshot struct {
	Config    Config
	Processes []ProcessSnapshot
	Stats     Stats
}

// Stats is the exported counter set.
type Stats struct {
	Spawns           int
	Forks            int
	AddedThreads     int
	Installs         int
	Tsyncs           int
	TsyncFailures    int
	Execs            int
	Decisions        int
	Denied           int
	Trapped          int
	FiltersInherited int
}

// SeccompFilterInheritance tracks processes, threads and filter stacks.
type SeccompFilterInheritance struct {
	mu    sync.Mutex
	cfg   Config
	procs map[string]*processRecord
	stats Stats
}

type filterRecord struct {
	name         string
	defaultAct   Action
	defaultErrno int
	instructions int
	rules        map[string]Rule
}

type threadRecord struct {
	id      int
	stuck   bool
	filters []*filterRecord
}

type processRecord struct {
	pid     string
	mode    Mode
	nnp     bool
	version uint64
	threads []*threadRecord
}

// Sentinel errors returned by the registry.
var (
	errNotImplemented = errors.New("task: not implemented")

	ErrInvalidConfig       = errors.New("seccomp: invalid config")
	ErrInvalidProcessName  = errors.New("seccomp: invalid process name")
	ErrProcessExists       = errors.New("seccomp: process already exists")
	ErrProcessLimit        = errors.New("seccomp: process limit exceeded")
	ErrUnknownProcess      = errors.New("seccomp: unknown process")
	ErrUnknownThread       = errors.New("seccomp: unknown thread")
	ErrThreadLimit         = errors.New("seccomp: thread limit exceeded")
	ErrNoNewPrivsRequired  = errors.New("seccomp: no_new_privs required")
	ErrNoNewPrivsImmutable = errors.New("seccomp: no_new_privs cannot be cleared")
	ErrInvalidFilter       = errors.New("seccomp: invalid filter")
	ErrInstructionBudget   = errors.New("seccomp: instruction budget exceeded")
	ErrDepthLimit          = errors.New("seccomp: filter depth limit exceeded")
	ErrStrictMode          = errors.New("seccomp: strict mode rejects filters")
	ErrInvalidTransition   = errors.New("seccomp: invalid mode transition")
	ErrThreadStuck         = errors.New("seccomp: thread is stuck")
	ErrStaleVersion        = errors.New("seccomp: stale install version")
	ErrInvalidSnapshot     = errors.New("seccomp: invalid snapshot")
	ErrSnapshotMismatch    = errors.New("seccomp: snapshot config mismatch")
)

// NewSeccompFilterInheritance validates cfg and creates an empty registry.
func NewSeccompFilterInheritance(cfg Config) (*SeccompFilterInheritance, error) {
	return nil, errNotImplemented
}

// Spawn registers a root process with one thread.
func (s *SeccompFilterInheritance) Spawn(pid string) error {
	return errNotImplemented
}

// Fork creates childPID as a deep copy of parentPID.
func (s *SeccompFilterInheritance) Fork(parentPID string, childPID string) error {
	return errNotImplemented
}

// AddThread appends a thread cloned from thread zero.
func (s *SeccompFilterInheritance) AddThread(pid string) error {
	return errNotImplemented
}

// SetNoNewPrivs flips the process no_new_privs bit.
func (s *SeccompFilterInheritance) SetNoNewPrivs(pid string, enabled bool) error {
	return errNotImplemented
}

// NoNewPrivs reports the process no_new_privs bit.
func (s *SeccompFilterInheritance) NoNewPrivs(pid string) (bool, error) {
	return false, errNotImplemented
}

// Version returns the current install version of pid.
func (s *SeccompFilterInheritance) Version(pid string) (uint64, error) {
	return 0, errNotImplemented
}

// Install pushes spec onto one thread stack using compare and swap.
func (s *SeccompFilterInheritance) Install(pid string, thread int, expectedVersion uint64, spec FilterSpec) error {
	return errNotImplemented
}

// Tsync pushes spec onto every thread stack atomically.
func (s *SeccompFilterInheritance) Tsync(pid string, expectedVersion uint64, spec FilterSpec) error {
	return errNotImplemented
}

// SetMode advances the process mode from filter to strict.
func (s *SeccompFilterInheritance) SetMode(pid string, expectedVersion uint64, mode Mode) error {
	return errNotImplemented
}

// Mode reports the process mode.
func (s *SeccompFilterInheritance) Mode(pid string) (Mode, error) {
	return ModeDisabled, errNotImplemented
}

// Exec collapses the process to thread zero while keeping its filters.
func (s *SeccompFilterInheritance) Exec(pid string) error {
	return errNotImplemented
}

// MarkThreadStuck marks or clears the stuck flag of one thread.
func (s *SeccompFilterInheritance) MarkThreadStuck(pid string, thread int, stuck bool) error {
	return errNotImplemented
}

// ThreadStates returns the thread states in ascending id order.
func (s *SeccompFilterInheritance) ThreadStates(pid string) ([]ThreadState, error) {
	return nil, errNotImplemented
}

// Decide evaluates syscall against the newest filter of one thread.
func (s *SeccompFilterInheritance) Decide(pid string, thread int, syscall string) (Decision, error) {
	return Decision{}, errNotImplemented
}

// Snapshot exports a deep copy of the whole registry.
func (s *SeccompFilterInheritance) Snapshot() (Snapshot, error) {
	return Snapshot{}, errNotImplemented
}

// Restore replaces the registry state with snap.
func (s *SeccompFilterInheritance) Restore(snap Snapshot) error {
	return errNotImplemented
}

// Stats returns a copy of the registry counters.
func (s *SeccompFilterInheritance) Stats() (Stats, error) {
	return Stats{}, errNotImplemented
}

// Processes lists the registered process names in ascending order.
func (s *SeccompFilterInheritance) Processes() ([]string, error) {
	return nil, errNotImplemented
}
