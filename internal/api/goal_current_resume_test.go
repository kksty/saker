package api

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/project"
)

func goalGuardFact(t *testing.T, s *Server) model.Fact {
	t.Helper()
	proof := addEvidenceFile(t, s.Store, s.CaseRoot, "in_goal/id/proof.txt", "proof.txt", "text/plain", []byte("goal guard proof"))
	fact, err := s.Store.AddFact(model.Fact{Kind: "artifact", Title: "goal guard observed", EvidenceIDs: []string{proof.ID}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Store.ReviewFact(model.Review{FactID: fact.ID, Verdict: "pass", VerifierRun: "goal-guard"}); err != nil {
		t.Fatal(err)
	}
	return fact
}

func TestBlankGoalIDsAreRejectedWithoutStampingOrFallingBack(t *testing.T) {
	s, p := newBindingServer(t)
	fact := goalGuardFact(t, s)
	first, err := p.Store.AddGoal(model.Goal{Statement: "第一个开放目标"})
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(2 * time.Millisecond)
	second, err := p.Store.AddGoal(model.Goal{Statement: "第二个开放目标"})
	if err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		method, path string
		body         any
	}{
		{http.MethodPost, "/api/goals/%20/complete", map[string]any{"from": []string{fact.ID}, "note": "空白 id"}},
		{http.MethodPost, "/api/goals/%20/met", map[string]any{"evidence_id": fact.EvidenceIDs[0], "note": "空白 id"}},
		{http.MethodPost, "/api/goals/%20/close", map[string]any{"reason": "空白 id"}},
		{http.MethodPut, "/api/goals/%20/coverage", map[string]any{"revision": 1, "coverage_manifest": map[string]any{"mode": "any", "source": "x"}}},
		{http.MethodPost, "/api/goals/%20/reopen", map[string]any{}},
	}
	for _, tc := range cases {
		rec := call(t, s, tc.method, tc.path, tc.body)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s %s = %d %s, want 400", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}
	for _, g := range p.Store.Goals() {
		if g.Met || g.Closed || g.CoverageScope != nil || g.CoverageManifest != nil || g.EvidenceID != "" {
			t.Fatalf("blank id changed goal %s: %+v", g.ID, g)
		}
	}
	for _, id := range []string{first.ID, second.ID} {
		if got := goalByIDFromStore(t, s, id); got.Met || got.Closed {
			t.Fatalf("goal %s changed by a blank-id request: %+v", id, got)
		}
	}
}

func TestBlankCompleteDoesNotFallBackToGoalAfterClosedGoal(t *testing.T) {
	s, p := newBindingServer(t)
	fact := goalGuardFact(t, s)
	closed, err := p.Store.AddGoal(model.Goal{Statement: "已关闭的旧目标"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Store.CloseGoal(closed.ID, "旧分支", "", ""); err != nil {
		t.Fatal(err)
	}
	time.Sleep(2 * time.Millisecond)
	open, err := p.Store.AddGoal(model.Goal{Statement: "当前开放目标"})
	if err != nil {
		t.Fatal(err)
	}
	rec := call(t, s, http.MethodPost, "/api/goals/%20/complete", map[string]any{
		"from": []string{fact.ID}, "note": "空白 id 不应盖章",
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("blank complete = %d %s, want 400", rec.Code, rec.Body.String())
	}
	if got := goalByIDFromStore(t, s, open.ID); got.Met || got.EvidenceID != "" {
		t.Fatalf("blank id stamped the open goal: %+v", got)
	}
	if got := goalByIDFromStore(t, s, closed.ID); got.Met || !got.Closed {
		t.Fatalf("blank id changed the closed goal: %+v", got)
	}
}

func TestResumeRejectsNonCurrentOpenGoalAndReportsCurrent(t *testing.T) {
	s, p := newBindingServer(t)
	first, err := p.Store.AddGoal(model.Goal{Statement: "旧开放目标"})
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(2 * time.Millisecond)
	second, err := p.Store.AddGoal(model.Goal{Statement: "新开放目标"})
	if err != nil {
		t.Fatal(err)
	}
	if err := p.SetPausedWithKind(true, project.PauseKindCommanderStandby); err != nil {
		t.Fatal(err)
	}
	s.SetPaused(true)
	s.RestorePauseKind(project.PauseKindCommanderStandby)

	rec := call(t, s, http.MethodPost, "/api/project/resume", map[string]any{"goal_id": first.ID})
	if rec.Code != http.StatusConflict {
		t.Fatalf("resume old open goal = %d %s, want 409", rec.Code, rec.Body.String())
	}
	var body struct {
		Code          string `json:"code"`
		CurrentGoalID string `json:"current_goal_id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Code != "goal_not_current" || body.CurrentGoalID != second.ID {
		t.Fatalf("resume old goal body = %+v, want goal_not_current/current %s", body, second.ID)
	}
	if !s.paused.Load() {
		t.Fatal("rejected resume cleared the pause")
	}
	if scope := s.consumeResumeScope(); scope != nil {
		t.Fatalf("rejected resume attached a scope: %+v", scope)
	}

	rec = call(t, s, http.MethodPost, "/api/project/resume", map[string]any{"goal_id": second.ID})
	if rec.Code != http.StatusOK {
		t.Fatalf("resume current goal = %d %s", rec.Code, rec.Body.String())
	}
	scope := s.consumeResumeScope()
	if scope == nil || scope.GoalID != second.ID || scope.Statement != second.Statement {
		t.Fatalf("resume scope = %+v, want current %s", scope, second.ID)
	}
}

func TestMigratedMultiOpenGoalsChooseLatestAndResumeRejectsOld(t *testing.T) {
	s, p := newBindingServer(t)
	old, err := p.Store.AddGoal(model.Goal{Statement: "迁移前的旧目标", Start: "旧起点"})
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(2 * time.Millisecond)
	latest, err := p.Store.AddGoal(model.Goal{Statement: "迁移前的最新目标"})
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Store.MigrateLegacyTaskDocument("", "operator"); err != nil {
		t.Fatal(err)
	}
	task, ok := p.Store.Document("task")
	if !ok {
		t.Fatal("migration did not create the task document")
	}
	current, _, hasCurrent := p.Store.CurrentGoal()
	if !hasCurrent || current.ID != latest.ID || task.Text != latest.Statement {
		t.Fatalf("migrated current = %+v task=%q, want latest %s", current, task.Text, latest.ID)
	}

	rec := call(t, s, http.MethodGet, "/api/board", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("board = %d %s", rec.Code, rec.Body.String())
	}
	var board struct {
		Goals struct {
			CurrentGoalID string `json:"current_goal_id"`
		} `json:"goals"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &board); err != nil {
		t.Fatal(err)
	}
	if board.Goals.CurrentGoalID != latest.ID {
		t.Fatalf("board current_goal_id = %q, want %q", board.Goals.CurrentGoalID, latest.ID)
	}

	if err := p.SetPausedWithKind(true, project.PauseKindCommanderStandby); err != nil {
		t.Fatal(err)
	}
	s.SetPaused(true)
	s.RestorePauseKind(project.PauseKindCommanderStandby)

	rec = call(t, s, http.MethodPost, "/api/project/resume", map[string]any{"goal_id": old.ID})
	if rec.Code != http.StatusConflict {
		t.Fatalf("resume migrated old goal = %d %s, want 409", rec.Code, rec.Body.String())
	}
	var body struct {
		Code          string `json:"code"`
		CurrentGoalID string `json:"current_goal_id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Code != "goal_not_current" || body.CurrentGoalID != latest.ID {
		t.Fatalf("resume migrated old goal body = %+v", body)
	}
}
