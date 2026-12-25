package board

import (
	"strings"
	"testing"
)

func TestForPromptClipsSummariesAndKeepsShape(t *testing.T) {
	long := strings.Repeat("细", PromptSummaryRunes+60)
	v := View{
		Intents: Counts{Total: 2, Running: 1},
		Running: []Item{{
			ID: "in_1", Title: "意图一", Summary: long, Status: "running", Attempts: 2,
		}},
		RecentFindings: []Item{{
			ID: "f_1", Title: "事实一", Summary: long, Evidence: 3,
		}},
		Frontier: []FrontierItem{{
			ID: "in_2", Title: "意图二", Ready: false, Blocked: []string{"f_x（已撤回）"},
		}},
	}

	got := ForPrompt(v)

	if got.Running[0].Summary != "" {
		t.Fatalf("running row kept the assignment text: %q", got.Running[0].Summary)
	}
	if got.Running[0].ID != "in_1" || got.Running[0].Title != "意图一" ||
		got.Running[0].Status != "running" || got.Running[0].Attempts != 2 {
		t.Fatalf("projection changed identity/state: %+v", got.Running[0])
	}
	if got.Intents != v.Intents {
		t.Fatalf("counts changed: %+v", got.Intents)
	}
	if len(got.RecentFindings) != 1 || got.RecentFindings[0].Evidence != 3 {
		t.Fatalf("finding metadata lost: %+v", got.RecentFindings)
	}
	if n := len([]rune(got.RecentFindings[0].Summary)); n != PromptSummaryRunes+1 {
		t.Fatalf("finding summary runes = %d, want %d (+ellipsis)", n, PromptSummaryRunes+1)
	}
	if !strings.HasSuffix(got.RecentFindings[0].Summary, "…") {
		t.Fatalf("clipped summary lost its truncation marker: %q", got.RecentFindings[0].Summary)
	}
	if got.Frontier[0].Blocked[0] != "f_x（已撤回）" {
		t.Fatalf("frontier premise lost: %+v", got.Frontier)
	}

	if v.Running[0].Summary != long {
		t.Fatal("ForPrompt mutated the input view")
	}
}

func TestForPromptLeavesShortTextAlone(t *testing.T) {
	v := View{Frontier: []FrontierItem{{ID: "in_1", Summary: "短摘要"}}}
	if got := ForPrompt(v).Frontier[0].Summary; got != "短摘要" {
		t.Fatalf("short summary changed: %q", got)
	}
}
