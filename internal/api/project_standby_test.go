package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/decider"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/project"
)

func TestCommanderStandbyPausesProjectAndSparesTheAskingRound(t *testing.T) {
	s, p := newBindingServer(t)
	s.Decider = decider.NewRunner(s.Store, nil, "")
	s.Decider.ModelName = "fixture"
	s.Decider.Commander = func(context.Context, string, bool) (decider.RoundResult, error) {
		t.Error("standby did not stop the next commander round")
		return decider.RoundResult{}, nil
	}
	cmdRun, err := s.Store.AddRun(model.Run{Purpose: "commander"})
	if err != nil {
		t.Fatal(err)
	}
	cmdCtx, cmdCancel := context.WithCancel(context.Background())
	defer cmdCancel()
	cmdSettle := s.TrackPurposeRun(cmdRun.ID, cmdCancel)
	otherCtx, otherCancel := context.WithCancel(context.Background())
	defer otherCancel()
	otherSettle := s.TrackPurposeRun("r_other_purpose", otherCancel)

	mux := http.NewServeMux()
	s.Register(mux)
	do := func(request *http.Request) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, request)
		return rec
	}

	rec := do(httptest.NewRequest(http.MethodPost, "/api/project/standby",
		strings.NewReader(`{"reason":"目标不可达"}`)))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("operator standby = %d, want 403: %s", rec.Code, rec.Body.String())
	}

	req := httptest.NewRequest(http.MethodPost, "/api/project/standby",
		strings.NewReader(`{"reason":"目标不可达"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Saker-Actor", collab.CommanderID)
	req = req.WithContext(WithAgentSurface(req.Context()))
	rec = do(req)
	if rec.Code != http.StatusOK {
		t.Fatalf("commander standby = %d: %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Paused   bool `json:"paused"`
		Canceled int  `json:"canceled"`
		Reason   string
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if !out.Paused || out.Canceled != 1 {
		t.Fatalf("standby response = %+v, want paused with exactly the other run canceled", out)
	}
	if !s.paused.Load() || !s.Decider.Paused() {
		t.Fatal("standby did not gate the project and the commander")
	}
	if cause := otherSettle(); cause != model.CancelCausePause {
		t.Fatalf("other purpose run cause = %q, want the pause", cause)
	}
	select {
	case <-otherCtx.Done():
	default:
		t.Fatal("other purpose run was not canceled")
	}
	if cause := cmdSettle(); cause != "" {
		t.Fatalf("asking commander run was canceled: %q", cause)
	}
	if cmdCtx.Err() != nil {
		t.Fatal("asking commander run context was canceled")
	}
	if st := s.projectState(); st.Kind != pauseKindCommanderStandby || !strings.Contains(st.Reason, "目标不可达") {
		t.Fatalf("project state = %+v, want commander_standby with the reason", st)
	}
	if !containsKind(actionsKinds(s), "standby") {
		t.Fatalf("standby action not recorded: %v", actionsKinds(s))
	}
	m, err := project.Open(filepath.Dir(p.Dir))
	if err != nil {
		t.Fatal(err)
	}
	if !m.Get(p.ID).IsPaused() {
		t.Fatal("commander standby was not persisted")
	}
	if d := s.Decider.Run(context.Background(), "heartbeat", true); d != nil {
		t.Fatalf("paused commander ran after standby: %+v", d)
	}

	boardRec := do(httptest.NewRequest(http.MethodGet, "/api/board", nil))
	if boardRec.Code != http.StatusOK {
		t.Fatalf("board = %d: %s", boardRec.Code, boardRec.Body.String())
	}
	var boardBody struct {
		ProjectPaused    bool   `json:"project_paused"`
		ProjectPauseKind string `json:"project_pause_kind"`
	}
	if err := json.Unmarshal(boardRec.Body.Bytes(), &boardBody); err != nil {
		t.Fatal(err)
	}
	if !boardBody.ProjectPaused || boardBody.ProjectPauseKind != pauseKindCommanderStandby {
		t.Fatalf("board pause = %+v, want commander_standby", boardBody)
	}

	taskRevision := uint64(0)
	if task, ok := s.Store.Document("task"); ok {
		taskRevision = task.Revision
	}
	rec = do(httptest.NewRequest(http.MethodPut, "/api/documents/task", strings.NewReader(
		`{"text":"验证新入口","revision":`+strconv.FormatUint(taskRevision, 10)+`}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("task edit after commander standby = %d: %s", rec.Code, rec.Body.String())
	}
	if !s.paused.Load() || !s.Decider.Paused() || s.projectState().Kind != pauseKindCommanderStandby {
		t.Fatal("a task edit unexpectedly cleared the commander standby; it must be explicitly resumed")
	}
	rec = do(httptest.NewRequest(http.MethodPost, "/api/project/resume", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("explicit resume after commander standby = %d: %s", rec.Code, rec.Body.String())
	}
	if s.paused.Load() || s.Decider.Paused() {
		t.Fatal("explicit continue did not clear the commander standby")
	}
	if m, err = project.Open(filepath.Dir(p.Dir)); err != nil {
		t.Fatal(err)
	}
	if m.Get(p.ID).IsPaused() {
		t.Fatal("commander standby stayed in the manifest after the explicit continue")
	}
}

func TestProjectStandbyRequiresCommanderDeclaration(t *testing.T) {
	s, _ := newBindingServer(t)
	if _, err := s.Store.AddRun(model.Run{Purpose: "commander"}); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	s.Register(mux)
	do := func(req *http.Request) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}

	if rec := do(standbyRequest(t, `{"reason":"越权"}`)); rec.Code != http.StatusForbidden {
		t.Fatalf("operator standby = %d, want 403: %s", rec.Code, rec.Body.String())
	}
	undeclared := standbyRequest(t, `{"reason":"无声明"}`)
	undeclared = undeclared.WithContext(WithAgentSurface(undeclared.Context()))
	if rec := do(undeclared); rec.Code != http.StatusForbidden {
		t.Fatalf("undeclared standby = %d, want 403: %s", rec.Code, rec.Body.String())
	}
	if s.paused.Load() {
		t.Fatal("a refused standby paused the project")
	}
	identity := standbyRequest(t, `{"reason":"身份声明"}`)
	identity = identity.WithContext(WithIdentity(identity.Context(), collab.Identity{
		ProjectID: s.Project.ID, ParticipantID: collab.CommanderID,
	}))
	if rec := do(identity); rec.Code != http.StatusOK {
		t.Fatalf("identity-declared standby = %d: %s", rec.Code, rec.Body.String())
	}
	if !s.paused.Load() {
		t.Fatal("identity-declared standby did not pause the project")
	}
}

func TestProjectStandbyRequiresLiveCommanderRound(t *testing.T) {
	s, _ := newBindingServer(t)
	if _, live := s.liveCommanderRun(); live {
		t.Fatal("fixture already has a live commander run")
	}
	mux := http.NewServeMux()
	s.Register(mux)
	req := standbyRequest(t, `{"reason":"没有在跑的轮次"}`)
	req.Header.Set("X-Saker-Actor", collab.CommanderID)
	req = req.WithContext(WithAgentSurface(req.Context()))
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusConflict {
		t.Fatalf("standby without a live commander round = %d, want 409: %s", rec.Code, rec.Body.String())
	}
	if s.paused.Load() {
		t.Fatal("an invalid standby paused the project")
	}
	if containsKind(actionsKinds(s), "standby") {
		t.Fatal("an invalid standby was recorded as an action")
	}
}

func TestCommanderStandbyGoalAchievedRequiresMetGoal(t *testing.T) {
	s, _ := newBindingServer(t)
	if _, err := s.Store.AddGoal(model.Goal{Statement: "拿到管理员立足点"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Store.AddRun(model.Run{Purpose: "commander"}); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	s.Register(mux)
	do := func(req *http.Request) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}
	stop := func(body string) *httptest.ResponseRecorder {
		req := standbyRequest(t, body)
		req.Header.Set("X-Saker-Actor", collab.CommanderID)
		req = req.WithContext(WithAgentSurface(req.Context()))
		return do(req)
	}

	rec := stop(`{"reason":"目标已达成","stop_reason":"goal_achieved"}`)
	if rec.Code != http.StatusConflict {
		t.Fatalf("standby on an open goal = %d, want 409: %s", rec.Code, rec.Body.String())
	}
	if s.paused.Load() {
		t.Fatal("a refused goal_achieved standby paused the project")
	}
	if containsKind(actionsKinds(s), "standby") {
		t.Fatal("a refused goal_achieved standby was recorded as an action")
	}

	rec = stop(`{"reason":"授权阻塞","stop_reason":"blocked"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("blocked standby = %d: %s", rec.Code, rec.Body.String())
	}
	if !s.paused.Load() {
		t.Fatal("blocked standby did not pause the project")
	}

}

func TestProjectResumeWithGoalIDAttachesOneShotScope(t *testing.T) {
	s, p := newBindingServer(t)
	goal, err := s.Store.AddGoal(model.Goal{Statement: "继续打剩余候选"})
	if err != nil {
		t.Fatal(err)
	}
	if err := p.SetPausedWithKind(true, project.PauseKindCommanderStandby); err != nil {
		t.Fatal(err)
	}
	s.SetPaused(true)

	rec := call(t, s, http.MethodPost, "/api/project/resume", map[string]any{"goal_id": goal.ID})
	if rec.Code != http.StatusOK {
		t.Fatalf("resume with goal = %d: %s", rec.Code, rec.Body.String())
	}
	scope := s.consumeResumeScope()
	if scope == nil || scope.GoalID != goal.ID || scope.Statement != goal.Statement {
		t.Fatalf("resume scope = %+v, want goal %s", scope, goal.ID)
	}
	if again := s.consumeResumeScope(); again != nil {
		t.Fatalf("resume scope was not one-shot: %+v", again)
	}
	if s.paused.Load() {
		t.Fatal("resume did not clear the project pause")
	}
}

func TestParkRecordsBlockedPremisesAndReopenClearsThem(t *testing.T) {
	s, _ := newBindingServer(t)
	e, err := s.Store.AddEvidence(model.Evidence{
		IntentID: "in_1", Name: "proof.txt", URI: "in_1/raw/proof.txt",
		Digest: strings.Repeat("a", 64), Size: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	f, err := s.Store.AddFact(model.Fact{
		IntentID: "in_1", Kind: "host", Title: "36.103.230.85:443",
		ClaimVersion: 1, EvidenceIDs: []string{e.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Store.WithdrawFact(f.ID, "operator", "", "retracted"); err != nil {
		t.Fatal(err)
	}
	in, err := s.Store.CreateIntent(model.Intent{Title: "park me", FromFactIDs: []string{f.ID}})
	if err != nil {
		t.Fatal(err)
	}

	rec := call(t, s, http.MethodPost, "/api/intents/"+in.ID+"/park", map[string]any{"reason": "前提未复核"})
	if rec.Code != http.StatusOK {
		t.Fatalf("park = %d: %s", rec.Code, rec.Body.String())
	}
	var parked model.Intent
	if err := json.Unmarshal(rec.Body.Bytes(), &parked); err != nil {
		t.Fatal(err)
	}
	if len(parked.ParkedPremiseFactIDs) != 1 || parked.ParkedPremiseFactIDs[0] != f.ID {
		t.Fatalf("parked premise ids = %v, want %s", parked.ParkedPremiseFactIDs, f.ID)
	}
	if got := parked.ParkedPremiseClaims[f.ID]; got != 1 {
		t.Fatalf("parked claim version = %d, want 1", got)
	}
	if parked.ParkedAt == nil {
		t.Fatal("park did not record its timestamp")
	}

	rec = call(t, s, http.MethodPost, "/api/intents/"+in.ID+"/reopen", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("reopen = %d: %s", rec.Code, rec.Body.String())
	}
	var reopened model.Intent
	if err := json.Unmarshal(rec.Body.Bytes(), &reopened); err != nil {
		t.Fatal(err)
	}
	if reopened.Status != model.StatusPending {
		t.Fatalf("reopened status = %s", reopened.Status)
	}
	if len(reopened.ParkedPremiseFactIDs) != 0 || len(reopened.ParkedPremiseClaims) != 0 || reopened.ParkedAt != nil {
		t.Fatalf("reopen left the park snapshot behind: %+v", reopened)
	}
}

func standbyRequest(t *testing.T, body string) *http.Request {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/project/standby", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	return req
}

func actionsKinds(s *Server) []string {
	s.recentMu.Lock()
	defer s.recentMu.Unlock()
	kinds := make([]string, 0, len(s.recent))
	for _, a := range s.recent {
		kinds = append(kinds, a.Kind)
	}
	return kinds
}

func containsKind(kinds []string, want string) bool {
	for _, kind := range kinds {
		if kind == want {
			return true
		}
	}
	return false
}
