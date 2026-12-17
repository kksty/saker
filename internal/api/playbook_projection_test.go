package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

// The native read tool shows only index fields on lists and source/body on a
// single-id read. Without a projection the API carried every row's body,
// pattern and append-only history to those calls, so the list paid for bodies
// the model never saw. These projections must preserve the web default while
// trimming exactly what the native reads do not print.
func TestPlaybookProjectionsTrimListAndDetailWithoutChangingDefault(t *testing.T) {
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
		Title: "投影打法", When: "当条件时", Doc: "完整正文 BODY_MARKER",
		Outcome: model.PlaybookSuccess, Origin: model.PlaybookFromExecutor,
		Tags: []string{"redis"}, RequiredTags: []string{"redis"},
		FromFactIDs: []string{src.ID}, SourceRunID: "run_projection",
		Pattern: &model.ExperiencePattern{Nodes: []model.PatternNode{{Name: "source", Type: "fact"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	p, err = st.ArchivePlaybook(p.ID, p.UpdatedAt, true, "operator")
	if err != nil {
		t.Fatal(err)
	}
	p, err = st.ArchivePlaybook(p.ID, p.UpdatedAt, false, "operator")
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Confirmations) == 0 || len(p.Curations) == 0 || p.Pattern == nil {
		t.Fatalf("fixture lacks history/pattern: %+v", p)
	}

	s := New(st, nil, t.TempDir(), t.TempDir())
	mux := http.NewServeMux()
	s.Register(mux)
	get := func(path string) *httptest.ResponseRecorder {
		rr := httptest.NewRecorder()
		mux.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, path, nil))
		return rr
	}
	decodeRows := func(rr *httptest.ResponseRecorder) []map[string]any {
		t.Helper()
		if rr.Code != http.StatusOK {
			t.Fatalf("GET status = %d: %s", rr.Code, rr.Body.String())
		}
		var out struct {
			Playbooks []map[string]any `json:"playbooks"`
		}
		if err := json.Unmarshal(rr.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		if len(out.Playbooks) != 1 {
			t.Fatalf("playbooks = %d, want 1: %s", len(out.Playbooks), rr.Body.String())
		}
		return out.Playbooks
	}
	has := func(row map[string]any, key string) bool { _, ok := row[key]; return ok }

	full := decodeRows(get("/api/playbooks"))[0]
	for _, key := range []string{"doc", "pattern", "confirmations", "curations", "from_fact_ids", "source_run_id"} {
		if !has(full, key) {
			t.Fatalf("default list lost %q; the web console reads it: %v", key, full)
		}
	}
	index := decodeRows(get("/api/playbooks?projection=index"))[0]
	for _, key := range []string{"id", "title", "when", "outcome", "tags", "required_tags", "status"} {
		if !has(index, key) || index[key] == nil || index[key] == "" {
			t.Errorf("index projection lost index field %q: %v", key, index)
		}
	}
	for _, key := range []string{
		"doc", "pattern", "confirmations", "curations", "from_fact_ids", "from_fact_claims",
		"from_fact_versions", "source_run_id", "source_change", "content_change",
	} {
		if has(index, key) {
			t.Errorf("index projection still carries %q: %v", key, index)
		}
	}

	detailFull := get("/api/playbooks/" + p.ID)
	if detailFull.Code != http.StatusOK || !strings.Contains(detailFull.Body.String(), "BODY_MARKER") {
		t.Fatalf("default detail lost the body: %d %s", detailFull.Code, detailFull.Body.String())
	}
	var detail map[string]any
	if err := json.Unmarshal(get("/api/playbooks/"+p.ID+"?projection=read").Body.Bytes(), &detail); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"doc", "from_fact_ids", "from_fact_claims", "source_run_id"} {
		if !has(detail, key) {
			t.Errorf("read projection lost read field %q: %v", key, detail)
		}
	}
	for _, key := range []string{"pattern", "confirmations", "curations", "from_fact_versions"} {
		if has(detail, key) {
			t.Errorf("read projection still carries history field %q: %v", key, detail)
		}
	}

	// Recall candidates have the same nested playbook; the projection must not
	// strip the candidate match signals that the native recall row prints.
	recall := get("/api/experience?intent=in_x&projection=index")
	if recall.Code != http.StatusOK {
		t.Fatalf("experience status = %d: %s", recall.Code, recall.Body.String())
	}
	var recallOut struct {
		Candidates []struct {
			Playbook    map[string]any `json:"playbook"`
			MissingTags []string       `json:"missing_tags"`
			SourceFacts []any          `json:"source_facts"`
			Supporting  []string       `json:"supporting_facts"`
			Score       int            `json:"score"`
		} `json:"candidates"`
	}
	if err := json.Unmarshal(recall.Body.Bytes(), &recallOut); err != nil {
		t.Fatal(err)
	}
	if len(recallOut.Candidates) != 1 {
		t.Fatalf("candidates = %d, want 1: %s", len(recallOut.Candidates), recall.Body.String())
	}
	c := recallOut.Candidates[0]
	if has(c.Playbook, "doc") || has(c.Playbook, "pattern") || has(c.Playbook, "confirmations") || has(c.Playbook, "curations") {
		t.Errorf("recall index still carries playbook body/history: %v", c.Playbook)
	}
	if _, ok := c.Playbook["id"]; !ok {
		t.Errorf("recall index lost candidate identity: %v", c.Playbook)
	}
	if c.Score != 0 || c.MissingTags == nil || c.SourceFacts == nil || c.Supporting == nil {
		t.Errorf("recall index lost match signals: %+v", c)
	}

	for _, path := range []string{
		"/api/playbooks?projection=bad",
		"/api/playbooks/" + url.PathEscape(p.ID) + "?projection=bad",
		"/api/experience?projection=bad",
	} {
		rr := get(path)
		if rr.Code != http.StatusBadRequest || !strings.Contains(rr.Body.String(), "invalid playbook projection") {
			t.Errorf("GET %s = %d %s, want 400 invalid playbook projection", path, rr.Code, rr.Body.String())
		}
	}
}
