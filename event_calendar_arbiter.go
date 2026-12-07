package task

import (
	"errors"
	"sync"
	"time"
)

// errNotImplemented marks behaviour that still has to be supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported while scheduling, cancelling and advancing events.
var (
	ErrInvalidRequest = errors.New("invalid request")
	ErrOverlapBudget  = errors.New("overlap budget exceeded")
	ErrEventNotFound  = errors.New("event not found")
	ErrEventStarted   = errors.New("event already started")
	ErrEventCancelled = errors.New("event already cancelled")
	ErrBadSnapshot    = errors.New("malformed calendar snapshot")
)

// EventState is the position of one scheduled event.
type EventState string

const (
	StateEventScheduled EventState = "scheduled"
	StateEventPreview   EventState = "preview"
	StateEventRunning   EventState = "running"
	StateEventEnded     EventState = "ended"
	StateEventCancelled EventState = "cancelled"
)

// EventRequest describes one event submitted by the content pipeline. Start
// and End are absolute instants; OffsetMinutes only drives local rendering.
type EventRequest struct {
	ID            string
	Type          string
	Start         time.Time
	End           time.Time
	OffsetMinutes int
}

// EventSchedule is the stored form of one accepted event.
type EventSchedule struct {
	ID            string
	Type          string
	Start         time.Time
	End           time.Time
	OffsetMinutes int
	PreviewStart  time.Time
	PreviewFrames int
	State         EventState
}

// EventTransition records one forward state change produced by Tick.
type EventTransition struct {
	ID   string
	From EventState
	To   EventState
	At   time.Time
}

// CalendarConfig bounds the overlap count, the preview length in frames, the
// frame slot and the duration of one event.
type CalendarConfig struct {
	MaxOverlapPerType int
	PreviewFrames     int
	FrameDuration     time.Duration
	MaxDuration       time.Duration
}

// CalendarStats reports how many events sit in each state.
type CalendarStats struct {
	Scheduled   int
	Preview     int
	Running     int
	Ended       int
	Cancelled   int
	Transitions int
}

// EventCalendarArbiter owns scheduled events, their overlap budget and the
// preview/start/end boundaries evaluated on the module clock.
type EventCalendarArbiter struct {
	cfg CalendarConfig
	now time.Time
	mu  sync.Mutex
}

// NewEventCalendarArbiter builds an empty arbiter with the given limits.
func NewEventCalendarArbiter(cfg CalendarConfig) *EventCalendarArbiter {
	return &EventCalendarArbiter{cfg: cfg}
}

// Config returns the limits the arbiter was built with.
func (a *EventCalendarArbiter) Config() CalendarConfig {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cfg
}

// SetNow moves the module clock used for every boundary decision.
func (a *EventCalendarArbiter) SetNow(now time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.now = now
}

// Schedule validates one event, reserves its overlap budget and stores it.
func (a *EventCalendarArbiter) Schedule(req EventRequest) (EventSchedule, error) {
	return EventSchedule{}, errNotImplemented
}

// Cancel moves an event that has not started into the cancelled state.
func (a *EventCalendarArbiter) Cancel(id string) (EventSchedule, error) {
	return EventSchedule{}, errNotImplemented
}

// Tick advances every stored event at most one step and reports the
// transitions that happened, ordered by event identifier.
func (a *EventCalendarArbiter) Tick() []EventTransition {
	return nil
}

// Lookup returns one stored event.
func (a *EventCalendarArbiter) Lookup(id string) (EventSchedule, bool) {
	return EventSchedule{}, false
}

// LocalTime renders the start instant in the offset declared by the event.
func (a *EventCalendarArbiter) LocalTime(id string) (time.Time, error) {
	return time.Time{}, errNotImplemented
}

// OverlapAt counts events of one type running at the given instant.
func (a *EventCalendarArbiter) OverlapAt(eventType string, at time.Time) int {
	return 0
}

// ActiveAt lists events running at the given instant, ordered by identifier.
func (a *EventCalendarArbiter) ActiveAt(at time.Time) []EventSchedule {
	return nil
}

// SetPreviewFrames replaces the preview length used by later schedules.
func (a *EventCalendarArbiter) SetPreviewFrames(frames int) error {
	return errNotImplemented
}

// Snapshot exports the schedule table, states, clock and transition count.
func (a *EventCalendarArbiter) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole arbiter state from a snapshot produced by
// Snapshot.
func (a *EventCalendarArbiter) Restore(data []byte) error {
	return errNotImplemented
}

// Stats reports event counts per state and the transition count.
func (a *EventCalendarArbiter) Stats() CalendarStats {
	return CalendarStats{}
}

// Reset drops every event and resets the transition count; limits stay.
func (a *EventCalendarArbiter) Reset() error {
	return errNotImplemented
}
