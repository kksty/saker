package api

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/kksty/saker/internal/board"
	"github.com/kksty/saker/internal/model"
)

// The console's capacity numbers and the dispatch refusal must come from one
// reading. A board that says "0 free" while /run admits another direction (or
// the reverse) would make the commander distrust both.
func TestBoardCapacityMatchesDispatchAdmission(t *testing.T) {
	s, p := newBindingServer(t)
	ex := &blockingExec{}
	s.Exec = ex
	s.MaxRuns = 1
	defer func() {
		s.CancelAll()
		s.WaitIdle(5 * time.Second)
		time.Sleep(100 * time.Millisecond)
	}()

	first, err := p.Store.CreateIntent(model.Intent{Title: "第一个"})
	if err != nil {
		t.Fatal(err)
	}
	second, err := p.Store.CreateIntent(model.Intent{Title: "第二个"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.StartRun(first.ID); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Second, func() bool { return len(ex.requests()) == 1 })

	rec := call(t, s, http.MethodGet, "/api/board", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("board = %d %s", rec.Code, rec.Body.String())
	}
	var view struct {
		Capacity *board.Capacity `json:"capacity"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	if view.Capacity == nil || view.Capacity.Limit != 1 || view.Capacity.Running != 1 ||
		view.Capacity.Free == nil || *view.Capacity.Free != 0 {
		t.Fatalf("capacity = %+v, want limit 1 running 1 free 0", view.Capacity)
	}

	// The same moment must refuse the next dispatch: one slot, already taken.
	rec = call(t, s, http.MethodPost, "/api/intents/"+second.ID+"/run", nil)
	if rec.Code != http.StatusConflict {
		t.Fatalf("second run = %d %s, want 409", rec.Code, rec.Body.String())
	}
}
