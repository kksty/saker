package board

import (
	"path/filepath"
	"testing"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

func TestBoardAndGraphCarryIntentParentRelation(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	parent, err := st.CreateIntent(model.Intent{Title: "阶段性目标"})
	if err != nil {
		t.Fatal(err)
	}
	child, err := st.CreateIntent(model.Intent{Title: "下级意图", ParentIntentID: parent.ID})
	if err != nil {
		t.Fatal(err)
	}
	view := Build(st, 20)
	var frontier *FrontierItem
	for i := range view.Frontier {
		if view.Frontier[i].ID == child.ID {
			frontier = &view.Frontier[i]
		}
	}
	if frontier == nil || frontier.ParentIntentID != parent.ID {
		t.Fatalf("frontier parent = %+v", frontier)
	}
	var open *Item
	for i := range view.Open {
		if view.Open[i].ID == child.ID {
			open = &view.Open[i]
		}
	}
	if open == nil || open.ParentIntentID != parent.ID {
		t.Fatalf("open parent = %+v", open)
	}
	graph := BuildGraph(st.Snapshot(), "")
	var graphChild *GraphIntent
	for i := range graph.Intents.Open {
		if graph.Intents.Open[i].ID == child.ID {
			graphChild = &graph.Intents.Open[i]
		}
	}
	if graphChild == nil || graphChild.ParentIntentID != parent.ID {
		t.Fatalf("graph parent = %+v", graphChild)
	}
}
