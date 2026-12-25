package api

import (
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/collab"
)

func TestSayWithoutIdempotencyKeyDoesNotCollide(t *testing.T) {
	s, _, in := newSteerServer(t)
	writeSayMarker(t, filepath.Join(s.CaseRoot, in.ID))
	posts := installPostRecorder(s)

	body := func(text string) map[string]any { return map[string]any{"text": text} }
	first := call(t, s, http.MethodPost, "/api/intents/"+in.ID+"/say", body("先收窄到登录口"))
	second := call(t, s, http.MethodPost, "/api/intents/"+in.ID+"/say", body("再看一下改密口"))
	if first.Code != http.StatusAccepted || second.Code != http.StatusAccepted {
		t.Fatalf("unkeyed says = %d %s / %d %s, want two 202s",
			first.Code, first.Body.String(), second.Code, second.Body.String())
	}
	all := posts.all()
	if len(all) != 2 {
		t.Fatalf("unkeyed says wrote %d IOA records, want 2: %+v", len(all), all)
	}
	if all[0].EventID == all[1].EventID {
		t.Fatalf("two unkeyed says share event id %q", all[0].EventID)
	}
	if !strings.Contains(all[0].Text, "先收窄到登录口") || !strings.Contains(all[1].Text, "再看一下改密口") {
		t.Fatalf("bodies = %q / %q", all[0].Text, all[1].Text)
	}
}

func TestPeerMessagesWithoutIdempotencyKeyAreDistinct(t *testing.T) {
	f := newAgentFixture(t)
	f.makeLive(t)
	to := collab.ParticipantID(f.target.ID)
	for i, text := range []string{"第一条", "第二条"} {
		rec := participantCall(t, f.srv, f.srcID, http.MethodPost, "/api/messages", sendBody(to, "", text))
		if rec.Code != http.StatusAccepted {
			t.Fatalf("unkeyed message %d = %d %s", i, rec.Code, rec.Body.String())
		}
	}
	if len(f.posts) != 2 {
		t.Fatalf("unkeyed peer messages wrote %d IOA records, want 2", len(f.posts))
	}
	if f.posts[0].EventID == f.posts[1].EventID {
		t.Fatalf("two unkeyed peer messages share event id %q", f.posts[0].EventID)
	}
}

func TestSayWithIdempotencyKeyReplaysAndConflicts(t *testing.T) {
	s, _, in := newSteerServer(t)
	writeSayMarker(t, filepath.Join(s.CaseRoot, in.ID))
	posts := installPostRecorder(s)

	body := map[string]any{"text": "用同一个 key", "idempotency_key": "say-k1"}
	first := call(t, s, http.MethodPost, "/api/intents/"+in.ID+"/say", body)
	if first.Code != http.StatusAccepted {
		t.Fatalf("first keyed say = %d %s", first.Code, first.Body.String())
	}
	again := call(t, s, http.MethodPost, "/api/intents/"+in.ID+"/say", body)
	if again.Code != http.StatusAccepted {
		t.Fatalf("replayed keyed say = %d %s", again.Code, again.Body.String())
	}
	if got := len(posts.all()); got != 1 {
		t.Fatalf("replayed keyed say wrote IOA again: %d records", got)
	}
	firstID := posts.last().EventID
	if !strings.Contains(again.Body.String(), firstID) {
		t.Fatalf("replay answered %s, want the first message id %q", again.Body.String(), firstID)
	}

	changed := call(t, s, http.MethodPost, "/api/intents/"+in.ID+"/say",
		map[string]any{"text": "同一个 key 换了正文", "idempotency_key": "say-k1"})
	if changed.Code != http.StatusConflict || !strings.Contains(changed.Body.String(), "message_idempotency_conflict") {
		t.Fatalf("reused key with changed body = %d %s, want 409 message_idempotency_conflict", changed.Code, changed.Body.String())
	}
	if got := len(posts.all()); got != 1 {
		t.Fatalf("conflicting say wrote IOA: %d records", got)
	}
}

func TestSayWithIdempotencyKeyReplaysWhenInterruptFlagChanges(t *testing.T) {
	s, _, in := newSteerServer(t)
	writeSayMarker(t, filepath.Join(s.CaseRoot, in.ID))
	posts := installPostRecorder(s)
	first := call(t, s, http.MethodPost, "/api/intents/"+in.ID+"/say",
		map[string]any{"text": "同一条操作员消息", "idempotency_key": "say-interrupt-1", "interrupt": false})
	if first.Code != http.StatusAccepted {
		t.Fatalf("first say = %d %s", first.Code, first.Body.String())
	}
	second := call(t, s, http.MethodPost, "/api/intents/"+in.ID+"/say",
		map[string]any{"text": "同一条操作员消息", "idempotency_key": "say-interrupt-1", "interrupt": true})
	if second.Code != http.StatusAccepted {
		t.Fatalf("replayed say with changed interrupt = %d %s", second.Code, second.Body.String())
	}
	if got := len(posts.all()); got != 1 {
		t.Fatalf("changing interrupt under the same key wrote %d messages, want the original replay only", got)
	}
	if !strings.Contains(second.Body.String(), posts.all()[0].EventID) {
		t.Fatalf("replay answer %s does not name the first message id %q", second.Body.String(), posts.all()[0].EventID)
	}
}

func TestPeerMessageWithIdempotencyKeyReplaysOnce(t *testing.T) {
	f := newAgentFixture(t)
	f.makeLive(t)
	to := collab.ParticipantID(f.target.ID)
	f.srv.NativeMessageLookup = func(id string) (NativeMessage, bool) {
		for _, post := range f.posts {
			if post.EventID != id {
				continue
			}
			return NativeMessage{IOAMessageID: "ioa-" + id, EventID: id, From: post.From,
				To: post.ToParticipantID, Kind: post.Kind, Text: post.Text, FactRefs: post.FactRefs}, true
		}
		return NativeMessage{}, false
	}
	body := sendBody(to, "peer-k1", "同一个 key")
	if rec := participantCall(t, f.srv, f.srcID, http.MethodPost, "/api/messages", body); rec.Code != http.StatusAccepted {
		t.Fatalf("first = %d %s", rec.Code, rec.Body.String())
	}
	rec := participantCall(t, f.srv, f.srcID, http.MethodPost, "/api/messages", body)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"created":false`) {
		t.Fatalf("replay = %d %s, want 200 created=false", rec.Code, rec.Body.String())
	}
	if len(f.posts) != 1 {
		t.Fatalf("replayed peer message wrote IOA again: %d", len(f.posts))
	}
	other := sendBody(to, "peer-k1", "换了正文")
	if rec := participantCall(t, f.srv, f.srcID, http.MethodPost, "/api/messages", other); rec.Code != http.StatusConflict {
		t.Fatalf("conflict = %d %s", rec.Code, rec.Body.String())
	}
}

func TestChatAndDirectivesWithoutIdempotencyKeyAreDistinctMessages(t *testing.T) {
	s, _ := newBindingServer(t)
	posts := installPostRecorder(s)
	send := func(path string, body map[string]any) {
		t.Helper()
		if rec := call(t, s, http.MethodPost, path, body); rec.Code != http.StatusAccepted {
			t.Fatalf("POST %s = %d %s", path, rec.Code, rec.Body.String())
		}
	}
	for _, text := range []string{"第一条操作员消息", "第二条不同的操作员消息", "第一条操作员消息"} {
		send("/api/chat", map[string]any{"to": "commander", "text": text})
	}
	if got := len(posts.all()); got != 3 {
		t.Fatalf("unkeyed chat wrote %d records, want 3; repeated text must not be silently replayed", got)
	}
	for _, text := range []string{"第一条下发", "第二条不同的下发", "第一条下发"} {
		send("/api/directives", map[string]any{"target": "commander", "text": text})
	}
	if got := len(posts.all()); got != 6 {
		t.Fatalf("unkeyed directives produced %d total records, want 6", got)
	}
}
