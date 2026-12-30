package aopexec

import (
	"testing"

	pb "github.com/kksty/saker/internal/aop/pb"
	"github.com/kksty/saker/internal/executor"
)

func turnStart(turn, id string) *pb.Event {
	return &pb.Event{Id: id, SessionId: "s1", TurnId: turn, Payload: &pb.Event_TurnStarted{TurnStarted: &pb.TurnStarted{}}}
}

func turnEnd(turn, id string, ended *pb.TurnEnded) *pb.Event {
	return &pb.Event{Id: id, SessionId: "s1", TurnId: turn, Payload: &pb.Event_TurnEnded{TurnEnded: ended}}
}

func TestReplayFoldsOnlyTheTrackedTurn(t *testing.T) {
	events := []*pb.Event{
		turnStart("turn-old", "e-old-start"),
		turnEnd("turn-old", "e-old-end", &pb.TurnEnded{
			StopReason: "completed",
			Usage:      &pb.TokenUsage{TotalTokens: 20015},
		}),
		turnStart("turn-2", "e-start"),
		{Id: "e-msg", SessionId: "s1", TurnId: "turn-2", Payload: &pb.Event_Message{Message: &pb.Message{
			Role:    "assistant",
			Content: []*pb.Content{{Value: &pb.Content_Text{Text: &pb.TextContent{Text: "done"}}}},
		}}},
		turnEnd("turn-2", "e-end", &pb.TurnEnded{
			StopReason: "completed",
			Usage: &pb.TokenUsage{
				InputTokens: 80, OutputTokens: 40, TotalTokens: 5715,
				Detail: map[string]uint64{"cache_read": 5, "cache_write": 6, "requests": 2, "usage_missing": 1},
			},
		}),
	}
	res, finalized, lastID := Replay(events, "turn-2")
	if !finalized {
		t.Fatal("tracked turn with turn_ended was not finalized")
	}
	if res.Tokens != 5715 || res.InputTokens != 80 || res.OutputTokens != 40 {
		t.Fatalf("usage = %+v, want the tracked turn's totals (an old turn's 20015 must not leak)", res)
	}
	if res.CachedInputTokens != 5 || res.CacheWriteTokens != 6 {
		t.Fatalf("cache usage = %d/%d", res.CachedInputTokens, res.CacheWriteTokens)
	}
	if res.UsageRequests != 2 || res.UsageMissing != 1 || !res.UsageKnown {
		t.Fatalf("usage coverage = %+v", res)
	}
	if res.StopReason != "completed" || res.IsError {
		t.Fatalf("terminal = %+v", res)
	}
	if res.Text != "done" {
		t.Fatalf("text = %q", res.Text)
	}
	if lastID != "e-end" {
		t.Fatalf("last event id = %q, want e-end", lastID)
	}
}

func TestReplayWithoutAMatchingTurnIsNotFinal(t *testing.T) {
	events := []*pb.Event{
		turnStart("turn-old", "e-start"),
		turnEnd("turn-old", "e-end", &pb.TurnEnded{StopReason: "completed"}),
	}
	res, finalized, lastID := Replay(events, "turn-2")
	if finalized || lastID != "" || res.Tokens != 0 || res.StopReason != "" {
		t.Fatalf("old turn leaked into the run: finalized=%v last=%q res=%+v", finalized, lastID, res)
	}
}

func TestReplayWithoutTurnIDUsesTheLatestClosedTurn(t *testing.T) {
	closed := []*pb.Event{
		turnStart("turn-1", "e-1s"),
		turnEnd("turn-1", "e-1e", &pb.TurnEnded{StopReason: "completed", Usage: &pb.TokenUsage{TotalTokens: 7}}),
		turnStart("turn-2", "e-2s"),
		turnEnd("turn-2", "e-2e", &pb.TurnEnded{StopReason: "completed", Usage: &pb.TokenUsage{TotalTokens: 42}}),
	}
	res, finalized, lastID := Replay(closed, "")
	if !finalized || res.Tokens != 42 || lastID != "e-2e" {
		t.Fatalf("latest closed turn = finalized %v tokens %d last %q", finalized, res.Tokens, lastID)
	}

	open := append([]*pb.Event{}, closed...)
	open = append(open, turnStart("turn-3", "e-3s"))
	if _, finalized, _ := Replay(open, ""); finalized {
		t.Fatal("a turn still in flight was reported as a terminal")
	}
}

func TestReplayMapsTheHarnessErrorVerdict(t *testing.T) {
	events := []*pb.Event{
		turnStart("turn-1", "e-s"),
		{Id: "e-err", SessionId: "s1", TurnId: "turn-1", Payload: &pb.Event_Error{Error: &pb.ProtocolError{Code: "boom"}}},
		turnEnd("turn-1", "e-e", &pb.TurnEnded{
			StopReason: "error",
			Error:      &pb.ProtocolError{Code: "provider_auth", Message: "bad key"},
			Usage:      &pb.TokenUsage{TotalTokens: 3},
		}),
	}
	res, finalized, _ := Replay(events, "turn-1")
	if !finalized || !res.IsError || res.StopReason != "error" || res.Tokens != 3 {
		t.Fatalf("error turn = %+v finalized=%v", res, finalized)
	}
}

func TestReplayKeepsTheCanceledStopReason(t *testing.T) {
	events := []*pb.Event{turnEnd("turn-1", "e-e", &pb.TurnEnded{StopReason: "canceled"})}
	res, finalized, _ := Replay(events, "turn-1")
	if !finalized || res.IsError || res.StopReason != "canceled" {
		t.Fatalf("canceled turn = %+v finalized=%v", res, finalized)
	}
}

func TestReplayEmptyTimelineIsNotAFinalState(t *testing.T) {
	if res, finalized, lastID := Replay(nil, ""); finalized || lastID != "" || res.Events != 0 {
		t.Fatalf("empty timeline = %+v finalized=%v last=%q", res, finalized, lastID)
	}
}

func TestReplayIntoRefillsACallerOwnedResult(t *testing.T) {
	events := []*pb.Event{
		turnStart("turn-1", "e-s"),
		turnEnd("turn-1", "e-e", &pb.TurnEnded{
			StopReason: "completed",
			Usage:      &pb.TokenUsage{TotalTokens: 42, Detail: map[string]uint64{"requests": 2}},
		}),
	}
	res := executor.Result{}
	finalized, lastID := ReplayInto(&res, events, "turn-1")
	if !finalized || lastID != "e-e" {
		t.Fatalf("fold = finalized %v last %q", finalized, lastID)
	}
	if res.Tokens != 42 || res.UsageRequests != 2 || res.StopReason != "completed" {
		t.Fatalf("folded result = %+v", res)
	}
	if res.Events != 2 {
		t.Fatalf("events = %d, want the two folded events", res.Events)
	}
	used := executor.Result{Events: 99}
	ReplayInto(&used, events, "turn-1")
	if used.Events != 101 || used.Tokens != 42 {
		t.Fatalf("refill on a used result = events %d tokens %d", used.Events, used.Tokens)
	}
	if finalized, lastID := ReplayInto(nil, events, "turn-1"); finalized || lastID != "" {
		t.Fatalf("nil result = finalized %v last %q", finalized, lastID)
	}
}

func TestSessionMessageKeepsMessageIdentitySeparateFromEventID(t *testing.T) {
	ev := EventOf(&pb.Event{Id: "ev1", Payload: &pb.Event_Message{Message: &pb.Message{Id: "m1", Role: "user"}}})
	if ev.ID != "ev1" || ev.MessageID != "m1" {
		t.Fatalf("event=%+v", ev)
	}
}
