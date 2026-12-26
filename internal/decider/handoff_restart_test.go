package decider

import (
	"context"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/model"
)

func TestRestartAfterCompactionKeepsForcedHandoff(t *testing.T) {
	st := newStore(t)
	if _, err := st.AddGoal(model.Goal{Statement: "fixture goal"}); err != nil {
		t.Fatal(err)
	}
	var persisted string
	r := NewRunner(st, nil, "")
	r.ModelName, r.ContextWindow = "fixture", 128000
	r.Session = func() RoundContext { return RoundContext{Resume: true} }
	r.Commander = func(context.Context, string, bool) (RoundResult, error) {
		run, err := st.AddRun(model.Run{Purpose: "commander", ContextTokens: 24000, FinalContextTokens: 24000, ContextWindow: 128000})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := st.UpdateRun(run.ID, func(r *model.Run) { r.Status = model.RunDone }); err != nil {
			t.Fatal(err)
		}
		persisted = run.ID
		return RoundResult{RunID: run.ID, ContextTokens: 24000, ContextWindow: 128000, Compacted: true}, nil
	}
	if d := r.Run(context.Background(), "manual", true); d == nil {
		t.Fatal("compacted round did not run")
	}
	if !r.handoffForced || !r.lastCompacted {
		t.Fatalf("runner lost its post-compaction pressure cycle: forced=%v compacted=%v", r.handoffForced, r.lastCompacted)
	}
	run, ok := st.GetRun(persisted)
	if !ok || run.HandoffCycle == nil || !run.HandoffCycle.Forced || !run.HandoffCycle.LastCompacted {
		t.Fatalf("the run row did not persist the post-compaction pressure cycle: %+v", run.HandoffCycle)
	}

	r2 := NewRunner(st, nil, "")
	r2.ModelName = "fixture"
	r2.Session = func() RoundContext { return RoundContext{Resume: true} }
	var prompt string
	r2.Commander = func(_ context.Context, p string, _ bool) (RoundResult, error) {
		prompt = p
		return RoundResult{ContextTokens: 24000, ContextWindow: 128000}, nil
	}
	r2.seedContext()
	if !r2.handoffForced || !r2.lastCompacted || r2.handoffDone {
		t.Fatalf("restart lost the post-compaction pressure cycle: forced=%v compacted=%v done=%v",
			r2.handoffForced, r2.lastCompacted, r2.handoffDone)
	}
	d := r2.Run(context.Background(), "manual", true)
	if d == nil || !d.Handoff {
		t.Fatalf("the round after restart did not require the handoff: %+v", d)
	}
	if !strings.Contains(prompt, "在交接完成前压缩了上下文") || !strings.Contains(prompt, "## 交接（本轮必做）") {
		t.Fatalf("restart lost the compaction notice or forced handoff prompt:\n%s", prompt)
	}
}

func TestRestartKeepsMissingHandoffAttemptsUntilReleased(t *testing.T) {
	st := newStore(t)
	if _, err := st.AddGoal(model.Goal{Statement: "fixture goal"}); err != nil {
		t.Fatal(err)
	}
	addDone := func(ctx context.Context, tokens int) string {
		run, err := st.AddRun(model.Run{Purpose: "commander", CommanderRound: CommanderRoundInput(ctx).Round,
			ContextTokens: tokens, FinalContextTokens: tokens, ContextWindow: 128000})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := st.UpdateRun(run.ID, func(r *model.Run) { r.Status = model.RunDone }); err != nil {
			t.Fatal(err)
		}
		return run.ID
	}
	r := NewRunner(st, nil, "")
	r.ModelName, r.ContextWindow, r.lastContext = "fixture", 128000, 110000
	r.Commander = func(ctx context.Context, _ string, _ bool) (RoundResult, error) {
		return RoundResult{RunID: addDone(ctx, 112000), ContextTokens: 112000, ContextWindow: 128000}, nil
	}
	d := r.Run(context.Background(), "manual", true)
	if d == nil || !d.Handoff || d.HandoffReleased || r.handoffMissing != 1 {
		t.Fatalf("first missing handoff receipt was not recorded: %+v missing=%d", d, r.handoffMissing)
	}

	r2 := NewRunner(st, nil, "")
	r2.ModelName = "fixture"
	r2.Commander = func(ctx context.Context, _ string, _ bool) (RoundResult, error) {
		return RoundResult{RunID: addDone(ctx, 112000), ContextTokens: 112000, ContextWindow: 128000}, nil
	}
	r2.seedContext()
	if r2.handoffMissing != 1 {
		t.Fatalf("restart lost the missing receipt count: %d", r2.handoffMissing)
	}
	second := r2.Run(context.Background(), "manual", true)
	if second == nil || !second.Handoff || !second.HandoffReleased || r2.handoffMissing != 2 || !r2.handoffBypassed {
		t.Fatalf("the retry after restart did not reach the release stopline: %+v missing=%d released=%v",
			second, r2.handoffMissing, r2.handoffBypassed)
	}
	if !hasNote(second.Notes, "连续 2 次无有效回执") {
		t.Fatalf("the release stopline did not record why pressure was dropped: %v", second.Notes)
	}
}
