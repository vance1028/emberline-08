// Package httpapi exposes the dispatch service over HTTP using the standard
// library router. It provides endpoints for task dispatch, check-ins, event
// reporting, material requisition, shift handover, and offline synchronisation.
package httpapi

import (
	"net/http"

	"github.com/hualong/dispatch/internal/dispatch"
)

// NewRouter wires all routes to the handler. It uses Go 1.22+ ServeMux method
// and path-pattern routing.
func NewRouter(svc *dispatch.Service) http.Handler {
	h := NewHandler(svc)
	mux := http.NewServeMux()

	mux.HandleFunc("GET /api/health", h.Health)
	mux.HandleFunc("GET /api/rangers", h.ListRangers)
	mux.HandleFunc("GET /api/grids/{id}", h.GetGrid)

	mux.HandleFunc("POST /api/tasks", h.DispatchTask)
	mux.HandleFunc("POST /api/tasks/{id}/accept", h.AcceptTask)
	mux.HandleFunc("POST /api/tasks/{id}/start", h.StartTask)
	mux.HandleFunc("POST /api/tasks/{id}/complete", h.CompleteTask)
	mux.HandleFunc("POST /api/tasks/{id}/cancel", h.CancelTask)

	mux.HandleFunc("POST /api/checkins", h.RecordCheckIn)

	mux.HandleFunc("POST /api/events", h.ReportEvent)
	mux.HandleFunc("POST /api/events/{id}/acknowledge", h.AcknowledgeEvent)
	mux.HandleFunc("POST /api/events/{id}/respond", h.RespondToEvent)
	mux.HandleFunc("POST /api/events/{id}/close", h.CloseEvent)

	mux.HandleFunc("POST /api/materials", h.RequestMaterial)
	mux.HandleFunc("POST /api/materials/{id}/approve", h.ApproveMaterial)
	mux.HandleFunc("POST /api/materials/{id}/reject", h.RejectMaterial)
	mux.HandleFunc("POST /api/materials/{id}/issue", h.IssueMaterial)
	mux.HandleFunc("POST /api/materials/{id}/return", h.ReturnMaterial)

	mux.HandleFunc("POST /api/shifts", h.InitiateShift)
	mux.HandleFunc("POST /api/shifts/{id}/verify", h.VerifyShiftEquipment)
	mux.HandleFunc("POST /api/shifts/{id}/complete", h.CompleteShift)

	mux.HandleFunc("POST /api/sync", h.SyncOffline)
	mux.HandleFunc("GET /api/manual-review", h.ListManualReview)
	mux.HandleFunc("POST /api/manual-review/{id}/resolve", h.ResolveManualReview)
	mux.HandleFunc("POST /api/rangers", h.RegisterRanger)

	return mux
}
