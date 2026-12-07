package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while creating, renaming and deleting directory entries.
var (
	ErrInvalidName  = errors.New("invalid name")
	ErrNameConflict = errors.New("fold key already occupied")
	ErrNameNotFound = errors.New("name not found")
	ErrNameTooLong  = errors.New("fold key too long")
	ErrDirExists    = errors.New("directory already exists")
	ErrDirNotFound  = errors.New("directory not found")
	ErrDirNotEmpty  = errors.New("directory not empty")
	ErrEntryBudget  = errors.New("directory entry budget exhausted")
	ErrBadSnapshot  = errors.New("malformed name snapshot")
)

// Entry kinds reported by NameEntry.
const (
	EntryKindFile = "file"
	EntryKindDir  = "dir"
)

// RootDirID is the fixed identifier of the always present root directory.
const RootDirID = "root"

// CasefoldConfig bounds one directory's entry count and fold key bytes.
type CasefoldConfig struct {
	MaxEntriesPerDir int `json:"max_entries_per_dir"`
	MaxFoldKeyBytes  int `json:"max_fold_key_bytes"`
}

// NameEntry is one registered name together with its original spelling.
type NameEntry struct {
	Name    string `json:"name"`
	FoldKey string `json:"fold_key"`
	Kind    string `json:"kind"`
	DirID   string `json:"dir_id"`
}

// DirectoryInfo describes one directory and its own fold mode.
type DirectoryInfo struct {
	DirID    string `json:"dir_id"`
	Name     string `json:"name"`
	ParentID string `json:"parent_id"`
	Folded   bool   `json:"folded"`
	Entries  int    `json:"entries"`
}

// DirectorySpec is the registration payload of one child directory.
type DirectorySpec struct {
	DirID  string `json:"dir_id"`
	Name   string `json:"name"`
	Folded bool   `json:"folded"`
}

// CasefoldStats reports the occupancy of the directory tree.
type CasefoldStats struct {
	Directories int `json:"directories"`
	Files       int `json:"files"`
	Entries     int `json:"entries"`
	FoldedDirs  int `json:"folded_dirs"`
}

// CasefoldNameArbiter owns the directory tree, the fold mode of each directory
// and the fold key index used for name arbitration.
type CasefoldNameArbiter struct {
	cfg CasefoldConfig
	mu  sync.Mutex
}

// NewCasefoldNameArbiter builds a tree whose root is non-folded.
func NewCasefoldNameArbiter(cfg CasefoldConfig) *CasefoldNameArbiter {
	return &CasefoldNameArbiter{cfg: cfg}
}

// Config returns the effective bounds in force.
func (c *CasefoldNameArbiter) Config() CasefoldConfig {
	return c.cfg
}

// CreateDirectory registers one child directory inside parentID.
func (c *CasefoldNameArbiter) CreateDirectory(parentID string, spec DirectorySpec) (DirectoryInfo, error) {
	return DirectoryInfo{}, errNotImplemented
}

// CreateFile registers one file name inside dirID.
func (c *CasefoldNameArbiter) CreateFile(dirID, name string) (NameEntry, error) {
	return NameEntry{}, errNotImplemented
}

// Lookup finds one entry by name using the fold mode of dirID.
func (c *CasefoldNameArbiter) Lookup(dirID, name string) (NameEntry, bool, error) {
	return NameEntry{}, false, errNotImplemented
}

// List returns the entries of dirID ordered by fold key.
func (c *CasefoldNameArbiter) List(dirID string) ([]NameEntry, error) {
	return nil, errNotImplemented
}

// Rename changes the registered name of one entry.
func (c *CasefoldNameArbiter) Rename(dirID, oldName, newName string) (NameEntry, error) {
	return NameEntry{}, errNotImplemented
}

// Delete removes one entry and returns its registered spelling.
func (c *CasefoldNameArbiter) Delete(dirID, name string) (NameEntry, error) {
	return NameEntry{}, errNotImplemented
}

// Directory returns one directory by identifier.
func (c *CasefoldNameArbiter) Directory(dirID string) (DirectoryInfo, bool) {
	return DirectoryInfo{}, false
}

// Stats reports directories, files, entries and folded directories.
func (c *CasefoldNameArbiter) Stats() CasefoldStats {
	return CasefoldStats{}
}

// Snapshot exports the tree, fold modes, entry order and original names.
func (c *CasefoldNameArbiter) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole tree from a snapshot.
func (c *CasefoldNameArbiter) Restore(data []byte) error {
	return errNotImplemented
}
