package decider

import "testing"

func TestForcedWakeSurvivesQueuedWakeConsumedDuringReplacement(t *testing.T) {
	r := NewRunner(newStore(t), nil, "")
	r.wake <- "message"
	r.wakeWith("operator", func() {
		select {
		case got := <-r.wake:
			if got != "message" {
				t.Fatalf("queued wake = %q, want message", got)
			}
		default:
			t.Fatal("fixture did not queue a non-forced wake")
		}
	})
	select {
	case got := <-r.wake:
		if got != "operator" {
			t.Fatalf("queued wake = %q, want operator", got)
		}
	default:
		t.Fatal("a forced wake was dropped when the loop consumed the old queued wake during replacement")
	}
}
