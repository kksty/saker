package decider

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/model"
)

func TestReplacedForcedWakesKeepEveryControlReason(t *testing.T) {
	s := newStore(t)
	if _, err := s.AddGoal(model.Goal{Statement: "开放目标"}); err != nil {
		t.Fatal(err)
	}
	r := NewRunner(s, nil, "")
	r.ModelName = "fixture"
	captured := ""
	r.Commander = func(_ context.Context, prompt string, _ bool) (RoundResult, error) {
		captured = prompt
		d, _ := s.PendingDelivery("commander")
		return RoundResult{}, s.AcknowledgeDelivery("commander", d.ID)
	}

	r.wake <- "message"
	r.Wake(wakeDispatchFailed)
	r.Wake(wakeDeadline)
	r.Wake(WakeExpansionReview)
	wake := <-r.wake
	if wake != WakeExpansionReview {
		t.Fatalf("queued forced wake = %q, want the newest expansion review", wake)
	}
	d := r.Run(context.Background(), wake, true)
	if d == nil || !d.AttentionDelivered {
		t.Fatalf("merged control reasons were not delivered: %+v", d)
	}
	codes := map[string]bool{}
	for _, a := range d.Attention {
		codes[a.Code] = true
	}
	for _, want := range []string{wakeDispatchFailed, "commander_deadline", WakeExpansionReview} {
		if !codes[want] {
			t.Fatalf("lost replaced forced control reason %q: %+v", want, d.Attention)
		}
	}
	for _, want := range []string{`"code":"dispatch_failed"`, `"code":"commander_deadline"`, `"code":"expansion_review"`} {
		if !strings.Contains(captured, want) {
			t.Fatalf("commander prompt lost %s:\n%s", want, captured)
		}
	}
	if left := r.pendingForcedSnapshot(); len(left) != 0 {
		t.Fatalf("delivered forced reasons stayed pending: %v", left)
	}
}

func TestUndeliveredForcedWakesAreRetriedUntilDelivered(t *testing.T) {
	s := newStore(t)
	if _, err := s.AddGoal(model.Goal{Statement: "开放目标"}); err != nil {
		t.Fatal(err)
	}
	r := NewRunner(s, nil, "")
	r.ModelName = "fixture"
	calls := 0
	r.Commander = func(_ context.Context, _ string, _ bool) (RoundResult, error) {
		calls++
		if calls == 1 {
			return RoundResult{}, errors.New("API unavailable")
		}
		d, _ := s.PendingDelivery("commander")
		return RoundResult{}, s.AcknowledgeDelivery("commander", d.ID)
	}

	r.wake <- "message"
	r.Wake(wakeDispatchFailed)
	r.Wake(wakeDeadline)
	first := r.Run(context.Background(), <-r.wake, true)
	if first == nil || first.AttentionDelivered {
		t.Fatal("failed round was marked delivered")
	}
	pending := r.pendingForcedSnapshot()
	for _, want := range []string{wakeDispatchFailed, "deadline"} {
		found := false
		for _, reason := range pending {
			if reason == want {
				found = true
			}
		}
		if !found {
			t.Fatalf("failed round dropped pending forced reason %q: %v", want, pending)
		}
	}

	second := r.Run(context.Background(), "manual", true)
	if second == nil || !second.AttentionDelivered {
		t.Fatalf("retry did not deliver retained control reasons: %+v", second)
	}
	codes := map[string]bool{}
	for _, a := range second.Attention {
		codes[a.Code] = true
	}
	for _, want := range []string{wakeDispatchFailed, "commander_deadline"} {
		if !codes[want] {
			t.Fatalf("retry lost retained control reason %q: %+v", want, second.Attention)
		}
	}
	if left := r.pendingForcedSnapshot(); len(left) != 0 {
		t.Fatalf("retry did not clear delivered forced reasons: %v", left)
	}
}
