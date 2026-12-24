package decider

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/kksty/saker/internal/state"
)

func TestRestartRecoveryWakeIsForcedAndLabelled(t *testing.T) {
	st := newStore(t)
	r := NewRunner(st, state.New(filepath.Join(t.TempDir(), "state.md")), "")
	r.LogPath = filepath.Join(t.TempDir(), "decisions.jsonl")
	r.ModelName, r.ContextWindow = "fixture", 1000000
	r.Session = func() RoundContext { return RoundContext{Resume: true} }
	r.Commander = func(context.Context, string, bool) (RoundResult, error) {
		return RoundResult{ContextTokens: 1000}, nil
	}
	if !isForced(wakeRestart) {
		t.Fatal("the restart recovery must be a forced wake")
	}
	d := r.Run(context.Background(), wakeRestart, isForced(wakeRestart))
	if d == nil {
		t.Fatal("a board that looks unchanged after the crash skipped the recovery round")
	}
	if len(d.Attention) != 1 || d.Attention[0].Code != "restart_recovery" {
		t.Fatalf("recovery attention = %+v, want one restart_recovery reason", d.Attention)
	}
}
