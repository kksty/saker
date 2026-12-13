package api

// Wait-result delivery has three distinguishable states when a run carries a
// satisfied wait, and the archive path used to treat them as one:
//
//  1. the wait is registered but its result is not ready — the claim binds no
//     delivery, and the old code still asked the store to mark it archived,
//     printing「没有待交付的等待结果」as if the archive write had failed;
//  2. the brief archive itself fails — the result is ready but not delivered,
//     so the delivery must stay「ready」for the next claim instead of being lost;
//  3. the archive succeeds but the executor never confirms receipt — the
//     delivery stays「archived」and a later claim redelivers it.
//
// The tests below reproduce each state through the real dispatch path.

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

// silentFailingExec fails the run without emitting a single event: the executor
// session never confirmed that it started the turn, so the wait result must stay
// redeliverable. Prompts are recorded so a test can see what a retried run was
// actually given.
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

// readyWaitFixture builds a direction whose wait is satisfied: one completed
// external action is bound to the next claim as a ready result.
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

// State 2: the result is ready and the claim bound it to the run, but the brief
// archive could not be written. The write failure is recorded on the run, the
// executor never confirmed receipt, and the result stays deliverable: the next
// claim must carry it again.
func TestReadyWaitArchiveFailureKeepsTheResultDeliverable(t *testing.T) {
	ex := &silentFailingExec{}
	s, st, in := readyWaitFixture(t, ex)
	caseDir := filepath.Join(s.CaseRoot, in.ID)
	if err := os.MkdirAll(filepath.Join(caseDir, ".saker"), 0o755); err != nil {
		t.Fatal(err)
	}
	// Make the briefs directory uncreatable: ".saker" exists, "briefs" is a file.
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

	// Remove the blocker and retry: the ready result rides the next claim, with
	// no external action replayed.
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

// State 3: the archive succeeds, but the executor returns before producing any
// event, so receipt was never confirmed. The delivery must stay「archived」and
// the next claim redelivers the same result.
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
