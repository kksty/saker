package api

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/model"
)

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
