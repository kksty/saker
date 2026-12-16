package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/kksty/saker/internal/vulnlib"
)

// GET /api/vulns is the console's wire contract for the global library. The
// entry must say how it is reproduced (`proof`) and what the last verifier said
// (`review`, omitted when there is none) — after a project is deleted the
// ledger is gone, so these cannot be joined in the frontend (D105).
func TestServeVulnsCarriesProofAndReview(t *testing.T) {
	lib, err := vulnlib.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	created := time.Date(2026, 11, 5, 9, 0, 0, 0, time.UTC)
	if _, err := lib.Upsert(vulnlib.Entry{
		ProjectID: "acme", SourceID: "f_1", Title: "越权读订单",
		DeclaredConfidence: "observed", Proof: "dynamic",
		ClaimVersion: 2, ClaimHash: "hash-v2",
		Review: &vulnlib.Review{
			Verdict: "pass", Notes: "重跑 200 且返回全部订单", VerifierRun: "r_7", CreatedAt: created,
			ClaimVersion: 2, ClaimHash: "hash-v2",
		},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := lib.Upsert(vulnlib.Entry{
		ProjectID: "acme", SourceID: "f_2", Title: "没有复核记录的弱口令",
		DeclaredConfidence: "inferred",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := lib.Upsert(vulnlib.Entry{
		ProjectID: "acme", SourceID: "f_3", Title: "作者撤回的记录", Withdrawn: true,
	}); err != nil {
		t.Fatal(err)
	}

	h := &hub{vulns: lib}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/vulns", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
	}
	var out struct {
		Vulns []map[string]json.RawMessage `json:"vulns"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("response is not json: %v", err)
	}
	if len(out.Vulns) != 3 {
		t.Fatalf("vulns = %d, want 3", len(out.Vulns))
	}

	bySource := map[string]map[string]json.RawMessage{}
	for _, v := range out.Vulns {
		var id string
		if err := json.Unmarshal(v["source_id"], &id); err != nil {
			t.Fatalf("source_id = %s", v["source_id"])
		}
		bySource[id] = v
	}

	reviewed := bySource["f_1"]
	if string(reviewed["proof"]) != `"dynamic"` {
		t.Fatalf("proof = %s, want \"dynamic\"", reviewed["proof"])
	}
	if string(reviewed["claim_version"]) != "2" || string(reviewed["claim_hash"]) != `"hash-v2"` {
		t.Fatalf("entry binding = %s/%s, want 2/\"hash-v2\"", reviewed["claim_version"], reviewed["claim_hash"])
	}
	var review struct {
		Verdict      string    `json:"verdict"`
		Notes        string    `json:"notes"`
		VerifierRun  string    `json:"verifier_run"`
		CreatedAt    time.Time `json:"created_at"`
		ClaimVersion uint64    `json:"claim_version"`
		ClaimHash    string    `json:"claim_hash"`
	}
	if err := json.Unmarshal(reviewed["review"], &review); err != nil {
		t.Fatalf("review = %s: %v", reviewed["review"], err)
	}
	if review.Verdict != "pass" || review.Notes == "" || review.VerifierRun != "r_7" || !review.CreatedAt.Equal(created) {
		t.Fatalf("review = %+v", review)
	}
	if review.ClaimVersion != 2 || review.ClaimHash != "hash-v2" {
		t.Fatalf("review binding = v%d/%s, want v2/hash-v2", review.ClaimVersion, review.ClaimHash)
	}

	// No review and no proof mode: both are omitted rather than emitted empty.
	pending := bySource["f_2"]
	if raw, ok := pending["review"]; ok {
		t.Fatalf("an unreviewed entry must omit review, got %s", raw)
	}
	if raw, ok := pending["proof"]; ok {
		t.Fatalf("an entry with no proof mode must omit proof, got %s", raw)
	}
	// Withdrawal is the entry's only state; the wire still names it so the
	// console can mark a retracted record after the project is gone.
	withdrawn := bySource["f_3"]
	if string(withdrawn["withdrawn"]) != "true" {
		t.Fatalf("withdrawn entry = %s, want withdrawn:true", withdrawn["withdrawn"])
	}
	if _, ok := withdrawn["status"]; ok {
		t.Fatalf("the wire still carries a removed status field: %s", withdrawn["status"])
	}
	for id, v := range bySource {
		var label string
		if err := json.Unmarshal(v["label"], &label); err != nil || label == "" {
			t.Fatalf("%s label = %s, want non-empty string", id, v["label"])
		}
		if raw, ok := v["labeled_at"]; ok {
			t.Fatalf("%s was never labelled, must omit labeled_at, got %s", id, raw)
		}
	}
}
