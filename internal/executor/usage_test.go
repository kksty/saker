package executor

import (
	"testing"

	"github.com/kksty/saker/internal/model"
)

func TestUsageOfMapsProviderObservations(t *testing.T) {
	res := Result{
		InputTokens: 40, OutputTokens: 9, CachedInputTokens: 12, CacheWriteTokens: 2,
		Tokens: 51, UsageRequests: 3, UsageMissing: 1, UsageKnown: true,
	}
	want := model.Usage{
		InputTokens: 40, OutputTokens: 9, CachedInputTokens: 12, CacheWriteTokens: 2,
		TotalTokens: 51, Requests: 3, Missing: 1, Known: true,
	}
	if got := UsageOf(res); got != want {
		t.Fatalf("UsageOf = %+v, want %+v", got, want)
	}
}

func TestUsageOfKeepsUnknownUnknown(t *testing.T) {
	if got := UsageOf(Result{}); got.Known || got != (model.Usage{}) {
		t.Fatalf("empty result = %+v, want an unknown usage row", got)
	}
}

func TestSessionModelOnlyReadsSessionStarted(t *testing.T) {
	if got := SessionModel(Event{Kind: KindSession, Text: "deepseek-flash"}); got != "deepseek-flash" {
		t.Fatalf("SessionModel = %q", got)
	}
	if got := SessionModel(Event{Kind: KindMessage, Text: "deepseek-flash"}); got != "" {
		t.Fatalf("a message event must not be read as a model: %q", got)
	}
	if got := SessionModel(Event{Kind: KindSession, Text: "  "}); got != "" {
		t.Fatalf("blank session text must stay unknown: %q", got)
	}
}
