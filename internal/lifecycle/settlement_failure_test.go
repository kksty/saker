package lifecycle

import (
	"database/sql"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kksty/saker/internal/executor"
	"github.com/kksty/saker/internal/model"
)

func TestUnknownRunCannotSettleIntent(t *testing.T) {
	h := newHarness(t)
	in := h.createIntent(t, "unknown completion")
	h.svc.Finish("missing", in.ID, model.RunDone, "unknown", executor.Result{}, 0)
	got, _ := h.store.GetIntent(in.ID)
	if got.Status != in.Status {
		t.Fatalf("unknown run settled intent: %s", got.Status)
	}
}

func TestSettlementFailureDoesNotPublishCompletion(t *testing.T) {
	for _, phase := range []string{"run", "intent"} {
		t.Run(phase, func(t *testing.T) {
			h := newHarness(t)
			in := h.createIntent(t, "failed settlement")
			_, run, err := h.store.StartIntentRun(in.ID, "local", "", model.Run{})
			if err != nil {
				t.Fatal(err)
			}
			db, err := sql.Open("sqlite", h.store.Path())
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			if _, err := db.Exec("CREATE TRIGGER fail_settle BEFORE UPDATE ON objects WHEN NEW.kind='" + phase + "' BEGIN SELECT RAISE(ABORT,'fixture settlement failure'); END"); err != nil {
				t.Fatal(err)
			}
			var wakes atomic.Int32
			callbacks := make(chan string, 3)
			h.svc.o.WakeDecider = func(string) { wakes.Add(1) }
			h.svc.o.AfterSettle = func(string, string, string) { callbacks <- "settled" }
			h.svc.o.AfterProviderFailure = func(string, string, string, executor.Result) { callbacks <- "provider" }
			h.svc.Finish(run.ID, in.ID, model.RunDone, "completed", executor.Result{}, 0)
			got, _ := h.store.GetIntent(in.ID)
			if got.Status != model.StatusRunning {
				t.Fatalf("failed transaction leaked intent status: %s", got.Status)
			}
			if wakes.Load() != 0 {
				t.Fatal("failed settlement published completion")
			}
			select {
			case callback := <-callbacks:
				t.Fatalf("failed settlement triggered %s", callback)
			case <-time.After(30 * time.Millisecond):
			}
			if _, err := db.Exec("DROP TRIGGER fail_settle"); err != nil {
				t.Fatal(err)
			}
			h.svc.Finish(run.ID, in.ID, model.RunDone, "retry completion", executor.Result{}, 0)
			got, _ = h.store.GetIntent(in.ID)
			if got.Status != model.StatusDone || wakes.Load() != 1 {
				t.Fatalf("settlement could not recover: status=%s wakes=%d", got.Status, wakes.Load())
			}
			seen := map[string]bool{}
			for range 2 {
				callback := waitChan(t, callbacks, "successful settlement callback")
				if seen[callback] {
					t.Fatalf("completion callback %s duplicated", callback)
				}
				seen[callback] = true
			}
		})
	}
}

func TestRunCannotSettleAnotherIntent(t *testing.T) {
	h := newHarness(t)
	owner := h.createIntent(t, "run owner")
	other := h.createIntent(t, "other intent")
	_, run, err := h.store.StartIntentRun(owner.ID, "local", "", model.Run{})
	if err != nil {
		t.Fatal(err)
	}
	h.svc.Finish(run.ID, other.ID, model.RunDone, "wrong owner", executor.Result{}, 0)
	got, _ := h.store.GetIntent(other.ID)
	current, _ := h.store.GetRun(run.ID)
	if got.Status != other.Status || current.Status != model.RunRunning {
		t.Fatal("mismatched completion changed a run or intent")
	}
}

func TestStaleFinishDoesNotRunProviderRecovery(t *testing.T) {
	h := newHarness(t)
	in := h.createIntent(t, "stale provider failure")
	_, old, err := h.store.StartIntentRun(in.ID, "local", "", model.Run{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.store.UpdateIntent(in.ID, func(i *model.Intent) { i.RunID = "replacement" }); err != nil {
		t.Fatal(err)
	}
	provider := make(chan struct{}, 1)
	h.svc.o.AfterProviderFailure = func(string, string, string, executor.Result) { provider <- struct{}{} }
	h.svc.Finish(old.ID, in.ID, model.RunFailed, "old auth error", executor.Result{}, 0)
	select {
	case <-provider:
		t.Fatal("old completion started provider recovery for a replacement")
	case <-time.After(30 * time.Millisecond):
	}
}

// danglingRow is one row of the finish settlement table, built as a crash
// leaves it: the run row is already terminal (2 minutes old), the intent still
// says running.
type danglingRow struct {
	name      string
	runStatus string
	cause     string
	exit      string
	// fixture mutates the ledger after StartIntentRun: waits, stop stamps,
	// action resolutions.
	fixture func(t *testing.T, h *harness, in model.Intent, runID string)
}

// M2: the crash sweep must land the direction exactly where finish would have:
// the mapping lives once, in SettleIntentForRun. Rows a-c of this table are the
// regressions the hand-written mirror had — a registered wait destroyed as
// done, a yielded turn mis-read as a stop, and a failure stripped of its
// reason (which would auto-redispatch after a crash).
func TestDanglingIntentsSettleLikeFinish(t *testing.T) {
	rows := []danglingRow{
		{name: "done clears the stop fields", runStatus: model.RunDone,
			fixture: func(t *testing.T, h *harness, in model.Intent, runID string) {
				if _, err := h.store.UpdateIntent(in.ID, func(i *model.Intent) {
					i.StoppedBy, i.StoppedReason = model.StopActorWatchdog, "超时 5s"
				}); err != nil {
					t.Fatal(err)
				}
			}},
		{name: "done with an open wait keeps waiting", runStatus: model.RunDone,
			fixture: func(t *testing.T, h *harness, in model.Intent, runID string) {
				registerActionWait(t, h, in.ID, runID)
			}},
		{name: "operator wait yielded turn keeps waiting", runStatus: model.RunCanceled, cause: model.CancelCauseOperatorWait,
			fixture: func(t *testing.T, h *harness, in model.Intent, runID string) {
				if _, err := h.store.RegisterOperatorWait(in.ID, runID, model.OperatorWait{Request: "login"}); err != nil {
					t.Fatal(err)
				}
			}},
		{name: "action wait yielded turn keeps waiting", runStatus: model.RunCanceled, cause: model.CancelCauseActionWait,
			fixture: func(t *testing.T, h *harness, in model.Intent, runID string) {
				registerActionWait(t, h, in.ID, runID)
			}},
		{name: "failed keeps the failure and stays pending", runStatus: model.RunFailed, exit: "拨号失败"},
		{name: "a stop stamped before the cancel parks whatever the cause says", runStatus: model.RunCanceled, cause: model.CancelCauseSteer,
			fixture: func(t *testing.T, h *harness, in model.Intent, runID string) {
				if _, err := h.store.UpdateIntent(in.ID, func(i *model.Intent) {
					i.StoppedBy, i.StoppedReason = model.StopActorOperator, "操作员停测"
				}); err != nil {
					t.Fatal(err)
				}
			}},
		{name: "watchdog cancel keeps the watchdog stamp pending", runStatus: model.RunCanceled, cause: model.CancelCauseWatchdog,
			fixture: func(t *testing.T, h *harness, in model.Intent, runID string) {
				if _, err := h.store.UpdateIntent(in.ID, func(i *model.Intent) {
					i.StoppedBy, i.StoppedReason = model.StopActorWatchdog, "守卫取消"
				}); err != nil {
					t.Fatal(err)
				}
			}},
		{name: "operator cause derives the actor and parks", runStatus: model.RunCanceled, cause: model.CancelCauseOperator},
		{name: "park cause derives the actor and parks", runStatus: model.RunCanceled, cause: model.CancelCausePark},
		{name: "worker kill cause derives the actor and parks", runStatus: model.RunCanceled, cause: model.CancelCauseWorkerKill},
		{name: "model stall settles to a watchdog-stamped pending", runStatus: model.RunCanceled, cause: model.CancelCauseModelStall},
		{name: "steer keeps the row pending and untouched", runStatus: model.RunCanceled, cause: model.CancelCauseSteer},
		{name: "restart keeps the row pending and untouched", runStatus: model.RunCanceled, cause: model.CancelCauseRestart},
		{name: "an unknown run status is recorded, never guessed", runStatus: "mystery"},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			hReap := newDanglingFixture(t, row)
			hDirect := newDanglingFixture(t, row)
			hReap.svc.ReapDanglingIntents()
			if _, err := hDirect.store.SettleIntentForRun(hDirect.intent.ID, hDirect.runID, row.runStatus, row.cause); err != nil {
				t.Fatal(err)
			}
			got, ok := hReap.store.GetIntent(hReap.intent.ID)
			if !ok {
				t.Fatal("reaped intent disappeared")
			}
			want, ok := hDirect.store.GetIntent(hDirect.intent.ID)
			if !ok {
				t.Fatal("directly settled intent disappeared")
			}
			if got.Status != want.Status || got.StoppedBy != want.StoppedBy ||
				got.StoppedReason != want.StoppedReason || got.Attempts != want.Attempts ||
				got.ParkReason != want.ParkReason || got.ParkedAt != nil && want.ParkedAt == nil || got.ParkedAt == nil && want.ParkedAt != nil {
				t.Fatalf("reaped = status:%s by:%q reason:%q attempts:%d park:%q at:%v; want status:%s by:%q reason:%q attempts:%d park:%q",
					got.Status, got.StoppedBy, got.StoppedReason, got.Attempts, got.ParkReason, got.ParkedAt != nil,
					want.Status, want.StoppedBy, want.StoppedReason, want.Attempts, want.ParkReason)
			}
			if (got.Wait == nil) != (want.Wait == nil) || (got.Wait != nil && got.Wait.WakePending != want.Wait.WakePending) {
				t.Fatalf("wait mismatch: reaped=%+v want=%+v", got.Wait, want.Wait)
			}
		})
	}
}

func newDanglingFixture(t *testing.T, row danglingRow) *harness {
	t.Helper()
	h := newHarness(t)
	h.intent = h.createIntent(t, "dangling settle")
	_, run, err := h.store.StartIntentRun(h.intent.ID, "local", "", model.Run{})
	if err != nil {
		t.Fatal(err)
	}
	if row.fixture != nil {
		row.fixture(t, h, h.intent, run.ID)
	}
	ended := time.Now().Add(-2 * time.Minute)
	if _, err := h.store.UpdateRun(run.ID, func(r *model.Run) {
		r.Status = row.runStatus
		if row.cause != "" {
			r.CancelCause = row.cause
		}
		if row.exit != "" {
			r.ExitReason = row.exit
		}
		r.EndedAt = &ended
	}); err != nil {
		t.Fatal(err)
	}
	h.runID = run.ID
	t.Cleanup(func() { _ = h.store.Close() })
	return h
}

// registerActionWait records one external action and a wait bound to it; the
// action stays unresolved so the wait is still open when the run ends.
func registerActionWait(t *testing.T, h *harness, intentID, runID string) {
	t.Helper()
	a, _, err := h.store.BeginAction(intentID, runID, "one", "operation one", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.store.RegisterWait(intentID, runID, model.Wait{Actions: []string{a.ID}}); err != nil {
		t.Fatal(err)
	}
}

// A duplicate completion used to replace the first durable verdict and time
// even when the intent itself had already settled. Diagnostics stay separate.
func TestFinishKeepsFirstRunReceipt(t *testing.T) {
	h := newHarness(t)
	in := h.createIntent(t, "duplicate completion")
	_, run, err := h.store.StartIntentRun(in.ID, "local", "", model.Run{})
	if err != nil {
		t.Fatal(err)
	}
	h.svc.Finish(run.ID, in.ID, model.RunDone, "first", executor.Result{}, 0)
	before, ok := h.store.GetRun(run.ID)
	if !ok || before.Status != model.RunDone || before.EndedAt == nil {
		t.Fatal("first completion missing")
	}
	h.svc.Finish(run.ID, in.ID, model.RunFailed, "duplicate", executor.Result{}, 0)
	after, ok := h.store.GetRun(run.ID)
	if !ok || after.Status != before.Status || after.ExitReason != before.ExitReason || after.EndedAt == nil || !after.EndedAt.Equal(*before.EndedAt) {
		t.Fatalf("replay replaced receipt: %s %s", after.Status, after.ExitReason)
	}
}

// A late concurrent writer could overwrite the run after another receipt
// settled the intent. Either winner is legal, but both rows must agree and
// callers must see a single wake, even for identical simultaneous receipts.
func TestFinishConcurrentReceiptsAgree(t *testing.T) {
	for _, second := range []string{model.RunFailed, model.RunDone} {
		t.Run(second, func(t *testing.T) {
			h := newHarness(t)
			in := h.createIntent(t, "concurrent completion")
			_, run, err := h.store.StartIntentRun(in.ID, "local", "", model.Run{})
			if err != nil {
				t.Fatal(err)
			}
			var wakes atomic.Int32
			h.svc.o.WakeDecider = func(string) { wakes.Add(1) }
			start := make(chan struct{})
			finished := make(chan struct{}, 2)
			for _, status := range []string{model.RunDone, second} {
				go func() {
					<-start
					h.svc.Finish(run.ID, in.ID, status, status, executor.Result{}, 0)
					finished <- struct{}{}
				}()
			}
			close(start)
			<-finished
			<-finished
			result, _ := h.store.GetRun(run.ID)
			settled, _ := h.store.GetIntent(in.ID)
			want := map[string]string{model.RunDone: model.StatusDone, model.RunFailed: model.StatusPending}[result.Status]
			if want == "" || settled.Status != want || result.ExitReason != result.Status || wakes.Load() != 1 {
				t.Fatalf("run=%s reason=%s intent=%s wakes=%d", result.Status, result.ExitReason, settled.Status, wakes.Load())
			}
		})
	}
}
