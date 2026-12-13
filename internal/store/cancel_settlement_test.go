package store

import (
	"testing"

	"github.com/kksty/saker/internal/model"
)

// TestSettleIntentForRunTable walks the settlement table: every run outcome and
// cancel cause maps to exactly one intent state, stop-actor and stop-reason
// shape. A regression here silently reopens stopped directions or parks work
// nobody decided against, so each row is its own case.
func TestSettleIntentForRunTable(t *testing.T) {
	stamp := func(by, reason string) func(*model.Intent) {
		return func(i *model.Intent) { i.StoppedBy, i.StoppedReason = by, reason }
	}
	for _, tc := range []struct {
		name       string
		runStatus  string
		cause      string
		preStamps  func(*model.Intent)
		wantStatus string
		wantBy     string
		wantReason string // exact match, "" = must be empty, "*" = non-empty
	}{
		{
			// The stop was decided before the run ended (operator stop, kill
			// worker); the cancel cause itself may say anything.
			name:      "canceled with a pre-written stop parks whatever the cause says",
			runStatus: model.RunCanceled, cause: model.CancelCauseSteer,
			preStamps:  stamp(model.StopActorOperator, "操作员停测"),
			wantStatus: model.StatusParked, wantBy: model.StopActorOperator, wantReason: "操作员停测",
		},
		{
			// S2 rule: a watchdog stamp is a liveness stop, not a decision —
			// the row stays pending with the fields as written, whatever
			// cause the run carries.
			name:      "a watchdog stamp keeps the row pending whatever the cause says",
			runStatus: model.RunCanceled, cause: model.CancelCauseSteer,
			preStamps:  stamp(model.StopActorWatchdog, "超时 5s"),
			wantStatus: model.StatusPending, wantBy: model.StopActorWatchdog, wantReason: "超时 5s",
		},
		{
			name:      "operator cause derives the actor and parks",
			runStatus: model.RunCanceled, cause: model.CancelCauseOperator,
			wantStatus: model.StatusParked, wantBy: model.StopActorOperator, wantReason: "",
		},
		{
			name:      "park cause derives the actor and parks",
			runStatus: model.RunCanceled, cause: model.CancelCausePark,
			wantStatus: model.StatusParked, wantBy: model.StopActorOperator, wantReason: "",
		},
		{
			name:      "worker_kill cause derives the actor and parks",
			runStatus: model.RunCanceled, cause: model.CancelCauseWorkerKill,
			wantStatus: model.StatusParked, wantBy: model.StopActorOperator, wantReason: "",
		},
		{
			name:      "model_stall settles to a watchdog-stamped pending",
			runStatus: model.RunCanceled, cause: model.CancelCauseModelStall,
			wantStatus: model.StatusPending, wantBy: model.StopActorWatchdog, wantReason: "*",
		},
		{
			name:      "steer keeps the row pending and untouched",
			runStatus: model.RunCanceled, cause: model.CancelCauseSteer,
			wantStatus: model.StatusPending, wantBy: "", wantReason: "",
		},
		{
			name:      "pause keeps the row pending and untouched",
			runStatus: model.RunCanceled, cause: model.CancelCausePause,
			wantStatus: model.StatusPending, wantBy: "", wantReason: "",
		},
		{
			name:      "restart keeps the row pending and untouched",
			runStatus: model.RunCanceled, cause: model.CancelCauseRestart,
			wantStatus: model.StatusPending, wantBy: "", wantReason: "",
		},
		{
			// The timeout / idle-reap paths stamp watchdog before cancelling;
			// only an explicit retry may clear it.
			name:      "watchdog cancel keeps a pre-written watchdog stamp pending",
			runStatus: model.RunCanceled, cause: model.CancelCauseWatchdog,
			preStamps:  stamp(model.StopActorWatchdog, "守卫取消"),
			wantStatus: model.StatusPending, wantBy: model.StopActorWatchdog, wantReason: "守卫取消",
		},
		{
			name:      "handoff cause keeps the row pending and untouched",
			runStatus: model.RunCanceled, cause: model.CancelCauseHandoff,
			wantStatus: model.StatusPending, wantBy: "", wantReason: "",
		},
		{
			// Nobody decided to stop the direction; the failure is recorded and
			// the commander or operator decides what happens next.
			name:       "a failed run returns the direction to pending with the failure recorded",
			runStatus:  model.RunFailed,
			wantStatus: model.StatusPending, wantBy: "", wantReason: "*",
		},
		{
			name:       "an unknown run status is recorded, never guessed",
			runStatus:  "mystery",
			wantStatus: model.StatusPending, wantBy: "", wantReason: "运行状态未知：mystery",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := open(t)
			defer s.Close()
			in, err := s.CreateIntent(model.Intent{Title: "settle table"})
			if err != nil {
				t.Fatal(err)
			}
			_, run, err := s.StartIntentRun(in.ID, "local", "", model.Run{})
			if err != nil {
				t.Fatal(err)
			}
			if tc.runStatus == model.RunFailed {
				// The exit reason lives on the run row; settlement quotes it.
				if _, err := s.UpdateRun(run.ID, func(r *model.Run) { r.ExitReason = "拨号失败" }); err != nil {
					t.Fatal(err)
				}
			}
			if tc.preStamps != nil {
				if _, err := s.UpdateIntent(in.ID, tc.preStamps); err != nil {
					t.Fatal(err)
				}
			}
			out, err := s.SettleIntentForRun(in.ID, run.ID, tc.runStatus, tc.cause)
			if err != nil {
				t.Fatal(err)
			}
			got, _ := s.GetIntent(in.ID)
			if out.Status != tc.wantStatus || got.Status != tc.wantStatus {
				t.Fatalf("status = %s (outcome %s), want %s", got.Status, out.Status, tc.wantStatus)
			}
			if got.StoppedBy != tc.wantBy {
				t.Fatalf("stopped_by = %q, want %q", got.StoppedBy, tc.wantBy)
			}
			switch tc.wantReason {
			case "":
				if got.StoppedReason != "" {
					t.Fatalf("stopped_reason = %q, want empty", got.StoppedReason)
				}
			case "*":
				if got.StoppedReason == "" {
					t.Fatalf("stopped_reason empty, want non-empty")
				}
			default:
				if got.StoppedReason != tc.wantReason {
					t.Fatalf("stopped_reason = %q, want %q", got.StoppedReason, tc.wantReason)
				}
			}
			if got.Wait != nil {
				t.Fatalf("wait left attached after a terminal settlement")
			}
			if tc.runStatus == model.RunCanceled && got.Attempts != 0 {
				t.Fatalf("a canceled run must not spend the attempt; attempts=%d", got.Attempts)
			}
			if tc.runStatus == model.RunFailed && got.StoppedReason != "运行失败：拨号失败" {
				t.Fatalf("failed run must quote the exit reason; got %q", got.StoppedReason)
			}
		})
	}
}

// TestSettleIntentForRunDoneCoversStopFields: a direction that runs to done
// after a stale watchdog stamp is finished work, not a stopped one.
func TestSettleIntentForRunDoneCoversStopFields(t *testing.T) {
	s := open(t)
	defer s.Close()
	in, err := s.CreateIntent(model.Intent{Title: "done covers"})
	if err != nil {
		t.Fatal(err)
	}
	_, run, err := s.StartIntentRun(in.ID, "local", "", model.Run{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateIntent(in.ID, func(i *model.Intent) {
		i.StoppedBy, i.StoppedReason = model.StopActorWatchdog, "超时 5s"
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SettleIntentForRun(in.ID, run.ID, model.RunDone); err != nil {
		t.Fatal(err)
	}
	got, _ := s.GetIntent(in.ID)
	if got.Status != model.StatusDone || got.StoppedBy != "" || got.StoppedReason != "" {
		t.Fatalf("done with a stale stop: status=%s by=%q reason=%q", got.Status, got.StoppedBy, got.StoppedReason)
	}
}

// TestSettleIntentForRunHandoffKeepsPending: the replacement owner, not the old
// run's finish, decides the next state.
func TestSettleIntentForRunHandoffKeepsPending(t *testing.T) {
	s := open(t)
	defer s.Close()
	in, err := s.CreateIntent(model.Intent{Title: "handoff settle"})
	if err != nil {
		t.Fatal(err)
	}
	_, run, err := s.StartIntentRun(in.ID, "local", "", model.Run{})
	if err != nil {
		t.Fatal(err)
	}
	// The gate reads the dispatch archive a real run leaves behind.
	if _, err := s.UpdateRun(run.ID, func(r *model.Run) { r.BriefPath = ".saker/briefs/" + run.ID + ".md" }); err != nil {
		t.Fatal(err)
	}
	if _, err := s.BeginHandoff(in.ID, 0); err != nil {
		t.Fatal(err)
	}
	out, err := s.SettleIntentForRun(in.ID, run.ID, model.RunCanceled, model.CancelCauseHandoff)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := s.GetIntent(in.ID)
	if out.Status != model.StatusPending || got.Status != model.StatusPending {
		t.Fatalf("handoff settle = %s/%s, want pending", out.Status, got.Status)
	}
	if got.ClaimedBy != "" || got.HandoffOperation == "" {
		t.Fatalf("handoff settle must clear the claim and keep the operation: %+v", got)
	}
	if got.StoppedBy != "" || got.StoppedReason != "" {
		t.Fatalf("handoff settle must not stamp a stop: %+v", got)
	}
	if got.Attempts != 0 {
		t.Fatalf("canceled handoff run must not spend the attempt; attempts=%d", got.Attempts)
	}
}

// TestSettleIntentForRunDoneWaits covers the RunDone rows of the table: a run
// finishing with an open wait leaves the direction waiting; the same shape
// arriving as an action_wait cancel with the receipt already recorded settles
// to pending with the wake pending.
func TestSettleIntentForRunDoneWaits(t *testing.T) {
	s := open(t)
	defer s.Close()
	in, err := s.CreateIntent(model.Intent{Title: "parent"})
	if err != nil {
		t.Fatal(err)
	}
	_, run, err := s.StartIntentRun(in.ID, "local", "", model.Run{})
	if err != nil {
		t.Fatal(err)
	}
	a, _, err := s.BeginAction(in.ID, run.ID, "one", "operation one", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.RegisterWait(in.ID, run.ID, model.Wait{Actions: []string{a.ID}}); err != nil {
		t.Fatal(err)
	}
	// No receipt yet: finishing the run yields the direction, it does not close it.
	if _, err := s.SettleIntentForRun(in.ID, run.ID, model.RunDone); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.GetIntent(in.ID); got.Status != model.StatusWaiting {
		t.Fatalf("open wait settled to %s, want waiting", got.Status)
	}
	// The receipt arrives; the canceled run settles through the yielded-turn
	// path and the wait satisfies with the wake pending.
	if _, err := s.ResolveAction(a.ID, 1, model.ActionCompleted, "done", "", ""); err != nil {
		t.Fatal(err)
	}
	out, err := s.SettleIntentForRun(in.ID, run.ID, model.RunCanceled, model.CancelCauseActionWait)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := s.GetIntent(in.ID)
	if out.Status != model.StatusPending || got.Status != model.StatusPending || !out.Wake {
		t.Fatalf("satisfied wait = %s/%s wake=%v, want pending+wake", out.Status, got.Status, out.Wake)
	}
	if got.Wait == nil || !got.Wait.WakePending {
		t.Fatalf("wake pending not recorded: %+v", got.Wait)
	}
	if got.StoppedBy != "" || got.StoppedReason != "" {
		t.Fatalf("a satisfied wait must not stamp a stop: %+v", got)
	}
}

// A park decision can land while a handoff is still stopping the old run. The
// park is the later decision, so settlement must park instead of handing the
// pending row back to the replacement owner. Before this, every cancel carrying
// a HandoffOperation settled to pending, so the old handoff request could claim
// and clear the park (docs/03 §5.4, interleaved ordering).
//
// The row here keeps the token on purpose: that is the shape a stop writer that
// does not own the token (worker kill, or a park written by the older code)
// leaves behind. The API's own park drops the token in the same write.
func TestSettleParkDecisionBeatsHandoffOperation(t *testing.T) {
	s := open(t)
	defer s.Close()
	in, err := s.CreateIntent(model.Intent{Title: "交接与停放交错"})
	if err != nil {
		t.Fatal(err)
	}
	_, run, err := s.StartIntentRun(in.ID, "local", "", model.Run{})
	if err != nil {
		t.Fatal(err)
	}
	archiveRun(t, s, run.ID)
	if _, err := s.BeginHandoff(in.ID, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateIntent(in.ID, func(i *model.Intent) {
		i.StoppedBy, i.StoppedReason = model.StopActorOperator, "操作员叫停：先不接班"
	}); err != nil {
		t.Fatal(err)
	}
	out, err := s.SettleIntentForRun(in.ID, run.ID, model.RunCanceled, model.CancelCauseHandoff)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := s.GetIntent(in.ID)
	if out.Status != model.StatusParked || got.Status != model.StatusParked {
		t.Fatalf("park decision lost to the handoff token: out=%s status=%s", out.Status, got.Status)
	}
	if got.ParkReason != "操作员叫停：先不接班" || got.StoppedBy != model.StopActorOperator || got.ParkedAt == nil {
		t.Fatalf("park decision not recorded: %+v", got)
	}
	if got.HandoffOperation != "" {
		t.Fatalf("settlement kept the stale handoff token %q", got.HandoffOperation)
	}
	if got.Attempts != 0 {
		t.Fatalf("a canceled run must not spend the attempt; attempts=%d", got.Attempts)
	}
	// The replacement owner cannot claim the parked direction afterwards.
	if _, _, err := s.StartIntentRun(in.ID, "local", "whatever", model.Run{}); err == nil {
		t.Fatal("a token-bearing claim started a parked direction")
	}
}
