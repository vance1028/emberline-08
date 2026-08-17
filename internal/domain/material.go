package domain

import (
	"errors"
	"time"
)

// MaterialState is the lifecycle state of a material requisition.
type MaterialState string

const (
	MaterialStateRequested MaterialState = "requested"
	MaterialStateApproved  MaterialState = "approved"
	MaterialStateRejected  MaterialState = "rejected"
	MaterialStateIssued    MaterialState = "issued"
	MaterialStateReturned  MaterialState = "returned"
)

var materialTransitions = map[MaterialState]map[MaterialState]bool{
	MaterialStateRequested: {MaterialStateApproved: true, MaterialStateRejected: true},
	MaterialStateApproved:  {MaterialStateIssued: true},
	MaterialStateRejected:  {},
	MaterialStateIssued:    {MaterialStateReturned: true},
	MaterialStateReturned:  {},
}

// CanTransition reports whether moving from the current state to to is allowed.
func (s MaterialState) CanTransition(to MaterialState) bool {
	allowed, ok := materialTransitions[s]
	if !ok {
		return false
	}
	return allowed[to]
}

// MaterialRequisition is a request for emergency or patrol supplies.
type MaterialRequisition struct {
	ID           string
	RangerID     RangerID
	DispatcherID DispatcherID
	Item         string
	Quantity     int
	Purpose      string
	State        MaterialState
	CreatedAt    time.Time
	ApprovedAt   time.Time
	IssuedAt     time.Time
	ReturnedAt   time.Time
}

// Standard domain errors for material-related operations.
var (
	ErrPurposeRequired      = errors.New("purpose must be recorded for material requisition")
	ErrApprovalRequired     = errors.New("material requisition requires dispatcher approval before issue")
	ErrInvalidMaterialTrans = errors.New("invalid material state transition")
)
