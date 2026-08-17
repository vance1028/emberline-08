package dispatch

import (
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/hualong/dispatch/internal/domain"
	"github.com/hualong/dispatch/internal/store"
)

// mockClock is a controllable time source for deterministic tests.
type mockClock struct {
	t time.Time
}

func (c *mockClock) now() time.Time          { return c.t }
func (c *mockClock) advance(d time.Duration) { c.t = c.t.Add(d) }

func newTestService() (*Service, *mockClock) {
	s := store.New()
	cfg := DefaultConfig()
	svc := New(s, cfg)
	clock := &mockClock{t: time.Date(2026, 1, 1, 8, 0, 0, 0, time.UTC)}
	svc.SetNow(clock.now)
	return svc, clock
}

func TestDispatchTask_NormalAssign(t *testing.T) {
	svc, _ := newTestService()
	svc.Store().SaveRanger(&domain.Ranger{ID: "r1", Name: "Li", HomeGrid: "G1"})

	res, err := svc.DispatchTask("G1", domain.ActorTypeRanger, "r1", "d1")
	if err != nil {
		t.Fatalf("DispatchTask: %v", err)
	}
	if res.Queued {
		t.Fatal("expected task to be assigned, not queued")
	}
	if res.Task.State != domain.TaskStateAssigned {
		t.Fatalf("state = %s, want assigned", res.Task.State)
	}

	occ, ok := svc.Store().GetGridOccupant("G1")
	if !ok {
		t.Fatal("expected grid G1 to be occupied")
	}
	if occ.ActorType != domain.ActorTypeRanger {
		t.Fatalf("occupant type = %s, want ranger", occ.ActorType)
	}
}

func TestDispatchTask_ConcurrentConflict_QueuesSecond(t *testing.T) {
	svc, _ := newTestService()
	svc.Store().SaveRanger(&domain.Ranger{ID: "r1", Name: "Wang", HomeGrid: "G1"})

	var wg sync.WaitGroup
	start := make(chan struct{})
	results := make([]DispatchResult, 2)
	errs := make([]error, 2)

	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-start
			res, err := svc.DispatchTask("G1", domain.ActorTypeRanger, "r1", domain.DispatcherID("dispatcher"))
			results[idx] = *res
			errs[idx] = err
		}(i)
	}
	close(start)
	wg.Wait()

	assigned, queued := 0, 0
	for i := 0; i < 2; i++ {
		if errs[i] != nil {
			t.Fatalf("goroutine %d error: %v", i, errs[i])
		}
		if results[i].Queued {
			queued++
		} else {
			assigned++
		}
	}
	if assigned != 1 || queued != 1 {
		t.Fatalf("assigned=%d queued=%d, want 1 assigned and 1 queued", assigned, queued)
	}
}

func TestDispatchTask_DroneRangerGridConflict(t *testing.T) {
	svc, _ := newTestService()
	svc.Store().SaveRanger(&domain.Ranger{ID: "r1", Name: "Zhao", HomeGrid: "G1"})
	svc.Store().SaveDrone(&domain.DroneCrew{ID: "d1", Name: "Drone-1"})

	// Ranger enters G1.
	if _, err := svc.DispatchTask("G1", domain.ActorTypeRanger, "r1", "disp"); err != nil {
		t.Fatalf("ranger dispatch: %v", err)
	}

	// Drone tries same grid → conflict.
	_, err := svc.DispatchTask("G1", domain.ActorTypeDrone, "d1", "disp")
	if err != domain.ErrAirspaceConflict {
		t.Fatalf("expected ErrAirspaceConflict, got %v", err)
	}

	// Drone in different grid is fine.
	if _, err := svc.DispatchTask("G2", domain.ActorTypeDrone, "d1", "disp"); err != nil {
		t.Fatalf("drone in G2: %v", err)
	}
}

func TestRecordCheckIn_Validation(t *testing.T) {
	svc, clock := newTestService()
	svc.Store().SaveRanger(&domain.Ranger{ID: "r1", Name: "Sun", HomeGrid: "G1"})

	res, err := svc.DispatchTask("G1", domain.ActorTypeRanger, "r1", "disp")
	if err != nil {
		t.Fatalf("dispatch: %v", err)
	}
	if _, err := svc.AcceptTask(res.Task.ID); err != nil {
		t.Fatalf("accept: %v", err)
	}

	// First check-in in correct grid → valid.
	r1, err := svc.RecordCheckIn(domain.CheckIn{RangerID: "r1", GridID: "G1", Timestamp: clock.now()})
	if err != nil {
		t.Fatalf("check-in 1: %v", err)
	}
	if !r1.Valid {
		t.Fatalf("check-in 1 should be valid, reason=%s", r1.Reason)
	}

	// Check-in outside patrol grid → invalid.
	r2, err := svc.RecordCheckIn(domain.CheckIn{RangerID: "r1", GridID: "G9", Timestamp: clock.now()})
	if err != nil {
		t.Fatalf("check-in 2: %v", err)
	}
	if r2.Valid {
		t.Fatal("check-in 2 should be invalid (out of range)")
	}

	// Check-in > 2h after previous → interval exceeded.
	clock.advance(3 * time.Hour)
	r3, err := svc.RecordCheckIn(domain.CheckIn{RangerID: "r1", GridID: "G1", Timestamp: clock.now()})
	if err != nil {
		t.Fatalf("check-in 3: %v", err)
	}
	if r3.Valid {
		t.Fatal("check-in 3 should be invalid (interval exceeded)")
	}

	// No active task → error.
	_, err = svc.RecordCheckIn(domain.CheckIn{RangerID: "r9", GridID: "G1"})
	if err != domain.ErrNoActiveTask {
		t.Fatalf("expected ErrNoActiveTask, got %v", err)
	}
}

func TestReportEvent_FireRequiresEvidence(t *testing.T) {
	svc, _ := newTestService()

	// Fire without photo → error.
	_, err := svc.ReportEvent("r1", "G1", domain.SeverityFire, false, true, "", domain.EventSourceLive)
	if err != domain.ErrPhotoRequired {
		t.Fatalf("expected ErrPhotoRequired, got %v", err)
	}

	// Fire without location → error.
	_, err = svc.ReportEvent("r1", "G1", domain.SeverityFire, true, false, "", domain.EventSourceLive)
	if err != domain.ErrLocationRequired {
		t.Fatalf("expected ErrLocationRequired, got %v", err)
	}

	// Fire with both → ok and deadline set.
	ev, err := svc.ReportEvent("r1", "G1", domain.SeverityFire, true, true, "smoke near ridge", domain.EventSourceLive)
	if err != nil {
		t.Fatalf("fire report: %v", err)
	}
	if ev.State != domain.EventStatePending {
		t.Fatalf("state = %s, want pending", ev.State)
	}
	if !ev.Deadline.Equal(ev.CreatedAt.Add(svc.Config().FireDeadline)) {
		t.Fatalf("deadline = %v, want %v", ev.Deadline, ev.CreatedAt.Add(svc.Config().FireDeadline))
	}

	// Info event needs no evidence.
	infoEv, err := svc.ReportEvent("r2", "G2", domain.SeverityInfo, false, false, "wildlife sighting", domain.EventSourceLive)
	if err != nil {
		t.Fatalf("info report: %v", err)
	}
	if !infoEv.Deadline.IsZero() {
		t.Fatal("info event should not have a deadline (only fire events get one)")
	}
}

func TestMaterialRequisition_FullFlow(t *testing.T) {
	svc, _ := newTestService()

	// Request without purpose → error.
	_, err := svc.RequestMaterial("r1", "disp", "fire extinguisher", 2, "")
	if err != domain.ErrPurposeRequired {
		t.Fatalf("expected ErrPurposeRequired, got %v", err)
	}

	m, err := svc.RequestMaterial("r1", "disp", "fire extinguisher", 2, "patrol grid G3 fire risk")
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	if m.State != domain.MaterialStateRequested {
		t.Fatalf("state = %s, want requested", m.State)
	}

	// Issue without approval → error.
	_, err = svc.IssueMaterial(m.ID)
	if err != domain.ErrApprovalRequired {
		t.Fatalf("expected ErrApprovalRequired, got %v", err)
	}

	// Approve then issue.
	if _, err := svc.ApproveMaterial(m.ID, "disp2"); err != nil {
		t.Fatalf("approve: %v", err)
	}
	if _, err := svc.IssueMaterial(m.ID); err != nil {
		t.Fatalf("issue: %v", err)
	}

	// Return.
	m, err = svc.ReturnMaterial(m.ID)
	if err != nil {
		t.Fatalf("return: %v", err)
	}
	if m.State != domain.MaterialStateReturned {
		t.Fatalf("state = %s, want returned", m.State)
	}
}

func TestShiftHandover_EquipmentVerification(t *testing.T) {
	svc, _ := newTestService()
	eq := []domain.EquipmentItem{
		{Name: "radio", Present: true},
		{Name: "GPS", Present: true},
		{Name: "first-aid kit", Present: true},
	}

	// Not returned to station → error.
	_, err := svc.InitiateShift("r1", "r2", "disp", eq, false)
	if err != domain.ErrMustReturnToStation {
		t.Fatalf("expected ErrMustReturnToStation, got %v", err)
	}

	sh, err := svc.InitiateShift("r1", "r2", "disp", eq, true)
	if err != nil {
		t.Fatalf("initiate: %v", err)
	}
	if sh.State != domain.ShiftStateInitiated {
		t.Fatalf("state = %s, want initiated", sh.State)
	}

	// Verify with missing equipment → error.
	badEq := []domain.EquipmentItem{{Name: "radio", Present: true}, {Name: "GPS", Present: false}}
	_, err = svc.VerifyShiftEquipment(sh.ID, badEq)
	if err != domain.ErrEquipmentNotVerified {
		t.Fatalf("expected ErrEquipmentNotVerified, got %v", err)
	}

	// Complete without verification → error.
	_, err = svc.CompleteShift(sh.ID)
	if err != domain.ErrEquipmentNotVerified {
		t.Fatalf("expected ErrEquipmentNotVerified, got %v", err)
	}

	// Verify with all present then complete.
	if _, err := svc.VerifyShiftEquipment(sh.ID, eq); err != nil {
		t.Fatalf("verify: %v", err)
	}
	sh, err = svc.CompleteShift(sh.ID)
	if err != nil {
		t.Fatalf("complete: %v", err)
	}
	if sh.State != domain.ShiftStateCompleted {
		t.Fatalf("state = %s, want completed", sh.State)
	}
}

func TestOfflineSync_DedupAndOrdering(t *testing.T) {
	svc, clock := newTestService()
	svc.Store().SaveRanger(&domain.Ranger{ID: "r1", Name: "Test", HomeGrid: "G1"})

	// Dispatch and accept a task so check-ins have an active task.
	res, _ := svc.DispatchTask("G1", domain.ActorTypeRanger, "r1", "disp")
	svc.AcceptTask(res.Task.ID)

	base := clock.now()
	// Build offline entries out of order, plus a duplicate.
	ciPayload1, _ := json.Marshal(domain.CheckIn{ID: "ci-off-1", RangerID: "r1", GridID: "G1", Timestamp: base, Source: domain.CheckInSourceOffline})
	ciPayload2, _ := json.Marshal(domain.CheckIn{ID: "ci-off-2", RangerID: "r1", GridID: "G1", Timestamp: base.Add(time.Hour), Source: domain.CheckInSourceOffline})
	evPayload, _ := json.Marshal(domain.EventReport{ID: "ev-off-1", ReporterID: "r1", GridID: "G1", Severity: domain.SeverityWarning, State: domain.EventStatePending, CreatedAt: base.Add(30 * time.Minute)})

	entries := []OfflineEntry{
		{ID: "ci-off-2", Type: EntryTypeCheckIn, Timestamp: base.Add(time.Hour), Payload: ciPayload2},
		{ID: "ev-off-1", Type: EntryTypeEvent, Timestamp: base.Add(30 * time.Minute), Payload: evPayload},
		{ID: "ci-off-1", Type: EntryTypeCheckIn, Timestamp: base, Payload: ciPayload1},
		{ID: "ci-off-1", Type: EntryTypeCheckIn, Timestamp: base, Payload: ciPayload1}, // duplicate
	}
	added := svc.EnqueueOffline(entries)
	if added != 3 {
		t.Fatalf("enqueued = %d, want 3 (one duplicate skipped)", added)
	}

	result := svc.SyncOffline()
	if result.Synced != 3 {
		t.Fatalf("synced = %d, want 3", result.Synced)
	}
	if result.Failed != 0 {
		t.Fatalf("failed = %d, want 0", result.Failed)
	}

	// Verify check-ins were stored.
	cis := svc.Store().ListCheckIns("r1")
	if len(cis) != 2 {
		t.Fatalf("check-ins stored = %d, want 2", len(cis))
	}
	// Verify chronological order.
	if cis[0].ID != "ci-off-1" || cis[1].ID != "ci-off-2" {
		t.Fatalf("order = %s,%s, want ci-off-1,ci-off-2", cis[0].ID, cis[1].ID)
	}

	// Verify event was stored.
	if _, ok := svc.Store().GetEvent("ev-off-1"); !ok {
		t.Fatal("offline event ev-off-1 not found in store")
	}

	// Re-sync should be a no-op (all already applied).
	result = svc.SyncOffline()
	if result.Synced != 0 {
		t.Fatalf("re-sync synced = %d, want 0", result.Synced)
	}
}

func TestOfflineSync_FailureManualReview(t *testing.T) {
	svc, _ := newTestService()

	// An entry with malformed payload → apply fails → manual review.
	entries := []OfflineEntry{
		{ID: "bad-1", Type: EntryTypeCheckIn, Timestamp: time.Now(), Payload: []byte("{not-json")},
	}
	svc.EnqueueOffline(entries)

	result := svc.SyncOffline()
	if result.Failed != 1 {
		t.Fatalf("failed = %d, want 1", result.Failed)
	}

	review := svc.ListManualReview()
	if len(review) != 1 {
		t.Fatalf("manual review count = %d, want 1", len(review))
	}
	if review[0].ID != "bad-1" {
		t.Fatalf("manual review ID = %s, want bad-1", review[0].ID)
	}

	// Resolve it.
	if err := svc.ResolveManualReview("bad-1"); err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if len(svc.ListManualReview()) != 0 {
		t.Fatal("manual review should be empty after resolve")
	}
}

func TestMarkOverdueFireEvents(t *testing.T) {
	svc, clock := newTestService()

	// Report a fire (deadline = now + 15m).
	ev, err := svc.ReportEvent("r1", "G1", domain.SeverityFire, true, true, "wildfire", domain.EventSourceLive)
	if err != nil {
		t.Fatalf("report: %v", err)
	}

	// Not overdue yet.
	breached := svc.MarkOverdueFireEvents()
	if len(breached) != 0 {
		t.Fatalf("breached = %d, want 0 before deadline", len(breached))
	}

	// Advance past deadline.
	clock.advance(20 * time.Minute)
	breached = svc.MarkOverdueFireEvents()
	if len(breached) != 1 {
		t.Fatalf("breached = %d, want 1", len(breached))
	}

	ev2, _ := svc.Store().GetEvent(ev.ID)
	if ev2.State != domain.EventStateClosed {
		t.Fatalf("event state = %s, want closed", ev2.State)
	}

	// Already closed → not re-flagged.
	breached = svc.MarkOverdueFireEvents()
	if len(breached) != 0 {
		t.Fatalf("breached = %d, want 0 after close", len(breached))
	}
}

func TestMarkOverdueFireEvents_AtExactDeadline(t *testing.T) {
	svc, clock := newTestService()
	ev, err := svc.ReportEvent("r1", "G1", domain.SeverityFire, true, true, "wildfire", domain.EventSourceLive)
	if err != nil {
		t.Fatalf("report: %v", err)
	}
	clock.advance(svc.Config().FireDeadline)
	breached := svc.MarkOverdueFireEvents()
	if len(breached) != 1 || breached[0] != ev.ID {
		t.Fatalf("breached = %v, want [%s] at exact deadline", breached, ev.ID)
	}
}
