package api

// Session-health signals for live executor runs.
//
// The executor's context window is configured (1M), and the 85% handoff line
// belongs to the commander, so a worker run has no context-pressure signal of
// its own. The two typed facts a worker does emit are the ones the harness
// cannot fake: a completed context compaction (lossy memory) and an eval_end
// verdict (the evaluator accepted or asked for another round). This file turns
// those events into the counters the board pulse and the commander's round
// input read.
//
// It records, it does not decide: crossing a threshold sets
// handoff_recommended on the run, and nothing here stops a run, cancels a turn
// or rotates a session.

import (
	"log"
	"strings"
	"time"

	"github.com/kksty/saker/internal/executor"
	"github.com/kksty/saker/internal/model"
)

// seedSessionHealth carries the counters of the run being continued into its
// successor. Compaction and acceptance are session properties: the same harness
// session is still doing the work, and a run boundary does not restore the
// memory the compaction discarded. A fresh session (continuedFrom == "") starts
// at zero, which is the handoff/first-dispatch case by design.
func (s *Server) seedSessionHealth(run *model.Run, continuedFrom string) {
	if run == nil || continuedFrom == "" || s.Store == nil {
		return
	}
	prev, ok := s.Store.GetRun(continuedFrom)
	if !ok {
		return
	}
	run.Compactions = prev.Compactions
	run.LastCompactionAt = prev.LastCompactionAt
	run.LastAcceptanceAt = prev.LastAcceptanceAt
	run.DryEvalRounds = prev.DryEvalRounds
	run.HandoffRecommended = prev.HandoffRecommended
	run.HandoffReasons = append([]string(nil), prev.HandoffReasons...)
}

// noteRunSessionHealth records one harness status event's contribution to the
// run's session health. It is called from the dispatch event callback, before
// settlement, so the board can show the signal while the run is still working.
//
// Child-session events are skipped: a subagent's compaction or eval belongs to
// the child session, not to the run that spawned it.
func (s *Server) noteRunSessionHealth(runID string, ev executor.Event) {
	if s.Store == nil || ev.Kind != executor.KindStatus || strings.TrimSpace(ev.ParentSessionID) != "" {
		return
	}
	at := ev.At
	if at.IsZero() {
		at = time.Now()
	}
	switch {
	case ev.Compact != nil && ev.Compact.Error == "":
		// The typed detail with no error is the completed boundary. A
		// compact_start carries no detail and a compact_error carries an error,
		// so neither counts as a compaction that happened.
		run, err := s.Store.NoteCompaction(runID, at)
		if err != nil {
			log.Printf("run %s：记录上下文压缩失败：%v", runID, err)
			return
		}
		if run.Compactions >= model.HandoffCompactions {
			s.recommendHandoff(runID, model.HandoffReasonCompactions)
		}
	case ev.EvalPass != nil:
		// Only eval_end carries a verdict; AOP decoding turns an omitted proto3
		// false into an explicit failed verdict, so a judged round always lands
		// here and eval_start / eval_error never do.
		run, err := s.Store.NoteAcceptance(runID, at, *ev.EvalPass)
		if err != nil {
			log.Printf("run %s：记录验收结论失败：%v", runID, err)
			return
		}
		if run.DryEvalRounds >= model.HandoffDryEvalRounds {
			s.recommendHandoff(runID, model.HandoffReasonDryEvalRounds)
		}
	}
}

// recommendHandoff persists the deterministic trigger. The executor owns the
// decision; recording the recommendation is what makes it visible after the
// event has scrolled out of the pulse.
func (s *Server) recommendHandoff(runID, reason string) {
	if _, err := s.Store.RecommendHandoff(runID, reason); err != nil {
		log.Printf("run %s：记录交接建议失败（%s）：%v", runID, reason, err)
	}
}
