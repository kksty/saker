package decider

import (
	"strings"
	"testing"

	"github.com/kksty/saker/internal/board"
	"github.com/kksty/saker/internal/model"
)

func TestIdleGoalNeedsOperator(t *testing.T) {
	st := newStore(t)
	r := NewRunner(st, nil, "")
	if r.idleGoalNeedsOperator() {
		t.Fatal("a project without a goal is not idle-waiting for the operator")
	}
	if _, err := st.AddGoal(model.Goal{Statement: "open goal"}); err != nil {
		t.Fatal(err)
	}
	if r.idleGoalNeedsOperator() {
		t.Fatal("a fresh goal with no direction is not idle-waiting")
	}
	done, err := st.CreateIntent(model.Intent{Title: "finished work"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpdateIntent(done.ID, func(i *model.Intent) { i.Status = model.StatusDone }); err != nil {
		t.Fatal(err)
	}
	if !r.idleGoalNeedsOperator() {
		t.Fatal("an open goal after work is idle-waiting")
	}
	pending, err := st.CreateIntent(model.Intent{Title: "pending work"})
	if err != nil {
		t.Fatal(err)
	}
	if r.idleGoalNeedsOperator() {
		t.Fatal("a pending direction is work, not idle-waiting")
	}
	if _, err := st.UpdateIntent(pending.ID, func(i *model.Intent) { i.Status = model.StatusDone }); err != nil {
		t.Fatal(err)
	}
	if !r.idleGoalNeedsOperator() {
		t.Fatal("the idle state returned after the direction finished")
	}
}

func TestIdleStateDoesNotFabricateAnOperatorRequest(t *testing.T) {
	st := newStore(t)
	r := NewRunner(st, nil, "")
	if _, err := st.AddGoal(model.Goal{Statement: "open goal"}); err != nil {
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
	section := r.idleReplanSection(b, false)
	if !strings.Contains(section, "目标未达成，没有在办意图") {
		t.Fatalf("idle section lost its state description:\n%s", section)
	}
	if got := len(st.PendingOperatorRequests()); got != 0 {
		t.Fatalf("idle state fabricated %d pending operator requests", got)
	}
	if got := len(r.wake); got != 0 {
		t.Fatalf("idle state enqueued %d commander wakes", got)
	}
	if strings.Contains(section, "看门狗") {
		t.Fatalf("idle section still penalizes a no-action round:\n%s", section)
	}
}

func TestIdleSectionLeavesTheChoiceWithTheCommander(t *testing.T) {
	st := newStore(t)
	r := NewRunner(st, nil, "")
	if _, err := st.AddGoal(model.Goal{Statement: "open goal"}); err != nil {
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
	section := r.idleReplanSection(b, false)
	for _, want := range []string{
		"本轮若确实无可推进",
		"具体的操作员请求",
		"局部止损只关闭那一条",
		"不可达",
		"或写明卡点",
	} {
		if !strings.Contains(section, want) {
			t.Fatalf("idle section missing %q:\n%s", want, section)
		}
	}
	if strings.Contains(section, "本轮必须给出下一步") {
		t.Fatalf("the heading must not order a next step:\n%s", section)
	}
	handoff := r.idleReplanSection(b, true)
	if !strings.Contains(handoff, "本轮交付交接笔记") || strings.Contains(handoff, "派发或续跑一个在三份项目文档范围内的意图") {
		t.Fatalf("handoff variant must ask for the note, not a dispatch:\n%s", handoff)
	}
}
