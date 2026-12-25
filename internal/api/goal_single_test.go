package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/collab"
)

func TestAgentCannotCreateGoal(t *testing.T) {
	s, _ := newBindingServer(t)

	post := func(withAgent bool, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/api/goals", strings.NewReader(body))
		if withAgent {
			req = req.WithContext(WithIdentity(req.Context(), collab.Identity{
				ProjectID:     s.Project.ID,
				ParticipantID: collab.CommanderID,
			}))
		}
		s.createGoal(rec, req)
		return rec
	}

	agent := post(true, `{"statement":"指挥官自建的终点","start":"简报"}`)
	if agent.Code != http.StatusForbidden {
		t.Fatalf("agent goal status = %d, want 403: %s", agent.Code, agent.Body.String())
	}
	if !strings.Contains(agent.Body.String(), "goal_operator_only") {
		t.Fatalf("agent refusal lacks a structured code: %s", agent.Body.String())
	}
	if len(s.Store.Goals()) != 0 {
		t.Fatalf("agent goal was written: %+v", s.Store.Goals())
	}

	operator := post(false, `{"statement":"拿到一条可复核证据","start":"已有一个测试账号"} `)
	if operator.Code != http.StatusCreated {
		t.Fatalf("operator goal status = %d, want 201: %s", operator.Code, operator.Body.String())
	}
	goals := s.Store.Goals()
	if len(goals) != 1 {
		t.Fatalf("operator goal was not written: %+v", goals)
	}
	if goals[0].Start != "" || goals[0].Statement != "已有一个测试账号\n\n拿到一条可复核证据" {
		t.Fatalf("operator goal lost start/statement: %+v", goals[0])
	}
	if task, ok := s.Store.Document("task"); !ok || task.Text != goals[0].Statement {
		t.Fatalf("legacy create did not write the same text into the task document: %+v", task)
	}
	if goals[0].QuantifiedTarget != "" {
		t.Fatalf("a new goal must not carry a quantified target: %+v", goals[0])
	}

	second := post(false, `{"statement":"第二个终点"}`)
	if second.Code != http.StatusCreated || len(s.Store.Goals()) != 2 {
		t.Fatalf("operator second goal = %d / %d goals: %s", second.Code, len(s.Store.Goals()), second.Body.String())
	}
	if task, ok := s.Store.Document("task"); !ok || task.Text != "第二个终点" {
		t.Fatalf("the newest open goal must become the task document: %+v", task)
	}
}
