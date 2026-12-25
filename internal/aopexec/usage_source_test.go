package aopexec

import (
	"testing"

	pb "github.com/kksty/saker/internal/aop/pb"
	types "github.com/kksty/saker/internal/aop/types"
	"github.com/kksty/saker/internal/executor"
)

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
			Detail: map[string]uint64{"cache_read": 0, "cache_write": 0, "requests": 1, "usage_missing": 1, "eval_model_hash": 42},
		},
	}}})
	absorb(&res, ended)
	if res.UsageSource != executor.UsageFromTurnFinal {
		t.Fatalf("usage source after the turn terminal = %q, want turn_final", res.UsageSource)
	}
	if res.Tokens != 1160 || res.InputTokens != 1050 || res.OutputTokens != 110 || res.UsageRequests != 1 {
		t.Fatalf("turn terminal usage = %+v", res)
	}
	if res.UsageMissing != 1 {
		t.Fatalf("usage_missing = %d, want 1", res.UsageMissing)
	}

	absorb(&res, event(evalEvent(t, "eval_end", &types.EvalDetail{Round: 2, MaxRounds: 3, Pass: true})))
	if res.EvalRounds != 2 || res.EvalMaxRounds != 3 {
		t.Fatalf("evaluator rounds = %d/%d", res.EvalRounds, res.EvalMaxRounds)
	}
	if res.Tokens != 1160 || res.UsageRequests != 1 {
		t.Fatalf("evaluator status changed usage: %+v", res)
	}
}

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

func TestAOPUsageRetainsMeasuredSplitWhenTotalIsOmitted(t *testing.T) {
	var res executor.Result
	absorb(&res, event(&pb.Event{Payload: &pb.Event_Usage{Usage: &pb.TokenUsage{
		InputTokens: 100, OutputTokens: 20,
		Detail: map[string]uint64{"requests": 1, "cache_read": 70},
	}}}))
	if res.Tokens != 120 || !res.UsageKnown {
		t.Errorf("observed call = %+v", res)
	}
	absorb(&res, event(&pb.Event{Payload: &pb.Event_TurnEnded{TurnEnded: &pb.TurnEnded{
		Usage: &pb.TokenUsage{InputTokens: 110, OutputTokens: 20, Detail: map[string]uint64{"requests": 1, "cache_read": 70}},
	}}}))
	if res.Tokens != 130 || !res.UsageKnown || res.CachedInputTokens != 70 || res.UsageSource != executor.UsageFromTurnFinal {
		t.Errorf("settled usage = %+v", res)
	}
}
