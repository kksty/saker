package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/model"
)

func TestOneShotCommanderDirectiveIsAMessageNotAnInstruction(t *testing.T) {
	s, p := newBindingServer(t)
	posts := installPostRecorder(s)
	rec := call(t, s, http.MethodPost, "/api/directives", map[string]any{
		"text": "顺手测一下这个弱口令", "target": "commander", "idempotency_key": "hint-1",
	})
	if rec.Code != http.StatusAccepted {
		t.Fatalf("directive = %d %s", rec.Code, rec.Body.String())
	}
	var out directiveResult
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Kind != "message" || out.Target != "commander" || out.Instruction != nil {
		t.Fatalf("one-shot commander result = %+v", out)
	}
	db := p.Store.Snapshot()
	if len(db.Instructions) != 0 || len(db.Messages) != 0 {
		t.Fatalf("one-shot wrote a ledger row: instructions=%+v messages=%+v", db.Instructions, db.Messages)
	}
	first := posts.last()
	if first.ToParticipantID != collab.CommanderID || first.From != collab.OperatorID || first.Text != "顺手测一下这个弱口令" {
		t.Fatalf("IOA directive = %+v", first)
	}
	s.NativeMessageLookup = func(id string) (NativeMessage, bool) {
		if id != first.EventID {
			return NativeMessage{}, false
		}
		return NativeMessage{IOAMessageID: "ioa-" + id, EventID: id, From: first.From,
			To: first.ToParticipantID, Kind: first.Kind, Text: first.Text}, true
	}
	again := call(t, s, http.MethodPost, "/api/directives", map[string]any{
		"text": "顺手测一下这个弱口令", "target": "commander", "idempotency_key": "hint-1",
	})
	if again.Code != http.StatusAccepted {
		t.Fatalf("idempotent retry = %d %s", again.Code, again.Body.String())
	}
	if got := len(posts.all()); got != 1 {
		t.Fatalf("retry wrote IOA again: %d writes", got)
	}
	diff := call(t, s, http.MethodPost, "/api/directives", map[string]any{
		"text": "换一句话", "target": "commander", "idempotency_key": "hint-1",
	})
	if diff.Code != http.StatusConflict {
		t.Fatalf("key reuse = %d %s", diff.Code, diff.Body.String())
	}
}

func TestOneShotIntentDirectiveTargetsOnlyThatDirection(t *testing.T) {
	s, p := newBindingServer(t)
	posts := installPostRecorder(s)
	a, _ := p.Store.CreateIntent(model.Intent{Title: "A"})
	b, _ := p.Store.CreateIntent(model.Intent{Title: "B"})
	rec := call(t, s, http.MethodPost, "/api/directives", map[string]any{
		"text": "只在这一条上试弱口令", "target": "intent", "intent_id": a.ID, "idempotency_key": "hint-a",
	})
	if rec.Code != http.StatusAccepted || !strings.Contains(rec.Body.String(), `"delivery":"accepted"`) {
		t.Fatalf("intent directive = %d %s", rec.Code, rec.Body.String())
	}
	all := posts.all()
	if len(all) != 2 {
		t.Fatalf("IOA writes = %d, want direction + escalation: %+v", len(all), all)
	}
	if all[0].ToParticipantID != collab.ParticipantID(a.ID) || all[0].Kind != "directive" {
		t.Fatalf("direction write = %+v", all[0])
	}
	if all[1].ToParticipantID != collab.CommanderID || all[1].Kind != "escalation" {
		t.Fatalf("escalation write = %+v", all[1])
	}
	for _, post := range all {
		if post.ToParticipantID == collab.ParticipantID(b.ID) {
			t.Fatalf("unrelated direction received the hint: %+v", post)
		}
	}
	if len(p.Store.Snapshot().Instructions) != 0 || len(p.Store.Runs()) != 0 || len(p.Store.Snapshot().Facts) != 0 {
		t.Fatal("one-shot hint created an instruction/run/fact")
	}
	if _, err := p.Store.UpdateIntent(b.ID, func(i *model.Intent) { i.Status = model.StatusDone }); err != nil {
		t.Fatal(err)
	}
	settled := call(t, s, http.MethodPost, "/api/directives", map[string]any{
		"text": "别复活", "target": "intent", "intent_id": b.ID, "idempotency_key": "hint-b",
	})
	if settled.Code != http.StatusConflict || !strings.Contains(settled.Body.String(), "directive_target_finished") {
		t.Fatalf("settled direction = %d %s", settled.Code, settled.Body.String())
	}
}

func TestPersistentDirectiveCreatesScopedInstruction(t *testing.T) {
	s, p := newBindingServer(t)
	in, _ := p.Store.CreateIntent(model.Intent{Title: "target"})

	rec := call(t, s, http.MethodPost, "/api/directives", map[string]any{
		"text": "整个项目从现在起只读优先", "target": "project", "persistent": true, "idempotency_key": "constraint-project",
	})
	if rec.Code != http.StatusCreated || !strings.Contains(rec.Body.String(), `"kind":"instruction"`) {
		t.Fatalf("project constraint = %d %s", rec.Code, rec.Body.String())
	}
	var project directiveResult
	_ = json.Unmarshal(rec.Body.Bytes(), &project)
	if project.Instruction == nil || project.Instruction.IntentID != "" {
		t.Fatalf("project instruction = %+v", project.Instruction)
	}

	scoped := call(t, s, http.MethodPost, "/api/directives", map[string]any{
		"text": "这条意图注意弱口令", "target": "intent", "intent_id": in.ID, "persistent": true, "idempotency_key": "constraint-intent",
	})
	if scoped.Code != http.StatusCreated {
		t.Fatalf("intent constraint = %d %s", scoped.Code, scoped.Body.String())
	}
	var intentResult directiveResult
	_ = json.Unmarshal(scoped.Body.Bytes(), &intentResult)
	if intentResult.Instruction == nil || intentResult.Instruction.IntentID != in.ID {
		t.Fatalf("intent instruction = %+v", intentResult.Instruction)
	}
	again := call(t, s, http.MethodPost, "/api/directives", map[string]any{
		"text": "这条意图注意弱口令", "target": "intent", "intent_id": in.ID, "persistent": true, "idempotency_key": "constraint-intent",
	})
	if again.Code != http.StatusOK || !strings.Contains(again.Body.String(), `"created":false`) {
		t.Fatalf("instruction retry = %d %s", again.Code, again.Body.String())
	}
	if got := len(p.Store.Snapshot().Instructions); got != 2 {
		t.Fatalf("instructions = %d, want 2", got)
	}
}

func TestDirectiveRejectsInvalidCombinations(t *testing.T) {
	s, p := newBindingServer(t)
	in, _ := p.Store.CreateIntent(model.Intent{Title: "idle"})
	cases := []struct {
		name string
		body map[string]any
		code int
		want string
	}{
		{"empty text", map[string]any{"text": " ", "target": "commander"}, 400, "directive_invalid"},
		{"bad target", map[string]any{"text": "x", "target": "everyone"}, 400, "directive_invalid"},
		{"persistent commander", map[string]any{"text": "x", "target": "commander", "persistent": true}, 400, "directive_invalid"},
		{"one-shot project", map[string]any{"text": "x", "target": "project"}, 400, "directive_invalid"},
		{"persistent steer", map[string]any{"text": "x", "target": "intent", "intent_id": in.ID, "persistent": true, "steer": true}, 400, "directive_invalid"},
		{"missing intent id", map[string]any{"text": "x", "target": "intent"}, 400, "directive_invalid"},
		{"unknown intent", map[string]any{"text": "x", "target": "intent", "intent_id": "in_missing"}, 404, "directive_target_missing"},
		{"steer idle", map[string]any{"text": "x", "target": "intent", "intent_id": in.ID, "steer": true}, 409, "directive_steer_unavailable"},
	}
	for _, tc := range cases {
		rec := call(t, s, http.MethodPost, "/api/directives", tc.body)
		if rec.Code != tc.code || !strings.Contains(rec.Body.String(), tc.want) {
			t.Fatalf("%s = %d %s, want %d %s", tc.name, rec.Code, rec.Body.String(), tc.code, tc.want)
		}
	}
	if len(p.Store.Snapshot().Messages) != 0 || len(p.Store.Snapshot().Instructions) != 0 {
		t.Fatal("a rejected directive wrote a row")
	}
}
