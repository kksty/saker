package api

import (
	"strings"
	"testing"

	"github.com/kksty/saker/internal/model"
)

// The instance cap (--max-workers at startup, overridable from the runtime
// settings) is enforced by the hub's GlobalRunning count: a new dispatch is
// refused once that count reaches the cap. Purpose runs are not workers and
// never appear in that count (RunningIntentCount filters them), so every newly
// started intent run must pass this gate.
//
// The refusal does not name --max-workers: the live cap may come from the
// runtime settings instead of the startup flag, so pointing at the flag would
// send the reader to a value that is not in force. It states the cap and the
// two ways forward instead.
func TestInstanceMaxWorkersRejectsNewDispatch(t *testing.T) {
	s, p := newBindingServer(t)
	s.MaxWorkers = 2
	running := 2
	s.GlobalRunning = func() int { return running }
	in, err := p.Store.CreateIntent(model.Intent{Title: "容量测试", Description: "d"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.StartRun(in.ID); err == nil || !strings.Contains(err.Error(), "实例并发已到上限") {
		t.Fatalf("cap reached started a run: %v", err)
	} else {
		if strings.Contains(err.Error(), "--max-workers") {
			t.Fatalf("refusal still names the startup flag: %v", err)
		}
		if !strings.Contains(err.Error(), "有空位时会通知你") {
			t.Fatalf("refusal does not say a slot notice will arrive: %v", err)
		}
	}
	// Below the cap a dispatch is accepted.
	running = 1
	runID, err := s.StartRun(in.ID)
	if err != nil {
		t.Fatal(err)
	}
	waitRun(t, p, runID)
	// A 0 cap means uncapped: the hook is present but never consulted.
	s.MaxWorkers = 0
	s.GlobalRunning = func() int { return 99 }
	in2, err := p.Store.CreateIntent(model.Intent{Title: "容量测试2", Description: "d"})
	if err != nil {
		t.Fatal(err)
	}
	runID2, err := s.StartRun(in2.ID)
	if err != nil {
		t.Fatalf("0 cap refused a run: %v", err)
	}
	waitRun(t, p, runID2)
}
