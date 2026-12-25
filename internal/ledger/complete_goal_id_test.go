package ledger

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

func TestCompleteGoalRejectsEmptyIDWithoutStampingAnotherGoal(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	ev, err := st.AddEvidence(model.Evidence{URI: "in_goal/proof.txt"})
	if err != nil {
		t.Fatal(err)
	}
	fact, err := st.AddFact(model.Fact{Kind: "artifact", Title: "有证据", EvidenceIDs: []string{ev.ID}})
	if err != nil {
		t.Fatal(err)
	}
	goal, err := st.AddGoal(model.Goal{Statement: "唯一开放目标"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := CompleteGoal(st, "", []string{fact.ID}, "空白目标 id"); err == nil || !strings.Contains(err.Error(), "必须指定目标 id") {
		t.Fatalf("empty goal id err = %v", err)
	}
	if got := st.Goals()[0]; got.ID != goal.ID || got.Met || got.EvidenceID != "" {
		t.Fatalf("empty goal id stamped the goal: %+v", got)
	}
}
