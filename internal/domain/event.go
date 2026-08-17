package domain

import (
	"errors"
	"time"
)

// EventSeverity grades the urgency of a reported incident.
type EventSeverity string

const (
	SeverityInfo     EventSeverity = "info"
	SeverityWarning  EventSeverity = "warning"
	SeverityFire     EventSeverity = "fire"
	SeverityPoaching EventSeverity = "poaching"
)

// RequiresEvidence reports whether the severity mandates a photo and location.
func (s EventSeverity) RequiresEvidence() bool {
	return s == SeverityFire || s == SeverityPoaching
}

// EventState is the lifecycle state of an event report.
type EventState string

const (
	EventStatePending      EventState = "pending"
	EventStateAcknowledged EventState = "acknowledged"
	EventStateResponded    EventState = "responded"
	EventStateClosed       EventState = "closed"
)

var eventTransitions = map[EventState]map[EventState]bool{
	EventStatePending:      {EventStateAcknowledged: true, EventStateResponded: true, EventStateClosed: true},
	EventStateAcknowledged: {EventStateResponded: true, EventStateClosed: true},
	EventStateResponded:    {EventStateClosed: true},
	EventStateClosed:       {},
}

// CanTransition reports whether moving from the current state to to is allowed.
func (s EventState) CanTransition(to EventState) bool {
	allowed, ok := eventTransitions[s]
	if !ok {
		return false
	}
	return allowed[to]
}

// EventSource indicates whether the event was reported live or replayed from offline storage.
type EventSource string

const (
	EventSourceLive    EventSource = "live"
	EventSourceOffline EventSource = "offline"
)

// EventReport is a reported incident such as a wildfire or poaching sighting.
type EventReport struct {
	ID             string
	ReporterID     string
	GridID         GridID
	Severity       EventSeverity
	State          EventState
	HasPhoto       bool
	HasLocation    bool
	Description    string
	CreatedAt      time.Time
	AcknowledgedAt time.Time
	RespondedAt    time.Time
	Deadline       time.Time
	Source         EventSource
}

// IsOverdue reports whether a fire event has passed its response deadline without a response.
func (e *EventReport) IsOverdue(now time.Time) bool {
	if e.Severity != SeverityFire {
		return false
	}
	if e.State == EventStateResponded || e.State == EventStateClosed {
		return false
	}
	return !now.Before(e.Deadline)
}

// Standard domain errors for event-related operations.
var (
	ErrPhotoRequired     = errors.New("photo attachment required for fire or poaching events")
	ErrLocationRequired  = errors.New("location required for fire or poaching events")
	ErrInvalidEventTrans = errors.New("invalid event state transition")
)
