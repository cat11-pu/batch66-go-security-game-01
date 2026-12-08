package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"sync"
	"unicode"
)

// Errors reported while loading an environment block and while fencing it
// before a startup script runs.
var (
	ErrEnvTooLarge     = errors.New("environment block exceeds budget")
	ErrNotFenced       = errors.New("environment block not fenced")
	ErrInvalidScript   = errors.New("invalid startup script")
	ErrAlreadyExecuted = errors.New("startup script already executed")
	ErrBadSnapshot     = errors.New("malformed fence snapshot")
)

const (
	functionValuePrefix = "() {"
	exportNameSuffix    = "%%"
	snapshotMagic       = "gsb/batch66-go-safety-vuln-06/env-function-export-fence/v1"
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

	mu         sync.Mutex
	entries    []EnvEntry
	fenced     bool
	result     FenceResult
	exports    []EnvEntry
	visible    []string
	script     []string
	prepared   bool
	executed   bool
	executions int
}

// NewEnvFunctionExportFence builds an empty fence with the given rules.
func NewEnvFunctionExportFence(cfg FenceConfig) *EnvFunctionExportFence {
	cfg = cloneConfig(cfg)
	return &EnvFunctionExportFence{cfg: cfg}
}

// Config returns the rules the fence was built with.
func (f *EnvFunctionExportFence) Config() FenceConfig {
	f.mu.Lock()
	defer f.mu.Unlock()
	return cloneConfig(f.cfg)
}

// LoadEnvBlock records the raw environment block after checking its budgets.
func (f *EnvFunctionExportFence) LoadEnvBlock(entries []EnvEntry) error {
	if err := validateEntryBudget(f.cfg, entries); err != nil {
		return err
	}

	loaded := cloneEnvEntries(entries)
	f.mu.Lock()
	defer f.mu.Unlock()

	// A newly loaded block always needs a fresh fence. The script lifecycle is
	// independent, so an execution that already happened is not rolled back.
	f.entries = loaded
	f.fenced = false
	f.result = FenceResult{}
	f.exports = nil
	f.visible = nil
	return nil
}

// Fence decides which function exports survive and blanks every other one.
func (f *EnvFunctionExportFence) Fence() (FenceResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if f.fenced {
		return cloneFenceResult(f.result), nil
	}

	allowed := make(map[string]struct{}, len(f.cfg.AllowedNames))
	for _, name := range f.cfg.AllowedNames {
		allowed[name] = struct{}{}
	}

	seenFunctions := make(map[string]struct{})
	result := FenceResult{}
	var exports []EnvEntry
	var visible []string

	for _, entry := range f.entries {
		if invalidEnvName(entry.Name) {
			result.Discarded = append(result.Discarded, entry.Name)
			continue
		}

		functionName, isExport := functionExportName(entry.Name, entry.Value, f.cfg.Prefix)
		if !isExport {
			result.Kept = append(result.Kept, entry)
			continue
		}
		if _, duplicate := seenFunctions[functionName]; duplicate {
			result.Duplicates = append(result.Duplicates, entry.Name)
			continue
		}
		seenFunctions[functionName] = struct{}{}

		if _, ok := allowed[functionName]; !ok {
			result.Stripped = append(result.Stripped, entry.Name)
			continue
		}

		result.Kept = append(result.Kept, entry)
		exports = append(exports, entry)
		visible = append(visible, functionName)
	}

	f.fenced = true
	f.result = result
	f.exports = exports
	f.visible = visible
	return cloneFenceResult(result), nil
}

// Exports returns the kept function export entries in input order.
func (f *EnvFunctionExportFence) Exports() []EnvEntry {
	f.mu.Lock()
	defer f.mu.Unlock()
	return cloneEnvEntries(f.exports)
}

// VisibleFunction reports whether one function name survives the fence.
func (f *EnvFunctionExportFence) VisibleFunction(name string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, visible := range f.visible {
		if visible == name {
			return true
		}
	}
	return false
}

// PrepareScript records the ordered steps of the startup script.
func (f *EnvFunctionExportFence) PrepareScript(steps []string) error {
	script := cloneStrings(steps)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.script = script
	f.prepared = true
	return nil
}

// ExecuteScript runs the prepared script exactly once and reports what it saw.
func (f *EnvFunctionExportFence) ExecuteScript() (ExecutionResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if f.executed {
		return ExecutionResult{}, ErrAlreadyExecuted
	}
	if !f.fenced {
		return ExecutionResult{}, ErrNotFenced
	}
	if !f.prepared {
		return ExecutionResult{}, ErrInvalidScript
	}

	f.executed = true
	f.executions++
	return ExecutionResult{
		Visible: cloneStrings(f.visible),
		Steps:   cloneStrings(f.script),
	}, nil
}

// Stats reports the counters of the loaded environment block.
func (f *EnvFunctionExportFence) Stats() FenceStats {
	f.mu.Lock()
	defer f.mu.Unlock()
	return FenceStats{
		Entries:    len(f.entries),
		Kept:       len(f.result.Kept),
		Stripped:   len(f.result.Stripped),
		Duplicates: len(f.result.Duplicates),
		Executions: f.executions,
	}
}

type fenceSnapshot struct {
	Magic      string     `json:"magic"`
	Entries    []EnvEntry `json:"entries"`
	Fenced     bool       `json:"fenced"`
	Kept       []EnvEntry `json:"kept"`
	Stripped   []string   `json:"stripped"`
	Duplicates []string   `json:"duplicates"`
	Discarded  []string   `json:"discarded"`
	Exports    []EnvEntry `json:"exports"`
	Visible    []string   `json:"visible"`
	Script     []string   `json:"script"`
	Prepared   bool       `json:"prepared"`
	Executed   bool       `json:"executed"`
	Executions int        `json:"executions"`
}

// Snapshot exports the loaded block, the fence result and the script state.
func (f *EnvFunctionExportFence) Snapshot() ([]byte, error) {
	f.mu.Lock()
	state := fenceSnapshot{
		Magic:      snapshotMagic,
		Entries:    cloneEnvEntries(f.entries),
		Fenced:     f.fenced,
		Kept:       cloneEnvEntries(f.result.Kept),
		Stripped:   cloneStrings(f.result.Stripped),
		Duplicates: cloneStrings(f.result.Duplicates),
		Discarded:  cloneStrings(f.result.Discarded),
		Exports:    cloneEnvEntries(f.exports),
		Visible:    cloneStrings(f.visible),
		Script:     cloneStrings(f.script),
		Prepared:   f.prepared,
		Executed:   f.executed,
		Executions: f.executions,
	}
	f.mu.Unlock()
	return json.Marshal(state)
}

// Restore replaces the fence state from a snapshot.
func (f *EnvFunctionExportFence) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var state fenceSnapshot
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&state); err != nil {
		return ErrBadSnapshot
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return ErrBadSnapshot
	}
	if state.Magic != snapshotMagic || !validSnapshotState(state) {
		return ErrBadSnapshot
	}

	f.mu.Lock()
	defer f.mu.Unlock()
	f.entries = cloneEnvEntries(state.Entries)
	f.fenced = state.Fenced
	f.result = FenceResult{
		Kept:       cloneEnvEntries(state.Kept),
		Stripped:   cloneStrings(state.Stripped),
		Duplicates: cloneStrings(state.Duplicates),
		Discarded:  cloneStrings(state.Discarded),
	}
	f.exports = cloneEnvEntries(state.Exports)
	f.visible = cloneStrings(state.Visible)
	f.script = cloneStrings(state.Script)
	f.prepared = state.Prepared
	f.executed = state.Executed
	f.executions = state.Executions
	return nil
}

func validSnapshotState(state fenceSnapshot) bool {
	if state.Executions < 0 || state.Executions > 1 {
		return false
	}
	if state.Executed {
		if state.Executions != 1 || !state.Prepared {
			return false
		}
	} else if state.Executions != 0 {
		return false
	}
	if !state.Fenced {
		if len(state.Kept) != 0 || len(state.Stripped) != 0 ||
			len(state.Duplicates) != 0 || len(state.Discarded) != 0 ||
			len(state.Exports) != 0 || len(state.Visible) != 0 {
			return false
		}
	}
	if len(state.Exports) != len(state.Visible) {
		return false
	}
	return true
}

func validateEntryBudget(cfg FenceConfig, entries []EnvEntry) error {
	if cfg.MaxEntries > 0 && len(entries) > cfg.MaxEntries {
		return ErrEnvTooLarge
	}

	for _, entry := range entries {
		if cfg.MaxEntryBytes > 0 && exceedsByteLimit(len(entry.Name), len(entry.Value), cfg.MaxEntryBytes) {
			return ErrEnvTooLarge
		}
		if cfg.MaxBodyBytes > 0 && isFunctionExportCandidate(entry.Name, entry.Value, cfg.Prefix) &&
			functionBodyBytes(entry.Value) > cfg.MaxBodyBytes {
			return ErrEnvTooLarge
		}
	}
	return nil
}

func exceedsByteLimit(first, second, limit int) bool {
	if first > limit || second > limit {
		return true
	}
	return second > limit-first
}

func invalidEnvName(name string) bool {
	if name == "" || strings.ContainsRune(name, '=') {
		return true
	}
	return strings.IndexFunc(name, unicode.IsSpace) >= 0
}

func isFunctionExportCandidate(name, value, prefix string) bool {
	if !strings.HasPrefix(name, prefix) || !strings.HasSuffix(name, exportNameSuffix) {
		return false
	}
	return strings.HasPrefix(value, functionValuePrefix)
}

func functionBodyBytes(value string) int {
	body := value[len(functionValuePrefix):]
	if strings.HasSuffix(body, "}") {
		body = body[:len(body)-1]
	}
	return len(body)
}

func functionExportName(name, value, prefix string) (string, bool) {
	if !isFunctionExportCandidate(name, value, prefix) {
		return "", false
	}
	start := len(prefix)
	end := len(name) - len(exportNameSuffix)
	if end <= start {
		return "", true
	}
	return name[start:end], true
}

func cloneConfig(cfg FenceConfig) FenceConfig {
	cfg.AllowedNames = cloneStrings(cfg.AllowedNames)
	return cfg
}

func cloneEnvEntries(entries []EnvEntry) []EnvEntry {
	if entries == nil {
		return nil
	}
	cloned := make([]EnvEntry, len(entries))
	copy(cloned, entries)
	return cloned
}

func cloneFenceResult(result FenceResult) FenceResult {
	return FenceResult{
		Kept:       cloneEnvEntries(result.Kept),
		Stripped:   cloneStrings(result.Stripped),
		Duplicates: cloneStrings(result.Duplicates),
		Discarded:  cloneStrings(result.Discarded),
	}
}

func cloneStrings(values []string) []string {
	if values == nil {
		return nil
	}
	cloned := make([]string, len(values))
	copy(cloned, values)
	return cloned
}
