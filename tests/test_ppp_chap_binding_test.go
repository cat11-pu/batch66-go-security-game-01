package task

import (
	"bytes"
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch66-go-safety-auth-20"
)

var chapNow = time.Date(2026, 9, 14, 12, 0, 0, 0, time.UTC)

var chapSecret = []byte("shared-secret")

func newChap(minRandom, maxChallenges int) *impl.PppChapBinding {
	b := impl.NewPppChapBinding(impl.ChapConfig{MinRandomBytes: minRandom, MaxChallengesPerLink: maxChallenges})
	b.SetNow(chapNow)
	return b
}

func openChapLink(t *testing.T, b *impl.PppChapBinding, linkID, local, peer string) {
	t.Helper()
	if err := b.OpenLink(linkID, local, peer, chapSecret); err != nil {
		t.Fatalf("OpenLink(%q) failed: %v", linkID, err)
	}
}

func chapResponse(t *testing.T, b *impl.PppChapBinding, id uint8, random []byte, from, to string) []byte {
	t.Helper()
	response, err := b.ComputeResponse(id, random, from, to, chapSecret)
	if err != nil {
		t.Fatalf("ComputeResponse failed: %v", err)
	}
	return response
}

func TestOpenLinkValidatesAndRejectsDuplicate(t *testing.T) {
	b := newChap(16, 0)
	bad := [][4]string{
		{"", "alice", "bob", ""},
		{"link-a", "", "bob", ""},
		{"link-a", "alice", "", ""},
		{"link-a", "alice", "bob", ""},
		{"link-a", "alice", "alice", ""},
	}
	for _, candidate := range bad {
		secret := chapSecret
		if candidate[3] == "" && candidate[0] == "link-a" && candidate[1] != "" && candidate[2] != "" && candidate[1] != candidate[2] {
			secret = nil
		}
		if err := b.OpenLink(candidate[0], candidate[1], candidate[2], secret); !errors.Is(err, impl.ErrInvalidRequest) {
			t.Fatalf("OpenLink(%+v) = %v, want ErrInvalidRequest", candidate, err)
		}
	}
	openChapLink(t, b, "link-a", "alice", "bob")
	info, ok := b.LookupLink("link-a")
	if !ok || !info.Open || info.LocalName != "alice" || info.PeerName != "bob" || info.Failed || info.Ready {
		t.Fatalf("LookupLink = %+v/%v, want an open link alice/bob", info, ok)
	}
	if err := b.OpenLink("link-a", "alice", "bob", chapSecret); !errors.Is(err, impl.ErrLinkExists) {
		t.Fatalf("duplicate link error = %v, want ErrLinkExists", err)
	}
	if stats := b.Stats(); stats.Links != 1 || stats.Open != 1 {
		t.Fatalf("stats = %+v, want one open link", stats)
	}
}

func TestCloseLinkReportsUnknownAndBlocksOperations(t *testing.T) {
	b := newChap(16, 0)
	if err := b.CloseLink("link-missing"); !errors.Is(err, impl.ErrLinkNotFound) {
		t.Fatalf("unknown close error = %v, want ErrLinkNotFound", err)
	}
	openChapLink(t, b, "link-a", "alice", "bob")
	if err := b.CloseLink("link-a"); err != nil {
		t.Fatalf("CloseLink failed: %v", err)
	}
	info, ok := b.LookupLink("link-a")
	if !ok || info.Open {
		t.Fatalf("LookupLink after close = %+v/%v, want a closed link", info, ok)
	}
	if _, err := b.InitiateChallenge("link-a", "alice"); !errors.Is(err, impl.ErrLinkClosed) {
		t.Fatalf("initiate on closed link error = %v, want ErrLinkClosed", err)
	}
	if err := b.CloseLink("link-a"); !errors.Is(err, impl.ErrLinkClosed) {
		t.Fatalf("second close error = %v, want ErrLinkClosed", err)
	}
	if stats := b.Stats(); stats.Open != 0 {
		t.Fatalf("stats = %+v, want no open links", stats)
	}
}

func TestInitiateChallengeUniqueIDsAndRandoms(t *testing.T) {
	b := newChap(16, 0)
	openChapLink(t, b, "link-a", "alice", "bob")
	openChapLink(t, b, "link-b", "carol", "dave")
	first, err := b.InitiateChallenge("link-a", "alice")
	if err != nil {
		t.Fatalf("first challenge failed: %v", err)
	}
	if first.From != "alice" || first.To != "bob" || first.Consumed {
		t.Fatalf("first challenge = %+v, want alice to bob", first)
	}
	if len(first.Random) < 16 || !first.CreatedAt.Equal(chapNow) {
		t.Fatalf("first challenge = %+v, want a long random at %v", first, chapNow)
	}
	second, err := b.InitiateChallenge("link-a", "alice")
	if err != nil {
		t.Fatalf("second challenge failed: %v", err)
	}
	if second.ID == first.ID {
		t.Fatalf("two challenges on one link share identifier %d", first.ID)
	}
	if bytes.Equal(first.Random, second.Random) {
		t.Fatal("two challenges on one link share the same random")
	}
	if _, err := b.InitiateChallenge("link-b", "carol"); err != nil {
		t.Fatalf("challenge on second link failed: %v", err)
	}
	if _, ok := b.LookupChallenge("link-a", first.ID); !ok {
		t.Fatal("LookupChallenge missed the first challenge")
	}
	if _, ok := b.LookupChallenge("link-a", 250); ok {
		t.Fatal("LookupChallenge reported an unissued identifier")
	}
	if stats := b.Stats(); stats.Challenges != 3 {
		t.Fatalf("stats = %+v, want three challenges", stats)
	}
}

func TestInitiateChallengeRespectsBudget(t *testing.T) {
	b := newChap(16, 2)
	openChapLink(t, b, "link-a", "alice", "bob")
	if _, err := b.InitiateChallenge("link-a", "alice"); err != nil {
		t.Fatalf("first challenge failed: %v", err)
	}
	if _, err := b.InitiateChallenge("link-a", "alice"); err != nil {
		t.Fatalf("second challenge failed: %v", err)
	}
	if _, err := b.InitiateChallenge("link-a", "alice"); !errors.Is(err, impl.ErrChallengeBudget) {
		t.Fatalf("third challenge error = %v, want ErrChallengeBudget", err)
	}
	if stats := b.Stats(); stats.Challenges != 2 {
		t.Fatalf("stats = %+v, want two challenges", stats)
	}
}

func TestAcceptChallengeValidatesNamesAndDuplicates(t *testing.T) {
	b := newChap(16, 0)
	if err := b.AcceptChallenge("link-missing", impl.Challenge{ID: 1}); !errors.Is(err, impl.ErrLinkNotFound) {
		t.Fatalf("accept on unknown link error = %v, want ErrLinkNotFound", err)
	}
	openChapLink(t, b, "link-a", "alice", "bob")
	remote := impl.Challenge{ID: 7, Random: make([]byte, 16), From: "bob", To: "alice"}
	if err := b.AcceptChallenge("link-a", remote); err != nil {
		t.Fatalf("AcceptChallenge failed: %v", err)
	}
	stored, ok := b.LookupChallenge("link-a", 7)
	if !ok || stored.From != "bob" || stored.To != "alice" || stored.Consumed {
		t.Fatalf("LookupChallenge = %+v/%v, want the accepted challenge", stored, ok)
	}
	if err := b.AcceptChallenge("link-a", remote); !errors.Is(err, impl.ErrChallengeDuplicate) {
		t.Fatalf("duplicate challenge error = %v, want ErrChallengeDuplicate", err)
	}
	if err := b.AcceptChallenge("link-a", impl.Challenge{ID: 8, Random: make([]byte, 16), From: "eve", To: "alice"}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("unknown peer challenge error = %v, want ErrInvalidRequest", err)
	}
	if err := b.AcceptChallenge("link-a", impl.Challenge{ID: 9, Random: make([]byte, 16), From: "bob", To: "bob"}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("self challenge error = %v, want ErrInvalidRequest", err)
	}
	if stats := b.Stats(); stats.Challenges != 1 {
		t.Fatalf("stats = %+v, want one accepted challenge", stats)
	}
}

func TestRespondAcceptsValidResponseAndAuthenticatesPeer(t *testing.T) {
	b := newChap(16, 0)
	openChapLink(t, b, "link-a", "alice", "bob")
	challenge, err := b.InitiateChallenge("link-a", "alice")
	if err != nil {
		t.Fatalf("InitiateChallenge failed: %v", err)
	}
	response := chapResponse(t, b, challenge.ID, challenge.Random, "alice", "bob")
	if err := b.Respond("link-a", challenge.ID, "bob", response); err != nil {
		t.Fatalf("Respond failed: %v", err)
	}
	if !b.PeerAuthenticated("link-a", "bob") {
		t.Fatal("bob is not authenticated after responding")
	}
	if b.PeerAuthenticated("link-a", "alice") {
		t.Fatal("alice is authenticated without her own challenge")
	}
	if b.NetworkReady("link-a") {
		t.Fatal("network layer opened after a single direction")
	}
	reverse, err := b.InitiateChallenge("link-a", "bob")
	if err != nil {
		t.Fatalf("reverse InitiateChallenge failed: %v", err)
	}
	reverseResponse := chapResponse(t, b, reverse.ID, reverse.Random, "bob", "alice")
	if err := b.Respond("link-a", reverse.ID, "alice", reverseResponse); err != nil {
		t.Fatalf("reverse Respond failed: %v", err)
	}
	if !b.NetworkReady("link-a") {
		t.Fatal("network layer is not ready after both directions")
	}
	if !b.PeerAuthenticated("link-a", "alice") {
		t.Fatal("alice is not authenticated after responding")
	}
	if stats := b.Stats(); stats.Consumed != 2 || stats.Ready != 1 {
		t.Fatalf("stats = %+v, want two consumptions and one ready link", stats)
	}
}

func TestOneWaySuccessIsNotNetworkReady(t *testing.T) {
	b := newChap(16, 0)
	openChapLink(t, b, "link-a", "alice", "bob")
	challenge, err := b.InitiateChallenge("link-a", "alice")
	if err != nil {
		t.Fatalf("InitiateChallenge failed: %v", err)
	}
	if err := b.Respond("link-a", challenge.ID, "bob", chapResponse(t, b, challenge.ID, challenge.Random, "alice", "bob")); err != nil {
		t.Fatalf("Respond failed: %v", err)
	}
	if b.NetworkReady("link-a") {
		t.Fatal("network layer opened after one direction")
	}
	if b.PeerAuthenticated("link-a", "alice") {
		t.Fatal("unresponded side is reported as authenticated")
	}
	if stats := b.Stats(); stats.Ready != 0 || stats.Consumed != 1 {
		t.Fatalf("stats = %+v, want one consumption and no ready link", stats)
	}
}

func TestRespondRejectsWrongDigestAndFailsLink(t *testing.T) {
	b := newChap(16, 0)
	openChapLink(t, b, "link-a", "alice", "bob")
	challenge, err := b.InitiateChallenge("link-a", "alice")
	if err != nil {
		t.Fatalf("InitiateChallenge failed: %v", err)
	}
	response := chapResponse(t, b, challenge.ID, challenge.Random, "alice", "bob")
	response[len(response)-1] ^= 0xff
	if err := b.Respond("link-a", challenge.ID, "bob", response); !errors.Is(err, impl.ErrDigestMismatch) {
		t.Fatalf("wrong digest error = %v, want ErrDigestMismatch", err)
	}
	info, ok := b.LookupLink("link-a")
	if !ok || info.Open || !info.Failed || info.Ready {
		t.Fatalf("link after failed response = %+v/%v, want a failed closed link", info, ok)
	}
	if b.NetworkReady("link-a") {
		t.Fatal("network layer ready after a failed response")
	}
	if _, err := b.InitiateChallenge("link-a", "alice"); !errors.Is(err, impl.ErrLinkClosed) {
		t.Fatalf("operation after failure error = %v, want ErrLinkClosed", err)
	}
	if stats := b.Stats(); stats.Failed != 1 || stats.Open != 0 {
		t.Fatalf("stats = %+v, want one failed link", stats)
	}
}

func TestRespondRejectsUnknownChallenge(t *testing.T) {
	b := newChap(16, 0)
	openChapLink(t, b, "link-a", "alice", "bob")
	if err := b.Respond("link-a", 99, "bob", make([]byte, 32)); !errors.Is(err, impl.ErrChallengeNotFound) {
		t.Fatalf("unknown challenge error = %v, want ErrChallengeNotFound", err)
	}
	if _, err := b.InitiateChallenge("link-a", "alice"); !errors.Is(err, impl.ErrLinkClosed) {
		t.Fatalf("operation after unknown challenge error = %v, want ErrLinkClosed", err)
	}
}

func TestReplayConsumedChallengeDisconnects(t *testing.T) {
	b := newChap(16, 0)
	openChapLink(t, b, "link-a", "alice", "bob")
	challenge, err := b.InitiateChallenge("link-a", "alice")
	if err != nil {
		t.Fatalf("InitiateChallenge failed: %v", err)
	}
	response := chapResponse(t, b, challenge.ID, challenge.Random, "alice", "bob")
	if err := b.Respond("link-a", challenge.ID, "bob", response); err != nil {
		t.Fatalf("first Respond failed: %v", err)
	}
	if err := b.Respond("link-a", challenge.ID, "bob", response); !errors.Is(err, impl.ErrChallengeReplayed) {
		t.Fatalf("replay error = %v, want ErrChallengeReplayed", err)
	}
	info, ok := b.LookupLink("link-a")
	if !ok || info.Open || !info.Failed {
		t.Fatalf("link after replay = %+v/%v, want a failed closed link", info, ok)
	}
	if b.NetworkReady("link-a") {
		t.Fatal("network layer ready after replay")
	}
	if stats := b.Stats(); stats.Failed != 1 {
		t.Fatalf("stats = %+v, want one failed link", stats)
	}
}

func TestComputeResponseDeterministic(t *testing.T) {
	b := newChap(16, 0)
	random := []byte("0123456789abcdef")
	first, err := b.ComputeResponse(3, random, "alice", "bob", chapSecret)
	if err != nil {
		t.Fatalf("ComputeResponse failed: %v", err)
	}
	if len(first) != 32 {
		t.Fatalf("response length = %d, want 32", len(first))
	}
	second, err := b.ComputeResponse(3, random, "alice", "bob", chapSecret)
	if err != nil {
		t.Fatalf("second ComputeResponse failed: %v", err)
	}
	if !bytes.Equal(first, second) {
		t.Fatal("ComputeResponse is not deterministic")
	}
	otherSecret, err := b.ComputeResponse(3, random, "alice", "bob", []byte("other-secret"))
	if err != nil {
		t.Fatalf("other secret ComputeResponse failed: %v", err)
	}
	if bytes.Equal(first, otherSecret) {
		t.Fatal("different secrets produced the same response")
	}
	otherID, err := b.ComputeResponse(4, random, "alice", "bob", chapSecret)
	if err != nil {
		t.Fatalf("other id ComputeResponse failed: %v", err)
	}
	if bytes.Equal(first, otherID) {
		t.Fatal("different challenge identifiers produced the same response")
	}
	if _, err := b.ComputeResponse(3, nil, "alice", "bob", chapSecret); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty random error = %v, want ErrInvalidRequest", err)
	}
	if _, err := b.ComputeResponse(3, random, "alice", "bob", nil); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty secret error = %v, want ErrInvalidRequest", err)
	}
	if _, err := b.ComputeResponse(3, random, "", "bob", chapSecret); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty name error = %v, want ErrInvalidRequest", err)
	}
}

func TestConcurrentInitiateChallengeAllocatesUniqueIDs(t *testing.T) {
	b := newChap(16, 0)
	openChapLink(t, b, "link-a", "alice", "bob")

	const workers = 32
	var wg sync.WaitGroup
	challenges := make(chan impl.Challenge, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			challenge, err := b.InitiateChallenge("link-a", "alice")
			challenges <- challenge
			errs <- err
		}()
	}
	wg.Wait()
	close(challenges)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent challenge error = %v, want nil", err)
		}
	}
	seen := make(map[uint8]bool)
	for challenge := range challenges {
		if seen[challenge.ID] {
			t.Fatalf("challenge identifier %d was allocated twice", challenge.ID)
		}
		seen[challenge.ID] = true
		if len(challenge.Random) < 16 {
			t.Fatalf("challenge random length = %d, want at least 16", len(challenge.Random))
		}
	}
	if stats := b.Stats(); stats.Challenges != workers {
		t.Fatalf("stats = %+v, want %d challenges", stats, workers)
	}
}

func TestStatsTrackConsumptionAndReadiness(t *testing.T) {
	b := newChap(16, 0)
	openChapLink(t, b, "link-a", "alice", "bob")
	forward, err := b.InitiateChallenge("link-a", "alice")
	if err != nil {
		t.Fatalf("forward InitiateChallenge failed: %v", err)
	}
	if err := b.Respond("link-a", forward.ID, "bob", chapResponse(t, b, forward.ID, forward.Random, "alice", "bob")); err != nil {
		t.Fatalf("forward Respond failed: %v", err)
	}
	reverse, err := b.InitiateChallenge("link-a", "bob")
	if err != nil {
		t.Fatalf("reverse InitiateChallenge failed: %v", err)
	}
	if err := b.Respond("link-a", reverse.ID, "alice", chapResponse(t, b, reverse.ID, reverse.Random, "bob", "alice")); err != nil {
		t.Fatalf("reverse Respond failed: %v", err)
	}
	if stats := b.Stats(); stats.Links != 1 || stats.Open != 1 || stats.Challenges != 2 || stats.Consumed != 2 || stats.Ready != 1 || stats.Failed != 0 {
		t.Fatalf("stats = %+v, want one ready link with two consumptions", stats)
	}
	if err := b.CloseLink("link-a"); err != nil {
		t.Fatalf("CloseLink failed: %v", err)
	}
	if stats := b.Stats(); stats.Open != 0 || stats.Ready != 0 {
		t.Fatalf("stats after close = %+v, want no open or ready link", stats)
	}
}

func TestSnapshotRestorePreservesLinkState(t *testing.T) {
	b := newChap(16, 0)
	openChapLink(t, b, "link-a", "alice", "bob")
	forward, err := b.InitiateChallenge("link-a", "alice")
	if err != nil {
		t.Fatalf("forward InitiateChallenge failed: %v", err)
	}
	if err := b.Respond("link-a", forward.ID, "bob", chapResponse(t, b, forward.ID, forward.Random, "alice", "bob")); err != nil {
		t.Fatalf("forward Respond failed: %v", err)
	}
	reverse, err := b.InitiateChallenge("link-a", "bob")
	if err != nil {
		t.Fatalf("reverse InitiateChallenge failed: %v", err)
	}
	if err := b.Respond("link-a", reverse.ID, "alice", chapResponse(t, b, reverse.ID, reverse.Random, "bob", "alice")); err != nil {
		t.Fatalf("reverse Respond failed: %v", err)
	}
	extra, err := b.InitiateChallenge("link-a", "alice")
	if err != nil {
		t.Fatalf("extra InitiateChallenge failed: %v", err)
	}
	before := b.Stats()
	data, err := b.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newChap(16, 0)
	restored.SetNow(chapNow.Add(time.Minute))
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != b.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), b.Config())
	}
	if restored.Stats() != before {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), before)
	}
	if !restored.NetworkReady("link-a") {
		t.Fatal("restored link lost its readiness")
	}
	if !restored.PeerAuthenticated("link-a", "alice") || !restored.PeerAuthenticated("link-a", "bob") {
		t.Fatal("restored link lost a direction")
	}
	pending, ok := restored.LookupChallenge("link-a", extra.ID)
	if !ok {
		t.Fatal("restored link lost the pending challenge")
	}
	response := chapResponse(t, restored, pending.ID, pending.Random, "alice", "bob")
	if err := restored.Respond("link-a", pending.ID, "bob", response); err != nil {
		t.Fatalf("Respond after restore failed: %v", err)
	}
	if stats := restored.Stats(); stats.Consumed != before.Consumed+1 {
		t.Fatalf("stats after restored response = %+v, want %d consumptions", stats, before.Consumed+1)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	b := newChap(16, 0)
	openChapLink(t, b, "link-a", "alice", "bob")
	forward, err := b.InitiateChallenge("link-a", "alice")
	if err != nil {
		t.Fatalf("forward InitiateChallenge failed: %v", err)
	}
	if err := b.Respond("link-a", forward.ID, "bob", chapResponse(t, b, forward.ID, forward.Random, "alice", "bob")); err != nil {
		t.Fatalf("Respond failed: %v", err)
	}
	before := b.Stats()
	for _, data := range [][]byte{[]byte("not-a-snapshot"), nil} {
		if err := b.Restore(data); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(%q) error = %v, want ErrBadSnapshot", data, err)
		}
	}
	if b.Stats() != before {
		t.Fatalf("stats after bad restore = %+v, want %+v", b.Stats(), before)
	}
	if !b.PeerAuthenticated("link-a", "bob") {
		t.Fatal("bad restore dropped the authenticated direction")
	}
	reverse, err := b.InitiateChallenge("link-a", "bob")
	if err != nil {
		t.Fatalf("operation after bad restore failed: %v", err)
	}
	if err := b.Respond("link-a", reverse.ID, "alice", chapResponse(t, b, reverse.ID, reverse.Random, "bob", "alice")); err != nil {
		t.Fatalf("Respond after bad restore failed: %v", err)
	}
	if !b.NetworkReady("link-a") {
		t.Fatal("link did not become ready after bad restore and second direction")
	}
}
