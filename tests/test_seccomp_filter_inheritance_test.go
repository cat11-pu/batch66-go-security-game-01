package task_test

import (
	"errors"
	"reflect"
	"sync"
	"testing"

	task "gsb/batch66-go-safety-sys-05"
)

func baseConfig() task.Config {
	return task.Config{
		MaxProcesses:    4,
		MaxThreads:      4,
		MaxDepth:        4,
		MaxInstructions: 64,
	}
}

func newInheritance(t *testing.T, cfg task.Config) *task.SeccompFilterInheritance {
	t.Helper()
	s, err := task.NewSeccompFilterInheritance(cfg)
	if err != nil {
		t.Fatalf("NewSeccompFilterInheritance: %v", err)
	}
	if s == nil {
		t.Fatal("NewSeccompFilterInheritance returned nil")
	}
	return s
}

func mustSpawn(t *testing.T, s *task.SeccompFilterInheritance, pid string) {
	t.Helper()
	if err := s.Spawn(pid); err != nil {
		t.Fatalf("Spawn(%q): %v", pid, err)
	}
}

func mustNNP(t *testing.T, s *task.SeccompFilterInheritance, pid string) {
	t.Helper()
	if err := s.SetNoNewPrivs(pid, true); err != nil {
		t.Fatalf("SetNoNewPrivs(%q, true): %v", pid, err)
	}
}

func makeSpec(name string, instructions int, rules ...task.Rule) task.FilterSpec {
	return task.FilterSpec{
		Name:         name,
		Default:      task.ActionAllow,
		Instructions: instructions,
		Rules:        rules,
	}
}

func mustInstall(t *testing.T, s *task.SeccompFilterInheritance, pid string, thread int, spec task.FilterSpec) {
	t.Helper()
	v, err := s.Version(pid)
	if err != nil {
		t.Fatalf("Version(%q): %v", pid, err)
	}
	if err := s.Install(pid, thread, v, spec); err != nil {
		t.Fatalf("Install(%q, %d, %q): %v", pid, thread, spec.Name, err)
	}
}

func mustTsync(t *testing.T, s *task.SeccompFilterInheritance, pid string, spec task.FilterSpec) {
	t.Helper()
	v, err := s.Version(pid)
	if err != nil {
		t.Fatalf("Version(%q): %v", pid, err)
	}
	if err := s.Tsync(pid, v, spec); err != nil {
		t.Fatalf("Tsync(%q, %q): %v", pid, spec.Name, err)
	}
}

func TestConfigValidationAndSpawn(t *testing.T) {
	bad := []task.Config{
		{MaxProcesses: 0, MaxThreads: 1, MaxDepth: 1, MaxInstructions: 1},
		{MaxProcesses: 1, MaxThreads: 0, MaxDepth: 1, MaxInstructions: 1},
		{MaxProcesses: 1, MaxThreads: 1, MaxDepth: 0, MaxInstructions: 1},
		{MaxProcesses: 1, MaxThreads: 1, MaxDepth: 1, MaxInstructions: 0},
		{MaxProcesses: 129, MaxThreads: 1, MaxDepth: 1, MaxInstructions: 1},
		{MaxProcesses: 1, MaxThreads: 257, MaxDepth: 1, MaxInstructions: 1},
		{MaxProcesses: 1, MaxThreads: 1, MaxDepth: 65, MaxInstructions: 1},
		{MaxProcesses: 1, MaxThreads: 1, MaxDepth: 1, MaxInstructions: 4097},
	}
	for _, cfg := range bad {
		s, err := task.NewSeccompFilterInheritance(cfg)
		if !errors.Is(err, task.ErrInvalidConfig) || s != nil {
			t.Fatalf("NewSeccompFilterInheritance(%+v) = (%v, %v), want (nil, ErrInvalidConfig)", cfg, s, err)
		}
	}

	s := newInheritance(t, baseConfig())
	mustSpawn(t, s, "init")
	if err := s.Spawn("init"); !errors.Is(err, task.ErrProcessExists) {
		t.Fatalf("duplicate Spawn error = %v, want ErrProcessExists", err)
	}
	if err := s.Spawn(""); !errors.Is(err, task.ErrInvalidProcessName) {
		t.Fatalf("empty Spawn error = %v, want ErrInvalidProcessName", err)
	}
	mode, err := s.Mode("init")
	if err != nil || mode != task.ModeDisabled {
		t.Fatalf("Mode(init) = (%d, %v), want ModeDisabled", mode, err)
	}
	nnp, err := s.NoNewPrivs("init")
	if err != nil || nnp {
		t.Fatalf("NoNewPrivs(init) = (%t, %v), want false", nnp, err)
	}
	v, err := s.Version("init")
	if err != nil || v != 0 {
		t.Fatalf("Version(init) = (%d, %v), want 0", v, err)
	}
	states, err := s.ThreadStates("init")
	if err != nil || len(states) != 1 {
		t.Fatalf("ThreadStates(init) = (%v, %v), want one thread", states, err)
	}
	if states[0].ID != 0 || states[0].Depth != 0 || states[0].Stuck || len(states[0].FilterNames) != 0 {
		t.Fatalf("initial thread state = %+v, want idle thread zero", states[0])
	}
	if _, err := s.Mode("ghost"); !errors.Is(err, task.ErrUnknownProcess) {
		t.Fatalf("Mode(ghost) error = %v, want ErrUnknownProcess", err)
	}
	if _, err := s.Version("ghost"); !errors.Is(err, task.ErrUnknownProcess) {
		t.Fatalf("Version(ghost) error = %v, want ErrUnknownProcess", err)
	}
	if err := s.AddThread("ghost"); !errors.Is(err, task.ErrUnknownProcess) {
		t.Fatalf("AddThread(ghost) error = %v, want ErrUnknownProcess", err)
	}

	for _, pid := range []string{"p1", "p2", "p3"} {
		mustSpawn(t, s, pid)
	}
	if err := s.Spawn("p4"); !errors.Is(err, task.ErrProcessLimit) {
		t.Fatalf("over-limit Spawn error = %v, want ErrProcessLimit", err)
	}
	stats, err := s.Stats()
	if err != nil || stats.Spawns != 4 {
		t.Fatalf("Stats().Spawns = %d (err %v), want 4", stats.Spawns, err)
	}
	if procs, err := s.Processes(); err != nil || !reflect.DeepEqual(procs, []string{"init", "p1", "p2", "p3"}) {
		t.Fatalf("Processes() = (%v, %v), want sorted registry", procs, err)
	}
}

func TestForkInheritsDeepCopiedState(t *testing.T) {
	s := newInheritance(t, baseConfig())
	mustSpawn(t, s, "parent")
	mustNNP(t, s, "parent")
	mustInstall(t, s, "parent", 0, makeSpec("base", 8, task.Rule{Syscall: "read", Action: task.ActionErrno, Errno: 13}))

	if err := s.Fork("parent", "child"); err != nil {
		t.Fatalf("Fork(parent, child): %v", err)
	}
	if err := s.Fork("parent", "parent"); !errors.Is(err, task.ErrProcessExists) {
		t.Fatalf("Fork(parent, parent) error = %v, want ErrProcessExists", err)
	}
	if err := s.Fork("ghost", "child2"); !errors.Is(err, task.ErrUnknownProcess) {
		t.Fatalf("Fork(ghost) error = %v, want ErrUnknownProcess", err)
	}

	mode, err := s.Mode("child")
	if err != nil || mode != task.ModeFilter {
		t.Fatalf("Mode(child) = (%d, %v), want ModeFilter", mode, err)
	}
	nnp, err := s.NoNewPrivs("child")
	if err != nil || !nnp {
		t.Fatalf("NoNewPrivs(child) = (%t, %v), want true", nnp, err)
	}
	v, err := s.Version("child")
	if err != nil || v != 0 {
		t.Fatalf("Version(child) = (%d, %v), want 0", v, err)
	}
	childThreads, err := s.ThreadStates("child")
	if err != nil || len(childThreads) != 1 || childThreads[0].Depth != 1 {
		t.Fatalf("ThreadStates(child) = (%+v, %v), want one inherited filter", childThreads, err)
	}
	if !reflect.DeepEqual(childThreads[0].FilterNames, []string{"base"}) {
		t.Fatalf("child filters = %v, want [base]", childThreads[0].FilterNames)
	}

	mustInstall(t, s, "child", 0, makeSpec("child-only", 8, task.Rule{Syscall: "read", Action: task.ActionAllow}))
	parentThreads, err := s.ThreadStates("parent")
	if err != nil || len(parentThreads) != 1 || parentThreads[0].Depth != 1 {
		t.Fatalf("parent depth after child install = (%+v, %v), want 1", parentThreads, err)
	}
	if decision, err := s.Decide("parent", 0, "read"); err != nil || decision.Action != task.ActionErrno || decision.Errno != 13 || decision.Filter != "base" {
		t.Fatalf("Decide(parent, read) = (%+v, %v), want errno 13 from base", decision, err)
	}
	if decision, err := s.Decide("child", 0, "read"); err != nil || decision.Action != task.ActionAllow || decision.Filter != "child-only" {
		t.Fatalf("Decide(child, read) = (%+v, %v), want allow from child-only", decision, err)
	}
	if decision, err := s.Decide("child", 0, "write"); err != nil || decision.Action != task.ActionAllow || decision.Filter != "" {
		t.Fatalf("Decide(child, write) = (%+v, %v), want allow with no filter", decision, err)
	}
	stats, err := s.Stats()
	if err != nil || stats.Forks != 1 || stats.FiltersInherited != 1 {
		t.Fatalf("Stats() = %+v (err %v), want one fork and one inherited filter", stats, err)
	}
}

func TestNoNewPrivsGate(t *testing.T) {
	s := newInheritance(t, baseConfig())
	mustSpawn(t, s, "gate")
	spec := makeSpec("strict-io", 8, task.Rule{Syscall: "read", Action: task.ActionErrno, Errno: 13})

	if err := s.Install("gate", 0, 0, spec); !errors.Is(err, task.ErrNoNewPrivsRequired) {
		t.Fatalf("Install without no_new_privs error = %v, want ErrNoNewPrivsRequired", err)
	}
	if err := s.Tsync("gate", 0, spec); !errors.Is(err, task.ErrNoNewPrivsRequired) {
		t.Fatalf("Tsync without no_new_privs error = %v, want ErrNoNewPrivsRequired", err)
	}
	if v, err := s.Version("gate"); err != nil || v != 0 {
		t.Fatalf("Version(gate) = (%d, %v), want 0 after gated installs", v, err)
	}
	states, err := s.ThreadStates("gate")
	if err != nil || len(states) != 1 || states[0].Depth != 0 {
		t.Fatalf("ThreadStates(gate) = (%+v, %v), want depth 0", states, err)
	}
	if mode, err := s.Mode("gate"); err != nil || mode != task.ModeDisabled {
		t.Fatalf("Mode(gate) = (%d, %v), want ModeDisabled", mode, err)
	}
	stats, err := s.Stats()
	if err != nil || stats.Installs != 0 || stats.TsyncFailures != 0 {
		t.Fatalf("Stats() = %+v (err %v), want no install accounting", stats, err)
	}

	mustNNP(t, s, "gate")
	if err := s.SetNoNewPrivs("gate", true); err != nil {
		t.Fatalf("idempotent SetNoNewPrivs(true): %v", err)
	}
	mustInstall(t, s, "gate", 0, spec)
	if mode, err := s.Mode("gate"); err != nil || mode != task.ModeFilter {
		t.Fatalf("Mode(gate) = (%d, %v), want ModeFilter", mode, err)
	}
	if err := s.SetNoNewPrivs("gate", false); !errors.Is(err, task.ErrNoNewPrivsImmutable) {
		t.Fatalf("clearing no_new_privs error = %v, want ErrNoNewPrivsImmutable", err)
	}
	if nnp, err := s.NoNewPrivs("gate"); err != nil || !nnp {
		t.Fatalf("NoNewPrivs(gate) = (%t, %v), want true", nnp, err)
	}
}

func TestInstallValidationAndAtomicity(t *testing.T) {
	s := newInheritance(t, baseConfig())
	mustSpawn(t, s, "v")
	mustNNP(t, s, "v")

	cases := []struct {
		name    string
		version uint64
		spec    task.FilterSpec
		want    error
	}{
		{
			name:    "stale version",
			version: 1,
			spec:    makeSpec("ok", 8),
			want:    task.ErrStaleVersion,
		},
		{
			name:    "empty name",
			version: 0,
			spec:    makeSpec("", 8),
			want:    task.ErrInvalidFilter,
		},
		{
			name:    "zero instructions",
			version: 0,
			spec:    makeSpec("zero", 0),
			want:    task.ErrInvalidFilter,
		},
		{
			name:    "bad default action",
			version: 0,
			spec:    task.FilterSpec{Name: "bad-default", Default: task.Action(9), Instructions: 8},
			want:    task.ErrInvalidFilter,
		},
		{
			name:    "errno without value",
			version: 0,
			spec:    makeSpec("bad-errno", 8, task.Rule{Syscall: "read", Action: task.ActionErrno}),
			want:    task.ErrInvalidFilter,
		},
		{
			name:    "empty syscall",
			version: 0,
			spec:    makeSpec("bad-syscall", 8, task.Rule{Syscall: "", Action: task.ActionAllow}),
			want:    task.ErrInvalidFilter,
		},
		{
			name:    "duplicate syscall",
			version: 0,
			spec: makeSpec("duplicate", 8,
				task.Rule{Syscall: "read", Action: task.ActionAllow},
				task.Rule{Syscall: "read", Action: task.ActionTrap},
			),
			want: task.ErrInvalidFilter,
		},
		{
			name:    "instruction budget",
			version: 0,
			spec:    makeSpec("too-long", 65),
			want:    task.ErrInstructionBudget,
		},
	}
	for _, tc := range cases {
		err := s.Install("v", 0, tc.version, tc.spec)
		if !errors.Is(err, tc.want) {
			t.Fatalf("%s: Install error = %v, want %v", tc.name, err, tc.want)
		}
		if v, err := s.Version("v"); err != nil || v != 0 {
			t.Fatalf("%s: Version = (%d, %v), want 0 after rejection", tc.name, v, err)
		}
		states, err := s.ThreadStates("v")
		if err != nil || states[0].Depth != 0 {
			t.Fatalf("%s: ThreadStates = (%+v, %v), want empty stack", tc.name, states, err)
		}
		if stats, err := s.Stats(); err != nil || stats.Installs != 0 {
			t.Fatalf("%s: Stats = %+v (err %v), want no install", tc.name, stats, err)
		}
	}

	mustInstall(t, s, "v", 0, makeSpec("max-budget", 64,
		task.Rule{Syscall: "read", Action: task.ActionAllow},
		task.Rule{Syscall: "write", Action: task.ActionErrno, Errno: 13},
	))
	for _, name := range []string{"f1", "f2", "f3"} {
		mustInstall(t, s, "v", 0, makeSpec(name, 8))
	}
	if err := s.Install("v", 0, 4, makeSpec("f4", 8)); !errors.Is(err, task.ErrDepthLimit) {
		t.Fatalf("over-depth Install error = %v, want ErrDepthLimit", err)
	}
	states, err := s.ThreadStates("v")
	if err != nil || states[0].Depth != 4 {
		t.Fatalf("ThreadStates depth = (%+v, %v), want 4", states, err)
	}
	if !reflect.DeepEqual(states[0].FilterNames, []string{"max-budget", "f1", "f2", "f3"}) {
		t.Fatalf("FilterNames = %v, want insertion order", states[0].FilterNames)
	}
	if v, err := s.Version("v"); err != nil || v != 4 {
		t.Fatalf("Version = (%d, %v), want 4", v, err)
	}
	if stats, err := s.Stats(); err != nil || stats.Installs != 4 {
		t.Fatalf("Stats.Installs = %d (err %v), want 4", stats.Installs, err)
	}
}

func TestInstallAppliesOnlyToTargetThread(t *testing.T) {
	s := newInheritance(t, baseConfig())
	mustSpawn(t, s, "multi")
	mustNNP(t, s, "multi")
	if err := s.AddThread("multi"); err != nil {
		t.Fatalf("AddThread: %v", err)
	}
	mustInstall(t, s, "multi", 1, makeSpec("thread-one", 8,
		task.Rule{Syscall: "read", Action: task.ActionErrno, Errno: 13},
	))

	states, err := s.ThreadStates("multi")
	if err != nil || len(states) != 2 {
		t.Fatalf("ThreadStates = (%+v, %v), want two threads", states, err)
	}
	if states[0].Depth != 0 || len(states[0].FilterNames) != 0 {
		t.Fatalf("thread 0 state = %+v, want empty stack", states[0])
	}
	if states[1].Depth != 1 || !reflect.DeepEqual(states[1].FilterNames, []string{"thread-one"}) {
		t.Fatalf("thread 1 state = %+v, want one filter", states[1])
	}
	if mode, err := s.Mode("multi"); err != nil || mode != task.ModeFilter {
		t.Fatalf("Mode = (%d, %v), want ModeFilter", mode, err)
	}
	if d, err := s.Decide("multi", 0, "read"); err != nil || d.Action != task.ActionAllow || d.Filter != "" {
		t.Fatalf("Decide(thread 0, read) = (%+v, %v), want unfiltered allow", d, err)
	}
	if d, err := s.Decide("multi", 1, "read"); err != nil || d.Action != task.ActionErrno || d.Errno != 13 || d.Filter != "thread-one" {
		t.Fatalf("Decide(thread 1, read) = (%+v, %v), want errno 13", d, err)
	}
	v, err := s.Version("multi")
	if err != nil {
		t.Fatalf("Version: %v", err)
	}
	if err := s.Install("multi", 9, v, makeSpec("nowhere", 8)); !errors.Is(err, task.ErrUnknownThread) {
		t.Fatalf("Install on unknown thread error = %v, want ErrUnknownThread", err)
	}
	if _, err := s.Decide("multi", 9, "read"); !errors.Is(err, task.ErrUnknownThread) {
		t.Fatalf("Decide on unknown thread error = %v, want ErrUnknownThread", err)
	}
	stats, err := s.Stats()
	if err != nil || stats.Decisions != 2 || stats.Denied != 1 || stats.Trapped != 0 {
		t.Fatalf("Stats() = %+v (err %v), want 2 decisions and 1 denial", stats, err)
	}
}

func TestInstallStacksUntilDepthLimit(t *testing.T) {
	cfg := baseConfig()
	cfg.MaxDepth = 3
	s := newInheritance(t, cfg)
	mustSpawn(t, s, "depth")
	mustNNP(t, s, "depth")
	for _, name := range []string{"f0", "f1", "f2"} {
		mustInstall(t, s, "depth", 0, makeSpec(name, 8))
	}
	if err := s.Install("depth", 0, 3, makeSpec("f3", 8)); !errors.Is(err, task.ErrDepthLimit) {
		t.Fatalf("Install at depth limit error = %v, want ErrDepthLimit", err)
	}
	states, err := s.ThreadStates("depth")
	if err != nil || states[0].Depth != 3 {
		t.Fatalf("ThreadStates = (%+v, %v), want depth 3", states, err)
	}
	if !reflect.DeepEqual(states[0].FilterNames, []string{"f0", "f1", "f2"}) {
		t.Fatalf("FilterNames = %v, want [f0 f1 f2]", states[0].FilterNames)
	}
	if v, err := s.Version("depth"); err != nil || v != 3 {
		t.Fatalf("Version = (%d, %v), want 3 after three installs", v, err)
	}
	if stats, err := s.Stats(); err != nil || stats.Installs != 3 {
		t.Fatalf("Stats.Installs = %d (err %v), want 3", stats.Installs, err)
	}
}

func TestTsyncAppliesToAllThreads(t *testing.T) {
	s := newInheritance(t, baseConfig())
	mustSpawn(t, s, "sync")
	for i := 0; i < 2; i++ {
		if err := s.AddThread("sync"); err != nil {
			t.Fatalf("AddThread %d: %v", i, err)
		}
	}
	mustNNP(t, s, "sync")
	mustTsync(t, s, "sync", makeSpec("all-threads", 8,
		task.Rule{Syscall: "write", Action: task.ActionErrno, Errno: 1},
	))

	states, err := s.ThreadStates("sync")
	if err != nil || len(states) != 3 {
		t.Fatalf("ThreadStates = (%+v, %v), want three threads", states, err)
	}
	for _, state := range states {
		if state.Depth != 1 || !reflect.DeepEqual(state.FilterNames, []string{"all-threads"}) {
			t.Fatalf("thread %d state = %+v, want one shared filter", state.ID, state)
		}
	}
	for thread := 0; thread < 3; thread++ {
		d, err := s.Decide("sync", thread, "write")
		if err != nil || d.Action != task.ActionErrno || d.Errno != 1 || d.Filter != "all-threads" {
			t.Fatalf("Decide(thread %d, write) = (%+v, %v), want errno 1", thread, d, err)
		}
	}
	if v, err := s.Version("sync"); err != nil || v != 1 {
		t.Fatalf("Version = (%d, %v), want 1 after one tsync", v, err)
	}
	stats, err := s.Stats()
	if err != nil || stats.Tsyncs != 1 || stats.Installs != 0 || stats.AddedThreads != 2 {
		t.Fatalf("Stats() = %+v (err %v), want one tsync, no installs, two threads", stats, err)
	}
}

func TestTsyncStuckThreadRollsBack(t *testing.T) {
	s := newInheritance(t, baseConfig())
	mustSpawn(t, s, "stuck")
	if err := s.AddThread("stuck"); err != nil {
		t.Fatalf("AddThread: %v", err)
	}
	mustNNP(t, s, "stuck")
	mustTsync(t, s, "stuck", makeSpec("base", 8))
	if err := s.MarkThreadStuck("stuck", 1, true); err != nil {
		t.Fatalf("MarkThreadStuck(true): %v", err)
	}

	if err := s.Tsync("stuck", 1, makeSpec("extra", 8)); !errors.Is(err, task.ErrThreadStuck) {
		t.Fatalf("Tsync with stuck thread error = %v, want ErrThreadStuck", err)
	}
	states, err := s.ThreadStates("stuck")
	if err != nil || len(states) != 2 {
		t.Fatalf("ThreadStates = (%+v, %v), want two threads", states, err)
	}
	for _, state := range states {
		if state.Depth != 1 || !reflect.DeepEqual(state.FilterNames, []string{"base"}) {
			t.Fatalf("thread %d state = %+v, want unchanged stack", state.ID, state)
		}
	}
	if v, err := s.Version("stuck"); err != nil || v != 1 {
		t.Fatalf("Version = (%d, %v), want 1 after failed tsync", v, err)
	}
	stats, err := s.Stats()
	if err != nil || stats.Tsyncs != 1 || stats.TsyncFailures != 1 {
		t.Fatalf("Stats() = %+v (err %v), want one tsync and one failure", stats, err)
	}

	if err := s.MarkThreadStuck("stuck", 1, false); err != nil {
		t.Fatalf("MarkThreadStuck(false): %v", err)
	}
	mustTsync(t, s, "stuck", makeSpec("extra", 8))
	states, err = s.ThreadStates("stuck")
	if err != nil {
		t.Fatalf("ThreadStates after retry: %v", err)
	}
	for _, state := range states {
		if state.Depth != 2 || !reflect.DeepEqual(state.FilterNames, []string{"base", "extra"}) {
			t.Fatalf("thread %d state = %+v, want both filters", state.ID, state)
		}
	}
	if v, err := s.Version("stuck"); err != nil || v != 2 {
		t.Fatalf("Version = (%d, %v), want 2", v, err)
	}
	if err := s.MarkThreadStuck("stuck", 7, true); !errors.Is(err, task.ErrUnknownThread) {
		t.Fatalf("MarkThreadStuck unknown thread error = %v, want ErrUnknownThread", err)
	}
	if err := s.MarkThreadStuck("ghost", 0, true); !errors.Is(err, task.ErrUnknownProcess) {
		t.Fatalf("MarkThreadStuck unknown process error = %v, want ErrUnknownProcess", err)
	}
}

func TestTsyncPreflightLeavesNoPartialState(t *testing.T) {
	cfg := baseConfig()
	cfg.MaxDepth = 2
	s := newInheritance(t, cfg)
	mustSpawn(t, s, "preflight")
	if err := s.AddThread("preflight"); err != nil {
		t.Fatalf("AddThread: %v", err)
	}
	mustNNP(t, s, "preflight")
	mustTsync(t, s, "preflight", makeSpec("first", 8))
	mustInstall(t, s, "preflight", 1, makeSpec("second", 8))

	if err := s.Tsync("preflight", 2, makeSpec("third", 8)); !errors.Is(err, task.ErrDepthLimit) {
		t.Fatalf("Tsync over depth error = %v, want ErrDepthLimit", err)
	}
	states, err := s.ThreadStates("preflight")
	if err != nil || len(states) != 2 {
		t.Fatalf("ThreadStates = (%+v, %v), want two threads", states, err)
	}
	if states[0].Depth != 1 || !reflect.DeepEqual(states[0].FilterNames, []string{"first"}) {
		t.Fatalf("thread 0 state = %+v, want unchanged depth 1", states[0])
	}
	if states[1].Depth != 2 || !reflect.DeepEqual(states[1].FilterNames, []string{"first", "second"}) {
		t.Fatalf("thread 1 state = %+v, want unchanged depth 2", states[1])
	}
	if v, err := s.Version("preflight"); err != nil || v != 2 {
		t.Fatalf("Version = (%d, %v), want 2", v, err)
	}
	if err := s.Tsync("preflight", 2, makeSpec("too-long", 65)); !errors.Is(err, task.ErrInstructionBudget) {
		t.Fatalf("Tsync over budget error = %v, want ErrInstructionBudget", err)
	}
	stats, err := s.Stats()
	if err != nil || stats.Tsyncs != 1 || stats.TsyncFailures != 2 || stats.Installs != 1 {
		t.Fatalf("Stats() = %+v (err %v), want one tsync, two failures, one install", stats, err)
	}
}

func TestConcurrentInstallOnlyOneSucceeds(t *testing.T) {
	s := newInheritance(t, baseConfig())
	mustSpawn(t, s, "race")
	mustNNP(t, s, "race")
	spec := makeSpec("once", 8, task.Rule{Syscall: "read", Action: task.ActionErrno, Errno: 13})

	var wg sync.WaitGroup
	results := make(chan error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results <- s.Install("race", 0, 0, spec)
		}()
	}
	wg.Wait()
	close(results)

	ok, stale := 0, 0
	for err := range results {
		switch {
		case err == nil:
			ok++
		case errors.Is(err, task.ErrStaleVersion):
			stale++
		default:
			t.Fatalf("unexpected concurrent Install error: %v", err)
		}
	}
	if ok != 1 || stale != 1 {
		t.Fatalf("concurrent Install results: ok=%d stale=%d, want 1 and 1", ok, stale)
	}
	states, err := s.ThreadStates("race")
	if err != nil || states[0].Depth != 1 {
		t.Fatalf("ThreadStates = (%+v, %v), want depth 1", states, err)
	}
	if v, err := s.Version("race"); err != nil || v != 1 {
		t.Fatalf("Version = (%d, %v), want 1", v, err)
	}
	if stats, err := s.Stats(); err != nil || stats.Installs != 1 {
		t.Fatalf("Stats.Installs = %d (err %v), want 1", stats.Installs, err)
	}
}

func TestConcurrentInstallAndTsyncSingleWinner(t *testing.T) {
	s := newInheritance(t, baseConfig())
	mustSpawn(t, s, "mixed")
	if err := s.AddThread("mixed"); err != nil {
		t.Fatalf("AddThread: %v", err)
	}
	mustNNP(t, s, "mixed")

	var wg sync.WaitGroup
	results := make(chan error, 2)
	wg.Add(2)
	go func() {
		defer wg.Done()
		results <- s.Install("mixed", 0, 0, makeSpec("install-wins", 8))
	}()
	go func() {
		defer wg.Done()
		results <- s.Tsync("mixed", 0, makeSpec("tsync-wins", 8))
	}()
	wg.Wait()
	close(results)

	ok, stale := 0, 0
	for err := range results {
		switch {
		case err == nil:
			ok++
		case errors.Is(err, task.ErrStaleVersion):
			stale++
		default:
			t.Fatalf("unexpected mixed race error: %v", err)
		}
	}
	if ok != 1 || stale != 1 {
		t.Fatalf("mixed race results: ok=%d stale=%d, want 1 and 1", ok, stale)
	}
	states, err := s.ThreadStates("mixed")
	if err != nil || len(states) != 2 {
		t.Fatalf("ThreadStates = (%+v, %v), want two threads", states, err)
	}
	stats, err := s.Stats()
	if err != nil || stats.Installs+stats.Tsyncs != 1 {
		t.Fatalf("Stats() = %+v (err %v), want exactly one winner", stats, err)
	}
	if stats.TsyncFailures != 0 {
		t.Fatalf("Stats.TsyncFailures = %d, want 0 for a stale version", stats.TsyncFailures)
	}
	switch {
	case stats.Installs == 1:
		if states[0].Depth != 1 || states[1].Depth != 0 {
			t.Fatalf("install winner states = (%+v, %+v), want only thread 0 filtered", states[0], states[1])
		}
	case stats.Tsyncs == 1:
		for _, state := range states {
			if state.Depth != 1 || !reflect.DeepEqual(state.FilterNames, []string{"tsync-wins"}) {
				t.Fatalf("tsync winner state = %+v, want every thread filtered", state)
			}
		}
	default:
		t.Fatalf("Stats() = %+v, want one install or one tsync", stats)
	}
	if v, err := s.Version("mixed"); err != nil || v != 1 {
		t.Fatalf("Version = (%d, %v), want 1", v, err)
	}
}

func TestExecCollapsesThreadsAndPreservesState(t *testing.T) {
	s := newInheritance(t, baseConfig())
	mustSpawn(t, s, "exec")
	for i := 0; i < 2; i++ {
		if err := s.AddThread("exec"); err != nil {
			t.Fatalf("AddThread %d: %v", i, err)
		}
	}
	mustNNP(t, s, "exec")
	mustTsync(t, s, "exec", makeSpec("kept", 8,
		task.Rule{Syscall: "read", Action: task.ActionErrno, Errno: 13},
	))

	if err := s.Exec("exec"); err != nil {
		t.Fatalf("Exec: %v", err)
	}
	states, err := s.ThreadStates("exec")
	if err != nil || len(states) != 1 {
		t.Fatalf("ThreadStates after exec = (%+v, %v), want one thread", states, err)
	}
	if states[0].Depth != 1 || !reflect.DeepEqual(states[0].FilterNames, []string{"kept"}) {
		t.Fatalf("thread after exec = %+v, want preserved filter", states[0])
	}
	if mode, err := s.Mode("exec"); err != nil || mode != task.ModeFilter {
		t.Fatalf("Mode after exec = (%d, %v), want ModeFilter", mode, err)
	}
	if nnp, err := s.NoNewPrivs("exec"); err != nil || !nnp {
		t.Fatalf("NoNewPrivs after exec = (%t, %v), want true", nnp, err)
	}
	if v, err := s.Version("exec"); err != nil || v != 2 {
		t.Fatalf("Version after exec = (%d, %v), want 2", v, err)
	}
	if err := s.Exec("exec"); err != nil {
		t.Fatalf("second Exec: %v", err)
	}
	mustInstall(t, s, "exec", 0, makeSpec("post-exec", 8))
	states, err = s.ThreadStates("exec")
	if err != nil || states[0].Depth != 2 {
		t.Fatalf("ThreadStates after post-exec install = (%+v, %v), want depth 2", states, err)
	}
	if v, err := s.Version("exec"); err != nil || v != 4 {
		t.Fatalf("Version after install = (%d, %v), want 4", v, err)
	}

	if err := s.SetMode("exec", 4, task.ModeStrict); err != nil {
		t.Fatalf("SetMode(strict): %v", err)
	}
	if err := s.Exec("exec"); err != nil {
		t.Fatalf("Exec in strict mode: %v", err)
	}
	if mode, err := s.Mode("exec"); err != nil || mode != task.ModeStrict {
		t.Fatalf("Mode after strict exec = (%d, %v), want ModeStrict", mode, err)
	}
	if err := s.Install("exec", 0, 6, makeSpec("blocked", 8)); !errors.Is(err, task.ErrStrictMode) {
		t.Fatalf("Install after strict exec error = %v, want ErrStrictMode", err)
	}
	stats, err := s.Stats()
	if err != nil || stats.Execs != 3 || stats.Installs != 1 || stats.Tsyncs != 1 {
		t.Fatalf("Stats() = %+v (err %v), want 3 execs, 1 install, 1 tsync", stats, err)
	}
}

func TestStrictModeOneWayAndBlocksInstalls(t *testing.T) {
	s := newInheritance(t, baseConfig())
	mustSpawn(t, s, "strict")
	mustNNP(t, s, "strict")

	if err := s.SetMode("strict", 0, task.ModeStrict); !errors.Is(err, task.ErrInvalidTransition) {
		t.Fatalf("SetMode(strict) from disabled error = %v, want ErrInvalidTransition", err)
	}
	mustInstall(t, s, "strict", 0, makeSpec("base", 8))
	if err := s.SetMode("strict", 1, task.ModeFilter); !errors.Is(err, task.ErrInvalidTransition) {
		t.Fatalf("SetMode(filter) error = %v, want ErrInvalidTransition", err)
	}
	if err := s.SetMode("strict", 0, task.ModeStrict); !errors.Is(err, task.ErrStaleVersion) {
		t.Fatalf("stale SetMode error = %v, want ErrStaleVersion", err)
	}
	if err := s.SetMode("strict", 1, task.ModeStrict); err != nil {
		t.Fatalf("SetMode(filter -> strict): %v", err)
	}
	if mode, err := s.Mode("strict"); err != nil || mode != task.ModeStrict {
		t.Fatalf("Mode = (%d, %v), want ModeStrict", mode, err)
	}
	if v, err := s.Version("strict"); err != nil || v != 2 {
		t.Fatalf("Version = (%d, %v), want 2", v, err)
	}
	if err := s.Install("strict", 0, 2, makeSpec("blocked", 8)); !errors.Is(err, task.ErrStrictMode) {
		t.Fatalf("Install in strict mode error = %v, want ErrStrictMode", err)
	}
	if err := s.Tsync("strict", 2, makeSpec("blocked", 8)); !errors.Is(err, task.ErrStrictMode) {
		t.Fatalf("Tsync in strict mode error = %v, want ErrStrictMode", err)
	}
	if err := s.SetMode("strict", 2, task.ModeStrict); !errors.Is(err, task.ErrInvalidTransition) {
		t.Fatalf("repeated strict SetMode error = %v, want ErrInvalidTransition", err)
	}
	if err := s.SetMode("strict", 2, task.ModeDisabled); !errors.Is(err, task.ErrInvalidTransition) {
		t.Fatalf("rollback SetMode error = %v, want ErrInvalidTransition", err)
	}
	if mode, err := s.Mode("strict"); err != nil || mode != task.ModeStrict {
		t.Fatalf("Mode after rejected transitions = (%d, %v), want ModeStrict", mode, err)
	}
	if v, err := s.Version("strict"); err != nil || v != 2 {
		t.Fatalf("Version after rejected transitions = (%d, %v), want 2", v, err)
	}
	stats, err := s.Stats()
	if err != nil || stats.Installs != 1 || stats.Tsyncs != 0 {
		t.Fatalf("Stats() = %+v (err %v), want one install and no tsync", stats, err)
	}
}

func TestDecideNewestFilterWins(t *testing.T) {
	s := newInheritance(t, baseConfig())
	mustSpawn(t, s, "decide")
	if err := s.AddThread("decide"); err != nil {
		t.Fatalf("AddThread: %v", err)
	}
	mustNNP(t, s, "decide")
	mustInstall(t, s, "decide", 0, task.FilterSpec{
		Name:         "older",
		Default:      task.ActionErrno,
		DefaultErrno: 1,
		Instructions: 8,
		Rules: []task.Rule{
			{Syscall: "read", Action: task.ActionTrap},
			{Syscall: "execve", Action: task.ActionTrap},
		},
	})
	mustInstall(t, s, "decide", 0, makeSpec("newer", 8,
		task.Rule{Syscall: "read", Action: task.ActionAllow},
		task.Rule{Syscall: "write", Action: task.ActionErrno, Errno: 5},
	))

	if d, err := s.Decide("decide", 0, "read"); err != nil || d.Action != task.ActionAllow || d.Filter != "newer" {
		t.Fatalf("Decide(read) = (%+v, %v), want allow from newer", d, err)
	}
	if d, err := s.Decide("decide", 0, "write"); err != nil || d.Action != task.ActionErrno || d.Errno != 5 || d.Filter != "newer" {
		t.Fatalf("Decide(write) = (%+v, %v), want errno 5 from newer", d, err)
	}
	if d, err := s.Decide("decide", 0, "openat"); err != nil || d.Action != task.ActionErrno || d.Errno != 1 || d.Filter != "older" {
		t.Fatalf("Decide(openat) = (%+v, %v), want older default errno 1", d, err)
	}
	if d, err := s.Decide("decide", 0, "execve"); err != nil || d.Action != task.ActionTrap || d.Filter != "older" {
		t.Fatalf("Decide(execve) = (%+v, %v), want trap from older", d, err)
	}
	if d, err := s.Decide("decide", 1, "read"); err != nil || d.Action != task.ActionAllow || d.Filter != "" {
		t.Fatalf("Decide(thread 1, read) = (%+v, %v), want empty-stack allow", d, err)
	}
	stats, err := s.Stats()
	if err != nil || stats.Decisions != 5 || stats.Denied != 2 || stats.Trapped != 1 {
		t.Fatalf("Stats() = %+v (err %v), want 5 decisions, 2 denials, 1 trap", stats, err)
	}
	if _, err := s.Decide("decide", 0, ""); !errors.Is(err, task.ErrInvalidFilter) {
		t.Fatalf("Decide(empty syscall) error = %v, want ErrInvalidFilter", err)
	}
	if _, err := s.Decide("ghost", 0, "read"); !errors.Is(err, task.ErrUnknownProcess) {
		t.Fatalf("Decide(unknown process) error = %v, want ErrUnknownProcess", err)
	}
	if stats, err := s.Stats(); err != nil || stats.Decisions != 5 {
		t.Fatalf("Stats.Decisions after failed calls = %d (err %v), want 5", stats.Decisions, err)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	cfg := baseConfig()
	cfg.MaxProcesses = 8
	cfg.MaxThreads = 8
	cfg.MaxDepth = 8
	cfg.MaxInstructions = 128
	s := newInheritance(t, cfg)

	mustSpawn(t, s, "root")
	mustNNP(t, s, "root")
	mustInstall(t, s, "root", 0, makeSpec("base", 8,
		task.Rule{Syscall: "read", Action: task.ActionErrno, Errno: 13},
	))
	if err := s.AddThread("root"); err != nil {
		t.Fatalf("AddThread(root): %v", err)
	}
	mustTsync(t, s, "root", makeSpec("extra", 8,
		task.Rule{Syscall: "write", Action: task.ActionErrno, Errno: 1},
	))
	if err := s.MarkThreadStuck("root", 1, true); err != nil {
		t.Fatalf("MarkThreadStuck: %v", err)
	}
	if err := s.Fork("root", "child"); err != nil {
		t.Fatalf("Fork: %v", err)
	}
	if err := s.SetMode("child", 0, task.ModeStrict); err != nil {
		t.Fatalf("SetMode(child, strict): %v", err)
	}

	before, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(before.Processes) != 2 {
		t.Fatalf("Snapshot has %d processes, want 2", len(before.Processes))
	}

	mustInstall(t, s, "root", 0, makeSpec("after-snapshot", 8))
	if err := s.AddThread("root"); err != nil {
		t.Fatalf("AddThread after snapshot: %v", err)
	}
	if err := s.Exec("child"); err != nil {
		t.Fatalf("Exec(child): %v", err)
	}
	mustSpawn(t, s, "extra")
	if err := s.Restore(before); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	after, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot after restore: %v", err)
	}
	if !reflect.DeepEqual(after, before) {
		t.Fatalf("snapshot after restore differs from original:\nbefore=%+v\nafter=%+v", before, after)
	}
	procs, err := s.Processes()
	if err != nil || !reflect.DeepEqual(procs, []string{"child", "root"}) {
		t.Fatalf("Processes() = (%v, %v), want [child root]", procs, err)
	}
	rootThreads, err := s.ThreadStates("root")
	if err != nil || len(rootThreads) != 2 {
		t.Fatalf("ThreadStates(root) = (%+v, %v), want two threads", rootThreads, err)
	}
	if !rootThreads[1].Stuck || rootThreads[1].Depth != 2 || rootThreads[0].Depth != 2 {
		t.Fatalf("root threads = %+v, want depth 2 and thread 1 stuck", rootThreads)
	}
	childThreads, err := s.ThreadStates("child")
	if err != nil || len(childThreads) != 1 || childThreads[0].Depth != 2 {
		t.Fatalf("ThreadStates(child) = (%+v, %v), want one thread with two filters", childThreads, err)
	}
	if mode, err := s.Mode("child"); err != nil || mode != task.ModeStrict {
		t.Fatalf("Mode(child) = (%d, %v), want ModeStrict", mode, err)
	}
	if nnp, err := s.NoNewPrivs("child"); err != nil || !nnp {
		t.Fatalf("NoNewPrivs(child) = (%t, %v), want true", nnp, err)
	}
	if v, err := s.Version("child"); err != nil || v != 1 {
		t.Fatalf("Version(child) = (%d, %v), want 1", v, err)
	}
	if stats, err := s.Stats(); err != nil || !reflect.DeepEqual(stats, before.Stats) {
		t.Fatalf("Stats() = %+v (err %v), want %+v", stats, err, before.Stats)
	}

	mismatch := before
	mismatch.Config.MaxDepth++
	if err := s.Restore(mismatch); !errors.Is(err, task.ErrSnapshotMismatch) {
		t.Fatalf("Restore(mismatched config) error = %v, want ErrSnapshotMismatch", err)
	}
	if err := s.Restore(task.Snapshot{}); !errors.Is(err, task.ErrInvalidSnapshot) {
		t.Fatalf("Restore(zero snapshot) error = %v, want ErrInvalidSnapshot", err)
	}
	still, err := s.Snapshot()
	if err != nil || !reflect.DeepEqual(still, before) {
		t.Fatalf("state changed after rejected restores")
	}
}
