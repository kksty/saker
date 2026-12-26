package api

import (
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/kksty/saker/internal/evalstop"
	"github.com/kksty/saker/internal/executor"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

type evalStopLine struct {
	srv      *Server
	store    *store.Store
	intentID string
	runID    string
	workDir  string
	start    *int64
	observer *evalstop.Observer
	recorded *model.EvalStop
	stopped  bool
}

func (s *Server) newEvalStopLine(in model.Intent, runID, workDir string) *evalStopLine {
	if s == nil || s.Store == nil || strings.TrimSpace(in.Eval) == "" {
		return nil
	}
	run, ok := s.Store.GetRun(runID)
	if !ok {
		return nil
	}
	policy := evalstop.Policy{
		DryRounds: evalstop.DefaultDryRounds,
	}
	line := &evalStopLine{
		srv: s, store: s.Store, intentID: in.ID, runID: runID, workDir: workDir,
		start: run.DeclarationStart,
	}
	line.observer = evalstop.New(policy, run.StartedAt)
	return line
}

func (l *evalStopLine) observe(ev executor.Event) {
	if l == nil || l.stopped {
		return
	}
	boundary := l.observer.ObserveEvent(ev)
	if boundary == nil {
		return
	}
	var evidence evalstop.Evidence
	var unmeasured bool
	if boundary.State == evalstop.StateEnd {
		evidence, unmeasured = l.evidence()
	}
	decision := l.observer.Judge(boundary, evidence, unmeasured)
	if !decision.Stop {
		return
	}
	if l.srv.wasCanceled(l.runID) {
		return
	}
	l.stopped = true
	reason := l.srv.redactSecrets(decision.Reason)
	if err := l.srv.CancelRunWithCause(l.runID, decision.Cause, reason); err != nil {
		log.Printf("run %s：评估停手后取消失败：%v", l.runID, err)
		return
	}
	now := time.Now()
	l.recorded = &model.EvalStop{
		Cause:            decision.Cause,
		Reason:           reason,
		Rounds:           decision.Rounds,
		DryRounds:        decision.DryRounds,
		RoundCap:         decision.RoundCap,
		Tokens:           decision.Tokens,
		ElapsedMs:        decision.Elapsed.Milliseconds(),
		UnmeasuredRounds: decision.UnmeasuredRounds,
		UnjudgedRounds:   decision.UnjudgedRounds,
		At:               now,
	}
	l.srv.appendEventLogged(l.runID, "eval_stop", map[string]any{
		"kind": "eval_stop", "at": now, "run_id": l.runID,
		"cause": decision.Cause, "reason": reason,
		"rounds": decision.Rounds, "dry_rounds": decision.DryRounds,
		"round_cap": decision.RoundCap, "tokens": decision.Tokens,
		"elapsed_ms":        decision.Elapsed.Milliseconds(),
		"unmeasured_rounds": decision.UnmeasuredRounds,
		"unjudged_rounds":   decision.UnjudgedRounds,
	})
	log.Printf("run %s：%s", l.runID, reason)
	if _, err := l.srv.Store.UpdateIntent(l.intentID, func(i *model.Intent) {
		if i.StoppedBy == "" && i.StoppedReason == "" {
			i.StoppedReason = reason
		}
	}); err != nil {
		log.Printf("run %s：记录评估停手原因到意图 %s 失败：%v", l.runID, l.intentID, err)
	}
}

func (l *evalStopLine) observeChild(ev executor.Event) {
	if l == nil || l.stopped || ev.Kind == executor.KindStatus {
		return
	}
	l.observer.ObserveEvent(ev)
}

func (l *evalStopLine) record() *model.EvalStop {
	if l == nil {
		return nil
	}
	return l.recorded
}

func (l *evalStopLine) evidence() (evalstop.Evidence, bool) {
	out := evalstop.NewEvidence()
	if l.store != nil {
		for _, f := range l.store.RunFacts(l.runID) {
			var conditions []string
			if len(f.EvidenceIDs) == 1 {
				if ev, ok := l.store.EvidenceByID(f.EvidenceIDs[0]); ok {
					if label := ev.Conditions.Label(); label != "" {
						conditions = append(conditions, label)
					}
				} else {
					f.EvidenceIDs = nil
				}
			}
			out.AddFact(f, conditions...)
		}
	}
	return out, l.pendingFileDeclarations()
}

func (l *evalStopLine) pendingFileDeclarations() bool {
	if l.start == nil || strings.TrimSpace(l.workDir) == "" {
		return false
	}
	info, err := os.Stat(filepath.Join(l.workDir, ".saker", "facts.jsonl"))
	if err != nil {
		return false
	}
	return info.Size() > *l.start
}
