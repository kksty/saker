package retrieval

import (
	"strings"
	"testing"

	"github.com/kksty/saker/internal/model"
)

// A correction beyond the 240-rune display budget leaves the visible summary
// identical while bumping the assertion version. The reader must be able to see
// both facts: the version changed, and the visible summary was actually cut.
// The old tail must not reappear; the old version remains an operator-only
// revision read. Failure would let the same visible text hide the correction or
// make the old tail readable through the delivery.
func TestTailChangeBeyondSummaryBudgetKeepsVersionAndCutVisible(t *testing.T) {
	s := ledger(t)
	prefix := strings.Repeat("文", 240)
	first, err := s.AddFact(model.Fact{Kind: "host", Title: "适用范围", Summary: prefix + "仅适用于第一版。"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateFact(first.ID, func(f *model.Fact) { f.Summary = prefix + "仅适用于第二版。" }); err != nil {
		t.Fatal(err)
	}
	ctx, err := WorkingContext(s, "commander")
	if err != nil {
		t.Fatal(err)
	}
	row := findFact(ctx.Survey.Facts, first.ID)
	if row == nil {
		t.Fatal("survey row missing")
	}
	if row.ClaimVersion != 2 {
		t.Fatalf("claim_version = %d, want 2 (the correction is visible as a version)", row.ClaimVersion)
	}
	if row.Summary != prefix+"…" || !row.SummaryTruncated {
		t.Fatalf("visible summary = %q truncated=%v, want 240-prefix + ellipsis/true", row.Summary, row.SummaryTruncated)
	}
	change := changeRow(t, ctx, first.ID, "update")
	if change.ContentState != DeliveryContentVisible || change.ClaimVersion != 2 ||
		change.Summary != prefix+"…" || !change.SummaryTruncated {
		t.Fatalf("change row = %+v, want visible v2 with truncated summary", change)
	}
	// Neither display may reveal the tail that the budget cuts; the old tail is
	// not current content either.
	for _, text := range []string{collectSurveySummary(ctx, first.ID), change.Summary} {
		if strings.Contains(text, "第一版") || strings.Contains(text, "第二版") {
			t.Fatalf("cut tail leaked into delivered summary: %q", text)
		}
	}
	// The operator revision read still carries each full version, so the change
	// after the cut is checkable there rather than inferred from identical text.
	revs, err := Revisions(s, first.ID, "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(revs.Versions) != 2 || revs.Versions[0].Assertion == nil || revs.Versions[1].Assertion == nil {
		t.Fatalf("revision versions = %+v", revs.Versions)
	}
	if !strings.HasSuffix(revs.Versions[0].Assertion.Summary, "第一版。") ||
		!strings.HasSuffix(revs.Versions[1].Assertion.Summary, "第二版。") {
		t.Fatalf("revision read lost the full tails: %q / %q",
			revs.Versions[0].Assertion.Summary, revs.Versions[1].Assertion.Summary)
	}
}

// A change inside the visible budget stays visible as different text, and is
// not flagged as cut; a short summary that already ends with "…" is complete.
// Failure would mark an intact short summary or hide that the visible text
// changed.
func TestVisibleChangeStaysVisibleAndIsNotFlaggedAsCut(t *testing.T) {
	s := ledger(t)
	fact, err := s.AddFact(model.Fact{Kind: "host", Title: "文档适用范围", Summary: "仅适用于第一版…"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateFact(fact.ID, func(f *model.Fact) { f.Summary = "仅适用于第二版…" }); err != nil {
		t.Fatal(err)
	}
	ctx, err := WorkingContext(s, "commander")
	if err != nil {
		t.Fatal(err)
	}
	row := findFact(ctx.Survey.Facts, fact.ID)
	if row == nil || row.Summary != "仅适用于第二版…" || row.SummaryTruncated {
		t.Fatalf("short visible change = %+v, want changed text without truncation flag", row)
	}
	change := changeRow(t, ctx, fact.ID, "update")
	if change.Summary != "仅适用于第二版…" || change.SummaryTruncated {
		t.Fatalf("short change row summary = %+v, want changed text without truncation flag", change)
	}
}

func collectSurveySummary(ctx Context, id string) string {
	if row := findFact(ctx.Survey.Facts, id); row != nil {
		return row.Summary
	}
	return ""
}
