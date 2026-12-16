package main

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/project"
	"github.com/kksty/saker/internal/store"
	"github.com/kksty/saker/internal/vulnlib"
)

// The library outlives the project, so the entry must carry the fact's grade at
// write time; after a delete there is no ledger left to copy it from.
func TestRecordVulnCarriesSeverityIntoTheLibrary(t *testing.T) {
	lib, err := vulnlib.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	p := &project.Project{
		Manifest: project.Manifest{ID: "p_1", Name: "proj"},
		CaseDir:  t.TempDir(),
		Store:    st,
	}
	h := &hub{vulns: lib}
	h.recordVuln(p, model.Fact{
		ID: "f_1", Kind: "vuln", Title: "越权读订单",
		Severity: model.SeverityCritical,
	}, nil)
	entries := lib.List("p_1", "", 10)
	if len(entries) != 1 {
		t.Fatalf("entries = %d, want 1", len(entries))
	}
	if got := entries[0].Severity; got != model.SeverityCritical {
		t.Fatalf("entry severity = %q, want %q", got, model.SeverityCritical)
	}
}

// A failed review attempt is not the entry's latest judgment. The library keeps
// the reasoned pass even when a later attempt delivered no verdict; an entry
// whose only history is attempts stays without a review (nil), not with the
// attempt's placeholder verdict and platform diagnostic.
func TestRecordVulnSkipsReviewAttempts(t *testing.T) {
	lib, err := vulnlib.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	p := &project.Project{
		Manifest: project.Manifest{ID: "p_1", Name: "proj"},
		CaseDir:  t.TempDir(),
		Store:    st,
	}
	h := &hub{vulns: lib}

	reviewed, err := st.AddFact(model.Fact{Kind: "vuln", Title: "有依据的越权"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.ReviewFact(model.Review{
		FactID: reviewed.ID, Verdict: "pass", Notes: "重跑 200，返回全部订单", VerifierRun: "run_pass",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.ReviewFact(model.Review{
		Kind: model.ReviewKindAttempt, FactID: reviewed.ID, Verdict: "needs_evidence",
		Diagnostic: "复核运行没有给出可用判定：没写 review.json", VerifierRun: "run_attempt",
		CreatedAt: time.Now().Add(time.Minute),
	}); err != nil {
		t.Fatal(err)
	}
	h.recordVuln(p, reviewed, nil)

	onlyAttempt, err := st.AddFact(model.Fact{Kind: "vuln", Title: "只有未交卷记录"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.ReviewFact(model.Review{
		Kind: model.ReviewKindAttempt, FactID: onlyAttempt.ID, Verdict: "needs_evidence",
		Diagnostic: "没写 review.json", VerifierRun: "run_attempt_2",
	}); err != nil {
		t.Fatal(err)
	}
	h.recordVuln(p, onlyAttempt, nil)

	entries := lib.List("p_1", "", 10)
	bySource := map[string]vulnlib.Entry{}
	for _, e := range entries {
		bySource[e.SourceID] = e
	}
	got := bySource[reviewed.ID]
	if got.Review == nil || got.Review.Verdict != "pass" || got.Review.Notes == "" || got.Review.VerifierRun != "run_pass" {
		t.Fatalf("library review = %+v, want the reasoned pass, not the later attempt", got.Review)
	}
	if got := bySource[onlyAttempt.ID]; got.Review != nil {
		t.Fatalf("an attempt-only history became a library review: %+v", got.Review)
	}
}
