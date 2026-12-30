package api

import (
	"log"
	"strings"
	"time"

	"github.com/kksty/saker/internal/executor"
	"github.com/kksty/saker/internal/model"
)

func (s *Server) seedSessionHealth(run *model.Run, continuedFrom string) {
	if run == nil || continuedFrom == "" || s.Store == nil {
		return
	}
	prev, ok := s.Store.GetRun(continuedFrom)
	if !ok {
		return
	}
	run.Compactions = prev.Compactions
	run.CompactionUnknown = prev.CompactionUnknown
	run.LastCompactionAt = prev.LastCompactionAt
	run.LastAcceptanceAt = prev.LastAcceptanceAt
	run.DryEvalRounds = prev.DryEvalRounds
	run.HandoffRecommended = prev.HandoffRecommended
	run.HandoffReasons = append([]string(nil), prev.HandoffReasons...)
}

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
		run, err := s.Store.NoteCompaction(runID, at)
		if err != nil {
			log.Printf("run %s：记录上下文压缩失败：%v", runID, err)
			return
		}
		if run.Purpose != "commander" && run.Compactions >= model.HandoffCompactions {
			s.recommendHandoff(runID, model.HandoffReasonCompactions)
		}
	case (ev.Compact != nil && ev.Compact.Error != "") || executor.IsCompactionState(ev.State):
		if err := s.Store.NoteCompactionUnknown(runID); err != nil {
			log.Printf("run %s：记录压缩未知状态失败：%v", runID, err)
		}
	case ev.EvalPass != nil:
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

func (s *Server) recommendHandoff(runID, reason string) {
	if _, err := s.Store.RecommendHandoff(runID, reason); err != nil {
		log.Printf("run %s：记录交接建议失败（%s）：%v", runID, reason, err)
	}
}
