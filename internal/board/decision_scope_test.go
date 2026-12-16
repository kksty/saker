package board

// The decision view is the graph's memory of where a claim applies. Before the
// scope field, a route-level observation reached the commander as a bare
// summary under a host entity, and a mounted premise read like a host-wide
// assumption (f_hmt5k3s). The board item must carry the recorded scope, and a
// clue row must keep its title and result polarity while its body stays out of
// the decision context.

import (
	"path/filepath"
	"testing"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

func TestDecisionFactCarriesScopeAndCluePolarity(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateIntent(model.Intent{Title: "scope fixture"}); err != nil {
		t.Fatal(err)
	}
	scope := &model.FactScope{Kind: model.ScopeEndpoint, Value: "/web/pw/base/getCroProvMedTreatment"}
	if _, err := st.AddFact(model.Fact{
		IntentID: "in_1", Kind: "note", Title: "接口无 token",
		Summary:   "无凭据返回 163396",
		AppliesTo: scope,
		Tags:      []string{"result:denied", "technique:auth-bypass"},
	}); err != nil {
		t.Fatal(err)
	}

	prompt := ForPrompt(Build(st, 20))
	var got Item
	found := false
	for _, item := range append(append([]Item{}, prompt.RecentFindings...), prompt.RecentNotes...) {
		if item.ID != "" && item.Kind == "note" && item.Title == "接口无 token" {
			got, found = item, true
			break
		}
	}
	if !found {
		t.Fatalf("clue row missing from the decision view: %+v", append(append([]Item{}, prompt.RecentFindings...), prompt.RecentNotes...))
	}
	if got.AppliesTo == nil || got.AppliesTo.Kind != model.ScopeEndpoint || got.AppliesTo.Value != scope.Value {
		t.Fatalf("clue row scope = %+v, want %+v", got.AppliesTo, scope)
	}
	if len(got.Tags) != 1 || got.Tags[0] != "result:denied" {
		t.Fatalf("clue tags = %v, want only result:denied", got.Tags)
	}
	if got.Summary != "线索：正文不进入决策上下文" {
		t.Fatalf("clue body leaked: %q", got.Summary)
	}
}
