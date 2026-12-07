package task

import (
	"errors"
	"reflect"
	"testing"

	impl "gsb/batch66-go-safety-vuln-06"
)

const fencePrefix = "BASH_FUNC_"

func fenceConfig() impl.FenceConfig {
	return impl.FenceConfig{
		Prefix:        fencePrefix,
		AllowedNames:  []string{"grep"},
		MaxEntries:    16,
		MaxEntryBytes: 256,
		MaxBodyBytes:  128,
	}
}

func exportEntry(name, body string) impl.EnvEntry {
	return impl.EnvEntry{Name: fencePrefix + name + "%%", Value: "() {" + body + "}"}
}

func mustLoad(t *testing.T, f *impl.EnvFunctionExportFence, entries []impl.EnvEntry) {
	t.Helper()
	if err := f.LoadEnvBlock(entries); err != nil {
		t.Fatalf("LoadEnvBlock() error = %v, want nil", err)
	}
}

func TestNewFenceConfig(t *testing.T) {
	f := impl.NewEnvFunctionExportFence(fenceConfig())
	got := f.Config()
	if got.Prefix != fencePrefix || len(got.AllowedNames) != 1 || got.AllowedNames[0] != "grep" {
		t.Fatalf("Config() = %+v, want the construction rules", got)
	}
	mustLoad(t, f, []impl.EnvEntry{exportEntry("grep", " :; "), impl.EnvEntry{Name: "PATH", Value: "/bin"}})
	if _, err := f.Fence(); err != nil {
		t.Fatalf("Fence() error = %v, want nil", err)
	}
	if exports := f.Exports(); len(exports) != 1 || exports[0].Name != fencePrefix+"grep%%" {
		t.Fatalf("Exports() = %+v, want the single kept export", exports)
	}
}

func TestLoadEnvBlockHonorsLimits(t *testing.T) {
	counted := fenceConfig()
	counted.MaxEntries = 1
	f := impl.NewEnvFunctionExportFence(counted)
	if err := f.LoadEnvBlock([]impl.EnvEntry{{Name: "A", Value: "1"}, {Name: "B", Value: "2"}}); !errors.Is(err, impl.ErrEnvTooLarge) {
		t.Fatalf("entry budget error = %v, want ErrEnvTooLarge", err)
	}
	sized := fenceConfig()
	sized.MaxEntryBytes = 4
	f = impl.NewEnvFunctionExportFence(sized)
	if err := f.LoadEnvBlock([]impl.EnvEntry{{Name: "PATH", Value: "/usr/bin"}}); !errors.Is(err, impl.ErrEnvTooLarge) {
		t.Fatalf("entry byte budget error = %v, want ErrEnvTooLarge", err)
	}
	body := fenceConfig()
	body.MaxBodyBytes = 2
	f = impl.NewEnvFunctionExportFence(body)
	if err := f.LoadEnvBlock([]impl.EnvEntry{exportEntry("grep", " echo long-body ")}); !errors.Is(err, impl.ErrEnvTooLarge) {
		t.Fatalf("body budget error = %v, want ErrEnvTooLarge", err)
	}
}

func TestFenceKeepsWhitelistedExport(t *testing.T) {
	f := impl.NewEnvFunctionExportFence(fenceConfig())
	mustLoad(t, f, []impl.EnvEntry{exportEntry("grep", " :; ")})
	result, err := f.Fence()
	if err != nil {
		t.Fatalf("Fence() error = %v, want nil", err)
	}
	if len(result.Kept) != 1 || len(result.Stripped) != 0 || len(result.Duplicates) != 0 {
		t.Fatalf("FenceResult = %+v, want one kept export", result)
	}
	if !f.VisibleFunction("grep") {
		t.Fatal("VisibleFunction(grep) = false, want true")
	}
	if f.VisibleFunction("ls") {
		t.Fatal("VisibleFunction(ls) = true, want false")
	}
}

func TestFenceStripsUnlistedExport(t *testing.T) {
	f := impl.NewEnvFunctionExportFence(fenceConfig())
	mustLoad(t, f, []impl.EnvEntry{exportEntry("ls", " :; ")})
	result, err := f.Fence()
	if err != nil {
		t.Fatalf("Fence() error = %v, want nil", err)
	}
	if len(result.Kept) != 0 {
		t.Fatalf("Kept = %+v, want nothing", result.Kept)
	}
	if len(result.Stripped) != 1 || result.Stripped[0] != fencePrefix+"ls%%" {
		t.Fatalf("Stripped = %+v, want the unlisted export name", result.Stripped)
	}
	if f.VisibleFunction("ls") {
		t.Fatal("VisibleFunction(ls) = true after stripping")
	}
	if len(f.Exports()) != 0 {
		t.Fatalf("Exports() = %+v, want nothing", f.Exports())
	}
}

func TestFenceKeepsOrdinaryEntries(t *testing.T) {
	f := impl.NewEnvFunctionExportFence(fenceConfig())
	mustLoad(t, f, []impl.EnvEntry{
		{Name: "PATH", Value: "/bin"},
		{Name: fencePrefix + "x%%", Value: "plain-value"},
	})
	result, err := f.Fence()
	if err != nil {
		t.Fatalf("Fence() error = %v, want nil", err)
	}
	if len(result.Kept) != 2 {
		t.Fatalf("Kept = %+v, want both ordinary entries", result.Kept)
	}
	if len(result.Stripped) != 0 || len(result.Discarded) != 0 {
		t.Fatalf("FenceResult = %+v, want no stripping for ordinary entries", result)
	}
	if len(f.Exports()) != 0 {
		t.Fatalf("Exports() = %+v, want no function exports", f.Exports())
	}
}

func TestFenceIgnoresBodyContent(t *testing.T) {
	f := impl.NewEnvFunctionExportFence(fenceConfig())
	mustLoad(t, f, []impl.EnvEntry{
		exportEntry("grep", " echo $(id) > /tmp/out "),
		exportEntry("ls", " cat < /etc/hosts "),
	})
	result, err := f.Fence()
	if err != nil {
		t.Fatalf("Fence() error = %v, want nil", err)
	}
	if len(result.Kept) != 1 || len(result.Stripped) != 1 {
		t.Fatalf("FenceResult = %+v, want one kept and one stripped export", result)
	}
	if result.Kept[0].Name != fencePrefix+"grep%%" || result.Stripped[0] != fencePrefix+"ls%%" {
		t.Fatalf("FenceResult = %+v, want body content to leave the verdict unchanged", result)
	}
}

func TestFenceKeepsFirstDuplicate(t *testing.T) {
	f := impl.NewEnvFunctionExportFence(fenceConfig())
	first := exportEntry("grep", " first ")
	second := exportEntry("grep", " second ")
	mustLoad(t, f, []impl.EnvEntry{first, second})
	result, err := f.Fence()
	if err != nil {
		t.Fatalf("Fence() error = %v, want nil", err)
	}
	if len(result.Kept) != 1 || result.Kept[0].Value != first.Value {
		t.Fatalf("Kept = %+v, want the first export only", result.Kept)
	}
	if len(result.Duplicates) != 1 || result.Duplicates[0] != second.Name {
		t.Fatalf("Duplicates = %+v, want the second export name", result.Duplicates)
	}
	if exports := f.Exports(); len(exports) != 1 {
		t.Fatalf("Exports() = %+v, want one export", exports)
	}
}

func TestFenceIsIdempotent(t *testing.T) {
	f := impl.NewEnvFunctionExportFence(fenceConfig())
	mustLoad(t, f, []impl.EnvEntry{exportEntry("grep", " :; "), exportEntry("ls", " :; ")})
	first, err := f.Fence()
	if err != nil {
		t.Fatalf("first Fence() error = %v, want nil", err)
	}
	second, err := f.Fence()
	if err != nil {
		t.Fatalf("second Fence() error = %v, want nil", err)
	}
	if !reflect.DeepEqual(first, second) {
		t.Fatalf("second Fence() = %+v, want %+v", second, first)
	}
	if stats := f.Stats(); stats.Kept != 1 || stats.Stripped != 1 {
		t.Fatalf("Stats() = %+v, want counters counted once", stats)
	}
}

func TestVisibleFunctionBeforeAndAfterFence(t *testing.T) {
	f := impl.NewEnvFunctionExportFence(fenceConfig())
	mustLoad(t, f, []impl.EnvEntry{exportEntry("grep", " :; ")})
	if f.VisibleFunction("grep") {
		t.Fatal("VisibleFunction(grep) = true before fencing")
	}
	if _, err := f.Fence(); err != nil {
		t.Fatalf("Fence() error = %v, want nil", err)
	}
	if !f.VisibleFunction("grep") {
		t.Fatal("VisibleFunction(grep) = false after fencing")
	}
}

func TestExecuteScriptRequiresFence(t *testing.T) {
	f := impl.NewEnvFunctionExportFence(fenceConfig())
	mustLoad(t, f, []impl.EnvEntry{exportEntry("grep", " :; ")})
	if err := f.PrepareScript([]string{"step-one"}); err != nil {
		t.Fatalf("PrepareScript() error = %v, want nil", err)
	}
	if _, err := f.ExecuteScript(); !errors.Is(err, impl.ErrNotFenced) {
		t.Fatalf("ExecuteScript() error = %v, want ErrNotFenced", err)
	}
}

func TestExecuteScriptRunsOnce(t *testing.T) {
	f := impl.NewEnvFunctionExportFence(fenceConfig())
	mustLoad(t, f, []impl.EnvEntry{exportEntry("grep", " :; ")})
	if _, err := f.Fence(); err != nil {
		t.Fatalf("Fence() error = %v, want nil", err)
	}
	if err := f.PrepareScript([]string{"step-one"}); err != nil {
		t.Fatalf("PrepareScript() error = %v, want nil", err)
	}
	if _, err := f.ExecuteScript(); err != nil {
		t.Fatalf("first ExecuteScript() error = %v, want nil", err)
	}
	if _, err := f.ExecuteScript(); !errors.Is(err, impl.ErrAlreadyExecuted) {
		t.Fatalf("second ExecuteScript() error = %v, want ErrAlreadyExecuted", err)
	}
	if stats := f.Stats(); stats.Executions != 1 {
		t.Fatalf("Executions = %d, want 1", stats.Executions)
	}
}

func TestExecutionSeesOnlyKeptExports(t *testing.T) {
	f := impl.NewEnvFunctionExportFence(fenceConfig())
	mustLoad(t, f, []impl.EnvEntry{
		exportEntry("grep", " :; "),
		exportEntry("ls", " :; "),
		{Name: "PATH", Value: "/bin"},
	})
	if _, err := f.Fence(); err != nil {
		t.Fatalf("Fence() error = %v, want nil", err)
	}
	steps := []string{"step-one", "step-two"}
	if err := f.PrepareScript(steps); err != nil {
		t.Fatalf("PrepareScript() error = %v, want nil", err)
	}
	result, err := f.ExecuteScript()
	if err != nil {
		t.Fatalf("ExecuteScript() error = %v, want nil", err)
	}
	if len(result.Visible) != 1 || result.Visible[0] != "grep" {
		t.Fatalf("Visible = %+v, want only grep", result.Visible)
	}
	if !reflect.DeepEqual(result.Steps, steps) {
		t.Fatalf("Steps = %+v, want %+v", result.Steps, steps)
	}
}

func TestStatsAfterFence(t *testing.T) {
	f := impl.NewEnvFunctionExportFence(fenceConfig())
	mustLoad(t, f, []impl.EnvEntry{
		exportEntry("grep", " :; "),
		exportEntry("ls", " :; "),
		{Name: "PATH", Value: "/bin"},
	})
	if _, err := f.Fence(); err != nil {
		t.Fatalf("Fence() error = %v, want nil", err)
	}
	stats := f.Stats()
	if stats.Entries != 3 || stats.Kept != 2 || stats.Stripped != 1 || stats.Duplicates != 0 || stats.Executions != 0 {
		t.Fatalf("Stats() = %+v, want entries 3, kept 2, stripped 1", stats)
	}
}

func TestSnapshotRestorePreservesFence(t *testing.T) {
	cfg := fenceConfig()
	f := impl.NewEnvFunctionExportFence(cfg)
	mustLoad(t, f, []impl.EnvEntry{exportEntry("grep", " :; "), exportEntry("ls", " :; ")})
	if _, err := f.Fence(); err != nil {
		t.Fatalf("Fence() error = %v, want nil", err)
	}
	data, err := f.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot() error = %v, want nil", err)
	}
	restored := impl.NewEnvFunctionExportFence(cfg)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore() error = %v, want nil", err)
	}
	if !reflect.DeepEqual(restored.Exports(), f.Exports()) {
		t.Fatalf("restored Exports() = %+v, want %+v", restored.Exports(), f.Exports())
	}
	if !restored.VisibleFunction("grep") || restored.VisibleFunction("ls") {
		t.Fatalf("restored visibility = grep:%v ls:%v, want true/false", restored.VisibleFunction("grep"), restored.VisibleFunction("ls"))
	}
	if err := restored.PrepareScript([]string{"step-one"}); err != nil {
		t.Fatalf("PrepareScript() after restore error = %v, want nil", err)
	}
	if _, err := restored.ExecuteScript(); err != nil {
		t.Fatalf("ExecuteScript() after restore error = %v, want nil", err)
	}
}

func TestRestoreRejectsMalformed(t *testing.T) {
	f := impl.NewEnvFunctionExportFence(fenceConfig())
	mustLoad(t, f, []impl.EnvEntry{exportEntry("grep", " :; ")})
	if _, err := f.Fence(); err != nil {
		t.Fatalf("Fence() error = %v, want nil", err)
	}
	before := f.Exports()
	if err := f.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(nil) error = %v, want ErrBadSnapshot", err)
	}
	if err := f.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(garbage) error = %v, want ErrBadSnapshot", err)
	}
	if !reflect.DeepEqual(f.Exports(), before) {
		t.Fatalf("Exports() after a bad restore = %+v, want %+v", f.Exports(), before)
	}
}
