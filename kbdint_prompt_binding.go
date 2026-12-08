package task

import (
	"encoding/json"
	"errors"
	"strings"
	"sync"
)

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

// answerRecord is one confirmed answer. Echo answers keep only a
// confirmation marker and never the original text.
type answerRecord struct {
	Sequence int    `json:"sequence"`
	Text     string `json:"text,omitempty"`
	Echo     bool   `json:"echo"`
	Bytes    int    `json:"bytes"`
}

// promptRound is the retained state of one round.
type promptRound struct {
	id          string
	user        string
	state       RoundState
	promptCount int
	byteBudget  int
	prompts     []Prompt
	answers     []answerRecord
	answered    int
	bytes       int
	confirmed   int
}

func (r *promptRound) info() RoundInfo {
	return RoundInfo{
		RoundID:     r.id,
		User:        r.user,
		State:       r.state,
		PromptCount: r.promptCount,
		Answered:    r.answered,
		Bytes:       r.bytes,
		ByteBudget:  r.byteBudget,
		Confirmed:   r.confirmed,
	}
}

// terminate stops the round and discards every recorded answer.
func (r *promptRound) terminate() {
	r.state = RoundTerminated
	r.answers = nil
	r.answered = 0
	r.bytes = 0
	r.confirmed = 0
}

// KbdintPromptBinding owns prompt rounds, their prompts and the answers
// confirmed against each round budget.
type KbdintPromptBinding struct {
	cfg    RoundConfig
	mu     sync.Mutex
	rounds map[string]*promptRound
	order  []string
}

// NewKbdintPromptBinding builds an empty prompt binding.
func NewKbdintPromptBinding(cfg RoundConfig) *KbdintPromptBinding {
	return &KbdintPromptBinding{cfg: cfg, rounds: make(map[string]*promptRound)}
}

// Config returns the per-round bounds the binding was built with.
func (b *KbdintPromptBinding) Config() RoundConfig {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.cfg
}

// liveSlot reports whether the user still occupies a round slot, that is an
// open or partial round. Completed and terminated rounds free the slot.
func (b *KbdintPromptBinding) liveSlot(user string) bool {
	for _, id := range b.order {
		r := b.rounds[id]
		if r.user == user && (r.state == RoundOpen || r.state == RoundPartial) {
			return true
		}
	}
	return false
}

// BeginRound opens one round and fixes its prompt count and answer bytes.
func (b *KbdintPromptBinding) BeginRound(roundID string, spec RoundSpec) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if strings.TrimSpace(roundID) == "" || strings.TrimSpace(spec.User) == "" {
		return ErrInvalidRequest
	}
	if spec.PromptCount < 1 || spec.PromptCount > b.cfg.MaxPrompts {
		return ErrInvalidRequest
	}
	if spec.ByteBudget < 0 || spec.ByteBudget > b.cfg.MaxAnswerBytes {
		return ErrInvalidRequest
	}
	if _, ok := b.rounds[roundID]; ok {
		return ErrRoundExists
	}
	if b.liveSlot(spec.User) {
		return ErrRoundActive
	}
	b.rounds[roundID] = &promptRound{
		id:          roundID,
		user:        spec.User,
		state:       RoundOpen,
		promptCount: spec.PromptCount,
		byteBudget:  spec.ByteBudget,
	}
	b.order = append(b.order, roundID)
	return nil
}

// AddPrompt appends the next prompt of an open round.
func (b *KbdintPromptBinding) AddPrompt(roundID string, prompt Prompt) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	r, ok := b.rounds[roundID]
	if !ok {
		return ErrRoundNotFound
	}
	if r.state != RoundOpen {
		return ErrRoundClosed
	}
	if prompt.Sequence != len(r.prompts)+1 {
		r.terminate()
		return ErrSequenceOutOfOrder
	}
	if len(r.prompts) >= r.promptCount {
		r.terminate()
		return ErrPromptBudget
	}
	r.prompts = append(r.prompts, prompt)
	return nil
}

// Answer records the answer of the next prompt sequence.
func (b *KbdintPromptBinding) Answer(roundID string, sequence int, answer string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	r, ok := b.rounds[roundID]
	if !ok {
		return ErrRoundNotFound
	}
	if r.state != RoundOpen {
		return ErrRoundClosed
	}
	if len(r.prompts) < r.promptCount {
		return ErrInvalidRequest
	}
	if sequence < 1 || sequence > r.promptCount {
		r.terminate()
		return ErrPromptNotFound
	}
	if sequence <= r.answered {
		r.terminate()
		return ErrDuplicateAnswer
	}
	if sequence != r.answered+1 {
		r.terminate()
		return ErrSequenceOutOfOrder
	}
	size := len(answer)
	if r.prompts[sequence-1].Echo {
		size = 0
	}
	if r.bytes+size > r.byteBudget {
		r.terminate()
		return ErrAnswerBudget
	}
	record := answerRecord{Sequence: sequence, Echo: r.prompts[sequence-1].Echo, Bytes: size}
	if !record.Echo {
		record.Text = answer
	}
	r.answers = append(r.answers, record)
	r.answered++
	r.bytes += size
	return nil
}

// Confirm closes an open round, fully or partially depending on answers.
func (b *KbdintPromptBinding) Confirm(roundID string) (RoundInfo, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	r, ok := b.rounds[roundID]
	if !ok {
		return RoundInfo{}, ErrRoundNotFound
	}
	if r.state != RoundOpen {
		return RoundInfo{}, ErrRoundClosed
	}
	if r.answered == r.promptCount {
		r.state = RoundCompleted
		r.confirmed = r.promptCount
		return r.info(), nil
	}
	r.state = RoundPartial
	r.confirmed = r.answered
	r.prompts = r.prompts[:r.confirmed]
	return r.info(), nil
}

// TerminateRound stops an open or partial round and discards its answers.
func (b *KbdintPromptBinding) TerminateRound(roundID string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	r, ok := b.rounds[roundID]
	if !ok {
		return ErrRoundNotFound
	}
	if r.state != RoundOpen && r.state != RoundPartial {
		return ErrRoundClosed
	}
	r.terminate()
	return nil
}

// Round returns the retained state of one round.
func (b *KbdintPromptBinding) Round(roundID string) (RoundInfo, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	r, ok := b.rounds[roundID]
	if !ok {
		return RoundInfo{}, ErrRoundNotFound
	}
	return r.info(), nil
}

// Pending returns the prompts of an open round that still need an answer.
func (b *KbdintPromptBinding) Pending(roundID string) ([]Prompt, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	r, ok := b.rounds[roundID]
	if !ok {
		return nil, ErrRoundNotFound
	}
	if r.state != RoundOpen {
		return nil, ErrRoundClosed
	}
	pending := make([]Prompt, len(r.prompts)-r.answered)
	copy(pending, r.prompts[r.answered:])
	return pending, nil
}

// Stats reports round and retained answer counts.
func (b *KbdintPromptBinding) Stats() KbdintStats {
	b.mu.Lock()
	defer b.mu.Unlock()
	stats := KbdintStats{Rounds: len(b.order)}
	for _, id := range b.order {
		r := b.rounds[id]
		switch r.state {
		case RoundCompleted:
			stats.Completed++
		case RoundPartial:
			stats.Partial++
		case RoundTerminated:
			stats.Terminated++
		}
		stats.Prompts += len(r.prompts)
		stats.Answers += r.answered
		stats.Bytes += r.bytes
	}
	return stats
}

const snapshotVersion = 1

type roundSnapshot struct {
	RoundID     string         `json:"round_id"`
	User        string         `json:"user"`
	State       RoundState     `json:"state"`
	PromptCount int            `json:"prompt_count"`
	ByteBudget  int            `json:"byte_budget"`
	Prompts     []Prompt       `json:"prompts"`
	Answers     []answerRecord `json:"answers"`
	Answered    int            `json:"answered"`
	Bytes       int            `json:"bytes"`
	Confirmed   int            `json:"confirmed"`
}

type snapshotFile struct {
	Version int             `json:"version"`
	Config  RoundConfig     `json:"config"`
	Rounds  []roundSnapshot `json:"rounds"`
}

// Snapshot exports rounds, prompts, answers, budgets and states.
func (b *KbdintPromptBinding) Snapshot() ([]byte, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	file := snapshotFile{Version: snapshotVersion, Config: b.cfg, Rounds: make([]roundSnapshot, 0, len(b.order))}
	for _, id := range b.order {
		r := b.rounds[id]
		prompts := make([]Prompt, len(r.prompts))
		copy(prompts, r.prompts)
		answers := make([]answerRecord, len(r.answers))
		copy(answers, r.answers)
		file.Rounds = append(file.Rounds, roundSnapshot{
			RoundID:     r.id,
			User:        r.user,
			State:       r.state,
			PromptCount: r.promptCount,
			ByteBudget:  r.byteBudget,
			Prompts:     prompts,
			Answers:     answers,
			Answered:    r.answered,
			Bytes:       r.bytes,
			Confirmed:   r.confirmed,
		})
	}
	return json.Marshal(file)
}

// Restore replaces the whole binding state from a snapshot.
func (b *KbdintPromptBinding) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}
	var file snapshotFile
	if err := json.Unmarshal(data, &file); err != nil {
		return ErrBadSnapshot
	}
	if file.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	rounds := make(map[string]*promptRound, len(file.Rounds))
	order := make([]string, 0, len(file.Rounds))
	for _, snap := range file.Rounds {
		if strings.TrimSpace(snap.RoundID) == "" || strings.TrimSpace(snap.User) == "" {
			return ErrBadSnapshot
		}
		if _, ok := rounds[snap.RoundID]; ok {
			return ErrBadSnapshot
		}
		switch snap.State {
		case RoundOpen, RoundCompleted, RoundPartial, RoundTerminated:
		default:
			return ErrBadSnapshot
		}
		if snap.PromptCount < 1 || snap.ByteBudget < 0 || snap.Answered < 0 || snap.Bytes < 0 || snap.Confirmed < 0 {
			return ErrBadSnapshot
		}
		prompts := make([]Prompt, len(snap.Prompts))
		copy(prompts, snap.Prompts)
		answers := make([]answerRecord, len(snap.Answers))
		copy(answers, snap.Answers)
		rounds[snap.RoundID] = &promptRound{
			id:          snap.RoundID,
			user:        snap.User,
			state:       snap.State,
			promptCount: snap.PromptCount,
			byteBudget:  snap.ByteBudget,
			prompts:     prompts,
			answers:     answers,
			answered:    snap.Answered,
			bytes:       snap.Bytes,
			confirmed:   snap.Confirmed,
		}
		order = append(order, snap.RoundID)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.cfg = file.Config
	b.rounds = rounds
	b.order = order
	return nil
}
