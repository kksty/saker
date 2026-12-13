package store

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/model"
)

func TestSaveHandoffVersionCASAndProfile(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "ledger.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	in, err := s.CreateIntent(model.Intent{Title: "父", Profile: "old"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateIntent(in.ID, func(i *model.Intent) { i.Status = model.StatusPending }); err != nil {
		t.Fatal(err)
	}
	held, err := s.BeginHandoff(in.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	h, err := s.SaveHandoff(in.ID, 0, model.Handoff{ToProfile: "new", Note: "交接"}, held.HandoffOperation)
	if err != nil {
		t.Fatal(err)
	}
	if h.HandoffVersion != 1 || h.Handoff == nil || h.Handoff.Version != 1 || h.Handoff.ID == "" {
		t.Fatalf("saved = %+v", h)
	}
	if h.Profile != "new" || h.Status != model.StatusPending {
		t.Fatalf("intent after handoff = %+v", h)
	}
	// An old turn cannot overwrite the new handoff.
	if _, err := s.SaveHandoff(in.ID, 0, model.Handoff{ToProfile: "third"}); !errors.Is(err, ErrHandoffConflict) {
		t.Fatalf("stale handoff err = %v", err)
	}
	if err := s.ReleaseHandoff(in.ID, "下一次交接", held.HandoffOperation); err != nil {
		t.Fatal(err)
	}
	held, err = s.BeginHandoff(in.ID, 1)
	if err != nil {
		t.Fatal(err)
	}
	next, err := s.SaveHandoff(in.ID, 1, model.Handoff{ToProfile: "third"}, held.HandoffOperation)
	if err != nil || next.HandoffVersion != 2 {
		t.Fatalf("second handoff = %+v %v", next, err)
	}
}

func TestHandoffFreezesFactReferences(t *testing.T) {
	s := noteStore(t)
	in, err := s.CreateIntent(model.Intent{Title: "fixture"})
	if err != nil {
		t.Fatal(err)
	}
	f, err := s.AddFact(model.Fact{Kind: "note", Title: "first claim", IntentID: in.ID})
	if err != nil {
		t.Fatal(err)
	}
	held, err := s.BeginHandoff(in.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := s.SaveHandoff(in.ID, 0, model.Handoff{Facts: []string{f.ID}}, held.HandoffOperation)
	if err != nil {
		t.Fatal(err)
	}
	if saved.Handoff.FactVersions[f.ID] != 1 || saved.Handoff.FactClaimVersions[f.ID] != f.ClaimVersion {
		t.Fatalf("no frozen versions: %+v", saved.Handoff)
	}
	saved.Handoff.FactVersions[f.ID] = 99
	if _, err := s.UpdateFact(f.ID, func(f *model.Fact) { f.Doc = "changed claim" }); err != nil {
		t.Fatal(err)
	}
	stored, _ := s.GetIntent(in.ID)
	if stored.Handoff.FactVersions[f.ID] != 1 || stored.Handoff.FactClaimVersions[f.ID] != f.ClaimVersion {
		t.Fatal("historical handoff reference changed with current claim or caller mutation")
	}
}

// BeginHandoff is the abort point for a stale/duplicate request: it must fail
// without changing a single field, because the caller cancels the live run only
// after this succeeds.
func TestBeginHandoffCASLeavesStateUntouchedOnConflict(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "ledger.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	in, err := s.CreateIntent(model.Intent{Title: "父"})
	if err != nil {
		t.Fatal(err)
	}
	// A real dispatch archives the prompt it sent; the gate reads that archive.
	live, err := s.AddRun(model.Run{IntentID: in.ID, Node: "local"})
	if err != nil {
		t.Fatal(err)
	}
	archiveRun(t, s, live.ID)
	if _, err := s.UpdateIntent(in.ID, func(i *model.Intent) {
		i.Status = model.StatusRunning
		i.RunID = live.ID
		i.HandoffVersion = 1
	}); err != nil {
		t.Fatal(err)
	}
	before, _ := s.GetIntent(in.ID)

	if _, err := s.BeginHandoff(in.ID, 0); !errors.Is(err, ErrHandoffConflict) {
		t.Fatalf("stale begin = %v, want ErrHandoffConflict", err)
	}
	after, _ := s.GetIntent(in.ID)
	if after.HandoffVersion != before.HandoffVersion || after.HandoffOperation != "" || after.Status != model.StatusRunning ||
		after.RunID != before.RunID {
		t.Fatalf("stale begin changed the intent: before=%+v after=%+v", before, after)
	}

	// The matching version wins and takes the handoff operation without
	// touching the run.
	cur, err := s.BeginHandoff(in.ID, 1)
	if err != nil || cur.HandoffOperation == "" || cur.RunID != live.ID {
		t.Fatalf("begin = %+v %v", cur, err)
	}
}

// archiveRun records what a real dispatch leaves behind. Handoff fixtures need
// it because the gate refuses to replace a run that never archived its prompt.
func archiveRun(t *testing.T, s *Store, runID string) {
	t.Helper()
	if _, err := s.UpdateRun(runID, func(r *model.Run) { r.BriefPath = ".saker/briefs/" + r.ID + ".md" }); err != nil {
		t.Fatal(err)
	}
}

// HandoffOperation survives SaveHandoff and is cleared by the successful claim
// of the replacement run (or explicitly when the handoff aborts).
func TestHandoffOperationSpansSnapshotUntilClaim(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "ledger.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	in, _ := s.CreateIntent(model.Intent{Title: "父"})
	if _, err := s.UpdateIntent(in.ID, func(i *model.Intent) { i.Status = model.StatusPending }); err != nil {
		t.Fatal(err)
	}
	held, err := s.BeginHandoff(in.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := s.SaveHandoff(in.ID, 0, model.Handoff{ToProfile: "new"}, held.HandoffOperation)
	if err != nil {
		t.Fatal(err)
	}
	if saved.HandoffOperation == "" {
		t.Fatal("SaveHandoff dropped the handoff operation")
	}
	if _, _, err := s.StartIntentRun(in.ID, "local", "", model.Run{}); !errors.Is(err, ErrHandoffConflict) {
		t.Fatalf("unowned claim = %v", err)
	}
	if _, _, err := s.StartIntentRun(in.ID, "local", held.HandoffOperation, model.Run{}); err != nil {
		t.Fatalf("claim = %v", err)
	}
	claimed, _ := s.GetIntent(in.ID)
	if claimed.HandoffOperation != "" {
		t.Fatal("claim did not clear the handoff operation")
	}
}

// Aborting before the snapshot releases the operation so the direction can be
// scheduled like any other pending unit.
func TestReleaseHandoff(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "ledger.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	in, _ := s.CreateIntent(model.Intent{Title: "父"})
	held, err := s.BeginHandoff(in.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ReleaseHandoff(in.ID, "测试中止", held.HandoffOperation); err != nil {
		t.Fatal(err)
	}
	cur, _ := s.GetIntent(in.ID)
	if cur.HandoffOperation != "" {
		t.Fatal("handoff operation survived ReleaseHandoff")
	}
}

// The refusal has to be recoverable, so the gate decides it before anything
// moves: the old run keeps the direction and no snapshot is written. Refusing
// at dispatch instead would leave the direction failed with that snapshot
// still on it, and every retry would hit the same wall.
func TestBeginHandoffRefusesUnarchivedSourceWithoutTouchingTheDirection(t *testing.T) {
	s := open(t)
	in, err := s.CreateIntent(model.Intent{Title: "接手的意图"})
	if err != nil {
		t.Fatal(err)
	}
	run, err := s.AddRun(model.Run{IntentID: in.ID, Node: "local"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateRun(run.ID, func(r *model.Run) { r.Status = model.RunFailed }); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateIntent(in.ID, func(i *model.Intent) {
		i.Status, i.RunID = model.StatusPending, run.ID
	}); err != nil {
		t.Fatal(err)
	}
	before, _ := s.GetIntent(in.ID)

	_, err = s.BeginHandoff(in.ID, 0)
	if !errors.Is(err, ErrHandoffUnarchived) {
		t.Fatalf("begin = %v, want ErrHandoffUnarchived", err)
	}
	if !strings.Contains(err.Error(), run.ID) {
		t.Fatalf("the refusal does not name the run it refused: %v", err)
	}
	after, _ := s.GetIntent(in.ID)
	if after.HandoffOperation != "" || after.Handoff != nil ||
		after.Status != before.Status || after.RunID != before.RunID ||
		after.HandoffVersion != before.HandoffVersion {
		t.Fatalf("the refusal changed the direction: before=%+v after=%+v", before, after)
	}

	// The same call is accepted once the replaced run has archived its prompt.
	archiveRun(t, s, run.ID)
	if held, err := s.BeginHandoff(in.ID, 0); err != nil || held.HandoffOperation == "" {
		t.Fatalf("handoff from an archived run = %+v %v", held, err)
	}
}

// A direction that never ran has no prompt anybody could have paraphrased, so
// demanding an archive there would remove handoff from exactly the case where
// it is cheapest.
func TestBeginHandoffOfANeverRunDirectionNeedsNoArchive(t *testing.T) {
	s := open(t)
	in, err := s.CreateIntent(model.Intent{Title: "新建意图"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateIntent(in.ID, func(i *model.Intent) { i.Status = model.StatusPending }); err != nil {
		t.Fatal(err)
	}
	held, err := s.BeginHandoff(in.ID, 0)
	if err != nil {
		t.Fatalf("handoff of a never-run direction = %v", err)
	}
	if held.HandoffOperation == "" {
		t.Fatalf("begin = %+v, want the handoff operation taken", held)
	}
}

// Reopening a parked direction is the explicit undo of the park. It returns the
// direction to the queue as a plain pending unit, so a stale handoff token left
// by an older write (or another stop writer) must not survive to block the next
// claim.
func TestReopenClearsAStaleHandoffToken(t *testing.T) {
	s := open(t)
	in, err := s.CreateIntent(model.Intent{Title: "重开清理旧令牌"})
	if err != nil {
		t.Fatal(err)
	}
	parkedAt := time.Now()
	if _, err := s.UpdateIntent(in.ID, func(i *model.Intent) {
		i.Status = model.StatusParked
		i.ParkReason = "操作员叫停"
		i.StoppedBy, i.StoppedReason = model.StopActorOperator, "操作员叫停"
		i.ParkedAt = &parkedAt
		i.HandoffOperation = "handoff_stale"
	}); err != nil {
		t.Fatal(err)
	}
	reopened, err := s.ReopenIntent(in.ID)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	if reopened.Status != model.StatusPending || reopened.HandoffOperation != "" ||
		reopened.ParkReason != "" || reopened.ParkedAt != nil {
		t.Fatalf("reopen = %+v", reopened)
	}
	if _, _, err := s.StartIntentRun(in.ID, "local", "", model.Run{}); err != nil {
		t.Fatalf("claim after reopen = %v", err)
	}
}

// A parked direction must not keep a handoff token. This is the claim-side half
// of the operator-park fix: even if a ledger written by the old code still has
// parked+token (the persisted shape of the §5.4 repro), the token cannot start a
// run. The explicit path with no token still can (the operator's retry/reopen).
func TestParkedIntentRejectsAHandoffTokenClaim(t *testing.T) {
	s := open(t)
	in, err := s.CreateIntent(model.Intent{Title: "停放的意图"})
	if err != nil {
		t.Fatal(err)
	}
	parkedAt := time.Now()
	if _, err := s.UpdateIntent(in.ID, func(i *model.Intent) {
		i.Status = model.StatusParked
		i.ParkReason = "操作员叫停"
		i.StoppedBy, i.StoppedReason = model.StopActorOperator, "操作员叫停"
		i.ParkedAt = &parkedAt
		// The old write kept the token; a later stop writer that does not own
		// the handoff may still leave it behind.
		i.HandoffOperation = "handoff_stale"
	}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.StartIntentRun(in.ID, "local", "handoff_stale", model.Run{}); !errors.Is(err, ErrHandoffConflict) {
		t.Fatalf("stale token claim of a parked intent = %v, want ErrHandoffConflict", err)
	}
	cur, _ := s.GetIntent(in.ID)
	if cur.Status != model.StatusParked || cur.ParkReason != "操作员叫停" || cur.ParkedAt == nil {
		t.Fatalf("the rejected claim changed the park: %+v", cur)
	}
	// The explicit run/retry carries no token and is a later decision than the
	// park and than any token left behind: it claims directly and the claim
	// clears the leftover token with the park fields.
	claimed, _, err := s.StartIntentRun(in.ID, "local", "", model.Run{})
	if err != nil {
		t.Fatalf("explicit claim of a parked intent = %v", err)
	}
	if claimed.Status != model.StatusRunning || claimed.ParkReason != "" || claimed.ParkedAt != nil ||
		claimed.StoppedBy != "" || claimed.HandoffOperation != "" {
		t.Fatalf("explicit claim = %+v", claimed)
	}
}

// Restart reconciliation must preserve a park decision that landed while a
// handoff was in flight. The stale token is dropped so reopen/retry can
// dispatch again, but the operator's actor, reason and saved snapshot stay.
func TestRecoverHandoffsKeepsOperatorParkAndDropsStaleToken(t *testing.T) {
	s := open(t)
	in, err := s.CreateIntent(model.Intent{Title: "重启前已停放"})
	if err != nil {
		t.Fatal(err)
	}
	parkedAt := time.Now().Add(-time.Minute).Truncate(time.Second)
	if _, err := s.UpdateIntent(in.ID, func(i *model.Intent) {
		i.Status = model.StatusParked
		i.ParkReason = "操作员叫停：先不接班"
		i.StoppedBy, i.StoppedReason = model.StopActorOperator, "操作员叫停：先不接班"
		i.ParkedAt = &parkedAt
		i.HandoffOperation = "handoff_legacy"
		i.HandoffVersion = 1
		i.Handoff = &model.Handoff{ID: "h_saved", Version: 1, FromRun: "r_old", Note: "接班"}
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.RecoverHandoffs(); err != nil {
		t.Fatal(err)
	}
	cur, _ := s.GetIntent(in.ID)
	if cur.Status != model.StatusParked || cur.ParkReason != "操作员叫停：先不接班" ||
		cur.StoppedBy != model.StopActorOperator || cur.StoppedReason != "操作员叫停：先不接班" ||
		cur.ParkedAt == nil || !cur.ParkedAt.Equal(parkedAt) {
		t.Fatalf("recovery rewrote the operator's park: %+v", cur)
	}
	if cur.HandoffOperation != "" {
		t.Fatalf("recovery left the stale handoff token %q", cur.HandoffOperation)
	}
	if cur.Handoff == nil || cur.Handoff.ID != "h_saved" || cur.HandoffVersion != 1 {
		t.Fatalf("recovery lost the saved snapshot: %+v", cur)
	}
	// The token that was on the row cannot start a run; the operator's explicit
	// retry still can.
	if _, _, err := s.StartIntentRun(in.ID, "local", "handoff_legacy", model.Run{}); !errors.Is(err, ErrHandoffConflict) {
		t.Fatalf("stale token claim after recovery = %v, want ErrHandoffConflict", err)
	}
	if _, _, err := s.StartIntentRun(in.ID, "local", "", model.Run{}); err != nil {
		t.Fatalf("explicit claim after recovery = %v", err)
	}
}

// A handoff that really died before claiming (no park decision) is still
// converged to a watchdog park by restart reconciliation: the snapshot is kept
// and an explicit reopen/retry is the way back. This is the "still converges on
// genuinely stuck handoffs" half of the same recovery pass.
func TestRecoverHandoffsParksASavedHandoffAfterRestart(t *testing.T) {
	s := open(t)
	in, err := s.CreateIntent(model.Intent{Title: "重启时卡在交接"})
	if err != nil {
		t.Fatal(err)
	}
	held, err := s.BeginHandoff(in.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveHandoff(in.ID, 0, model.Handoff{Note: "接班"}, held.HandoffOperation); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(s.Path())
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if err := reopened.RecoverHandoffs(); err != nil {
		t.Fatal(err)
	}
	cur, _ := reopened.GetIntent(in.ID)
	if cur.Status != model.StatusParked || cur.StoppedBy != model.StopActorWatchdog ||
		cur.StoppedReason == "" || cur.HandoffOperation != "" {
		t.Fatalf("stuck handoff was not converged: %+v", cur)
	}
	if cur.Handoff == nil || cur.HandoffVersion != 1 {
		t.Fatalf("convergence lost the saved snapshot: %+v", cur)
	}
}
