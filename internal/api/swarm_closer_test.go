package api

// B's closer: the one role that is handed the 起点 and 终点 text and may stamp a
// goal. These cases pin the three properties that make it a role and not a
// second commander: it runs once at the convergence point, it can stamp a goal
// with cited facts, and it cannot register, claim or release directions.

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/model"
)

// closerIdentity issues the per-run credential a closer's harness session would
// hold: participant identity of its own direction.
func closerIdentity(t *testing.T, f *agentFixture, in model.Intent, runID string) collab.Identity {
	t.Helper()
	id, err := f.srv.Collab.Issue(collab.Identity{
		ProjectID:     f.p.ID,
		ParticipantID: collab.ParticipantID(in.ID),
		IntentID:      in.ID,
		RunID:         runID,
		Generation:    in.Attempts,
	})
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func createAssessor(t *testing.T, f *agentFixture) model.Intent {
	t.Helper()
	assess, err := f.p.Store.CreateIntent(model.Intent{
		Title: "收官判定：目标是否达成", Description: "只判定", SwarmAssess: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	return assess
}

func goalWithCitedFact(t *testing.T, f *agentFixture) (model.Goal, model.Fact) {
	t.Helper()
	g, err := f.p.Store.AddGoal(model.Goal{Statement: "拿到第一手证据"})
	if err != nil {
		t.Fatal(err)
	}
	ev, err := f.p.Store.AddEvidence(model.Evidence{IntentID: f.src.ID, URI: f.src.ID + "/proof.txt", Name: "proof.txt"})
	if err != nil {
		t.Fatal(err)
	}
	fact, err := f.p.Store.AddFact(model.Fact{
		IntentID: f.src.ID, Kind: "host", Title: "第一手证据", EvidenceIDs: []string{ev.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	return g, fact
}

// The convergence point hands the endpoint to the closer instead of asking the
// operator straight away.
func TestSwarmConvergenceRunsTheCloserOnce(t *testing.T) {
	f := newAgentFixture(t)
	enableSwarm(t, f)
	settleIntent(t, f, f.src)
	settleIntent(t, f, f.target)
	if _, err := f.p.Store.AddGoal(model.Goal{Statement: "拿到第一手证据"}); err != nil {
		t.Fatal(err)
	}
	f.srv.pump()
	waitSwarm(t, "收敛后没有出现收官判定", func() bool {
		for _, in := range f.p.Store.ListIntents() {
			if in.SwarmAssess {
				return true
			}
		}
		return false
	})
	// A closer that produced nothing is not re-run: the next pass files the
	// operator request and stops.
	waitSwarm(t, "收官后没有形成操作员请求", func() bool {
		return len(f.p.Store.PendingOperatorRequests()) == 1
	})
	time.Sleep(100 * time.Millisecond)
	closers := 0
	for _, in := range f.p.Store.ListIntents() {
		if in.SwarmAssess {
			closers++
		}
	}
	if closers != 1 {
		t.Fatalf("closer respawned: %d assess directions", closers)
	}
}

// The closer's one write: stamp the open goal with a fact it verified. The
// project must then pause through the ordinary settlement path.
func TestSwarmCloserStampsGoalWithCitedFact(t *testing.T) {
	f := newAgentFixture(t)
	enableSwarm(t, f)
	settleIntent(t, f, f.src)
	settleIntent(t, f, f.target)
	goal, fact := goalWithCitedFact(t, f)
	assess := createAssessor(t, f)
	id := closerIdentity(t, f, assess, "r_closer")

	rec := f.call(t, id, http.MethodPost, "/api/swarm/assess/complete", map[string]any{
		"goal_id": goal.ID,
		"from":    []string{fact.ID},
		"note":    "该证据覆盖目标要求的入口",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("assess complete = %d %s", rec.Code, rec.Body.String())
	}
	stamped := false
	for _, g := range f.p.Store.Goals() {
		if g.ID == goal.ID {
			stamped = g.Met
		}
	}
	if !stamped {
		t.Fatal("the closer's completion did not reach the goal row")
	}
	waitSwarm(t, "盖章后项目没有自动暂停", func() bool {
		return f.srv.paused.Load()
	})
}

// A producer may not stamp its own endpoint: the route refuses every direction
// that is not the closer.
func TestSwarmCloserRouteRefusesOrdinaryDirections(t *testing.T) {
	f := newAgentFixture(t)
	enableSwarm(t, f)
	goal, fact := goalWithCitedFact(t, f)
	rec := f.call(t, f.srcID, http.MethodPost, "/api/swarm/assess/complete", map[string]any{
		"goal_id": goal.ID, "from": []string{fact.ID}, "note": "我自己验收",
	})
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "assessor_only") {
		t.Fatalf("ordinary direction stamp = %d %s", rec.Code, rec.Body.String())
	}
}

// The closer does not dispatch, register or claim.
func TestSwarmCloserCannotMutateDirections(t *testing.T) {
	f := newAgentFixture(t)
	enableSwarm(t, f)
	assess := createAssessor(t, f)
	id := closerIdentity(t, f, assess, "r_closer")
	rec := f.call(t, id, http.MethodPost, "/api/swarm/intents", map[string]any{
		"title": "越权登记", "eval": "不应出现", "constraints": "无",
		"sources": []map[string]string{{"kind": "fact", "id": "f_x"}},
	})
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "assessor_read_only") {
		t.Fatalf("closer register = %d %s", rec.Code, rec.Body.String())
	}
	rec = f.call(t, id, http.MethodPost, "/api/swarm/intents/"+f.src.ID+"/claim", nil)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "assessor_read_only") {
		t.Fatalf("closer claim = %d %s", rec.Code, rec.Body.String())
	}
}

// The closer is the only B role that may speak to the operator directly: its
// verdict can be "not reached". An ordinary executor still goes through the
// loop, so one direction cannot summon the operator to expand its own scope.
func TestSwarmCloserCanReportBlockerToOperator(t *testing.T) {
	f := newAgentFixture(t)
	enableSwarm(t, f)
	assess := createAssessor(t, f)
	id := closerIdentity(t, f, assess, "r_closer")
	rec := f.call(t, id, http.MethodPost, "/api/messages", map[string]any{
		"to": "operator", "kind": "note", "text": "目标未达成：缺管理面授权，先停在只读",
	})
	if rec.Code != http.StatusAccepted {
		t.Fatalf("closer to operator = %d %s", rec.Code, rec.Body.String())
	}
	rec = f.call(t, f.srcID, http.MethodPost, "/api/messages", map[string]any{
		"to": "operator", "kind": "note", "text": "我也要直接找操作员",
	})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("ordinary executor to operator = %d %s", rec.Code, rec.Body.String())
	}
}
