package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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

// PushReplyAllowlist validates pushed tunnel configurations against the
// registered option set and applies them atomically.
type PushReplyAllowlist struct {
	cfg PushConfig
	mu  sync.Mutex
}

// NewPushReplyAllowlist builds an empty allow list with the given limits.
func NewPushReplyAllowlist(cfg PushConfig) *PushReplyAllowlist {
	return &PushReplyAllowlist{cfg: cfg}
}

// Config returns the limits the allow list was built with.
func (a *PushReplyAllowlist) Config() PushConfig {
	return a.cfg
}

// RegisterOption adds one acceptable option to the allow list.
func (a *PushReplyAllowlist) RegisterOption(spec OptionSpec) error {
	return errNotImplemented
}

// RegisterPrefix adds one route prefix that pushed prefixes must fall within.
func (a *PushReplyAllowlist) RegisterPrefix(prefix string) error {
	return errNotImplemented
}

// RegisterResolver adds one resolver address that pushed entries may name.
func (a *PushReplyAllowlist) RegisterResolver(addr string) error {
	return errNotImplemented
}

// Parse turns a pushed payload into an ordered key/value sequence.
func (a *PushReplyAllowlist) Parse(payload string) ([]Option, error) {
	return nil, errNotImplemented
}

// Validate checks a parsed sequence without changing the applied state.
func (a *PushReplyAllowlist) Validate(options []Option) error {
	return errNotImplemented
}

// Apply parses, validates and publishes one configuration as a whole.
func (a *PushReplyAllowlist) Apply(payload string) (ApplyResult, error) {
	return ApplyResult{}, errNotImplemented
}

// Current returns the applied configuration.
func (a *PushReplyAllowlist) Current() PushState {
	return PushState{}
}

// Revision returns the applied revision, starting at zero.
func (a *PushReplyAllowlist) Revision() int {
	return 0
}

// Stats reports registered option, route and resolver counters.
func (a *PushReplyAllowlist) Stats() PushStats {
	return PushStats{}
}

// Snapshot exports the applied configuration and revision.
func (a *PushReplyAllowlist) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the applied configuration from a snapshot.
func (a *PushReplyAllowlist) Restore(data []byte) error {
	return errNotImplemented
}
