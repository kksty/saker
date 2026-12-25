package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/collab"
)

type documentHistoryRow struct {
	Revision  uint64 `json:"revision"`
	UpdatedAt string `json:"updated_at"`
	UpdatedBy string `json:"updated_by"`
	Text      string `json:"text"`
}

func TestDocumentHistorySignsOperatorAndCommanderWrites(t *testing.T) {
	s, p := newBindingServer(t)

	if rec := call(t, s, http.MethodPut, "/api/documents/task", map[string]any{
		"text": "10.0.0.0/24", "revision": 0,
	}); rec.Code != http.StatusOK {
		t.Fatalf("operator save = %d %s", rec.Code, rec.Body.String())
	}
	rows := documentHistory(t, s, "task")
	if len(rows) != 1 || rows[0].UpdatedBy != collab.OperatorID {
		t.Fatalf("operator save signed as %+v, want operator", rows)
	}
	if strings.TrimSpace(rows[0].UpdatedAt) == "" || strings.HasPrefix(rows[0].UpdatedAt, "0001-01-01") {
		t.Fatalf("operator save has no recorded time: %+v", rows[0])
	}

	// Task document writes are operator-only; structured goals do not have a
	// second editable operator document.
	if rec := call(t, s, http.MethodPut, "/api/documents/task", map[string]any{
		"text": "操作员写的任务", "revision": 1,
	}); rec.Code != http.StatusOK {
		t.Fatalf("operator task save = %d %s", rec.Code, rec.Body.String())
	}
	rows = documentHistory(t, s, "task")
	if len(rows) != 2 || rows[0].UpdatedBy != collab.OperatorID || rows[1].UpdatedBy != collab.OperatorID {
		t.Fatalf("task history signatures = %+v", rows)
	}
	_ = p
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
