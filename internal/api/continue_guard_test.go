package api

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/model"
)

func TestResumeRefusesAClosedProjectWithNothingToContinue(t *testing.T) {
	s, _ := newBindingServer(t)
	seedStampedGoal(t, s.Store)
	s.AutoPause("目标已完成：测试自动暂停")
	if !s.paused.Load() {
		t.Fatal("fixture is not paused")
	}

	rec := call(t, s, http.MethodPost, "/api/project/resume", nil)
	if rec.Code != http.StatusConflict {
		t.Fatalf("resume on a closed project = %d: %s", rec.Code, rec.Body.String())
	}
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body["code"] != "nothing_to_continue" || body["resumed"] != false {
		t.Fatalf("response = %v", body)
	}
	if !s.paused.Load() {
		t.Fatal("a refused resume must leave the project paused")
	}
}

func TestResumeIgnoresAFactNoticeAsNothingToContinue(t *testing.T) {
	s, _ := newBindingServer(t)
	seedStampedGoal(t, s.Store)
	s.AutoPause("目标已完成：测试自动暂停")
	s.NativeInbox = func(participant, after string) ([]NativeMessage, error) {
		if participant != collab.CommanderID {
			return nil, nil
		}
		return []NativeMessage{{IOAMessageID: "n1", EventID: "e1", From: model.NoticeSenderID,
			To: participant, Kind: model.NoticeKindFact, Text: "f_1 v2", Status: "saved"}}, nil
	}
	if rec := call(t, s, http.MethodPost, "/api/project/resume", nil); rec.Code != http.StatusConflict {
		t.Fatalf("fact notice alone resumed the project: %d %s", rec.Code, rec.Body.String())
	}
}

func TestResumeAfterOperatorMessageOnAClosedProject(t *testing.T) {
	s, _ := newBindingServer(t)
	seedStampedGoal(t, s.Store)
	s.AutoPause("目标已完成：测试自动暂停")
	s.NativeInbox = func(participant, after string) ([]NativeMessage, error) {
		if participant != collab.CommanderID {
			return nil, nil
		}
		return []NativeMessage{{IOAMessageID: "m1", EventID: "e1", From: collab.OperatorID,
			To: participant, Text: "再用只读方式看一下 /admin 的响应头", Status: "saved"}}, nil
	}
	input := s.operatorInputState()
	if input.Err != nil || !input.Queued() || !s.goalsClosed() {
		t.Fatal("fixture should be a closed project with operator input")
	}
	if rec := call(t, s, http.MethodPost, "/api/project/resume", nil); rec.Code != http.StatusOK {
		t.Fatalf("resume with an operator message = %d: %s", rec.Code, rec.Body.String())
	}
	if s.paused.Load() {
		t.Fatal("resume did not clear the pause")
	}
}

func TestResumeKeepsAParkedDirectionResumable(t *testing.T) {
	s, _ := newBindingServer(t)
	seedStampedGoal(t, s.Store)
	in, err := s.Store.CreateIntent(model.Intent{Title: "等操作员处理"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Store.UpdateIntent(in.ID, func(i *model.Intent) {
		i.Status = model.StatusParked
		i.ParkReason = "等操作员处理"
		i.StoppedBy, i.StoppedReason = model.StopActorOperator, "等操作员处理"
	}); err != nil {
		t.Fatal(err)
	}
	s.AutoPause("目标已完成：测试自动暂停")
	if rec := call(t, s, http.MethodPost, "/api/project/resume", nil); rec.Code != http.StatusOK {
		t.Fatalf("resume with a parked direction = %d: %s", rec.Code, rec.Body.String())
	}
}

func TestResumeKeepsWorkingForAnOpenGoalAndForNoGoals(t *testing.T) {
	s, _ := newBindingServer(t)
	if rec := call(t, s, http.MethodPost, "/api/project/pause", nil); rec.Code != http.StatusOK {
		t.Fatal(rec.Body.String())
	}
	if rec := call(t, s, http.MethodPost, "/api/project/resume", nil); rec.Code != http.StatusOK {
		t.Fatalf("no-goal project was refused: %d %s", rec.Code, rec.Body.String())
	}

	open, _ := newBindingServer(t)
	if _, err := open.Store.AddGoal(model.Goal{Statement: "还没达成的目标"}); err != nil {
		t.Fatal(err)
	}
	open.AutoPause("测试暂停")
	if rec := call(t, open, http.MethodPost, "/api/project/resume", nil); rec.Code != http.StatusOK {
		t.Fatalf("open goal was refused: %d %s", rec.Code, rec.Body.String())
	}
}
