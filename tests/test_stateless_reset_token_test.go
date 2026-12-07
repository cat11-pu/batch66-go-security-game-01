package task

import (
	"bytes"
	"errors"
	"reflect"
	"testing"

	impl "gsb/batch66-go-safety-net-09"
)

var randomResetToken = []byte("fedcba9876543210")

func newReset() *impl.StatelessResetToken {
	return impl.NewStatelessResetToken(impl.ResetConfig{
		Secret:       []byte("reset-test-secret-0123456789"),
		TokenLen:     16,
		ConnIDLen:    8,
		MinPacketLen: 25,
	})
}

func mustRegister(t *testing.T, s *impl.StatelessResetToken, connID string) {
	t.Helper()
	if err := s.Register(connID); err != nil {
		t.Fatalf("Register(%q) failed: %v", connID, err)
	}
}

func shortPacket(flags byte, destID string, pad int, token []byte) []byte {
	packet := []byte{flags}
	packet = append(packet, destID...)
	packet = append(packet, make([]byte, pad)...)
	packet = append(packet, token...)
	return packet
}

func TestConfigValidation(t *testing.T) {
	shortSecret := impl.NewStatelessResetToken(impl.ResetConfig{
		Secret:       []byte("short"),
		TokenLen:     8,
		ConnIDLen:    8,
		MinPacketLen: 25,
	})
	if err := shortSecret.Register("conn-001"); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("short secret register error = %v, want ErrInvalidConfig", err)
	}
	if _, err := shortSecret.Token("conn-001"); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("short secret token error = %v, want ErrInvalidConfig", err)
	}
	shortFloor := impl.NewStatelessResetToken(impl.ResetConfig{
		Secret:       []byte("reset-test-secret-0123456789"),
		TokenLen:     16,
		ConnIDLen:    8,
		MinPacketLen: 10,
	})
	if err := shortFloor.Register("conn-001"); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("short packet floor error = %v, want ErrInvalidConfig", err)
	}
	s := newReset()
	if cfg := s.Config(); cfg.TokenLen != 16 || cfg.ConnIDLen != 8 || cfg.MinPacketLen != 25 {
		t.Fatalf("config = %+v, want the constructed limits", cfg)
	}
}

func TestRegisterValidatesAndRejectsDuplicates(t *testing.T) {
	s := newReset()
	if err := s.Register(" "); !errors.Is(err, impl.ErrInvalidConnID) {
		t.Fatalf("blank id error = %v, want ErrInvalidConnID", err)
	}
	if err := s.Register("conn-01"); !errors.Is(err, impl.ErrInvalidConnID) {
		t.Fatalf("short id error = %v, want ErrInvalidConnID", err)
	}
	mustRegister(t, s, "conn-001")
	if err := s.Register("conn-001"); !errors.Is(err, impl.ErrConnExists) {
		t.Fatalf("duplicate id error = %v, want ErrConnExists", err)
	}
	generation, err := s.Generation("conn-001")
	if err != nil || generation != 1 {
		t.Fatalf("generation = %d/%v, want 1", generation, err)
	}
	if stats := s.Stats(); stats.Connections != 1 {
		t.Fatalf("connection count = %d, want 1", stats.Connections)
	}
}

func TestTokenRequiresRegistrationAndLength(t *testing.T) {
	s := newReset()
	if _, err := s.Token("conn-999"); !errors.Is(err, impl.ErrConnNotFound) {
		t.Fatalf("unknown token error = %v, want ErrConnNotFound", err)
	}
	mustRegister(t, s, "conn-001")
	token, err := s.Token("conn-001")
	if err != nil {
		t.Fatalf("Token failed: %v", err)
	}
	if len(token) != 16 {
		t.Fatalf("token length = %d, want 16", len(token))
	}
	allZero := true
	for _, b := range token {
		if b != 0 {
			allZero = false
			break
		}
	}
	if allZero {
		t.Fatal("derived token is all zero bytes")
	}
}

func TestTokenDeterministicAndDistinct(t *testing.T) {
	s := newReset()
	mustRegister(t, s, "conn-001")
	mustRegister(t, s, "conn-002")
	first, err := s.Token("conn-001")
	if err != nil {
		t.Fatalf("first token failed: %v", err)
	}
	second, err := s.Token("conn-001")
	if err != nil {
		t.Fatalf("second token failed: %v", err)
	}
	if !bytes.Equal(first, second) {
		t.Fatalf("tokens = %x/%x, want the same value", first, second)
	}
	other, err := s.Token("conn-002")
	if err != nil {
		t.Fatalf("other token failed: %v", err)
	}
	if bytes.Equal(other, first) {
		t.Fatal("two connection ids produced the same token")
	}
	generation, err := s.AdvanceGeneration("conn-001")
	if err != nil || generation != 2 {
		t.Fatalf("advance = %d/%v, want 2", generation, err)
	}
	rotated, err := s.Token("conn-001")
	if err != nil {
		t.Fatalf("rotated token failed: %v", err)
	}
	if bytes.Equal(rotated, first) {
		t.Fatal("token did not change after the generation advanced")
	}
}

func TestVerifyToken(t *testing.T) {
	s := newReset()
	mustRegister(t, s, "conn-001")
	token, err := s.Token("conn-001")
	if err != nil {
		t.Fatalf("Token failed: %v", err)
	}
	ok, err := s.VerifyToken("conn-001", token)
	if err != nil || !ok {
		t.Fatalf("VerifyToken = %v/%v, want true", ok, err)
	}
	flipped := append([]byte(nil), token...)
	flipped[0] ^= 0xff
	if ok, err := s.VerifyToken("conn-001", flipped); err != nil || ok {
		t.Fatalf("flipped token = %v/%v, want false", ok, err)
	}
	if ok, err := s.VerifyToken("conn-001", token[:8]); err != nil || ok {
		t.Fatalf("short token = %v/%v, want false", ok, err)
	}
	if _, err := s.VerifyToken("conn-999", token); !errors.Is(err, impl.ErrConnNotFound) {
		t.Fatalf("unknown verify error = %v, want ErrConnNotFound", err)
	}
}

func TestAdvanceGeneration(t *testing.T) {
	s := newReset()
	mustRegister(t, s, "conn-001")
	generation, err := s.AdvanceGeneration("conn-001")
	if err != nil || generation != 2 {
		t.Fatalf("first advance = %d/%v, want 2", generation, err)
	}
	generation, err = s.AdvanceGeneration("conn-001")
	if err != nil || generation != 3 {
		t.Fatalf("second advance = %d/%v, want 3", generation, err)
	}
	if current, err := s.Generation("conn-001"); err != nil || current != 3 {
		t.Fatalf("Generation = %d/%v, want 3", current, err)
	}
	if stats := s.Stats(); stats.Advances != 2 {
		t.Fatalf("advance count = %d, want 2", stats.Advances)
	}
	if _, err := s.AdvanceGeneration("conn-999"); !errors.Is(err, impl.ErrConnNotFound) {
		t.Fatalf("unknown advance error = %v, want ErrConnNotFound", err)
	}
}

func TestBeginMigrationValidates(t *testing.T) {
	s := newReset()
	if err := s.BeginMigration(" ", 10); !errors.Is(err, impl.ErrInvalidConnID) {
		t.Fatalf("blank id error = %v, want ErrInvalidConnID", err)
	}
	if err := s.BeginMigration("conn-77", 10); !errors.Is(err, impl.ErrInvalidConnID) {
		t.Fatalf("wrong length id error = %v, want ErrInvalidConnID", err)
	}
	if err := s.BeginMigration("conn-777", 0); !errors.Is(err, impl.ErrInvalidWindow) {
		t.Fatalf("zero window error = %v, want ErrInvalidWindow", err)
	}
	mustRegister(t, s, "conn-001")
	if err := s.BeginMigration("conn-001", 10); !errors.Is(err, impl.ErrConnExists) {
		t.Fatalf("registered id migration error = %v, want ErrConnExists", err)
	}
	if err := s.BeginMigration("conn-777", 10); err != nil {
		t.Fatalf("BeginMigration failed: %v", err)
	}
	if err := s.BeginMigration("conn-777", 12); !errors.Is(err, impl.ErrConnExists) {
		t.Fatalf("duplicate migration error = %v, want ErrConnExists", err)
	}
	if stats := s.Stats(); stats.Pending != 1 {
		t.Fatalf("pending count = %d, want 1", stats.Pending)
	}
}

func TestConfirmPathPromotesPending(t *testing.T) {
	s := newReset()
	if err := s.BeginMigration("conn-777", 10); err != nil {
		t.Fatalf("BeginMigration failed: %v", err)
	}
	if err := s.ConfirmPath("conn-777", 5); err != nil {
		t.Fatalf("ConfirmPath failed: %v", err)
	}
	generation, err := s.Generation("conn-777")
	if err != nil || generation != 1 {
		t.Fatalf("generation after confirm = %d/%v, want 1", generation, err)
	}
	if err := s.ConfirmPath("conn-777", 5); !errors.Is(err, impl.ErrNotPending) {
		t.Fatalf("second confirm error = %v, want ErrNotPending", err)
	}
	if stats := s.Stats(); stats.Pending != 0 || stats.Connections != 1 {
		t.Fatalf("stats after confirm = %+v, want no pending and one connection", stats)
	}
}

func TestConfirmPathExpired(t *testing.T) {
	s := newReset()
	if err := s.BeginMigration("conn-777", 10); err != nil {
		t.Fatalf("BeginMigration failed: %v", err)
	}
	if err := s.ConfirmPath("conn-777", 10); !errors.Is(err, impl.ErrMigrationExpired) {
		t.Fatalf("expired confirm error = %v, want ErrMigrationExpired", err)
	}
	if _, err := s.Generation("conn-777"); !errors.Is(err, impl.ErrConnNotFound) {
		t.Fatalf("expired id generation error = %v, want ErrConnNotFound", err)
	}
	if stats := s.Stats(); stats.Pending != 0 || stats.Connections != 0 {
		t.Fatalf("stats after expiry = %+v, want no pending and no connection", stats)
	}
}

func TestHandleShortHeaderDropsShortAndLong(t *testing.T) {
	s := newReset()
	short := make([]byte, 20)
	if decision, err := s.HandleShortHeader(short, 1); err != nil || decision.Action != impl.ActionDrop {
		t.Fatalf("short packet = %+v/%v, want a silent drop", decision, err)
	}
	exact := shortPacket(0x40, "conn-999", 0, randomResetToken)
	if decision, err := s.HandleShortHeader(exact, 1); err != nil || decision.Action != impl.ActionDrop {
		t.Fatalf("exact floor packet = %+v/%v, want a silent drop", decision, err)
	}
	long := shortPacket(0xc0, "conn-999", 8, randomResetToken)
	if decision, err := s.HandleShortHeader(long, 1); err != nil || decision.Action != impl.ActionIgnore {
		t.Fatalf("long header packet = %+v/%v, want ignore", decision, err)
	}
	if stats := s.Stats(); stats.Dropped != 2 || stats.Resets != 0 {
		t.Fatalf("stats = %+v, want two drops and no resets", stats)
	}
}

func TestHandleShortHeaderRejectsForgedReset(t *testing.T) {
	s := newReset()
	mustRegister(t, s, "conn-001")
	forged := shortPacket(0x40, "conn-001", 8, randomResetToken)
	decision, err := s.HandleShortHeader(forged, 1)
	if err != nil {
		t.Fatalf("HandleShortHeader failed: %v", err)
	}
	if decision.Action != impl.ActionDrop || decision.Reason == "" {
		t.Fatalf("forged reset decision = %+v, want a drop with a reason", decision)
	}
	if _, err := s.Generation("conn-001"); err != nil {
		t.Fatalf("forged reset removed the connection: %v", err)
	}
	if stats := s.Stats(); stats.Closed != 0 || stats.Resets != 0 {
		t.Fatalf("stats after forgery = %+v, want nothing closed or reset", stats)
	}
}

func TestHandleShortHeaderAcceptsValidReset(t *testing.T) {
	s := newReset()
	mustRegister(t, s, "conn-001")
	token, err := s.Token("conn-001")
	if err != nil {
		t.Fatalf("Token failed: %v", err)
	}
	packet := shortPacket(0x40, "conn-001", 0, token)
	decision, err := s.HandleShortHeader(packet, 1)
	if err != nil {
		t.Fatalf("HandleShortHeader failed: %v", err)
	}
	if decision.Action != impl.ActionClosed || decision.ConnID != "conn-001" {
		t.Fatalf("decision = %+v, want the connection closed", decision)
	}
	if _, err := s.Generation("conn-001"); !errors.Is(err, impl.ErrConnNotFound) {
		t.Fatalf("closed connection still present: %v", err)
	}
	if stats := s.Stats(); stats.Closed != 1 || stats.Connections != 0 {
		t.Fatalf("stats after reset = %+v, want one closed and no connection", stats)
	}
}

func TestHandleShortHeaderRespectsMigrationWindow(t *testing.T) {
	s := newReset()
	if err := s.BeginMigration("conn-777", 10); err != nil {
		t.Fatalf("BeginMigration failed: %v", err)
	}
	inWindow := shortPacket(0x40, "conn-777", 8, randomResetToken)
	decision, err := s.HandleShortHeader(inWindow, 9)
	if err != nil {
		t.Fatalf("in-window handle failed: %v", err)
	}
	if decision.Action != impl.ActionDrop || decision.Reason != "migration" {
		t.Fatalf("in-window decision = %+v, want a migration drop", decision)
	}
	if stats := s.Stats(); stats.Resets != 0 || stats.Pending != 1 {
		t.Fatalf("in-window stats = %+v, want no reset and one pending id", stats)
	}
	expired := shortPacket(0x40, "conn-777", 8, randomResetToken)
	decision, err = s.HandleShortHeader(expired, 10)
	if err != nil {
		t.Fatalf("expired handle failed: %v", err)
	}
	if decision.Action != impl.ActionReset {
		t.Fatalf("expired decision = %+v, want a reset", decision)
	}
	if stats := s.Stats(); stats.Resets != 1 || stats.Pending != 0 {
		t.Fatalf("expired stats = %+v, want one reset and no pending id", stats)
	}
}

func TestHandleShortHeaderResetsUnknownDest(t *testing.T) {
	s := newReset()
	packet := shortPacket(0x40, "conn-999", 8, randomResetToken)
	first, err := s.HandleShortHeader(packet, 1)
	if err != nil {
		t.Fatalf("unknown dest handle failed: %v", err)
	}
	if first.Action != impl.ActionReset {
		t.Fatalf("decision = %+v, want a reset", first)
	}
	if len(first.Token) != 16 {
		t.Fatalf("reset token length = %d, want 16", len(first.Token))
	}
	if first.Length != len(packet)-1 || first.Length >= len(packet) {
		t.Fatalf("reset length = %d, want %d", first.Length, len(packet)-1)
	}
	second, err := s.HandleShortHeader(packet, 2)
	if err != nil {
		t.Fatalf("second handle failed: %v", err)
	}
	if !bytes.Equal(first.Token, second.Token) {
		t.Fatalf("reset tokens = %x/%x, want the same value", first.Token, second.Token)
	}
	otherPacket := shortPacket(0x40, "conn-888", 8, randomResetToken)
	third, err := s.HandleShortHeader(otherPacket, 3)
	if err != nil {
		t.Fatalf("other dest handle failed: %v", err)
	}
	if bytes.Equal(third.Token, first.Token) {
		t.Fatal("two destination ids produced the same reset token")
	}
	if stats := s.Stats(); stats.Resets != 3 {
		t.Fatalf("reset count = %d, want 3", stats.Resets)
	}
}

func TestSnapshotRestoreAndMalformed(t *testing.T) {
	s := newReset()
	mustRegister(t, s, "conn-001")
	if _, err := s.AdvanceGeneration("conn-001"); err != nil {
		t.Fatalf("AdvanceGeneration failed: %v", err)
	}
	if err := s.BeginMigration("conn-777", 20); err != nil {
		t.Fatalf("BeginMigration failed: %v", err)
	}
	before, err := s.Token("conn-001")
	if err != nil {
		t.Fatalf("Token failed: %v", err)
	}
	data, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newReset()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	generation, err := restored.Generation("conn-001")
	if err != nil || generation != 2 {
		t.Fatalf("restored generation = %d/%v, want 2", generation, err)
	}
	after, err := restored.Token("conn-001")
	if err != nil {
		t.Fatalf("restored token failed: %v", err)
	}
	if !bytes.Equal(before, after) {
		t.Fatalf("restored token = %x, want %x", after, before)
	}
	if !reflect.DeepEqual(restored.Stats(), s.Stats()) {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), s.Stats())
	}
	if err := restored.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if generation, err := restored.Generation("conn-001"); err != nil || generation != 2 {
		t.Fatalf("bad restore changed generation to %d/%v", generation, err)
	}
}
