package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/project"
)

func TestUpdateProjectMaxRuns(t *testing.T) {
	m, err := project.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p, err := m.Create("Acme", "acme.example")
	if err != nil {
		t.Fatal(err)
	}
	h := &hub{mgr: m, cfg: hubConfig{MaxRuns: 3}, kits: map[string]*kit{}}

	put := func(body string) (int, map[string]any) {
		r := httptest.NewRequest(http.MethodPut, "/api/projects/"+p.ID, strings.NewReader(body))
		w := httptest.NewRecorder()
		h.updateProject(w, r, p.ID)
		var out map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}

	code, out := put(`{"max_runs":1}`)
	if code != http.StatusOK {
		t.Fatalf("override = %d %v", code, out)
	}
	if out["max_runs"] != float64(1) || out["max_runs_effective"] != float64(1) {
		t.Fatalf("override response = %v", out)
	}
	if v, ok := m.Get(p.ID).MaxRunsOverride(); !ok || v != 1 {
		t.Fatalf("manifest override = %d, %v; want 1, true", v, ok)
	}
	if got := m.Get(p.ID).ScopeText(); got != "acme.example" {
		t.Fatalf("a concurrency-only save cleared the scope: %q", got)
	}

	code, out = put(`{"max_runs":null}`)
	if code != http.StatusOK {
		t.Fatalf("clear = %d %v", code, out)
	}
	if out["max_runs"] != nil || out["max_runs_effective"] != float64(3) {
		t.Fatalf("cleared override response = %v, want null/3", out)
	}
	if _, ok := m.Get(p.ID).MaxRunsOverride(); ok {
		t.Fatal("cleared override is still in the manifest")
	}

	if code, _ := put(`{"max_runs":-1}`); code != http.StatusBadRequest {
		t.Fatalf("negative max_runs = %d, want 400", code)
	}
	if got := m.Get(p.ID).ScopeText(); got != "acme.example" {
		t.Fatalf("scope changed on a rejected save: %q", got)
	}
}

func TestProjectIndexPublishesTheRecommendedMinimumConcurrency(t *testing.T) {
	h, _ := createOptionsHub(t, hubConfig{MaxRuns: 3, NoDecider: true})
	rec := httptest.NewRecorder()
	h.serveProjects(rec, httptest.NewRequest(http.MethodGet, "/api/projects", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("project index = %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		MaxRuns                   int `json:"max_runs"`
		RecommendedMinConcurrency int `json:"recommended_min_concurrency"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.MaxRuns != 3 || out.RecommendedMinConcurrency != 3 {
		t.Fatalf("concurrency defaults = %+v, want default and recommended minimum 3", out)
	}
}
