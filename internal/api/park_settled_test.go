package api

// A park of a live run re-reads the row before deciding what to stop. A
// concurrent settlement can win that race: the run finishes, settlement writes
// done, and the park then continues with the freshly re-read done row. The old
// quiet-park compare-and-swap matched that row (status and run id still agreed
// with the re-read) and wrote parked, rewriting the completion. The settled row
// is a later decision than the park, so the park must refuse.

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

	// Exactly what the race produces: the park's re-read found done.
	if _, err := s.parkQuietIfCurrent(in.ID, done, model.StopActorOperator, "操作员停放"); err == nil {
		t.Fatal("a settled direction was parked: the completion was rewritten into parked")
	} else if !strings.Contains(err.Error(), "已结束") {
		t.Fatalf("refusal = %v, want a settled-direction explanation", err)
	}
	got, _ := s.Store.GetIntent(in.ID)
	if got.Status != model.StatusDone || got.ParkReason != "" || got.StoppedBy != "" || got.ParkedAt != nil {
		t.Fatalf("intent = %+v, want the done row untouched", got)
	}

	// The second half of the guard: a stale observation whose row changed again
	// after the re-read is a lost compare-and-swap, not a park.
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

// The quiet path itself is unchanged: a pending direction still parks in one
// write with the actor and reason recorded.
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

// A park that races another park (or a settlement that writes parked) already
// has the requested outcome. It must return the parked row, not "已结束：停放
// 没有生效": the operator's scope stop records that response as a partial
// failure even though the direction is parked exactly as asked.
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
	// The public entry point rejects settled rows before this point; the race
	// reaches the helper with the freshly re-read parked row, so exercise the
	// helper directly.
	parked, _ := s.Store.GetIntent(in.ID)
	got, err := s.parkQuietIfCurrent(in.ID, parked, model.StopActorOperator, "重复停放")
	if err != nil {
		t.Fatalf("a park of an already parked direction reported failure: %v", err)
	}
	if got.Status != model.StatusParked || got.ParkReason != "并发停放" {
		t.Fatalf("parked row = %+v, want the existing park untouched", got)
	}
}

// The park reason snapshot (which mounted facts were blocked) is computed from
// the row the request read. If an edit changes the plan before the quiet park's
// write, a status/run-only CAS would still match and store that stale snapshot.
func TestQuietParkRefusesAPlanChangedAfterTheRead(t *testing.T) {
	s, _ := newBindingServer(t)
	in, err := s.Store.CreateIntent(model.Intent{Title: "将被改写", FromFactIDs: nil})
	if err != nil {
		t.Fatal(err)
	}
	// A change that bumps EditVersion but leaves status/run id untouched.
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
