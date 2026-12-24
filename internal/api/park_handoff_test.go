package api

import (
	"errors"
	"testing"
	"time"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

func pendingIntent(t *testing.T, s *Server, title string) model.Intent {
	t.Helper()
	in, err := s.Store.CreateIntent(model.Intent{Title: title})
	if err != nil {
		t.Fatal(err)
	}
	return in
}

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

	if _, err := s.Store.SaveHandoff(in.ID, 0, model.Handoff{Note: "接班"}, held.HandoffOperation); !errors.Is(err, store.ErrHandoffConflict) {
		t.Fatalf("stale SaveHandoff after park = %v, want ErrHandoffConflict", err)
	}
	if cur, _ := s.Store.GetIntent(in.ID); cur.Status != model.StatusParked || cur.Handoff != nil ||
		cur.ParkReason != reason || cur.StoppedBy != model.StopActorOperator {
		t.Fatalf("stale handoff changed the parked direction: %+v", cur)
	}
}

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
	if _, err := s.Store.BeginHandoff(in.ID, cur.HandoffVersion); err == nil || errors.Is(err, store.ErrHandoffConflict) {
		t.Fatalf("new BeginHandoff on a parked direction = %v, want a state refusal", err)
	}
}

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
	if _, _, err := s.Store.StartIntentRun(in.ID, "local", held.HandoffOperation, model.Run{}); !errors.Is(err, store.ErrHandoffConflict) {
		t.Fatalf("stale StartIntentRun after park = %v, want ErrHandoffConflict", err)
	}
	after, _ := s.Store.GetIntent(in.ID)
	if after.Status != model.StatusParked || after.ParkReason != reason {
		t.Fatalf("the stale claim overwrote the park decision: %+v", after)
	}
	reopened, err := s.ReopenIntent(in.ID)
	if err != nil {
		t.Fatalf("operator reopen after park: %v", err)
	}
	if reopened.Status != model.StatusPending || reopened.HandoffOperation != "" ||
		reopened.ParkReason != "" || reopened.StoppedBy != "" {
		t.Fatalf("reopen after park = %+v", reopened)
	}
}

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
