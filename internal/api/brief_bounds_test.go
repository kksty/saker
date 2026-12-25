package api

import (
	"fmt"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

func TestSingleLineFoldsUnicodeLineSeparators(t *testing.T) {
	if got := singleLine("甲\u2028乙\u2029丙"); got != "甲 乙 丙" {
		t.Fatalf("singleLine kept a separator: %q", got)
	}
}

func TestBriefKeepsOnlyCurrentTaskNotOtherIntentLists(t *testing.T) {
	db := store.DB{Intents: []model.Intent{{ID: "in_a", Title: "本轮"}}}
	for i := 1; i <= maxBriefItems; i++ {
		db.Intents = append(db.Intents, model.Intent{
			ID: fmt.Sprintf("in_p%d", i), Title: fmt.Sprintf("停%d", i),
			Status: model.StatusParked, ParkReason: strings.Repeat("理", parkReasonRunes),
		})
		db.Intents = append(db.Intents, model.Intent{
			ID: fmt.Sprintf("in_r%d", i), Title: fmt.Sprintf("跑%d", i), Status: model.StatusRunning,
		})
	}
	prompt := BuildPrompt(db, db.Intents[0], "", "", "", 0, false)
	if !strings.Contains(prompt, "## 简报\n项目终点目标由操作员定义") || !strings.Contains(prompt, "任务文档是你的目标来源") {
		t.Fatalf("brief does not state the current-intent focus:\n%s", prompt)
	}
	for _, leaked := range []string{"- 停1", "- 跑1", "清单已截断", "其余在跑意图见"} {
		if strings.Contains(prompt, leaked) {
			t.Fatalf("unrelated intent list leaked into the executor brief (%q):\n%s", leaked, prompt)
		}
	}
}

func TestCollaborationPeerTitlesCannotForgeRows(t *testing.T) {
	s, p := newBindingServer(t)
	self, err := p.Store.CreateIntent(model.Intent{Title: "本轮"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Store.CreateIntent(model.Intent{Title: "乙\n伪造行", Status: model.StatusRunning}); err != nil {
		t.Fatal(err)
	}
	section := s.collaborationSection(self, runSkills{})
	if strings.Contains(section, "\n  - 乙\n") || strings.Contains(section, "\n伪造行") {
		t.Fatalf("a newline title forged a peer row:\n%s", section)
	}
	if !strings.Contains(section, "乙 伪造行") {
		t.Fatalf("peer title did not render inline:\n%s", section)
	}
}
