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

// Errors reported while attaching, detaching and resolving mount stacks.
var (
	ErrInvalidRequest = errors.New("invalid mount request")
	ErrMountNotFound  = errors.New("mount not found")
	ErrMountBusy      = errors.New("mount busy")
	ErrStackDepth     = errors.New("mount stack depth exhausted")
	ErrChildBudget    = errors.New("child mount budget exhausted")
	ErrBadSnapshot    = errors.New("malformed mount snapshot")
)

// MountFlags carries the flags recorded on one mount layer.
type MountFlags struct {
	ReadOnly bool `json:"read_only"`
	NoExec   bool `json:"no_exec"`
	NoSetID  bool `json:"no_set_id"`
}

// MountConfig bounds one path's layer stack and the child mounts of one layer.
// A non-positive layer bound falls back to one layer and a negative child
// bound falls back to zero children.
type MountConfig struct {
	MaxLayersPerPath int `json:"max_layers_per_path"`
	MaxChildMounts   int `json:"max_child_mounts"`
}

// MountSpec is the registration payload of one new mount layer.
type MountSpec struct {
	MountID string     `json:"mount_id"`
	Flags   MountFlags `json:"flags"`
}

// Layer describes one layer of a per-path mount stack.
type Layer struct {
	MountID       string     `json:"mount_id"`
	Path          string     `json:"path"`
	ParentMountID string     `json:"parent_mount_id"`
	Depth         int        `json:"depth"`
	Visible       bool       `json:"visible"`
	Flags         MountFlags `json:"flags"`
}

// ResolveResult is the visible mount that owns a resolved path.
type ResolveResult struct {
	MountID   string     `json:"mount_id"`
	MountPath string     `json:"mount_path"`
	Depth     int        `json:"depth"`
	Flags     MountFlags `json:"flags"`
}

// MountStats reports the occupancy of all mount stacks.
type MountStats struct {
	Paths    int `json:"paths"`
	Layers   int `json:"layers"`
	Visible  int `json:"visible"`
	Hidden   int `json:"hidden"`
	Children int `json:"children"`
}

// MountStackVisibility owns the per-path mount stacks, their visibility and
// the child mounts of each layer.
type MountStackVisibility struct {
	cfg MountConfig

	mu      sync.Mutex
	nextKey uint64
	order   []uint64
	layers  map[uint64]*mountLayer
	stacks  map[string][]uint64
}

type mountLayer struct {
	key       uint64
	mountID   string
	path      string
	parentKey uint64
	depth     int
	flags     MountFlags
	active    bool
	children  []uint64
}

// NewMountStackVisibility builds an empty arbiter with the given bounds.
func NewMountStackVisibility(cfg MountConfig) *MountStackVisibility {
	if cfg.MaxLayersPerPath <= 0 {
		cfg.MaxLayersPerPath = 1
	}
	if cfg.MaxChildMounts < 0 {
		cfg.MaxChildMounts = 0
	}
	return &MountStackVisibility{
		cfg:    cfg,
		layers: make(map[uint64]*mountLayer),
		stacks: make(map[string][]uint64),
	}
}

// Config returns the effective bounds in force.
func (m *MountStackVisibility) Config() MountConfig {
	return m.cfg
}

// Attach pushes one mount layer onto the stack at path. A visible ancestor
// layer becomes the parent of the new layer.
func (m *MountStackVisibility) Attach(path string, spec MountSpec) (Layer, error) {
	canonical, ok := canonicalMountPath(path)
	if !ok || strings.TrimSpace(spec.MountID) == "" {
		return Layer{}, ErrInvalidRequest
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	stack := m.stacks[canonical]
	if len(stack) >= m.cfg.MaxLayersPerPath {
		return Layer{}, ErrStackDepth
	}

	parent := m.visibleAncestor(canonical)
	if parent == nil {
		parent = m.hiddenAncestor(canonical)
	}
	if parent != nil && len(parent.children) >= m.cfg.MaxChildMounts {
		return Layer{}, ErrChildBudget
	}

	layer := &mountLayer{
		key:     m.allocateKey(),
		mountID: spec.MountID,
		path:    canonical,
		depth:   len(stack) + 1,
		flags:   spec.Flags,
		active:  true,
	}
	if parent != nil {
		layer.parentKey = parent.key
		parent.children = append(parent.children, layer.key)
	}

	m.layers[layer.key] = layer
	m.order = append(m.order, layer.key)
	m.stacks[canonical] = append(stack, layer.key)
	return m.publicLayer(layer), nil
}

// Detach pops the top layer at path. The next layer becomes visible again
// with its recorded flags.
func (m *MountStackVisibility) Detach(path, mountID string) error {
	canonical, ok := canonicalMountPath(path)
	if !ok {
		return ErrMountNotFound
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	stack := m.stacks[canonical]
	if len(stack) == 0 {
		return ErrMountNotFound
	}
	top := m.layers[stack[len(stack)-1]]
	if top.mountID == mountID {
		top.active = false
		if !m.retainDetachedLayer(top) {
			delete(m.layers, top.key)
			for i, key := range m.order {
				if key == top.key {
					m.order = append(m.order[:i], m.order[i+1:]...)
					break
				}
			}
		}
		stack = stack[:len(stack)-1]
		if len(stack) == 0 {
			delete(m.stacks, canonical)
		} else {
			m.stacks[canonical] = stack
		}
		return nil
	}
	for _, key := range stack {
		if m.layers[key].mountID == mountID {
			return ErrMountBusy
		}
	}
	return ErrMountNotFound
}

// Resolve returns the longest visible mount point that owns path.
func (m *MountStackVisibility) Resolve(path string) (ResolveResult, bool) {
	canonical, ok := canonicalMountPath(path)
	if !ok {
		return ResolveResult{}, false
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	for candidate := canonical; ; candidate = parentMountPath(candidate) {
		stack := m.stacks[candidate]
		if len(stack) > 0 {
			top := m.layers[stack[len(stack)-1]]
			if m.layerVisible(top) {
				return ResolveResult{
					MountID:   top.mountID,
					MountPath: top.path,
					Depth:     top.depth,
					Flags:     top.flags,
				}, true
			}
		}
		if candidate == "/" {
			break
		}
	}
	return ResolveResult{}, false
}

// Layers returns the stack at path from the bottom layer to the top layer.
func (m *MountStackVisibility) Layers(path string) []Layer {
	canonical, ok := canonicalMountPath(path)
	if !ok {
		return nil
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	stack := m.stacks[canonical]
	if len(stack) == 0 {
		return nil
	}
	layers := make([]Layer, len(stack))
	for i, key := range stack {
		layers[i] = m.publicLayer(m.layers[key])
	}
	return layers
}

// Children returns the child mounts attached to one layer.
func (m *MountStackVisibility) Children(mountID string) []Layer {
	m.mu.Lock()
	defer m.mu.Unlock()

	parent := m.lookupMount(mountID)
	if parent == nil {
		return nil
	}
	children := make([]Layer, len(parent.children))
	for i, key := range parent.children {
		children[i] = m.publicLayer(m.layers[key])
	}
	return children
}

// Mount returns one layer by its mount identifier.
func (m *MountStackVisibility) Mount(mountID string) (Layer, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()

	layer := m.lookupMount(mountID)
	if layer == nil {
		return Layer{}, false
	}
	return m.publicLayer(layer), true
}

// Depth returns the number of layers stacked at path.
func (m *MountStackVisibility) Depth(path string) int {
	canonical, ok := canonicalMountPath(path)
	if !ok {
		return 0
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.stacks[canonical])
}

// UpdateFlags rewrites the flags of one existing layer.
func (m *MountStackVisibility) UpdateFlags(mountID string, flags MountFlags) (Layer, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	layer := m.lookupMount(mountID)
	if layer == nil {
		return Layer{}, ErrMountNotFound
	}
	layer.flags = flags
	return m.publicLayer(layer), nil
}

// Stats reports paths, layers, effective visibility and child mounts.
func (m *MountStackVisibility) Stats() MountStats {
	m.mu.Lock()
	defer m.mu.Unlock()

	stats := MountStats{
		Paths:  len(m.stacks),
		Layers: len(m.layers),
	}
	for _, layer := range m.layers {
		if m.layerVisible(layer) {
			stats.Visible++
		} else {
			stats.Hidden++
		}
		stats.Children += len(layer.children)
	}
	return stats
}

// Snapshot exports every stack, parent link and flag.
func (m *MountStackVisibility) Snapshot() ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	paths := make([]string, 0, len(m.stacks))
	for path := range m.stacks {
		paths = append(paths, path)
	}
	sort.Strings(paths)

	snapshot := mountSnapshot{
		Magic:   mountSnapshotMagic,
		Version: mountSnapshotVersion,
		NextKey: m.nextKey,
	}
	snapshot.Layers = make([]mountSnapshotLayer, 0, len(m.order))
	for _, key := range m.order {
		layer := m.layers[key]
		children := append([]uint64(nil), layer.children...)
		snapshot.Layers = append(snapshot.Layers, mountSnapshotLayer{
			Key:       layer.key,
			MountID:   layer.mountID,
			Path:      layer.path,
			ParentKey: layer.parentKey,
			Depth:     layer.depth,
			Flags:     layer.flags,
			Active:    layer.active,
			Children:  children,
		})
	}
	snapshot.Stacks = make([]mountSnapshotStack, 0, len(paths))
	for _, path := range paths {
		keys := append([]uint64(nil), m.stacks[path]...)
		snapshot.Stacks = append(snapshot.Stacks, mountSnapshotStack{Path: path, Keys: keys})
	}
	return json.Marshal(snapshot)
}

// Restore replaces the whole state from a snapshot.
func (m *MountStackVisibility) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var snapshot mountSnapshot
	if err := decoder.Decode(&snapshot); err != nil {
		return ErrBadSnapshot
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return ErrBadSnapshot
	}
	if snapshot.Magic != mountSnapshotMagic || snapshot.Version != mountSnapshotVersion {
		return ErrBadSnapshot
	}

	layers := make(map[uint64]*mountLayer, len(snapshot.Layers))
	order := make([]uint64, 0, len(snapshot.Layers))
	var maxKey uint64
	for _, saved := range snapshot.Layers {
		if saved.Key == 0 || saved.Depth < 1 || strings.TrimSpace(saved.MountID) == "" {
			return ErrBadSnapshot
		}
		path, ok := canonicalMountPath(saved.Path)
		if !ok || path != saved.Path {
			return ErrBadSnapshot
		}
		if _, exists := layers[saved.Key]; exists {
			return ErrBadSnapshot
		}
		layer := &mountLayer{
			key:       saved.Key,
			mountID:   saved.MountID,
			path:      saved.Path,
			parentKey: saved.ParentKey,
			depth:     saved.Depth,
			flags:     saved.Flags,
			active:    saved.Active,
			children:  append([]uint64(nil), saved.Children...),
		}
		layers[layer.key] = layer
		order = append(order, layer.key)
		if layer.key > maxKey {
			maxKey = layer.key
		}
	}
	if snapshot.NextKey < maxKey || snapshot.NextKey == 0 && len(layers) > 0 {
		return ErrBadSnapshot
	}

	childOwners := make(map[uint64]uint64, len(layers))
	for _, layer := range layers {
		if layer.parentKey != 0 {
			parent, ok := layers[layer.parentKey]
			if !ok || parent.key == layer.key || !mountPathIsAncestor(layer.path, parent.path) {
				return ErrBadSnapshot
			}
		}
		for _, childKey := range layer.children {
			child, ok := layers[childKey]
			if !ok || child.parentKey != layer.key {
				return ErrBadSnapshot
			}
			if _, duplicate := childOwners[childKey]; duplicate {
				return ErrBadSnapshot
			}
			childOwners[childKey] = layer.key
		}
	}
	for _, layer := range layers {
		if layer.parentKey == 0 {
			continue
		}
		parent := layers[layer.parentKey]
		found := false
		for _, childKey := range parent.children {
			if childKey == layer.key {
				found = true
				break
			}
		}
		if !found {
			return ErrBadSnapshot
		}
	}

	stacks := make(map[string][]uint64, len(snapshot.Stacks))
	stacked := make(map[uint64]struct{}, len(layers))
	for _, saved := range snapshot.Stacks {
		path, ok := canonicalMountPath(saved.Path)
		if !ok || path != saved.Path || len(saved.Keys) == 0 {
			return ErrBadSnapshot
		}
		if _, exists := stacks[path]; exists {
			return ErrBadSnapshot
		}
		stack := make([]uint64, len(saved.Keys))
		for i, key := range saved.Keys {
			layer, ok := layers[key]
			if !ok || !layer.active || layer.path != path || layer.depth != i+1 {
				return ErrBadSnapshot
			}
			if _, duplicate := stacked[key]; duplicate {
				return ErrBadSnapshot
			}
			stacked[key] = struct{}{}
			stack[i] = key
		}
		stacks[path] = stack
	}
	for key, layer := range layers {
		if !layer.active {
			continue
		}
		if _, ok := stacked[key]; !ok {
			return ErrBadSnapshot
		}
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	m.nextKey = snapshot.NextKey
	m.order = order
	m.layers = layers
	m.stacks = stacks
	return nil
}

const (
	mountSnapshotMagic   = "gsb.mount-stack-visibility.v1"
	mountSnapshotVersion = 1
)

type mountSnapshot struct {
	Magic   string               `json:"magic"`
	Version int                  `json:"version"`
	NextKey uint64               `json:"next_key"`
	Layers  []mountSnapshotLayer `json:"layers"`
	Stacks  []mountSnapshotStack `json:"stacks"`
}

type mountSnapshotLayer struct {
	Key       uint64     `json:"key"`
	MountID   string     `json:"mount_id"`
	Path      string     `json:"path"`
	ParentKey uint64     `json:"parent_key"`
	Depth     int        `json:"depth"`
	Flags     MountFlags `json:"flags"`
	Active    bool       `json:"active"`
	Children  []uint64   `json:"children"`
}

type mountSnapshotStack struct {
	Path string   `json:"path"`
	Keys []uint64 `json:"keys"`
}

func (m *MountStackVisibility) allocateKey() uint64 {
	m.nextKey++
	return m.nextKey
}

func (m *MountStackVisibility) publicLayer(layer *mountLayer) Layer {
	parentID := ""
	if layer.parentKey != 0 {
		if parent := m.layers[layer.parentKey]; parent != nil {
			parentID = parent.mountID
		}
	}
	return Layer{
		MountID:       layer.mountID,
		Path:          layer.path,
		ParentMountID: parentID,
		Depth:         layer.depth,
		Visible:       m.layerVisible(layer),
		Flags:         layer.flags,
	}
}

func (m *MountStackVisibility) layerVisible(layer *mountLayer) bool {
	if layer == nil || !layer.active {
		return false
	}
	stack := m.stacks[layer.path]
	if len(stack) == 0 || stack[len(stack)-1] != layer.key {
		return false
	}
	if layer.parentKey == 0 {
		return true
	}
	return m.layerVisible(m.layers[layer.parentKey])
}

func (m *MountStackVisibility) lookupMount(mountID string) *mountLayer {
	for i := len(m.order) - 1; i >= 0; i-- {
		layer := m.layers[m.order[i]]
		if layer != nil && layer.mountID == mountID {
			return layer
		}
	}
	return nil
}

func (m *MountStackVisibility) visibleAncestor(path string) *mountLayer {
	for candidate := parentMountPath(path); candidate != ""; candidate = parentMountPath(candidate) {
		stack := m.stacks[candidate]
		if len(stack) == 0 {
			continue
		}
		top := m.layers[stack[len(stack)-1]]
		if m.layerVisible(top) {
			return top
		}
	}
	return nil
}

func (m *MountStackVisibility) hiddenAncestor(path string) *mountLayer {
	for candidate := parentMountPath(path); candidate != ""; candidate = parentMountPath(candidate) {
		stack := m.stacks[candidate]
		if len(stack) > 0 {
			return m.layers[stack[len(stack)-1]]
		}
	}
	return nil
}

func (m *MountStackVisibility) retainDetachedLayer(layer *mountLayer) bool {
	if layer.parentKey != 0 || len(layer.children) > 0 {
		return true
	}
	for _, other := range m.layers {
		if other.key != layer.key && mountPathIsAncestor(other.path, layer.path) {
			return true
		}
	}
	return false
}

func canonicalMountPath(path string) (string, bool) {
	if path == "" || path[0] != '/' {
		return "", false
	}
	if path == "/" {
		return path, true
	}
	if strings.HasSuffix(path, "/") {
		return "", false
	}
	for _, segment := range strings.Split(path[1:], "/") {
		if segment == "" || segment == "." || segment == ".." {
			return "", false
		}
	}
	return path, true
}

func parentMountPath(path string) string {
	if path == "" || path == "/" {
		return ""
	}
	index := strings.LastIndexByte(path, '/')
	if index <= 0 {
		return "/"
	}
	return path[:index]
}

func mountPathIsAncestor(path, ancestor string) bool {
	if path == ancestor || ancestor == "" {
		return false
	}
	if ancestor == "/" {
		return true
	}
	return strings.HasPrefix(path, ancestor+"/")
}
