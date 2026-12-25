package api

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kksty/saker/internal/executor"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

type resumeProbeExec struct {
	mu        sync.Mutex
	canResume bool
	resumes   []bool
}

func (e *resumeProbeExec) Name() string { return "resume-probe" }

func (e *resumeProbeExec) Run(_ context.Context, req executor.Request, _ func(executor.Event)) (executor.Result, error) {
	e.mu.Lock()
	e.resumes = append(e.resumes, req.Resume)
	e.mu.Unlock()
	return executor.Result{ExitCode: 0, StopReason: "completed"}, nil
}

func (e *resumeProbeExec) CanResume(_, _ string) bool { return e.canResume }

func (e *resumeProbeExec) recorded() []bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]bool(nil), e.resumes...)
}

func newResumeProbeServer(t *testing.T, runStatus, cause string) (*Server, *resumeProbeExec, model.Intent, model.Run) {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	ex := &resumeProbeExec{canResume: false}
	s := New(st, ex, dir, filepath.Join(dir, "cases"))
	s.Timeout = 0
	in, err := st.CreateIntent(model.Intent{Title: "节点续跑", Description: "d"})
	if err != nil {
		t.Fatal(err)
	}
	run, err := st.AddRun(model.Run{IntentID: in.ID, Node: "node-a"})
	if err != nil {
		t.Fatal(err)
	}
	ended := time.Now()
	if _, err := st.UpdateRun(run.ID, func(r *model.Run) {
		r.Status = runStatus
		r.StopReason = "error"
		r.EndedAt = &ended
		r.CancelCause = cause
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpdateIntent(in.ID, func(i *model.Intent) {
		i.RunID = run.ID
		i.Status = model.StatusPending
		if runStatus == model.RunFailed {
			i.StoppedReason = "运行失败：fixture"
		}
	}); err != nil {
		t.Fatal(err)
	}
	writeSayMarker(t, filepath.Join(s.CaseRoot, in.ID))
	t.Cleanup(func() {
		s.BeginShutdown()
		s.WaitIdle(5 * time.Second)
		time.Sleep(100 * time.Millisecond)
	})
	return s, ex, in, run
}

func TestRetryResumeRefusesNodeThatCannotResumeMarker(t *testing.T) {
	s, ex, in, _ := newResumeProbeServer(t, model.RunFailed, "")
	before := len(s.Store.Runs())

	rec := call(t, s, http.MethodGet, "/api/intents/"+in.ID+"/retry-preview", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("retry preview = %d %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if !strings.Contains(body, `"can_resume":false`) || !strings.Contains(body, "节点不匹配") {
		t.Fatalf("retry preview claimed a non-resumable node is resumable: %s", body)
	}

	var re *retryError
	if _, _, err := s.retryIntentRunAs(in.ID, "再试", true, "", true); !errors.As(err, &re) || re.code != "resume_unavailable" {
		t.Fatalf("retry resume on a non-resumable node = %v, want resume_unavailable", err)
	}
	if got := len(s.Store.Runs()); got != before {
		t.Fatalf("refused retry resume created %d extra run(s)", got-before)
	}
	if resumed := ex.recorded(); len(resumed) != 0 {
		t.Fatalf("refused retry resume called the executor: %v", resumed)
	}
}

func TestContinueResumeRefusesNodeThatCannotResumeMarker(t *testing.T) {
	s, ex, in, _ := newResumeProbeServer(t, model.RunFailed, "")
	before := len(s.Store.Runs())

	var ce *continueError
	if _, _, err := s.continueIntentRun(in.ID, "再续"); !errors.As(err, &ce) || ce.code != "continue_unavailable" {
		t.Fatalf("continue resume on a non-resumable node = %v, want continue_unavailable", err)
	}
	if got := len(s.Store.Runs()); got != before {
		t.Fatalf("refused continue resume created %d extra run(s)", got-before)
	}
	if resumed := ex.recorded(); len(resumed) != 0 {
		t.Fatalf("refused continue resume called the executor: %v", resumed)
	}
}

func TestAutoResumeUsesNodeAwareResumeDecision(t *testing.T) {
	s, ex, in, run := newResumeProbeServer(t, model.RunFailed, "")
	resetAutoResumeBudget(in.ID)
	t.Cleanup(func() { resetAutoResumeBudget(in.ID) })

	s.autoResumeFire(run.ID, in.ID, nil)
	waitFor(t, 5*time.Second, func() bool { return len(ex.recorded()) == 1 })
	if got := ex.recorded(); got[0] {
		t.Fatal("auto-resume requested session resume although the node cannot resume the marker")
	}
}

func TestContinuePausedUsesNodeAwareResumeDecision(t *testing.T) {
	s, ex, in, _ := newResumeProbeServer(t, model.RunCanceled, model.CancelCausePause)
	cur, _ := s.Store.GetIntent(in.ID)

	if err := s.continuePaused(cur); err != nil {
		t.Fatalf("continuePaused: %v", err)
	}
	waitFor(t, 5*time.Second, func() bool { return len(ex.recorded()) == 1 })
	if got := ex.recorded(); got[0] {
		t.Fatal("continuePaused requested session resume although the node cannot resume the marker")
	}
}

func TestStartWakeUsesNodeAwareResumeDecision(t *testing.T) {
	s, ex, in, _ := newResumeProbeServer(t, model.RunFailed, "")
	if _, err := s.Store.UpdateIntent(in.ID, func(i *model.Intent) {
		i.Wait = &model.Wait{
			Operator:   &model.OperatorWait{ID: "op_fixture", Request: "login"},
			WakeReason: "operator_completed",
		}
	}); err != nil {
		t.Fatal(err)
	}
	cur, _ := s.Store.GetIntent(in.ID)

	s.startWake(cur)
	waitFor(t, 5*time.Second, func() bool { return len(ex.recorded()) == 1 })
	if got := ex.recorded(); got[0] {
		t.Fatal("startWake requested session resume although the node cannot resume the marker")
	}
}
