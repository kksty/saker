package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/retrieval"
)

func TestHTTPFactRevisionsExposesVersionsNotesAndEffectiveDate(t *testing.T) {
	s, st := newCompareServer(t)
	eff1 := time.Date(2026, 12, 1, 17, 0, 0, 0, time.UTC)
	fact, err := st.AddFact(model.Fact{IntentID: "in_1", Kind: "vuln", Title: "文档甲", Summary: "负责人：甲", EffectiveAt: &eff1, Origin: model.OriginDeclared})
	if err != nil {
		t.Fatal(err)
	}
	history := st.History("fact", fact.ID)
	rowVersion := history[len(history)-1].Version
	if _, err := st.SaveNotebook(0, "旧笔记：负责人甲", "operator", "", map[string]uint64{fact.ID: rowVersion}); err != nil {
		t.Fatal(err)
	}
	eff2 := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	if _, err := st.UpdateFact(fact.ID, func(f *model.Fact) { f.Summary, f.EffectiveAt = "负责人：乙", &eff2 }); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	s.Register(mux)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/facts/"+fact.ID+"/revisions", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("revisions = %d %s", rec.Code, rec.Body.String())
	}
	var out retrieval.FactRevisions
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.FactID != fact.ID || out.CurrentClaimVersion != 2 || len(out.Versions) != 2 {
		t.Fatalf("revision head = %+v", out)
	}
	if out.Versions[0].ClaimVersion != 1 || out.Versions[1].ClaimVersion != 2 {
		t.Fatalf("versions = %d / %d", out.Versions[0].ClaimVersion, out.Versions[1].ClaimVersion)
	}
	if out.Versions[0].Times.EffectiveAt == nil || !out.Versions[0].Times.EffectiveAt.Equal(eff1) {
		t.Fatalf("v1 effective_at = %v", out.Versions[0].Times.EffectiveAt)
	}
	found := false
	for _, m := range out.Direct.Shared {
		if m.RecordType == "notebook" {
			found = true
			if m.Text != "旧笔记：负责人甲" || m.By != "operator" || m.ClaimVersions[fact.ID] != 1 {
				t.Fatalf("notebook mention = %+v", m)
			}
		}
	}
	if !found {
		t.Fatalf("notebook missing: %+v", out.Direct.Shared)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/facts/"+fact.ID+"/revisions", nil)
	req = req.WithContext(WithAgentSurface(req.Context()))
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("session revisions = %d, want 404", rec.Code)
	}
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/facts/f_missing/revisions", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("missing fact revisions = %d %s", rec.Code, rec.Body.String())
	}
}

func TestFactJSONKeepsWithdrawnAndWithheldShape(t *testing.T) {
	at := time.Date(2026, 12, 5, 8, 0, 0, 0, time.UTC)
	raw, err := json.Marshal(factJSONOf(model.Fact{
		ID: "f_x", Kind: "vuln", RetractedAt: &at,
		Withheld: &model.FactWithheld{Reason: model.WithheldWithdrawn, Note: "本次读取未展示正文：该记录已撤回"},
	}))
	if err != nil {
		t.Fatal(err)
	}
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		t.Fatal(err)
	}
	if obj["withdrawn"] != true {
		t.Fatalf("factJSON dropped the derived withdrawn bit: %s", raw)
	}
	if obj["id"] != "f_x" || obj["kind"] != "vuln" || obj["retracted_at"] == nil {
		t.Fatalf("factJSON lost withheld identity: %s", raw)
	}
	for _, forbidden := range []string{"title", "summary", "claim_version", "created_at"} {
		if _, ok := obj[forbidden]; ok {
			t.Fatalf("factJSON leaked %s for withheld row: %s", forbidden, raw)
		}
	}
	raw, err = json.Marshal(factJSONOf(model.Fact{ID: "f_y", Kind: "vuln", Title: "正常空摘要", Summary: "", ClaimVersion: 1, CreatedAt: at}))
	if err != nil {
		t.Fatal(err)
	}
	obj = map[string]any{}
	if err := json.Unmarshal(raw, &obj); err != nil {
		t.Fatal(err)
	}
	if obj["withdrawn"] != false || obj["title"] != "正常空摘要" || obj["summary"] != "" || obj["claim_version"] != float64(1) {
		t.Fatalf("normal factJSON shape = %s", raw)
	}
}

func TestFactViewKeepsWithheldShape(t *testing.T) {
	at := time.Date(2026, 12, 5, 8, 0, 0, 0, time.UTC)
	raw, err := json.Marshal(toFactView(model.Fact{
		ID: "f_z", IntentID: "in_1", Kind: "vuln", RetractedAt: &at,
		Severity: "high", SeverityBasis: "scanner: template #1", SourceRef: "report:r_1#f_1",
		Withheld: &model.FactWithheld{Reason: model.WithheldWithdrawn, Note: "本次读取未展示正文：该记录已撤回"},
	}))
	if err != nil {
		t.Fatal(err)
	}
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		t.Fatal(err)
	}
	if obj["id"] != "f_z" || obj["kind"] != "vuln" || obj["withdrawn"] != true {
		t.Fatalf("factView withheld identity = %s", raw)
	}
	if w, ok := obj["withheld"].(map[string]any); !ok || w["reason"] != model.WithheldWithdrawn {
		t.Fatalf("factView withheld state = %s", raw)
	}
	for _, forbidden := range []string{"title", "summary", "claim_version", "created_at", "evidence_ids", "severity", "severity_basis", "source_ref"} {
		if _, ok := obj[forbidden]; ok {
			t.Fatalf("factView leaked %s for withheld row: %s", forbidden, raw)
		}
	}
}
