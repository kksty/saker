package decider

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

type wakeTestClock struct {
	mu    sync.Mutex
	at    time.Time
	reads int
}

func (c *wakeTestClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.reads++
	return c.at
}

func (c *wakeTestClock) Reads() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.reads
}

func (c *wakeTestClock) Add(d time.Duration) time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.at = c.at.Add(d)
	return c.at
}

func pendingCommanderDeliveryFixture(t *testing.T) (*Runner, *store.Store, *wakeTestClock, chan observed) {
	t.Helper()
	st := openVerifyStore(t)
	verifyGoal(t, st)
	clock := &wakeTestClock{at: time.Now().UTC().Truncate(time.Second)}
	r := NewRunner(st, openVerifyState(t), "")
	r.ModelName = "verify-model"
	r.now = clock.Now
	r.Debounce = time.Millisecond
	r.Heartbeat = time.Hour
	r.RetryBase = 10 * time.Millisecond
	rounds := make(chan observed, 8)
	r.Commander = func(_ context.Context, prompt string, _ bool) (RoundResult, error) {
		rounds <- observed{prompt: prompt, wake: r.Status().Activity.Wake}
		return RoundResult{}, nil
	}
	d := r.Run(context.Background(), "operator", true)
	if d == nil || !d.AttentionDelivered {
		t.Fatalf("fixture initial round was not delivered: %+v", d)
	}
	select {
	case <-rounds:
	default:
		t.Fatal("fixture initial round did not call commander")
	}
	pending, ok := st.PendingDelivery("commander")
	if !ok {
		t.Fatal("fixture initial round left no pending delivery")
	}
	if want := clock.Now().Add(store.DeliveryRetryBase); !pending.NextRetry.Equal(want) {
		t.Fatalf("fixture next retry = %s, want %s", pending.NextRetry, want)
	}
	return r, st, clock, rounds
}

func TestUntilNextSchedulesCommanderDeliveryNextRetry(t *testing.T) {
	t.Run("before heartbeat", func(t *testing.T) {
		r, _, clock, _ := pendingCommanderDeliveryFixture(t)
		wait, kind := r.untilNext(clock.Now().Add(time.Hour))
		if kind != waitDelivery {
			t.Fatalf("wait kind = %d, want waitDelivery", kind)
		}
		if wait != store.DeliveryRetryBase {
			t.Fatalf("wait = %s, want %s", wait, store.DeliveryRetryBase)
		}
	})

	t.Run("already due", func(t *testing.T) {
		r, _, clock, _ := pendingCommanderDeliveryFixture(t)
		now := clock.Add(store.DeliveryRetryBase + time.Second)
		wait, kind := r.untilNext(now.Add(time.Hour))
		if kind != waitDelivery || wait != 0 {
			t.Fatalf("wait=%s kind=%d, want due delivery immediately", wait, kind)
		}
	})

	t.Run("transport retry wins", func(t *testing.T) {
		r, _, clock, _ := pendingCommanderDeliveryFixture(t)
		now := clock.Add(store.DeliveryRetryBase)
		r.mu.Lock()
		r.retryPending = true
		r.retryAfter = now.Add(20 * time.Second)
		r.mu.Unlock()
		wait, kind := r.untilNext(now.Add(time.Hour))
		if kind != waitRetry || wait != 20*time.Second {
			t.Fatalf("wait=%s kind=%d, want the active transport retry", wait, kind)
		}
	})

	t.Run("legacy delivery without schedule is due now", func(t *testing.T) {
		st := openVerifyStore(t)
		verifyGoal(t, st)
		now := time.Now().UTC().Truncate(time.Second)
		r := verifyRunner(t, st, &now)
		if _, err := st.SaveDelivery("commander", store.Delivery{
			ID:       "delivery_legacy_due",
			Expected: st.ReadCheckpoint("commander"),
		}); err != nil {
			t.Fatal(err)
		}
		wait, kind := r.untilNext(now.Add(time.Hour))
		if kind != waitDelivery || wait != 0 {
			t.Fatalf("wait=%s kind=%d, want a legacy delivery to be due now", wait, kind)
		}
	})
}

func TestNilDeliveryRoundSnoozePreventsImmediateRearm(t *testing.T) {
	r, _, clock, _ := pendingCommanderDeliveryFixture(t)
	now := clock.Add(store.DeliveryRetryBase + time.Second)
	r.mu.Lock()
	r.deliverySnooze = now.Add(30 * time.Second)
	r.mu.Unlock()
	wait, kind := r.untilNext(now.Add(time.Hour))
	if kind != waitDelivery || wait != 30*time.Second {
		t.Fatalf("snoozed delivery wait=%s kind=%d, want 30s waitDelivery", wait, kind)
	}
	r.mu.Lock()
	r.deliverySnooze = time.Time{}
	r.mu.Unlock()
	if wait, kind := r.untilNext(now.Add(time.Hour)); kind != waitDelivery || wait != 0 {
		t.Fatalf("cleared snooze wait=%s kind=%d, want due delivery", wait, kind)
	}
}

func TestLoopWakesForDueCommanderDeliveryWithoutHeartbeat(t *testing.T) {
	r, _, clock, rounds := pendingCommanderDeliveryFixture(t)
	clock.Add(store.DeliveryRetryBase)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() {
		cancel()
		r.Wait()
	})
	r.Start(ctx)

	select {
	case got := <-rounds:
		if got.wake != "heartbeat" {
			t.Fatalf("due delivery wake = %q, want heartbeat", got.wake)
		}
		if !strings.Contains(got.prompt, `"code":"context_unacknowledged"`) {
			t.Fatalf("due delivery round lost the context reason:\n%.500s", got.prompt)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("a due unacknowledged delivery waited for the heartbeat timer")
	}
}

func TestDueDeliveryHeartbeatAndQueuedLedgerWakeShareOneRound(t *testing.T) {
	r, st, clock, rounds := pendingCommanderDeliveryFixture(t)
	clock.Add(store.DeliveryRetryBase)
	if _, err := st.AddFact(model.Fact{Title: "ledger wake during due delivery"}); err != nil {
		t.Fatal(err)
	}
	r.Wake("ledger")
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() {
		cancel()
		r.Wait()
	})
	r.Start(ctx)

	select {
	case got := <-rounds:
		if got.wake != "ledger" {
			t.Fatalf("merged wake = %q, want the queued ledger wake", got.wake)
		}
		for _, want := range []string{`"code":"context_unacknowledged"`, `"code":"unowned_discovery"`} {
			if !strings.Contains(got.prompt, want) {
				t.Fatalf("merged round lost %s:\n%.700s", want, got.prompt)
			}
		}
	case <-time.After(2 * time.Second):
		t.Fatal("queued ledger wake did not run")
	}
	select {
	case extra := <-rounds:
		t.Fatalf("due heartbeat ran a second round: wake=%q", extra.wake)
	case <-time.After(200 * time.Millisecond):
	}
}

func TestLedgerRoundPostponesNextHeartbeat(t *testing.T) {
	st := openVerifyStore(t)
	if _, err := st.AddGoal(model.Goal{Statement: "first open goal"}); err != nil {
		t.Fatal(err)
	}
	clock := &wakeTestClock{at: time.Now().UTC().Truncate(time.Second)}
	r := NewRunner(st, openVerifyState(t), "")
	r.ModelName = "verify-model"
	r.now = clock.Now
	r.Debounce = time.Millisecond
	r.Heartbeat = time.Hour
	rounds := make(chan observed, 8)
	var calls atomic.Int32
	r.Commander = func(_ context.Context, prompt string, _ bool) (RoundResult, error) {
		call := calls.Add(1)
		rounds <- observed{prompt: prompt, wake: r.Status().Activity.Wake}
		if call == 1 {
			if _, err := st.AddGoal(model.Goal{Statement: "arrived during the ledger round"}); err != nil {
				t.Errorf("add goal during ledger round: %v", err)
			}
		}
		return RoundResult{}, nil
	}

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() {
		cancel()
		r.Wait()
	})
	r.Start(ctx)
	deadline := time.Now().Add(time.Second)
	for clock.Reads() == 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if clock.Reads() == 0 {
		t.Fatal("runner did not arm its heartbeat")
	}
	clock.Add(2 * time.Hour)
	r.Wake("ledger")

	select {
	case got := <-rounds:
		if got.wake != "ledger" {
			t.Fatalf("first round wake = %q, want ledger", got.wake)
		}
		if !strings.Contains(got.prompt, `"code":"goal_changed"`) {
			t.Fatalf("ledger round lost its attention:\n%.500s", got.prompt)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("ledger round did not run")
	}
	// A new goal arrived during the ledger round without another wake. Without
	// resetting the heartbeat deadline, the old heartbeat is already overdue
	// and runs an immediate extra round for it.
	select {
	case extra := <-rounds:
		t.Fatalf("heartbeat fired immediately after the ledger round: wake=%q", extra.wake)
	case <-time.After(150 * time.Millisecond):
	}
}

func TestPauseAndStandbyDropPendingForcedReasons(t *testing.T) {
	for _, tc := range []struct {
		name string
		stop func(*Runner)
	}{
		{"pause", (*Runner).Pause},
		{"standby", func(r *Runner) { r.StandbyFor("等待操作员") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := NewRunner(newStore(t), nil, "")
			r.Wake("operator")
			r.Wake(wakeDeadline)
			if len(r.pendingForcedSnapshot()) != 2 {
				t.Fatalf("queued forced reasons = %v, want operator and deadline", r.pendingForcedSnapshot())
			}
			tc.stop(r)
			if got := r.pendingForcedSnapshot(); len(got) != 0 {
				t.Fatalf("%s kept pending forced reasons: %v", tc.name, got)
			}
			if got := len(r.wake); got != 0 {
				t.Fatalf("%s kept queued wakes: %d", tc.name, got)
			}
			r.Resume()
			if got := r.pendingForcedSnapshot(); len(got) != 0 {
				t.Fatalf("%s restored stale forced reasons after resume: %v", tc.name, got)
			}
		})
	}
}
