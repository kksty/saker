package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/model"
)

type documentHistoryRow struct {
	Revision  uint64 `json:"revision"`
	UpdatedAt string `json:"updated_at"`
	UpdatedBy string `json:"updated_by"`
	Text      string `json:"text"`
}

func TestDocumentHistorySignsOperatorAndCommanderWrites(t *testing.T) {
	s, p := newBindingServer(t)

	if rec := call(t, s, http.MethodPut, "/api/documents/scope", map[string]any{
		"text": "10.0.0.0/24", "revision": 0,
	}); rec.Code != http.StatusOK {
		t.Fatalf("operator save = %d %s", rec.Code, rec.Body.String())
	}
	rows := documentHistory(t, s, "scope")
	if len(rows) != 1 || rows[0].UpdatedBy != collab.OperatorID {
		t.Fatalf("operator save signed as %+v, want operator", rows)
	}
	if strings.TrimSpace(rows[0].UpdatedAt) == "" || strings.HasPrefix(rows[0].UpdatedAt, "0001-01-01") {
		t.Fatalf("operator save has no recorded time: %+v", rows[0])
	}

	run, _ := s.Store.AddRun(model.Run{Purpose: "commander"})
	s.NativeMessageLookup = func(id string) (NativeMessage, bool) {
		if id != "evt-op-goal" {
			return NativeMessage{}, false
		}
		return NativeMessage{IOAMessageID: "ioa-op-goal", EventID: "evt-op-goal",
			From: collab.OperatorID, To: collab.CommanderID, Text: "把终点改短"}, true
	}
	g, err := p.Store.AddGoal(model.Goal{Statement: "旧终点", UpdatedBy: collab.OperatorID})
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(map[string]any{
		"statement": "新终点", "operator_message_id": "evt-op-goal", "revision": s.Store.GoalRevision(g.ID),
	})
	req := httptest.NewRequest(http.MethodPost, "/api/goals/"+g.ID+"/update", bytes.NewReader(body))
	req = req.WithContext(WithIdentity(req.Context(), collab.Identity{ParticipantID: collab.CommanderID, RunID: run.ID}))
	mux := http.NewServeMux()
	s.Register(mux)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("commander goal edit = %d %s", rec.Code, rec.Body.String())
	}
	if got := s.goalByID(g.ID); got.UpdatedBy != run.ID {
		t.Fatalf("commander edit signed as %q, want the run id %q", got.UpdatedBy, run.ID)
	}

	goalRows := documentHistory(t, s, "goal")
	if len(goalRows) < 2 {
		t.Fatalf("goal history rows = %d, want the seed revision and the edit", len(goalRows))
	}
	if goalRows[0].UpdatedBy != run.ID || goalRows[0].Text != "新终点" {
		t.Fatalf("commander revision = %+v, want run %s", goalRows[0], run.ID)
	}
	if goalRows[1].UpdatedBy != collab.OperatorID || goalRows[1].Text != "旧终点" {
		t.Fatalf("operator revision = %+v, want operator", goalRows[1])
	}

	rev := s.Store.GoalRevision(g.ID)
	if rec := call(t, s, http.MethodPost, "/api/goals/"+g.ID+"/update", map[string]any{
		"statement": "操作员改回", "revision": rev,
	}); rec.Code != http.StatusOK {
		t.Fatalf("operator goal edit = %d %s", rec.Code, rec.Body.String())
	}
	if got := s.goalByID(g.ID); got.UpdatedBy != collab.OperatorID {
		t.Fatalf("operator edit signed as %q, want operator", got.UpdatedBy)
	}
}

func TestDocumentAuthorRefusesUnattributableWriters(t *testing.T) {
	req := func(id *collab.Identity, actor string) *http.Request {
		r := httptest.NewRequest(http.MethodPut, "/api/documents/scope", nil)
		if id != nil {
			r = r.WithContext(WithIdentity(r.Context(), *id))
		}
		if actor != "" {
			r.Header.Set("X-Saker-Actor", actor)
		}
		return r
	}
	if got := documentAuthor(req(nil, "")); got != collab.OperatorID {
		t.Fatalf("operator request signed as %q", got)
	}
	if got := documentAuthor(req(&collab.Identity{ParticipantID: "pt_exec"}, "")); got != "" {
		t.Fatalf("a session without a run was signed as %q", got)
	}
	if got := documentAuthor(req(nil, collab.CommanderID)); got != "" {
		t.Fatalf("an unattributed commander claim was signed as %q", got)
	}
	if got := documentAuthor(req(&collab.Identity{ParticipantID: collab.CommanderID, RunID: "r_cmd"}, "")); got != "r_cmd" {
		t.Fatalf("a commander round signed as %q", got)
	}
}

func documentHistory(t *testing.T, s *Server, kind string) []documentHistoryRow {
	t.Helper()
	rec := call(t, s, http.MethodGet, "/api/documents/"+kind+"/history", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("history %s = %d %s", kind, rec.Code, rec.Body.String())
	}
	var out struct {
		Revisions []documentHistoryRow `json:"revisions"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out.Revisions
}
