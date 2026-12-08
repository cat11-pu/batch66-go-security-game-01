package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
)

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

const (
	snapshotFormat  = "gsb/batch66-go-safety-sys-12/unlinked-space-tally"
	snapshotVersion = 1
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

type inodeRecord struct {
	ID       InodeID `json:"id"`
	Path     string  `json:"path"`
	Blocks   int     `json:"blocks"`
	Links    int     `json:"links"`
	OpenRefs int     `json:"open_refs"`
	Unlinked bool    `json:"unlinked"`
	Released bool    `json:"released"`
}

type handleRecord struct {
	ID     FileHandle `json:"id"`
	Inode  InodeID    `json:"inode"`
	Closed bool       `json:"closed"`
}

type snapshotData struct {
	Format         string             `json:"format"`
	Version        int                `json:"version"`
	Config         TallyConfig        `json:"config"`
	NextInode      InodeID            `json:"next_inode"`
	NextHandle     FileHandle         `json:"next_handle"`
	ReleasedBlocks int                `json:"released_blocks"`
	Stats          SpaceStats         `json:"stats"`
	LedgerOrder    []InodeID          `json:"ledger_order"`
	Inodes         []inodeRecord      `json:"inodes"`
	Paths          map[string]InodeID `json:"paths"`
	Handles        []handleRecord     `json:"handles"`
}

// UnlinkedSpaceTally owns directory entries, open references and the ledger of
// unlinked inodes for one file system.
type UnlinkedSpaceTally struct {
	cfg            TallyConfig
	mu             sync.Mutex
	nextInode      InodeID
	nextHandle     FileHandle
	releasedBlocks int
	ledgerOrder    []InodeID
	inodes         map[InodeID]*inodeRecord
	paths          map[string]InodeID
	handles        map[FileHandle]*handleRecord
}

// NewUnlinkedSpaceTally builds an empty tally with the given bounds.
func NewUnlinkedSpaceTally(cfg TallyConfig) *UnlinkedSpaceTally {
	return &UnlinkedSpaceTally{
		cfg:        cfg,
		nextInode:  1,
		nextHandle: 1,
		inodes:     make(map[InodeID]*inodeRecord),
		paths:      make(map[string]InodeID),
		handles:    make(map[FileHandle]*handleRecord),
	}
}

// Config returns the bounds the tally was built with.
func (t *UnlinkedSpaceTally) Config() TallyConfig {
	return t.cfg
}

// CreateFile creates a linked file with the given path and block count.
func (t *UnlinkedSpaceTally) CreateFile(path string, blocks int) (InodeID, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	if strings.TrimSpace(path) == "" {
		return 0, ErrInvalidRequest
	}
	if blocks <= 0 {
		return 0, ErrInvalidRequest
	}
	if blocks > t.cfg.MaxBlocksPerFile {
		return 0, ErrBlockBudget
	}
	if _, exists := t.paths[path]; exists {
		return 0, ErrPathExists
	}

	inode := t.nextInode
	t.nextInode++
	t.inodes[inode] = &inodeRecord{
		ID:     inode,
		Path:   path,
		Blocks: blocks,
		Links:  1,
	}
	t.paths[path] = inode
	return inode, nil
}

// Open returns a new handle for the file at path.
func (t *UnlinkedSpaceTally) Open(path string) (FileHandle, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	inode, exists := t.paths[path]
	if !exists {
		return 0, ErrPathNotFound
	}
	record, ok := t.inodes[inode]
	if !ok || record.Released || record.Unlinked {
		return 0, ErrPathNotFound
	}

	handle := t.nextHandle
	t.nextHandle++
	t.handles[handle] = &handleRecord{ID: handle, Inode: inode}
	record.OpenRefs++
	return handle, nil
}

// Write adds blocks to the file behind handle.
func (t *UnlinkedSpaceTally) Write(handle FileHandle, blocks int) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	openHandle, err := t.activeHandleLocked(handle)
	if err != nil {
		return err
	}
	record, ok := t.inodes[openHandle.Inode]
	if !ok || record.Released {
		return ErrHandleClosed
	}
	if blocks <= 0 {
		return ErrInvalidRequest
	}
	if record.Blocks > t.cfg.MaxBlocksPerFile || blocks > t.cfg.MaxBlocksPerFile-record.Blocks {
		return ErrBlockBudget
	}

	record.Blocks += blocks
	return nil
}

// Close drops one open reference behind handle. Closing the final reference
// returns the inode's blocks in the same critical section.
func (t *UnlinkedSpaceTally) Close(handle FileHandle) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	record, ok := t.handles[handle]
	if !ok {
		return ErrUnknownHandle
	}
	if record.Closed {
		return ErrHandleClosed
	}
	record.Closed = true

	inode, ok := t.inodes[record.Inode]
	if !ok || inode.Released {
		return ErrHandleClosed
	}
	if inode.OpenRefs > 0 {
		inode.OpenRefs--
	}
	if inode.OpenRefs == 0 {
		t.releaseInodeLocked(inode)
	}
	return nil
}

// Unlink removes the directory entry at path. Blocks of a still open file stay
// counted and move to the unlinked ledger.
func (t *UnlinkedSpaceTally) Unlink(path string) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	inodeID, exists := t.paths[path]
	if !exists {
		return ErrPathNotFound
	}
	inode, ok := t.inodes[inodeID]
	if !ok || inode.Released || inode.Unlinked {
		return ErrPathNotFound
	}

	alreadyLedgered := t.ledgerIndexLocked(inodeID) >= 0
	if inode.OpenRefs > 0 && !alreadyLedgered && len(t.ledgerOrder) >= t.cfg.MaxUnlinkedEntries {
		return ErrLedgerFull
	}

	delete(t.paths, path)
	inode.Links = 0
	inode.Unlinked = true

	if inode.OpenRefs > 0 {
		if !alreadyLedgered {
			t.ledgerOrder = append(t.ledgerOrder, inodeID)
		}
	} else {
		t.releaseInodeLocked(inode)
	}
	return nil
}

// Link attaches a new directory entry to an unlinked inode before its last
// reference is closed.
func (t *UnlinkedSpaceTally) Link(path string, inodeID InodeID) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	if strings.TrimSpace(path) == "" {
		return ErrInvalidRequest
	}
	inode, ok := t.inodes[inodeID]
	if !ok {
		return ErrInodeNotFound
	}
	if inode.Released {
		return ErrInodeReleased
	}
	if _, exists := t.paths[path]; exists {
		return ErrPathExists
	}
	if !inode.Unlinked || inode.Links != 0 {
		return ErrInvalidRequest
	}

	t.paths[path] = inodeID
	inode.Path = path
	inode.Links = 1
	inode.Unlinked = false
	t.removeLedgerLocked(inodeID)
	return nil
}

// FileInfo reports the state of one inode.
func (t *UnlinkedSpaceTally) FileInfo(inodeID InodeID) (FileInfo, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()

	record, ok := t.inodes[inodeID]
	if !ok || record.Released {
		return FileInfo{}, false
	}
	return FileInfo{
		Inode:    record.ID,
		Path:     record.Path,
		Blocks:   record.Blocks,
		Links:    record.Links,
		OpenRefs: record.OpenRefs,
		Unlinked: record.Unlinked,
	}, true
}

// UnlinkedLedger returns the ledger lines in registration order.
func (t *UnlinkedSpaceTally) UnlinkedLedger() []UnlinkedEntry {
	t.mu.Lock()
	defer t.mu.Unlock()

	ledger := make([]UnlinkedEntry, 0, len(t.ledgerOrder))
	for _, inodeID := range t.ledgerOrder {
		record := t.inodes[inodeID]
		ledger = append(ledger, UnlinkedEntry{
			Inode:  inodeID,
			Path:   record.Path,
			Blocks: record.Blocks,
		})
	}
	return ledger
}

// Stats reports used blocks, unlinked blocks, live files, open handles,
// ledger entries and blocks returned so far.
func (t *UnlinkedSpaceTally) Stats() SpaceStats {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.statsLocked()
}

// Snapshot exports directory entries, the ledger, handles and counters.
func (t *UnlinkedSpaceTally) Snapshot() ([]byte, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	snapshot := snapshotData{
		Format:         snapshotFormat,
		Version:        snapshotVersion,
		Config:         t.cfg,
		NextInode:      t.nextInode,
		NextHandle:     t.nextHandle,
		ReleasedBlocks: t.releasedBlocks,
		Stats:          t.statsLocked(),
		LedgerOrder:    append([]InodeID(nil), t.ledgerOrder...),
		Inodes:         make([]inodeRecord, 0, len(t.inodes)),
		Paths:          make(map[string]InodeID, len(t.paths)),
		Handles:        make([]handleRecord, 0, len(t.handles)),
	}

	for _, record := range t.inodes {
		snapshot.Inodes = append(snapshot.Inodes, *record)
	}
	sort.Slice(snapshot.Inodes, func(i, j int) bool {
		return snapshot.Inodes[i].ID < snapshot.Inodes[j].ID
	})

	for path, inodeID := range t.paths {
		snapshot.Paths[path] = inodeID
	}

	for _, record := range t.handles {
		snapshot.Handles = append(snapshot.Handles, *record)
	}
	sort.Slice(snapshot.Handles, func(i, j int) bool {
		return snapshot.Handles[i].ID < snapshot.Handles[j].ID
	})

	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, fmt.Errorf("encode unlinked space tally snapshot: %w", err)
	}
	return data, nil
}

// Restore replaces the whole tally state from a snapshot. A malformed or
// unrecognized snapshot leaves the current state untouched.
func (t *UnlinkedSpaceTally) Restore(data []byte) error {
	snapshot, err := decodeSnapshot(data)
	if err != nil {
		return err
	}

	t.mu.Lock()
	defer t.mu.Unlock()

	t.nextInode = snapshot.NextInode
	t.nextHandle = snapshot.NextHandle
	t.releasedBlocks = snapshot.ReleasedBlocks
	t.ledgerOrder = append([]InodeID(nil), snapshot.LedgerOrder...)
	t.inodes = make(map[InodeID]*inodeRecord, len(snapshot.Inodes))
	for i := range snapshot.Inodes {
		record := snapshot.Inodes[i]
		t.inodes[record.ID] = &record
	}
	t.paths = make(map[string]InodeID, len(snapshot.Paths))
	for path, inodeID := range snapshot.Paths {
		t.paths[path] = inodeID
	}
	t.handles = make(map[FileHandle]*handleRecord, len(snapshot.Handles))
	for i := range snapshot.Handles {
		record := snapshot.Handles[i]
		t.handles[record.ID] = &record
	}
	return nil
}

func (t *UnlinkedSpaceTally) activeHandleLocked(handle FileHandle) (*handleRecord, error) {
	record, exists := t.handles[handle]
	if !exists {
		return nil, ErrUnknownHandle
	}
	if record.Closed {
		return nil, ErrHandleClosed
	}
	return record, nil
}

func (t *UnlinkedSpaceTally) statsLocked() SpaceStats {
	stats := SpaceStats{UnlinkedEntries: len(t.ledgerOrder)}
	activeHandles := 0

	for _, record := range t.inodes {
		if record.Released {
			continue
		}
		stats.UsedBlocks += record.Blocks
		stats.LiveFiles++
	}
	for _, inodeID := range t.ledgerOrder {
		if record, exists := t.inodes[inodeID]; exists && !record.Released && record.Unlinked {
			stats.UnlinkedBlocks += record.Blocks
		}
	}
	for _, record := range t.handles {
		if !record.Closed {
			activeHandles++
		}
	}

	stats.OpenHandles = activeHandles
	stats.ReleasedBlocks = t.releasedBlocks
	return stats
}

func (t *UnlinkedSpaceTally) ledgerIndexLocked(inodeID InodeID) int {
	for index, registered := range t.ledgerOrder {
		if registered == inodeID {
			return index
		}
	}
	return -1
}

func (t *UnlinkedSpaceTally) removeLedgerLocked(inodeID InodeID) {
	index := t.ledgerIndexLocked(inodeID)
	if index < 0 {
		return
	}
	t.ledgerOrder = append(t.ledgerOrder[:index], t.ledgerOrder[index+1:]...)
}

func (t *UnlinkedSpaceTally) releaseInodeLocked(record *inodeRecord) {
	if record.Unlinked {
		t.removeLedgerLocked(record.ID)
	}
	if t.paths[record.Path] == record.ID {
		delete(t.paths, record.Path)
	}
	t.releasedBlocks += record.Blocks
	record.Released = true
	record.Unlinked = false
	record.Links = 0
	record.OpenRefs = 0
}

func decodeSnapshot(data []byte) (*snapshotData, error) {
	if len(data) == 0 {
		return nil, ErrBadSnapshot
	}

	var snapshot snapshotData
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	if snapshot.Format != snapshotFormat || snapshot.Version != snapshotVersion {
		return nil, ErrBadSnapshot
	}
	if snapshot.NextInode == 0 || snapshot.NextHandle == 0 || snapshot.ReleasedBlocks < 0 {
		return nil, ErrBadSnapshot
	}

	inodes := make(map[InodeID]*inodeRecord, len(snapshot.Inodes))
	var maxInode InodeID
	for i := range snapshot.Inodes {
		record := &snapshot.Inodes[i]
		if record.ID == 0 || record.ID >= snapshot.NextInode ||
			record.Blocks < 0 || record.Links < 0 || record.OpenRefs < 0 {
			return nil, ErrBadSnapshot
		}
		if _, exists := inodes[record.ID]; exists {
			return nil, ErrBadSnapshot
		}
		inodes[record.ID] = record
		if record.ID > maxInode {
			maxInode = record.ID
		}
	}
	if (len(snapshot.Inodes) == 0 && snapshot.NextInode != 1) ||
		(len(snapshot.Inodes) > 0 && maxInode+1 != snapshot.NextInode) {
		return nil, ErrBadSnapshot
	}

	for path, inodeID := range snapshot.Paths {
		if strings.TrimSpace(path) == "" {
			return nil, ErrBadSnapshot
		}
		record, exists := inodes[inodeID]
		if !exists || record.Released || record.Unlinked || record.Links != 1 || record.Path != path {
			return nil, ErrBadSnapshot
		}
	}

	ledger := make(map[InodeID]struct{}, len(snapshot.LedgerOrder))
	unlinkedBlocks := 0
	for _, inodeID := range snapshot.LedgerOrder {
		if _, duplicate := ledger[inodeID]; duplicate {
			return nil, ErrBadSnapshot
		}
		record, exists := inodes[inodeID]
		if !exists || record.Released || !record.Unlinked || record.Links != 0 {
			return nil, ErrBadSnapshot
		}
		ledger[inodeID] = struct{}{}
		unlinkedBlocks += record.Blocks
	}

	handles := make(map[FileHandle]*handleRecord, len(snapshot.Handles))
	activeRefs := make(map[InodeID]int, len(inodes))
	activeHandles := 0
	var maxHandle FileHandle
	for i := range snapshot.Handles {
		record := &snapshot.Handles[i]
		if record.ID == 0 || record.ID >= snapshot.NextHandle {
			return nil, ErrBadSnapshot
		}
		if _, duplicate := handles[record.ID]; duplicate {
			return nil, ErrBadSnapshot
		}
		if _, exists := inodes[record.Inode]; !exists {
			return nil, ErrBadSnapshot
		}
		handles[record.ID] = record
		if !record.Closed {
			activeRefs[record.Inode]++
			activeHandles++
		}
		if record.ID > maxHandle {
			maxHandle = record.ID
		}
	}
	if (len(snapshot.Handles) == 0 && snapshot.NextHandle != 1) ||
		(len(snapshot.Handles) > 0 && maxHandle+1 != snapshot.NextHandle) {
		return nil, ErrBadSnapshot
	}
	for inodeID, record := range inodes {
		if record.OpenRefs != activeRefs[inodeID] {
			return nil, ErrBadSnapshot
		}
	}

	usedBlocks := 0
	liveFiles := 0
	for _, record := range inodes {
		if record.Released {
			continue
		}
		usedBlocks += record.Blocks
		liveFiles++
	}
	expectedStats := SpaceStats{
		UsedBlocks:      usedBlocks,
		UnlinkedBlocks:  unlinkedBlocks,
		LiveFiles:       liveFiles,
		OpenHandles:     activeHandles,
		UnlinkedEntries: len(snapshot.LedgerOrder),
		ReleasedBlocks:  snapshot.ReleasedBlocks,
	}
	if snapshot.Stats != expectedStats {
		return nil, ErrBadSnapshot
	}

	return &snapshot, nil
}
