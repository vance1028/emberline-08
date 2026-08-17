package httpapi

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/hualong/dispatch/internal/dispatch"
	"github.com/hualong/dispatch/internal/store"
)

func newTestRouter() (http.Handler, *dispatch.Service) {
	svc := dispatch.New(store.New(), dispatch.DefaultConfig())
	return NewRouter(svc), svc
}

func doRequest(t *testing.T, h http.Handler, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatalf("encode body: %v", err)
		}
	}
	req := httptest.NewRequest(method, path, &buf)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w
}

func decodeBody(t *testing.T, w *httptest.ResponseRecorder, dst any) {
	t.Helper()
	if err := json.NewDecoder(w.Body).Decode(dst); err != nil {
		t.Fatalf("decode response body: %v (body=%s)", err, w.Body.String())
	}
}

func TestHTTP_DispatchTaskAndCheckIn(t *testing.T) {
	router, svc := newTestRouter()

	// Register a ranger.
	w := doRequest(t, router, "POST", "/api/rangers", registerRangerReq{ID: "r1", Name: "Li", Grid: "G1"})
	if w.Code != http.StatusCreated {
		t.Fatalf("register ranger: %d %s", w.Code, w.Body.String())
	}

	// Dispatch a task.
	w = doRequest(t, router, "POST", "/api/tasks", dispatchTaskReq{
		GridID: "G1", AssigneeType: "ranger", AssigneeID: "r1", DispatcherID: "disp1",
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("dispatch: %d %s", w.Code, w.Body.String())
	}
	var taskResp struct {
		Task struct {
			ID    string `json:"id"`
			State string `json:"state"`
		} `json:"task"`
		Queued bool `json:"queued"`
	}
	decodeBody(t, w, &taskResp)
	if taskResp.Queued {
		t.Fatal("expected task not queued")
	}
	if taskResp.Task.State != "assigned" {
		t.Fatalf("state = %s, want assigned", taskResp.Task.State)
	}

	// Accept and start the task.
	if w := doRequest(t, router, "POST", "/api/tasks/"+taskResp.Task.ID+"/accept", nil); w.Code != http.StatusOK {
		t.Fatalf("accept: %d", w.Code)
	}
	if w := doRequest(t, router, "POST", "/api/tasks/"+taskResp.Task.ID+"/start", nil); w.Code != http.StatusOK {
		t.Fatalf("start: %d", w.Code)
	}

	// Check-in.
	w = doRequest(t, router, "POST", "/api/checkins", recordCheckInReq{RangerID: "r1", GridID: "G1"})
	if w.Code != http.StatusCreated {
		t.Fatalf("check-in: %d %s", w.Code, w.Body.String())
	}

	// Complete the task.
	w = doRequest(t, router, "POST", "/api/tasks/"+taskResp.Task.ID+"/complete", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("complete: %d %s", w.Code, w.Body.String())
	}

	// Grid should be free now.
	w = doRequest(t, router, "GET", "/api/grids/G1", nil)
	var gridResp struct {
		Occupied bool `json:"occupied"`
	}
	decodeBody(t, w, &gridResp)
	if gridResp.Occupied {
		t.Fatal("expected grid G1 to be free after task completion")
	}

	// Check-in with no active task → error.
	w = doRequest(t, router, "POST", "/api/checkins", recordCheckInReq{RangerID: "r1", GridID: "G1"})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("check-in without task: %d, want 400", w.Code)
	}

	_ = svc // keep reference
}

func TestHTTP_ReportFireEvent(t *testing.T) {
	router, _ := newTestRouter()

	// Fire without photo → 400.
	w := doRequest(t, router, "POST", "/api/events", reportEventReq{
		ReporterID: "r1", GridID: "G1", Severity: "fire", HasPhoto: false, HasLocation: true,
	})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("fire without photo: %d, want 400", w.Code)
	}

	// Fire with photo and location → 201.
	w = doRequest(t, router, "POST", "/api/events", reportEventReq{
		ReporterID: "r1", GridID: "G1", Severity: "fire", HasPhoto: true, HasLocation: true, Description: "smoke",
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("fire report: %d %s", w.Code, w.Body.String())
	}
	var ev struct {
		ID       string `json:"id"`
		State    string `json:"state"`
		Severity string `json:"severity"`
	}
	decodeBody(t, w, &ev)
	if ev.State != "pending" {
		t.Fatalf("state = %s, want pending", ev.State)
	}

	// Respond to the event.
	w = doRequest(t, router, "POST", "/api/events/"+ev.ID+"/respond", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("respond: %d %s", w.Code, w.Body.String())
	}
	decodeBody(t, w, &ev)
	if ev.State != "responded" {
		t.Fatalf("state = %s, want responded", ev.State)
	}
}

func TestHTTP_MaterialFlow(t *testing.T) {
	router, _ := newTestRouter()

	// Request material without purpose → 400.
	w := doRequest(t, router, "POST", "/api/materials", requestMaterialReq{
		RangerID: "r1", DispatcherID: "disp", Item: "extinguisher", Quantity: 1, Purpose: "",
	})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("material without purpose: %d, want 400", w.Code)
	}

	// Request with purpose → 201.
	w = doRequest(t, router, "POST", "/api/materials", requestMaterialReq{
		RangerID: "r1", DispatcherID: "disp", Item: "extinguisher", Quantity: 1, Purpose: "fire risk patrol",
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("material request: %d %s", w.Code, w.Body.String())
	}
	var mat struct {
		ID    string `json:"id"`
		State string `json:"state"`
	}
	decodeBody(t, w, &mat)

	// Issue without approval → 409 (conflict / approval required).
	w = doRequest(t, router, "POST", "/api/materials/"+mat.ID+"/issue", nil)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("issue without approval: %d, want 400", w.Code)
	}

	// Approve.
	w = doRequest(t, router, "POST", "/api/materials/"+mat.ID+"/approve?dispatcher=disp2", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("approve: %d %s", w.Code, w.Body.String())
	}

	// Issue.
	w = doRequest(t, router, "POST", "/api/materials/"+mat.ID+"/issue", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("issue: %d %s", w.Code, w.Body.String())
	}
	decodeBody(t, w, &mat)
	if mat.State != "issued" {
		t.Fatalf("state = %s, want issued", mat.State)
	}
}

func TestHTTP_OfflineSync(t *testing.T) {
	router, svc := newTestRouter()

	// Set up a ranger and an active task so offline check-ins can be applied.
	doRequest(t, router, "POST", "/api/rangers", registerRangerReq{ID: "r1", Name: "Test", Grid: "G1"})
	w := doRequest(t, router, "POST", "/api/tasks", dispatchTaskReq{
		GridID: "G1", AssigneeType: "ranger", AssigneeID: "r1", DispatcherID: "disp",
	})
	var taskResp struct {
		Task struct {
			ID string `json:"id"`
		} `json:"task"`
	}
	decodeBody(t, w, &taskResp)
	doRequest(t, router, "POST", "/api/tasks/"+taskResp.Task.ID+"/accept", nil)

	// Build offline entries.
	checkInPayload, _ := json.Marshal(map[string]any{
		"id": "ci-off-http", "ranger_id": "r1", "grid_id": "G1", "source": "offline",
	})
	eventPayload, _ := json.Marshal(map[string]any{
		"id": "ev-off-http", "reporter_id": "r1", "grid_id": "G1", "severity": "warning", "state": "pending",
	})

	syncBody := syncReq{Entries: []offlineEntryReq{
		{ID: "ci-off-http", Type: "checkin", Timestamp: 1736000000000, Payload: eventPayload}, // note: deliberately wrong type/payload match tested below
		{ID: "ev-off-http", Type: "event", Timestamp: 1736000001000, Payload: eventPayload},
	}}
	// Fix the first entry to use the correct payload.
	syncBody.Entries[0].Payload = checkInPayload

	w = doRequest(t, router, "POST", "/api/sync", syncBody)
	if w.Code != http.StatusOK {
		t.Fatalf("sync: %d %s", w.Code, w.Body.String())
	}
	var syncResp struct {
		Synced       int `json:"synced"`
		Failed       int `json:"failed"`
		ManualReview int `json:"manual_review"`
	}
	decodeBody(t, w, &syncResp)
	if syncResp.Synced != 2 {
		t.Fatalf("synced = %d, want 2", syncResp.Synced)
	}
	if syncResp.Failed != 0 {
		t.Fatalf("failed = %d, want 0", syncResp.Failed)
	}

	// Verify the event is in the store.
	if _, ok := svc.Store().GetEvent("ev-off-http"); !ok {
		t.Fatal("offline event not found in store")
	}
	// Verify the check-in is in the store.
	if _, ok := svc.Store().GetCheckIn("ci-off-http"); !ok {
		t.Fatal("offline check-in not found in store")
	}

	// Re-sync (idempotent) → 0 synced.
	w = doRequest(t, router, "POST", "/api/sync", syncBody)
	decodeBody(t, w, &syncResp)
	if syncResp.Synced != 0 {
		t.Fatalf("re-sync synced = %d, want 0 (idempotent)", syncResp.Synced)
	}
}

func TestHTTP_ShiftHandover(t *testing.T) {
	router, _ := newTestRouter()

	// Initiate without returning to station → 400.
	w := doRequest(t, router, "POST", "/api/shifts", initiateShiftReq{
		OutgoingRanger: "r1", IncomingRanger: "r2", DispatcherID: "disp",
		Equipment: []equipmentItemReq{{Name: "radio", Present: true}}, ReturnedToStation: false,
	})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("shift without return: %d, want 400", w.Code)
	}

	// Initiate with return → 201.
	w = doRequest(t, router, "POST", "/api/shifts", initiateShiftReq{
		OutgoingRanger: "r1", IncomingRanger: "r2", DispatcherID: "disp",
		Equipment:         []equipmentItemReq{{Name: "radio", Present: true}, {Name: "GPS", Present: true}},
		ReturnedToStation: true,
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("initiate shift: %d %s", w.Code, w.Body.String())
	}
	var shift struct {
		ID    string `json:"id"`
		State string `json:"state"`
	}
	decodeBody(t, w, &shift)

	// Complete without verification → 400.
	w = doRequest(t, router, "POST", "/api/shifts/"+shift.ID+"/complete", nil)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("complete without verify: %d, want 400", w.Code)
	}

	// Verify with missing equipment → 400.
	w = doRequest(t, router, "POST", "/api/shifts/"+shift.ID+"/verify", struct {
		Equipment []equipmentItemReq `json:"equipment"`
	}{
		Equipment: []equipmentItemReq{{Name: "radio", Present: true}, {Name: "GPS", Present: false}},
	})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("verify with missing equipment: %d, want 400", w.Code)
	}

	// Verify with all present → 200.
	w = doRequest(t, router, "POST", "/api/shifts/"+shift.ID+"/verify", struct {
		Equipment []equipmentItemReq `json:"equipment"`
	}{
		Equipment: []equipmentItemReq{{Name: "radio", Present: true}, {Name: "GPS", Present: true}},
	})
	if w.Code != http.StatusOK {
		t.Fatalf("verify: %d %s", w.Code, w.Body.String())
	}
	decodeBody(t, w, &shift)
	if shift.State != "equipment_verified" {
		t.Fatalf("state = %s, want equipment_verified", shift.State)
	}

	// Complete → 200.
	w = doRequest(t, router, "POST", "/api/shifts/"+shift.ID+"/complete", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("complete: %d %s", w.Code, w.Body.String())
	}
	decodeBody(t, w, &shift)
	if shift.State != "completed" {
		t.Fatalf("state = %s, want completed", shift.State)
	}
}
