package decider

import (
	"testing"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

func completeGoal(t *testing.T, st *store.Store, goalID, evidenceID string) model.Fact {
	t.Helper()
	f, err := st.AddFact(model.Fact{Kind: "vuln", Title: "fixture support", EvidenceIDs: []string{evidenceID}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.PinGoal(goalID, evidenceID, "fixture complete", []string{f.ID}); err != nil {
		t.Fatal(err)
	}
	return f
}
