package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/decider"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/project"
)

func startCompletedIdleDecider(t *testing.T, s *Server) (*decider.Runner, *appendGoalCommander) {
	t.Helper()
	cmd := &appendGoalCommander{}
	r := decider.NewRunner(s.Store, nil, "")
	r.ModelName = "fixture"
	r.Commander = cmd.run
	r.Debounce = 5 * time.Millisecond
	r.Heartbeat = time.Hour
	r.Settled = s.CompletionIdle
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	r.Start(ctx)
	s.Decider = r
	return r, cmd
}

func TestCompletedIdleStaysUnpausedAndIgnoresAutomaticWakes(t *testing.T) {
	s, p := newBindingServer(t)
	seedStampedGoal(t, s.Store)
	r, cmd := startCompletedIdleDecider(t, s)

	acts := decodeActions(t, call(t, s, http.MethodGet, "/api/board", nil))
	if acts.State.Paused || acts.State.Kind == pauseKindCompletionStandby {
		t.Fatalf("state = %+v, want completed idle", acts.State)
	}
	if s.paused.Load() || p.IsPaused() || r.Paused() {
		t.Fatalf("completed idle is paused: server=%v manifest=%v decider=%v", s.paused.Load(), p.IsPaused(), r.Paused())
	}
	if acts.Facts.GoalsActive != 1 || acts.Facts.GoalsOpen != 0 || acts.Facts.Pending != 0 {
		t.Fatalf("facts = %+v, want every goal met with no pending work", acts.Facts)
	}

	for _, wake := range []string{
		"heartbeat", "fact", "watchdog", "settings", "host_ready", "message", "ledger",
		"deadline", "handoff", "restart", "retry", "dispatch_failed", decider.WakeExpansionReview,
	} {
		r.Wake(wake)
	}
	time.Sleep(300 * time.Millisecond)
	if got := cmd.count(); got != 0 {
		t.Fatalf("automatic wakes spent %d commander rounds on completed idle", got)
	}
	if s.paused.Load() || p.IsPaused() || r.Paused() {
		t.Fatal("automatic wakes paused a completed idle project")
	}
}

func TestOperatorMessageRunsOneSupplementaryRoundFromCompletedIdle(t *testing.T) {
	s, p := newBindingServer(t)
	seedStampedGoal(t, s.Store)
	r, cmd := startCompletedIdleDecider(t, s)

	if err := s.Store.NoteCommanderNativeMail("m-operator-1"); err != nil {
		t.Fatal(err)
	}
	r.Wake("message")
	waitFor(t, 5*time.Second, func() bool { return cmd.count() == 1 })
	waitFor(t, 5*time.Second, func() bool { return len(s.Store.CommanderAttention().Reasons) == 0 })
	time.Sleep(200 * time.Millisecond)
	if got := cmd.count(); got != 1 {
		t.Fatalf("operator message ran %d rounds, want 1", got)
	}
	if s.paused.Load() || p.IsPaused() || r.Paused() {
		t.Fatal("the supplementary round paused the completed project")
	}

	for _, wake := range []string{"heartbeat", "fact", "watchdog", "settings", "host_ready"} {
		r.Wake(wake)
	}
	time.Sleep(250 * time.Millisecond)
	if got := cmd.count(); got != 1 {
		t.Fatalf("the supplementary round looped into %d rounds", got)
	}
}

func TestTaskDocumentEditFromCompletedIdleCreatesGoalAndWakes(t *testing.T) {
	s, _ := newBindingServer(t)
	seedStampedGoal(t, s.Store)
	r, cmd := startCompletedIdleDecider(t, s)

	rec := call(t, s, http.MethodPut, "/api/documents/task", map[string]any{
		"text": "下一阶段：验证 10.0.0.8 的只读入口", "revision": 0,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("task edit after completion = %d: %s", rec.Code, rec.Body.String())
	}
	waitFor(t, 5*time.Second, func() bool { return cmd.count() == 1 })
	goal, _, ok := s.Store.CurrentGoal()
	if !ok || goal.Statement != "下一阶段：验证 10.0.0.8 的只读入口" {
		t.Fatalf("new task did not create an open goal: %+v ok=%v", goal, ok)
	}
	if s.paused.Load() || r.Paused() {
		t.Fatal("editing the task document paused the project")
	}
}

func TestManualPauseAndResumeOfCompletedIdleStaysIdle(t *testing.T) {
	s, p := newBindingServer(t)
	seedStampedGoal(t, s.Store)
	r, cmd := startCompletedIdleDecider(t, s)

	if rec := call(t, s, http.MethodPost, "/api/project/pause", nil); rec.Code != http.StatusOK {
		t.Fatalf("manual pause = %d: %s", rec.Code, rec.Body.String())
	}
	if !s.paused.Load() || !r.Paused() || !p.IsPaused() {
		t.Fatal("manual pause did not pause the completed project")
	}
	acts := decodeActions(t, call(t, s, http.MethodGet, "/api/board", nil))
	if !acts.State.Paused || acts.State.Kind != pauseKindManualPause {
		t.Fatalf("state = %+v, want manual_pause", acts.State)
	}
	if resume := actionByID(t, acts, actionResume); !resume.Enabled || resume.ReasonCode != reasonPausedManual {
		t.Fatalf("resume = %+v, want an enabled manual resume", resume)
	}

	if rec := call(t, s, http.MethodPost, "/api/project/resume", nil); rec.Code != http.StatusOK {
		t.Fatalf("resume from manual pause = %d: %s", rec.Code, rec.Body.String())
	}
	if s.paused.Load() || r.Paused() || p.IsPaused() {
		t.Fatal("manual resume left the completed project paused")
	}
	time.Sleep(200 * time.Millisecond)
	if got := cmd.count(); got != 0 {
		t.Fatalf("resuming completed idle spent %d commander rounds", got)
	}

	if err := s.Store.NoteCommanderNativeMail("m-operator-2"); err != nil {
		t.Fatal(err)
	}
	r.Wake("message")
	waitFor(t, 5*time.Second, func() bool { return cmd.count() == 1 })
}

func TestLegacyCompletionStandbyMigrationIsIdempotentWithoutWake(t *testing.T) {
	s, p := newBindingServer(t)
	seedStampedGoal(t, s.Store)
	r, cmd := startCompletedIdleDecider(t, s)
	if err := p.SetPausedWithKind(true, project.PauseKindCompletionStandby); err != nil {
		t.Fatal(err)
	}
	s.SetPaused(true)
	s.RestorePauseKind(project.PauseKindCompletionStandby)
	r.PauseFor("目标已完成：旧完成待命")

	acts := decodeActions(t, call(t, s, http.MethodGet, "/api/board", nil))
	if acts.State.Paused || acts.State.Kind == pauseKindCompletionStandby {
		t.Fatalf("legacy completion standby was not migrated: %+v", acts.State)
	}
	if s.paused.Load() || p.IsPaused() || p.PauseKindOf() != "" || r.Paused() {
		t.Fatalf("migration left a pause: server=%v manifest=%v kind=%q decider=%v",
			s.paused.Load(), p.IsPaused(), p.PauseKindOf(), r.Paused())
	}
	time.Sleep(150 * time.Millisecond)
	if got := cmd.count(); got != 0 {
		t.Fatalf("migration woke the commander %d times", got)
	}
	if s.MigrateLegacyCompletionStandby() {
		t.Fatal("a second migration reported a change")
	}
	if again := s.projectActions(); again.State.Paused {
		t.Fatalf("migration is not idempotent: %+v", again.State)
	}
	time.Sleep(150 * time.Millisecond)
	if got := cmd.count(); got != 0 {
		t.Fatalf("repeated migration woke the commander %d times", got)
	}
}

func TestCompletionStandbyMigrationKeepsOtherPausesAndOpenWork(t *testing.T) {
	for _, tc := range []struct {
		name string
		kind string
	}{
		{"manual", project.PauseKindManualPause},
		{"commander", project.PauseKindCommanderStandby},
		{"not started", project.PauseKindNotStarted},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, p := newBindingServer(t)
			seedStampedGoal(t, s.Store)
			if err := p.SetPausedWithKind(true, tc.kind); err != nil {
				t.Fatal(err)
			}
			s.SetPaused(true)
			s.RestorePauseKind(tc.kind)
			if s.MigrateLegacyCompletionStandby() {
				t.Fatalf("migration cleared %s pause", tc.name)
			}
			if !s.paused.Load() || !p.IsPaused() || p.PauseKindOf() != tc.kind {
				t.Fatalf("migration changed %s pause: server=%v manifest=%v kind=%q",
					tc.name, s.paused.Load(), p.IsPaused(), p.PauseKindOf())
			}
			if got := s.projectState().Kind; got != tc.kind {
				t.Fatalf("kind = %q, want %q", got, tc.kind)
			}
		})
	}

	t.Run("provider fault", func(t *testing.T) {
		s, _ := newBindingServer(t)
		seedStampedGoal(t, s.Store)
		s.SetPaused(true)
		if s.MigrateLegacyCompletionStandby() || !s.paused.Load() {
			t.Fatal("migration cleared the provider-fault pause")
		}
		if got := s.projectState().Kind; got != pauseKindProviderFault {
			t.Fatalf("kind = %q, want %q", got, pauseKindProviderFault)
		}
	})

	t.Run("completion standby with pending work", func(t *testing.T) {
		s, p := newBindingServer(t)
		seedStampedGoal(t, s.Store)
		if _, err := s.Store.CreateIntent(model.Intent{Title: "仍需派发"}); err != nil {
			t.Fatal(err)
		}
		if err := p.SetPausedWithKind(true, project.PauseKindCompletionStandby); err != nil {
			t.Fatal(err)
		}
		s.SetPaused(true)
		s.RestorePauseKind(project.PauseKindCompletionStandby)
		if s.MigrateLegacyCompletionStandby() {
			t.Fatal("migration cleared a completion pause that still has pending work")
		}
		if !s.paused.Load() || !p.IsPaused() {
			t.Fatal("pending-work completion pause was cleared")
		}
	})
}

func TestLegacyCompletionStandbyClearsForOperatorMessageWithUnreadInput(t *testing.T) {
	s, p := newBindingServer(t)
	seedStampedGoal(t, s.Store)
	s.AutoPause("目标已完成：测试自动暂停")
	s.NativeInbox = func(participant, after string) ([]NativeMessage, error) {
		if participant != collab.CommanderID {
			return nil, nil
		}
		return []NativeMessage{{IOAMessageID: "m1", EventID: "e1", From: collab.OperatorID,
			To: participant, Text: "补测说明", Status: "saved"}}, nil
	}
	if s.projectFactsLocked().completionIdle() {
		t.Fatal("fixture should have unread operator input")
	}
	if !s.paused.Load() {
		t.Fatal("fixture is not in legacy completion standby")
	}
	s.PrepareForOperatorMessage()
	if s.paused.Load() || p.IsPaused() || p.PauseKindOf() != "" {
		t.Fatalf("operator message did not clear legacy completion standby: server=%v kind=%q",
			s.paused.Load(), p.PauseKindOf())
	}
	if s.projectState().Paused {
		t.Fatal("state still reports a pause after the operator message")
	}
}

func metGoalWithUnwaivedBlindSpot(t *testing.T, s *Server) model.Goal {
	t.Helper()
	e, err := s.Store.AddEvidence(model.Evidence{URI: "in_fixture/proof.txt"})
	if err != nil {
		t.Fatal(err)
	}
	f, err := s.Store.AddFact(model.Fact{Kind: "host", Title: "盖章依据", EvidenceIDs: []string{e.ID}})
	if err != nil {
		t.Fatal(err)
	}
	g, err := s.Store.AddGoal(model.Goal{Statement: "带未豁免盲区的目标"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Store.PinGoalByRun(g.ID, e.ID, "盖章", []string{f.ID}, "", &model.CoverageReceipt{
		TotalKnown: true,
		Total:      3,
		Covered:    1,
		Untested:   2,
		BlindSpots: []model.ReceiptItem{{Key: "10.0.0.5|endpoint|/web/b|auth=anonymous", Title: "未测", Reason: "未测"}},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Store.SetGoalCoverageScope(g.ID, &model.GoalCoverage{PathPrefixes: []string{"/web"}}); err != nil {
		t.Fatal(err)
	}
	return g
}

func TestCompletedIdleMatchesRunnerWorkFinishedForBlindSpotsAndFailedPending(t *testing.T) {
	t.Run("unwaived blind spot", func(t *testing.T) {
		s, p := newBindingServer(t)
		metGoalWithUnwaivedBlindSpot(t, s)
		facts := s.projectFactsLocked()
		if facts.completionReady() || facts.completionIdle() {
			t.Fatalf("an unwaived blind spot was called completed idle: %+v", facts)
		}
		if err := p.SetPausedWithKind(true, project.PauseKindCompletionStandby); err != nil {
			t.Fatal(err)
		}
		s.SetPaused(true)
		s.RestorePauseKind(project.PauseKindCompletionStandby)
		if s.MigrateLegacyCompletionStandby() {
			t.Fatal("an unwaived blind spot cleared legacy completion standby")
		}
		if !s.paused.Load() || !p.IsPaused() {
			t.Fatal("an unwaived blind spot was migrated to idle")
		}
		if st := s.projectState(); !st.Paused || st.Kind != pauseKindCompletionStandby {
			t.Fatalf("state = %+v, want the legacy completion standby kept", st)
		}
	})

	t.Run("failed pending direction", func(t *testing.T) {
		s, p := newBindingServer(t)
		seedStampedGoal(t, s.Store)
		in, err := s.Store.CreateIntent(model.Intent{Title: "上一轮失败"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.Store.UpdateIntent(in.ID, func(i *model.Intent) {
			i.StoppedBy = ""
			i.StoppedReason = "运行失败：传输"
		}); err != nil {
			t.Fatal(err)
		}
		facts := s.projectFactsLocked()
		if facts.completionReady() || facts.completionIdle() {
			t.Fatalf("a failed pending direction was called completed idle: %+v", facts)
		}
		if facts.Pending != 1 || facts.Stopped != 0 {
			t.Fatalf("facts = %+v, want the failed pending direction counted as pending work", facts)
		}
		if err := p.SetPausedWithKind(true, project.PauseKindCompletionStandby); err != nil {
			t.Fatal(err)
		}
		s.SetPaused(true)
		s.RestorePauseKind(project.PauseKindCompletionStandby)
		if s.MigrateLegacyCompletionStandby() {
			t.Fatal("a failed pending direction cleared legacy completion standby")
		}
		if !s.paused.Load() || !p.IsPaused() {
			t.Fatal("a failed pending direction was migrated to idle")
		}
	})
}

func pauseForRestart(t *testing.T, s *Server, p *project.Project, r *decider.Runner) {
	t.Helper()
	if err := p.SetPausedWithKind(true, project.PauseKindRestart); err != nil {
		t.Fatal(err)
	}
	s.SetPaused(true)
	s.RestorePauseKind(project.PauseKindRestart)
	if r != nil {
		r.PauseFor("控制面重启")
	}
}

func TestResumeAfterRestartWakesUnreadOperatorInputExactlyOnce(t *testing.T) {
	s, p := newBindingServer(t)
	seedStampedGoal(t, s.Store)
	r, cmd := startCompletedIdleDecider(t, s)
	s.NativeInbox = func(participant, after string) ([]NativeMessage, error) {
		if participant != collab.CommanderID {
			return nil, nil
		}
		return []NativeMessage{{IOAMessageID: "m1", EventID: "e1", From: collab.OperatorID,
			To: participant, Text: "重启期间的补测消息", Status: "saved"}}, nil
	}
	pauseForRestart(t, s, p, r)

	s.ResumeAfterRestart()
	if s.paused.Load() || r.Paused() || p.IsPaused() {
		t.Fatal("restart recovery left the completed idle project paused")
	}
	waitFor(t, 5*time.Second, func() bool { return cmd.count() == 1 })
	waitFor(t, 5*time.Second, func() bool { return len(s.Store.CommanderAttention().Reasons) == 0 })
	time.Sleep(200 * time.Millisecond)
	if got := cmd.count(); got != 1 {
		t.Fatalf("restart recovery ran %d rounds for one unread operator message, want 1", got)
	}
}

func TestResumeAfterRestartHandlesPersistentNativeRequestAttention(t *testing.T) {
	s, p := newBindingServer(t)
	seedStampedGoal(t, s.Store)
	r, cmd := startCompletedIdleDecider(t, s)
	if err := s.Store.NoteCommanderNativeMail("m-pending"); err != nil {
		t.Fatal(err)
	}
	if !s.nativeRequestAttention() {
		t.Fatal("fixture has no persistent native_request attention")
	}
	pauseForRestart(t, s, p, r)

	s.ResumeAfterRestart()
	waitFor(t, 5*time.Second, func() bool { return cmd.count() == 1 })
	waitFor(t, 5*time.Second, func() bool { return len(s.Store.CommanderAttention().Reasons) == 0 })
	time.Sleep(200 * time.Millisecond)
	if got := cmd.count(); got != 1 {
		t.Fatalf("restart recovery ran %d rounds for one persistent native request, want 1", got)
	}
	if s.paused.Load() || r.Paused() {
		t.Fatal("restart recovery left the native request round paused")
	}
}

func TestOperatorInputIgnoresInstructionNotices(t *testing.T) {
	s, _ := newBindingServer(t)
	seedStampedGoal(t, s.Store)
	s.NativeInbox = func(participant, after string) ([]NativeMessage, error) {
		if participant != collab.CommanderID {
			return nil, nil
		}
		return []NativeMessage{{IOAMessageID: "i1", EventID: "e-i1", From: collab.OperatorID,
			To: participant, Kind: "instruction", Text: "永久消息已更新", Status: "saved"}}, nil
	}
	if state := s.operatorInputState(); state.Messages != 0 || state.Notices != 1 {
		t.Fatalf("instruction notice was counted as operator input: %+v", state)
	}
	if facts := s.projectFactsLocked(); !facts.completionIdle() {
		t.Fatalf("instruction notice blocked completed idle: %+v", facts)
	}
}

func TestSavingInstructionInCompletedIdleRunsOnce(t *testing.T) {
	s, _ := newBindingServer(t)
	seedStampedGoal(t, s.Store)
	_, cmd := startCompletedIdleDecider(t, s)
	var posts []PostMessageRequest
	s.PostMessage = func(_ context.Context, req PostMessageRequest) (string, error) {
		posts = append(posts, req)
		return "ioa-instruction", nil
	}
	rec := call(t, s, http.MethodPost, "/api/instructions", map[string]any{"text": "只读补测时保留原件", "idempotency_key": "k-instruction"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("save instruction = %d: %s", rec.Code, rec.Body.String())
	}
	waitFor(t, 5*time.Second, func() bool { return cmd.count() == 1 })
	if len(posts) == 0 || posts[0].Kind != "instruction" || posts[0].From != collab.OperatorID || posts[0].ToParticipantID != collab.CommanderID {
		t.Fatalf("instruction notices = %+v, want one operator instruction notice to the commander", posts)
	}
	time.Sleep(200 * time.Millisecond)
	if got := cmd.count(); got != 1 {
		t.Fatalf("saving one instruction ran %d commander rounds, want 1", got)
	}
}

func TestGoalAchievedStandbyKeepsCompletedIdleAndOperatorMessageStillRuns(t *testing.T) {
	s, p := newBindingServer(t)
	seedStampedGoal(t, s.Store)
	r, cmd := startCompletedIdleDecider(t, s)
	if _, err := s.Store.AddRun(model.Run{Purpose: "commander", Node: "local"}); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	s.Register(mux)
	req := standbyRequest(t, `{"reason":"目标已达成","stop_reason":"goal_achieved"}`)
	req.Header.Set("X-Saker-Actor", collab.CommanderID)
	req = req.WithContext(WithAgentSurface(req.Context()))
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("goal_achieved standby = %d: %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Paused     bool   `json:"paused"`
		Completed  bool   `json:"completed"`
		Idle       bool   `json:"idle"`
		StopReason string `json:"stop_reason"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Paused || !out.Completed || !out.Idle || out.StopReason != stopReasonGoalAchieved {
		t.Fatalf("goal_achieved standby response = %+v, want completed idle without a pause", out)
	}
	if s.paused.Load() || p.IsPaused() || p.PauseKindOf() != "" || r.Paused() {
		t.Fatalf("goal_achieved paused the completed project: server=%v manifest=%v kind=%q decider=%v",
			s.paused.Load(), p.IsPaused(), p.PauseKindOf(), r.Paused())
	}
	if st := s.projectState(); st.Paused {
		t.Fatalf("goal_achieved state = %+v, want idle", st)
	}
	if !containsKind(actionsKinds(s), "goal_achieved") || containsKind(actionsKinds(s), "standby") {
		t.Fatalf("goal_achieved audit actions = %v, want goal_achieved without standby", actionsKinds(s))
	}
	s.recentMu.Lock()
	for _, action := range s.recent {
		if action.Kind == "goal_achieved" && strings.Contains(action.Text, "指挥官请求停止项目") {
			s.recentMu.Unlock()
			t.Fatalf("goal_achieved was audited as a stop request: %+v", action)
		}
	}
	s.recentMu.Unlock()

	if err := s.Store.NoteCommanderNativeMail("m-after-goal-achieved"); err != nil {
		t.Fatal(err)
	}
	r.Wake("message")
	waitFor(t, 5*time.Second, func() bool { return cmd.count() == 1 })
	waitFor(t, 5*time.Second, func() bool { return len(s.Store.CommanderAttention().Reasons) == 0 })
	time.Sleep(200 * time.Millisecond)
	if got := cmd.count(); got != 1 {
		t.Fatalf("operator message after goal_achieved ran %d rounds, want 1", got)
	}
}

func TestGoalAchievedStandbyReportsIdleFromUnreadCompletionState(t *testing.T) {
	s, p := newBindingServer(t)
	seedStampedGoal(t, s.Store)
	if _, err := s.Store.AddRun(model.Run{Purpose: "commander", Node: "local"}); err != nil {
		t.Fatal(err)
	}
	s.NativeInbox = func(participant, after string) ([]NativeMessage, error) {
		if participant != collab.CommanderID {
			return nil, nil
		}
		return []NativeMessage{{IOAMessageID: "m-unread", EventID: "e-unread", From: collab.OperatorID,
			To: participant, Text: "还有一条未读补测消息", Status: "saved"}}, nil
	}
	if s.projectFactsLocked().completionIdle() {
		t.Fatal("fixture should not be completion idle with unread input")
	}
	mux := http.NewServeMux()
	s.Register(mux)
	req := standbyRequest(t, `{"reason":"目标已达成","stop_reason":"goal_achieved"}`)
	req.Header.Set("X-Saker-Actor", collab.CommanderID)
	req = req.WithContext(WithAgentSurface(req.Context()))
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("goal_achieved standby = %d: %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Paused    bool `json:"paused"`
		Completed bool `json:"completed"`
		Idle      bool `json:"idle"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Paused || !out.Completed || out.Idle {
		t.Fatalf("goal_achieved response = %+v, want completed but not idle while unread input remains", out)
	}
	if s.paused.Load() || p.IsPaused() {
		t.Fatal("goal_achieved paused a project with unread operator input")
	}
	if !containsKind(actionsKinds(s), "goal_achieved") || containsKind(actionsKinds(s), "standby") {
		t.Fatalf("goal_achieved audit actions = %v, want goal_achieved without standby", actionsKinds(s))
	}
}
