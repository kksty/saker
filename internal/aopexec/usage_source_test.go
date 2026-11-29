package aopexec

import (
	"testing"

	pb "github.com/kksty/saker/internal/aop/pb"
	"github.com/kksty/saker/internal/executor"
)

// A turn's final usage is the harness's own summary and already includes the
// evaluator's tokens. Saker must record that provenance and the evaluator route
// without adding the evaluator again: a status verdict after the turn terminal
// must not change a single token.
func TestTurnUsageRecordsEvaluatorAttributionAndSource(t *testing.T) {
	var res executor.Result

	usage := event(&pb.Event{Payload: &pb.Event_Usage{Usage: &pb.TokenUsage{
		TotalTokens: 1100, InputTokens: 1000, OutputTokens: 100,
		Detail: map[string]uint64{"requests": 1},
	}}})
	absorb(&res, usage)
	if res.UsageSource != executor.UsageFromObservedCalls {
		t.Fatalf("usage source after a call = %q, want observed_calls", res.UsageSource)
	}

	ended := event(&pb.Event{Payload: &pb.Event_TurnEnded{TurnEnded: &pb.TurnEnded{
		StopReason: "completed",
		Usage: &pb.TokenUsage{
			TotalTokens: 1160, InputTokens: 1050, OutputTokens: 110,
			Detail: map[string]uint64{"requests": 2, "eval_model_hash": 42},
		},
	}}})
	absorb(&res, ended)
	if res.UsageSource != executor.UsageFromTurnFinal {
		t.Fatalf("usage source after the turn terminal = %q, want turn_final", res.UsageSource)
	}
	if res.Tokens != 1160 || res.InputTokens != 1050 || res.OutputTokens != 110 || res.UsageRequests != 2 {
		t.Fatalf("turn terminal usage = %+v", res)
	}
	if res.EvalModelHash != 42 {
		t.Fatalf("evaluator hash = %d, want 42", res.EvalModelHash)
	}

	absorb(&res, event(evalEvent("eval_end", evalDetail{Round: 2, MaxRounds: 3, Pass: boolp(true)})))
	if res.EvalRounds != 2 || res.EvalMaxRounds != 3 {
		t.Fatalf("evaluator rounds = %d/%d", res.EvalRounds, res.EvalMaxRounds)
	}
	if res.Tokens != 1160 || res.UsageRequests != 2 {
		t.Fatalf("evaluator status added tokens again: %+v", res)
	}
}

// A final terminal without a usage payload (a cancellation or a build that only
// reports per-call events) must keep the observed subtotal and its provenance.
func TestTurnTerminalWithoutUsageKeepsObservedSource(t *testing.T) {
	var res executor.Result
	absorb(&res, event(&pb.Event{Payload: &pb.Event_Usage{Usage: &pb.TokenUsage{
		TotalTokens: 12, Detail: map[string]uint64{"requests": 1},
	}}}))
	absorb(&res, event(&pb.Event{Payload: &pb.Event_TurnEnded{TurnEnded: &pb.TurnEnded{StopReason: "canceled"}}}))
	if res.UsageSource != executor.UsageFromObservedCalls || res.Tokens != 12 || res.UsageRequests != 1 {
		t.Fatalf("terminal without usage changed the observed subtotal: %+v", res)
	}
}
