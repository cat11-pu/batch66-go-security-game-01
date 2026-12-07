package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while driving keyboard-interactive prompt rounds.
var (
	ErrInvalidRequest     = errors.New("invalid request")
	ErrRoundNotFound      = errors.New("round not found")
	ErrRoundExists        = errors.New("round already exists")
	ErrRoundActive        = errors.New("another round is still live for this user")
	ErrRoundClosed        = errors.New("round is closed")
	ErrPromptBudget       = errors.New("prompt budget exceeded")
	ErrSequenceOutOfOrder = errors.New("prompt sequence out of order")
	ErrPromptNotFound     = errors.New("prompt not found")
	ErrAnswerBudget       = errors.New("answer byte budget exceeded")
	ErrDuplicateAnswer    = errors.New("answer already recorded")
	ErrBadSnapshot        = errors.New("malformed prompt round snapshot")
)

// RoundConfig carries the per-round prompt count and answer byte bounds.
type RoundConfig struct {
	MaxPrompts     int
	MaxAnswerBytes int
}

// RoundState names the lifecycle position of one prompt round.
type RoundState string

const (
	// RoundOpen accepts prompts and answers.
	RoundOpen RoundState = "open"
	// RoundCompleted means every prompt was answered and confirmed.
	RoundCompleted RoundState = "completed"
	// RoundPartial means only the answered prompts were confirmed.
	RoundPartial RoundState = "partial"
	// RoundTerminated means the round was stopped and its answers discarded.
	RoundTerminated RoundState = "terminated"
)

// Prompt is one named prompt with an explicit sequence number and echo flag.
type Prompt struct {
	Sequence int
	Text     string
	Echo     bool
}

// RoundSpec is the opening form of one prompt round with its fixed budgets.
type RoundSpec struct {
	User        string
	PromptCount int
	ByteBudget  int
}

// RoundInfo reports the retained state of one prompt round.
type RoundInfo struct {
	RoundID     string
	User        string
	State       RoundState
	PromptCount int
	Answered    int
	Bytes       int
	ByteBudget  int
	Confirmed   int
}

// KbdintStats reports round and answer counts.
type KbdintStats struct {
	Rounds     int
	Completed  int
	Partial    int
	Terminated int
	Prompts    int
	Answers    int
	Bytes      int
}

// KbdintPromptBinding owns prompt rounds, their prompts and the answers
// confirmed against each round budget.
type KbdintPromptBinding struct {
	cfg RoundConfig
	mu  sync.Mutex
}

// NewKbdintPromptBinding builds an empty prompt binding.
func NewKbdintPromptBinding(cfg RoundConfig) *KbdintPromptBinding {
	return &KbdintPromptBinding{cfg: cfg}
}

// Config returns the per-round bounds the binding was built with.
func (b *KbdintPromptBinding) Config() RoundConfig {
	return b.cfg
}

// BeginRound opens one round and fixes its prompt count and answer bytes.
func (b *KbdintPromptBinding) BeginRound(roundID string, spec RoundSpec) error {
	return errNotImplemented
}

// AddPrompt appends the next prompt of an open round.
func (b *KbdintPromptBinding) AddPrompt(roundID string, prompt Prompt) error {
	return errNotImplemented
}

// Answer records the answer of the next prompt sequence.
func (b *KbdintPromptBinding) Answer(roundID string, sequence int, answer string) error {
	return errNotImplemented
}

// Confirm closes an open round, fully or partially depending on answers.
func (b *KbdintPromptBinding) Confirm(roundID string) (RoundInfo, error) {
	return RoundInfo{}, errNotImplemented
}

// TerminateRound stops an open or partial round and discards its answers.
func (b *KbdintPromptBinding) TerminateRound(roundID string) error {
	return errNotImplemented
}

// Round returns the retained state of one round.
func (b *KbdintPromptBinding) Round(roundID string) (RoundInfo, error) {
	return RoundInfo{}, errNotImplemented
}

// Pending returns the prompts of an open round that still need an answer.
func (b *KbdintPromptBinding) Pending(roundID string) ([]Prompt, error) {
	return nil, errNotImplemented
}

// Stats reports round and retained answer counts.
func (b *KbdintPromptBinding) Stats() KbdintStats {
	return KbdintStats{}
}

// Snapshot exports rounds, prompts, answers, budgets and states.
func (b *KbdintPromptBinding) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole binding state from a snapshot.
func (b *KbdintPromptBinding) Restore(data []byte) error {
	return errNotImplemented
}
