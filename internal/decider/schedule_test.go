package decider

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kksty/saker/internal/store"
)

type observed struct {
	prompt string
	wake   string
}

func startScheduleRunner(
	t *testing.T,
	st *store.Store,
	commander func(r *Runner, prompt string) (RoundResult, error),
) (*Runner, chan observed) {
	t.Helper()
	seen := make(chan observed, 16)
	var r *Runner
	r = NewRunner(st, nil, "")
	r.ModelName = "fixture"
	r.Debounce = time.Millisecond
	r.Heartbeat = time.Hour
	r.RetryBase = 15 * time.Millisecond
	r.Session = func() RoundContext { return RoundContext{Resume: true} }
	r.Commander = func(_ context.Context, prompt string, _ bool) (RoundResult, error) {
		seen <- observed{prompt: prompt, wake: r.Status().Activity.Wake}
		return commander(r, prompt)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() { cancel(); r.Wait() })
	r.Start(ctx)
	return r, seen
}

func nextRound(t *testing.T, seen chan observed, what string) observed {
	t.Helper()
	select {
	case got := <-seen:
		return got
	case <-time.After(5 * time.Second):
		t.Fatalf("no round for %s", what)
	}
	return observed{}
}

func noRound(t *testing.T, seen chan observed, within time.Duration, why string) {
	t.Helper()
	select {
	case got := <-seen:
		t.Fatalf("%s: a round ran (wake %q): %.200s", why, got.wake, got.prompt)
	case <-time.After(within):
	}
}

func TestRetryBackoffDoublesAndCapsAtHeartbeat(t *testing.T) {
	base := 30 * time.Second
	for _, tc := range []struct {
		failures  int
		heartbeat time.Duration
		want      time.Duration
	}{
		{1, 5 * time.Minute, 30 * time.Second},
		{2, 5 * time.Minute, 60 * time.Second},
		{3, 5 * time.Minute, 120 * time.Second},
		{4, 5 * time.Minute, 240 * time.Second},
		{5, 5 * time.Minute, 5 * time.Minute},
		{40, 5 * time.Minute, 5 * time.Minute},
		{1, time.Minute, 30 * time.Second},
		{2, time.Minute, 60 * time.Second},
		{3, time.Minute, time.Minute},
		{1000, 0, 30 * time.Second << 28},
	} {
		if got := retryBackoff(tc.failures, base, tc.heartbeat); got != tc.want {
			t.Fatalf("retryBackoff(%d, %s) = %s, want %s", tc.failures, tc.heartbeat, got, tc.want)
		}
	}
	if got := retryBackoff(1, 0, 0); got != 30*time.Second {
		t.Fatalf("a zero base = %s, want the 30s default", got)
	}
}

func TestUndeliveredRoundRetriesWithoutWaitingForTheHeartbeat(t *testing.T) {
	st := openVerifyStore(t)
	verifyGoal(t, st)
	calls := 0
	r, seen := startScheduleRunner(t, st, func(*Runner, string) (RoundResult, error) {
		calls++
		if calls == 1 {
			return RoundResult{}, errors.New("executor transport reset")
		}
		return RoundResult{}, nil
	})
	r.Wake("operator")

	first := nextRound(t, seen, "the operator round")
	if first.wake != "operator" {
		t.Fatalf("first wake = %q", first.wake)
	}
	second := nextRound(t, seen, "the automatic retry")
	if second.wake != wakeRetry {
		t.Fatalf("retry wake = %q, want %q", second.wake, wakeRetry)
	}
	noRound(t, seen, 150*time.Millisecond, "a delivered retry")
	if last := r.Status(); last.LastError != "" || !last.AttentionDelivered {
		t.Fatalf("the retry did not deliver the preserved demand: error=%q delivered=%v", last.LastError, last.AttentionDelivered)
	}
}

func TestRetryBackoffGrowsAcrossConsecutiveFailures(t *testing.T) {
	for _, tc := range []struct {
		heartbeat time.Duration
		want      []time.Duration
	}{
		{0, []time.Duration{30 * time.Second, 60 * time.Second, 120 * time.Second}},
		{time.Minute, []time.Duration{30 * time.Second, 60 * time.Second, time.Minute}},
	} {
		st := openVerifyStore(t)
		verifyGoal(t, st)
		now := time.Date(2026, 11, 30, 18, 0, 0, 0, time.UTC)
		r := verifyRunner(t, st, &now)
		r.Heartbeat = tc.heartbeat
		r.Commander = func(context.Context, string, bool) (RoundResult, error) {
			return RoundResult{}, errors.New("executor transport reset")
		}
		for i, want := range tc.want {
			r.Run(context.Background(), "operator", true)
			r.mu.Lock()
			got := r.retryAfter.Sub(now)
			r.mu.Unlock()
			if got != want {
				t.Fatalf("heartbeat %s: retry %d backoff = %s, want %s", tc.heartbeat, i+1, got, want)
			}
		}
	}
}

func TestRetryTimerDoesNotSpinWhenTheHostIsNotReady(t *testing.T) {
	st := openVerifyStore(t)
	verifyGoal(t, st)
	var checks, rounds atomic.Int32
	r, seen := startScheduleRunner(t, st, func(*Runner, string) (RoundResult, error) {
		rounds.Add(1)
		return RoundResult{}, errors.New("executor transport reset")
	})
	r.DispatchReady = func() error {
		if checks.Add(1) > 1 {
			return errors.New("本机宿主未就绪")
		}
		return nil
	}
	r.Wake("operator")
	nextRound(t, seen, "the operator round")
	deadline := time.Now().Add(5 * time.Second)
	for checks.Load() < 2 && time.Now().Before(deadline) {
		time.Sleep(2 * time.Millisecond)
	}
	noRound(t, seen, 200*time.Millisecond, "a retry that found no host")
	r.mu.Lock()
	pending := r.retryPending
	r.mu.Unlock()
	if !pending || checks.Load() < 2 || rounds.Load() != 1 {
		t.Fatalf("retryPending=%v dispatch checks=%d rounds=%d, want the host retry kept pending without a new model round", pending, checks.Load(), rounds.Load())
	}
}

func TestNoDeadlineNoDeadlineTextInTheRound(t *testing.T) {
	st := openVerifyStore(t)
	verifyGoal(t, st)
	r, seen := startScheduleRunner(t, st, func(*Runner, string) (RoundResult, error) { return RoundResult{}, nil })
	r.Wake("operator")
	got := nextRound(t, seen, "the operator round")
	if strings.Contains(got.prompt, "截止") || strings.Contains(got.prompt, "commander_deadline") {
		t.Fatalf("a round with no deadline set mentions one:\n%.400s", got.prompt)
	}
}

func TestBeatJitterStaysInsideTheFirstTenth(t *testing.T) {
	if got := beatJitter(0); got != 0 {
		t.Fatalf("no heartbeat, jitter = %s", got)
	}
	for range 200 {
		if got := beatJitter(5 * time.Minute); got < 0 || got >= 30*time.Second {
			t.Fatalf("jitter = %s, want [0, 30s)", got)
		}
	}
}

func TestDeadlineWakeBuysOneRoundAndCarriesTheNote(t *testing.T) {
	st := openVerifyStore(t)
	due := time.Now().Add(40 * time.Millisecond)
	if err := st.SetCommanderDeadline(due, "18:45 收口并写报告", "r_1"); err != nil {
		t.Fatal(err)
	}
	_, seen := startScheduleRunner(t, st, func(*Runner, string) (RoundResult, error) { return RoundResult{}, nil })

	got := nextRound(t, seen, "the deadline")
	if got.wake != wakeDeadline {
		t.Fatalf("deadline wake = %q, want %q", got.wake, wakeDeadline)
	}
	for _, want := range []string{
		`"code":"commander_deadline"`,
		"指挥官自设截止时间：" + due.Format(time.RFC3339),
		"已到，超过 不到 1 分钟",
		"备注：18:45 收口并写报告",
	} {
		if !strings.Contains(got.prompt, want) {
			t.Fatalf("deadline round lacks %q:\n%.600s", want, got.prompt)
		}
	}
	noRound(t, seen, 200*time.Millisecond, "an announced deadline")
}

func TestDeadlineAheadIsOnlyAFactInThePrompt(t *testing.T) {
	st := openVerifyStore(t)
	due := time.Now().Add(2 * time.Hour)
	if err := st.SetCommanderDeadline(due, "", "r_1"); err != nil {
		t.Fatal(err)
	}
	r, seen := startScheduleRunner(t, st, func(*Runner, string) (RoundResult, error) { return RoundResult{}, nil })
	noRound(t, seen, 150*time.Millisecond, "a deadline two hours ahead")

	r.Wake("operator")
	got := nextRound(t, seen, "the operator round")
	want := "指挥官自设截止时间：" + due.Format(time.RFC3339) + "（剩余 1 小时 "
	if !strings.Contains(got.prompt, want) {
		t.Fatalf("round lacks %q:\n%.600s", want, got.prompt)
	}
	if !strings.Contains(got.prompt, `"code":"explicit_wake"`) || strings.Contains(got.prompt, "commander_deadline") {
		t.Fatalf("a deadline ahead changed the round's reason:\n%.300s", got.prompt)
	}
}

func TestDeadlineMoveAndClearRescheduleTheTimer(t *testing.T) {
	st := openVerifyStore(t)
	r, seen := startScheduleRunner(t, st, func(*Runner, string) (RoundResult, error) { return RoundResult{}, nil })

	set := func(d time.Duration) {
		t.Helper()
		if err := st.SetCommanderDeadline(time.Now().Add(d), "提醒", "r_1"); err != nil {
			t.Fatal(err)
		}
		r.Reschedule()
	}
	set(30 * time.Millisecond)
	if got := nextRound(t, seen, "the first deadline"); got.wake != wakeDeadline {
		t.Fatalf("first wake = %q", got.wake)
	}
	set(30 * time.Millisecond)
	if got := nextRound(t, seen, "the moved deadline"); got.wake != wakeDeadline {
		t.Fatalf("second wake = %q", got.wake)
	}

	set(300 * time.Millisecond)
	if err := st.ClearCommanderDeadline(); err != nil {
		t.Fatal(err)
	}
	r.Reschedule()
	noRound(t, seen, 500*time.Millisecond, "a cleared deadline")
}
