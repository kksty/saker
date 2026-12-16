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

// evalStopLine is dispatch's live observer for one run's evaluator continuation
// loop. The loop itself runs inside the harness; Saker can only see its
// structured status events (eval_start / eval_end / eval_error) and the evidence
// the run has committed. This object turns those into the stop line:
//
//   - it feeds every parent-session event to the pure observer
//     (internal/evalstop), which counts cumulative eval rounds/tokens and target
//     access from HTTP flows;
//   - at each evaluator boundary it snapshots the run's acceptance evidence from
//     the ledger, so the observer judges the run's own progress, not arbitrary
//     facts;
//   - when the observer decides to stop, it records the decision on the run and
//     cancels the run with a structured cause, which settles the intent back to
//     pending and wakes the commander.
//
// The evidence read has one honest hole: a run declared through the legacy
// .saker/facts.jsonl channel is only registered at settlement, so it has no
// ledger rows while it runs. When that file grew during this run, the boundary
// is reported as unmeasured and never counts as a dry round; otherwise the stop
// line would cancel productive legacy runs for "no evidence".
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

// newEvalStopLine builds the observer for one dispatch. A run without an eval
// criterion has no evaluator loop, so it gets no stop line at all.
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
		// The numeric part of the intent's eval_rounds is a hard ceiling. The
		// harness may also report its own max_rounds; the observer takes the
		// lower of the two and counts cumulatively across rounds, so neither can
		// reset per round.
		MaxRounds: evalstop.ParseRoundLimit(in.EvalRounds),
	}
	line := &evalStopLine{
		srv: s, store: s.Store, intentID: in.ID, runID: runID, workDir: workDir,
		start: run.DeclarationStart,
	}
	line.observer = evalstop.New(policy, run.StartedAt)
	return line
}

// observe folds one event into the stop line. It is called from dispatch's event
// callback for parent-session events only: an evaluator loop belongs to the
// run's own turn, not to a subagent session.
func (l *evalStopLine) observe(ev executor.Event) {
	if l == nil || l.stopped {
		return
	}
	boundary := l.observer.ObserveEvent(ev)
	if boundary == nil {
		return
	}
	// Acceptance evidence is only judged at a verdict boundary; a start/error
	// boundary needs the budget counters the observer already holds. Reading the
	// ledger and stat-ing the legacy file on every status event would be work for
	// a value that is discarded.
	var evidence evalstop.Evidence
	var unmeasured bool
	if boundary.State == evalstop.StateEnd {
		evidence, unmeasured = l.evidence()
	}
	decision := l.observer.Judge(boundary, evidence, unmeasured)
	if !decision.Stop {
		return
	}
	// A stop the control plane already asked for (park, pause, operator stop,
	// retry, steer) reaches the harness as a cancelled turn context, and a turn
	// cancelled while the evaluator runs comes back as `eval_error:
	// context canceled`. That is the existing stop surfacing through the
	// evaluator, not a new stop line: recording it here would overwrite the real
	// cause on the run and the commander's reason on the direction. In the
	// 2026-12-04 r_3wx3agt case a mid-eval park became "评估失败：context canceled"
	// and settlement copied that reason into ParkReason.
	if l.srv.wasCanceled(l.runID) {
		return
	}
	l.stopped = true
	reason := l.srv.redactSecrets(decision.Reason)
	// Cancel first: a decision that did not stop this run must not be recorded as
	// its stop reason. The callback runs on dispatch's own goroutine, so the
	// journal is still open when this call returns.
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
	// The journal line makes the decision readable in a review package, which
	// does not ship the ledger. "Why did the evaluator loop end" is exactly the
	// question it has to answer.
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
	// The direction carries the reason too. It stays pending (the commander
	// decides retry/park/continue), but a pending row with a stop reason is what
	// later makes an explicit retry/continue legal and what automatic redispatch
	// and the scheduler must not walk past on their own. First stop decision
	// wins: a live stop (e.g. a park racing this boundary) has already stamped
	// the row, and settlement reads that stamp for ParkReason.
	if _, err := l.srv.Store.UpdateIntent(l.intentID, func(i *model.Intent) {
		if i.StoppedBy == "" && i.StoppedReason == "" {
			i.StoppedReason = reason
		}
	}); err != nil {
		log.Printf("run %s：记录评估停手原因到意图 %s 失败：%v", l.runID, l.intentID, err)
	}
}

// record returns the stop decision for settlement. It is nil unless the control
// plane ended the loop.
func (l *evalStopLine) record() *model.EvalStop {
	if l == nil {
		return nil
	}
	return l.recorded
}

// evidence reads this run's acceptance evidence from the ledger: the facts it
// declared, not notes and not other runs' rows. The second return says the
// boundary's evidence is incomplete because the legacy file channel has
// declarations the ledger has not registered yet.
//
// A citation counts as an original only when its evidence id resolves to a
// registered ledger row: pending evidence is not a registered original. A fact
// citing more than one id is left as written, so it cannot be turned into a
// single-original observation here.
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
					// A citation without a registered row is not an original.
					f.EvidenceIDs = nil
				}
			}
			out.AddFact(f, conditions...)
		}
	}
	return out, l.pendingFileDeclarations()
}

// pendingFileDeclarations reports that this run's legacy .saker/facts.jsonl grew
// since dispatch recorded the declaration boundary. Those lines are committed
// only by the finish settlement, so their evidence cannot be seen here.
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
