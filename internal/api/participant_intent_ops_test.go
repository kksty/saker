package api

// Directions belong to the executors: a run that sees a peer's parked direction,
// a stale plan text or a finished turn acts on it through the participant face,
// without waiting for a commander round. These cases pin that surface to the
// project face's own handlers:
//
//   - the same request answers with the same status as the commander's project
//     face call,
//   - the write is signed by the caller's participant id, not the commander,
//   - the operator's stop still fences a restart from either face.
//
// Before this change the participant face had run (pending only) and no
// edit/park/retry/reopen/settle/continue/steer/say, so a peer could only send a
// message and wait for the next commander round.

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/aopexec"
	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/executor"
	"github.com/kksty/saker/internal/model"
)

func peerIdentity() collab.Identity {
	return collab.Identity{ProjectID: "p", ParticipantID: "pt_peer", IntentID: "in_peer", RunID: "r_peer"}
}

// projectCallAs serves one request on the project face with the actor header the
// auth gate stamps for a harness session. It is how the commander's call is
// reproduced without the gate itself.
func projectCallAs(t *testing.T, s *Server, actor, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatal(err)
		}
	}
	req := httptest.NewRequest(method, path, &buf)
	req.Header.Set("Content-Type", "application/json")
	if actor != "" {
		req.Header.Set("X-Saker-Actor", actor)
	}
	rec := httptest.NewRecorder()
	mux := http.NewServeMux()
	s.Register(mux)
	mux.ServeHTTP(rec, req)
	return rec
}

func TestParticipantFaceRegistersTheIntentOperations(t *testing.T) {
	s, _ := newBindingServer(t)
	mux := http.NewServeMux()
	s.registerAgent(mux)
	for _, tc := range []struct{ method, path string }{
		{http.MethodPatch, "/api/intents/in_x"},
		{http.MethodPost, "/api/intents/in_x/run"},
		{http.MethodPost, "/api/intents/in_x/park"},
		{http.MethodPost, "/api/intents/in_x/retry"},
		{http.MethodPost, "/api/intents/in_x/reopen"},
		{http.MethodPost, "/api/intents/in_x/settle"},
		{http.MethodPost, "/api/intents/in_x/continue"},
		{http.MethodPost, "/api/intents/in_x/steer"},
		{http.MethodPost, "/api/intents/in_x/say"},
		{http.MethodPost, "/api/intents/in_x/handoff"},
		{http.MethodPost, "/api/intents/in_x/wait"},
		{http.MethodGet, "/api/instructions"},
		{http.MethodGet, "/api/instructions/instruction_x"},
		{http.MethodPost, "/api/instructions/instruction_x/ack"},
	} {
		req := httptest.NewRequest(tc.method, tc.path, nil)
		if _, pattern := mux.Handler(req); pattern == "" {
			t.Errorf("%s %s is not on the participant face", tc.method, tc.path)
		}
	}
}

func TestParticipantEditsPlanTextAndSignsItWithTheParticipantID(t *testing.T) {
	s, p := newBindingServer(t)
	peer, err := p.Store.CreateIntent(model.Intent{Title: "同伴的意图", Description: "d"})
	if err != nil {
		t.Fatal(err)
	}
	rec := participantCall(t, s, peerIdentity(), http.MethodPatch, "/api/intents/"+peer.ID,
		map[string]any{"version": peer.EditVersion, "title": "同伴改过的标题"})
	if rec.Code != http.StatusOK {
		t.Fatalf("participant edit: %d %s", rec.Code, rec.Body.String())
	}
	got, _ := p.Store.GetIntent(peer.ID)
	if got.EditedBy != "pt_peer" || got.Title != "同伴改过的标题" {
		t.Fatalf("edit = edited_by %q title %q, want the participant id and the new text", got.EditedBy, got.Title)
	}

	other, err := p.Store.CreateIntent(model.Intent{Title: "指挥官的意图"})
	if err != nil {
		t.Fatal(err)
	}
	rec = projectCallAs(t, s, collab.CommanderID, http.MethodPatch, "/api/intents/"+other.ID,
		map[string]any{"version": other.EditVersion, "title": "指挥官改过"})
	if rec.Code != http.StatusOK {
		t.Fatalf("commander edit: %d %s", rec.Code, rec.Body.String())
	}
	got, _ = p.Store.GetIntent(other.ID)
	if got.EditedBy != collab.CommanderID {
		t.Fatalf("commander edit = edited_by %q, want %q", got.EditedBy, collab.CommanderID)
	}
}

func TestParticipantParksAndReopensWithTheParticipantID(t *testing.T) {
	s, p := newBindingServer(t)
	in, err := p.Store.CreateIntent(model.Intent{Title: "同伴停放"})
	if err != nil {
		t.Fatal(err)
	}
	rec := participantCall(t, s, peerIdentity(), http.MethodPost, "/api/intents/"+in.ID+"/park",
		map[string]any{"reason": "前提没成立，先放一边"})
	if rec.Code != http.StatusOK {
		t.Fatalf("participant park: %d %s", rec.Code, rec.Body.String())
	}
	got, _ := p.Store.GetIntent(in.ID)
	if got.Status != model.StatusParked || got.StoppedBy != "pt_peer" || got.ParkReason == "" {
		t.Fatalf("park = %+v, want parked and signed by the participant", got)
	}

	rec = participantCall(t, s, peerIdentity(), http.MethodPost, "/api/intents/"+in.ID+"/reopen", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("participant reopen: %d %s", rec.Code, rec.Body.String())
	}
	got, _ = p.Store.GetIntent(in.ID)
	if got.Status != model.StatusPending || got.StoppedBy != "" {
		t.Fatalf("reopen = %+v, want pending with the stop cleared", got)
	}
}

func TestParticipantRetriesAParkedDirectionAndTheRunRecordsTheStarter(t *testing.T) {
	s, p := newBindingServer(t)
	in, err := p.Store.CreateIntent(model.Intent{Title: "同伴重试"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.ParkIntent(in.ID, "先停"); err != nil {
		t.Fatal(err)
	}
	rec := participantCall(t, s, peerIdentity(), http.MethodPost, "/api/intents/"+in.ID+"/retry",
		map[string]any{"note": "前提补上了，再跑"})
	if rec.Code != http.StatusAccepted {
		t.Fatalf("participant retry: %d %s", rec.Code, rec.Body.String())
	}
	var body struct {
		RunID string `json:"run_id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Second, func() bool {
		run, ok := p.Store.GetRun(body.RunID)
		if !ok {
			return false
		}
		for _, info := range run.Infos {
			if strings.Contains(info, "由执行者 pt_peer 重试") {
				return true
			}
		}
		return false
	})
}

func TestParticipantSettlesWithCitedEvidence(t *testing.T) {
	s, p := newBindingServer(t)
	in, err := p.Store.CreateIntent(model.Intent{Title: "同伴收口"})
	if err != nil {
		t.Fatal(err)
	}
	fact, err := p.Store.AddFact(model.Fact{IntentID: in.ID, Kind: "note", Title: "已有证据"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.ParkIntent(in.ID, "等判定"); err != nil {
		t.Fatal(err)
	}
	rec := participantCall(t, s, peerIdentity(), http.MethodPost, "/api/intents/"+in.ID+"/settle",
		map[string]any{"note": "证据已经够", "fact_ids": []string{fact.ID}})
	if rec.Code != http.StatusOK {
		t.Fatalf("participant settle: %d %s", rec.Code, rec.Body.String())
	}
	got, _ := p.Store.GetIntent(in.ID)
	if got.Status != model.StatusDone || got.DoneDeclaredBy != "pt_peer" {
		t.Fatalf("settle = %+v, want done signed by the participant", got)
	}
}

func TestOperatorStopRefusesParticipantRunAndReopen(t *testing.T) {
	s, p := newBindingServer(t)
	in, err := p.Store.CreateIntent(model.Intent{Title: "操作员停下"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Store.UpdateIntent(in.ID, func(i *model.Intent) {
		i.StoppedBy, i.StoppedReason = model.StopActorOperator, "操作员叫停"
	}); err != nil {
		t.Fatal(err)
	}
	rec := participantCall(t, s, peerIdentity(), http.MethodPost, "/api/intents/"+in.ID+"/run", nil)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "stopped_by_operator") {
		t.Fatalf("participant run of an operator stop: %d %s, want the operator-stop 409", rec.Code, rec.Body.String())
	}

	if _, err := s.ParkIntentBy(in.ID, "操作员叫停", model.StopActorOperator); err != nil {
		t.Fatal(err)
	}
	rec = participantCall(t, s, peerIdentity(), http.MethodPost, "/api/intents/"+in.ID+"/reopen", nil)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "stopped_by_operator") {
		t.Fatalf("participant reopen of an operator stop: %d %s, want the operator-stop 409", rec.Code, rec.Body.String())
	}
}

func TestParticipantContinuesAFinishedTurn(t *testing.T) {
	s, p := newBindingServer(t)
	in, err := p.Store.CreateIntent(model.Intent{Title: "同伴续跑"})
	if err != nil {
		t.Fatal(err)
	}
	runID, err := s.StartRun(in.ID)
	if err != nil {
		t.Fatal(err)
	}
	waitRun(t, p, runID)
	waitFor(t, 5*time.Second, func() bool {
		got, ok := p.Store.GetIntent(in.ID)
		return ok && got.Status == model.StatusDone
	})
	// A continued turn needs the trajectory pointer the previous run left.
	if err := aopexec.WriteSession(filepath.Join(p.CaseDir, in.ID), aopexec.SessionInfo{URL: "http://fixture", Session: "s_prev"}); err != nil {
		t.Fatal(err)
	}
	rec := participantCall(t, s, peerIdentity(), http.MethodPost, "/api/intents/"+in.ID+"/continue",
		map[string]any{"note": "接着上一轮"})
	if rec.Code != http.StatusAccepted {
		t.Fatalf("participant continue: %d %s", rec.Code, rec.Body.String())
	}
	var body struct {
		RunID string `json:"run_id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Second, func() bool {
		run, ok := p.Store.GetRun(body.RunID)
		if !ok {
			return false
		}
		for _, info := range run.Infos {
			if strings.Contains(info, "由执行者 pt_peer 续跑") {
				return true
			}
		}
		return false
	})
}

func TestParticipantSaysAsItself(t *testing.T) {
	s, ex, in := newSteerServer(t)
	posts := &postRecorder{}
	s.PostMessage = posts.fn
	if err := aopexec.WriteSession(filepath.Join(s.CaseRoot, in.ID), aopexec.SessionInfo{URL: "http://fixture", Session: "s_live"}); err != nil {
		t.Fatal(err)
	}
	rec := participantCall(t, s, peerIdentity(), http.MethodPost, "/api/intents/"+in.ID+"/say",
		map[string]any{"text": "这条线索我这边也有"})
	if rec.Code != http.StatusAccepted {
		t.Fatalf("participant say: %d %s", rec.Code, rec.Body.String())
	}
	all := posts.all()
	if len(all) != 1 || all[0].From != "pt_peer" {
		t.Fatalf("say posts = %+v, want one from pt_peer", all)
	}
	_ = ex
}

func TestParticipantSteersARunningTurn(t *testing.T) {
	s, _, in := newSteerServer(t)
	workDir := filepath.Join(s.CaseRoot, in.ID)
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(executor.SessionPath(workDir), []byte(`{"seq":1}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	rec := participantCall(t, s, peerIdentity(), http.MethodPost, "/api/intents/"+in.ID+"/steer",
		map[string]any{"note": "改走另一条路"})
	if rec.Code != http.StatusAccepted {
		t.Fatalf("participant steer: %d %s", rec.Code, rec.Body.String())
	}
}
