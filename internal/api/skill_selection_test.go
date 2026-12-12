package api

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/executor"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/skills"
)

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
}

type captureRequestExec struct {
	req executor.Request
}

func (e *captureRequestExec) Name() string { return "capture" }

func (e *captureRequestExec) Run(_ context.Context, req executor.Request, _ func(executor.Event)) (executor.Result, error) {
	e.req = req
	return executor.Result{ExitCode: 0, StopReason: "completed"}, nil
}

// Selected skills used to travel as control-plane absolute paths. The executor's
// file tools resolve only inside the session workspace, so the model could not
// open the contract. The run must receive relative paths to copies in the case.
func TestDispatchStagesSelectedSkillsInsideTheCase(t *testing.T) {
	s, in := newScriptedServer(t, &scriptedExec{})
	cap := &captureRequestExec{}
	s.Exec = cap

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

	runID, err := s.StartRun(in.ID)
	if err != nil {
		t.Fatal(err)
	}
	waitRun(t, s.Project, runID)
	if len(cap.req.Skills) == 0 {
		t.Fatal("executor received no staged skills")
	}
	for _, p := range cap.req.Skills {
		if filepath.IsAbs(p) || !strings.HasPrefix(filepath.ToSlash(p), ".saker/skills/") {
			t.Fatalf("skill reference is not case-relative: %q", p)
		}
		if _, err := os.Stat(filepath.Join(cap.req.WorkDir, filepath.FromSlash(p))); err != nil {
			t.Fatalf("staged skill %q does not exist in the case: %v", p, err)
		}
	}
	// Collaborate is staged on every intent run so the collaboration section's
	// pointer is readable even when no skill was explicitly selected.
	foundCollaborate := false
	for _, p := range cap.req.Skills {
		if filepath.ToSlash(p) == ".saker/skills/collaborate/SKILL.md" {
			foundCollaborate = true
		}
	}
	if !foundCollaborate {
		t.Fatalf("collaborate was not staged: %v", cap.req.Skills)
	}
}

// A selection the resolver rejects fails every run in the same second, and the
// intent's skills cannot be edited: retrying is the same failure again. The run
// message used to be only "准备技能失败：读取技能 cyber：…", which a reader took
// for a transient fault and redispatched three times. It must name the skill,
// the selection that does resolve, say a retry changes nothing, and give the one
// way out — registering a new intent without that skill.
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
	for _, want := range []string{"准备技能失败", "cyber", skills.Collaborate, "重试结果相同", "重新登记"} {
		if !strings.Contains(run.ExitReason, want) {
			t.Fatalf("run reason %q does not contain %q", run.ExitReason, want)
		}
	}
	if strings.Contains(run.ExitReason, skills.Commander) {
		t.Fatalf("run reason lists the commander-only skill: %q", run.ExitReason)
	}
}
