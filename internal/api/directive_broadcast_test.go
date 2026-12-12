package api

// A broadcast is a message to the executors, and the commander has to know it
// happened: judging whether the operator's messages were followed is one of its
// three jobs. It used to write the recipient records and tell nobody.

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/model"
)

type broadcastResponse struct {
	Kind       string `json:"kind"`
	Target     string `json:"target"`
	BatchID    string `json:"batch_id"`
	Created    bool   `json:"created"`
	Total      int    `json:"total"`
	Failed     int    `json:"failed"`
	Recipients []struct {
		IntentID string `json:"intent_id"`
		Created  bool   `json:"created"`
		Error    string `json:"error,omitempty"`
	} `json:"recipients"`
	Escalation *struct {
		ID string `json:"id"`
	} `json:"escalation"`
}

func decodeBroadcast(t *testing.T, body []byte) broadcastResponse {
	t.Helper()
	var out broadcastResponse
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("decode broadcast response: %v (%s)", err, body)
	}
	return out
}

func broadcastPosts(posts *postRecorder) (directives, escalations []PostMessageRequest) {
	for _, post := range posts.all() {
		switch post.Kind {
		case "directive":
			directives = append(directives, post)
		case "escalation":
			escalations = append(escalations, post)
		}
	}
	return directives, escalations
}

// Three live directions, one done and one parked: the live ones get a record,
// the ended ones do not, and the commander gets one escalation that restates the
// text and the delivery count and points at the batch.
func TestBroadcastWritesRecipientsAndOneCommanderEscalation(t *testing.T) {
	s, p := newBindingServer(t)
	posts := installPostRecorder(s)
	var live []model.Intent
	for i := 0; i < 3; i++ {
		in, err := p.Store.CreateIntent(model.Intent{Title: "在办的方向"})
		if err != nil {
			t.Fatal(err)
		}
		live = append(live, in)
	}
	done, err := p.Store.CreateIntent(model.Intent{Title: "已结束"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Store.UpdateIntent(done.ID, func(i *model.Intent) { i.Status = model.StatusDone }); err != nil {
		t.Fatal(err)
	}
	parked, err := p.Store.CreateIntent(model.Intent{Title: "已停放"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Store.UpdateIntent(parked.ID, func(i *model.Intent) { i.Status = model.StatusParked }); err != nil {
		t.Fatal(err)
	}

	rec := call(t, s, http.MethodPost, "/api/directives", map[string]any{
		"target": "executors", "text": "就按这个口径走", "idempotency_key": "b1",
	})
	if rec.Code != http.StatusAccepted {
		t.Fatalf("broadcast = %d %s", rec.Code, rec.Body.String())
	}
	out := decodeBroadcast(t, rec.Body.Bytes())
	if out.Kind != "broadcast" || out.Target != "executors" || out.Total != 3 || out.Failed != 0 || !out.Created {
		t.Fatalf("broadcast response = %+v", out)
	}
	if out.Escalation == nil || out.Escalation.ID == "" {
		t.Fatalf("broadcast response carries no escalation: %+v", out)
	}

	directives, escalations := broadcastPosts(posts)
	if len(directives) != 3 {
		t.Fatalf("directive records = %d, want one per live direction: %+v", len(directives), directives)
	}
	seen := map[string]bool{}
	for _, post := range directives {
		seen[post.ToParticipantID] = true
		if post.From != collab.OperatorID || post.Text != "就按这个口径走" {
			t.Fatalf("directive record = %+v", post)
		}
	}
	for _, in := range live {
		if !seen[collab.ParticipantID(in.ID)] {
			t.Fatalf("live direction %s got no record", in.ID)
		}
	}
	if seen[collab.ParticipantID(done.ID)] || seen[collab.ParticipantID(parked.ID)] {
		t.Fatalf("an ended direction received the broadcast: %+v", seen)
	}

	if len(escalations) != 1 {
		t.Fatalf("escalation records = %d, want 1: %+v", len(escalations), escalations)
	}
	esc := escalations[0]
	if esc.ToParticipantID != collab.CommanderID || esc.From != collab.OperatorID {
		t.Fatalf("escalation address = %+v", esc)
	}
	if esc.InReplyTo != out.BatchID {
		t.Fatalf("escalation in_reply_to = %q, want the batch %q", esc.InReplyTo, out.BatchID)
	}
	for _, want := range []string{"就按这个口径走", "3 条意图已写入，0 条未写入"} {
		if !strings.Contains(esc.Text, want) {
			t.Fatalf("escalation text %q lacks %q", esc.Text, want)
		}
	}
	if esc.EventID != out.Escalation.ID {
		t.Fatalf("escalation id = %q, response says %q", esc.EventID, out.Escalation.ID)
	}
}

// The same key is the same batch: nothing new is written, for the executors or
// for the commander, and created tells the truth about it.
func TestBroadcastRetryWritesNothingAndReportsCreatedFalse(t *testing.T) {
	s, p := newBindingServer(t)
	posts := installPostRecorder(s)
	for i := 0; i < 2; i++ {
		if _, err := p.Store.CreateIntent(model.Intent{Title: "在办的方向"}); err != nil {
			t.Fatal(err)
		}
	}
	body := map[string]any{"target": "executors", "text": "同一个 key", "idempotency_key": "b2"}
	if rec := call(t, s, http.MethodPost, "/api/directives", body); rec.Code != http.StatusAccepted {
		t.Fatalf("first = %d %s", rec.Code, rec.Body.String())
	}
	before := len(posts.all())
	rec := call(t, s, http.MethodPost, "/api/directives", body)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("retry = %d %s", rec.Code, rec.Body.String())
	}
	if after := len(posts.all()); after != before {
		t.Fatalf("retry wrote %d IOA records, want none", after-before)
	}
	out := decodeBroadcast(t, rec.Body.Bytes())
	if out.Created {
		t.Fatal("replayed broadcast reported created=true")
	}
	for _, item := range out.Recipients {
		if item.Created {
			t.Fatalf("replayed recipient %s reported created=true", item.IntentID)
		}
	}
}

// A project with nothing to receive still tells the commander, and says zero.
func TestBroadcastWithNoLiveIntentStillReportsToTheCommander(t *testing.T) {
	s, p := newBindingServer(t)
	posts := installPostRecorder(s)
	done, err := p.Store.CreateIntent(model.Intent{Title: "已结束"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Store.UpdateIntent(done.ID, func(i *model.Intent) { i.Status = model.StatusDone }); err != nil {
		t.Fatal(err)
	}
	rec := call(t, s, http.MethodPost, "/api/directives", map[string]any{
		"target": "executors", "text": "没人可收", "idempotency_key": "b3",
	})
	if rec.Code != http.StatusAccepted {
		t.Fatalf("broadcast = %d %s", rec.Code, rec.Body.String())
	}
	out := decodeBroadcast(t, rec.Body.Bytes())
	if out.Total != 0 || out.Failed != 0 || out.Created {
		t.Fatalf("empty broadcast response = %+v", out)
	}
	if out.Escalation == nil {
		t.Fatalf("empty broadcast did not report to the commander: %+v", out)
	}
	_, escalations := broadcastPosts(posts)
	if len(escalations) != 1 || !strings.Contains(escalations[0].Text, "0 条意图已写入，0 条未写入") {
		t.Fatalf("empty broadcast escalation = %+v", escalations)
	}
}

// The commander's copy is a notice, not a condition of delivery: when it fails
// the recipients still get the record and the receipt says nothing was uploaded.
func TestBroadcastEscalationFailureKeepsTheRecipientHalf(t *testing.T) {
	s, p := newBindingServer(t)
	posts := installPostRecorder(s)
	if _, err := p.Store.CreateIntent(model.Intent{Title: "在办的方向"}); err != nil {
		t.Fatal(err)
	}
	posts.failTo(collab.CommanderID, errors.New("IOA 拒绝"))
	rec := call(t, s, http.MethodPost, "/api/directives", map[string]any{
		"target": "executors", "text": "照常下发", "idempotency_key": "b4",
	})
	if rec.Code != http.StatusAccepted {
		t.Fatalf("broadcast = %d %s", rec.Code, rec.Body.String())
	}
	out := decodeBroadcast(t, rec.Body.Bytes())
	if out.Total != 1 || out.Failed != 0 || !out.Created || len(out.Recipients) != 1 || !out.Recipients[0].Created {
		t.Fatalf("recipient half = %+v", out)
	}
	if out.Escalation != nil {
		t.Fatalf("a failed escalation was reported as written: %+v", out.Escalation)
	}
	directives, escalations := broadcastPosts(posts)
	if len(directives) != 1 || len(escalations) != 0 {
		t.Fatalf("records = %d directives / %d escalations", len(directives), len(escalations))
	}
}
