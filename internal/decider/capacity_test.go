package decider

import (
	"context"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/board"
)

// The commander used to learn a project was full only from a 409 after its
// decision. The round now carries the same running/limit reading admission
// compares. A caller without a reading (nil) must get no line: an invented
// "unknown" number would be worse than silence.
func TestCommanderRoundPromptStatesCapacity(t *testing.T) {
	for _, tc := range []struct {
		name     string
		capacity *Capacity
		want     string
	}{
		{"capped", &Capacity{Running: 1, Limit: 3}, "并发：上限 3，在跑 1，空闲 2。"},
		{"uncapped", &Capacity{Running: 2, Limit: 0}, "并发：上限不限，在跑 2。"},
		{"lowered-below-live", &Capacity{Running: 4, Limit: 3}, "并发：上限 3，在跑 4，空闲 0。"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := CommanderRoundPrompt(board.View{}, "", "", ContextStatus{}, RoundContext{Capacity: tc.capacity})
			if !strings.Contains(p, tc.want) {
				t.Fatalf("prompt lacks %q:\n%s", tc.want, p)
			}
		})
	}
	p := CommanderRoundPrompt(board.View{}, "", "", ContextStatus{}, RoundContext{})
	if strings.Contains(p, "并发：") {
		t.Fatalf("prompt invented a capacity line without a reading:\n%s", p)
	}
}

// The runner reads the callback at the start of every round, so a cap changed
// from the console reaches the next prompt. Nil means no reading, not zero.
func TestRunnerPassesCapacityReadingIntoTheRoundPrompt(t *testing.T) {
	st := newStore(t)
	var prompt string
	r := NewRunner(st, nil, "")
	r.ModelName = "fixture"
	r.Commander = func(_ context.Context, round string, _ bool) (RoundResult, error) {
		prompt = round
		return RoundResult{}, nil
	}
	r.Capacity = func() (int, int) { return 1, 3 }
	if d := r.Run(context.Background(), "manual", true); d == nil {
		t.Fatal("round did not run")
	}
	if !strings.Contains(prompt, "并发：上限 3，在跑 1，空闲 2。") {
		t.Fatalf("round prompt lacks the capacity reading:\n%s", prompt)
	}

	plain := NewRunner(st, nil, "")
	plain.ModelName = "fixture"
	prompt = ""
	plain.Commander = func(_ context.Context, round string, _ bool) (RoundResult, error) {
		prompt = round
		return RoundResult{}, nil
	}
	if d := plain.Run(context.Background(), "manual", true); d == nil {
		t.Fatal("round without a capacity callback did not run")
	}
	if strings.Contains(prompt, "并发：") {
		t.Fatalf("round without a callback still carried a capacity line:\n%s", prompt)
	}
}
