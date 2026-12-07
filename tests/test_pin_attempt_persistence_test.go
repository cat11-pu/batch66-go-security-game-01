package task

import (
	"errors"
	"testing"

	impl "gsb/batch66-go-safety-auth-09"
)

type memStore struct {
	data []byte
}

func (s *memStore) Load() ([]byte, error) {
	if len(s.data) == 0 {
		return nil, nil
	}
	out := make([]byte, len(s.data))
	copy(out, s.data)
	return out, nil
}

func (s *memStore) Save(data []byte) error {
	s.data = make([]byte, len(data))
	copy(s.data, data)
	return nil
}

func openPin(t *testing.T, store impl.RecordStore, max int) *impl.PinAttemptPersistence {
	t.Helper()
	p := impl.NewPinAttemptPersistence(impl.PinConfig{MaxAttempts: max}, store)
	if err := p.Open(); err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	return p
}

func mustProvision(t *testing.T, p *impl.PinAttemptPersistence) string {
	t.Helper()
	cred, err := p.SetPIN("1234")
	if err != nil {
		t.Fatalf("SetPIN failed: %v", err)
	}
	if cred == "" {
		t.Fatal("SetPIN returned an empty reset credential")
	}
	return cred
}

func mustBlockedPIN(t *testing.T, store impl.RecordStore, max int) (*impl.PinAttemptPersistence, string) {
	t.Helper()
	p := openPin(t, store, max)
	cred := mustProvision(t, p)
	for i := 0; i < max; i++ {
		p = openPin(t, store, max)
		result, err := p.Verify("0000")
		if err != nil {
			t.Fatalf("attempt %d failed: %v", i, err)
		}
		if result.Allowed {
			t.Fatalf("wrong PIN allowed on attempt %d", i)
		}
		if result.Remaining != max-i-1 {
			t.Fatalf("remaining on attempt %d = %d, want %d", i, result.Remaining, max-i-1)
		}
		if result.Blocked != (i == max-1) {
			t.Fatalf("blocked on attempt %d = %v, want %v", i, result.Blocked, i == max-1)
		}
	}
	return openPin(t, store, max), cred
}

func TestOperationsRequireOpen(t *testing.T) {
	p := impl.NewPinAttemptPersistence(impl.PinConfig{MaxAttempts: 3}, &memStore{})
	if _, err := p.Remaining(); !errors.Is(err, impl.ErrNotOpened) {
		t.Fatalf("remaining before open error = %v, want ErrNotOpened", err)
	}
	if _, err := p.Blocked(); !errors.Is(err, impl.ErrNotOpened) {
		t.Fatalf("blocked before open error = %v, want ErrNotOpened", err)
	}
	if _, err := p.Verify("1234"); !errors.Is(err, impl.ErrNotOpened) {
		t.Fatalf("verify before open error = %v, want ErrNotOpened", err)
	}
	if _, err := p.SetPIN("1234"); !errors.Is(err, impl.ErrNotOpened) {
		t.Fatalf("set pin before open error = %v, want ErrNotOpened", err)
	}
	if _, err := p.Reset("credential", "1234"); !errors.Is(err, impl.ErrNotOpened) {
		t.Fatalf("reset before open error = %v, want ErrNotOpened", err)
	}
	if _, err := p.Record(); !errors.Is(err, impl.ErrNotOpened) {
		t.Fatalf("record before open error = %v, want ErrNotOpened", err)
	}
	if err := p.SetTransport("usb"); !errors.Is(err, impl.ErrNotOpened) {
		t.Fatalf("transport before open error = %v, want ErrNotOpened", err)
	}
	if _, err := p.Snapshot(); !errors.Is(err, impl.ErrNotOpened) {
		t.Fatalf("snapshot before open error = %v, want ErrNotOpened", err)
	}
	if err := p.Open(); err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	if _, err := p.Verify("1234"); !errors.Is(err, impl.ErrNotProvisioned) {
		t.Fatalf("verify before provisioning error = %v, want ErrNotProvisioned", err)
	}
	remaining, err := p.Remaining()
	if err != nil || remaining != 3 {
		t.Fatalf("remaining after open = %d/%v, want 3", remaining, err)
	}
	blocked, err := p.Blocked()
	if err != nil || blocked {
		t.Fatalf("blocked after open = %v/%v, want false", blocked, err)
	}
}

func TestSetPINProvisionsOnceAndValidatesInput(t *testing.T) {
	p := openPin(t, &memStore{}, 3)
	if _, err := p.SetPIN(""); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty pin error = %v, want ErrInvalidRequest", err)
	}
	cred := mustProvision(t, p)
	if _, err := p.SetPIN("5678"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("second provisioning error = %v, want ErrInvalidRequest", err)
	}
	result, err := p.Verify("1234")
	if err != nil || !result.Allowed || result.Remaining != 3 {
		t.Fatalf("provisioned verify = %+v/%v, want allowed with three attempts", result, err)
	}
	empty := openPin(t, &memStore{}, 0)
	if _, err := empty.SetPIN("1234"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero bound provisioning error = %v, want ErrInvalidRequest", err)
	}
	if cred == "" {
		t.Fatal("reset credential is empty")
	}
}

func TestVerifyWrongPINDecrementsRemaining(t *testing.T) {
	p := openPin(t, &memStore{}, 3)
	mustProvision(t, p)
	result, err := p.Verify("0000")
	if err != nil {
		t.Fatalf("Verify failed: %v", err)
	}
	if result.Allowed || result.Remaining != 2 || result.Failures != 1 || result.Blocked {
		t.Fatalf("wrong pin result = %+v, want two remaining attempts", result)
	}
	remaining, err := p.Remaining()
	if err != nil || remaining != 2 {
		t.Fatalf("Remaining = %d/%v, want 2", remaining, err)
	}
	blocked, err := p.Blocked()
	if err != nil || blocked {
		t.Fatalf("Blocked = %v/%v, want false", blocked, err)
	}
}

func TestVerifyCorrectPINRestoresBaseline(t *testing.T) {
	p := openPin(t, &memStore{}, 3)
	mustProvision(t, p)
	if _, err := p.Verify("0000"); err != nil {
		t.Fatalf("wrong Verify failed: %v", err)
	}
	result, err := p.Verify("1234")
	if err != nil {
		t.Fatalf("correct Verify failed: %v", err)
	}
	if !result.Allowed || result.Remaining != 3 || result.Failures != 0 || result.Blocked {
		t.Fatalf("correct pin result = %+v, want allowed with three attempts", result)
	}
	record, err := p.Record()
	if err != nil {
		t.Fatalf("Record failed: %v", err)
	}
	if record.Remaining != 3 || record.Failures != 0 || record.Blocked {
		t.Fatalf("record after success = %+v, want the baseline", record)
	}
}

func TestFailurePersistsAcrossPowerCycle(t *testing.T) {
	store := &memStore{}
	p := openPin(t, store, 3)
	mustProvision(t, p)
	if _, err := p.Verify("0000"); err != nil {
		t.Fatalf("wrong Verify failed: %v", err)
	}
	rebooted := openPin(t, store, 3)
	remaining, err := rebooted.Remaining()
	if err != nil || remaining != 2 {
		t.Fatalf("remaining after reboot = %d/%v, want 2", remaining, err)
	}
	record, err := rebooted.Record()
	if err != nil {
		t.Fatalf("Record after reboot failed: %v", err)
	}
	if record.Failures != 1 || record.Blocked {
		t.Fatalf("record after reboot = %+v, want one failure and no block", record)
	}
	again := openPin(t, store, 3)
	remaining, err = again.Remaining()
	if err != nil || remaining != 2 {
		t.Fatalf("remaining after second reboot = %d/%v, want 2", remaining, err)
	}
}

func TestBlockedStatePersistsAcrossPowerCycle(t *testing.T) {
	store := &memStore{}
	p := openPin(t, store, 3)
	cred := mustProvision(t, p)
	for i := 0; i < 3; i++ {
		p = openPin(t, store, 3)
		result, err := p.Verify("0000")
		if err != nil {
			t.Fatalf("attempt %d failed: %v", i, err)
		}
		if result.Allowed || result.Remaining != 2-i {
			t.Fatalf("attempt %d result = %+v, want remaining %d", i, result, 2-i)
		}
	}
	final := openPin(t, store, 3)
	blocked, err := final.Blocked()
	if err != nil || !blocked {
		t.Fatalf("blocked after reboot = %v/%v, want true", blocked, err)
	}
	remaining, err := final.Remaining()
	if err != nil || remaining != 0 {
		t.Fatalf("remaining after block = %d/%v, want 0", remaining, err)
	}
	record, err := final.Record()
	if err != nil || !record.Blocked || record.Failures != 3 {
		t.Fatalf("record after block = %+v/%v, want blocked with three failures", record, err)
	}
	if cred == "" {
		t.Fatal("reset credential is empty")
	}
}

func TestTransportSwitchDoesNotClearBlock(t *testing.T) {
	store := &memStore{}
	p, _ := mustBlockedPIN(t, store, 3)
	if err := p.SetTransport("usb"); err != nil {
		t.Fatalf("SetTransport failed: %v", err)
	}
	blocked, err := p.Blocked()
	if err != nil || !blocked {
		t.Fatalf("blocked after transport switch = %v/%v, want true", blocked, err)
	}
	if err := p.SetTransport(""); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank transport error = %v, want ErrInvalidRequest", err)
	}
	rebooted := openPin(t, store, 3)
	blocked, err = rebooted.Blocked()
	if err != nil || !blocked {
		t.Fatalf("blocked after transport reboot = %v/%v, want true", blocked, err)
	}
	record, err := rebooted.Record()
	if err != nil || record.Transport != "usb" {
		t.Fatalf("record transport = %+v/%v, want usb", record, err)
	}
}

func TestBlockedResetRequiresCredentialAndRotatesIt(t *testing.T) {
	store := &memStore{}
	p, cred := mustBlockedPIN(t, store, 3)
	if _, err := p.Reset("wrong-credential", "5678"); !errors.Is(err, impl.ErrBadResetCredential) {
		t.Fatalf("wrong credential error = %v, want ErrBadResetCredential", err)
	}
	if _, err := p.Reset("", "5678"); !errors.Is(err, impl.ErrBadResetCredential) {
		t.Fatalf("blank credential error = %v, want ErrBadResetCredential", err)
	}
	blocked, err := p.Blocked()
	if err != nil || !blocked {
		t.Fatalf("blocked after rejected resets = %v/%v, want true", blocked, err)
	}
	fresh, err := p.Reset(cred, "5678")
	if err != nil {
		t.Fatalf("Reset failed: %v", err)
	}
	if fresh == "" || fresh == cred {
		t.Fatalf("fresh credential = %q, want a new value", fresh)
	}
	blocked, err = p.Blocked()
	if err != nil || blocked {
		t.Fatalf("blocked after reset = %v/%v, want false", blocked, err)
	}
	remaining, err := p.Remaining()
	if err != nil || remaining != 3 {
		t.Fatalf("remaining after reset = %d/%v, want 3", remaining, err)
	}
	record, err := p.Record()
	if err != nil || record.Resets != 1 || record.Failures != 0 || record.Blocked {
		t.Fatalf("record after reset = %+v/%v, want one reset and a clean record", record, err)
	}
	if _, err := p.Reset(cred, "9999"); !errors.Is(err, impl.ErrBadResetCredential) {
		t.Fatalf("revoked credential error = %v, want ErrBadResetCredential", err)
	}
	if _, err := p.Reset(fresh, "9999"); err != nil {
		t.Fatalf("fresh credential reset failed: %v", err)
	}
}

func TestResetRejectsEmptyPINAndKeepsCredential(t *testing.T) {
	p := openPin(t, &memStore{}, 3)
	cred := mustProvision(t, p)
	if _, err := p.Reset(cred, ""); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty new pin error = %v, want ErrInvalidRequest", err)
	}
	remaining, err := p.Remaining()
	if err != nil || remaining != 3 {
		t.Fatalf("remaining after rejected reset = %d/%v, want 3", remaining, err)
	}
	if _, err := p.Reset(cred, "5678"); err != nil {
		t.Fatalf("reset with kept credential failed: %v", err)
	}
	result, err := p.Verify("5678")
	if err != nil || !result.Allowed {
		t.Fatalf("verify new pin = %+v/%v, want allowed", result, err)
	}
}

func TestResetWorksBeforeBlock(t *testing.T) {
	p := openPin(t, &memStore{}, 3)
	cred := mustProvision(t, p)
	if _, err := p.Verify("0000"); err != nil {
		t.Fatalf("wrong Verify failed: %v", err)
	}
	remaining, _ := p.Remaining()
	if remaining != 2 {
		t.Fatalf("remaining before reset = %d, want 2", remaining)
	}
	if _, err := p.Reset(cred, "5678"); err != nil {
		t.Fatalf("Reset failed: %v", err)
	}
	remaining, err := p.Remaining()
	if err != nil || remaining != 3 {
		t.Fatalf("remaining after reset = %d/%v, want 3", remaining, err)
	}
	result, err := p.Verify("5678")
	if err != nil || !result.Allowed {
		t.Fatalf("verify new pin = %+v/%v, want allowed", result, err)
	}
	result, err = p.Verify("1234")
	if err != nil {
		t.Fatalf("verify old pin failed: %v", err)
	}
	if result.Allowed || result.Remaining != 2 {
		t.Fatalf("old pin result = %+v, want rejected with two remaining attempts", result)
	}
}

func TestRecordTracksLastFailureTick(t *testing.T) {
	p := openPin(t, &memStore{}, 3)
	if err := p.SetTick(42); err != nil {
		t.Fatalf("SetTick failed: %v", err)
	}
	mustProvision(t, p)
	if _, err := p.Verify("0000"); err != nil {
		t.Fatalf("wrong Verify failed: %v", err)
	}
	record, err := p.Record()
	if err != nil {
		t.Fatalf("Record failed: %v", err)
	}
	if record.LastFailureTick != 42 || record.Failures != 1 || record.Remaining != 2 {
		t.Fatalf("record after failure = %+v, want failure time 42 and two remaining", record)
	}
	if err := p.SetTick(50); err != nil {
		t.Fatalf("SetTick failed: %v", err)
	}
	if _, err := p.Verify("1234"); err != nil {
		t.Fatalf("correct Verify failed: %v", err)
	}
	record, err = p.Record()
	if err != nil {
		t.Fatalf("Record failed: %v", err)
	}
	if record.Failures != 0 || record.LastFailureTick != 0 || record.Remaining != 3 {
		t.Fatalf("record after success = %+v, want a cleared record", record)
	}
}

func TestSetTickRejectsBackwardMove(t *testing.T) {
	p := openPin(t, &memStore{}, 3)
	if err := p.SetTick(10); err != nil {
		t.Fatalf("SetTick(10) failed: %v", err)
	}
	if err := p.SetTick(10); err != nil {
		t.Fatalf("SetTick(10) again failed: %v", err)
	}
	if err := p.SetTick(9); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("backward SetTick error = %v, want ErrInvalidRequest", err)
	}
	if tick := p.Tick(); tick != 10 {
		t.Fatalf("tick = %d, want 10", tick)
	}
}

func TestStatsCountsVerificationsAndResets(t *testing.T) {
	p := openPin(t, &memStore{}, 3)
	cred := mustProvision(t, p)
	if _, err := p.Verify("0000"); err != nil {
		t.Fatalf("wrong Verify failed: %v", err)
	}
	if _, err := p.Verify("1234"); err != nil {
		t.Fatalf("correct Verify failed: %v", err)
	}
	fresh, err := p.Reset(cred, "5678")
	if err != nil {
		t.Fatalf("Reset failed: %v", err)
	}
	if _, err := p.Verify("5678"); err != nil {
		t.Fatalf("new pin Verify failed: %v", err)
	}
	stats := p.Stats()
	if stats.Verifications != 3 || stats.Failures != 1 || stats.Resets != 1 || stats.Blocked {
		t.Fatalf("stats = %+v, want three verifications, one failure and one reset", stats)
	}
	if fresh == "" {
		t.Fatal("reset credential is empty")
	}
}

func TestSnapshotRestorePreservesAttemptRecord(t *testing.T) {
	store := &memStore{}
	p := openPin(t, store, 3)
	if err := p.SetTick(7); err != nil {
		t.Fatalf("SetTick failed: %v", err)
	}
	cred := mustProvision(t, p)
	if _, err := p.Verify("0000"); err != nil {
		t.Fatalf("wrong Verify failed: %v", err)
	}
	data, err := p.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	mirror := &memStore{}
	restored := impl.NewPinAttemptPersistence(impl.PinConfig{MaxAttempts: 3}, mirror)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	remaining, err := restored.Remaining()
	if err != nil || remaining != 2 {
		t.Fatalf("restored remaining = %d/%v, want 2", remaining, err)
	}
	record, err := restored.Record()
	if err != nil || record.Failures != 1 || record.LastFailureTick != 7 || record.Blocked {
		t.Fatalf("restored record = %+v/%v, want one failure at 7", record, err)
	}
	if tick := restored.Tick(); tick != 7 {
		t.Fatalf("restored tick = %d, want 7", tick)
	}
	rebooted := openPin(t, mirror, 3)
	remaining, err = rebooted.Remaining()
	if err != nil || remaining != 2 {
		t.Fatalf("remaining after restored reboot = %d/%v, want 2", remaining, err)
	}
	if _, err := restored.Reset(cred, "5678"); err != nil {
		t.Fatalf("reset with restored credential failed: %v", err)
	}
	result, err := restored.Verify("5678")
	if err != nil || !result.Allowed || result.Remaining != 3 {
		t.Fatalf("verify after restored reset = %+v/%v, want allowed with three attempts", result, err)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	p := openPin(t, &memStore{}, 3)
	mustProvision(t, p)
	if err := p.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if err := p.Restore([]byte("garbage")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("garbage restore error = %v, want ErrBadSnapshot", err)
	}
	remaining, err := p.Remaining()
	if err != nil || remaining != 3 {
		t.Fatalf("remaining after malformed restore = %d/%v, want 3", remaining, err)
	}
	if _, err := p.SetPIN("5678"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("provisioning after malformed restore error = %v, want ErrInvalidRequest", err)
	}
	result, err := p.Verify("1234")
	if err != nil || !result.Allowed {
		t.Fatalf("verify after malformed restore = %+v/%v, want allowed", result, err)
	}
}
