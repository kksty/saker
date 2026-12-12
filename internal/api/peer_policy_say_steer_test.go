package api

// The peer policy is a property of the conversation, not of one verb.
//
// It was enforced only on POST /api/messages. Once say and steer opened on the
// participant face, a peer the policy forbids could say into another direction's
// live turn (interrupting it) or steer it (cancelling the turn and turning the
// note into the whole next prompt), and the 202/409 answer disclosed whether the
// target was running. Both now ask the policy first, before any state is read.

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/executor"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/project"
)

// peerLiveServer is a project with one running direction and a steerable
// trajectory, so say and steer can be attempted against a real target.
func peerLiveServer(t *testing.T) (*Server, *project.Project, model.Intent) {
	t.Helper()
	s, p := newBindingServer(t)
	s.Exec = &blockingExec{}
	in, err := p.Store.CreateIntent(model.Intent{Title: "目标意图", Description: "d"})
	if err != nil {
		t.Fatal(err)
	}
	runID, err := s.StartRun(in.ID)
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Second, func() bool { return s.Lifecycle.RunActive(runID) })
	workDir := filepath.Join(s.CaseRoot, in.ID)
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeSayMarker(t, workDir)
	if err := os.WriteFile(executor.SessionPath(workDir), []byte(`{"seq":1}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		s.CancelAll()
		s.WaitIdle(5 * time.Second)
	})
	return s, p, in
}

func TestParticipantSayAndSteerFollowThePeerPolicy(t *testing.T) {
	s, p, target := peerLiveServer(t)
	source := collab.Identity{ProjectID: p.ID, ParticipantID: "pt_src", IntentID: "in_src", RunID: "r_src"}
	posts := installPostRecorder(s)

	// Allowlist without a source-to-target rule: both verbs are refused before
	// the target's state is touched or disclosed.
	if _, err := p.SetPeerPolicy(project.PeerPolicy{Mode: project.PeerPolicyAllowlist}); err != nil {
		t.Fatal(err)
	}
	say := participantCall(t, s, source, http.MethodPost, "/api/intents/"+target.ID+"/say",
		map[string]any{"text": "插一句", "interrupt": true})
	if say.Code != http.StatusForbidden || !strings.Contains(say.Body.String(), "peer_denied") {
		t.Fatalf("denied say = %d %s, want 403 peer_denied", say.Code, say.Body.String())
	}
	if got := len(posts.all()); got != 0 {
		t.Fatalf("a denied say wrote %d IOA records", got)
	}
	cur, _ := p.Store.GetIntent(target.ID)
	run, _ := p.Store.GetRun(cur.RunID)
	if cur.Status != model.StatusRunning || run.Status != model.RunRunning {
		t.Fatalf("a denied say changed the target: %s/%s", cur.Status, run.Status)
	}

	steer := participantCall(t, s, source, http.MethodPost, "/api/intents/"+target.ID+"/steer",
		map[string]any{"note": "换个入口"})
	if steer.Code != http.StatusForbidden || !strings.Contains(steer.Body.String(), "peer_denied") {
		t.Fatalf("denied steer = %d %s, want 403 peer_denied", steer.Code, steer.Body.String())
	}
	cur, _ = p.Store.GetIntent(target.ID)
	run, _ = p.Store.GetRun(cur.RunID)
	if run.Status != model.RunRunning || cur.SteerCount != 0 {
		t.Fatalf("a denied steer touched the target: run=%s steer_count=%d", run.Status, cur.SteerCount)
	}

	// A participant's own direction is not subject to the policy: the say is
	// answered on its own state (not running), never with peer_denied.
	own := collab.Identity{ProjectID: p.ID, ParticipantID: collab.ParticipantID(target.ID), IntentID: target.ID, RunID: "r_own"}
	ownSay := participantCall(t, s, own, http.MethodPost, "/api/intents/"+target.ID+"/say",
		map[string]any{"text": "自己说"})
	if ownSay.Code != http.StatusAccepted {
		t.Fatalf("a participant's own say = %d %s, want 202", ownSay.Code, ownSay.Body.String())
	}
	before := len(posts.all())

	// With the rule, both verbs go through.
	if _, err := p.SetPeerPolicy(project.PeerPolicy{
		Mode:  project.PeerPolicyAllowlist,
		Allow: []project.PeerRule{{From: "pt_src", To: collab.ParticipantID(target.ID)}},
	}); err != nil {
		t.Fatal(err)
	}
	if rec := participantCall(t, s, source, http.MethodPost, "/api/intents/"+target.ID+"/say",
		map[string]any{"text": "插一句"}); rec.Code != http.StatusAccepted {
		t.Fatalf("allowed say = %d %s", rec.Code, rec.Body.String())
	}
	if got := len(posts.all()); got != before+1 {
		t.Fatalf("allowed say wrote %d IOA records, want %d", got, before+1)
	}
	steer = participantCall(t, s, source, http.MethodPost, "/api/intents/"+target.ID+"/steer",
		map[string]any{"note": "换个入口"})
	if steer.Code != http.StatusAccepted {
		t.Fatalf("allowed steer = %d %s", steer.Code, steer.Body.String())
	}
}

// A continue remark carries its sender: the next turn must not read a peer's
// words as the operator's, whose instruction outranks everything in the project.
func TestContinueNoteIsAttributedToItsSender(t *testing.T) {
	for _, tc := range []struct {
		name string
		call func(t *testing.T, s *Server, in model.Intent) *httptest.ResponseRecorder
		want string
	}{
		{
			name: "参与者",
			call: func(t *testing.T, s *Server, in model.Intent) *httptest.ResponseRecorder {
				id := collab.Identity{ProjectID: "p", ParticipantID: "pt_x", IntentID: in.ID, RunID: "r_src"}
				return participantCall(t, s, id, http.MethodPost, "/api/intents/"+in.ID+"/continue",
					map[string]any{"note": "接着补"})
			},
			want: "同伴执行者 pt_x 的备注：接着补",
		},
		{
			name: "操作员",
			call: func(t *testing.T, s *Server, in model.Intent) *httptest.ResponseRecorder {
				return call(t, s, http.MethodPost, "/api/intents/"+in.ID+"/continue", map[string]any{"note": "接着补"})
			},
			want: "操作员备注：接着补",
		},
		{
			name: "指挥官",
			call: func(t *testing.T, s *Server, in model.Intent) *httptest.ResponseRecorder {
				return commanderCall(t, s, http.MethodPost, "/api/intents/"+in.ID+"/continue", map[string]any{"note": "接着补"})
			},
			want: "指挥官备注：接着补",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, ex, in, _ := finishedServer(t, model.StatusDone, model.RunDone, true)
			rec := tc.call(t, s, in)
			if rec.Code != http.StatusAccepted {
				t.Fatalf("continue = %d %s", rec.Code, rec.Body.String())
			}
			waitFor(t, 5*time.Second, func() bool { return len(ex.requests()) == 1 })
			prompt := ex.requests()[0].Prompt
			if !strings.Contains(prompt, tc.want) {
				t.Fatalf("continue prompt lacks %q:\n%s", tc.want, prompt)
			}
			if tc.name == "参与者" && strings.Contains(prompt, "操作员备注") {
				t.Fatalf("a participant's remark was passed off as the operator's:\n%s", prompt)
			}
		})
	}
}
