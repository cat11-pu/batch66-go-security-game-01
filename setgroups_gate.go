package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"math"
	"sort"
	"sync"
)

// Errors reported while preparing user namespaces and converting identifiers.
var (
	ErrInvalidRequest       = errors.New("invalid request")
	ErrNamespaceExists      = errors.New("namespace already exists")
	ErrNamespaceNotFound    = errors.New("namespace not found")
	ErrSetgroupsNotDisabled = errors.New("setgroups is still enabled")
	ErrSetgroupsLocked      = errors.New("setgroups disable marker is irreversible")
	ErrMapAlreadyWritten    = errors.New("identifier map already written")
	ErrMapBudget            = errors.New("identifier map budget exhausted")
	ErrInvalidMap           = errors.New("invalid identifier map")
	ErrProcessExists        = errors.New("process already registered")
	ErrBadSnapshot          = errors.New("malformed gate snapshot")
)

// OverflowID is returned when an identifier has no mapping in some layer.
const OverflowID uint32 = ^uint32(0)

// GateConfig bounds map ranges. A non-positive bound means no limit.
type GateConfig struct {
	MaxMapEntries  int
	MaxRangeLength uint32
}

// IDKind selects the identifier class used for a conversion.
type IDKind string

// Identifier classes.
const (
	KindUID IDKind = "uid"
	KindGID IDKind = "gid"
)

// IDMap is one half-open identifier range: Length identifiers starting at
// Inside inside the namespace map to the same count starting at Outside in the
// parent.
type IDMap struct {
	Inside  uint32
	Outside uint32
	Length  uint32
}

// Credential is the identifier pair a running process holds.
type Credential struct {
	UID uint32
	GID uint32
}

// Namespace describes one user namespace in the tree.
type Namespace struct {
	ID                string
	Parent            string
	SetgroupsDisabled bool
	UIDMapped         bool
	GIDMapped         bool
	Processes         int
}

// GateStats reports namespace and map occupancy.
type GateStats struct {
	Namespaces int
	UIDMaps    int
	GIDMaps    int
	Disabled   int
	Processes  int
}

// namespaceRecord is the mutable state of one namespace. The map slices are
// owned by the gate and are never handed out or stored from callers directly.
type namespaceRecord struct {
	ID       string
	Parent   string
	Disabled bool
	UID      []IDMap
	GID      []IDMap
}

// processRecord binds a registered process to the namespace it runs in.
type processRecord struct {
	NamespaceID string
	Cred        Credential
}

// gateData is the whole mutable gate state, replaced atomically by Restore.
type gateData struct {
	namespaces map[string]*namespaceRecord
	processes  map[string]*processRecord
}

func newGateData() *gateData {
	return &gateData{
		namespaces: make(map[string]*namespaceRecord),
		processes:  make(map[string]*processRecord),
	}
}

// SetgroupsGate owns user namespace records, the setgroups disable marker, gid
// and uid maps, and the credentials of processes running inside namespaces.
type SetgroupsGate struct {
	cfg  GateConfig
	mu   sync.Mutex
	data *gateData
}

// NewSetgroupsGate builds an empty namespace tree with the given bounds.
func NewSetgroupsGate(cfg GateConfig) *SetgroupsGate {
	return &SetgroupsGate{cfg: cfg, data: newGateData()}
}

// Config returns the bounds the gate was built with.
func (g *SetgroupsGate) Config() GateConfig {
	return g.cfg
}

// cloneMaps returns an independent copy of entries so caller slices and
// returned slices can never alias the gate's stored ranges.
func cloneMaps(entries []IDMap) []IDMap {
	if len(entries) == 0 {
		return nil
	}
	out := make([]IDMap, len(entries))
	copy(out, entries)
	return out
}

// exclusiveEnd returns the exclusive end (start+length) of a half-open range
// using 64-bit arithmetic so uint32 wraparound is detectable.
func exclusiveEnd(start, length uint32) uint64 {
	return uint64(start) + uint64(length)
}

// intervalsOverlap reports whether any two ranges overlap on the selected
// coordinate axis (inside or outside). Adjacent half-open ranges do not overlap.
func intervalsOverlap(entries []IDMap, useOutside bool) bool {
	type interval struct {
		start uint64
		end   uint64
	}
	intervals := make([]interval, len(entries))
	for i, entry := range entries {
		start := entry.Inside
		if useOutside {
			start = entry.Outside
		}
		intervals[i] = interval{start: uint64(start), end: exclusiveEnd(start, entry.Length)}
	}
	sort.Slice(intervals, func(i, j int) bool {
		if intervals[i].start != intervals[j].start {
			return intervals[i].start < intervals[j].start
		}
		return intervals[i].end < intervals[j].end
	})
	for i := 1; i < len(intervals); i++ {
		if intervals[i].start < intervals[i-1].end {
			return true
		}
	}
	return false
}

// validateMapStructure checks the shape and geometry of a candidate map:
// non-empty ranges with positive length, endpoints inside the uint32 space and
// no overlapping ranges on either axis. It never mutates gate state.
func validateMapStructure(entries []IDMap) error {
	for _, entry := range entries {
		if entry.Length == 0 {
			return ErrInvalidMap
		}
		if exclusiveEnd(entry.Inside, entry.Length) > uint64(math.MaxUint32)+1 {
			return ErrInvalidMap
		}
		if exclusiveEnd(entry.Outside, entry.Length) > uint64(math.MaxUint32)+1 {
			return ErrInvalidMap
		}
	}
	if intervalsOverlap(entries, false) || intervalsOverlap(entries, true) {
		return ErrInvalidMap
	}
	return nil
}

// validateMaps applies structural rules first and then the configured budgets.
// Every check is performed before any state is committed, so a rejected write
// can never leave a partial range set behind.
func validateMaps(entries []IDMap, cfg GateConfig) error {
	if len(entries) == 0 {
		return ErrInvalidMap
	}
	if err := validateMapStructure(entries); err != nil {
		return err
	}
	if cfg.MaxMapEntries > 0 && len(entries) > cfg.MaxMapEntries {
		return ErrMapBudget
	}
	if cfg.MaxRangeLength > 0 {
		for _, entry := range entries {
			if entry.Length > cfg.MaxRangeLength {
				return ErrMapBudget
			}
		}
	}
	return nil
}

// mapIDOnce converts one identifier through a single layer's ranges. It returns
// OverflowID and false when the identifier falls outside every range.
func mapIDOnce(id uint32, entries []IDMap) (uint32, bool) {
	for _, entry := range entries {
		if id >= entry.Inside && uint64(id-entry.Inside) < uint64(entry.Length) {
			offset := uint64(id - entry.Inside)
			return uint32(uint64(entry.Outside) + offset), true
		}
	}
	return OverflowID, false
}

func (g *SetgroupsGate) namespaceDTOLocked(rec *namespaceRecord) Namespace {
	processes := 0
	for _, proc := range g.data.processes {
		if proc.NamespaceID == rec.ID {
			processes++
		}
	}
	return Namespace{
		ID:                rec.ID,
		Parent:            rec.Parent,
		SetgroupsDisabled: rec.Disabled,
		UIDMapped:         len(rec.UID) > 0,
		GIDMapped:         len(rec.GID) > 0,
		Processes:         processes,
	}
}

// CreateNamespace registers a namespace under parentID. An empty parentID
// creates a namespace whose outside identifiers are host identifiers.
func (g *SetgroupsGate) CreateNamespace(nsID, parentID string) (Namespace, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if nsID == "" {
		return Namespace{}, ErrInvalidRequest
	}
	if _, exists := g.data.namespaces[nsID]; exists {
		return Namespace{}, ErrNamespaceExists
	}
	if parentID != "" {
		if _, ok := g.data.namespaces[parentID]; !ok {
			return Namespace{}, ErrNamespaceNotFound
		}
	}

	rec := &namespaceRecord{ID: nsID, Parent: parentID}
	g.data.namespaces[nsID] = rec
	return g.namespaceDTOLocked(rec), nil
}

// DisableSetgroups writes the irreversible setgroups disable marker.
func (g *SetgroupsGate) DisableSetgroups(nsID string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	rec, ok := g.data.namespaces[nsID]
	if !ok {
		return ErrNamespaceNotFound
	}
	rec.Disabled = true
	return nil
}

// EnableSetgroups requests that setgroups be enabled again. Once the disable
// marker has been written the request is refused; before the marker exists it
// is a successful no-op that leaves state unchanged.
func (g *SetgroupsGate) EnableSetgroups(nsID string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	rec, ok := g.data.namespaces[nsID]
	if !ok {
		return ErrNamespaceNotFound
	}
	if rec.Disabled {
		return ErrSetgroupsLocked
	}
	return nil
}

// SetgroupsDisabled reports whether the disable marker has been written.
func (g *SetgroupsGate) SetgroupsDisabled(nsID string) (bool, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	rec, ok := g.data.namespaces[nsID]
	if !ok {
		return false, ErrNamespaceNotFound
	}
	return rec.Disabled, nil
}

// WriteUIDMap installs the uid mapping of one namespace. UID maps do not
// require the setgroups marker and are independent of the gid map.
func (g *SetgroupsGate) WriteUIDMap(nsID string, entries []IDMap) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	rec, ok := g.data.namespaces[nsID]
	if !ok {
		return ErrNamespaceNotFound
	}
	if len(rec.UID) > 0 {
		return ErrMapAlreadyWritten
	}
	if err := validateMaps(entries, g.cfg); err != nil {
		return err
	}
	rec.UID = cloneMaps(entries)
	return nil
}

// WriteGIDMap installs the gid mapping of one namespace. It requires the
// setgroups disable marker to already be in place; the map can be written once
// and a rejected or invalid attempt never leaves partial ranges.
func (g *SetgroupsGate) WriteGIDMap(nsID string, entries []IDMap) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	rec, ok := g.data.namespaces[nsID]
	if !ok {
		return ErrNamespaceNotFound
	}
	if len(rec.GID) > 0 {
		return ErrMapAlreadyWritten
	}
	if !rec.Disabled {
		return ErrSetgroupsNotDisabled
	}
	if err := validateMaps(entries, g.cfg); err != nil {
		return err
	}
	rec.GID = cloneMaps(entries)
	return nil
}

// UIDMap returns the installed uid ranges.
func (g *SetgroupsGate) UIDMap(nsID string) ([]IDMap, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	rec, ok := g.data.namespaces[nsID]
	if !ok {
		return nil, ErrNamespaceNotFound
	}
	return cloneMaps(rec.UID), nil
}

// GIDMap returns the installed gid ranges.
func (g *SetgroupsGate) GIDMap(nsID string) ([]IDMap, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	rec, ok := g.data.namespaces[nsID]
	if !ok {
		return nil, ErrNamespaceNotFound
	}
	return cloneMaps(rec.GID), nil
}

// ToHost converts an identifier from inside a namespace to the host
// identifier, rolling through every parent namespace one layer at a time. Any
// layer without a covering range yields OverflowID and false; an intermediate
// value is never returned as the host identifier.
func (g *SetgroupsGate) ToHost(nsID string, id uint32, kind IDKind) (uint32, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	rec, ok := g.data.namespaces[nsID]
	if !ok {
		return OverflowID, false
	}
	// The overflow sentinel is reserved and must never be mapped back to a
	// host identifier, even if a range geometry happens to cover its value.
	if id == OverflowID {
		return OverflowID, false
	}

	current := id
	for {
		var entries []IDMap
		switch kind {
		case KindUID:
			entries = rec.UID
		case KindGID:
			entries = rec.GID
		default:
			return OverflowID, false
		}

		mapped, ok := mapIDOnce(current, entries)
		if !ok {
			return OverflowID, false
		}
		current = mapped

		if rec.Parent == "" {
			return current, true
		}
		parent, ok := g.data.namespaces[rec.Parent]
		if !ok {
			// The tree is always consistent through the public API; a broken
			// parent link means the isolation boundary cannot be traversed.
			return OverflowID, false
		}
		rec = parent
	}
}

// AddProcess registers a running process and its current credentials inside a
// namespace. Map writes never touch credentials already registered.
func (g *SetgroupsGate) AddProcess(nsID, pid string, cred Credential) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if _, ok := g.data.namespaces[nsID]; !ok {
		return ErrNamespaceNotFound
	}
	if _, exists := g.data.processes[pid]; exists {
		return ErrProcessExists
	}
	g.data.processes[pid] = &processRecord{NamespaceID: nsID, Cred: cred}
	return nil
}

// Credential returns the credentials a registered process holds.
func (g *SetgroupsGate) Credential(pid string) (Credential, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	proc, ok := g.data.processes[pid]
	if !ok {
		return Credential{}, false
	}
	return proc.Cred, true
}

// Namespace returns the current record of one namespace.
func (g *SetgroupsGate) Namespace(nsID string) (Namespace, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	rec, ok := g.data.namespaces[nsID]
	if !ok {
		return Namespace{}, ErrNamespaceNotFound
	}
	return g.namespaceDTOLocked(rec), nil
}

// Stats reports namespaces, written maps, disable markers and processes.
func (g *SetgroupsGate) Stats() GateStats {
	g.mu.Lock()
	defer g.mu.Unlock()

	stats := GateStats{
		Namespaces: len(g.data.namespaces),
		Processes:  len(g.data.processes),
	}
	for _, rec := range g.data.namespaces {
		if len(rec.UID) > 0 {
			stats.UIDMaps++
		}
		if len(rec.GID) > 0 {
			stats.GIDMaps++
		}
		if rec.Disabled {
			stats.Disabled++
		}
	}
	return stats
}

// Snapshot wire format: a magic line followed by one JSON payload. The magic
// makes unrecognized or truncated payloads distinguishable from real snapshots.
const (
	snapshotMagic   = "gsb-batch66-go-safety-sys-09-gate\n"
	snapshotFormat  = "gsb-setgroups-gate"
	snapshotVersion = 1
)

type snapshotPayload struct {
	Format     string              `json:"format"`
	Version    int                 `json:"version"`
	Config     GateConfig          `json:"config"`
	Namespaces []snapshotNamespace `json:"namespaces"`
	Processes  []snapshotProcess   `json:"processes"`
}

type snapshotNamespace struct {
	ID       string  `json:"id"`
	Parent   string  `json:"parent"`
	Disabled bool    `json:"disabled"`
	UID      []IDMap `json:"uid"`
	GID      []IDMap `json:"gid"`
}

type snapshotProcess struct {
	PID        string     `json:"pid"`
	Namespace  string     `json:"namespace"`
	Credential Credential `json:"credential"`
}

// Snapshot exports namespaces, markers, maps, processes and credentials.
func (g *SetgroupsGate) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	payload := snapshotPayload{
		Format:  snapshotFormat,
		Version: snapshotVersion,
		Config:  g.cfg,
	}

	nsIDs := make([]string, 0, len(g.data.namespaces))
	for id := range g.data.namespaces {
		nsIDs = append(nsIDs, id)
	}
	sort.Strings(nsIDs)
	for _, id := range nsIDs {
		rec := g.data.namespaces[id]
		payload.Namespaces = append(payload.Namespaces, snapshotNamespace{
			ID:       rec.ID,
			Parent:   rec.Parent,
			Disabled: rec.Disabled,
			UID:      cloneMaps(rec.UID),
			GID:      cloneMaps(rec.GID),
		})
	}

	pids := make([]string, 0, len(g.data.processes))
	for pid := range g.data.processes {
		pids = append(pids, pid)
	}
	sort.Strings(pids)
	for _, pid := range pids {
		proc := g.data.processes[pid]
		payload.Processes = append(payload.Processes, snapshotProcess{
			PID:        pid,
			Namespace:  proc.NamespaceID,
			Credential: proc.Cred,
		})
	}

	body, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	var buffer bytes.Buffer
	buffer.WriteString(snapshotMagic)
	buffer.Write(body)
	buffer.WriteByte('\n')
	return buffer.Bytes(), nil
}

// decodeSnapshot validates a decoded payload and builds a fresh gate state.
// It returns an error for any payload that cannot represent a consistent gate.
func decodeSnapshot(payload *snapshotPayload) (*gateData, error) {
	next := newGateData()

	seenNamespaces := make(map[string]bool)
	for _, ns := range payload.Namespaces {
		if ns.ID == "" {
			return nil, errors.New("snapshot namespace has empty id")
		}
		if seenNamespaces[ns.ID] {
			return nil, errors.New("snapshot has duplicate namespace")
		}
		seenNamespaces[ns.ID] = true
	}
	for _, ns := range payload.Namespaces {
		if ns.Parent != "" && !seenNamespaces[ns.Parent] {
			return nil, errors.New("snapshot namespace references missing parent")
		}
		// Structural invariants are re-checked so a corrupted snapshot cannot
		// reinstall overlapping or out-of-bounds isolation ranges.
		if err := validateMapStructure(ns.UID); err != nil {
			return nil, err
		}
		if err := validateMapStructure(ns.GID); err != nil {
			return nil, err
		}
		next.namespaces[ns.ID] = &namespaceRecord{
			ID:       ns.ID,
			Parent:   ns.Parent,
			Disabled: ns.Disabled,
			UID:      cloneMaps(ns.UID),
			GID:      cloneMaps(ns.GID),
		}
	}

	seenProcesses := make(map[string]bool)
	for _, proc := range payload.Processes {
		if proc.PID == "" {
			return nil, errors.New("snapshot process has empty pid")
		}
		if seenProcesses[proc.PID] {
			return nil, errors.New("snapshot has duplicate process")
		}
		if _, ok := next.namespaces[proc.Namespace]; !ok {
			return nil, errors.New("snapshot process references missing namespace")
		}
		seenProcesses[proc.PID] = true
		next.processes[proc.PID] = &processRecord{
			NamespaceID: proc.Namespace,
			Cred:        proc.Credential,
		}
	}
	return next, nil
}

// Restore replaces the whole gate state from a snapshot. Empty or
// unrecognizable payloads return ErrBadSnapshot and leave the live state
// untouched; validation completes before the state swap.
func (g *SetgroupsGate) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}
	if !bytes.HasPrefix(data, []byte(snapshotMagic)) {
		return ErrBadSnapshot
	}

	var payload snapshotPayload
	if err := json.Unmarshal(data[len(snapshotMagic):], &payload); err != nil {
		return ErrBadSnapshot
	}
	if payload.Format != snapshotFormat || payload.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	next, err := decodeSnapshot(&payload)
	if err != nil {
		return ErrBadSnapshot
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.data = next
	return nil
}
