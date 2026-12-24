package api

import (
	"strings"

	"github.com/kksty/saker/internal/model"
)

func (s *Server) continuationHistoryTokens(intentID, runID string) int {
	if intentID == "" || runID == "" {
		return 0
	}
	if run, ok := s.Store.GetRun(runID); ok {
		if run.FinalContextTokens > 0 {
			return run.FinalContextTokens
		}
		if run.ContextTokens > 0 {
			return run.ContextTokens
		}
	}
	return 0
}

func (s *Server) commanderHistoryTokens(currentRunID string) int {
	runs := s.Store.Runs()
	for i := len(runs) - 1; i >= 0; i-- {
		r := runs[i]
		if r.ID == currentRunID || r.Purpose != "commander" {
			continue
		}
		if r.FinalContextTokens > 0 {
			return r.FinalContextTokens
		}
		if r.ContextTokens > 0 {
			return r.ContextTokens
		}
	}
	return 0
}

func runeLen(s string) int { return len([]rune(s)) }

func (s *Server) noteContextSlimRetry(runID, text string) {
	text = strings.TrimSpace(text)
	if runID == "" || text == "" {
		return
	}
	_, _ = s.Store.UpdateRun(runID, func(r *model.Run) { appendRunWarning(r, text) })
}
