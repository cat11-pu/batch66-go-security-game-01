package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sync"
)

// Errors reported while opening rooms, issuing join codes and occupying a
// room seat.
var (
	ErrInvalidConfig  = errors.New("invalid join code warden config")
	ErrInvalidRequest = errors.New("invalid join request")
	ErrRoomExists     = errors.New("room already exists")
	ErrRoomNotFound   = errors.New("room not found")
	ErrCodeUnknown    = errors.New("join code unknown")
	ErrBadCode        = errors.New("wrong join code")
	ErrCodeExhausted  = errors.New("join code attempts exhausted")
	ErrCodeExpired    = errors.New("join code expired")
	ErrCodeRetired    = errors.New("join code generation retired")
	ErrCodeBudget     = errors.New("active join code budget exceeded")
	ErrRoomFull       = errors.New("room is full")
	ErrBadSnapshot    = errors.New("malformed join code snapshot")
)

// WardenConfig carries the code lifetime, the attempt budget of one code and
// the number of codes that may stay active at once.
type WardenConfig struct {
	CodeTTLFrames  int
	AttemptBudget  int
	MaxActiveCodes int
}

// RoomInfo describes one room and its seat occupancy.
type RoomInfo struct {
	RoomID     string
	Seats      int
	Taken      int
	Generation int
}

// CodeState is the state of one join code.
type CodeState int

const (
	// CodeActive means the code can still occupy a seat.
	CodeActive CodeState = iota + 1
	// CodeExhausted means the wrong attempt budget ran out.
	CodeExhausted
	// CodeRetired means the host re-signed the room and this code is stale.
	CodeRetired
)

// JoinCode is one code issued by the host.
type JoinCode struct {
	Code            string
	RoomID          string
	Generation      int
	IssuedFrame     int
	ValidUntilFrame int
	AttemptsLeft    int
	State           CodeState
}

// JoinRequest is one attempt to occupy a room seat.
type JoinRequest struct {
	RequestID string
	RoomID    string
	Code      string
	MemberID  string
	Frame     int
}

// JoinResult is the seat occupied by one join request.
type JoinResult struct {
	RequestID  string
	RoomID     string
	MemberID   string
	Seat       int
	Generation int
	Frame      int
}

// WardenStats reports room and join code activity.
type WardenStats struct {
	Rooms        int
	SeatsTaken   int
	Joins        int
	BadAttempts  int
	Exhausted    int
	RetiredCodes int
	Codes        int
	Rejected     int
}

// roomState tracks one room, its generation and its seat occupancy.
type roomState struct {
	id         string
	seats      int
	generation int
	taken      map[int]string // seat number -> request ID
}

func (r *roomState) info() RoomInfo {
	return RoomInfo{
		RoomID:     r.id,
		Seats:      r.seats,
		Taken:      len(r.taken),
		Generation: r.generation,
	}
}

// codeRecord couples one join code with its issue sequence so the "current"
// code of a room is chosen deterministically.
type codeRecord struct {
	code JoinCode
	seq  int
}

// RoomJoinCodeWarden owns rooms, join code generations and seat occupancy.
type RoomJoinCodeWarden struct {
	cfg WardenConfig
	mu  sync.Mutex

	rooms       map[string]*roomState
	codes       map[string]*codeRecord
	joins       map[string]JoinResult
	seq         int
	badAttempts int
	rejected    int
}

// NewRoomJoinCodeWarden builds an empty warden with the given bounds.
func NewRoomJoinCodeWarden(cfg WardenConfig) *RoomJoinCodeWarden {
	return &RoomJoinCodeWarden{
		cfg:   cfg,
		rooms: make(map[string]*roomState),
		codes: make(map[string]*codeRecord),
		joins: make(map[string]JoinResult),
	}
}

// Config returns the bounds the warden was built with.
func (w *RoomJoinCodeWarden) Config() WardenConfig {
	return w.cfg
}

// OpenRoom registers one room with the given seat count.
func (w *RoomJoinCodeWarden) OpenRoom(roomID string, seats int) (RoomInfo, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.cfg.CodeTTLFrames <= 0 || w.cfg.AttemptBudget <= 0 || w.cfg.MaxActiveCodes <= 0 {
		return RoomInfo{}, ErrInvalidConfig
	}
	if roomID == "" || seats <= 0 {
		return RoomInfo{}, ErrInvalidRequest
	}
	if _, ok := w.rooms[roomID]; ok {
		return RoomInfo{}, ErrRoomExists
	}
	room := &roomState{
		id:         roomID,
		seats:      seats,
		generation: 1,
		taken:      make(map[int]string),
	}
	w.rooms[roomID] = room
	return room.info(), nil
}

// Room returns one room and its occupancy.
func (w *RoomJoinCodeWarden) Room(roomID string) (RoomInfo, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	room, ok := w.rooms[roomID]
	if !ok {
		return RoomInfo{}, false
	}
	return room.info(), true
}

// Resign advances the room generation and retires the codes of the old
// generation.
func (w *RoomJoinCodeWarden) Resign(roomID string) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	room, ok := w.rooms[roomID]
	if !ok {
		return 0, ErrRoomNotFound
	}
	room.generation++
	for _, rec := range w.codes {
		if rec.code.RoomID == roomID && rec.code.State == CodeActive {
			rec.code.State = CodeRetired
		}
	}
	return room.generation, nil
}

// IssueCode issues one join code for the current room generation.
func (w *RoomJoinCodeWarden) IssueCode(roomID string, frame int) (JoinCode, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	room, ok := w.rooms[roomID]
	if !ok {
		return JoinCode{}, ErrRoomNotFound
	}
	if frame < 0 {
		return JoinCode{}, ErrInvalidRequest
	}
	active := 0
	for _, rec := range w.codes {
		if rec.code.RoomID == roomID && rec.code.State == CodeActive {
			active++
		}
	}
	if active >= w.cfg.MaxActiveCodes {
		return JoinCode{}, ErrCodeBudget
	}
	w.seq++
	code := JoinCode{
		Code:            fmt.Sprintf("%s-g%d-%d", roomID, room.generation, w.seq),
		RoomID:          roomID,
		Generation:      room.generation,
		IssuedFrame:     frame,
		ValidUntilFrame: frame + w.cfg.CodeTTLFrames,
		AttemptsLeft:    w.cfg.AttemptBudget,
		State:           CodeActive,
	}
	w.codes[code.Code] = &codeRecord{code: code, seq: w.seq}
	return code, nil
}

// Join validates one code and occupies one seat.
func (w *RoomJoinCodeWarden) Join(req JoinRequest) (JoinResult, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if result, ok := w.joins[req.RequestID]; ok {
		return result, nil
	}
	room, ok := w.rooms[req.RoomID]
	if !ok {
		w.rejected++
		return JoinResult{}, ErrRoomNotFound
	}
	rec, ok := w.codes[req.Code]
	if !ok || rec.code.RoomID != req.RoomID {
		return JoinResult{}, w.wrongAttempt(room)
	}
	code := &rec.code
	if code.State == CodeRetired || code.Generation != room.generation {
		w.rejected++
		return JoinResult{}, ErrCodeRetired
	}
	if code.State == CodeExhausted {
		w.rejected++
		return JoinResult{}, ErrCodeExhausted
	}
	if req.Frame >= code.ValidUntilFrame {
		w.rejected++
		return JoinResult{}, ErrCodeExpired
	}
	if len(room.taken) >= room.seats {
		w.rejected++
		return JoinResult{}, ErrRoomFull
	}
	seat := 1
	for ; seat <= room.seats; seat++ {
		if _, used := room.taken[seat]; !used {
			break
		}
	}
	result := JoinResult{
		RequestID:  req.RequestID,
		RoomID:     req.RoomID,
		MemberID:   req.MemberID,
		Seat:       seat,
		Generation: room.generation,
		Frame:      req.Frame,
	}
	room.taken[seat] = req.RequestID
	w.joins[req.RequestID] = result
	return result, nil
}

// wrongAttempt charges one wrong code submission against the most recently
// issued active code of the room's current generation.
func (w *RoomJoinCodeWarden) wrongAttempt(room *roomState) error {
	var current *codeRecord
	for _, rec := range w.codes {
		if rec.code.RoomID != room.id || rec.code.State != CodeActive || rec.code.Generation != room.generation {
			continue
		}
		if current == nil || rec.seq > current.seq {
			current = rec
		}
	}
	w.rejected++
	if current == nil {
		return ErrCodeUnknown
	}
	w.badAttempts++
	current.code.AttemptsLeft--
	if current.code.AttemptsLeft <= 0 {
		current.code.AttemptsLeft = 0
		current.code.State = CodeExhausted
		return ErrCodeExhausted
	}
	return ErrBadCode
}

// LookupCode returns one issued code.
func (w *RoomJoinCodeWarden) LookupCode(code string) (JoinCode, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	rec, ok := w.codes[code]
	if !ok {
		return JoinCode{}, false
	}
	return rec.code, true
}

// LookupJoin returns the first successful seat of one join request.
func (w *RoomJoinCodeWarden) LookupJoin(requestID string) (JoinResult, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	result, ok := w.joins[requestID]
	return result, ok
}

// Stats reports room, seat and code counters.
func (w *RoomJoinCodeWarden) Stats() WardenStats {
	w.mu.Lock()
	defer w.mu.Unlock()
	stats := WardenStats{
		Rooms:       len(w.rooms),
		Joins:       len(w.joins),
		Codes:       len(w.codes),
		BadAttempts: w.badAttempts,
		Rejected:    w.rejected,
	}
	for _, room := range w.rooms {
		stats.SeatsTaken += len(room.taken)
	}
	for _, rec := range w.codes {
		switch rec.code.State {
		case CodeExhausted:
			stats.Exhausted++
		case CodeRetired:
			stats.RetiredCodes++
		}
	}
	return stats
}

// snapshotRoom is the serialized form of one room.
type snapshotRoom struct {
	RoomID     string         `json:"room_id"`
	Seats      int            `json:"seats"`
	Generation int            `json:"generation"`
	Taken      map[int]string `json:"taken"`
}

// snapshotCode is the serialized form of one join code.
type snapshotCode struct {
	JoinCode
	Seq int `json:"seq"`
}

// wardenSnapshot is the serialized form of the whole warden state.
type wardenSnapshot struct {
	Rooms       []snapshotRoom `json:"rooms"`
	Codes       []snapshotCode `json:"codes"`
	Joins       []JoinResult   `json:"joins"`
	Seq         int            `json:"seq"`
	BadAttempts int            `json:"bad_attempts"`
	Rejected    int            `json:"rejected"`
}

// Snapshot exports rooms, codes, seat occupancy and counters.
func (w *RoomJoinCodeWarden) Snapshot() ([]byte, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	snap := wardenSnapshot{
		Rooms:       make([]snapshotRoom, 0, len(w.rooms)),
		Codes:       make([]snapshotCode, 0, len(w.codes)),
		Joins:       make([]JoinResult, 0, len(w.joins)),
		Seq:         w.seq,
		BadAttempts: w.badAttempts,
		Rejected:    w.rejected,
	}
	for _, room := range w.rooms {
		taken := make(map[int]string, len(room.taken))
		for seat, requestID := range room.taken {
			taken[seat] = requestID
		}
		snap.Rooms = append(snap.Rooms, snapshotRoom{
			RoomID:     room.id,
			Seats:      room.seats,
			Generation: room.generation,
			Taken:      taken,
		})
	}
	for _, rec := range w.codes {
		snap.Codes = append(snap.Codes, snapshotCode{JoinCode: rec.code, Seq: rec.seq})
	}
	for _, result := range w.joins {
		snap.Joins = append(snap.Joins, result)
	}
	return json.Marshal(snap)
}

// Restore replaces the whole warden state from a snapshot.
func (w *RoomJoinCodeWarden) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}
	var snap wardenSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if snap.Seq < 0 || snap.BadAttempts < 0 || snap.Rejected < 0 {
		return ErrBadSnapshot
	}
	rooms := make(map[string]*roomState, len(snap.Rooms))
	for _, sr := range snap.Rooms {
		if sr.RoomID == "" || sr.Seats <= 0 || sr.Generation <= 0 {
			return ErrBadSnapshot
		}
		if _, dup := rooms[sr.RoomID]; dup {
			return ErrBadSnapshot
		}
		taken := make(map[int]string, len(sr.Taken))
		for seat, requestID := range sr.Taken {
			if seat < 1 || seat > sr.Seats || requestID == "" {
				return ErrBadSnapshot
			}
			taken[seat] = requestID
		}
		rooms[sr.RoomID] = &roomState{
			id:         sr.RoomID,
			seats:      sr.Seats,
			generation: sr.Generation,
			taken:      taken,
		}
	}
	codes := make(map[string]*codeRecord, len(snap.Codes))
	maxSeq := 0
	for _, sc := range snap.Codes {
		code := sc.JoinCode
		if code.Code == "" || sc.Seq < 0 {
			return ErrBadSnapshot
		}
		if _, dup := codes[code.Code]; dup {
			return ErrBadSnapshot
		}
		room, ok := rooms[code.RoomID]
		if !ok {
			return ErrBadSnapshot
		}
		if code.Generation < 1 || code.Generation > room.generation ||
			code.IssuedFrame < 0 || code.ValidUntilFrame < code.IssuedFrame ||
			code.AttemptsLeft < 0 {
			return ErrBadSnapshot
		}
		if code.State != CodeActive && code.State != CodeExhausted && code.State != CodeRetired {
			return ErrBadSnapshot
		}
		codes[code.Code] = &codeRecord{code: code, seq: sc.Seq}
		if sc.Seq > maxSeq {
			maxSeq = sc.Seq
		}
	}
	joins := make(map[string]JoinResult, len(snap.Joins))
	for _, result := range snap.Joins {
		if result.RequestID == "" {
			return ErrBadSnapshot
		}
		if _, dup := joins[result.RequestID]; dup {
			return ErrBadSnapshot
		}
		room, ok := rooms[result.RoomID]
		if !ok || result.Seat < 1 || result.Seat > room.seats {
			return ErrBadSnapshot
		}
		if room.taken[result.Seat] != result.RequestID {
			return ErrBadSnapshot
		}
		joins[result.RequestID] = result
	}
	for _, room := range rooms {
		for seat, requestID := range room.taken {
			result, ok := joins[requestID]
			if !ok || result.Seat != seat || result.RoomID != room.id {
				return ErrBadSnapshot
			}
		}
	}
	seq := snap.Seq
	if maxSeq > seq {
		seq = maxSeq
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.rooms = rooms
	w.codes = codes
	w.joins = joins
	w.seq = seq
	w.badAttempts = snap.BadAttempts
	w.rejected = snap.Rejected
	return nil
}
