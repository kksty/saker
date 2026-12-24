package api

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/model"
)

func TestEvalRoundsCreateEditDispatch(t *testing.T) {
	s, p := newBindingServer(t)
	if err := p.SetNodeBinding([]string{"local"}, "local"); err != nil {
		t.Fatal(err)
	}
	s.LocalNode = "local"

	rec := call(t, s, "POST", "/api/intents", map[string]any{
		"title": "带节奏的意图", "eval": "拿到 200 响应原文", "eval_rounds": "  最多 3 轮  ",
	})
	if rec.Code != 201 {
		t.Fatalf("create with eval_rounds = %d %s, want 201", rec.Code, rec.Body.String())
	}
	var created model.Intent
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if created.EvalRounds != "最多 3 轮" {
		t.Fatalf("created eval_rounds = %q, want the trimmed value", created.EvalRounds)
	}

	long := strings.Repeat("节", maxEvalRoundsRunes+1)
	rec = call(t, s, "POST", "/api/intents", map[string]any{"title": "x", "eval_rounds": long})
	if rec.Code != 400 {
		t.Fatalf("over-length eval_rounds create = %d, want 400", rec.Code)
	}

	rec = call(t, s, "PATCH", "/api/intents/"+created.ID, map[string]any{
		"version": created.EditVersion, "eval_rounds": "还有明确没试的路才继续；最多 3 轮",
	})
	if rec.Code != 200 {
		t.Fatalf("edit eval_rounds = %d %s, want 200", rec.Code, rec.Body.String())
	}
	var edited model.Intent
	if err := json.Unmarshal(rec.Body.Bytes(), &edited); err != nil {
		t.Fatal(err)
	}
	if edited.EvalRounds != "还有明确没试的路才继续；最多 3 轮" || edited.EditVersion != created.EditVersion+1 {
		t.Fatalf("edited eval_rounds = %q v%d, want the new spec at v%d", edited.EvalRounds, edited.EditVersion, created.EditVersion+1)
	}
	rec = call(t, s, "PATCH", "/api/intents/"+created.ID, map[string]any{
		"version": edited.EditVersion, "eval_rounds": long,
	})
	if rec.Code != 400 {
		t.Fatalf("over-length eval_rounds edit = %d, want 400", rec.Code)
	}

	ex := &capturedExec{}
	s.Exec = ex
	runID, err := s.StartRun(created.ID)
	if err != nil {
		t.Fatal(err)
	}
	waitRun(t, p, runID)
	ex.mu.Lock()
	req := ex.req
	ex.mu.Unlock()
	if req.EvalRounds != edited.EvalRounds {
		t.Fatalf("dispatch eval_rounds = %q, want %q", req.EvalRounds, edited.EvalRounds)
	}
	if !strings.Contains(req.Eval, edited.Eval) {
		t.Fatalf("dispatch evaluator criteria = %q, want it to carry the edited eval %q", req.Eval, edited.Eval)
	}
}
