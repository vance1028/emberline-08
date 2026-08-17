package domain

import (
	"errors"
	"time"
)

// Strongly-typed identifiers to prevent mixing IDs across entities.
type (
	GridID       string
	RangerID     string
	DroneID      string
	DispatcherID string
)

// ActorType distinguishes rangers from drone crews.
type ActorType string

const (
	ActorTypeRanger ActorType = "ranger"
	ActorTypeDrone  ActorType = "drone"
)

// TaskState is the lifecycle state of a patrol task.
type TaskState string

const (
	TaskStateQueued     TaskState = "queued"
	TaskStateAssigned   TaskState = "assigned"
	TaskStateAccepted   TaskState = "accepted"
	TaskStateInProgress TaskState = "in_progress"
	TaskStateCompleted  TaskState = "completed"
	TaskStateCancelled  TaskState = "cancelled"
)

// taskTransitions defines the valid state-transition graph.
var taskTransitions = map[TaskState]map[TaskState]bool{
	TaskStateQueued:     {TaskStateAssigned: true, TaskStateCancelled: true},
	TaskStateAssigned:   {TaskStateAccepted: true, TaskStateCancelled: true},
	TaskStateAccepted:   {TaskStateInProgress: true, TaskStateCancelled: true},
	TaskStateInProgress: {TaskStateCompleted: true, TaskStateCancelled: true},
	TaskStateCompleted:  {},
	TaskStateCancelled:  {},
}

// CanTransition reports whether moving from the current state to to is allowed.
func (s TaskState) CanTransition(to TaskState) bool {
	allowed, ok := taskTransitions[s]
	if !ok {
		return false
	}
	return allowed[to]
}

// ActiveTaskStates are states that occupy an assignee's task queue.
var ActiveTaskStates = map[TaskState]bool{
	TaskStateAssigned:   true,
	TaskStateAccepted:   true,
	TaskStateInProgress: true,
}

// IsActive reports whether the task still occupies the assignee's queue.
func (t *PatrolTask) IsActive() bool {
	return ActiveTaskStates[t.State]
}

// PatrolTask is a unit of patrol work assigned to a ranger or drone crew.
type PatrolTask struct {
	ID            string
	GridID        GridID
	AssigneeType  ActorType
	AssigneeID    string
	DispatcherID  DispatcherID
	State         TaskState
	CheckInterval time.Duration
	CreatedAt     time.Time
	AssignedAt    time.Time
	CompletedAt   time.Time
}

// Ranger is a forest ranger who performs ground patrol.
type Ranger struct {
	ID       RangerID
	Name     string
	HomeGrid GridID
}

// DroneCrew is a drone unit that performs aerial patrol.
type DroneCrew struct {
	ID   DroneID
	Name string
}

// GridOccupancy records who currently occupies a patrol grid.
type GridOccupancy struct {
	GridID    GridID
	ActorType ActorType
	ActorID   string
	TaskID    string
	EnteredAt time.Time
}

// CheckInSource indicates whether a check-in arrived live or from offline storage.
type CheckInSource string

const (
	CheckInSourceLive    CheckInSource = "live"
	CheckInSourceOffline CheckInSource = "offline"
)

// CheckIn is a location check-in submitted by a ranger during patrol.
type CheckIn struct {
	ID        string
	RangerID  RangerID
	TaskID    string
	GridID    GridID
	Latitude  float64
	Longitude float64
	Timestamp time.Time
	Source    CheckInSource
}

// Standard domain errors for patrol-related operations.
var (
	ErrInvalidTransition = errors.New("invalid task state transition")
	ErrAirspaceConflict  = errors.New("airspace conflict: drone and ranger cannot occupy the same grid simultaneously")
	ErrNoActiveTask      = errors.New("ranger has no active patrol task")
	ErrOutOfRange        = errors.New("check-in is outside the assigned patrol grid")
	ErrIntervalExceeded  = errors.New("check-in interval exceeded the required cadence")
)
