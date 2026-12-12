package decider

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/retrieval"
)

func TestFailedGlobalCallRetainsEventsAndBacksOffAutomaticCalls(t *testing.T) {
	s := newStore(t)
	_, _ = s.AddGoal(model.Goal{Statement: "goal"})
	r := NewRunner(s, nil, "")
	r.ModelName = "fixture"
	calls := 0
	r.Commander = func(context.Context, string, bool) (RoundResult, error) {
		calls++
		return RoundResult{}, errors.New("API unavailable")
	}
	before := s.CommanderAttention().DeliveredThrough
	d := r.Run(context.Background(), "operator", true)
	if d == nil || d.Error == "" || d.AttentionDelivered {
		t.Fatal("failure was marked delivered")
	}
	if s.CommanderAttention().DeliveredThrough != before {
		t.Fatal("failed API consumed events")
	}
	if r.Run(context.Background(), "fact", false) != nil || calls != 1 {
		t.Fatal("failure storm bypassed recovery backoff")
	}
	r.Pause()
	if r.Run(context.Background(), "operator", true) != nil {
		t.Fatal("forced call bypassed pause")
	}
	r.Resume()
	r.Commander = func(context.Context, string, bool) (RoundResult, error) {
		calls++
		d, _ := s.PendingDelivery("commander")
		return RoundResult{}, s.AcknowledgeDelivery("commander", d.ID)
	}
	if got := r.Run(context.Background(), "operator", true); got == nil || !got.AttentionDelivered || calls != 2 {
		t.Fatal("recovery did not consume original demand")
	}
}

func TestPauseDuringSuccessfulTransportDoesNotConsumeEvents(t *testing.T) {
	s := newStore(t)
	_, _ = s.AddGoal(model.Goal{Statement: "goal"})
	r := NewRunner(s, nil, "")
	r.ModelName = "fixture"
	r.Commander = func(context.Context, string, bool) (RoundResult, error) { r.Pause(); return RoundResult{}, nil }
	d := r.Run(context.Background(), "operator", true)
	if d == nil || d.AttentionDelivered || s.CommanderAttention().DeliveredThrough != 0 {
		t.Fatal("pause consumed pending events")
	}
	ctx, err := retrieval.WorkingContext(s, "commander")
	if err != nil || ctx.DeliveryID == "" {
		t.Fatal("pause lost pending input")
	}
}

func TestEventArrivingDuringRoundRemainsForNextGlobalDecision(t *testing.T) {
	s := newStore(t)
	_, _ = s.AddGoal(model.Goal{Statement: "first"})
	r := NewRunner(s, nil, "")
	r.ModelName = "fixture"
	r.Commander = func(context.Context, string, bool) (RoundResult, error) {
		d, _ := s.PendingDelivery("commander")
		if err := s.AcknowledgeDelivery("commander", d.ID); err != nil {
			return RoundResult{}, err
		}
		_, err := s.AddGoal(model.Goal{Statement: "arrived during round"})
		return RoundResult{}, err
	}
	if d := r.Run(context.Background(), "operator", true); d == nil || !d.AttentionDelivered {
		t.Fatal("first delivery failed")
	}
	if len(s.CommanderAttention().Reasons) == 0 {
		t.Fatal("round consumed an event it did not receive")
	}
}

func TestRestartedRunnerFindsPendingGlobalEventAfterAPIError(t *testing.T) {
	s := newStore(t)
	_, _ = s.AddGoal(model.Goal{Statement: "goal"})
	r := NewRunner(s, nil, "")
	r.ModelName = "fixture"
	r.Commander = func(context.Context, string, bool) (RoundResult, error) {
		return RoundResult{}, errors.New("API unavailable")
	}
	r.Run(context.Background(), "operator", true)
	next := NewRunner(s, nil, "")
	next.ModelName = "fixture"
	next.Heartbeat = time.Millisecond
	next.Commander = func(context.Context, string, bool) (RoundResult, error) {
		d, _ := s.PendingDelivery("commander")
		return RoundResult{}, s.AcknowledgeDelivery("commander", d.ID)
	}
	if d := next.Run(context.Background(), "heartbeat", false); d == nil || !d.AttentionDelivered {
		t.Fatal("runner restart lost durable demand")
	}
}

// A pending direction with nobody running is queued work: no executor is left
// to start it, so the commander is the one who decides. A direction someone
// stopped carries the actor on the row — a decision already made — and must not
// spend a round.
func TestNeedsAttentionForQueuedWorkNotForStopped(t *testing.T) {
	st := newStore(t)
	r := NewRunner(st, nil, "")

	failed, err := st.CreateIntent(model.Intent{Title: "上一轮失败"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpdateIntent(failed.ID, func(i *model.Intent) {
		i.StoppedReason = "运行失败：传输"
	}); err != nil {
		t.Fatal(err)
	}
	if !r.needsAttention() {
		t.Fatal("queued work with nothing running must wake the commander")
	}

	if _, err := st.UpdateIntent(failed.ID, func(i *model.Intent) {
		i.StoppedBy = model.StopActorWatchdog
	}); err != nil {
		t.Fatal(err)
	}
	if r.needsAttention() {
		t.Fatal("a watchdog-stopped direction is a decision already made; it must not wake the commander")
	}

	if _, err := st.CreateIntent(model.Intent{Title: "排队中的方向"}); err != nil {
		t.Fatal(err)
	}
	if !r.needsAttention() {
		t.Fatal("queued work must wake the commander")
	}
}

// A project with no goals has nothing open once its last run ends: the
// direction's own transitions are local and there is no contract target left to
// judge (a queued direction or an open goal would raise
// project_idle_open_work). The decider must return without spending a model
// call, instead of buying a round on every run completion.
//
// Boundary: this is the no-goal shape. An open goal with the same run end does
// ask once — TestIdleProjectWithAnOpenGoalAsksForOneRound.
func TestRunWithoutGlobalReasonsAfterARunEndsDoesNotCallTheModel(t *testing.T) {
	st := newStore(t)
	in, err := st.CreateIntent(model.Intent{Title: "刚跑完的意图"})
	if err != nil {
		t.Fatal(err)
	}
	_, run, err := st.StartIntentRun(in.ID, "local", "", model.Run{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpdateRun(run.ID, func(r *model.Run) {
		r.Status = model.RunDone
		ended := time.Now()
		r.EndedAt = &ended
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
		return RoundResult{}, nil
	}
	if d := r.Run(context.Background(), "run", false); d != nil {
		t.Fatalf("a finished run bought a round: %+v", d)
	}
	if calls != 0 {
		t.Fatalf("commander calls = %d, want 0", calls)
	}
}

// M1: queued work with nobody running is the round's input. Before this change
// the store raised unowned_result for the failure; the reason is now the queue
// itself, and the round must still reach the model with its failure detail.
func TestRunReachesTheModelForQueuedWork(t *testing.T) {
	st := newStore(t)
	in, err := st.CreateIntent(model.Intent{Title: "上一轮失败的方向"})
	if err != nil {
		t.Fatal(err)
	}
	run, err := st.AddRun(model.Run{IntentID: in.ID, Node: "local"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpdateRun(run.ID, func(r *model.Run) {
		r.Status = model.RunFailed
		r.ExitReason = "拨号失败"
		ended := time.Now()
		r.EndedAt = &ended
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SettleIntentForRun(in.ID, run.ID, model.RunFailed); err != nil {
		t.Fatal(err)
	}

	r := NewRunner(st, nil, "")
	r.ModelName, r.Debounce, r.Heartbeat = "fixture", time.Millisecond, time.Hour
	calls := 0
	var prompts []string
	r.Commander = func(_ context.Context, p string, _ bool) (RoundResult, error) {
		calls++
		prompts = append(prompts, p)
		return RoundResult{}, nil
	}
	if d := r.Run(context.Background(), "fact", false); d == nil {
		t.Fatalf("the round was refused for queued work; activity=%+v", r.Status().Activity)
	}
	if calls != 1 {
		t.Fatalf("commander calls = %d, want 1", calls)
	}
	last := r.Status().LastAttention
	found := false
	for _, a := range last {
		if a.Code == "project_idle_open_work" && strings.Contains(a.Detail, "拨号失败") {
			found = true
		}
	}
	if !found {
		t.Fatalf("the round's attention lost the queue or its failure: %+v", last)
	}
}
