package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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
	mu  sync.Mutex
}

// NewMountStackVisibility builds an empty arbiter with the given bounds.
func NewMountStackVisibility(cfg MountConfig) *MountStackVisibility {
	return &MountStackVisibility{cfg: cfg}
}

// Config returns the effective bounds in force.
func (m *MountStackVisibility) Config() MountConfig {
	return m.cfg
}

// Attach pushes one mount layer onto the stack at path. A visible ancestor
// layer becomes the parent of the new layer.
func (m *MountStackVisibility) Attach(path string, spec MountSpec) (Layer, error) {
	return Layer{}, errNotImplemented
}

// Detach pops the top layer at path. The next layer becomes visible again
// with its recorded flags.
func (m *MountStackVisibility) Detach(path, mountID string) error {
	return errNotImplemented
}

// Resolve returns the longest visible mount point that owns path.
func (m *MountStackVisibility) Resolve(path string) (ResolveResult, bool) {
	return ResolveResult{}, false
}

// Layers returns the stack at path from the bottom layer to the top layer.
func (m *MountStackVisibility) Layers(path string) []Layer {
	return nil
}

// Children returns the child mounts attached to one layer.
func (m *MountStackVisibility) Children(mountID string) []Layer {
	return nil
}

// Mount returns one layer by its mount identifier.
func (m *MountStackVisibility) Mount(mountID string) (Layer, bool) {
	return Layer{}, false
}

// Depth returns the number of layers stacked at path.
func (m *MountStackVisibility) Depth(path string) int {
	return 0
}

// UpdateFlags rewrites the flags of one existing layer.
func (m *MountStackVisibility) UpdateFlags(mountID string, flags MountFlags) (Layer, error) {
	return Layer{}, errNotImplemented
}

// Stats reports paths, layers, effective visibility and child mounts.
func (m *MountStackVisibility) Stats() MountStats {
	return MountStats{}
}

// Snapshot exports every stack, parent link and flag.
func (m *MountStackVisibility) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole state from a snapshot.
func (m *MountStackVisibility) Restore(data []byte) error {
	return errNotImplemented
}
