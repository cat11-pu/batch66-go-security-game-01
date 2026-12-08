package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch66-go-game-dev-04"
)

func TestDeferredKeywordAndQuotaBlocked(t *testing.T) {
	cfg := impl.DialogueConfig{
		QuotaPerSession:  2,
		MaxFollowUps:     1,
		MaxVisibleTopics: 5,
		Topics: []impl.TopicSpec{
			{TopicID: "a", Answer: "A"},
			{TopicID: "b", Answer: "B"},
			{TopicID: "c", Keywords: []string{"key"}, Answer: "C"},
		},
	}
	b := impl.NewDialogueTopicBudget(cfg)
	if _, err := b.BeginSession(impl.SessionRequest{SessionID: "s", Frame: 0}); err != nil {
		t.Fatal(err)
	}
	if err := b.LearnKeyword("key"); err != nil {
		t.Fatal(err)
	}
	if _, err := b.AskTopic(impl.AskRequest{RequestID: "r0", TopicID: "c", Frame: 0}); !errors.Is(err, impl.ErrTopicLocked) {
		t.Fatalf("same-frame keyword unlocked topic: %v", err)
	}
	if _, err := b.AskTopic(impl.AskRequest{RequestID: "r1", TopicID: "a", Frame: 0}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.AskTopic(impl.AskRequest{RequestID: "r2", TopicID: "b", Frame: 0}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.AdvanceFrame(1); err != nil {
		t.Fatal(err)
	}
	view, ok := b.TopicViewOf("c")
	if !ok || view.Status != impl.TopicQuotaBlocked {
		t.Fatalf("newly unlocked topic = %+v/%v, want quota-blocked", view, ok)
	}
	if _, err := b.AskTopic(impl.AskRequest{RequestID: "r3", TopicID: "c", Frame: 1}); !errors.Is(err, impl.ErrNoQuota) {
		t.Fatalf("quota-blocked ask error = %v", err)
	}
}

func TestGenerationReset(t *testing.T) {
	b := impl.NewDialogueTopicBudget(dialogueCfg)
	if _, err := b.BeginSession(impl.SessionRequest{SessionID: "s1", Frame: 0}); err != nil {
		t.Fatal(err)
	}
	first, err := b.AskTopic(impl.AskRequest{RequestID: "r1", TopicID: "gate", Frame: 0})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.EndSession(); err != nil {
		t.Fatal(err)
	}
	if len(b.AskedTopics()) != 0 || b.Quota() != 2 || b.Active() {
		t.Fatalf("after end: asked=%v quota=%d active=%v", b.AskedTopics(), b.Quota(), b.Active())
	}
	info, err := b.BeginSession(impl.SessionRequest{SessionID: "s2", Frame: 0})
	if err != nil {
		t.Fatal(err)
	}
	if info.Generation != 2 || info.Quota != 2 {
		t.Fatalf("new generation = %+v", info)
	}
	again, err := b.AskTopic(impl.AskRequest{RequestID: "r2", TopicID: "gate", Frame: 0})
	if err != nil {
		t.Fatal(err)
	}
	if again.Cached || again.Text != first.Text || again.QuotaLeft != 1 {
		t.Fatalf("new generation answer = %+v, want fresh", again)
	}
}

func TestConcurrentDuplicateRequest(t *testing.T) {
	b := impl.NewDialogueTopicBudget(dialogueCfg)
	if _, err := b.BeginSession(impl.SessionRequest{SessionID: "s", Frame: 0}); err != nil {
		t.Fatal(err)
	}
	const workers = 64
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := b.AskTopic(impl.AskRequest{RequestID: "same", TopicID: "gate", Frame: 0})
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	success, duplicate := 0, 0
	for err := range errs {
		switch {
		case err == nil:
			success++
		case errors.Is(err, impl.ErrDuplicateRequest):
			duplicate++
		default:
			t.Fatalf("unexpected concurrent ask error: %v", err)
		}
	}
	if success != 1 || duplicate != workers-1 || b.Quota() != 1 {
		t.Fatalf("success=%d duplicate=%d quota=%d", success, duplicate, b.Quota())
	}
}

func TestSnapshotPendingKeyword(t *testing.T) {
	b := impl.NewDialogueTopicBudget(dialogueCfg)
	if _, err := b.BeginSession(impl.SessionRequest{SessionID: "s", Frame: 0}); err != nil {
		t.Fatal(err)
	}
	if err := b.LearnKeyword("sigil"); err != nil {
		t.Fatal(err)
	}
	data, err := b.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	restored := impl.NewDialogueTopicBudget(dialogueCfg)
	if err := restored.Restore(data); err != nil {
		t.Fatal(err)
	}
	if _, err := restored.AdvanceFrame(1); err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprint(restored.KnownKeywords()); got != "[sigil]" {
		t.Fatalf("known after restore+advance = %s", got)
	}
}
