package task

import (
	"encoding/json"
	"errors"
	"sync"
)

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

const (
	snapshotMagic   = "gsb/batch66-go-safety-sys-11/nice-inheritance-guard"
	snapshotVersion = 1

	rootPID    = "init"
	mainThread = "main"
	defaultPol = "other"
)

// allowedPolicies is the closed set of scheduling policies the guard accepts.
var allowedPolicies = map[string]struct{}{
	"other": {},
	"batch": {},
	"idle":  {},
	"fifo":  {},
	"rr":    {},
}

// processRecord is the mutable state owned by one process. Threads are the
// registration-ordered entry points through which the process-wide nice value
// is addressed; no per-thread nice value is stored.
type processRecord struct {
	pid        string
	nice       int
	policy     string
	privileged bool
	execs      int
	threads    []string
}

func (p *processRecord) hasThread(threadID string) bool {
	for _, thread := range p.threads {
		if thread == threadID {
			return true
		}
	}
	return false
}

func cloneStrings(values []string) []string {
	cloned := make([]string, len(values))
	copy(cloned, values)
	return cloned
}

func isValidPolicy(policy string) bool {
	_, ok := allowedPolicies[policy]
	return ok
}

// processSnapshot is the portable representation of one process.
type processSnapshot struct {
	PID        string   `json:"pid"`
	Nice       int      `json:"nice"`
	Policy     string   `json:"policy"`
	Privileged bool     `json:"privileged"`
	Execs      int      `json:"execs"`
	Threads    []string `json:"threads"`
}

// niceSnapshot is the portable, versioned representation of the whole guard.
type niceSnapshot struct {
	Magic        string            `json:"magic"`
	Version      int               `json:"version"`
	LastSequence uint64            `json:"last_sequence"`
	Adjustments  int               `json:"adjustments"`
	Rejections   int               `json:"rejections"`
	Restores     int               `json:"restores"`
	Executions   int               `json:"executions"`
	Processes    []processSnapshot `json:"processes"`
}

// NiceInheritanceGuard owns process nice values, thread membership, scheduling
// policy, privilege flags and adjustment sequences. All adjudication and state
// writes happen under mu so that permission decisions and value commits are
// linearized in commit order.
type NiceInheritanceGuard struct {
	cfg NiceConfig

	mu sync.Mutex

	processes    map[string]*processRecord
	processOrder []string

	lastSequence uint64

	adjustments int
	rejections  int
	restores    int
	executions  int
}

// NewNiceInheritanceGuard builds a guard with the root process registered.
// The root process "init" starts at nice zero with policy "other", the single
// "main" thread and the privileged marker set.
func NewNiceInheritanceGuard(cfg NiceConfig) *NiceInheritanceGuard {
	guard := &NiceInheritanceGuard{
		cfg:          cfg,
		processes:    make(map[string]*processRecord),
		processOrder: make([]string, 0, 1),
	}
	root := &processRecord{
		pid:        rootPID,
		nice:       0,
		policy:     defaultPol,
		privileged: true,
		execs:      0,
		threads:    []string{mainThread},
	}
	guard.processes[rootPID] = root
	guard.processOrder = append(guard.processOrder, rootPID)
	return guard
}

// Config returns the bounds the guard was built with.
func (g *NiceInheritanceGuard) Config() NiceConfig {
	return g.cfg
}

// Spawn registers a child process inheriting the parent's current nice value.
// The child always starts with a "main" thread and records its own privilege
// marker; later parent adjustments never reach an already spawned child.
func (g *NiceInheritanceGuard) Spawn(parentPID, pid string, privileged bool) error {
	if pid == "" {
		return ErrInvalidRequest
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	if _, exists := g.processes[pid]; exists {
		return ErrProcessExists
	}
	parent, ok := g.processes[parentPID]
	if !ok {
		return ErrProcessNotFound
	}

	child := &processRecord{
		pid:        pid,
		nice:       parent.nice,
		policy:     defaultPol,
		privileged: privileged,
		execs:      0,
		threads:    []string{mainThread},
	}
	g.processes[pid] = child
	g.processOrder = append(g.processOrder, pid)
	return nil
}

// Process returns the recorded state of one process.
func (g *NiceInheritanceGuard) Process(pid string) (ProcessNice, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	process, ok := g.processes[pid]
	if !ok {
		return ProcessNice{}, ErrProcessNotFound
	}
	return ProcessNice{
		PID:        process.pid,
		Nice:       process.nice,
		Policy:     process.policy,
		Privileged: process.privileged,
		Execs:      process.execs,
		Threads:    cloneStrings(process.threads),
	}, nil
}

// AddThread adds one thread to a process. Thread identifiers must be non-empty
// and unique within the process; registration order is preserved.
func (g *NiceInheritanceGuard) AddThread(pid, threadID string) error {
	if threadID == "" {
		return ErrInvalidRequest
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	process, ok := g.processes[pid]
	if !ok {
		return ErrProcessNotFound
	}
	if process.hasThread(threadID) {
		return ErrThreadExists
	}
	process.threads = append(process.threads, threadID)
	return nil
}

// Threads returns the thread identifiers of one process in registration order.
func (g *NiceInheritanceGuard) Threads(pid string) ([]string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	process, ok := g.processes[pid]
	if !ok {
		return nil, ErrProcessNotFound
	}
	return cloneStrings(process.threads), nil
}

// SetNice adjusts the process-wide nice value from the calling thread and
// reports the committed value and its strictly increasing commit sequence.
// The privilege decision, range check and the value/sequence write all run in
// one critical section, so concurrent calls linearize in commit order and the
// last commit wins. Every rejection leaves the value and sequence untouched.
func (g *NiceInheritanceGuard) SetNice(pid, threadID string, value int, actor Actor) (AdjustResult, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if actor.ID == "" {
		g.rejections++
		return AdjustResult{}, ErrInvalidRequest
	}

	process, ok := g.processes[pid]
	if !ok {
		g.rejections++
		return AdjustResult{}, ErrProcessNotFound
	}
	if !process.hasThread(threadID) {
		g.rejections++
		return AdjustResult{}, ErrThreadNotFound
	}

	if value < g.cfg.MinNice || value > g.cfg.MaxNice {
		g.rejections++
		return AdjustResult{}, ErrNiceOutOfRange
	}

	previous := process.nice
	if !actor.Privileged && value < previous {
		// Unprivileged callers may only keep or raise the value; a callback to
		// a lower value is denied and fails closed.
		g.rejections++
		return AdjustResult{}, ErrNiceDecreaseRejected
	}

	process.nice = value
	g.lastSequence++
	sequence := g.lastSequence
	g.adjustments++

	restored := false
	if actor.Privileged && value < previous {
		restored = true
		g.restores++
	}

	return AdjustResult{Nice: value, Sequence: sequence, Restored: restored}, nil
}

// GetNice returns the process nice value.
func (g *NiceInheritanceGuard) GetNice(pid string) (int, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	process, ok := g.processes[pid]
	if !ok {
		return 0, ErrProcessNotFound
	}
	return process.nice, nil
}

// ThreadNice returns the process-wide nice value visible through one thread.
// Threads are entry points only and never hold their own nice value.
func (g *NiceInheritanceGuard) ThreadNice(pid, threadID string) (int, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	process, ok := g.processes[pid]
	if !ok {
		return 0, ErrProcessNotFound
	}
	if !process.hasThread(threadID) {
		return 0, ErrThreadNotFound
	}
	return process.nice, nil
}

// SetPolicy records a scheduling policy without touching the nice value.
func (g *NiceInheritanceGuard) SetPolicy(pid, policy string) (string, error) {
	if policy == "" {
		return "", ErrInvalidRequest
	}
	if !isValidPolicy(policy) {
		return "", ErrInvalidPolicy
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	process, ok := g.processes[pid]
	if !ok {
		return "", ErrProcessNotFound
	}
	process.policy = policy
	return policy, nil
}

// Policy returns the recorded scheduling policy.
func (g *NiceInheritanceGuard) Policy(pid string) (string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	process, ok := g.processes[pid]
	if !ok {
		return "", ErrProcessNotFound
	}
	return process.policy, nil
}

// Exec records that a process replaced its image. The nice value, thread set,
// policy and privilege marker are retained; only the execution counter grows.
// Executing a new image never grants unprivileged callers restore authority.
func (g *NiceInheritanceGuard) Exec(pid string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	process, ok := g.processes[pid]
	if !ok {
		return ErrProcessNotFound
	}
	process.execs++
	g.executions++
	return nil
}

// Stats reports process, thread and adjustment counters.
func (g *NiceInheritanceGuard) Stats() NiceStats {
	g.mu.Lock()
	defer g.mu.Unlock()

	threadCount := 0
	for _, process := range g.processes {
		threadCount += len(process.threads)
	}
	return NiceStats{
		Processes:    len(g.processes),
		Threads:      threadCount,
		Adjustments:  g.adjustments,
		Rejections:   g.rejections,
		Restores:     g.restores,
		Execs:        g.executions,
		LastSequence: g.lastSequence,
	}
}

// Snapshot exports the complete restorable state: process nice values, thread
// sets, policies, privilege markers, execution counts, the commit sequence and
// all statistics.
func (g *NiceInheritanceGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	snapshot := niceSnapshot{
		Magic:        snapshotMagic,
		Version:      snapshotVersion,
		LastSequence: g.lastSequence,
		Adjustments:  g.adjustments,
		Rejections:   g.rejections,
		Restores:     g.restores,
		Executions:   g.executions,
		Processes:    make([]processSnapshot, 0, len(g.processOrder)),
	}
	for _, pid := range g.processOrder {
		process := g.processes[pid]
		snapshot.Processes = append(snapshot.Processes, processSnapshot{
			PID:        process.pid,
			Nice:       process.nice,
			Policy:     process.policy,
			Privileged: process.privileged,
			Execs:      process.execs,
			Threads:    cloneStrings(process.threads),
		})
	}
	g.mu.Unlock()

	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the whole guard state from a snapshot. Empty or
// unrecognized payloads are rejected with ErrBadSnapshot and leave the current
// state untouched; validation completes before any live state is swapped.
func (g *NiceInheritanceGuard) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var snapshot niceSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if snapshot.Magic != snapshotMagic || snapshot.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	if snapshot.Adjustments < 0 || snapshot.Rejections < 0 ||
		snapshot.Restores < 0 || snapshot.Executions < 0 {
		return ErrBadSnapshot
	}
	if len(snapshot.Processes) == 0 {
		return ErrBadSnapshot
	}

	restoredProcesses := make(map[string]*processRecord, len(snapshot.Processes))
	restoredOrder := make([]string, 0, len(snapshot.Processes))
	for _, saved := range snapshot.Processes {
		if saved.PID == "" {
			return ErrBadSnapshot
		}
		if _, duplicate := restoredProcesses[saved.PID]; duplicate {
			return ErrBadSnapshot
		}
		if !isValidPolicy(saved.Policy) {
			return ErrBadSnapshot
		}
		if saved.Execs < 0 || len(saved.Threads) == 0 {
			return ErrBadSnapshot
		}

		threads := make([]string, 0, len(saved.Threads))
		seenThreads := make(map[string]struct{}, len(saved.Threads))
		for _, threadID := range saved.Threads {
			if threadID == "" {
				return ErrBadSnapshot
			}
			if _, duplicate := seenThreads[threadID]; duplicate {
				return ErrBadSnapshot
			}
			seenThreads[threadID] = struct{}{}
			threads = append(threads, threadID)
		}

		restoredProcesses[saved.PID] = &processRecord{
			pid:        saved.PID,
			nice:       saved.Nice,
			policy:     saved.Policy,
			privileged: saved.Privileged,
			execs:      saved.Execs,
			threads:    threads,
		}
		restoredOrder = append(restoredOrder, saved.PID)
	}
	if _, ok := restoredProcesses[rootPID]; !ok {
		return ErrBadSnapshot
	}

	g.mu.Lock()
	g.processes = restoredProcesses
	g.processOrder = restoredOrder
	g.lastSequence = snapshot.LastSequence
	g.adjustments = snapshot.Adjustments
	g.rejections = snapshot.Rejections
	g.restores = snapshot.Restores
	g.executions = snapshot.Executions
	g.mu.Unlock()
	return nil
}
