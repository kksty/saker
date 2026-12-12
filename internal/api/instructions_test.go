package api

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/executor"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

func TestPersistentInstructionAPIKeepsPausedGuidanceOutsideFacts(t *testing.T) {
	s, _ := newBindingServer(t)
	posts := installPostRecorder(s)
	s.paused.Store(true)
	rec := call(t, s, "POST", "/api/instructions", map[string]any{"text": "不访问内网", "idempotency_key": "scope"})
	if rec.Code != 201 {
		t.Fatalf("create=%d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Instruction model.Instruction `json:"instruction"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if len(s.Store.Snapshot().Facts) != 0 || len(s.Store.Snapshot().Messages) != 0 {
		t.Fatal("guidance lost or became fact/message")
	}
	if post := posts.last(); post.ToParticipantID != collab.CommanderID || post.Kind != "instruction" {
		t.Fatalf("instruction notice = %+v", post)
	}
	if rec := call(t, s, "PUT", "/api/instructions/"+out.Instruction.ID, map[string]any{"version": 1, "text": "新的边界", "state": "active"}); rec.Code != 200 {
		t.Fatal(rec.Body.String())
	}
	if rec := call(t, s, "PUT", "/api/instructions/"+out.Instruction.ID, map[string]any{"version": 1, "text": "stale", "state": "revoked"}); rec.Code != 409 {
		t.Fatal(rec.Code)
	}
	if rec := call(t, s, "GET", "/api/instructions/"+out.Instruction.ID+"/history", nil); rec.Code != 200 || !strings.Contains(rec.Body.String(), "新的边界") {
		t.Fatal(rec.Body.String())
	}
}

func TestCommanderEveryTurnReceivesCurrentInstructionsIncludingRevocation(t *testing.T) {
	s, ex, st := newCommanderServer(t)
	in, _, err := st.CreateInstruction(model.Instruction{CreatedBy: collab.OperatorID, Text: "persistent scope", IdempotencyKey: "g"})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.StartCommander(context.Background(), withBoardAnchor("round"), false); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(ex.req.Prompt, "persistent scope") || !strings.HasPrefix(ex.req.Prompt, "/skill:commander ") {
		t.Fatal(ex.req.Prompt)
	}
	_, _ = st.UpdateInstruction(in.ID, 1, in.Text, model.InstructionRevoked)
	if _, _, err := s.StartCommander(context.Background(), withBoardAnchor("round"), false); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(ex.req.Prompt, "persistent scope") {
		t.Fatal("revoked instruction still injected")
	}
}

// Durable instructions apply to every member: a participant reads the
// project-level rows and the ones bound to its own intent, never another
// direction's bound row. The commander inbox (operator requests) stays hidden.
func TestParticipantReadsProjectAndOwnInstructionsOnly(t *testing.T) {
	f := newAgentFixture(t)
	project, _, err := f.p.Store.CreateInstruction(model.Instruction{
		CreatedBy: collab.OperatorID, Text: "全项目只读", IdempotencyKey: "project",
	})
	if err != nil {
		t.Fatal(err)
	}
	own, _, err := f.p.Store.CreateInstruction(model.Instruction{
		CreatedBy: collab.OperatorID, IntentID: f.src.ID, Text: "只给来源意图", IdempotencyKey: "own",
	})
	if err != nil {
		t.Fatal(err)
	}
	foreign, _, err := f.p.Store.CreateInstruction(model.Instruction{
		CreatedBy: collab.OperatorID, IntentID: f.target.ID, Text: "只给目标意图", IdempotencyKey: "foreign",
	})
	if err != nil {
		t.Fatal(err)
	}

	rec := f.call(t, f.srcID, http.MethodGet, "/api/instructions", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), project.ID) || !strings.Contains(rec.Body.String(), own.ID) {
		t.Fatalf("participant list = %d %s, want the project and own rows", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), foreign.ID) {
		t.Fatalf("participant list leaked another direction's row: %s", rec.Body.String())
	}
	for _, path := range []string{"/api/instructions/" + project.ID, "/api/instructions/" + own.ID} {
		if rec := f.call(t, f.srcID, http.MethodGet, path, nil); rec.Code != http.StatusOK {
			t.Fatalf("participant read %s = %d", path, rec.Code)
		}
	}
	if rec := f.call(t, f.srcID, http.MethodGet, "/api/instructions/"+foreign.ID, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("another direction's bound instruction = %d, want 404", rec.Code)
	}
	if rec := f.call(t, f.srcID, http.MethodGet, "/api/operator-requests", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("operator inbox exposed to executor: %d", rec.Code)
	}
}

// A continuation re-sends the current brief, and durable instructions are part
// of it: the session's own history may predate the update. The run freezes the
// version it received, so an ack names what was read.
func TestSavedMessageRidesTheContinuedWorkerBrief(t *testing.T) {
	s, ex, task := newSteerServer(t)
	instr, _, err := s.Store.CreateInstruction(model.Instruction{CreatedBy: collab.OperatorID, IntentID: task.ID, Text: "只使用新增的只读约束", IdempotencyKey: "scope"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(s.CaseRoot, task.ID, ".saker"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.CaseRoot, task.ID, ".saker", "aop-session.json"), []byte(`{"url":"http://fixture","session":"session-fixture","agent":"local"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(executor.SessionPath(filepath.Join(s.CaseRoot, task.ID)), []byte("{\"seq\":1}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SteerIntent(task.ID, "继续当前意图", ""); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Second, func() bool { return len(ex.requests()) >= 2 })
	second := ex.requests()[1]
	if !second.Resume || !strings.Contains(second.Prompt, "只使用新增的只读约束") {
		t.Fatalf("continued brief lost the durable instruction: %s", second.Prompt)
	}
	cur, _ := s.Store.GetIntent(task.ID)
	run, _ := s.Store.GetRun(cur.RunID)
	if run.InstructionVersions[instr.ID] != 1 || len(run.InstructionAcks) != 0 {
		t.Fatalf("input versions = %+v acks = %+v, want v1 frozen and no ack", run.InstructionVersions, run.InstructionAcks)
	}
}

// A fresh executor task book carries the project-level rows and the rows bound
// to this intent, not a peer's bound row. The run freezes those versions, so the
// participant-face ack names a version it actually read.
func TestExecutorTaskBookCarriesProjectAndOwnInstructions(t *testing.T) {
	s, p := newBindingServer(t)
	ex := &blockingExec{}
	s.Exec = ex
	t.Cleanup(func() { s.CancelAll(); s.WaitIdle(3 * time.Second) })

	in, err := p.Store.CreateIntent(model.Intent{Title: "执行者的意图"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Store.SaveDocument(0, store.DocumentScope, "10.0.0.0/24 起点", collab.OperatorID); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Store.SaveDocument(0, store.DocumentGoal, "拿到管理员权限", collab.OperatorID); err != nil {
		t.Fatal(err)
	}
	other, err := p.Store.CreateIntent(model.Intent{Title: "同伴的意图"})
	if err != nil {
		t.Fatal(err)
	}
	global, _, err := p.Store.CreateInstruction(model.Instruction{
		CreatedBy: collab.OperatorID, Text: "项目级约束：只读", IdempotencyKey: "project",
	})
	if err != nil {
		t.Fatal(err)
	}
	own, _, err := p.Store.CreateInstruction(model.Instruction{
		CreatedBy: collab.OperatorID, IntentID: in.ID, Text: "本意图约束：先验证", IdempotencyKey: "own",
	})
	if err != nil {
		t.Fatal(err)
	}
	foreign, _, err := p.Store.CreateInstruction(model.Instruction{
		CreatedBy: collab.OperatorID, IntentID: other.ID, Text: "别人的约束：不要看到", IdempotencyKey: "foreign",
	})
	if err != nil {
		t.Fatal(err)
	}

	runID, err := s.StartRun(in.ID)
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Second, func() bool { return len(ex.requests()) > 0 })
	prompt := ex.requests()[0].Prompt
	for _, want := range []string{global.Text, own.Text, "## 当前持续指令", "POST /api/instructions/",
		"## 起点", "10.0.0.0/24 起点", "## 终点", "拿到管理员权限"} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("task book missing %q:\n%s", want, prompt)
		}
	}
	if strings.Contains(prompt, foreign.Text) {
		t.Fatalf("task book leaked another direction's instruction:\n%s", prompt)
	}
	run, _ := p.Store.GetRun(runID)
	if run.InstructionVersions[global.ID] != 1 || run.InstructionVersions[own.ID] != 1 {
		t.Fatalf("instruction versions = %+v, want the two applicable rows", run.InstructionVersions)
	}
	if _, ok := run.InstructionVersions[foreign.ID]; ok {
		t.Fatalf("foreign instruction frozen into the run: %+v", run.InstructionVersions)
	}

	id := collab.Identity{ProjectID: p.ID, ParticipantID: collab.ParticipantID(in.ID), IntentID: in.ID, RunID: runID}
	rec := participantCall(t, s, id, http.MethodPost, "/api/instructions/"+own.ID+"/ack",
		map[string]any{"version": 1})
	if rec.Code != http.StatusOK {
		t.Fatalf("participant ack = %d %s", rec.Code, rec.Body.String())
	}
}

// The ack route exists on the participant face now, so naming another
// participant's run is an explicit refusal instead of an absent route.
func TestInstructionAckCannotNameAnotherParticipantsRun(t *testing.T) {
	f := newAgentFixture(t)
	other := f.makeLive(t)
	rec := f.call(t, f.srcID, http.MethodPost, "/api/instructions/instruction_fixture/ack", map[string]any{"version": 1, "run_id": other.ID})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("foreign acknowledgement=%d %s, want 403", rec.Code, rec.Body.String())
	}
}
