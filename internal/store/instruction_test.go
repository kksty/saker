package store

import (
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/model"
)

func instructionFixture(t *testing.T, s *Store, target, key string) model.Instruction {
	t.Helper()
	in, _, err := s.CreateInstruction(model.Instruction{CreatedBy: collab.OperatorID, IntentID: target, Text: "只在授权范围内推进", IdempotencyKey: key})
	if err != nil {
		t.Fatal(err)
	}
	return in
}

func TestInstructionsSurviveRestartAndRespectScope(t *testing.T) {
	s := open(t)
	parent, _ := s.CreateIntent(model.Intent{Title: "parent"})
	global := instructionFixture(t, s, "", "global")
	local := instructionFixture(t, s, parent.ID, "local")
	child, err := s.CreateIntent(model.Intent{Title: "child", CreatedBy: "commander"})
	if err != nil {
		t.Fatal(err)
	}
	other, _ := s.CreateIntent(model.Intent{Title: "other"})
	if got := ApplicableInstructions(s.Snapshot(), parent.ID); len(got) != 2 {
		t.Fatalf("parent=%+v, want the project row and the parent-bound row", got)
	}
	// A project-level row applies to every member; another direction's bound row
	// does not.
	if got := ApplicableInstructions(s.Snapshot(), other.ID); len(got) != 1 || got[0].ID != global.ID {
		t.Fatalf("other=%+v, want only the project row", got)
	}
	if _, err := s.UpdateInstruction(local.ID, 1, "更新的约束", model.InstructionActive); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateInstruction(local.ID, 1, "过时写入", model.InstructionRevoked); !errors.Is(err, ErrInstructionConflict) {
		t.Fatal(err)
	}
	if _, err := s.UpdateInstruction(local.ID, 2, "更新的约束", model.InstructionRevoked); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(s.Path())
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if len(reopened.Instructions()) != 2 || len(reopened.History("instruction", local.ID)) != 3 {
		t.Fatal("instruction revisions lost")
	}
	if got := ApplicableInstructions(reopened.Snapshot(), child.ID); len(got) != 1 || got[0].ID != global.ID {
		t.Fatalf("revoked inherited: %+v", got)
	}
	if len(reopened.Snapshot().Facts) != 0 {
		t.Fatal("guidance became a fact")
	}
}

func TestInstructionAndNoticeMarkerCommitOrRollbackTogether(t *testing.T) {
	s := open(t)
	parent, _ := s.CreateIntent(model.Intent{Title: "parent"})
	_, _, err := s.StartIntentRun(parent.ID, "local", "", model.Run{})
	if err != nil {
		t.Fatal(err)
	}
	commander, _ := s.AddRun(model.Run{Purpose: "commander", Status: model.RunRunning})
	local := instructionFixture(t, s, parent.ID, "local")
	r, _ := s.GetRun(commander.ID)
	if r.InstructionNotices[local.ID] != 1 {
		t.Fatalf("notice marker not committed: %+v", r.InstructionNotices)
	}
	if len(s.Messages(0)) != 0 {
		t.Fatal("instruction notice wrote a ledger message row")
	}
	before, _ := json.Marshal(s.Snapshot())
	if _, err := s.sqlite.db.Exec("CREATE TRIGGER fail_instruction BEFORE UPDATE ON meta BEGIN SELECT RAISE(ABORT,'fixture'); END"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateInstruction(local.ID, 1, "should roll back", model.InstructionActive); err == nil {
		t.Fatal("expected failed transaction")
	}
	after, _ := json.Marshal(s.Snapshot())
	if string(before) != string(after) {
		t.Fatal("failed instruction leaked notification or version")
	}
}

func TestInstructionInputAndAcknowledgementUseSpecificRunAndVersion(t *testing.T) {
	s := open(t)
	in := instructionFixture(t, s, "", "g")
	run, err := s.AddRun(model.Run{Purpose: "commander", Status: model.RunRunning})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.PrepareCommanderInstructions(run.ID); err != nil {
		t.Fatal(err)
	}
	r, _ := s.GetRun(run.ID)
	if r.InstructionVersions[in.ID] != 1 || len(r.InstructionAcks) != 0 {
		t.Fatal("preparation is not acknowledgement")
	}
	r.InstructionVersions[in.ID] = 999
	if err := s.AcknowledgeInstruction(run.ID, in.ID, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateInstruction(in.ID, 1, "new text", model.InstructionActive); err != nil {
		t.Fatal(err)
	}
	if err := s.AcknowledgeInstruction(run.ID, in.ID, 1); !errors.Is(err, ErrInstructionConflict) {
		t.Fatal("stale acknowledgement accepted")
	}
	if err := s.AcknowledgeInstruction(run.ID, in.ID, 2); err != nil {
		t.Fatal(err)
	}
	_, _ = s.UpdateRun(run.ID, func(r *model.Run) { r.Status = model.RunDone })
	if err := s.AcknowledgeInstruction(run.ID, in.ID, 2); err == nil {
		t.Fatal("finished holder acknowledged")
	}
}

func TestInstructionCreateRetryKeepsOriginalIdentityAfterRevision(t *testing.T) {
	s := open(t)
	in := instructionFixture(t, s, "", "key")
	_, _ = s.UpdateInstruction(in.ID, 1, "revised", model.InstructionActive)
	again, created, err := s.CreateInstruction(model.Instruction{CreatedBy: collab.OperatorID, Text: in.Text, IdempotencyKey: "key"})
	if err != nil || created || again.ID != in.ID || again.Version != 2 {
		t.Fatalf("retry=%+v new=%v err=%v", again, created, err)
	}
	_, _, err = s.CreateInstruction(model.Instruction{CreatedBy: collab.OperatorID, Text: "different", IdempotencyKey: "key"})
	if !errors.Is(err, ErrInstructionConflict) {
		t.Fatal(err)
	}
	for i := 0; i < 7; i++ {
		_, _, err = s.CreateInstruction(model.Instruction{CreatedBy: collab.OperatorID, Text: strings.Repeat("界", 4000), IdempotencyKey: NewID("large")})
		if i < 5 && err != nil {
			t.Fatal(err)
		}
	}
	if err == nil {
		t.Fatal("active instruction capacity must reject explicitly")
	}
}

// A notice goes to the commander and to every live executor whose intent the
// row applies to. A finished participant is not a recipient (it reads the row in
// its next task book), and a peer is never told about another direction's bound
// instruction.
func TestInstructionNoticeTargetsFollowLiveRunsAndScope(t *testing.T) {
	s := open(t)
	running, _ := s.CreateIntent(model.Intent{Title: "running"})
	if _, _, err := s.StartIntentRun(running.ID, "local", "", model.Run{}); err != nil {
		t.Fatal(err)
	}
	parked, _ := s.CreateIntent(model.Intent{Title: "parked"})
	if _, err := s.UpdateIntent(parked.ID, func(i *model.Intent) { i.Status = model.StatusParked }); err != nil {
		t.Fatal(err)
	}
	project := instructionFixture(t, s, "", "project")
	if got := s.InstructionNoticeTargets(project); len(got) != 2 ||
		got[0] != collab.CommanderID || got[1] != collab.ParticipantID(running.ID) {
		t.Fatalf("project targets = %+v, want commander + the live executor", got)
	}
	bound := instructionFixture(t, s, parked.ID, "bound-parked")
	if got := s.InstructionNoticeTargets(bound); len(got) != 1 || got[0] != collab.CommanderID {
		t.Fatalf("parked-bound targets = %+v, want the commander only", got)
	}
	current, _ := s.GetIntent(running.ID)
	live, _ := s.GetRun(current.RunID)
	if _, err := s.UpdateRun(live.ID, func(r *model.Run) {
		r.Status = model.RunDone
		ended := time.Now()
		r.EndedAt = &ended
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SettleIntentForRun(running.ID, live.ID, model.RunDone); err != nil {
		t.Fatal(err)
	}
	if got := s.InstructionNoticeTargets(project); len(got) != 1 || got[0] != collab.CommanderID {
		t.Fatalf("finished-run targets = %+v, want the commander only", got)
	}
}

// The task book reads the frozen instruction set, so an executor can ack the
// version it actually saw; a version it never received is refused.
func TestExecutorRunFreezesInstructionsForAcknowledgement(t *testing.T) {
	s := open(t)
	in, _ := s.CreateIntent(model.Intent{Title: "executor"})
	global := instructionFixture(t, s, "", "g")
	other, _ := s.CreateIntent(model.Intent{Title: "other"})
	foreign := instructionFixture(t, s, other.ID, "foreign")
	_, run, err := s.StartIntentRun(in.ID, "local", "", model.Run{})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.PrepareRunInput(run.ID, in); err != nil {
		t.Fatal(err)
	}
	frozen, _ := s.GetRun(run.ID)
	if frozen.InstructionVersions[global.ID] != 1 {
		t.Fatalf("applicable instruction not frozen: %+v", frozen.InstructionVersions)
	}
	if _, ok := frozen.InstructionVersions[foreign.ID]; ok {
		t.Fatalf("another direction's instruction was frozen into this run: %+v", frozen.InstructionVersions)
	}
	if err := s.AcknowledgeInstruction(run.ID, global.ID, 1); err != nil {
		t.Fatalf("applicable ack refused: %v", err)
	}
	if err := s.AcknowledgeInstruction(run.ID, foreign.ID, 1); !errors.Is(err, ErrInstructionConflict) {
		t.Fatalf("foreign ack = %v, want a version conflict", err)
	}
}
func TestRefusedEarlierSchemaDoesNotRewriteMetadata(t *testing.T) {
	s := open(t)
	var raw []byte
	if err := s.sqlite.db.QueryRow("SELECT payload FROM meta WHERE id=1").Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var meta sqliteMeta
	if err := json.Unmarshal(raw, &meta); err != nil {
		t.Fatal(err)
	}
	// T7: A schema 16 ledger is refused by schema 17 without rewriting metadata.
	meta.Version = schemaVersion - 1
	raw, _ = json.Marshal(meta)
	if _, err := s.sqlite.db.Exec("UPDATE meta SET payload=? WHERE id=1", raw); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(s.Path()); err == nil || !strings.Contains(err.Error(), "unsupported ledger schema "+strconv.Itoa(schemaVersion-1)) {
		t.Fatalf("expected unsupported ledger schema %d, got: %v", schemaVersion-1, err)
	}
	var after []byte
	if err := s.sqlite.db.QueryRow("SELECT payload FROM meta WHERE id=1").Scan(&after); err != nil {
		t.Fatal(err)
	}
	if string(after) != string(raw) {
		t.Fatal("refusing an earlier project rewrote its metadata")
	}
}
