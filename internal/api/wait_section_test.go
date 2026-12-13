package api

// A claim can carry two results at once: the newly ready wait and an earlier
// delivery its previous holder never confirmed (store.startIntentRunLocked
// merges them). The prompt must render both halves, including the operator
// receipt of the carried wait when the newer wait is an action wait; otherwise
// the text the model was already denied once is lost a second time.

import (
	"strings"
	"testing"

	"github.com/kksty/saker/internal/model"
)

func TestReadyWaitSectionRendersCarriedOperatorReceiptWithActionResults(t *testing.T) {
	s, _ := newBindingServer(t)
	in := model.Intent{Wait: &model.Wait{
		WakePending: true,
		WakeReason:  "action_completed",
		Mode:        model.WaitAll,
		Actions:     []string{"a_new"},
		Results: []model.WaitResult{
			{ActionID: "a_new", Status: model.ActionCompleted, Result: "新结果"},
			{ActionID: "a_old", Status: model.ActionUnknown, Result: "结果未知"},
		},
		Operator: &model.OperatorWait{Request: "请准备登录窗口", Response: "已登录", Resolution: model.OperatorCompleted},
	}}
	section := s.readyWaitSection(in)
	for _, want := range []string{
		"## 人工操作交接（操作员声明，尚未验证）",
		"请准备登录窗口",
		"## 外部动作结果（执行状态，不是事实结论）",
		"新结果",
		"结果未知",
	} {
		if !strings.Contains(section, want) {
			t.Fatalf("merged wait section misses %q:\n%s", want, section)
		}
	}
}

// The mirror case: the newer wait is the operator receipt and the carried
// delivery holds action results. The merged wait has results but no action ids,
// so the action half must be rendered by the results alone.
func TestReadyWaitSectionRendersCarriedActionResultsOnAnOperatorWait(t *testing.T) {
	s, _ := newBindingServer(t)
	in := model.Intent{Wait: &model.Wait{
		WakePending: true,
		WakeReason:  "operator_completed",
		Operator:    &model.OperatorWait{Request: "请扫码登录", Response: "已完成", Resolution: model.OperatorCompleted},
		Results: []model.WaitResult{
			{ActionID: "a_old", Status: model.ActionUnknown, Result: "结果未知"},
		},
	}}
	section := s.readyWaitSection(in)
	for _, want := range []string{
		"## 人工操作交接（操作员声明，尚未验证）",
		"请扫码登录",
		"## 外部动作结果（执行状态，不是事实结论）",
		"结果未知",
	} {
		if !strings.Contains(section, want) {
			t.Fatalf("merged wait section misses %q:\n%s", want, section)
		}
	}
}

// A wait that is not ready yet renders nothing: the direction is still waiting,
// not holding a result.
func TestReadyWaitSectionIgnoresUnsatisfiedWait(t *testing.T) {
	s, _ := newBindingServer(t)
	in := model.Intent{Wait: &model.Wait{Actions: []string{"a_1"}, Mode: model.WaitAll}}
	if got := s.readyWaitSection(in); got != "" {
		t.Fatalf("unsatisfied wait rendered a section: %q", got)
	}
}
