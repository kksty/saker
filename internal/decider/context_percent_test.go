package decider

import "testing"

func TestContextPercentDistinguishesUnknownFromKnownZero(t *testing.T) {
	if got := (ContextStatus{Used: 0, Window: 1000}).PercentPtr(); got != nil {
		t.Fatalf("missing observation = %v, want nil", *got)
	}
	if got := (ContextStatus{Used: 100, Window: 0}).PercentPtr(); got != nil {
		t.Fatalf("unknown window = %v, want nil", *got)
	}
	if got := (ContextStatus{Used: 100, Window: 1000}).PercentPtr(); got == nil || *got != 10 {
		t.Fatalf("10%% = %v", got)
	}
	if got := (ContextStatus{Used: 1, Window: 1000}).PercentPtr(); got == nil || *got != 0 {
		t.Fatalf("real sub-percent zero = %v, want a present 0", got)
	}
}
