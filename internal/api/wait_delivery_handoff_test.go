package api

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kksty/saker/internal/executor"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

type silentFailingExec struct {
	mu      sync.Mutex
	prompts []string
}

func (*silentFailingExec) Name() string { return "silent-failing" }

func (e *silentFailingExec) Run(_ context.Context, req executor.Request, _ func(executor.Event)) (executor.Result, error) {
	e.mu.Lock()
	e.prompts = append(e.prompts, req.Prompt)
	e.mu.Unlock()
	return executor.Result{ExitCode: 1, Output: "boom"}, errors.New("boom")
}

func (e *silentFailingExec) count() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return len(e.prompts)
}

func (e *silentFailingExec) promptAt(i int) string {
	e.mu.Lock()
	defer e.mu.Unlock()
	if i >= len(e.prompts) {
		return ""
	}
	return e.prompts[i]
}

func readyWaitFixture(t *testing.T, ex executor.Executor) (*Server, *store.Store, model.Intent) {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	s := New(st, ex, dir, filepath.Join(dir, "cases"))
	s.Timeout = 0
	t.Cleanup(func() { teardownRuns(t, s) })

	in, err := st.CreateIntent(model.Intent{Title: "等待结果交付", Description: "d"})
	if err != nil {
		t.Fatal(err)
	}
	_, actionRun, err := st.StartIntentRun(in.ID, "local", "", model.Run{})
	if err != nil {
		t.Fatal(err)
	}
	action, _, err := st.BeginAction(in.ID, actionRun.ID, "wait-1", "fixture action", "ref")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.ResolveAction(action.ID, 1, model.ActionCompleted, "action result 42", "", actionRun.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpdateIntent(in.ID, func(i *model.Intent) {
		i.Status, i.RunID = model.StatusPending, actionRun.ID
		i.Wait = &model.Wait{
			Actions:      []string{action.ID},
			Mode:         model.WaitAll,
			WakePending:  true,
			WakeReason:   "action_completed",
			RegisteredAt: time.Now(),
		}
	}); err != nil {
		t.Fatal(err)
	}
	return s, st, in
}

func TestReadyWaitArchiveFailureKeepsTheResultDeliverable(t *testing.T) {
	ex := &silentFailingExec{}
	s, st, in := readyWaitFixture(t, ex)
	caseDir := filepath.Join(s.CaseRoot, in.ID)
	if err := os.MkdirAll(filepath.Join(caseDir, ".saker"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(caseDir, ".saker", "briefs"), []byte("not a dir"), 0o644); err != nil {
		t.Fatal(err)
	}

	runID, err := s.StartRun(in.ID)
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Second, func() bool {
		r, ok := st.GetRun(runID)
		return ok && r.Status != model.RunRunning
	})
	run, _ := st.GetRun(runID)
	if run.BriefArchive == nil || run.BriefArchive.Status != model.BriefArchiveWriteFailed {
		t.Fatalf("archive failure not recorded: %+v", run.BriefArchive)
	}
	if run.WaitDelivery == nil || run.WaitDelivery.Status != model.WaitDeliveryReady {
		t.Fatalf("an unarchived, unconfirmed ready result was marked delivered: %+v", run.WaitDelivery)
	}

	if err := os.Remove(filepath.Join(caseDir, ".saker", "briefs")); err != nil {
		t.Fatal(err)
	}
	run2ID, err := s.RetryIntent(in.ID, "", false)
	if err != nil {
		t.Fatalf("retry after archive failure: %v", err)
	}
	waitFor(t, 5*time.Second, func() bool {
		r, ok := st.GetRun(run2ID)
		return ok && r.Status != model.RunRunning && r.BriefPath != ""
	})
	second, _ := st.GetRun(run2ID)
	if second.WaitDelivery == nil || second.WaitDelivery.Wait == nil {
		t.Fatalf("retried run lost the recovered result: %+v", second.WaitDelivery)
	}
	if got := second.WaitDelivery.Wait.Results; len(got) != 1 || got[0].Result != "action result 42" {
		t.Fatalf("recovered results = %+v", got)
	}
	if prompt := ex.promptAt(1); !strings.Contains(prompt, "action result 42") || !strings.Contains(prompt, "外部动作结果") {
		t.Fatalf("retried prompt lost the recovered result:\n%s", prompt)
	}
}

func TestArchivedWaitWithoutReceiptIsRedelivered(t *testing.T) {
	ex := &silentFailingExec{}
	s, st, in := readyWaitFixture(t, ex)

	runID, err := s.StartRun(in.ID)
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Second, func() bool {
		r, ok := st.GetRun(runID)
		return ok && r.Status != model.RunRunning
	})
	run, _ := st.GetRun(runID)
	if run.WaitDelivery == nil || run.WaitDelivery.Status != model.WaitDeliveryArchived {
		t.Fatalf("archive success without receipt = %+v, want archived", run.WaitDelivery)
	}
	if run.WaitDelivery.ReceivedAt != nil {
		t.Fatalf("receipt was confirmed without any executor event: %+v", run.WaitDelivery)
	}

	run2ID, err := s.RetryIntent(in.ID, "", false)
	if err != nil {
		t.Fatalf("retry after unconfirmed receipt: %v", err)
	}
	waitFor(t, 5*time.Second, func() bool {
		r, ok := st.GetRun(run2ID)
		return ok && r.Status != model.RunRunning && r.WaitDelivery != nil && r.WaitDelivery.Wait != nil
	})
	second, _ := st.GetRun(run2ID)
	if got := second.WaitDelivery.Wait.Results; len(got) != 1 || got[0].Result != "action result 42" {
		t.Fatalf("redelivered results = %+v", got)
	}
	if got := second.BriefPath; got == "" {
		t.Fatalf("redelivered run has no archived brief: %+v", second)
	}
	if prompt := ex.promptAt(1); !strings.Contains(prompt, "action result 42") {
		t.Fatalf("redelivered prompt lost the recovered result:\n%s", prompt)
	}
}
