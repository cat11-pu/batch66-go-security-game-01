package task

import (
	"bytes"
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch66-go-safety-auth-01"
)

var apNow = time.Date(2026, 10, 3, 9, 0, 0, 0, time.UTC)

func newAPRegistry(t *testing.T, max int) *impl.ApSubkeyConfirmation {
	t.Helper()
	a := impl.NewApSubkeyConfirmation(impl.ApConfig{
		ReplayWindow: 2 * time.Minute,
		MaxExchanges: max,
	})
	a.SetNow(apNow)
	if err := a.RegisterService("service-1", []byte("service-session-key")); err != nil {
		t.Fatalf("RegisterService failed: %v", err)
	}
	return a
}

func apAuthenticator(ts time.Time, subkey string) impl.Authenticator {
	return impl.Authenticator{
		ClientID:  "client-1",
		ServiceID: "service-1",
		Timestamp: ts,
		Nonce:     []byte("nonce-1"),
		Subkey:    []byte(subkey),
	}
}

func mustBeginAP(t *testing.T, a *impl.ApSubkeyConfirmation, auth impl.Authenticator) impl.ApExchange {
	t.Helper()
	ex, err := a.BeginExchange(auth)
	if err != nil {
		t.Fatalf("BeginExchange failed: %v", err)
	}
	return ex
}

func mustReadyAP(t *testing.T, a *impl.ApSubkeyConfirmation, auth impl.Authenticator) impl.ApExchange {
	t.Helper()
	ex := mustBeginAP(t, a, auth)
	rep, err := a.IssueConfirmation(ex.ExchangeID)
	if err != nil {
		t.Fatalf("IssueConfirmation failed: %v", err)
	}
	if err := a.AcceptConfirmation(ex.ExchangeID, rep); err != nil {
		t.Fatalf("AcceptConfirmation failed: %v", err)
	}
	ready, ok := a.Exchange(ex.ExchangeID)
	if !ok || ready.State != impl.ApChannelReady {
		t.Fatalf("exchange after confirmation = %+v/%v, want ready", ready, ok)
	}
	return ready
}

func TestRegisterServiceValidatesInputs(t *testing.T) {
	a := impl.NewApSubkeyConfirmation(impl.ApConfig{ReplayWindow: time.Minute, MaxExchanges: 4})
	a.SetNow(apNow)
	if err := a.RegisterService(" ", []byte("key")); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank service error = %v, want ErrInvalidRequest", err)
	}
	if err := a.RegisterService("service-1", nil); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty session key error = %v, want ErrInvalidRequest", err)
	}
	if err := a.RegisterService("service-1", []byte("key")); err != nil {
		t.Fatalf("first RegisterService failed: %v", err)
	}
	if err := a.RegisterService("service-1", []byte("other-key")); !errors.Is(err, impl.ErrServiceExists) {
		t.Fatalf("duplicate service error = %v, want ErrServiceExists", err)
	}
	if _, err := a.BeginExchange(impl.Authenticator{
		ClientID:  "client-1",
		ServiceID: "service-ghost",
		Timestamp: apNow,
		Subkey:    []byte("subkey"),
	}); !errors.Is(err, impl.ErrServiceNotFound) {
		t.Fatalf("unknown service error = %v, want ErrServiceNotFound", err)
	}
}

func TestBeginExchangeRegistersSubkeyOnce(t *testing.T) {
	a := newAPRegistry(t, 4)
	auth := apAuthenticator(apNow, "subkey-one")
	ex := mustBeginAP(t, a, auth)
	if ex.ExchangeID == "" {
		t.Fatal("BeginExchange returned an empty exchange id")
	}
	if ex.State != impl.ApSubkeyRegistered || ex.Confirmed {
		t.Fatalf("exchange = %+v, want registered and unconfirmed", ex)
	}
	if ex.ClientID != "client-1" || ex.ServiceID != "service-1" {
		t.Fatalf("exchange identities = %q/%q", ex.ClientID, ex.ServiceID)
	}
	if !ex.CreatedAt.Equal(apNow) {
		t.Fatalf("created at = %v, want %v", ex.CreatedAt, apNow)
	}
	if _, err := a.BeginExchange(auth); !errors.Is(err, impl.ErrReplay) {
		t.Fatalf("replayed authenticator error = %v, want ErrReplay", err)
	}
	stats := a.Stats()
	if stats.Exchanges != 1 || stats.Replays != 1 || stats.Services != 1 {
		t.Fatalf("stats = %+v, want one exchange, one replay and one service", stats)
	}
}

func TestBeginExchangeRejectsStaleTimestamps(t *testing.T) {
	a := newAPRegistry(t, 4)
	if _, err := a.BeginExchange(apAuthenticator(apNow.Add(-10*time.Minute), "old")); !errors.Is(err, impl.ErrStaleAuthenticator) {
		t.Fatalf("old authenticator error = %v, want ErrStaleAuthenticator", err)
	}
	if _, err := a.BeginExchange(apAuthenticator(apNow.Add(10*time.Minute), "future")); !errors.Is(err, impl.ErrStaleAuthenticator) {
		t.Fatalf("future authenticator error = %v, want ErrStaleAuthenticator", err)
	}
	mustBeginAP(t, a, apAuthenticator(apNow, "current"))
	if stats := a.Stats(); stats.Exchanges != 1 || stats.Replays != 0 {
		t.Fatalf("stats after stale attempts = %+v, want one exchange", stats)
	}
}

func TestConfirmationFlowMakesChannelReady(t *testing.T) {
	a := newAPRegistry(t, 4)
	ex := mustBeginAP(t, a, apAuthenticator(apNow, "subkey-one"))
	rep, err := a.IssueConfirmation(ex.ExchangeID)
	if err != nil {
		t.Fatalf("IssueConfirmation failed: %v", err)
	}
	if rep.ExchangeID != ex.ExchangeID || len(rep.Confirmation) == 0 {
		t.Fatalf("confirmation = %+v, want bound proof", rep)
	}
	if err := a.AcceptConfirmation(ex.ExchangeID, rep); err != nil {
		t.Fatalf("AcceptConfirmation failed: %v", err)
	}
	ready, ok := a.Exchange(ex.ExchangeID)
	if !ok || ready.State != impl.ApChannelReady || !ready.Confirmed {
		t.Fatalf("exchange = %+v/%v, want confirmed ready channel", ready, ok)
	}
	sealed, err := a.SealApplicationData(ex.ExchangeID, []byte("application payload"))
	if err != nil {
		t.Fatalf("SealApplicationData failed: %v", err)
	}
	if len(sealed) == 0 {
		t.Fatal("SealApplicationData returned empty output")
	}
	opened, err := a.OpenApplicationData(ex.ExchangeID, sealed)
	if err != nil {
		t.Fatalf("OpenApplicationData failed: %v", err)
	}
	if !bytes.Equal(opened, []byte("application payload")) {
		t.Fatalf("opened payload = %q", opened)
	}
}

func TestTamperedConfirmationDisconnects(t *testing.T) {
	a := newAPRegistry(t, 4)
	ex := mustBeginAP(t, a, apAuthenticator(apNow, "subkey-one"))
	rep, err := a.IssueConfirmation(ex.ExchangeID)
	if err != nil {
		t.Fatalf("IssueConfirmation failed: %v", err)
	}
	rep.Confirmation[len(rep.Confirmation)-1] ^= 0xff
	if err := a.AcceptConfirmation(ex.ExchangeID, rep); !errors.Is(err, impl.ErrConfirmationMismatch) {
		t.Fatalf("tampered confirmation error = %v, want ErrConfirmationMismatch", err)
	}
	after, ok := a.Exchange(ex.ExchangeID)
	if !ok || after.State != impl.ApDisconnected {
		t.Fatalf("exchange after mismatch = %+v/%v, want disconnected", after, ok)
	}
	second := mustBeginAP(t, a, apAuthenticator(apNow.Add(time.Second), "subkey-two"))
	if err := a.AcceptConfirmation(second.ExchangeID, impl.ApRep{ExchangeID: second.ExchangeID}); !errors.Is(err, impl.ErrConfirmationMissing) {
		t.Fatalf("missing confirmation error = %v, want ErrConfirmationMissing", err)
	}
	if got, _ := a.Exchange(second.ExchangeID); got.State != impl.ApDisconnected {
		t.Fatalf("exchange after missing proof = %+v, want disconnected", got)
	}
}

func TestApplicationDataRequiresReadyChannel(t *testing.T) {
	a := newAPRegistry(t, 4)
	ex := mustBeginAP(t, a, apAuthenticator(apNow, "subkey-one"))
	if _, err := a.SealApplicationData(ex.ExchangeID, []byte("early")); !errors.Is(err, impl.ErrNotReady) {
		t.Fatalf("seal before confirmation error = %v, want ErrNotReady", err)
	}
	if _, err := a.OpenApplicationData(ex.ExchangeID, []byte("sealed")); !errors.Is(err, impl.ErrNotReady) {
		t.Fatalf("open before confirmation error = %v, want ErrNotReady", err)
	}
	if _, err := a.IssueConfirmation(ex.ExchangeID); err != nil {
		t.Fatalf("IssueConfirmation failed: %v", err)
	}
	if _, err := a.SealApplicationData(ex.ExchangeID, []byte("issued-only")); !errors.Is(err, impl.ErrNotReady) {
		t.Fatalf("seal after issue but before accept error = %v, want ErrNotReady", err)
	}
}

func TestConfirmationIsBoundToExchange(t *testing.T) {
	a := newAPRegistry(t, 4)
	first := mustBeginAP(t, a, apAuthenticator(apNow, "subkey-one"))
	second := mustBeginAP(t, a, apAuthenticator(apNow.Add(time.Second), "subkey-two"))
	rep, err := a.IssueConfirmation(first.ExchangeID)
	if err != nil {
		t.Fatalf("IssueConfirmation failed: %v", err)
	}
	if err := a.AcceptConfirmation(second.ExchangeID, rep); !errors.Is(err, impl.ErrConfirmationMismatch) {
		t.Fatalf("cross-exchange confirmation error = %v, want ErrConfirmationMismatch", err)
	}
	if got, _ := a.Exchange(second.ExchangeID); got.State != impl.ApDisconnected {
		t.Fatalf("second exchange = %+v, want disconnected", got)
	}
	if got, _ := a.Exchange(first.ExchangeID); got.State == impl.ApChannelReady {
		t.Fatalf("first exchange became ready through another exchange: %+v", got)
	}
	if err := a.AcceptConfirmation(first.ExchangeID, rep); err != nil {
		t.Fatalf("original confirmation failed: %v", err)
	}
}

func TestDisconnectIsTerminalAndIdempotent(t *testing.T) {
	a := newAPRegistry(t, 4)
	ex := mustReadyAP(t, a, apAuthenticator(apNow, "subkey-one"))
	if err := a.Disconnect(ex.ExchangeID); err != nil {
		t.Fatalf("Disconnect failed: %v", err)
	}
	if err := a.Disconnect(ex.ExchangeID); err != nil {
		t.Fatalf("repeated Disconnect failed: %v", err)
	}
	if _, err := a.IssueConfirmation(ex.ExchangeID); !errors.Is(err, impl.ErrStateViolation) {
		t.Fatalf("issue after disconnect error = %v, want ErrStateViolation", err)
	}
	if _, err := a.SealApplicationData(ex.ExchangeID, []byte("late")); !errors.Is(err, impl.ErrNotReady) {
		t.Fatalf("seal after disconnect error = %v, want ErrNotReady", err)
	}
	if got, _ := a.Exchange(ex.ExchangeID); got.State != impl.ApDisconnected {
		t.Fatalf("exchange = %+v, want disconnected", got)
	}
}

func TestApplicationSequenceRejectsReplayAndTampering(t *testing.T) {
	a := newAPRegistry(t, 4)
	ex := mustReadyAP(t, a, apAuthenticator(apNow, "subkey-one"))
	first, err := a.SealApplicationData(ex.ExchangeID, []byte("first"))
	if err != nil {
		t.Fatalf("seal first failed: %v", err)
	}
	second, err := a.SealApplicationData(ex.ExchangeID, []byte("second"))
	if err != nil {
		t.Fatalf("seal second failed: %v", err)
	}
	if got, err := a.OpenApplicationData(ex.ExchangeID, first); err != nil || string(got) != "first" {
		t.Fatalf("open first = %q/%v", got, err)
	}
	if got, err := a.OpenApplicationData(ex.ExchangeID, second); err != nil || string(got) != "second" {
		t.Fatalf("open second = %q/%v", got, err)
	}
	if _, err := a.OpenApplicationData(ex.ExchangeID, first); !errors.Is(err, impl.ErrSequenceReplay) {
		t.Fatalf("replayed message error = %v, want ErrSequenceReplay", err)
	}
	third, err := a.SealApplicationData(ex.ExchangeID, []byte("third"))
	if err != nil {
		t.Fatalf("seal third failed: %v", err)
	}
	original := append([]byte(nil), third...)
	third[8] ^= 0xff
	if _, err := a.OpenApplicationData(ex.ExchangeID, third); !errors.Is(err, impl.ErrIntegrity) {
		t.Fatalf("tampered message error = %v, want ErrIntegrity", err)
	}
	if got, err := a.OpenApplicationData(ex.ExchangeID, original); err != nil || string(got) != "third" {
		t.Fatalf("open after failed tamper = %q/%v, want the original payload", got, err)
	}
	fourth, _ := a.SealApplicationData(ex.ExchangeID, []byte("fourth"))
	fifth, _ := a.SealApplicationData(ex.ExchangeID, []byte("fifth"))
	if got, err := a.OpenApplicationData(ex.ExchangeID, fifth); err != nil || string(got) != "fifth" {
		t.Fatalf("open fifth = %q/%v", got, err)
	}
	if _, err := a.OpenApplicationData(ex.ExchangeID, fourth); !errors.Is(err, impl.ErrSequenceReplay) {
		t.Fatalf("out of order message error = %v, want ErrSequenceReplay", err)
	}
}

func TestExchangeBudgetReleasesOnDisconnect(t *testing.T) {
	a := newAPRegistry(t, 1)
	first := mustBeginAP(t, a, apAuthenticator(apNow, "subkey-one"))
	if _, err := a.BeginExchange(apAuthenticator(apNow.Add(time.Second), "subkey-two")); !errors.Is(err, impl.ErrExchangeBudget) {
		t.Fatalf("over budget error = %v, want ErrExchangeBudget", err)
	}
	if err := a.Disconnect(first.ExchangeID); err != nil {
		t.Fatalf("Disconnect failed: %v", err)
	}
	second := mustBeginAP(t, a, apAuthenticator(apNow.Add(time.Second), "subkey-two"))
	if second.State != impl.ApSubkeyRegistered {
		t.Fatalf("second exchange = %+v, want registered", second)
	}
	stats := a.Stats()
	if stats.Exchanges != 2 || stats.Disconnected != 1 || stats.Ready != 0 {
		t.Fatalf("stats = %+v, want two exchanges and one disconnected", stats)
	}
}

func TestConcurrentBeginExchangeConsumesOnce(t *testing.T) {
	a := newAPRegistry(t, 8)
	auth := apAuthenticator(apNow, "subkey-one")

	const workers = 16
	var wg sync.WaitGroup
	results := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := a.BeginExchange(auth)
			results <- err
		}()
	}
	wg.Wait()
	close(results)
	success := 0
	replays := 0
	for err := range results {
		switch {
		case err == nil:
			success++
		case errors.Is(err, impl.ErrReplay):
			replays++
		default:
			t.Fatalf("unexpected concurrent error = %v", err)
		}
	}
	if success != 1 || replays != workers-1 {
		t.Fatalf("success/replays = %d/%d, want 1/%d", success, replays, workers-1)
	}
	stats := a.Stats()
	if stats.Exchanges != 1 || stats.Replays != workers-1 {
		t.Fatalf("stats = %+v, want one exchange and %d replays", stats, workers-1)
	}
}

func TestSnapshotRestorePreservesReplayAndSequence(t *testing.T) {
	a := newAPRegistry(t, 4)
	auth := apAuthenticator(apNow, "subkey-one")
	ex := mustReadyAP(t, a, auth)
	first, err := a.SealApplicationData(ex.ExchangeID, []byte("first"))
	if err != nil {
		t.Fatalf("seal first failed: %v", err)
	}
	if _, err := a.SealApplicationData(ex.ExchangeID, []byte("second")); err != nil {
		t.Fatalf("seal second failed: %v", err)
	}
	if _, err := a.OpenApplicationData(ex.ExchangeID, first); err != nil {
		t.Fatalf("open first failed: %v", err)
	}
	before := a.Stats()
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewApSubkeyConfirmation(impl.ApConfig{ReplayWindow: time.Hour, MaxExchanges: 9})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != a.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), a.Config())
	}
	if after := restored.Stats(); after != before {
		t.Fatalf("restored stats = %+v, want %+v", after, before)
	}
	if _, err := restored.BeginExchange(auth); !errors.Is(err, impl.ErrReplay) {
		t.Fatalf("replay after restore error = %v, want ErrReplay", err)
	}
	ready, ok := restored.Exchange(ex.ExchangeID)
	if !ok || ready.State != impl.ApChannelReady {
		t.Fatalf("restored exchange = %+v/%v, want ready", ready, ok)
	}
	next, err := restored.SealApplicationData(ex.ExchangeID, []byte("third"))
	if err != nil {
		t.Fatalf("seal after restore failed: %v", err)
	}
	if got, err := restored.OpenApplicationData(ex.ExchangeID, next); err != nil || string(got) != "third" {
		t.Fatalf("open after restore = %q/%v", got, err)
	}
	if err := restored.RegisterService("service-1", []byte("again")); !errors.Is(err, impl.ErrServiceExists) {
		t.Fatalf("service after restore error = %v, want ErrServiceExists", err)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	a := newAPRegistry(t, 4)
	ex := mustReadyAP(t, a, apAuthenticator(apNow, "subkey-one"))
	if err := a.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil snapshot error = %v, want ErrBadSnapshot", err)
	}
	if err := a.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("garbage snapshot error = %v, want ErrBadSnapshot", err)
	}
	after, ok := a.Exchange(ex.ExchangeID)
	if !ok || after.State != impl.ApChannelReady {
		t.Fatalf("exchange after failed restore = %+v/%v, want ready", after, ok)
	}
	if _, err := a.SealApplicationData(ex.ExchangeID, []byte("still-works")); err != nil {
		t.Fatalf("seal after failed restore failed: %v", err)
	}
}

func TestStatsConfigAndClock(t *testing.T) {
	a := newAPRegistry(t, 4)
	if got := a.Config().ReplayWindow; got != 2*time.Minute {
		t.Fatalf("config replay window = %v, want 2m", got)
	}
	ready := mustReadyAP(t, a, apAuthenticator(apNow, "subkey-one"))
	if _, err := a.SealApplicationData(ready.ExchangeID, []byte("payload")); err != nil {
		t.Fatalf("seal failed: %v", err)
	}
	drop := mustBeginAP(t, a, apAuthenticator(apNow.Add(time.Second), "subkey-two"))
	if err := a.Disconnect(drop.ExchangeID); err != nil {
		t.Fatalf("Disconnect failed: %v", err)
	}
	stats := a.Stats()
	if stats.Services != 1 || stats.Exchanges != 2 || stats.Ready != 1 || stats.Disconnected != 1 {
		t.Fatalf("stats = %+v, want one service, two exchanges, one ready and one disconnected", stats)
	}
	if stats.SealedMessages != 1 {
		t.Fatalf("sealed messages = %d, want 1", stats.SealedMessages)
	}
	later := apNow.Add(time.Hour)
	a.SetNow(later)
	third := mustBeginAP(t, a, apAuthenticator(later, "subkey-three"))
	if !third.CreatedAt.Equal(later) {
		t.Fatalf("created at = %v, want %v", third.CreatedAt, later)
	}
}

func TestUnknownExchangeOperations(t *testing.T) {
	a := newAPRegistry(t, 4)
	if _, err := a.IssueConfirmation("exchange-ghost"); !errors.Is(err, impl.ErrExchangeNotFound) {
		t.Fatalf("issue unknown error = %v, want ErrExchangeNotFound", err)
	}
	if err := a.AcceptConfirmation("exchange-ghost", impl.ApRep{ExchangeID: "exchange-ghost"}); !errors.Is(err, impl.ErrExchangeNotFound) {
		t.Fatalf("accept unknown error = %v, want ErrExchangeNotFound", err)
	}
	if err := a.Disconnect("exchange-ghost"); !errors.Is(err, impl.ErrExchangeNotFound) {
		t.Fatalf("disconnect unknown error = %v, want ErrExchangeNotFound", err)
	}
	if _, ok := a.Exchange("exchange-ghost"); ok {
		t.Fatal("Exchange reported an unknown exchange")
	}
	if _, err := a.SealApplicationData("exchange-ghost", []byte("x")); !errors.Is(err, impl.ErrExchangeNotFound) {
		t.Fatalf("seal unknown error = %v, want ErrExchangeNotFound", err)
	}
	if _, err := a.OpenApplicationData("exchange-ghost", []byte("x")); !errors.Is(err, impl.ErrExchangeNotFound) {
		t.Fatalf("open unknown error = %v, want ErrExchangeNotFound", err)
	}
}
