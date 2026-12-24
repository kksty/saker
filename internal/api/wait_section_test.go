package api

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

func TestReadyWaitSectionIgnoresUnsatisfiedWait(t *testing.T) {
	s, _ := newBindingServer(t)
	in := model.Intent{Wait: &model.Wait{Actions: []string{"a_1"}, Mode: model.WaitAll}}
	if got := s.readyWaitSection(in); got != "" {
		t.Fatalf("unsatisfied wait rendered a section: %q", got)
	}
}
