package api

import (
	"testing"
	"time"

	"github.com/kksty/saker/internal/model"
)

func TestContinueRefusedAtCapacityKeepsDoneReceipt(t *testing.T) {
	s, _, in, _ := finishedServer(t, model.StatusDone, model.RunDone, true)
	at := time.Now().Add(-time.Minute).Truncate(time.Second)
	if _, err := s.Store.UpdateIntent(in.ID, func(i *model.Intent) {
		i.DoneDeclaredBy = model.StopActorCommander
		i.DoneNote = "有证据的完成说明"
		i.DoneFactIDs = []string{"f_done_fixture"}
		i.DoneRunIDs = []string{"r_done_fixture"}
		i.DoneAt = &at
		i.DoneFactClaims = map[string]uint64{"f_done_fixture": 1}
	}); err != nil {
		t.Fatal(err)
	}
	before, _ := s.Store.GetIntent(in.ID)
	if !before.DoneDeclared() || before.DoneNote == "" || len(before.DoneFactIDs) != 1 || before.DoneAt == nil {
		t.Fatalf("fixture has no done receipt: %+v", before)
	}

	s.MaxRuns = 1
	defer s.CancelAll()
	busy, err := s.Store.CreateIntent(model.Intent{Title: "占住并发位", Description: "d"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.StartRun(busy.ID); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Second, func() bool {
		got, ok := s.Store.GetIntent(busy.ID)
		return ok && got.Status == model.StatusRunning
	})

	if _, _, err := s.continueIntentRun(in.ID, "再补一轮"); err == nil {
		t.Fatal("continue at capacity unexpectedly succeeded")
	}
	got, _ := s.Store.GetIntent(in.ID)
	if got.Status != model.StatusDone {
		t.Fatalf("refused continue left status %q, want done", got.Status)
	}
	if got.DoneDeclaredBy != before.DoneDeclaredBy || got.DoneNote != before.DoneNote ||
		len(got.DoneFactIDs) != 1 || got.DoneFactIDs[0] != before.DoneFactIDs[0] ||
		len(got.DoneRunIDs) != 1 || got.DoneRunIDs[0] != before.DoneRunIDs[0] ||
		got.DoneAt == nil || !got.DoneAt.Equal(*before.DoneAt) ||
		got.DoneFactClaims["f_done_fixture"] != 1 || got.ClaimedBy != before.ClaimedBy {
		t.Fatalf("refused continue erased the done receipt: got %+v, want receipt %+v", got, before)
	}
}
