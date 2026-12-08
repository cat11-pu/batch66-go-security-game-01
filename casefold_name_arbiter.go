package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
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

// snapshotVersion is the snapshot format version emitted by Snapshot.
const snapshotVersion = 1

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

// nameRecord is the internal index entry. The registered original spelling
// is kept separate from the arbitration fold key so every external result
// reports the spelling used at registration time.
type nameRecord struct {
	name    string
	foldKey string
	kind    string
	dirID   string
}

func (r *nameRecord) toEntry() NameEntry {
	return NameEntry{
		Name:    r.name,
		FoldKey: r.foldKey,
		Kind:    r.kind,
		DirID:   r.dirID,
	}
}

// dirNode is one directory together with its fold-key index.
type dirNode struct {
	id       string
	name     string
	parentID string
	folded   bool
	entries  map[string]*nameRecord
}

// CasefoldNameArbiter owns the directory tree, the fold mode of each directory
// and the fold key index used for name arbitration.
type CasefoldNameArbiter struct {
	cfg  CasefoldConfig
	mu   sync.Mutex
	dirs map[string]*dirNode
}

// NewCasefoldNameArbiter builds a tree whose root is non-folded.
func NewCasefoldNameArbiter(cfg CasefoldConfig) *CasefoldNameArbiter {
	root := &dirNode{
		id:       RootDirID,
		name:     RootDirID,
		parentID: "",
		folded:   false,
		entries:  make(map[string]*nameRecord),
	}
	return &CasefoldNameArbiter{
		cfg:  cfg,
		dirs: map[string]*dirNode{RootDirID: root},
	}
}

// Config returns the effective bounds in force.
func (c *CasefoldNameArbiter) Config() CasefoldConfig {
	return c.cfg
}

// foldKey computes the arbitration key for a spelling in a directory. The
// fold flag belongs to the directory owning the index; folding is never
// inherited by child directories.
func foldKey(folded bool, name string) string {
	if folded {
		return strings.ToLower(name)
	}
	return name
}

// validateName enforces the syntactic registration rules. Dot segments are
// rejected before any fold key is computed, so case folding can never turn
// "." or ".." into an accepted component.
func validateName(name string) error {
	if name == "" {
		return ErrInvalidName
	}
	if strings.ContainsRune(name, '/') {
		return ErrInvalidName
	}
	if name == "." || name == ".." {
		return ErrInvalidName
	}
	return nil
}

// keyFor returns the bounded fold key of a spelling.
func (c *CasefoldNameArbiter) keyFor(folded bool, name string) (string, error) {
	key := foldKey(folded, name)
	if len(key) > c.cfg.MaxFoldKeyBytes {
		return "", ErrNameTooLong
	}
	return key, nil
}

// CreateDirectory registers one child directory inside parentID.
func (c *CasefoldNameArbiter) CreateDirectory(parentID string, spec DirectorySpec) (DirectoryInfo, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if spec.DirID == "" || validateName(spec.Name) != nil {
		return DirectoryInfo{}, ErrInvalidName
	}
	parent, ok := c.dirs[parentID]
	if !ok {
		return DirectoryInfo{}, ErrDirNotFound
	}
	if _, exists := c.dirs[spec.DirID]; exists {
		return DirectoryInfo{}, ErrDirExists
	}
	key, err := c.keyFor(parent.folded, spec.Name)
	if err != nil {
		return DirectoryInfo{}, err
	}
	if len(parent.entries) >= c.cfg.MaxEntriesPerDir {
		return DirectoryInfo{}, ErrEntryBudget
	}
	if _, occupied := parent.entries[key]; occupied {
		return DirectoryInfo{}, ErrNameConflict
	}

	child := &dirNode{
		id:       spec.DirID,
		name:     spec.Name,
		parentID: parentID,
		folded:   spec.Folded,
		entries:  make(map[string]*nameRecord),
	}
	c.dirs[spec.DirID] = child
	parent.entries[key] = &nameRecord{
		name:    spec.Name,
		foldKey: key,
		kind:    EntryKindDir,
		dirID:   spec.DirID,
	}

	return DirectoryInfo{
		DirID:    child.id,
		Name:     child.name,
		ParentID: child.parentID,
		Folded:   child.folded,
		Entries:  len(child.entries),
	}, nil
}

// CreateFile registers one file name inside dirID. The occupancy check and
// the index registration happen in the same critical section.
func (c *CasefoldNameArbiter) CreateFile(dirID, name string) (NameEntry, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	dir, ok := c.dirs[dirID]
	if !ok {
		return NameEntry{}, ErrDirNotFound
	}
	if err := validateName(name); err != nil {
		return NameEntry{}, err
	}
	key, err := c.keyFor(dir.folded, name)
	if err != nil {
		return NameEntry{}, err
	}
	if len(dir.entries) >= c.cfg.MaxEntriesPerDir {
		return NameEntry{}, ErrEntryBudget
	}
	if _, occupied := dir.entries[key]; occupied {
		return NameEntry{}, ErrNameConflict
	}

	record := &nameRecord{
		name:    name,
		foldKey: key,
		kind:    EntryKindFile,
	}
	dir.entries[key] = record
	return record.toEntry(), nil
}

// Lookup finds one entry by name using the fold mode of dirID.
func (c *CasefoldNameArbiter) Lookup(dirID, name string) (NameEntry, bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	dir, ok := c.dirs[dirID]
	if !ok {
		return NameEntry{}, false, ErrDirNotFound
	}
	key := foldKey(dir.folded, name)
	record, ok := dir.entries[key]
	if !ok {
		return NameEntry{}, false, nil
	}
	return record.toEntry(), true, nil
}

// List returns the entries of dirID ordered by fold key byte order.
func (c *CasefoldNameArbiter) List(dirID string) ([]NameEntry, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	dir, ok := c.dirs[dirID]
	if !ok {
		return nil, ErrDirNotFound
	}
	keys := make([]string, 0, len(dir.entries))
	for key := range dir.entries {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	entries := make([]NameEntry, 0, len(keys))
	for _, key := range keys {
		entries = append(entries, dir.entries[key].toEntry())
	}
	return entries, nil
}

// Rename changes the registered name of one entry.
func (c *CasefoldNameArbiter) Rename(dirID, oldName, newName string) (NameEntry, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	dir, ok := c.dirs[dirID]
	if !ok {
		return NameEntry{}, ErrDirNotFound
	}
	if err := validateName(newName); err != nil {
		return NameEntry{}, err
	}
	newKey, err := c.keyFor(dir.folded, newName)
	if err != nil {
		return NameEntry{}, err
	}
	oldKey := foldKey(dir.folded, oldName)
	record, ok := dir.entries[oldKey]
	if !ok {
		return NameEntry{}, ErrNameNotFound
	}

	// Landing on the entry's own fold key is the case-only (or identical
	// spelling) self-conflict: accept it while keeping the registered spelling
	// and the fold key unchanged.
	if newKey == record.foldKey {
		return record.toEntry(), nil
	}
	if other, occupied := dir.entries[newKey]; occupied && other != record {
		return NameEntry{}, ErrNameConflict
	}

	delete(dir.entries, record.foldKey)
	record.name = newName
	record.foldKey = newKey
	dir.entries[newKey] = record

	// Renaming a directory entry only rewrites the name held in its parent
	// index; the directory id, its own fold flag and its internal keys keep
	// working.
	if record.kind == EntryKindDir {
		if child, exists := c.dirs[record.dirID]; exists {
			child.name = newName
		}
	}
	return record.toEntry(), nil
}

// Delete removes one entry and returns its registered spelling. The caller
// supplied name only locates the fold key.
func (c *CasefoldNameArbiter) Delete(dirID, name string) (NameEntry, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	dir, ok := c.dirs[dirID]
	if !ok {
		return NameEntry{}, ErrDirNotFound
	}
	key := foldKey(dir.folded, name)
	record, ok := dir.entries[key]
	if !ok {
		return NameEntry{}, ErrNameNotFound
	}
	if record.kind == EntryKindDir {
		child, exists := c.dirs[record.dirID]
		if !exists {
			return NameEntry{}, ErrDirNotFound
		}
		if len(child.entries) > 0 {
			return NameEntry{}, ErrDirNotEmpty
		}
		delete(c.dirs, record.dirID)
	}
	delete(dir.entries, key)
	return record.toEntry(), nil
}

// Directory returns one directory by identifier.
func (c *CasefoldNameArbiter) Directory(dirID string) (DirectoryInfo, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	dir, ok := c.dirs[dirID]
	if !ok {
		return DirectoryInfo{}, false
	}
	return DirectoryInfo{
		DirID:    dir.id,
		Name:     dir.name,
		ParentID: dir.parentID,
		Folded:   dir.folded,
		Entries:  len(dir.entries),
	}, true
}

// Stats reports directories, files, entries and folded directories. The fixed
// root is neither a registered directory nor an entry in any index.
func (c *CasefoldNameArbiter) Stats() CasefoldStats {
	c.mu.Lock()
	defer c.mu.Unlock()

	var stats CasefoldStats
	for id, dir := range c.dirs {
		stats.Entries += len(dir.entries)
		for _, record := range dir.entries {
			if record.kind == EntryKindFile {
				stats.Files++
			}
		}
		if id == RootDirID {
			continue
		}
		stats.Directories++
		if dir.folded {
			stats.FoldedDirs++
		}
	}
	return stats
}

// Snapshot payload types.
type snapshotPayload struct {
	Version int           `json:"version"`
	Dirs    []snapshotDir `json:"dirs"`
}

type snapshotDir struct {
	ID       string           `json:"dir_id"`
	Name     string           `json:"name"`
	ParentID string           `json:"parent_id"`
	Folded   bool             `json:"folded"`
	Entries  []snapshotRecord `json:"entries"`
}

type snapshotRecord struct {
	Name    string `json:"name"`
	FoldKey string `json:"fold_key"`
	Kind    string `json:"kind"`
	DirID   string `json:"dir_id"`
}

// Snapshot exports the directory tree, fold flags, original names and
// fold-key ordered entries as deterministic JSON.
func (c *CasefoldNameArbiter) Snapshot() ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	payload := snapshotPayload{
		Version: snapshotVersion,
		Dirs:    make([]snapshotDir, 0, len(c.dirs)),
	}
	for _, dir := range c.dirs {
		sd := snapshotDir{
			ID:       dir.id,
			Name:     dir.name,
			ParentID: dir.parentID,
			Folded:   dir.folded,
			Entries:  make([]snapshotRecord, 0, len(dir.entries)),
		}
		keys := make([]string, 0, len(dir.entries))
		for key := range dir.entries {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			record := dir.entries[key]
			sd.Entries = append(sd.Entries, snapshotRecord{
				Name:    record.name,
				FoldKey: record.foldKey,
				Kind:    record.kind,
				DirID:   record.dirID,
			})
		}
		payload.Dirs = append(payload.Dirs, sd)
	}
	sort.Slice(payload.Dirs, func(i, j int) bool {
		return payload.Dirs[i].ID < payload.Dirs[j].ID
	})

	data, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the whole tree from a snapshot. Every payload is validated
// into a fresh tree before the live state is swapped, so a rejected snapshot
// (empty or malformed) returns ErrBadSnapshot and leaves the current state
// untouched.
func (c *CasefoldNameArbiter) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrBadSnapshot
	}
	if payload.Version != snapshotVersion || len(payload.Dirs) == 0 {
		return ErrBadSnapshot
	}

	dirs := make(map[string]*dirNode, len(payload.Dirs))
	for _, sd := range payload.Dirs {
		if sd.ID == "" {
			return ErrBadSnapshot
		}
		if _, duplicate := dirs[sd.ID]; duplicate {
			return ErrBadSnapshot
		}
		if validateName(sd.Name) != nil {
			return ErrBadSnapshot
		}
		dirs[sd.ID] = &dirNode{
			id:       sd.ID,
			name:     sd.Name,
			parentID: sd.ParentID,
			folded:   sd.Folded,
			entries:  make(map[string]*nameRecord, len(sd.Entries)),
		}
	}

	root, rootPresent := dirs[RootDirID]
	if !rootPresent || root.parentID != "" || root.folded {
		return ErrBadSnapshot
	}

	referencedDirs := make(map[string]int)
	for _, sd := range payload.Dirs {
		dir := dirs[sd.ID]
		if sd.ID != RootDirID {
			if sd.ParentID == "" {
				return ErrBadSnapshot
			}
			if _, parentOK := dirs[sd.ParentID]; !parentOK {
				return ErrBadSnapshot
			}
		}

		seenKeys := make(map[string]struct{}, len(sd.Entries))
		for _, se := range sd.Entries {
			if se.Name == "" {
				return ErrBadSnapshot
			}
			if se.Kind != EntryKindFile && se.Kind != EntryKindDir {
				return ErrBadSnapshot
			}
			if validateName(se.Name) != nil {
				return ErrBadSnapshot
			}
			if foldKey(dir.folded, se.Name) != se.FoldKey {
				return ErrBadSnapshot
			}
			if _, duplicateKey := seenKeys[se.FoldKey]; duplicateKey {
				return ErrBadSnapshot
			}
			seenKeys[se.FoldKey] = struct{}{}

			record := &nameRecord{
				name:    se.Name,
				foldKey: se.FoldKey,
				kind:    se.Kind,
				dirID:   se.DirID,
			}
			if se.Kind == EntryKindDir {
				child, childOK := dirs[se.DirID]
				if !childOK || child.parentID != sd.ID || child.name != se.Name {
					return ErrBadSnapshot
				}
				referencedDirs[se.DirID]++
			} else if se.DirID != "" {
				return ErrBadSnapshot
			}
			dir.entries[se.FoldKey] = record
		}
	}

	for id := range dirs {
		if id == RootDirID {
			continue
		}
		if referencedDirs[id] != 1 {
			return ErrBadSnapshot
		}
	}

	c.mu.Lock()
	c.dirs = dirs
	c.mu.Unlock()
	return nil
}
