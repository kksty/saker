package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kksty/saker/internal/api"
	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/ioa"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/node"
	"github.com/kksty/saker/internal/project"
)

type bounceCaptures struct {
	mu     sync.Mutex
	bodies []map[string]any
}

func (c *bounceCaptures) add(body map[string]any) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.bodies = append(c.bodies, body)
}

func (c *bounceCaptures) all() []map[string]any {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]map[string]any, len(c.bodies))
	copy(out, c.bodies)
	return out
}

func bounceFixture(t *testing.T, transport func(*bounceCaptures) http.Handler) (*hub, *kit, *project.Project, func() []map[string]any) {
	t.Helper()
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
	q, err := mgr.Create("other", "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = q.Store.Close() })
	srv := api.New(p.Store, nil, root, p.CaseDir)
	a, err := p.Store.CreateIntent(model.Intent{Title: "发消息的"})
	if err != nil {
		t.Fatal(err)
	}
	b, err := p.Store.CreateIntent(model.Intent{Title: "同伴"})
	if err != nil {
		t.Fatal(err)
	}
	writeSessionMarker(t, p.CaseDir, a.ID, "sess-a")
	writeSessionMarker(t, p.CaseDir, b.ID, "sess-b")
	if _, err := p.Store.AddRun(model.Run{IntentID: a.ID, Node: "local", SessionID: "sess-a"}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Store.AddRun(model.Run{IntentID: b.ID, Node: "local", SessionID: "sess-b"}); err != nil {
		t.Fatal(err)
	}
	qsrv := api.New(q.Store, nil, root, q.CaseDir)
	qin, err := q.Store.CreateIntent(model.Intent{Title: "别项目的意图"})
	if err != nil {
		t.Fatal(err)
	}
	writeSessionMarker(t, q.CaseDir, qin.ID, "sess-other-project")
	if _, err := q.Store.AddRun(model.Run{IntentID: qin.ID, Node: "local", SessionID: "sess-other-project"}); err != nil {
		t.Fatal(err)
	}

	endpoint := "http://127.0.0.1:1"
	captures := &bounceCaptures{}
	if transport != nil {
		capture := httptest.NewServer(transport(captures))
		t.Cleanup(capture.Close)
		endpoint = capture.URL
	} else {
		dead := httptest.NewServer(http.NotFoundHandler())
		dead.Close()
		endpoint = dead.URL
	}
	reg, err := node.New([]node.Spec{{ID: "local", AOP: endpoint, Token: "tok"}}, "local")
	if err != nil {
		t.Fatal(err)
	}
	h := &hub{cfg: hubConfig{Nodes: reg}, ioaClients: map[string]*ioa.Client{}}
	k := &kit{proj: p, srv: srv}
	h.kits = map[string]*kit{p.ID: k, q.ID: {proj: q, srv: qsrv}}
	return h, k, p, captures.all
}

func captureBounceHandler(captures *bounceCaptures) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ioa/spaces":
			_, _ = w.Write([]byte(`[{"id":"sp","name":"default"}]`))
		case "/ioa/nodes":
			_, _ = w.Write([]byte(`[{"id":"web-id","name":"cyber.web"},{"id":"agent-id","name":"local"}]`))
		case "/ioa/spaces/sp/messages":
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				return
			}
			captures.add(body)
			_, _ = fmt.Fprintf(w, `{"id":"msg-%d"}`, len(captures.all()))
		default:
			http.NotFound(w, r)
		}
	})
}

func intentByTitle(t *testing.T, p *project.Project, title string) model.Intent {
	t.Helper()
	for _, in := range p.Store.ListIntents() {
		if in.Title == title {
			return in
		}
	}
	t.Fatalf("fixture intent %q not found", title)
	return model.Intent{}
}

func deadLetterRecord(senderSession, peerIntentID string) ioa.Record {
	return ioa.Record{
		Seq: 1, IOAMessageID: "m-dead", CreatedAt: time.Date(2026, 12, 11, 23, 40, 0, 0, time.UTC).Format(time.RFC3339Nano),
		Envelope: &ioa.Envelope{Version: 1, Event: ioa.EventMessage, ID: "evt-dead",
			Source: ioa.Address{SessionID: senderSession},
			Target: ioa.Address{SessionID: peerIntentID}},
		Content: map[string]any{"text": "请释放实例槽，host-a 已经空闲"},
	}
}

func TestUndeliverableNativeMessageIsMarkedAndReturnedToTheSenderOnce(t *testing.T) {
	h, k, p, posts := bounceFixture(t, captureBounceHandler)
	a := intentByTitle(t, p, "发消息的")
	b := intentByTitle(t, p, "同伴")
	dead := deadLetterRecord("sess-a", b.ID)

	if err := h.onNativeIOA(dead); err != nil {
		t.Fatalf("onNativeIOA: %v", err)
	}
	written := posts()
	if len(written) != 1 {
		t.Fatalf("bounce posts = %d, want exactly one: %v", len(written), written)
	}
	meta, _ := written[0]["meta"].(map[string]any)
	content, _ := written[0]["content"].(map[string]any)
	target, _ := meta["target"].(map[string]any)
	if got, _ := target["session_id"].(string); got != collab.ParticipantID(a.ID) {
		t.Fatalf("bounce address = %v, want the sender's public participant address", target)
	}
	if got, _ := content["saker_from"].(string); got != model.NoticeSenderID {
		t.Fatalf("bounce sender = %v, want the ledger notice identity", content)
	}
	if got, _ := content["kind"].(string); got != "notice" {
		t.Fatalf("bounce kind = %v, want the ordinary notice a prompt reads as mail", content)
	}
	if got, _ := meta["id"].(string); got != "native-undelivered:evt-dead" {
		t.Fatalf("bounce event id = %v, want the stable id derived from the record key", meta)
	}
	text, _ := content["text"].(string)
	for _, want := range []string{b.ID, "m-dead", "`address`", "`session`", "重发", collab.ParticipantID(b.ID)} {
		if !strings.Contains(text, want) {
			t.Fatalf("bounce text %q misses %q", text, want)
		}
	}

	if err := h.onNativeIOA(dead); err != nil {
		t.Fatalf("replayed onNativeIOA: %v", err)
	}
	for i, post := range posts() {
		meta, _ := post["meta"].(map[string]any)
		if got, _ := meta["id"].(string); got != "native-undelivered:evt-dead" {
			t.Fatalf("bounce #%d event id = %q, want every write of this bounce to share the one application identity", i, got)
		}
	}

	conv := h.projectIOAConversation(k, []ioa.Record{dead})
	if len(conv.Messages) != 1 {
		t.Fatalf("console rows = %+v, want the dead letter", conv.Messages)
	}
	row := conv.Messages[0]
	if row.Status != "undelivered" || row.ToAddress != b.ID || row.To != "" {
		t.Fatalf("console row = status %q to %q to_address %q, want undelivered with the raw address", row.Status, row.To, row.ToAddress)
	}
	if row.From != collab.ParticipantID(a.ID) {
		t.Fatalf("console row sender = %+v, want the sender participant", row)
	}
	perProject := projectMessages(k, []ioa.Record{dead})
	if len(perProject) != 1 || perProject[0].Status != "saved" || perProject[0].ToAddress != b.ID {
		t.Fatalf("per-project row = %+v, want saved with the raw address only", perProject)
	}

	env, err := ioa.ParseEnvelope(meta)
	if err != nil {
		t.Fatalf("captured bounce meta: %v", err)
	}
	bounce := ioa.Record{
		Seq: 2, IOAMessageID: "m-bounce", CreatedAt: time.Now().UTC().Format(time.RFC3339Nano),
		Envelope: env, Content: content,
	}
	before := len(posts())
	if err := h.onNativeIOA(bounce); err != nil {
		t.Fatalf("bounce record bounced: %v", err)
	}
	if got := len(posts()); got != before {
		raw, _ := json.Marshal(posts()[before:])
		t.Fatalf("the bounce record produced %d extra bounces: %s", got-before, raw)
	}
}

func TestUndeliverableJudgmentKeepsResolvableAndUnnamedTargetsOut(t *testing.T) {
	h, k, p, posts := bounceFixture(t, captureBounceHandler)
	a := intentByTitle(t, p, "发消息的")
	b := intentByTitle(t, p, "同伴")
	at := time.Date(2026, 12, 11, 23, 41, 0, 0, time.UTC).Format(time.RFC3339Nano)
	controls := []struct {
		name string
		rec  ioa.Record
	}{
		{"participant id target", ioa.Record{IOAMessageID: "c-pt", CreatedAt: at, Envelope: &ioa.Envelope{Version: 1, Event: ioa.EventMessage, ID: "evt-c-pt",
			Source: ioa.Address{SessionID: "sess-b"}, Target: ioa.Address{SessionID: collab.ParticipantID(a.ID)}},
			Content: map[string]any{"text": "按参与者 id 发"}}},
		{"peer run session target", ioa.Record{IOAMessageID: "c-sess", CreatedAt: at, Envelope: &ioa.Envelope{Version: 1, Event: ioa.EventMessage, ID: "evt-c-sess",
			Source: ioa.Address{SessionID: "sess-b"}, Target: ioa.Address{SessionID: "sess-a"}},
			Content: map[string]any{"text": "按会话发"}}},
		{"commander sentinel target", ioa.Record{IOAMessageID: "c-cmd", CreatedAt: at, Envelope: &ioa.Envelope{Version: 1, Event: ioa.EventMessage, ID: "evt-c-cmd",
			Source: ioa.Address{SessionID: "sess-a"}, Target: ioa.Address{SessionID: commanderSentinel(p.ID)}},
			Content: map[string]any{"text": "给指挥官"}}},
		{"no named target", ioa.Record{IOAMessageID: "c-none", CreatedAt: at, Envelope: &ioa.Envelope{Version: 1, Event: ioa.EventMessage, ID: "evt-c-none",
			Source: ioa.Address{SessionID: "sess-a"}},
			Content: map[string]any{"text": "走 harness 路由"}}},
		{"another project's session", ioa.Record{IOAMessageID: "c-other", CreatedAt: at, Envelope: &ioa.Envelope{Version: 1, Event: ioa.EventMessage, ID: "evt-c-other",
			Source: ioa.Address{SessionID: "sess-a"}, Target: ioa.Address{SessionID: "sess-other-project"}},
			Content: map[string]any{"text": "发给别的项目"}}},
		{"foreign source", ioa.Record{IOAMessageID: "c-foreign", CreatedAt: at, Envelope: &ioa.Envelope{Version: 1, Event: ioa.EventMessage, ID: "evt-c-foreign",
			Source: ioa.Address{SessionID: "unrelated-session"}, Target: ioa.Address{SessionID: "in_nowhere"}},
			Content: map[string]any{"text": "来源不归本实例"}}},
		{"target on another node", ioa.Record{IOAMessageID: "c-node", CreatedAt: at, Envelope: &ioa.Envelope{Version: 1, Event: ioa.EventMessage, ID: "evt-c-node",
			Source: ioa.Address{SessionID: "sess-a"}, Target: ioa.Address{SessionID: "in_nowhere", NodeID: "another-node"}},
			Content: map[string]any{"text": "目标在别的节点"}}},
	}
	for _, tc := range controls {
		t.Run(tc.name, func(t *testing.T) {
			if err := h.onNativeIOA(tc.rec); err != nil {
				t.Fatalf("onNativeIOA: %v", err)
			}
			if got := len(posts()); got != 0 {
				t.Fatalf("%s bounced (%d posts), want none", tc.name, got)
			}
			conv := h.projectIOAConversation(k, []ioa.Record{tc.rec})
			for _, row := range conv.Messages {
				if row.Status == "undelivered" {
					t.Fatalf("%s was marked undelivered in the console: %+v", tc.name, row)
				}
			}
		})
	}
	if got := len(posts()); got != 0 {
		t.Fatalf("controls wrote %d bounces", got)
	}

	local := ioa.Record{IOAMessageID: "c-node-local", CreatedAt: at, Envelope: &ioa.Envelope{Version: 1, Event: ioa.EventMessage, ID: "evt-c-node-local",
		Source: ioa.Address{SessionID: "sess-a"}, Target: ioa.Address{SessionID: b.ID, NodeID: "local"}},
		Content: map[string]any{"text": "本节点上的裸意图 id"}}
	if err := h.onNativeIOA(local); err != nil {
		t.Fatalf("onNativeIOA: %v", err)
	}
	written := posts()
	if len(written) != 1 {
		t.Fatalf("a dead letter on the local node wrote %d bounces, want 1", len(written))
	}
	target, _ := written[0]["meta"].(map[string]any)["target"].(map[string]any)
	if got, _ := target["session_id"].(string); got != collab.ParticipantID(a.ID) {
		t.Fatalf("local-node bounce address = %v, want the sender's public participant address", target)
	}
}

func TestUndeliverableBounceFailureDoesNotBlockTheObserver(t *testing.T) {
	h, _, p, posts := bounceFixture(t, nil)
	b := intentByTitle(t, p, "同伴")
	dead := deadLetterRecord("sess-a", b.ID)

	if err := h.onNativeIOA(dead); err != nil {
		t.Fatalf("a failed bounce surfaced as an observer error (the queue would wedge on this head): %v", err)
	}
	if got := len(posts()); got != 0 {
		t.Fatalf("posts = %d, want the failed write to have written nothing", got)
	}

	changed := h.ioaChanges.watch()
	later := ioa.Record{IOAMessageID: "m-later", Envelope: &ioa.Envelope{Version: 1, Event: ioa.EventMessage,
		Source: ioa.Address{SessionID: "sess-b"}, Target: ioa.Address{SessionID: "sess-a"}},
		Content: map[string]any{"text": "后续消息"}}
	if err := h.onNativeIOA(later); err != nil {
		t.Fatalf("the record after a failed bounce errored: %v", err)
	}
	select {
	case <-changed:
	default:
		t.Fatal("the later record did not notify the console stream")
	}
}

func TestProjectIOAConversationSnapshotsTheParticipantMapsOnce(t *testing.T) {
	h, k, p, posts := bounceFixture(t, captureBounceHandler)
	b := intentByTitle(t, p, "同伴")
	dead := deadLetterRecord("sess-a", b.ID)
	peer := ioa.Record{IOAMessageID: "m-peer", CreatedAt: dead.CreatedAt, Envelope: &ioa.Envelope{Version: 1, Event: ioa.EventMessage, ID: "evt-peer",
		Source: ioa.Address{SessionID: "sess-b"}, Target: ioa.Address{SessionID: "sess-a"}},
		Content: map[string]any{"text": "可解析的同伴消息"}}
	records := make([]ioa.Record, 0, 64)
	for i := range 64 {
		rec := dead
		if i%2 == 1 {
			rec = peer
		}
		rec.Seq = int64(i + 1)
		rec.IOAMessageID = fmt.Sprintf("%s-%d", rec.IOAMessageID, i)
		rec.Envelope.ID = fmt.Sprintf("%s-%d", rec.Envelope.ID, i)
		records = append(records, rec)
	}

	before := h.nativeScopeBuilds.Load()
	conv := h.projectIOAConversation(k, records)
	if got := h.nativeScopeBuilds.Load() - before; got != 1 {
		t.Fatalf("one %d-record projection rebuilt the participant maps %d times, want 1", len(records), got)
	}
	undelivered := 0
	for _, row := range conv.Messages {
		if row.Status != "undelivered" {
			continue
		}
		undelivered++
		if row.ToAddress == "" {
			t.Fatalf("undelivered row lost the raw address: %+v", row)
		}
	}
	if undelivered != 32 {
		t.Fatalf("undelivered rows = %d, want the 32 dead letters", undelivered)
	}
	if err := h.onNativeIOA(dead); err != nil {
		t.Fatalf("onNativeIOA: %v", err)
	}
	if got := len(posts()); got != 1 {
		t.Fatalf("observer bounce posts = %d, want 1", got)
	}
}
