package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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

// ChownTransitionGuard owns the registered files, the known groups and the
// owner and group adjudication rules.
type ChownTransitionGuard struct {
	cfg ChownConfig
	mu  sync.Mutex
}

// NewChownTransitionGuard builds an empty guard with the given bounds.
func NewChownTransitionGuard(cfg ChownConfig) *ChownTransitionGuard {
	return &ChownTransitionGuard{cfg: cfg}
}

// Config returns the effective file bound in force.
func (g *ChownTransitionGuard) Config() ChownConfig {
	return g.cfg
}

// AddGroup adds one target group to the known group set.
func (g *ChownTransitionGuard) AddGroup(gid int) error {
	return errNotImplemented
}

// KnownGroups returns the known groups in ascending order.
func (g *ChownTransitionGuard) KnownGroups() []int {
	return nil
}

// RegisterFile records one file with its owner, group and mode.
func (g *ChownTransitionGuard) RegisterFile(fileID string, owner, group int, mode uint32) (FileRecord, error) {
	return FileRecord{}, errNotImplemented
}

// Chown adjudicates one owner and group transition request.
func (g *ChownTransitionGuard) Chown(req ChownRequest) (ChownResult, error) {
	return ChownResult{}, errNotImplemented
}

// Stat returns one file record.
func (g *ChownTransitionGuard) Stat(fileID string) (FileRecord, bool) {
	return FileRecord{}, false
}

// Files returns all file records ordered by file identifier.
func (g *ChownTransitionGuard) Files() []FileRecord {
	return nil
}

// Stats reports file and identity counts plus identifier bit clears.
func (g *ChownTransitionGuard) Stats() ChownStats {
	return ChownStats{}
}

// Snapshot exports known groups, file records and the clear counter.
func (g *ChownTransitionGuard) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole guard state from a snapshot.
func (g *ChownTransitionGuard) Restore(data []byte) error {
	return errNotImplemented
}
