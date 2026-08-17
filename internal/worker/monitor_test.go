package worker

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/hualong/dispatch/internal/dispatch"
	"github.com/hualong/dispatch/internal/domain"
	"github.com/hualong/dispatch/internal/store"
)

type mockClock struct {
	t time.Time
}

func (c *mockClock) now() time.Time          { return c.t }
func (c *mockClock) advance(d time.Duration) { c.t = c.t.Add(d) }

func newTestService() (*dispatch.Service, *mockClock) {
	s := store.New()
	svc := dispatch.New(s, dispatch.DefaultConfig())
	clock := &mockClock{t: time.Date(2026, 1, 1, 8, 0, 0, 0, time.UTC)}
	svc.SetNow(clock.now)
	return svc, clock
}

func TestFireMonitor_DetectsOverdue(t *testing.T) {
	svc, clock := newTestService()

	// Report a fire (deadline = now + 15m).
	ev, err := svc.ReportEvent("r1", "G1", domain.SeverityFire, true, true, "wildfire", domain.EventSourceLive)
	if err != nil {
		t.Fatalf("report: %v", err)
	}

	// Advance past the deadline.
	clock.advance(20 * time.Minute)

	// Run the monitor with a very short interval.
	monitor := NewFireMonitor(svc, 5*time.Millisecond, nil)
	ctx, cancel := context.WithCancel(context.Background())
	go monitor.Run(ctx)
	time.Sleep(30 * time.Millisecond)
	cancel()

	stored, _ := svc.Store().GetEvent(ev.ID)
	if stored.State != domain.EventStateClosed {
		t.Fatalf("event state = %s, want closed (breached)", stored.State)
	}
}

func TestFireMonitor_NoFalsePositive(t *testing.T) {
	svc, _ := newTestService()

	// Report a fire; do NOT advance the clock.
	ev, err := svc.ReportEvent("r1", "G1", domain.SeverityFire, true, true, "wildfire", domain.EventSourceLive)
	if err != nil {
		t.Fatalf("report: %v", err)
	}

	monitor := NewFireMonitor(svc, 5*time.Millisecond, nil)
	ctx, cancel := context.WithCancel(context.Background())
	go monitor.Run(ctx)
	time.Sleep(30 * time.Millisecond)
	cancel()

	stored, _ := svc.Store().GetEvent(ev.ID)
	if stored.State != domain.EventStatePending {
		t.Fatalf("event state = %s, want pending (not yet overdue)", stored.State)
	}
}

func TestOfflineSyncWorker_PeriodicSync(t *testing.T) {
	svc, _ := newTestService()
	svc.Store().SaveRanger(&domain.Ranger{ID: "r1", Name: "Test", HomeGrid: "G1"})

	// Set up an active task so check-ins can be applied.
	res, _ := svc.DispatchTask("G1", domain.ActorTypeRanger, "r1", "disp")
	svc.AcceptTask(res.Task.ID)

	// Enqueue a valid offline check-in.
	payload, _ := json.Marshal(domain.CheckIn{
		ID: "ci-worker-1", RangerID: "r1", GridID: "G1", Source: domain.CheckInSourceOffline,
	})
	svc.EnqueueOffline([]dispatch.OfflineEntry{
		{ID: "ci-worker-1", Type: dispatch.EntryTypeCheckIn, Timestamp: time.Now(), Payload: payload},
	})

	if svc.OfflineBuffer().PendingCount() != 1 {
		t.Fatalf("pending count = %d, want 1", svc.OfflineBuffer().PendingCount())
	}

	// Run the worker with a short interval.
	w := NewOfflineSyncWorker(svc, 5*time.Millisecond, nil)
	ctx, cancel := context.WithCancel(context.Background())
	go w.Run(ctx)
	time.Sleep(30 * time.Millisecond)
	cancel()

	if svc.OfflineBuffer().PendingCount() != 0 {
		t.Fatalf("pending count after worker = %d, want 0", svc.OfflineBuffer().PendingCount())
	}
	if _, ok := svc.Store().GetCheckIn("ci-worker-1"); !ok {
		t.Fatal("offline check-in not synced by worker")
	}
}
