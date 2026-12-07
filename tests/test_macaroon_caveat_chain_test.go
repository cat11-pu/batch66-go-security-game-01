package task

import (
	"errors"
	"testing"

	impl "gsb/batch66-go-safety-auth-10"
)

func newChain(key string) *impl.MacaroonCaveatChain {
	return impl.NewMacaroonCaveatChain(impl.MacaroonConfig{RootKey: key})
}

func actionCaveat(id, action string) impl.Caveat {
	return impl.Caveat{CaveatID: id, Kind: impl.CaveatAction, Action: action}
}

func resourceCaveat(id, resource string) impl.Caveat {
	return impl.Caveat{CaveatID: id, Kind: impl.CaveatResource, Resource: resource}
}

func expiryCaveat(id string, tick int64) impl.Caveat {
	return impl.Caveat{CaveatID: id, Kind: impl.CaveatExpiry, ExpiryTick: tick}
}

func thirdPartyCaveat(id, location string) impl.Caveat {
	return impl.Caveat{CaveatID: id, Kind: impl.CaveatThirdParty, Location: location}
}

func mustIssue(t *testing.T, c *impl.MacaroonCaveatChain, resource string, actions []string, expires int64) impl.Macaroon {
	t.Helper()
	mac, err := c.Issue(resource, actions, expires)
	if err != nil {
		t.Fatalf("Issue(%q) failed: %v", resource, err)
	}
	return mac
}

func mustAttenuate(t *testing.T, c *impl.MacaroonCaveatChain, mac impl.Macaroon, caveat impl.Caveat) impl.Macaroon {
	t.Helper()
	out, err := c.Attenuate(mac, caveat)
	if err != nil {
		t.Fatalf("Attenuate(%q) failed: %v", caveat.CaveatID, err)
	}
	return out
}

func TestIssueValidatesRootGrant(t *testing.T) {
	blankKey := newChain("")
	if _, err := blankKey.Issue("doc", []string{"read"}, 10); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank root key error = %v, want ErrInvalidRequest", err)
	}
	c := newChain("root-key")
	if _, err := c.Issue("", []string{"read"}, 10); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank resource error = %v, want ErrInvalidRequest", err)
	}
	if _, err := c.Issue("doc", nil, 10); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty actions error = %v, want ErrInvalidRequest", err)
	}
	if _, err := c.Issue("doc", []string{"read", ""}, 10); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank action error = %v, want ErrInvalidRequest", err)
	}
	if _, err := c.Issue("doc", []string{"read", "read"}, 10); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("duplicate action error = %v, want ErrInvalidRequest", err)
	}
	if err := c.SetTick(5); err != nil {
		t.Fatalf("SetTick failed: %v", err)
	}
	if _, err := c.Issue("doc", []string{"read"}, 5); !errors.Is(err, impl.ErrExpired) {
		t.Fatalf("expired issue error = %v, want ErrExpired", err)
	}
	mac := mustIssue(t, c, "doc", []string{"write", "read"}, 10)
	if mac.Resource != "doc" || mac.ExpiresTick != 10 {
		t.Fatalf("macaroon = %+v, want resource doc expiring at 10", mac)
	}
	if len(mac.Actions) != 2 || mac.Actions[0] != "read" || mac.Actions[1] != "write" {
		t.Fatalf("macaroon actions = %v, want [read write]", mac.Actions)
	}
	if mac.RootSignature == "" || mac.Signature != mac.RootSignature || len(mac.Caveats) != 0 {
		t.Fatalf("macaroon signatures = %+v, want a root signature and no caveats", mac)
	}
}

func TestVerifyRejectsExpiredMacaroon(t *testing.T) {
	c := newChain("root-key")
	mac := mustIssue(t, c, "doc", []string{"read"}, 10)
	mac = mustAttenuate(t, c, mac, resourceCaveat("c1", "doc"))
	if err := c.SetTick(10); err != nil {
		t.Fatalf("SetTick failed: %v", err)
	}
	if _, err := c.Verify(mac, nil); !errors.Is(err, impl.ErrExpired) {
		t.Fatalf("expired verify error = %v, want ErrExpired", err)
	}
	stats := c.Stats()
	if stats.Rejected != 1 || stats.Verified != 0 {
		t.Fatalf("stats after expired verify = %+v, want one rejection", stats)
	}
}

func TestAttenuateAppendsFirstPartyCaveat(t *testing.T) {
	c := newChain("root-key")
	mac := mustIssue(t, c, "doc", []string{"read", "write"}, 100)
	first := mustAttenuate(t, c, mac, resourceCaveat("c1", "doc"))
	if len(mac.Caveats) != 0 {
		t.Fatalf("original macaroon gained %d caveats", len(mac.Caveats))
	}
	if len(first.Caveats) != 1 || first.Caveats[0].CaveatID != "c1" {
		t.Fatalf("first caveat chain = %+v, want c1", first.Caveats)
	}
	if first.Signature == mac.Signature || first.RootSignature != mac.RootSignature {
		t.Fatalf("signatures = %q/%q and root %q/%q, want a new chain signature", first.Signature, mac.Signature, first.RootSignature, mac.RootSignature)
	}
	second := mustAttenuate(t, c, first, actionCaveat("c2", "read"))
	if len(second.Caveats) != 2 || second.Caveats[1].CaveatID != "c2" {
		t.Fatalf("second caveat chain = %+v, want c1 then c2", second.Caveats)
	}
	view, err := c.Caveats(second)
	if err != nil {
		t.Fatalf("Caveats failed: %v", err)
	}
	if len(view) != 2 || view[0].CaveatID != "c1" || view[1].CaveatID != "c2" {
		t.Fatalf("view = %+v, want c1 then c2", view)
	}
}

func TestAttenuateRejectsDuplicateCaveatID(t *testing.T) {
	c := newChain("root-key")
	mac := mustIssue(t, c, "doc", []string{"read", "write"}, 100)
	first := mustAttenuate(t, c, mac, actionCaveat("c1", "read"))
	if _, err := c.Attenuate(first, actionCaveat("c1", "write")); !errors.Is(err, impl.ErrDuplicateCaveat) {
		t.Fatalf("duplicate caveat error = %v, want ErrDuplicateCaveat", err)
	}
	if len(first.Caveats) != 1 {
		t.Fatalf("caveat chain = %+v, want one caveat", first.Caveats)
	}
}

func TestAttenuateValidatesCaveatFields(t *testing.T) {
	c := newChain("root-key")
	mac := mustIssue(t, c, "doc", []string{"read", "write"}, 100)
	cases := []impl.Caveat{
		{Kind: impl.CaveatAction, Action: "read"},
		{CaveatID: "c1", Kind: impl.CaveatKind("bogus")},
		{CaveatID: "c2", Kind: impl.CaveatAction},
		{CaveatID: "c3", Kind: impl.CaveatResource},
		{CaveatID: "c4", Kind: impl.CaveatExpiry, ExpiryTick: 0},
		{CaveatID: "c5", Kind: impl.CaveatThirdParty},
	}
	for i, caveat := range cases {
		if _, err := c.Attenuate(mac, caveat); !errors.Is(err, impl.ErrInvalidRequest) {
			t.Fatalf("caveat case %d error = %v, want ErrInvalidRequest", i, err)
		}
	}
	if len(mac.Caveats) != 0 {
		t.Fatalf("macaroon gained %d caveats from rejected attenuations", len(mac.Caveats))
	}
}

func TestVerifyNarrowsActionsByFirstPartyCaveats(t *testing.T) {
	c := newChain("root-key")
	mac := mustIssue(t, c, "doc", []string{"read", "write"}, 100)
	mac = mustAttenuate(t, c, mac, actionCaveat("c1", "read"))
	grant, err := c.Verify(mac, nil)
	if err != nil {
		t.Fatalf("Verify failed: %v", err)
	}
	if grant.Resource != "doc" || grant.ExpiresTick != 100 || len(grant.Actions) != 1 || grant.Actions[0] != "read" {
		t.Fatalf("grant = %+v, want read on doc until 100", grant)
	}
	if err := c.CheckAction(mac, nil, "read"); err != nil {
		t.Fatalf("CheckAction(read) failed: %v", err)
	}
	if err := c.CheckAction(mac, nil, "write"); !errors.Is(err, impl.ErrScopeExceeded) {
		t.Fatalf("CheckAction(write) error = %v, want ErrScopeExceeded", err)
	}
}

func TestVerifyDischargeResourceMustMatchRoot(t *testing.T) {
	c := newChain("root-key")
	mac := mustIssue(t, c, "doc/42", []string{"read"}, 100)
	mac = mustAttenuate(t, c, mac, thirdPartyCaveat("t1", "authz"))
	wrong := impl.Discharge{CaveatID: "t1", RootSignature: mac.RootSignature, Actions: []string{"read"}, Resource: "doc/43", ExpiresTick: 100}
	if _, err := c.Verify(mac, []impl.Discharge{wrong}); !errors.Is(err, impl.ErrScopeExceeded) {
		t.Fatalf("foreign resource discharge error = %v, want ErrScopeExceeded", err)
	}
	good := impl.Discharge{CaveatID: "t1", RootSignature: mac.RootSignature, Actions: []string{"read"}, Resource: "doc/42", ExpiresTick: 100}
	if _, err := c.Verify(mac, []impl.Discharge{good}); err != nil {
		t.Fatalf("matching resource discharge failed: %v", err)
	}
}

func TestVerifyExpiryCaveatShortensLifetime(t *testing.T) {
	c := newChain("root-key")
	mac := mustIssue(t, c, "doc", []string{"read"}, 100)
	first := mustAttenuate(t, c, mac, expiryCaveat("c1", 50))
	both := mustAttenuate(t, c, first, expiryCaveat("c2", 30))
	grant, err := c.Verify(both, nil)
	if err != nil {
		t.Fatalf("Verify failed: %v", err)
	}
	if grant.ExpiresTick != 30 {
		t.Fatalf("grant expiry = %d, want the earliest caveat expiry 30", grant.ExpiresTick)
	}
}

func TestVerifyDetectsDeletedCaveat(t *testing.T) {
	c := newChain("root-key")
	mac := mustIssue(t, c, "doc", []string{"read", "write"}, 100)
	mac = mustAttenuate(t, c, mac, actionCaveat("c1", "read"))
	mac = mustAttenuate(t, c, mac, expiryCaveat("c2", 50))
	tampered := mac
	tampered.Caveats = append([]impl.Caveat(nil), mac.Caveats[1:]...)
	if _, err := c.Verify(tampered, nil); !errors.Is(err, impl.ErrBadSignature) {
		t.Fatalf("deleted caveat error = %v, want ErrBadSignature", err)
	}
	grant, err := c.Verify(mac, nil)
	if err != nil {
		t.Fatalf("original verify failed: %v", err)
	}
	if len(grant.Actions) != 1 || grant.Actions[0] != "read" || grant.ExpiresTick != 50 {
		t.Fatalf("grant = %+v, want read until 50", grant)
	}
	if stats := c.Stats(); stats.Rejected != 1 || stats.Verified != 1 {
		t.Fatalf("stats = %+v, want one rejection and one verification", stats)
	}
}

func TestVerifyDetectsRewrittenCaveat(t *testing.T) {
	c := newChain("root-key")
	mac := mustIssue(t, c, "doc", []string{"read", "write"}, 100)
	mac = mustAttenuate(t, c, mac, actionCaveat("c1", "read"))
	tampered := mac
	tampered.Caveats = append([]impl.Caveat(nil), mac.Caveats...)
	tampered.Caveats[0].Action = "write"
	if _, err := c.Verify(tampered, nil); !errors.Is(err, impl.ErrBadSignature) {
		t.Fatalf("rewritten caveat error = %v, want ErrBadSignature", err)
	}
	if _, err := c.Verify(mac, nil); err != nil {
		t.Fatalf("original verify failed after tamper attempt: %v", err)
	}
}

func TestVerifyRequiresDischargeForThirdPartyCaveat(t *testing.T) {
	c := newChain("root-key")
	mac := mustIssue(t, c, "doc", []string{"read"}, 100)
	mac = mustAttenuate(t, c, mac, thirdPartyCaveat("t1", "authz"))
	if _, err := c.Verify(mac, nil); !errors.Is(err, impl.ErrDischargeMissing) {
		t.Fatalf("missing discharge error = %v, want ErrDischargeMissing", err)
	}
	wrongRoot := impl.Discharge{CaveatID: "t1", RootSignature: "deadbeef", Actions: []string{"read"}, ExpiresTick: 100}
	if _, err := c.Verify(mac, []impl.Discharge{wrongRoot}); !errors.Is(err, impl.ErrDischargeMissing) {
		t.Fatalf("foreign root discharge error = %v, want ErrDischargeMissing", err)
	}
	wrongID := impl.Discharge{CaveatID: "t2", RootSignature: mac.RootSignature, Actions: []string{"read"}, ExpiresTick: 100}
	if _, err := c.Verify(mac, []impl.Discharge{wrongID}); !errors.Is(err, impl.ErrDischargeMissing) {
		t.Fatalf("foreign caveat discharge error = %v, want ErrDischargeMissing", err)
	}
	good := impl.Discharge{CaveatID: "t1", RootSignature: mac.RootSignature, Actions: []string{"read"}, ExpiresTick: 100}
	if _, err := c.Verify(mac, []impl.Discharge{good}); err != nil {
		t.Fatalf("valid discharge failed: %v", err)
	}
}

func TestVerifyIntersectsThirdPartyDischarge(t *testing.T) {
	c := newChain("root-key")
	mac := mustIssue(t, c, "doc", []string{"read", "write"}, 100)
	mac = mustAttenuate(t, c, mac, thirdPartyCaveat("t1", "authz"))
	good := impl.Discharge{CaveatID: "t1", RootSignature: mac.RootSignature, Actions: []string{"read"}, ExpiresTick: 100}
	grant, err := c.Verify(mac, []impl.Discharge{good})
	if err != nil {
		t.Fatalf("Verify failed: %v", err)
	}
	if len(grant.Actions) != 1 || grant.Actions[0] != "read" {
		t.Fatalf("grant actions = %v, want [read]", grant.Actions)
	}
	if err := c.CheckAction(mac, []impl.Discharge{good}, "write"); !errors.Is(err, impl.ErrScopeExceeded) {
		t.Fatalf("CheckAction(write) error = %v, want ErrScopeExceeded", err)
	}
	wide := impl.Discharge{CaveatID: "t1", RootSignature: mac.RootSignature, Actions: []string{"read", "admin"}, ExpiresTick: 100}
	if _, err := c.Verify(mac, []impl.Discharge{wide}); !errors.Is(err, impl.ErrScopeExceeded) {
		t.Fatalf("widened discharge error = %v, want ErrScopeExceeded", err)
	}
}

func TestVerifyRejectsExpiredDischarge(t *testing.T) {
	c := newChain("root-key")
	longRoot := mustIssue(t, c, "doc", []string{"read"}, 100)
	longRoot = mustAttenuate(t, c, longRoot, thirdPartyCaveat("t1", "authz"))
	overlong := impl.Discharge{CaveatID: "t1", RootSignature: longRoot.RootSignature, Actions: []string{"read"}, ExpiresTick: 150}
	if _, err := c.Verify(longRoot, []impl.Discharge{overlong}); !errors.Is(err, impl.ErrScopeExceeded) {
		t.Fatalf("overlong discharge error = %v, want ErrScopeExceeded", err)
	}
	mac := mustIssue(t, c, "doc", []string{"read"}, 100)
	mac = mustAttenuate(t, c, mac, thirdPartyCaveat("t2", "authz"))
	short := impl.Discharge{CaveatID: "t2", RootSignature: mac.RootSignature, Actions: []string{"read"}, ExpiresTick: 20}
	if err := c.SetTick(20); err != nil {
		t.Fatalf("SetTick failed: %v", err)
	}
	if _, err := c.Verify(mac, []impl.Discharge{short}); !errors.Is(err, impl.ErrExpired) {
		t.Fatalf("expired discharge error = %v, want ErrExpired", err)
	}
}

func TestCaveatsReturnsCopyAndChecksSignatures(t *testing.T) {
	c := newChain("root-key")
	mac := mustIssue(t, c, "doc", []string{"read", "write"}, 100)
	mac = mustAttenuate(t, c, mac, actionCaveat("c1", "read"))
	view, err := c.Caveats(mac)
	if err != nil {
		t.Fatalf("Caveats failed: %v", err)
	}
	if len(view) != 1 || view[0].CaveatID != "c1" || view[0].Action != "read" {
		t.Fatalf("view = %+v, want c1 read", view)
	}
	view[0].Action = "write"
	again, err := c.Caveats(mac)
	if err != nil {
		t.Fatalf("Caveats failed: %v", err)
	}
	if again[0].Action != "read" {
		t.Fatalf("caveat copy mutated the macaroon: %+v", again)
	}
	tampered := mac
	tampered.Caveats = append([]impl.Caveat(nil), mac.Caveats...)
	tampered.Caveats[0].Action = "write"
	if _, err := c.Caveats(tampered); !errors.Is(err, impl.ErrBadSignature) {
		t.Fatalf("tampered Caveats error = %v, want ErrBadSignature", err)
	}
}

func TestSnapshotRestorePreservesVerifierState(t *testing.T) {
	a := newChain("root-key-a")
	if err := a.SetTick(5); err != nil {
		t.Fatalf("SetTick failed: %v", err)
	}
	mac := mustIssue(t, a, "doc", []string{"read", "write"}, 100)
	mac = mustAttenuate(t, a, mac, actionCaveat("c1", "read"))
	if _, err := a.Verify(mac, nil); err != nil {
		t.Fatalf("Verify failed: %v", err)
	}
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	before := a.Stats()
	b := newChain("root-key-b")
	if _, err := b.Verify(mac, nil); !errors.Is(err, impl.ErrBadSignature) {
		t.Fatalf("foreign key verify error = %v, want ErrBadSignature", err)
	}
	if err := b.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if tick := b.Tick(); tick != 5 {
		t.Fatalf("restored tick = %d, want 5", tick)
	}
	if b.Stats() != before {
		t.Fatalf("restored stats = %+v, want %+v", b.Stats(), before)
	}
	if _, err := b.Verify(mac, nil); err != nil {
		t.Fatalf("verify after restore failed: %v", err)
	}
	fresh, err := b.Issue("doc-2", []string{"write"}, 50)
	if err != nil {
		t.Fatalf("issue after restore failed: %v", err)
	}
	fresh = mustAttenuate(t, b, fresh, resourceCaveat("c2", "doc-2"))
	if _, err := a.Verify(fresh, nil); err != nil {
		t.Fatalf("original verifier rejected the restored key signature: %v", err)
	}
	if err := b.Restore([]byte("garbage")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if _, err := b.Verify(mac, nil); err != nil {
		t.Fatalf("state after malformed restore failed: %v", err)
	}
}
