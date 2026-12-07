package task

import "errors"

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering templates and equipment, socketing runes,
// activating runewords and restoring snapshots.
var (
	ErrInvalidRequest  = errors.New("invalid request")
	ErrTemplateExists  = errors.New("runeword template already registered")
	ErrTemplateTooLong = errors.New("runeword template exceeds the socket bound")
	ErrItemExists      = errors.New("equipment already created")
	ErrItemNotFound    = errors.New("equipment not found")
	ErrSocketIndex     = errors.New("socket index out of range")
	ErrSocketOccupied  = errors.New("socket already holds a rune")
	ErrSocketEmpty     = errors.New("socket does not hold a rune")
	ErrSocketLocked    = errors.New("socket is locked by an active runeword")
	ErrNoMatch         = errors.New("no runeword template matches the socket sequence")
	ErrBadSnapshot     = errors.New("malformed runeword snapshot")
)

// RuneConfig carries the socket bound per item and the comparison budget of one
// activation.
type RuneConfig struct {
	MaxSocketsPerItem int
	MaxMatchAttempts  int
}

// RunewordTemplate is one ordered rune sequence and the affix it activates.
type RunewordTemplate struct {
	WordID string
	Runes  []string
	Affix  string
}

// SocketState is the visible state of one socket.
type SocketState struct {
	Index  int
	RuneID string
	Locked bool
}

// Activation is one written runeword affix.
type Activation struct {
	WordID  string
	ItemID  string
	Sockets []int
	Affix   string
}

// EquipmentState is the visible state of one piece of equipment.
type EquipmentState struct {
	ItemID      string
	SocketCount int
	Filled      int
	Locked      int
	ActiveWord  string
}

// RemovalResult reports one rune removal and whether it cleared a runeword.
type RemovalResult struct {
	RuneID      string
	WordRemoved bool
	WordID      string
}

// RuneStats reports the sequencer occupancy and comparison totals.
type RuneStats struct {
	Items       int
	Templates   int
	Socketed    int
	ActiveWords int
	Comparisons int
	Removed     int
}

// RunewordSequencer owns runeword templates, equipment socket layouts, locked
// sockets and the active affixes.
type RunewordSequencer struct {
	cfg RuneConfig
}

// NewRunewordSequencer builds an empty sequencer with the given bounds.
func NewRunewordSequencer(cfg RuneConfig) *RunewordSequencer {
	return &RunewordSequencer{cfg: cfg}
}

// Config returns the bounds the sequencer was built with.
func (s *RunewordSequencer) Config() RuneConfig {
	return s.cfg
}

// RegisterTemplate adds one ordered runeword template.
func (s *RunewordSequencer) RegisterTemplate(tpl RunewordTemplate) error {
	return errNotImplemented
}

// CreateEquipment adds one piece of equipment with the given socket count.
func (s *RunewordSequencer) CreateEquipment(itemID string, sockets int) error {
	return errNotImplemented
}

// SocketRune places one rune into one socket index.
func (s *RunewordSequencer) SocketRune(itemID string, socketIndex int, runeID string) error {
	return errNotImplemented
}

// RemoveRune takes one rune out of one socket index.
func (s *RunewordSequencer) RemoveRune(itemID string, socketIndex int) (RemovalResult, error) {
	return RemovalResult{}, errNotImplemented
}

// Activate matches the socketed rune sequence against the templates and writes
// the matching affix.
func (s *RunewordSequencer) Activate(itemID string) (Activation, error) {
	return Activation{}, errNotImplemented
}

// ActiveWord returns the active runeword of one piece of equipment.
func (s *RunewordSequencer) ActiveWord(itemID string) (Activation, bool) {
	return Activation{}, false
}

// Equipment returns one piece of equipment by identifier.
func (s *RunewordSequencer) Equipment(itemID string) (EquipmentState, bool) {
	return EquipmentState{}, false
}

// Sockets returns the sockets of one piece of equipment in index order.
func (s *RunewordSequencer) Sockets(itemID string) ([]SocketState, error) {
	return nil, errNotImplemented
}

// Stats reports equipment, template, socket and activation counts.
func (s *RunewordSequencer) Stats() RuneStats {
	return RuneStats{}
}

// Snapshot exports templates, equipment sockets, lock flags, active affixes and
// comparison totals.
func (s *RunewordSequencer) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole sequencer state from a snapshot.
func (s *RunewordSequencer) Restore(data []byte) error {
	return errNotImplemented
}
