package task

import (
	"errors"
	"testing"

	impl "gsb/batch66-go-game-dev-05"
)

var persuasionCfg = impl.PersuasionConfig{
	MinStance:    1,
	MaxStance:    5,
	TargetStance: 4,
	PatienceMax:  20,
	CostAdvance:  3,
	CostHold:     2,
	CostRegress:  4,
	MaxArguments: 6,
	Rules: []impl.StanceRule{
		{Stance: 1, AdvanceKinds: []string{"evidence"}, RegressKinds: []string{"threat"}},
		{Stance: 2, AdvanceKinds: []string{"evidence", "empathy"}, RegressKinds: []string{"threat"}},
		{Stance: 3, AdvanceKinds: []string{"empathy"}, RegressKinds: []string{"threat"}},
		{Stance: 4, AdvanceKinds: []string{"empathy"}, RegressKinds: []string{"threat"}},
	},
}

func newPersuasion(cfg impl.PersuasionConfig) *impl.PersuasionStanceArbiter {
	return impl.NewPersuasionStanceArbiter(cfg)
}

func mustBeginPersuasion(t *testing.T, a *impl.PersuasionStanceArbiter, targetID string) impl.SessionInfo {
	t.Helper()
	info, err := a.Begin(targetID)
	if err != nil {
		t.Fatalf("Begin(%q) failed: %v", targetID, err)
	}
	return info
}

func mustSubmitArgument(t *testing.T, a *impl.PersuasionStanceArbiter, requestID, argumentID, kind string) impl.ArgumentOutcome {
	t.Helper()
	outcome, err := a.SubmitArgument(impl.ArgumentRequest{RequestID: requestID, ArgumentID: argumentID, Kind: kind})
	if err != nil {
		t.Fatalf("SubmitArgument(%q, %q, %q) failed: %v", requestID, argumentID, kind, err)
	}
	return outcome
}

func TestPersuasionConfigAndBegin(t *testing.T) {
	a := newPersuasion(persuasionCfg)
	cfg := a.Config()
	if cfg.TargetStance != 4 || cfg.PatienceMax != 20 || cfg.MaxArguments != 6 || len(cfg.Rules) != 4 {
		t.Fatalf("Config() = %+v, want four rules and the configured budgets", cfg)
	}
	info := mustBeginPersuasion(t, a, "merchant")
	if info.Stance != 1 || info.Patience != 20 || info.ArgumentsLeft != 6 || info.Attempt != 1 {
		t.Fatalf("session info = %+v, want stance 1, patience 20 and six arguments", info)
	}
	if !a.Active() || a.Closed() || a.Stance() != 1 || a.Patience() != 20 {
		t.Fatalf("active/closed/stance/patience = %v/%v/%d/%d, want true/false/1/20",
			a.Active(), a.Closed(), a.Stance(), a.Patience())
	}
}

func TestBeginValidatesTargetAndRejectsSecondSession(t *testing.T) {
	a := newPersuasion(persuasionCfg)
	if _, err := a.Begin(" "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank target error = %v, want ErrInvalidRequest", err)
	}
	mustBeginPersuasion(t, a, "merchant")
	if _, err := a.Begin("merchant"); !errors.Is(err, impl.ErrSessionActive) {
		t.Fatalf("second begin error = %v, want ErrSessionActive", err)
	}
}

func TestAdvanceArgumentRaisesStance(t *testing.T) {
	a := newPersuasion(persuasionCfg)
	mustBeginPersuasion(t, a, "merchant")
	outcome := mustSubmitArgument(t, a, "req-1", "arg-1", "evidence")
	if outcome.Motion != "advance" || outcome.FromStance != 1 || outcome.ToStance != 2 {
		t.Fatalf("outcome = %+v, want advance from 1 to 2", outcome)
	}
	if outcome.PatienceCost != 3 || outcome.PatienceLeft != 17 {
		t.Fatalf("patience = cost %d left %d, want 3/17", outcome.PatienceCost, outcome.PatienceLeft)
	}
	if outcome.Closed || outcome.Success || a.ArgumentsLeft() != 5 {
		t.Fatalf("closed/success/arguments left = %v/%v/%d, want false/false/5",
			outcome.Closed, outcome.Success, a.ArgumentsLeft())
	}
}

func TestRegressArgumentLowersStance(t *testing.T) {
	a := newPersuasion(persuasionCfg)
	mustBeginPersuasion(t, a, "merchant")
	mustSubmitArgument(t, a, "req-1", "arg-1", "evidence")
	outcome := mustSubmitArgument(t, a, "req-2", "arg-2", "threat")
	if outcome.Motion != "regress" || outcome.FromStance != 2 || outcome.ToStance != 1 {
		t.Fatalf("outcome = %+v, want regress from 2 to 1", outcome)
	}
	if outcome.PatienceCost != 4 || outcome.PatienceLeft != 13 {
		t.Fatalf("patience = cost %d left %d, want 4/13", outcome.PatienceCost, outcome.PatienceLeft)
	}
}

func TestRegressClampsAtMinStance(t *testing.T) {
	a := newPersuasion(persuasionCfg)
	mustBeginPersuasion(t, a, "merchant")
	outcome := mustSubmitArgument(t, a, "req-1", "arg-1", "threat")
	if outcome.Motion != "regress" || outcome.FromStance != 1 || outcome.ToStance != 1 {
		t.Fatalf("outcome = %+v, want regress clamped at stance 1", outcome)
	}
	if outcome.PatienceLeft != 16 || a.Stance() != 1 {
		t.Fatalf("patience left/stance = %d/%d, want 16/1", outcome.PatienceLeft, a.Stance())
	}
}

func TestDuplicateArgumentRejected(t *testing.T) {
	a := newPersuasion(persuasionCfg)
	mustBeginPersuasion(t, a, "merchant")
	mustSubmitArgument(t, a, "req-1", "arg-1", "evidence")
	if _, err := a.SubmitArgument(impl.ArgumentRequest{RequestID: "req-2", ArgumentID: "arg-1", Kind: "evidence"}); !errors.Is(err, impl.ErrArgumentUsed) {
		t.Fatalf("duplicate argument error = %v, want ErrArgumentUsed", err)
	}
	if a.Patience() != 17 || a.ArgumentsLeft() != 5 {
		t.Fatalf("patience/arguments left = %d/%d, want 17/5", a.Patience(), a.ArgumentsLeft())
	}
}

func TestDuplicateRequestRejected(t *testing.T) {
	a := newPersuasion(persuasionCfg)
	mustBeginPersuasion(t, a, "merchant")
	mustSubmitArgument(t, a, "req-1", "arg-1", "evidence")
	if _, err := a.SubmitArgument(impl.ArgumentRequest{RequestID: "req-1", ArgumentID: "arg-2", Kind: "evidence"}); !errors.Is(err, impl.ErrDuplicateRequest) {
		t.Fatalf("duplicate request error = %v, want ErrDuplicateRequest", err)
	}
	if a.Patience() != 17 || a.ArgumentsLeft() != 5 {
		t.Fatalf("patience/arguments left = %d/%d, want 17/5", a.Patience(), a.ArgumentsLeft())
	}
}

func TestPatienceDepletedLocksFailure(t *testing.T) {
	cfg := persuasionCfg
	cfg.PatienceMax = 3
	cfg.CostAdvance = 3
	cfg.TargetStance = 5
	a := newPersuasion(cfg)
	mustBeginPersuasion(t, a, "merchant")
	outcome := mustSubmitArgument(t, a, "req-1", "arg-1", "evidence")
	if !outcome.Closed || outcome.Success || outcome.PatienceLeft != 0 {
		t.Fatalf("outcome = %+v, want a closed failure at zero patience", outcome)
	}
	if !a.Closed() || a.Stance() != 2 {
		t.Fatalf("closed/stance = %v/%d, want true/2", a.Closed(), a.Stance())
	}
	if _, err := a.SubmitArgument(impl.ArgumentRequest{RequestID: "req-2", ArgumentID: "arg-2", Kind: "empathy"}); !errors.Is(err, impl.ErrSessionClosed) {
		t.Fatalf("submit after patience lock error = %v, want ErrSessionClosed", err)
	}
}

func TestArgumentBudgetLocksFailure(t *testing.T) {
	cfg := persuasionCfg
	cfg.MaxArguments = 2
	cfg.TargetStance = 5
	a := newPersuasion(cfg)
	mustBeginPersuasion(t, a, "merchant")
	mustSubmitArgument(t, a, "req-1", "arg-1", "evidence")
	outcome := mustSubmitArgument(t, a, "req-2", "arg-2", "evidence")
	if !outcome.Closed || outcome.Success || a.ArgumentsLeft() != 0 {
		t.Fatalf("outcome = %+v left %d, want a closed failure with no arguments left", outcome, a.ArgumentsLeft())
	}
	if !a.Closed() {
		t.Fatal("argument budget did not close the persuasion")
	}
	if _, err := a.SubmitArgument(impl.ArgumentRequest{RequestID: "req-3", ArgumentID: "arg-3", Kind: "empathy"}); !errors.Is(err, impl.ErrSessionClosed) {
		t.Fatalf("submit after budget lock error = %v, want ErrSessionClosed", err)
	}
}

func TestTargetStanceReachedSuccess(t *testing.T) {
	cfg := persuasionCfg
	cfg.TargetStance = 3
	a := newPersuasion(cfg)
	mustBeginPersuasion(t, a, "merchant")
	mustSubmitArgument(t, a, "req-1", "arg-1", "evidence")
	outcome := mustSubmitArgument(t, a, "req-2", "arg-2", "empathy")
	if !outcome.Closed || !outcome.Success || outcome.ToStance != 3 {
		t.Fatalf("outcome = %+v, want success at stance 3", outcome)
	}
	if !a.Closed() || a.Stance() != 3 {
		t.Fatalf("closed/stance = %v/%d, want true/3", a.Closed(), a.Stance())
	}
	if _, err := a.SubmitArgument(impl.ArgumentRequest{RequestID: "req-3", ArgumentID: "arg-3", Kind: "empathy"}); !errors.Is(err, impl.ErrSessionClosed) {
		t.Fatalf("submit after success error = %v, want ErrSessionClosed", err)
	}
}

func TestInvalidArgumentInputsRejected(t *testing.T) {
	a := newPersuasion(persuasionCfg)
	mustBeginPersuasion(t, a, "merchant")
	if _, err := a.SubmitArgument(impl.ArgumentRequest{RequestID: " ", ArgumentID: "arg-1", Kind: "evidence"}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank request error = %v, want ErrInvalidRequest", err)
	}
	if _, err := a.SubmitArgument(impl.ArgumentRequest{RequestID: "req-1", ArgumentID: " ", Kind: "evidence"}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank argument error = %v, want ErrInvalidRequest", err)
	}
	if _, err := a.SubmitArgument(impl.ArgumentRequest{RequestID: "req-1", ArgumentID: "arg-1", Kind: " "}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank kind error = %v, want ErrInvalidRequest", err)
	}
	if _, err := a.Begin(" "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank target error = %v, want ErrInvalidRequest", err)
	}
}

func TestNoSessionRejected(t *testing.T) {
	a := newPersuasion(persuasionCfg)
	if _, err := a.SubmitArgument(impl.ArgumentRequest{RequestID: "req-1", ArgumentID: "arg-1", Kind: "evidence"}); !errors.Is(err, impl.ErrNoSession) {
		t.Fatalf("submit without session error = %v, want ErrNoSession", err)
	}
	if _, err := a.Exit(); !errors.Is(err, impl.ErrNoSession) {
		t.Fatalf("exit without session error = %v, want ErrNoSession", err)
	}
}

func TestSnapshotRestoreKeepsPersuasionState(t *testing.T) {
	a := newPersuasion(persuasionCfg)
	mustBeginPersuasion(t, a, "merchant")
	mustSubmitArgument(t, a, "req-1", "arg-1", "evidence")
	data, err := a.Snapshot()
	if err != nil || len(data) == 0 {
		t.Fatalf("Snapshot = %d bytes/%v, want data", len(data), err)
	}
	restored := newPersuasion(persuasionCfg)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Stance() != 2 || restored.Patience() != 17 || restored.ArgumentsLeft() != 5 {
		t.Fatalf("restored stance/patience/arguments = %d/%d/%d, want 2/17/5",
			restored.Stance(), restored.Patience(), restored.ArgumentsLeft())
	}
	used := restored.UsedArguments()
	if len(used) != 1 || used[0] != "arg-1" {
		t.Fatalf("restored used arguments = %v, want [arg-1]", used)
	}
	if _, err := restored.SubmitArgument(impl.ArgumentRequest{RequestID: "req-2", ArgumentID: "arg-1", Kind: "evidence"}); !errors.Is(err, impl.ErrArgumentUsed) {
		t.Fatalf("duplicate after restore error = %v, want ErrArgumentUsed", err)
	}
	outcome := mustSubmitArgument(t, restored, "req-3", "arg-2", "evidence")
	if outcome.ToStance != 3 || outcome.PatienceLeft != 14 {
		t.Fatalf("post-restore outcome = %+v, want stance 3 and 14 patience", outcome)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	a := newPersuasion(persuasionCfg)
	mustBeginPersuasion(t, a, "merchant")
	mustSubmitArgument(t, a, "req-1", "arg-1", "evidence")
	if err := a.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := a.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if a.Stance() != 2 || a.Patience() != 17 || a.ArgumentsLeft() != 5 {
		t.Fatalf("state after bad restore = stance %d patience %d arguments %d, want 2/17/5",
			a.Stance(), a.Patience(), a.ArgumentsLeft())
	}
}

func TestStatsReportPersuasionMotions(t *testing.T) {
	a := newPersuasion(persuasionCfg)
	mustBeginPersuasion(t, a, "merchant")
	mustSubmitArgument(t, a, "req-1", "arg-1", "evidence")
	mustSubmitArgument(t, a, "req-2", "arg-2", "empathy")
	mustSubmitArgument(t, a, "req-3", "arg-3", "threat")
	stats := a.Stats()
	if stats.Attempts != 1 || stats.Arguments != 3 || stats.Advances != 2 || stats.Regressions != 1 || stats.Holds != 0 {
		t.Fatalf("stats = %+v, want one attempt, three arguments, two advances and one regression", stats)
	}
}
