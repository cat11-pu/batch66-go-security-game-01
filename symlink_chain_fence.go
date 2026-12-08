package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"strings"
	"sync"
)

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
	mu       sync.RWMutex
	cfg      FenceConfig
	roots    []string
	links    map[string]string
	resolved int
	rejected int
}

// NewSymlinkChainFence builds an empty fence with the given budgets.
func NewSymlinkChainFence(cfg FenceConfig) *SymlinkChainFence {
	return &SymlinkChainFence{
		cfg:   cfg,
		links: make(map[string]string),
	}
}

// Config returns the budgets the fence was built with.
func (f *SymlinkChainFence) Config() FenceConfig {
	f.mu.RLock()
	defer f.mu.RUnlock()
	return f.cfg
}

// RegisterRoot adds one root a resolved path must stay under.
func (f *SymlinkChainFence) RegisterRoot(root string) error {
	root, err := normalizeRoot(root)
	if err != nil {
		return err
	}

	f.mu.Lock()
	defer f.mu.Unlock()
	for _, existing := range f.roots {
		if existing == root {
			return nil
		}
	}
	f.roots = append(f.roots, root)
	return nil
}

// Roots returns the registered roots.
func (f *SymlinkChainFence) Roots() []string {
	f.mu.RLock()
	defer f.mu.RUnlock()
	return append([]string(nil), f.roots...)
}

// AddLink registers one link path and its stored target.
func (f *SymlinkChainFence) AddLink(linkPath, target string) error {
	linkPath, err := normalizeLinkPath(linkPath)
	if err != nil {
		return err
	}
	if target == "" {
		return ErrInvalidPath
	}
	if f.cfg.MaxTargetBytes > 0 && len(target) > f.cfg.MaxTargetBytes {
		return ErrTargetTooLong
	}

	f.mu.Lock()
	defer f.mu.Unlock()
	if f.links == nil {
		f.links = make(map[string]string)
	}
	if _, exists := f.links[linkPath]; exists {
		return ErrLinkExists
	}
	f.links[linkPath] = target
	return nil
}

// RemoveLink removes one registered link.
func (f *SymlinkChainFence) RemoveLink(linkPath string) error {
	linkPath, err := normalizeLinkPath(linkPath)
	if err != nil {
		return err
	}

	f.mu.Lock()
	defer f.mu.Unlock()
	if _, exists := f.links[linkPath]; !exists {
		return ErrInvalidPath
	}
	delete(f.links, linkPath)
	return nil
}

// Resolve expands every link on the path and returns the final target.
func (f *SymlinkChainFence) Resolve(path string) (ResolveResult, error) {
	if path == "" || !isAbsolute(path) {
		return f.finish(ResolveResult{}, ErrInvalidPath)
	}

	state := f.stateSnapshot()
	if len(state.allRoots) == 0 {
		return f.finish(ResolveResult{}, ErrOutsideRoot)
	}
	state.allowed = append([]string(nil), state.allRoots...)

	return f.resolveAndRecord(state, path)
}

// ResolveWithin resolves one path against a single named root.
func (f *SymlinkChainFence) ResolveWithin(root, path string) (ResolveResult, error) {
	root, err := normalizeRoot(root)
	if err != nil || path == "" {
		return f.finish(ResolveResult{}, ErrInvalidPath)
	}

	state := f.stateSnapshot()
	rootCanon := cleanAbsolute(root)
	registered := false
	for _, existing := range state.allRoots {
		if existing == rootCanon {
			registered = true
			break
		}
	}
	if !registered {
		return f.finish(ResolveResult{}, ErrOutsideRoot)
	}
	state.allowed = []string{rootCanon}

	relative := !isAbsolute(path)
	input := path
	if relative {
		if root == "/" {
			input = "/" + path
		} else {
			input = root + "/" + path
		}
	}
	result, err := state.resolve(input)
	if err != nil {
		return f.finish(ResolveResult{}, err)
	}
	if relative {
		result.Depth = segmentCount(result.Path) - segmentCount(rootCanon) + 1
	}
	return f.finish(result, nil)
}

// Stats reports roots, links and resolution counters.
func (f *SymlinkChainFence) Stats() FenceStats {
	f.mu.RLock()
	defer f.mu.RUnlock()
	return FenceStats{
		Roots:    len(f.roots),
		Links:    len(f.links),
		Resolved: f.resolved,
		Rejected: f.rejected,
	}
}

const fenceSnapshotVersion = 1

type fenceSnapshot struct {
	Version int            `json:"version"`
	Roots   []string       `json:"roots"`
	Links   []SymlinkEntry `json:"links"`
}

// Snapshot exports the root set and the link table.
func (f *SymlinkChainFence) Snapshot() ([]byte, error) {
	f.mu.RLock()
	roots := make([]string, len(f.roots))
	copy(roots, f.roots)
	entries := make([]SymlinkEntry, 0, len(f.links))
	for path, target := range f.links {
		entries = append(entries, SymlinkEntry{Path: path, Target: target})
	}
	f.mu.RUnlock()

	sort.Slice(entries, func(i, j int) bool {
		return entries[i].Path < entries[j].Path
	})
	return json.Marshal(fenceSnapshot{
		Version: fenceSnapshotVersion,
		Roots:   roots,
		Links:   entries,
	})
}

// Restore replaces the root set and link table from a snapshot.
func (f *SymlinkChainFence) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var snap fenceSnapshot
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&snap); err != nil {
		return ErrBadSnapshot
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return ErrBadSnapshot
	}
	if snap.Version != fenceSnapshotVersion || snap.Roots == nil || snap.Links == nil {
		return ErrBadSnapshot
	}

	roots := make([]string, 0, len(snap.Roots))
	seenRoots := make(map[string]struct{}, len(snap.Roots))
	for _, root := range snap.Roots {
		normalized, err := normalizeRoot(root)
		if err != nil || normalized != root {
			return ErrBadSnapshot
		}
		if _, exists := seenRoots[root]; exists {
			return ErrBadSnapshot
		}
		seenRoots[root] = struct{}{}
		roots = append(roots, root)
	}

	links := make(map[string]string, len(snap.Links))
	for _, entry := range snap.Links {
		normalized, err := normalizeLinkPath(entry.Path)
		if err != nil || normalized != entry.Path || entry.Target == "" {
			return ErrBadSnapshot
		}
		if _, exists := links[entry.Path]; exists {
			return ErrBadSnapshot
		}
		links[entry.Path] = entry.Target
	}

	f.mu.Lock()
	f.roots = roots
	f.links = links
	f.mu.Unlock()
	return nil
}

type resolverState struct {
	cfg      FenceConfig
	allowed  []string
	allRoots []string
	links    map[string]string

	expanded   map[string]struct{}
	expansions int
}

func (f *SymlinkChainFence) stateSnapshot() *resolverState {
	f.mu.RLock()
	defer f.mu.RUnlock()

	links := make(map[string]string, len(f.links))
	for path, target := range f.links {
		links[path] = target
	}
	allRoots := make([]string, 0, len(f.roots))
	for _, root := range f.roots {
		allRoots = append(allRoots, cleanAbsolute(root))
	}
	return &resolverState{
		cfg:      f.cfg,
		allRoots: allRoots,
		links:    links,
		expanded: make(map[string]struct{}),
	}
}

func (f *SymlinkChainFence) resolveAndRecord(state *resolverState, path string) (ResolveResult, error) {
	result, err := state.resolve(path)
	if err != nil {
		return f.finish(ResolveResult{}, err)
	}
	return f.finish(result, nil)
}

func (f *SymlinkChainFence) finish(result ResolveResult, err error) (ResolveResult, error) {
	f.mu.Lock()
	if err == nil {
		f.resolved++
	} else {
		f.rejected++
	}
	f.mu.Unlock()
	if err != nil {
		return ResolveResult{}, err
	}
	return result, nil
}

func (s *resolverState) resolve(path string) (ResolveResult, error) {
	current := make([]string, 0)
	pending := strings.Split(path, "/")
	guarded := false

	for len(pending) > 0 {
		segment := pending[0]
		pending = pending[1:]

		switch segment {
		case "", ".":
			continue
		case "..":
			if len(current) > 0 {
				current = current[:len(current)-1]
			}
			var err error
			guarded, err = s.observe(current, guarded)
			if err != nil {
				return ResolveResult{}, err
			}
			continue
		}

		current = append(current, segment)
		if s.cfg.MaxSegments > 0 && len(current) > s.cfg.MaxSegments {
			return ResolveResult{}, ErrPathTooDeep
		}
		var err error
		guarded, err = s.observe(current, guarded)
		if err != nil {
			return ResolveResult{}, err
		}

		candidate := joinAbsolute(current)
		if !guarded || s.isRootPath(candidate) {
			continue
		}
		target, isLink := s.links[candidate]
		if !isLink {
			continue
		}

		if _, seen := s.expanded[candidate]; seen {
			return ResolveResult{}, ErrCycle
		}
		s.expanded[candidate] = struct{}{}
		s.expansions++
		if s.cfg.MaxExpansions > 0 && s.expansions > s.cfg.MaxExpansions {
			return ResolveResult{}, ErrExpansionBudget
		}

		remaining := pending
		if isAbsolute(target) {
			current = nil
			guarded = s.withinAny(joinAbsolute(current))
		} else {
			current = append([]string(nil), current[:len(current)-1]...)
			guarded = true
		}

		targetParts := strings.Split(target, "/")
		next := make([]string, 0, len(targetParts)+len(remaining))
		next = append(next, targetParts...)
		next = append(next, remaining...)
		pending = next
	}

	final := joinAbsolute(current)
	if !s.withinAny(final) {
		return ResolveResult{}, ErrOutsideRoot
	}
	return ResolveResult{
		Path:       final,
		Expansions: s.expansions,
		Depth:      len(current),
	}, nil
}

func (s *resolverState) observe(current []string, guarded bool) (bool, error) {
	path := joinAbsolute(current)
	if !guarded {
		if s.withinAny(path) {
			return true, nil
		}
		return false, nil
	}
	if !s.withinAny(path) {
		return true, ErrOutsideRoot
	}
	return true, nil
}

func (s *resolverState) withinAny(path string) bool {
	for _, root := range s.allowed {
		if withinRoot(path, root) {
			return true
		}
	}
	return false
}

func (s *resolverState) isRootPath(path string) bool {
	for _, root := range s.allRoots {
		if path == root {
			return true
		}
	}
	return false
}

func normalizeRoot(root string) (string, error) {
	if root == "" || !isAbsolute(root) {
		return "", ErrInvalidPath
	}
	for len(root) > 1 && strings.HasSuffix(root, "/") {
		root = root[:len(root)-1]
	}
	return root, nil
}

func normalizeLinkPath(path string) (string, error) {
	path, err := normalizeRoot(path)
	if err != nil {
		return "", err
	}
	return cleanAbsolute(path), nil
}

func isAbsolute(path string) bool {
	return strings.HasPrefix(path, "/")
}

func cleanAbsolute(path string) string {
	parts := make([]string, 0)
	for _, segment := range strings.Split(path, "/") {
		switch segment {
		case "", ".":
			continue
		case "..":
			if len(parts) > 0 {
				parts = parts[:len(parts)-1]
			}
		default:
			parts = append(parts, segment)
		}
	}
	return joinAbsolute(parts)
}

func joinAbsolute(parts []string) string {
	if len(parts) == 0 {
		return "/"
	}
	return "/" + strings.Join(parts, "/")
}

func segmentCount(path string) int {
	path = strings.TrimPrefix(path, "/")
	if path == "" {
		return 0
	}
	return strings.Count(path, "/") + 1
}

func withinRoot(path, root string) bool {
	if root == "/" {
		return isAbsolute(path)
	}
	return path == root || strings.HasPrefix(path, root+"/")
}
