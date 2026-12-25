package decider

import (
	"strings"
	"testing"

	"github.com/kksty/saker/internal/board"
)

func TestBoundedListDigestRidesOnlyRoundsThatMayHaveLostMemory(t *testing.T) {
	cases := []struct {
		name string
		rc   RoundContext
		want bool
	}{
		{"fresh session", RoundContext{}, true},
		{"planned rotation", RoundContext{Resume: true, Rotated: true}, true},
		{"compaction", RoundContext{Resume: true, Compacted: true}, true},
		{"restart", RoundContext{Resume: true, Restarted: true}, true},
		{"ordinary resume", RoundContext{Resume: true}, false},
	}
	nonEmpty := board.View{Intents: board.Counts{Pending: 1}, Frontier: []board.FrontierItem{{ID: "in_1"}}}
	for _, c := range cases {
		p := CommanderRoundPrompt(nonEmpty, "", "", ContextStatus{}, c.rc)
		got := strings.Contains(p, `"prompt_digest"`)
		if got != c.want {
			t.Fatalf("%s: digest present=%v, want %v", c.name, got, c.want)
		}
	}
	p := CommanderRoundPrompt(board.View{}, "", "", ContextStatus{}, RoundContext{Resume: true})
	if !strings.Contains(p, `## board`) || !strings.Contains(p, `"total"`) {
		t.Fatalf("ordinary round lost the board totals: %s", p)
	}
	if strings.Contains(p, `"prompt_digest"`) {
		t.Fatalf("empty board emitted a zero-item prompt digest: %s", p)
	}
}
