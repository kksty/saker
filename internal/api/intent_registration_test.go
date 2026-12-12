package api

// 4.3 folds the proposal chain into the intent itself: an executor registers
// its next step through the same POST /api/intents path the commander uses. The
// row it writes is a pending intent attributed to the registering participant,
// and registering is plan and trace rather than a dispatch: no run starts.
//
// Dispatch is no longer commander-only: the participant face can start a
// pending row (its own or a peer's) through the same handler the project face
// uses, so the paused/closing/deleting gates, project capacity and CAS claim
// are identical and a second caller gets the same 409. The dispatcher is
// recorded on the run so the ledger says who started it.
//
// Falsification (the 4.3 pre-state): the participant mux had no
// POST /api/intents route, so this request answered 404, and the only way an
// executor could ask for the next step was a proposal that a commander had to
// approve (CAS version) and dispatch (second CAS version) before any intent
// existed.

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/model"
)

// participantCall serves one request on the participant face with a resolved
// collab identity, the way the hub mounts it.
func participantCall(t *testing.T, s *Server, id collab.Identity, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatal(err)
		}
	}
	req := httptest.NewRequest(method, path, &buf)
	req = req.WithContext(WithIdentity(req.Context(), id))
	rec := httptest.NewRecorder()
	s.AgentHandler().ServeHTTP(rec, req)
	return rec
}

func TestExecutorRegistersAPendingIntentOnTheParticipantSurface(t *testing.T) {
	s, p := newBindingServer(t)
	s.Collab = collab.NewRegistry(time.Hour)
	// The executor speaks from a running direction, exactly as a real run does.
	source, err := p.Store.CreateIntent(model.Intent{Title: "来源意图", Description: "d"})
	if err != nil {
		t.Fatal(err)
	}
	id, err := s.Collab.Issue(collab.Identity{
		ProjectID: p.ID, ParticipantID: collab.ParticipantID(source.ID),
		IntentID: source.ID, RunID: "r_src", Generation: 1,
	})
	if err != nil {
		t.Fatal(err)
	}

	rec := participantCall(t, s, id, http.MethodPost, "/api/intents", map[string]any{
		"title":         "验证 /api/admin 的未授权读取",
		"description":   "来源：上一轮观察到未鉴权响应，先验证读取面和数据范围",
		"eval":          "能复现未授权读取并落一条带证据的事实",
		"from_fact_ids": []string{},
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("register: %d %s", rec.Code, rec.Body.String())
	}
	var registered model.Intent
	if err := json.Unmarshal(rec.Body.Bytes(), &registered); err != nil {
		t.Fatalf("decode intent: %v (%s)", err, rec.Body.String())
	}
	if registered.ID == "" {
		t.Fatal("registration returned no intent id")
	}
	if registered.Status != model.StatusPending {
		t.Fatalf("registered intent status = %q, want %q", registered.Status, model.StatusPending)
	}
	// The author is the server-issued participant identity, not a caller claim.
	if want := collab.ParticipantID(source.ID); registered.CreatedBy != want {
		t.Fatalf("created_by = %q, want %q", registered.CreatedBy, want)
	}
	if stored, ok := p.Store.GetIntent(registered.ID); !ok || stored.Title != registered.Title {
		t.Fatalf("registered intent is not in the ledger: %+v", stored)
	}
	if runs := p.Store.Runs(); len(runs) != 0 {
		t.Fatalf("registering started a run: %+v", runs)
	}

	// The same identity may dispatch the row it just registered: the run that
	// found the next step does not have to wait for a commander round.
	rec = participantCall(t, s, id, http.MethodPost, "/api/intents/"+registered.ID+"/run", nil)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("participant dispatch: %d %s", rec.Code, rec.Body.String())
	}
	var dispatched struct {
		RunID    string `json:"run_id"`
		IntentID string `json:"intent_id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &dispatched); err != nil {
		t.Fatalf("decode dispatch: %v (%s)", err, rec.Body.String())
	}
	claimed, ok := p.Store.GetIntent(registered.ID)
	if !ok || claimed.Status != model.StatusRunning || claimed.RunID != dispatched.RunID {
		t.Fatalf("claimed intent = %+v, run %q", claimed, dispatched.RunID)
	}
	run, ok := p.Store.GetRun(dispatched.RunID)
	if !ok {
		t.Fatalf("dispatched run %q is missing", dispatched.RunID)
	}
	found := false
	for _, row := range run.Infos {
		if strings.Contains(row, collab.ParticipantID(source.ID)) {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("run infos %v do not name the dispatching participant %q", run.Infos, collab.ParticipantID(source.ID))
	}
	// A second dispatch is the same conflict the project face would return.
	if rec := participantCall(t, s, id, http.MethodPost, "/api/intents/"+registered.ID+"/run", nil); rec.Code != http.StatusConflict {
		t.Fatalf("second participant dispatch = %d, want 409", rec.Code)
	}
}

// A parked row is dispatchable from the participant face too: a park is a
// decision the executors can revisit when the premise changes, and the claim is
// the shared one (it clears the park and stop fields). A terminal row stays
// refused by store admission — there is nothing to run — and that refusal is the
// same 409 the project face gets.
func TestParticipantDispatchStartsParkedAndRefusesDone(t *testing.T) {
	s, p := newBindingServer(t)
	s.Collab = collab.NewRegistry(time.Hour)
	source, err := p.Store.CreateIntent(model.Intent{Title: "来源意图"})
	if err != nil {
		t.Fatal(err)
	}
	id, err := s.Collab.Issue(collab.Identity{
		ProjectID: p.ID, ParticipantID: collab.ParticipantID(source.ID),
		IntentID: source.ID, RunID: "r_src", Generation: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	parked, err := p.Store.CreateIntent(model.Intent{Title: "已停放的意图"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Store.UpdateIntent(parked.ID, func(i *model.Intent) {
		i.Status = model.StatusParked
		i.ParkReason = "前提没成立，先不做"
	}); err != nil {
		t.Fatal(err)
	}

	rec := participantCall(t, s, id, http.MethodPost, "/api/intents/"+parked.ID+"/run", nil)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("dispatch parked = %d %s, want the shared claim to start it", rec.Code, rec.Body.String())
	}
	waitFor(t, 5*time.Second, func() bool {
		got, ok := p.Store.GetIntent(parked.ID)
		return ok && got.Status != model.StatusParked
	})
	started, _ := p.Store.GetIntent(parked.ID)
	run, _ := p.Store.GetRun(started.RunID)
	if run.StartedBy != id.ParticipantID {
		t.Fatalf("run started_by = %q, want the participant %q", run.StartedBy, id.ParticipantID)
	}

	done, err := p.Store.CreateIntent(model.Intent{Title: "已经完成的意图"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Store.UpdateIntent(done.ID, func(i *model.Intent) { i.Status = model.StatusDone }); err != nil {
		t.Fatal(err)
	}
	rec = participantCall(t, s, id, http.MethodPost, "/api/intents/"+done.ID+"/run", nil)
	if rec.Code != http.StatusConflict {
		t.Fatalf("dispatch done = %d %s, want the admission 409", rec.Code, rec.Body.String())
	}
}

// The proposal chain is gone, routes included: a client that still calls it gets
// the same 404 on both faces as any other removed route.
func TestProposalRoutesAreGone(t *testing.T) {
	s, p := newBindingServer(t)
	s.Collab = collab.NewRegistry(time.Hour)
	source, err := p.Store.CreateIntent(model.Intent{Title: "来源意图"})
	if err != nil {
		t.Fatal(err)
	}
	id, err := s.Collab.Issue(collab.Identity{
		ProjectID: p.ID, ParticipantID: collab.ParticipantID(source.ID),
		IntentID: source.ID, RunID: "r_src", Generation: 1,
	})
	if err != nil {
		t.Fatal(err)
	}

	mux := http.NewServeMux()
	s.Register(mux)
	for _, tc := range []struct{ method, path string }{
		{http.MethodPost, "/api/proposals"},
		{http.MethodGet, "/api/proposals"},
		{http.MethodPost, "/api/proposals/pr_1/approve"},
		{http.MethodPost, "/api/proposals/pr_1/reject"},
		{http.MethodPost, "/api/proposals/pr_1/dispatch"},
	} {
		req := httptest.NewRequest(tc.method, tc.path, nil)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Errorf("project %s %s = %d, want 404", tc.method, tc.path, rec.Code)
		}
	}
	for _, tc := range []struct{ method, path string }{
		{http.MethodPost, "/api/proposals"},
		{http.MethodGet, "/api/proposals/pr_1"},
		{http.MethodPost, "/api/proposals/pr_1/withdraw"},
	} {
		if rec := participantCall(t, s, id, tc.method, tc.path, nil); rec.Code != http.StatusNotFound {
			t.Errorf("participant %s %s = %d, want 404", tc.method, tc.path, rec.Code)
		}
	}
}
