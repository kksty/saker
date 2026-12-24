package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/model"
)

func TestIntentParentAPICreateChangeAndClear(t *testing.T) {
	s, p := newBindingServer(t)
	parentRec := call(t, s, http.MethodPost, "/api/intents", map[string]any{
		"title": "阶段性目标", "eval": "父意图独立验收",
	})
	if parentRec.Code != http.StatusCreated {
		t.Fatalf("create parent = %d %s", parentRec.Code, parentRec.Body.String())
	}
	var parent model.Intent
	if err := json.Unmarshal(parentRec.Body.Bytes(), &parent); err != nil {
		t.Fatal(err)
	}
	childRec := call(t, s, http.MethodPost, "/api/intents", map[string]any{
		"title": "下级意图", "parent_intent_id": parent.ID,
	})
	if childRec.Code != http.StatusCreated {
		t.Fatalf("create child = %d %s", childRec.Code, childRec.Body.String())
	}
	var child model.Intent
	if err := json.Unmarshal(childRec.Body.Bytes(), &child); err != nil {
		t.Fatal(err)
	}
	if child.ParentIntentID != parent.ID {
		t.Fatalf("child parent = %q", child.ParentIntentID)
	}
	prompt := BuildPrompt(p.Store.Snapshot(), child, "", "", "", 0, false)
	if !strings.Contains(prompt, "所属阶段性目标") || !strings.Contains(prompt, parent.Title) {
		t.Fatalf("brief lost parent relation:\n%s", prompt)
	}
	if strings.Contains(prompt, "父意图独立验收") {
		t.Fatalf("parent acceptance leaked into child brief:\n%s", prompt)
	}
	cycleRec := call(t, s, http.MethodPut, "/api/intents/"+parent.ID+"/parent", map[string]any{
		"parent_intent_id": child.ID,
	})
	if cycleRec.Code != http.StatusConflict || !strings.Contains(cycleRec.Body.String(), "intent_parent_cycle") {
		t.Fatalf("cycle = %d %s", cycleRec.Code, cycleRec.Body.String())
	}
	missingRec := call(t, s, http.MethodPut, "/api/intents/"+child.ID+"/parent", map[string]any{})
	if missingRec.Code != http.StatusBadRequest {
		t.Fatalf("missing parent field = %d %s", missingRec.Code, missingRec.Body.String())
	}
	still, _ := p.Store.GetIntent(child.ID)
	if still.ParentIntentID != parent.ID {
		t.Fatalf("missing field cleared parent: %q", still.ParentIntentID)
	}
	clearRec := call(t, s, http.MethodPut, "/api/intents/"+child.ID+"/parent", map[string]any{
		"parent_intent_id": "",
	})
	if clearRec.Code != http.StatusOK {
		t.Fatalf("clear parent = %d %s", clearRec.Code, clearRec.Body.String())
	}
	var cleared model.Intent
	if err := json.Unmarshal(clearRec.Body.Bytes(), &cleared); err != nil {
		t.Fatal(err)
	}
	if cleared.ParentIntentID != "" {
		t.Fatalf("parent after clear = %q", cleared.ParentIntentID)
	}
	after := BuildPrompt(p.Store.Snapshot(), cleared, "", "", "", 0, false)
	if strings.Contains(after, "所属阶段性目标") {
		t.Fatalf("brief kept cleared parent:\n%s", after)
	}
}

func TestIntentParentAPIMissingParentIsRejected(t *testing.T) {
	s, p := newBindingServer(t)
	rec := call(t, s, http.MethodPost, "/api/intents", map[string]any{
		"title": "缺上级", "parent_intent_id": "in_missing",
	})
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "intent_parent_invalid") {
		t.Fatalf("missing parent = %d %s", rec.Code, rec.Body.String())
	}
	if n := len(p.Store.ListIntents()); n != 0 {
		t.Fatalf("rejected create wrote %d intents", n)
	}
}

func TestIntentParentAPIExecutorCannotReorganizeAnotherIntent(t *testing.T) {
	s, p := newBindingServer(t)
	stage, err := p.Store.CreateIntent(model.Intent{Title: "阶段性目标"})
	if err != nil {
		t.Fatal(err)
	}
	own, err := p.Store.CreateIntent(model.Intent{Title: "自己的意图", CreatedBy: collab.ParticipantID("in_own")})
	if err != nil {
		t.Fatal(err)
	}
	other, err := p.Store.CreateIntent(model.Intent{Title: "别人的意图", CreatedBy: collab.CommanderID})
	if err != nil {
		t.Fatal(err)
	}
	ident := collab.Identity{
		ProjectID: p.ID, ParticipantID: collab.ParticipantID(own.ID),
		IntentID: own.ID, RunID: "r_executor",
	}
	denied := participantCall(t, s, ident, http.MethodPut, "/api/intents/"+other.ID+"/parent", map[string]any{"parent_intent_id": stage.ID})
	if denied.Code != http.StatusForbidden || !strings.Contains(denied.Body.String(), "intent_parent_denied") {
		t.Fatalf("foreign intent = %d %s", denied.Code, denied.Body.String())
	}
	kept, _ := p.Store.GetIntent(other.ID)
	if kept.ParentIntentID != "" {
		t.Fatalf("denied request changed parent: %q", kept.ParentIntentID)
	}
	allowed := participantCall(t, s, ident, http.MethodPut, "/api/intents/"+own.ID+"/parent", map[string]any{"parent_intent_id": stage.ID})
	if allowed.Code != http.StatusOK {
		t.Fatalf("own intent = %d %s", allowed.Code, allowed.Body.String())
	}
}
