package decider

import (
	"context"
	"testing"
	"time"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

// ackCommanderDelivery is the fixture model's bookkeeping: the round's own run
// row and the context ACK. Without the ACK an unacknowledged delivery would be a
// second, unrelated reason for a later heartbeat to buy a round.
func ackCommanderDelivery(st *store.Store) (RoundResult, error) {
	_, err := st.AddRun(model.Run{Purpose: "commander"})
	if d, ok := st.PendingDelivery("commander"); ok && err == nil {
		err = st.AcknowledgeDelivery("commander", d.ID)
	}
	return RoundResult{}, err
}

// One pending intent and nobody running is one global judgement, not one per
// heartbeat. queued_work_idle used to be derived from the current rows on every
// read: a round consumed the attention window, and the next heartbeat recomputed
// the same reason from the same rows and bought the same round again with the
// full commander context — every five minutes, without bound, until the ledger
// moved. The reason now rides the window: with no new intent change since the
// last round, the heartbeat has nothing to ask.
//
// Boundary: this is one ask per ledger change, not one per project (the next
// test), and a round that never reached the model leaves its window unconsumed
// (TestFailedGlobalCallRetainsEventsAndBacksOffAutomaticCalls).
func TestHeartbeatAsksOnceForAnUnchangedQueue(t *testing.T) {
	st := newStore(t)
	if _, err := st.CreateIntent(model.Intent{Title: "待派发的一步"}); err != nil {
		t.Fatal(err)
	}
	r := NewRunner(st, nil, "")
	r.ModelName = "fixture"
	calls := 0
	r.Commander = func(context.Context, string, bool) (RoundResult, error) {
		calls++
		return ackCommanderDelivery(st)
	}

	if d := r.Run(context.Background(), "heartbeat", false); d == nil || d.Error != "" || calls != 1 {
		t.Fatalf("first heartbeat did not reach the model for queued work: model calls=%d, activity=%+v", calls, r.Status().Activity)
	}
	if d := r.Run(context.Background(), "heartbeat", false); d != nil || calls != 1 {
		t.Fatalf("second heartbeat bought a model round on an unchanged ledger: model calls=%d, round=%d wake=%s attention=%v delivered=%v", calls, d.Round, d.Wake, d.Attention, d.AttentionDelivered)
	}
}

// One ask per ledger change means a change asks again. Two shapes of it: an
// intent joins the queue, and a run ends so the project is idle again with
// work still queued. Each buys exactly one more round; the heartbeat is then
// quiet until the next change.
func TestLedgerChangeMakesTheNextHeartbeatAskAgain(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(t *testing.T, st *store.Store, heartbeat func(step string, ask bool))
	}{
		{
			name: "新登记一条待派发意图",
			change: func(t *testing.T, st *store.Store, _ func(string, bool)) {
				if _, err := st.CreateIntent(model.Intent{Title: "新登记的下一步"}); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "一条 run 结束后项目重新空闲",
			change: func(t *testing.T, st *store.Store, heartbeat func(string, bool)) {
				in, err := st.CreateIntent(model.Intent{Title: "执行者起跑的一步"})
				if err != nil {
					t.Fatal(err)
				}
				_, run, err := st.StartIntentRun(in.ID, "local", "", model.Run{})
				if err != nil {
					t.Fatal(err)
				}
				// While it runs the queue is not idle: the heartbeat routes the
				// start as a local event and asks nothing. The run's end is the
				// change that asks.
				heartbeat("heartbeat while the run is in flight", false)
				ended := time.Now()
				if _, err := st.UpdateRun(run.ID, func(x *model.Run) {
					x.Status = model.RunDone
					x.EndedAt = &ended
				}); err != nil {
					t.Fatal(err)
				}
				if _, err := st.SettleIntentForRun(in.ID, run.ID, model.RunDone); err != nil {
					t.Fatal(err)
				}
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := newStore(t)
			if _, err := st.CreateIntent(model.Intent{Title: "待派发的一步"}); err != nil {
				t.Fatal(err)
			}
			r := NewRunner(st, nil, "")
			r.ModelName = "fixture"
			calls := 0
			r.Commander = func(context.Context, string, bool) (RoundResult, error) {
				calls++
				return ackCommanderDelivery(st)
			}
			// heartbeat is one idle heartbeat. ask says whether the ledger owes
			// the commander a round: the model is called exactly when it does.
			heartbeat := func(step string, ask bool) {
				t.Helper()
				before := calls
				d := r.Run(context.Background(), "heartbeat", false)
				if ask {
					if d == nil || d.Error != "" || calls != before+1 {
						err := ""
						if d != nil {
							err = d.Error
						}
						t.Fatalf("%s did not reach the model: model calls=%d (were %d), error=%q, activity=%+v", step, calls, before, err, r.Status().Activity)
					}
					return
				}
				if d != nil || calls != before {
					t.Fatalf("%s bought a round on an already-asked ledger: model calls=%d (were %d), round=%d attention=%v", step, calls, before, d.Round, d.Attention)
				}
			}

			heartbeat("first heartbeat", true)
			heartbeat("heartbeat on the unchanged queue", false)

			tc.change(t, st, heartbeat)

			heartbeat("heartbeat after the change", true)
			heartbeat("heartbeat after that round", false)
		})
	}
}
