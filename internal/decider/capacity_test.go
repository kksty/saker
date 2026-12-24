package decider

import (
	"context"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/board"
)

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
	p = CommanderRoundPrompt(board.View{}, "", "", ContextStatus{}, RoundContext{
		Capacity: &Capacity{Running: 1, Limit: 3, InstanceRunning: 2, InstanceLimit: 4},
	})
	if !strings.Contains(p, "并发：上限 3，在跑 1，空闲 2。 实例并发：上限 4，在跑 2，空闲 2。") {
		t.Fatalf("prompt lacks the instance capacity reading:\n%s", p)
	}
}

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
