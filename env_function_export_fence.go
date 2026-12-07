package task

import "errors"

var errNotImplemented = errors.New("not implemented")

// Errors reported while loading an environment block and while fencing it
// before a startup script runs.
var (
	ErrEnvTooLarge     = errors.New("environment block exceeds budget")
	ErrNotFenced       = errors.New("environment block not fenced")
	ErrInvalidScript   = errors.New("invalid startup script")
	ErrAlreadyExecuted = errors.New("startup script already executed")
	ErrBadSnapshot     = errors.New("malformed fence snapshot")
)

// EnvEntry is one name and value pair of an environment block.
type EnvEntry struct {
	Name  string
	Value string
}

// FenceConfig carries the export prefix, the allowed function names and the
// environment budgets. Non-positive budgets mean no bound.
type FenceConfig struct {
	Prefix        string
	AllowedNames  []string
	MaxEntries    int
	MaxEntryBytes int
	MaxBodyBytes  int
}

// FenceResult reports what the fence kept, stripped, deduplicated and
// discarded.
type FenceResult struct {
	Kept       []EnvEntry
	Stripped   []string
	Duplicates []string
	Discarded  []string
}

// ExecutionResult reports what one startup script execution could see.
type ExecutionResult struct {
	Visible []string
	Steps   []string
}

// FenceStats reports the counters of the last loaded environment block.
type FenceStats struct {
	Entries    int
	Kept       int
	Stripped   int
	Duplicates int
	Executions int
}

// EnvFunctionExportFence loads one environment block, fences function exports
// and only then allows a startup script to run.
type EnvFunctionExportFence struct {
	cfg FenceConfig
}

// NewEnvFunctionExportFence builds an empty fence with the given rules.
func NewEnvFunctionExportFence(cfg FenceConfig) *EnvFunctionExportFence {
	return &EnvFunctionExportFence{cfg: cfg}
}

// Config returns the rules the fence was built with.
func (f *EnvFunctionExportFence) Config() FenceConfig {
	return f.cfg
}

// LoadEnvBlock records the raw environment block after checking its budgets.
func (f *EnvFunctionExportFence) LoadEnvBlock(entries []EnvEntry) error {
	return errNotImplemented
}

// Fence decides which function exports survive and blanks every other one.
func (f *EnvFunctionExportFence) Fence() (FenceResult, error) {
	return FenceResult{}, errNotImplemented
}

// Exports returns the kept function export entries in input order.
func (f *EnvFunctionExportFence) Exports() []EnvEntry {
	return nil
}

// VisibleFunction reports whether one function name survives the fence.
func (f *EnvFunctionExportFence) VisibleFunction(name string) bool {
	return false
}

// PrepareScript records the ordered steps of the startup script.
func (f *EnvFunctionExportFence) PrepareScript(steps []string) error {
	return errNotImplemented
}

// ExecuteScript runs the prepared script exactly once and reports what it saw.
func (f *EnvFunctionExportFence) ExecuteScript() (ExecutionResult, error) {
	return ExecutionResult{}, errNotImplemented
}

// Stats reports the counters of the loaded environment block.
func (f *EnvFunctionExportFence) Stats() FenceStats {
	return FenceStats{}
}

// Snapshot exports the loaded block, the fence result and the script state.
func (f *EnvFunctionExportFence) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the fence state from a snapshot.
func (f *EnvFunctionExportFence) Restore(data []byte) error {
	return errNotImplemented
}
