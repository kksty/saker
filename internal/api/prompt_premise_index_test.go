package api

import (
	"strings"
	"testing"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

func TestBuildPromptTruncationStillNamesEveryMountedPremise(t *testing.T) {
	big := strings.Repeat("细节", 400)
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
	if n := len([]rune(p)); n > factsBudget+6000+premiseIndexBudget+800 {
		t.Fatalf("prompt not bounded: %d runes", n)
	}
}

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
