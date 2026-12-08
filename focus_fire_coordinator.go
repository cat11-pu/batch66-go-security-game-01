package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"strings"
	"sync"
)

// Errors reported while joining squads, moving the focus fire token and
// settling attacks.
var (
	ErrInvalidRequest = errors.New("invalid request")
	ErrSquadUnknown   = errors.New("squad unknown")
	ErrMemberUnknown  = errors.New("squad member unknown")
	ErrMemberBudget   = errors.New("squad member budget exceeded")
	ErrNotHolder      = errors.New("focus token is held by another member")
	ErrTargetLocked   = errors.New("focus target already locked")
	ErrNoTarget       = errors.New("squad has no focus target")
	ErrSwitchCooldown = errors.New("focus switch still cooling down")
	ErrBadSnapshot    = errors.New("malformed focus snapshot")
)

const (
	focusSnapshotMagic   = "gsb/batch66-go-game-dev-18/focus-fire-coordinator"
	focusSnapshotVersion = 1
	focusBonusPerStack   = 1
)

// FocusConfig carries the switch cooldown in frames, the bonus stack bound and
// the member bound of one squad.
type FocusConfig struct {
	SwitchCooldownFrames int
	MaxBonusStacks       int
	MaxMembers           int
}

// FocusSnapshot is the externally visible state of one squad.
type FocusSnapshot struct {
	SquadID    string
	Holder     string
	Target     string
	Generation int
	Cooldown   int
	Stacks     int
	Members    []string
	Frame      int
}

// AttackResult is the settlement of one attack against the focus target.
type AttackResult struct {
	SquadID     string
	MemberID    string
	TargetID    string
	Focused     bool
	BonusStacks int
	Damage      int
}

// Handover describes what happened to the token when a member died.
type Handover struct {
	SquadID    string
	NewHolder  string
	Target     string
	Generation int
}

// FocusStats reports squad, member, switch and attack counters.
type FocusStats struct {
	Squads    int
	Members   int
	Locked    int
	Handovers int
	Switches  int
	Attacks   int
}

type focusSquad struct {
	id         string
	members    []string
	holder     string
	target     string
	generation int
	cooldown   int
	stacks     int
}

type focusCountersData struct {
	Handovers int `json:"handovers"`
	Switches  int `json:"switches"`
	Attacks   int `json:"attacks"`
}

type focusSquadSnapshotData struct {
	SquadID    string   `json:"squad_id"`
	Members    []string `json:"members"`
	Holder     string   `json:"holder"`
	Target     string   `json:"target"`
	Generation int      `json:"generation"`
	Cooldown   int      `json:"cooldown"`
	Stacks     int      `json:"stacks"`
}

type focusSnapshotData struct {
	Magic    string                   `json:"magic"`
	Version  int                      `json:"version"`
	Frame    int                      `json:"frame"`
	Counters focusCountersData        `json:"counters"`
	Squads   []focusSquadSnapshotData `json:"squads"`
}

// FocusFireCoordinator owns squad membership order, the single focus fire
// token, the current target and the switch cooldown.
type FocusFireCoordinator struct {
	cfg      FocusConfig
	mu       sync.Mutex
	frame    int
	squads   map[string]*focusSquad
	counters focusCountersData
}

// NewFocusFireCoordinator builds an empty coordinator with the given bounds.
func NewFocusFireCoordinator(cfg FocusConfig) *FocusFireCoordinator {
	return &FocusFireCoordinator{
		cfg:    cfg,
		squads: make(map[string]*focusSquad),
	}
}

// Config returns the limits the coordinator was built with.
func (c *FocusFireCoordinator) Config() FocusConfig {
	return c.cfg
}

// Join adds one member to a squad and returns the 1-based join order.
// Rejoining returns the original order.
func (c *FocusFireCoordinator) Join(squadID, memberID string) (int, error) {
	if !hasNonBlankID(squadID) || !hasNonBlankID(memberID) {
		return 0, ErrInvalidRequest
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	squad, ok := c.squads[squadID]
	if !ok {
		squad = &focusSquad{
			id:      squadID,
			members: make([]string, 0),
		}
		c.squads[squadID] = squad
	}

	if index := squad.memberIndex(memberID); index >= 0 {
		return index + 1, nil
	}

	if len(squad.members) >= c.cfg.MaxMembers {
		return 0, ErrMemberBudget
	}

	squad.members = append(squad.members, memberID)
	if squad.holder == "" {
		squad.holder = memberID
	}
	return len(squad.members), nil
}

// Leave removes one member without treating it as a death.
func (c *FocusFireCoordinator) Leave(squadID, memberID string) error {
	if !hasNonBlankID(squadID) || !hasNonBlankID(memberID) {
		return ErrInvalidRequest
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	squad, ok := c.squads[squadID]
	if !ok {
		return ErrSquadUnknown
	}
	if squad.memberIndex(memberID) < 0 {
		return ErrMemberUnknown
	}

	_, handedOver := removeFocusMember(squad, memberID)
	if handedOver && squad.holder != "" {
		c.counters.Handovers++
	}
	return nil
}

// LockTarget locks the first focus target. Only the token holder may call it.
func (c *FocusFireCoordinator) LockTarget(squadID, memberID, targetID string) error {
	if !hasNonBlankID(squadID) || !hasNonBlankID(memberID) || !hasNonBlankID(targetID) {
		return ErrInvalidRequest
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	squad, ok := c.squads[squadID]
	if !ok {
		return ErrSquadUnknown
	}
	if squad.memberIndex(memberID) < 0 {
		return ErrMemberUnknown
	}
	if squad.holder != memberID {
		return ErrNotHolder
	}
	if squad.target != "" {
		return ErrTargetLocked
	}

	squad.target = targetID
	squad.generation = 1
	squad.stacks = 0
	return nil
}

// SwitchTarget moves the token generation and the target in one step. Only the
// token holder may call it.
func (c *FocusFireCoordinator) SwitchTarget(squadID, memberID, targetID string) error {
	if !hasNonBlankID(squadID) || !hasNonBlankID(memberID) || !hasNonBlankID(targetID) {
		return ErrInvalidRequest
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	squad, ok := c.squads[squadID]
	if !ok {
		return ErrSquadUnknown
	}
	if squad.memberIndex(memberID) < 0 {
		return ErrMemberUnknown
	}
	if squad.holder != memberID {
		return ErrNotHolder
	}
	if squad.target == "" {
		return ErrNoTarget
	}
	if targetID == squad.target {
		return nil
	}
	if squad.cooldown > 0 {
		return ErrSwitchCooldown
	}

	squad.target = targetID
	squad.generation++
	squad.cooldown = effectiveCooldown(c.cfg.SwitchCooldownFrames)
	squad.stacks = 0
	c.counters.Switches++
	return nil
}

// RecordAttack settles one attack and reports whether the focus bonus applied.
func (c *FocusFireCoordinator) RecordAttack(squadID, memberID, targetID string, baseDamage int) (AttackResult, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	squad, ok := c.squads[squadID]
	if !ok {
		return AttackResult{}, ErrSquadUnknown
	}
	if squad.memberIndex(memberID) < 0 {
		return AttackResult{}, ErrMemberUnknown
	}
	if baseDamage < 0 {
		return AttackResult{}, ErrInvalidRequest
	}

	result := AttackResult{
		SquadID:     squad.id,
		MemberID:    memberID,
		TargetID:    targetID,
		Damage:      baseDamage,
		Focused:     false,
		BonusStacks: 0,
	}

	if squad.target != "" && targetID == squad.target {
		maxStacks := c.cfg.MaxBonusStacks
		if maxStacks < 0 {
			maxStacks = 0
		}
		if squad.stacks < maxStacks {
			squad.stacks++
		} else {
			squad.stacks = maxStacks
		}

		result.Focused = true
		result.BonusStacks = squad.stacks
		result.Damage = baseDamage + squad.stacks*focusBonusPerStack
	}

	c.counters.Attacks++
	return result, nil
}

// MarkDead removes a dead member and hands the token over when needed.
func (c *FocusFireCoordinator) MarkDead(squadID, memberID string) (Handover, error) {
	if !hasNonBlankID(squadID) || !hasNonBlankID(memberID) {
		return Handover{}, ErrInvalidRequest
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	squad, ok := c.squads[squadID]
	if !ok {
		return Handover{}, ErrSquadUnknown
	}
	if squad.memberIndex(memberID) < 0 {
		return Handover{}, ErrMemberUnknown
	}

	newHolder, handedOver := removeFocusMember(squad, memberID)
	if handedOver && newHolder != "" {
		c.counters.Handovers++
	}

	return Handover{
		SquadID:    squad.id,
		NewHolder:  newHolder,
		Target:     squad.target,
		Generation: squad.generation,
	}, nil
}

// InvalidateTarget clears the current target when the given target is the
// focus target.
func (c *FocusFireCoordinator) InvalidateTarget(squadID, targetID string) error {
	if !hasNonBlankID(squadID) || !hasNonBlankID(targetID) {
		return ErrInvalidRequest
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	squad, ok := c.squads[squadID]
	if !ok {
		return ErrSquadUnknown
	}

	if squad.target != "" && targetID == squad.target {
		squad.target = ""
		squad.stacks = 0
	}
	return nil
}

// Tick advances the frame counter and lowers the switch cooldown.
func (c *FocusFireCoordinator) Tick(frames int) error {
	if frames < 0 {
		return ErrInvalidRequest
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	c.frame += frames
	for _, squad := range c.squads {
		if squad.cooldown <= frames {
			squad.cooldown = 0
		} else {
			squad.cooldown -= frames
		}
	}
	return nil
}

// FocusState returns the current squad state.
func (c *FocusFireCoordinator) FocusState(squadID string) (FocusSnapshot, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	squad, ok := c.squads[squadID]
	if !ok {
		return FocusSnapshot{}, ErrSquadUnknown
	}

	return FocusSnapshot{
		SquadID:    squad.id,
		Holder:     squad.holder,
		Target:     squad.target,
		Generation: squad.generation,
		Cooldown:   squad.cooldown,
		Stacks:     squad.stacks,
		Members:    copyMembers(squad.members),
		Frame:      c.frame,
	}, nil
}

// Stats reports squad, member, handover and attack counters.
func (c *FocusFireCoordinator) Stats() FocusStats {
	c.mu.Lock()
	defer c.mu.Unlock()

	stats := FocusStats{
		Squads:    len(c.squads),
		Handovers: c.counters.Handovers,
		Switches:  c.counters.Switches,
		Attacks:   c.counters.Attacks,
	}

	for _, squad := range c.squads {
		stats.Members += len(squad.members)
		if squad.target != "" {
			stats.Locked++
		}
	}
	return stats
}

// Snapshot exports squads, membership order, tokens, targets and cooldowns.
func (c *FocusFireCoordinator) Snapshot() ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	squadIDs := make([]string, 0, len(c.squads))
	for squadID := range c.squads {
		squadIDs = append(squadIDs, squadID)
	}
	sort.Strings(squadIDs)

	snapshot := focusSnapshotData{
		Magic:    focusSnapshotMagic,
		Version:  focusSnapshotVersion,
		Frame:    c.frame,
		Counters: c.counters,
		Squads:   make([]focusSquadSnapshotData, 0, len(squadIDs)),
	}

	for _, squadID := range squadIDs {
		squad := c.squads[squadID]
		snapshot.Squads = append(snapshot.Squads, focusSquadSnapshotData{
			SquadID:    squad.id,
			Members:    copyMembers(squad.members),
			Holder:     squad.holder,
			Target:     squad.target,
			Generation: squad.generation,
			Cooldown:   squad.cooldown,
			Stacks:     squad.stacks,
		})
	}

	return json.Marshal(snapshot)
}

// Restore replaces the whole coordinator state from a snapshot.
func (c *FocusFireCoordinator) Restore(data []byte) error {
	snapshot, err := decodeFocusSnapshot(data)
	if err != nil {
		return err
	}

	squads, err := buildFocusSquads(snapshot)
	if err != nil {
		return ErrBadSnapshot
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	c.frame = snapshot.Frame
	c.counters = snapshot.Counters
	c.squads = squads
	return nil
}

func (squad *focusSquad) memberIndex(memberID string) int {
	for index, member := range squad.members {
		if member == memberID {
			return index
		}
	}
	return -1
}

func removeFocusMember(squad *focusSquad, memberID string) (string, bool) {
	index := squad.memberIndex(memberID)
	if index < 0 {
		return squad.holder, false
	}

	wasHolder := squad.holder == memberID
	squad.members = append(squad.members[:index], squad.members[index+1:]...)

	if !wasHolder {
		return "", false
	}

	if len(squad.members) == 0 {
		squad.holder = ""
		squad.target = ""
		squad.generation = 0
		squad.cooldown = 0
		squad.stacks = 0
		return "", true
	}

	squad.holder = squad.members[0]
	return squad.holder, true
}

func decodeFocusSnapshot(data []byte) (*focusSnapshotData, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, ErrBadSnapshot
	}

	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()

	var snapshot focusSnapshotData
	if err := decoder.Decode(&snapshot); err != nil {
		return nil, ErrBadSnapshot
	}

	var trailing json.RawMessage
	if err := decoder.Decode(&trailing); err != io.EOF {
		return nil, ErrBadSnapshot
	}

	if snapshot.Magic != focusSnapshotMagic || snapshot.Version != focusSnapshotVersion {
		return nil, ErrBadSnapshot
	}
	if snapshot.Squads == nil {
		return nil, ErrBadSnapshot
	}
	return &snapshot, nil
}

func buildFocusSquads(snapshot *focusSnapshotData) (map[string]*focusSquad, error) {
	if snapshot.Frame < 0 ||
		snapshot.Counters.Handovers < 0 ||
		snapshot.Counters.Switches < 0 ||
		snapshot.Counters.Attacks < 0 {
		return nil, ErrBadSnapshot
	}

	squads := make(map[string]*focusSquad, len(snapshot.Squads))
	for _, item := range snapshot.Squads {
		if !hasNonBlankID(item.SquadID) {
			return nil, ErrBadSnapshot
		}
		if _, exists := squads[item.SquadID]; exists {
			return nil, ErrBadSnapshot
		}
		if item.Generation < 0 || item.Cooldown < 0 || item.Stacks < 0 {
			return nil, ErrBadSnapshot
		}
		if item.Target != "" && item.Generation == 0 {
			return nil, ErrBadSnapshot
		}

		members := make([]string, 0, len(item.Members))
		memberSet := make(map[string]struct{}, len(item.Members))
		for _, member := range item.Members {
			if !hasNonBlankID(member) {
				return nil, ErrBadSnapshot
			}
			if _, duplicate := memberSet[member]; duplicate {
				return nil, ErrBadSnapshot
			}
			memberSet[member] = struct{}{}
			members = append(members, member)
		}

		if len(members) > 0 {
			if item.Holder != members[0] {
				return nil, ErrBadSnapshot
			}
		} else if item.Holder != "" || item.Target != "" {
			return nil, ErrBadSnapshot
		}

		squads[item.SquadID] = &focusSquad{
			id:         item.SquadID,
			members:    members,
			holder:     item.Holder,
			target:     item.Target,
			generation: item.Generation,
			cooldown:   item.Cooldown,
			stacks:     item.Stacks,
		}
	}

	return squads, nil
}

func effectiveCooldown(configured int) int {
	if configured < 0 {
		return 0
	}
	return configured
}

func hasNonBlankID(value string) bool {
	return strings.TrimSpace(value) != ""
}

func copyMembers(members []string) []string {
	result := make([]string, len(members))
	copy(result, members)
	return result
}
