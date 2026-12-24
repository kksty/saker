package api

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/model"
)

func TestDirectionDirectiveEscalatesToCommanderInIOA(t *testing.T) {
	s, p := newBindingServer(t)
	posts := installPostRecorder(s)
	in, err := p.Store.CreateIntent(model.Intent{Title: "订阅判定", CreatedBy: collab.OperatorID})
	if err != nil {
		t.Fatal(err)
	}

	rec := call(t, s, http.MethodPost, "/api/directives", map[string]any{
		"text": "可以测真实 topic，不删改数据", "target": "intent", "intent_id": in.ID, "idempotency_key": "esc-1",
	})
	if rec.Code != http.StatusAccepted {
		t.Fatalf("directive = %d %s", rec.Code, rec.Body.String())
	}
	var out directiveResult
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Message == nil || out.Escalation == nil || out.Escalation.IntentID != in.ID {
		t.Fatalf("receipt lacks the message/escalation: %+v", out)
	}

	all := posts.all()
	if len(all) != 2 {
		t.Fatalf("IOA writes = %d, want direction + escalation: %+v", len(all), all)
	}
	write, esc := all[0], all[1]
	if write.ToParticipantID != collab.ParticipantID(in.ID) || write.Kind != "directive" {
		t.Fatalf("direction write = %+v", write)
	}
	if esc.ToParticipantID != collab.CommanderID || esc.Kind != "escalation" || esc.InReplyTo != write.EventID {
		t.Fatalf("escalation write = %+v", esc)
	}
	if out.Escalation.ID != esc.EventID {
		t.Fatalf("receipt escalation %s does not match the IOA write %s", out.Escalation.ID, esc.EventID)
	}
	if len(p.Store.Snapshot().Messages) != 0 {
		t.Fatal("escalation wrote a ledger message row")
	}

	s.NativeMessageLookup = func(id string) (NativeMessage, bool) {
		switch id {
		case write.EventID:
			return NativeMessage{IOAMessageID: "ioa-write", EventID: id, From: write.From,
				To: write.ToParticipantID, Kind: write.Kind, Text: write.Text}, true
		case esc.EventID:
			return NativeMessage{IOAMessageID: "ioa-esc", EventID: id, From: esc.From,
				To: esc.ToParticipantID, Kind: esc.Kind, Text: esc.Text}, true
		}
		return NativeMessage{}, false
	}
	again := call(t, s, http.MethodPost, "/api/directives", map[string]any{
		"text": "可以测真实 topic，不删改数据", "target": "intent", "intent_id": in.ID, "idempotency_key": "esc-1",
	})
	if again.Code != http.StatusAccepted {
		t.Fatalf("idempotent retry = %d %s", again.Code, again.Body.String())
	}
	if got := len(posts.all()); got != 2 {
		t.Fatalf("retry wrote IOA again: %d writes", got)
	}
}
