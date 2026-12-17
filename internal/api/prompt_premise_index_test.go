package api

// The mounted facts are the run's frozen basis, so the dispatch brief must at
// least name all of them. The summary rows are bounded by factsBudget on purpose,
// but the clipped tail used to print only "按 fact id 取" without the ids: in the
// 2026-12-12 Meridian run three archived briefs (r_iio2ylg/in_d3jaafc,
// r_3j6xkoq/in_c2tcvhf, r_6dwwvfh/in_xaxgseq) silently omitted a mounted premise
// this way, so the task book could not say which facts the run was based on.
// The clipped section now ends with a compact id/title index of the rest.

import (
	"strings"
	"testing"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

func TestBuildPromptTruncationStillNamesEveryMountedPremise(t *testing.T) {
	big := strings.Repeat("细节", 400) // over the per-fact summary budget
	var facts []model.Fact
	var ids []string
	for i := 0; i < 40; i++ {
		id := "f_" + string(rune('a'+i%26)) + string(rune('a'+i/26))
		ids = append(ids, id)
		facts = append(facts, model.Fact{ID: id, Kind: "host", Title: "事实 " + id, Summary: big})
	}
	db := store.DB{
		Intents: []model.Intent{{ID: "in_x", Title: "大清单", FromFactIDs: ids}},
		Facts:   facts,
	}
	p := BuildPrompt(db, db.Intents[0], "", "", "", 0, false)
	if !strings.Contains(p, "（已截断，其余事实未列出；需要时按 fact id 取）") {
		t.Fatalf("expected truncation marker, got:\n%s", p)
	}
	for _, id := range ids {
		if !strings.Contains(p, id) {
			t.Fatalf("mounted premise %s missing from the brief after truncation:\n%s", id, p)
		}
	}
	// The index is the fallback name list, not a second summary layer: the bound
	// stays the facts budget plus the fixed sections plus the index budget, plus
	// a little slack for the per-row summary-truncation marker lines. The fixed
	// section now carries explicit $SAKER_BATTLE read paths and the input
	// manifest *_query base rule, so keep 800 runes of slack for those.
	if n := len([]rune(p)); n > factsBudget+6000+premiseIndexBudget+800 {
		t.Fatalf("prompt not bounded: %d runes", n)
	}
}

// An unresolved mounted fact is named as missing inside the summary rows; once
// those rows are clipped, the index keeps its id so the gap stays visible.
func TestBuildPromptPremiseIndexKeepsUnresolvedPremisesVisible(t *testing.T) {
	big := strings.Repeat("细节", 400)
	var facts []model.Fact
	var ids []string
	for i := 0; i < 20; i++ {
		id := "f_" + string(rune('a'+i%26)) + string(rune('a'+i/26))
		ids = append(ids, id)
		facts = append(facts, model.Fact{ID: id, Kind: "host", Title: "事实 " + id, Summary: big})
	}
	missing := "f_zz"
	ids = append(ids, missing)
	db := store.DB{
		Intents: []model.Intent{{ID: "in_x", Title: "大清单", FromFactIDs: ids}},
		Facts:   facts,
	}
	p := BuildPrompt(db, db.Intents[0], "", "", "", 0, false)
	if !strings.Contains(p, "（已截断，其余事实未列出；需要时按 fact id 取）") {
		t.Fatalf("expected truncation marker, got:\n%s", p)
	}
	if !strings.Contains(p, missing) {
		t.Fatalf("unresolved mounted premise %s missing from the brief:\n%s", missing, p)
	}
}
