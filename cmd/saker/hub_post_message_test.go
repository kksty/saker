package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/kksty/saker/internal/aopexec"
	"github.com/kksty/saker/internal/api"
	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/ioa"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/node"
	"github.com/kksty/saker/internal/project"
)

func TestPostMessageResolvesLiveSessionOrSentinel(t *testing.T) {
	var bodies []map[string]any
	ioaSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ioa/spaces":
			_, _ = w.Write([]byte(`[{"id":"sp","name":"default"}]`))
		case "/ioa/nodes":
			_, _ = w.Write([]byte(`[{"id":"web-id","name":"cyber.web"},{"id":"agent-id","name":"local"}]`))
		case "/ioa/spaces/sp/messages":
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("decode: %v", err)
			}
			bodies = append(bodies, body)
			_, _ = w.Write([]byte(fmt.Sprintf(`{"id":"msg-%d"}`, len(bodies))))
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer ioaSrv.Close()

	root := t.TempDir()
	mgr, err := project.Open(filepath.Join(root, "projects"))
	if err != nil {
		t.Fatal(err)
	}
	p, err := mgr.Create("project", "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Store.Close() })
	srv := api.New(p.Store, nil, root, p.CaseDir)
	reg, err := node.New([]node.Spec{{ID: "local", AOP: ioaSrv.URL, Token: "tok"}}, "local")
	if err != nil {
		t.Fatal(err)
	}
	h := &hub{cfg: hubConfig{Nodes: reg}, ioaClients: map[string]*ioa.Client{}}
	k := &kit{proj: p, srv: srv}

	if _, err := h.postMessage(context.Background(), k, api.PostMessageRequest{
		ToParticipantID: collab.CommanderID, From: collab.OperatorID,
		Kind: "operator_request_resolved", EventID: "evt-notice", Text: "通知",
	}); err != nil {
		t.Fatal(err)
	}
	notice := bodies[0]
	noticeMeta, _ := notice["meta"].(map[string]any)
	noticeTarget, _ := noticeMeta["target"].(map[string]any)
	if noticeTarget["session_id"] != commanderSentinel(p.ID) {
		t.Fatalf("commander address = %v", noticeTarget)
	}
	noticeContent, _ := notice["content"].(map[string]any)
	if noticeContent["saker_from"] != collab.OperatorID || noticeContent["kind"] != "operator_request_resolved" {
		t.Fatalf("notice content = %v", noticeContent)
	}
	if noticeMeta["id"] != "evt-notice" {
		t.Fatalf("notice envelope = %v", noticeMeta)
	}
	if source, _ := noticeMeta["source"].(map[string]any); source["session_id"] != operatorSentinel(p.ID) {
		t.Fatalf("notice source = %v, want the operator sentinel", noticeMeta["source"])
	}

	in, err := p.Store.CreateIntent(model.Intent{Title: "意图"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.postMessage(context.Background(), k, api.PostMessageRequest{
		ToParticipantID: collab.ParticipantID(in.ID), From: collab.CommanderID,
		Kind: "say", EventID: "evt-offline", Text: "离线指令",
	}); err != nil {
		t.Fatal(err)
	}
	offline := bodies[1]
	offlineMeta, _ := offline["meta"].(map[string]any)
	offlineTarget, _ := offlineMeta["target"].(map[string]any)
	if offlineTarget["session_id"] != collab.ParticipantID(in.ID) {
		t.Fatalf("offline intent address = %v", offlineTarget)
	}
	if _, exists := offlineTarget["task_id"]; exists {
		t.Fatalf("offline intent address exposed the internal task id: %v", offlineTarget)
	}
	if _, ok := offlineMeta["interrupt"]; ok {
		t.Fatalf("a non-interrupting message gained the interrupt flag: %v", offlineMeta)
	}
	if source, _ := offlineMeta["source"].(map[string]any); source["session_id"] != commanderSentinel(p.ID) {
		t.Fatalf("offline source = %v, want the commander sentinel", offlineMeta["source"])
	}

	writeSessionMarker(t, p.CaseDir, in.ID, "sess-live")
	run, err := p.Store.AddRun(model.Run{IntentID: in.ID, Node: "local", SessionID: "sess-live"})
	if err != nil {
		t.Fatal(err)
	}
	if err := aopexec.BindSession(filepath.Join(p.CaseDir, in.ID), run.ID, "sess-live"); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Store.UpdateRun(run.ID, func(r *model.Run) { r.Status = model.RunRunning }); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Store.UpdateIntent(in.ID, func(i *model.Intent) {
		i.Status = model.StatusRunning
		i.RunID = run.ID
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.postMessage(context.Background(), k, api.PostMessageRequest{
		ToParticipantID: collab.ParticipantID(in.ID), From: collab.CommanderID,
		Kind: "say", EventID: "evt-live", Text: "在线指令",
	}); err != nil {
		t.Fatal(err)
	}
	liveMeta, _ := bodies[2]["meta"].(map[string]any)
	liveTarget, _ := liveMeta["target"].(map[string]any)
	if liveTarget["session_id"] != "sess-live" {
		t.Fatalf("live intent address = %v", liveTarget)
	}
	if source, _ := liveMeta["source"].(map[string]any); source["session_id"] != commanderSentinel(p.ID) {
		t.Fatalf("live source = %v, want the commander sentinel", liveMeta["source"])
	}

	if _, err := h.postMessage(context.Background(), k, api.PostMessageRequest{
		ToParticipantID: collab.CommanderID, From: collab.ParticipantID(in.ID),
		Kind: "say", EventID: "evt-peer", Text: "同伴发出的消息",
	}); err != nil {
		t.Fatal(err)
	}
	peer := bodies[3]
	peerMeta, _ := peer["meta"].(map[string]any)
	if _, exists := peerMeta["source"]; exists {
		t.Fatalf("peer message exposed the internal intent sentinel as its source session: %v", peerMeta["source"])
	}
	peerContent, _ := peer["content"].(map[string]any)
	if peerContent["saker_from"] != collab.ParticipantID(in.ID) {
		t.Fatalf("peer attribution = %v, want the public participant address", peerContent["saker_from"])
	}
}
