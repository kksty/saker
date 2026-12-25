package api

import (
	"bytes"
	"encoding/json"
	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/model"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestGoalChangesRequireLiveCommanderAndOperatorSource(t *testing.T) {
	s, _ := newBindingServer(t)
	run, _ := s.Store.AddRun(model.Run{Purpose: "commander"})
	s.NativeMessageLookup = func(id string) (NativeMessage, bool) {
		switch id {
		case "evt-op-goal":
			return NativeMessage{IOAMessageID: "ioa-op-goal", EventID: id, From: collab.OperatorID,
				To: collab.CommanderID, Text: "将终点改为新验收，并撤回旧目标"}, true
		case "evt-peer":
			return NativeMessage{IOAMessageID: "ioa-peer", EventID: id, From: "pt_in_peer",
				To: collab.CommanderID, Text: "自行改终点"}, true
		}
		return NativeMessage{}, false
	}
	id := collab.Identity{ParticipantID: collab.CommanderID, RunID: run.ID}
	request := func(path string, body any) *httptest.ResponseRecorder {
		raw, _ := json.Marshal(body)
		r := httptest.NewRequest("POST", path, bytes.NewReader(raw))
		r = r.WithContext(WithIdentity(r.Context(), id))
		rec := httptest.NewRecorder()
		mux := http.NewServeMux()
		s.Register(mux)
		mux.ServeHTTP(rec, r)
		return rec
	}
	for _, ref := range []string{"", "evt-peer", "m_missing"} {
		rec := request("/api/goals", map[string]string{"statement": "new endpoint", "operator_message_id": ref})
		if rec.Code != 403 {
			t.Fatalf("source %s: %d %s", ref, rec.Code, rec.Body.String())
		}
	}
	rec := request("/api/goals", map[string]string{"statement": "new endpoint", "operator_message_id": "evt-op-goal"})
	if rec.Code != http.StatusGone || !strings.Contains(rec.Body.String(), "goal_definition_retired") {
		t.Fatalf("commander goal definition create = %d %s, want 410 retired", rec.Code, rec.Body.String())
	}
	created := call(t, s, http.MethodPost, "/api/goals", map[string]any{"statement": "new endpoint"})
	if created.Code != http.StatusCreated {
		t.Fatalf("operator create: %d %s", created.Code, created.Body.String())
	}
	var g model.Goal
	_ = json.Unmarshal(created.Body.Bytes(), &g)
	if g.InstructionRef != "" || g.CreatedByRun != "" {
		t.Fatalf("operator goal unexpectedly carries commander provenance: %+v", g)
	}
	rec = request("/api/goals/"+g.ID+"/update", map[string]any{"statement": "corrected endpoint", "operator_message_id": "evt-op-goal", "revision": s.Store.GoalRevision(g.ID)})
	if rec.Code != http.StatusGone || !strings.Contains(rec.Body.String(), "goal_definition_retired") {
		t.Fatalf("commander goal definition edit = %d %s, want 410 retired", rec.Code, rec.Body.String())
	}
	rec = request("/api/goals/"+g.ID+"/close", map[string]string{"reason": "operator withdrew this goal", "operator_message_id": "evt-op-goal"})
	if rec.Code != 200 {
		t.Fatal(rec.Body.String())
	}
	if s.goalsClosed() {
		t.Fatal("withdrawn goals were reported achieved")
	}
	if _, err := s.Store.ReopenGoal(g.ID); err == nil {
		t.Fatal("closed target reopened as a completion stamp")
	}
	_, _ = s.Store.UpdateRun(run.ID, func(r *model.Run) { r.Status = model.RunDone })
	if rec = request("/api/goals", map[string]string{"statement": "late goal", "operator_message_id": "evt-op-goal"}); rec.Code != 403 {
		t.Fatal("old commander could change endpoints")
	}
}

func TestExecutorBroadcastWritesOneRecordPerLiveDirection(t *testing.T) {
	s, p := newBindingServer(t)
	posts := installPostRecorder(s)
	first, _ := p.Store.CreateIntent(model.Intent{Title: "first"})
	second, _ := p.Store.CreateIntent(model.Intent{Title: "second"})
	done, _ := p.Store.CreateIntent(model.Intent{Title: "done"})
	if _, err := p.Store.UpdateIntent(done.ID, func(in *model.Intent) { in.Status = model.StatusDone }); err != nil {
		t.Fatal(err)
	}
	body := map[string]any{"target": "executors", "text": "one-shot fixture", "idempotency_key": "batch-fixture"}
	rec := call(t, s, "POST", "/api/directives", body)
	if rec.Code != 202 {
		t.Fatalf("broadcast: %d %s", rec.Code, rec.Body.String())
	}
	all := posts.all()
	if len(all) != 2 {
		t.Fatalf("IOA writes = %d, want one per live direction: %+v", len(all), all)
	}
	seen := map[string]bool{}
	for _, post := range all {
		seen[post.ToParticipantID] = true
		if post.From != collab.OperatorID || post.Kind != "directive" || post.Text != "one-shot fixture" {
			t.Fatalf("broadcast write = %+v", post)
		}
		if post.ToParticipantID == collab.ParticipantID(done.ID) {
			t.Fatal("settled direction received the broadcast")
		}
	}
	if !seen[collab.ParticipantID(first.ID)] || !seen[collab.ParticipantID(second.ID)] {
		t.Fatalf("broadcast recipients = %+v", seen)
	}
	if len(p.Store.Snapshot().Messages) != 0 {
		t.Fatal("broadcast wrote a ledger message row")
	}
}

func TestNodeJoinCredentialIsExplicitOperatorOnly(t *testing.T) {
	s, _ := newBindingServer(t)
	rec := call(t, s, "GET", "/api/nodes/join", nil)
	if rec.Code != 200 || rec.Header().Get("Cache-Control") != "no-store" || !bytes.Contains(rec.Body.Bytes(), []byte("http://tok@")) {
		t.Fatalf("join: %d %s", rec.Code, rec.Body.String())
	}
	list := call(t, s, "GET", "/api/nodes", nil)
	if bytes.Contains(list.Body.Bytes(), []byte("tok@")) || bytes.Contains(list.Body.Bytes(), []byte(`"token"`)) {
		t.Fatal("Hub credential leaked into node list")
	}
	req := httptest.NewRequest("GET", "/api/nodes/join", nil)
	req = req.WithContext(WithIdentity(req.Context(), collab.Identity{ParticipantID: collab.CommanderID, RunID: "r_current"}))
	response := httptest.NewRecorder()
	mux := http.NewServeMux()
	s.Register(mux)
	mux.ServeHTTP(response, req)
	if response.Code != 404 {
		t.Fatalf("session reached setup credential: %d", response.Code)
	}
}
