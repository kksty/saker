package main

import (
	"strings"
	"testing"

	"github.com/kksty/saker/internal/api"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/project"
)

func TestExecutorBriefCarriesConstraintsOnlyAndCommanderSeesAll(t *testing.T) {
	dir := t.TempDir()
	mgr, err := project.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	const scope = "范围为本地样例"
	const constraints = "内置约束：不改数据；测试产物清不掉就记录后继续"
	const goalStatement = "核对样例摘要"
	const task = scope + "\n" + goalStatement
	p, err := mgr.Create("acme", task)
	if err != nil {
		t.Fatal(err)
	}
	if err := mgr.SetDescription(p.ID, constraints); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Store.AddGoal(model.Goal{Statement: "独立记录"}); err != nil {
		t.Fatal(err)
	}

	srv := api.New(p.Store, nil, p.Dir, p.CaseDir)
	srv.Project = p
	srv.Scope = p.ScopeText()
	srv.Description = p.DescriptionText()

	if got := srv.Constraints(); !strings.Contains(got, constraints) {
		t.Fatalf("executor constraints = %q, want the constraint document", got)
	}
	in, err := p.Store.CreateIntent(model.Intent{Title: "读 /admin 的响应头", Eval: "拿到响应头"})
	if err != nil {
		t.Fatal(err)
	}
	brief := api.BuildPrompt(p.Store.Snapshot(), in, srv.Constraints(), "", "", 0, false)
	if got := strings.Count(brief, constraints); got != 1 {
		t.Fatalf("executor brief rendered the constraint document %d times, want 1:\n%s", got, brief)
	}
	for _, forbidden := range []string{scope, goalStatement} {
		if strings.Contains(brief, forbidden) {
			t.Fatalf("executor brief leaked %q:\n%s", forbidden, brief)
		}
	}
	if !strings.Contains(brief, in.Eval) || !strings.Contains(brief, in.Title) {
		t.Fatalf("executor brief lost the assignment or its acceptance criterion:\n%s", brief)
	}

	docs := srv.CommanderDocs()
	if strings.Contains(docs, "独立记录") {
		t.Fatal("reading project documents appended an independent goal to the submitted text")
	}
	for _, want := range []string{constraints, task} {
		if !strings.Contains(docs, want) {
			t.Fatalf("commander docs lost %q:\n%s", want, docs)
		}
	}
}
