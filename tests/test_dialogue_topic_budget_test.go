package task

import (
	"errors"
	"testing"

	impl "gsb/batch66-go-game-dev-04"
)

var dialogueCfg = impl.DialogueConfig{
	QuotaPerSession:  2,
	MaxFollowUps:     2,
	MaxVisibleTopics: 4,
	Topics: []impl.TopicSpec{
		{TopicID: "gate", Title: "Gate", Answer: "The gate opens at dawn."},
		{TopicID: "yard", Title: "Yard", Answer: "The yard is quiet."},
		{TopicID: "hall", Title: "Hall", Answer: "The hall is empty."},
		{TopicID: "sigil", Title: "Sigil", Keywords: []string{"sigil"}, Answer: "The sigil is old."},
		{TopicID: "hidden", Title: "Hidden", Answer: "Hidden answer."},
	},
}

func newDialogue(cfg impl.DialogueConfig) *impl.DialogueTopicBudget {
	return impl.NewDialogueTopicBudget(cfg)
}

func mustBeginSession(t *testing.T, b *impl.DialogueTopicBudget, sessionID string, frame int) impl.SessionInfo {
	t.Helper()
	info, err := b.BeginSession(impl.SessionRequest{SessionID: sessionID, Frame: frame})
	if err != nil {
		t.Fatalf("BeginSession(%q, %d) failed: %v", sessionID, frame, err)
	}
	return info
}

func mustAsk(t *testing.T, b *impl.DialogueTopicBudget, requestID, topicID string, frame int) impl.Answer {
	t.Helper()
	answer, err := b.AskTopic(impl.AskRequest{RequestID: requestID, TopicID: topicID, Frame: frame})
	if err != nil {
		t.Fatalf("AskTopic(%q, %q, %d) failed: %v", requestID, topicID, frame, err)
	}
	return answer
}

func viewByID(t *testing.T, views []impl.TopicView, topicID string) impl.TopicView {
	t.Helper()
	for _, view := range views {
		if view.TopicID == topicID {
			return view
		}
	}
	t.Fatalf("topic %q missing from visible list %+v", topicID, views)
	return impl.TopicView{}
}

func TestDialogueConfigAndBeginSession(t *testing.T) {
	b := newDialogue(dialogueCfg)
	cfg := b.Config()
	if cfg.QuotaPerSession != 2 || cfg.MaxFollowUps != 2 || len(cfg.Topics) != 5 {
		t.Fatalf("Config() = %+v, want quota 2, follow-ups 2 and five topics", cfg)
	}
	info := mustBeginSession(t, b, "session-1", 0)
	if info.Generation != 1 || info.Quota != 2 || info.SessionID != "session-1" {
		t.Fatalf("session info = %+v, want generation 1 with quota 2", info)
	}
	if !b.Active() || b.Quota() != 2 || b.Frame() != 0 {
		t.Fatalf("active/quota/frame = %v/%d/%d, want true/2/0", b.Active(), b.Quota(), b.Frame())
	}
}

func TestSessionValidationAndNoSessionErrors(t *testing.T) {
	b := newDialogue(dialogueCfg)
	if _, err := b.BeginSession(impl.SessionRequest{SessionID: " ", Frame: 0}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank session error = %v, want ErrInvalidRequest", err)
	}
	if _, err := b.BeginSession(impl.SessionRequest{SessionID: "session-1", Frame: -1}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative frame error = %v, want ErrInvalidRequest", err)
	}
	if _, err := b.AskTopic(impl.AskRequest{RequestID: "ask-1", TopicID: "gate", Frame: 0}); !errors.Is(err, impl.ErrNoSession) {
		t.Fatalf("ask without session error = %v, want ErrNoSession", err)
	}
	if err := b.LearnKeyword("sigil"); !errors.Is(err, impl.ErrNoSession) {
		t.Fatalf("learn without session error = %v, want ErrNoSession", err)
	}
	if _, err := b.EndSession(); !errors.Is(err, impl.ErrNoSession) {
		t.Fatalf("end without session error = %v, want ErrNoSession", err)
	}
}

func TestAskUnlockedTopicConsumesQuota(t *testing.T) {
	b := newDialogue(dialogueCfg)
	mustBeginSession(t, b, "session-1", 0)
	answer := mustAsk(t, b, "ask-1", "gate", 0)
	if answer.Text != "The gate opens at dawn." || answer.Cached || answer.QuotaLeft != 1 {
		t.Fatalf("answer = %+v, want a fresh answer and one quota left", answer)
	}
	if answer.Generation != 1 || answer.FollowUps != 0 {
		t.Fatalf("answer generation/follow-ups = %d/%d, want 1/0", answer.Generation, answer.FollowUps)
	}
	if b.Quota() != 1 {
		t.Fatalf("quota = %d, want 1", b.Quota())
	}
	view, ok := b.TopicViewOf("gate")
	if !ok || view.Status != impl.TopicAsked || view.Summary != answer.Text {
		t.Fatalf("gate view = %+v/%v, want asked with the first answer as summary", view, ok)
	}
}

func TestRepeatAskReturnsCachedAnswerWithoutQuota(t *testing.T) {
	b := newDialogue(dialogueCfg)
	mustBeginSession(t, b, "session-1", 0)
	first := mustAsk(t, b, "ask-1", "gate", 0)
	second := mustAsk(t, b, "ask-2", "gate", 0)
	if !second.Cached || second.Text != first.Text {
		t.Fatalf("second answer = %+v, want the cached first answer", second)
	}
	if second.QuotaLeft != 1 || second.FollowUps != 1 {
		t.Fatalf("second quota/follow-ups = %d/%d, want 1/1", second.QuotaLeft, second.FollowUps)
	}
	if b.Quota() != 1 {
		t.Fatalf("quota after repeat = %d, want 1", b.Quota())
	}
}

func TestFollowUpLimitRejectsFurtherRepeats(t *testing.T) {
	b := newDialogue(dialogueCfg)
	mustBeginSession(t, b, "session-1", 0)
	mustAsk(t, b, "ask-1", "gate", 0)
	mustAsk(t, b, "ask-2", "gate", 0)
	mustAsk(t, b, "ask-3", "gate", 0)
	if _, err := b.AskTopic(impl.AskRequest{RequestID: "ask-4", TopicID: "gate", Frame: 0}); !errors.Is(err, impl.ErrFollowUpLimit) {
		t.Fatalf("follow-up limit error = %v, want ErrFollowUpLimit", err)
	}
	if b.Quota() != 1 {
		t.Fatalf("quota at follow-up limit = %d, want 1", b.Quota())
	}
}

func TestAskLockedTopicRejected(t *testing.T) {
	b := newDialogue(dialogueCfg)
	mustBeginSession(t, b, "session-1", 0)
	if _, err := b.AskTopic(impl.AskRequest{RequestID: "ask-1", TopicID: "sigil", Frame: 0}); !errors.Is(err, impl.ErrTopicLocked) {
		t.Fatalf("locked topic error = %v, want ErrTopicLocked", err)
	}
	if b.Quota() != 2 {
		t.Fatalf("quota after locked ask = %d, want 2", b.Quota())
	}
	view, ok := b.TopicViewOf("sigil")
	if !ok || view.Status != impl.TopicLocked {
		t.Fatalf("sigil view = %+v/%v, want locked", view, ok)
	}
}

func TestAskUnknownTopicRejected(t *testing.T) {
	b := newDialogue(dialogueCfg)
	mustBeginSession(t, b, "session-1", 0)
	if _, err := b.AskTopic(impl.AskRequest{RequestID: "ask-1", TopicID: "missing", Frame: 0}); !errors.Is(err, impl.ErrUnknownTopic) {
		t.Fatalf("unknown topic error = %v, want ErrUnknownTopic", err)
	}
}

func TestAskBeyondVisibleCapRejected(t *testing.T) {
	b := newDialogue(dialogueCfg)
	mustBeginSession(t, b, "session-1", 0)
	if _, err := b.AskTopic(impl.AskRequest{RequestID: "ask-1", TopicID: "hidden", Frame: 0}); !errors.Is(err, impl.ErrTopicNotVisible) {
		t.Fatalf("hidden topic error = %v, want ErrTopicNotVisible", err)
	}
}

func TestAskWithoutQuotaRejected(t *testing.T) {
	b := newDialogue(dialogueCfg)
	mustBeginSession(t, b, "session-1", 0)
	mustAsk(t, b, "ask-1", "gate", 0)
	mustAsk(t, b, "ask-2", "yard", 0)
	if b.Quota() != 0 {
		t.Fatalf("quota before exhausted ask = %d, want 0", b.Quota())
	}
	if _, err := b.AskTopic(impl.AskRequest{RequestID: "ask-3", TopicID: "hall", Frame: 0}); !errors.Is(err, impl.ErrNoQuota) {
		t.Fatalf("exhausted quota error = %v, want ErrNoQuota", err)
	}
	if b.Quota() != 0 {
		t.Fatalf("quota after rejected ask = %d, want 0", b.Quota())
	}
}

func TestDuplicateAskRequestRejected(t *testing.T) {
	b := newDialogue(dialogueCfg)
	mustBeginSession(t, b, "session-1", 0)
	mustAsk(t, b, "ask-1", "gate", 0)
	if _, err := b.AskTopic(impl.AskRequest{RequestID: "ask-1", TopicID: "gate", Frame: 0}); !errors.Is(err, impl.ErrDuplicateRequest) {
		t.Fatalf("duplicate request error = %v, want ErrDuplicateRequest", err)
	}
	if b.Quota() != 1 {
		t.Fatalf("quota after duplicate = %d, want 1", b.Quota())
	}
	view, ok := b.TopicViewOf("gate")
	if !ok || view.FollowUps != 0 {
		t.Fatalf("gate view after duplicate = %+v/%v, want zero follow-ups", view, ok)
	}
}

func TestAskValidatesRequestAndFrames(t *testing.T) {
	b := newDialogue(dialogueCfg)
	mustBeginSession(t, b, "session-1", 0)
	if _, err := b.AskTopic(impl.AskRequest{RequestID: " ", TopicID: "gate", Frame: 0}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank request error = %v, want ErrInvalidRequest", err)
	}
	if _, err := b.AskTopic(impl.AskRequest{RequestID: "ask-1", TopicID: " ", Frame: 0}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank topic error = %v, want ErrInvalidRequest", err)
	}
	if _, err := b.AdvanceFrame(5); err != nil {
		t.Fatalf("AdvanceFrame failed: %v", err)
	}
	if _, err := b.AskTopic(impl.AskRequest{RequestID: "ask-2", TopicID: "gate", Frame: 4}); !errors.Is(err, impl.ErrFrameRegression) {
		t.Fatalf("old ask frame error = %v, want ErrFrameRegression", err)
	}
}

func TestVisibleTopicsShowTitlesAndStatuses(t *testing.T) {
	b := newDialogue(dialogueCfg)
	mustBeginSession(t, b, "session-1", 0)
	views := b.VisibleTopics()
	if len(views) != 4 {
		t.Fatalf("visible topics = %d, want 4", len(views))
	}
	wantIDs := []string{"gate", "yard", "hall", "sigil"}
	for i, id := range wantIDs {
		if views[i].TopicID != id || views[i].Title == "" {
			t.Fatalf("view %d = %+v, want topic %q with a title", i, views[i], id)
		}
	}
	if views[0].Status != impl.TopicAskable || views[1].Status != impl.TopicAskable || views[2].Status != impl.TopicAskable {
		t.Fatalf("unlocked statuses = %v/%v/%v, want askable", views[0].Status, views[1].Status, views[2].Status)
	}
	if views[3].Status != impl.TopicLocked {
		t.Fatalf("sigil status = %v, want locked", views[3].Status)
	}
}

func TestAskedTopicBecomesReadOnlySummary(t *testing.T) {
	b := newDialogue(dialogueCfg)
	mustBeginSession(t, b, "session-1", 0)
	answer := mustAsk(t, b, "ask-1", "gate", 0)
	view := viewByID(t, b.VisibleTopics(), "gate")
	if view.Status != impl.TopicAsked || view.Summary != answer.Text || view.FollowUps != 0 {
		t.Fatalf("asked view = %+v, want asked with summary %q", view, answer.Text)
	}
	asked := b.AskedTopics()
	if len(asked) != 1 || asked[0] != "gate" {
		t.Fatalf("asked topics = %v, want [gate]", asked)
	}
}

func TestSnapshotRestoreKeepsDialogueState(t *testing.T) {
	b := newDialogue(dialogueCfg)
	mustBeginSession(t, b, "session-1", 0)
	mustAsk(t, b, "ask-1", "gate", 0)
	mustAsk(t, b, "ask-2", "yard", 0)
	data, err := b.Snapshot()
	if err != nil || len(data) == 0 {
		t.Fatalf("Snapshot = %d bytes/%v, want data", len(data), err)
	}
	restored := newDialogue(dialogueCfg)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Quota() != 0 || !restored.Active() {
		t.Fatalf("restored quota/active = %d/%v, want 0/true", restored.Quota(), restored.Active())
	}
	view, ok := restored.TopicViewOf("gate")
	if !ok || view.Status != impl.TopicAsked || view.Summary != "The gate opens at dawn." {
		t.Fatalf("restored gate view = %+v/%v, want asked with summary", view, ok)
	}
	repeat := mustAsk(t, restored, "ask-3", "gate", 0)
	if !repeat.Cached || repeat.QuotaLeft != 0 || repeat.FollowUps != 1 {
		t.Fatalf("repeat after restore = %+v, want cached answer with no quota", repeat)
	}
	if _, err := restored.AskTopic(impl.AskRequest{RequestID: "ask-1", TopicID: "gate", Frame: 0}); !errors.Is(err, impl.ErrDuplicateRequest) {
		t.Fatalf("duplicate after restore error = %v, want ErrDuplicateRequest", err)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	b := newDialogue(dialogueCfg)
	mustBeginSession(t, b, "session-1", 0)
	mustAsk(t, b, "ask-1", "gate", 0)
	if err := b.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := b.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if b.Quota() != 1 || !b.Active() {
		t.Fatalf("quota/active after bad restore = %d/%v, want 1/true", b.Quota(), b.Active())
	}
	view, ok := b.TopicViewOf("gate")
	if !ok || view.Status != impl.TopicAsked {
		t.Fatalf("gate view after bad restore = %+v/%v, want asked", view, ok)
	}
	stats := b.Stats()
	if stats.Sessions != 1 || stats.FreshAnswers != 1 || stats.CachedAnswers != 0 || stats.QuotaSpent != 1 {
		t.Fatalf("stats = %+v, want one session, one fresh answer and one spent quota", stats)
	}
}
