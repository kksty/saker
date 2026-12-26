package board

import (
	"path/filepath"
	"testing"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

func TestRedispatchCountsExtraAttempts(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	first, _ := st.CreateIntent(model.Intent{Title: "首轮"})
	retried, _ := st.CreateIntent(model.Intent{Title: "重发过两次"})
	if _, err := st.UpdateIntent(first.ID, func(i *model.Intent) { i.Attempts = 1 }); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpdateIntent(retried.ID, func(i *model.Intent) { i.Attempts = 3 }); err != nil {
		t.Fatal(err)
	}
	v := Build(st, 20)
	if v.Redispatch.Total != 2 || v.Redispatch.Directions != 1 {
		t.Fatalf("redispatch = %+v, want total=2 directions=1", v.Redispatch)
	}
}

func TestBoardReportsDispatchGenerationWhenCanceledAttemptsRollBack(t *testing.T) {
	db := store.DB{
		Intents: []model.Intent{{
			ID: "in_1", Title: "取消后重试", Status: model.StatusRunning, Attempts: 1,
		}},
		Runs: []model.Run{
			{ID: "r_1", IntentID: "in_1", Generation: 1, Status: model.RunCanceled},
			{ID: "r_2", IntentID: "in_1", Generation: 2, Status: model.RunRunning},
		},
	}
	v := BuildFromDB(db, 20)
	if v.Redispatch.Total != 1 || v.Redispatch.Directions != 1 {
		t.Fatalf("redispatch = %+v, want one extra dispatched generation", v.Redispatch)
	}
	if len(v.Running) != 1 || v.Running[0].Attempts != 2 {
		t.Fatalf("running attempts = %+v, want dispatch generation 2", v.Running)
	}
	g := BuildGraph(db, "")
	if len(g.Intents.Running) != 1 || g.Intents.Running[0].Attempts != 2 {
		t.Fatalf("graph attempts = %+v, want dispatch generation 2", g.Intents.Running)
	}
}
