package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/retrieval"
	"github.com/kksty/saker/internal/store"
)

func TestExperienceEndpointRecallsDeadEndForIntent(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	ev, err := st.AddEvidence(model.Evidence{URI: "in_1/proof.txt", Name: "proof.txt"})
	if err != nil {
		t.Fatal(err)
	}
	src, err := st.AddFact(model.Fact{Kind: "vuln", Title: "已核验来源", EvidenceIDs: []string{ev.ID}})
	if err != nil {
		t.Fatal(err)
	}
	p, _, err := st.UpsertPlaybook(model.Playbook{
		Title: "Redis dead end", When: "条件", Outcome: model.PlaybookDeadEnd,
		Origin: model.PlaybookFromExecutor, FromFactIDs: []string{src.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	in, err := st.CreateIntent(model.Intent{Title: "redis"})
	if err != nil {
		t.Fatal(err)
	}
	s := New(st, nil, t.TempDir(), t.TempDir())
	mux := http.NewServeMux()
	s.Register(mux)
	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/api/experience?intent="+in.ID+"&projection=index", nil))
	if rr.Code != http.StatusOK {
		t.Fatalf("GET /api/experience = %d: %s", rr.Code, rr.Body.String())
	}
	var page retrieval.ExperiencePage
	if err := json.Unmarshal(rr.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	if len(page.Candidates) != 1 || page.Candidates[0].Playbook.ID != p.ID {
		t.Fatalf("dead_end recall = %+v, want %s", page.Candidates, p.ID)
	}
	row := page.Candidates[0]
	if row.Playbook.Outcome != model.PlaybookDeadEnd || row.Score != 3 || row.Playbook.Status != model.PlaybookConfirmed {
		t.Fatalf("dead_end recall row = %+v, want confirmed outcome and lexical 1 + confirmation 2", row)
	}
}
