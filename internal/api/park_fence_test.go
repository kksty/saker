package api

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
	sessionPost("/api/intents/"+in.ID+"/retry", `{"note":"再试"}`)

	rec := call(t, s, http.MethodPost, "/api/intents/"+in.ID+"/park", map[string]any{"reason": "操作员接管"})
	if rec.Code != http.StatusOK {
		t.Fatalf("operator park = %d %s, want 200", rec.Code, rec.Body.String())
	}
	got, _ = p.Store.GetIntent(in.ID)
	if got.Status != model.StatusParked || got.StoppedBy != model.StopActorOperator {
		t.Fatalf("operator park = status %s stopped_by %q, want parked by the operator", got.Status, got.StoppedBy)
	}
}
