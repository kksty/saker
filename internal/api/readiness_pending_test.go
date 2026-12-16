package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/model"
)

// PendingEvidence stores the whole declared original path set, not the
// unregistered subset. A premise read must therefore expose the registered
// count, the full declared count, and an explicit incomplete marker/note —
// never call the declared set "pending" paths, never derive a pending count
// from its length, and never leak the paths into readiness. The M=0 case says
// the declaration may still be running or preservation may have failed; it
// must not claim "only registered at settlement".
func TestReadinessReportsDeclaredEvidenceWithoutPendingCount(t *testing.T) {
	s, p := newBindingServer(t)
	partial, err := p.Store.AddFact(model.Fact{
		Kind:            "vuln",
		Title:           "部分保全的观察",
		EvidenceIDs:     []string{"e_a", "e_b"},
		PendingEvidence: []string{"raw/a.txt", "raw/b.txt", "raw/c.txt"},
	})
	if err != nil {
		t.Fatal(err)
	}
	declaredOnly, err := p.Store.AddFact(model.Fact{
		Kind:            "vuln",
		Title:           "只声明未登记的观察",
		PendingEvidence: []string{"raw/x.txt"},
	})
	if err != nil {
		t.Fatal(err)
	}
	settled, err := p.Store.AddFact(model.Fact{
		Kind: "vuln", Title: "已完整登记的观察", EvidenceIDs: []string{"e_ok"},
	})
	if err != nil {
		t.Fatal(err)
	}
	plain, err := p.Store.AddFact(model.Fact{Kind: "vuln", Title: "没有证据的观察"})
	if err != nil {
		t.Fatal(err)
	}
	in, err := p.Store.CreateIntent(model.Intent{
		Title:       "使用四个前提",
		FromFactIDs: []string{partial.ID, declaredOnly.ID, settled.ID, plain.ID},
	})
	if err != nil {
		t.Fatal(err)
	}

	got := s.readiness(p.Store.Snapshot(), in, false)
	if len(got.Premises) != 4 {
		t.Fatalf("premises = %d, want 4", len(got.Premises))
	}
	byID := map[string]premiseReadiness{}
	for _, row := range got.Premises {
		byID[row.ID] = row
	}
	if row := byID[partial.ID]; row.Evidence != 2 || row.DeclaredEvidence != 3 ||
		!row.EvidenceIncomplete || !strings.Contains(row.EvidenceNote, "未完整保全") ||
		!strings.Contains(row.EvidenceNote, "具体未登记项账本未记录，无法确定") {
		t.Fatalf("partial premise = %+v", row)
	}
	if row := byID[declaredOnly.ID]; row.Evidence != 0 || row.DeclaredEvidence != 1 ||
		!row.EvidenceIncomplete || row.Integrity != "none" ||
		!strings.Contains(row.EvidenceNote, "可能尚未收口或保全未成功") ||
		strings.Contains(row.EvidenceNote, "收口时才登记") {
		t.Fatalf("declared-only premise = %+v", row)
	}
	if row := byID[settled.ID]; row.Evidence != 1 || row.DeclaredEvidence != 0 ||
		row.EvidenceIncomplete || row.EvidenceNote != "" {
		t.Fatalf("settled premise = %+v", row)
	}
	if row := byID[plain.ID]; row.Evidence != 0 || row.DeclaredEvidence != 0 ||
		row.EvidenceIncomplete || row.EvidenceNote != "" {
		t.Fatalf("plain premise = %+v", row)
	}

	rec := call(t, s, http.MethodGet, "/api/intents/"+in.ID+"/readiness", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("readiness = %d %s", rec.Code, rec.Body.String())
	}
	raw := rec.Body.String()
	// Readiness exposes counts and the uncertainty note; the declared paths stay
	// out of the body, and the old misleading field name is gone.
	for _, leaked := range []string{"raw/a.txt", "raw/b.txt", "raw/c.txt", "raw/x.txt", "pending_evidence"} {
		if strings.Contains(raw, leaked) {
			t.Fatalf("readiness leaked %q: %s", leaked, raw)
		}
	}
	var out struct {
		Premises []map[string]any `json:"premises"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	seen := 0
	for _, row := range out.Premises {
		id, _ := row["id"].(string)
		switch id {
		case partial.ID:
			seen++
			if row["evidence"] != float64(2) || row["declared_evidence"] != float64(3) ||
				row["evidence_incomplete"] != true ||
				!strings.Contains(row["evidence_note"].(string), "具体未登记项账本未记录") {
				t.Fatalf("partial premise JSON = %v", row)
			}
		case declaredOnly.ID:
			seen++
			if row["evidence"] != float64(0) || row["declared_evidence"] != float64(1) ||
				row["evidence_incomplete"] != true {
				t.Fatalf("declared-only premise JSON = %v", row)
			}
		case settled.ID:
			seen++
			if row["evidence"] != float64(1) || row["declared_evidence"] != nil ||
				row["evidence_incomplete"] != nil {
				t.Fatalf("settled premise JSON = %v", row)
			}
		case plain.ID:
			seen++
			if row["evidence"] != float64(0) || row["declared_evidence"] != nil ||
				row["evidence_incomplete"] != nil {
				t.Fatalf("plain premise JSON = %v", row)
			}
		default:
			t.Fatalf("unexpected premise row %v", row)
		}
	}
	if seen != 4 {
		t.Fatalf("premise rows seen = %d, want 4: %v", seen, out.Premises)
	}
}
