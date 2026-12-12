package api

// The operator's stop is the one stop a session may not rewrite.
//
// ParkIntentBy writes StoppedBy, and operatorStopRefusal treats StoppedBy ==
// "operator" as the human decision that run/retry/reopen/continue must not undo.
// park had no fence, so an executor (or the commander) could park an
// operator-stopped pending direction: the mark became the parker's id and the
// next retry passed the fence. The operator's own token is still exempt.

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/model"
)

// commanderCall serves one request on the project face the way the gate's
// commander credential reaches it: marked as a harness session and stamped with
// the actor header.
func commanderCall(t *testing.T, s *Server, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	mux := http.NewServeMux()
	s.Register(mux)
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatal(err)
		}
	}
	req := httptest.NewRequest(method, path, &buf)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Saker-Actor", collab.CommanderID)
	req = req.WithContext(WithAgentSurface(req.Context()))
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

func TestParkRefusesAnOperatorStoppedDirection(t *testing.T) {
	for _, face := range []struct {
		name string
		call func(t *testing.T, s *Server, id collab.Identity, path string, body any) *httptest.ResponseRecorder
	}{
		{name: "执行者", call: func(t *testing.T, s *Server, id collab.Identity, path string, body any) *httptest.ResponseRecorder {
			return participantCall(t, s, id, http.MethodPost, path, body)
		}},
		{name: "指挥官", call: func(t *testing.T, s *Server, _ collab.Identity, path string, body any) *httptest.ResponseRecorder {
			return commanderCall(t, s, http.MethodPost, path, body)
		}},
	} {
		t.Run(face.name, func(t *testing.T) {
			s, p := newBindingServer(t)
			in, err := p.Store.CreateIntent(model.Intent{Title: "操作员停下的意图"})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := p.Store.UpdateIntent(in.ID, func(i *model.Intent) {
				i.StoppedBy, i.StoppedReason = model.StopActorOperator, "操作员停测"
			}); err != nil {
				t.Fatal(err)
			}
			id := collab.Identity{ProjectID: p.ID, ParticipantID: "pt_a", IntentID: "in_a", RunID: "r_a"}

			rec := face.call(t, s, id, "/api/intents/"+in.ID+"/park", map[string]any{"reason": "同伴决定不跑了"})
			if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "stopped_by_operator") {
				t.Fatalf("park of an operator-stopped direction = %d %s, want 409 stopped_by_operator", rec.Code, rec.Body.String())
			}
			got, _ := p.Store.GetIntent(in.ID)
			if got.StoppedBy != model.StopActorOperator || got.StoppedReason != "操作员停测" {
				t.Fatalf("the park rewrote the operator's stop: %+v", got)
			}
			if got.Status != model.StatusPending {
				t.Fatalf("the refused park moved the direction: %s", got.Status)
			}
			// The fence the park used to disable still holds.
			again := face.call(t, s, id, "/api/intents/"+in.ID+"/retry", map[string]any{"note": "再跑一次"})
			if again.Code != http.StatusConflict || !strings.Contains(again.Body.String(), "stopped_by_operator") {
				t.Fatalf("retry after the refused park = %d %s", again.Code, again.Body.String())
			}
			// The operator's own park still works.
			op := call(t, s, http.MethodPost, "/api/intents/"+in.ID+"/park", map[string]any{"reason": "操作员自己停放"})
			if op.Code != http.StatusOK {
				t.Fatalf("operator park = %d %s", op.Code, op.Body.String())
			}
			parked, _ := p.Store.GetIntent(in.ID)
			if parked.Status != model.StatusParked || parked.StoppedBy != model.StopActorOperator {
				t.Fatalf("operator park = %+v", parked)
			}
		})
	}
}

// The stop can land after the handler's read and before the claim. The claim is
// where the rule lives; these cases move the operator's action into that gap with
// the same empty seam the slot tests use. Before this fix the claim cleared the
// stop fields and started the direction anyway.
func TestOperatorStopDuringTheClaimRefusesRunRetryAndContinue(t *testing.T) {
	runsFor := func(s *Server, intentID string) int {
		n := 0
		for _, run := range s.Store.Runs() {
			if run.IntentID == intentID {
				n++
			}
		}
		return n
	}

	t.Run("run", func(t *testing.T) {
		s, p := newBindingServer(t)
		in, err := p.Store.CreateIntent(model.Intent{Title: "检查之后被停下的意图"})
		if err != nil {
			t.Fatal(err)
		}
		previous := operatorStopGap
		defer func() { operatorStopGap = previous }()
		operatorStopGap = func() {
			operatorStopGap = func() {}
			if _, err := s.ParkIntentBy(in.ID, "操作员停下", model.StopActorOperator); err != nil {
				t.Errorf("park in the gap: %v", err)
			}
		}
		id := collab.Identity{ProjectID: p.ID, ParticipantID: "pt_a", IntentID: "in_a", RunID: "r_a"}
		rec := participantCall(t, s, id, http.MethodPost, "/api/intents/"+in.ID+"/run", nil)
		if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "stopped_by_operator") {
			t.Fatalf("run = %d %s, want 409 stopped_by_operator", rec.Code, rec.Body.String())
		}
		got, _ := p.Store.GetIntent(in.ID)
		if got.Status != model.StatusParked || got.StoppedBy != model.StopActorOperator {
			t.Fatalf("the refused run changed the row: %+v", got)
		}
		if n := runsFor(s, in.ID); n != 0 {
			t.Fatalf("the refused run started %d runs", n)
		}
	})

	t.Run("retry", func(t *testing.T) {
		s, _, in, _ := failedRetryServer(t, false)
		previous := operatorStopGap
		defer func() { operatorStopGap = previous }()
		operatorStopGap = func() {
			operatorStopGap = func() {}
			if _, err := s.Store.UpdateIntent(in.ID, func(i *model.Intent) {
				i.StoppedBy, i.StoppedReason = model.StopActorOperator, "操作员停下"
			}); err != nil {
				t.Errorf("stop in the gap: %v", err)
			}
		}
		before := runsFor(s, in.ID)
		id := collab.Identity{ProjectID: "p", ParticipantID: "pt_a", IntentID: "in_a", RunID: "r_a"}
		rec := participantCall(t, s, id, http.MethodPost, "/api/intents/"+in.ID+"/retry",
			map[string]any{"note": "再跑一次"})
		if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "stopped_by_operator") {
			t.Fatalf("retry = %d %s, want 409 stopped_by_operator", rec.Code, rec.Body.String())
		}
		if got, _ := s.Store.GetIntent(in.ID); got.StoppedBy != model.StopActorOperator {
			t.Fatalf("the refused retry cleared the operator's stop: %+v", got)
		}
		if n := runsFor(s, in.ID); n != before {
			t.Fatalf("the refused retry started a run: %d -> %d", before, n)
		}
	})

	t.Run("continue", func(t *testing.T) {
		s, _, in, run := failedRetryServer(t, true)
		if _, err := s.Store.UpdateRun(run.ID, func(r *model.Run) { r.Status = model.RunDone }); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Store.UpdateIntent(in.ID, func(i *model.Intent) {
			i.Status, i.StoppedReason = model.StatusDone, ""
		}); err != nil {
			t.Fatal(err)
		}
		previous := operatorStopGap
		defer func() { operatorStopGap = previous }()
		operatorStopGap = func() {
			operatorStopGap = func() {}
			if _, err := s.Store.UpdateIntent(in.ID, func(i *model.Intent) {
				i.StoppedBy, i.StoppedReason = model.StopActorOperator, "操作员停下"
			}); err != nil {
				t.Errorf("stop in the gap: %v", err)
			}
		}
		before := runsFor(s, in.ID)
		id := collab.Identity{ProjectID: "p", ParticipantID: "pt_a", IntentID: "in_a", RunID: "r_a"}
		rec := participantCall(t, s, id, http.MethodPost, "/api/intents/"+in.ID+"/continue",
			map[string]any{"note": "接着跑"})
		if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "stopped_by_operator") {
			t.Fatalf("continue = %d %s, want 409 stopped_by_operator", rec.Code, rec.Body.String())
		}
		got, _ := s.Store.GetIntent(in.ID)
		if got.Status != model.StatusDone || got.StoppedBy != model.StopActorOperator {
			t.Fatalf("the refused continue changed the row: %+v", got)
		}
		if n := runsFor(s, in.ID); n != before {
			t.Fatalf("the refused continue started a run: %d -> %d", before, n)
		}
	})
}
