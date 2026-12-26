package project

import (
	"testing"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

func TestBriefRevisionMovesOnlyOnRealEditsAndPersists(t *testing.T) {
	root := t.TempDir()
	m, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	p, err := m.Create("stamp", "初始边界")
	if err != nil {
		t.Fatal(err)
	}
	created := p.BriefRevision()
	if created.IsZero() || !created.Equal(p.Created) {
		t.Fatalf("fresh project revises at %v, created %v (want the creation time)", created, p.Created)
	}
	if err := m.SetScope(p.ID, "初始边界"); err != nil {
		t.Fatal(err)
	}
	if got := p.BriefRevision(); !got.Equal(created) {
		t.Fatalf("identical scope moved the stamp: %v -> %v", created, got)
	}
	if err := m.SetScope(p.ID, "放宽：订阅可测"); err != nil {
		t.Fatal(err)
	}
	afterScope := p.BriefRevision()
	if !afterScope.After(created) {
		t.Fatalf("scope edit did not advance the stamp: %v", afterScope)
	}
	if err := m.SetDescription(p.ID, "补充说明"); err != nil {
		t.Fatal(err)
	}
	afterDesc := p.BriefRevision()
	if !afterDesc.After(afterScope) && !afterDesc.Equal(afterScope) {
		t.Fatalf("description edit went backwards: %v -> %v", afterScope, afterDesc)
	}
	reopened, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	got := reopened.Get(p.ID).BriefRevision()
	if !got.Equal(afterDesc) {
		t.Fatalf("reopened stamp = %v, want %v", got, afterDesc)
	}
}

func TestBriefUsesLedgerDocumentsAfterReopen(t *testing.T) {
	root := t.TempDir()
	mgr, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	p, err := mgr.Create("Document project", "Original scope")
	if err != nil {
		t.Fatal(err)
	}
	if err := mgr.SetDescription(p.ID, "Original constraints"); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Store.SaveDocument(0, store.DocumentTask, "Revised scope", "operator"); err != nil {
		t.Fatal(err)
	}
	doc, err := p.Store.SaveDocument(0, store.DocumentConstraints, "Revised constraints", "operator")
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	project := reopened.Get(p.ID)
	if project == nil {
		t.Fatal("project did not reopen")
	}
	defer project.Store.Close()
	if project.ScopeText() != "Revised scope" || project.DescriptionText() != "Revised constraints" {
		t.Fatalf("wrong brief after reopen: %q / %q", project.ScopeText(), project.DescriptionText())
	}
	if !project.BriefRevisedAt().Equal(doc.UpdatedAt) {
		t.Fatalf("brief revision = %s, want %s", project.BriefRevisedAt(), doc.UpdatedAt)
	}
}

func TestReopeningNeverSynthesizesTaskOrChangesGoalFromManifest(t *testing.T) {
	root := t.TempDir()
	mgr, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	p, err := mgr.Create("reopen", "项目说明")
	if err != nil {
		t.Fatal(err)
	}
	goal, err := p.Store.AddGoal(model.Goal{Statement: "已有记录"})
	if err != nil {
		t.Fatal(err)
	}
	rev := p.Store.GoalRevision(goal.ID)
	if err := p.Store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	st := reopened.Get(p.ID).Store
	defer st.Close()
	if _, ok := st.Document(store.DocumentTask); ok {
		t.Fatal("opening the project wrote a task")
	}
	if got, version, ok := st.CurrentGoal(); !ok || got.Statement != goal.Statement || version != rev {
		t.Fatalf("open rewrote goal: %+v v%d", got, version)
	}
}
