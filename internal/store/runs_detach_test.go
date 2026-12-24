package store

import (
	"path/filepath"
	"testing"

	"github.com/kksty/saker/internal/model"
)

func TestRunsReturnsDetachedRows(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "ledger.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	if _, err := st.AddRun(model.Run{Purpose: "commander", Status: model.RunRunning}); err != nil {
		t.Fatal(err)
	}
	first, _, err := st.CreateInstruction(model.Instruction{
		Text: "第一条持久指令", CreatedBy: "test-operator", IdempotencyKey: "detach-1",
	})
	if err != nil {
		t.Fatal(err)
	}
	runs := st.Runs()
	if len(runs) != 1 {
		t.Fatalf("runs = %d, want 1", len(runs))
	}
	if _, ok := runs[0].InstructionNotices[first.ID]; !ok {
		t.Fatalf("snapshot misses the notice it was taken after: %v", runs[0].InstructionNotices)
	}
	second, _, err := st.CreateInstruction(model.Instruction{
		Text: "第二条持久指令", CreatedBy: "test-operator", IdempotencyKey: "detach-2",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, leaked := runs[0].InstructionNotices[second.ID]; leaked {
		t.Fatal("Runs() shares the live row's InstructionNotices map: a reader that marshals it races the writer (fatal concurrent map read/write)")
	}
}
