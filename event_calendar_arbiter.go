package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"strings"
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

const (
	calendarSnapshotFormat = "gsb/event-calendar-arbiter/v1"
	// UTC offsets range from UTC-12:00 through UTC+14:00 in the IANA
	// time-zone database. The extra bounds reject values such as 2000.
	minimumOffsetMinutes = -12 * 60
	maximumOffsetMinutes = 14 * 60
)

type calendarSnapshot struct {
	Format      string          `json:"format"`
	Config      CalendarConfig  `json:"config"`
	Now         time.Time       `json:"now"`
	Transitions int             `json:"transitions"`
	Events      []EventSchedule `json:"events"`
}

// EventCalendarArbiter owns scheduled events, their overlap budget and the
// preview/start/end boundaries evaluated on the module clock.
type EventCalendarArbiter struct {
	cfg         CalendarConfig
	now         time.Time
	mu          sync.Mutex
	events      map[string]EventSchedule
	transitions int
}

// NewEventCalendarArbiter builds an empty arbiter with the given limits.
func NewEventCalendarArbiter(cfg CalendarConfig) *EventCalendarArbiter {
	return &EventCalendarArbiter{
		cfg:    cfg,
		events: make(map[string]EventSchedule),
	}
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
	a.mu.Lock()
	defer a.mu.Unlock()

	if existing, ok := a.events[req.ID]; ok {
		return existing, nil
	}
	if err := validateRequest(req, a.cfg); err != nil {
		return EventSchedule{}, err
	}
	if a.overlapWithCandidate(req) > a.cfg.MaxOverlapPerType {
		return EventSchedule{}, ErrOverlapBudget
	}

	previewStart, err := previewStartFor(req.Start, a.cfg.PreviewFrames, a.cfg.FrameDuration)
	if err != nil {
		return EventSchedule{}, ErrInvalidRequest
	}
	event := EventSchedule{
		ID:            req.ID,
		Type:          req.Type,
		Start:         req.Start,
		End:           req.End,
		OffsetMinutes: req.OffsetMinutes,
		PreviewStart:  previewStart,
		PreviewFrames: a.cfg.PreviewFrames,
		State:         StateEventScheduled,
	}
	a.events[event.ID] = event
	return event, nil
}

// Cancel moves an event that has not started into the cancelled state.
func (a *EventCalendarArbiter) Cancel(id string) (EventSchedule, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	event, ok := a.events[id]
	if !ok {
		return EventSchedule{}, ErrEventNotFound
	}
	switch event.State {
	case StateEventCancelled:
		return event, ErrEventCancelled
	case StateEventRunning, StateEventEnded:
		return event, ErrEventStarted
	}
	if !a.now.Before(event.Start) {
		return event, ErrEventStarted
	}

	event.State = StateEventCancelled
	a.events[id] = event
	return event, nil
}

// Tick advances every stored event at most one step and reports the
// transitions that happened, ordered by event identifier.
func (a *EventCalendarArbiter) Tick() []EventTransition {
	a.mu.Lock()
	defer a.mu.Unlock()

	ids := make([]string, 0, len(a.events))
	for id := range a.events {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	transitions := make([]EventTransition, 0, len(ids))
	for _, id := range ids {
		event := a.events[id]
		next, at, ok := nextEventState(event, a.now)
		if !ok || next == event.State {
			continue
		}
		transitions = append(transitions, EventTransition{
			ID:   id,
			From: event.State,
			To:   next,
			At:   at,
		})
		event.State = next
		a.events[id] = event
		a.transitions++
	}
	return transitions
}

// Lookup returns one stored event.
func (a *EventCalendarArbiter) Lookup(id string) (EventSchedule, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	event, ok := a.events[id]
	return event, ok
}

// LocalTime renders the start instant in the offset declared by the event.
func (a *EventCalendarArbiter) LocalTime(id string) (time.Time, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	event, ok := a.events[id]
	if !ok {
		return time.Time{}, ErrEventNotFound
	}
	zone := time.FixedZone("", event.OffsetMinutes*60)
	return event.Start.In(zone), nil
}

// OverlapAt counts events of one type running at the given instant.
func (a *EventCalendarArbiter) OverlapAt(eventType string, at time.Time) int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.overlapAtLocked(eventType, at)
}

// ActiveAt lists events running at the given instant, ordered by identifier.
func (a *EventCalendarArbiter) ActiveAt(at time.Time) []EventSchedule {
	a.mu.Lock()
	defer a.mu.Unlock()

	active := make([]EventSchedule, 0)
	for _, event := range a.events {
		if event.State == StateEventCancelled {
			continue
		}
		if eventIsActiveAt(event, at) {
			active = append(active, event)
		}
	}
	sort.Slice(active, func(i, j int) bool { return active[i].ID < active[j].ID })
	return active
}

// SetPreviewFrames replaces the preview length used by later schedules.
func (a *EventCalendarArbiter) SetPreviewFrames(frames int) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if frames < 0 || !previewDurationFits(frames, a.cfg.FrameDuration) {
		return ErrInvalidRequest
	}
	a.cfg.PreviewFrames = frames
	return nil
}

// Snapshot exports the schedule table, states, clock and transition count.
func (a *EventCalendarArbiter) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	events := make([]EventSchedule, 0, len(a.events))
	for _, event := range a.events {
		events = append(events, event)
	}
	sort.Slice(events, func(i, j int) bool { return events[i].ID < events[j].ID })

	data, err := json.Marshal(calendarSnapshot{
		Format:      calendarSnapshotFormat,
		Config:      a.cfg,
		Now:         a.now,
		Transitions: a.transitions,
		Events:      events,
	})
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the whole arbiter state from a snapshot produced by
// Snapshot.
func (a *EventCalendarArbiter) Restore(data []byte) error {
	if len(bytes.TrimSpace(data)) == 0 {
		return ErrBadSnapshot
	}

	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var snapshot calendarSnapshot
	if err := decoder.Decode(&snapshot); err != nil {
		return ErrBadSnapshot
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return ErrBadSnapshot
	}
	if snapshot.Format != calendarSnapshotFormat {
		return ErrBadSnapshot
	}
	if err := validateSnapshot(snapshot); err != nil {
		return ErrBadSnapshot
	}

	events := make(map[string]EventSchedule, len(snapshot.Events))
	for _, event := range snapshot.Events {
		events[event.ID] = event
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	a.cfg = snapshot.Config
	a.now = snapshot.Now
	a.transitions = snapshot.Transitions
	a.events = events
	return nil
}

// Stats reports event counts per state and the transition count.
func (a *EventCalendarArbiter) Stats() CalendarStats {
	a.mu.Lock()
	defer a.mu.Unlock()

	var stats CalendarStats
	for _, event := range a.events {
		switch event.State {
		case StateEventScheduled:
			stats.Scheduled++
		case StateEventPreview:
			stats.Preview++
		case StateEventRunning:
			stats.Running++
		case StateEventEnded:
			stats.Ended++
		case StateEventCancelled:
			stats.Cancelled++
		}
	}
	stats.Transitions = a.transitions
	return stats
}

// Reset drops every event and resets the transition count; limits stay.
func (a *EventCalendarArbiter) Reset() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.events = make(map[string]EventSchedule)
	a.transitions = 0
	return nil
}

func validateRequest(req EventRequest, cfg CalendarConfig) error {
	if strings.TrimSpace(req.ID) == "" || strings.TrimSpace(req.Type) == "" {
		return ErrInvalidRequest
	}
	if req.OffsetMinutes < minimumOffsetMinutes || req.OffsetMinutes > maximumOffsetMinutes {
		return ErrInvalidRequest
	}
	if !req.End.After(req.Start) {
		return ErrInvalidRequest
	}
	if err := validateCalendarConfig(cfg); err != nil {
		return ErrInvalidRequest
	}
	if req.End.Sub(req.Start) > cfg.MaxDuration {
		return ErrInvalidRequest
	}
	return nil
}

func validateCalendarConfig(cfg CalendarConfig) error {
	if cfg.MaxOverlapPerType <= 0 || cfg.PreviewFrames < 0 || cfg.FrameDuration <= 0 || cfg.MaxDuration <= 0 {
		return ErrInvalidRequest
	}
	if !previewDurationFits(cfg.PreviewFrames, cfg.FrameDuration) {
		return ErrInvalidRequest
	}
	return nil
}

func previewDurationFits(frames int, frameDuration time.Duration) bool {
	if frames < 0 {
		return false
	}
	if frames == 0 || frameDuration <= 0 {
		return true
	}
	const maxDuration = int64(^uint64(0) >> 1)
	return int64(frames) <= maxDuration/int64(frameDuration)
}

func previewStartFor(start time.Time, frames int, frameDuration time.Duration) (time.Time, error) {
	if frames < 0 || frameDuration <= 0 || !previewDurationFits(frames, frameDuration) {
		return time.Time{}, ErrInvalidRequest
	}
	lead := time.Duration(frames) * frameDuration
	return start.Add(-lead), nil
}

func (a *EventCalendarArbiter) overlapWithCandidate(req EventRequest) int {
	type boundary struct {
		at    time.Time
		delta int
	}

	activeAtStart := 0
	boundaries := make([]boundary, 0)
	for _, event := range a.events {
		if event.Type != req.Type || event.State == StateEventCancelled {
			continue
		}
		if !event.End.After(req.Start) || !event.Start.Before(req.End) {
			continue
		}
		if !event.Start.After(req.Start) {
			activeAtStart++
		} else {
			boundaries = append(boundaries, boundary{at: event.Start, delta: 1})
		}
		if event.End.Before(req.End) {
			boundaries = append(boundaries, boundary{at: event.End, delta: -1})
		}
	}

	sort.Slice(boundaries, func(i, j int) bool {
		if boundaries[i].at.Equal(boundaries[j].at) {
			return boundaries[i].delta < boundaries[j].delta
		}
		return boundaries[i].at.Before(boundaries[j].at)
	})

	maximum := activeAtStart
	active := activeAtStart
	for _, item := range boundaries {
		active += item.delta
		if active > maximum {
			maximum = active
		}
	}
	return maximum + 1
}

func (a *EventCalendarArbiter) overlapAtLocked(eventType string, at time.Time) int {
	count := 0
	for _, event := range a.events {
		if event.Type == eventType && event.State != StateEventCancelled && eventIsActiveAt(event, at) {
			count++
		}
	}
	return count
}

func eventIsActiveAt(event EventSchedule, at time.Time) bool {
	return !at.Before(event.Start) && at.Before(event.End)
}

func nextEventState(event EventSchedule, now time.Time) (EventState, time.Time, bool) {
	switch event.State {
	case StateEventScheduled:
		if !now.Before(event.End) {
			return StateEventEnded, event.End, true
		}
		if !now.Before(event.Start) {
			return StateEventRunning, event.Start, true
		}
		if !now.Before(event.PreviewStart) {
			return StateEventPreview, event.PreviewStart, true
		}
	case StateEventPreview:
		if !now.Before(event.End) {
			return StateEventEnded, event.End, true
		}
		if !now.Before(event.Start) {
			return StateEventRunning, event.Start, true
		}
	case StateEventRunning:
		if !now.Before(event.End) {
			return StateEventEnded, event.End, true
		}
	}
	return event.State, time.Time{}, false
}

func validateSnapshot(snapshot calendarSnapshot) error {
	if snapshot.Transitions < 0 {
		return ErrBadSnapshot
	}
	if err := validateCalendarConfig(snapshot.Config); err != nil {
		return ErrBadSnapshot
	}
	if snapshot.Events == nil {
		return ErrBadSnapshot
	}

	seen := make(map[string]struct{}, len(snapshot.Events))
	for _, event := range snapshot.Events {
		if strings.TrimSpace(event.ID) == "" || strings.TrimSpace(event.Type) == "" {
			return ErrBadSnapshot
		}
		if _, exists := seen[event.ID]; exists {
			return ErrBadSnapshot
		}
		seen[event.ID] = struct{}{}
		if event.OffsetMinutes < minimumOffsetMinutes || event.OffsetMinutes > maximumOffsetMinutes {
			return ErrBadSnapshot
		}
		if !event.End.After(event.Start) {
			return ErrBadSnapshot
		}
		if event.End.Sub(event.Start) > snapshot.Config.MaxDuration {
			return ErrBadSnapshot
		}
		if event.PreviewFrames < 0 {
			return ErrBadSnapshot
		}
		switch event.State {
		case StateEventScheduled, StateEventPreview, StateEventRunning, StateEventEnded, StateEventCancelled:
		default:
			return ErrBadSnapshot
		}
		previewStart, err := previewStartFor(event.Start, event.PreviewFrames, snapshot.Config.FrameDuration)
		if err != nil || !previewStart.Equal(event.PreviewStart) {
			return ErrBadSnapshot
		}
	}
	return nil
}
