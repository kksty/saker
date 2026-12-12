package store

import (
	"testing"
	"time"

	"github.com/kksty/saker/internal/model"
)

// A slot request lives on the intent row, so a restart keeps it. The same
// transition that answers it (start, park, settle) clears it.
func TestSlotWaitersSurviveRestartAndClear(t *testing.T) {
	path := t.TempDir() + "/ledger.json"
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	in, err := s.CreateIntent(model.Intent{Title: "等槽位"})
	if err != nil {
		t.Fatal(err)
	}
	at := time.Now()
	if err := s.AddSlotWaiter(in.ID, model.SlotWaiter{ParticipantID: "pt_a", RunID: "r_a", At: at}); err != nil {
		t.Fatal(err)
	}
	if err := s.AddSlotWaiter(in.ID, model.SlotWaiter{ParticipantID: "pt_b", RunID: "r_b", At: at}); err != nil {
		t.Fatal(err)
	}
	// A second request from the same participant replaces its address instead of
	// adding a duplicate row.
	if err := s.AddSlotWaiter(in.ID, model.SlotWaiter{ParticipantID: "pt_a", RunID: "r_a2", At: at}); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	got, _ := s.GetIntent(in.ID)
	if len(got.SlotWaiters) != 2 {
		t.Fatalf("waiters after restart = %+v", got.SlotWaiters)
	}
	if got.SlotWaiters[0].ParticipantID != "pt_a" || got.SlotWaiters[0].RunID != "r_a2" {
		t.Fatalf("replacement did not update the address: %+v", got.SlotWaiters[0])
	}
	if err := s.ClearSlotWaiters(in.ID); err != nil {
		t.Fatal(err)
	}
	got, _ = s.GetIntent(in.ID)
	if len(got.SlotWaiters) != 0 {
		t.Fatalf("clear kept waiters: %+v", got.SlotWaiters)
	}
}

// A start consumes the request: the participant is running the direction, so
// there is nothing left to notify.
func TestStartClearsSlotWaiters(t *testing.T) {
	s := open(t)
	in, err := s.CreateIntent(model.Intent{Title: "起跑清掉请求"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AddSlotWaiter(in.ID, model.SlotWaiter{ParticipantID: "pt_a", RunID: "r_a"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.StartIntentRun(in.ID, "local", "", model.Run{}); err != nil {
		t.Fatal(err)
	}
	got, _ := s.GetIntent(in.ID)
	if len(got.SlotWaiters) != 0 {
		t.Fatalf("start kept the slot request: %+v", got.SlotWaiters)
	}
}

// A notice answers the requests it was built from, not a newer refusal that
// landed while it was being written. AddSlotWaiter replaces a participant's row
// (new time), so clearing "everything on the direction" dropped that new
// request: a free slot, a fresh request and nothing left to notify it.
func TestClearSlotWaitersSeenKeepsANewerRefusal(t *testing.T) {
	s := open(t)
	in, err := s.CreateIntent(model.Intent{Title: "清除时又挡了一次"})
	if err != nil {
		t.Fatal(err)
	}
	first := time.Now()
	if err := s.AddSlotWaiter(in.ID, model.SlotWaiter{ParticipantID: "pt_a", RunID: "r_a", At: first}); err != nil {
		t.Fatal(err)
	}
	seen, _ := s.GetIntent(in.ID)
	if len(seen.SlotWaiters) != 1 {
		t.Fatalf("snapshot = %+v", seen.SlotWaiters)
	}
	second := first.Add(time.Second)
	if err := s.AddSlotWaiter(in.ID, model.SlotWaiter{ParticipantID: "pt_a", RunID: "r_a2", At: second}); err != nil {
		t.Fatal(err)
	}
	if err := s.ClearSlotWaitersSeen(in.ID, seen.SlotWaiters); err != nil {
		t.Fatal(err)
	}
	got, _ := s.GetIntent(in.ID)
	if len(got.SlotWaiters) != 1 || !got.SlotWaiters[0].At.Equal(second) || got.SlotWaiters[0].RunID != "r_a2" {
		t.Fatalf("the newer refusal was cleared: %+v", got.SlotWaiters)
	}
	// The same request, seen and cleared, goes away.
	if err := s.ClearSlotWaitersSeen(in.ID, got.SlotWaiters); err != nil {
		t.Fatal(err)
	}
	got, _ = s.GetIntent(in.ID)
	if len(got.SlotWaiters) != 0 {
		t.Fatalf("clearing the seen request kept it: %+v", got.SlotWaiters)
	}
}
