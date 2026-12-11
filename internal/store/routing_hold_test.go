package store

import (
	"path/filepath"
	"testing"

	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/executor"
	"github.com/kksty/saker/internal/model"
)

// toldOnly reports whether every notice goes to one recipient.
func toldOnly(notices []FactNotice, to string) bool {
	for _, n := range notices {
		if n.To != to {
			return false
		}
	}
	return true
}

// A run whose subagent is still working is waiting for that report. Before this
// test a shared-discovery notice still went to it at once: on 2026-12-11 two
// such notices woke a waiting executor, each for a model call over its whole
// context and a few dozen output tokens, before there was any report to act
// with. The notices now wait with the run. Its journal position is kept, the
// other recipients are not held with it, and the first pass after the subagent
// ends delivers everything that changed, coalesced per fact.
func TestFactNoticesWaitForARecipientsSubagentToEnd(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	author, err := st.CreateIntent(model.Intent{Title: "写事实的"})
	if err != nil {
		t.Fatal(err)
	}
	waiting, err := st.CreateIntent(model.Intent{Title: "等子会话的", InterestEntityRefs: []string{"host:a"}})
	if err != nil {
		t.Fatal(err)
	}
	free, err := st.CreateIntent(model.Intent{Title: "没有子会话的", InterestEntityRefs: []string{"host:a"}})
	if err != nil {
		t.Fatal(err)
	}
	_, waitingRun, err := st.StartIntentRun(waiting.ID, "local", "", model.Run{})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.StartIntentRun(free.ID, "local", "", model.Run{}); err != nil {
		t.Fatal(err)
	}
	setActivity := func(activity string) {
		t.Helper()
		if _, err := st.UpdateRun(waitingRun.ID, func(r *model.Run) { r.SessionActivity = activity }); err != nil {
			t.Fatal(err)
		}
	}
	addFact := func(title string) model.Fact {
		t.Helper()
		f, err := st.AddFact(model.Fact{IntentID: author.ID, Kind: "host", Title: title, EntityRef: "host:a"})
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	plan := func() []FactNotice {
		t.Helper()
		notices, commit, err := st.PlanFactNotices(64)
		if err != nil {
			t.Fatal(err)
		}
		if err := commit(); err != nil {
			t.Fatal(err)
		}
		return notices
	}
	waitingTo, freeTo := collab.ParticipantID(waiting.ID), collab.ParticipantID(free.ID)

	addFact("第一处变化")
	setActivity(executor.SessionActivityActive)
	first := plan()
	if len(first) != 1 || !toldOnly(first, freeTo) {
		t.Fatalf("first pass planned %+v, want the one change for the recipient not waiting on a subagent", first)
	}

	// One fact changed twice, another once, while the subagent kept working.
	twice := addFact("改了两次的事实")
	if _, err := st.UpdateFact(twice.ID, func(f *model.Fact) { f.Title = "改了两次的事实（二）" }); err != nil {
		t.Fatal(err)
	}
	addFact("改了一次的事实")
	second := plan()
	if len(second) != 2 || !toldOnly(second, freeTo) {
		t.Fatalf("second pass planned %+v, want the other recipient's two facts and the waiting one still held", second)
	}

	setActivity(executor.SessionActivityEnded)
	notices := plan()
	if len(notices) != 3 || !toldOnly(notices, waitingTo) {
		t.Fatalf("after the subagent ended the pass planned %+v, want the three facts that changed, all for the released recipient", notices)
	}
	coalesced := 0
	for _, n := range notices {
		if n.FactID == twice.ID && n.Coalesced == 1 {
			coalesced++
		}
	}
	if coalesced != 1 {
		t.Fatalf("the fact that changed twice was not delivered as one coalesced notice: %+v", notices)
	}
	// Everything it was owed is now delivered: a further pass plans nothing.
	if got := plan(); len(got) != 0 {
		t.Fatalf("a settled pass still planned %+v", got)
	}
}

// A subagent that finished its turn is not work in flight, and a run that is
// no longer running cannot be waiting either: neither holds the recipient.
func TestFactNoticesAreNotHeldByAnIdleOrFinishedRun(t *testing.T) {
	for _, tc := range []struct {
		name     string
		status   string
		activity string
	}{
		{name: "every subagent ended its turn", status: model.RunRunning, activity: executor.SessionActivityEnded},
		{name: "subagent state unknown", status: model.RunRunning, activity: executor.SessionActivityUnknown},
		{name: "run settled while its subagent state still says active", status: model.RunCanceled, activity: executor.SessionActivityActive},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st, err := Open(filepath.Join(t.TempDir(), "ledger.json"))
			if err != nil {
				t.Fatal(err)
			}
			defer st.Close()
			author, err := st.CreateIntent(model.Intent{Title: "写事实的"})
			if err != nil {
				t.Fatal(err)
			}
			in, err := st.CreateIntent(model.Intent{Title: "收通知的", InterestEntityRefs: []string{"host:a"}})
			if err != nil {
				t.Fatal(err)
			}
			_, run, err := st.StartIntentRun(in.ID, "local", "", model.Run{})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := st.AddFact(model.Fact{IntentID: author.ID, Kind: "host", Title: "变化", EntityRef: "host:a"}); err != nil {
				t.Fatal(err)
			}
			if _, err := st.UpdateRun(run.ID, func(r *model.Run) {
				r.Status, r.SessionActivity = tc.status, tc.activity
			}); err != nil {
				t.Fatal(err)
			}
			notices, commit, err := st.PlanFactNotices(64)
			if err != nil {
				t.Fatal(err)
			}
			if err := commit(); err != nil {
				t.Fatal(err)
			}
			if len(notices) != 1 || !toldOnly(notices, collab.ParticipantID(in.ID)) {
				t.Fatalf("pass planned %+v, want the one change for the recipient: nothing is waiting on a subagent", notices)
			}
		})
	}
}
