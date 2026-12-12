package api

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/executor"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

// blockingExec stands in for a running harness: it records the request and then
// waits to be cancelled, which is exactly the state a steer arrives in.
type blockingExec struct {
	mu   sync.Mutex
	reqs []executor.Request
}

func (b *blockingExec) Name() string { return "blocking" }

func (b *blockingExec) Run(ctx context.Context, req executor.Request, emit func(executor.Event)) (executor.Result, error) {
	b.mu.Lock()
	b.reqs = append(b.reqs, req)
	b.mu.Unlock()
	<-ctx.Done()
	return executor.Result{ExitCode: -1, StopReason: "canceled"}, ctx.Err()
}

func (b *blockingExec) requests() []executor.Request {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]executor.Request{}, b.reqs...)
}

// CanResume makes the fake answer the API's "is there something to continue?"
// question the way a host does: the case has a trajectory on disk.
func (b *blockingExec) CanResume(node, workDir string) bool {
	return executor.HasSession(workDir)
}

// newSteerServer starts one intent, waits until its executor call is in flight,
// and returns everything a steer test needs.
func newSteerServer(t *testing.T) (*Server, *blockingExec, model.Intent) {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	ex := &blockingExec{}
	s := New(st, ex, dir, filepath.Join(dir, "cases"))
	s.Timeout = 0

	in, err := st.CreateIntent(model.Intent{Title: "查 /admin 越权", Description: "d"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.StartRun(in.ID); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Second, func() bool {
		got, ok := st.GetIntent(in.ID)
		return ok && got.Status == model.StatusRunning
	})
	// The run is cancellable immediately; these tests also need an executor
	// request to inspect, so wait for the fake to enter Run separately.
	waitFor(t, 5*time.Second, func() bool {
		return len(ex.requests()) == 1
	})
	// The full sequence, not CancelAll+WaitIdle alone: a settled run still
	// launches its observation consumer, which holds the run journal open
	// until it is canceled and deregistered.
	t.Cleanup(func() { teardownRuns(t, s) })
	return s, ex, in
}

// waitFor waits for a side effect the event only starts. detail, when given,
// describes the last state observed so a timeout names what was actually seen
// instead of only "not reached".
func waitFor(t *testing.T, d time.Duration, cond func() bool, detail ...func() string) {
	t.Helper()
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	if len(detail) > 0 && detail[0] != nil {
		t.Fatalf("condition not reached in time: %s", detail[0]())
	}
	t.Fatal("condition not reached in time")
}

func TestSteerWithoutTrajectoryIsRefused(t *testing.T) {
	s, _, in := newSteerServer(t)
	ref, err := s.Store.AddFact(model.Fact{Kind: "host", Title: "被引用事实"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SteerIntent(in.ID, "改用 GET 试试", ref.ID); err == nil {
		t.Fatal("steer succeeded without a trajectory: it would silently lose the note")
	} else if !strings.Contains(err.Error(), "轨迹") {
		t.Fatalf("error = %v", err)
	}
}

func TestSteerContinuesTheExistingRun(t *testing.T) {
	s, ex, in := newSteerServer(t)
	first := ex.requests()
	if len(first) != 1 || first[0].Resume {
		t.Fatalf("first dispatch = %+v", first)
	}
	// The running turn left a trajectory; that file is what makes a resume
	// possible at all.
	workDir := filepath.Join(s.CaseRoot, in.ID)
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(executor.SessionPath(workDir), []byte(`{"seq":1}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	prevRun, _ := s.Store.GetIntent(in.ID)
	ref, err := s.Store.AddFact(model.Fact{Kind: "host", Title: "被引用事实", EntityRef: "host:10.0.0.5"})
	if err != nil {
		t.Fatal(err)
	}
	runID, err := s.SteerIntent(in.ID, "改成先试 GET /admin", ref.ID)
	if err != nil {
		t.Fatal(err)
	}
	if runID == prevRun.RunID {
		t.Fatal("steer reused the killed run instead of starting a continuation")
	}
	waitFor(t, 5*time.Second, func() bool { return len(ex.requests()) == 2 })

	second := ex.requests()[1]
	if !second.Resume {
		t.Fatal("the continued turn was dispatched without Resume")
	}
	if !strings.Contains(second.Prompt, "改成先试 GET /admin") || !strings.Contains(second.Prompt, ref.ID) {
		t.Fatalf("continuation prompt lost the note:\n%s", second.Prompt)
	}
	if !strings.Contains(second.Prompt, "实体：host:10.0.0.5") {
		t.Fatalf("continuation prompt did not render the cited fact's entity:\n%s", second.Prompt)
	}
	if strings.Contains(second.Prompt, "授权范围") {
		t.Fatal("the continuation re-sent the whole brief: that is the cost D42 avoids")
	}

	run, ok := s.Store.GetRun(runID)
	if !ok {
		t.Fatal("continuation run not recorded")
	}
	if run.ContinuedFrom != prevRun.RunID {
		t.Fatalf("continued_from = %q, want %q", run.ContinuedFrom, prevRun.RunID)
	}
	waitFor(t, 5*time.Second, func() bool {
		old, ok := s.Store.GetRun(prevRun.RunID)
		return ok && old.Status == model.RunCanceled
	})
	if old, _ := s.Store.GetRun(prevRun.RunID); old.CancelCause != model.CancelCauseSteer {
		t.Fatalf("steer cancel cause = %q, want %q", old.CancelCause, model.CancelCauseSteer)
	}
	if got, _ := s.Store.GetIntent(in.ID); got.SteerCount != 1 {
		t.Fatalf("steer_count = %d, want 1 (every steer spends the direction's budget)", got.SteerCount)
	}
}

func TestSteerRefusesWhenIntentIsNotRunning(t *testing.T) {
	s, _, _ := newSteerServer(t)
	in, err := s.Store.CreateIntent(model.Intent{Title: "没派过的意图"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SteerIntent(in.ID, "加一句", ""); err == nil {
		t.Fatal("steer accepted an intent that is not running")
	}
}

// A worker kill parks the direction (the stop fields make the cancelled run
// settle parked). That stop belongs to the killed turn, not to the direction:
// after a retry the next steer must work like any other. A stop that stayed
// sticky made the steer's own cancel settle as a stop again and SteerIntent
// wait 30s for a pending state that never came, leaving the direction dead
// after one kill.
func TestSteerAfterKillAndRetryContinuesTheDirection(t *testing.T) {
	s, ex, in := newSteerServer(t)
	cur, _ := s.Store.GetIntent(in.ID)
	if _, err := s.Store.UpdateIntent(in.ID, func(i *model.Intent) {
		i.StoppedBy, i.StoppedReason = model.StopActorOperator, "worker kill"
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.CancelRunWithCause(cur.RunID, model.CancelCauseWorkerKill, "test kill"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Second, func() bool {
		got, ok := s.Store.GetIntent(in.ID)
		return ok && got.Status == model.StatusParked && got.StoppedBy == model.StopActorOperator
	})

	// The operator retries the killed direction: a new run starts on a fresh
	// session, and the claim is where the stop must end.
	if _, err := s.RetryIntent(in.ID, "", false); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Second, func() bool { return len(ex.requests()) == 2 })
	if got, _ := s.Store.GetIntent(in.ID); got.StoppedBy != "" || got.StoppedReason != "" {
		t.Fatal("the stop outlived a deliberate new run")
	}

	// The retried turn left a trajectory, so the direction can now be steered.
	workDir := filepath.Join(s.CaseRoot, in.ID)
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(executor.SessionPath(workDir), []byte(`{"seq":1}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	before, _ := s.Store.GetIntent(in.ID)
	runID, err := s.SteerIntent(in.ID, "换一个入口再试", "")
	if err != nil {
		t.Fatalf("steer after retry: %v", err)
	}
	if runID == before.RunID {
		t.Fatal("steer did not start a continuation run")
	}
	waitFor(t, 5*time.Second, func() bool { return len(ex.requests()) == 3 })
	if got, _ := s.Store.GetIntent(in.ID); got.Status != model.StatusRunning {
		t.Fatalf("steered direction = %s, want running", got.Status)
	}
}

// A steered continuation is a new run on the direction, so it carries the same
// "who started this" trail as run, retry and continue. Before this fix a
// participant's steer left started_by empty and added no Infos line: the task
// book said 起跑者未记录 for a turn its own executor had asked for.
func TestParticipantSteerRecordsTheStarter(t *testing.T) {
	s, ex, in := newSteerServer(t)
	// The running turn has a trajectory; that is what a steer can continue.
	workDir := filepath.Join(s.CaseRoot, in.ID)
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(executor.SessionPath(workDir), []byte(`{"seq":1}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	id := collab.Identity{ProjectID: "p", ParticipantID: "pt_x", IntentID: in.ID, RunID: "r_src", Generation: 1}
	rec := participantCall(t, s, id, http.MethodPost, "/api/intents/"+in.ID+"/steer",
		map[string]any{"note": "改成先试 GET /admin"})
	if rec.Code != http.StatusAccepted {
		t.Fatalf("participant steer = %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		RunID string `json:"run_id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	run, ok := s.Store.GetRun(out.RunID)
	if !ok {
		t.Fatal("continuation run not recorded")
	}
	if run.StartedBy != "pt_x" {
		t.Fatalf("started_by = %q, want the steering participant", run.StartedBy)
	}
	if !strings.Contains(strings.Join(run.Infos, "\n"), "由执行者 pt_x 改向") {
		t.Fatalf("run Infos = %+v, want the steering participant line", run.Infos)
	}
	waitFor(t, 5*time.Second, func() bool { return len(ex.requests()) == 2 })
	// The task book rebuilt for the continuation states the starter as
	// provenance; the steer note follows it.
	if prompt := ex.requests()[1].Prompt; !strings.Contains(prompt, "起跑者：同伴执行者 pt_x") {
		t.Fatalf("continuation task book does not name the starter:\n%s", prompt)
	}
}
