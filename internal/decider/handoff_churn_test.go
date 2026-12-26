package decider

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/state"
)

func TestConsecutiveValidHandoffsReleasePressureToStopChurn(t *testing.T) {
	st := newStore(t)
	r := NewRunner(st, state.New(filepath.Join(t.TempDir(), "state.md")), "")
	r.ModelName, r.ContextWindow, r.lastContext = "fixture", 128000, 110000
	r.Session = func() RoundContext { return RoundContext{Resume: true} }
	var prompts []string
	calls := 0
	r.Commander = func(ctx context.Context, prompt string, _ bool) (RoundResult, error) {
		calls++
		prompts = append(prompts, prompt)
		switch calls {
		case 1, 3:
			return RoundResult{
				RunID:         completeNoteRound(t, st, ctx, fmt.Sprintf("交接笔记 %d", calls)),
				ContextTokens: 107000 + calls*1000,
				ContextWindow: 128000,
				Actions:       []Action{{Kind: "state"}},
			}, nil
		case 2:
			return RoundResult{ContextTokens: 105000, ContextWindow: 128000}, nil
		case 4:
			return RoundResult{ContextTokens: 106000, ContextWindow: 128000}, nil
		default:
			return RoundResult{ContextTokens: 50000, ContextWindow: 128000}, nil
		}
	}
	first := r.Run(context.Background(), "manual", true)
	if first == nil || !first.Handoff || first.HandoffReceipt == nil {
		t.Fatalf("fixture did not complete the first handoff: %+v", first)
	}
	if r.handoffRepeats != 1 || r.handoffChurned {
		t.Fatalf("first valid handoff counted as churn: repeats=%d churned=%v", r.handoffRepeats, r.handoffChurned)
	}
	if d := r.Run(context.Background(), "manual", true); d == nil || d.Handoff {
		t.Fatalf("the rotation round must not hand off: %+v", d)
	}
	if !hasRotationPrompt(prompts[1]) {
		t.Fatalf("the second round did not rotate to a fresh session:\n%s", prompts[1])
	}
	second := r.Run(context.Background(), "manual", true)
	if second == nil || !second.Handoff || second.HandoffReceipt == nil {
		t.Fatalf("the fresh session did not run its handoff round: %+v", second)
	}
	if !second.HandoffReleased || !r.handoffChurned || r.handoffRepeats != MaxHandoffRepeats {
		t.Fatalf("consecutive valid handoffs were not stopped: released=%v churned=%v repeats=%d",
			second.HandoffReleased, r.handoffChurned, r.handoffRepeats)
	}
	if !hasNote(second.Notes, "笔记可能过长") || !hasNote(second.Notes, "已释放交接压力") {
		t.Fatalf("the churn stopline left no reason in the decision log: %v", second.Notes)
	}
	restarted := NewRunner(st, nil, "")
	restarted.ModelName = "fixture"
	restarted.seedContext()
	if !restarted.handoffChurned || !restarted.handoffBypassed || restarted.handoffRepeats != MaxHandoffRepeats || !restarted.pendingRotate {
		t.Fatalf("the churn stopline did not survive a restart: churned=%v bypassed=%v repeats=%d rotate=%v",
			restarted.handoffChurned, restarted.handoffBypassed, restarted.handoffRepeats, restarted.pendingRotate)
	}
	next := r.Run(context.Background(), "manual", true)
	if next == nil || next.Handoff {
		t.Fatalf("the churned cycle still demanded another handoff: %+v", next)
	}
	if strings.Contains(prompts[3], "## 交接（本轮必做）") {
		t.Fatalf("the churn stopline still produced a handoff round:\n%s", prompts[3])
	}
	if !strings.Contains(prompts[3], "最近连续有效交接后上下文仍在交接线以上") {
		t.Fatalf("the churn stopline prompt is missing:\n%s", prompts[3])
	}
	settled := r.Run(context.Background(), "manual", true)
	if settled == nil || r.handoffChurned || r.handoffBypassed || r.handoffRepeats != 0 {
		t.Fatalf("returning below the handoff line did not clear the churn stopline: %+v churned=%v bypassed=%v repeats=%d",
			settled, r.handoffChurned, r.handoffBypassed, r.handoffRepeats)
	}
}
