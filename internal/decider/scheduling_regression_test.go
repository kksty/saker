package decider

import (
	"errors"
	"testing"
	"time"
)

func TestUndeliveredForcedRoundRetriesWithoutLedgerAttention(t *testing.T) {
	st := openVerifyStore(t)
	calls := 0
	r, seen := startScheduleRunner(t, st, func(*Runner, string) (RoundResult, error) {
		calls++
		if calls == 1 {
			return RoundResult{}, errors.New("transient commander failure")
		}
		return RoundResult{}, nil
	})
	r.Wake("operator")
	first := nextRound(t, seen, "the operator round")
	if first.wake != "operator" {
		t.Fatalf("first wake = %q, want operator", first.wake)
	}
	second := nextRound(t, seen, "the forced-round retry")
	if second.wake != wakeRetry {
		t.Fatalf("retry wake = %q, want %q", second.wake, wakeRetry)
	}
	noRound(t, seen, 150*time.Millisecond, "a delivered retry")
}

func TestDeadlineWakeRetriesAfterFailure(t *testing.T) {
	st := openVerifyStore(t)
	due := time.Now().Add(20 * time.Millisecond)
	if err := st.SetCommanderDeadline(due, "retry after failure", "r_fixture"); err != nil {
		t.Fatal(err)
	}
	calls := 0
	_, seen := startScheduleRunner(t, st, func(*Runner, string) (RoundResult, error) {
		calls++
		if calls == 1 {
			return RoundResult{}, errors.New("transient commander failure")
		}
		return RoundResult{}, nil
	})
	first := nextRound(t, seen, "the deadline round")
	if first.wake != wakeDeadline {
		t.Fatalf("first wake = %q, want %q", first.wake, wakeDeadline)
	}
	second := nextRound(t, seen, "the deadline retry")
	if second.wake != wakeRetry {
		t.Fatalf("retry wake = %q, want %q", second.wake, wakeRetry)
	}
}

func TestWakeKeepsLatestForcedReason(t *testing.T) {
	r := NewRunner(newStore(t), nil, "")
	r.Wake("idle")
	r.Wake(wakeDeadline)
	select {
	case got := <-r.wake:
		if got != wakeDeadline {
			t.Fatalf("queued wake = %q, want the latest forced reason %q", got, wakeDeadline)
		}
	default:
		t.Fatal("no wake queued")
	}
}
