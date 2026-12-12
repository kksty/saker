package decider

// A project that goes idle with unfinished work is a global judgement, even when
// nothing is queued.
//
// Before this change the only intent-side reason was queued work. When the last
// run ended and the executor had registered no next step, the settlement was a
// local intent change: it raised nothing, the round returned without a model
// call, and the project stopped until the operator woke it — although the
// commander's contract hands it exactly this state. The reason is still tied to
// the window that holds the intent change, so one idle episode asks once.

import (
	"context"
	"testing"
	"time"

	"github.com/kksty/saker/internal/model"
)

// The last run of a project with an unmet goal ends: one model round, then
// silence until the ledger moves. Boundary: the goal is open and nothing is
// queued, so the reason cannot come from the queue.
func TestIdleProjectWithAnOpenGoalAsksForOneRound(t *testing.T) {
	st := newStore(t)
	if _, err := st.AddGoal(model.Goal{Statement: "拿到初始立足点"}); err != nil {
		t.Fatal(err)
	}
	in, err := st.CreateIntent(model.Intent{Title: "执行者收口的一步"})
	if err != nil {
		t.Fatal(err)
	}
	_, run, err := st.StartIntentRun(in.ID, "local", "", model.Run{})
	if err != nil {
		t.Fatal(err)
	}
	// A previous round already consumed the registration and start window.
	if err := st.AdvanceCommanderAttention(st.CommanderAttention().Through); err != nil {
		t.Fatal(err)
	}
	ended := time.Now()
	if _, err := st.UpdateRun(run.ID, func(x *model.Run) {
		x.Status = model.RunDone
		x.EndedAt = &ended
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SettleIntentForRun(in.ID, run.ID, model.RunDone); err != nil {
		t.Fatal(err)
	}

	r := NewRunner(st, nil, "")
	r.ModelName = "fixture"
	calls := 0
	r.Commander = func(context.Context, string, bool) (RoundResult, error) {
		calls++
		return ackCommanderDelivery(st)
	}
	if d := r.Run(context.Background(), "heartbeat", false); d == nil || d.Error != "" || calls != 1 {
		t.Fatalf("idle project with an open goal did not reach the model: calls=%d round=%+v activity=%+v",
			calls, d, r.Status().Activity)
	}
	// The window is consumed with the round; the unchanged ledger asks nothing.
	if d := r.Run(context.Background(), "heartbeat", false); d != nil || calls != 1 {
		t.Fatalf("a heartbeat re-asked an already-answered idle project: calls=%d round=%+v", calls, d)
	}
}

// While another direction is still running the project is not idle: one run
// ending must not ask for a round on its own. Boundary: the reason is about the
// project having no running or waiting direction at all.
func TestRunEndWhileAnotherDirectionRunsDoesNotAsk(t *testing.T) {
	st := newStore(t)
	if _, err := st.AddGoal(model.Goal{Statement: "拿到初始立足点"}); err != nil {
		t.Fatal(err)
	}
	first, err := st.CreateIntent(model.Intent{Title: "先结束的一步"})
	if err != nil {
		t.Fatal(err)
	}
	second, err := st.CreateIntent(model.Intent{Title: "还在跑的一步"})
	if err != nil {
		t.Fatal(err)
	}
	_, run, err := st.StartIntentRun(first.ID, "local", "", model.Run{})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.StartIntentRun(second.ID, "local", "", model.Run{}); err != nil {
		t.Fatal(err)
	}
	if err := st.AdvanceCommanderAttention(st.CommanderAttention().Through); err != nil {
		t.Fatal(err)
	}
	ended := time.Now()
	if _, err := st.UpdateRun(run.ID, func(x *model.Run) {
		x.Status = model.RunDone
		x.EndedAt = &ended
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SettleIntentForRun(first.ID, run.ID, model.RunDone); err != nil {
		t.Fatal(err)
	}

	r := NewRunner(st, nil, "")
	r.ModelName = "fixture"
	calls := 0
	r.Commander = func(context.Context, string, bool) (RoundResult, error) {
		calls++
		return ackCommanderDelivery(st)
	}
	if d := r.Run(context.Background(), "heartbeat", false); d != nil || calls != 0 {
		t.Fatalf("a run ending while another direction runs bought a round: calls=%d round=%+v", calls, d)
	}
}

// Every goal is met: the run end leaves nothing to judge, so no round. This is
// the other half of the third acceptance shape (a project with no goals at all
// is covered by TestRunWithoutGlobalReasonsAfterARunEndsDoesNotCallTheModel).
func TestRunEndWithEveryGoalMetDoesNotAsk(t *testing.T) {
	st := newStore(t)
	goal, err := st.AddGoal(model.Goal{Statement: "拿到初始立足点"})
	if err != nil {
		t.Fatal(err)
	}
	ev, err := st.AddEvidence(model.Evidence{URI: "fixture.txt"})
	if err != nil {
		t.Fatal(err)
	}
	completeGoal(t, st, goal.ID, ev.ID)

	in, err := st.CreateIntent(model.Intent{Title: "收口的最后一步"})
	if err != nil {
		t.Fatal(err)
	}
	_, run, err := st.StartIntentRun(in.ID, "local", "", model.Run{})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.AdvanceCommanderAttention(st.CommanderAttention().Through); err != nil {
		t.Fatal(err)
	}
	ended := time.Now()
	if _, err := st.UpdateRun(run.ID, func(x *model.Run) {
		x.Status = model.RunDone
		x.EndedAt = &ended
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SettleIntentForRun(in.ID, run.ID, model.RunDone); err != nil {
		t.Fatal(err)
	}

	r := NewRunner(st, nil, "")
	r.ModelName = "fixture"
	calls := 0
	r.Commander = func(context.Context, string, bool) (RoundResult, error) {
		calls++
		return ackCommanderDelivery(st)
	}
	if d := r.Run(context.Background(), "heartbeat", false); d != nil || calls != 0 {
		t.Fatalf("a finished project bought a round at its last run end: calls=%d round=%+v", calls, d)
	}
}
