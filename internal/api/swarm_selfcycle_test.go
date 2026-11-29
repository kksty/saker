package api

// B self-cycle acceptance: with no commander, a participant claim is what makes
// the next run exist, an idle engagement gets one seed direction to read the
// ledger, and a finished engagement pauses itself at the project level. The
// operator's controls are asserted too — a paused project dispatches nothing,
// and an unproductive seed converges to one operator request instead of a run
// loop.

import (
	"net/http"
	"testing"
	"time"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

func waitSwarm(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("%s：条件在超时前没有成立", what)
}

func settleIntent(t *testing.T, f *agentFixture, in model.Intent) {
	t.Helper()
	if _, err := f.p.Store.UpdateIntent(in.ID, func(i *model.Intent) {
		i.Status = model.StatusDone
	}); err != nil {
		t.Fatal(err)
	}
}

func swarmRunsFor(f *agentFixture, intentID string) []model.Run {
	var out []model.Run
	for _, run := range f.p.Store.Runs() {
		if run.IntentID == intentID {
			out = append(out, run)
		}
	}
	return out
}

// A participant claim is a decision the ledger already records. In B nobody
// else is going to click 派发, so the scheduler must turn it into a run — and
// the run must remember who claimed it.
func TestSwarmClaimDispatchesWithoutOperator(t *testing.T) {
	f := newAgentFixture(t)
	enableSwarm(t, f)
	clue := swarmFact(t, f, model.Fact{Title: "入口线索"})
	rec := f.call(t, f.srcID, http.MethodPost, "/api/swarm/intents", map[string]any{
		"title":       "认领后自派发",
		"description": "A 的下一步",
		"eval":        "留下一条可读的运行",
		"constraints": "沿用项目内置约束",
		"sources":     []map[string]string{{"kind": "fact", "id": clue.ID}},
		"claim":       true,
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("register = %d %s", rec.Code, rec.Body.String())
	}
	work := decodeSwarmIntent(t, rec.Body.Bytes())

	waitSwarm(t, "认领意图没有自动派发", func() bool {
		return len(swarmRunsFor(f, work.ID)) == 1
	})
	runs := swarmRunsFor(f, work.ID)
	if runs[0].DispatchedFor != "pt_"+f.src.ID {
		t.Fatalf("run disposed for %q; want the claimant", runs[0].DispatchedFor)
	}
}

// The project pause still owns dispatch. B removes the click, not the gate.
func TestSwarmPausedProjectDoesNotDispatchClaims(t *testing.T) {
	f := newAgentFixture(t)
	enableSwarm(t, f)
	clue := swarmFact(t, f, model.Fact{Title: "入口线索"})
	f.srv.SetPaused(true)
	rec := f.call(t, f.srcID, http.MethodPost, "/api/swarm/intents", map[string]any{
		"title": "暂停时认领", "eval": "不应产生运行", "constraints": "沿用项目内置约束",
		"sources": []map[string]string{{"kind": "fact", "id": clue.ID}},
		"claim":   true,
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("register = %d %s", rec.Code, rec.Body.String())
	}
	work := decodeSwarmIntent(t, rec.Body.Bytes())
	time.Sleep(100 * time.Millisecond)
	if runs := swarmRunsFor(f, work.ID); len(runs) != 0 {
		t.Fatalf("paused project started %d runs", len(runs))
	}
	cur, _ := f.p.Store.GetIntent(work.ID)
	if cur.Status != model.StatusClaimed {
		t.Fatalf("claim status = %q; want it kept as claimed", cur.Status)
	}
}

// An engagement with an open goal and nothing live gets one seed direction.
// It carries no route: the executor reads the ledger and decides the step.
func TestSwarmSeedStartsAnIdleEngagement(t *testing.T) {
	f := newAgentFixture(t)
	enableSwarm(t, f)
	settleIntent(t, f, f.src)
	settleIntent(t, f, f.target)
	if _, err := f.p.Store.AddGoal(model.Goal{Statement: "拿到第一手证据"}); err != nil {
		t.Fatal(err)
	}
	f.srv.pump()

	var seed model.Intent
	waitSwarm(t, "空闲项目没有生成启动意图", func() bool {
		for _, in := range f.p.Store.ListIntents() {
			if in.SwarmSeed {
				seed = in
				return true
			}
		}
		return false
	})
	if seed.Title != "读账本，确定目标的下一步" || seed.Description == "" {
		t.Fatalf("seed direction = %+v", seed)
	}
	waitSwarm(t, "启动意图没有派发", func() bool {
		return len(swarmRunsFor(f, seed.ID)) == 1
	})
}

// A seed that declares nothing must converge: one operator request, no second
// seed. This is the "evidence insufficient" stop, not a spin.
func TestSwarmUnproductiveSeedConvergesToOperatorRequest(t *testing.T) {
	f := newAgentFixture(t)
	enableSwarm(t, f)
	settleIntent(t, f, f.src)
	settleIntent(t, f, f.target)
	if _, err := f.p.Store.AddGoal(model.Goal{Statement: "拿到第一手证据"}); err != nil {
		t.Fatal(err)
	}
	f.srv.pump()
	waitSwarm(t, "没有形成操作员请求", func() bool {
		return len(f.p.Store.PendingOperatorRequests()) == 1
	})
	time.Sleep(100 * time.Millisecond)
	seeds := 0
	for _, in := range f.p.Store.ListIntents() {
		if in.SwarmSeed {
			seeds++
		}
	}
	if seeds != 1 {
		t.Fatalf("unproductive seed respawned: %d seed directions", seeds)
	}
}

// The commander's Settled hook cannot be the only completion path: a B project
// has no commander, so "all goals met, nothing pending" must pause the project
// at the project level.
func TestSwarmSettlementPausesWithoutCommander(t *testing.T) {
	f := newAgentFixture(t)
	enableSwarm(t, f)
	settleIntent(t, f, f.src)
	settleIntent(t, f, f.target)
	g, err := f.p.Store.AddGoal(model.Goal{Statement: "已经达成"})
	if err != nil {
		t.Fatal(err)
	}
	ev, err := f.p.Store.AddEvidence(model.Evidence{IntentID: f.src.ID, URI: f.src.ID + "/proof.txt", Name: "proof.txt"})
	if err != nil {
		t.Fatal(err)
	}
	// Reviews are closed in B, so the verdict half of the completion gate is off
	// exactly as it is for the console's stamp endpoint.
	if _, err := f.p.Store.PinGoalByRunGate(g.ID, ev.ID, "证据已满足目标", nil, "", store.GoalGate{ReviewsOff: true}); err != nil {
		t.Fatal(err)
	}
	f.srv.pump()
	waitSwarm(t, "完成的项目没有自动暂停", func() bool {
		return f.srv.paused.Load()
	})
	if !f.p.IsPaused() {
		t.Fatal("auto-pause did not reach the manifest")
	}
}

// The operator's answer is new ledger input the previous seed could not have
// read. In B it must restart the cycle, not wait for a commander that does not
// exist.
func TestSwarmOperatorAnswerReseedsTheIdleSwarm(t *testing.T) {
	f := newAgentFixture(t)
	enableSwarm(t, f)
	settleIntent(t, f, f.src)
	settleIntent(t, f, f.target)
	if _, err := f.p.Store.AddGoal(model.Goal{Statement: "拿到第一手证据"}); err != nil {
		t.Fatal(err)
	}
	f.srv.pump()
	waitSwarm(t, "没有形成操作员请求", func() bool {
		return len(f.p.Store.PendingOperatorRequests()) == 1
	})
	pending := f.p.Store.PendingOperatorRequests()
	rec := call(t, f.srv, http.MethodPost, "/api/operator-requests/"+pending[0].ID+"/resolve",
		map[string]any{"resolution": "允许按内置约束继续"})
	if rec.Code != http.StatusOK {
		t.Fatalf("resolve = %d %s", rec.Code, rec.Body.String())
	}
	waitSwarm(t, "操作员的答复没有重新启动空闲项目", func() bool {
		seeds := 0
		for _, in := range f.p.Store.ListIntents() {
			if in.SwarmSeed {
				seeds++
			}
		}
		return seeds == 2
	})
}

// A claim describes the claimant's next step. Starting it while the step that
// decided it is still running would put two turns of one executor in flight.
func TestSwarmClaimWaitsForItsClaimantToFinish(t *testing.T) {
	f := newAgentFixture(t)
	enableSwarm(t, f)
	clue := swarmFact(t, f, model.Fact{Title: "入口线索"})
	home, err := f.p.Store.AddRun(model.Run{IntentID: f.src.ID, Node: "local"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.p.Store.UpdateIntent(f.src.ID, func(i *model.Intent) {
		i.Status = model.StatusRunning
		i.RunID = home.ID
	}); err != nil {
		t.Fatal(err)
	}
	rec := f.call(t, f.srcID, http.MethodPost, "/api/swarm/intents", map[string]any{
		"title": "认领者还在跑", "eval": "等当前方向结束", "constraints": "沿用项目内置约束",
		"sources": []map[string]string{{"kind": "fact", "id": clue.ID}},
		"claim":   true,
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("register = %d %s", rec.Code, rec.Body.String())
	}
	work := decodeSwarmIntent(t, rec.Body.Bytes())
	f.srv.pump()
	time.Sleep(100 * time.Millisecond)
	if runs := swarmRunsFor(f, work.ID); len(runs) != 0 {
		t.Fatalf("the next step ran while its claimant was still running: %+v", runs)
	}

	if _, err := f.p.Store.UpdateRun(home.ID, func(r *model.Run) { r.Status = model.RunDone }); err != nil {
		t.Fatal(err)
	}
	if _, err := f.p.Store.UpdateIntent(f.src.ID, func(i *model.Intent) { i.Status = model.StatusDone }); err != nil {
		t.Fatal(err)
	}
	f.srv.pump()
	waitSwarm(t, "认领者结束后认领没有派发", func() bool {
		return len(swarmRunsFor(f, work.ID)) == 1
	})
}
