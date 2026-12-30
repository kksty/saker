package report

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/board"
	"github.com/kksty/saker/internal/evidence"
	"github.com/kksty/saker/internal/executor"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

type hookExec struct {
	run func(ctx context.Context, req executor.Request, emit func(executor.Event)) (executor.Result, error)
}

func (e *hookExec) Name() string { return "hook" }

func (e *hookExec) Run(ctx context.Context, req executor.Request, emit func(executor.Event)) (executor.Result, error) {
	if e.run == nil {
		return executor.Result{ExitCode: 0, StopReason: "completed"}, nil
	}
	return e.run(ctx, req, emit)
}

func reportRunFixture(t *testing.T) (st *store.Store, caseRoot string, fact model.Fact, ev model.Evidence) {
	t.Helper()
	root := t.TempDir()
	caseRoot = filepath.Join(root, "cases")
	if err := os.MkdirAll(filepath.Join(caseRoot, "in_1"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(caseRoot, "in_1", "proof.txt"), []byte("HTTP/1.1 200 OK\nid=2 can read all orders"), 0o644); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(filepath.Join(root, "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	ev, err = st.AddEvidence(model.Evidence{IntentID: "in_1", URI: "in_1/proof.txt", Name: "proof.txt", Digest: digestOf([]byte("HTTP/1.1 200 OK\nid=2 can read all orders"))})
	if err != nil {
		t.Fatal(err)
	}
	fact, err = st.AddFact(model.Fact{
		IntentID: "in_1", Kind: "vuln", Title: "/admin 越权",
		EvidenceIDs: []string{ev.ID}, Origin: model.OriginDeclared,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.ReviewFact(model.Review{FactID: fact.ID, Verdict: "pass", VerifierRun: "run-report-test"}); err != nil {
		t.Fatal(err)
	}
	fact, _ = st.FactByID(fact.ID)
	return st, caseRoot, fact, ev
}

func writeCompleteReport(t *testing.T, workDir, factID, evidenceRel string) {
	t.Helper()
	writeFile := func(rel, body string) {
		t.Helper()
		abs := filepath.Join(workDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(abs, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	s := readSnapshotFile(t, workDir)
	var review *ReviewRecord
	for _, f := range s.Facts {
		if f.ID == factID {
			review = f.Review
			break
		}
	}
	findings, err := json.Marshal([]Finding{{
		Fact: factID, FactClaimVersion: 1, Title: "/admin 越权",
		Description:  "普通用户可直接读取 /admin 的全部订单",
		Reproduction: "用普通用户会话 GET /admin，返回 200 与全部订单",
		Evidence:     []string{evidenceRel},
		Review:       review,
	}})
	if err != nil {
		t.Fatal(err)
	}
	writeFile(IndexFile, "# 报告\n\n### "+factID+" /admin 越权\n\n- 描述：普通用户可直接读取 /admin 的全部订单\n"+
		"- 复现方式：用普通用户会话 GET /admin\n- 证据文件：["+filepath.Base(evidenceRel)+"]("+evidenceRel+")\n")
	writeFile(Findings, string(findings))
}

func TestReportSnapshotDigestAndValidationShareOneFrozenMoment(t *testing.T) {
	st, caseRoot, fact, ev := reportRunFixture(t)
	in, _, err := st.CreateInstruction(model.Instruction{
		Text: "只检查本地证据，不发外部请求", CreatedBy: "operator", IdempotencyKey: "report-policy",
	})
	if err != nil {
		t.Fatal(err)
	}
	pre := st.Snapshot()
	wantDigest := board.ContentDigest(board.BuildFromDB(pre, 20))

	evidenceRel := EvidenceDir + "/" + ev.ID + "-proof.txt"
	ex := &hookExec{run: func(_ context.Context, req executor.Request, emit func(executor.Event)) (executor.Result, error) {
		writeCompleteReport(t, req.WorkDir, fact.ID, evidenceRel)
		ev2, err := st.AddEvidence(model.Evidence{IntentID: "in_1", URI: "in_1/late.txt", Name: "late.txt", Digest: digestOf([]byte("late"))})
		if err != nil {
			return executor.Result{ExitCode: 1}, err
		}
		created, err := st.AddFact(model.Fact{
			IntentID: "in_1", Kind: "vuln", Title: "冻结之后才出现的结论", EvidenceIDs: []string{ev2.ID},
		})
		if err != nil {
			return executor.Result{ExitCode: 1}, err
		}
		if _, err := st.ReviewFact(model.Review{FactID: created.ID, Verdict: "pass"}); err != nil {
			return executor.Result{ExitCode: 1}, err
		}
		if _, err := st.UpdateInstruction(in.ID, in.Version, "改后的约束", model.InstructionActive); err != nil {
			return executor.Result{ExitCode: 1}, err
		}
		emit(executor.Event{Kind: executor.KindSession, Text: "actual-model"})
		return executor.Result{
			ExitCode: 0, StopReason: "completed", Events: 4,
			InputTokens: 11, OutputTokens: 7, CachedInputTokens: 3, Tokens: 21,
			UsageRequests: 1, UsageKnown: true,
		}, nil
	}}
	g := &Generator{Store: st, Exec: ex, CaseRoot: caseRoot, Scope: "10.0.0.0/24"}
	meta, err := g.Generate(context.Background())
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}

	s := readSnapshotFile(t, g.Dir(meta.ID))
	if len(s.Facts) != 1 || s.Facts[0].ID != fact.ID {
		t.Fatalf("snapshot facts = %+v, want only the frozen conclusion", s.Facts)
	}
	rawSnapshot, err := os.ReadFile(filepath.Join(g.Dir(meta.ID), Snapshot))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(rawSnapshot), `"instructions"`) {
		t.Fatalf("report snapshot still carries instruction material: %s", rawSnapshot)
	}
	if s.Facts[0].Review == nil || s.Facts[0].Review.VerifierRun != "run-report-test" {
		t.Fatalf("snapshot review = %+v, want the current assertion's record", s.Facts[0].Review)
	}

	run, ok := st.GetRun(meta.RunID)
	if !ok {
		t.Fatalf("report run %s not found", meta.RunID)
	}
	if len(run.InstructionVersions) != 0 {
		t.Fatalf("run instruction versions = %v, want %s v%d", run.InstructionVersions, in.ID, in.Version)
	}

	if meta.SourceDigest != wantDigest {
		t.Fatalf("source digest = %q, want the frozen-moment digest %q", meta.SourceDigest, wantDigest)
	}
	if live := board.ContentDigest(board.Build(st, 20)); meta.SourceDigest == live {
		t.Fatalf("source digest followed the live ledger after the freeze (got %q)", live)
	}

	if meta.Status != StatusReady {
		t.Fatalf("report status = %q, want ready; checks = %+v", meta.Status, meta.Checks)
	}
	if meta.DeliveryDigest == "" {
		t.Fatal("ready report did not record a delivery digest")
	}
	if read, err := ReadMeta(g.Dir(meta.ID)); err != nil || read.Status != StatusReady || read.DeliveryDigest != meta.DeliveryDigest {
		t.Fatalf("ReadMeta after generation = %+v, err = %v", read, err)
	}
	if len(meta.Checks) != 11 {
		t.Fatalf("checks = %+v, want eleven report checks", meta.Checks)
	}
	for _, c := range meta.Checks {
		if !c.OK {
			t.Errorf("check %s failed against the frozen ledger: %s", c.Rule, c.Detail)
		}
	}
	if _, err := os.ReadFile(filepath.Join(g.Dir(meta.ID), ChecksFile)); err != nil {
		t.Fatalf("checks.json not written: %v", err)
	}
}

func TestReportCountsMergedFindingOnce(t *testing.T) {
	st, root, first, ev := reportRunFixture(t)
	second, err := st.AddFact(model.Fact{
		IntentID: first.IntentID, Kind: "vuln", Title: "同一问题的第二次观察", EvidenceIDs: []string{ev.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	proof := EvidenceDir + "/" + ev.ID + "-proof.txt"
	ex := &hookExec{run: func(_ context.Context, req executor.Request, _ func(executor.Event)) (executor.Result, error) {
		writeCompleteReport(t, req.WorkDir, first.ID, proof)
		rows, err := ReadFindings(req.WorkDir)
		if err != nil {
			return executor.Result{}, err
		}
		rows[0].Merged = []FindingCitation{{
			Fact: second.ID, FactClaimVersion: second.ClaimVersion, Evidence: []string{proof},
		}}
		writeFindings(t, req.WorkDir, string(mustJSON(t, rows)))
		return executor.Result{}, nil
	}}
	meta, err := (&Generator{Store: st, Exec: ex, CaseRoot: root}).Generate(context.Background())
	if err != nil || meta.Status != StatusReady || meta.Findings != 1 {
		t.Fatalf("merged report = %+v, err = %v, want one deliverable finding", meta, err)
	}
	run, ok := st.GetRun(meta.RunID)
	if !ok || run.Purpose != "report" || run.Status != model.RunDone {
		t.Fatalf("report run = %+v, want completed report run", run)
	}
}

func TestReportRunRecordsUsageAndObservedModel(t *testing.T) {
	t.Run("known usage and resolved model", func(t *testing.T) {
		st, caseRoot, fact, ev := reportRunFixture(t)
		ex := &hookExec{run: func(_ context.Context, req executor.Request, emit func(executor.Event)) (executor.Result, error) {
			writeCompleteReport(t, req.WorkDir, fact.ID, EvidenceDir+"/"+ev.ID+"-proof.txt")
			emit(executor.Event{Kind: executor.KindSession, Text: "deepseek-flash"})
			return executor.Result{
				ExitCode: 0, StopReason: "completed",
				InputTokens: 40, OutputTokens: 9, CachedInputTokens: 12, CacheWriteTokens: 2,
				Tokens: 51, UsageRequests: 3, UsageMissing: 1, UsageKnown: true,
			}, nil
		}}
		meta, err := (&Generator{Store: st, Exec: ex, CaseRoot: caseRoot}).Generate(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		run, ok := st.GetRun(meta.RunID)
		if !ok {
			t.Fatalf("run %s not found", meta.RunID)
		}
		if live := board.ContentDigest(board.Build(st, 20)); live != meta.SourceDigest {
			t.Fatalf("fresh report digest = %q, live ledger digest = %q (report would list as stale)", meta.SourceDigest, live)
		}
		if run.Tokens != 51 || !run.Usage.Known || run.Usage.InputTokens != 40 ||
			run.Usage.OutputTokens != 9 || run.Usage.CachedInputTokens != 12 ||
			run.Usage.CacheWriteTokens != 2 || run.Usage.Requests != 3 || run.Usage.Missing != 1 ||
			run.Usage.TotalTokens != 51 {
			t.Fatalf("report run usage = %+v (tokens %d), want the Result's observations", run.Usage, run.Tokens)
		}
		if run.Model != "deepseek-flash" {
			t.Fatalf("run model = %q, want the model the harness reported", run.Model)
		}
		if run.Profile != "" || run.ResolvedProfile != "" || run.Provider != "" {
			t.Fatalf("invented model binding: profile=%q resolved=%q provider=%q",
				run.Profile, run.ResolvedProfile, run.Provider)
		}
	})

	t.Run("unknown usage stays unknown", func(t *testing.T) {
		st, caseRoot, fact, ev := reportRunFixture(t)
		ex := &hookExec{run: func(_ context.Context, req executor.Request, _ func(executor.Event)) (executor.Result, error) {
			writeCompleteReport(t, req.WorkDir, fact.ID, EvidenceDir+"/"+ev.ID+"-proof.txt")
			return executor.Result{ExitCode: 0, StopReason: "completed"}, nil
		}}
		meta, err := (&Generator{Store: st, Exec: ex, CaseRoot: caseRoot}).Generate(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		run, _ := st.GetRun(meta.RunID)
		if run.Usage.Known || run.Usage != (model.Usage{}) {
			t.Fatalf("unknown usage was recorded as measured: %+v", run.Usage)
		}
		if run.Model != "" {
			t.Fatalf("model invented without a session report: %q", run.Model)
		}
	})
}

func TestGenerateRefusesTamperedPreservedEvidence(t *testing.T) {
	root := t.TempDir()
	caseRoot := filepath.Join(root, "cases")
	if err := os.MkdirAll(filepath.Join(caseRoot, "in_1"), 0o755); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(caseRoot, "in_1", "admin.html")
	if err := os.WriteFile(src, []byte("HTTP/1.1 200 OK\nadmin visible"), 0o644); err != nil {
		t.Fatal(err)
	}
	preserved, err := evidence.Preserve(caseRoot, src)
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(filepath.Join(root, "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	ev, err := st.AddEvidence(model.Evidence{
		IntentID: "in_1", URI: preserved.URI, Digest: preserved.Digest,
		Name: "admin.html", Size: preserved.Size,
	})
	if err != nil {
		t.Fatal(err)
	}
	seeded, err := st.AddFact(model.Fact{
		IntentID: "in_1", Kind: "vuln", Title: "越权",
		EvidenceIDs: []string{ev.ID}, Origin: model.OriginDeclared,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.ReviewFact(model.Review{FactID: seeded.ID, Verdict: "pass"}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(caseRoot, filepath.FromSlash(preserved.URI)), []byte("tampered proof"), 0o644); err != nil {
		t.Fatal(err)
	}
	executed := false
	g := &Generator{Store: st, Exec: &hookExec{run: func(context.Context, executor.Request, func(executor.Event)) (executor.Result, error) {
		executed = true
		return executor.Result{ExitCode: 0}, nil
	}}, CaseRoot: caseRoot}
	_, err = g.Generate(context.Background())
	if !errors.Is(err, evidence.ErrDigestMismatch) {
		t.Fatalf("Generate over tampered evidence = %v, want ErrDigestMismatch", err)
	}
	if !strings.Contains(err.Error(), ev.ID) || !strings.Contains(err.Error(), preserved.URI) {
		t.Fatalf("refusal must name the evidence id/address: %v", err)
	}
	if executed {
		t.Fatal("the model was asked to write a report from tampered proof")
	}
	if got := List(caseRoot); len(got) != 0 {
		t.Fatalf("a failed report was advertised: %+v", got)
	}
	var run model.Run
	for _, r := range st.Runs() {
		if r.Purpose == "report" {
			run = r
		}
	}
	if run.ID == "" || run.Status != model.RunFailed {
		t.Fatalf("report run = %+v, want a settled failure", run)
	}
	if run.ExitReason == "" || !strings.Contains(run.ExitReason, ev.ID) {
		t.Fatalf("run exit reason = %q, want the digest refusal", run.ExitReason)
	}
}

func TestReportRunInjectsTheReportSkillBody(t *testing.T) {
	st, caseRoot, _, _ := reportRunFixture(t)
	var got executor.Request
	ex := &hookExec{run: func(_ context.Context, req executor.Request, _ func(executor.Event)) (executor.Result, error) {
		got = req
		return executor.Result{ExitCode: 1, Output: "stop"}, nil
	}}
	_, _ = (&Generator{Store: st, Exec: ex, CaseRoot: caseRoot}).Generate(context.Background())
	if !strings.Contains(got.Prompt, "## 一、产物") {
		t.Fatalf("report prompt does not carry the outline: %q", got.Prompt)
	}
	if strings.Contains(got.Prompt, "/skill:saker-report") {
		t.Fatalf("report prompt still depends on skill discovery: %q", got.Prompt)
	}
	if len(got.Skills) != 0 {
		t.Fatalf("report run still carries skill paths: %v", got.Skills)
	}
}

func TestFailedOrCanceledReportLeavesNoAdvertisedDraft(t *testing.T) {
	t.Run("executor failure", func(t *testing.T) {
		st, caseRoot, _, _ := reportRunFixture(t)
		ex := &hookExec{run: func(context.Context, executor.Request, func(executor.Event)) (executor.Result, error) {
			return executor.Result{ExitCode: 1, Output: "homeostat failure", StopReason: "error"}, nil
		}}
		_, err := (&Generator{Store: st, Exec: ex, CaseRoot: caseRoot}).Generate(context.Background())
		if err == nil || !strings.Contains(err.Error(), "homeostat failure") {
			t.Fatalf("Generate = %v, want the executor failure", err)
		}
		if got := List(caseRoot); len(got) != 0 {
			t.Fatalf("failed report advertised: %+v", got)
		}
		for _, r := range st.Runs() {
			if r.Purpose != "report" {
				continue
			}
			if r.Status != model.RunFailed || r.ExitReason == "" {
				t.Fatalf("failed report run = %+v", r)
			}
		}
	})

	t.Run("control-plane cancel", func(t *testing.T) {
		st, caseRoot, _, _ := reportRunFixture(t)
		ex := &hookExec{run: func(ctx context.Context, _ executor.Request, _ func(executor.Event)) (executor.Result, error) {
			<-ctx.Done()
			return executor.Result{ExitCode: -1, StopReason: "canceled"}, ctx.Err()
		}}
		g := &Generator{
			Store: st, Exec: ex, CaseRoot: caseRoot,
			Track: func(_ string, cancel context.CancelFunc) func() string {
				cancel()
				return func() string { return model.CancelCausePause }
			},
		}
		_, err := g.Generate(context.Background())
		if err == nil || !strings.Contains(err.Error(), "取消") {
			t.Fatalf("Generate = %v, want a cancellation error", err)
		}
		if got := List(caseRoot); len(got) != 0 {
			t.Fatalf("canceled report advertised: %+v", got)
		}
		for _, r := range st.Runs() {
			if r.Purpose != "report" {
				continue
			}
			if r.Status != model.RunCanceled || r.CancelCause != model.CancelCausePause {
				t.Fatalf("canceled report run = %+v", r)
			}
		}
	})
}

func TestEmptySnapshotCannotPassDelivery(t *testing.T) {
	dir, fx := fixture(t)
	if err := os.WriteFile(filepath.Join(dir, Snapshot), []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	failed := map[string]bool{}
	for _, c := range Validate(dir, fx.db) {
		failed[c.Rule] = !c.OK
	}
	if !failed["evidence_copies"] || !failed["finding_reviews"] {
		t.Fatal(failed)
	}
}
