package ioa

import (
	"context"
	"encoding/json"
	"github.com/kksty/saker/internal/testutil"
	"net/http"
	"testing"
)

func TestSendResolvesSpaceAndTargetsAgent(t *testing.T) {
	var gotPath, gotAuth, gotNode string
	var got sendMessage
	srv := testutil.NewServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ioa/spaces":
			_, _ = w.Write([]byte(`[{"id":"sp-1","name":"default","nodes":[{"id":"agent-id","name":"local"}]}]`))
		case "/ioa/nodes":
			_, _ = w.Write([]byte(`[{"id":"web-id","name":"cyber.web"},{"id":"agent-id","name":"local"}]`))
		case "/ioa/spaces/sp-1/messages":
			gotPath, gotAuth, gotNode = r.URL.Path, r.Header.Get("Authorization"), r.Header.Get("X-Node-ID")
			if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
				t.Errorf("decode: %v", err)
			}
			_, _ = w.Write([]byte(`{"id":"msg-1"}`))
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := New(srv.URL, "tok", "local")
	id, err := c.SendEvent(context.Background(), "aop-session", "看登录口", true, "evt-stable-1")
	if err != nil {
		t.Fatal(err)
	}
	if id != "msg-1" || gotPath != "/ioa/spaces/sp-1/messages" {
		t.Fatalf("id=%q path=%q", id, gotPath)
	}
	if gotAuth != "Bearer tok" || gotNode != "web-id" {
		t.Fatalf("auth=%q node=%q", gotAuth, gotNode)
	}
	if got.Content["text"] != "看登录口" {
		t.Fatalf("content=%v", got.Content)
	}
	if got.Refs == nil || len(got.Refs.Nodes) != 1 || got.Refs.Nodes[0] != "agent-id" {
		t.Fatalf("refs=%+v", got.Refs)
	}
	if got.Meta["version"] != float64(1) || got.Meta["event"] != "message" || got.Meta["id"] != "evt-stable-1" {
		t.Fatalf("meta=%v", got.Meta)
	}
	target, _ := got.Meta["target"].(map[string]any)
	if target["session_id"] != "aop-session" || got.Meta["interrupt"] != true {
		t.Fatalf("meta=%v", got.Meta)
	}
}

func TestSendRejectsMissingAgent(t *testing.T) {
	srv := testutil.NewServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ioa/spaces":
			_, _ = w.Write([]byte(`[{"id":"sp","name":"default"}]`))
		case "/ioa/nodes":
			_, _ = w.Write([]byte(`[{"id":"web-id","name":"cyber.web"}]`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	if _, err := New(srv.URL, "tok", "missing").Send(context.Background(), "s", "x", false); err == nil {
		t.Fatal("expected missing agent error")
	}
}

func TestSendReResolvesAfterTheHostRestarts(t *testing.T) {
	spaceID := "sp-1"
	srv := testutil.NewServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/ioa/spaces":
			_, _ = w.Write([]byte(`[{"id":"` + spaceID + `","name":"default"}]`))
		case r.URL.Path == "/ioa/nodes":
			_, _ = w.Write([]byte(`[{"id":"web-id","name":"cyber.web"},{"id":"agent-id","name":"local"}]`))
		case r.URL.Path == "/ioa/spaces/"+spaceID+"/messages":
			_, _ = w.Write([]byte(`{"id":"msg-` + spaceID + `"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := New(srv.URL, "tok", "local")
	if id, err := c.Send(context.Background(), "s1", "first", false); err != nil || id != "msg-sp-1" {
		t.Fatalf("first send = %q, %v", id, err)
	}

	spaceID = "sp-2"
	if id, err := c.Send(context.Background(), "s2", "second", false); err != nil || id != "msg-sp-2" {
		t.Fatalf("send after restart = %q, %v", id, err)
	}
}

func TestSendResultCarriesStableIDAndChain(t *testing.T) {
	var got sendMessage
	spaceID := "sp-r"
	srv := testutil.NewServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ioa/spaces":
			_, _ = w.Write([]byte(`[{"id":"` + spaceID + `","name":"default"}]`))
		case "/ioa/nodes":
			_, _ = w.Write([]byte(`[{"id":"web-id","name":"cyber.web"},{"id":"agent-id","name":"local"}]`))
		case "/ioa/spaces/" + spaceID + "/messages":
			if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
				t.Errorf("decode: %v", err)
			}
			_, _ = w.Write([]byte(`{"id":"msg-r"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := New(srv.URL, "tok", "local")
	id, err := c.SendResult(context.Background(), "sess-r", "result text", "evt-result-1", []string{"task-a", "task-b"})
	if err != nil || id != "msg-r" {
		t.Fatalf("SendResult = %q/%v", id, err)
	}
	if got.Meta["event"] != "task.result" || got.Meta["id"] != "evt-result-1" {
		t.Fatalf("meta = %v", got.Meta)
	}
	chain, ok := got.Meta["chain"].([]any)
	if !ok || len(chain) != 2 || chain[0] != "task-a" || chain[1] != "task-b" {
		t.Fatalf("chain = %v", got.Meta["chain"])
	}
	if _, err := c.SendResult(context.Background(), "sess-r", "x", "", nil); err == nil {
		t.Fatal("SendResult without a stable id accepted")
	}
}

func TestSendEventReplyCarriesTheReplyEdgeAndPlainSendDoesNot(t *testing.T) {
	var bodies []sendMessage
	srv := testutil.NewServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ioa/spaces":
			_, _ = w.Write([]byte(`[{"id":"sp","name":"default"}]`))
		case "/ioa/nodes":
			_, _ = w.Write([]byte(`[{"id":"web-id","name":"cyber.web"},{"id":"agent-id","name":"local"}]`))
		case "/ioa/spaces/sp/messages":
			var got sendMessage
			if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
				t.Errorf("decode: %v", err)
			}
			bodies = append(bodies, got)
			_, _ = w.Write([]byte(`{"id":"msg-1"}`))
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := New(srv.URL, "", "local")
	if _, err := c.Send(context.Background(), "sess", "普通消息", false); err != nil {
		t.Fatal(err)
	}
	if _, err := c.SendEventReply(context.Background(), "sess", "回复消息", false, "evt-reply", "orig-1"); err != nil {
		t.Fatal(err)
	}
	if len(bodies) != 2 {
		t.Fatalf("posted %d messages, want 2", len(bodies))
	}
	if bodies[0].Refs == nil || len(bodies[0].Refs.Messages) != 0 {
		t.Fatalf("plain send carried a reply edge: %+v", bodies[0].Refs)
	}
	reply := bodies[1]
	if reply.Refs == nil || len(reply.Refs.Nodes) != 1 || reply.Refs.Nodes[0] != "agent-id" {
		t.Fatalf("reply targets = %+v", reply.Refs)
	}
	if len(reply.Refs.Messages) != 1 || reply.Refs.Messages[0] != "orig-1" {
		t.Fatalf("reply edge = %+v, want refs.messages=[orig-1]", reply.Refs)
	}
	if reply.Meta["id"] != "evt-reply" || reply.Meta["event"] != "message" {
		t.Fatalf("reply meta = %v", reply.Meta)
	}
}

func TestAttributedSendCarriesTheSenderOutsideTheEnvelope(t *testing.T) {
	var bodies []sendMessage
	srv := testutil.NewServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ioa/spaces":
			_, _ = w.Write([]byte(`[{"id":"sp","name":"default"}]`))
		case "/ioa/nodes":
			_, _ = w.Write([]byte(`[{"id":"web-id","name":"cyber.web"},{"id":"agent-id","name":"local"}]`))
		case "/ioa/spaces/sp/messages":
			var got sendMessage
			if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
				t.Errorf("decode: %v", err)
			}
			bodies = append(bodies, got)
			_, _ = w.Write([]byte(`{"id":"msg-1"}`))
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := New(srv.URL, "", "local")
	if _, err := c.SendEventReplyAttributed(context.Background(), "sess", "回复消息", false, "evt-attributed", "orig-1",
		MessageAttribution{From: "operator", Kind: "question", Source: "saker:operator:p1"}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.SendResultAttributed(context.Background(), "sess", "结果", "evt-result", []string{"task-a"},
		MessageAttribution{From: "pt_in_a", Source: "saker:intent:in_a"}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Send(context.Background(), "sess", "普通消息", false); err != nil {
		t.Fatal(err)
	}
	if len(bodies) != 3 {
		t.Fatalf("posted %d messages, want 3", len(bodies))
	}

	reply := bodies[0]
	if reply.Content["text"] != "回复消息" || reply.Content["saker_from"] != "operator" || reply.Content["kind"] != "question" {
		t.Fatalf("attributed reply content = %v", reply.Content)
	}
	if reply.Refs == nil || len(reply.Refs.Messages) != 1 || reply.Refs.Messages[0] != "orig-1" {
		t.Fatalf("attributed reply lost its refs edge: %+v", reply.Refs)
	}
	for _, key := range []string{"saker_from", "kind"} {
		if _, ok := reply.Meta[key]; ok {
			t.Fatalf("attribution leaked into the v1 envelope: %v", reply.Meta)
		}
	}
	if source, _ := reply.Meta["source"].(map[string]any); source["session_id"] != "saker:operator:p1" {
		t.Fatalf("reply source = %v, want the operator sentinel", reply.Meta["source"])
	}

	result := bodies[1]
	if result.Content["saker_from"] != "pt_in_a" || result.Meta["event"] != "task.result" {
		t.Fatalf("attributed result = content %v meta %v", result.Content, result.Meta)
	}
	if source, _ := result.Meta["source"].(map[string]any); source["session_id"] != "saker:intent:in_a" {
		t.Fatalf("result source = %v, want the intent sentinel", result.Meta["source"])
	}

	plain := bodies[2]
	if _, ok := plain.Content["saker_from"]; ok {
		t.Fatalf("plain send gained attribution: %v", plain.Content)
	}
	if distinct, ok := plain.Content["kind"]; ok {
		t.Fatalf("plain send gained a kind: %v", distinct)
	}
	if _, ok := plain.Meta["source"]; ok {
		t.Fatalf("plain send gained a source: %v", plain.Meta)
	}
}

func TestSendToAddressesASentinelWithoutASession(t *testing.T) {
	var got sendMessage
	srv := testutil.NewServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ioa/spaces":
			_, _ = w.Write([]byte(`[{"id":"sp","name":"default"}]`))
		case "/ioa/nodes":
			_, _ = w.Write([]byte(`[{"id":"web-id","name":"cyber.web"},{"id":"agent-id","name":"local"}]`))
		case "/ioa/spaces/sp/messages":
			if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
				t.Errorf("decode: %v", err)
			}
			_, _ = w.Write([]byte(`{"id":"msg-sentinel"}`))
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := New(srv.URL, "", "local")
	id, err := c.SendTo(context.Background(), SendTarget{SessionID: "saker:intent:in_1", TaskID: "in_1"}, "离线消息", Outgoing{
		EventID: "evt-offline", From: "operator", Kind: "say", Source: "saker:operator:p1",
	})
	if err != nil {
		t.Fatal(err)
	}
	if id != "msg-sentinel" {
		t.Fatalf("id = %q", id)
	}
	envelope := got.Meta
	target, _ := envelope["target"].(map[string]any)
	if target["session_id"] != "saker:intent:in_1" || target["task_id"] != "in_1" {
		t.Fatalf("target = %v", target)
	}
	if envelope["id"] != "evt-offline" || envelope["event"] != "message" {
		t.Fatalf("envelope = %v", envelope)
	}
	if source, _ := envelope["source"].(map[string]any); source["session_id"] != "saker:operator:p1" {
		t.Fatalf("source = %v, want the operator sentinel", envelope["source"])
	}
	if got.Content["text"] != "离线消息" || got.Content["saker_from"] != "operator" || got.Content["kind"] != "say" {
		t.Fatalf("content = %v", got.Content)
	}
	if got.Refs == nil || len(got.Refs.Messages) != 0 {
		t.Fatalf("plain sentinel send carried a reply edge: %+v", got.Refs)
	}

	if _, err := c.SendTo(context.Background(), SendTarget{}, "无地址", Outgoing{}); err == nil {
		t.Fatal("a message without a target was accepted")
	}
}

func TestPickTargetPrefersNodeIDOverDisplayName(t *testing.T) {
	const id = "0123456789abcdef0123456789abcdef"
	nodes := []node{{ID: "other", Name: id}, {ID: id, Name: "local"}}
	c := &Client{Agent: id}
	if got := c.pickTarget(nodes); got != id {
		t.Fatalf("target = %q", got)
	}
	c.Agent = "local"
	if got := c.pickTarget(nodes); got != id {
		t.Fatalf("name target = %q", got)
	}
	nodes = append(nodes, node{ID: "another", Name: "local"})
	if got := c.pickTarget(nodes); got != "" {
		t.Fatal("ambiguous display name selected a node")
	}
	c.Agent = id
	if got := c.pickTarget(nodes); got != id {
		t.Fatal("explicit id lost its target")
	}
}
