package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"unicode"
)

// Errors reported while registering options and while validating and applying
// a pushed configuration.
var (
	ErrInvalidConfig      = errors.New("invalid push config")
	ErrInvalidOption      = errors.New("invalid option spec")
	ErrOptionExists       = errors.New("option already registered")
	ErrOptionNotFound     = errors.New("option not registered")
	ErrDuplicateSingle    = errors.New("single-value option repeated")
	ErrInvalidValue       = errors.New("invalid option value")
	ErrPrefixOutOfRange   = errors.New("route prefix out of range")
	ErrResolverNotAllowed = errors.New("resolver address not registered")
	ErrOverBudget         = errors.New("option budget exceeded")
	ErrApplyRejected      = errors.New("apply rejected")
	ErrBadSnapshot        = errors.New("malformed push snapshot")
)

// ValueKind selects how one option value is parsed and checked.
type ValueKind int

const (
	KindString ValueKind = iota
	KindUint
	KindBool
	KindPrefixList
	KindResolverList
)

// OptionSpec describes one option the endpoint is willing to accept.
type OptionSpec struct {
	Key         string
	Kind        ValueKind
	SingleValue bool
	MinUint     uint64
	MaxUint     uint64
}

// PushConfig carries the limits applied to one pushed configuration.
type PushConfig struct {
	MaxRoutes     int
	MaxResolvers  int
	MaxStateBytes int
}

// Option is one parsed key/value pair. The value keeps everything after the
// first equals sign, trimmed of surrounding spaces.
type Option struct {
	Key   string
	Value string
}

// ApplyResult is returned after a configuration has been applied.
type ApplyResult struct {
	Revision  int
	Options   map[string][]string
	Routes    []string
	Resolvers []string
}

// PushState is the currently applied configuration.
type PushState struct {
	Revision  int
	Options   map[string][]string
	Routes    []string
	Resolvers []string
}

// PushStats reports registry and apply counters.
type PushStats struct {
	Options   int
	Routes    int
	Resolvers int
	Revision  int
	Rejected  int
}

// snapshotMagic and snapshotVersion identify the on-disk snapshot envelope.
const (
	snapshotMagic   = "gsb/batch66-go-safety-net-06/push-reply-allowlist"
	snapshotVersion = 1
)

// snapshotEnvelope is the JSON form produced by Snapshot and accepted by
// Restore. The magic and version make unrecognizable payloads fail closed.
type snapshotEnvelope struct {
	Magic   string    `json:"magic"`
	Version int       `json:"version"`
	State   PushState `json:"state"`
}

// stateBatch is the encoded configuration batch measured against
// MaxStateBytes during the landing phase.
type stateBatch struct {
	Options   map[string][]string `json:"options"`
	Routes    []string            `json:"routes"`
	Resolvers []string            `json:"resolvers"`
}

// pushPlan is the fully validated, not-yet-published configuration. Every
// slice and map is freshly allocated so the plan can be landed atomically
// without touching the previous published state.
type pushPlan struct {
	options   map[string][]string
	routes    []string
	resolvers []string
}

// PushReplyAllowlist validates pushed tunnel configurations against the
// registered option set and applies them atomically.
type PushReplyAllowlist struct {
	cfg PushConfig

	mu sync.Mutex

	specs       map[string]OptionSpec
	optionOrder []string

	prefixes  map[netip.Prefix]struct{}
	resolvers map[string]struct{}

	state    PushState
	rejected int
}

// NewPushReplyAllowlist builds an empty allow list with the given limits.
func NewPushReplyAllowlist(cfg PushConfig) *PushReplyAllowlist {
	return &PushReplyAllowlist{
		cfg:       cfg,
		specs:     make(map[string]OptionSpec),
		prefixes:  make(map[netip.Prefix]struct{}),
		resolvers: make(map[string]struct{}),
	}
}

// Config returns the limits the allow list was built with.
func (a *PushReplyAllowlist) Config() PushConfig {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cfg
}

// RegisterOption adds one acceptable option to the allow list.
func (a *PushReplyAllowlist) RegisterOption(spec OptionSpec) error {
	if !validOptionKey(spec.Key) {
		return ErrInvalidOption
	}
	switch spec.Kind {
	case KindString, KindUint, KindBool, KindPrefixList, KindResolverList:
	default:
		return ErrInvalidOption
	}
	if spec.Kind == KindUint && spec.MinUint > spec.MaxUint {
		return ErrInvalidOption
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	if _, exists := a.specs[spec.Key]; exists {
		return ErrOptionExists
	}
	a.specs[spec.Key] = spec
	a.optionOrder = append(a.optionOrder, spec.Key)
	return nil
}

// RegisterPrefix adds one route prefix that pushed prefixes must fall within.
// The registry keeps the masked canonical form, so equivalent spellings of
// the same network collapse to one entry and re-registration is idempotent.
func (a *PushReplyAllowlist) RegisterPrefix(prefix string) error {
	parsed, err := netip.ParsePrefix(strings.TrimSpace(prefix))
	if err != nil {
		return ErrInvalidOption
	}
	canonical := parsed.Masked()

	a.mu.Lock()
	defer a.mu.Unlock()
	a.prefixes[canonical] = struct{}{}
	return nil
}

// RegisterResolver adds one resolver address that pushed entries may name.
func (a *PushReplyAllowlist) RegisterResolver(addr string) error {
	parsed, err := netip.ParseAddr(strings.TrimSpace(addr))
	if err != nil {
		return ErrInvalidOption
	}
	canonical := parsed.String()

	a.mu.Lock()
	defer a.mu.Unlock()
	a.resolvers[canonical] = struct{}{}
	return nil
}

// Parse turns a pushed payload into an ordered key/value sequence.
func (a *PushReplyAllowlist) Parse(payload string) ([]Option, error) {
	return parsePayload(payload)
}

// Validate checks a parsed sequence without changing the applied state.
func (a *PushReplyAllowlist) Validate(options []Option) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	_, err := a.buildPlanLocked(options)
	return err
}

// Apply parses, validates and publishes one configuration as a whole.
func (a *PushReplyAllowlist) Apply(payload string) (ApplyResult, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	options, err := a.Parse(payload)
	if err != nil {
		a.rejected++
		return ApplyResult{}, err
	}

	plan, err := a.buildPlanLocked(options)
	if err != nil {
		a.rejected++
		return ApplyResult{}, err
	}

	next, err := a.landLocked(plan)
	if err != nil {
		a.rejected++
		return ApplyResult{}, err
	}

	return ApplyResult{
		Revision:  next.Revision,
		Options:   cloneStringMap(next.Options),
		Routes:    cloneStrings(next.Routes),
		Resolvers: cloneStrings(next.Resolvers),
	}, nil
}

// Current returns the applied configuration as an isolated deep copy.
func (a *PushReplyAllowlist) Current() PushState {
	a.mu.Lock()
	defer a.mu.Unlock()
	return cloneState(a.state)
}

// Revision returns the applied revision, starting at zero.
func (a *PushReplyAllowlist) Revision() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.state.Revision
}

// Stats reports the current configuration counters, revision and rejections.
func (a *PushReplyAllowlist) Stats() PushStats {
	a.mu.Lock()
	defer a.mu.Unlock()
	return PushStats{
		Options:   len(a.state.Options),
		Routes:    len(a.state.Routes),
		Resolvers: len(a.state.Resolvers),
		Revision:  a.state.Revision,
		Rejected:  a.rejected,
	}
}

// Snapshot exports the applied configuration and its revision.
func (a *PushReplyAllowlist) Snapshot() ([]byte, error) {
	a.mu.Lock()
	state := cloneState(a.state)
	a.mu.Unlock()

	data, err := json.Marshal(snapshotEnvelope{
		Magic:   snapshotMagic,
		Version: snapshotVersion,
		State:   state,
	})
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the applied configuration from a snapshot. A rejected
// snapshot leaves the current configuration untouched.
func (a *PushReplyAllowlist) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var envelope snapshotEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return ErrBadSnapshot
	}
	if envelope.Magic != snapshotMagic || envelope.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	restored := cloneState(envelope.State)

	a.mu.Lock()
	defer a.mu.Unlock()
	a.state = restored
	return nil
}

// validOptionKey reports whether a registered key is non-empty and contains
// no whitespace or equals sign.
func validOptionKey(key string) bool {
	if key == "" || strings.ContainsRune(key, '=') {
		return false
	}
	for _, r := range key {
		if unicode.IsSpace(r) {
			return false
		}
	}
	return true
}

// parsePayload implements the line-oriented grammar shared by Parse and Apply.
func parsePayload(payload string) ([]Option, error) {
	options := make([]Option, 0)
	for _, rawLine := range strings.Split(payload, "\n") {
		line := strings.TrimSuffix(rawLine, "\r")
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "#") {
			continue
		}

		equals := strings.IndexByte(line, '=')
		if equals < 0 || equals == 0 {
			return nil, ErrInvalidConfig
		}

		key := line[:equals]
		value := strings.TrimSpace(line[equals+1:])
		options = append(options, Option{Key: key, Value: value})
	}

	if len(options) == 0 {
		return nil, ErrInvalidConfig
	}
	return options, nil
}

// buildPlanLocked runs every validation rule and materializes the candidate
// configuration. The caller must hold a.mu.
func (a *PushReplyAllowlist) buildPlanLocked(options []Option) (*pushPlan, error) {
	// Rule ④: exact key whitelist. Similar or prefixed names never match.
	for _, option := range options {
		if _, registered := a.specs[option.Key]; !registered {
			return nil, ErrOptionNotFound
		}
	}

	// Rule ⑤: a single-value key appearing twice invalidates the whole batch,
	// even when both values are identical.
	seenSingle := make(map[string]struct{})
	for _, option := range options {
		if !a.specs[option.Key].SingleValue {
			continue
		}
		if _, repeated := seenSingle[option.Key]; repeated {
			return nil, ErrDuplicateSingle
		}
		seenSingle[option.Key] = struct{}{}
	}

	plan := &pushPlan{options: make(map[string][]string)}

	for _, option := range options {
		spec := a.specs[option.Key]

		switch spec.Kind {
		case KindString:
			if option.Value == "" {
				return nil, ErrInvalidValue
			}
			plan.options[option.Key] = append(plan.options[option.Key], option.Value)

		case KindBool:
			if option.Value != "true" && option.Value != "false" {
				return nil, ErrInvalidValue
			}
			plan.options[option.Key] = append(plan.options[option.Key], option.Value)

		case KindUint:
			value, err := parseDecimalUint(option.Value)
			if err != nil || value < spec.MinUint || value > spec.MaxUint {
				return nil, ErrInvalidValue
			}
			plan.options[option.Key] = append(plan.options[option.Key], option.Value)

		case KindPrefixList:
			routes, err := a.validatePrefixItems(option.Value)
			if err != nil {
				return nil, err
			}
			plan.routes = append(plan.routes, routes...)
			// The generic option view keeps the declared line verbatim; only
			// prefix-list entries are split into the routing table.
			plan.options[option.Key] = append(plan.options[option.Key], option.Value)

		case KindResolverList:
			resolvers, err := a.validateResolverItems(option.Value)
			if err != nil {
				return nil, err
			}
			plan.resolvers = append(plan.resolvers, resolvers...)
			plan.options[option.Key] = append(plan.options[option.Key], option.Value)

		default:
			// Registration rejects unknown kinds, so this is defensive.
			return nil, ErrInvalidOption
		}
	}

	// Rule ⑨: budgets count declared list items across every occurrence.
	if len(plan.routes) > a.cfg.MaxRoutes {
		return nil, ErrOverBudget
	}
	if len(plan.resolvers) > a.cfg.MaxResolvers {
		return nil, ErrOverBudget
	}

	return plan, nil
}

// validatePrefixItems splits one prefix-list value, parses every item,
// requires mask normalization and containment inside a registered prefix.
func (a *PushReplyAllowlist) validatePrefixItems(value string) ([]string, error) {
	items := strings.Split(value, ",")
	routes := make([]string, 0, len(items))
	for _, rawItem := range items {
		item := strings.TrimSpace(rawItem)
		if item == "" {
			return nil, ErrInvalidValue
		}

		prefix, err := netip.ParsePrefix(item)
		if err != nil {
			return nil, ErrInvalidValue
		}
		masked := prefix.Masked()
		if prefix != masked {
			return nil, ErrInvalidValue
		}
		if !a.prefixAllowed(masked) {
			return nil, ErrPrefixOutOfRange
		}
		routes = append(routes, masked.String())
	}
	return routes, nil
}

// validateResolverItems splits one resolver-list value and requires every
// non-empty item to be present in the registered resolver set.
func (a *PushReplyAllowlist) validateResolverItems(value string) ([]string, error) {
	items := strings.Split(value, ",")
	resolvers := make([]string, 0, len(items))
	for _, rawItem := range items {
		item := strings.TrimSpace(rawItem)
		if item == "" {
			return nil, ErrInvalidValue
		}

		key := item
		if addr, err := netip.ParseAddr(item); err == nil {
			key = addr.String()
		}
		if _, allowed := a.resolvers[key]; !allowed {
			return nil, ErrResolverNotAllowed
		}
		resolvers = append(resolvers, key)
	}
	return resolvers, nil
}

// prefixAllowed reports whether the candidate network is equally or more
// specific than one of the registered prefixes and lies inside it.
func (a *PushReplyAllowlist) prefixAllowed(candidate netip.Prefix) bool {
	for registered := range a.prefixes {
		if candidate.Bits() >= registered.Bits() && registered.Contains(candidate.Addr()) {
			return true
		}
	}
	return false
}

// landLocked stages the validated batch in registration order, measures its
// encoded size and publishes it only when the whole batch lands. The previous
// state is never mutated, so any landing failure leaves the last successful
// configuration and revision intact. The caller must hold a.mu.
func (a *PushReplyAllowlist) landLocked(plan *pushPlan) (PushState, error) {
	options := make(map[string][]string, len(plan.options))
	for _, key := range a.optionOrder {
		if values, present := plan.options[key]; present {
			options[key] = cloneStrings(values)
		}
	}
	// Defensive fallback for keys present in the plan but missing from the
	// registration order (cannot happen through RegisterOption).
	for key, values := range plan.options {
		if _, present := options[key]; !present {
			options[key] = cloneStrings(values)
		}
	}

	next := PushState{
		Revision:  a.state.Revision + 1,
		Options:   options,
		Routes:    cloneStrings(plan.routes),
		Resolvers: cloneStrings(plan.resolvers),
	}

	encoded, err := json.Marshal(stateBatch{
		Options:   next.Options,
		Routes:    next.Routes,
		Resolvers: next.Resolvers,
	})
	if err != nil {
		return PushState{}, fmt.Errorf("%w: %v", ErrApplyRejected, err)
	}
	if len(encoded) > a.cfg.MaxStateBytes {
		return PushState{}, fmt.Errorf("%w: encoded batch is %d bytes but MaxStateBytes is %d",
			ErrApplyRejected, len(encoded), a.cfg.MaxStateBytes)
	}

	a.state = next
	return next, nil
}

// parseDecimalUint accepts only non-empty strings of ASCII decimal digits and
// returns the parsed value. Overflow is reported as an error.
func parseDecimalUint(value string) (uint64, error) {
	if value == "" {
		return 0, errors.New("empty uint")
	}
	for _, r := range value {
		if r < '0' || r > '9' {
			return 0, errors.New("not a decimal integer")
		}
	}
	parsed, err := strconv.ParseUint(value, 10, 64)
	if err != nil {
		return 0, err
	}
	return parsed, nil
}

func cloneStrings(values []string) []string {
	if values == nil {
		return nil
	}
	cloned := make([]string, len(values))
	copy(cloned, values)
	return cloned
}

func cloneStringMap(values map[string][]string) map[string][]string {
	if values == nil {
		return nil
	}
	cloned := make(map[string][]string, len(values))
	for key, list := range values {
		cloned[key] = cloneStrings(list)
	}
	return cloned
}

func cloneState(state PushState) PushState {
	return PushState{
		Revision:  state.Revision,
		Options:   cloneStringMap(state.Options),
		Routes:    cloneStrings(state.Routes),
		Resolvers: cloneStrings(state.Resolvers),
	}
}
