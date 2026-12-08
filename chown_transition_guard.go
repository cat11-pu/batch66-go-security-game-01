package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"sync"
)

// Errors reported while registering files and adjudicating owner and group
// transitions.
var (
	ErrInvalidRequest    = errors.New("invalid chown request")
	ErrFileExists        = errors.New("file already registered")
	ErrFileNotFound      = errors.New("file not found")
	ErrFileBudget        = errors.New("file registration budget exhausted")
	ErrGroupExists       = errors.New("group already registered")
	ErrGroupUnknown      = errors.New("group not registered")
	ErrNotOwner          = errors.New("actor is not the file owner")
	ErrGroupNotPermitted = errors.New("group outside the actor group set")
	ErrPrivilegeRequired = errors.New("privileged actor required")
	ErrBadSnapshot       = errors.New("malformed ownership snapshot")
)

// Permission and identifier bits carried by FileRecord.Mode.
const (
	ModeSetUID      uint32 = 0o4000
	ModeSetGID      uint32 = 0o2000
	ModeSticky      uint32 = 0o1000
	ModePermissions uint32 = 0o0777
	ModeAll         uint32 = 0o7777
)

const (
	snapshotMagic   = "gsb/batch66-go-safety-sys-04/chown-transition-guard"
	snapshotVersion = 1
)

// ChownConfig bounds the number of registered file records.
type ChownConfig struct {
	MaxFiles int `json:"max_files"`
}

// Identity is the subject asking for an owner or group transition.
type Identity struct {
	UID        int   `json:"uid"`
	GIDs       []int `json:"gids"`
	Privileged bool  `json:"privileged"`
}

// FileRecord is the owner, group and mode of one file.
type FileRecord struct {
	FileID string `json:"file_id"`
	Owner  int    `json:"owner"`
	Group  int    `json:"group"`
	Mode   uint32 `json:"mode"`
}

// ChownRequest carries one transition request. Nil targets stay unchanged.
type ChownRequest struct {
	FileID   string   `json:"file_id"`
	Actor    Identity `json:"actor"`
	NewOwner *int     `json:"new_owner"`
	NewGroup *int     `json:"new_group"`
}

// ChownResult reports the committed record and which fields really changed.
type ChownResult struct {
	Record       FileRecord `json:"record"`
	ChangedOwner bool       `json:"changed_owner"`
	ChangedGroup bool       `json:"changed_group"`
	ClearedSetID bool       `json:"cleared_set_id"`
}

// ChownStats reports files, distinct owners, distinct groups and the number of
// requests that removed a set identifier bit.
type ChownStats struct {
	Files       int `json:"files"`
	Owners      int `json:"owners"`
	Groups      int `json:"groups"`
	SetIDClears int `json:"set_id_clears"`
}

type snapshotPayload struct {
	Magic       string       `json:"magic"`
	Version     int          `json:"version"`
	Groups      []int        `json:"groups"`
	Files       []FileRecord `json:"files"`
	SetIDClears int          `json:"set_id_clears"`
}

// ChownTransitionGuard owns the registered files, the known groups and the
// owner and group adjudication rules.
type ChownTransitionGuard struct {
	cfg         ChownConfig
	mu          sync.Mutex
	groups      map[int]struct{}
	files       map[string]FileRecord
	setIDClears int
}

// NewChownTransitionGuard builds an empty guard with the given bounds.
func NewChownTransitionGuard(cfg ChownConfig) *ChownTransitionGuard {
	return &ChownTransitionGuard{
		cfg:    cfg,
		groups: make(map[int]struct{}),
		files:  make(map[string]FileRecord),
	}
}

// Config returns the effective file bound in force.
func (g *ChownTransitionGuard) Config() ChownConfig {
	return g.cfg
}

// AddGroup adds one target group to the known group set.
func (g *ChownTransitionGuard) AddGroup(gid int) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if gid < 0 {
		return ErrInvalidRequest
	}
	if _, exists := g.groups[gid]; exists {
		return ErrGroupExists
	}

	g.groups[gid] = struct{}{}
	return nil
}

// KnownGroups returns the known groups in ascending order.
func (g *ChownTransitionGuard) KnownGroups() []int {
	g.mu.Lock()
	defer g.mu.Unlock()

	groups := make([]int, 0, len(g.groups))
	for gid := range g.groups {
		groups = append(groups, gid)
	}
	sort.Ints(groups)
	return groups
}

// RegisterFile records one file with its owner, group and mode.
func (g *ChownTransitionGuard) RegisterFile(fileID string, owner, group int, mode uint32) (FileRecord, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if fileID == "" || owner < 0 || group < 0 || mode&^ModeAll != 0 {
		return FileRecord{}, ErrInvalidRequest
	}
	if _, exists := g.files[fileID]; exists {
		return FileRecord{}, ErrFileExists
	}
	if _, known := g.groups[group]; !known {
		return FileRecord{}, ErrGroupUnknown
	}
	if len(g.files) >= g.cfg.MaxFiles {
		return FileRecord{}, ErrFileBudget
	}

	record := FileRecord{
		FileID: fileID,
		Owner:  owner,
		Group:  group,
		Mode:   mode,
	}
	g.files[fileID] = record
	return record, nil
}

// Chown adjudicates one owner and group transition request.
func (g *ChownTransitionGuard) Chown(req ChownRequest) (ChownResult, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	current, exists := g.files[req.FileID]
	if !exists {
		return ChownResult{}, ErrFileNotFound
	}

	next := current
	changedOwner := false
	changedGroup := false

	if req.NewOwner != nil {
		newOwner := *req.NewOwner
		if newOwner < 0 {
			return ChownResult{}, ErrInvalidRequest
		}
		if newOwner != current.Owner {
			if !req.Actor.Privileged {
				return ChownResult{}, ErrPrivilegeRequired
			}
			next.Owner = newOwner
			changedOwner = true
		}
	}

	if req.NewGroup != nil {
		newGroup := *req.NewGroup
		if newGroup < 0 {
			return ChownResult{}, ErrInvalidRequest
		}

		if newGroup != current.Group {
			if !req.Actor.Privileged {
				if req.Actor.UID != current.Owner {
					return ChownResult{}, ErrNotOwner
				}
				if !actorHasGroup(req.Actor.GIDs, newGroup) {
					return ChownResult{}, ErrGroupNotPermitted
				}
			}
			if _, known := g.groups[newGroup]; !known {
				return ChownResult{}, ErrGroupUnknown
			}

			next.Group = newGroup
			changedGroup = true
		} else if !req.Actor.Privileged && req.Actor.UID != current.Owner {
			return ChownResult{}, ErrNotOwner
		}
	}

	clearedSetID := false
	if changedOwner || changedGroup {
		setIDBits := ModeSetUID | ModeSetGID
		if current.Mode&setIDBits != 0 {
			next.Mode = current.Mode &^ setIDBits
			g.setIDClears++
			clearedSetID = true
		}
	}

	g.files[req.FileID] = next
	return ChownResult{
		Record:       next,
		ChangedOwner: changedOwner,
		ChangedGroup: changedGroup,
		ClearedSetID: clearedSetID,
	}, nil
}

// Stat returns one file record.
func (g *ChownTransitionGuard) Stat(fileID string) (FileRecord, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	record, ok := g.files[fileID]
	return record, ok
}

// Files returns all file records ordered by file identifier.
func (g *ChownTransitionGuard) Files() []FileRecord {
	g.mu.Lock()
	defer g.mu.Unlock()

	ids := make([]string, 0, len(g.files))
	for fileID := range g.files {
		ids = append(ids, fileID)
	}
	sort.Strings(ids)

	records := make([]FileRecord, 0, len(ids))
	for _, fileID := range ids {
		records = append(records, g.files[fileID])
	}
	return records
}

// Stats reports file and identity counts plus identifier bit clears.
func (g *ChownTransitionGuard) Stats() ChownStats {
	g.mu.Lock()
	defer g.mu.Unlock()

	owners := make(map[int]struct{})
	groups := make(map[int]struct{})
	for _, record := range g.files {
		owners[record.Owner] = struct{}{}
		groups[record.Group] = struct{}{}
	}

	return ChownStats{
		Files:       len(g.files),
		Owners:      len(owners),
		Groups:      len(groups),
		SetIDClears: g.setIDClears,
	}
}

// Snapshot exports known groups, file records and the clear counter.
func (g *ChownTransitionGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	groups := make([]int, 0, len(g.groups))
	for gid := range g.groups {
		groups = append(groups, gid)
	}
	sort.Ints(groups)

	fileIDs := make([]string, 0, len(g.files))
	for fileID := range g.files {
		fileIDs = append(fileIDs, fileID)
	}
	sort.Strings(fileIDs)

	files := make([]FileRecord, 0, len(fileIDs))
	for _, fileID := range fileIDs {
		files = append(files, g.files[fileID])
	}

	payload := snapshotPayload{
		Magic:       snapshotMagic,
		Version:     snapshotVersion,
		Groups:      groups,
		Files:       files,
		SetIDClears: g.setIDClears,
	}
	return json.Marshal(payload)
}

// Restore replaces the whole guard state from a snapshot.
func (g *ChownTransitionGuard) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()

	var payload snapshotPayload
	if err := decoder.Decode(&payload); err != nil {
		return ErrBadSnapshot
	}

	var trailing json.RawMessage
	if err := decoder.Decode(&trailing); err != io.EOF {
		return ErrBadSnapshot
	}
	if payload.Magic != snapshotMagic || payload.Version != snapshotVersion || payload.SetIDClears < 0 {
		return ErrBadSnapshot
	}

	groups := make(map[int]struct{}, len(payload.Groups))
	for _, gid := range payload.Groups {
		if gid < 0 {
			return ErrBadSnapshot
		}
		if _, exists := groups[gid]; exists {
			return ErrBadSnapshot
		}
		groups[gid] = struct{}{}
	}

	files := make(map[string]FileRecord, len(payload.Files))
	for _, record := range payload.Files {
		if record.FileID == "" || record.Owner < 0 || record.Group < 0 || record.Mode&^ModeAll != 0 {
			return ErrBadSnapshot
		}
		if _, known := groups[record.Group]; !known {
			return ErrBadSnapshot
		}
		if _, exists := files[record.FileID]; exists {
			return ErrBadSnapshot
		}
		files[record.FileID] = record
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	if len(files) > g.cfg.MaxFiles {
		return ErrBadSnapshot
	}

	g.groups = groups
	g.files = files
	g.setIDClears = payload.SetIDClears
	return nil
}

func actorHasGroup(actorGroups []int, targetGroup int) bool {
	for _, gid := range actorGroups {
		if gid == targetGroup {
			return true
		}
	}
	return false
}
