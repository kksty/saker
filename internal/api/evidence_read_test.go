package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/model"
)

func jsonObject(t *testing.T, raw []byte) map[string]any {
	t.Helper()
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		t.Fatalf("not a JSON object: %v\n%s", err, raw)
	}
	return obj
}

// The participant list and both fact detail projections must expose the
// evidence readout: registered count, full declared-original count, declared
// paths (labelled as declared, because registered entries may be in the set),
// an explicit incomplete marker and the "per-path gap not recorded" note. The
// persisted pending_evidence name must not appear on the read wire.
func TestFactViewAndFactJSONDeclaredEvidenceReadout(t *testing.T) {
	partial := model.Fact{
		ID: "f_partial", Kind: "vuln", Title: "部分保全", ClaimVersion: 2,
		EvidenceIDs:     []string{"e_a", "e_b"},
		PendingEvidence: []string{"raw/a.txt", "raw/b.txt", "raw/c.txt"},
	}
	declaredOnly := model.Fact{
		ID: "f_declared", Kind: "vuln", Title: "只声明", ClaimVersion: 1,
		PendingEvidence: []string{"raw/x.txt", "raw/y.txt"},
	}
	complete := model.Fact{
		ID: "f_ok", Kind: "vuln", Title: "完整", ClaimVersion: 1,
		EvidenceIDs: []string{"e_1", "e_2"},
	}
	for name, fn := range map[string]func(model.Fact) []byte{
		"factView": func(f model.Fact) []byte { b, _ := json.Marshal(toFactView(f)); return b },
		"factJSON": func(f model.Fact) []byte { b, _ := json.Marshal(factJSONOf(f)); return b },
	} {
		raw := fn(partial)
		obj := jsonObject(t, raw)
		if _, ok := obj["pending_evidence"]; ok {
			t.Fatalf("%s partial row still emits pending_evidence: %s", name, raw)
		}
		if obj["evidence"] != float64(2) || obj["declared_evidence"] != float64(3) ||
			obj["evidence_incomplete"] != true {
			t.Fatalf("%s partial counts = %s", name, raw)
		}
		paths, _ := obj["declared_evidence_paths"].([]any)
		if len(paths) != 3 || paths[0] != "raw/a.txt" || paths[2] != "raw/c.txt" {
			t.Fatalf("%s declared paths = %s", name, raw)
		}
		note, _ := obj["evidence_note"].(string)
		if !strings.Contains(note, "未完整保全") || !strings.Contains(note, "具体未登记项账本未记录，无法确定") ||
			!strings.Contains(note, "声明路径（其中可能已有登记项）") {
			t.Fatalf("%s partial note = %q", name, note)
		}
		for _, bad := range []string{"另有声明但未登记", "收口时才登记"} {
			if strings.Contains(string(raw), bad) {
				t.Fatalf("%s carries misleading %q: %s", name, bad, raw)
			}
		}

		raw = fn(declaredOnly)
		obj = jsonObject(t, raw)
		if obj["evidence"] != float64(0) || obj["declared_evidence"] != float64(2) ||
			obj["evidence_incomplete"] != true {
			t.Fatalf("%s declared-only counts = %s", name, raw)
		}
		if note, _ := obj["evidence_note"].(string); !strings.Contains(note, "可能尚未收口或保全未成功") ||
			strings.Contains(note, "收口时才登记") {
			t.Fatalf("%s declared-only note = %q", name, note)
		}

		raw = fn(complete)
		obj = jsonObject(t, raw)
		if obj["evidence"] != float64(2) {
			t.Fatalf("%s complete evidence count = %s", name, raw)
		}
		for _, absent := range []string{"pending_evidence", "declared_evidence", "declared_evidence_paths", "evidence_incomplete", "evidence_note"} {
			if _, ok := obj[absent]; ok {
				t.Fatalf("%s complete row emitted %s: %s", name, absent, raw)
			}
		}
	}
}

// Withheld rows are placeholders: even a stale pending path set on the row
// must not surface any evidence readout in either projection.
func TestFactViewAndFactJSONWithheldCarryNoEvidenceReadout(t *testing.T) {
	hidden := model.Fact{
		ID: "f_hidden", Kind: "vuln", IntentID: "in_1", Title: "旧标题",
		EvidenceIDs:     []string{"e_old"},
		PendingEvidence: []string{"raw/old.txt"},
		Withheld:        &model.FactWithheld{Reason: model.WithheldAssertionChanged, Note: "本次读取未展示正文：该记录已有更新断言"},
	}
	for name, raw := range map[string][]byte{
		"factView": func() []byte { b, _ := json.Marshal(toFactView(hidden)); return b }(),
		"factJSON": func() []byte { b, _ := json.Marshal(factJSONOf(hidden)); return b }(),
	} {
		obj := jsonObject(t, raw)
		for _, absent := range []string{"pending_evidence", "evidence", "evidence_ids", "declared_evidence", "declared_evidence_paths", "evidence_incomplete", "evidence_note", "title"} {
			if _, ok := obj[absent]; ok {
				t.Fatalf("%s withheld row leaked %s: %s", name, absent, raw)
			}
		}
		for _, leaked := range []string{"raw/old.txt", "旧标题", "e_old"} {
			if strings.Contains(string(raw), leaked) {
				t.Fatalf("%s withheld row leaked %q: %s", name, leaked, raw)
			}
		}
	}
}

// End-to-end participant HTTP reads: GET /api/facts and GET /api/facts/{id}
// carry the new fields, not pending_evidence, and withheld rows stay clean.
func TestAgentHTTPDeclaredEvidenceReadout(t *testing.T) {
	f := newAgentFixture(t)
	fact, err := f.p.Store.AddFact(model.Fact{
		IntentID: f.src.ID, Kind: "vuln", Title: "部分保全的结论",
		EvidenceIDs:     []string{"e_a", "e_b"},
		PendingEvidence: []string{"raw/a.txt", "raw/b.txt", "raw/c.txt"},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/api/facts?intent=" + f.src.ID, "/api/facts/" + fact.ID} {
		rec := f.call(t, f.srcID, http.MethodGet, path, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s = %d %s", path, rec.Code, rec.Body.String())
		}
		raw := rec.Body.String()
		for _, bad := range []string{"pending_evidence", "另有声明但未登记", "收口时才登记"} {
			if strings.Contains(raw, bad) {
				t.Fatalf("%s leaked %q: %s", path, bad, raw)
			}
		}
		for _, want := range []string{
			`"evidence":2`, `"declared_evidence":3`, `"evidence_incomplete":true`,
			`"declared_evidence_paths":["raw/a.txt","raw/b.txt","raw/c.txt"]`,
			`"evidence_note":"已登记 2 份；声明原件 3 份，未完整保全；声明路径（其中可能已有登记项）；具体未登记项账本未记录，无法确定。"`,
		} {
			if !strings.Contains(raw, want) {
				t.Fatalf("%s missing %s: %s", path, want, raw)
			}
		}
	}
}
