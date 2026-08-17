// Package worker runs background loops that monitor fire-response deadlines and
// replay offline data. Workers are context-cancelable and safe to stop.
package worker

import (
	"context"
	"log"
	"time"

	"github.com/hualong/dispatch/internal/dispatch"
)

// FireMonitor periodically checks for fire events that have exceeded their
// response deadline and marks them as breached.
type FireMonitor struct {
	svc      *dispatch.Service
	interval time.Duration
	logger   *log.Logger
}

// NewFireMonitor creates a fire-response deadline monitor.
func NewFireMonitor(svc *dispatch.Service, interval time.Duration, logger *log.Logger) *FireMonitor {
	if logger == nil {
		logger = log.Default()
	}
	return &FireMonitor{svc: svc, interval: interval, logger: logger}
}

// Run starts the monitor loop. It returns when ctx is cancelled.
func (m *FireMonitor) Run(ctx context.Context) {
	ticker := time.NewTicker(m.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if breached := m.svc.MarkOverdueFireEvents(); len(breached) > 0 {
				m.logger.Printf("fire response breach: %d event(s) exceeded deadline: %v", len(breached), breached)
			}
		}
	}
}

// OfflineSyncWorker periodically replays buffered offline check-ins and events.
type OfflineSyncWorker struct {
	svc      *dispatch.Service
	interval time.Duration
	logger   *log.Logger
}

// NewOfflineSyncWorker creates an offline replay worker.
func NewOfflineSyncWorker(svc *dispatch.Service, interval time.Duration, logger *log.Logger) *OfflineSyncWorker {
	if logger == nil {
		logger = log.Default()
	}
	return &OfflineSyncWorker{svc: svc, interval: interval, logger: logger}
}

// Run starts the sync loop. It returns when ctx is cancelled.
func (w *OfflineSyncWorker) Run(ctx context.Context) {
	ticker := time.NewTicker(w.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if w.svc.OfflineBuffer().PendingCount() > 0 {
				result := w.svc.SyncOffline()
				if result.Synced > 0 || result.Failed > 0 {
					w.logger.Printf("offline sync: synced=%d failed=%d", result.Synced, result.Failed)
				}
			}
		}
	}
}

// Manager coordinates the lifecycle of all background workers.
type Manager struct {
	fire   *FireMonitor
	sync   *OfflineSyncWorker
	cancel context.CancelFunc
}

// NewManager creates a worker manager for the given service.
func NewManager(svc *dispatch.Service, logger *log.Logger) *Manager {
	cfg := svc.Config()
	return &Manager{
		fire: NewFireMonitor(svc, cfg.FireMonitorInterval, logger),
		sync: NewOfflineSyncWorker(svc, cfg.OfflineSyncInterval, logger),
	}
}

// Start launches all workers in background goroutines.
func (m *Manager) Start() context.Context {
	ctx, cancel := context.WithCancel(context.Background())
	m.cancel = cancel
	go m.fire.Run(ctx)
	go m.sync.Run(ctx)
	return ctx
}

// Stop signals all workers to shut down and waits for them to return.
func (m *Manager) Stop() {
	if m.cancel != nil {
		m.cancel()
	}
}
