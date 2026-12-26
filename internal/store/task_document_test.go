package store

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/kksty/saker/internal/model"
)

func TestSaveTaskDocumentKeepsTheOpenGoalOnTheSameText(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "ledger.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	first, err := st.SaveDocument(0, DocumentTask, "对 10.0.0.5 取得可执行命令的立足点", "operator")
	if err != nil {
		t.Fatal(err)
	}
	if first.Kind != DocumentTask || first.Revision != 1 {
		t.Fatalf("task document = %+v", first)
	}
	goal, _, ok := st.CurrentGoal()
	if !ok || goal.Statement != first.Text || goal.Start != "" {
		t.Fatalf("open goal was not created from the task document: %+v ok=%v", goal, ok)
	}
	second, err := st.SaveDocument(1, DocumentTask, "在 10.0.0.5 上复现管理员命令执行并保留原始响应", "operator")
	if err != nil {
		t.Fatal(err)
	}
	goal, _, ok = st.CurrentGoal()
	if !ok || goal.Statement != second.Text {
		t.Fatalf("open goal did not follow the task edit: %+v", goal)
	}
	if n := len(st.Goals()); n != 1 {
		t.Fatalf("task edit created a second goal: %d", n)
	}
	if _, err := st.SaveDocument(1, DocumentTask, "stale", "operator"); err != ErrDocumentConflict {
		t.Fatalf("stale task edit = %v, want ErrDocumentConflict", err)
	}
}

func TestTaskDocumentSyncsTheLatestOpenGoalWhenOpenGoalsDisagree(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "ledger.db"))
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
	if current, _, ok := st.CurrentGoal(); !ok || current.ID != second.ID {
		t.Fatalf("fixture current goal = %+v, want latest open %s", current, second.ID)
	}
	if _, err := st.SaveDocument(0, DocumentTask, "在 10.0.0.5 上取得可执行命令的立足点", "operator"); err != nil {
		t.Fatal(err)
	}
	firstAfter := detachGoal(st.Goals()[0])
	secondAfter := detachGoal(st.Goals()[1])
	if secondAfter.Statement != "在 10.0.0.5 上取得可执行命令的立足点" {
		t.Fatalf("current goal did not follow task document: %+v", secondAfter)
	}
	if firstAfter.Statement != first.Statement {
		t.Fatalf("an older non-current goal was overwritten: %+v", firstAfter)
	}
}

func TestClosingTheCurrentGoalMovesTaskDocumentToTheNextOpenGoal(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "ledger.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	first, err := st.AddGoal(model.Goal{Statement: "先验证第一个入口"})
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(2 * time.Millisecond)
	second, err := st.AddGoal(model.Goal{Statement: "再验证第二个入口"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.SaveDocument(0, DocumentTask, "当前主攻第二个入口", "operator"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CloseGoal(second.ID, "第二个入口已排除", "", ""); err != nil {
		t.Fatal(err)
	}
	if current, _, ok := st.CurrentGoal(); !ok || current.ID != first.ID {
		t.Fatalf("current goal after closing the newest = %+v, want %s", current, first.ID)
	}
	if task, _ := st.Document(DocumentTask); task.Text != "先验证第一个入口" {
		t.Fatalf("task document did not follow the next current goal: %q", task.Text)
	}
}
