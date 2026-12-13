package store

import (
	"reflect"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/model"
)

func mustVerifiedSource(t *testing.T, s *Store, title string) model.Fact {
	t.Helper()
	ev, err := s.AddEvidence(model.Evidence{IntentID: "in_1", URI: "in_1/" + title + ".txt", Name: title + ".txt"})
	if err != nil {
		t.Fatal(err)
	}
	return verifiedSupport(t, s, ev.ID, title)
}

// A confirmation binds the claim versions it accepted. A later correction keeps
// the original receipt and its history but makes the label stale; re-confirming
// the new version is a new explicit write and appends a second receipt.
func TestPlaybookConfirmationBindsSourceClaimVersions(t *testing.T) {
	s := open(t)
	src := mustVerifiedSource(t, s, "来源事实")
	p, changed, err := s.UpsertPlaybook(model.Playbook{
		Title: "复用打法", When: "当条件 A", Origin: model.PlaybookFromExecutor,
		FromFactIDs: []string{src.ID}, SourceRunID: "run_1",
	})
	if err != nil || !changed {
		t.Fatalf("confirm: changed=%v err=%v", changed, err)
	}
	if p.FromFactClaims[src.ID] != src.ClaimVersion {
		t.Fatalf("claim binding = %v, want v%d", p.FromFactClaims, src.ClaimVersion)
	}
	if len(p.Confirmations) != 1 || p.Confirmations[0].FromFactClaims[src.ID] != src.ClaimVersion {
		t.Fatalf("confirmation receipt = %+v", p.Confirmations)
	}
	if !p.Confirmed(model.FactIndex(s.Snapshot().Facts)) {
		t.Fatal("a verified bound source did not confirm the entry")
	}

	// Correct the assertion. The old entry is kept exactly as written; only the
	// read-side label says its basis changed.
	corrected, err := s.UpdateFact(src.ID, func(f *model.Fact) { f.Summary = "更正后的断言" })
	if err != nil {
		t.Fatal(err)
	}
	if corrected.ClaimVersion == src.ClaimVersion {
		t.Fatal("fixture did not bump the claim version")
	}
	stored, _ := s.PlaybookByID(p.ID)
	facts := model.FactIndex(s.Snapshot().Facts)
	if stored.Confirmed(facts) {
		t.Fatal("a corrected source still confirmed the old entry")
	}
	problem := stored.SourceProblem(facts)
	if !strings.Contains(problem, "已更新") || !strings.Contains(problem, src.ID) {
		t.Fatalf("source change not named: %q", problem)
	}
	if stored.FromFactClaims[src.ID] != src.ClaimVersion || len(stored.Confirmations) != 1 {
		t.Fatalf("the old receipt was rewritten: %+v", stored)
	}
	if annotated := stored.WithSourceState(facts); !annotated.SourceChanged || annotated.SourceChange == "" {
		t.Fatalf("source change not exposed for reading: %+v", annotated)
	}

	// A new review of v2 alone is not a new confirmation.
	if _, err := s.ReviewFact(model.Review{FactID: src.ID, Verdict: "pass", VerifierRun: "run_2"}); err != nil {
		t.Fatal(err)
	}
	still, _ := s.PlaybookByID(p.ID)
	if still.Confirmed(model.FactIndex(s.Snapshot().Facts)) {
		t.Fatal("a passing review of the source alone restored the old confirmation")
	}

	// The executor explicitly citing the v2 source is the new receipt.
	again, changed, err := s.UpsertPlaybook(model.Playbook{
		Title: "复用打法", When: "当条件 A", Origin: model.PlaybookFromExecutor,
		FromFactIDs: []string{src.ID}, SourceRunID: "run_3",
	})
	if err != nil || !changed {
		t.Fatalf("re-confirm: changed=%v err=%v", changed, err)
	}
	if again.ID != p.ID {
		t.Fatalf("re-confirmation created a second row: %s vs %s", again.ID, p.ID)
	}
	if again.FromFactClaims[src.ID] != corrected.ClaimVersion || len(again.Confirmations) != 2 {
		t.Fatalf("new confirmation = %+v", again)
	}
	if !again.Confirmed(model.FactIndex(s.Snapshot().Facts)) {
		t.Fatal("the new explicit confirmation did not restore the label")
	}
}

// A corrected source claim and a withdrawn source both invalidate a stored
// confirmation without rewriting the row. Re-citing the corrected assertion (the
// explicit from_fact_ids path on an edit) is a new confirmation bound to the
// current content version and the accepted claim version; the withdrawn source
// cannot be re-cited, because withdrawal is not a version of the same assertion.
func TestSourceCorrectionRecoversThroughExplicitReconfirmation(t *testing.T) {
	s := open(t)
	src := mustVerifiedSource(t, s, "来源事实")
	p, _, err := s.UpsertPlaybook(model.Playbook{
		Title: "来源更正恢复", When: "当条件 A", Origin: model.PlaybookFromExecutor,
		FromFactIDs: []string{src.ID}, SourceRunID: "run_1",
	})
	if err != nil {
		t.Fatal(err)
	}
	firstReceipt := p.Confirmations[0]
	if firstReceipt.ContentHash != p.ContentDigest() || firstReceipt.ContentVersion != 0 {
		t.Fatalf("first receipt did not bind the confirmed content: %+v", firstReceipt)
	}

	corrected, err := s.UpdateFact(src.ID, func(f *model.Fact) { f.Summary = "更正后的断言" })
	if err != nil {
		t.Fatal(err)
	}
	stale, _ := s.PlaybookByID(p.ID)
	facts := model.FactIndex(s.Snapshot().Facts)
	if stale.Confirmed(facts) {
		t.Fatal("a corrected source still confirmed the stored label")
	}
	if annotated := stale.WithSourceState(facts); !annotated.SourceChanged {
		t.Fatalf("source correction not exposed: %+v", annotated)
	}
	if len(stale.Confirmations) != 1 || !reflect.DeepEqual(stale.Confirmations[0], firstReceipt) {
		t.Fatalf("source correction rewrote the receipt: %+v", stale.Confirmations)
	}

	// Re-cite the same fact at its new claim version with unchanged content: the
	// store validates it, stamps v2 and appends a receipt for content v0.
	again, err := s.EditPlaybook(p.ID, stale.UpdatedAt, "pt_in_1", PlaybookEdit{FromFactIDs: editFactIDs([]string{src.ID})})
	if err != nil {
		t.Fatal(err)
	}
	if !again.Confirmed(model.FactIndex(s.Snapshot().Facts)) {
		t.Fatal("re-citing the corrected source did not restore confirmation")
	}
	if again.ContentVersion != 0 || len(again.Confirmations) != 2 {
		t.Fatalf("re-confirmation moved content or lost history: v%d %+v", again.ContentVersion, again.Confirmations)
	}
	if !reflect.DeepEqual(again.Confirmations[0], firstReceipt) {
		t.Fatal("re-confirmation rewrote the older receipt")
	}
	newest := again.Confirmations[1]
	if newest.ContentVersion != 0 || newest.ContentHash != again.ContentDigest() ||
		newest.FromFactClaims[src.ID] != corrected.ClaimVersion {
		t.Fatalf("new receipt does not bind content and claim versions: %+v", newest)
	}

	// Withdrawal keeps the record but not the label: it is not a newer version to
	// re-cite, so the row stays a candidate with all receipts intact.
	withdrawn, err := s.WithdrawFact(src.ID, "operator", "", "来源不成立")
	if err != nil {
		t.Fatal(err)
	}
	after, _ := s.PlaybookByID(p.ID)
	afterFacts := model.FactIndex(s.Snapshot().Facts)
	if after.Confirmed(afterFacts) {
		t.Fatal("a withdrawn source still confirmed the row")
	}
	if problem := after.SourceProblem(afterFacts); !strings.Contains(problem, "撤回") {
		t.Fatalf("withdrawal not named: %q", problem)
	}
	if len(after.Confirmations) != 2 || !reflect.DeepEqual(after.Confirmations, again.Confirmations) {
		t.Fatalf("withdrawal rewrote confirmation history: %+v", after.Confirmations)
	}
	if _, err := s.EditPlaybook(p.ID, after.UpdatedAt, "pt_in_1", PlaybookEdit{FromFactIDs: editFactIDs([]string{src.ID})}); err == nil {
		t.Fatal("a withdrawn fact was accepted as a new confirmation basis")
	}
	_ = withdrawn
}

// The same title from two independent sources is two entries with their own
// receipts; a later write continues the matching source, not whichever row the
// title happened to find first.
func TestSameTitlePlaybooksKeepIndependentSourceHistories(t *testing.T) {
	s := open(t)
	first := mustVerifiedSource(t, s, "来源一")
	second := mustVerifiedSource(t, s, "来源二")
	a, _, err := s.UpsertPlaybook(model.Playbook{
		Title: "同名打法", When: "条件一", Origin: model.PlaybookFromExecutor,
		FromFactIDs: []string{first.ID}, SourceRunID: "run_a",
	})
	if err != nil {
		t.Fatal(err)
	}
	b, _, err := s.UpsertPlaybook(model.Playbook{
		Title: "同名打法", When: "条件二", Origin: model.PlaybookFromExecutor,
		FromFactIDs: []string{second.ID}, SourceRunID: "run_b",
	})
	if err != nil {
		t.Fatal(err)
	}
	if a.ID == b.ID {
		t.Fatal("two independent sources with one title were merged")
	}
	rows := s.Playbooks()
	var same int
	for _, row := range rows {
		if row.Title != "同名打法" {
			continue
		}
		same++
		if row.ID == a.ID && (len(row.FromFactIDs) != 1 || row.FromFactIDs[0] != first.ID) {
			t.Fatalf("first row lost its source: %+v", row)
		}
		if row.ID == b.ID && (len(row.FromFactIDs) != 1 || row.FromFactIDs[0] != second.ID) {
			t.Fatalf("second row lost its source: %+v", row)
		}
	}
	if same != 2 {
		t.Fatalf("same-title rows = %d, want 2", same)
	}

	// A write citing the first source updates the first entry only.
	continued, _, err := s.UpsertPlaybook(model.Playbook{
		Title: "同名打法", When: "条件一修订", Origin: model.PlaybookFromExecutor,
		FromFactIDs: []string{first.ID}, SourceRunID: "run_a2",
	})
	if err != nil {
		t.Fatal(err)
	}
	if continued.ID != a.ID {
		t.Fatalf("continuation went to %s, want %s", continued.ID, a.ID)
	}
	if other, _ := s.PlaybookByID(b.ID); len(other.FromFactIDs) != 1 || other.FromFactIDs[0] != second.ID {
		t.Fatalf("the independent row was changed: %+v", other)
	}
}
