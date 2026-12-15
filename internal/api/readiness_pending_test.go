package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/model"
)

// A fact declared by a still-running direction can name evidence paths the
// ledger has not registered yet (model.Fact.PendingEvidence): EvidenceIDs stays
// empty until settlement. Readiness used to expose only integrity, so a premise
// with pending evidence looked like a fact with no evidence at all.
// pending_evidence must carry the declared count (never the paths), appear only
// when non-zero, and leave the zero-pending JSON unchanged.
func TestReadinessReportsPendingEvidenceCount(t *testing.T) {
	s, p := newBindingServer(t)
	pending, err := p.Store.AddFact(model.Fact{
		Kind:            "vuln",
		Title:           "待登记证据的观察",
		PendingEvidence: []string{"raw/secret-proof.txt", "raw/second.txt"},
	})
	if err != nil {
		t.Fatal(err)
	}
	plain, err := p.Store.AddFact(model.Fact{Kind: "vuln", Title: "没有待登记证据的观察"})
	if err != nil {
		t.Fatal(err)
	}
	in, err := p.Store.CreateIntent(model.Intent{Title: "使用两个前提", FromFactIDs: []string{pending.ID, plain.ID}})
	if err != nil {
		t.Fatal(err)
	}

	got := s.readiness(p.Store.Snapshot(), in, false)
	if len(got.Premises) != 2 {
		t.Fatalf("premises = %d, want 2", len(got.Premises))
	}
	byID := map[string]premiseReadiness{}
	for _, row := range got.Premises {
		byID[row.ID] = row
	}
	if byID[pending.ID].PendingEvidence != 2 {
		t.Fatalf("pending premise = %+v, want pending_evidence=2", byID[pending.ID])
	}
	if byID[pending.ID].Integrity != "none" {
		t.Fatalf("pending evidence must not read as registered evidence: integrity=%q", byID[pending.ID].Integrity)
	}
	if byID[plain.ID].PendingEvidence != 0 {
		t.Fatalf("plain premise = %+v, want pending_evidence=0", byID[plain.ID])
	}

	rec := call(t, s, http.MethodGet, "/api/intents/"+in.ID+"/readiness", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("readiness = %d %s", rec.Code, rec.Body.String())
	}
	raw := rec.Body.String()
	// Only the count travels; the declared paths stay out of the readiness body.
	for _, path := range []string{"raw/secret-proof.txt", "raw/second.txt"} {
		if strings.Contains(raw, path) {
			t.Fatalf("readiness leaked declared evidence path %q: %s", path, raw)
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
		count, has := row["pending_evidence"]
		switch id {
		case pending.ID:
			seen++
			if !has || count != float64(2) {
				t.Fatalf("pending premise JSON = %v, want pending_evidence=2", row)
			}
		case plain.ID:
			seen++
			if has {
				t.Fatalf("premise without pending evidence emitted pending_evidence: %v", row)
			}
		default:
			t.Fatalf("unexpected premise row %v", row)
		}
	}
	if seen != 2 {
		t.Fatalf("premise rows seen = %d, want 2: %v", seen, out.Premises)
	}
}
