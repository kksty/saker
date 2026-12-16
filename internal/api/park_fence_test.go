package api

// A park writes the stop fields, and retry/run/reopen read them as the
// operator's decision. Before this change parkIntent had no operator-stop
// check, so a commander session could park an operator-stopped direction:
// StoppedBy was rewritten to the commander, and the later retry no longer
// matched "操作员停下的除外" and went through. The operator token itself is
// exempt, and a commander's own stop still fences nobody.

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/model"
)

func TestParkRefusesOperatorStoppedDirectionFromASession(t *testing.T) {
	s, p := newBindingServer(t)
	in, err := p.Store.CreateIntent(model.Intent{
		Title: "被操作员停下的意图", Description: "d",
		StoppedBy: model.StopActorOperator, StoppedReason: "操作员叫停",
	})
	if err != nil {
		t.Fatal(err)
	}

	// A commander session on the project mux: the agent surface is what
	// harnessSession reads, the actor header is the same claim the hub stamps.
	sessionPost := func(path, body string) int {
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Saker-Actor", collab.CommanderID)
		req = req.WithContext(WithAgentSurface(req.Context()))
		rec := serveMux(t, s, req)
		if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "stopped_by_operator") {
			t.Fatalf("session %s on an operator-stopped direction = %d %s, want 409 stopped_by_operator",
				path, rec.Code, rec.Body.String())
		}
		return rec.Code
	}
	sessionPost("/api/intents/"+in.ID+"/park", `{"reason":"指挥官接管"}`)
	got, _ := p.Store.GetIntent(in.ID)
	if got.Status != model.StatusPending || got.StoppedBy != model.StopActorOperator || got.StoppedReason != "操作员叫停" {
		t.Fatalf("refused session park changed the direction: status=%s stopped_by=%q reason=%q",
			got.Status, got.StoppedBy, got.StoppedReason)
	}
	// The fence is still there afterwards: a retry cannot pass the mark either.
	sessionPost("/api/intents/"+in.ID+"/retry", `{"note":"再试"}`)

	// Boundary: the operator's own request is not fenced. It parks the
	// direction and signs the stop as the operator.
	rec := call(t, s, http.MethodPost, "/api/intents/"+in.ID+"/park", map[string]any{"reason": "操作员接管"})
	if rec.Code != http.StatusOK {
		t.Fatalf("operator park = %d %s, want 200", rec.Code, rec.Body.String())
	}
	got, _ = p.Store.GetIntent(in.ID)
	if got.Status != model.StatusParked || got.StoppedBy != model.StopActorOperator {
		t.Fatalf("operator park = status %s stopped_by %q, want parked by the operator", got.Status, got.StoppedBy)
	}
}
