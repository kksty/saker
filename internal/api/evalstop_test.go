package api

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kksty/saker/internal/aop/traffic"
	"github.com/kksty/saker/internal/executor"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/project"
)

type evalScriptRound struct {
	note        string
	fact        model.Fact
	pass        bool
	errorText   string
	noVerdict   bool
	beforeError func()
	legacyLine  string
	childURL    string
	childTokens int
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
		if round.childURL != "" {
			emit(executor.Event{
				Kind: "http", SessionID: "child-1", ParentSessionID: "sess-parent", NativeEventID: "child-flow-" + string(rune('0'+number)),
				NativeFlow: &traffic.Flow{
					Id: "child-flow-" + string(rune('0'+number)), Complete: true,
					Request:  &traffic.HttpRequest{Method: "GET", Url: round.childURL},
					Response: &traffic.HttpResponse{StatusCode: 200},
				},
			})
		}
		if round.childTokens > 0 {
			emit(executor.Event{
				Kind: executor.KindUsage, SessionID: "child-1", ParentSessionID: "sess-parent",
				Tokens: round.childTokens, InputTokens: round.childTokens,
			})
		}
		if round.errorText != "" {
			if round.beforeError != nil {
				round.beforeError()
			}
			emit(executor.Event{Kind: executor.KindStatus, State: "eval_error", EvalRound: number, EvalError: round.errorText})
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
		if len(f.EvidenceIDs) > 0 {
			ev, evErr := e.project.Store.AddEvidence(model.Evidence{
				IntentID: req.IntentID,
				URI:      req.IntentID + "/" + f.EvidenceIDs[0] + ".txt",
				Name:     f.EvidenceIDs[0] + ".txt",
			})
			if evErr != nil {
				return evErr
			}
			f.EvidenceIDs = []string{ev.ID}
		}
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
	if ex.completed() || ex.roundCount() != 2 {
		t.Fatalf("loop ran %d rounds (completed=%v), want 2 then a cancel", ex.roundCount(), ex.completed())
	}
	settled, ok := p.Store.GetIntent(in.ID)
	if !ok || settled.Status != model.StatusPending {
		t.Fatalf("intent after the stop = %+v, want pending for the commander", settled)
	}
	if !strings.Contains(settled.StoppedReason, "新增验收证据") {
		t.Fatalf("intent stop reason = %q, want the eval stop reason", settled.StoppedReason)
	}
}

func TestEvalStopLineKeepsRoundsWithNewAcceptanceEvidence(t *testing.T) {
	_, p, ex, in, runID := startEvalRun(t, []evalScriptRound{
		{fact: model.Fact{Kind: "host", Title: "新目标 10.0.0.5 可达", ClaimForm: model.ClaimFormObservation, EvidenceIDs: []string{"e_host"}}},
		{fact: model.Fact{Kind: "vuln", Title: "未授权入口返回管理页", ClaimForm: model.ClaimFormObservation, EvidenceIDs: []string{"e_vuln"}}},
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

func TestEvalRoundsTextIsNotAControlPlaneHardCeiling(t *testing.T) {
	rounds := make([]evalScriptRound, 0, 6)
	for i := 0; i < 6; i++ {
		rounds = append(rounds, evalScriptRound{
			fact: model.Fact{Kind: "service", Title: fmt.Sprintf("10.0.0.5:%d", 4000+i), ClaimForm: model.ClaimFormObservation, EvidenceIDs: []string{"e_service"}},
		})
	}
	_, p, ex, _, runID := startEvalRun(t, rounds, "提交返回 correct=true", "最多 3 轮")

	run, _ := p.Store.GetRun(runID)
	if run.Status != model.RunDone || run.EvalStop != nil {
		t.Fatalf("run = %s eval_stop=%+v, want done when the harness reports no ceiling", run.Status, run.EvalStop)
	}
	if ex.roundCount() != 6 {
		t.Fatalf("loop started %d rounds, want all 6 when only control-plane text says 3", ex.roundCount())
	}
}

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
	settled, _ := p.Store.GetIntent(in.ID)
	if settled.Status != model.StatusDone {
		t.Fatalf("intent = %s, want done", settled.Status)
	}
}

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

func TestEvalStopLineCountsChildTargetAccessAsProgress(t *testing.T) {
	_, p, ex, in, runID := startEvalRun(t, []evalScriptRound{
		{childURL: "https://10.0.0.6:8443/"},
		{childURL: "https://10.0.0.7:8443/"},
		{pass: true},
	}, "提交返回 correct=true", "")

	run, _ := p.Store.GetRun(runID)
	if run.Status != model.RunDone || run.EvalStop != nil {
		t.Fatalf("child-only target access = %s eval_stop=%+v, want a completed run without a stop", run.Status, run.EvalStop)
	}
	if !ex.completed() || ex.roundCount() != 3 {
		t.Fatalf("loop ran %d rounds (completed=%v), want all 3", ex.roundCount(), ex.completed())
	}
	settled, _ := p.Store.GetIntent(in.ID)
	if settled.Status != model.StatusDone {
		t.Fatalf("intent = %s, want done", settled.Status)
	}
}

func TestEvalStopLineCountsChildUsageTokens(t *testing.T) {
	_, p, _, _, runID := startEvalRun(t, []evalScriptRound{
		{childTokens: 77},
		{},
	}, "提交返回 correct=true", "")

	run, _ := p.Store.GetRun(runID)
	if run.EvalStop == nil {
		t.Fatal("two child-only dry rounds did not stop the run")
	}
	if run.EvalStop.Tokens != 77 {
		t.Fatalf("eval stop tokens = %d, want child usage 77 included", run.EvalStop.Tokens)
	}
}
