package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while creating, opening, unlinking and relinking files and
// while restoring a space tally snapshot.
var (
	ErrInvalidRequest = errors.New("invalid request")
	ErrPathExists     = errors.New("path already exists")
	ErrPathNotFound   = errors.New("path not found")
	ErrInodeNotFound  = errors.New("inode not found")
	ErrInodeReleased  = errors.New("inode already released")
	ErrUnknownHandle  = errors.New("unknown handle")
	ErrHandleClosed   = errors.New("handle closed")
	ErrLedgerFull     = errors.New("unlinked ledger full")
	ErrBlockBudget    = errors.New("block budget exceeded")
	ErrBadSnapshot    = errors.New("malformed space tally snapshot")
)

// TallyConfig carries the bound on unlinked ledger entries and the bound on
// blocks owned by one file.
type TallyConfig struct {
	MaxUnlinkedEntries int
	MaxBlocksPerFile   int
}

// InodeID identifies one file independently of its directory entry.
type InodeID uint64

// FileHandle identifies one open reference to a file.
type FileHandle uint64

// FileInfo describes one inode as seen by the tally.
type FileInfo struct {
	Inode    InodeID
	Path     string
	Blocks   int
	Links    int
	OpenRefs int
	Unlinked bool
}

// UnlinkedEntry is one ledger line for an unlinked inode whose blocks are
// still counted as used space.
type UnlinkedEntry struct {
	Inode  InodeID
	Path   string
	Blocks int
}

// SpaceStats reports the current space accounting of the tally.
type SpaceStats struct {
	UsedBlocks      int
	UnlinkedBlocks  int
	LiveFiles       int
	OpenHandles     int
	UnlinkedEntries int
	ReleasedBlocks  int
}

// UnlinkedSpaceTally owns directory entries, open references and the ledger of
// unlinked inodes for one file system.
type UnlinkedSpaceTally struct {
	cfg TallyConfig
	mu  sync.Mutex
}

// NewUnlinkedSpaceTally builds an empty tally with the given bounds.
func NewUnlinkedSpaceTally(cfg TallyConfig) *UnlinkedSpaceTally {
	return &UnlinkedSpaceTally{cfg: cfg}
}

// Config returns the bounds the tally was built with.
func (t *UnlinkedSpaceTally) Config() TallyConfig {
	return t.cfg
}

// CreateFile creates a linked file with the given path and block count.
func (t *UnlinkedSpaceTally) CreateFile(path string, blocks int) (InodeID, error) {
	return 0, errNotImplemented
}

// Open returns a new handle for the file at path.
func (t *UnlinkedSpaceTally) Open(path string) (FileHandle, error) {
	return 0, errNotImplemented
}

// Write adds blocks to the file behind handle.
func (t *UnlinkedSpaceTally) Write(handle FileHandle, blocks int) error {
	return errNotImplemented
}

// Close drops one open reference behind handle.
func (t *UnlinkedSpaceTally) Close(handle FileHandle) error {
	return errNotImplemented
}

// Unlink removes the directory entry at path. Blocks of a still open file stay
// counted and move to the unlinked ledger.
func (t *UnlinkedSpaceTally) Unlink(path string) error {
	return errNotImplemented
}

// Link attaches a new directory entry to an unlinked inode before its last
// reference is closed.
func (t *UnlinkedSpaceTally) Link(path string, inode InodeID) error {
	return errNotImplemented
}

// FileInfo reports the state of one inode.
func (t *UnlinkedSpaceTally) FileInfo(inode InodeID) (FileInfo, bool) {
	return FileInfo{}, false
}

// UnlinkedLedger returns the ledger lines in registration order.
func (t *UnlinkedSpaceTally) UnlinkedLedger() []UnlinkedEntry {
	return nil
}

// Stats reports used blocks, unlinked blocks, live files, open handles,
// ledger entries and blocks returned so far.
func (t *UnlinkedSpaceTally) Stats() SpaceStats {
	return SpaceStats{}
}

// Snapshot exports directory entries, the ledger, handles and counters.
func (t *UnlinkedSpaceTally) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole tally state from a snapshot.
func (t *UnlinkedSpaceTally) Restore(data []byte) error {
	return errNotImplemented
}
