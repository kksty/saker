package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/project"
)

func decodeActions(t *testing.T, rec *httptest.ResponseRecorder) ProjectActions {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("board = %d: %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Actions *ProjectActions `json:"project_actions"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode board: %v", err)
	}
	if body.Actions == nil {
		t.Fatalf("operator board lost project_actions: %s", rec.Body.String())
	}
	return *body.Actions
}

func actionByID(t *testing.T, acts ProjectActions, id string) ProjectAction {
	t.Helper()
	for _, a := range acts.Actions {
		if a.ID == id {
			return a
		}
	}
	t.Fatalf("action %q missing from %+v", id, acts.Actions)
	return ProjectAction{}
}

func metGoal(t *testing.T, s *Server, statement string) model.Goal {
	t.Helper()
	e, err := s.Store.AddEvidence(model.Evidence{URI: "in_fixture/proof.txt"})
	if err != nil {
		t.Fatal(err)
	}
	f, err := s.Store.AddFact(model.Fact{Kind: "vuln", Title: statement + " 的依据", EvidenceIDs: []string{e.ID}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Store.ReviewFact(model.Review{FactID: f.ID, Verdict: "pass", VerifierRun: "run-fixture"}); err != nil {
		t.Fatal(err)
	}
	g, err := s.Store.AddGoal(model.Goal{Statement: statement, QuantifiedTarget: "至少一条已核验事实"})
	if err != nil {
		t.Fatal(err)
	}
	pinned, err := s.Store.PinGoal(g.ID, e.ID, "已核验", []string{f.ID})
	if err != nil {
		t.Fatal(err)
	}
	return pinned
}

func TestProjectActionsMetGoalWithPendingWork(t *testing.T) {
	s, _ := newBindingServer(t)
	metGoal(t, s, "拿到管理员权限")
	if _, err := s.Store.CreateIntent(model.Intent{Title: "继续验证影响面"}); err != nil {
		t.Fatal(err)
	}
	s.AutoPause("目标已完成：项目自动暂停")

	acts := decodeActions(t, call(t, s, http.MethodGet, "/api/board", nil))
	if acts.State.Kind != pauseKindCompletionStandby || !acts.State.Paused {
		t.Fatalf("state = %+v, want a completion stand-by", acts.State)
	}
	if acts.Facts.GoalsTotal != 1 || acts.Facts.GoalsOpen != 0 || acts.Facts.Pending != 1 {
		t.Fatalf("facts = %+v, want 1 goal met and 1 pending direction", acts.Facts)
	}
	resume := actionByID(t, acts, actionResume)
	if !resume.Enabled || resume.ReasonCode != reasonPausedCompletion {
		t.Fatalf("resume = %+v, want an enabled completion resume", resume)
	}
	found := false
	for _, n := range acts.Notes {
		if n.Code == reasonGoalMetPendingWork && strings.Contains(n.Text, "待办意图") {
			found = true
		}
	}
	if !found {
		t.Fatalf("notes = %+v, want the two-sided goal-met-with-work note", acts.Notes)
	}
}

func TestProjectActionsClosedProjectIsIdleNotPaused(t *testing.T) {
	s, _ := newBindingServer(t)
	metGoal(t, s, "拿到管理员权限")

	acts := decodeActions(t, call(t, s, http.MethodGet, "/api/board", nil))
	if acts.State.Paused || acts.State.Kind == pauseKindCompletionStandby {
		t.Fatalf("state = %+v, want completed idle rather than a pause", acts.State)
	}
	resume := actionByID(t, acts, actionResume)
	if resume.Enabled || resume.ReasonCode != reasonAlreadyRunning {
		t.Fatalf("resume = %+v, want a disabled already_running", resume)
	}
	if pause := actionByID(t, acts, actionPause); !pause.Enabled {
		t.Fatalf("pause = %+v, want manual pausing to stay available", pause)
	}
	if acts.Facts.GoalsMet != 1 || acts.Facts.Pending != 0 || acts.Facts.Unread != 0 {
		t.Fatalf("facts = %+v, want a closed project with no work", acts.Facts)
	}

	rec := call(t, s, http.MethodPost, "/api/project/resume", nil)
	if rec.Code != http.StatusConflict {
		t.Fatalf("resume = %d: %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Code    string `json:"code"`
		Error   string `json:"error"`
		Paused  bool   `json:"paused"`
		Resumed bool   `json:"resumed"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Code != resume.ReasonCode || body.Error != resume.Reason {
		t.Fatalf("handler code/error = %q/%q, button says %q/%q", body.Code, body.Error, resume.ReasonCode, resume.Reason)
	}
	if body.Paused || body.Resumed {
		t.Fatalf("refusal body = %+v, want unpaused and not resumed", body)
	}
}

func TestProjectFactsParkedDirectionIsNotPendingWork(t *testing.T) {
	parkedProject := func(t *testing.T) (*Server, model.Intent) {
		t.Helper()
		s, _ := newBindingServer(t)
		metGoal(t, s, "拿到管理员权限")
		in, err := s.Store.CreateIntent(model.Intent{Title: "等操作员决定是否重开"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.Store.UpdateIntent(in.ID, func(i *model.Intent) { i.Status = model.StatusParked }); err != nil {
			t.Fatal(err)
		}
		return s, in
	}

	s, _ := parkedProject(t)
	acts := decodeActions(t, call(t, s, http.MethodGet, "/api/board", nil))
	if acts.State.Paused || acts.State.Kind == pauseKindCompletionStandby {
		t.Fatalf("state = %+v, want completed idle", acts.State)
	}
	if acts.Facts.Pending != 0 {
		t.Fatalf("facts.Pending = %d, want 0: a parked direction is not pending work", acts.Facts.Pending)
	}
	if acts.Facts.Parked < 1 {
		t.Fatalf("facts.Parked = %d, want the parked direction counted separately", acts.Facts.Parked)
	}
	resume := actionByID(t, acts, actionResume)
	if resume.Enabled || resume.ReasonCode != reasonAlreadyRunning {
		t.Fatalf("resume = %+v, want no pause to resume", resume)
	}
	foundParkedNote := false
	for _, n := range acts.Notes {
		if strings.Contains(n.Text, "个待办意图") {
			t.Fatalf("notes = %+v, a parked direction was reported as queued work", acts.Notes)
		}
		if n.Code == reasonGoalMetPendingWork && strings.Contains(n.Text, "个已停放意图") {
			foundParkedNote = true
		}
	}
	if !foundParkedNote {
		t.Fatalf("notes = %+v, want the goal-met-with-parked-work note", acts.Notes)
	}
	if rec := call(t, s, http.MethodPost, "/api/project/resume", nil); rec.Code != http.StatusConflict {
		t.Fatalf("resume on idle = %d: %s, want 409", rec.Code, rec.Body.String())
	}

	s, in := parkedProject(t)
	if _, err := s.Store.UpdateIntent(in.ID, func(i *model.Intent) { i.Status = model.StatusPending }); err != nil {
		t.Fatal(err)
	}
	acts = decodeActions(t, call(t, s, http.MethodGet, "/api/board", nil))
	if acts.Facts.Pending != 1 || acts.Facts.Parked != 0 {
		t.Fatalf("facts = %+v, want 1 pending and 0 parked", acts.Facts)
	}
	if acts.State.Paused {
		t.Fatalf("state = %+v, a pending direction must still be dispatched without a pause", acts.State)
	}
	resume = actionByID(t, acts, actionResume)
	if resume.Enabled || resume.ReasonCode != reasonAlreadyRunning {
		t.Fatalf("resume = %+v, want no pause to resume", resume)
	}
	found := false
	for _, n := range acts.Notes {
		if n.Code == reasonGoalMetPendingWork && strings.Contains(n.Text, "待办意图") {
			found = true
		}
	}
	if !found {
		t.Fatalf("notes = %+v, want the two-sided goal-met-with-work note", acts.Notes)
	}
}

func TestProjectActionsManualPause(t *testing.T) {
	s, _ := newBindingServer(t)
	if rec := call(t, s, http.MethodPost, "/api/project/pause", nil); rec.Code != http.StatusOK {
		t.Fatalf("pause = %d: %s", rec.Code, rec.Body.String())
	}
	acts := decodeActions(t, call(t, s, http.MethodGet, "/api/board", nil))
	if pause := actionByID(t, acts, actionPause); pause.Enabled || pause.ReasonCode != reasonAlreadyPaused {
		t.Fatalf("pause = %+v, want already_paused", pause)
	}
	resume := actionByID(t, acts, actionResume)
	if !resume.Enabled || resume.ReasonCode != reasonPausedManual {
		t.Fatalf("resume = %+v, want an enabled manual resume", resume)
	}
}

func TestProjectActionsCloseoutInProgress(t *testing.T) {
	s, _ := newBindingServer(t)
	s.closeout.Store(true)
	t.Cleanup(func() { s.closeout.Store(false) })

	acts := decodeActions(t, call(t, s, http.MethodGet, "/api/board", nil))
	resume := actionByID(t, acts, actionResume)
	if resume.Enabled || resume.ReasonCode != reasonCloseoutInProgress {
		t.Fatalf("resume = %+v, want closeout_in_progress", resume)
	}
	rec := call(t, s, http.MethodPost, "/api/project/resume", nil)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), reasonCloseoutInProgress) {
		t.Fatalf("resume = %d: %s", rec.Code, rec.Body.String())
	}
}

func TestProjectActionsProviderFaultStaysResumable(t *testing.T) {
	s, p := newBindingServer(t)
	s.SetPaused(true)
	if p.IsPaused() {
		t.Fatal("fixture must not persist the pause")
	}

	acts := decodeActions(t, call(t, s, http.MethodGet, "/api/board", nil))
	if acts.State.Kind != pauseKindProviderFault {
		t.Fatalf("state = %+v, want provider_fault", acts.State)
	}
	resume := actionByID(t, acts, actionResume)
	if !resume.Enabled || resume.ReasonCode != reasonProviderFaultResume {
		t.Fatalf("resume = %+v, want the provider-fault recovery", resume)
	}
}

func TestProjectActionsRunningProject(t *testing.T) {
	s, _ := newBindingServer(t)
	acts := decodeActions(t, call(t, s, http.MethodGet, "/api/board", nil))
	if pause := actionByID(t, acts, actionPause); !pause.Enabled || pause.ReasonCode != reasonOK {
		t.Fatalf("pause = %+v, want enabled", pause)
	}
	if resume := actionByID(t, acts, actionResume); resume.Enabled || resume.ReasonCode != reasonAlreadyRunning {
		t.Fatalf("resume = %+v, want already_running", resume)
	}
	for _, action := range acts.Actions {
		if action.ID == "append_goal" {
			t.Fatalf("retired append_goal action is still advertised: %+v", action)
		}
	}
}

func TestProjectFactsContinuableRules(t *testing.T) {
	cases := []struct {
		name   string
		facts  ProjectFacts
		expect bool
	}{
		{"no ledger", ProjectFacts{}, true},
		{"no goals chartered", ProjectFacts{HasLedger: true}, true},
		{"every goal withdrawn", ProjectFacts{HasLedger: true, GoalsTotal: 1, GoalsClosed: 1}, true},
		{"goal not met", ProjectFacts{HasLedger: true, GoalsTotal: 1, GoalsActive: 1, GoalsOpen: 1}, true},
		{"stale receipt", ProjectFacts{HasLedger: true, GoalsTotal: 1, GoalsActive: 1, GoalsOpen: 1, GoalsStale: 1}, true},
		{"met with pending work", ProjectFacts{HasLedger: true, GoalsTotal: 1, GoalsActive: 1, GoalsMet: 1, Pending: 1}, true},
		{"met with unread message", ProjectFacts{HasLedger: true, GoalsTotal: 1, GoalsActive: 1, GoalsMet: 1, Unread: 1}, true},
		{"met with only parked directions", ProjectFacts{HasLedger: true, GoalsTotal: 1, GoalsActive: 1, GoalsMet: 1, Parked: 1}, true},
		{"met with nothing left", ProjectFacts{HasLedger: true, GoalsTotal: 1, GoalsActive: 1, GoalsMet: 1}, false},
	}
	for _, c := range cases {
		if got := c.facts.continuable(); got != c.expect {
			t.Errorf("%s: continuable = %v, want %v (%+v)", c.name, got, c.expect, c.facts)
		}
	}
}

func TestProjectActionsHiddenFromHarnessSession(t *testing.T) {
	s, _ := newBindingServer(t)
	rec := serveMux(t, s, harnessRequest(http.MethodGet, "/api/board"))
	if rec.Code != http.StatusOK {
		t.Fatalf("harness board = %d: %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "project_actions") {
		t.Fatalf("harness board carries the operator action contract: %s", rec.Body.String())
	}
}

func TestProjectActionsCreatedWithoutStartResumesExplicitly(t *testing.T) {
	s, p := newBindingServer(t)
	runner, commander := startAppendGoalDecider(t, s.Store)
	s.Decider = runner
	if _, err := s.Store.AddGoal(model.Goal{Statement: "拿到边界主机"}); err != nil {
		t.Fatal(err)
	}
	if err := p.SetPausedWithKind(true, project.PauseKindNotStarted); err != nil {
		t.Fatal(err)
	}
	s.SetPaused(true)
	s.RestorePauseKind(project.PauseKindNotStarted)
	runner.PauseFor("新建项目尚未开始：点「继续项目」让指挥官跑第一轮")

	acts := decodeActions(t, call(t, s, http.MethodGet, "/api/board", nil))
	if !acts.State.Paused || acts.State.Kind != pauseKindNotStarted {
		t.Fatalf("state = %+v, want paused/not_started", acts.State)
	}
	resume := actionByID(t, acts, actionResume)
	if !resume.Enabled || resume.ReasonCode != reasonPausedNotStarted {
		t.Fatalf("resume = %+v, want an enabled %s", resume, reasonPausedNotStarted)
	}
	if resume.ReasonCode == reasonPausedUnrecorded || resume.ReasonCode == reasonPausedManual {
		t.Fatalf("resume = %+v, the creation pause was attributed to a cause it does not have", resume)
	}
	time.Sleep(50 * time.Millisecond)
	if got := commander.count(); got != 0 {
		t.Fatalf("commander rounds = %d while the project is not started, want 0", got)
	}

	if rec := call(t, s, http.MethodPost, "/api/project/resume", nil); rec.Code != http.StatusOK {
		t.Fatalf("resume = %d: %s", rec.Code, rec.Body.String())
	}
	waitFor(t, 5*time.Second, func() bool { return commander.count() == 1 })
	if p.IsPaused() {
		t.Fatal("resume left the manifest paused")
	}
}

func TestResumeOnARunningProjectRefusesInsteadOfWakingAgain(t *testing.T) {
	s, p := newBindingServer(t)
	runner, commander := startAppendGoalDecider(t, s.Store)
	s.Decider = runner

	if rec := call(t, s, http.MethodPost, "/api/project/pause", nil); rec.Code != http.StatusOK {
		t.Fatalf("pause = %d: %s", rec.Code, rec.Body.String())
	}
	if rec := call(t, s, http.MethodPost, "/api/project/resume", nil); rec.Code != http.StatusOK {
		t.Fatalf("first resume = %d: %s", rec.Code, rec.Body.String())
	}
	waitFor(t, 5*time.Second, func() bool { return commander.count() == 1 })

	rec := call(t, s, http.MethodPost, "/api/project/resume", nil)
	if rec.Code != http.StatusConflict {
		t.Fatalf("second resume = %d: %s, want 409 %s", rec.Code, rec.Body.String(), reasonAlreadyRunning)
	}
	var body struct {
		Code    string   `json:"code"`
		Paused  bool     `json:"paused"`
		Resumed bool     `json:"resumed"`
		Next    []string `json:"next"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Code != reasonAlreadyRunning || body.Paused || body.Resumed {
		t.Fatalf("second resume = %+v, want %s with paused=false resumed=false", body, reasonAlreadyRunning)
	}
	if len(body.Next) != 0 {
		t.Fatalf("second resume next = %v, want none for a running project", body.Next)
	}
	time.Sleep(250 * time.Millisecond)
	if got := commander.count(); got != 1 {
		t.Fatalf("commander rounds = %d after a duplicate resume, want 1", got)
	}
	if p.IsPaused() {
		t.Fatal("duplicate resume wrote paused=true into the manifest")
	}
}
