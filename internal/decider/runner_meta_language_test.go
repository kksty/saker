package decider

import (
	"strings"
	"testing"

	"github.com/kksty/saker/internal/board"
	"github.com/kksty/saker/internal/model"
)

func TestRunnerFragmentsCarryNoAuthorizationWording(t *testing.T) {
	st := newStore(t)
	r := NewRunner(st, nil, "")
	if _, err := st.AddGoal(model.Goal{Statement: "朝着站点权限或 RCE 去打"}); err != nil {
		t.Fatal(err)
	}
	done, err := st.CreateIntent(model.Intent{Title: "finished work"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpdateIntent(done.ID, func(i *model.Intent) { i.Status = model.StatusDone }); err != nil {
		t.Fatal(err)
	}
	b := board.Build(st, 20)
	products := map[string]string{
		"idle replan":    r.idleReplanSection(b, false),
		"handoff replan": r.idleReplanSection(b, true),
		"idle detail":    r.heartbeatIdleDetail(),
	}
	markers := map[string]string{
		"idle replan":    "本轮若确实无可推进",
		"handoff replan": "交付交接笔记",
		"idle detail":    "目标未达成，没有在办意图",
	}
	for name, text := range products {
		if !strings.Contains(text, markers[name]) {
			t.Fatalf("%s product is empty or lost its marker (%q):\n%s", name, markers[name], text)
		}
		if strings.Contains(text, "授权") {
			t.Fatalf("%s still carries authorization wording:\n%s", name, text)
		}
	}
}
