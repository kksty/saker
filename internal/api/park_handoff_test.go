package api

import (
	"errors"
	"testing"
	"time"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

// These tests fix the ordering docs/03 §5.4 reproduced: a handoff request takes
// the replacement token (BeginHandoff), and while it is stopping the old run /
// preparing the snapshot the operator parks the same direction. The park is the
// later decision, so the earlier handoff request must not be able to start a
// replacement afterwards. The old behaviour: SaveHandoff kept HandoffOperation,
// ParkIntentBy wrote parked without dropping it, and the original request then
// called StartIntentRun with the still-matching token. That claim accepted
// parked, cleared the park/stop fields and started a handoff run, erasing the
// operator's decision (and for a live run, settlement's handoff branch turned
// every cancel into "pending" first).
//
// The pass criteria are the ones in the docs: the parked direction keeps the
// actor, the reason and the saved snapshot; the stale token cannot start a run;
// the operator's own explicit retry still can (a retry carries no handoff token).

// pendingIntent creates one direction in the pending state every handoff test
// starts from.
func pendingIntent(t *testing.T, s *Server, title string) model.Intent {
	t.Helper()
	in, err := s.Store.CreateIntent(model.Intent{Title: title})
	if err != nil {
		t.Fatal(err)
	}
	return in
}

// Park before the snapshot is saved: the handoff request already holds the
// token, the operator parks while the request is still preparing. SaveHandoff
// must refuse the stale token instead of writing a snapshot onto a parked
// direction.
//
// Failing boundary this pins: ParkIntentBy neither cleared HandoffOperation nor
// was SaveHandoff sensitive to the park beyond status (it did refuse parked, but
// the token check came first and the stale request could still reach
// StartIntentRun afterwards).
func TestOperatorParkBeforeHandoffSaveDropsTheHandoffToken(t *testing.T) {
	s, _ := newBindingServer(t)
	in := pendingIntent(t, s, "保存前停放")
	const reason = "操作员叫停：先不接班"

	held, err := s.Store.BeginHandoff(in.ID, 0)
	if err != nil {
		t.Fatalf("begin handoff: %v", err)
	}
	parked, err := s.ParkIntentBy(in.ID, reason, model.StopActorOperator)
	if err != nil {
		t.Fatalf("park: %v", err)
	}
	if parked.Status != model.StatusParked || parked.ParkReason != reason ||
		parked.StoppedBy != model.StopActorOperator || parked.ParkedAt == nil {
		t.Fatalf("park did not record the decision: %+v", parked)
	}
	if parked.HandoffOperation != "" {
		t.Fatalf("park kept the earlier handoff token %q: the stale request can still claim", parked.HandoffOperation)
	}
	if parked.Handoff != nil || parked.HandoffVersion != 0 {
		t.Fatalf("no snapshot was saved yet, but the row carries one: %+v", parked)
	}

	// The earlier handoff request continues with the token it took: it must be
	// refused before it writes a snapshot or starts the replacement.
	if _, err := s.Store.SaveHandoff(in.ID, 0, model.Handoff{Note: "接班"}, held.HandoffOperation); !errors.Is(err, store.ErrHandoffConflict) {
		t.Fatalf("stale SaveHandoff after park = %v, want ErrHandoffConflict", err)
	}
	if cur, _ := s.Store.GetIntent(in.ID); cur.Status != model.StatusParked || cur.Handoff != nil ||
		cur.ParkReason != reason || cur.StoppedBy != model.StopActorOperator {
		t.Fatalf("stale handoff changed the parked direction: %+v", cur)
	}
}

// Park after the snapshot is saved but before the original request claims the
// replacement: this is the exact sequence docs/03 §5.4 describes. The saved
// snapshot and version stay as history; the token must not be able to start.
//
// Failing boundary this pins: SaveHandoff deliberately kept HandoffOperation
// until the claim, ParkIntentBy turned the row parked without clearing it, and
// StartIntentRun accepted parked as claimable when the token matched — so the
// stale request started a run, cleared the park fields and consumed the snapshot.
func TestOperatorParkAfterHandoffSnapshotBlocksReplacementClaim(t *testing.T) {
	s, _ := newBindingServer(t)
	in := pendingIntent(t, s, "保存后停放")
	const reason = "操作员叫停：先不接班"

	held, err := s.Store.BeginHandoff(in.ID, 0)
	if err != nil {
		t.Fatalf("begin handoff: %v", err)
	}
	saved, err := s.Store.SaveHandoff(in.ID, 0, model.Handoff{Note: "接班"}, held.HandoffOperation)
	if err != nil {
		t.Fatalf("save handoff: %v", err)
	}
	if saved.Status != model.StatusPending || saved.HandoffOperation == "" {
		t.Fatalf("handoff snapshot did not leave the direction pending with its token: %+v", saved)
	}
	parked, err := s.ParkIntentBy(in.ID, reason, model.StopActorOperator)
	if err != nil {
		t.Fatalf("park: %v", err)
	}
	if parked.Status != model.StatusParked || parked.ParkReason != reason ||
		parked.StoppedBy != model.StopActorOperator || parked.ParkedAt == nil {
		t.Fatalf("park did not record the decision: %+v", parked)
	}
	if parked.HandoffOperation != "" {
		t.Fatalf("park kept the earlier handoff token %q: the stale request can still claim", parked.HandoffOperation)
	}
	if parked.Handoff == nil || parked.HandoffVersion != 1 {
		t.Fatalf("park lost the saved snapshot: %+v", parked)
	}

	// The original handoff request still holds its token and now tries the final
	// claim — the step that erased the park before this fix.
	if _, _, err := s.Store.StartIntentRun(in.ID, "local", held.HandoffOperation, model.Run{}); !errors.Is(err, store.ErrHandoffConflict) {
		t.Fatalf("stale StartIntentRun after park = %v, want ErrHandoffConflict", err)
	}
	cur, _ := s.Store.GetIntent(in.ID)
	if cur.Status != model.StatusParked || cur.ParkReason != reason ||
		cur.StoppedBy != model.StopActorOperator || cur.ParkedAt == nil {
		t.Fatalf("the stale claim overwrote the park decision: %+v", cur)
	}
	if cur.Handoff == nil || cur.HandoffVersion != 1 {
		t.Fatalf("the stale claim consumed the saved snapshot: %+v", cur)
	}
	if runs := s.Store.Runs(); len(runs) != 0 {
		t.Fatalf("the stale claim started %d run(s) on a parked direction", len(runs))
	}
	// The handoff gate stays consistent with the park: a new handoff of a parked
	// direction is refused (the operator must reopen/retry first); parking does
	// not create a snapshot version.
	if _, err := s.Store.BeginHandoff(in.ID, cur.HandoffVersion); err == nil || errors.Is(err, store.ErrHandoffConflict) {
		t.Fatalf("new BeginHandoff on a parked direction = %v, want a state refusal", err)
	}
}

// A park that lands while the old run is still live (the handoff request was
// between BeginHandoff and stopping the run) must park the direction, not leave
// it pending for the replacement owner.
//
// Failing boundary this pins: settlement's HandoffOperation branch turned every
// cancel into pending and ParkIntentBy did not clear the token, so the direction
// read pending with the handoff error and the stale request could claim it.
func TestOperatorParkOnLiveRunDuringHandoffParksTheDirection(t *testing.T) {
	s, _, in := newSteerServer(t)
	const reason = "操作员叫停：先不接班"

	held, err := s.Store.BeginHandoff(in.ID, 0)
	if err != nil {
		t.Fatalf("begin handoff on the live run: %v", err)
	}
	if _, err := s.ParkIntentBy(in.ID, reason, model.StopActorOperator); err != nil {
		t.Fatalf("park live run: %v", err)
	}
	// The run is cancelled with the park cause and settlement owns the parked
	// transition, so wait for it before reading the row.
	waitFor(t, 5*time.Second, func() bool {
		got, ok := s.Store.GetIntent(in.ID)
		return ok && got.Status == model.StatusParked
	})
	cur, _ := s.Store.GetIntent(in.ID)
	if cur.ParkReason != reason || cur.StoppedBy != model.StopActorOperator || cur.ParkedAt == nil {
		t.Fatalf("park decision not recorded: %+v", cur)
	}
	if cur.HandoffOperation != "" {
		t.Fatalf("park kept the earlier handoff token %q: the stale request can still claim", cur.HandoffOperation)
	}
	run, ok := s.Store.GetRun(cur.RunID)
	if !ok || run.Status != model.RunCanceled || run.CancelCause != model.CancelCausePark {
		t.Fatalf("the live run was not stopped by the park: %+v", run)
	}
	// The token the handoff request still holds cannot restart the direction.
	if _, _, err := s.Store.StartIntentRun(in.ID, "local", held.HandoffOperation, model.Run{}); !errors.Is(err, store.ErrHandoffConflict) {
		t.Fatalf("stale StartIntentRun after park = %v, want ErrHandoffConflict", err)
	}
	after, _ := s.Store.GetIntent(in.ID)
	if after.Status != model.StatusParked || after.ParkReason != reason {
		t.Fatalf("the stale claim overwrote the park decision: %+v", after)
	}
	// An operator reopen is the other explicit way back: it must work and it
	// must not resurrect the handoff token.
	reopened, err := s.ReopenIntent(in.ID)
	if err != nil {
		t.Fatalf("operator reopen after park: %v", err)
	}
	if reopened.Status != model.StatusPending || reopened.HandoffOperation != "" ||
		reopened.ParkReason != "" || reopened.StoppedBy != "" {
		t.Fatalf("reopen after park = %+v", reopened)
	}
}

// The operator's explicit retry is a later decision with no handoff token: it
// must still be able to run a parked direction and it clears the park fields
// (existing semantics, kept by the fix). The saved snapshot stays as history.
func TestExplicitRetryAfterOperatorParkRunsTheDirection(t *testing.T) {
	s, _ := newBindingServer(t)
	t.Cleanup(func() { teardownRuns(t, s) })
	in := pendingIntent(t, s, "停放后显式重试")
	const reason = "操作员叫停：稍后重试"

	held, err := s.Store.BeginHandoff(in.ID, 0)
	if err != nil {
		t.Fatalf("begin handoff: %v", err)
	}
	if _, err := s.Store.SaveHandoff(in.ID, 0, model.Handoff{Note: "接班"}, held.HandoffOperation); err != nil {
		t.Fatalf("save handoff: %v", err)
	}
	if _, err := s.ParkIntentBy(in.ID, reason, model.StopActorOperator); err != nil {
		t.Fatalf("park: %v", err)
	}
	runID, err := s.RetryIntent(in.ID, "操作员重试", false)
	if err != nil || runID == "" {
		t.Fatalf("explicit retry after park = %q, %v", runID, err)
	}
	cur, _ := s.Store.GetIntent(in.ID)
	if cur.ParkReason != "" || cur.StoppedBy != "" || cur.ParkedAt != nil || cur.HandoffOperation != "" {
		t.Fatalf("the explicit retry did not clear the park fields: %+v", cur)
	}
	if cur.Handoff == nil || cur.HandoffVersion != 1 {
		t.Fatalf("the retry lost the saved snapshot: %+v", cur)
	}
	if run, ok := s.Store.GetRun(runID); !ok || run.IntentID != in.ID {
		t.Fatalf("retry run row = %+v, ok=%v", run, ok)
	}
}

// Restart reconciliation must not turn an operator's successful park into a
// watchdog park reason, and it must not leave the stale token on the row.
// Covered separately: a handoff that really died mid-flight (no park) is still
// converged to a watchdog park by TestInterruptedHandoffRecoveryRequiresExplicitRetry
// and TestRecoverHandoffsParksASavedHandoffAfterRestart.
func TestRestartReconciliationKeepsOperatorParkOverHandoff(t *testing.T) {
	s, p := newBindingServer(t)
	in := pendingIntent(t, s, "重启对账保留停放")
	const reason = "操作员叫停：先不接班"

	held, err := s.Store.BeginHandoff(in.ID, 0)
	if err != nil {
		t.Fatalf("begin handoff: %v", err)
	}
	if _, err := s.Store.SaveHandoff(in.ID, 0, model.Handoff{Note: "接班"}, held.HandoffOperation); err != nil {
		t.Fatalf("save handoff: %v", err)
	}
	if _, err := s.ParkIntentBy(in.ID, reason, model.StopActorOperator); err != nil {
		t.Fatalf("park: %v", err)
	}
	// A new process opens the same ledger and runs the recovery pass.
	reopened, err := store.Open(p.Store.Path())
	if err != nil {
		t.Fatalf("reopen ledger: %v", err)
	}
	t.Cleanup(func() { _ = reopened.Close() })
	if err := reopened.RecoverHandoffs(); err != nil {
		t.Fatalf("recover handoffs: %v", err)
	}
	cur, _ := reopened.GetIntent(in.ID)
	if cur.Status != model.StatusParked || cur.ParkReason != reason ||
		cur.StoppedBy != model.StopActorOperator || cur.ParkedAt == nil {
		t.Fatalf("recovery overwrote the operator's park: %+v", cur)
	}
	if cur.HandoffOperation != "" {
		t.Fatalf("recovery left the stale handoff token %q", cur.HandoffOperation)
	}
	if cur.Handoff == nil || cur.HandoffVersion != 1 {
		t.Fatalf("recovery lost the saved snapshot: %+v", cur)
	}
}
