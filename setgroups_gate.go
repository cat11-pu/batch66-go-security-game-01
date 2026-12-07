package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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

// SetgroupsGate owns user namespace records, the setgroups disable marker, gid
// and uid maps, and the credentials of processes running inside namespaces.
type SetgroupsGate struct {
	cfg GateConfig

	mu sync.Mutex
}

// NewSetgroupsGate builds an empty namespace tree with the given bounds.
func NewSetgroupsGate(cfg GateConfig) *SetgroupsGate {
	return &SetgroupsGate{cfg: cfg}
}

// Config returns the bounds the gate was built with.
func (g *SetgroupsGate) Config() GateConfig {
	return g.cfg
}

// CreateNamespace registers a namespace under parentID. An empty parentID
// creates a namespace whose outside identifiers are host identifiers.
func (g *SetgroupsGate) CreateNamespace(nsID, parentID string) (Namespace, error) {
	return Namespace{}, errNotImplemented
}

// DisableSetgroups writes the irreversible setgroups disable marker.
func (g *SetgroupsGate) DisableSetgroups(nsID string) error {
	return errNotImplemented
}

// EnableSetgroups requests that setgroups be enabled again. Once the disable
// marker has been written the request is refused.
func (g *SetgroupsGate) EnableSetgroups(nsID string) error {
	return errNotImplemented
}

// SetgroupsDisabled reports whether the disable marker has been written.
func (g *SetgroupsGate) SetgroupsDisabled(nsID string) (bool, error) {
	return false, errNotImplemented
}

// WriteUIDMap installs the uid mapping of one namespace.
func (g *SetgroupsGate) WriteUIDMap(nsID string, entries []IDMap) error {
	return errNotImplemented
}

// WriteGIDMap installs the gid mapping of one namespace. It requires the
// setgroups disable marker.
func (g *SetgroupsGate) WriteGIDMap(nsID string, entries []IDMap) error {
	return errNotImplemented
}

// UIDMap returns the installed uid ranges.
func (g *SetgroupsGate) UIDMap(nsID string) ([]IDMap, error) {
	return nil, errNotImplemented
}

// GIDMap returns the installed gid ranges.
func (g *SetgroupsGate) GIDMap(nsID string) ([]IDMap, error) {
	return nil, errNotImplemented
}

// ToHost converts an identifier from inside a namespace to the host
// identifier, rolling through every parent namespace. The boolean is false and
// the result is OverflowID when any layer has no mapping.
func (g *SetgroupsGate) ToHost(nsID string, id uint32, kind IDKind) (uint32, bool) {
	return 0, false
}

// AddProcess registers a running process and its current credentials inside a
// namespace.
func (g *SetgroupsGate) AddProcess(nsID, pid string, cred Credential) error {
	return errNotImplemented
}

// Credential returns the credentials a registered process holds.
func (g *SetgroupsGate) Credential(pid string) (Credential, bool) {
	return Credential{}, false
}

// Namespace returns the current record of one namespace.
func (g *SetgroupsGate) Namespace(nsID string) (Namespace, error) {
	return Namespace{}, errNotImplemented
}

// Stats reports namespaces, written maps, disable markers and processes.
func (g *SetgroupsGate) Stats() GateStats {
	return GateStats{}
}

// Snapshot exports namespaces, markers, maps, processes and credentials.
func (g *SetgroupsGate) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole gate state from a snapshot.
func (g *SetgroupsGate) Restore(data []byte) error {
	return errNotImplemented
}
