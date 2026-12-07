package task

import "errors"

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering links and while resolving a path against
// the registered roots.
var (
	ErrInvalidPath     = errors.New("invalid path")
	ErrLinkExists      = errors.New("link already registered")
	ErrOutsideRoot     = errors.New("resolved path escapes the registered root")
	ErrCycle           = errors.New("link cycle detected")
	ErrExpansionBudget = errors.New("link expansion budget exhausted")
	ErrPathTooDeep     = errors.New("path has too many segments")
	ErrTargetTooLong   = errors.New("link target too long")
	ErrBadSnapshot     = errors.New("malformed fence snapshot")
)

// SymlinkEntry is one registered link and its stored target.
type SymlinkEntry struct {
	Path   string
	Target string
}

// FenceConfig carries the expansion and path budgets. Non-positive values
// mean no bound.
type FenceConfig struct {
	MaxExpansions  int
	MaxSegments    int
	MaxTargetBytes int
}

// ResolveResult is the final target of one resolution.
type ResolveResult struct {
	Path       string
	Expansions int
	Depth      int
}

// FenceStats reports roots, links and resolution counters.
type FenceStats struct {
	Roots    int
	Links    int
	Resolved int
	Rejected int
}

// SymlinkChainFence owns the registered roots and links and resolves paths
// segment by segment.
type SymlinkChainFence struct {
	cfg FenceConfig
}

// NewSymlinkChainFence builds an empty fence with the given budgets.
func NewSymlinkChainFence(cfg FenceConfig) *SymlinkChainFence {
	return &SymlinkChainFence{cfg: cfg}
}

// Config returns the budgets the fence was built with.
func (f *SymlinkChainFence) Config() FenceConfig {
	return f.cfg
}

// RegisterRoot adds one root a resolved path must stay under.
func (f *SymlinkChainFence) RegisterRoot(root string) error {
	return errNotImplemented
}

// Roots returns the registered roots.
func (f *SymlinkChainFence) Roots() []string {
	return nil
}

// AddLink registers one link path and its stored target.
func (f *SymlinkChainFence) AddLink(linkPath, target string) error {
	return errNotImplemented
}

// RemoveLink removes one registered link.
func (f *SymlinkChainFence) RemoveLink(linkPath string) error {
	return errNotImplemented
}

// Resolve expands every link on the path and returns the final target.
func (f *SymlinkChainFence) Resolve(path string) (ResolveResult, error) {
	return ResolveResult{}, errNotImplemented
}

// ResolveWithin resolves one path against a single named root.
func (f *SymlinkChainFence) ResolveWithin(root, path string) (ResolveResult, error) {
	return ResolveResult{}, errNotImplemented
}

// Stats reports roots, links and resolution counters.
func (f *SymlinkChainFence) Stats() FenceStats {
	return FenceStats{}
}

// Snapshot exports the root set and the link table.
func (f *SymlinkChainFence) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the root set and link table from a snapshot.
func (f *SymlinkChainFence) Restore(data []byte) error {
	return errNotImplemented
}
