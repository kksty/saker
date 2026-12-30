package decider

import (
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/board"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/retrieval"
	"github.com/kksty/saker/internal/store"
)

func TestCommanderRoundPromptCarriesSummaryTruncationFlag(t *testing.T) {
	long := strings.Repeat("细", board.PromptSummaryRunes+20)
	prompt := CommanderRoundPrompt(board.View{
		RecentFindings: []board.Item{{ID: "f_long", Kind: "vuln", Title: "长摘要", Summary: long}},
	}, "", "", ContextStatus{}, RoundContext{})
	if !strings.Contains(prompt, `"summary_truncated":true`) {
		t.Fatalf("prompt board dropped the truncation flag:\n%s", prompt)
	}
	if strings.Contains(prompt, long) {
		t.Fatal("prompt carried the unclipped summary")
	}
	short := CommanderRoundPrompt(board.View{
		RecentFindings: []board.Item{{ID: "f_short", Kind: "vuln", Title: "短摘要", Summary: "仅适用于第一版…"}},
	}, "", "", ContextStatus{}, RoundContext{})
	if strings.Contains(short, `"summary_truncated"`) {
		t.Fatalf("prompt marked a short authored summary as truncated:\n%s", short)
	}
}

func TestContextDeliverySectionCarriesGapsAndHidesStaleContent(t *testing.T) {
	st := newStore(t)
	t.Cleanup(func() { _ = st.Close() })
	observed := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	effective := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	fact, err := st.AddFact(model.Fact{
		Kind: "host", Title: "文档甲", Summary: "旧负责人甲",
		SourceRef: "audit:doc-1", ObservedAt: &observed, EffectiveAt: &effective,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpdateFact(fact.ID, func(f *model.Fact) { f.Summary = "负责人乙" }); err != nil {
		t.Fatal(err)
	}
	long, err := st.AddFact(model.Fact{Kind: "host", Title: "长文档", Summary: strings.Repeat("细", 241)})
	if err != nil {
		t.Fatal(err)
	}
	ctx, err := retrieval.WorkingContext(st, "commander")
	if err != nil {
		t.Fatal(err)
	}
	section := contextDeliverySection(ctx, store.Delivery{Attempts: 1})
	for _, want := range []string{
		`"content_state":"visible"`, `"title":"文档甲"`, `"summary":"负责人乙"`,
		`"claim_version":2`, `"source_ref":"audit:doc-1"`, `"effective_at":`, `"observed_at":`,
		`"summary_truncated":true`,
	} {
		if !strings.Contains(section, want) {
			t.Fatalf("delivery section missing %q:\n%s", want, section)
		}
	}
	if !strings.Contains(section, long.ID) {
		t.Fatalf("delivery section missing the long fact id %s", long.ID)
	}

	if _, err := st.UpdateFact(fact.ID, func(f *model.Fact) { f.Summary = "负责人丙" }); err != nil {
		t.Fatal(err)
	}
	stale, err := retrieval.WorkingContext(st, "commander")
	if err != nil {
		t.Fatal(err)
	}
	if stale.DeliveryID != ctx.DeliveryID {
		t.Fatalf("stale delivery got a new id: %s -> %s", ctx.DeliveryID, stale.DeliveryID)
	}
	staleSection := contextDeliverySection(stale, store.Delivery{Attempts: 1})
	if !strings.Contains(staleSection, `"content_state":"assertion_changed"`) {
		t.Fatalf("stale delivery section did not state assertion_changed:\n%s", staleSection)
	}
	for _, gone := range []string{"文档甲", "负责人乙", "audit:doc-1"} {
		if strings.Contains(staleSection, gone) {
			t.Fatalf("stale delivery section re-exposed %q:\n%s", gone, staleSection)
		}
	}
}

func TestRecentBoardOnlyOmitsIdenticalRowsOnUninterruptedResume(t *testing.T) {
	b := board.View{RecentFindings: []board.Item{{ID: "f1", Kind: "source", ClaimVersion: 1, Summary: "v1"}}, RecentNotes: []board.Item{{ID: "f2", Kind: "note", Title: "note"}}}
	_, old := recentForRound(b, nil, RoundContext{}, &Decision{})
	for _, rc := range []RoundContext{{}, {Resume: true, Rotated: true}, {Resume: true, Restarted: true}, {Resume: true, Compacted: true}, {Resume: true, Handoff: true}} {
		v, _ := recentForRound(b, old, rc, &Decision{})
		if len(v.RecentFindings) != 1 || len(v.RecentNotes) != 1 || v.UnchangedRecent != 0 {
			t.Fatalf("recovery lost recent items: %+v", rc)
		}
	}
	b.RecentFindings[0].ClaimVersion++
	d := &Decision{}
	v, next := recentForRound(b, old, RoundContext{Resume: true}, d)
	if len(v.RecentFindings) != 1 || len(v.RecentNotes) != 0 || v.UnchangedRecent != 1 || d.RecentRows != 2 || d.RecentRepeated != 1 || len(b.RecentNotes) != 1 {
		t.Fatalf("projection=%+v metrics=%+v", v, d)
	}
	v, _ = recentForRound(b, next, RoundContext{Resume: true}, &Decision{})
	if len(v.RecentFindings)+len(v.RecentNotes) != 0 || v.UnchangedRecent != 2 {
		t.Fatal("unchanged rows reappeared")
	}
}
