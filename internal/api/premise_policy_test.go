package api

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/model"
)

func TestNoPremiseDirectionRunsUnheldWhateverItsEntityRefs(t *testing.T) {
	s, _ := newBindingServer(t)
	fact, err := s.Store.AddFact(model.Fact{
		Kind: "host", Title: "10.0.0.5", EntityRef: "host:10.0.0.5",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Store.CreateIntent(model.Intent{Title: "blocked consumer", FromFactIDs: []string{fact.ID}}); err != nil {
		t.Fatal(err)
	}
	newIntent := func(refs string) (int, model.Intent) {
		req := harnessRequest(http.MethodPost, "/api/intents")
		req.Body = io.NopCloser(strings.NewReader(`{"title":"root direction","interest_entity_refs":` + refs + `}`))
		rec := serveMux(t, s, req)
		var created model.Intent
		_ = json.Unmarshal(rec.Body.Bytes(), &created)
		return rec.Code, created
	}
	for _, refs := range []string{`["host:10.0.0.5"]`, `["host:10.0.0.99"]`, `[]`} {
		if code, in := newIntent(refs); code != http.StatusCreated || in.StoppedBy != "" || in.StoppedReason != "" {
			t.Fatalf("no-premise direction refs=%s = %d %+v, want created without stop fields", refs, code, in)
		}
	}
}

func TestTopLevelCreationValidatesPremiseExistence(t *testing.T) {
	s, p := newBindingServer(t)
	rec := call(t, s, http.MethodPost, "/api/intents", map[string]any{
		"title": "bad premise", "from_fact_ids": []string{"f_missing"},
	})
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "fact_ref_missing") {
		t.Fatalf("missing premise = %d %s", rec.Code, rec.Body.String())
	}
	if len(p.Store.Snapshot().Intents) != 0 {
		t.Fatal("a rejected creation still wrote an intent")
	}
}

func TestCreateIntentMountsNotesAndRejectRecordsButRefusesWithdrawn(t *testing.T) {
	s, p := newBindingServer(t)
	withdrawn, err := p.Store.AddFact(model.Fact{Kind: "vuln", Title: "已撤回的结论"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Store.WithdrawFact(withdrawn.ID, "operator", "", "判断不成立"); err != nil {
		t.Fatal(err)
	}
	rejected, err := p.Store.AddFact(model.Fact{Kind: "host", Title: "有一条否定记录的主机"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Store.ReviewFact(model.Review{FactID: rejected.ID, Verdict: "reject", Notes: "复核未复现"}); err != nil {
		t.Fatal(err)
	}
	note, err := p.Store.AddFact(model.Fact{Kind: "note", Title: "一段线索"})
	if err != nil {
		t.Fatal(err)
	}
	rec := call(t, s, http.MethodPost, "/api/intents", map[string]any{
		"title":         "建立在线索上的方向",
		"from_fact_ids": []string{note.ID},
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("mounting a note = %d %s, want 201", rec.Code, rec.Body.String())
	}
	rec = call(t, s, http.MethodPost, "/api/intents", map[string]any{
		"title":         "挂在有否定记录的事实上的方向",
		"from_fact_ids": []string{rejected.ID},
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("mounting a reject-recorded fact = %d %s, want 201 (a record is not a state)", rec.Code, rec.Body.String())
	}
	rec = call(t, s, http.MethodPost, "/api/intents", map[string]any{
		"title":         "挂在失效事实上的方向",
		"from_fact_ids": []string{withdrawn.ID},
	})
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "fact_ref_unusable") || !strings.Contains(rec.Body.String(), withdrawn.ID) {
		t.Fatalf("mounting a withdrawn fact = %d %s, want 400 fact_ref_unusable naming %s", rec.Code, rec.Body.String(), withdrawn.ID)
	}
}

func TestWithdrawnPremiseStillDispatches(t *testing.T) {
	s, p := newBindingServer(t)
	withdrawn, err := p.Store.AddFact(model.Fact{Kind: "vuln", Title: "已撤回的结论"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Store.WithdrawFact(withdrawn.ID, "operator", "", "判断不成立"); err != nil {
		t.Fatal(err)
	}
	in, err := p.Store.CreateIntent(model.Intent{Title: "下游", FromFactIDs: []string{withdrawn.ID}})
	if err != nil {
		t.Fatal(err)
	}
	rec := call(t, s, "POST", "/api/intents/"+in.ID+"/run", nil)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("dispatch with a withdrawn mount = %d %s, want 202", rec.Code, rec.Body.String())
	}
	var out struct {
		RunID string `json:"run_id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	waitRun(t, p, out.RunID)
	saved, ok := p.Store.GetRun(out.RunID)
	if !ok || len(saved.PremiseVersions) != 1 || saved.PremiseVersions[withdrawn.ID] == 0 {
		t.Fatalf("frozen input did not pin the withdrawn fact: %+v", saved.PremiseVersions)
	}
}

func TestPremisePolicySurfaceIsGone(t *testing.T) {
	s, _ := newBindingServer(t)
	rec := call(t, s, http.MethodGet, "/api/premise-policy", nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("GET /api/premise-policy = %d %s, want 404", rec.Code, rec.Body.String())
	}
}

func TestParkRecordsWithdrawnMountAsBlockedPremise(t *testing.T) {
	s, p := newBindingServer(t)
	withdrawn, err := p.Store.AddFact(model.Fact{Kind: "vuln", Title: "已撤回的结论"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Store.WithdrawFact(withdrawn.ID, "operator", "", "判断不成立"); err != nil {
		t.Fatal(err)
	}
	standing, err := p.Store.AddFact(model.Fact{Kind: "host", Title: "仍然成立的主机"})
	if err != nil {
		t.Fatal(err)
	}
	in, err := p.Store.CreateIntent(model.Intent{Title: "挂着已撤回事实的方向", FromFactIDs: []string{withdrawn.ID, standing.ID}})
	if err != nil {
		t.Fatal(err)
	}
	rec := call(t, s, "POST", "/api/intents/"+in.ID+"/park", map[string]any{"reason": "前提被撤回"})
	if rec.Code != http.StatusOK {
		t.Fatalf("park = %d %s", rec.Code, rec.Body.String())
	}
	parked, _ := p.Store.GetIntent(in.ID)
	if len(parked.ParkedPremiseFactIDs) != 1 || parked.ParkedPremiseFactIDs[0] != withdrawn.ID {
		t.Fatalf("parked premise ids = %v, want only the withdrawn fact", parked.ParkedPremiseFactIDs)
	}
	if parked.ParkedPremiseClaims[withdrawn.ID] != withdrawn.ClaimVersion {
		t.Fatalf("parked premise claims = %v", parked.ParkedPremiseClaims)
	}
}
