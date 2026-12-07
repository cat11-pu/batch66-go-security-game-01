package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch66-go-safety-auth-16"
)

var fedNow = time.Date(2026, 9, 14, 8, 0, 0, 0, time.UTC)

const (
	fedReply  = "https://rp.example/acs"
	fedCtx    = "ctx-abc"
	fedIssuer = "issuer-a"
)

func newFedBinding(maxPending int, window time.Duration) *impl.WsFedReplyBinding {
	b := impl.NewWsFedReplyBinding(impl.WsFedConfig{MaxPending: maxPending, ReceiptWindow: window})
	b.SetNow(fedNow)
	return b
}

func mustFedRequest(t *testing.T, b *impl.WsFedReplyBinding, id, addr, ctx, issuer string) {
	t.Helper()
	err := b.RegisterRequest(impl.WsFedRequest{
		RequestID:    id,
		ReplyAddress: addr,
		Context:      ctx,
		Issuer:       issuer,
	})
	if err != nil {
		t.Fatalf("RegisterRequest(%q) failed: %v", id, err)
	}
}

func fedReceipt(id, addr, ctx, issuer string) impl.WsFedReceipt {
	return impl.WsFedReceipt{
		RequestID:      id,
		ReplyAddress:   addr,
		Context:        ctx,
		Issuer:         issuer,
		SignatureValid: true,
	}
}

func TestRegisterRequestValidatesFieldsAndDuplicates(t *testing.T) {
	b := newFedBinding(4, 0)
	bad := []impl.WsFedRequest{
		{ReplyAddress: fedReply, Context: fedCtx, Issuer: fedIssuer},
		{RequestID: "r1", Context: fedCtx, Issuer: fedIssuer},
		{RequestID: "r1", ReplyAddress: fedReply, Issuer: fedIssuer},
		{RequestID: "r1", ReplyAddress: fedReply, Context: fedCtx},
	}
	for _, req := range bad {
		if err := b.RegisterRequest(req); !errors.Is(err, impl.ErrInvalidRequest) {
			t.Fatalf("RegisterRequest(%+v) = %v, want ErrInvalidRequest", req, err)
		}
	}
	mustFedRequest(t, b, "r1", fedReply, fedCtx, fedIssuer)
	stored, ok := b.Lookup("r1")
	if !ok || stored.RequestID != "r1" || !stored.RegisteredAt.Equal(fedNow) {
		t.Fatalf("Lookup(r1) = %+v/%v, want the request registered at %v", stored, ok, fedNow)
	}
	duplicate := impl.WsFedRequest{RequestID: "r1", ReplyAddress: fedReply, Context: fedCtx, Issuer: fedIssuer}
	if err := b.RegisterRequest(duplicate); !errors.Is(err, impl.ErrRequestExists) {
		t.Fatalf("duplicate request error = %v, want ErrRequestExists", err)
	}
	if _, ok := b.Lookup("r-missing"); ok {
		t.Fatal("Lookup(r-missing) reported a request")
	}
	if stats := b.Stats(); stats.Pending != 1 {
		t.Fatalf("stats = %+v, want one pending request", stats)
	}
}

func TestRegisterRequestHonorsPendingBudget(t *testing.T) {
	b := newFedBinding(1, 0)
	mustFedRequest(t, b, "r1", fedReply, fedCtx, fedIssuer)
	err := b.RegisterRequest(impl.WsFedRequest{RequestID: "r2", ReplyAddress: fedReply, Context: fedCtx, Issuer: fedIssuer})
	if !errors.Is(err, impl.ErrPendingBudget) {
		t.Fatalf("second request error = %v, want ErrPendingBudget", err)
	}
	if _, ok := b.Lookup("r2"); ok {
		t.Fatal("budget rejection still registered the request")
	}
	if stats := b.Stats(); stats.Pending != 1 {
		t.Fatalf("stats at budget = %+v, want one pending request", stats)
	}
	if _, err := b.Receipt(fedReceipt("r1", fedReply, fedCtx, fedIssuer)); err != nil {
		t.Fatalf("Receipt(r1) failed: %v", err)
	}
	mustFedRequest(t, b, "r2", fedReply, fedCtx, fedIssuer)
	if stats := b.Stats(); stats.Pending != 1 || stats.Consumed != 1 {
		t.Fatalf("stats after freeing budget = %+v, want one pending and one consumed", stats)
	}
}

func TestReceiptConsumesMatchingRequest(t *testing.T) {
	b := newFedBinding(2, 0)
	mustFedRequest(t, b, "r1", fedReply, fedCtx, fedIssuer)
	session, err := b.Receipt(fedReceipt("r1", fedReply, fedCtx, fedIssuer))
	if err != nil {
		t.Fatalf("Receipt(r1) failed: %v", err)
	}
	if session.RequestID != "r1" || session.Issuer != fedIssuer || session.SessionID == "" {
		t.Fatalf("session = %+v, want request r1, issuer %q and a session identifier", session, fedIssuer)
	}
	if !session.IssuedAt.Equal(fedNow) {
		t.Fatalf("session issued at = %v, want %v", session.IssuedAt, fedNow)
	}
	if _, ok := b.Lookup("r1"); ok {
		t.Fatal("consumed request is still reported as pending")
	}
	if stats := b.Stats(); stats.Pending != 0 || stats.Consumed != 1 || stats.Rejected != 0 {
		t.Fatalf("stats = %+v, want zero pending, one consumed and no rejections", stats)
	}
}

func TestReceiptRejectsReplyAddressMismatch(t *testing.T) {
	b := newFedBinding(2, 0)
	mustFedRequest(t, b, "r1", fedReply, fedCtx, fedIssuer)
	for _, addr := range []string{fedReply + "/extra", "https://rp.example/acs2"} {
		if _, err := b.Receipt(fedReceipt("r1", addr, fedCtx, fedIssuer)); !errors.Is(err, impl.ErrReplyMismatch) {
			t.Fatalf("Receipt with reply %q error = %v, want ErrReplyMismatch", addr, err)
		}
	}
	if stats := b.Stats(); stats.Rejected != 2 || stats.Pending != 1 || stats.Consumed != 0 {
		t.Fatalf("stats after mismatches = %+v, want two rejections and one pending request", stats)
	}
	if _, err := b.Receipt(fedReceipt("r1", fedReply, fedCtx, fedIssuer)); err != nil {
		t.Fatalf("matching receipt after mismatches failed: %v", err)
	}
}

func TestReceiptRejectsContextMismatch(t *testing.T) {
	b := newFedBinding(2, 0)
	mustFedRequest(t, b, "r1", fedReply, fedCtx, fedIssuer)
	if _, err := b.Receipt(fedReceipt("r1", fedReply, "", fedIssuer)); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty context error = %v, want ErrInvalidRequest", err)
	}
	if _, err := b.Receipt(fedReceipt("r1", fedReply, "ctx-xyz", fedIssuer)); !errors.Is(err, impl.ErrContextMismatch) {
		t.Fatalf("altered context error = %v, want ErrContextMismatch", err)
	}
	if stats := b.Stats(); stats.Rejected != 2 || stats.Pending != 1 {
		t.Fatalf("stats after context mismatches = %+v, want two rejections and one pending request", stats)
	}
}

func TestReceiptRejectsUnknownRequest(t *testing.T) {
	b := newFedBinding(2, 0)
	if _, err := b.Receipt(fedReceipt("r-missing", fedReply, fedCtx, fedIssuer)); !errors.Is(err, impl.ErrRequestNotFound) {
		t.Fatalf("unknown request error = %v, want ErrRequestNotFound", err)
	}
	if stats := b.Stats(); stats.Rejected != 1 || stats.Consumed != 0 {
		t.Fatalf("stats = %+v, want one rejection", stats)
	}
}

func TestReceiptRejectsInvalidSignature(t *testing.T) {
	b := newFedBinding(2, 0)
	mustFedRequest(t, b, "r1", fedReply, fedCtx, fedIssuer)
	rec := fedReceipt("r1", fedReply, fedCtx, fedIssuer)
	rec.SignatureValid = false
	if _, err := b.Receipt(rec); !errors.Is(err, impl.ErrSignatureInvalid) {
		t.Fatalf("invalid signature error = %v, want ErrSignatureInvalid", err)
	}
	if stats := b.Stats(); stats.Rejected != 1 || stats.Pending != 1 {
		t.Fatalf("stats = %+v, want one rejection and one pending request", stats)
	}
}

func TestReceiptReplayIsRejected(t *testing.T) {
	b := newFedBinding(2, 0)
	mustFedRequest(t, b, "r1", fedReply, fedCtx, fedIssuer)
	if _, err := b.Receipt(fedReceipt("r1", fedReply, fedCtx, fedIssuer)); err != nil {
		t.Fatalf("first receipt failed: %v", err)
	}
	second, err := b.Receipt(fedReceipt("r1", fedReply, fedCtx, fedIssuer))
	if !errors.Is(err, impl.ErrReceiptReplayed) {
		t.Fatalf("replayed receipt error = %v, want ErrReceiptReplayed", err)
	}
	if second.SessionID != "" || second.RequestID != "" {
		t.Fatalf("replayed receipt returned session %+v, want zero value", second)
	}
	if stats := b.Stats(); stats.Consumed != 1 || stats.Pending != 0 || stats.Rejected != 1 {
		t.Fatalf("stats after replay = %+v, want one consumed and one rejection", stats)
	}
}

func TestReceiptRejectsIssuerMismatch(t *testing.T) {
	b := newFedBinding(2, 0)
	mustFedRequest(t, b, "r1", fedReply, fedCtx, fedIssuer)
	if _, err := b.Receipt(fedReceipt("r1", fedReply, fedCtx, "issuer-b")); !errors.Is(err, impl.ErrIssuerMismatch) {
		t.Fatalf("issuer mismatch error = %v, want ErrIssuerMismatch", err)
	}
	if stats := b.Stats(); stats.Pending != 1 || stats.Rejected != 1 {
		t.Fatalf("stats = %+v, want one pending request and one rejection", stats)
	}
	if _, err := b.Receipt(fedReceipt("r1", fedReply, fedCtx, fedIssuer)); err != nil {
		t.Fatalf("matching receipt after issuer mismatch failed: %v", err)
	}
}

func TestRegisterIssuerAliasRules(t *testing.T) {
	b := newFedBinding(2, 0)
	if err := b.RegisterIssuerAlias("", "issuer-a"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank alias error = %v, want ErrInvalidRequest", err)
	}
	if err := b.RegisterIssuerAlias("idp-a", "idp-a"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("self alias error = %v, want ErrInvalidRequest", err)
	}
	if err := b.RegisterIssuerAlias("idp-a", "issuer-a"); err != nil {
		t.Fatalf("first alias registration failed: %v", err)
	}
	if err := b.RegisterIssuerAlias("idp-a", "issuer-a"); err != nil {
		t.Fatalf("idempotent alias registration failed: %v", err)
	}
	if err := b.RegisterIssuerAlias("idp-a", "issuer-b"); !errors.Is(err, impl.ErrAliasConflict) {
		t.Fatalf("conflicting alias error = %v, want ErrAliasConflict", err)
	}
	if err := b.RegisterIssuerAlias("idp-b", "issuer-a"); err != nil {
		t.Fatalf("second alias registration failed: %v", err)
	}
	if stats := b.Stats(); stats != (impl.WsFedStats{}) {
		t.Fatalf("alias registration changed stats: %+v", stats)
	}
}

func TestExpiredRequestRejectsReceipt(t *testing.T) {
	b := newFedBinding(2, 30*time.Minute)
	mustFedRequest(t, b, "r1", fedReply, fedCtx, fedIssuer)
	b.SetNow(fedNow.Add(31 * time.Minute))
	if _, err := b.Receipt(fedReceipt("r1", fedReply, fedCtx, fedIssuer)); !errors.Is(err, impl.ErrRequestExpired) {
		t.Fatalf("expired receipt error = %v, want ErrRequestExpired", err)
	}
	if stats := b.Stats(); stats.Expired != 1 || stats.Pending != 0 || stats.Rejected != 0 {
		t.Fatalf("stats after expiry = %+v, want one expired request", stats)
	}
	if _, ok := b.Lookup("r1"); ok {
		t.Fatal("expired request is still reported as pending")
	}
	mustFedRequest(t, b, "r2", fedReply, fedCtx, fedIssuer)
	b.SetNow(fedNow.Add(61 * time.Minute))
	if _, err := b.Receipt(fedReceipt("r2", fedReply, fedCtx, fedIssuer)); err != nil {
		t.Fatalf("receipt exactly at the window boundary failed: %v", err)
	}
	if stats := b.Stats(); stats.Expired != 1 || stats.Consumed != 1 {
		t.Fatalf("stats after boundary receipt = %+v, want one expired and one consumed", stats)
	}
}

func TestConcurrentReceiptsConsumeOnce(t *testing.T) {
	b := newFedBinding(2, 0)
	mustFedRequest(t, b, "r1", fedReply, fedCtx, fedIssuer)

	const workers = 16
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	sessions := make(chan impl.WsFedSession, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			session, err := b.Receipt(fedReceipt("r1", fedReply, fedCtx, fedIssuer))
			errs <- err
			sessions <- session
		}()
	}
	wg.Wait()
	close(errs)
	close(sessions)
	successes := 0
	for err := range errs {
		if err == nil {
			successes++
			continue
		}
		if !errors.Is(err, impl.ErrReceiptReplayed) {
			t.Fatalf("concurrent receipt error = %v, want nil or ErrReceiptReplayed", err)
		}
	}
	if successes != 1 {
		t.Fatalf("successful receipts = %d, want exactly 1", successes)
	}
	issued := 0
	for session := range sessions {
		if session.SessionID != "" {
			issued++
		}
	}
	if issued != 1 {
		t.Fatalf("issued sessions = %d, want exactly 1", issued)
	}
	if stats := b.Stats(); stats.Consumed != 1 || stats.Rejected != workers-1 || stats.Pending != 0 {
		t.Fatalf("stats after concurrent receipts = %+v, want one consumed and %d rejections", stats, workers-1)
	}
}

func TestSnapshotRestorePreservesBindings(t *testing.T) {
	b := newFedBinding(3, 0)
	mustFedRequest(t, b, "r1", fedReply, fedCtx, fedIssuer)
	mustFedRequest(t, b, "r2", fedReply, fedCtx, fedIssuer)
	if _, err := b.Receipt(fedReceipt("r1", fedReply, fedCtx, fedIssuer)); err != nil {
		t.Fatalf("Receipt(r1) failed: %v", err)
	}
	if err := b.RegisterIssuerAlias("idp-a", fedIssuer); err != nil {
		t.Fatalf("RegisterIssuerAlias failed: %v", err)
	}
	before := b.Stats()
	data, err := b.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newFedBinding(3, 0)
	restored.SetNow(fedNow.Add(time.Hour))
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != b.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), b.Config())
	}
	if restored.Stats() != before {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), before)
	}
	stored, ok := restored.Lookup("r2")
	if !ok || stored.RequestID != "r2" || !stored.RegisteredAt.Equal(fedNow) {
		t.Fatalf("restored Lookup(r2) = %+v/%v, want the pending request", stored, ok)
	}
	if _, err := restored.Receipt(fedReceipt("r1", fedReply, fedCtx, fedIssuer)); !errors.Is(err, impl.ErrReceiptReplayed) {
		t.Fatalf("restored replay error = %v, want ErrReceiptReplayed", err)
	}
	if _, err := restored.Receipt(fedReceipt("r2", fedReply, fedCtx, fedIssuer)); err != nil {
		t.Fatalf("restored pending request receipt failed: %v", err)
	}
	if err := restored.RegisterIssuerAlias("idp-a", "issuer-b"); !errors.Is(err, impl.ErrAliasConflict) {
		t.Fatalf("restored alias conflict error = %v, want ErrAliasConflict", err)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	b := newFedBinding(3, 0)
	mustFedRequest(t, b, "r1", fedReply, fedCtx, fedIssuer)
	before := b.Stats()
	for _, data := range [][]byte{[]byte("not-a-snapshot"), nil} {
		if err := b.Restore(data); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(%q) error = %v, want ErrBadSnapshot", data, err)
		}
	}
	if b.Stats() != before {
		t.Fatalf("stats after bad restore = %+v, want %+v", b.Stats(), before)
	}
	if _, ok := b.Lookup("r1"); !ok {
		t.Fatal("bad restore dropped the pending request")
	}
	if _, err := b.Receipt(fedReceipt("r1", fedReply, fedCtx, fedIssuer)); err != nil {
		t.Fatalf("receipt after bad restore failed: %v", err)
	}
}

func TestConfigAndClock(t *testing.T) {
	b := impl.NewWsFedReplyBinding(impl.WsFedConfig{MaxPending: 2, ReceiptWindow: time.Hour})
	cfg := b.Config()
	if cfg.MaxPending != 2 || cfg.ReceiptWindow != time.Hour {
		t.Fatalf("Config = %+v, want MaxPending 2 and a one hour window", cfg)
	}
	first := fedNow.Add(-time.Hour)
	second := fedNow
	b.SetNow(first)
	mustFedRequest(t, b, "r1", fedReply, fedCtx, fedIssuer)
	stored, ok := b.Lookup("r1")
	if !ok || !stored.RegisteredAt.Equal(first) {
		t.Fatalf("first request registered at %v, want %v", stored.RegisteredAt, first)
	}
	b.SetNow(second)
	mustFedRequest(t, b, "r2", fedReply, fedCtx, fedIssuer)
	session, err := b.Receipt(fedReceipt("r2", fedReply, fedCtx, fedIssuer))
	if err != nil {
		t.Fatalf("Receipt(r2) failed: %v", err)
	}
	if !session.IssuedAt.Equal(second) {
		t.Fatalf("session issued at = %v, want %v", session.IssuedAt, second)
	}
	if stats := b.Stats(); stats.Pending != 1 || stats.Consumed != 1 {
		t.Fatalf("stats = %+v, want one pending and one consumed", stats)
	}
}
