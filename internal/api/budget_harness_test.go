package api

import (
	"testing"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

func TestContinuationBudgetUsesHarnessPostCompactionSize(t *testing.T) {
	st, err := store.Open(t.TempDir() + "/ledger.sqlite")
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{Store: st}
	in, err := st.CreateIntent(model.Intent{Title: "session"})
	if err != nil {
		t.Fatal(err)
	}
	compacted, err := st.AddRun(model.Run{
		IntentID: in.ID, Purpose: "",
		ContextTokens: 90000, FinalContextTokens: 12000, Compacted: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := s.continuationHistoryTokens(in.ID, compacted.ID); got != 12000 {
		t.Fatalf("continuation history = %d, want the harness post-compaction 12000", got)
	}

	legacy, err := st.AddRun(model.Run{IntentID: in.ID, ContextTokens: 7000})
	if err != nil {
		t.Fatal(err)
	}
	if got := s.continuationHistoryTokens(in.ID, legacy.ID); got != 7000 {
		t.Fatalf("legacy continuation history = %d, want the peak 7000", got)
	}
	empty, err := st.AddRun(model.Run{IntentID: in.ID})
	if err != nil {
		t.Fatal(err)
	}
	if got := s.continuationHistoryTokens(in.ID, empty.ID); got != 0 {
		t.Fatalf("unknown history = %d, want 0 (unknown)", got)
	}
}

func TestCommanderBudgetUsesHarnessPostCompactionSize(t *testing.T) {
	st, err := store.Open(t.TempDir() + "/ledger.sqlite")
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{Store: st}
	if _, err := st.AddRun(model.Run{
		Purpose: "commander", ContextTokens: 80000, FinalContextTokens: 9000, Compacted: true,
	}); err != nil {
		t.Fatal(err)
	}
	if got := s.commanderHistoryTokens(""); got != 9000 {
		t.Fatalf("commander history = %d, want the harness post-compaction 9000", got)
	}
}
