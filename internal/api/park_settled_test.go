package api

import (
	"strings"
	"testing"

	"github.com/kksty/saker/internal/model"
)

func TestQuietParkRefusesDirectionSettledByConcurrentSettlement(t *testing.T) {
	s, _ := newBindingServer(t)
	in, err := s.Store.CreateIntent(model.Intent{Title: "并发完成的方向"})
	if err != nil {
		t.Fatal(err)
	}
	done, err := s.Store.UpdateIntent(in.ID, func(i *model.Intent) {
		i.Status = model.StatusDone
	})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := s.parkQuietIfCurrent(in.ID, done, model.StopActorOperator, "操作员停放"); err == nil {
		t.Fatal("a settled direction was parked: the completion was rewritten into parked")
	} else if !strings.Contains(err.Error(), "已结束") {
		t.Fatalf("refusal = %v, want a settled-direction explanation", err)
	}
	got, _ := s.Store.GetIntent(in.ID)
	if got.Status != model.StatusDone || got.ParkReason != "" || got.StoppedBy != "" || got.ParkedAt != nil {
		t.Fatalf("intent = %+v, want the done row untouched", got)
	}

	stale := done
	stale.Status = model.StatusPending
	if _, err := s.parkQuietIfCurrent(in.ID, stale, model.StopActorOperator, "操作员停放"); err == nil {
		t.Fatal("a stale row observation was parked")
	}
	got, _ = s.Store.GetIntent(in.ID)
	if got.Status != model.StatusDone {
		t.Fatalf("intent = %+v, want the done row untouched", got)
	}
}

func TestQuietParkStillParksPendingDirection(t *testing.T) {
	s, _ := newBindingServer(t)
	in, err := s.Store.CreateIntent(model.Intent{Title: "待派发的方向"})
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.ParkIntentBy(in.ID, "等前提更正", model.StopActorOperator)
	if err != nil {
		t.Fatalf("park of a pending direction refused: %v", err)
	}
	if got.Status != model.StatusParked || got.ParkReason != "等前提更正" ||
		got.StoppedBy != model.StopActorOperator || got.ParkedAt == nil {
		t.Fatalf("parked intent = %+v", got)
	}
}

func TestQuietParkAcceptsAnAlreadyParkedDirection(t *testing.T) {
	s, _ := newBindingServer(t)
	in, err := s.Store.CreateIntent(model.Intent{Title: "已被并发停放的方向"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Store.UpdateIntent(in.ID, func(i *model.Intent) {
		i.Status, i.ParkReason = model.StatusParked, "并发停放"
	}); err != nil {
		t.Fatal(err)
	}
	parked, _ := s.Store.GetIntent(in.ID)
	got, err := s.parkQuietIfCurrent(in.ID, parked, model.StopActorOperator, "重复停放")
	if err != nil {
		t.Fatalf("a park of an already parked direction reported failure: %v", err)
	}
	if got.Status != model.StatusParked || got.ParkReason != "并发停放" {
		t.Fatalf("parked row = %+v, want the existing park untouched", got)
	}
}

func TestQuietParkRefusesAPlanChangedAfterTheRead(t *testing.T) {
	s, _ := newBindingServer(t)
	in, err := s.Store.CreateIntent(model.Intent{Title: "将被改写", FromFactIDs: nil})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Store.UpdateIntent(in.ID, func(i *model.Intent) {
		i.Title = "已被改写"
		i.EditVersion++
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.parkQuietIfCurrent(in.ID, in, model.StopActorOperator, "旧快照"); err == nil {
		t.Fatal("a park computed from the old plan was written")
	}
	got, _ := s.Store.GetIntent(in.ID)
	if got.Status != model.StatusPending || got.ParkReason != "" {
		t.Fatalf("intent = %+v, want the edited pending row untouched", got)
	}
}
