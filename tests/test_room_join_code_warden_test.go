package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch66-go-game-dev-14"
)

func newWarden() *impl.RoomJoinCodeWarden {
	return impl.NewRoomJoinCodeWarden(impl.WardenConfig{
		CodeTTLFrames:  10,
		AttemptBudget:  3,
		MaxActiveCodes: 2,
	})
}

func newWardenWithAttempts(attempts int) *impl.RoomJoinCodeWarden {
	return impl.NewRoomJoinCodeWarden(impl.WardenConfig{
		CodeTTLFrames:  10,
		AttemptBudget:  attempts,
		MaxActiveCodes: 2,
	})
}

func mustOpenRoom(t *testing.T, w *impl.RoomJoinCodeWarden, roomID string, seats int) impl.RoomInfo {
	t.Helper()
	info, err := w.OpenRoom(roomID, seats)
	if err != nil {
		t.Fatalf("OpenRoom(%q, %d) failed: %v", roomID, seats, err)
	}
	return info
}

func mustIssueCode(t *testing.T, w *impl.RoomJoinCodeWarden, roomID string, frame int) impl.JoinCode {
	t.Helper()
	code, err := w.IssueCode(roomID, frame)
	if err != nil {
		t.Fatalf("IssueCode(%q, %d) failed: %v", roomID, frame, err)
	}
	return code
}

func joinRequest(requestID, roomID, code, memberID string, frame int) impl.JoinRequest {
	return impl.JoinRequest{
		RequestID: requestID,
		RoomID:    roomID,
		Code:      code,
		MemberID:  memberID,
		Frame:     frame,
	}
}

func mustJoin(t *testing.T, w *impl.RoomJoinCodeWarden, req impl.JoinRequest) impl.JoinResult {
	t.Helper()
	result, err := w.Join(req)
	if err != nil {
		t.Fatalf("Join(%q) failed: %v", req.RequestID, err)
	}
	return result
}

func TestWardenConfigValidation(t *testing.T) {
	badConfigs := []impl.WardenConfig{
		{CodeTTLFrames: 0, AttemptBudget: 3, MaxActiveCodes: 2},
		{CodeTTLFrames: 10, AttemptBudget: 0, MaxActiveCodes: 2},
		{CodeTTLFrames: 10, AttemptBudget: 3, MaxActiveCodes: 0},
	}
	for i, cfg := range badConfigs {
		w := impl.NewRoomJoinCodeWarden(cfg)
		if _, err := w.OpenRoom("room-a", 2); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("config case %d error = %v, want ErrInvalidConfig", i, err)
		}
	}
	good := newWarden()
	if cfg := good.Config(); cfg.CodeTTLFrames != 10 || cfg.AttemptBudget != 3 || cfg.MaxActiveCodes != 2 {
		t.Fatalf("Config = %+v, want the constructor bounds", cfg)
	}
}

func TestOpenRoomValidation(t *testing.T) {
	w := newWarden()
	if _, err := w.OpenRoom("", 2); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank room error = %v, want ErrInvalidRequest", err)
	}
	if _, err := w.OpenRoom("room-a", 0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero seat error = %v, want ErrInvalidRequest", err)
	}
	info := mustOpenRoom(t, w, "room-a", 2)
	if info.RoomID != "room-a" || info.Seats != 2 || info.Taken != 0 || info.Generation != 1 {
		t.Fatalf("room = %+v, want room-a with two seats at generation 1", info)
	}
	if _, err := w.OpenRoom("room-a", 3); !errors.Is(err, impl.ErrRoomExists) {
		t.Fatalf("duplicate room error = %v, want ErrRoomExists", err)
	}
	if _, ok := w.Room("room-ghost"); ok {
		t.Fatal("unknown room was found")
	}
}

func TestIssueCodeValidation(t *testing.T) {
	w := newWarden()
	if _, err := w.IssueCode("room-ghost", 0); !errors.Is(err, impl.ErrRoomNotFound) {
		t.Fatalf("unknown room code error = %v, want ErrRoomNotFound", err)
	}
	mustOpenRoom(t, w, "room-a", 2)
	if _, err := w.IssueCode("room-a", -1); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative issue frame error = %v, want ErrInvalidRequest", err)
	}
}

func TestIssueCodeFieldsAndLookup(t *testing.T) {
	w := newWarden()
	mustOpenRoom(t, w, "room-a", 3)
	code := mustIssueCode(t, w, "room-a", 5)
	if code.Code == "" {
		t.Fatal("issued code is empty")
	}
	if code.RoomID != "room-a" || code.Generation != 1 || code.IssuedFrame != 5 {
		t.Fatalf("code = %+v, want room-a generation 1 issued at 5", code)
	}
	if code.ValidUntilFrame != 15 || code.AttemptsLeft != 3 || code.State != impl.CodeActive {
		t.Fatalf("code bounds = %+v, want validity to 15 with three attempts", code)
	}
	if got, ok := w.LookupCode(code.Code); !ok || got != code {
		t.Fatalf("LookupCode = %+v/%v, want the issued code", got, ok)
	}
	if _, ok := w.LookupCode("code-ghost"); ok {
		t.Fatal("unknown code was found")
	}
}

func TestIssueCodeBudget(t *testing.T) {
	w := newWarden()
	mustOpenRoom(t, w, "room-a", 3)
	mustIssueCode(t, w, "room-a", 0)
	mustIssueCode(t, w, "room-a", 1)
	if _, err := w.IssueCode("room-a", 2); !errors.Is(err, impl.ErrCodeBudget) {
		t.Fatalf("third code error = %v, want ErrCodeBudget", err)
	}
	if stats := w.Stats(); stats.Codes != 2 {
		t.Fatalf("issued codes = %d, want 2", stats.Codes)
	}
}

func TestJoinAssignsLowestSeat(t *testing.T) {
	w := newWarden()
	mustOpenRoom(t, w, "room-a", 3)
	code := mustIssueCode(t, w, "room-a", 0)
	first := mustJoin(t, w, joinRequest("request-1", "room-a", code.Code, "member-a", 1))
	if first.Seat != 1 || first.Generation != 1 || first.Frame != 1 {
		t.Fatalf("first join = %+v, want seat 1 at generation 1", first)
	}
	second := mustJoin(t, w, joinRequest("request-2", "room-a", code.Code, "member-b", 2))
	if second.Seat != 2 || second.Generation != 1 {
		t.Fatalf("second join = %+v, want seat 2 at generation 1", second)
	}
	room, ok := w.Room("room-a")
	if !ok || room.Taken != 2 {
		t.Fatalf("room = %+v/%v, want two taken seats", room, ok)
	}
	if got, ok := w.LookupJoin("request-1"); !ok || got != first {
		t.Fatalf("LookupJoin = %+v/%v, want the first seat", got, ok)
	}
}

func TestJoinWrongCodeConsumesAttempt(t *testing.T) {
	w := newWarden()
	mustOpenRoom(t, w, "room-a", 3)
	code := mustIssueCode(t, w, "room-a", 0)
	if _, err := w.Join(joinRequest("request-1", "room-a", "wrong-code", "member-a", 1)); !errors.Is(err, impl.ErrBadCode) {
		t.Fatalf("wrong code error = %v, want ErrBadCode", err)
	}
	got, ok := w.LookupCode(code.Code)
	if !ok || got.AttemptsLeft != 2 || got.State != impl.CodeActive {
		t.Fatalf("code after wrong attempt = %+v/%v, want two attempts left", got, ok)
	}
	if stats := w.Stats(); stats.BadAttempts != 1 {
		t.Fatalf("bad attempts = %d, want 1", stats.BadAttempts)
	}
}

func TestJoinExhaustsCode(t *testing.T) {
	w := newWardenWithAttempts(2)
	mustOpenRoom(t, w, "room-a", 3)
	code := mustIssueCode(t, w, "room-a", 0)
	if _, err := w.Join(joinRequest("request-1", "room-a", "wrong-code", "member-a", 1)); !errors.Is(err, impl.ErrBadCode) {
		t.Fatalf("first wrong attempt error = %v, want ErrBadCode", err)
	}
	if _, err := w.Join(joinRequest("request-2", "room-a", "wrong-code", "member-b", 2)); !errors.Is(err, impl.ErrCodeExhausted) {
		t.Fatalf("second wrong attempt error = %v, want ErrCodeExhausted", err)
	}
	got, ok := w.LookupCode(code.Code)
	if !ok || got.AttemptsLeft != 0 || got.State != impl.CodeExhausted {
		t.Fatalf("exhausted code = %+v/%v, want zero attempts and exhausted", got, ok)
	}
	if _, err := w.Join(joinRequest("request-3", "room-a", code.Code, "member-c", 3)); !errors.Is(err, impl.ErrCodeExhausted) {
		t.Fatalf("correct code after exhaustion error = %v, want ErrCodeExhausted", err)
	}
	stats := w.Stats()
	if stats.BadAttempts != 2 || stats.Exhausted != 1 || stats.SeatsTaken != 0 {
		t.Fatalf("stats = %+v, want two bad attempts and one exhausted code", stats)
	}
}

func TestJoinExpiredCode(t *testing.T) {
	w := newWarden()
	mustOpenRoom(t, w, "room-a", 3)
	code := mustIssueCode(t, w, "room-a", 0)
	if _, err := w.Join(joinRequest("request-1", "room-a", code.Code, "member-a", 11)); !errors.Is(err, impl.ErrCodeExpired) {
		t.Fatalf("expired join error = %v, want ErrCodeExpired", err)
	}
	got, ok := w.LookupCode(code.Code)
	if !ok || got.AttemptsLeft != 3 || got.State != impl.CodeActive {
		t.Fatalf("code after expiry = %+v/%v, want unchanged attempts", got, ok)
	}
	room, _ := w.Room("room-a")
	if room.Taken != 0 {
		t.Fatalf("taken after expired join = %d, want 0", room.Taken)
	}
}

func TestJoinUnknownRoomOrCode(t *testing.T) {
	w := newWarden()
	if _, err := w.Join(joinRequest("request-1", "room-ghost", "code", "member-a", 1)); !errors.Is(err, impl.ErrRoomNotFound) {
		t.Fatalf("unknown room join error = %v, want ErrRoomNotFound", err)
	}
	mustOpenRoom(t, w, "room-a", 2)
	if _, err := w.Join(joinRequest("request-2", "room-a", "code", "member-a", 1)); !errors.Is(err, impl.ErrCodeUnknown) {
		t.Fatalf("no active code error = %v, want ErrCodeUnknown", err)
	}
}

func TestResignRetiresOldCode(t *testing.T) {
	w := newWarden()
	mustOpenRoom(t, w, "room-a", 4)
	old := mustIssueCode(t, w, "room-a", 0)
	mustJoin(t, w, joinRequest("request-1", "room-a", old.Code, "member-a", 1))
	generation, err := w.Resign("room-a")
	if err != nil || generation != 2 {
		t.Fatalf("Resign = %d/%v, want generation 2", generation, err)
	}
	got, ok := w.LookupCode(old.Code)
	if !ok || got.State != impl.CodeRetired {
		t.Fatalf("old code after resign = %+v/%v, want retired", got, ok)
	}
	if _, err := w.Join(joinRequest("request-2", "room-a", old.Code, "member-b", 2)); !errors.Is(err, impl.ErrCodeRetired) {
		t.Fatalf("old code join error = %v, want ErrCodeRetired", err)
	}
	fresh := mustIssueCode(t, w, "room-a", 2)
	if fresh.Generation != 2 {
		t.Fatalf("fresh code = %+v, want generation 2", fresh)
	}
	result := mustJoin(t, w, joinRequest("request-3", "room-a", fresh.Code, "member-c", 3))
	if result.Generation != 2 {
		t.Fatalf("fresh join = %+v, want generation 2", result)
	}
	if stats := w.Stats(); stats.RetiredCodes != 1 {
		t.Fatalf("retired codes = %d, want 1", stats.RetiredCodes)
	}
}

func TestJoinRoomFull(t *testing.T) {
	w := newWarden()
	mustOpenRoom(t, w, "room-a", 1)
	code := mustIssueCode(t, w, "room-a", 0)
	mustJoin(t, w, joinRequest("request-1", "room-a", code.Code, "member-a", 1))
	if _, err := w.Join(joinRequest("request-2", "room-a", code.Code, "member-b", 2)); !errors.Is(err, impl.ErrRoomFull) {
		t.Fatalf("full room error = %v, want ErrRoomFull", err)
	}
	room, _ := w.Room("room-a")
	if room.Taken != 1 {
		t.Fatalf("taken = %d, want 1", room.Taken)
	}
	if _, ok := w.LookupJoin("request-2"); ok {
		t.Fatal("rejected join was recorded")
	}
}

func TestStatsCounters(t *testing.T) {
	w := newWarden()
	mustOpenRoom(t, w, "room-a", 3)
	code := mustIssueCode(t, w, "room-a", 0)
	mustJoin(t, w, joinRequest("request-1", "room-a", code.Code, "member-a", 1))
	if _, err := w.Join(joinRequest("request-2", "room-a", "wrong-code", "member-b", 2)); !errors.Is(err, impl.ErrBadCode) {
		t.Fatalf("wrong code error = %v, want ErrBadCode", err)
	}
	if _, err := w.Join(joinRequest("request-3", "room-ghost", code.Code, "member-c", 3)); !errors.Is(err, impl.ErrRoomNotFound) {
		t.Fatalf("unknown room error = %v, want ErrRoomNotFound", err)
	}
	stats := w.Stats()
	if stats.Rooms != 1 || stats.SeatsTaken != 1 || stats.Joins != 1 {
		t.Fatalf("stats = %+v, want one room, one seat and one join", stats)
	}
	if stats.BadAttempts != 1 || stats.Exhausted != 0 || stats.Codes != 1 || stats.RetiredCodes != 0 {
		t.Fatalf("code stats = %+v, want one bad attempt and one issued code", stats)
	}
}

func TestSnapshotRestorePreservesWarden(t *testing.T) {
	w := newWarden()
	mustOpenRoom(t, w, "room-a", 4)
	code := mustIssueCode(t, w, "room-a", 0)
	first := mustJoin(t, w, joinRequest("request-1", "room-a", code.Code, "member-a", 1))
	data, err := w.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newWarden()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	room, ok := restored.Room("room-a")
	if !ok || room.Taken != 1 || room.Generation != 1 {
		t.Fatalf("restored room = %+v/%v, want one taken seat at generation 1", room, ok)
	}
	got, ok := restored.LookupCode(code.Code)
	if !ok || got.AttemptsLeft != 3 {
		t.Fatalf("restored code = %+v/%v, want three attempts left", got, ok)
	}
	if cached, ok := restored.LookupJoin("request-1"); !ok || cached.Seat != first.Seat {
		t.Fatalf("restored join = %+v/%v, want the first seat", cached, ok)
	}
	second := mustJoin(t, restored, joinRequest("request-2", "room-a", code.Code, "member-b", 2))
	if second.Seat != 2 {
		t.Fatalf("second restored join = %+v, want seat 2", second)
	}
	if err := restored.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	room, _ = restored.Room("room-a")
	if room.Taken != 2 {
		t.Fatalf("taken after bad restore = %d, want the previous occupancy", room.Taken)
	}
}

func TestConcurrentJoinUniqueSeats(t *testing.T) {
	w := newWarden()
	mustOpenRoom(t, w, "room-a", 5)
	code := mustIssueCode(t, w, "room-a", 0)
	const workers = 20
	var wg sync.WaitGroup
	seats := make(chan int, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		requestID := fmt.Sprintf("request-%02d", i)
		memberID := fmt.Sprintf("member-%02d", i)
		wg.Add(1)
		go func() {
			defer wg.Done()
			result, err := w.Join(joinRequest(requestID, "room-a", code.Code, memberID, 1))
			if err != nil {
				errs <- err
				return
			}
			seats <- result.Seat
		}()
	}
	wg.Wait()
	close(seats)
	close(errs)
	full := 0
	for err := range errs {
		if !errors.Is(err, impl.ErrRoomFull) {
			t.Fatalf("concurrent join error = %v, want nil or ErrRoomFull", err)
		}
		full++
	}
	seen := make(map[int]bool)
	for seat := range seats {
		if seat < 1 || seat > 5 {
			t.Fatalf("seat = %d, want a seat between 1 and 5", seat)
		}
		if seen[seat] {
			t.Fatalf("seat %d was handed out twice", seat)
		}
		seen[seat] = true
	}
	if len(seen) != 5 || full != workers-5 {
		t.Fatalf("seats = %d and full = %d, want 5 seats and %d full rejections", len(seen), full, workers-5)
	}
	if stats := w.Stats(); stats.Joins != 5 || stats.SeatsTaken != 5 {
		t.Fatalf("stats = %+v, want five joins and five taken seats", stats)
	}
}
