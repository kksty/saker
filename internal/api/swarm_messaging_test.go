package api

// B messaging: there is no commander to address. The operator's project-level
// channel is the swarm — a one-shot note that the next executor run reads, and
// that wakes an idle swarm so there is a next run to read it.

import (
	"net/http"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/model"
)

func swarmPending(f *agentFixture) []model.Message {
	return f.p.Store.PendingFor(collab.SwarmID)
}

func TestSwarmDirectiveQueuesForTheNextRun(t *testing.T) {
	f := newAgentFixture(t)
	enableSwarm(t, f)
	rec := call(t, f.srv, http.MethodPost, "/api/directives", map[string]any{
		"text":            "先读 /api 的授权模型，再从只读入口开始",
		"target":          "swarm",
		"idempotency_key": "swarm-note-1",
	})
	if rec.Code != http.StatusAccepted {
		t.Fatalf("swarm directive = %d %s", rec.Code, rec.Body.String())
	}
	if rows := swarmPending(f); len(rows) != 1 {
		t.Fatalf("queued for swarm = %+v", rows)
	}
	section := f.srv.inboxSection(collab.ParticipantID(f.src.ID), "prompt:r1", "r1", "", 0)
	if !strings.Contains(section, "先读 /api 的授权模型") {
		t.Fatalf("the next run's inbox did not carry the note: %q", section)
	}
	if rows := swarmPending(f); len(rows) != 0 {
		t.Fatalf("the note stayed queued after a run claimed it: %+v", rows)
	}
	// The delivery is single-winner: a second run cannot carry the same row.
	if second := f.srv.inboxSection(collab.ParticipantID(f.target.ID), "prompt:r2", "r2", "", 0); strings.Contains(second, "先读 /api 的授权模型") {
		t.Fatalf("a second run carried an already-claimed note: %q", second)
	}
}

// A retired channel must say so instead of queueing a row nobody will claim.
func TestSwarmRefusesTheCommanderTarget(t *testing.T) {
	f := newAgentFixture(t)
	enableSwarm(t, f)
	rec := call(t, f.srv, http.MethodPost, "/api/directives", map[string]any{
		"text": "只影响下一轮", "target": "commander", "idempotency_key": "k-commander",
	})
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "directive_no_commander") {
		t.Fatalf("commander target in B = %d %s", rec.Code, rec.Body.String())
	}
	rec = call(t, f.srv, http.MethodPost, "/api/directives", map[string]any{
		"text": "长期约束", "target": "project", "persistent": true, "idempotency_key": "k-standing",
	})
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "directive_no_standing") {
		t.Fatalf("persistent directive in B = %d %s", rec.Code, rec.Body.String())
	}
}

func TestSwarmRosterReplacesTheCommander(t *testing.T) {
	f := newAgentFixture(t)
	enableSwarm(t, f)
	views := f.srv.participantViews()
	if len(views) == 0 || views[0].ID != collab.SwarmID || views[0].Kind != "swarm" {
		t.Fatalf("first roster row = %+v", views)
	}
	for _, v := range views {
		if v.ID == collab.CommanderID {
			t.Fatalf("B roster still lists the commander: %+v", v)
		}
	}
}

// A note to a converged swarm is an operator answer: it must buy one run to be
// read, not wait behind the operator request the swarm had already filed.
func TestSwarmDirectiveWakesAnIdleSwarm(t *testing.T) {
	f := newAgentFixture(t)
	enableSwarm(t, f)
	settleIntent(t, f, f.src)
	settleIntent(t, f, f.target)
	if _, err := f.p.Store.AddGoal(model.Goal{Statement: "拿到第一手证据"}); err != nil {
		t.Fatal(err)
	}
	f.srv.pump()
	waitSwarm(t, "空闲项目没有形成操作员请求", func() bool {
		return len(f.p.Store.PendingOperatorRequests()) == 1
	})
	seeds := func() int {
		n := 0
		for _, in := range f.p.Store.ListIntents() {
			if in.SwarmSeed {
				n++
			}
		}
		return n
	}
	before := seeds()
	rec := call(t, f.srv, http.MethodPost, "/api/directives", map[string]any{
		"text": "补充：只测 /api 前缀", "target": "swarm", "idempotency_key": "k-wake",
	})
	if rec.Code != http.StatusAccepted {
		t.Fatalf("swarm directive = %d %s", rec.Code, rec.Body.String())
	}
	waitSwarm(t, "发给蜂群的消息没有唤醒新的一轮", func() bool {
		return seeds() == before+1
	})
}
