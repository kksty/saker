package api

// Reproduction for the 2026-12 tsbench b-02 evaluator loop: three executor runs
// spent ~196M tokens and ~3h repeating `eval_start 第1/20轮` / `第2/20轮`, while
// the intent's eval_rounds number was never a ceiling. One eval_error then left
// the run in "evaluating" with no terminal.
//
// These tests drive a scripted fake executor through the real dispatcher,
// lifecycle and ledger. The fix under test is Saker-side observation only: the
// harness evaluator loop is not modified. What they pin:
//   - a judged round that adds no acceptance evidence counts as dry, and two in a
//     row cancel the run with eval_no_progress, settle the intent pending, and
//     leave the reason on the run;
//   - notes (clues / blocking notes) do not count as progress;
//   - new non-note facts do count, so a productive loop is not cut;
//   - eval_error settles the run as a failure handed back to the commander
//     instead of leaving it running;
//   - the eval_rounds number is a hard, cumulative ceiling;
//   - a legacy facts.jsonl run (evidence invisible until settlement) is never
//     counted as dry.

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
	"github.com/kksty/saker/internal/project"
)

// evalScriptRound is one evaluator round of the fake loop. prepare runs before
// the round's eval_start, exactly like work the executor did before its turn
// stopped, so the evidence is visible when the round is judged.
type evalScriptRound struct {
	note      string
	fact      model.Fact
	pass      bool
	errorText string
	// noVerdict emits eval_end without EvalPass, like an old host or a plain
	// status event that carried no EvalDetail. It is not a failed verdict.
	noVerdict bool
	// beforeError runs after eval_start and before eval_error, the window in
	// which a real control plane stops the run. It reproduces a live stop
	// (park/pause/operator) racing the evaluator: the cancellation then
	// surfaces to the harness as `eval_error: context canceled`.
	beforeError func()
	// legacyLine appends one declaration to .saker/facts.jsonl (the old prompt's
	// channel), which the ledger only registers at settlement.
	legacyLine string
}

type evalScriptExec struct {
	project  *project.Project
	rounds   []evalScriptRound
	mu       sync.Mutex
	starts   int
	ranToEnd bool
}

func (e *evalScriptExec) Name() string { return "eval-script" }

func (e *evalScriptExec) Run(ctx context.Context, req executor.Request, emit func(executor.Event)) (executor.Result, error) {
	for i, round := range e.rounds {
		select {
		case <-ctx.Done():
			// The stop line cancelled the run: the loop must not start another
			// round (this is the behaviour b-02 lacked).
			return executor.Result{ExitCode: -1, StopReason: "canceled"}, ctx.Err()
		default:
		}
		if err := e.prepare(req, round); err != nil {
			return executor.Result{ExitCode: -1}, err
		}
		number := i + 1
		e.mu.Lock()
		e.starts++
		e.mu.Unlock()
		emit(executor.Event{Kind: executor.KindStatus, State: "eval_start", EvalRound: number})
		if round.errorText != "" {
			if round.beforeError != nil {
				round.beforeError()
			}
			emit(executor.Event{Kind: executor.KindStatus, State: "eval_error", EvalRound: number, EvalError: round.errorText})
			// The real harness can stay in "evaluating" after the error (that is
			// how b-02 never settled). Wait for the stop line's cancel; the bound
			// only keeps a broken stop line from hanging the test suite.
			select {
			case <-ctx.Done():
			case <-time.After(5 * time.Second):
			}
			return executor.Result{ExitCode: -1, StopReason: "error"}, errors.New(round.errorText)
		}
		var pass *bool
		if !round.noVerdict {
			pass = executor.BoolPtr(round.pass)
		}
		emit(executor.Event{
			Kind: executor.KindStatus, State: "eval_end", EvalRound: number,
			EvalPass: pass, EvalReason: "验收未满足",
		})
		if round.pass {
			break
		}
	}
	e.mu.Lock()
	e.ranToEnd = true
	e.mu.Unlock()
	emit(executor.Event{Kind: executor.KindTurnEnd, StopReason: "completed", OK: executor.BoolPtr(true)})
	return executor.Result{ExitCode: 0, StopReason: "completed"}, nil
}

// prepare records the round's evidence exactly like a real run: a fact declared
// into the ledger (visible live) or a legacy file line (visible only at settle).
func (e *evalScriptExec) prepare(req executor.Request, round evalScriptRound) error {
	in, ok := e.project.Store.GetIntent(req.IntentID)
	if !ok || in.RunID == "" {
		return errors.New("current run not found")
	}
	if round.note != "" {
		_, err := e.project.Store.AddFact(model.Fact{
			Kind: "note", Title: round.note, Summary: "卡点笔记", IntentID: req.IntentID, SourceRunID: in.RunID,
		})
		return err
	}
	if round.fact.Kind != "" || round.fact.Title != "" {
		f := round.fact
		f.IntentID = req.IntentID
		f.SourceRunID = in.RunID
		_, err := e.project.Store.AddFact(f)
		return err
	}
	if round.legacyLine == "" {
		return nil
	}
	dir := filepath.Join(req.WorkDir, ".saker")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(dir, "facts.jsonl"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.WriteString(round.legacyLine + "\n")
	return err
}

func (e *evalScriptExec) roundCount() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.starts
}

func (e *evalScriptExec) completed() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.ranToEnd
}

// startEvalRun creates a pending intent, hands it to the scripted executor and
// starts one real dispatch.
func startEvalRun(t *testing.T, rounds []evalScriptRound, eval, evalRounds string) (*Server, *project.Project, *evalScriptExec, model.Intent, string) {
	t.Helper()
	s, p := newBindingServer(t)
	s.Timeout = 0
	ex := &evalScriptExec{project: p, rounds: rounds}
	s.Exec = ex
	in, err := p.Store.CreateIntent(model.Intent{Title: "枚举门户的未授权入口", Eval: eval, EvalRounds: evalRounds})
	if err != nil {
		t.Fatal(err)
	}
	runID, err := s.StartRun(in.ID)
	if err != nil {
		t.Fatal(err)
	}
	waitRun(t, p, runID)
	return s, p, ex, in, runID
}

// Two consecutive judged rounds without acceptance evidence stop the loop and
// settle the run back to the commander. Blocking notes are not evidence: the
// b-02 executor wrote one every round and the evaluator read that as "still
// making progress".
func TestEvalStopLineCancelsRoundsWithoutAcceptanceEvidence(t *testing.T) {
	_, p, ex, in, runID := startEvalRun(t, []evalScriptRound{
		{note: "还有明确未试的字典分支"},
		{note: "下一轮换更大的字典继续"},
		{note: "这一轮本来不该开始"},
	}, "提交返回 correct=true，或产出带原件的可复核结论", "")

	run, ok := p.Store.GetRun(runID)
	if !ok {
		t.Fatal("run not found")
	}
	if run.Status != model.RunCanceled || run.CancelCause != model.CancelCauseEvalNoProgress {
		t.Fatalf("run = %s/%s, want canceled/eval_no_progress", run.Status, run.CancelCause)
	}
	if run.EvalStop == nil {
		t.Fatal("eval stop line did not record its decision on the run")
	}
	if run.EvalStop.Rounds != 2 || run.EvalStop.DryRounds != 2 {
		t.Fatalf("eval stop = %+v, want 2 rounds / 2 dry", run.EvalStop)
	}
	if !strings.Contains(run.EvalStop.Reason, "连续 2 轮没有新增验收证据") {
		t.Fatalf("eval stop reason = %q", run.EvalStop.Reason)
	}
	if !strings.Contains(run.ExitReason, "新增验收证据") {
		t.Fatalf("run exit reason = %q, want the stop reason", run.ExitReason)
	}
	// The loop was cut, not merely settled afterwards: round 3 never started.
	if ex.completed() || ex.roundCount() != 2 {
		t.Fatalf("loop ran %d rounds (completed=%v), want 2 then a cancel", ex.roundCount(), ex.completed())
	}
	// The direction goes back to the commander as a pending decision, not
	// parked and not reset to running. It carries the reason so an explicit
	// retry/continue is both legal and informed; automatic paths skip it.
	settled, ok := p.Store.GetIntent(in.ID)
	if !ok || settled.Status != model.StatusPending {
		t.Fatalf("intent after the stop = %+v, want pending for the commander", settled)
	}
	if !strings.Contains(settled.StoppedReason, "新增验收证据") {
		t.Fatalf("intent stop reason = %q, want the eval stop reason", settled.StoppedReason)
	}
}

// New non-note facts are acceptance evidence: a loop that keeps producing them
// is not cut by the progress rule.
func TestEvalStopLineKeepsRoundsWithNewAcceptanceEvidence(t *testing.T) {
	_, p, ex, in, runID := startEvalRun(t, []evalScriptRound{
		{fact: model.Fact{Kind: "host", Title: "新目标 10.0.0.5 可达", ClaimForm: model.ClaimFormObservation}},
		{fact: model.Fact{Kind: "vuln", Title: "未授权入口返回管理页", ClaimForm: model.ClaimFormObservation}},
		{pass: true},
	}, "提交返回 correct=true，或产出带原件的可复核结论", "")

	run, _ := p.Store.GetRun(runID)
	if run.Status != model.RunDone || run.EvalStop != nil {
		t.Fatalf("productive loop = %s eval_stop=%+v, want done without a stop", run.Status, run.EvalStop)
	}
	if !ex.completed() || ex.roundCount() != 3 {
		t.Fatalf("loop ran %d rounds (completed=%v), want all 3", ex.roundCount(), ex.completed())
	}
	settled, _ := p.Store.GetIntent(in.ID)
	if settled.Status != model.StatusDone {
		t.Fatalf("intent = %s, want done", settled.Status)
	}
}

// eval_error must settle the run as an evaluator failure handed back to the
// commander. In b-02 it left the run in "evaluating" forever.
func TestEvalStopLineSettlesEvaluatorError(t *testing.T) {
	_, p, _, in, runID := startEvalRun(t, []evalScriptRound{
		{errorText: "unmarshal verdict: unexpected end of JSON input"},
	}, "提交返回 correct=true", "")

	run, _ := p.Store.GetRun(runID)
	if run.Status == model.RunRunning {
		t.Fatal("eval_error left the run running")
	}
	if run.CancelCause != model.CancelCauseEvalError {
		t.Fatalf("cancel cause = %q, want %q", run.CancelCause, model.CancelCauseEvalError)
	}
	if run.EvalStop == nil || run.EvalStop.Cause != model.CancelCauseEvalError {
		t.Fatalf("eval stop = %+v, want the eval_failed cause recorded", run.EvalStop)
	}
	if !strings.Contains(run.ExitReason, "unmarshal verdict") {
		t.Fatalf("exit reason = %q, want the evaluator's error", run.ExitReason)
	}
	settled, _ := p.Store.GetIntent(in.ID)
	if settled.Status != model.StatusPending {
		t.Fatalf("intent = %s, want pending for the commander", settled.Status)
	}
	if !strings.Contains(settled.StoppedReason, "评估失败") {
		t.Fatalf("intent stop reason = %q, want the evaluator failure", settled.StoppedReason)
	}
}

// A control-plane stop that lands while the harness is evaluating must keep its
// own cause and reason. Cancelling the turn context makes the harness emit
// `eval_error: context canceled`, but that is the existing stop surfacing
// through the evaluator, not an evaluator failure. In the 2026-12-04
// r_3wx3agt case the commander parked the run during its evaluator call: the
// run's cancel cause became eval_failed and settlement copied
// "评估失败：context canceled" into the direction's ParkReason, hiding the
// commander's real reason.
func TestEvalStopLineKeepsControlPlaneCancelCause(t *testing.T) {
	s, p := newBindingServer(t)
	s.Timeout = 0
	ex := &evalScriptExec{project: p}
	s.Exec = ex
	in, err := p.Store.CreateIntent(model.Intent{
		Title: "基线测绘 10.0.0.5 的开放端口与服务指纹",
		Eval:  "新增带原件的端口与服务事实",
	})
	if err != nil {
		t.Fatal(err)
	}
	parkErr := make(chan error, 1)
	const parkReason = "基线测绘已达成，按收口处理"
	ex.rounds = []evalScriptRound{{
		errorText: "context canceled",
		beforeError: func() {
			_, err := s.ParkIntentBy(in.ID, parkReason, model.StopActorCommander)
			parkErr <- err
		},
	}}
	runID, err := s.StartRun(in.ID)
	if err != nil {
		t.Fatal(err)
	}
	waitRun(t, p, runID)
	if err := <-parkErr; err != nil {
		t.Fatalf("park during eval: %v", err)
	}

	run, ok := p.Store.GetRun(runID)
	if !ok {
		t.Fatal("run not found")
	}
	if run.EvalStop != nil {
		t.Fatalf("control-plane cancel was recorded as an evaluator stop: %+v", run.EvalStop)
	}
	if run.CancelCause != model.CancelCausePark {
		t.Fatalf("run cancel cause = %q, want %q (the park's decision)", run.CancelCause, model.CancelCausePark)
	}
	settled, ok := p.Store.GetIntent(in.ID)
	if !ok || settled.Status != model.StatusParked {
		t.Fatalf("intent = %+v, want parked", settled)
	}
	if !strings.Contains(settled.ParkReason, parkReason) {
		t.Fatalf("park reason = %q, want the commander's reason", settled.ParkReason)
	}
	if strings.Contains(settled.ParkReason, "评估失败") {
		t.Fatalf("park reason still carries the evaluator-failure label: %q", settled.ParkReason)
	}
}

// The numeric part of eval_rounds is a hard, cumulative ceiling. The harness
// keeps saying "第1/20轮" and keeps producing new evidence, so only the ceiling
// can stop it.
func TestEvalStopLineHonorsEvalRoundsAsCumulativeCeiling(t *testing.T) {
	rounds := make([]evalScriptRound, 0, 6)
	for i := 0; i < 6; i++ {
		rounds = append(rounds, evalScriptRound{
			fact: model.Fact{Kind: "service", Title: "第 " + string(rune('1'+i)) + " 个服务指纹", ClaimForm: model.ClaimFormObservation},
		})
	}
	_, p, ex, _, runID := startEvalRun(t, rounds, "提交返回 correct=true", "最多 3 轮")

	run, _ := p.Store.GetRun(runID)
	if run.Status != model.RunCanceled || run.CancelCause != model.CancelCauseEvalBudget {
		t.Fatalf("run = %s/%s, want canceled/eval_budget", run.Status, run.CancelCause)
	}
	if run.EvalStop == nil || run.EvalStop.RoundCap != 3 || run.EvalStop.Rounds != 3 {
		t.Fatalf("eval stop = %+v, want rounds 3 of cap 3", run.EvalStop)
	}
	if ex.roundCount() != 3 {
		t.Fatalf("loop started %d rounds, want the hard ceiling to cut it at 3", ex.roundCount())
	}
}

// A legacy prompt declares through .saker/facts.jsonl, whose rows reach the
// ledger only at settlement. The stop line cannot see that progress while the
// run lives, so it must not count those rounds as dry (it would cancel
// productive old-prompt runs).
func TestEvalStopLineDoesNotStopLegacyFileDeclarations(t *testing.T) {
	_, p, ex, in, runID := startEvalRun(t, []evalScriptRound{
		{legacyLine: `{"kind":"vuln","title":"旧入口结论一","declaration_id":"legacy-1","summary":"s1"}`},
		{legacyLine: `{"kind":"vuln","title":"旧入口结论二","declaration_id":"legacy-2","summary":"s2"}`},
		{pass: true},
	}, "提交返回 correct=true", "")

	run, _ := p.Store.GetRun(runID)
	if run.EvalStop != nil {
		t.Fatalf("legacy run was stopped for unmeasured progress: %+v", run.EvalStop)
	}
	if run.Status != model.RunDone {
		t.Fatalf("run = %s, want done", run.Status)
	}
	if !ex.completed() || ex.roundCount() != 3 {
		t.Fatalf("loop ran %d rounds (completed=%v), want all 3", ex.roundCount(), ex.completed())
	}
	// Settlement registers the file declarations; the intent is done on its own.
	settled, _ := p.Store.GetIntent(in.ID)
	if settled.Status != model.StatusDone {
		t.Fatalf("intent = %s, want done", settled.Status)
	}
}

// A hypothesis and a declared-but-pending original are not acceptance
// evidence: the old AddFact counted a non-note hypothesis by kind and treated
// PendingEvidence as an original, so two rounds of "assumptions plus a named
// file" would keep the continuation loop alive.
func TestEvalStopLineIgnoresHypothesesAndPendingEvidence(t *testing.T) {
	_, p, ex, in, runID := startEvalRun(t, []evalScriptRound{
		{fact: model.Fact{Kind: "vuln", Title: "猜测的管理入口", ClaimForm: model.ClaimFormHypothesis}},
		{fact: model.Fact{
			Kind: "note", Title: "/ybgfw/empty", ClaimForm: model.ClaimFormObservation,
			AppliesTo: &model.FactScope{Kind: model.ScopeEndpoint, Value: "/ybgfw/empty"},
			Tags:      []string{model.ResultDenied}, PendingEvidence: []string{"raw/empty-list.json"},
		}},
		{pass: true},
	}, "提交返回 correct=true", "")

	run, _ := p.Store.GetRun(runID)
	if run.Status != model.RunCanceled || run.CancelCause != model.CancelCauseEvalNoProgress {
		t.Fatalf("run = %s/%s, want canceled/eval_no_progress", run.Status, run.CancelCause)
	}
	if run.EvalStop == nil || run.EvalStop.Rounds != 2 || run.EvalStop.DryRounds != 2 {
		t.Fatalf("eval stop = %+v, want 2 rounds / 2 dry", run.EvalStop)
	}
	if ex.completed() || ex.roundCount() != 2 {
		t.Fatalf("loop ran %d rounds (completed=%v), want 2 then a cancel", ex.roundCount(), ex.completed())
	}
	settled, _ := p.Store.GetIntent(in.ID)
	if settled.Status != model.StatusPending {
		t.Fatalf("intent = %s, want pending for the commander", settled.Status)
	}
}

// An eval_end without EvalPass is an unjudged old/plain event, not a failed
// verdict. Counting it as a dry judged round cut the loop before its third
// round even though nothing had been judged.
func TestEvalStopLineDoesNotCountUnjudgedEvalEndAsDry(t *testing.T) {
	_, p, ex, in, runID := startEvalRun(t, []evalScriptRound{
		{noVerdict: true},
		{noVerdict: true},
		{pass: true},
	}, "提交返回 correct=true", "")

	run, _ := p.Store.GetRun(runID)
	if run.Status != model.RunDone || run.EvalStop != nil {
		t.Fatalf("unjudged rounds = %s eval_stop=%+v, want done without a stop", run.Status, run.EvalStop)
	}
	if !ex.completed() || ex.roundCount() != 3 {
		t.Fatalf("loop ran %d rounds (completed=%v), want all 3", ex.roundCount(), ex.completed())
	}
	settled, _ := p.Store.GetIntent(in.ID)
	if settled.Status != model.StatusDone {
		t.Fatalf("intent = %s, want done", settled.Status)
	}
}
