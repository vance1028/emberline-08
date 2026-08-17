package domain

import (
	"errors"
	"time"
)

// ShiftState is the lifecycle state of a shift handover.
type ShiftState string

const (
	ShiftStateInitiated         ShiftState = "initiated"
	ShiftStateEquipmentVerified ShiftState = "equipment_verified"
	ShiftStateCompleted         ShiftState = "completed"
)

var shiftTransitions = map[ShiftState]map[ShiftState]bool{
	ShiftStateInitiated:         {ShiftStateEquipmentVerified: true},
	ShiftStateEquipmentVerified: {ShiftStateCompleted: true},
	ShiftStateCompleted:         {},
}

// CanTransition reports whether moving from the current state to to is allowed.
func (s ShiftState) CanTransition(to ShiftState) bool {
	allowed, ok := shiftTransitions[s]
	if !ok {
		return false
	}
	return allowed[to]
}

// EquipmentItem is a piece of equipment checked during handover.
type EquipmentItem struct {
	Name    string
	Present bool
}

// ShiftHandover is a shift transition between two rangers at the station.
type ShiftHandover struct {
	ID                string
	OutgoingRanger    RangerID
	IncomingRanger    RangerID
	DispatcherID      DispatcherID
	State             ShiftState
	Equipment         []EquipmentItem
	ReturnedToStation bool
	CreatedAt         time.Time
	VerifiedAt        time.Time
	CompletedAt       time.Time
}

// VerifyEquipment checks that all equipment items are marked present.
func (s *ShiftHandover) VerifyEquipment() bool {
	for _, e := range s.Equipment {
		if !e.Present {
			return false
		}
	}
	return true
}

// Standard domain errors for shift-related operations.
var (
	ErrEquipmentNotVerified = errors.New("equipment verification required before completing shift handover")
	ErrMustReturnToStation  = errors.New("ranger must return to station before shift handover can complete")
	ErrInvalidShiftTrans    = errors.New("invalid shift state transition")
)
