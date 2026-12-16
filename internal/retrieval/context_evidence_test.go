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

// Refs are citations without a registered original (missing file, URL,
// artifact). Both model-visible projections already read them from the fact
// row: the survey keeps them on the fact and never folds them into the
// declared-path readout or the registered evidence count; the graph keeps the
// refs list on the fact node and the separate ref_count in fact_meta (which
// survives projection=graph, where the list itself is dropped). A refs-only
// fact therefore has no declared_evidence entry, and a fact with refs plus a
// retained declared set reports the two gaps independently.
func TestSurveyAndGraphExposeRefsSeparatelyFromDeclaredEvidence(t *testing.T) {
	s := graphLedger(t)
	refOnly, err := s.AddFact(model.Fact{
		Kind: "vuln", Title: "只有引用无原件",
		Refs: []model.Ref{
			{Scheme: model.RefFile, Locator: "raw/missing.txt"},
			{Scheme: model.RefURL, Locator: "https://target.example/admin"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	mixed, err := s.AddFact(model.Fact{
		Kind: "vuln", Title: "证据加引用",
		EvidenceIDs:     []string{"e_ok"},
		PendingEvidence: []string{"raw/declared.txt"},
		Refs:            []model.Ref{{Scheme: model.RefArtifact, Locator: "ax_1"}},
	})
	if err != nil {
		t.Fatal(err)
	}

	ctx, err := WorkingContext(s, "commander")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), `"pending_evidence"`) {
		t.Fatalf("survey JSON emits raw pending_evidence: %s", raw)
	}
	var survey struct {
		Survey struct {
			Facts            []map[string]any          `json:"facts"`
			DeclaredEvidence map[string]map[string]any `json:"declared_evidence"`
		} `json:"survey"`
	}
	if err := json.Unmarshal(raw, &survey); err != nil {
		t.Fatal(err)
	}
	rows := map[string]map[string]any{}
	for _, row := range survey.Survey.Facts {
		id, _ := row["id"].(string)
		rows[id] = row
	}
	sameRefs := func(got, want []model.Ref) bool {
		if len(got) != len(want) {
			return false
		}
		for i := range want {
			if got[i] != want[i] {
				return false
			}
		}
		return true
	}
	refsOf := func(row map[string]any) []model.Ref {
		b, _ := json.Marshal(row["refs"])
		var out []model.Ref
		if err := json.Unmarshal(b, &out); err != nil {
			t.Fatalf("survey refs is not a [{scheme,locator}] array: %v\n%s", err, b)
		}
		return out
	}
	wantRefsOnly := []model.Ref{
		{Scheme: model.RefFile, Locator: "raw/missing.txt"},
		{Scheme: model.RefURL, Locator: "https://target.example/admin"},
	}
	if got := refsOf(rows[refOnly.ID]); !sameRefs(got, wantRefsOnly) {
		t.Fatalf("survey refs-only row refs = %+v, want %+v", got, wantRefsOnly)
	}
	mixedRefs := []model.Ref{{Scheme: model.RefArtifact, Locator: "ax_1"}}
	if got := refsOf(rows[mixed.ID]); !sameRefs(got, mixedRefs) {
		t.Fatalf("survey mixed row refs = %+v, want %+v", got, mixedRefs)
	}
	// A refs-only fact has no retained declared-file set, so no declared
	// readout is invented for it; the citation is not counted as evidence.
	if e, ok := survey.Survey.DeclaredEvidence[refOnly.ID]; ok {
		t.Fatalf("survey invented declared_evidence for a refs-only fact: %v", e)
	}
	if _, ok := rows[refOnly.ID]["evidence_ids"]; ok {
		t.Fatalf("survey counted refs as evidence ids: %v", rows[refOnly.ID])
	}
	// The mixed fact reports the retained declared-file set separately from its
	// artifact ref; the note/count never names the ref as a declared path.
	e := survey.Survey.DeclaredEvidence[mixed.ID]
	if e == nil || e["evidence"] != float64(1) || e["declared_evidence"] != float64(1) ||
		e["evidence_incomplete"] != true {
		t.Fatalf("survey mixed declared readout = %v", e)
	}
	if paths, _ := e["declared_evidence_paths"].([]any); len(paths) != 1 || paths[0] != "raw/declared.txt" {
		t.Fatalf("survey mixed declared paths = %v", e["declared_evidence_paths"])
	}
	note, _ := e["evidence_note"].(string)
	for _, leaked := range []string{"ax_1", "missing.txt"} {
		if strings.Contains(note, leaked) {
			t.Fatalf("survey declared note counted a ref %q: %q", leaked, note)
		}
	}

	// Graph: the full projection names refs on the fact node and counts them in
	// fact_meta, separately from the registered evidence count.
	page, err := Graph(s, GraphQuery{Limit: 100, MaxBytes: 256 << 10})
	if err != nil {
		t.Fatal(err)
	}
	meta := map[string]FactMeta{}
	for _, m := range page.FactMeta {
		meta[m.ID] = m
	}
	if m := meta[refOnly.ID]; m.EvidenceCount != 0 || m.RefCount != 2 || m.DeclaredEvidence != 0 || m.EvidenceIncomplete {
		t.Fatalf("graph refs-only fact_meta = %+v", m)
	}
	if m := meta[mixed.ID]; m.EvidenceCount != 1 || m.RefCount != 1 || m.DeclaredEvidence != 1 || !m.EvidenceIncomplete {
		t.Fatalf("graph mixed fact_meta = %+v", m)
	}
	nodeRefs := map[string][]model.Ref{}
	for _, fact := range page.Facts {
		nodeRefs[fact.ID] = fact.Refs
	}
	if got := nodeRefs[refOnly.ID]; !sameRefs(got, wantRefsOnly) {
		t.Fatalf("graph full-projection refs-only node refs = %+v, want %+v", got, wantRefsOnly)
	}
	if got := nodeRefs[mixed.ID]; !sameRefs(got, mixedRefs) {
		t.Fatalf("graph full-projection mixed node refs = %+v, want %+v", got, mixedRefs)
	}

	// projection=graph drops the list by contract, but the separate ref count
	// stays in fact_meta so "no originals" is still visible.
	projected, err := Graph(s, GraphQuery{Limit: 100, MaxBytes: 4 << 20, Projection: GraphProjectionGraph})
	if err != nil {
		t.Fatal(err)
	}
	projectedMeta := map[string]FactMeta{}
	for _, m := range projected.FactMeta {
		projectedMeta[m.ID] = m
	}
	if m := projectedMeta[refOnly.ID]; m.RefCount != 2 || m.EvidenceCount != 0 {
		t.Fatalf("graph projected refs-only fact_meta = %+v", m)
	}
	for _, fact := range projected.Facts {
		if fact.ID == refOnly.ID && len(fact.Refs) != 0 {
			t.Fatalf("projection=graph kept refs list on the fact node: %+v", fact)
		}
	}
}
