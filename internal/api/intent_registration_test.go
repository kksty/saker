package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/model"
)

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
	if want := collab.ParticipantID(source.ID); registered.CreatedBy != want {
		t.Fatalf("created_by = %q, want %q", registered.CreatedBy, want)
	}
	if stored, ok := p.Store.GetIntent(registered.ID); !ok || stored.Title != registered.Title {
		t.Fatalf("registered intent is not in the ledger: %+v", stored)
	}
	if runs := p.Store.Runs(); len(runs) != 0 {
		t.Fatalf("registering started a run: %+v", runs)
	}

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
	if want := collab.ParticipantID(source.ID); run.DispatchedBy != want {
		t.Fatalf("run.dispatched_by = %q, want the dispatching participant %q", run.DispatchedBy, want)
	}
	if rec := participantCall(t, s, id, http.MethodPost, "/api/intents/"+registered.ID+"/run", nil); rec.Code != http.StatusConflict {
		t.Fatalf("second participant dispatch = %d, want 409", rec.Code)
	}
}

func TestParticipantDispatchRefusesNonPendingDirections(t *testing.T) {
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
		i.ParkReason = "指挥官决定先不做"
	}); err != nil {
		t.Fatal(err)
	}

	rec := participantCall(t, s, id, http.MethodPost, "/api/intents/"+parked.ID+"/run", nil)
	if rec.Code != http.StatusConflict {
		t.Fatalf("dispatch parked = %d %s, want 409", rec.Code, rec.Body.String())
	}
	if got, ok := p.Store.GetIntent(parked.ID); !ok || got.Status != model.StatusParked {
		t.Fatalf("parked intent changed: %+v", got)
	}
	if runs := p.Store.Runs(); len(runs) != 0 {
		t.Fatalf("a parked direction was dispatched: %+v", runs)
	}
}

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
