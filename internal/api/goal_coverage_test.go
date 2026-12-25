package api

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/kksty/saker/internal/model"
)

type goalCoverageTestResponse struct {
	model.Goal
	Revision uint64 `json:"revision"`
	Changed  bool   `json:"changed"`
}

func decodeGoalCoverageResponse(t *testing.T, rec interface{ Bytes() []byte }) goalCoverageTestResponse {
	t.Helper()
	var out goalCoverageTestResponse
	if err := json.Unmarshal(rec.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestSetGoalCoverageEndpointValidatesAndStores(t *testing.T) {
	s, p := newBindingServer(t)
	g, err := p.Store.AddGoal(model.Goal{Statement: "覆盖全部授权业务模块"})
	if err != nil {
		t.Fatal(err)
	}
	rev := p.Store.GoalRevision(g.ID)
	path := "/api/goals/" + g.ID + "/coverage"

	rec := call(t, s, http.MethodPut, path, map[string]any{
		"revision":       rev,
		"coverage_scope": map[string]any{"path_prefixes": []string{"api/"}},
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid prefix = %d %s", rec.Code, rec.Body.String())
	}
	rec = call(t, s, http.MethodPut, path, map[string]any{
		"revision": rev,
		"coverage_scope": map[string]any{
			"hosts": []string{"host:10.0.0.5", "10.0.0.5"}, "path_prefixes": []string{"/api/"},
			"conditions": []string{"anonymous"}, "waivers": []string{},
		},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("valid scope = %d %s", rec.Code, rec.Body.String())
	}
	out := decodeGoalCoverageResponse(t, rec.Body)
	if out.Revision != rev+1 || !out.Changed || out.CoverageScope == nil ||
		len(out.CoverageScope.Hosts) != 2 || out.CoverageScope.PathPrefixes[0] != "/api/" {
		t.Fatalf("saved scope response = %+v", out)
	}
	got := goalByIDFromStore(t, s, g.ID)
	if got.CoverageScope == nil || len(got.CoverageScope.Hosts) != 2 || got.CoverageScope.Conditions[0] != "anonymous" {
		t.Fatalf("stored scope = %+v", got.CoverageScope)
	}

	rec = call(t, s, http.MethodPut, path, map[string]any{"revision": out.Revision})
	if rec.Code != http.StatusOK {
		t.Fatalf("omitted scope = %d %s", rec.Code, rec.Body.String())
	}
	unchanged := decodeGoalCoverageResponse(t, rec.Body)
	if unchanged.Changed || unchanged.Revision != out.Revision || unchanged.CoverageScope == nil {
		t.Fatalf("omitted scope changed the goal or dropped the scope: %+v", unchanged)
	}

	rec = call(t, s, http.MethodPut, path, map[string]any{"revision": out.Revision, "coverage_scope": nil})
	if rec.Code != http.StatusOK {
		t.Fatalf("clear scope = %d %s", rec.Code, rec.Body.String())
	}
	cleared := decodeGoalCoverageResponse(t, rec.Body)
	if !cleared.Changed || cleared.CoverageScope != nil {
		t.Fatalf("null scope did not clear: %+v", cleared)
	}
}

func TestGoalCoverageRejectsLegacyTopLevelFields(t *testing.T) {
	s, p := newBindingServer(t)
	g, err := p.Store.AddGoal(model.Goal{Statement: "覆盖清单目标"})
	if err != nil {
		t.Fatal(err)
	}
	rev := p.Store.GoalRevision(g.ID)
	rec := call(t, s, http.MethodPut, "/api/goals/"+g.ID+"/coverage", map[string]any{
		"revision": rev, "hosts": []string{"host:10.0.0.5"},
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("legacy top-level scope = %d %s", rec.Code, rec.Body.String())
	}
	if got := goalByIDFromStore(t, s, g.ID); got.CoverageScope != nil {
		t.Fatalf("rejected legacy body changed the stored scope: %+v", got.CoverageScope)
	}
}

func TestGoalCoverageManifestLifecycleWithdrawsReceipt(t *testing.T) {
	s, _ := newBindingServer(t)
	fact := goalGuardFact(t, s)
	goal, err := s.Store.AddGoal(model.Goal{Statement: "清单目标"})
	if err != nil {
		t.Fatal(err)
	}
	rec := call(t, s, http.MethodPost, "/api/goals/"+goal.ID+"/met", map[string]any{
		"evidence_id": fact.EvidenceIDs[0], "note": "初始盖章",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("initial stamp = %d %s", rec.Code, rec.Body.String())
	}
	var stamped model.Goal
	if err := json.Unmarshal(rec.Body.Bytes(), &stamped); err != nil {
		t.Fatal(err)
	}
	if !stamped.Met || stamped.Coverage == nil {
		t.Fatalf("initial stamp lacks receipt: %+v", stamped)
	}
	path := "/api/goals/" + stamped.ID + "/coverage"
	rev := s.Store.GoalRevision(stamped.ID)

	rec = call(t, s, http.MethodPut, path, map[string]any{
		"revision": rev,
		"coverage_manifest": map[string]any{
			"mode": "all", "source": "operator:test",
			"members": []any{map[string]any{"key": "10.0.0.5|endpoint|/a"}},
		},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("set manifest = %d %s", rec.Code, rec.Body.String())
	}
	out := decodeGoalCoverageResponse(t, rec.Body)
	if !out.Changed || out.Revision != rev+1 || out.CoverageManifest == nil || out.CoverageManifest.Revision != 1 {
		t.Fatalf("manifest set response = %+v", out)
	}
	if out.Met || out.Coverage != nil || out.MetByRun != "" || out.EvidenceID != "" || out.From != nil {
		t.Fatalf("manifest change kept the old receipt: %+v", out)
	}
	rec = call(t, s, http.MethodGet, "/api/goals/"+stamped.ID+"/revisions", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("goal revisions = %d %s", rec.Code, rec.Body.String())
	}
	var history struct {
		Revisions []goalRevisionRow `json:"revisions"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &history); err != nil {
		t.Fatal(err)
	}
	keptReceipt := false
	for _, row := range history.Revisions {
		if row.Revision < out.Revision && row.UpdatedBy == "operator" && row.CoverageReceipt != nil {
			keptReceipt = true
		}
	}
	if !keptReceipt {
		t.Fatal("the old met receipt disappeared from goal revisions")
	}

	rev = out.Revision
	rec = call(t, s, http.MethodPut, path, map[string]any{
		"revision":       rev,
		"coverage_scope": map[string]any{"hosts": []string{"host:10.0.0.5"}},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("scope-only edit = %d %s", rec.Code, rec.Body.String())
	}
	out = decodeGoalCoverageResponse(t, rec.Body)
	if out.CoverageManifest == nil || out.CoverageManifest.Revision != 1 || out.CoverageScope == nil {
		t.Fatalf("scope-only edit moved or dropped the manifest: %+v", out)
	}

	if _, err := s.Store.PinGoal(stamped.ID, stamped.EvidenceID, "再次盖章", stamped.From); err != nil {
		t.Fatal(err)
	}
	rev = s.Store.GoalRevision(stamped.ID)
	rec = call(t, s, http.MethodPut, path, map[string]any{
		"revision": rev,
		"coverage_manifest": map[string]any{
			"mode": "all", "source": "operator:test",
			"members": []any{
				map[string]any{"key": "10.0.0.5|endpoint|/a"},
				map[string]any{"key": "10.0.0.5|endpoint|/b"},
			},
		},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("replace manifest = %d %s", rec.Code, rec.Body.String())
	}
	out = decodeGoalCoverageResponse(t, rec.Body)
	if out.CoverageManifest == nil || out.CoverageManifest.Revision != 2 || out.Met || out.Coverage != nil {
		t.Fatalf("manifest replace response = %+v", out)
	}
	rev = out.Revision

	rec = call(t, s, http.MethodPut, path, map[string]any{"revision": rev - 1, "coverage_manifest": nil})
	if rec.Code != http.StatusConflict {
		t.Fatalf("stale revision = %d %s", rec.Code, rec.Body.String())
	}
	var conflict struct {
		Code    string `json:"code"`
		Current struct {
			Revision uint64 `json:"revision"`
		} `json:"current"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &conflict); err != nil {
		t.Fatal(err)
	}
	if conflict.Code != "document_conflict" || conflict.Current.Revision != rev {
		t.Fatalf("stale revision response = %+v, want current %d", conflict, rev)
	}
	if got := goalByIDFromStore(t, s, stamped.ID); got.CoverageManifest == nil || got.CoverageManifest.Revision != 2 {
		t.Fatalf("stale manifest clear changed the goal: %+v", got.CoverageManifest)
	}

	rec = call(t, s, http.MethodPut, path, map[string]any{"coverage_scope": nil})
	if rec.Code != http.StatusConflict {
		t.Fatalf("missing revision = %d %s", rec.Code, rec.Body.String())
	}

	if _, err := s.Store.PinGoal(stamped.ID, stamped.EvidenceID, "再次盖章", stamped.From); err != nil {
		t.Fatal(err)
	}
	rev = s.Store.GoalRevision(stamped.ID)
	rec = call(t, s, http.MethodPut, path, map[string]any{"revision": rev, "coverage_manifest": nil})
	if rec.Code != http.StatusOK {
		t.Fatalf("clear manifest = %d %s", rec.Code, rec.Body.String())
	}
	out = decodeGoalCoverageResponse(t, rec.Body)
	if out.CoverageManifest != nil || out.Met || out.Coverage != nil || out.Revision != rev+1 {
		t.Fatalf("null manifest did not clear and withdraw: %+v", out)
	}
}
