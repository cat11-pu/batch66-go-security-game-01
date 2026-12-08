package task

import (
	"encoding/json"
	"errors"
	"sync"
)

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

const runewordSnapshotVersion = 1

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

type storedTemplate struct {
	WordID string
	Runes  []string
	Affix  string
}

type storedEquipment struct {
	ItemID      string
	SocketCount int
	Sockets     []SocketState
	Active      *Activation
}

type snapshotDocument struct {
	Version     int                `json:"version"`
	Config      RuneConfig         `json:"config"`
	Templates   []RunewordTemplate `json:"templates"`
	Items       []snapshotItem     `json:"items"`
	Comparisons int                `json:"comparisons"`
	Removed     int                `json:"removed"`
}

type snapshotItem struct {
	ItemID      string        `json:"item_id"`
	SocketCount int           `json:"socket_count"`
	Sockets     []SocketState `json:"sockets"`
	Active      *Activation   `json:"active"`
}

type snapshotState struct {
	cfg             RuneConfig
	templates       []storedTemplate
	templateIDs     map[string]struct{}
	itemOrder       []string
	items           map[string]*storedEquipment
	comparisonCount int
	removedCount    int
}

// RunewordSequencer owns runeword templates, equipment socket layouts, locked
// sockets and the active affixes.
type RunewordSequencer struct {
	mu sync.RWMutex

	cfg             RuneConfig
	templates       []storedTemplate
	templateIDs     map[string]struct{}
	itemOrder       []string
	items           map[string]*storedEquipment
	comparisonCount int
	removedCount    int
}

// NewRunewordSequencer builds an empty sequencer with the given bounds.
func NewRunewordSequencer(cfg RuneConfig) *RunewordSequencer {
	return &RunewordSequencer{
		cfg:         cfg,
		templateIDs: make(map[string]struct{}),
		items:       make(map[string]*storedEquipment),
	}
}

// Config returns the bounds the sequencer was built with.
func (s *RunewordSequencer) Config() RuneConfig {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cfg
}

func cloneStringSlice(values []string) []string {
	if values == nil {
		return nil
	}
	return append([]string(nil), values...)
}

func cloneIntSlice(values []int) []int {
	if values == nil {
		return nil
	}
	return append([]int(nil), values...)
}

func cloneActivation(activation *Activation) Activation {
	copied := *activation
	copied.Sockets = cloneIntSlice(activation.Sockets)
	return copied
}

func sequencesMatch(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	for index := range left {
		if left[index] != right[index] {
			return false
		}
	}
	return true
}

func activationContainsSocket(activation *Activation, socketIndex int) bool {
	for _, index := range activation.Sockets {
		if index == socketIndex {
			return true
		}
	}
	return false
}

// RegisterTemplate adds one ordered runeword template.
func (s *RunewordSequencer) RegisterTemplate(tpl RunewordTemplate) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.templateIDs == nil {
		s.templateIDs = make(map[string]struct{})
	}

	if tpl.WordID == "" || tpl.Affix == "" || len(tpl.Runes) == 0 {
		return ErrInvalidRequest
	}
	for _, runeID := range tpl.Runes {
		if runeID == "" {
			return ErrInvalidRequest
		}
	}
	if len(tpl.Runes) < 2 {
		return ErrInvalidRequest
	}
	if len(tpl.Runes) > s.cfg.MaxSocketsPerItem {
		return ErrTemplateTooLong
	}
	if _, exists := s.templateIDs[tpl.WordID]; exists {
		return ErrTemplateExists
	}

	s.templates = append(s.templates, storedTemplate{
		WordID: tpl.WordID,
		Runes:  cloneStringSlice(tpl.Runes),
		Affix:  tpl.Affix,
	})
	s.templateIDs[tpl.WordID] = struct{}{}
	return nil
}

// CreateEquipment adds one piece of equipment with the given socket count.
func (s *RunewordSequencer) CreateEquipment(itemID string, sockets int) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.items == nil {
		s.items = make(map[string]*storedEquipment)
	}

	if itemID == "" || sockets < 1 || sockets > s.cfg.MaxSocketsPerItem {
		return ErrInvalidRequest
	}
	if _, exists := s.items[itemID]; exists {
		return ErrItemExists
	}

	socketStates := make([]SocketState, sockets)
	for index := range socketStates {
		socketStates[index] = SocketState{Index: index + 1}
	}
	s.items[itemID] = &storedEquipment{
		ItemID:      itemID,
		SocketCount: sockets,
		Sockets:     socketStates,
	}
	s.itemOrder = append(s.itemOrder, itemID)
	return nil
}

// SocketRune places one rune into one socket index.
func (s *RunewordSequencer) SocketRune(itemID string, socketIndex int, runeID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	item, exists := s.items[itemID]
	if !exists {
		return ErrItemNotFound
	}
	if socketIndex < 1 || socketIndex > item.SocketCount {
		return ErrSocketIndex
	}
	if runeID == "" {
		return ErrInvalidRequest
	}

	socket := &item.Sockets[socketIndex-1]
	if socket.Locked {
		return ErrSocketLocked
	}
	if socket.RuneID != "" {
		return ErrSocketOccupied
	}

	socket.RuneID = runeID
	return nil
}

// RemoveRune takes one rune out of one socket index.
func (s *RunewordSequencer) RemoveRune(itemID string, socketIndex int) (RemovalResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	item, exists := s.items[itemID]
	if !exists {
		return RemovalResult{}, ErrItemNotFound
	}
	if socketIndex < 1 || socketIndex > item.SocketCount {
		return RemovalResult{}, ErrSocketIndex
	}

	socket := &item.Sockets[socketIndex-1]
	if socket.RuneID == "" {
		return RemovalResult{}, ErrSocketEmpty
	}

	removedRuneID := socket.RuneID
	result := RemovalResult{RuneID: removedRuneID}
	s.removedCount++

	if item.Active != nil && activationContainsSocket(item.Active, socketIndex) {
		result.WordRemoved = true
		result.WordID = item.Active.WordID

		for _, participatingIndex := range item.Active.Sockets {
			item.Sockets[participatingIndex-1].Locked = false
		}
		item.Active = nil
	}

	socket.RuneID = ""
	socket.Locked = false
	return result, nil
}

// Activate matches the socketed rune sequence against the templates and writes
// the matching affix.
func (s *RunewordSequencer) Activate(itemID string) (Activation, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	item, exists := s.items[itemID]
	if !exists {
		return Activation{}, ErrItemNotFound
	}
	if item.Active != nil {
		return cloneActivation(item.Active), nil
	}

	participatingSockets := make([]int, 0, len(item.Sockets))
	socketSequence := make([]string, 0, len(item.Sockets))
	for index, socket := range item.Sockets {
		if socket.RuneID != "" {
			participatingSockets = append(participatingSockets, index+1)
			socketSequence = append(socketSequence, socket.RuneID)
		}
	}
	if len(socketSequence) < 2 {
		return Activation{}, ErrNoMatch
	}

	comparisonLimit := s.cfg.MaxMatchAttempts
	if comparisonLimit > len(s.templates) {
		comparisonLimit = len(s.templates)
	}

	matchedTemplate := -1
	for templateIndex := 0; templateIndex < comparisonLimit; templateIndex++ {
		s.comparisonCount++
		template := s.templates[templateIndex]
		if sequencesMatch(template.Runes, socketSequence) {
			matchedTemplate = templateIndex
			break
		}
	}
	if matchedTemplate < 0 {
		return Activation{}, ErrNoMatch
	}

	template := s.templates[matchedTemplate]
	activation := Activation{
		WordID:  template.WordID,
		ItemID:  itemID,
		Sockets: cloneIntSlice(participatingSockets),
		Affix:   template.Affix,
	}

	for _, socketIndex := range participatingSockets {
		item.Sockets[socketIndex-1].Locked = true
	}
	item.Active = &activation
	return cloneActivation(&activation), nil
}

// ActiveWord returns the active runeword of one piece of equipment.
func (s *RunewordSequencer) ActiveWord(itemID string) (Activation, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	item, exists := s.items[itemID]
	if !exists || item.Active == nil {
		return Activation{}, false
	}
	return cloneActivation(item.Active), true
}

// Equipment returns one piece of equipment by identifier.
func (s *RunewordSequencer) Equipment(itemID string) (EquipmentState, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	item, exists := s.items[itemID]
	if !exists {
		return EquipmentState{}, false
	}

	filled := 0
	locked := 0
	for _, socket := range item.Sockets {
		if socket.RuneID != "" {
			filled++
		}
		if socket.Locked {
			locked++
		}
	}

	activeWord := ""
	if item.Active != nil {
		activeWord = item.Active.WordID
	}
	return EquipmentState{
		ItemID:      item.ItemID,
		SocketCount: item.SocketCount,
		Filled:      filled,
		Locked:      locked,
		ActiveWord:  activeWord,
	}, true
}

// Sockets returns the sockets of one piece of equipment in index order.
func (s *RunewordSequencer) Sockets(itemID string) ([]SocketState, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	item, exists := s.items[itemID]
	if !exists {
		return nil, ErrItemNotFound
	}

	result := make([]SocketState, len(item.Sockets))
	copy(result, item.Sockets)
	return result, nil
}

// Stats reports equipment, template, socket and activation counts.
func (s *RunewordSequencer) Stats() RuneStats {
	s.mu.RLock()
	defer s.mu.RUnlock()

	socketed := 0
	activeWords := 0
	for _, item := range s.items {
		for _, socket := range item.Sockets {
			if socket.RuneID != "" {
				socketed++
			}
		}
		if item.Active != nil {
			activeWords++
		}
	}

	return RuneStats{
		Items:       len(s.items),
		Templates:   len(s.templates),
		Socketed:    socketed,
		ActiveWords: activeWords,
		Comparisons: s.comparisonCount,
		Removed:     s.removedCount,
	}
}

// Snapshot exports templates, equipment sockets, lock flags, active affixes and
// comparison totals.
func (s *RunewordSequencer) Snapshot() ([]byte, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	document := snapshotDocument{
		Version:     runewordSnapshotVersion,
		Config:      s.cfg,
		Templates:   make([]RunewordTemplate, 0, len(s.templates)),
		Items:       make([]snapshotItem, 0, len(s.itemOrder)),
		Comparisons: s.comparisonCount,
		Removed:     s.removedCount,
	}

	for _, template := range s.templates {
		document.Templates = append(document.Templates, RunewordTemplate{
			WordID: template.WordID,
			Runes:  cloneStringSlice(template.Runes),
			Affix:  template.Affix,
		})
	}

	for _, itemID := range s.itemOrder {
		item := s.items[itemID]
		sockets := make([]SocketState, len(item.Sockets))
		copy(sockets, item.Sockets)

		var active *Activation
		if item.Active != nil {
			activation := cloneActivation(item.Active)
			active = &activation
		}

		document.Items = append(document.Items, snapshotItem{
			ItemID:      item.ItemID,
			SocketCount: item.SocketCount,
			Sockets:     sockets,
			Active:      active,
		})
	}

	return json.Marshal(document)
}

func parseSnapshot(data []byte) (*snapshotState, error) {
	var document snapshotDocument
	if err := json.Unmarshal(data, &document); err != nil {
		return nil, err
	}
	if document.Version != runewordSnapshotVersion {
		return nil, errors.New("unsupported runeword snapshot version")
	}
	if document.Comparisons < 0 || document.Removed < 0 {
		return nil, errors.New("invalid runeword snapshot counters")
	}

	state := &snapshotState{
		cfg:         document.Config,
		templates:   make([]storedTemplate, 0, len(document.Templates)),
		templateIDs: make(map[string]struct{}, len(document.Templates)),
		itemOrder:   make([]string, 0, len(document.Items)),
		items:       make(map[string]*storedEquipment, len(document.Items)),
	}
	templatesByID := make(map[string]storedTemplate, len(document.Templates))

	for _, template := range document.Templates {
		if template.WordID == "" || template.Affix == "" || len(template.Runes) < 2 {
			return nil, errors.New("invalid template in runeword snapshot")
		}
		for _, runeID := range template.Runes {
			if runeID == "" {
				return nil, errors.New("empty rune in runeword snapshot")
			}
		}
		if len(template.Runes) > document.Config.MaxSocketsPerItem {
			return nil, errors.New("template exceeds socket bound in runeword snapshot")
		}
		if _, exists := state.templateIDs[template.WordID]; exists {
			return nil, errors.New("duplicate template in runeword snapshot")
		}

		stored := storedTemplate{
			WordID: template.WordID,
			Runes:  cloneStringSlice(template.Runes),
			Affix:  template.Affix,
		}
		state.templateIDs[template.WordID] = struct{}{}
		templatesByID[template.WordID] = stored
		state.templates = append(state.templates, stored)
	}

	for _, itemDocument := range document.Items {
		if itemDocument.ItemID == "" || itemDocument.SocketCount < 1 ||
			itemDocument.SocketCount > document.Config.MaxSocketsPerItem {
			return nil, errors.New("invalid equipment in runeword snapshot")
		}
		if _, exists := state.items[itemDocument.ItemID]; exists {
			return nil, errors.New("duplicate equipment in runeword snapshot")
		}
		if len(itemDocument.Sockets) != itemDocument.SocketCount {
			return nil, errors.New("socket layout mismatch in runeword snapshot")
		}

		sockets := make([]SocketState, itemDocument.SocketCount)
		for index, socket := range itemDocument.Sockets {
			if socket.Index != index+1 {
				return nil, errors.New("socket index mismatch in runeword snapshot")
			}
			if socket.Locked && socket.RuneID == "" {
				return nil, errors.New("locked empty socket in runeword snapshot")
			}
			sockets[index] = socket
		}

		equipment := &storedEquipment{
			ItemID:      itemDocument.ItemID,
			SocketCount: itemDocument.SocketCount,
			Sockets:     sockets,
		}

		if itemDocument.Active != nil {
			active := itemDocument.Active
			template, templateExists := templatesByID[active.WordID]
			if active.ItemID != itemDocument.ItemID || active.WordID == "" || active.Affix == "" ||
				!templateExists || active.Affix != template.Affix ||
				len(active.Sockets) != len(template.Runes) {
				return nil, errors.New("invalid activation in runeword snapshot")
			}

			participating := make(map[int]struct{}, len(active.Sockets))
			previousIndex := 0
			for sequencePosition, socketIndex := range active.Sockets {
				if socketIndex <= previousIndex || socketIndex > itemDocument.SocketCount {
					return nil, errors.New("invalid activation socket order in runeword snapshot")
				}
				previousIndex = socketIndex

				socket := sockets[socketIndex-1]
				if !socket.Locked || socket.RuneID == "" ||
					socket.RuneID != template.Runes[sequencePosition] {
					return nil, errors.New("activation socket mismatch in runeword snapshot")
				}
				participating[socketIndex] = struct{}{}
			}

			for socketIndex, socket := range sockets {
				if socket.Locked {
					if _, ok := participating[socketIndex+1]; !ok {
						return nil, errors.New("unaccounted locked socket in runeword snapshot")
					}
				}
			}

			activation := cloneActivation(active)
			equipment.Active = &activation
		} else {
			for _, socket := range sockets {
				if socket.Locked {
					return nil, errors.New("locked socket without activation in runeword snapshot")
				}
			}
		}

		state.items[itemDocument.ItemID] = equipment
		state.itemOrder = append(state.itemOrder, itemDocument.ItemID)
	}

	state.comparisonCount = document.Comparisons
	state.removedCount = document.Removed
	return state, nil
}

// Restore replaces the whole sequencer state from a snapshot.
func (s *RunewordSequencer) Restore(data []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	state, err := parseSnapshot(data)
	if err != nil {
		return ErrBadSnapshot
	}

	s.cfg = state.cfg
	s.templates = state.templates
	s.templateIDs = state.templateIDs
	s.itemOrder = state.itemOrder
	s.items = state.items
	s.comparisonCount = state.comparisonCount
	s.removedCount = state.removedCount
	return nil
}
