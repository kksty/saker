package api

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/executor"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/skills"
)

// Intent.skills is a selection of installed instance skills, not the harness's
// own skill catalog. A harness built-in name (cyber is the real case that
// produced three doomed intents) must be refused at registration: recording it
// would produce an intent whose every run fails at dispatch, and retrying could
// never repair it. The message has to say that the harness skill is still
// available without being listed here.
func TestCreateIntentRejectsUnresolvableSkillBeforeRecording(t *testing.T) {
	s, _ := newScriptedServer(t, &scriptedExec{})
	if _, err := skills.Ensure(s.SkillsDir); err != nil {
		t.Fatal(err)
	}
	before := len(s.Store.ListIntents())
	rec := call(t, s, http.MethodPost, "/api/intents", map[string]any{
		"title":  "带 harness 内置技能名",
		"skills": []string{"cyber"},
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400; body = %s", rec.Code, rec.Body.String())
	}
	for _, want := range []string{
		"意图技能 cyber 不可用",
		"harness 会话自带的技能",
		"当前可选实例技能：" + skills.Collaborate,
	} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Fatalf("registration rejection %q does not contain %q", rec.Body.String(), want)
		}
	}
	if got := len(s.Store.ListIntents()); got != before {
		t.Fatalf("rejected registration created an intent: %d -> %d", before, got)
	}

	// The same field still selects a resolvable instance skill.
	rec = call(t, s, http.MethodPost, "/api/intents", map[string]any{
		"title":  "带实例技能",
		"skills": []string{skills.Collaborate},
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("valid selection status = %d, want 201; body = %s", rec.Code, rec.Body.String())
	}
	if got := len(s.Store.ListIntents()); got != before+1 {
		t.Fatalf("valid registration was not recorded: %d -> %d", before, got)
	}
}

func TestDispatchRefusesAnIncompleteSkillSelectionBeforeRunningExecutor(t *testing.T) {
	ex := &scriptedExec{}
	s, in := newScriptedServer(t, ex)
	_, err := s.Store.UpdateIntent(in.ID, func(in *model.Intent) { in.Skills = []string{"missing-selected-skill"} })
	if err != nil {
		t.Fatal(err)
	}
	runID, err := s.StartRun(in.ID)
	if err != nil {
		t.Fatal(err)
	}
	// The shared run helper waits for durable settlement, not a sleep.
	waitRun(t, s.Project, runID)
	run, ok := s.Store.GetRun(runID)
	if !ok || run.Status != model.RunFailed || !strings.Contains(run.ExitReason, "准备技能失败") {
		t.Fatalf("run without its selected contract = %+v", run)
	}
	// A missing explicit file is a visible failure with its own cause, not a
	// silently dropped contract.
	for _, want := range []string{"missing-selected-skill", "意图登记时引用的技能"} {
		if !strings.Contains(run.ExitReason, want) {
			t.Fatalf("run reason %q does not contain %q", run.ExitReason, want)
		}
	}
}

type captureRequestExec struct {
	req executor.Request
}

func (e *captureRequestExec) Name() string { return "capture" }

func (e *captureRequestExec) Run(_ context.Context, req executor.Request, _ func(executor.Event)) (executor.Result, error) {
	e.req = req
	return executor.Result{ExitCode: 0, StopReason: "completed"}, nil
}

func startCapturedRun(t *testing.T, s *Server, ex *captureRequestExec, in model.Intent) {
	t.Helper()
	s.Exec = ex
	runID, err := s.StartRun(in.ID)
	if err != nil {
		t.Fatal(err)
	}
	waitRun(t, s.Project, runID)
}

func stagedPath(t *testing.T, workDir, rel string) string {
	t.Helper()
	return filepath.Join(workDir, filepath.FromSlash(rel))
}

const (
	collabSkillRef  = ".saker/skills/collaborate/SKILL.md"
	readRequirement = "执行前读取完整契约"
)

// One explicit selection is one case-relative reference with one read
// requirement. The optional collaboration copy is staged too (so the model can
// open it from the case) but it is only pointed at, never forced to be read
// before acting: before the split, both paths carried the same full-read
// sentence and an executor that never collaborates was sent to read the skill.
func TestDispatchStagesSelectedSkillsInsideTheCase(t *testing.T) {
	s, in := newScriptedServer(t, &scriptedExec{})
	cap := &captureRequestExec{}

	if _, err := skills.Ensure(s.SkillsDir); err != nil {
		t.Fatal(err)
	}
	custom := filepath.Join(s.SkillsDir, "custom")
	if err := os.MkdirAll(custom, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(custom, "SKILL.md"), []byte("# custom\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Store.UpdateIntent(in.ID, func(in *model.Intent) { in.Skills = []string{"custom"} }); err != nil {
		t.Fatal(err)
	}
	startCapturedRun(t, s, cap, in)

	if len(cap.req.Skills) != 1 || filepath.ToSlash(cap.req.Skills[0]) != ".saker/skills/custom/SKILL.md" {
		t.Fatalf("executor skill selection = %v, want exactly the explicit selection", cap.req.Skills)
	}
	if _, err := os.Stat(stagedPath(t, cap.req.WorkDir, collabSkillRef)); err != nil {
		t.Fatalf("collaborate copy is not readable in the case: %v", err)
	}
	// The executor request carries only the explicit selection; aopexec turns
	// exactly those into the read-before-acting sentence.
	if strings.Contains(cap.req.Prompt, readRequirement) {
		t.Fatalf("dispatch prompt carries the executor read requirement: %q", cap.req.Prompt)
	}
	for _, want := range []string{collabSkillRef, "按需读取"} {
		if !strings.Contains(cap.req.Prompt, want) {
			t.Fatalf("prompt lost the on-demand collaboration entry %q: %q", want, cap.req.Prompt)
		}
	}
}

// An empty selection keeps the discoverable entry: the collaboration copy is
// listed by path in the case, but no "read the whole contract before acting"
// sentence appears. That was the reproduced failure: stageRunSkills returned
// collaborate/SKILL.md on every run and skillPrompt turned the optional copy
// into a mandatory read.
func TestDispatchEmptySelectionOffersDiscoverableCopyWithoutReadRequirement(t *testing.T) {
	s, in := newScriptedServer(t, &scriptedExec{})
	cap := &captureRequestExec{}
	if _, err := skills.Ensure(s.SkillsDir); err != nil {
		t.Fatal(err)
	}
	startCapturedRun(t, s, cap, in)

	if len(cap.req.Skills) != 0 {
		t.Fatalf("empty selection still handed the executor %v", cap.req.Skills)
	}
	if _, err := os.Stat(stagedPath(t, cap.req.WorkDir, collabSkillRef)); err != nil {
		t.Fatalf("discoverable copy is not readable in the case: %v", err)
	}
	if strings.Contains(cap.req.Prompt, readRequirement) {
		t.Fatalf("empty selection carried a full-read requirement: %q", cap.req.Prompt)
	}
	for _, want := range []string{collabSkillRef, "按需读取"} {
		if !strings.Contains(cap.req.Prompt, want) {
			t.Fatalf("prompt lost the discoverable entry %q: %q", want, cap.req.Prompt)
		}
	}
}

// Selecting the same source that is already discoverable must stage it once.
// The reproduced failure produced collaborate-2/SKILL.md: two directories for
// one asset, which reads as two contracts in the case.
func TestDispatchExplicitlySelectedCollaborateIsStagedOnce(t *testing.T) {
	s, in := newScriptedServer(t, &scriptedExec{})
	cap := &captureRequestExec{}
	if _, err := skills.Ensure(s.SkillsDir); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Store.UpdateIntent(in.ID, func(in *model.Intent) { in.Skills = []string{"collaborate"} }); err != nil {
		t.Fatal(err)
	}
	startCapturedRun(t, s, cap, in)

	if len(cap.req.Skills) != 1 || filepath.ToSlash(cap.req.Skills[0]) != collabSkillRef {
		t.Fatalf("explicit selection = %v, want one collaboration reference", cap.req.Skills)
	}
	if _, err := os.Stat(stagedPath(t, cap.req.WorkDir, ".saker/skills/collaborate-2/SKILL.md")); !os.IsNotExist(err) {
		t.Fatalf("same source was staged twice (collaborate-2): %v", err)
	}
	// One explicit selection, one read requirement: the section points at that
	// requirement instead of also describing the copy as optional reading.
	if !strings.Contains(cap.req.Prompt, "同时是本轮显式选定的技能") {
		t.Fatalf("explicit collaboration selection is not named as the read requirement: %q", cap.req.Prompt)
	}
	if strings.Contains(cap.req.Prompt, "不要求执行前通读") {
		t.Fatalf("explicit collaboration selection also carries the on-demand wording: %q", cap.req.Prompt)
	}
}

// Same-named sources are different files: both are staged (suffixed) and both
// keep their adjacent assets, so the model can tell which relative asset belongs
// to which contract. The relative reference is what the executor's file tools
// can actually open.
func TestDispatchKeepsSameNamedSourcesAndTheirAttachments(t *testing.T) {
	s, in := newScriptedServer(t, &scriptedExec{})
	cap := &captureRequestExec{}
	if _, err := skills.Ensure(s.SkillsDir); err != nil {
		t.Fatal(err)
	}
	makeSkill := func(body string) string {
		t.Helper()
		dir := filepath.Join(t.TempDir(), "dup")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte(body+"-asset\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		return filepath.Join(dir, "SKILL.md")
	}
	a := makeSkill("# first\n")
	b := makeSkill("# second\n")
	if _, err := s.Store.UpdateIntent(in.ID, func(in *model.Intent) { in.Skills = []string{a, b} }); err != nil {
		t.Fatal(err)
	}
	startCapturedRun(t, s, cap, in)

	want := []string{".saker/skills/dup/SKILL.md", ".saker/skills/dup-2/SKILL.md"}
	if len(cap.req.Skills) != len(want) {
		t.Fatalf("staged refs = %v, want %v", cap.req.Skills, want)
	}
	for i, rel := range want {
		if filepath.ToSlash(cap.req.Skills[i]) != rel {
			t.Fatalf("staged refs = %v, want %v", cap.req.Skills, want)
		}
		body, err := os.ReadFile(stagedPath(t, cap.req.WorkDir, rel))
		if err != nil {
			t.Fatalf("staged %s: %v", rel, err)
		}
		dir := filepath.ToSlash(filepath.Dir(filepath.FromSlash(rel)))
		asset, err := os.ReadFile(stagedPath(t, cap.req.WorkDir, dir+"/notes.txt"))
		if err != nil || string(asset) != string(body)+"-asset\n" {
			t.Fatalf("attachment for %s = %q, %v", rel, asset, err)
		}
	}
}

// The optional copy missing is stated as a gap, not as a copied file. The run
// still proceeds: the executor can work without ever opening the collaboration
// contract.
func TestDispatchOptionalCopyMissingStatesTheReason(t *testing.T) {
	s, in := newScriptedServer(t, &scriptedExec{})
	cap := &captureRequestExec{}
	// No skills.Ensure: the instance has no installed skill directory.
	startCapturedRun(t, s, cap, in)

	if len(cap.req.Skills) != 0 {
		t.Fatalf("executor skill selection = %v, want none", cap.req.Skills)
	}
	if !strings.Contains(cap.req.Prompt, "没有可读的 `collaborate` 正文") {
		t.Fatalf("prompt does not state the missing optional copy: %q", cap.req.Prompt)
	}
	for _, gone := range []string{"已复制", "正文在本轮工作区可读"} {
		if strings.Contains(cap.req.Prompt, gone) {
			t.Fatalf("prompt claims a copy that is not there (%q): %q", gone, cap.req.Prompt)
		}
	}
}

// The commander skill and the report outline are role material. They are not
// candidates, an intent that names one fails with the role reason, and the error
// lists only what a dispatch can actually stage: discovery list, hint and staged
// result name the same skills.
func TestRoleOnlySkillsAreNotExecutorCandidates(t *testing.T) {
	s, _ := newScriptedServer(t, &scriptedExec{})
	if _, err := skills.Ensure(s.SkillsDir); err != nil {
		t.Fatal(err)
	}
	if got := s.availableSkillList(); got != skills.Collaborate {
		t.Fatalf("availableSkillList = %q, want only %s", got, skills.Collaborate)
	}
	for _, name := range []string{skills.Commander, skills.Report} {
		// A fresh intent per candidate: a failed run leaves the direction
		// stopped, the same state an operator would have to retry first.
		target, err := s.Project.Store.CreateIntent(model.Intent{Title: "角色材料 " + name})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.Store.UpdateIntent(target.ID, func(in *model.Intent) { in.Skills = []string{name} }); err != nil {
			t.Fatal(err)
		}
		runID, err := s.StartRun(target.ID)
		if err != nil {
			t.Fatal(err)
		}
		waitRun(t, s.Project, runID)
		run, ok := s.Store.GetRun(runID)
		if !ok || run.Status != model.RunFailed {
			t.Fatalf("run selecting %s = %+v", name, run)
		}
		for _, want := range []string{"准备技能失败", "角色专用", "当前可选技能：" + skills.Collaborate} {
			if !strings.Contains(run.ExitReason, want) {
				t.Fatalf("role-only failure %q does not contain %q", run.ExitReason, want)
			}
		}
	}
}

// An instance-level default that no longer resolves is not the intent's
// selection: the intent cannot change it, and re-registering the same intent
// reproduces the failure. The message says so instead of sending the operator
// back to the intent form.
func TestInstanceDefaultSkillFailureDoesNotBlameTheIntent(t *testing.T) {
	ex := &scriptedExec{}
	s, in := newScriptedServer(t, ex)
	if _, err := skills.Ensure(s.SkillsDir); err != nil {
		t.Fatal(err)
	}
	s.Skills = []string{"missing-instance-skill"}
	runID, err := s.StartRun(in.ID)
	if err != nil {
		t.Fatal(err)
	}
	waitRun(t, s.Project, runID)
	run, ok := s.Store.GetRun(runID)
	if !ok || run.Status != model.RunFailed {
		t.Fatalf("run = %+v", run)
	}
	for _, want := range []string{"实例默认技能 missing-instance-skill", "实例级配置", "重新登记意图仍会失败"} {
		if !strings.Contains(run.ExitReason, want) {
			t.Fatalf("instance-default failure %q does not contain %q", run.ExitReason, want)
		}
	}
	if strings.Contains(run.ExitReason, "重新登记一条不带") {
		t.Fatalf("instance-default failure tells the operator to re-register the intent: %q", run.ExitReason)
	}
}

// A run selection the resolver rejects fails every run in the same second, and
// the intent's skills cannot be edited: retrying is the same failure again. The
// run message must name the skill, the selection that does resolve, say a retry
// changes nothing, and give the one way out — a new intent without that skill.
func TestDispatchNamesTheMissingSkillAndTheWayOut(t *testing.T) {
	ex := &scriptedExec{}
	s, in := newScriptedServer(t, ex)
	if _, err := skills.Ensure(s.SkillsDir); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Store.UpdateIntent(in.ID, func(in *model.Intent) { in.Skills = []string{"cyber"} }); err != nil {
		t.Fatal(err)
	}
	runID, err := s.StartRun(in.ID)
	if err != nil {
		t.Fatal(err)
	}
	waitRun(t, s.Project, runID)
	run, ok := s.Store.GetRun(runID)
	if !ok || run.Status != model.RunFailed {
		t.Fatalf("run = %+v", run)
	}
	for _, want := range []string{"准备技能失败", "cyber", "当前可选技能：" + skills.Collaborate, "重试结果相同", "重新登记一条不带"} {
		if !strings.Contains(run.ExitReason, want) {
			t.Fatalf("run reason %q does not contain %q", run.ExitReason, want)
		}
	}
	if strings.Contains(run.ExitReason, "commander") || strings.Contains(run.ExitReason, skills.Report) {
		t.Fatalf("run reason lists a role-only skill as a candidate: %q", run.ExitReason)
	}
}

// The report outline is the report turn's material, not executor input. It is
// not a candidate, not staged into the case, and not inlined into the executor
// prompt, while the report role can still read its body through Body.
func TestReportOutlineStaysOutOfExecutorRuns(t *testing.T) {
	s, in := newScriptedServer(t, &scriptedExec{})
	cap := &captureRequestExec{}
	if _, err := skills.Ensure(s.SkillsDir); err != nil {
		t.Fatal(err)
	}
	startCapturedRun(t, s, cap, in)
	if strings.Contains(cap.req.Prompt, "## 一、产物") {
		t.Fatalf("executor prompt carries the report outline:\n%s", cap.req.Prompt)
	}
	if _, err := os.Stat(stagedPath(t, cap.req.WorkDir, ".saker/skills/saker-report/SKILL.md")); !os.IsNotExist(err) {
		t.Fatalf("report outline was staged into the executor case: %v", err)
	}
	body, err := skills.Body(skills.Report)
	if err != nil || !strings.Contains(body, "## 一、产物") {
		t.Fatalf("report role lost its body = %q, %v", body, err)
	}
}
