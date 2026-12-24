package executor

import (
	"strings"

	"github.com/kksty/saker/internal/model"
)

func UsageOf(res Result) model.Usage {
	return model.Usage{
		InputTokens:       res.InputTokens,
		OutputTokens:      res.OutputTokens,
		CachedInputTokens: res.CachedInputTokens,
		CacheWriteTokens:  res.CacheWriteTokens,
		TotalTokens:       res.Tokens,
		Requests:          res.UsageRequests,
		Missing:           res.UsageMissing,
		Known:             res.UsageKnown,
	}
}

func SessionModel(ev Event) string {
	if ev.Kind != KindSession {
		return ""
	}
	return strings.TrimSpace(ev.Text)
}
