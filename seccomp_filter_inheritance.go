// Package task models seccomp filter inheritance across a process tree.
package task

import (
	"errors"
	"sort"
	"strings"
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
	pid          string
	mode         Mode
	nnp          bool
	version      uint64
	threads      []*threadRecord
	nextThreadID int
}

// Sentinel errors returned by the registry.
var (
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

func validConfig(cfg Config) bool {
	return cfg.MaxProcesses >= 1 && cfg.MaxProcesses <= 128 &&
		cfg.MaxThreads >= 1 && cfg.MaxThreads <= 256 &&
		cfg.MaxDepth >= 1 && cfg.MaxDepth <= 64 &&
		cfg.MaxInstructions >= 1 && cfg.MaxInstructions <= 4096
}

func validAction(action Action) bool {
	return action == ActionAllow || action == ActionErrno || action == ActionTrap
}

func newThread(id int, filters []*filterRecord) *threadRecord {
	thread := &threadRecord{
		id:      id,
		filters: make([]*filterRecord, 0, len(filters)),
	}
	for _, filter := range filters {
		thread.filters = append(thread.filters, cloneFilter(filter))
	}
	return thread
}

func cloneFilter(filter *filterRecord) *filterRecord {
	if filter == nil {
		return nil
	}
	cloned := &filterRecord{
		name:         filter.name,
		defaultAct:   filter.defaultAct,
		defaultErrno: filter.defaultErrno,
		instructions: filter.instructions,
		rules:        make(map[string]Rule, len(filter.rules)),
	}
	for syscall, rule := range filter.rules {
		cloned.rules[syscall] = rule
	}
	return cloned
}

func buildFilter(spec FilterSpec, maxInstructions int) (*filterRecord, error) {
	if strings.TrimSpace(spec.Name) == "" {
		return nil, ErrInvalidFilter
	}
	if spec.Instructions <= 0 {
		return nil, ErrInvalidFilter
	}
	if !validAction(spec.Default) {
		return nil, ErrInvalidFilter
	}
	if spec.Default == ActionErrno && spec.DefaultErrno <= 0 {
		return nil, ErrInvalidFilter
	}

	ruleMap := make(map[string]Rule, len(spec.Rules))
	for _, rule := range spec.Rules {
		if strings.TrimSpace(rule.Syscall) == "" || !validAction(rule.Action) {
			return nil, ErrInvalidFilter
		}
		if rule.Action == ActionErrno && rule.Errno <= 0 {
			return nil, ErrInvalidFilter
		}
		if _, exists := ruleMap[rule.Syscall]; exists {
			return nil, ErrInvalidFilter
		}
		ruleMap[rule.Syscall] = rule
	}
	if spec.Instructions > maxInstructions {
		return nil, ErrInstructionBudget
	}

	return &filterRecord{
		name:         spec.Name,
		defaultAct:   spec.Default,
		defaultErrno: spec.DefaultErrno,
		instructions: spec.Instructions,
		rules:        ruleMap,
	}, nil
}

func findThread(process *processRecord, id int) (*threadRecord, bool) {
	for _, thread := range process.threads {
		if thread.id == id {
			return thread, true
		}
	}
	return nil, false
}

func threadZero(process *processRecord) (*threadRecord, bool) {
	return findThread(process, 0)
}

func allocateThreadID(process *processRecord) int {
	if process.nextThreadID <= 0 {
		maxID := -1
		for _, thread := range process.threads {
			if thread.id > maxID {
				maxID = thread.id
			}
		}
		process.nextThreadID = maxID + 1
	}
	id := process.nextThreadID
	process.nextThreadID++
	return id
}

func validMode(mode Mode) bool {
	return mode == ModeDisabled || mode == ModeFilter || mode == ModeStrict
}

func filterSnapshot(filter *filterRecord) FilterSnapshot {
	rules := make([]Rule, 0, len(filter.rules))
	for _, rule := range filter.rules {
		rules = append(rules, rule)
	}
	sort.Slice(rules, func(i, j int) bool {
		return rules[i].Syscall < rules[j].Syscall
	})
	return FilterSnapshot{
		Name:         filter.name,
		Default:      filter.defaultAct,
		DefaultErrno: filter.defaultErrno,
		Instructions: filter.instructions,
		Rules:        rules,
	}
}

func restoreFilter(snapshot FilterSnapshot, maxInstructions int) (*filterRecord, error) {
	filter, err := buildFilter(FilterSpec{
		Name:         snapshot.Name,
		Default:      snapshot.Default,
		DefaultErrno: snapshot.DefaultErrno,
		Instructions: snapshot.Instructions,
		Rules:        snapshot.Rules,
	}, maxInstructions)
	if err != nil {
		return nil, ErrInvalidSnapshot
	}
	return filter, nil
}

// NewSeccompFilterInheritance validates cfg and creates an empty registry.
func NewSeccompFilterInheritance(cfg Config) (*SeccompFilterInheritance, error) {
	if !validConfig(cfg) {
		return nil, ErrInvalidConfig
	}
	return &SeccompFilterInheritance{
		cfg:   cfg,
		procs: make(map[string]*processRecord),
	}, nil
}

// Spawn registers a root process with one thread.
func (s *SeccompFilterInheritance) Spawn(pid string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if strings.TrimSpace(pid) == "" {
		return ErrInvalidProcessName
	}
	if _, exists := s.procs[pid]; exists {
		return ErrProcessExists
	}
	if len(s.procs) >= s.cfg.MaxProcesses {
		return ErrProcessLimit
	}

	s.procs[pid] = &processRecord{
		pid:          pid,
		mode:         ModeDisabled,
		threads:      []*threadRecord{newThread(0, nil)},
		nextThreadID: 1,
	}
	s.stats.Spawns++
	return nil
}

// Fork creates childPID as a deep copy of parentPID.
func (s *SeccompFilterInheritance) Fork(parentPID string, childPID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	parent, exists := s.procs[parentPID]
	if !exists {
		return ErrUnknownProcess
	}
	if strings.TrimSpace(childPID) == "" {
		return ErrInvalidProcessName
	}
	if _, exists := s.procs[childPID]; exists {
		return ErrProcessExists
	}
	if len(s.procs) >= s.cfg.MaxProcesses {
		return ErrProcessLimit
	}
	zero, exists := threadZero(parent)
	if !exists {
		return ErrUnknownThread
	}

	child := &processRecord{
		pid:          childPID,
		mode:         parent.mode,
		nnp:          parent.nnp,
		threads:      []*threadRecord{newThread(0, zero.filters)},
		nextThreadID: 1,
	}
	s.procs[childPID] = child
	s.stats.Forks++
	s.stats.FiltersInherited += len(zero.filters)
	return nil
}

// AddThread appends a thread cloned from thread zero.
func (s *SeccompFilterInheritance) AddThread(pid string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	process, exists := s.procs[pid]
	if !exists {
		return ErrUnknownProcess
	}
	if len(process.threads) >= s.cfg.MaxThreads {
		return ErrThreadLimit
	}
	zero, exists := threadZero(process)
	if !exists {
		return ErrUnknownThread
	}

	process.threads = append(process.threads, newThread(allocateThreadID(process), zero.filters))
	s.stats.AddedThreads++
	return nil
}

// SetNoNewPrivs flips the process no_new_privs bit.
func (s *SeccompFilterInheritance) SetNoNewPrivs(pid string, enabled bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	process, exists := s.procs[pid]
	if !exists {
		return ErrUnknownProcess
	}
	if !enabled && process.nnp {
		return ErrNoNewPrivsImmutable
	}
	if enabled {
		process.nnp = true
	}
	return nil
}

// NoNewPrivs reports the process no_new_privs bit.
func (s *SeccompFilterInheritance) NoNewPrivs(pid string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	process, exists := s.procs[pid]
	if !exists {
		return false, ErrUnknownProcess
	}
	return process.nnp, nil
}

// Version returns the current install version of pid.
func (s *SeccompFilterInheritance) Version(pid string) (uint64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	process, exists := s.procs[pid]
	if !exists {
		return 0, ErrUnknownProcess
	}
	return process.version, nil
}

// Install pushes spec onto one thread stack using compare and swap.
func (s *SeccompFilterInheritance) Install(pid string, thread int, expectedVersion uint64, spec FilterSpec) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	process, exists := s.procs[pid]
	if !exists {
		return ErrUnknownProcess
	}
	target, exists := findThread(process, thread)
	if !exists {
		return ErrUnknownThread
	}
	if !process.nnp {
		return ErrNoNewPrivsRequired
	}
	if process.version != expectedVersion {
		return ErrStaleVersion
	}
	if process.mode == ModeStrict {
		return ErrStrictMode
	}
	filter, err := buildFilter(spec, s.cfg.MaxInstructions)
	if err != nil {
		return err
	}
	if len(target.filters) >= s.cfg.MaxDepth {
		return ErrDepthLimit
	}

	target.filters = append(target.filters, filter)
	if process.mode == ModeDisabled {
		process.mode = ModeFilter
	}
	process.version++
	s.stats.Installs++
	return nil
}

// Tsync pushes spec onto every thread stack atomically.
func (s *SeccompFilterInheritance) Tsync(pid string, expectedVersion uint64, spec FilterSpec) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	process, exists := s.procs[pid]
	if !exists {
		return ErrUnknownProcess
	}
	if !process.nnp {
		return ErrNoNewPrivsRequired
	}
	if process.version != expectedVersion {
		return ErrStaleVersion
	}
	if process.mode == ModeStrict {
		return ErrStrictMode
	}

	for _, thread := range process.threads {
		if thread.stuck {
			s.stats.TsyncFailures++
			return ErrThreadStuck
		}
	}
	filter, err := buildFilter(spec, s.cfg.MaxInstructions)
	if err != nil {
		if errors.Is(err, ErrInstructionBudget) {
			s.stats.TsyncFailures++
		}
		return err
	}

	for _, thread := range process.threads {
		if len(thread.filters) >= s.cfg.MaxDepth {
			s.stats.TsyncFailures++
			return ErrDepthLimit
		}
	}

	for _, thread := range process.threads {
		thread.filters = append(thread.filters, filter)
	}
	if process.mode == ModeDisabled {
		process.mode = ModeFilter
	}
	process.version++
	s.stats.Tsyncs++
	return nil
}

// SetMode advances the process mode from filter to strict.
func (s *SeccompFilterInheritance) SetMode(pid string, expectedVersion uint64, mode Mode) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	process, exists := s.procs[pid]
	if !exists {
		return ErrUnknownProcess
	}
	if process.version != expectedVersion {
		return ErrStaleVersion
	}
	if process.mode != ModeFilter || mode != ModeStrict {
		return ErrInvalidTransition
	}

	process.mode = ModeStrict
	process.version++
	return nil
}

// Mode reports the process mode.
func (s *SeccompFilterInheritance) Mode(pid string) (Mode, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	process, exists := s.procs[pid]
	if !exists {
		return ModeDisabled, ErrUnknownProcess
	}
	return process.mode, nil
}

// Exec collapses the process to thread zero while keeping its filters.
func (s *SeccompFilterInheritance) Exec(pid string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	process, exists := s.procs[pid]
	if !exists {
		return ErrUnknownProcess
	}
	zero, exists := threadZero(process)
	if !exists {
		return ErrUnknownThread
	}

	process.threads = []*threadRecord{zero}
	process.version++
	s.stats.Execs++
	return nil
}

// MarkThreadStuck marks or clears the stuck flag of one thread.
func (s *SeccompFilterInheritance) MarkThreadStuck(pid string, thread int, stuck bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	process, exists := s.procs[pid]
	if !exists {
		return ErrUnknownProcess
	}
	target, exists := findThread(process, thread)
	if !exists {
		return ErrUnknownThread
	}
	target.stuck = stuck
	return nil
}

// ThreadStates returns the thread states in ascending id order.
func (s *SeccompFilterInheritance) ThreadStates(pid string) ([]ThreadState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	process, exists := s.procs[pid]
	if !exists {
		return nil, ErrUnknownProcess
	}

	states := make([]ThreadState, 0, len(process.threads))
	for _, thread := range process.threads {
		names := make([]string, 0, len(thread.filters))
		for _, filter := range thread.filters {
			names = append(names, filter.name)
		}
		states = append(states, ThreadState{
			ID:          thread.id,
			Stuck:       thread.stuck,
			Depth:       len(thread.filters),
			FilterNames: names,
		})
	}
	sort.Slice(states, func(i, j int) bool {
		return states[i].ID < states[j].ID
	})
	return states, nil
}

// Decide evaluates syscall against the newest filter of one thread.
func (s *SeccompFilterInheritance) Decide(pid string, thread int, syscall string) (Decision, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	process, exists := s.procs[pid]
	if !exists {
		return Decision{}, ErrUnknownProcess
	}
	target, exists := findThread(process, thread)
	if !exists {
		return Decision{}, ErrUnknownThread
	}
	if strings.TrimSpace(syscall) == "" {
		return Decision{}, ErrInvalidFilter
	}

	for i := len(target.filters) - 1; i >= 0; i-- {
		filter := target.filters[i]
		if rule, exists := filter.rules[syscall]; exists {
			s.stats.Decisions++
			decision := Decision{Action: rule.Action, Filter: filter.name}
			switch rule.Action {
			case ActionErrno:
				decision.Errno = rule.Errno
				s.stats.Denied++
			case ActionTrap:
				s.stats.Trapped++
			}
			return decision, nil
		}
		if filter.defaultAct != ActionAllow {
			s.stats.Decisions++
			decision := Decision{Action: filter.defaultAct, Filter: filter.name}
			switch filter.defaultAct {
			case ActionErrno:
				decision.Errno = filter.defaultErrno
				s.stats.Denied++
			case ActionTrap:
				s.stats.Trapped++
			}
			return decision, nil
		}
	}

	s.stats.Decisions++
	return Decision{Action: ActionAllow}, nil
}

// Snapshot exports a deep copy of the whole registry.
func (s *SeccompFilterInheritance) Snapshot() (Snapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	pids := make([]string, 0, len(s.procs))
	for pid := range s.procs {
		pids = append(pids, pid)
	}
	sort.Strings(pids)

	processes := make([]ProcessSnapshot, 0, len(pids))
	for _, pid := range pids {
		process := s.procs[pid]
		threads := make([]ThreadSnapshot, 0, len(process.threads))
		for _, thread := range process.threads {
			filters := make([]FilterSnapshot, 0, len(thread.filters))
			for _, filter := range thread.filters {
				filters = append(filters, filterSnapshot(filter))
			}
			threads = append(threads, ThreadSnapshot{
				ID:      thread.id,
				Stuck:   thread.stuck,
				Filters: filters,
			})
		}
		sort.Slice(threads, func(i, j int) bool {
			return threads[i].ID < threads[j].ID
		})
		processes = append(processes, ProcessSnapshot{
			PID:        process.pid,
			Mode:       process.mode,
			NoNewPrivs: process.nnp,
			Version:    process.version,
			Threads:    threads,
		})
	}

	return Snapshot{
		Config:    s.cfg,
		Processes: processes,
		Stats:     s.stats,
	}, nil
}

// Restore replaces the registry state with snap.
func (s *SeccompFilterInheritance) Restore(snap Snapshot) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !validConfig(snap.Config) {
		return ErrInvalidSnapshot
	}
	if snap.Config != s.cfg {
		return ErrSnapshotMismatch
	}
	if len(snap.Processes) > snap.Config.MaxProcesses {
		return ErrInvalidSnapshot
	}

	restored := make(map[string]*processRecord, len(snap.Processes))
	for _, processSnapshot := range snap.Processes {
		if strings.TrimSpace(processSnapshot.PID) == "" || !validMode(processSnapshot.Mode) {
			return ErrInvalidSnapshot
		}
		if _, exists := restored[processSnapshot.PID]; exists {
			return ErrInvalidSnapshot
		}
		if len(processSnapshot.Threads) == 0 || len(processSnapshot.Threads) > snap.Config.MaxThreads {
			return ErrInvalidSnapshot
		}

		threads := make([]*threadRecord, 0, len(processSnapshot.Threads))
		seenThreads := make(map[int]bool, len(processSnapshot.Threads))
		nextThreadID := 0
		for _, threadSnapshot := range processSnapshot.Threads {
			if threadSnapshot.ID < 0 || seenThreads[threadSnapshot.ID] {
				return ErrInvalidSnapshot
			}
			if len(threadSnapshot.Filters) > snap.Config.MaxDepth {
				return ErrInvalidSnapshot
			}
			seenThreads[threadSnapshot.ID] = true
			if threadSnapshot.ID >= nextThreadID {
				nextThreadID = threadSnapshot.ID + 1
			}

			thread := &threadRecord{
				id:      threadSnapshot.ID,
				stuck:   threadSnapshot.Stuck,
				filters: make([]*filterRecord, 0, len(threadSnapshot.Filters)),
			}
			for _, filterSnapshot := range threadSnapshot.Filters {
				filter, err := restoreFilter(filterSnapshot, snap.Config.MaxInstructions)
				if err != nil {
					return ErrInvalidSnapshot
				}
				thread.filters = append(thread.filters, filter)
			}
			threads = append(threads, thread)
		}
		sort.Slice(threads, func(i, j int) bool {
			return threads[i].id < threads[j].id
		})
		if !seenThreads[0] {
			return ErrInvalidSnapshot
		}

		restored[processSnapshot.PID] = &processRecord{
			pid:          processSnapshot.PID,
			mode:         processSnapshot.Mode,
			nnp:          processSnapshot.NoNewPrivs,
			version:      processSnapshot.Version,
			threads:      threads,
			nextThreadID: nextThreadID,
		}
	}

	s.procs = restored
	s.stats = snap.Stats
	return nil
}

// Stats returns a copy of the registry counters.
func (s *SeccompFilterInheritance) Stats() (Stats, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stats, nil
}

// Processes returns the registered process names in ascending order.
func (s *SeccompFilterInheritance) Processes() ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	pids := make([]string, 0, len(s.procs))
	for pid := range s.procs {
		pids = append(pids, pid)
	}
	sort.Strings(pids)
	return pids, nil
}
