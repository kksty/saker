package api

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

func TestCancelRunParksIntentAndPreventsRedispatch(t *testing.T) {
	s, _, in := newSteerServer(t)
	live, _ := s.Store.GetIntent(in.ID)
	if err := s.CancelRun(live.RunID); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Second, func() bool {
		got, ok := s.Store.GetIntent(in.ID)
		return ok && got.Status == model.StatusParked && got.StoppedBy == model.StopActorOperator
	})
	if runs := s.Store.Runs(); len(runs) != 1 {
		t.Fatalf("cancel produced %d runs, want 1", len(runs))
	}
	s.pump()
	time.Sleep(200 * time.Millisecond)
	if runs := s.Store.Runs(); len(runs) != 1 {
		t.Fatalf("pump re-dispatched a parked direction: %d runs", len(runs))
	}
	runID, err := s.RetryIntent(in.ID, "取消后显式重试", false)
	if err != nil || runID == "" {
		t.Fatalf("retry = %q, %v", runID, err)
	}
	got, _ := s.Store.GetIntent(in.ID)
	if got.StoppedBy != "" || got.StoppedReason != "" || got.Status != model.StatusRunning {
		t.Fatalf("intent after retry = %+v", got)
	}
	if runs := s.Store.Runs(); len(runs) != 2 {
		t.Fatalf("retry runs = %d, want 2", len(runs))
	}
	waitFor(t, 5*time.Second, func() bool {
		return s.Lifecycle.RunActive(runID)
	})
	if err := s.CancelRun(runID); err != nil {
		t.Fatalf("cancel retried run: %v", err)
	}
	waitFor(t, 5*time.Second, func() bool {
		r, ok := s.Store.GetRun(runID)
		return ok && r.Status == model.RunCanceled
	})
	waitFor(t, 5*time.Second, func() bool {
		got, ok := s.Store.GetIntent(in.ID)
		return ok && got.Status == model.StatusParked
	})
	time.Sleep(150 * time.Millisecond)
}

func TestParkIntentRecordsTheStopActor(t *testing.T) {
	for _, tc := range []struct{ actor, reason string }{
		{model.StopActorCommander, "指挥官腾槽"},
		{model.StopActorOperator, "操作员叫停"},
	} {
		s, _, in := newSteerServer(t)
		if _, err := s.ParkIntentBy(in.ID, tc.reason, tc.actor); err != nil {
			t.Fatal(err)
		}
		waitFor(t, 5*time.Second, func() bool {
			got, ok := s.Store.GetIntent(in.ID)
			return ok && got.Status == model.StatusParked
		})
		got, _ := s.Store.GetIntent(in.ID)
		if got.StoppedBy != tc.actor || got.StoppedReason != tc.reason {
			t.Fatalf("%s stop = stopped_by %q reason %q", tc.actor, got.StoppedBy, got.StoppedReason)
		}
	}
}

func TestParkTerminalStatesStayCompatible(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	s := New(st, &blockingExec{}, dir, filepath.Join(dir, "cases"))

	in, err := st.CreateIntent(model.Intent{Title: "已经做完的意图"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpdateIntent(in.ID, func(i *model.Intent) { i.Status = model.StatusDone }); err != nil {
		t.Fatal(err)
	}
	w := call(t, s, http.MethodPost, "/api/intents/"+in.ID+"/cancel", map[string]string{"reason": "再取消一次"})
	if w.Code != http.StatusNotFound {
		t.Fatalf("cancel route = %d %s, want 404", w.Code, w.Body.String())
	}
	if _, err := s.ParkIntent(in.ID, "再停放一次"); err == nil || !strings.Contains(err.Error(), "已结束") {
		t.Fatalf("park done intent = %v", err)
	}

	run, err := st.AddRun(model.Run{IntentID: in.ID, Node: "local"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpdateRun(run.ID, func(r *model.Run) { r.Status = model.RunDone }); err != nil {
		t.Fatal(err)
	}
	if err := s.CancelRun(run.ID); err == nil {
		t.Fatal("canceling a finished run must be an error")
	}
	if got, _ := st.GetIntent(in.ID); got.Status != model.StatusDone || got.StoppedBy != "" {
		t.Fatalf("terminal intent changed: %+v", got)
	}
}

func TestCommanderRetryDoesNotOverrideOperatorStop(t *testing.T) {
	s, _, in := newSteerServer(t)
	if _, err := s.ParkIntentBy(in.ID, "操作员叫停", model.StopActorOperator); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Second, func() bool {
		got, ok := s.Store.GetIntent(in.ID)
		return ok && got.Status == model.StatusParked && got.StoppedBy == model.StopActorOperator
	})
	req := httptest.NewRequest(http.MethodPost, "/api/intents/"+in.ID+"/retry", strings.NewReader(`{"note":"再试"}`))
	req = req.WithContext(WithAgentSurface(req.Context()))
	rec := httptest.NewRecorder()
	mux := http.NewServeMux()
	s.Register(mux)
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "stopped_by_operator") {
		t.Fatalf("commander retry = %d %s", rec.Code, rec.Body.String())
	}
	got, _ := s.Store.GetIntent(in.ID)
	if got.Status != model.StatusParked || got.StoppedBy != model.StopActorOperator {
		t.Fatalf("commander retry changed the stop: %+v", got)
	}
	rec = call(t, s, http.MethodPost, "/api/intents/"+in.ID+"/retry", map[string]string{"note": "操作员重试"})
	if rec.Code != http.StatusAccepted {
		t.Fatalf("operator retry = %d %s", rec.Code, rec.Body.String())
	}
}

func TestOperatorStopFencesSessionRestarts(t *testing.T) {
	for _, tc := range []struct {
		name    string
		stopped func(i *model.Intent)
	}{
		{"parked", func(i *model.Intent) {
			i.Status = model.StatusParked
			i.ParkReason = "操作员停测"
			i.StoppedBy, i.StoppedReason = model.StopActorOperator, "操作员停测"
		}},
		{"pending", func(i *model.Intent) {
			i.StoppedBy, i.StoppedReason = model.StopActorOperator, "操作员停测"
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _, in := newSteerServer(t)
			live, _ := s.Store.GetIntent(in.ID)
			waitFor(t, 5*time.Second, func() bool { return s.Lifecycle.RunActive(live.RunID) })
			if err := s.CancelRun(live.RunID); err != nil {
				t.Fatal(err)
			}
			waitFor(t, 5*time.Second, func() bool {
				got, ok := s.Store.GetIntent(in.ID)
				return ok && got.Status != model.StatusRunning
			})
			if _, err := s.Store.UpdateIntent(in.ID, tc.stopped); err != nil {
				t.Fatal(err)
			}
			agentPost := func(path, body string) *httptest.ResponseRecorder {
				req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
				req = req.WithContext(WithAgentSurface(req.Context()))
				req.SetPathValue("id", in.ID)
				rec := httptest.NewRecorder()
				mux := http.NewServeMux()
				s.Register(mux)
				mux.ServeHTTP(rec, req)
				return rec
			}
			for _, route := range []struct{ path, body string }{
				{"/api/intents/" + in.ID + "/run", "{}"},
				{"/api/intents/" + in.ID + "/retry", `{"note":"再试"}`},
				{"/api/intents/" + in.ID + "/continue", `{"note":"续"}`},
				{"/api/intents/" + in.ID + "/handoff", `{"note":"交接"}`},
				{"/api/intents/" + in.ID + "/reopen", "{}"},
			} {
				rec := agentPost(route.path, route.body)
				if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "stopped_by_operator") {
					t.Fatalf("%s on an operator-stopped direction = %d %s", route.path, rec.Code, rec.Body.String())
				}
			}
		})
	}
}

func TestCommanderCanRetryItsOwnStop(t *testing.T) {
	s, _, in := newSteerServer(t)
	live, _ := s.Store.GetIntent(in.ID)
	waitFor(t, 5*time.Second, func() bool { return s.Lifecycle.RunActive(live.RunID) })
	if err := s.CancelRun(live.RunID); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Second, func() bool {
		got, ok := s.Store.GetIntent(in.ID)
		return ok && got.Status != model.StatusRunning
	})
	if _, err := s.Store.UpdateIntent(in.ID, func(i *model.Intent) {
		i.StoppedBy, i.StoppedReason = model.StopActorCommander, "指挥官腾槽"
	}); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/intents/"+in.ID+"/retry", strings.NewReader(`{"note":"再试"}`))
	req = req.WithContext(WithAgentSurface(req.Context()))
	rec := httptest.NewRecorder()
	mux := http.NewServeMux()
	s.Register(mux)
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("commander retry after its own stop = %d %s", rec.Code, rec.Body.String())
	}
}
