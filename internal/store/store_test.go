package store

import (
	"sync"
	"testing"
	"time"

	"github.com/hualong/dispatch/internal/domain"
)

func TestStore_RangerAndTaskCRUD(t *testing.T) {
	s := New()
	r := &domain.Ranger{ID: "r1", Name: "Zhang", HomeGrid: "G1"}
	s.SaveRanger(r)

	got, ok := s.GetRanger("r1")
	if !ok {
		t.Fatal("expected ranger r1 to exist")
	}
	if got.Name != "Zhang" {
		t.Fatalf("ranger name = %q, want Zhang", got.Name)
	}

	now := time.Now()
	task := &domain.PatrolTask{
		ID:           "t1",
		GridID:       "G1",
		AssigneeType: domain.ActorTypeRanger,
		AssigneeID:   "r1",
		State:        domain.TaskStateAssigned,
		CreatedAt:    now,
	}
	s.SaveTask(task)

	if active := s.GetActiveTask("r1"); active == nil {
		t.Fatal("expected active task for r1")
	}

	task.State = domain.TaskStateCompleted
	s.SaveTask(task)
	if active := s.GetActiveTask("r1"); active != nil {
		t.Fatalf("expected no active task after completion, got %s", active.ID)
	}

	tasks := s.ListTasks()
	if len(tasks) != 1 {
		t.Fatalf("ListTasks = %d items, want 1", len(tasks))
	}
}

func TestStore_GridOccupancyAndConflict(t *testing.T) {
	s := New()

	// Ranger occupies grid G1.
	if err := s.OccupyGrid(&domain.GridOccupancy{GridID: "G1", ActorType: domain.ActorTypeRanger, ActorID: "r1"}); err != nil {
		t.Fatalf("occupy by ranger: %v", err)
	}

	// Drone in the same grid → conflict.
	err := s.OccupyGrid(&domain.GridOccupancy{GridID: "G1", ActorType: domain.ActorTypeDrone, ActorID: "d1"})
	if err != domain.ErrAirspaceConflict {
		t.Fatalf("expected ErrAirspaceConflict, got %v", err)
	}

	// Another ranger in the same grid → allowed (overwrites occupant).
	if err := s.OccupyGrid(&domain.GridOccupancy{GridID: "G1", ActorType: domain.ActorTypeRanger, ActorID: "r2"}); err != nil {
		t.Fatalf("second ranger occupy: %v", err)
	}

	// Vacate then drone can enter.
	s.VacateGrid("G1")
	if err := s.OccupyGrid(&domain.GridOccupancy{GridID: "G1", ActorType: domain.ActorTypeDrone, ActorID: "d1"}); err != nil {
		t.Fatalf("drone after vacate: %v", err)
	}
}

func TestStore_GridOccupancy_Concurrent(t *testing.T) {
	s := New()
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_ = s.OccupyGrid(&domain.GridOccupancy{
				GridID:    "Gconcurrent",
				ActorType: domain.ActorTypeRanger,
				ActorID:   asciiFromInt(i),
			})
		}(i)
	}
	wg.Wait()
	occ, ok := s.GetGridOccupant("Gconcurrent")
	if !ok {
		t.Fatal("expected grid to be occupied after concurrent writes")
	}
	if occ.ActorType != domain.ActorTypeRanger {
		t.Fatalf("occupant type = %s, want ranger", occ.ActorType)
	}
}

func asciiFromInt(i int) string {
	return "r" + string(rune('A'+i%26)) + string(rune('0'+i/26))
}

func TestStore_EventQuery(t *testing.T) {
	s := New()
	base := time.Now()
	events := []*domain.EventReport{
		{ID: "e1", Severity: domain.SeverityFire, State: domain.EventStatePending, CreatedAt: base},
		{ID: "e2", Severity: domain.SeverityFire, State: domain.EventStateAcknowledged, CreatedAt: base.Add(time.Second)},
		{ID: "e3", Severity: domain.SeverityFire, State: domain.EventStateResponded, CreatedAt: base.Add(2 * time.Second)},
		{ID: "e4", Severity: domain.SeverityInfo, State: domain.EventStatePending, CreatedAt: base.Add(3 * time.Second)},
	}
	for _, e := range events {
		s.SaveEvent(e)
	}

	pending := s.ListPendingFireEvents()
	if len(pending) != 2 {
		t.Fatalf("pending fire events = %d, want 2", len(pending))
	}
	// Should be sorted by creation time.
	if pending[0].ID != "e1" || pending[1].ID != "e2" {
		t.Fatalf("pending order = %s,%s, want e1,e2", pending[0].ID, pending[1].ID)
	}
	if s.PendingFireCount() != 2 {
		t.Fatalf("PendingFireCount = %d, want 2", s.PendingFireCount())
	}
}

func TestStore_CheckInDedupAndQuery(t *testing.T) {
	s := New()
	base := time.Now()

	ci1 := &domain.CheckIn{ID: "c1", RangerID: "r1", GridID: "G1", Timestamp: base}
	ci2 := &domain.CheckIn{ID: "c2", RangerID: "r1", GridID: "G1", Timestamp: base.Add(time.Hour)}
	ci3 := &domain.CheckIn{ID: "c3", RangerID: "r1", GridID: "G1", Timestamp: base.Add(2 * time.Hour)}

	for _, ci := range []*domain.CheckIn{ci1, ci2, ci3} {
		if !s.SaveCheckIn(ci) {
			t.Fatalf("SaveCheckIn %s returned false on first insert", ci.ID)
		}
	}

	// Re-saving c1 should be a no-op (idempotent).
	if s.SaveCheckIn(ci1) {
		t.Fatal("SaveCheckIn returned true for duplicate ID")
	}

	last := s.GetLastCheckIn("r1")
	if last == nil || last.ID != "c3" {
		t.Fatalf("last check-in = %v, want c3", last)
	}

	list := s.ListCheckIns("r1")
	if len(list) != 3 {
		t.Fatalf("check-in count = %d, want 3", len(list))
	}
	for i := 1; i < len(list); i++ {
		if list[i].Timestamp.Before(list[i-1].Timestamp) {
			t.Fatal("check-ins not sorted by timestamp")
		}
	}
}
