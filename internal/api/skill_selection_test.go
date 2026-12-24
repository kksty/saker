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
	waitRun(t, s.Project, runID)
	run, ok := s.Store.GetRun(runID)
	if !ok || run.Status != model.RunFailed || !strings.Contains(run.ExitReason, "准备技能失败") {
		t.Fatalf("run without its selected contract = %+v", run)
	}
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
	if strings.Contains(cap.req.Prompt, readRequirement) {
		t.Fatalf("dispatch prompt carries the executor read requirement: %q", cap.req.Prompt)
	}
	for _, want := range []string{collabSkillRef, "按需读取"} {
		if !strings.Contains(cap.req.Prompt, want) {
			t.Fatalf("prompt lost the on-demand collaboration entry %q: %q", want, cap.req.Prompt)
		}
	}
}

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
	if !strings.Contains(cap.req.Prompt, "同时是本轮显式选定的技能") {
		t.Fatalf("explicit collaboration selection is not named as the read requirement: %q", cap.req.Prompt)
	}
	if strings.Contains(cap.req.Prompt, "不要求执行前通读") {
		t.Fatalf("explicit collaboration selection also carries the on-demand wording: %q", cap.req.Prompt)
	}
}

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

func TestDispatchOptionalCopyMissingStatesTheReason(t *testing.T) {
	s, in := newScriptedServer(t, &scriptedExec{})
	cap := &captureRequestExec{}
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

func TestRoleOnlySkillsAreNotExecutorCandidates(t *testing.T) {
	s, _ := newScriptedServer(t, &scriptedExec{})
	if _, err := skills.Ensure(s.SkillsDir); err != nil {
		t.Fatal(err)
	}
	if got := s.availableSkillList(); got != skills.Collaborate {
		t.Fatalf("availableSkillList = %q, want only %s", got, skills.Collaborate)
	}
	for _, name := range []string{skills.Commander, skills.Report} {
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
