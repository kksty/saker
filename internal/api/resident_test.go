package api

// Resident B executor sessions. R1 keeps the harness session between runs of
// the same direction so a later dispatch continues the conversation instead of
// rebuilding it. Residency is opt-in (--resident-idle), B-only, and never starts
// a model turn by itself: dispatch/retry still owns execution.

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kksty/saker/internal/aopexec"
	"github.com/kksty/saker/internal/executor"
	"github.com/kksty/saker/internal/model"
)

// residentExec records requests, leaves a resumable session marker behind after
// each turn, and records idle closes. It is the control-plane half of the AOP
// contract; no harness process is involved.
type residentExec struct {
	mu     sync.Mutex
	seq    int
	reqs   []executor.Request
	closed []string
}

func (e *residentExec) Name() string { return "resident" }

func (e *residentExec) Run(_ context.Context, req executor.Request, emit func(executor.Event)) (executor.Result, error) {
	e.mu.Lock()
	e.reqs = append(e.reqs, req)
	e.mu.Unlock()
	e.mu.Lock()
	e.seq++
	seq := e.seq
	e.mu.Unlock()
	session := fmt.Sprintf("sess-%s-%d", req.IntentID, seq)
	if info, ok := aopexec.ReadSession(req.WorkDir); ok && req.Resume {
		// A resume continues the host's same session; it does not mint a new id.
		session = info.Session
	}
	_ = aopexec.WriteSession(req.WorkDir, aopexec.SessionInfo{
		Node: "local", URL: "http://resident.invalid", Agent: "local", Session: session,
	})
	emit(executor.Event{Kind: executor.KindSession, SessionID: session, Text: "resident"})
	return executor.Result{ExitCode: 0, StopReason: "completed"}, nil
}

func (e *residentExec) CanResume(_, workDir string) bool {
	_, ok := aopexec.ReadSession(workDir)
	return ok
}

func (e *residentExec) CloseSession(_ context.Context, _, workDir, _ string) error {
	e.mu.Lock()
	e.closed = append(e.closed, workDir)
	e.mu.Unlock()
	// The marker is the transport-local pointer; a closed session must not leave
	// one behind or the next dispatch would try to continue a dead session.
	return os.Remove(filepath.Join(workDir, ".saker", "aop-session.json"))
}

func (e *residentExec) requests() []executor.Request {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]executor.Request(nil), e.reqs...)
}

func (e *residentExec) closes() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return len(e.closed)
}

func newResidentFixture(t *testing.T, swarm bool, idle time.Duration) (*Server, *residentExec, model.Intent) {
	t.Helper()
	s, p := newBindingServer(t)
	ex := &residentExec{}
	s.Exec = ex
	s.ResidentIdle = idle
	s.LocalNode = "local"
	if swarm {
		if err := p.SetSwarm(true); err != nil {
			t.Fatal(err)
		}
	}
	in, err := p.Store.CreateIntent(model.Intent{Title: "驻留意图", Description: "d", Eval: "留下结果"})
	if err != nil {
		t.Fatal(err)
	}
	return s, ex, in
}

func runAndWait(t *testing.T, s *Server, id string) string {
	t.Helper()
	runID, err := s.StartRun(id)
	if err != nil {
		t.Fatalf("StartRun(%s) = %v", id, err)
	}
	if !s.WaitIdle(3 * time.Second) {
		t.Fatalf("run %s did not finish", runID)
	}
	return runID
}

// reopen makes the direction eligible for another dispatch while keeping the
// previous run as its session pointer: the shape a later resident dispatch sees
// after a failure, a release, or an operator reopen.
func reopen(t *testing.T, s *Server, id string) model.Intent {
	t.Helper()
	in, err := s.Store.UpdateIntent(id, func(i *model.Intent) { i.Status = model.StatusPending })
	if err != nil {
		t.Fatalf("reopen %s failed: %v", id, err)
	}
	return in
}

func TestResidentExecutorResumesSessionAcrossRuns(t *testing.T) {
	s, ex, in := newResidentFixture(t, true, time.Hour)
	first := runAndWait(t, s, in.ID)
	reqs := ex.requests()
	if len(reqs) != 1 || reqs[0].Resume {
		t.Fatalf("first dispatch = %+v; want a fresh session", reqs)
	}

	// A message that arrived while the direction was idle must ride the resumed
	// run's prompt: the session is resident across the message gap, but it is
	// still the existing inbox contract that delivers the text.
	if _, _, err := s.Store.AddMessage(model.Message{
		ProjectID: firstProjectID(s), FromParticipantID: "pt_peer", ToParticipantID: "pt_" + in.ID,
		Kind: "question", Text: "驻留期间的问题", Status: model.MessageQueued,
	}); err != nil {
		t.Fatal(err)
	}
	cur := reopen(t, s, in.ID)
	if cur.RunID != first {
		t.Fatalf("reopen moved the session pointer: %s != %s", cur.RunID, first)
	}
	second := runAndWait(t, s, in.ID)
	reqs = ex.requests()
	if len(reqs) != 2 {
		t.Fatalf("requests = %d, want 2", len(reqs))
	}
	if !reqs[1].Resume {
		t.Fatal("second dispatch did not resume the resident session")
	}
	if !strings.Contains(reqs[1].Prompt, "驻留期间的问题") {
		t.Fatalf("resumed prompt did not carry the queued message:\n%s", reqs[1].Prompt)
	}
	run, ok := s.Store.GetRun(second)
	if !ok || run.ContinuedFrom != first {
		t.Fatalf("second run = %+v; want continued_from=%s", run, first)
	}
	firstRun, _ := s.Store.GetRun(first)
	if firstRun.SessionID == "" || run.SessionID != firstRun.SessionID {
		t.Fatalf("session ids = %q / %q; a resident resume must keep one host session", firstRun.SessionID, run.SessionID)
	}
	if !strings.Contains(strings.Join(run.Infos, "；"), "驻留会话") {
		t.Fatalf("second run does not record residency: %v", run.Infos)
	}
}

func TestResidentExecutorIsOffInAModeAndWithoutIdleWindow(t *testing.T) {
	for _, tc := range []struct {
		name  string
		swarm bool
		idle  time.Duration
	}{
		{"A mode", false, time.Hour},
		{"resident disabled", true, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, ex, in := newResidentFixture(t, tc.swarm, tc.idle)
			runAndWait(t, s, in.ID)
			reopen(t, s, in.ID)
			runAndWait(t, s, in.ID)
			reqs := ex.requests()
			if len(reqs) != 2 || reqs[1].Resume {
				t.Fatalf("requests = %+v; want a fresh second session", reqs)
			}
		})
	}
}

func TestResidentSessionIdleCloseFreesTheSession(t *testing.T) {
	s, ex, in := newResidentFixture(t, true, time.Minute)
	runID := runAndWait(t, s, in.ID)
	if ex.closes() != 0 {
		t.Fatal("a fresh session was closed before it idled")
	}
	// Age the settled run past the residency window.
	past := time.Now().Add(-2 * time.Minute)
	if _, err := s.Store.UpdateRun(runID, func(r *model.Run) {
		r.StartedAt = past
		r.EndedAt = &past
	}); err != nil {
		t.Fatal(err)
	}
	s.reapResidentSessions()
	if ex.closes() != 1 {
		t.Fatalf("idle reaper closes = %d, want 1", ex.closes())
	}
	if _, ok := aopexec.ReadSession(filepath.Join(s.CaseRoot, in.ID)); ok {
		t.Fatal("closed resident session left a resume marker behind")
	}

	// A closed resident session is gone: the next dispatch opens fresh and still
	// delivers the ledger's queued work.
	reopen(t, s, in.ID)
	runAndWait(t, s, in.ID)
	reqs := ex.requests()
	if len(reqs) != 2 || reqs[1].Resume {
		t.Fatalf("dispatch after idle close = %+v; want a fresh session", reqs)
	}
}

// Idle residency must not create model turns. A queued message waits for a run;
// only dispatch/retry starts one.
func TestResidentSessionDoesNotWakeOnItsOwn(t *testing.T) {
	s, ex, in := newResidentFixture(t, true, time.Hour)
	runAndWait(t, s, in.ID)
	before := len(s.Store.Runs())
	if _, _, err := s.Store.AddMessage(model.Message{
		ProjectID: firstProjectID(s), FromParticipantID: "pt_peer", ToParticipantID: "pt_" + in.ID,
		Kind: "question", Text: "会唤醒吗", Status: model.MessageQueued,
	}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	if after := len(s.Store.Runs()); after != before {
		t.Fatalf("an idle resident session started a run: %d -> %d", before, after)
	}
	if got := len(ex.requests()); got != 1 {
		t.Fatalf("idle message reached the executor: %d requests", got)
	}
}

func firstProjectID(s *Server) string {
	if s.Project == nil {
		return ""
	}
	return s.Project.ID
}

// Deleting a project must close the sessions it holds even when the resident
// flag is off: the case tree is about to leave, and a host session pointing at
// it would outlive the directory. This is an A-mode case on purpose.
func TestProjectCloseReleasesSessionsOutsideResidentMode(t *testing.T) {
	s, ex, in := newResidentFixture(t, false, 0)
	runID := runAndWait(t, s, in.ID)
	if _, ok := aopexec.ReadSession(filepath.Join(s.CaseRoot, in.ID)); !ok {
		t.Fatal("fixture: the run did not leave a session marker")
	}
	if n := s.CloseProjectSessions("项目删除"); n != 1 {
		t.Fatalf("closed = %d, want 1", n)
	}
	if ex.closes() != 1 {
		t.Fatalf("executor closes = %d, want 1", ex.closes())
	}
	if run, ok := s.Store.GetRun(runID); !ok || !run.SessionClosed {
		t.Fatalf("run pointer not marked closed: %+v", run)
	}
	if _, ok := aopexec.ReadSession(filepath.Join(s.CaseRoot, in.ID)); ok {
		t.Fatal("closed session marker survived project close")
	}
}

// A handoff replaces the session. The replaced resident session must be closed
// and its pointer marked closed before the replacement writes a new marker, or
// the old host session would leak with no marker the idle sweep can find.
func TestResidentHandoffClosesReplacedSession(t *testing.T) {
	s, ex, in := newResidentFixture(t, true, time.Hour)
	first := runAndWait(t, s, in.ID)
	if _, err := s.Store.UpdateRun(first, func(r *model.Run) { r.BriefPath = ".saker/briefs/" + r.ID + ".md" }); err != nil {
		t.Fatal(err)
	}
	reopen(t, s, in.ID)
	_, _, runID, err := s.HandoffIntent(context.Background(), in.ID, "", "接替", 0)
	if err != nil {
		t.Fatalf("handoff = %v", err)
	}
	if !s.WaitIdle(3 * time.Second) {
		t.Fatal("replacement run did not finish")
	}
	if ex.closes() != 1 {
		t.Fatalf("replaced session closes = %d, want 1", ex.closes())
	}
	old, _ := s.Store.GetRun(first)
	if !old.SessionClosed {
		t.Fatal("replaced run pointer was not marked closed")
	}
	replacement, ok := s.Store.GetRun(runID)
	if !ok || replacement.SessionID == "" || replacement.SessionID == old.SessionID {
		t.Fatalf("replacement = %+v; want a fresh session id", replacement)
	}
}

// The cross-intent handoff section must reach the actual dispatch prompt, not
// just build in isolation: the new session has no conversation, so the ledger
// pointers are the only continuity the model gets.
func TestDispatchPromptCarriesCrossIntentHandoff(t *testing.T) {
	s, p := newBindingServer(t)
	if err := p.SetSwarm(true); err != nil {
		t.Fatal(err)
	}
	ex := &briefExec{}
	s.Exec = ex
	s.LocalNode = "local"
	prev, err := p.Store.CreateIntent(model.Intent{Title: "上一意图"})
	if err != nil {
		t.Fatal(err)
	}
	fact, err := p.Store.AddFact(model.Fact{IntentID: prev.ID, Kind: "host", Title: "上一轮的入口", Status: "unverified"})
	if err != nil {
		t.Fatal(err)
	}
	target, err := p.Store.CreateIntent(model.Intent{Title: "承接意图", ClaimedBy: "pt_" + prev.ID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Store.UpdateIntent(target.ID, func(i *model.Intent) { i.Status = model.StatusClaimed }); err != nil {
		t.Fatal(err)
	}
	if _, err := s.StartRun(target.ID); err != nil {
		t.Fatalf("dispatch = %v", err)
	}
	if !s.WaitIdle(3 * time.Second) {
		t.Fatal("dispatch did not finish")
	}
	prompt := ex.promptAt(0)
	for _, want := range []string{"承接自上一执行者", prev.ID, fact.ID} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("dispatch prompt missing %q:\n%s", want, prompt)
		}
	}
}
