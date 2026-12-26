package api

import (
	"net/http"
	"testing"

	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/model"
)

func TestFactNoticeDoesNotBlockCompletedIdle(t *testing.T) {
	s, _ := newBindingServer(t)
	seedStampedGoal(t, s.Store)
	s.NativeInbox = func(participant, after string) ([]NativeMessage, error) {
		if participant != collab.CommanderID {
			return nil, nil
		}
		return []NativeMessage{{IOAMessageID: "n1", EventID: "e1", From: model.NoticeSenderID,
			To: participant, Kind: model.NoticeKindFact, Text: "f_1 v2", Status: "saved"}}, nil
	}
	if state := s.operatorInputState(); state.Messages != 0 || state.Notices != 1 {
		t.Fatalf("operator input state = %+v, want only a mechanical notice", state)
	}
	if rec := call(t, s, http.MethodPost, "/api/project/resume", nil); rec.Code != http.StatusConflict {
		t.Fatalf("fact notice alone changed the idle project: %d %s", rec.Code, rec.Body.String())
	}
	if s.paused.Load() {
		t.Fatal("a fact notice left the completed project paused")
	}
}

func TestResumeAfterOperatorMessageOnAClosedProject(t *testing.T) {
	s, _ := newBindingServer(t)
	seedStampedGoal(t, s.Store)
	if rec := call(t, s, http.MethodPost, "/api/project/pause", nil); rec.Code != http.StatusOK {
		t.Fatal(rec.Body.String())
	}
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
	if rec := call(t, open, http.MethodPost, "/api/project/pause", nil); rec.Code != http.StatusOK {
		t.Fatal(rec.Body.String())
	}
	if rec := call(t, open, http.MethodPost, "/api/project/resume", nil); rec.Code != http.StatusOK {
		t.Fatalf("open goal was refused: %d %s", rec.Code, rec.Body.String())
	}
}
