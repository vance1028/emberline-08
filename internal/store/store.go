// Package store provides the in-memory persistence layer for the dispatch
// system. It is concurrency-safe and indexes entities by their primary
// identifiers plus secondary indexes needed by the application layer.
package store

import (
	"sort"
	"sync"
	"time"

	"github.com/hualong/dispatch/internal/domain"
)

// Store is the in-memory persistence layer backing the dispatch service.
type Store struct {
	mu        sync.RWMutex
	rangers   map[domain.RangerID]*domain.Ranger
	drones    map[domain.DroneID]*domain.DroneCrew
	tasks     map[string]*domain.PatrolTask
	events    map[string]*domain.EventReport
	materials map[string]*domain.MaterialRequisition
	shifts    map[string]*domain.ShiftHandover
	grids     map[domain.GridID]*domain.GridOccupancy

	// Secondary indexes.
	rangerTaskIDs  map[domain.RangerID][]string
	checkIns       map[string]*domain.CheckIn
	rangerCheckIns map[domain.RangerID][]string
}

// New creates an empty Store.
func New() *Store {
	return &Store{
		rangers:        make(map[domain.RangerID]*domain.Ranger),
		drones:         make(map[domain.DroneID]*domain.DroneCrew),
		tasks:          make(map[string]*domain.PatrolTask),
		events:         make(map[string]*domain.EventReport),
		materials:      make(map[string]*domain.MaterialRequisition),
		shifts:         make(map[string]*domain.ShiftHandover),
		grids:          make(map[domain.GridID]*domain.GridOccupancy),
		rangerTaskIDs:  make(map[domain.RangerID][]string),
		checkIns:       make(map[string]*domain.CheckIn),
		rangerCheckIns: make(map[domain.RangerID][]string),
	}
}

// --- Rangers ---

// SaveRanger inserts or updates a ranger.
func (s *Store) SaveRanger(r *domain.Ranger) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rangers[r.ID] = r
}

// GetRanger retrieves a ranger by ID.
func (s *Store) GetRanger(id domain.RangerID) (*domain.Ranger, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	r, ok := s.rangers[id]
	return r, ok
}

// ListRangers returns all registered rangers.
func (s *Store) ListRangers() []*domain.Ranger {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]*domain.Ranger, 0, len(s.rangers))
	for _, r := range s.rangers {
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// --- Drones ---

// SaveDrone inserts or updates a drone crew.
func (s *Store) SaveDrone(d *domain.DroneCrew) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.drones[d.ID] = d
}

// --- Tasks ---

// SaveTask inserts or updates a patrol task and maintains the per-ranger index.
func (s *Store) SaveTask(t *domain.PatrolTask) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tasks[t.ID] = t
	if t.IsActive() {
		s.rangerTaskIDs[domain.RangerID(t.AssigneeID)] = append(
			s.rangerTaskIDs[domain.RangerID(t.AssigneeID)], t.ID)
	}
}

// GetTask retrieves a patrol task by ID.
func (s *Store) GetTask(id string) (*domain.PatrolTask, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	t, ok := s.tasks[id]
	return t, ok
}

// GetActiveTask returns the currently-active task for a ranger, if any.
func (s *Store) GetActiveTask(rangerID domain.RangerID) *domain.PatrolTask {
	s.mu.RLock()
	defer s.mu.RUnlock()
	ids := s.rangerTaskIDs[rangerID]
	for i := len(ids) - 1; i >= 0; i-- {
		t := s.tasks[ids[i]]
		if t != nil && t.IsActive() {
			return t
		}
	}
	return nil
}

// ListTasks returns all tasks sorted by creation time.
func (s *Store) ListTasks() []*domain.PatrolTask {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]*domain.PatrolTask, 0, len(s.tasks))
	for _, t := range s.tasks {
		out = append(out, t)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.Before(out[j].CreatedAt) })
	return out
}

// --- Grid occupancy ---

// OccupyGrid records grid occupancy, returning ErrAirspaceConflict when a
// ranger and drone would collide in the same grid.
func (s *Store) OccupyGrid(occ *domain.GridOccupancy) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	existing, ok := s.grids[occ.GridID]
	if ok && existing.ActorType != occ.ActorType {
		return domain.ErrAirspaceConflict
	}
	s.grids[occ.GridID] = occ
	return nil
}

// VacateGrid clears occupancy for a grid.
func (s *Store) VacateGrid(gridID domain.GridID) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.grids, gridID)
}

// GetGridOccupant returns the current occupant of a grid.
func (s *Store) GetGridOccupant(gridID domain.GridID) (*domain.GridOccupancy, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	occ, ok := s.grids[gridID]
	return occ, ok
}

// --- Events ---

// SaveEvent inserts or updates an event report.
func (s *Store) SaveEvent(e *domain.EventReport) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.events[e.ID] = e
}

// GetEvent retrieves an event report by ID.
func (s *Store) GetEvent(id string) (*domain.EventReport, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	e, ok := s.events[id]
	return e, ok
}

// ListFireEvents returns fire events that have not yet been responded to or closed.
func (s *Store) ListPendingFireEvents() []*domain.EventReport {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]*domain.EventReport, 0)
	for _, e := range s.events {
		if e.Severity == domain.SeverityFire && e.State != domain.EventStateResponded && e.State != domain.EventStateClosed {
			out = append(out, e)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.Before(out[j].CreatedAt) })
	return out
}

// --- Materials ---

// SaveMaterial inserts or updates a material requisition.
func (s *Store) SaveMaterial(m *domain.MaterialRequisition) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.materials[m.ID] = m
}

// GetMaterial retrieves a material requisition by ID.
func (s *Store) GetMaterial(id string) (*domain.MaterialRequisition, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	m, ok := s.materials[id]
	return m, ok
}

// --- Shifts ---

// SaveShift inserts or updates a shift handover.
func (s *Store) SaveShift(sh *domain.ShiftHandover) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.shifts[sh.ID] = sh
}

// GetShift retrieves a shift handover by ID.
func (s *Store) GetShift(id string) (*domain.ShiftHandover, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	sh, ok := s.shifts[id]
	return sh, ok
}

// --- Check-ins ---

// SaveCheckIn stores a check-in. It is idempotent: if a check-in with the same
// ID already exists it is a no-op and returns false.
func (s *Store) SaveCheckIn(ci *domain.CheckIn) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.checkIns[ci.ID]; exists {
		return false
	}
	s.checkIns[ci.ID] = ci
	s.rangerCheckIns[ci.RangerID] = append(s.rangerCheckIns[ci.RangerID], ci.ID)
	return true
}

// GetCheckIn retrieves a check-in by ID.
func (s *Store) GetCheckIn(id string) (*domain.CheckIn, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	ci, ok := s.checkIns[id]
	return ci, ok
}

// GetLastCheckIn returns the most recent check-in for a ranger (by timestamp).
func (s *Store) GetLastCheckIn(rangerID domain.RangerID) *domain.CheckIn {
	s.mu.RLock()
	defer s.mu.RUnlock()
	ids := s.rangerCheckIns[rangerID]
	var last *domain.CheckIn
	for _, id := range ids {
		ci := s.checkIns[id]
		if ci == nil {
			continue
		}
		if last == nil || ci.Timestamp.After(last.Timestamp) {
			last = ci
		}
	}
	return last
}

// ListCheckIns returns check-ins for a ranger sorted by timestamp.
func (s *Store) ListCheckIns(rangerID domain.RangerID) []*domain.CheckIn {
	s.mu.RLock()
	defer s.mu.RUnlock()
	ids := s.rangerCheckIns[rangerID]
	out := make([]*domain.CheckIn, 0, len(ids))
	for _, id := range ids {
		if ci := s.checkIns[id]; ci != nil {
			out = append(out, ci)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Timestamp.Before(out[j].Timestamp) })
	return out
}

// PendingFireCount returns the number of unanswered fire events (used by health checks).
func (s *Store) PendingFireCount() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	n := 0
	for _, e := range s.events {
		if e.Severity == domain.SeverityFire && e.State != domain.EventStateResponded && e.State != domain.EventStateClosed {
			n++
		}
	}
	return n
}

// Now returns the current time; package-level so tests can override via stubs if needed.
var Now = time.Now
