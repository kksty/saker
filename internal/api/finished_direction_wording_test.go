package api

// A finished direction points the reader at the action it can take.
//
// The participant face used to say reopening belonged to the commander or the
// operator, and that a peer had to hand the request to the commander. Executors
// have had retry/reopen/continue on their own face since the intent moved to
// them, so both lines sent them to ask for something they can do themselves.
// The new wording matches the collaborate skill's contactable=false line.

import (
	"net/http"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/model"
)

const executorOwnRetryWording = "自己 retry 或 reopen"

func TestFinishedDirectionWordingPointsAtTheExecutor(t *testing.T) {
	f := newAgentFixture(t)
	// The target is the finished direction; the source is the peer that asks.
	if _, err := f.p.Store.UpdateIntent(f.target.ID, func(i *model.Intent) { i.Status = model.StatusDone }); err != nil {
		t.Fatal(err)
	}
	rec := f.call(t, f.srcID, http.MethodPost, "/api/messages",
		sendBody(collab.ParticipantID(f.target.ID), "k", "还想再跑一轮"))
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), executorOwnRetryWording) {
		t.Fatalf("send to a finished direction = %d %s, want 409 naming the executor's own retry/reopen", rec.Code, rec.Body.String())
	}
	view := f.call(t, f.srcID, http.MethodGet, "/api/participants", nil)
	if view.Code != http.StatusOK {
		t.Fatalf("intent list = %d %s", view.Code, view.Body.String())
	}
	if !strings.Contains(view.Body.String(), executorOwnRetryWording) {
		t.Fatalf("finished direction note does not name the executor's own retry/reopen: %s", view.Body.String())
	}
	for _, old := range []string{"重开归指挥官或操作员", "handoff 给指挥官"} {
		if strings.Contains(view.Body.String(), old) || strings.Contains(rec.Body.String(), old) {
			t.Fatalf("old wording %q still reaches the participant face", old)
		}
	}
}
