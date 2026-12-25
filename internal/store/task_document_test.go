package store

import (
	"path/filepath"
	"strings"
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
	first, err := st.SaveTaskDocument(0, "对 10.0.0.5 取得可执行命令的立足点", "operator")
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
	second, err := st.SaveTaskDocument(1, "在 10.0.0.5 上复现管理员命令执行并保留原始响应", "operator")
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
	if _, err := st.SaveTaskDocument(1, "stale", "operator"); err != ErrDocumentConflict {
		t.Fatalf("stale task edit = %v, want ErrDocumentConflict", err)
	}
}

func TestMigrateLegacyTaskDocumentMergesStartAndGoalOnce(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "ledger.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if _, err := st.SaveDocument(0, DocumentScope, "10.0.0.0/24，已有测试账号", "operator"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddGoal(model.Goal{Start: "从 VPN 入口进入", Statement: "取得管理员控制并留下原始证据"}); err != nil {
		t.Fatal(err)
	}
	if err := st.MigrateLegacyTaskDocument("", "operator"); err != nil {
		t.Fatal(err)
	}
	task, ok := st.Document(DocumentTask)
	if !ok {
		t.Fatal("no task document after migration")
	}
	for _, want := range []string{"10.0.0.0/24", "已有测试账号", "从 VPN 入口进入", "取得管理员控制并留下原始证据"} {
		if !strings.Contains(task.Text, want) {
			t.Fatalf("migrated task missing %q: %q", want, task.Text)
		}
	}
	if n := len(st.Goals()); n != 1 {
		t.Fatalf("migration created %d goals, want 1", n)
	}
	goal, _, ok := st.CurrentGoal()
	if !ok || goal.Statement != task.Text || goal.Start != "" {
		t.Fatalf("migrated goal is not the task document: %+v", goal)
	}
	if err := st.MigrateLegacyTaskDocument("", "operator"); err != nil {
		t.Fatal(err)
	}
	again, _ := st.Document(DocumentTask)
	if again.Revision != task.Revision {
		t.Fatalf("second migration changed revision: %d -> %d", task.Revision, again.Revision)
	}
}

func TestTaskDocumentSyncsTheLatestOpenGoalWhenLegacyOpenGoalsDisagree(t *testing.T) {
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
	if _, err := st.SaveTaskDocument(0, "在 10.0.0.5 上取得可执行命令的立足点", "operator"); err != nil {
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

func TestMigrationPrefersMetOverClosedWhenNoGoalIsOpen(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "ledger.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	_, err = st.AddGoal(model.Goal{Statement: "拿到管理员控制"})
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(2 * time.Millisecond)
	_, err = st.AddGoal(model.Goal{Statement: "放弃的旁支目标"})
	if err != nil {
		t.Fatal(err)
	}
	st.db.Goals[0].Met = true
	st.db.Goals[1].Closed = true
	st.db.Goals[1].ClosedReason = "范围收窄"
	if err := st.MigrateLegacyTaskDocument("", "operator"); err != nil {
		t.Fatal(err)
	}
	task, _ := st.Document(DocumentTask)
	if !strings.Contains(task.Text, "拿到管理员控制") || strings.Contains(task.Text, "放弃的旁支目标") {
		t.Fatalf("migration chose the closed side goal over the met outcome: %q", task.Text)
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
	if _, err := st.SaveTaskDocument(0, "当前主攻第二个入口", "operator"); err != nil {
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
