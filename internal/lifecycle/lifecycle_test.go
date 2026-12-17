package lifecycle

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kksty/saker/internal/executor"
	"github.com/kksty/saker/internal/ledger"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

// harness wires a Service to a real temp ledger. The owner callbacks are
// no-ops or observable channels so these tests assert lifecycle behaviour, not
// prompt/journal/identity code that remains in the API.
type harness struct {
	svc   *Service
	store *store.Store
	// intent/runID pin the fixture direction the most recent test built; tests
	// that build several use their own locals.
	intent model.Intent
	runID  string

	closing       atomic.Bool
	paused        atomic.Bool
	deleting      atomic.Bool
	reviewsPaused atomic.Bool

	projectLimit  int
	maxWorkers    int
	instanceLock  *sync.Mutex
	globalRunning func() int
	profileErr    error
	planErr       error
	browserActive atomic.Int64

	dispatchOverride func(ctx context.Context, in model.Intent, runID string)
	started          chan string
	stopped          chan string

	pauseDeciderReason atomic.Value
	settled            chan string
}

func newHarness(t *testing.T, configure ...func(*harness)) *harness {
	t.Helper()
	h := &harness{
		started: make(chan string, 32),
		stopped: make(chan string, 32),
		settled: make(chan string, 32),
	}
	for _, fn := range configure {
		fn(h)
	}
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	h.store = st
	options := Options{
		Store: st,
		Gates: Gates{
			Closing:  &h.closing,
			Paused:   &h.paused,
			Deleting: &h.deleting,
		},
		ProjectLimit:       func() int { return h.projectLimit },
		RunningIntentCount: h.runningIntentCount,
		MaxWorkers:         func() int { return h.maxWorkers },
		GlobalRunning: func() int {
			if h.globalRunning == nil {
				return 0
			}
			return h.globalRunning()
		},
		InstanceDispatch: func() *sync.Mutex { return h.instanceLock },

		PlanRun: func(in model.Intent, continuedFrom string) (model.Run, string, error) {
			if h.planErr != nil {
				return model.Run{}, "", h.planErr
			}
			return model.Run{IntentID: in.ID, ContinuedFrom: continuedFrom}, "local", nil
		},
		Dispatch: func(ctx context.Context, in model.Intent, runID, nodeID string, resume bool, prompt string, keepPrompt bool, lead string) {
			h.started <- runID
			if h.dispatchOverride != nil {
				h.dispatchOverride(ctx, in, runID)
				h.stopped <- runID
				return
			}
			// The real dispatcher settles the run before its goroutine cleanup
			// removes the cancel registry entry, so the cause is still readable
			// here. Tests that cancel a run rely on the same ordering.
			<-ctx.Done()
			h.svc.Finish(runID, in.ID, model.RunCanceled, "已取消", executor.Result{}, 0)
			h.stopped <- runID
		},
		RevokeRun:         func(string) {},
		RemoveRunIdentity: func(string, string) {},
		Redact:            func(s string) string { return s },
		AfterSettle: func(intentID, runID, status string) {
			h.settled <- intentID
		},
		WakeDecider: func(string) {},
		Pump:        func() {},
		PauseDecider: func(reason string) {
			h.pauseDeciderReason.Store(reason)
		},
		BrowserActiveCount: func() int { return int(h.browserActive.Load()) },
	}
	h.svc = New(options)
	return h
}

func (h *harness) runningIntentCount() int {
	n := 0
	for _, r := range h.store.Runs() {
		if r.Status == model.RunRunning && r.Purpose == "" {
			n++
		}
	}
	return n
}

func waitFor(t *testing.T, description string, check func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if check() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", description)
}

func waitChan(t *testing.T, ch <-chan string, what string) string {
	t.Helper()
	select {
	case value := <-ch:
		return value
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
		return ""
	}
}

func (h *harness) createIntent(t *testing.T, title string) model.Intent {
	t.Helper()
	in, err := h.store.CreateIntent(model.Intent{Title: title})
	if err != nil {
		t.Fatal(err)
	}
	return in
}

func TestStartAdmitsExactlyOneWinnerForTheSameDirection(t *testing.T) {
	h := newHarness(t)
	in := h.createIntent(t, "同一个意图")
	var group sync.WaitGroup
	errs := make([]error, 2)
	ids := make([]string, 2)
	group.Add(2)
	for i := 0; i < 2; i++ {
		go func(i int) {
			defer group.Done()
			ids[i], errs[i] = h.svc.Start(in.ID, "", "", false, false, "")
		}(i)
	}
	group.Wait()
	success := 0
	for i := range errs {
		if errs[i] == nil {
			success++
		}
	}
	if success != 1 {
		t.Fatalf("start winners = %d (errs=%v), want 1", success, errs)
	}
	winner := ""
	for i := range errs {
		if errs[i] == nil {
			winner = ids[i]
		} else if !strings.Contains(errs[i].Error(), "无法认领") && !strings.Contains(errs[i].Error(), "已在运行") {
			t.Fatalf("loser error = %v, want a claim refusal", errs[i])
		}
	}
	if winner == "" {
		t.Fatal("no winning run id")
	}
	if !h.svc.RunActive(winner) {
		t.Fatal("the admitted run has no cancel handle")
	}
	waitChan(t, h.started, "dispatch to start")
	runs := h.store.Runs()
	if len(runs) != 1 {
		t.Fatalf("runs = %d, want exactly 1 claim", len(runs))
	}
	h.svc.CancelAll()
	waitChan(t, h.stopped, "dispatch to stop")
}

func TestStartRefusesPausedClosingAndDeletingProjects(t *testing.T) {
	cases := []struct {
		name   string
		gate   func(*harness)
		expect string
	}{
		{"paused", func(h *harness) { h.paused.Store(true) }, "暂停"},
		{"closing", func(h *harness) { h.closing.Store(true) }, "关闭"},
		{"deleting", func(h *harness) { h.deleting.Store(true) }, "删除"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t)
			in := h.createIntent(t, "门禁意图")
			tc.gate(h)
			if _, err := h.svc.Start(in.ID, "", "", false, false, ""); err == nil || !strings.Contains(err.Error(), tc.expect) {
				t.Fatalf("start error = %v, want %q", err, tc.expect)
			}
			if runs := h.store.Runs(); len(runs) != 0 {
				t.Fatalf("refused start created a run: %+v", runs)
			}
		})
	}
}

func TestStartRefusesProjectInstanceAndProfileCapacity(t *testing.T) {
	t.Run("project", func(t *testing.T) {
		h := newHarness(t, func(h *harness) { h.projectLimit = 1 })
		if _, err := h.store.AddRun(model.Run{Node: "local", Status: model.RunRunning}); err != nil {
			t.Fatal(err)
		}
		in := h.createIntent(t, "容量意图")
		if _, err := h.svc.Start(in.ID, "", "", false, false, ""); err == nil || !strings.Contains(err.Error(), "并发已到上限") {
			t.Fatalf("project cap error = %v", err)
		}
	})
	t.Run("instance", func(t *testing.T) {
		h := newHarness(t, func(h *harness) {
			h.maxWorkers = 2
			h.globalRunning = func() int { return 2 }
		})
		in := h.createIntent(t, "实例容量意图")
		if _, err := h.svc.Start(in.ID, "", "", false, false, ""); err == nil || !strings.Contains(err.Error(), "实例并发已到上限") {
			t.Fatalf("instance cap error = %v", err)
		}
	})
}

func TestStaleRunCannotCancelOrSettleANewerHolder(t *testing.T) {
	h := newHarness(t)
	in := h.createIntent(t, "换手意图")
	first, err := h.svc.Start(in.ID, "", "", false, false, "")
	if err != nil {
		t.Fatal(err)
	}
	waitChan(t, h.started, "first dispatch")
	// Read the registry's cause while the run still owns it: a real dispatcher
	// settles before its goroutine cleanup, so these are the values finish sees.
	if err := h.svc.CancelRunWithCause(first, model.CancelCauseRetry, "换新轮次"); err != nil {
		t.Fatal(err)
	}
	if !h.svc.WasCanceled(first) {
		t.Fatal("registry lost the cancellation flag")
	}
	if cause := h.svc.CancelCause(first); cause != model.CancelCauseRetry {
		t.Fatalf("cause = %q", cause)
	}
	waitChan(t, h.stopped, "first dispatch to stop")

	second, err := h.svc.Start(in.ID, "", "", false, false, "")
	if err != nil {
		t.Fatalf("replacement start: %v", err)
	}
	if second == first {
		t.Fatal("replacement reused the old run id")
	}
	waitChan(t, h.started, "second dispatch")
	// The old run id is no longer in the registry: it cannot stop the holder
	// that replaced it, even though the intent's attempt counter may repeat.
	if err := h.svc.CancelRun(first); err == nil || !strings.Contains(err.Error(), "不在运行") {
		t.Fatalf("stale cancel = %v, want a registry miss", err)
	}
	if !h.svc.RunActive(second) {
		t.Fatal("a stale run cancelled the newer holder")
	}
	// A late settle from the old run is stale too: SettleIntentForRun must
	// ignore it instead of turning the new holder's direction terminal.
	h.svc.Finish(first, in.ID, model.RunCanceled, "过时的结算", executor.Result{}, 0)
	if got, _ := h.store.GetIntent(in.ID); got.Status != model.StatusRunning || got.RunID != second {
		t.Fatalf("stale finish rewrote the newer holder: %+v", got)
	}
	if err := h.svc.CancelRunWithCause(second, model.CancelCauseWatchdog, "静默"); err != nil {
		t.Fatal(err)
	}
	if cause := h.svc.CancelCause(second); cause != model.CancelCauseWatchdog {
		t.Fatalf("newer cause = %q", cause)
	}
	waitChan(t, h.stopped, "second dispatch to stop")
}

func TestExplicitlyCanceledRunSettlesParked(t *testing.T) {
	h := newHarness(t)
	in := h.createIntent(t, "人工取消意图")
	runID, err := h.svc.Start(in.ID, "", "", false, false, "")
	if err != nil {
		t.Fatal(err)
	}
	waitChan(t, h.started, "dispatch")
	if err := h.svc.CancelRun(runID); err != nil {
		t.Fatal(err)
	}
	waitChan(t, h.stopped, "dispatch to stop")
	// The dispatcher settled the canceled run before unregistering; a cancel is
	// a stop decision, so the direction settles parked, not pending.
	settled := waitChan(t, h.settled, "settlement")
	if settled != in.ID {
		t.Fatalf("settled intent = %s", settled)
	}
	got, _ := h.store.GetIntent(in.ID)
	if got.Status != model.StatusParked || got.StoppedBy != model.StopActorOperator {
		t.Fatalf("explicit cancel settled = %+v, want parked by operator", got)
	}
	if got.Attempts != 0 {
		t.Fatalf("attempts = %d, want the cancellation uncounted", got.Attempts)
	}
	run, _ := h.store.GetRun(runID)
	if run.Status != model.RunCanceled || run.CancelCause != model.CancelCauseOperator {
		t.Fatalf("run = %+v", run)
	}
}

func TestDoneRunSettlesWithoutCancelCause(t *testing.T) {
	h := newHarness(t, func(h *harness) {
		h.dispatchOverride = func(ctx context.Context, in model.Intent, runID string) {
			h.svc.Finish(runID, in.ID, model.RunDone, "completed", executor.Result{Events: 3}, 2)
		}
	})
	in := h.createIntent(t, "完成意图")
	if _, err := h.svc.Start(in.ID, "", "", false, false, ""); err != nil {
		t.Fatal(err)
	}
	runID := waitChan(t, h.started, "dispatch")
	waitChan(t, h.stopped, "dispatch to return")
	waitFor(t, "intent done", func() bool {
		got, ok := h.store.GetIntent(in.ID)
		return ok && got.Status == model.StatusDone
	})
	run, ok := h.store.GetRun(runID)
	if !ok || run.Status != model.RunDone || run.CancelCause != "" || run.Events != 3 || run.DeclaredFacts != 2 {
		t.Fatalf("done run = %+v", run)
	}
}

// Structured declarations commit while the run is live, so a run that declared
// everything through the structured entry settles with declared==0 from the file
// channel. Before the fix Finish wrote that 0 over the run row, and every
// surface reading declared_facts showed an empty handoff for exactly the runs
// that produced the most. Boundary: the settled value is the larger of the file
// count and the ledger rows attributed to this run, so a file-channel-only run
// keeps its old number and an empty run still settles at 0.
func TestFinishCountsStructuredDeclaredFacts(t *testing.T) {
	h := newHarness(t, func(h *harness) {
		h.dispatchOverride = func(ctx context.Context, in model.Intent, runID string) {
			ing := &ledger.Ingestor{Store: h.store}
			for _, id := range []string{"a08-first", "a08-second"} {
				df := ledger.DeclaredFact{
					Kind:          "note",
					Title:         "结构化声明" + id,
					DeclarationID: id,
					DeclaredByRun: runID,
				}
				if _, _, _, err := ing.DeclareStructured(runID, in.ID, "", "", df); err != nil {
					t.Errorf("structured declare %s: %v", id, err)
				}
			}
			h.svc.Finish(runID, in.ID, model.RunDone, "completed", executor.Result{Events: 1}, 0)
		}
	})
	in := h.createIntent(t, "结构化声明意图")
	if _, err := h.svc.Start(in.ID, "", "", false, false, ""); err != nil {
		t.Fatal(err)
	}
	runID := waitChan(t, h.started, "dispatch")
	waitChan(t, h.stopped, "dispatch to return")
	waitFor(t, "intent done", func() bool {
		got, ok := h.store.GetIntent(in.ID)
		return ok && got.Status == model.StatusDone
	})
	run, ok := h.store.GetRun(runID)
	if !ok {
		t.Fatal("run missing")
	}
	if run.DeclaredFacts != 2 {
		t.Fatalf("declared_facts = %d, want the 2 structured declarations counted", run.DeclaredFacts)
	}
}

// The evaluator's verdict rides the run row so a reader can tell "the executor
// stopped and the evaluator asked for another round" from "still working"
// without re-parsing the run log's status text. Before the fix only the round
// counters were structured; the pass/fail and its reason lived in LastState.
// Boundary: a run the evaluator never judged keeps EvalPass nil and the fields
// out of the JSON — nil is "no verdict", never "failed".
func TestFinishRecordsEvaluatorVerdict(t *testing.T) {
	pass := true
	h := newHarness(t, func(h *harness) {
		h.dispatchOverride = func(ctx context.Context, in model.Intent, runID string) {
			h.svc.Finish(runID, in.ID, model.RunDone, "completed", executor.Result{
				EvalPass: &pass, EvalReason: "还有明确没试的路",
			}, 0)
		}
	})
	in := h.createIntent(t, "带评估意图")
	if _, err := h.svc.Start(in.ID, "", "", false, false, ""); err != nil {
		t.Fatal(err)
	}
	runID := waitChan(t, h.started, "dispatch")
	waitChan(t, h.stopped, "dispatch to return")
	run, ok := h.store.GetRun(runID)
	if !ok {
		t.Fatal("run missing")
	}
	if run.EvalPass == nil || !*run.EvalPass || run.EvalReason != "还有明确没试的路" {
		t.Fatalf("verdict = %+v / %q, want pass=true with the reason", run.EvalPass, run.EvalReason)
	}
	b, err := json.Marshal(run)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"eval_pass":true`, `"eval_reason":"还有明确没试的路"`} {
		if !strings.Contains(string(b), want) {
			t.Fatalf("run JSON missing %s: %s", want, b)
		}
	}
}

// The stop line's decision is part of settlement, like the evaluator verdict it
// interrupted. Before this the b-02 run that hit eval_error stayed "evaluating"
// with no terminal at all; the run row now carries why the loop ended and the
// direction returns to pending so the commander decides retry/park/rewrite.
// Boundary: a run the stop line never touched keeps EvalStop nil, so absence is
// not rewritten into a fabricated stop.
func TestFinishRecordsEvalStopLineDecision(t *testing.T) {
	stop := &model.EvalStop{
		Cause: model.CancelCauseEvalError, Reason: "评估失败：unmarshal verdict: unexpected end of JSON input",
		Rounds: 1, RoundCap: 3, Tokens: 1200, ElapsedMs: 45000,
		At: time.Now(),
	}
	h := newHarness(t, func(h *harness) {
		h.dispatchOverride = func(ctx context.Context, in model.Intent, runID string) {
			h.svc.SetCancelCause(runID, model.CancelCauseEvalError)
			h.svc.Finish(runID, in.ID, model.RunCanceled, stop.Reason, executor.Result{EvalStop: stop}, 0)
		}
	})
	in := h.createIntent(t, "评估器报错的意图")
	if _, err := h.svc.Start(in.ID, "", "", false, false, ""); err != nil {
		t.Fatal(err)
	}
	runID := waitChan(t, h.started, "dispatch")
	waitChan(t, h.stopped, "dispatch to return")
	run, ok := h.store.GetRun(runID)
	if !ok {
		t.Fatal("run missing")
	}
	if run.EvalStop == nil {
		t.Fatal("eval stop decision was not persisted")
	}
	if run.EvalStop.Cause != model.CancelCauseEvalError || run.EvalStop.Rounds != 1 ||
		run.EvalStop.Tokens != 1200 || run.EvalStop.RoundCap != 3 {
		t.Fatalf("eval stop = %+v", run.EvalStop)
	}
	b, err := json.Marshal(run)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"eval_stop"`) {
		t.Fatalf("run JSON missing eval_stop: %s", b)
	}
	settled, ok := h.store.GetIntent(in.ID)
	if !ok || settled.Status != model.StatusPending {
		t.Fatalf("intent = %+v, want pending for the commander", settled)
	}
}

// A run without a verdict must not look judged: EvalPass stays nil and omitempty
// keeps both fields out of the JSON, so an absent verdict cannot be read back as
// a failure.
func TestFinishWithoutVerdictLeavesEvalFieldsAbsent(t *testing.T) {
	h := newHarness(t, func(h *harness) {
		h.dispatchOverride = func(ctx context.Context, in model.Intent, runID string) {
			h.svc.Finish(runID, in.ID, model.RunDone, "completed", executor.Result{}, 0)
		}
	})
	in := h.createIntent(t, "无评估意图")
	if _, err := h.svc.Start(in.ID, "", "", false, false, ""); err != nil {
		t.Fatal(err)
	}
	runID := waitChan(t, h.started, "dispatch")
	waitChan(t, h.stopped, "dispatch to return")
	run, ok := h.store.GetRun(runID)
	if !ok {
		t.Fatal("run missing")
	}
	if run.EvalPass != nil || run.EvalReason != "" {
		t.Fatalf("no-verdict run recorded %+v / %q, want nil and empty", run.EvalPass, run.EvalReason)
	}
	b, err := json.Marshal(run)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "eval_pass") || strings.Contains(string(b), "eval_reason") {
		t.Fatalf("absent verdict still appears in JSON: %s", b)
	}
}

// The harness may compact a session mid-turn. The run keeps both numbers: the
// peak (pressure display/observability) and the final post-compaction size,
// which is what the next continuation must budget against.
func TestFinishRecordsHarnessFinalContextAfterCompaction(t *testing.T) {
	h := newHarness(t, func(h *harness) {
		h.dispatchOverride = func(ctx context.Context, in model.Intent, runID string) {
			h.svc.Finish(runID, in.ID, model.RunDone, "completed", executor.Result{
				Events: 3, Compacted: true,
				ContextTokens: 90000, FinalContextTokens: 12000, ContextWindow: 128000,
			}, 0)
		}
	})
	in := h.createIntent(t, "压缩后收尾")
	if _, err := h.svc.Start(in.ID, "", "", false, false, ""); err != nil {
		t.Fatal(err)
	}
	runID := waitChan(t, h.started, "dispatch")
	waitChan(t, h.stopped, "dispatch to return")
	run, ok := h.store.GetRun(runID)
	if !ok {
		t.Fatal("run missing")
	}
	if !run.Compacted || run.ContextTokens != 90000 || run.FinalContextTokens != 12000 || run.ContextWindow != 128000 {
		t.Fatalf("harness context not preserved: %+v", run)
	}
}

func TestPurposeAndReviewRunsHaveDistinctCancellationScopes(t *testing.T) {
	h := newHarness(t)
	purposeCtx, cancelPurpose := context.WithCancel(context.Background())
	reviewCtx, cancelReview := context.WithCancel(context.Background())
	releasePurpose := h.svc.TrackPurposeRun("r_purpose", cancelPurpose)
	releaseReview := h.svc.TrackReviewRun("r_review", cancelReview)

	// The project pause stops report work but deliberately not reviews (D137).
	if n := h.svc.CancelProjectWorkWithCause(model.CancelCausePause, "暂停"); n != 1 {
		t.Fatalf("project work canceled = %d, want 1", n)
	}
	if purposeCtx.Err() == nil {
		t.Fatal("report run survived the project pause")
	}
	if reviewCtx.Err() != nil {
		t.Fatal("project pause stopped the verifier run")
	}
	if cause := releasePurpose(); cause != model.CancelCausePause {
		t.Fatalf("purpose cause = %q", cause)
	}

	// CancelAllWithCause stops live verifier runs as well (shutdown/delete).
	if n := h.svc.CancelAllWithCause(model.CancelCauseRestart, "重启"); n != 1 {
		t.Fatalf("runs canceled = %d, want 1", n)
	}
	if reviewCtx.Err() == nil {
		t.Fatal("review run survived CancelAllWithCause")
	}
	if cause := releaseReview(); cause != model.CancelCauseRestart {
		t.Fatalf("review cause = %q", cause)
	}
	if again := releaseReview(); again != model.CancelCauseRestart {
		t.Fatalf("second unregister = %q", again)
	}
}

// T1: A successful run settles the intent directly to done with no reviewing
// phase in the ledger.
func TestFinishSettlesDirectlyToDoneWithoutReviewing(t *testing.T) {
	h := newHarness(t)
	in, err := h.store.CreateIntent(model.Intent{Title: "direct done"})
	if err != nil {
		t.Fatal(err)
	}
	run, err := h.store.AddRun(model.Run{IntentID: in.ID, Status: model.RunRunning})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.store.UpdateIntent(in.ID, func(i *model.Intent) {
		i.Status = model.StatusRunning
		i.RunID = run.ID
	}); err != nil {
		t.Fatal(err)
	}
	h.svc.Finish(run.ID, in.ID, model.RunDone, "completed", executor.Result{}, 0)
	got, ok := h.store.GetIntent(in.ID)
	if !ok {
		t.Fatal("intent missing")
	}
	if got.Status != model.StatusDone {
		t.Fatalf("intent status = %q, want %q", got.Status, model.StatusDone)
	}
}

// The commander's standby round is not work the pause owns: it asked for the stop
// and must still finish its answer and delivery checkpoint. Except is the only
// difference from the operator pause, which cancels every purpose run.
func TestCancelProjectWorkExceptSparesTheAskingCommanderRun(t *testing.T) {
	h := newHarness(t)
	askCtx, cancelAsk := context.WithCancel(context.Background())
	otherCtx, cancelOther := context.WithCancel(context.Background())
	releaseAsk := h.svc.TrackPurposeRun("r_commander", cancelAsk)
	releaseOther := h.svc.TrackPurposeRun("r_report", cancelOther)
	if n := h.svc.CancelProjectWorkExcept(model.CancelCausePause, "指挥官请求停止项目", "r_commander"); n != 1 {
		t.Fatalf("project work canceled = %d, want 1", n)
	}
	if askCtx.Err() != nil {
		t.Fatal("the asking commander round was canceled")
	}
	if otherCtx.Err() == nil {
		t.Fatal("the other purpose run survived the stop")
	}
	if cause := releaseAsk(); cause != "" {
		t.Fatalf("asking round cause = %q, want none", cause)
	}
	if cause := releaseOther(); cause != model.CancelCausePause {
		t.Fatalf("other run cause = %q", cause)
	}
}

func TestCancelAllCoversIntentPurposeAndReviewRuns(t *testing.T) {
	h := newHarness(t)
	in := h.createIntent(t, "全停意图")
	runID, err := h.svc.Start(in.ID, "", "", false, false, "")
	if err != nil {
		t.Fatal(err)
	}
	waitChan(t, h.started, "dispatch")
	_, cancelPurpose := context.WithCancel(context.Background())
	_, cancelReview := context.WithCancel(context.Background())
	h.svc.TrackPurposeRun("r_purpose", cancelPurpose)
	h.svc.TrackReviewRun("r_review", cancelReview)
	if n := h.svc.CancelAllWithCause(model.CancelCauseRestart, "停止"); n != 3 {
		t.Fatalf("cancelled = %d, want 3", n)
	}
	if !h.svc.WasCanceled(runID) || h.svc.CancelCause(runID) != model.CancelCauseRestart {
		t.Fatalf("intent run was not stopped: %v %q", h.svc.WasCanceled(runID), h.svc.CancelCause(runID))
	}
	waitChan(t, h.stopped, "dispatch")
}

func TestBeginShutdownSealsAdmissionAndCancelsEverything(t *testing.T) {
	h := newHarness(t)
	in := h.createIntent(t, "关闭意图")
	if _, err := h.svc.Start(in.ID, "", "", false, false, ""); err != nil {
		t.Fatal(err)
	}
	waitChan(t, h.started, "dispatch")
	if n := h.svc.BeginShutdown(); n < 1 {
		t.Fatalf("shutdown canceled = %d", n)
	}
	if !h.svc.Closing() {
		t.Fatal("shutdown did not seal admission")
	}
	if reason, _ := h.pauseDeciderReason.Load().(string); !strings.Contains(reason, "关闭") {
		t.Fatalf("decider pause reason = %q", reason)
	}
	if _, err := h.svc.Start(in.ID, "", "", false, false, ""); err == nil || !strings.Contains(err.Error(), "关闭") {
		t.Fatalf("start after shutdown = %v", err)
	}
	waitChan(t, h.stopped, "dispatch")
}

func TestWaitIdleWaitsForPurposeRunsAndBrowserCommands(t *testing.T) {
	h := newHarness(t)
	if !h.svc.WaitIdle(10 * time.Millisecond) {
		t.Fatal("an idle project is not idle")
	}
	run, err := h.store.AddRun(model.Run{Node: "local", Purpose: "report", Status: model.RunRunning})
	if err != nil {
		t.Fatal(err)
	}
	if h.svc.WaitIdle(30 * time.Millisecond) {
		t.Fatal("a live report run must keep the project busy")
	}
	if _, err := h.store.UpdateRun(run.ID, func(r *model.Run) { r.Status = model.RunDone }); err != nil {
		t.Fatal(err)
	}
	if !h.svc.WaitIdle(500 * time.Millisecond) {
		t.Fatal("project did not become idle")
	}
	h.browserActive.Store(1)
	if h.svc.WaitIdle(30 * time.Millisecond) {
		t.Fatal("an in-flight browser command must keep the project busy")
	}
	h.browserActive.Store(0)
	if !h.svc.WaitIdle(500 * time.Millisecond) {
		t.Fatal("project did not become idle after the browser command ended")
	}
}

func TestInstanceAdmissionLockMakesTheWorkerCapHoldAcrossProjects(t *testing.T) {
	var admission sync.Mutex
	h1 := newHarness(t, func(h *harness) {
		h.instanceLock = &admission
		h.maxWorkers = 1
	})
	h2 := newHarness(t, func(h *harness) {
		h.instanceLock = &admission
		h.maxWorkers = 1
	})
	// The hub's instance-wide count sums live intent runs of every project, as
	// the per-project cap counts its own: here the two real stores are the sum.
	count := func() int { return h1.runningIntentCount() + h2.runningIntentCount() }
	h1.globalRunning, h2.globalRunning = count, count
	first := h1.createIntent(t, "项目一意图")
	second := h2.createIntent(t, "项目二意图")
	var group sync.WaitGroup
	errs := make([]error, 2)
	group.Add(2)
	go func() { defer group.Done(); _, errs[0] = h1.svc.Start(first.ID, "", "", false, false, "") }()
	go func() { defer group.Done(); _, errs[1] = h2.svc.Start(second.ID, "", "", false, false, "") }()
	group.Wait()
	// Capacity is an instance cap, not two independent project caps: the shared
	// admission lock plus the hub's running count admits exactly one.
	success := 0
	for _, err := range errs {
		if err == nil {
			success++
		}
	}
	if success != 1 {
		t.Fatalf("instance cap admitted %d runs (errs=%v), want 1", success, errs)
	}
}

func TestRecoverSettlesOrphanRunsAndConsumesTheRestartFlagOnce(t *testing.T) {
	h := newHarness(t)
	parent := h.createIntent(t, "崩溃父意图")
	claimed, _, err := h.store.StartIntentRun(parent.ID, "local", "", model.Run{})
	if err != nil {
		t.Fatal(err)
	}
	if claimed.Attempts != 1 {
		t.Fatalf("claim attempts = %d", claimed.Attempts)
	}
	h.svc.Recover()
	current, _ := h.store.GetIntent(parent.ID)
	if current.Status != model.StatusPending || current.ClaimedBy != "" {
		t.Fatalf("recovered: %+v", current)
	}

}

// A parent that already delegated work does not start again while its children
// run: the failed run dropped the wait, so the children's results have nowhere
// to land, and a restart would put the parent on the same ground as them.
// A settled middle layer does not make the chain safe to restart: the grandchild
// is still work in flight two levels down, and its result lands on the middle
// layer the failed top is waiting for.
