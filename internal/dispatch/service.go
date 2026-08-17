// Package dispatch implements the application orchestration for the patrol
// dispatch system. It coordinates task assignment with per-ranger conflict
// locking, grid airspace conflict detection, check-in verification, event
// reporting with severity-graded deadlines, material requisition approval,
// shift handover archival, and offline buffer replay.
package dispatch

import (
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/hualong/dispatch/internal/domain"
	"github.com/hualong/dispatch/internal/store"
)

// Config holds tunable service parameters.
type Config struct {
	Addr                string        `json:"addr"`
	CheckInInterval     time.Duration `json:"-"`
	FireDeadline        time.Duration `json:"-"`
	OfflineSyncInterval time.Duration `json:"-"`
	FireMonitorInterval time.Duration `json:"-"`

	// Raw string fields for JSON deserialization, parsed into the Duration fields above.
	CheckInIntervalStr     string `json:"checkin_interval"`
	FireDeadlineStr        string `json:"fire_response_deadline"`
	OfflineSyncIntervalStr string `json:"offline_sync_interval"`
	FireMonitorIntervalStr string `json:"fire_monitor_interval"`
}

// DefaultConfig returns production-ready defaults.
func DefaultConfig() Config {
	return Config{
		Addr:                   ":54598",
		CheckInInterval:        2 * time.Hour,
		FireDeadline:           15 * time.Minute,
		OfflineSyncInterval:    30 * time.Second,
		FireMonitorInterval:    5 * time.Second,
		CheckInIntervalStr:     "2h",
		FireDeadlineStr:        "15m",
		OfflineSyncIntervalStr: "30s",
		FireMonitorIntervalStr: "5s",
	}
}

// ParseDurations parses the raw string duration fields into Duration fields.
func (c *Config) ParseDurations() error {
	var err error
	if c.CheckInInterval, err = time.ParseDuration(c.CheckInIntervalStr); err != nil {
		return fmt.Errorf("parse checkin_interval: %w", err)
	}
	if c.FireDeadline, err = time.ParseDuration(c.FireDeadlineStr); err != nil {
		return fmt.Errorf("parse fire_response_deadline: %w", err)
	}
	if c.OfflineSyncInterval, err = time.ParseDuration(c.OfflineSyncIntervalStr); err != nil {
		return fmt.Errorf("parse offline_sync_interval: %w", err)
	}
	if c.FireMonitorInterval, err = time.ParseDuration(c.FireMonitorIntervalStr); err != nil {
		return fmt.Errorf("parse fire_monitor_interval: %w", err)
	}
	return nil
}

// DispatchResult is returned by DispatchTask.
type DispatchResult struct {
	Task   *domain.PatrolTask
	Queued bool
}

// CheckInResult is returned by RecordCheckIn.
type CheckInResult struct {
	CheckIn *domain.CheckIn
	Valid   bool
	Reason  string
}

// SyncResult summarises an offline replay attempt.
type SyncResult struct {
	Synced  int
	Failed  int
	Skipped int
}

// Service is the central application orchestrator.
type Service struct {
	store       *store.Store
	cfg         Config
	rangerLocks sync.Map // map[domain.RangerID]*sync.Mutex
	offline     *OfflineBuffer
	idCounter   atomic.Uint64
	now         func() time.Time
}

// New creates a Service backed by the given store and config.
func New(s *store.Store, cfg Config) *Service {
	return &Service{
		store:   s,
		cfg:     cfg,
		offline: NewOfflineBuffer(),
		now:     time.Now,
	}
}

// SetNow replaces the clock used for timestamps (for testing).
func (svc *Service) SetNow(fn func() time.Time) {
	svc.now = fn
}

// Config returns the active configuration.
func (svc *Service) Config() Config { return svc.cfg }

// Store returns the underlying store (used by workers and HTTP layer for queries).
func (svc *Service) Store() *store.Store { return svc.store }

// OfflineBuffer returns the offline replay buffer.
func (svc *Service) OfflineBuffer() *OfflineBuffer { return svc.offline }

func (svc *Service) nextID(prefix string) string {
	return fmt.Sprintf("%s-%d-%d", prefix, svc.now().UnixNano(), svc.idCounter.Add(1))
}

// getRangerLock returns (creating if necessary) the mutex guarding a ranger's
// task queue. This serialises concurrent dispatch attempts per ranger.
func (svc *Service) getRangerLock(id domain.RangerID) *sync.Mutex {
	v, _ := svc.rangerLocks.LoadOrStore(id, &sync.Mutex{})
	return v.(*sync.Mutex)
}

// DispatchTask assigns a patrol task to a ranger or drone. When two dispatchers
// submit conflicting tasks to the same ranger concurrently the later submitter
// is prompted to queue: its task is stored with state "queued" and Queued=true
// is returned. The per-ranger mutex plus TryLock ensure the first concurrent
// submitter wins and the second detects contention immediately.
func (svc *Service) DispatchTask(gridID domain.GridID, assigneeType domain.ActorType, assigneeID string, dispatcherID domain.DispatcherID) (*DispatchResult, error) {
	now := svc.now()

	// Enforce airspace conflict before any state change.
	if err := svc.checkGridConflict(gridID, assigneeType); err != nil {
		return nil, err
	}

	task := &domain.PatrolTask{
		ID:            svc.nextID("task"),
		GridID:        gridID,
		AssigneeType:  assigneeType,
		AssigneeID:    assigneeID,
		DispatcherID:  dispatcherID,
		CheckInterval: svc.cfg.CheckInInterval,
		CreatedAt:     now,
	}

	if assigneeType == domain.ActorTypeRanger {
		lock := svc.getRangerLock(domain.RangerID(assigneeID))
		if !lock.TryLock() {
			// Another dispatcher is mid-dispatch for this ranger right now:
			// lock the queue and prompt the submitter to queue.
			task.State = domain.TaskStateQueued
			task.AssignedAt = now
			svc.store.SaveTask(task)
			return &DispatchResult{Task: task, Queued: true}, nil
		}
		defer lock.Unlock()

		if active := svc.store.GetActiveTask(domain.RangerID(assigneeID)); active != nil {
			task.State = domain.TaskStateQueued
			task.AssignedAt = now
			svc.store.SaveTask(task)
			return &DispatchResult{Task: task, Queued: true}, nil
		}
	}

	task.State = domain.TaskStateAssigned
	task.AssignedAt = now
	svc.store.SaveTask(task)
	svc.store.OccupyGrid(&domain.GridOccupancy{
		GridID:    gridID,
		ActorType: assigneeType,
		ActorID:   assigneeID,
		TaskID:    task.ID,
		EnteredAt: now,
	})
	return &DispatchResult{Task: task, Queued: false}, nil
}

// checkGridConflict returns ErrAirspaceConflict if a grid is already occupied by
// a different actor type (ranger vs drone).
func (svc *Service) checkGridConflict(gridID domain.GridID, actorType domain.ActorType) error {
	occ, ok := svc.store.GetGridOccupant(gridID)
	if !ok {
		return nil
	}
	if occ.ActorType != actorType {
		return domain.ErrAirspaceConflict
	}
	return nil
}

// transitionTask validates and applies a state transition on a task.
func (svc *Service) transitionTask(taskID string, to domain.TaskState) (*domain.PatrolTask, error) {
	task, ok := svc.store.GetTask(taskID)
	if !ok {
		return nil, fmt.Errorf("task %s not found", taskID)
	}
	if !task.State.CanTransition(to) {
		return nil, fmt.Errorf("%w: %s -> %s", domain.ErrInvalidTransition, task.State, to)
	}
	task.State = to
	switch to {
	case domain.TaskStateAccepted:
		// accepted is an intermediate acknowledgement
	case domain.TaskStateInProgress:
	case domain.TaskStateCompleted:
		task.CompletedAt = svc.now()
		svc.store.VacateGrid(task.GridID)
	case domain.TaskStateCancelled:
		svc.store.VacateGrid(task.GridID)
	}
	svc.store.SaveTask(task)
	return task, nil
}

// AcceptTask moves a task from assigned to accepted.
func (svc *Service) AcceptTask(taskID string) (*domain.PatrolTask, error) {
	return svc.transitionTask(taskID, domain.TaskStateAccepted)
}

// StartTask moves a task to in_progress.
func (svc *Service) StartTask(taskID string) (*domain.PatrolTask, error) {
	return svc.transitionTask(taskID, domain.TaskStateInProgress)
}

// CompleteTask moves a task to completed and frees the grid.
func (svc *Service) CompleteTask(taskID string) (*domain.PatrolTask, error) {
	return svc.transitionTask(taskID, domain.TaskStateCompleted)
}

// CancelTask moves a task to cancelled and frees the grid.
func (svc *Service) CancelTask(taskID string) (*domain.PatrolTask, error) {
	return svc.transitionTask(taskID, domain.TaskStateCancelled)
}

// RecordCheckIn verifies and stores a ranger check-in. The check-in is always
// recorded (for audit) but Valid reports whether it satisfied the range and
// interval rules.
func (svc *Service) RecordCheckIn(ci domain.CheckIn) (*CheckInResult, error) {
	task := svc.store.GetActiveTask(ci.RangerID)
	if task == nil {
		return nil, domain.ErrNoActiveTask
	}
	ci.ID = svc.nextID("chk")
	ci.TaskID = task.ID
	if ci.Timestamp.IsZero() {
		ci.Timestamp = svc.now()
	}

	result := &CheckInResult{CheckIn: &ci, Valid: true}

	if ci.GridID != task.GridID {
		result.Valid = false
		result.Reason = domain.ErrOutOfRange.Error()
	} else if last := svc.store.GetLastCheckIn(ci.RangerID); last != nil {
		if ci.Timestamp.Sub(last.Timestamp) > svc.cfg.CheckInInterval {
			result.Valid = false
			result.Reason = domain.ErrIntervalExceeded.Error()
		}
	}

	svc.store.SaveCheckIn(&ci)
	return result, nil
}

// ReportEvent validates and stores an event report. Fire and poaching events
// require both a photo and a location. Fire events receive a response deadline.
func (svc *Service) ReportEvent(reporterID string, gridID domain.GridID, severity domain.EventSeverity, hasPhoto, hasLocation bool, description string, source domain.EventSource) (*domain.EventReport, error) {
	if severity.RequiresEvidence() {
		if !hasPhoto {
			return nil, domain.ErrPhotoRequired
		}
		if !hasLocation {
			return nil, domain.ErrLocationRequired
		}
	}
	now := svc.now()
	ev := &domain.EventReport{
		ID:          svc.nextID("evt"),
		ReporterID:  reporterID,
		GridID:      gridID,
		Severity:    severity,
		State:       domain.EventStatePending,
		HasPhoto:    hasPhoto,
		HasLocation: hasLocation,
		Description: description,
		CreatedAt:   now,
		Source:      source,
	}
	if severity == domain.SeverityFire {
		ev.Deadline = now.Add(svc.cfg.FireDeadline)
	}
	svc.store.SaveEvent(ev)
	return ev, nil
}

// AcknowledgeEvent transitions an event to acknowledged.
func (svc *Service) AcknowledgeEvent(eventID string) (*domain.EventReport, error) {
	return svc.transitionEvent(eventID, domain.EventStateAcknowledged, svc.now())
}

// RespondToEvent transitions an event to responded, satisfying any fire deadline.
func (svc *Service) RespondToEvent(eventID string) (*domain.EventReport, error) {
	return svc.transitionEvent(eventID, domain.EventStateResponded, svc.now())
}

// CloseEvent transitions an event to closed.
func (svc *Service) CloseEvent(eventID string) (*domain.EventReport, error) {
	return svc.transitionEvent(eventID, domain.EventStateClosed, svc.now())
}

func (svc *Service) transitionEvent(eventID string, to domain.EventState, at time.Time) (*domain.EventReport, error) {
	ev, ok := svc.store.GetEvent(eventID)
	if !ok {
		return nil, fmt.Errorf("event %s not found", eventID)
	}
	if !ev.State.CanTransition(to) {
		return nil, fmt.Errorf("%w: %s -> %s", domain.ErrInvalidEventTrans, ev.State, to)
	}
	ev.State = to
	switch to {
	case domain.EventStateAcknowledged:
		ev.AcknowledgedAt = at
	case domain.EventStateResponded:
		ev.RespondedAt = at
	}
	svc.store.SaveEvent(ev)
	return ev, nil
}

// RequestMaterial creates a material requisition. The purpose must be recorded.
func (svc *Service) RequestMaterial(rangerID domain.RangerID, dispatcherID domain.DispatcherID, item string, qty int, purpose string) (*domain.MaterialRequisition, error) {
	if purpose == "" {
		return nil, domain.ErrPurposeRequired
	}
	m := &domain.MaterialRequisition{
		ID:           svc.nextID("mat"),
		RangerID:     rangerID,
		DispatcherID: dispatcherID,
		Item:         item,
		Quantity:     qty,
		Purpose:      purpose,
		State:        domain.MaterialStateRequested,
		CreatedAt:    svc.now(),
	}
	svc.store.SaveMaterial(m)
	return m, nil
}

// ApproveMaterial approves a requisition (dispatcher action).
func (svc *Service) ApproveMaterial(materialID string, dispatcherID domain.DispatcherID) (*domain.MaterialRequisition, error) {
	m, ok := svc.store.GetMaterial(materialID)
	if !ok {
		return nil, fmt.Errorf("material %s not found", materialID)
	}
	if !m.State.CanTransition(domain.MaterialStateApproved) {
		return nil, fmt.Errorf("%w: %s -> approved", domain.ErrInvalidMaterialTrans, m.State)
	}
	m.State = domain.MaterialStateApproved
	m.DispatcherID = dispatcherID
	m.ApprovedAt = svc.now()
	svc.store.SaveMaterial(m)
	return m, nil
}

// RejectMaterial rejects a requisition.
func (svc *Service) RejectMaterial(materialID string) (*domain.MaterialRequisition, error) {
	m, ok := svc.store.GetMaterial(materialID)
	if !ok {
		return nil, fmt.Errorf("material %s not found", materialID)
	}
	if !m.State.CanTransition(domain.MaterialStateRejected) {
		return nil, fmt.Errorf("%w: %s -> rejected", domain.ErrInvalidMaterialTrans, m.State)
	}
	m.State = domain.MaterialStateRejected
	svc.store.SaveMaterial(m)
	return m, nil
}

// IssueMaterial issues an approved requisition.
func (svc *Service) IssueMaterial(materialID string) (*domain.MaterialRequisition, error) {
	m, ok := svc.store.GetMaterial(materialID)
	if !ok {
		return nil, fmt.Errorf("material %s not found", materialID)
	}
	if m.State != domain.MaterialStateApproved {
		return nil, domain.ErrApprovalRequired
	}
	m.State = domain.MaterialStateIssued
	m.IssuedAt = svc.now()
	svc.store.SaveMaterial(m)
	return m, nil
}

// ReturnMaterial marks an issued requisition as returned.
func (svc *Service) ReturnMaterial(materialID string) (*domain.MaterialRequisition, error) {
	m, ok := svc.store.GetMaterial(materialID)
	if !ok {
		return nil, fmt.Errorf("material %s not found", materialID)
	}
	if !m.State.CanTransition(domain.MaterialStateReturned) {
		return nil, fmt.Errorf("%w: %s -> returned", domain.ErrInvalidMaterialTrans, m.State)
	}
	m.State = domain.MaterialStateReturned
	m.ReturnedAt = svc.now()
	svc.store.SaveMaterial(m)
	return m, nil
}

// InitiateShift starts a shift handover. The outgoing ranger must be marked as
// returned to station.
func (svc *Service) InitiateShift(outgoing, incoming domain.RangerID, dispatcherID domain.DispatcherID, equipment []domain.EquipmentItem, returnedToStation bool) (*domain.ShiftHandover, error) {
	if !returnedToStation {
		return nil, domain.ErrMustReturnToStation
	}
	sh := &domain.ShiftHandover{
		ID:                svc.nextID("shift"),
		OutgoingRanger:    outgoing,
		IncomingRanger:    incoming,
		DispatcherID:      dispatcherID,
		State:             domain.ShiftStateInitiated,
		Equipment:         equipment,
		ReturnedToStation: true,
		CreatedAt:         svc.now(),
	}
	svc.store.SaveShift(sh)
	return sh, nil
}

// VerifyShiftEquipment marks equipment as verified if all items are present.
func (svc *Service) VerifyShiftEquipment(shiftID string, equipment []domain.EquipmentItem) (*domain.ShiftHandover, error) {
	sh, ok := svc.store.GetShift(shiftID)
	if !ok {
		return nil, fmt.Errorf("shift %s not found", shiftID)
	}
	if !sh.State.CanTransition(domain.ShiftStateEquipmentVerified) {
		return nil, fmt.Errorf("%w: %s -> equipment_verified", domain.ErrInvalidShiftTrans, sh.State)
	}
	sh.Equipment = equipment
	if !sh.VerifyEquipment() {
		return nil, domain.ErrEquipmentNotVerified
	}
	sh.State = domain.ShiftStateEquipmentVerified
	sh.VerifiedAt = svc.now()
	svc.store.SaveShift(sh)
	return sh, nil
}

// CompleteShift finalises a shift handover after equipment verification.
func (svc *Service) CompleteShift(shiftID string) (*domain.ShiftHandover, error) {
	sh, ok := svc.store.GetShift(shiftID)
	if !ok {
		return nil, fmt.Errorf("shift %s not found", shiftID)
	}
	if sh.State != domain.ShiftStateEquipmentVerified {
		return nil, domain.ErrEquipmentNotVerified
	}
	if !sh.State.CanTransition(domain.ShiftStateCompleted) {
		return nil, fmt.Errorf("%w: %s -> completed", domain.ErrInvalidShiftTrans, sh.State)
	}
	sh.State = domain.ShiftStateCompleted
	sh.CompletedAt = svc.now()
	svc.store.SaveShift(sh)
	return sh, nil
}

// EnqueueOffline adds a batch of offline check-ins and events to the replay
// buffer. Entries are deduplicated by their client-supplied ID so that a
// retransmission after partial failure does not create duplicates.
func (svc *Service) EnqueueOffline(entries []OfflineEntry) int {
	return svc.offline.AddBatch(entries)
}

// SyncOffline replays all pending offline entries in timestamp order. Entries
// that fail application are moved to the manual-review queue. The apply
// functions are idempotent (they skip already-stored IDs), guaranteeing no
// duplicate reports.
func (svc *Service) SyncOffline() SyncResult {
	return svc.offline.Sync(svc.applyOfflineEntry)
}

// ListManualReview returns entries that failed automatic replay and need human review.
func (svc *Service) ListManualReview() []*OfflineEntry {
	return svc.offline.ListManualReview()
}

// ResolveManualReview removes an entry from the manual-review queue after a human
// has reconciled it.
func (svc *Service) ResolveManualReview(entryID string) error {
	return svc.offline.ResolveManualReview(entryID)
}

// applyOfflineEntry deserialises and stores one buffered entry. It is
// idempotent: if the entity already exists (e.g. it was reported live before
// the offline batch arrived) the call is a no-op.
func (svc *Service) applyOfflineEntry(entry *OfflineEntry) error {
	switch entry.Type {
	case EntryTypeCheckIn:
		var ci domain.CheckIn
		if err := json.Unmarshal(entry.Payload, &ci); err != nil {
			return fmt.Errorf("unmarshal check-in: %w", err)
		}
		if _, exists := svc.store.GetCheckIn(ci.ID); exists {
			return nil // already stored — idempotent, no duplicate
		}
		svc.store.SaveCheckIn(&ci)
		return nil
	case EntryTypeEvent:
		var ev domain.EventReport
		if err := json.Unmarshal(entry.Payload, &ev); err != nil {
			return fmt.Errorf("unmarshal event: %w", err)
		}
		if _, exists := svc.store.GetEvent(ev.ID); exists {
			return nil // idempotent
		}
		svc.store.SaveEvent(&ev)
		return nil
	default:
		return fmt.Errorf("unknown offline entry type: %s", entry.Type)
	}
}

// MarkOverdueFireEvents scans pending fire events and transitions any that have
// exceeded their response deadline to a terminal "closed" state representing a
// missed-response breach. Returns the IDs of breached events so the worker can
// log or surface them.
func (svc *Service) MarkOverdueFireEvents() []string {
	now := svc.now()
	pending := svc.store.ListPendingFireEvents()
	var breached []string
	for _, ev := range pending {
		if ev.IsOverdue(now) {
			_, _ = svc.CloseEvent(ev.ID) // close as a breach record
			breached = append(breached, ev.ID)
		}
	}
	return breached
}

// ErrNotFound is returned when a referenced entity does not exist.
var ErrNotFound = errors.New("entity not found")
