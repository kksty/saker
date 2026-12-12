package api

import (
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/model"
)

// A fact's only state is "withdrawn or not": renderFact hides a withdrawn row's
// text and keeps the marker, while a live row shows its title and summary. The
// note marker is a reference-material label, not a review state.
func TestRenderFactHidesWithdrawnAndShowsLive(t *testing.T) {
	retractedAt := time.Now()
	withdrawn := model.Fact{ID: "f_w", Kind: "vuln", Title: "TITLE-W", Summary: "SUMMARY-W", RetractedAt: &retractedAt}
	got := renderFact(withdrawn, "")
	if strings.Contains(got, "TITLE-W") || strings.Contains(got, "SUMMARY-W") {
		t.Fatalf("withdrawn fact leaked its text: %q", got)
	}
	if !strings.Contains(got, "已撤回") {
		t.Fatalf("withdrawn fact lost its marker: %q", got)
	}

	live := model.Fact{ID: "f_live", Kind: "vuln", Title: "TITLE-L", Summary: "SUMMARY-L"}
	if got := renderFact(live, ""); !strings.Contains(got, "TITLE-L") || !strings.Contains(got, "SUMMARY-L") {
		t.Fatalf("live fact hidden: %q", got)
	}
	if strings.Contains(renderFact(live, ""), "已撤回") {
		t.Fatalf("live fact reads as withdrawn: %q", renderFact(live, ""))
	}

	note := model.Fact{ID: "f_note", Kind: "note", Title: "LEAD", Summary: "SUMMARY-N"}
	if got := renderFact(note, ""); !strings.Contains(got, "线索") || !strings.Contains(got, "LEAD") {
		t.Fatalf("note lost its reference-material marker or text: %q", got)
	}
}

func TestReadinessAllowsPremiseWithoutEvidence(t *testing.T) {
	s, p, _, _ := proofPolicyFixture(t)
	bare, err := p.Store.AddFact(model.Fact{Kind: "vuln", Title: "无证据前提"})
	if err != nil {
		t.Fatal(err)
	}
	in, err := p.Store.CreateIntent(model.Intent{Title: "使用无证据前提", FromFactIDs: []string{bare.ID}})
	if err != nil {
		t.Fatal(err)
	}
	got := s.readiness(p.Store.Snapshot(), in, false)
	if len(got.Premises) != 1 {
		t.Fatalf("premises = %d, want 1", len(got.Premises))
	}
	row := got.Premises[0]
	if row.Status != premiseRecorded || row.Integrity != "none" {
		t.Fatalf("premise without evidence = %+v, want status=recorded integrity=none", row)
	}
}
