package board

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

// goalBoundsStore builds a ledger whose goal lists are both longer than the
// board limit: 25 open goals, 25 met goals whose completion receipt cites a
// fact that has since changed (stale -> needs_review), 4 fresh met goals and 2
// closed goals. Ledger truth: total=56, met=29, closed=2, open=25,
// needs_review=25. A board that counts list lengths reports 20/20 and hides
// the backlog past the cap.
func goalBoundsStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	ev, err := st.AddEvidence(model.Evidence{URI: "in_1/proof.txt"})
	if err != nil {
		t.Fatal(err)
	}
	// cited is the support fact a later correction invalidates; stable is the
	// control receipt pointer that never changes.
	cited, err := st.AddFact(model.Fact{Kind: "vuln", Title: "被收据引用的支撑事实", EvidenceIDs: []string{ev.ID}})
	if err != nil {
		t.Fatal(err)
	}
	stable, err := st.AddFact(model.Fact{Kind: "vuln", Title: "收据未引用的稳定事实", EvidenceIDs: []string{ev.ID}})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 25; i++ {
		g, err := st.AddGoal(model.Goal{Statement: fmt.Sprintf("待复判目标 %02d", i)})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := st.PinGoal(g.ID, ev.ID, "支撑事实已证明目标", []string{cited.ID}); err != nil {
			t.Fatalf("pin stale goal %d: %v", i, err)
		}
	}
	// Correcting the cited claim makes all 25 receipts stale; the stamp itself
	// is preserved, so the count must come from the computed stale flag.
	if _, err := st.UpdateFact(cited.ID, func(f *model.Fact) { f.Summary = "更正后的支撑事实" }); err != nil {
		t.Fatalf("change cited claim: %v", err)
	}
	for i := 0; i < 4; i++ {
		g, err := st.AddGoal(model.Goal{Statement: fmt.Sprintf("已达成目标 %02d", i)})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := st.PinGoal(g.ID, ev.ID, "稳定事实证明目标", []string{stable.ID}); err != nil {
			t.Fatalf("pin fresh goal %d: %v", i, err)
		}
	}
	for i := 0; i < 25; i++ {
		if _, err := st.AddGoal(model.Goal{Statement: fmt.Sprintf("开放目标 %02d", i)}); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 2; i++ {
		g, err := st.AddGoal(model.Goal{Statement: fmt.Sprintf("已关闭目标 %d", i)})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := st.CloseGoal(g.ID, "操作员关闭测试目标", "", ""); err != nil {
			t.Fatalf("close goal %d: %v", i, err)
		}
	}
	return st
}

// The goal lists are bounded top-N; the counts must stay ledger-wide. A
// regression here reported open=20/needs_review=20 for a 25/25 ledger and gave
// the commander no cutoff signal. needs_review_total is omitted when zero
// (same convention as closed) and always present when non-zero.
func TestGoalCountsAndNeedsReviewTotalAreLedgerWide(t *testing.T) {
	st := goalBoundsStore(t)
	v := BuildFromDB(st.Snapshot(), 20)
	if v.Goals.Total != 56 || v.Goals.Met != 29 || v.Goals.Closed != 2 {
		t.Fatalf("goal counts = total:%d met:%d closed:%d, want 56/29/2", v.Goals.Total, v.Goals.Met, v.Goals.Closed)
	}
	if len(v.Goals.Open) != 20 || len(v.Goals.NeedsReview) != 20 {
		t.Fatalf("bounded goal lists = open:%d needs_review:%d, want 20/20", len(v.Goals.Open), len(v.Goals.NeedsReview))
	}
	if v.Goals.NeedsReviewTotal != 25 {
		t.Fatalf("needs_review_total = %d, want 25 (a capped list must not set the count)", v.Goals.NeedsReviewTotal)
	}
	// The derived open count is total - met - closed: 56 - 29 - 2 = 25.
	if open := v.Goals.Total - v.Goals.Met - v.Goals.Closed; open != 25 {
		t.Fatalf("derived open count = %d, want 25", open)
	}

	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"needs_review_total":25`) {
		t.Fatalf("board JSON lost the real needs_review_total: %s", raw)
	}

	// Zero is omitted, matching closed: a ledger with no stale receipt must not
	// grow a zero-valued counter that reads like a reported count.
	quiet := BuildFromDB(store.DB{Goals: []model.Goal{{ID: "g_open", Statement: "未达成"}}}, 20)
	quietJSON, err := json.Marshal(quiet)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(quietJSON), "needs_review_total") {
		t.Fatalf("zero needs_review_total was not omitted: %s", quietJSON)
	}
}

// The commander's digest lists both goal lists as bounded. goals.open must
// keep its derived total (total - met - closed), and goals.needs_review must
// carry the real stale-receipt total rather than the capped list length, so a
// prompt reader sees the 25-goal backlog rather than the 20 shown rows.
func TestPromptDigestBoundsBothGoalLists(t *testing.T) {
	st := goalBoundsStore(t)
	p := ForPrompt(Build(st, 20))
	if p.PromptDigest == nil {
		t.Fatal("commander prompt copy has no bounded-list digest")
	}
	byList := map[string]PromptBound{}
	for _, b := range p.PromptDigest.Bounded {
		byList[b.List] = b
	}
	for _, c := range []struct {
		list         string
		shown, total int
		cut          bool
	}{
		{"goals.open", 20, 25, true},
		{"goals.needs_review", 20, 25, true},
	} {
		got, ok := byList[c.list]
		if !ok {
			t.Fatalf("digest missing %s: %+v", c.list, p.PromptDigest.Bounded)
		}
		if got.Shown != c.shown || got.Total != c.total || got.Cut != c.cut {
			t.Fatalf("%s digest = %+v, want shown=%d total=%d cut=%v", c.list, got, c.shown, c.total, c.cut)
		}
	}
}
