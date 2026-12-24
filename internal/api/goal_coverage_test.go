package api

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

func TestSetGoalCoverageEndpointValidatesAndStores(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	g, err := st.AddGoal(model.Goal{Statement: "覆盖全部授权业务模块"})
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{Store: st}
	call := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPut, "/api/goals/"+g.ID+"/coverage", strings.NewReader(body))
		req.SetPathValue("id", g.ID)
		rec := httptest.NewRecorder()
		s.setGoalCoverage(rec, req)
		return rec
	}

	if rec := call(`{"path_prefixes":["api/"]}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid prefix = %d %s", rec.Code, rec.Body.String())
	}
	if rec := call(`{"hosts":["host:10.0.0.5","10.0.0.5"],"path_prefixes":["/api/"],"conditions":["anonymous"],"waivers":[]}`); rec.Code != http.StatusOK {
		t.Fatalf("valid scope = %d %s", rec.Code, rec.Body.String())
	}
	got := st.Goals()[0]
	if got.CoverageScope == nil || len(got.CoverageScope.Hosts) != 2 ||
		got.CoverageScope.PathPrefixes[0] != "/api/" || got.CoverageScope.Conditions[0] != "anonymous" {
		t.Fatalf("stored scope = %+v", got.CoverageScope)
	}

	if rec := call(`{}`); rec.Code != http.StatusOK {
		t.Fatalf("clear scope = %d %s", rec.Code, rec.Body.String())
	}
	if got := st.Goals()[0]; got.CoverageScope != nil {
		t.Fatalf("empty scope did not clear: %+v", got.CoverageScope)
	}
}

func TestSetGoalCoverageRejectsManifestKey(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	g, err := st.AddGoal(model.Goal{Statement: "覆盖清单目标"})
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{Store: st}
	call := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPut, "/api/goals/"+g.ID+"/coverage", strings.NewReader(body))
		req.SetPathValue("id", g.ID)
		rec := httptest.NewRecorder()
		s.setGoalCoverage(rec, req)
		return rec
	}
	if rec := call(`{"hosts":["host:10.0.0.5"]}`); rec.Code != http.StatusOK {
		t.Fatalf("plain scope = %d %s", rec.Code, rec.Body.String())
	}
	for _, body := range []string{
		`{"coverage_manifest":{"mode":"all","source":"x","members":[{"key":"h|endpoint|/a"}]}}`,
		`{"coverage_manifest":null}`,
	} {
		if rec := call(body); rec.Code != http.StatusBadRequest {
			t.Fatalf("coverage_manifest on scope endpoint = %d %s", rec.Code, rec.Body.String())
		}
	}
	got := st.Goals()[0]
	if got.CoverageScope == nil || len(got.CoverageScope.Hosts) != 1 {
		t.Fatalf("rejected writes changed the stored scope: %+v", got.CoverageScope)
	}
}
