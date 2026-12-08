package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"sync"
)

// Errors reported while registering buffs and adjudicating larceny requests.
var (
	ErrInvalidRequest   = errors.New("invalid request")
	ErrFrameRegression  = errors.New("frame regression")
	ErrDuplicateRequest = errors.New("duplicate request")
	ErrNoCharges        = errors.New("no skill charges")
	ErrCooldown         = errors.New("steal cooldown")
	ErrStealImmune      = errors.New("steal immune")
	ErrBadSnapshot      = errors.New("bad larceny snapshot")
)

// BuffCategory separates buffs that may be taken from buffs anchored to their
// holder.
type BuffCategory int

const (
	BuffStealable BuffCategory = iota
	BuffAnchored
)

// String renders the buff category for diagnostics.
func (c BuffCategory) String() string {
	switch c {
	case BuffStealable:
		return "stealable"
	case BuffAnchored:
		return "anchored"
	default:
		return "unknown"
	}
}

// LarcenyConfig carries the transfer bounds, immunity policy and skill charges
// of one arbiter.
type LarcenyConfig struct {
	MaxTransfersPerRequest int
	MinInheritFrames       int
	CooldownFrames         int
	SkillCharges           int
	MaxStacksPerBuff       int
}

// BuffSpec describes one buff instance handed to AddBuff.
type BuffSpec struct {
	Key            string
	Category       BuffCategory
	SourceID       string
	DurationFrames int
	Stacks         int
}

// BuffInstance is one live buff with its current holder and source.
type BuffInstance struct {
	InstanceID      string
	Key             string
	Category        BuffCategory
	SourceID        string
	OwnerID         string
	RemainingFrames int
	Stacks          int
	ExpiresAt       int
}

// StealRequest is one larceny submission at one logical frame.
type StealRequest struct {
	RequestID string
	StealerID string
	TargetID  string
	BuffKey   string
	Frame     int
	Distance  int
}

// StealResult reports what one adjudicated request moved or expired.
type StealResult struct {
	RequestID          string
	StealerID          string
	TargetID           string
	Frame              int
	Transferred        []BuffInstance
	ExpiredImmediately []BuffInstance
	Merged             []BuffInstance
	ChargeLeft         int
}

// BatchOutcome pairs one request of a same-frame batch with its result.
type BatchOutcome struct {
	RequestID string
	TargetID  string
	Result    StealResult
	Err       error
}

// LarcenyStats reports cumulative counters and live occupancy.
type LarcenyStats struct {
	Instances int
	Steals    int
	Rejected  int
	Expired   int
	Charges   int
}

// BuffLarcenyArbiter owns buff instances, source ownership, skill charges and
// steal cooldown state.
type BuffLarcenyArbiter struct {
	mu sync.Mutex

	cfg   LarcenyConfig
	frame int

	instances      map[string]*BuffInstance
	owned          map[string]map[string]*BuffInstance
	nextInstanceID uint64

	charges   map[string]int
	cooldowns map[string]int
	seen      map[string]struct{}
	immune    map[string]bool

	stats LarcenyStats
}

type larcenySnapshot struct {
	Version        int            `json:"version"`
	Config         LarcenyConfig  `json:"config"`
	Frame          int            `json:"frame"`
	NextInstanceID uint64         `json:"next_instance_id"`
	Instances      []BuffInstance `json:"instances"`
	Charges        map[string]int `json:"charges"`
	Cooldowns      map[string]int `json:"cooldowns"`
	SeenRequests   []string       `json:"seen_requests"`
	ImmuneOwners   []string       `json:"immune_owners"`
	Steals         int            `json:"steals"`
	Rejected       int            `json:"rejected"`
	Expired        int            `json:"expired"`
}

const larcenySnapshotVersion = 1

// NewBuffLarcenyArbiter builds an empty arbiter with the given bounds.
func NewBuffLarcenyArbiter(cfg LarcenyConfig) *BuffLarcenyArbiter {
	return &BuffLarcenyArbiter{
		cfg:       cfg,
		instances: make(map[string]*BuffInstance),
		owned:     make(map[string]map[string]*BuffInstance),
		charges:   make(map[string]int),
		cooldowns: make(map[string]int),
		seen:      make(map[string]struct{}),
		immune:    make(map[string]bool),
	}
}

// Config returns the bounds the arbiter was built with.
func (a *BuffLarcenyArbiter) Config() LarcenyConfig {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cfg
}

// Frame returns the current logical frame.
func (a *BuffLarcenyArbiter) Frame() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.frame
}

// Charges returns the skill charges left for one stealer.
func (a *BuffLarcenyArbiter) Charges(stealerID string) int {
	if isBlank(stealerID) {
		return 0
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if charges, ok := a.charges[stealerID]; ok {
		return charges
	}
	return nonNegative(a.cfg.SkillCharges)
}

// Immune reports whether one owner currently blocks larceny.
func (a *BuffLarcenyArbiter) Immune(ownerID string) bool {
	if isBlank(ownerID) {
		return false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.immune[ownerID]
}

// BuffsOf returns the live buff instances of one owner.
func (a *BuffLarcenyArbiter) BuffsOf(ownerID string) []BuffInstance {
	a.mu.Lock()
	defer a.mu.Unlock()
	ownerBuffs := a.owned[ownerID]
	if len(ownerBuffs) == 0 {
		return nil
	}
	out := make([]BuffInstance, 0, len(ownerBuffs))
	for _, instance := range ownerBuffs {
		out = append(out, *instance)
	}
	sort.Slice(out, func(i, j int) bool {
		return compareLookup(out[i], out[j]) < 0
	})
	return out
}

// BuffOn returns the live instance of one key owned by one holder.
func (a *BuffLarcenyArbiter) BuffOn(ownerID, key string) (BuffInstance, bool) {
	if isBlank(ownerID) || key == "" {
		return BuffInstance{}, false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	var found *BuffInstance
	for _, instance := range a.owned[ownerID] {
		if instance.Key != key {
			continue
		}
		if found == nil || compareTransfer(*instance, *found) < 0 {
			found = instance
		}
	}
	if found == nil {
		return BuffInstance{}, false
	}
	return *found, true
}

// Stats reports live instances and cumulative counters.
func (a *BuffLarcenyArbiter) Stats() LarcenyStats {
	a.mu.Lock()
	defer a.mu.Unlock()
	stats := a.stats
	stats.Instances = len(a.instances)
	stats.Charges = 0
	for _, charges := range a.charges {
		if charges <= 0 {
			continue
		}
		if stats.Charges > math.MaxInt-charges {
			stats.Charges = math.MaxInt
			continue
		}
		stats.Charges += charges
	}
	return stats
}

// AdvanceTo moves the logical frame forward and expires timed buffs.
func (a *BuffLarcenyArbiter) AdvanceTo(frame int) error {
	if frame < 0 {
		return ErrInvalidRequest
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if frame < a.frame {
		return ErrFrameRegression
	}
	a.advanceFrameLocked(frame)
	return nil
}

// AddBuff registers one buff instance for an owner, merging an identical
// key/source pair instead of creating a second instance.
func (a *BuffLarcenyArbiter) AddBuff(ownerID string, spec BuffSpec) (BuffInstance, error) {
	if isBlank(ownerID) || isBlank(spec.Key) || isBlank(spec.SourceID) ||
		spec.DurationFrames <= 0 || spec.Stacks <= 0 {
		return BuffInstance{}, ErrInvalidRequest
	}
	if spec.Category != BuffStealable && spec.Category != BuffAnchored {
		return BuffInstance{}, ErrInvalidRequest
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	if spec.DurationFrames > math.MaxInt-a.frame || a.cfg.MaxStacksPerBuff <= 0 {
		return BuffInstance{}, ErrInvalidRequest
	}
	a.expireLocked(a.frame)

	if existing := a.findKeySourceLocked(ownerID, spec.Key, spec.SourceID, "", nil); existing != nil {
		added := spec.Stacks
		if added > a.cfg.MaxStacksPerBuff-existing.Stacks {
			existing.Stacks = a.cfg.MaxStacksPerBuff
		} else {
			existing.Stacks += added
		}
		return *existing, nil
	}

	stacks := spec.Stacks
	if stacks > a.cfg.MaxStacksPerBuff {
		stacks = a.cfg.MaxStacksPerBuff
	}
	instance := &BuffInstance{
		InstanceID:      a.nextInstanceIDLocked(),
		Key:             spec.Key,
		Category:        spec.Category,
		SourceID:        spec.SourceID,
		OwnerID:         ownerID,
		RemainingFrames: spec.DurationFrames,
		Stacks:          stacks,
		ExpiresAt:       a.frame + spec.DurationFrames,
	}
	a.instances[instance.InstanceID] = instance
	a.addOwnerLocked(instance)
	return *instance, nil
}

// SetImmune changes whether an owner blocks larceny.
func (a *BuffLarcenyArbiter) SetImmune(ownerID string, immune bool) error {
	if isBlank(ownerID) {
		return ErrInvalidRequest
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if immune {
		a.immune[ownerID] = true
	} else {
		delete(a.immune, ownerID)
	}
	return nil
}

// GrantCharges adds skill charges to one stealer.
func (a *BuffLarcenyArbiter) GrantCharges(stealerID string, n int) error {
	if isBlank(stealerID) || n < 0 {
		return ErrInvalidRequest
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	current := a.chargesForLocked(stealerID)
	if current > math.MaxInt-n {
		return ErrInvalidRequest
	}
	a.charges[stealerID] = current + n
	return nil
}

// SweepExpired removes every buff that reached its expiry frame and returns
// how many instances were removed.
func (a *BuffLarcenyArbiter) SweepExpired() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.expireLocked(a.frame)
}

// Steal adjudicates one larceny request at its submission frame.
func (a *BuffLarcenyArbiter) Steal(req StealRequest) (StealResult, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	result, err := a.adjudicateLocked(req, nil)
	if err != nil {
		a.stats.Rejected++
		return StealResult{}, err
	}
	return result, nil
}

// StealBatch adjudicates a set of same-frame requests in distance and identity
// order and reports one outcome per request.
func (a *BuffLarcenyArbiter) StealBatch(reqs []StealRequest) ([]BatchOutcome, error) {
	if len(reqs) == 0 {
		return []BatchOutcome{}, nil
	}
	frame := reqs[0].Frame
	if frame < 0 {
		return nil, ErrInvalidRequest
	}
	for _, req := range reqs {
		if req.Frame != frame {
			return nil, ErrInvalidRequest
		}
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	if frame < a.frame {
		a.stats.Rejected++
		return nil, ErrFrameRegression
	}
	if frame > a.frame {
		a.advanceFrameLocked(frame)
	}

	ordered := append([]StealRequest(nil), reqs...)
	sort.SliceStable(ordered, func(i, j int) bool {
		if ordered[i].Distance != ordered[j].Distance {
			return ordered[i].Distance < ordered[j].Distance
		}
		if ordered[i].TargetID != ordered[j].TargetID {
			return ordered[i].TargetID < ordered[j].TargetID
		}
		if ordered[i].RequestID != ordered[j].RequestID {
			return ordered[i].RequestID < ordered[j].RequestID
		}
		if ordered[i].StealerID != ordered[j].StealerID {
			return ordered[i].StealerID < ordered[j].StealerID
		}
		return ordered[i].BuffKey < ordered[j].BuffKey
	})

	outcomes := make([]BatchOutcome, 0, len(ordered))
	movedInBatch := make(map[string]struct{})
	for _, req := range ordered {
		result, err := a.adjudicateLocked(req, movedInBatch)
		if err != nil {
			a.stats.Rejected++
		}
		outcomes = append(outcomes, BatchOutcome{
			RequestID: req.RequestID,
			TargetID:  req.TargetID,
			Result:    result,
			Err:       err,
		})
	}
	return outcomes, nil
}

// Snapshot exports the full arbiter state.
func (a *BuffLarcenyArbiter) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	snap := larcenySnapshot{
		Version:        larcenySnapshotVersion,
		Config:         a.cfg,
		Frame:          a.frame,
		NextInstanceID: a.nextInstanceID,
		Instances:      make([]BuffInstance, 0, len(a.instances)),
		Charges:        make(map[string]int, len(a.charges)),
		Cooldowns:      make(map[string]int, len(a.cooldowns)),
		SeenRequests:   make([]string, 0, len(a.seen)),
		ImmuneOwners:   make([]string, 0, len(a.immune)),
		Steals:         a.stats.Steals,
		Rejected:       a.stats.Rejected,
		Expired:        a.stats.Expired,
	}
	for _, instance := range a.instances {
		snap.Instances = append(snap.Instances, *instance)
	}
	sort.Slice(snap.Instances, func(i, j int) bool {
		return snap.Instances[i].InstanceID < snap.Instances[j].InstanceID
	})
	for stealerID, charges := range a.charges {
		snap.Charges[stealerID] = charges
	}
	for stealerID, cooldown := range a.cooldowns {
		snap.Cooldowns[stealerID] = cooldown
	}
	for requestID := range a.seen {
		snap.SeenRequests = append(snap.SeenRequests, requestID)
	}
	sort.Strings(snap.SeenRequests)
	for ownerID, immune := range a.immune {
		if immune {
			snap.ImmuneOwners = append(snap.ImmuneOwners, ownerID)
		}
	}
	sort.Strings(snap.ImmuneOwners)

	return json.Marshal(snap)
}

// Restore replaces the full arbiter state from a snapshot.
func (a *BuffLarcenyArbiter) Restore(data []byte) error {
	if len(data) == 0 || len(strings.TrimSpace(string(data))) == 0 {
		return ErrBadSnapshot
	}

	var snap larcenySnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if snap.Version != larcenySnapshotVersion || snap.Frame < 0 {
		return ErrBadSnapshot
	}
	if snap.NextInstanceID == 0 && len(snap.Instances) > 0 {
		return ErrBadSnapshot
	}
	if snap.Steals < 0 || snap.Rejected < 0 || snap.Expired < 0 {
		return ErrBadSnapshot
	}

	instances := make(map[string]*BuffInstance, len(snap.Instances))
	owned := make(map[string]map[string]*BuffInstance)
	for _, raw := range snap.Instances {
		if isBlank(raw.InstanceID) || isBlank(raw.OwnerID) || isBlank(raw.Key) || isBlank(raw.SourceID) {
			return ErrBadSnapshot
		}
		if raw.Category != BuffStealable && raw.Category != BuffAnchored {
			return ErrBadSnapshot
		}
		if raw.Stacks <= 0 || raw.RemainingFrames <= 0 || raw.ExpiresAt <= snap.Frame {
			return ErrBadSnapshot
		}
		if raw.RemainingFrames != raw.ExpiresAt-snap.Frame {
			return ErrBadSnapshot
		}
		if snap.Config.MaxStacksPerBuff > 0 && raw.Stacks > snap.Config.MaxStacksPerBuff {
			return ErrBadSnapshot
		}
		if _, exists := instances[raw.InstanceID]; exists {
			return ErrBadSnapshot
		}
		instance := raw
		instances[instance.InstanceID] = &instance
		bucket := owned[instance.OwnerID]
		if bucket == nil {
			bucket = make(map[string]*BuffInstance)
			owned[instance.OwnerID] = bucket
		}
		bucket[instance.InstanceID] = &instance
	}

	charges := make(map[string]int, len(snap.Charges))
	for stealerID, value := range snap.Charges {
		if isBlank(stealerID) || value < 0 {
			return ErrBadSnapshot
		}
		charges[stealerID] = value
	}
	cooldowns := make(map[string]int, len(snap.Cooldowns))
	for stealerID, value := range snap.Cooldowns {
		if isBlank(stealerID) || value < 0 {
			return ErrBadSnapshot
		}
		cooldowns[stealerID] = value
	}
	seen := make(map[string]struct{}, len(snap.SeenRequests))
	for _, requestID := range snap.SeenRequests {
		if isBlank(requestID) {
			return ErrBadSnapshot
		}
		if _, exists := seen[requestID]; exists {
			return ErrBadSnapshot
		}
		seen[requestID] = struct{}{}
	}
	immune := make(map[string]bool, len(snap.ImmuneOwners))
	for _, ownerID := range snap.ImmuneOwners {
		if isBlank(ownerID) {
			return ErrBadSnapshot
		}
		immune[ownerID] = true
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	a.cfg = snap.Config
	a.frame = snap.Frame
	a.nextInstanceID = snap.NextInstanceID
	a.instances = instances
	a.owned = owned
	a.charges = charges
	a.cooldowns = cooldowns
	a.seen = seen
	a.immune = immune
	a.stats = LarcenyStats{
		Instances: len(instances),
		Steals:    snap.Steals,
		Rejected:  snap.Rejected,
		Expired:   snap.Expired,
	}
	return nil
}

func (a *BuffLarcenyArbiter) adjudicateLocked(req StealRequest, movedInBatch map[string]struct{}) (StealResult, error) {
	if req.Frame < 0 || req.Distance < 0 || isBlank(req.RequestID) ||
		isBlank(req.StealerID) || isBlank(req.TargetID) {
		return StealResult{}, ErrInvalidRequest
	}
	if _, exists := a.seen[req.RequestID]; exists {
		return StealResult{}, ErrDuplicateRequest
	}
	if req.Frame < a.frame {
		return StealResult{}, ErrFrameRegression
	}
	if req.Frame > a.frame {
		a.advanceFrameLocked(req.Frame)
	}

	if a.immune[req.TargetID] {
		a.seen[req.RequestID] = struct{}{}
		return StealResult{}, ErrStealImmune
	}

	charges := a.chargesForLocked(req.StealerID)
	if charges <= 0 {
		return StealResult{}, ErrNoCharges
	}
	if nextAllowed, exists := a.cooldowns[req.StealerID]; exists && a.frame < nextAllowed {
		return StealResult{}, ErrCooldown
	}

	a.charges[req.StealerID] = charges - 1
	a.seen[req.RequestID] = struct{}{}
	a.cooldowns[req.StealerID] = addFrameCooldown(a.frame, a.cfg.CooldownFrames)

	result := StealResult{
		RequestID:  req.RequestID,
		StealerID:  req.StealerID,
		TargetID:   req.TargetID,
		Frame:      req.Frame,
		ChargeLeft: charges - 1,
	}
	a.transferLocked(&result, req, movedInBatch)
	return result, nil
}

func (a *BuffLarcenyArbiter) transferLocked(result *StealResult, req StealRequest, movedInBatch map[string]struct{}) {
	candidates := make([]*BuffInstance, 0)
	for _, instance := range a.owned[req.TargetID] {
		if instance.Category != BuffStealable {
			continue
		}
		if req.BuffKey != "" && instance.Key != req.BuffKey {
			continue
		}
		candidates = append(candidates, instance)
	}
	sort.Slice(candidates, func(i, j int) bool {
		return compareTransfer(*candidates[i], *candidates[j]) < 0
	})

	limit := a.cfg.MaxTransfersPerRequest
	if limit < 0 {
		limit = 0
	}
	if limit > len(candidates) {
		limit = len(candidates)
	}
	if limit == 0 {
		return
	}
	a.stats.Steals++

	minInherit := nonNegative(a.cfg.MinInheritFrames)
	for _, instance := range candidates[:limit] {
		remaining := instance.ExpiresAt - a.frame
		if remaining < 0 {
			remaining = 0
		}
		instance.RemainingFrames = remaining

		if remaining < minInherit && a.frame > 0 {
			expired := *instance
			expired.OwnerID = req.StealerID
			expired.SourceID = req.StealerID
			a.removeOwnerLocked(instance)
			a.stats.Expired++
			result.ExpiredImmediately = append(result.ExpiredImmediately, expired)
			continue
		}

		if existing := a.findKeySourceLocked(req.StealerID, instance.Key, req.StealerID, instance.InstanceID, movedInBatch); existing != nil {
			existing.RemainingFrames = existing.ExpiresAt - a.frame
			available := a.cfg.MaxStacksPerBuff - existing.Stacks
			if available < 0 {
				available = 0
			}
			if instance.Stacks >= available {
				existing.Stacks = a.cfg.MaxStacksPerBuff
			} else {
				existing.Stacks += instance.Stacks
			}
			a.removeOwnerLocked(instance)
			result.Merged = append(result.Merged, *existing)
			continue
		}

		a.removeOwnerLocked(instance)
		instance.OwnerID = req.StealerID
		instance.SourceID = req.StealerID
		a.addOwnerLocked(instance)
		if movedInBatch != nil {
			movedInBatch[instance.InstanceID] = struct{}{}
		}
		result.Transferred = append(result.Transferred, *instance)
	}
}

func (a *BuffLarcenyArbiter) advanceFrameLocked(frame int) {
	a.frame = frame
	a.expireLocked(frame)
}

func (a *BuffLarcenyArbiter) expireLocked(frame int) int {
	expired := 0
	for _, instance := range a.instances {
		if instance.ExpiresAt <= frame {
			a.removeOwnerLocked(instance)
			expired++
			continue
		}
		instance.RemainingFrames = instance.ExpiresAt - frame
	}
	a.stats.Expired += expired
	return expired
}

func (a *BuffLarcenyArbiter) chargesForLocked(stealerID string) int {
	if charges, ok := a.charges[stealerID]; ok {
		return charges
	}
	charges := nonNegative(a.cfg.SkillCharges)
	a.charges[stealerID] = charges
	return charges
}

func (a *BuffLarcenyArbiter) findKeySourceLocked(ownerID, key, sourceID, excludeInstanceID string, excludedInstanceIDs map[string]struct{}) *BuffInstance {
	var found *BuffInstance
	for _, instance := range a.owned[ownerID] {
		if instance.InstanceID == excludeInstanceID {
			continue
		}
		if _, excluded := excludedInstanceIDs[instance.InstanceID]; excluded {
			continue
		}
		if instance.Key == key && instance.SourceID == sourceID {
			if found == nil || compareTransfer(*instance, *found) < 0 {
				found = instance
			}
		}
	}
	return found
}

func (a *BuffLarcenyArbiter) addOwnerLocked(instance *BuffInstance) {
	bucket := a.owned[instance.OwnerID]
	if bucket == nil {
		bucket = make(map[string]*BuffInstance)
		a.owned[instance.OwnerID] = bucket
	}
	bucket[instance.InstanceID] = instance
	a.instances[instance.InstanceID] = instance
}

func (a *BuffLarcenyArbiter) removeOwnerLocked(instance *BuffInstance) {
	bucket := a.owned[instance.OwnerID]
	if bucket != nil {
		delete(bucket, instance.InstanceID)
		if len(bucket) == 0 {
			delete(a.owned, instance.OwnerID)
		}
	}
	delete(a.instances, instance.InstanceID)
}

func (a *BuffLarcenyArbiter) nextInstanceIDLocked() string {
	for {
		a.nextInstanceID++
		id := fmt.Sprintf("buff-%d", a.nextInstanceID)
		if _, exists := a.instances[id]; !exists {
			return id
		}
	}
}

func compareTransfer(left, right BuffInstance) int {
	if left.RemainingFrames != right.RemainingFrames {
		if left.RemainingFrames < right.RemainingFrames {
			return -1
		}
		return 1
	}
	if left.Key != right.Key {
		if left.Key < right.Key {
			return -1
		}
		return 1
	}
	if left.SourceID != right.SourceID {
		if left.SourceID < right.SourceID {
			return -1
		}
		return 1
	}
	if left.InstanceID < right.InstanceID {
		return -1
	}
	if left.InstanceID > right.InstanceID {
		return 1
	}
	return 0
}

func compareLookup(left, right BuffInstance) int {
	if left.Key != right.Key {
		if left.Key < right.Key {
			return -1
		}
		return 1
	}
	if left.SourceID != right.SourceID {
		if left.SourceID < right.SourceID {
			return -1
		}
		return 1
	}
	return compareTransfer(left, right)
}

func addFrameCooldown(frame, cooldown int) int {
	cooldown = nonNegative(cooldown)
	if frame > math.MaxInt-cooldown {
		return math.MaxInt
	}
	return frame + cooldown
}

func nonNegative(value int) int {
	if value < 0 {
		return 0
	}
	return value
}

func isBlank(value string) bool {
	return strings.TrimSpace(value) == ""
}
