package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/kksty/saker/internal/aopexec"
	"github.com/kksty/saker/internal/api"
	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/ioa"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/node"
	"github.com/kksty/saker/internal/project"
)

func TestHubSayCarriesSenderAttributionOutsideTheEnvelope(t *testing.T) {
	var bodies []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
			_, _ = w.Write([]byte(`{"id":"msg-1"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	reg, err := node.New([]node.Spec{{ID: "local", AOP: srv.URL, Token: "tok"}}, "local")
	if err != nil {
		t.Fatal(err)
	}
	h := &hub{cfg: hubConfig{Nodes: reg}, ioaClients: map[string]*ioa.Client{}}
	sess := aopexec.SessionInfo{Session: "sess-1", URL: srv.URL}
	target := model.Intent{Node: "local"}
	p := &project.Project{Manifest: project.Manifest{ID: "p-test"}}
	meta := api.DeliveryMeta{From: "operator", Kind: "question"}

	if _, err := h.say(context.Background(), p, target, sess, "请问进展", false, "evt-1", false, nil, "", meta); err != nil {
		t.Fatal(err)
	}
	if _, err := h.say(context.Background(), p, target, sess, "回答", false, "evt-2", false, nil, "ioa-orig-1",
		api.DeliveryMeta{From: collab.CommanderID, Kind: "answer"}); err != nil {
		t.Fatal(err)
	}
	if len(bodies) != 2 {
		t.Fatalf("posted %d records, want 2", len(bodies))
	}

	plain := bodies[0]
	content, _ := plain["content"].(map[string]any)
	if content["text"] != "请问进展" || content["saker_from"] != "operator" || content["kind"] != "question" {
		t.Fatalf("attributed content = %v", content)
	}
	envelope, _ := plain["meta"].(map[string]any)
	if envelope["version"] != float64(1) || envelope["event"] != "message" || envelope["id"] != "evt-1" {
		t.Fatalf("v1 envelope = %v", envelope)
	}
	for _, key := range []string{"saker_from", "kind"} {
		if _, ok := envelope[key]; ok {
			t.Fatalf("attribution leaked into the v1 envelope: %v", envelope)
		}
	}
	if source, _ := envelope["source"].(map[string]any); source["session_id"] != operatorSentinel("p-test") {
		t.Fatalf("plain source = %v, want the operator sentinel", envelope["source"])
	}
	refs, _ := plain["refs"].(map[string]any)
	if _, ok := refs["messages"]; ok {
		t.Fatalf("a plain delivery carried a reply edge: %v", refs)
	}

	reply := bodies[1]
	replyMeta, _ := reply["meta"].(map[string]any)
	if source, _ := replyMeta["source"].(map[string]any); source["session_id"] != commanderSentinel("p-test") {
		t.Fatalf("reply source = %v, want the commander sentinel", replyMeta["source"])
	}
	replyRefs, _ := reply["refs"].(map[string]any)
	messages, _ := replyRefs["messages"].([]any)
	if len(messages) != 1 || messages[0] != "ioa-orig-1" {
		t.Fatalf("reply edge = %v", replyRefs)
	}
}
