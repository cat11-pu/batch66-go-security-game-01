package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch66-go-safety-auth-11"
)

var evalNow = time.Date(2026, 10, 2, 9, 0, 0, 0, time.UTC)

func newEval(maxEvents int) *impl.ContinuousAccessEvaluation {
	e := impl.NewContinuousAccessEvaluation(impl.EvaluationConfig{
		ChallengeWindow:     5 * time.Minute,
		MaxEventsPerSubject: maxEvents,
	})
	e.SetNow(evalNow)
	return e
}

func evalClaims(subject, session, tokenID string, at time.Time) impl.TokenClaims {
	return impl.TokenClaims{
		Subject:  subject,
		Session:  session,
		TokenID:  tokenID,
		IssuedAt: at,
		Claims:   []string{"scope:mail"},
	}
}

func mustEvent(t *testing.T, e *impl.ContinuousAccessEvaluation, subject, session string, sequence int, claim string) impl.CriticalEvent {
	t.Helper()
	event, err := e.RegisterCriticalEvent(subject, session, sequence, claim)
	if err != nil {
		t.Fatalf("RegisterCriticalEvent(%q, %q, %d) failed: %v", subject, session, sequence, err)
	}
	return event
}

func TestEvaluateAllowsFreshToken(t *testing.T) {
	e := newEval(8)
	decision, err := e.Evaluate(evalClaims("subject-1", "session-1", "tok-1", evalNow))
	if err != nil {
		t.Fatalf("Evaluate fresh token failed: %v", err)
	}
	if !decision.Allowed {
		t.Fatalf("fresh token decision = %+v, want allowed", decision)
	}
	later, err := e.Evaluate(evalClaims("subject-1", "session-1", "tok-2", evalNow.Add(time.Minute)))
	if err != nil {
		t.Fatalf("Evaluate later token failed: %v", err)
	}
	if !later.Allowed {
		t.Fatalf("later token decision = %+v, want allowed", later)
	}
	stats := e.Stats()
	if stats.Subjects != 1 || stats.Sessions != 1 || stats.Allowed != 2 || stats.Denied != 0 {
		t.Fatalf("stats = %+v, want one subject, one session and two allowed decisions", stats)
	}
}

func TestRegisterCriticalEventValidatesAndAdvancesSequence(t *testing.T) {
	e := newEval(8)
	if _, err := e.RegisterCriticalEvent("", "", 1, "claim:group"); !errors.Is(err, impl.ErrInvalidEvent) {
		t.Fatalf("blank subject error = %v, want ErrInvalidEvent", err)
	}
	if _, err := e.RegisterCriticalEvent("subject-1", "", 0, "claim:group"); !errors.Is(err, impl.ErrInvalidEvent) {
		t.Fatalf("zero sequence error = %v, want ErrInvalidEvent", err)
	}
	if _, err := e.RegisterCriticalEvent("subject-1", "", 1, ""); !errors.Is(err, impl.ErrInvalidEvent) {
		t.Fatalf("blank claim error = %v, want ErrInvalidEvent", err)
	}
	first := mustEvent(t, e, "subject-1", "", 2, "claim:group")
	if !first.RecordedAt.Equal(evalNow) {
		t.Fatalf("event recorded at = %v, want %v", first.RecordedAt, evalNow)
	}
	if _, err := e.RegisterCriticalEvent("subject-1", "", 1, "claim:older"); !errors.Is(err, impl.ErrStaleEventSequence) {
		t.Fatalf("decreasing sequence error = %v, want ErrStaleEventSequence", err)
	}
	if got := e.AdvancedSequence("subject-1"); got != 2 {
		t.Fatalf("advanced sequence = %d, want 2", got)
	}
	if stats := e.Stats(); stats.Events != 1 {
		t.Fatalf("event count = %d, want 1", stats.Events)
	}
}

func TestEventMakesEarlierTokenStale(t *testing.T) {
	e := newEval(8)
	decision, err := e.Evaluate(evalClaims("subject-1", "session-1", "tok-1", evalNow))
	if err != nil || !decision.Allowed {
		t.Fatalf("initial evaluate = %+v/%v, want allowed", decision, err)
	}
	e.SetNow(evalNow.Add(2 * time.Minute))
	mustEvent(t, e, "subject-1", "session-1", 1, "claim:password-change")
	decision, err = e.Evaluate(evalClaims("subject-1", "session-1", "tok-1", evalNow))
	if err != nil {
		t.Fatalf("Evaluate stale token failed: %v", err)
	}
	if decision.Allowed {
		t.Fatalf("stale token decision = %+v, want a challenge", decision)
	}
	if decision.Challenge.Value == "" || decision.Challenge.ExpiresAt.IsZero() {
		t.Fatalf("challenge = %+v, want a value and an expiry", decision.Challenge)
	}
	if decision.Challenge.Subject != "subject-1" || decision.Challenge.Session != "session-1" {
		t.Fatalf("challenge binding = %+v, want subject-1/session-1", decision.Challenge)
	}
}

func TestAnswerWithFreshTokenRestoresAccess(t *testing.T) {
	e := newEval(8)
	mustEvent(t, e, "subject-1", "session-1", 1, "claim:group")
	stale := evalClaims("subject-1", "session-1", "tok-old", evalNow.Add(-time.Minute))
	decision, err := e.Evaluate(stale)
	if err != nil {
		t.Fatalf("Evaluate stale token failed: %v", err)
	}
	if decision.Allowed || decision.Challenge.Value == "" {
		t.Fatalf("stale evaluate = %+v, want a challenge", decision)
	}
	if _, err := e.Answer("subject-1", "session-1", decision.Challenge.Value, stale); !errors.Is(err, impl.ErrTokenStillStale) {
		t.Fatalf("answer with stale token error = %v, want ErrTokenStillStale", err)
	}
	if _, ok := e.PendingChallenge("subject-1", "session-1"); !ok {
		t.Fatal("failed answer consumed the challenge")
	}
	fresh := evalClaims("subject-1", "session-1", "tok-new", evalNow.Add(time.Minute))
	recovered, err := e.Answer("subject-1", "session-1", decision.Challenge.Value, fresh)
	if err != nil {
		t.Fatalf("Answer with fresh token failed: %v", err)
	}
	if !recovered.Allowed {
		t.Fatalf("recovered decision = %+v, want allowed", recovered)
	}
	if _, ok := e.PendingChallenge("subject-1", "session-1"); ok {
		t.Fatal("answered challenge still reported as pending")
	}
}

func TestAnswerConsumesChallengeOnce(t *testing.T) {
	e := newEval(8)
	mustEvent(t, e, "subject-1", "session-1", 1, "claim:group")
	decision, err := e.Evaluate(evalClaims("subject-1", "session-1", "tok-old", evalNow.Add(-time.Minute)))
	if err != nil || decision.Allowed {
		t.Fatalf("stale evaluate = %+v/%v, want a challenge", decision, err)
	}
	fresh := evalClaims("subject-1", "session-1", "tok-new", evalNow.Add(time.Minute))
	if _, err := e.Answer("subject-1", "session-1", decision.Challenge.Value, fresh); err != nil {
		t.Fatalf("first answer failed: %v", err)
	}
	if _, err := e.Answer("subject-1", "session-1", decision.Challenge.Value, fresh); !errors.Is(err, impl.ErrChallengeUsed) {
		t.Fatalf("second answer error = %v, want ErrChallengeUsed", err)
	}
}

func TestAnswerRejectsUnknownChallenge(t *testing.T) {
	e := newEval(8)
	mustEvent(t, e, "subject-1", "session-1", 1, "claim:group")
	if _, err := e.Evaluate(evalClaims("subject-1", "session-1", "tok-old", evalNow.Add(-time.Minute))); err != nil {
		t.Fatalf("Evaluate failed: %v", err)
	}
	fresh := evalClaims("subject-1", "session-1", "tok-new", evalNow.Add(time.Minute))
	if _, err := e.Answer("subject-1", "session-1", "challenge-never-issued", fresh); !errors.Is(err, impl.ErrNoChallenge) {
		t.Fatalf("unknown challenge error = %v, want ErrNoChallenge", err)
	}
	if stats := e.Stats(); stats.PendingChallenges != 1 {
		t.Fatalf("pending challenges = %d, want 1", stats.PendingChallenges)
	}
}

func TestChallengeExpiresOutsideWindow(t *testing.T) {
	e := newEval(8)
	mustEvent(t, e, "subject-1", "session-1", 1, "claim:group")
	decision, err := e.Evaluate(evalClaims("subject-1", "session-1", "tok-old", evalNow.Add(-time.Minute)))
	if err != nil || decision.Allowed {
		t.Fatalf("stale evaluate = %+v/%v, want a challenge", decision, err)
	}
	e.SetNow(decision.Challenge.ExpiresAt.Add(time.Second))
	fresh := evalClaims("subject-1", "session-1", "tok-new", evalNow.Add(time.Minute))
	if _, err := e.Answer("subject-1", "session-1", decision.Challenge.Value, fresh); !errors.Is(err, impl.ErrChallengeExpired) {
		t.Fatalf("expired challenge error = %v, want ErrChallengeExpired", err)
	}
	if _, ok := e.PendingChallenge("subject-1", "session-1"); ok {
		t.Fatal("expired challenge still reported as pending")
	}
}

func TestEventBudgetCapsRegistration(t *testing.T) {
	e := newEval(2)
	mustEvent(t, e, "subject-1", "", 1, "claim:one")
	mustEvent(t, e, "subject-1", "", 2, "claim:two")
	if _, err := e.RegisterCriticalEvent("subject-1", "", 3, "claim:three"); !errors.Is(err, impl.ErrEventBudget) {
		t.Fatalf("third event error = %v, want ErrEventBudget", err)
	}
	if got := e.AdvancedSequence("subject-1"); got != 2 {
		t.Fatalf("sequence after budget rejection = %d, want 2", got)
	}
	if stats := e.Stats(); stats.Events != 2 {
		t.Fatalf("event count at budget = %d, want 2", stats.Events)
	}
}

func TestSequencesAreKeptPerSubject(t *testing.T) {
	e := newEval(8)
	mustEvent(t, e, "subject-a", "", 4, "claim:a")
	mustEvent(t, e, "subject-b", "", 1, "claim:b")
	if got := e.AdvancedSequence("subject-a"); got != 4 {
		t.Fatalf("subject-a sequence = %d, want 4", got)
	}
	if got := e.AdvancedSequence("subject-b"); got != 1 {
		t.Fatalf("subject-b sequence = %d, want 1", got)
	}
	if got := e.AdvancedSequence("subject-c"); got != 0 {
		t.Fatalf("unknown subject sequence = %d, want 0", got)
	}
	decision, err := e.Evaluate(evalClaims("subject-b", "session-b", "tok-b", evalNow.Add(time.Minute)))
	if err != nil || !decision.Allowed {
		t.Fatalf("token issued after the subject-b event = %+v/%v, want allowed", decision, err)
	}
}

func TestSnapshotRestorePreservesEvaluationState(t *testing.T) {
	e := newEval(8)
	mustEvent(t, e, "subject-1", "session-1", 2, "claim:hook")
	decision, err := e.Evaluate(evalClaims("subject-1", "session-1", "tok-old", evalNow.Add(-time.Minute)))
	if err != nil || decision.Allowed || decision.Challenge.Value == "" {
		t.Fatalf("stale evaluate = %+v/%v, want a challenge", decision, err)
	}
	data, err := e.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newEval(8)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if _, err := restored.RegisterCriticalEvent("subject-1", "", 1, "claim:older"); !errors.Is(err, impl.ErrStaleEventSequence) {
		t.Fatalf("sequence after restore error = %v, want ErrStaleEventSequence", err)
	}
	if got := restored.AdvancedSequence("subject-1"); got != 2 {
		t.Fatalf("restored sequence = %d, want 2", got)
	}
	pending, ok := restored.PendingChallenge("subject-1", "session-1")
	if !ok || pending.Value != decision.Challenge.Value {
		t.Fatalf("restored challenge = %+v/%v, want %q", pending, ok, decision.Challenge.Value)
	}
	if restored.Stats() != e.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), e.Stats())
	}
	fresh := evalClaims("subject-1", "session-1", "tok-new", evalNow.Add(time.Minute))
	recovered, err := restored.Answer("subject-1", "session-1", pending.Value, fresh)
	if err != nil || !recovered.Allowed {
		t.Fatalf("answer after restore = %+v/%v, want allowed", recovered, err)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	e := newEval(8)
	mustEvent(t, e, "subject-1", "", 1, "claim:group")
	if err := e.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := e.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if got := e.AdvancedSequence("subject-1"); got != 1 {
		t.Fatalf("sequence after bad restore = %d, want 1", got)
	}
	if stats := e.Stats(); stats.Events != 1 || stats.Subjects != 1 {
		t.Fatalf("stats after bad restore = %+v, want one subject and one event", stats)
	}
}

func TestStatsTrackChallengesAndDecisions(t *testing.T) {
	e := newEval(8)
	if decision, err := e.Evaluate(evalClaims("subject-1", "session-1", "tok-1", evalNow)); err != nil || !decision.Allowed {
		t.Fatalf("initial evaluate = %+v/%v, want allowed", decision, err)
	}
	mustEvent(t, e, "subject-1", "session-1", 1, "claim:group")
	decision, err := e.Evaluate(evalClaims("subject-1", "session-1", "tok-1", evalNow))
	if err != nil || decision.Allowed {
		t.Fatalf("stale evaluate = %+v/%v, want a challenge", decision, err)
	}
	stats := e.Stats()
	if stats.Subjects != 1 || stats.Sessions != 1 || stats.Events != 1 {
		t.Fatalf("stats counts = %+v, want one subject, one session and one event", stats)
	}
	if stats.ChallengesIssued != 1 || stats.PendingChallenges != 1 {
		t.Fatalf("challenge counters = %+v, want one issued and one pending", stats)
	}
	if stats.Allowed != 1 || stats.Denied != 1 {
		t.Fatalf("decision counters = %+v, want one allowed and one denied", stats)
	}
	fresh := evalClaims("subject-1", "session-1", "tok-2", evalNow.Add(time.Minute))
	if _, err := e.Answer("subject-1", "session-1", decision.Challenge.Value, fresh); err != nil {
		t.Fatalf("Answer failed: %v", err)
	}
	final := e.Stats()
	if final.Allowed != 2 || final.PendingChallenges != 0 || final.ChallengesIssued != 1 {
		t.Fatalf("stats after answer = %+v, want two allowed and no pending challenge", final)
	}
}

func TestConfigAndClockDriveTimestamps(t *testing.T) {
	e := impl.NewContinuousAccessEvaluation(impl.EvaluationConfig{
		ChallengeWindow:     90 * time.Second,
		MaxEventsPerSubject: 3,
	})
	if e.Config().ChallengeWindow != 90*time.Second || e.Config().MaxEventsPerSubject != 3 {
		t.Fatalf("config = %+v, want the constructor values", e.Config())
	}
	e.SetNow(evalNow)
	event := mustEvent(t, e, "subject-1", "session-1", 1, "claim:group")
	if !event.RecordedAt.Equal(evalNow) {
		t.Fatalf("event recorded at = %v, want %v", event.RecordedAt, evalNow)
	}
	decision, err := e.Evaluate(evalClaims("subject-1", "session-1", "tok-old", evalNow.Add(-time.Minute)))
	if err != nil || decision.Allowed {
		t.Fatalf("stale evaluate = %+v/%v, want a challenge", decision, err)
	}
	if !decision.Challenge.IssuedAt.Equal(evalNow) {
		t.Fatalf("challenge issued at = %v, want %v", decision.Challenge.IssuedAt, evalNow)
	}
	if !decision.Challenge.ExpiresAt.Equal(evalNow.Add(90 * time.Second)) {
		t.Fatalf("challenge expires at = %v, want %v", decision.Challenge.ExpiresAt, evalNow.Add(90*time.Second))
	}
}

func TestConcurrentAnswerConsumesChallengeOnce(t *testing.T) {
	e := newEval(8)
	mustEvent(t, e, "subject-1", "session-1", 1, "claim:group")
	decision, err := e.Evaluate(evalClaims("subject-1", "session-1", "tok-old", evalNow.Add(-time.Minute)))
	if err != nil || decision.Allowed {
		t.Fatalf("stale evaluate = %+v/%v, want a challenge", decision, err)
	}
	fresh := evalClaims("subject-1", "session-1", "tok-new", evalNow.Add(time.Minute))
	const workers = 16
	var wg sync.WaitGroup
	results := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := e.Answer("subject-1", "session-1", decision.Challenge.Value, fresh)
			results <- err
		}()
	}
	wg.Wait()
	close(results)
	okCount, usedCount := 0, 0
	for err := range results {
		switch {
		case err == nil:
			okCount++
		case errors.Is(err, impl.ErrChallengeUsed):
			usedCount++
		default:
			t.Fatalf("concurrent answer error = %v, want nil or ErrChallengeUsed", err)
		}
	}
	if okCount != 1 || usedCount != workers-1 {
		t.Fatalf("concurrent answers = %d allowed and %d used, want 1 and %d", okCount, usedCount, workers-1)
	}
	if stats := e.Stats(); stats.Allowed != 1 || stats.PendingChallenges != 0 {
		t.Fatalf("stats after concurrent answers = %+v, want one allowed and no pending", stats)
	}
}

func TestRepeatedStaleEvaluateKeepsOneChallenge(t *testing.T) {
	e := newEval(8)
	mustEvent(t, e, "subject-1", "session-1", 1, "claim:group")
	stale := evalClaims("subject-1", "session-1", "tok-old", evalNow.Add(-time.Minute))
	first, err := e.Evaluate(stale)
	if err != nil || first.Allowed {
		t.Fatalf("first stale evaluate = %+v/%v, want a challenge", first, err)
	}
	second, err := e.Evaluate(stale)
	if err != nil || second.Allowed {
		t.Fatalf("second stale evaluate = %+v/%v, want a challenge", second, err)
	}
	if first.Challenge.Value != second.Challenge.Value {
		t.Fatalf("challenge values = %q and %q, want the same pending value", first.Challenge.Value, second.Challenge.Value)
	}
	stats := e.Stats()
	if stats.ChallengesIssued != 1 || stats.PendingChallenges != 1 || stats.Denied != 2 {
		t.Fatalf("stats = %+v, want one challenge issued and two denied decisions", stats)
	}
	state, ok := e.SessionState("subject-1", "session-1")
	if !ok || !state.Pending || state.LastSequence != 1 {
		t.Fatalf("session state = %+v/%v, want a pending challenge and sequence 1", state, ok)
	}
}
