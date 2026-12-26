package api

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

func TestHandoffRecordsTheReplacedRunsGeneration(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	in, err := st.CreateIntent(model.Intent{Title: "generation fixture"})
	if err != nil {
		t.Fatal(err)
	}
	_, src, err := st.StartIntentRun(in.ID, "local", "", model.Run{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpdateRun(src.ID, func(r *model.Run) { r.BriefPath = ".saker/briefs/" + r.ID + ".md" }); err != nil {
		t.Fatal(err)
	}
	held, err := st.BeginHandoff(in.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.SettleIntentForRun(in.ID, src.ID, model.RunCanceled, model.CancelCauseHandoff); err != nil {
		t.Fatal(err)
	}
	cur, _ := st.GetIntent(in.ID)
	s := &Server{Store: st}
	snapshot := s.buildHandoff(cur, "note")
	if snapshot.FromGeneration != src.Generation {
		t.Fatalf("snapshot source generation = %d, want the replaced run's generation %d", snapshot.FromGeneration, src.Generation)
	}
	saved, err := st.SaveHandoff(in.ID, 0, snapshot, held.HandoffOperation)
	if err != nil {
		t.Fatal(err)
	}
	_, next, err := st.StartIntentRun(in.ID, "local", held.HandoffOperation, model.Run{})
	if err != nil {
		t.Fatal(err)
	}
	h := *saved.Handoff
	if h.FromGeneration != src.Generation {
		t.Fatalf("saved handoff source generation = %d, want %d", h.FromGeneration, src.Generation)
	}
	if h.FromGeneration+1 != h.ToGeneration {
		t.Fatalf("handoff generations = %d -> %d, want a monotonic successor", h.FromGeneration, h.ToGeneration)
	}
	if h.ToGeneration != next.Generation {
		t.Fatalf("saved handoff target generation = %d, want the successor run's generation %d", h.ToGeneration, next.Generation)
	}
	if next.Generation != src.Generation+1 {
		t.Fatalf("successor generation = %d, want %d", next.Generation, src.Generation+1)
	}
	section := handoffHistorySection(st.Snapshot(), model.Intent{ID: in.ID, Attempts: next.Generation}, h)
	want := fmt.Sprintf("来源代次 %d → 接班代次 %d", src.Generation, next.Generation)
	if !strings.Contains(section, want) {
		t.Fatalf("handoff history does not name the real generations (%q):\n%s", want, section)
	}
	if strings.Contains(section, "来源代次 0 ") {
		t.Fatalf("handoff history invented a generation zero source:\n%s", section)
	}
}
