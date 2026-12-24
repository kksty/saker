package board

import (
	"time"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

type TokenUsage struct {
	SubagentSessions  *SubagentSessions `json:"subagent_sessions,omitempty"`
	SubagentTokens    *int              `json:"subagent_tokens,omitempty"`
	TotalTokens       int               `json:"total_tokens"`
	HourTokens        int               `json:"hour_tokens"`
	InputTokens       int               `json:"input_tokens"`
	OutputTokens      int               `json:"output_tokens"`
	CachedInputTokens int               `json:"cached_input_tokens"`
	CacheWriteTokens  int               `json:"cache_write_tokens"`
	Requests          int               `json:"requests"`
	MissingUsage      int               `json:"missing_usage"`
	UnknownRuns       int               `json:"unknown_usage_runs"`
	Known             bool              `json:"known"`
}

type SubagentSessions struct {
	Open    int `json:"open"`
	Closed  int `json:"closed"`
	Unknown int `json:"unknown"`
}

func Tokens(st *store.Store, now time.Time) TokenUsage {
	out := TokenUsage{}
	if st == nil {
		return out
	}
	childTokens := 0
	var sessions SubagentSessions
	for _, r := range st.Runs() {
		total := r.Tokens
		out.Requests += r.Usage.Requests
		out.MissingUsage += r.Usage.Missing
		if r.Usage.Known {
			total = model.ReportedTokenTotal(r.Usage.TotalTokens, r.Usage.InputTokens, r.Usage.OutputTokens)
			out.InputTokens += r.Usage.InputTokens
			out.OutputTokens += r.Usage.OutputTokens
			out.CachedInputTokens += r.Usage.CachedInputTokens
			out.CacheWriteTokens += r.Usage.CacheWriteTokens
		} else {
			out.UnknownRuns++
		}
		child := r.ChildUsage
		live := r.LiveObservation != nil
		if live {
			child = &r.LiveObservation.ChildUsage
			total += child.Tokens
			out.Requests += child.UsageRequests
			out.MissingUsage += child.UsageMissing
		}
		observation := r.Observation
		if live {
			observation = r.LiveObservation
		}
		if observation != nil && len(observation.Children) > 0 {
			for _, session := range observation.Children {
				switch {
				case session.Closed:
					sessions.Closed++
				case observation.Stopped != "":
					sessions.Unknown++
				default:
					sessions.Open++
				}
			}
			out.SubagentSessions = &sessions
		}
		if child != nil && child.UsageKnown {
			childTokens += child.Tokens
			out.SubagentTokens = &childTokens
			if live || !r.Usage.Known {
				out.InputTokens += child.InputTokens
				out.OutputTokens += child.OutputTokens
				out.CachedInputTokens += child.CachedInputTokens
				out.CacheWriteTokens += child.CacheWriteTokens
			}
		}
		out.Known = out.Known || r.Usage.Known || total > 0
		out.TotalTokens += total
		if r.StartedAt.After(now.Add(-time.Hour)) && !r.StartedAt.After(now) {
			out.HourTokens += total
		}
	}
	return out
}
