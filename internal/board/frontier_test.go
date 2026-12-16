package board

import (
	"path/filepath"
	"testing"

	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

// The frontier carries the DAG hygiene signals the commander needs: zero-premise
// directions, premises whose assertion changed since creation, and how much open
// work hangs below a direction. None of these change readiness; they are
// judgement inputs.
func TestFrontierMarksPremiseStateWithoutChangingReadiness(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	producer, _ := st.CreateIntent(model.Intent{Title: "producer"})
	premise, err := st.AddFact(model.Fact{IntentID: producer.ID, Kind: "vuln", Title: "premise", Summary: "v1"})
	if err != nil {
		t.Fatal(err)
	}
	consumer, err := st.CreateIntent(model.Intent{Title: "consumer", FromFactIDs: []string{premise.ID}})
	if err != nil {
		t.Fatal(err)
	}
	bootstrap, err := st.CreateIntent(model.Intent{Title: "bootstrap"})
	if err != nil {
		t.Fatal(err)
	}
	byID := func() map[string]FrontierItem {
		out := map[string]FrontierItem{}
		for _, fi := range Build(st, 20).Frontier {
			out[fi.ID] = fi
		}
		return out
	}
	frontier := byID()
	item := frontier[consumer.ID]
	if item.Prerequisites != 1 || item.NoPremise || len(item.PremiseChanged) != 0 || !item.Ready {
		t.Fatalf("consumer frontier = %+v", item)
	}
	if boot := frontier[bootstrap.ID]; !boot.NoPremise || boot.Prerequisites != 0 {
		t.Fatalf("bootstrap frontier = %+v", boot)
	}

	// A claim revision makes the premise "changed"; it does not block dispatch
	// by itself (the record still exists and is not rejected).
	if _, err := st.UpdateFact(premise.ID, func(f *model.Fact) { f.Summary = "v2" }); err != nil {
		t.Fatal(err)
	}
	item = byID()[consumer.ID]
	if len(item.PremiseChanged) != 1 || item.PremiseChanged[0] != premise.ID || !item.Ready {
		t.Fatalf("changed premise marker = %+v", item)
	}

}

// The commander and an executor both create pending directions. The source
// participant must travel with the row; otherwise the commander cannot follow
// its own instruction to identify an executor-registered pending direction
// without opening each intent separately. This is attribution, not permission.
func TestOpenAndFrontierCarryRegisteringParticipant(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	creator := collab.ParticipantID("in_peer")
	in, err := st.CreateIntent(model.Intent{Title: "peer direction", CreatedBy: creator})
	if err != nil {
		t.Fatal(err)
	}
	v := Build(st, 20)
	if len(v.Open) != 1 || v.Open[0].CreatedBy != creator {
		t.Fatalf("open row creator = %+v, want %q", v.Open, creator)
	}
	if len(v.Frontier) != 1 || v.Frontier[0].CreatedBy != creator {
		t.Fatalf("frontier creator = %+v, want %q", v.Frontier, creator)
	}
	if v.Open[0].ID != in.ID || v.Frontier[0].ID != in.ID {
		t.Fatalf("source direction lost: open=%+v frontier=%+v", v.Open, v.Frontier)
	}
}
