package api

import (
	"context"
	"testing"
	"time"

	"github.com/kksty/saker/internal/executor"
	"github.com/kksty/saker/internal/model"
)

// evalAttribExec reports a turn whose final usage already includes the
// evaluator, plus the evaluator's route hash and round. It is the contract the
// harness exposes: one turn total, evaluator attribution as metadata.
type evalAttribExec struct{}

func (evalAttribExec) Name() string { return "eval-attrib" }

func (evalAttribExec) Run(_ context.Context, _ executor.Request, emit func(executor.Event)) (executor.Result, error) {
	emit(executor.Event{Kind: executor.KindSession, SessionID: "sess-eval", Text: "model"})
	emit(executor.Event{Kind: executor.KindStatus, State: "eval_end", EvalRound: 2, EvalMaxRounds: 3, EvalPass: executor.BoolPtr(true)})
	emit(executor.Event{Kind: executor.KindTurnEnd, SessionID: "sess-eval", StopReason: "completed",
		Tokens: 1160, InputTokens: 1050, OutputTokens: 110, UsageRequests: 2, EvalModelHash: 42,
		OK: executor.BoolPtr(true)})
	return executor.Result{
		ExitCode: 0, StopReason: "completed",
		Tokens: 1160, InputTokens: 1050, OutputTokens: 110, UsageRequests: 2, UsageKnown: true,
		UsageSource:   executor.UsageFromTurnFinal,
		EvalModelHash: 42, EvalRounds: 2, EvalMaxRounds: 3,
	}, nil
}

// The evaluator's tokens are inside the turn's final usage. The run row must
// record that provenance and the evaluator route, and the project roll-up must
// count the 1160 once in the executor bucket — never as judge spend and never a
// second time from the evaluator status.
func TestUsageBreakdownCountsEvaluatorInsideTheTurnOnce(t *testing.T) {
	s, p := newBindingServer(t)
	s.Exec = evalAttribExec{}
	in, err := p.Store.CreateIntent(model.Intent{Title: "评估器归因"})
	if err != nil {
		t.Fatal(err)
	}
	runID, err := s.StartRun(in.ID)
	if err != nil {
		t.Fatal(err)
	}
	waitRun(t, p, runID)
	run, ok := p.Store.GetRun(runID)
	if !ok {
		t.Fatal("run missing")
	}
	if run.UsageSource != executor.UsageFromTurnFinal {
		t.Fatalf("usage source = %q, want turn_final", run.UsageSource)
	}
	if run.EvalModelHash != 42 || run.EvalRounds != 2 || run.EvalMaxRounds != 3 {
		t.Fatalf("evaluator attribution = hash %d rounds %d/%d", run.EvalModelHash, run.EvalRounds, run.EvalMaxRounds)
	}
	if run.Tokens != 1160 || run.Usage.TotalTokens != 1160 || !run.Usage.Known {
		t.Fatalf("run usage = %+v tokens=%d", run.Usage, run.Tokens)
	}
	got := s.projectUsageBreakdown()
	if total := mustBucketInt(t, "executor.total", got.Executor.Total); total != 1160 {
		t.Fatalf("executor total = %d, want the turn total once", total)
	}
	if calls := mustBucketInt(t, "executor.calls", got.Executor.Calls); calls != 2 {
		t.Fatalf("executor calls = %d", calls)
	}
	if got.Judge.Total.Total != nil || got.Judge.JEV.Total != nil || got.Judge.LLM.Total != nil {
		t.Fatalf("evaluator usage leaked into the judge bucket: %+v", got.Judge)
	}
	if got.All.Total != nil {
		t.Fatalf("all was published without a judge lane: %+v", got.All)
	}
}

// The project roll-up reads the run's final turn summary, which the durable
// projection updates when a late child terminal arrives. Replaying the same
// late events must not change the project total: the terminal is counted once.
func TestUsageBreakdownCountsLateTurnTerminalOnce(t *testing.T) {
	f := newObservationFixture(t, openChildObservation(), 5720,
		model.Usage{TotalTokens: 5720, Requests: 1, Known: true})
	f.hub.pages = []observationPage{{
		after: "c0",
		events: []observationDelivery{
			{cursor: "c1", event: observationJSON(t, childUsageEvent(t, "ev-usage", "child-1", "child-turn", 6))},
			{cursor: "c2", event: observationJSON(t, childSessionEnd(t, "ev-end", "child-1"))},
		},
	}}
	go f.server.observeRun(f.run.ID)
	run := f.waitObservation(t)

	got := f.server.projectUsageBreakdown()
	if total := mustBucketInt(t, "executor.total", got.Executor.Total); total != 5726 {
		t.Fatalf("project total = %d, want 5726 after the late terminal", total)
	}
	if direct := summarizeUsage([]model.Run{run}); direct.TotalTokens != 5726 {
		t.Fatalf("intent usage total = %d", direct.TotalTokens)
	}

	// Replay the same page from the settle cursor. Applied identities skip both
	// events, so the totals must stay put.
	if _, err := f.server.Store.UpdateRun(f.run.ID, func(r *model.Run) {
		if r.Observation != nil {
			r.Observation.Cursor = "c0"
			r.Observation.Complete = false
		}
	}); err != nil {
		t.Fatal(err)
	}
	go f.server.observeRun(f.run.ID)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		replayed, ok := f.server.Store.GetRun(f.run.ID)
		if ok && replayed.Observation != nil && replayed.Observation.Complete {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	replayed, _ := f.server.Store.GetRun(f.run.ID)
	if replayed.Tokens != 5726 || replayed.ChildUsage == nil || replayed.ChildUsage.Tokens != 11 {
		t.Fatalf("replayed projection changed the total: tokens=%d child=%+v", replayed.Tokens, replayed.ChildUsage)
	}
}
