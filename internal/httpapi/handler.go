package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/hualong/dispatch/internal/dispatch"
	"github.com/hualong/dispatch/internal/domain"
)

// Handler holds dependencies for HTTP request processing.
type Handler struct {
	svc *dispatch.Service
}

// NewHandler creates a Handler backed by the given service.
func NewHandler(svc *dispatch.Service) *Handler {
	return &Handler{svc: svc}
}

// --- shared helpers ---

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func errBody(msg string) map[string]string {
	return map[string]string{"error": msg}
}

func statusForErr(err error) int {
	switch {
	case errors.Is(err, domain.ErrAirspaceConflict),
		errors.Is(err, domain.ErrPhotoRequired),
		errors.Is(err, domain.ErrLocationRequired),
		errors.Is(err, domain.ErrPurposeRequired),
		errors.Is(err, domain.ErrApprovalRequired),
		errors.Is(err, domain.ErrOutOfRange),
		errors.Is(err, domain.ErrIntervalExceeded),
		errors.Is(err, domain.ErrMustReturnToStation),
		errors.Is(err, domain.ErrEquipmentNotVerified),
		errors.Is(err, domain.ErrNoActiveTask):
		return http.StatusBadRequest
	case errors.Is(err, dispatch.ErrNotFound):
		return http.StatusNotFound
	case errors.Is(err, domain.ErrInvalidTransition),
		errors.Is(err, domain.ErrInvalidEventTrans),
		errors.Is(err, domain.ErrInvalidMaterialTrans),
		errors.Is(err, domain.ErrInvalidShiftTrans):
		return http.StatusConflict
	}
	return http.StatusInternalServerError
}

func writeErr(w http.ResponseWriter, err error) {
	writeJSON(w, statusForErr(err), errBody(err.Error()))
}

func decodeJSON(r *http.Request, dst any) error {
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	return dec.Decode(dst)
}

// --- request/response types ---

type registerRangerReq struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Grid string `json:"home_grid"`
}

type dispatchTaskReq struct {
	GridID       string `json:"grid_id"`
	AssigneeType string `json:"assignee_type"` // "ranger" or "drone"
	AssigneeID   string `json:"assignee_id"`
	DispatcherID string `json:"dispatcher_id"`
}

type recordCheckInReq struct {
	RangerID    string  `json:"ranger_id"`
	GridID      string  `json:"grid_id"`
	Latitude    float64 `json:"latitude"`
	Longitude   float64 `json:"longitude"`
	TimestampMs int64   `json:"timestamp_ms"` // optional; 0 = now
}

type reportEventReq struct {
	ReporterID  string `json:"reporter_id"`
	GridID      string `json:"grid_id"`
	Severity    string `json:"severity"`
	HasPhoto    bool   `json:"has_photo"`
	HasLocation bool   `json:"has_location"`
	Description string `json:"description"`
}

type requestMaterialReq struct {
	RangerID     string `json:"ranger_id"`
	DispatcherID string `json:"dispatcher_id"`
	Item         string `json:"item"`
	Quantity     int    `json:"quantity"`
	Purpose      string `json:"purpose"`
}

type equipmentItemReq struct {
	Name    string `json:"name"`
	Present bool   `json:"present"`
}

type initiateShiftReq struct {
	OutgoingRanger    string             `json:"outgoing_ranger"`
	IncomingRanger    string             `json:"incoming_ranger"`
	DispatcherID      string             `json:"dispatcher_id"`
	Equipment         []equipmentItemReq `json:"equipment"`
	ReturnedToStation bool               `json:"returned_to_station"`
}

type offlineEntryReq struct {
	ID        string          `json:"id"`
	Type      string          `json:"type"` // "checkin" or "event"
	Timestamp int64           `json:"timestamp_ms"`
	Payload   json.RawMessage `json:"payload"`
}

type syncReq struct {
	Entries []offlineEntryReq `json:"entries"`
}

// --- handlers ---

func (h *Handler) Health(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"status":          "ok",
		"pending_fires":   h.svc.Store().PendingFireCount(),
		"offline_pending": h.svc.OfflineBuffer().PendingCount(),
	})
}

func (h *Handler) RegisterRanger(w http.ResponseWriter, r *http.Request) {
	var req registerRangerReq
	if err := decodeJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, errBody(err.Error()))
		return
	}
	ranger := &domain.Ranger{
		ID:       domain.RangerID(req.ID),
		Name:     req.Name,
		HomeGrid: domain.GridID(req.Grid),
	}
	h.svc.Store().SaveRanger(ranger)
	writeJSON(w, http.StatusCreated, ranger)
}

func (h *Handler) ListRangers(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, h.svc.Store().ListRangers())
}

func (h *Handler) GetGrid(w http.ResponseWriter, r *http.Request) {
	gridID := domain.GridID(r.PathValue("id"))
	occ, ok := h.svc.Store().GetGridOccupant(gridID)
	if !ok {
		writeJSON(w, http.StatusOK, map[string]any{"grid_id": gridID, "occupied": false})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"grid_id": gridID, "occupied": true, "occupant": occ})
}

func (h *Handler) DispatchTask(w http.ResponseWriter, r *http.Request) {
	var req dispatchTaskReq
	if err := decodeJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, errBody(err.Error()))
		return
	}
	res, err := h.svc.DispatchTask(
		domain.GridID(req.GridID),
		domain.ActorType(req.AssigneeType),
		req.AssigneeID,
		domain.DispatcherID(req.DispatcherID),
	)
	if err != nil {
		writeErr(w, err)
		return
	}
	status := http.StatusCreated
	if res.Queued {
		status = http.StatusAccepted
	}
	writeJSON(w, status, map[string]any{
		"task":    res.Task,
		"queued":  res.Queued,
		"message": pickMsg(res.Queued),
	})
}

func pickMsg(queued bool) string {
	if queued {
		return "task queued: ranger queue locked by another dispatcher; awaiting completion"
	}
	return "task assigned"
}

func (h *Handler) AcceptTask(w http.ResponseWriter, r *http.Request) {
	task, err := h.svc.AcceptTask(r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, task)
}

func (h *Handler) StartTask(w http.ResponseWriter, r *http.Request) {
	task, err := h.svc.StartTask(r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, task)
}

func (h *Handler) CompleteTask(w http.ResponseWriter, r *http.Request) {
	task, err := h.svc.CompleteTask(r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, task)
}

func (h *Handler) CancelTask(w http.ResponseWriter, r *http.Request) {
	task, err := h.svc.CancelTask(r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, task)
}

func (h *Handler) RecordCheckIn(w http.ResponseWriter, r *http.Request) {
	var req recordCheckInReq
	if err := decodeJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, errBody(err.Error()))
		return
	}
	ci := domain.CheckIn{
		RangerID:  domain.RangerID(req.RangerID),
		GridID:    domain.GridID(req.GridID),
		Latitude:  req.Latitude,
		Longitude: req.Longitude,
		Source:    domain.CheckInSourceLive,
	}
	if req.TimestampMs > 0 {
		ci.Timestamp = time.UnixMilli(req.TimestampMs)
	}
	res, err := h.svc.RecordCheckIn(ci)
	if err != nil {
		writeErr(w, err)
		return
	}
	status := http.StatusCreated
	if !res.Valid {
		status = http.StatusAccepted
	}
	writeJSON(w, status, res)
}

func (h *Handler) ReportEvent(w http.ResponseWriter, r *http.Request) {
	var req reportEventReq
	if err := decodeJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, errBody(err.Error()))
		return
	}
	ev, err := h.svc.ReportEvent(
		req.ReporterID,
		domain.GridID(req.GridID),
		domain.EventSeverity(req.Severity),
		req.HasPhoto,
		req.HasLocation,
		req.Description,
		domain.EventSourceLive,
	)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, ev)
}

func (h *Handler) AcknowledgeEvent(w http.ResponseWriter, r *http.Request) {
	ev, err := h.svc.AcknowledgeEvent(r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, ev)
}

func (h *Handler) RespondToEvent(w http.ResponseWriter, r *http.Request) {
	ev, err := h.svc.RespondToEvent(r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, ev)
}

func (h *Handler) CloseEvent(w http.ResponseWriter, r *http.Request) {
	ev, err := h.svc.CloseEvent(r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, ev)
}

func (h *Handler) RequestMaterial(w http.ResponseWriter, r *http.Request) {
	var req requestMaterialReq
	if err := decodeJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, errBody(err.Error()))
		return
	}
	m, err := h.svc.RequestMaterial(
		domain.RangerID(req.RangerID),
		domain.DispatcherID(req.DispatcherID),
		req.Item,
		req.Quantity,
		req.Purpose,
	)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, m)
}

func (h *Handler) ApproveMaterial(w http.ResponseWriter, r *http.Request) {
	dispatcherID := r.URL.Query().Get("dispatcher")
	m, err := h.svc.ApproveMaterial(r.PathValue("id"), domain.DispatcherID(dispatcherID))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, m)
}

func (h *Handler) RejectMaterial(w http.ResponseWriter, r *http.Request) {
	m, err := h.svc.RejectMaterial(r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, m)
}

func (h *Handler) IssueMaterial(w http.ResponseWriter, r *http.Request) {
	m, err := h.svc.IssueMaterial(r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, m)
}

func (h *Handler) ReturnMaterial(w http.ResponseWriter, r *http.Request) {
	m, err := h.svc.ReturnMaterial(r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, m)
}

func (h *Handler) InitiateShift(w http.ResponseWriter, r *http.Request) {
	var req initiateShiftReq
	if err := decodeJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, errBody(err.Error()))
		return
	}
	eq := make([]domain.EquipmentItem, len(req.Equipment))
	for i, e := range req.Equipment {
		eq[i] = domain.EquipmentItem{Name: e.Name, Present: e.Present}
	}
	sh, err := h.svc.InitiateShift(
		domain.RangerID(req.OutgoingRanger),
		domain.RangerID(req.IncomingRanger),
		domain.DispatcherID(req.DispatcherID),
		eq,
		req.ReturnedToStation,
	)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, sh)
}

func (h *Handler) VerifyShiftEquipment(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Equipment []equipmentItemReq `json:"equipment"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, errBody(err.Error()))
		return
	}
	eq := make([]domain.EquipmentItem, len(req.Equipment))
	for i, e := range req.Equipment {
		eq[i] = domain.EquipmentItem{Name: e.Name, Present: e.Present}
	}
	sh, err := h.svc.VerifyShiftEquipment(r.PathValue("id"), eq)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, sh)
}

func (h *Handler) CompleteShift(w http.ResponseWriter, r *http.Request) {
	sh, err := h.svc.CompleteShift(r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, sh)
}

func (h *Handler) SyncOffline(w http.ResponseWriter, r *http.Request) {
	var req syncReq
	if err := decodeJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, errBody(err.Error()))
		return
	}
	entries := make([]dispatch.OfflineEntry, 0, len(req.Entries))
	for _, e := range req.Entries {
		ts := time.Now()
		if e.Timestamp > 0 {
			ts = time.UnixMilli(e.Timestamp)
		}
		entries = append(entries, dispatch.OfflineEntry{
			ID:        e.ID,
			Type:      dispatch.EntryType(e.Type),
			Timestamp: ts,
			Payload:   e.Payload,
		})
	}
	added := h.svc.EnqueueOffline(entries)
	result := h.svc.SyncOffline()
	writeJSON(w, http.StatusOK, map[string]any{
		"enqueued":      added,
		"synced":        result.Synced,
		"failed":        result.Failed,
		"skipped":       result.Skipped,
		"manual_review": len(h.svc.ListManualReview()),
	})
}

func (h *Handler) ListManualReview(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, h.svc.ListManualReview())
}

func (h *Handler) ResolveManualReview(w http.ResponseWriter, r *http.Request) {
	if err := h.svc.ResolveManualReview(r.PathValue("id")); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "resolved"})
}
