package task

import (
	"bytes"
	"encoding/binary"
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch66-go-safety-auth-03"
)

var radiusNow = time.Date(2026, 10, 5, 11, 0, 0, 0, time.UTC)

func newRadiusRegistry(t *testing.T, cfg impl.RadiusConfig) *impl.RadiusEapFragmentBinding {
	t.Helper()
	r := impl.NewRadiusEapFragmentBinding(cfg)
	r.SetNow(radiusNow)
	if err := r.RegisterClient("client-1", []byte("radius-shared-secret")); err != nil {
		t.Fatalf("RegisterClient failed: %v", err)
	}
	return r
}

func radiusPacket(body []byte) []byte {
	raw := make([]byte, 4+len(body))
	raw[0] = 2
	raw[1] = 9
	binary.BigEndian.PutUint16(raw[2:4], uint16(len(raw)))
	copy(raw[4:], body)
	return raw
}

func radiusZeroPacket(bodyLen int) []byte {
	raw := make([]byte, 4+bodyLen)
	raw[0] = 2
	raw[1] = 9
	binary.BigEndian.PutUint16(raw[2:4], uint16(len(raw)))
	return raw
}

func radiusFragments(t *testing.T, raw []byte, cuts ...int) [][]byte {
	t.Helper()
	frags := make([][]byte, 0, len(cuts)+1)
	prev := 0
	for _, cut := range cuts {
		if cut <= prev || cut >= len(raw) {
			t.Fatalf("invalid cut %d for packet length %d", cut, len(raw))
		}
		frags = append(frags, append([]byte(nil), raw[prev:cut]...))
		prev = cut
	}
	frags = append(frags, append([]byte(nil), raw[prev:]...))
	return frags
}

func radiusRequest(t *testing.T, r *impl.RadiusEapFragmentBinding, round impl.EapRound, frags [][]byte) impl.RadiusRequest {
	t.Helper()
	req := impl.RadiusRequest{
		RoundID:     round.RoundID,
		States:      [][]byte{append([]byte(nil), round.State...)},
		EAPMessages: frags,
	}
	tag, err := r.AuthenticatorFor(req)
	if err != nil {
		t.Fatalf("AuthenticatorFor failed: %v", err)
	}
	req.Authenticator = tag
	return req
}

func mustOpenRadiusRound(t *testing.T, r *impl.RadiusEapFragmentBinding, clientID string) impl.EapRound {
	t.Helper()
	round, err := r.OpenRound(clientID)
	if err != nil {
		t.Fatalf("OpenRound(%q) failed: %v", clientID, err)
	}
	return round
}

func TestRegisterClientValidatesInputs(t *testing.T) {
	r := impl.NewRadiusEapFragmentBinding(impl.RadiusConfig{MaxFragments: 4, MaxMessageBytes: 4096, MaxOpenRounds: 4})
	r.SetNow(radiusNow)
	if err := r.RegisterClient(" ", []byte("secret")); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank client error = %v, want ErrInvalidRequest", err)
	}
	if err := r.RegisterClient("client-1", nil); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty secret error = %v, want ErrInvalidRequest", err)
	}
	if err := r.RegisterClient("client-1", []byte("secret")); err != nil {
		t.Fatalf("first RegisterClient failed: %v", err)
	}
	if err := r.RegisterClient("client-1", []byte("other")); !errors.Is(err, impl.ErrClientExists) {
		t.Fatalf("duplicate client error = %v, want ErrClientExists", err)
	}
	if _, err := r.OpenRound(" "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank open error = %v, want ErrInvalidRequest", err)
	}
	if _, err := r.OpenRound("client-ghost"); !errors.Is(err, impl.ErrClientNotFound) {
		t.Fatalf("unknown client error = %v, want ErrClientNotFound", err)
	}
}

func TestOpenRoundHonorsOpenBudget(t *testing.T) {
	r := newRadiusRegistry(t, impl.RadiusConfig{MaxFragments: 4, MaxMessageBytes: 4096, MaxOpenRounds: 1})
	first := mustOpenRadiusRound(t, r, "client-1")
	if len(first.State) == 0 || first.Status != impl.RoundOpen {
		t.Fatalf("round = %+v, want open round with state", first)
	}
	if _, err := r.OpenRound("client-1"); !errors.Is(err, impl.ErrRoundBudget) {
		t.Fatalf("over budget error = %v, want ErrRoundBudget", err)
	}
	raw := radiusPacket([]byte("budget-body"))
	req := radiusRequest(t, r, first, radiusFragments(t, raw, 4))
	if _, err := r.Submit(req); err != nil {
		t.Fatalf("Submit failed: %v", err)
	}
	second := mustOpenRadiusRound(t, r, "client-1")
	if second.RoundID == first.RoundID {
		t.Fatalf("round id %q was reused", second.RoundID)
	}
	if err := r.CloseRound(second.RoundID); err != nil {
		t.Fatalf("CloseRound failed: %v", err)
	}
	mustOpenRadiusRound(t, r, "client-1")
}

func TestSubmitAssemblesFragmentsInOrder(t *testing.T) {
	r := newRadiusRegistry(t, impl.RadiusConfig{MaxFragments: 4, MaxMessageBytes: 4096, MaxOpenRounds: 4})
	round := mustOpenRadiusRound(t, r, "client-1")
	raw := radiusPacket([]byte("hello-eap"))
	frags := radiusFragments(t, raw, 4, 9)
	req := radiusRequest(t, r, round, frags)
	msg, err := r.Submit(req)
	if err != nil {
		t.Fatalf("Submit failed: %v", err)
	}
	if msg.RoundID != round.RoundID || msg.Code != 2 || msg.ID != 9 {
		t.Fatalf("message = %+v, want code 2 id 9 on round %q", msg, round.RoundID)
	}
	if !bytes.Equal(msg.Body, []byte("hello-eap")) {
		t.Fatalf("body = %q", msg.Body)
	}
	if !bytes.Equal(msg.Raw, raw) {
		t.Fatalf("raw = %v, want %v", msg.Raw, raw)
	}
	if msg.Fragments != 3 {
		t.Fatalf("fragment count = %d, want 3", msg.Fragments)
	}
	delivered, ok := r.Round(round.RoundID)
	if !ok || delivered.Status != impl.RoundDelivered || !delivered.DeliveredAt.Equal(radiusNow) {
		t.Fatalf("round after delivery = %+v/%v, want delivered", delivered, ok)
	}
	stats := r.Stats()
	if stats.DeliveredMessages != 1 || stats.DeliveredFragments != 3 || stats.DeliveredBytes != len(raw) {
		t.Fatalf("stats = %+v, want one delivered message", stats)
	}
}

func TestSubmitRejectsStateMismatch(t *testing.T) {
	r := newRadiusRegistry(t, impl.RadiusConfig{MaxFragments: 4, MaxMessageBytes: 4096, MaxOpenRounds: 4})
	first := mustOpenRadiusRound(t, r, "client-1")
	second := mustOpenRadiusRound(t, r, "client-1")
	raw := radiusPacket([]byte("state-body"))
	req := radiusRequest(t, r, first, radiusFragments(t, raw, 4))
	req.States = [][]byte{append([]byte(nil), second.State...)}
	if _, err := r.Submit(req); !errors.Is(err, impl.ErrRoundMismatch) {
		t.Fatalf("foreign state error = %v, want ErrRoundMismatch", err)
	}
	missing := radiusRequest(t, r, first, radiusFragments(t, raw, 4))
	missing.States = nil
	if _, err := r.Submit(missing); !errors.Is(err, impl.ErrRoundMismatch) {
		t.Fatalf("missing state error = %v, want ErrRoundMismatch", err)
	}
	if got, _ := r.Round(first.RoundID); got.Status != impl.RoundOpen {
		t.Fatalf("round after rejected states = %+v, want open", got)
	}
	if _, err := r.Submit(radiusRequest(t, r, first, radiusFragments(t, raw, 4))); err != nil {
		t.Fatalf("Submit with the correct state failed: %v", err)
	}
}

func TestSubmitRejectsUnknownOrClosedRound(t *testing.T) {
	r := newRadiusRegistry(t, impl.RadiusConfig{MaxFragments: 4, MaxMessageBytes: 4096, MaxOpenRounds: 4})
	raw := radiusPacket([]byte("unknown-body"))
	if _, err := r.Submit(impl.RadiusRequest{RoundID: "round-ghost", EAPMessages: [][]byte{raw}}); !errors.Is(err, impl.ErrRoundNotFound) {
		t.Fatalf("unknown round error = %v, want ErrRoundNotFound", err)
	}
	if _, err := r.AuthenticatorFor(impl.RadiusRequest{RoundID: "round-ghost"}); !errors.Is(err, impl.ErrRoundNotFound) {
		t.Fatalf("unknown authenticator error = %v, want ErrRoundNotFound", err)
	}
	if _, ok := r.Round("round-ghost"); ok {
		t.Fatal("Round reported an unknown round")
	}
	round := mustOpenRadiusRound(t, r, "client-1")
	if err := r.CloseRound(round.RoundID); err != nil {
		t.Fatalf("CloseRound failed: %v", err)
	}
	if err := r.CloseRound(round.RoundID); err != nil {
		t.Fatalf("repeated CloseRound failed: %v", err)
	}
	req := radiusRequestForClosed(t, r, round, radiusFragments(t, raw, 4))
	if _, err := r.Submit(req); !errors.Is(err, impl.ErrRoundClosed) {
		t.Fatalf("closed round error = %v, want ErrRoundClosed", err)
	}
	if _, err := r.AuthenticatorFor(impl.RadiusRequest{RoundID: round.RoundID, States: [][]byte{round.State}, EAPMessages: [][]byte{raw}}); !errors.Is(err, impl.ErrRoundClosed) {
		t.Fatalf("closed authenticator error = %v, want ErrRoundClosed", err)
	}
}

func radiusRequestForClosed(t *testing.T, r *impl.RadiusEapFragmentBinding, round impl.EapRound, frags [][]byte) impl.RadiusRequest {
	t.Helper()
	return impl.RadiusRequest{
		RoundID:       round.RoundID,
		States:        [][]byte{round.State},
		EAPMessages:   frags,
		Authenticator: bytes.Repeat([]byte{0x00}, 32),
	}
}

func TestSubmitRejectsBadEAPHeader(t *testing.T) {
	r := newRadiusRegistry(t, impl.RadiusConfig{MaxFragments: 4, MaxMessageBytes: 4096, MaxOpenRounds: 4})
	round := mustOpenRadiusRound(t, r, "client-1")
	shortFirst := impl.RadiusRequest{
		RoundID:     round.RoundID,
		States:      [][]byte{round.State},
		EAPMessages: [][]byte{{0x02, 0x09}},
	}
	tag, err := r.AuthenticatorFor(shortFirst)
	if err != nil {
		t.Fatalf("AuthenticatorFor failed: %v", err)
	}
	shortFirst.Authenticator = tag
	if _, err := r.Submit(shortFirst); !errors.Is(err, impl.ErrBadEAPHeader) {
		t.Fatalf("short first fragment error = %v, want ErrBadEAPHeader", err)
	}
	raw := radiusPacket([]byte("header-body"))
	binary.BigEndian.PutUint16(raw[2:4], 3)
	req := radiusRequest(t, r, round, radiusFragments(t, raw, 4))
	if _, err := r.Submit(req); !errors.Is(err, impl.ErrBadEAPHeader) {
		t.Fatalf("declared length below 4 error = %v, want ErrBadEAPHeader", err)
	}
	if got, _ := r.Round(round.RoundID); got.Status != impl.RoundOpen {
		t.Fatalf("round after bad headers = %+v, want open", got)
	}
}

func TestSubmitRejectsReversedFragments(t *testing.T) {
	r := newRadiusRegistry(t, impl.RadiusConfig{MaxFragments: 4, MaxMessageBytes: 4096, MaxOpenRounds: 4})
	round := mustOpenRadiusRound(t, r, "client-1")
	raw := radiusZeroPacket(12)
	frags := radiusFragments(t, raw, 4, 9)
	reversed := [][]byte{frags[2], frags[1], frags[0]}
	req := radiusRequest(t, r, round, reversed)
	if _, err := r.Submit(req); !errors.Is(err, impl.ErrBadEAPHeader) {
		t.Fatalf("reversed fragments error = %v, want ErrBadEAPHeader", err)
	}
	if got, _ := r.Round(round.RoundID); got.Status != impl.RoundOpen {
		t.Fatalf("round after reversed fragments = %+v, want open", got)
	}
}

func TestSubmitRejectsTooManyFragments(t *testing.T) {
	r := newRadiusRegistry(t, impl.RadiusConfig{MaxFragments: 2, MaxMessageBytes: 4096, MaxOpenRounds: 4})
	round := mustOpenRadiusRound(t, r, "client-1")
	raw := radiusPacket([]byte("many-fragments"))
	req := radiusRequest(t, r, round, radiusFragments(t, raw, 4, 7))
	if _, err := r.Submit(req); !errors.Is(err, impl.ErrTooManyFragments) {
		t.Fatalf("fragment limit error = %v, want ErrTooManyFragments", err)
	}
	if stats := r.Stats(); stats.DeliveredMessages != 0 || stats.Open != 1 {
		t.Fatalf("stats after fragment limit = %+v, want one open round", stats)
	}
	req = radiusRequest(t, r, round, radiusFragments(t, raw, 7))
	if _, err := r.Submit(req); err != nil {
		t.Fatalf("Submit within the fragment limit failed: %v", err)
	}
}

func TestSubmitRejectsBadAuthenticatorAndAllowsRetry(t *testing.T) {
	r := newRadiusRegistry(t, impl.RadiusConfig{MaxFragments: 4, MaxMessageBytes: 4096, MaxOpenRounds: 4})
	round := mustOpenRadiusRound(t, r, "client-1")
	raw := radiusPacket([]byte("authenticator-body"))
	req := radiusRequest(t, r, round, radiusFragments(t, raw, 4, 8))
	valid := append([]byte(nil), req.Authenticator...)
	req.Authenticator[len(req.Authenticator)-1] ^= 0xff
	if _, err := r.Submit(req); !errors.Is(err, impl.ErrBadAuthenticator) {
		t.Fatalf("tampered authenticator error = %v, want ErrBadAuthenticator", err)
	}
	if got, _ := r.Round(round.RoundID); got.Status != impl.RoundOpen {
		t.Fatalf("round after bad authenticator = %+v, want open", got)
	}
	req.Authenticator = valid
	if _, err := r.Submit(req); err != nil {
		t.Fatalf("Submit after authenticator failure failed: %v", err)
	}
}

func TestSubmitDeliversOnceAndCloses(t *testing.T) {
	r := newRadiusRegistry(t, impl.RadiusConfig{MaxFragments: 4, MaxMessageBytes: 4096, MaxOpenRounds: 4})
	round := mustOpenRadiusRound(t, r, "client-1")
	raw := radiusPacket([]byte("single-delivery"))
	req := radiusRequest(t, r, round, radiusFragments(t, raw, 4))
	if _, err := r.Submit(req); err != nil {
		t.Fatalf("first Submit failed: %v", err)
	}
	if _, err := r.Submit(req); !errors.Is(err, impl.ErrRoundComplete) {
		t.Fatalf("second Submit error = %v, want ErrRoundComplete", err)
	}
	if err := r.CloseRound(round.RoundID); err != nil {
		t.Fatalf("CloseRound failed: %v", err)
	}
	if _, err := r.Submit(req); !errors.Is(err, impl.ErrRoundClosed) {
		t.Fatalf("Submit after close error = %v, want ErrRoundClosed", err)
	}
	stats := r.Stats()
	if stats.Delivered != 0 || stats.Closed != 1 || stats.DeliveredMessages != 1 {
		t.Fatalf("stats = %+v, want one closed round and one delivered message", stats)
	}
}

func TestSnapshotRestorePreservesRounds(t *testing.T) {
	r := newRadiusRegistry(t, impl.RadiusConfig{MaxFragments: 4, MaxMessageBytes: 4096, MaxOpenRounds: 4})
	first := mustOpenRadiusRound(t, r, "client-1")
	firstRaw := radiusPacket([]byte("delivered-before-snapshot"))
	if _, err := r.Submit(radiusRequest(t, r, first, radiusFragments(t, firstRaw, 4))); err != nil {
		t.Fatalf("first Submit failed: %v", err)
	}
	second := mustOpenRadiusRound(t, r, "client-1")
	before := r.Stats()
	data, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewRadiusEapFragmentBinding(impl.RadiusConfig{MaxFragments: 9, MaxMessageBytes: 9, MaxOpenRounds: 9})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != r.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), r.Config())
	}
	if after := restored.Stats(); after != before {
		t.Fatalf("restored stats = %+v, want %+v", after, before)
	}
	openRound, ok := restored.Round(second.RoundID)
	if !ok || openRound.Status != impl.RoundOpen || !bytes.Equal(openRound.State, second.State) {
		t.Fatalf("restored open round = %+v/%v, want the original state", openRound, ok)
	}
	deliveredRound, ok := restored.Round(first.RoundID)
	if !ok || deliveredRound.Status != impl.RoundDelivered {
		t.Fatalf("restored delivered round = %+v/%v", deliveredRound, ok)
	}
	raw := radiusPacket([]byte("after-restore"))
	if _, err := restored.Submit(radiusRequest(t, restored, openRound, radiusFragments(t, raw, 4))); err != nil {
		t.Fatalf("Submit after restore failed: %v", err)
	}
	if _, err := restored.Submit(impl.RadiusRequest{RoundID: first.RoundID}); !errors.Is(err, impl.ErrRoundComplete) {
		t.Fatalf("delivered round after restore error = %v, want ErrRoundComplete", err)
	}
	if err := restored.RegisterClient("client-1", []byte("again")); !errors.Is(err, impl.ErrClientExists) {
		t.Fatalf("client after restore error = %v, want ErrClientExists", err)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	r := newRadiusRegistry(t, impl.RadiusConfig{MaxFragments: 4, MaxMessageBytes: 4096, MaxOpenRounds: 4})
	round := mustOpenRadiusRound(t, r, "client-1")
	if err := r.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil snapshot error = %v, want ErrBadSnapshot", err)
	}
	if err := r.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("garbage snapshot error = %v, want ErrBadSnapshot", err)
	}
	after, ok := r.Round(round.RoundID)
	if !ok || after.Status != impl.RoundOpen || !bytes.Equal(after.State, round.State) {
		t.Fatalf("round after failed restore = %+v/%v, want open with the original state", after, ok)
	}
	raw := radiusPacket([]byte("still-usable"))
	if _, err := r.Submit(radiusRequest(t, r, after, radiusFragments(t, raw, 4))); err != nil {
		t.Fatalf("Submit after failed restore failed: %v", err)
	}
}

func TestStatsConfigAndClock(t *testing.T) {
	r := newRadiusRegistry(t, impl.RadiusConfig{MaxFragments: 4, MaxMessageBytes: 4096, MaxOpenRounds: 2})
	if err := r.RegisterClient("client-2", []byte("second-secret")); err != nil {
		t.Fatalf("second RegisterClient failed: %v", err)
	}
	if got := r.Config().MaxOpenRounds; got != 2 {
		t.Fatalf("config open rounds = %d, want 2", got)
	}
	first := mustOpenRadiusRound(t, r, "client-1")
	raw := radiusPacket([]byte("stats-body"))
	if _, err := r.Submit(radiusRequest(t, r, first, radiusFragments(t, raw, 4))); err != nil {
		t.Fatalf("Submit failed: %v", err)
	}
	mustOpenRadiusRound(t, r, "client-2")
	stats := r.Stats()
	if stats.Clients != 2 || stats.Rounds != 2 || stats.Open != 1 || stats.Delivered != 1 {
		t.Fatalf("stats = %+v, want two clients, one open and one delivered round", stats)
	}
	if stats.DeliveredMessages != 1 || stats.DeliveredBytes != len(raw) {
		t.Fatalf("delivery counters = %+v, want one message of %d bytes", stats, len(raw))
	}
	if err := r.CloseRound(first.RoundID); err != nil {
		t.Fatalf("CloseRound failed: %v", err)
	}
	stats = r.Stats()
	if stats.Delivered != 0 || stats.Closed != 1 || stats.DeliveredMessages != 1 {
		t.Fatalf("stats after close = %+v, want a closed round with the delivery counter kept", stats)
	}
	later := radiusNow.Add(30 * time.Minute)
	r.SetNow(later)
	third := mustOpenRadiusRound(t, r, "client-2")
	if !third.CreatedAt.Equal(later) {
		t.Fatalf("created at = %v, want %v", third.CreatedAt, later)
	}
}

func TestConcurrentSubmitDeliversOnce(t *testing.T) {
	r := newRadiusRegistry(t, impl.RadiusConfig{MaxFragments: 4, MaxMessageBytes: 4096, MaxOpenRounds: 4})
	round := mustOpenRadiusRound(t, r, "client-1")
	raw := radiusPacket([]byte("concurrent-body"))
	req := radiusRequest(t, r, round, radiusFragments(t, raw, 4))

	const workers = 16
	var wg sync.WaitGroup
	results := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := r.Submit(req)
			results <- err
		}()
	}
	wg.Wait()
	close(results)
	success := 0
	completed := 0
	for err := range results {
		switch {
		case err == nil:
			success++
		case errors.Is(err, impl.ErrRoundComplete):
			completed++
		default:
			t.Fatalf("unexpected concurrent error = %v", err)
		}
	}
	if success != 1 || completed != workers-1 {
		t.Fatalf("success/completed = %d/%d, want 1/%d", success, completed, workers-1)
	}
	if stats := r.Stats(); stats.DeliveredMessages != 1 {
		t.Fatalf("delivered messages = %d, want 1", stats.DeliveredMessages)
	}
}

func TestSubmitRejectsFragmentGap(t *testing.T) {
	r := newRadiusRegistry(t, impl.RadiusConfig{MaxFragments: 4, MaxMessageBytes: 4096, MaxOpenRounds: 4})
	round := mustOpenRadiusRound(t, r, "client-1")
	raw := radiusPacket([]byte("gap-body"))
	frags := radiusFragments(t, raw, 4, 9)
	missing := [][]byte{frags[0], frags[2]}
	req := radiusRequest(t, r, round, missing)
	if _, err := r.Submit(req); !errors.Is(err, impl.ErrFragmentGap) {
		t.Fatalf("missing middle fragment error = %v, want ErrFragmentGap", err)
	}
	extra := append(radiusFragments(t, raw, 4), []byte{0xff})
	req = radiusRequest(t, r, round, extra)
	if _, err := r.Submit(req); !errors.Is(err, impl.ErrFragmentGap) {
		t.Fatalf("extra bytes error = %v, want ErrFragmentGap", err)
	}
	if got, _ := r.Round(round.RoundID); got.Status != impl.RoundOpen {
		t.Fatalf("round after gaps = %+v, want open", got)
	}
	if _, err := r.Submit(radiusRequest(t, r, round, radiusFragments(t, raw, 4, 9))); err != nil {
		t.Fatalf("Submit with all fragments failed: %v", err)
	}
}
