package report

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/evidence"
	"github.com/kksty/saker/internal/executor"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

func sourceMaterialFixture(t *testing.T) (st *store.Store, caseRoot string, fact model.Fact, ev model.Evidence) {
	t.Helper()
	root := t.TempDir()
	caseRoot = filepath.Join(root, "cases")
	if err := os.MkdirAll(filepath.Join(caseRoot, "in_1"), 0o755); err != nil {
		t.Fatal(err)
	}
	body := []byte("package main\nfunc main() {}\n")
	if err := os.WriteFile(filepath.Join(caseRoot, "in_1", "main.go"), body, 0o644); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(filepath.Join(root, "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	ev, err = st.AddEvidence(model.Evidence{
		IntentID: "in_1", URI: "in_1/main.go", Name: "main.go",
		Digest: digestOf(body), Size: int64(len(body)),
	})
	if err != nil {
		t.Fatal(err)
	}
	fact, err = st.AddFact(model.Fact{
		IntentID: "in_1", Kind: "source", Title: "入口函数为空",
		Summary: "main.go 的 main 函数体为空，未见调用", ClaimForm: model.ClaimFormObservation,
		EvidenceIDs: []string{ev.ID}, Origin: model.OriginDeclared,
	})
	if err != nil {
		t.Fatal(err)
	}
	return st, caseRoot, fact, ev
}

func TestZeroFindingReportFromVerifiableSourceMaterial(t *testing.T) {
	st, caseRoot, fact, ev := sourceMaterialFixture(t)
	now := time.Now().UTC()
	if _, err := st.AddGoal(model.Goal{
		ID: "g_1", Statement: "确认入口函数行为", CreatedAt: now,
		Coverage: &model.CoverageReceipt{
			At: now, TotalKnown: false, ObservedCells: 1,
			Note: "已观察 1 项，验收总量未知",
		},
	}); err != nil {
		t.Fatal(err)
	}
	var prompt string
	ex := &hookExec{run: func(_ context.Context, req executor.Request, _ func(executor.Event)) (executor.Result, error) {
		prompt = req.Prompt
		if err := os.WriteFile(filepath.Join(req.WorkDir, Findings), []byte("[]"), 0o644); err != nil {
			return executor.Result{}, err
		}
		body := "# 源码观察报告\n\n" +
			"## 范围与材料\n\n本次评估检查了 `in_1/main.go` 的入口函数，观察内容可复查（见证据副本）。\n\n" +
			"## 已观察结果\n\nmain 函数体为空；该观察只对应所给版本与条件。\n\n" +
			"## 局限与未覆盖\n\n未运行程序，无法判断运行时行为；验收总量未知，未覆盖项未逐一枚举。未发现不能推出不存在。\n\n" +
			"## 发现清单\n\n本次没有可收录的发现（findings.json 为空数组）。\n"
		return executor.Result{ExitCode: 0, StopReason: "completed"}, os.WriteFile(filepath.Join(req.WorkDir, IndexFile), []byte(body), 0o644)
	}}
	g := &Generator{Store: st, Exec: ex, CaseRoot: caseRoot, Scope: "范围：in_1/main.go；验收总量未知"}
	if err := g.Preflight(); err != nil {
		t.Fatalf("preflight with a verifiable source material must pass: %v", err)
	}
	meta, err := g.Generate(context.Background())
	if err != nil {
		t.Fatalf("Generate zero-finding report: %v", err)
	}
	if meta.Status != StatusReady || meta.Findings != 0 {
		t.Fatalf("report meta = %+v, want ready with zero findings", meta)
	}
	if meta.Counts == nil || meta.Counts.Findings != 0 || meta.Counts.Basis != 1 || meta.Counts.BasisEligible != 1 {
		t.Fatalf("meta counts = %+v, want one basis material and zero findings", meta.Counts)
	}
	for _, want := range []string{"可收录发现 0 条", "评估依据 1 条", "findings.json 写 []", "未发现不能推出不存在"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("prompt lost %q:\n%s", want, prompt)
		}
	}

	dir := g.Dir(meta.ID)
	findings, err := ReadFindings(dir)
	if err != nil {
		t.Fatalf("findings.json = [] must be legal: %v", err)
	}
	if findings == nil || len(findings) != 0 {
		t.Fatalf("findings = %#v, want an empty JSON array", findings)
	}
	snap := readSnapshotFile(t, dir)
	if snap.Counts == nil || snap.Counts.Findings != 0 || snap.Counts.Basis != 1 || snap.Counts.BasisEligible != 1 || snap.Counts.FindingCandidates != 0 {
		t.Fatalf("snapshot counts = %+v, want zero findings and one basis", snap.Counts)
	}
	if len(snap.Facts) != 0 {
		t.Fatalf("snapshot facts = %+v, want no finding candidates; basis must stay separate", snap.Facts)
	}
	if len(snap.BasisFacts) != 1 || snap.BasisFacts[0].ID != fact.ID || snap.BasisFacts[0].Role != "basis" {
		t.Fatalf("snapshot basis_facts = %+v, want %s with role basis", snap.BasisFacts, fact.ID)
	}
	basis := snap.BasisFacts[0]
	if len(basis.Evidence) != 1 || basis.EvidenceDigests[basis.Evidence[0]] != ev.Digest {
		t.Fatalf("basis evidence/digest not frozen: %+v", basis)
	}
	if len(snap.Goals) != 1 || snap.Goals[0].Coverage == nil || snap.Goals[0].Coverage.TotalKnown {
		t.Fatalf("snapshot goals = %+v, want the receipt with an unknown total", snap.Goals)
	}
	if !strings.Contains(snap.Scope, "验收总量未知") {
		t.Fatalf("snapshot scope = %q, want the frozen scope", snap.Scope)
	}
	body, err := os.ReadFile(filepath.Join(dir, IndexFile))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"总量未知", "未覆盖", "没有可收录的发现"} {
		if !strings.Contains(string(body), want) {
			t.Errorf("body lost %q:\n%s", want, body)
		}
	}
	if len(meta.Checks) != 11 {
		t.Fatalf("checks = %+v, want eleven report checks", meta.Checks)
	}
	for _, c := range meta.Checks {
		if !c.OK {
			t.Errorf("check %s failed: %s", c.Rule, c.Detail)
		}
	}

	if _, err := st.CreateIntent(model.Intent{Title: "后续整理笔记"}); err != nil {
		t.Fatal(err)
	}
	history, err := AssessHistory(HistoryOptions{
		CaseRoot: caseRoot, Dir: dir, Store: st, DB: ptrDB(st.Snapshot()), Scope: g.Scope,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !history.Current.Deliverable || !history.Current.Latest || !history.Current.Consistent {
		t.Fatalf("zero-finding report must stay current after an unrelated intent: %+v", history.Current)
	}
	if len(history.Changes.NewFindings) != 0 {
		t.Fatalf("unrelated intent reported as new finding: %+v", history.Changes.NewFindings)
	}
}

func TestZeroFindingReportRefusesWhenOnlyPlanExists(t *testing.T) {
	root := t.TempDir()
	st, err := store.Open(filepath.Join(root, "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateIntent(model.Intent{Title: "准备检查入口函数"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddGoal(model.Goal{Statement: "确认入口函数行为", CreatedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	executed := false
	g := &Generator{Store: st, CaseRoot: root, Exec: &hookExec{run: func(context.Context, executor.Request, func(executor.Event)) (executor.Result, error) {
		executed = true
		return executor.Result{ExitCode: 0}, nil
	}}}
	err = g.Preflight()
	if err == nil {
		t.Fatal("a plan without any registered material must not pass preflight")
	}
	for _, want := range []string{"计划", "没有已登记的事实", "不生成零发现"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("preflight error missing %q: %v", want, err)
		}
	}
	if _, err := g.Generate(context.Background()); err == nil {
		t.Fatal("Generate must refuse a plan-only project instead of writing zero findings")
	}
	if executed {
		t.Fatal("the model was asked to write a report for a plan-only project")
	}
	if got := List(root); len(got) != 0 {
		t.Fatalf("a refused report was advertised: %+v", got)
	}
}

func TestZeroFindingReportRefusesClueOnlyMaterial(t *testing.T) {
	root := t.TempDir()
	caseRoot := filepath.Join(root, "cases")
	if err := os.MkdirAll(filepath.Join(caseRoot, "in_1"), 0o755); err != nil {
		t.Fatal(err)
	}
	body := []byte("maybe observable later")
	if err := os.WriteFile(filepath.Join(caseRoot, "in_1", "note.txt"), body, 0o644); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(filepath.Join(root, "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	ev, err := st.AddEvidence(model.Evidence{IntentID: "in_1", URI: "in_1/note.txt", Name: "note.txt", Digest: digestOf(body)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddFact(model.Fact{
		IntentID: "in_1", Kind: "note", Title: "待核实线索", Summary: "可能有关，尚未核实",
		EvidenceIDs: []string{ev.ID}, Origin: model.OriginDeclared,
	}); err != nil {
		t.Fatal(err)
	}
	executed := false
	g := &Generator{Store: st, CaseRoot: caseRoot, Exec: &hookExec{run: func(context.Context, executor.Request, func(executor.Event)) (executor.Result, error) {
		executed = true
		return executor.Result{ExitCode: 0}, nil
	}}}
	err = g.Preflight()
	if err == nil {
		t.Fatal("a clue-only project must not pass preflight")
	}
	for _, want := range []string{"线索", "评估依据", "不能单独构成评估依据", "不生成零发现"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("preflight error missing %q: %v", want, err)
		}
	}
	if _, err := g.Generate(context.Background()); err == nil {
		t.Fatal("Generate must refuse clue-only material")
	}
	if executed {
		t.Fatal("the model was asked to write a zero-finding report from clues only")
	}
	if got := List(caseRoot); len(got) != 0 {
		t.Fatalf("a refused report was advertised: %+v", got)
	}
}

func TestZeroFindingReportRefusesMissingOrAlteredOriginal(t *testing.T) {
	t.Run("missing original is not a zero-finding result", func(t *testing.T) {
		st, caseRoot, fact, ev := sourceMaterialFixture(t)
		if err := os.Remove(filepath.Join(caseRoot, "in_1", "main.go")); err != nil {
			t.Fatal(err)
		}
		executed := false
		g := &Generator{Store: st, CaseRoot: caseRoot, Exec: &hookExec{run: func(context.Context, executor.Request, func(executor.Event)) (executor.Result, error) {
			executed = true
			return executor.Result{ExitCode: 0}, nil
		}}}
		err := g.Preflight()
		if err == nil {
			t.Fatal("a missing required original must not pass preflight")
		}
		for _, want := range []string{"原件不在", ev.URI, fact.ID} {
			if !strings.Contains(err.Error(), want) {
				t.Fatalf("preflight error missing %q: %v", want, err)
			}
		}
		if _, err := g.Generate(context.Background()); err == nil {
			t.Fatal("Generate must refuse a missing original instead of producing zero findings")
		}
		if executed {
			t.Fatal("the model was asked to write a report from a missing original")
		}
		if got := List(caseRoot); len(got) != 0 {
			t.Fatalf("a refused report was advertised: %+v", got)
		}
	})

	t.Run("altered original is not a zero-finding result", func(t *testing.T) {
		st, caseRoot, _, _ := sourceMaterialFixture(t)
		if err := os.WriteFile(filepath.Join(caseRoot, "in_1", "main.go"), []byte("package main\n// changed\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		executed := false
		g := &Generator{Store: st, CaseRoot: caseRoot, Exec: &hookExec{run: func(context.Context, executor.Request, func(executor.Event)) (executor.Result, error) {
			executed = true
			return executor.Result{ExitCode: 0}, nil
		}}}
		err := g.Preflight()
		if !errors.Is(err, evidence.ErrDigestMismatch) {
			t.Fatalf("altered original preflight = %v, want ErrDigestMismatch", err)
		}
		if _, err := g.Generate(context.Background()); !errors.Is(err, evidence.ErrDigestMismatch) {
			t.Fatalf("altered original Generate = %v, want ErrDigestMismatch", err)
		}
		if executed {
			t.Fatal("the model was asked to write a report from tampered bytes")
		}
		if got := List(caseRoot); len(got) != 0 {
			t.Fatalf("a refused report was advertised: %+v", got)
		}
	})
}

func ptrDB(db store.DB) *store.DB { return &db }

func TestZeroFindingReportKeepsUnverifiedFindingCandidateAsClue(t *testing.T) {
	st, caseRoot, source, _ := sourceMaterialFixture(t)
	clue, err := st.AddFact(model.Fact{
		IntentID: "in_1", Kind: "vuln", Title: "仅在线上可见的待核实线索",
		Summary: "只有地址，没有可核对原件", Origin: model.OriginDeclared,
		Refs: []model.Ref{{Scheme: model.RefURL, Locator: "https://example.test/admin"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	var prompt string
	ex := &hookExec{run: func(_ context.Context, req executor.Request, _ func(executor.Event)) (executor.Result, error) {
		prompt = req.Prompt
		if err := os.WriteFile(filepath.Join(req.WorkDir, Findings), []byte("[]"), 0o644); err != nil {
			return executor.Result{}, err
		}
		body := "# 报告\n\n## 范围与材料\n\n## 已观察结果\n\n## 证据与可复查性\n\n## 局限与未覆盖\n\n有一条 vuln 线索没有可核对原件，不能写成发现。验收总量未知。\n\n## 发现清单\n\n本次没有可收录的发现。\n"
		return executor.Result{ExitCode: 0, StopReason: "completed"}, os.WriteFile(filepath.Join(req.WorkDir, IndexFile), []byte(body), 0o644)
	}}
	g := &Generator{Store: st, Exec: ex, CaseRoot: caseRoot}
	if err := g.Preflight(); err != nil {
		t.Fatalf("a clue alongside a verifiable basis must not block the zero-finding report: %v", err)
	}
	meta, err := g.Generate(context.Background())
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if meta.Status != StatusReady || meta.Findings != 0 {
		t.Fatalf("meta = %+v, want ready zero-finding report", meta)
	}
	if meta.Counts == nil || meta.Counts.Findings != 0 || meta.Counts.Basis != 1 || meta.Counts.Clues != 1 ||
		meta.Counts.FindingCandidates != 1 || meta.Counts.BasisEligible != 1 {
		t.Fatalf("counts = %+v", meta.Counts)
	}
	snap := readSnapshotFile(t, g.Dir(meta.ID))
	if len(snap.Facts) != 1 || snap.Facts[0].ID != clue.ID || snap.Facts[0].Role != "clue" {
		t.Fatalf("snapshot facts = %+v, want the unverified candidate frozen as clue", snap.Facts)
	}
	if strings.TrimSpace(snap.Facts[0].Reason) == "" {
		t.Fatalf("clue row lost its gap reason: %+v", snap.Facts[0])
	}
	if len(snap.BasisFacts) != 1 || snap.BasisFacts[0].ID != source.ID {
		t.Fatalf("snapshot basis_facts = %+v", snap.BasisFacts)
	}
	if len(snap.Gaps) != 1 || snap.Gaps[0].Fact != clue.ID || snap.Gaps[0].Role != "clue" {
		t.Fatalf("snapshot gaps = %+v, want the clue gap", snap.Gaps)
	}
	if !strings.Contains(prompt, "线索/缺口 1 条") || !strings.Contains(prompt, "线索与缺口只用于") {
		t.Fatalf("prompt lost the clue boundary:\n%s", prompt)
	}
	for _, c := range meta.Checks {
		if !c.OK {
			t.Errorf("check %s failed: %s", c.Rule, c.Detail)
		}
	}
}

func TestValidateZeroFindingReportChecksMaterialCountsAndBasisCopies(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, EvidenceDir), 0o755); err != nil {
		t.Fatal(err)
	}
	body := []byte("package main\nfunc main() {}\n")
	if err := os.WriteFile(filepath.Join(dir, EvidenceDir, "e_src-main.go"), body, 0o644); err != nil {
		t.Fatal(err)
	}
	ev := model.Evidence{ID: "e_src", URI: "in_1/main.go", Name: "main.go", Digest: digestOf(body)}
	src := model.Fact{ID: "f_src", Kind: "source", Title: "入口函数为空", ClaimVersion: 1, EvidenceIDs: []string{"e_src"}}
	db := store.DB{Facts: []model.Fact{src}, Evidence: []model.Evidence{ev}}
	copied := map[string][]string{"f_src": {EvidenceDir + "/e_src-main.go"}}
	if err := writeSnapshot(dir, db, copied, ""); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, IndexFile), []byte("# 报告\n\n## 范围与材料\n\n已观察入口函数为空，验收总量未知。\n\n## 发现清单\n\n本次没有可收录的发现。\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	writeFindings(t, dir, "[]")
	checkAllOK := func(t *testing.T, checks []Check) {
		t.Helper()
		if len(checks) != 11 {
			t.Fatalf("checks = %+v, want eleven", checks)
		}
		for _, c := range checks {
			if !c.OK {
				t.Fatalf("check %s failed: %s", c.Rule, c.Detail)
			}
		}
	}
	checkAllOK(t, Validate(dir, db))

	mutate := func(t *testing.T, fn func(*snapshot)) {
		t.Helper()
		s := readSnapshotFile(t, dir)
		fn(&s)
		if err := os.WriteFile(filepath.Join(dir, Snapshot), mustJSON(t, s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mutate(t, func(s *snapshot) { s.Counts.Findings = 1 })
	if c := validate(t, dir, fixtureDB{db: db})["material_counts"]; c.OK || !strings.Contains(c.Detail, "findings") {
		t.Fatalf("a rewritten finding count must fail material_counts, got %+v", c)
	}
	mutate(t, func(s *snapshot) { s.Counts.Findings = 0 })
	checkAllOK(t, Validate(dir, db))

	copyPath := filepath.Join(dir, EvidenceDir, "e_src-main.go")
	if err := os.WriteFile(copyPath, []byte("changed bytes"), 0o644); err != nil {
		t.Fatal(err)
	}
	if c := validate(t, dir, fixtureDB{db: db})["scope_materials"]; c.OK || !strings.Contains(c.Detail, "证据副本") {
		t.Fatalf("an altered basis copy must fail scope_materials, got %+v", c)
	}
	if err := os.WriteFile(copyPath, body, 0o644); err != nil {
		t.Fatal(err)
	}

	writeFindings(t, dir, `[{"fact":"f_src","fact_claim_version":1,"title":"入口函数为空","description":"d","reproduction":"r"}]`)
	if c := validate(t, dir, fixtureDB{db: db})["fact_exists"]; c.OK ||
		(!strings.Contains(c.Detail, "评估依据") && !strings.Contains(c.Detail, "不可收录为发现")) {
		t.Fatalf("a basis fact cited as a finding must fail fact_exists, got %+v", c)
	}
	writeFindings(t, dir, "[]")
	mutate(t, func(s *snapshot) { s.BasisFacts = nil })
	checks := validate(t, dir, fixtureDB{db: db})
	if c := checks["scope_materials"]; c.OK || !strings.Contains(c.Detail, "缺少范围材料") {
		t.Fatalf("a dropped basis row must fail scope_materials, got %+v", c)
	}
	if c := checks["material_counts"]; c.OK || !strings.Contains(c.Detail, "basis") {
		t.Fatalf("a dropped basis row must fail material_counts, got %+v", c)
	}
}
