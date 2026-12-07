package task

import (
	"errors"
	"testing"

	impl "gsb/batch66-go-safety-auth-08"
)

func newBinding(maxPrompts, maxBytes int) *impl.KbdintPromptBinding {
	return impl.NewKbdintPromptBinding(impl.RoundConfig{MaxPrompts: maxPrompts, MaxAnswerBytes: maxBytes})
}

func mustBegin(t *testing.T, b *impl.KbdintPromptBinding, roundID, user string, prompts, budget int) {
	t.Helper()
	if err := b.BeginRound(roundID, impl.RoundSpec{User: user, PromptCount: prompts, ByteBudget: budget}); err != nil {
		t.Fatalf("BeginRound(%q) failed: %v", roundID, err)
	}
}

func promptAt(sequence int, text string, echo bool) impl.Prompt {
	return impl.Prompt{Sequence: sequence, Text: text, Echo: echo}
}

func mustPrompt(t *testing.T, b *impl.KbdintPromptBinding, roundID string, prompt impl.Prompt) {
	t.Helper()
	if err := b.AddPrompt(roundID, prompt); err != nil {
		t.Fatalf("AddPrompt(%q, %d) failed: %v", roundID, prompt.Sequence, err)
	}
}

func mustAnswer(t *testing.T, b *impl.KbdintPromptBinding, roundID string, sequence int, answer string) {
	t.Helper()
	if err := b.Answer(roundID, sequence, answer); err != nil {
		t.Fatalf("Answer(%q, %d) failed: %v", roundID, sequence, err)
	}
}

func TestBeginRoundValidatesSpec(t *testing.T) {
	b := newBinding(3, 8)
	if err := b.BeginRound("", impl.RoundSpec{User: "u1", PromptCount: 1}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank round error = %v, want ErrInvalidRequest", err)
	}
	if err := b.BeginRound("r1", impl.RoundSpec{User: " ", PromptCount: 1}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank user error = %v, want ErrInvalidRequest", err)
	}
	if err := b.BeginRound("r1", impl.RoundSpec{User: "u1", PromptCount: 0}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero prompt count error = %v, want ErrInvalidRequest", err)
	}
	if err := b.BeginRound("r1", impl.RoundSpec{User: "u1", PromptCount: 4}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("prompt count above max error = %v, want ErrInvalidRequest", err)
	}
	if err := b.BeginRound("r1", impl.RoundSpec{User: "u1", PromptCount: 1, ByteBudget: -1}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative budget error = %v, want ErrInvalidRequest", err)
	}
	if err := b.BeginRound("r1", impl.RoundSpec{User: "u1", PromptCount: 1, ByteBudget: 9}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("budget above max error = %v, want ErrInvalidRequest", err)
	}
	mustBegin(t, b, "r1", "u1", 2, 4)
	info, err := b.Round("r1")
	if err != nil {
		t.Fatalf("Round failed: %v", err)
	}
	if info.State != impl.RoundOpen || info.PromptCount != 2 || info.ByteBudget != 4 || info.Answered != 0 || info.Confirmed != 0 {
		t.Fatalf("round info = %+v, want an open round with two prompts and a four byte budget", info)
	}
}

func TestBeginRoundRejectsDuplicateAndLiveRounds(t *testing.T) {
	b := newBinding(3, 8)
	mustBegin(t, b, "r1", "u1", 1, 4)
	if err := b.BeginRound("r1", impl.RoundSpec{User: "u2", PromptCount: 1, ByteBudget: 4}); !errors.Is(err, impl.ErrRoundExists) {
		t.Fatalf("duplicate round error = %v, want ErrRoundExists", err)
	}
	if err := b.BeginRound("r2", impl.RoundSpec{User: "u1", PromptCount: 1, ByteBudget: 4}); !errors.Is(err, impl.ErrRoundActive) {
		t.Fatalf("live user round error = %v, want ErrRoundActive", err)
	}
	if err := b.BeginRound("r3", impl.RoundSpec{User: "u2", PromptCount: 1, ByteBudget: 4}); err != nil {
		t.Fatalf("second user round failed: %v", err)
	}
	mustPrompt(t, b, "r1", promptAt(1, "password", true))
	mustAnswer(t, b, "r1", 1, "secret")
	if _, err := b.Confirm("r1"); err != nil {
		t.Fatalf("Confirm failed: %v", err)
	}
	if err := b.BeginRound("r4", impl.RoundSpec{User: "u1", PromptCount: 1, ByteBudget: 4}); err != nil {
		t.Fatalf("round after completion failed: %v", err)
	}
}

func TestBeginRoundAllowsNextRoundAfterTermination(t *testing.T) {
	b := newBinding(3, 8)
	mustBegin(t, b, "r1", "u1", 1, 4)
	mustPrompt(t, b, "r1", promptAt(1, "code", false))
	if err := b.Answer("r1", 2, "x"); !errors.Is(err, impl.ErrPromptNotFound) {
		t.Fatalf("extra answer error = %v, want ErrPromptNotFound", err)
	}
	info, err := b.Round("r1")
	if err != nil || info.State != impl.RoundTerminated {
		t.Fatalf("round after extra answer = %+v/%v, want terminated", info, err)
	}
	if err := b.BeginRound("r2", impl.RoundSpec{User: "u1", PromptCount: 1, ByteBudget: 4}); err != nil {
		t.Fatalf("round after termination failed: %v", err)
	}
	mustPrompt(t, b, "r2", promptAt(1, "code", false))
	mustAnswer(t, b, "r2", 1, "1234")
	if _, err := b.Confirm("r2"); err != nil {
		t.Fatalf("Confirm failed: %v", err)
	}
	if err := b.TerminateRound("r2"); !errors.Is(err, impl.ErrRoundClosed) {
		t.Fatalf("terminate completed round error = %v, want ErrRoundClosed", err)
	}
}

func TestAddPromptRejectsSequenceGaps(t *testing.T) {
	b := newBinding(4, 8)
	mustBegin(t, b, "r1", "u1", 3, 8)
	mustPrompt(t, b, "r1", promptAt(1, "one", false))
	if err := b.AddPrompt("r1", promptAt(3, "three", false)); !errors.Is(err, impl.ErrSequenceOutOfOrder) {
		t.Fatalf("gap prompt error = %v, want ErrSequenceOutOfOrder", err)
	}
	info, err := b.Round("r1")
	if err != nil || info.State != impl.RoundTerminated || info.Answered != 0 {
		t.Fatalf("round after gap = %+v/%v, want a terminated round", info, err)
	}
	if err := b.AddPrompt("r1", promptAt(2, "two", false)); !errors.Is(err, impl.ErrRoundClosed) {
		t.Fatalf("prompt after termination error = %v, want ErrRoundClosed", err)
	}
	stats := b.Stats()
	if stats.Terminated != 1 || stats.Prompts != 1 {
		t.Fatalf("stats after gap = %+v, want one terminated round with one prompt", stats)
	}
}

func TestAddPromptStopsAtDeclaredCount(t *testing.T) {
	b := newBinding(3, 8)
	mustBegin(t, b, "r1", "u1", 2, 8)
	mustPrompt(t, b, "r1", promptAt(1, "one", false))
	mustPrompt(t, b, "r1", promptAt(2, "two", false))
	if err := b.AddPrompt("r1", promptAt(3, "three", false)); !errors.Is(err, impl.ErrPromptBudget) {
		t.Fatalf("prompt over budget error = %v, want ErrPromptBudget", err)
	}
	info, err := b.Round("r1")
	if err != nil || info.State != impl.RoundTerminated {
		t.Fatalf("round after prompt budget = %+v/%v, want terminated", info, err)
	}
	if _, err := b.Pending("r1"); !errors.Is(err, impl.ErrRoundClosed) {
		t.Fatalf("pending after termination error = %v, want ErrRoundClosed", err)
	}
	stats := b.Stats()
	if stats.Terminated != 1 || stats.Prompts != 2 {
		t.Fatalf("stats after prompt budget = %+v, want two prompts", stats)
	}
}

func TestAnswerRequiresAllPromptsFirst(t *testing.T) {
	b := newBinding(3, 8)
	mustBegin(t, b, "r1", "u1", 2, 8)
	mustPrompt(t, b, "r1", promptAt(1, "one", false))
	if err := b.Answer("r1", 1, "a"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("early answer error = %v, want ErrInvalidRequest", err)
	}
	info, err := b.Round("r1")
	if err != nil || info.State != impl.RoundOpen || info.Answered != 0 {
		t.Fatalf("round after early answer = %+v/%v, want an open round", info, err)
	}
	mustPrompt(t, b, "r1", promptAt(2, "two", false))
	mustAnswer(t, b, "r1", 1, "a")
	mustAnswer(t, b, "r1", 2, "b")
	final, err := b.Confirm("r1")
	if err != nil {
		t.Fatalf("Confirm failed: %v", err)
	}
	if final.State != impl.RoundCompleted || final.Confirmed != 2 || final.Answered != 2 || final.Bytes != 2 {
		t.Fatalf("confirmed round = %+v, want completed with two answers", final)
	}
}

func TestAnswerRejectsOutOfOrderSequence(t *testing.T) {
	b := newBinding(3, 8)
	mustBegin(t, b, "r1", "u1", 2, 8)
	mustPrompt(t, b, "r1", promptAt(1, "one", false))
	mustPrompt(t, b, "r1", promptAt(2, "two", false))
	if err := b.Answer("r1", 2, "b"); !errors.Is(err, impl.ErrSequenceOutOfOrder) {
		t.Fatalf("skipped sequence error = %v, want ErrSequenceOutOfOrder", err)
	}
	info, err := b.Round("r1")
	if err != nil || info.State != impl.RoundTerminated || info.Answered != 0 {
		t.Fatalf("round after skipped answer = %+v/%v, want a terminated round", info, err)
	}
}

func TestAnswerRejectsDuplicateSequence(t *testing.T) {
	b := newBinding(3, 8)
	mustBegin(t, b, "r1", "u1", 2, 8)
	mustPrompt(t, b, "r1", promptAt(1, "one", false))
	mustPrompt(t, b, "r1", promptAt(2, "two", false))
	mustAnswer(t, b, "r1", 1, "a")
	if err := b.Answer("r1", 1, "again"); !errors.Is(err, impl.ErrDuplicateAnswer) {
		t.Fatalf("duplicate answer error = %v, want ErrDuplicateAnswer", err)
	}
	info, err := b.Round("r1")
	if err != nil || info.State != impl.RoundTerminated || info.Answered != 0 || info.Bytes != 0 {
		t.Fatalf("round after duplicate answer = %+v/%v, want a terminated round without answers", info, err)
	}
}

func TestAnswerRejectsSequenceBeyondPrompts(t *testing.T) {
	b := newBinding(3, 8)
	mustBegin(t, b, "r1", "u1", 1, 8)
	mustPrompt(t, b, "r1", promptAt(1, "one", false))
	if err := b.Answer("r1", 2, "b"); !errors.Is(err, impl.ErrPromptNotFound) {
		t.Fatalf("sequence above count error = %v, want ErrPromptNotFound", err)
	}
	info, err := b.Round("r1")
	if err != nil || info.State != impl.RoundTerminated {
		t.Fatalf("round after sequence above count = %+v/%v, want terminated", info, err)
	}
	mustBegin(t, b, "r2", "u2", 1, 8)
	mustPrompt(t, b, "r2", promptAt(1, "one", false))
	if err := b.Answer("r2", 0, "zero"); !errors.Is(err, impl.ErrPromptNotFound) {
		t.Fatalf("zero sequence error = %v, want ErrPromptNotFound", err)
	}
}

func TestAnswerBudgetDiscardsAcceptedAnswers(t *testing.T) {
	b := newBinding(4, 4)
	mustBegin(t, b, "r1", "u1", 3, 4)
	for seq := 1; seq <= 3; seq++ {
		mustPrompt(t, b, "r1", promptAt(seq, "prompt", false))
	}
	mustAnswer(t, b, "r1", 1, "ab")
	mustAnswer(t, b, "r1", 2, "cd")
	info, err := b.Round("r1")
	if err != nil || info.Answered != 2 || info.Bytes != 4 {
		t.Fatalf("round at budget = %+v/%v, want two answers and four bytes", info, err)
	}
	if err := b.Answer("r1", 3, "e"); !errors.Is(err, impl.ErrAnswerBudget) {
		t.Fatalf("over budget answer error = %v, want ErrAnswerBudget", err)
	}
	info, err = b.Round("r1")
	if err != nil || info.State != impl.RoundTerminated || info.Answered != 0 || info.Bytes != 0 {
		t.Fatalf("round after budget breach = %+v/%v, want a terminated round without retained answers", info, err)
	}
	stats := b.Stats()
	if stats.Terminated != 1 || stats.Answers != 0 || stats.Bytes != 0 {
		t.Fatalf("stats after budget breach = %+v, want no retained answers", stats)
	}
}

func TestEmptyAnswerCountsAsAnswered(t *testing.T) {
	b := newBinding(3, 4)
	mustBegin(t, b, "r1", "u1", 2, 2)
	mustPrompt(t, b, "r1", promptAt(1, "one", false))
	mustPrompt(t, b, "r1", promptAt(2, "two", false))
	mustAnswer(t, b, "r1", 1, "")
	info, err := b.Round("r1")
	if err != nil || info.Answered != 1 || info.Bytes != 0 {
		t.Fatalf("round after empty answer = %+v/%v, want one answer with zero bytes", info, err)
	}
	mustAnswer(t, b, "r1", 2, "")
	final, err := b.Confirm("r1")
	if err != nil {
		t.Fatalf("Confirm failed: %v", err)
	}
	if final.State != impl.RoundCompleted || final.Confirmed != 2 || final.Bytes != 0 {
		t.Fatalf("confirmed round = %+v, want completed with two empty answers", final)
	}
}

func TestConfirmCompletesWhenAllAnswered(t *testing.T) {
	b := newBinding(3, 8)
	mustBegin(t, b, "r1", "u1", 2, 8)
	mustPrompt(t, b, "r1", promptAt(1, "one", false))
	mustPrompt(t, b, "r1", promptAt(2, "two", false))
	mustAnswer(t, b, "r1", 1, "a")
	mustAnswer(t, b, "r1", 2, "b")
	info, err := b.Confirm("r1")
	if err != nil {
		t.Fatalf("Confirm failed: %v", err)
	}
	if info.State != impl.RoundCompleted || info.Confirmed != 2 || info.PromptCount != 2 {
		t.Fatalf("confirmed round = %+v, want completed with two confirmed prompts", info)
	}
	if err := b.Answer("r1", 1, "x"); !errors.Is(err, impl.ErrRoundClosed) {
		t.Fatalf("answer after completion error = %v, want ErrRoundClosed", err)
	}
	if _, err := b.Confirm("r1"); !errors.Is(err, impl.ErrRoundClosed) {
		t.Fatalf("repeated confirm error = %v, want ErrRoundClosed", err)
	}
	if _, err := b.Pending("r1"); !errors.Is(err, impl.ErrRoundClosed) {
		t.Fatalf("pending after completion error = %v, want ErrRoundClosed", err)
	}
	if err := b.BeginRound("r2", impl.RoundSpec{User: "u1", PromptCount: 1, ByteBudget: 4}); err != nil {
		t.Fatalf("next round failed: %v", err)
	}
}

func TestConfirmPartialRetainsAnsweredOnly(t *testing.T) {
	b := newBinding(3, 8)
	mustBegin(t, b, "r1", "u1", 2, 8)
	mustPrompt(t, b, "r1", promptAt(1, "one", false))
	mustPrompt(t, b, "r1", promptAt(2, "two", true))
	mustAnswer(t, b, "r1", 1, "x")
	info, err := b.Confirm("r1")
	if err != nil {
		t.Fatalf("Confirm failed: %v", err)
	}
	if info.State != impl.RoundPartial || info.Confirmed != 1 || info.Answered != 1 || info.Bytes != 1 || info.PromptCount != 2 {
		t.Fatalf("partial round = %+v, want one confirmed prompt out of two", info)
	}
	if err := b.BeginRound("r2", impl.RoundSpec{User: "u1", PromptCount: 1, ByteBudget: 4}); !errors.Is(err, impl.ErrRoundActive) {
		t.Fatalf("round after partial error = %v, want ErrRoundActive", err)
	}
	if err := b.Answer("r1", 2, "y"); !errors.Is(err, impl.ErrRoundClosed) {
		t.Fatalf("answer after partial error = %v, want ErrRoundClosed", err)
	}
	if _, err := b.Pending("r1"); !errors.Is(err, impl.ErrRoundClosed) {
		t.Fatalf("pending after partial error = %v, want ErrRoundClosed", err)
	}
	if err := b.TerminateRound("r1"); err != nil {
		t.Fatalf("TerminateRound partial failed: %v", err)
	}
	info, err = b.Round("r1")
	if err != nil || info.State != impl.RoundTerminated || info.Answered != 0 || info.Confirmed != 0 {
		t.Fatalf("partial round after termination = %+v/%v, want a terminated round", info, err)
	}
	if err := b.BeginRound("r2", impl.RoundSpec{User: "u1", PromptCount: 1, ByteBudget: 4}); err != nil {
		t.Fatalf("round after terminating partial failed: %v", err)
	}
}

func TestTerminateClosesOpenRound(t *testing.T) {
	b := newBinding(3, 8)
	mustBegin(t, b, "r1", "u1", 2, 8)
	mustPrompt(t, b, "r1", promptAt(1, "one", false))
	mustPrompt(t, b, "r1", promptAt(2, "two", false))
	mustAnswer(t, b, "r1", 1, "a")
	if err := b.TerminateRound("r1"); err != nil {
		t.Fatalf("TerminateRound failed: %v", err)
	}
	info, err := b.Round("r1")
	if err != nil || info.State != impl.RoundTerminated || info.Answered != 0 || info.Bytes != 0 {
		t.Fatalf("terminated round = %+v/%v, want no retained answers", info, err)
	}
	if err := b.TerminateRound("r1"); !errors.Is(err, impl.ErrRoundClosed) {
		t.Fatalf("repeated terminate error = %v, want ErrRoundClosed", err)
	}
	if _, err := b.Confirm("r1"); !errors.Is(err, impl.ErrRoundClosed) {
		t.Fatalf("confirm after termination error = %v, want ErrRoundClosed", err)
	}
	if err := b.BeginRound("r2", impl.RoundSpec{User: "u1", PromptCount: 1, ByteBudget: 4}); err != nil {
		t.Fatalf("round after termination failed: %v", err)
	}
}

func TestSnapshotRestorePreservesRoundsAndSlots(t *testing.T) {
	b := newBinding(4, 16)
	mustBegin(t, b, "r1", "u1", 2, 8)
	mustPrompt(t, b, "r1", promptAt(1, "one", false))
	mustPrompt(t, b, "r1", promptAt(2, "two", true))
	mustAnswer(t, b, "r1", 1, "a")
	mustAnswer(t, b, "r1", 2, "b")
	if _, err := b.Confirm("r1"); err != nil {
		t.Fatalf("Confirm r1 failed: %v", err)
	}
	mustBegin(t, b, "r2", "u2", 2, 8)
	mustPrompt(t, b, "r2", promptAt(1, "one", false))
	mustPrompt(t, b, "r2", promptAt(2, "two", false))
	mustAnswer(t, b, "r2", 1, "x")
	if _, err := b.Confirm("r2"); err != nil {
		t.Fatalf("Confirm r2 failed: %v", err)
	}
	mustBegin(t, b, "r3", "u3", 1, 8)
	mustPrompt(t, b, "r3", promptAt(1, "one", false))
	if err := b.TerminateRound("r3"); err != nil {
		t.Fatalf("TerminateRound r3 failed: %v", err)
	}
	before := b.Stats()
	data, err := b.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newBinding(4, 16)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	completed, err := restored.Round("r1")
	if err != nil || completed.State != impl.RoundCompleted || completed.Confirmed != 2 {
		t.Fatalf("restored completed round = %+v/%v", completed, err)
	}
	partial, err := restored.Round("r2")
	if err != nil || partial.State != impl.RoundPartial || partial.Confirmed != 1 || partial.Answered != 1 {
		t.Fatalf("restored partial round = %+v/%v", partial, err)
	}
	terminated, err := restored.Round("r3")
	if err != nil || terminated.State != impl.RoundTerminated || terminated.Answered != 0 {
		t.Fatalf("restored terminated round = %+v/%v", terminated, err)
	}
	if restored.Stats() != before {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), before)
	}
	if err := restored.BeginRound("r4", impl.RoundSpec{User: "u2", PromptCount: 1, ByteBudget: 4}); !errors.Is(err, impl.ErrRoundActive) {
		t.Fatalf("restored partial slot error = %v, want ErrRoundActive", err)
	}
	if err := restored.BeginRound("r5", impl.RoundSpec{User: "u1", PromptCount: 1, ByteBudget: 4}); err != nil {
		t.Fatalf("restored completed slot failed: %v", err)
	}
	if err := restored.Restore([]byte("garbage")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	again, err := restored.Round("r2")
	if err != nil || again.State != impl.RoundPartial || again.Confirmed != 1 {
		t.Fatalf("partial round after malformed restore = %+v/%v", again, err)
	}
	if _, err := restored.Pending("r2"); !errors.Is(err, impl.ErrRoundClosed) {
		t.Fatalf("pending after malformed restore error = %v, want ErrRoundClosed", err)
	}
}
