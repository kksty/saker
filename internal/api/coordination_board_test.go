package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/kksty/saker/internal/model"
)

func TestBoardShowsEntityOccupancyAndCompletedActionWithoutStateFact(t *testing.T) {
	s, p := newBindingServer(t)
	const entity = "host:10.0.185.16"
	owner, err := p.Store.CreateIntent(model.Intent{Title: "route A", InterestEntityRefs: []string{entity}})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := p.Store.StartIntentRun(owner.ID, "local", "", model.Run{}); err != nil {
		t.Fatal(err)
	}
	peer, err := p.Store.CreateIntent(model.Intent{Title: "route B", InterestEntityRefs: []string{entity}})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := p.Store.StartIntentRun(peer.ID, "local", "", model.Run{}); err != nil {
		t.Fatal(err)
	}

	rec := call(t, s, http.MethodPost, "/api/actions", map[string]string{
		"intent_id": owner.ID, "idempotency_key": "restart-1", "name": "restart service",
		"reference": "svc:fixture", "entity_ref": entity,
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("begin action = %d %s", rec.Code, rec.Body.String())
	}
	var created struct {
		Action model.ExternalAction `json:"action"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if created.Action.EntityRef != entity {
		t.Fatalf("action entity_ref = %q, want the recorded entity", created.Action.EntityRef)
	}
	a := created.Action

	readBoard := func() boardCoordination {
		t.Helper()
		board := serveMux(t, s, httptest.NewRequest(http.MethodGet, "/api/board", nil))
		if board.Code != http.StatusOK {
			t.Fatalf("board = %d: %s", board.Code, board.Body.String())
		}
		var body struct {
			Coordination boardCoordination `json:"coordination"`
		}
		if err := json.Unmarshal(board.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		return body.Coordination
	}

	c := readBoard()
	if len(c.Entities) != 1 || c.Entities[0].EntityRef != entity || c.Entities[0].Running != 2 {
		t.Fatalf("entity occupancy = %+v", c.Entities)
	}
	if len(c.UnreconciledActions) != 0 {
		t.Fatalf("started action reported as unreconciled: %+v", c.UnreconciledActions)
	}

	if rec = call(t, s, http.MethodPost, "/api/actions/"+a.ID+"/result", map[string]any{
		"version": a.Version, "state": "completed", "result": "restarted, new topology expected",
	}); rec.Code != http.StatusOK {
		t.Fatalf("resolve action = %d %s", rec.Code, rec.Body.String())
	}

	c = readBoard()
	if c.UnreconciledTotal != 1 || len(c.UnreconciledActions) != 1 {
		t.Fatalf("completed action gap = %+v", c.UnreconciledActions)
	}
	gap := c.UnreconciledActions[0]
	if gap.ActionID != a.ID || gap.Status != "no_fact" || gap.EntityRef != entity || gap.Hint == "" {
		t.Fatalf("gap row = %+v", gap)
	}
	observed := time.Now()
	if _, err := p.Store.AddFact(model.Fact{Kind: "host", Title: "10.0.185.16", Summary: "topology changed to 172.19", EntityRef: entity, ObservedAt: &observed}); err != nil {
		t.Fatal(err)
	}
	if c = readBoard(); c.UnreconciledTotal != 0 {
		t.Fatalf("a fact on the entity did not close the gap: %+v", c.UnreconciledActions)
	}
}

type boardCoordination struct {
	Entities []struct {
		EntityRef      string   `json:"entity_ref"`
		Running        int      `json:"running"`
		RunningIntents []string `json:"running_intents"`
		Actions        []struct {
			ID     string `json:"id"`
			State  string `json:"state"`
			Intent string `json:"intent_id"`
		} `json:"actions"`
	} `json:"entities"`
	UnreconciledActions []struct {
		ActionID  string `json:"action_id"`
		EntityRef string `json:"entity_ref"`
		Status    string `json:"status"`
		Hint      string `json:"hint"`
	} `json:"unreconciled_actions"`
	UnreconciledTotal int `json:"unreconciled_total"`
}
