package task

import (
	"encoding/json"
	"errors"
	"sort"
	"sync"
)

// Errors reported while admitting writes, freezing filesystems and mounting
// new filesystems.
var (
	ErrInvalidRequest   = errors.New("invalid request")
	ErrFSExists         = errors.New("filesystem already registered")
	ErrFSNotFound       = errors.New("filesystem not found")
	ErrWriteExists      = errors.New("write already registered")
	ErrWriteNotFound    = errors.New("write not found")
	ErrWriteNotAdmitted = errors.New("write is parked, not admitted")
	ErrWriteNotParked   = errors.New("write is not parked")
	ErrStaleGeneration  = errors.New("freeze generation is not outstanding")
	ErrFilesystemFrozen = errors.New("filesystem is not active")
	ErrMountExists      = errors.New("mount already present")
	ErrParkedBudget     = errors.New("parked write budget exhausted")
	ErrBadSnapshot      = errors.New("malformed freeze snapshot")
)

// FreezeConfig bounds parked writes for one filesystem. A non-positive bound
// means no limit.
type FreezeConfig struct {
	MaxParked int
}

// FreezeState is the admission state of one filesystem.
type FreezeState string

// Filesystem states.
const (
	FreezeActive   FreezeState = "active"
	FreezeFreezing FreezeState = "freezing"
	FreezeFrozen   FreezeState = "frozen"
	FreezeThawing  FreezeState = "thawing"
)

// Admission reports how one write was received.
type Admission struct {
	WriteID    string
	Admitted   bool
	Parked     bool
	Sequence   uint64
	Generation int
}

// FreezeStats reports filesystem, write and freeze counters.
type FreezeStats struct {
	Filesystems int
	FreezeCalls int
	ThawCalls   int
	Pending     int
	InFlight    int
	Released    int
	Canceled    int
	Mounts      int
}

const (
	snapshotMagic   = "gsb-batch66-go-safety-sys-10-fs-freeze-v1"
	snapshotVersion = 1
)

// writeStatus tracks the lifecycle of one write identifier inside a
// filesystem.
type writeStatus int

const (
	writeAdmitted writeStatus = iota
	writeParked
	writeFinished
	writeCanceled
)

// writeRecord is the per-write admission record. The sequence is the
// filesystem-local monotonic arrival sequence.
type writeRecord struct {
	id       string
	status   writeStatus
	sequence uint64
	gen      int
}

// fsAdmission is the full admission state of one registered filesystem.
// Every field is guarded by FsFreezeAdmission.mu.
type fsAdmission struct {
	id    string
	state FreezeState

	// depth is the nested freeze count; it always equals len(outstanding).
	depth       int
	outstanding map[int]struct{}
	// currentGen is the newest outstanding freeze generation stamped on
	// writes that park while the filesystem stays frozen.
	currentGen int

	// writeSeq is the monotonic per-filesystem arrival sequence allocator.
	writeSeq uint64
	writes   map[string]*writeRecord

	// inFlight holds admitted, unfinished write IDs in admission order.
	inFlight []string
	// parked holds entrance-parked write IDs in arrival order.
	parked []string

	mounts map[string]struct{}
}

// FsFreezeAdmission owns filesystem freeze counts, freeze generations, write
// admission sequences and mounts.
type FsFreezeAdmission struct {
	cfg FreezeConfig

	mu sync.Mutex

	// genSeq is the gate-global monotonic freeze generation allocator, so a
	// generation never belongs to two filesystems.
	genSeq int

	// counts holds the cumulative counters; gauge fields are recomputed by
	// Stats from the live per-filesystem state.
	counts FreezeStats

	fss map[string]*fsAdmission
}

// NewFsFreezeAdmission builds an empty admission gate with the given bounds.
func NewFsFreezeAdmission(cfg FreezeConfig) *FsFreezeAdmission {
	return &FsFreezeAdmission{
		cfg: cfg,
		fss: make(map[string]*fsAdmission),
	}
}

// Config returns the bounds the gate was built with.
func (g *FsFreezeAdmission) Config() FreezeConfig {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.cfg
}

// RegisterFS registers one filesystem in the active state.
func (g *FsFreezeAdmission) RegisterFS(fsID string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if fsID == "" {
		return ErrInvalidRequest
	}
	if _, exists := g.fss[fsID]; exists {
		return ErrFSExists
	}
	g.fss[fsID] = &fsAdmission{
		id:          fsID,
		state:       FreezeActive,
		outstanding: make(map[int]struct{}),
		writes:      make(map[string]*writeRecord),
		mounts:      make(map[string]struct{}),
	}
	return nil
}

// BeginWrite admits a write immediately when the filesystem is active and
// parks it at the entrance otherwise.
func (g *FsFreezeAdmission) BeginWrite(fsID, writeID string) (Admission, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	fs, ok := g.fss[fsID]
	if !ok {
		return Admission{}, ErrFSNotFound
	}
	if writeID == "" {
		return Admission{}, ErrInvalidRequest
	}
	if _, exists := fs.writes[writeID]; exists {
		return Admission{}, ErrWriteExists
	}

	// The arrival sequence is consumed only by an accepted write.
	sequence := fs.writeSeq + 1

	switch fs.state {
	case FreezeActive:
		fs.writeSeq = sequence
		fs.writes[writeID] = &writeRecord{
			id:       writeID,
			status:   writeAdmitted,
			sequence: sequence,
		}
		fs.inFlight = append(fs.inFlight, writeID)
		return Admission{
			WriteID:  writeID,
			Admitted: true,
			Parked:   false,
			Sequence: sequence,
		}, nil
	default:
		// Freezing, frozen (and defensively thawing): the freeze boundary
		// must hold at the entrance, so the write is parked, never admitted.
		if g.cfg.MaxParked > 0 && len(fs.parked) >= g.cfg.MaxParked {
			return Admission{}, ErrParkedBudget
		}
		fs.writeSeq = sequence
		generation := fs.currentGen
		fs.writes[writeID] = &writeRecord{
			id:       writeID,
			status:   writeParked,
			sequence: sequence,
			gen:      generation,
		}
		fs.parked = append(fs.parked, writeID)
		return Admission{
			WriteID:    writeID,
			Admitted:   false,
			Parked:     true,
			Sequence:   sequence,
			Generation: generation,
		}, nil
	}
}

// FinishWrite commits one admitted write. The removal of the write and the
// freezing-to-frozen transition of the last in-flight commit happen in the
// same critical section, i.e. at one sequence point.
func (g *FsFreezeAdmission) FinishWrite(fsID, writeID string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	fs, ok := g.fss[fsID]
	if !ok {
		return ErrFSNotFound
	}
	record, exists := fs.writes[writeID]
	if !exists {
		return ErrWriteNotFound
	}

	switch record.status {
	case writeParked:
		return ErrWriteNotAdmitted
	case writeFinished, writeCanceled:
		return ErrWriteNotFound
	case writeAdmitted:
		fs.inFlight = removeID(fs.inFlight, writeID)
		record.status = writeFinished

		// Sequence point: once the last write that entered before the freeze
		// commits, freeze completion is observable atomically. No caller can
		// observe an empty in-flight set while admission is still open.
		if fs.state == FreezeFreezing && len(fs.inFlight) == 0 {
			fs.state = FreezeFrozen
		}
		return nil
	default:
		return ErrWriteNotFound
	}
}

// CancelWrite cancels one parked write before it is released. Admitted
// in-flight writes cannot be cancelled through the parked-write path.
func (g *FsFreezeAdmission) CancelWrite(fsID, writeID string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	fs, ok := g.fss[fsID]
	if !ok {
		return ErrFSNotFound
	}
	record, exists := fs.writes[writeID]
	if !exists {
		return ErrWriteNotFound
	}

	switch record.status {
	case writeParked:
		fs.parked = removeID(fs.parked, writeID)
		record.status = writeCanceled
		g.counts.Canceled++
		return nil
	case writeAdmitted:
		return ErrWriteNotParked
	default:
		return ErrWriteNotFound
	}
}

// Freeze records one nested freeze request and returns its new generation.
func (g *FsFreezeAdmission) Freeze(fsID string) (int, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	fs, ok := g.fss[fsID]
	if !ok {
		return 0, ErrFSNotFound
	}

	g.genSeq++
	generation := g.genSeq
	fs.depth++
	fs.outstanding[generation] = struct{}{}
	fs.currentGen = generation
	g.counts.FreezeCalls++

	// With in-flight writes the freeze drains them first (freezing); without
	// them the filesystem is frozen immediately. Repeated freezes only deepen
	// the nesting and never release anything.
	if len(fs.inFlight) == 0 {
		fs.state = FreezeFrozen
	} else {
		fs.state = FreezeFreezing
	}
	return generation, nil
}

// Thaw retires one outstanding freeze generation. While the nested count stays
// positive only that layer is dropped; when the count reaches zero the
// filesystem thaws and parked writes are released in arrival order.
func (g *FsFreezeAdmission) Thaw(fsID string, generation int) ([]string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	fs, ok := g.fss[fsID]
	if !ok {
		return nil, ErrFSNotFound
	}
	if _, outstanding := fs.outstanding[generation]; !outstanding {
		// Unknown, already retired or owned by another filesystem: no state
		// or counter change, and the nested count never goes negative.
		return nil, ErrStaleGeneration
	}

	delete(fs.outstanding, generation)
	fs.depth--
	g.counts.ThawCalls++
	refreshCurrentGen(fs)

	if fs.depth > 0 {
		// Nested layers remain: stay under freeze isolation and release
		// nothing.
		return []string{}, nil
	}

	// Last layer retired: pass through thawing and back to active in the
	// same critical section, then release the parked queue verbatim.
	fs.state = FreezeThawing

	released := make([]string, len(fs.parked))
	copy(released, fs.parked)
	for _, writeID := range fs.parked {
		fs.writes[writeID].status = writeAdmitted
	}
	fs.inFlight = append(fs.inFlight, fs.parked...)
	fs.parked = nil
	g.counts.Released += len(released)

	fs.state = FreezeActive
	return released, nil
}

// State returns the admission state of one filesystem.
func (g *FsFreezeAdmission) State(fsID string) (FreezeState, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	fs, ok := g.fss[fsID]
	if !ok {
		return "", ErrFSNotFound
	}
	return fs.state, nil
}

// Pending returns parked write identifiers in arrival order.
func (g *FsFreezeAdmission) Pending(fsID string) ([]string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	fs, ok := g.fss[fsID]
	if !ok {
		return nil, ErrFSNotFound
	}
	return append([]string(nil), fs.parked...), nil
}

// InFlight returns admitted but unfinished write identifiers in admission
// order.
func (g *FsFreezeAdmission) InFlight(fsID string) ([]string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	fs, ok := g.fss[fsID]
	if !ok {
		return nil, ErrFSNotFound
	}
	return append([]string(nil), fs.inFlight...), nil
}

// Mount adds a mount while the filesystem is active.
func (g *FsFreezeAdmission) Mount(fsID, mountID string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	fs, ok := g.fss[fsID]
	if !ok {
		return ErrFSNotFound
	}
	if mountID == "" {
		return ErrInvalidRequest
	}
	if fs.state != FreezeActive {
		return ErrFilesystemFrozen
	}
	if _, exists := fs.mounts[mountID]; exists {
		return ErrMountExists
	}
	fs.mounts[mountID] = struct{}{}
	return nil
}

// Stats reports filesystems, freeze and write counters.
func (g *FsFreezeAdmission) Stats() FreezeStats {
	g.mu.Lock()
	defer g.mu.Unlock()

	stats := g.counts
	stats.Filesystems = len(g.fss)
	pending := 0
	inFlight := 0
	mounts := 0
	for _, fs := range g.fss {
		pending += len(fs.parked)
		inFlight += len(fs.inFlight)
		mounts += len(fs.mounts)
	}
	stats.Pending = pending
	stats.InFlight = inFlight
	stats.Mounts = mounts
	return stats
}

// snapshotFile is the versioned, self-describing snapshot payload.
type snapshotFile struct {
	Magic   string       `json:"magic"`
	Version int          `json:"version"`
	Config  FreezeConfig `json:"config"`
	GenSeq  int          `json:"gen_seq"`
	Counts  FreezeStats  `json:"counts"`
	FSs     []fsSnapshot `json:"fss"`
}

type fsSnapshot struct {
	ID          string          `json:"id"`
	State       FreezeState     `json:"state"`
	Depth       int             `json:"depth"`
	Outstanding []int           `json:"outstanding"`
	CurrentGen  int             `json:"current_gen"`
	WriteSeq    uint64          `json:"write_seq"`
	InFlight    []string        `json:"in_flight"`
	Parked      []string        `json:"parked"`
	Mounts      []string        `json:"mounts"`
	Writes      []writeSnapshot `json:"writes"`
}

type writeSnapshot struct {
	ID       string `json:"id"`
	Status   string `json:"status"`
	Sequence uint64 `json:"sequence"`
	Gen      int    `json:"gen"`
}

// Snapshot exports counts, outstanding generations, parked order, in-flight
// writes and mounts.
func (g *FsFreezeAdmission) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	snap := snapshotFile{
		Magic:   snapshotMagic,
		Version: snapshotVersion,
		Config:  g.cfg,
		GenSeq:  g.genSeq,
		Counts:  g.counts,
	}

	fsIDs := make([]string, 0, len(g.fss))
	for fsID := range g.fss {
		fsIDs = append(fsIDs, fsID)
	}
	sort.Strings(fsIDs)

	for _, fsID := range fsIDs {
		fs := g.fss[fsID]
		entry := fsSnapshot{
			ID:         fs.id,
			State:      fs.state,
			Depth:      fs.depth,
			CurrentGen: fs.currentGen,
			WriteSeq:   fs.writeSeq,
			InFlight:   append([]string(nil), fs.inFlight...),
			Parked:     append([]string(nil), fs.parked...),
			Mounts:     sortedStringSet(fs.mounts),
		}
		entry.Outstanding = sortedIntSet(fs.outstanding)

		writeIDs := make([]string, 0, len(fs.writes))
		for writeID := range fs.writes {
			writeIDs = append(writeIDs, writeID)
		}
		sort.Strings(writeIDs)
		for _, writeID := range writeIDs {
			record := fs.writes[writeID]
			entry.Writes = append(entry.Writes, writeSnapshot{
				ID:       record.id,
				Status:   writeStatusName(record.status),
				Sequence: record.sequence,
				Gen:      record.gen,
			})
		}
		snap.FSs = append(snap.FSs, entry)
	}

	data, err := json.Marshal(snap)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the whole admission state from a snapshot. Any empty or
// unrecognizable payload is rejected with ErrBadSnapshot and leaves the
// current state untouched.
func (g *FsFreezeAdmission) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var snap snapshotFile
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if err := validateSnapshot(&snap); err != nil {
		return err
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	fss := make(map[string]*fsAdmission, len(snap.FSs))
	for _, entry := range snap.FSs {
		fs := &fsAdmission{
			id:          entry.ID,
			state:       entry.State,
			depth:       entry.Depth,
			outstanding: make(map[int]struct{}, len(entry.Outstanding)),
			currentGen:  entry.CurrentGen,
			writeSeq:    entry.WriteSeq,
			inFlight:    append([]string(nil), entry.InFlight...),
			parked:      append([]string(nil), entry.Parked...),
			mounts:      make(map[string]struct{}, len(entry.Mounts)),
			writes:      make(map[string]*writeRecord, len(entry.Writes)),
		}
		for _, generation := range entry.Outstanding {
			fs.outstanding[generation] = struct{}{}
		}
		for _, mountID := range entry.Mounts {
			fs.mounts[mountID] = struct{}{}
		}
		for _, item := range entry.Writes {
			status, _ := parseWriteStatus(item.Status)
			fs.writes[item.ID] = &writeRecord{
				id:       item.ID,
				status:   status,
				sequence: item.Sequence,
				gen:      item.Gen,
			}
		}
		fss[entry.ID] = fs
	}

	g.fss = fss
	g.genSeq = snap.GenSeq
	g.cfg = snap.Config
	g.counts = FreezeStats{
		FreezeCalls: snap.Counts.FreezeCalls,
		ThawCalls:   snap.Counts.ThawCalls,
		Released:    snap.Counts.Released,
		Canceled:    snap.Counts.Canceled,
	}
	return nil
}

// validateSnapshot checks the payload shape and internal invariants before
// any live state is replaced.
func validateSnapshot(snap *snapshotFile) error {
	if snap.Magic != snapshotMagic || snap.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	if snap.GenSeq < 0 ||
		snap.Counts.Filesystems < 0 || snap.Counts.FreezeCalls < 0 ||
		snap.Counts.ThawCalls < 0 || snap.Counts.Pending < 0 ||
		snap.Counts.InFlight < 0 || snap.Counts.Released < 0 ||
		snap.Counts.Canceled < 0 || snap.Counts.Mounts < 0 {
		return ErrBadSnapshot
	}

	seenFS := make(map[string]struct{}, len(snap.FSs))
	for _, fs := range snap.FSs {
		if fs.ID == "" {
			return ErrBadSnapshot
		}
		if _, duplicate := seenFS[fs.ID]; duplicate {
			return ErrBadSnapshot
		}
		seenFS[fs.ID] = struct{}{}

		switch fs.State {
		case FreezeActive, FreezeFreezing, FreezeFrozen:
		default:
			// thawing is only ever an in-critical-section transition and is
			// never persisted by this implementation.
			return ErrBadSnapshot
		}
		if fs.Depth < 0 || fs.Depth != len(fs.Outstanding) {
			return ErrBadSnapshot
		}

		seenGeneration := make(map[int]struct{}, len(fs.Outstanding))
		maxGeneration := 0
		for _, generation := range fs.Outstanding {
			if generation <= 0 || generation > snap.GenSeq {
				return ErrBadSnapshot
			}
			if _, duplicate := seenGeneration[generation]; duplicate {
				return ErrBadSnapshot
			}
			seenGeneration[generation] = struct{}{}
			if generation > maxGeneration {
				maxGeneration = generation
			}
		}
		if fs.Depth == 0 {
			if fs.State != FreezeActive || fs.CurrentGen != 0 {
				return ErrBadSnapshot
			}
		} else {
			if fs.State == FreezeActive || fs.CurrentGen != maxGeneration {
				return ErrBadSnapshot
			}
		}

		if !uniqueNonEmptyIDs(fs.InFlight) || !uniqueNonEmptyIDs(fs.Parked) ||
			!uniqueNonEmptyIDs(fs.Mounts) {
			return ErrBadSnapshot
		}

		writeStatusByID := make(map[string]writeStatus, len(fs.Writes))
		seenWrite := make(map[string]struct{}, len(fs.Writes))
		for _, write := range fs.Writes {
			if write.ID == "" || write.Sequence == 0 || write.Gen < 0 || write.Sequence > fs.WriteSeq {
				return ErrBadSnapshot
			}
			status, ok := parseWriteStatus(write.Status)
			if !ok {
				return ErrBadSnapshot
			}
			if _, duplicate := seenWrite[write.ID]; duplicate {
				return ErrBadSnapshot
			}
			seenWrite[write.ID] = struct{}{}
			writeStatusByID[write.ID] = status
		}

		for _, writeID := range fs.InFlight {
			if writeStatusByID[writeID] != writeAdmitted {
				return ErrBadSnapshot
			}
		}
		for _, writeID := range fs.Parked {
			if writeStatusByID[writeID] != writeParked {
				return ErrBadSnapshot
			}
		}
		for _, write := range fs.Writes {
			switch writeStatusByID[write.ID] {
			case writeAdmitted:
				if !containsID(fs.InFlight, write.ID) {
					return ErrBadSnapshot
				}
			case writeParked:
				if !containsID(fs.Parked, write.ID) {
					return ErrBadSnapshot
				}
			}
		}
	}
	return nil
}

func refreshCurrentGen(fs *fsAdmission) {
	current := 0
	for generation := range fs.outstanding {
		if generation > current {
			current = generation
		}
	}
	fs.currentGen = current
}

func removeID(ids []string, target string) []string {
	for index, id := range ids {
		if id == target {
			return append(ids[:index], ids[index+1:]...)
		}
	}
	return ids
}

func containsID(ids []string, target string) bool {
	for _, id := range ids {
		if id == target {
			return true
		}
	}
	return false
}

func uniqueNonEmptyIDs(ids []string) bool {
	seen := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		if id == "" {
			return false
		}
		if _, duplicate := seen[id]; duplicate {
			return false
		}
		seen[id] = struct{}{}
	}
	return true
}

func sortedStringSet(set map[string]struct{}) []string {
	values := make([]string, 0, len(set))
	for value := range set {
		values = append(values, value)
	}
	sort.Strings(values)
	return values
}

func sortedIntSet(set map[int]struct{}) []int {
	values := make([]int, 0, len(set))
	for value := range set {
		values = append(values, value)
	}
	sort.Ints(values)
	return values
}

func writeStatusName(status writeStatus) string {
	switch status {
	case writeAdmitted:
		return "admitted"
	case writeParked:
		return "parked"
	case writeFinished:
		return "finished"
	case writeCanceled:
		return "canceled"
	default:
		return "unknown"
	}
}

func parseWriteStatus(name string) (writeStatus, bool) {
	switch name {
	case "admitted":
		return writeAdmitted, true
	case "parked":
		return writeParked, true
	case "finished":
		return writeFinished, true
	case "canceled":
		return writeCanceled, true
	default:
		return writeAdmitted, false
	}
}
