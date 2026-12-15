package decider

import (
	"context"
	"testing"

	"github.com/kksty/saker/internal/board"
	"github.com/kksty/saker/internal/model"
)

// A withdrawn row remains in ListFacts for audit but is excluded from
// board.Facts.Total. The old NewFacts calculation subtracted only the active
// total, so every historical withdrawal looked like a new fact on every round
// (and kept the commander's "no action/wake" accounting from noticing a quiet
// round). The raw pre-round count is Total + Withdrawn.
func TestNewFactsCountsAddedRowsNotHistoricalWithdrawals(t *testing.T) {
	st := newStore(t)
	if _, err := st.AddFact(model.Fact{Kind: "note", Title: "保留的记录"}); err != nil {
		t.Fatal(err)
	}
	gone, err := st.AddFact(model.Fact{Kind: "note", Title: "历史撤回记录"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.WithdrawFact(gone.ID, "operator", "", "fixture 撤回"); err != nil {
		t.Fatal(err)
	}
	boardBefore := board.Build(st, 20)
	if boardBefore.Facts.Total != 1 || boardBefore.Facts.Withdrawn != 1 {
		t.Fatalf("fixture board = total %d withdrawn %d, want 1/1", boardBefore.Facts.Total, boardBefore.Facts.Withdrawn)
	}

	r := NewRunner(st, nil, "")
	r.ModelName = "fixture"
	calls := 0
	r.Commander = func(context.Context, string, bool) (RoundResult, error) {
		calls++
		if calls == 2 {
			// The round itself records a new fact; NewFacts counts rows added
			// during the round, not rows that were already in the board.
			if _, err := st.AddFact(model.Fact{Kind: "note", Title: "本轮新记录"}); err != nil {
				t.Errorf("add fact in round: %v", err)
			}
		}
		return RoundResult{}, nil
	}
	d := r.Run(context.Background(), "manual", true)
	if d == nil {
		t.Fatal("round was not attempted")
	}
	if d.NewFacts != 0 {
		t.Fatalf("new_facts = %d after a quiet round with one historical withdrawal, want 0", d.NewFacts)
	}

	d = r.Run(context.Background(), "manual", true)
	if d == nil {
		t.Fatal("second round was not attempted")
	}
	if d.NewFacts != 1 {
		t.Fatalf("new_facts = %d after one new row, want 1", d.NewFacts)
	}
}
