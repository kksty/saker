package decider

import (
	"testing"

	"github.com/kksty/saker/internal/board"
)

func TestIncrementalForRoundOnlyOmitsUninterruptedRows(t *testing.T) {
	full := board.View{
		Goals:    board.GoalStats{Open: []board.GoalItem{{ID: "g1", Statement: "目标"}}, Total: 1},
		Open:     []board.Item{{ID: "in1", Title: "意图", Status: "pending"}},
		Running:  []board.Item{{ID: "in2", Title: "运行", Status: "running", Pulse: &board.RunPulse{Run: "r1", IdleSeconds: 1, Events: 1}}},
		Frontier: []board.FrontierItem{{ID: "in1", Title: "意图", Ready: true}},
		Intents:  board.Counts{Total: 2, Pending: 1, Running: 1},
	}
	_, baseline := incrementalForRound(full, nil, RoundContext{})
	next := full
	next.Running = []board.Item{{ID: "in2", Title: "运行", Status: "running", Pulse: &board.RunPulse{Run: "r1", IdleSeconds: 40, Events: 1}}}
	resumed, baseline2 := incrementalForRound(next, baseline, RoundContext{Resume: true})
	if resumed.PromptDelta == nil || resumed.PromptDelta.Omitted["open_intents"] != 1 || resumed.PromptDelta.Omitted["goals.open"] != 1 {
		t.Fatalf("resumed round did not omit unchanged rows: %+v", resumed)
	}
	if len(resumed.Open) != 0 || len(resumed.Goals.Open) != 0 || len(resumed.RunAttention) != 0 {
		t.Fatalf("resumed round repeated rows: %+v", resumed)
	}
	if resumed.PromptDelta.RunningIdle["r1"] != 40 || len(resumed.Running) != 0 {
		t.Fatalf("idle-only running change = %+v", resumed.PromptDelta)
	}
	if len(baseline2) != len(baseline) {
		t.Fatalf("baseline changed across resumed round: %d -> %d", len(baseline), len(baseline2))
	}
	for _, rc := range []RoundContext{{}, {Resume: true, Rotated: true}, {Resume: true, Compacted: true}, {Resume: true, Restarted: true}, {Resume: true, Handoff: true}} {
		got, _ := incrementalForRound(full, baseline, rc)
		if got.PromptDelta != nil || len(got.Open) != 1 || len(got.Goals.Open) != 1 || len(got.Running) != 1 {
			t.Fatalf("recovery round %+v must carry the full rows: %+v", rc, got)
		}
	}
}
