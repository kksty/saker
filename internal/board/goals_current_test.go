package board

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

func TestGoalsExposeLatestOpenAsCurrent(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	first, err := st.AddGoal(model.Goal{Statement: "旧目标一"})
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(2 * time.Millisecond)
	second, err := st.AddGoal(model.Goal{Statement: "旧目标二"})
	if err != nil {
		t.Fatal(err)
	}
	if v := Build(st, 20); v.Goals.CurrentGoalID != second.ID {
		t.Fatalf("current_goal_id = %q, want latest open %q (open=%+v)", v.Goals.CurrentGoalID, second.ID, v.Goals.Open)
	}
	if _, err := st.CloseGoal(second.ID, "排除", "", ""); err != nil {
		t.Fatal(err)
	}
	if v := Build(st, 20); v.Goals.CurrentGoalID != first.ID {
		t.Fatalf("current_goal_id after closing latest = %q, want %q", v.Goals.CurrentGoalID, first.ID)
	}
}

func TestGoalsCurrentGoalIDEmptyWithoutOpenGoal(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	g, err := st.AddGoal(model.Goal{Statement: "唯一目标"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CloseGoal(g.ID, "结束", "", ""); err != nil {
		t.Fatal(err)
	}
	if v := Build(st, 20); v.Goals.CurrentGoalID != "" {
		t.Fatalf("current_goal_id = %q without an open goal", v.Goals.CurrentGoalID)
	}
}
