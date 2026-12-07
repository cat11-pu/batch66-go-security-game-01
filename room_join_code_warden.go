package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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

// RoomJoinCodeWarden owns rooms, join code generations and seat occupancy.
type RoomJoinCodeWarden struct {
	cfg WardenConfig
	mu  sync.Mutex
}

// NewRoomJoinCodeWarden builds an empty warden with the given bounds.
func NewRoomJoinCodeWarden(cfg WardenConfig) *RoomJoinCodeWarden {
	return &RoomJoinCodeWarden{cfg: cfg}
}

// Config returns the bounds the warden was built with.
func (w *RoomJoinCodeWarden) Config() WardenConfig {
	return w.cfg
}

// OpenRoom registers one room with the given seat count.
func (w *RoomJoinCodeWarden) OpenRoom(roomID string, seats int) (RoomInfo, error) {
	return RoomInfo{}, errNotImplemented
}

// Room returns one room and its occupancy.
func (w *RoomJoinCodeWarden) Room(roomID string) (RoomInfo, bool) {
	return RoomInfo{}, false
}

// Resign advances the room generation and retires the codes of the old
// generation.
func (w *RoomJoinCodeWarden) Resign(roomID string) (int, error) {
	return 0, errNotImplemented
}

// IssueCode issues one join code for the current room generation.
func (w *RoomJoinCodeWarden) IssueCode(roomID string, frame int) (JoinCode, error) {
	return JoinCode{}, errNotImplemented
}

// Join validates one code and occupies one seat.
func (w *RoomJoinCodeWarden) Join(req JoinRequest) (JoinResult, error) {
	return JoinResult{}, errNotImplemented
}

// LookupCode returns one issued code.
func (w *RoomJoinCodeWarden) LookupCode(code string) (JoinCode, bool) {
	return JoinCode{}, false
}

// LookupJoin returns the first successful seat of one join request.
func (w *RoomJoinCodeWarden) LookupJoin(requestID string) (JoinResult, bool) {
	return JoinResult{}, false
}

// Stats reports room, seat and code counters.
func (w *RoomJoinCodeWarden) Stats() WardenStats {
	return WardenStats{}
}

// Snapshot exports rooms, codes, seat occupancy and counters.
func (w *RoomJoinCodeWarden) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole warden state from a snapshot.
func (w *RoomJoinCodeWarden) Restore(data []byte) error {
	return errNotImplemented
}
