package retrieval

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/model"
)

// The survey is read directly by the commander. It used to embed the raw
// model.Fact pending_evidence array (even clipping it to five), which made the
// declared path set look like a pending-path list and could make the count
// wrong. The survey now clears that legacy field and publishes a per-fact
// readout: registered count, full declared count (even when the path list is
// clipped), declared paths labelled as possibly-registered, incomplete flag and
// the "per-path gap not recorded" note. Reading must not mutate the ledger.
func TestSurveyDeclaredEvidenceReadoutAndReplay(t *testing.T) {
	s := ledger(t)
	partial, err := s.AddFact(model.Fact{
		Kind: "vuln", Title: "部分保全的观察",
		EvidenceIDs:     []string{"e_a", "e_b"},
		PendingEvidence: []string{"raw/a.txt", "raw/b.txt", "raw/c.txt"},
	})
	if err != nil {
		t.Fatal(err)
	}
	declaredOnly, err := s.AddFact(model.Fact{
		Kind: "vuln", Title: "只声明未登记的观察",
		PendingEvidence: []string{"raw/x.txt"},
	})
	if err != nil {
		t.Fatal(err)
	}
	manyPaths := make([]string, 0, 8)
	for i := 0; i < 8; i++ {
		manyPaths = append(manyPaths, fmt.Sprintf("raw/many-%02d.txt", i))
	}
	many, err := s.AddFact(model.Fact{
		Kind: "vuln", Title: "多条声明",
		EvidenceIDs:     []string{"e_1"},
		PendingEvidence: manyPaths,
	})
	if err != nil {
		t.Fatal(err)
	}

	ctx, err := WorkingContext(s, "commander")
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]model.Fact{}
	for _, f := range ctx.Survey.Facts {
		byID[f.ID] = f
	}
	for _, id := range []string{partial.ID, declaredOnly.ID, many.ID} {
		if f, ok := byID[id]; !ok || f.PendingEvidence != nil {
			t.Fatalf("survey fact %s still carries pending_evidence in memory: %+v", id, byID[id])
		}
	}
	raw, err := json.Marshal(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), `"pending_evidence"`) {
		t.Fatalf("survey JSON still emits pending_evidence: %s", raw)
	}
	for _, leaked := range []string{"另有声明但未登记", "收口时才登记"} {
		if strings.Contains(string(raw), leaked) {
			t.Fatalf("survey JSON carries misleading %q: %s", leaked, raw)
		}
	}
	entry := func(id string) map[string]any {
		t.Helper()
		var out struct {
			Survey struct {
				DeclaredEvidence map[string]map[string]any `json:"declared_evidence"`
			} `json:"survey"`
		}
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatal(err)
		}
		e, ok := out.Survey.DeclaredEvidence[id]
		if !ok {
			t.Fatalf("declared_evidence missing %s: %s", id, raw)
		}
		return e
	}
	if e := entry(partial.ID); e["evidence"] != float64(2) || e["declared_evidence"] != float64(3) ||
		e["evidence_incomplete"] != true ||
		!strings.Contains(e["evidence_note"].(string), "未完整保全") ||
		!strings.Contains(e["evidence_note"].(string), "声明路径（其中可能已有登记项）") {
		t.Fatalf("partial readout = %v", e)
	}
	if e := entry(declaredOnly.ID); e["evidence"] != float64(0) || e["declared_evidence"] != float64(1) ||
		e["evidence_incomplete"] != true ||
		!strings.Contains(e["evidence_note"].(string), "可能尚未收口或保全未成功") {
		t.Fatalf("declared-only readout = %v", e)
	}
	// Eight declared paths are clipped to five in the survey index, but the
	// count remains the full declared set and the truncation is explicit.
	if e := entry(many.ID); e["evidence"] != float64(1) || e["declared_evidence"] != float64(8) ||
		e["evidence_incomplete"] != true || e["declared_evidence_paths_truncated"] != true {
		t.Fatalf("many-path readout = %v", e)
	}
	if paths := entry(many.ID)["declared_evidence_paths"].([]any); len(paths) != 5 {
		t.Fatalf("clipped declared paths = %d, want 5", len(paths))
	}

	// A pending replay of the same unacknowledged delivery re-projects the
	// live rows and must rebuild the same readout without reviving the legacy
	// field; the ledger row itself is untouched.
	again, err := WorkingContext(s, "commander")
	if err != nil {
		t.Fatal(err)
	}
	rawAgain, err := json.Marshal(again)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(rawAgain), `"pending_evidence"`) {
		t.Fatalf("replay survey JSON revived pending_evidence: %s", rawAgain)
	}
	if !strings.Contains(string(rawAgain), `"declared_evidence"`) {
		t.Fatalf("replay survey lost declared_evidence readout: %s", rawAgain)
	}
	stored, ok := s.FactByID(partial.ID)
	if !ok || len(stored.PendingEvidence) != 3 || stored.PendingEvidence[0] != "raw/a.txt" {
		t.Fatalf("reading the survey mutated the ledger row: %+v", stored)
	}
}

// A graph page is another model-visible read of facts. It must not carry the
// persisted pending_evidence array as a pending-path list; the readout travels
// in fact_meta (evidence_count is the registered count).
func TestGraphPageExposesDeclaredEvidenceReadout(t *testing.T) {
	s := graphLedger(t)
	f, err := s.AddFact(model.Fact{
		Kind: "vuln", Title: "图里的部分保全",
		EvidenceIDs:     []string{"e_a", "e_b"},
		PendingEvidence: []string{"raw/a.txt", "raw/b.txt", "raw/c.txt"},
	})
	if err != nil {
		t.Fatal(err)
	}
	page, err := Graph(s, GraphQuery{Limit: 100, MaxBytes: 256 << 10})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(page)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), `"pending_evidence"`) {
		t.Fatalf("graph page still emits raw pending_evidence: %s", raw)
	}
	var meta *FactMeta
	for i := range page.FactMeta {
		if page.FactMeta[i].ID == f.ID {
			meta = &page.FactMeta[i]
			break
		}
	}
	if meta == nil {
		t.Fatalf("graph fact_meta missing %s: %+v", f.ID, page.FactMeta)
	}
	if meta.EvidenceCount != 2 || meta.DeclaredEvidence != 3 || !meta.EvidenceIncomplete ||
		len(meta.DeclaredEvidencePaths) != 3 ||
		!strings.Contains(meta.EvidenceNote, "未完整保全") ||
		!strings.Contains(meta.EvidenceNote, "具体未登记项账本未记录，无法确定") {
		t.Fatalf("graph fact_meta readout = %+v", meta)
	}
	for _, fact := range page.Facts {
		if fact.ID == f.ID && fact.PendingEvidence != nil {
			t.Fatalf("graph fact kept raw pending_evidence in memory: %+v", fact)
		}
	}
}
