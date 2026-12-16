package api

// A message is idempotent only when the caller supplies an idempotency key.
//
// Before this change sayFrom and postPeerMessage folded (intent, sender) or
// (project, sender, recipient) into the event id even when the caller sent no
// key. Every later unkeyed message therefore had the same application id: a
// different body came back as a conflict — 409 message_idempotency_conflict on
// the peer path, an unmapped 500 on the say path — while an identical body was
// dropped as a replay. The failure needs a projection that still holds the first
// write — the fixture's lookup is what makes this package exercise the replay
// path at all.

import (
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/collab"
)

// Two says on one running direction, from one sender, without a key: two
// records with two application ids. Boundary: the same key must still fold
// (the keyed test below), and only the key makes a send idempotent.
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

// Two peer messages from one participant to the same recipient without a key
// are two records. Boundary: the recipient's generation and liveness are
// unchanged, so only the id derivation decides the outcome.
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

// A key is still the idempotency handle: the same key and body answer the first
// record, the same key with another body is a conflict. Both messages go to a
// live direction, so the replay reads the projection the fixture records.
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

// The peer path keeps the same contract: one key, one record.
func TestPeerMessageWithIdempotencyKeyReplaysOnce(t *testing.T) {
	f := newAgentFixture(t)
	f.makeLive(t)
	to := collab.ParticipantID(f.target.ID)
	// This fixture records writes in f.posts instead of the projection; the
	// replay path reads them back the way the hub's observation does.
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
