package evalstop

// The stop line's failure (tsbench b-02, 2026-12): three executor runs spent
// ~196M tokens and ~3h in an evaluator loop whose only reason to continue was
// "there are still untried branches" — always true for an enumerating task. The
// intent's eval_rounds said "最多 4/8/10 轮" and the run journal said
// "第1/20轮"; the number never acted as a ceiling. One evaluator call then
// failed with eval_error and the run stayed in "evaluating" with no terminal.
// These tests pin the pure decision rules the control plane uses to end that
// loop: acceptance progress (not just any fact, never a note), a cumulative
// round/token/wall-clock budget that a new round cannot reset, and eval_error as
// a terminal stop.

import (
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/aop/traffic"
	"github.com/kksty/saker/internal/executor"
	"github.com/kksty/saker/internal/model"
)

func passValue(v bool) *bool { return &v }

func startEvent(round, maxRounds int) executor.Event {
	return executor.Event{Kind: executor.KindStatus, State: StateStart, EvalRound: round, EvalMaxRounds: maxRounds}
}

func endEvent(round, maxRounds int, pass bool, reason string) executor.Event {
	return executor.Event{
		Kind: executor.KindStatus, State: StateEnd, EvalRound: round, EvalMaxRounds: maxRounds,
		EvalPass: passValue(pass), EvalReason: reason,
	}
}

func errorEvent(round, maxRounds int, failure string) executor.Event {
	return executor.Event{
		Kind: executor.KindStatus, State: StateError, EvalRound: round, EvalMaxRounds: maxRounds,
		EvalError: failure,
	}
}

func flowEvent(rawURL string) executor.Event {
	return executor.Event{Kind: "http", NativeFlow: &traffic.Flow{Request: &traffic.HttpRequest{Url: rawURL}}}
}

// judge feeds one event and judges the boundary it carries.
func judge(t *testing.T, o *Observer, ev executor.Event, evidence Evidence, unmeasured bool) Decision {
	t.Helper()
	b := o.ObserveEvent(ev)
	if b == nil {
		t.Fatalf("event %+v did not produce an evaluator boundary", ev)
	}
	return o.Judge(b, evidence, unmeasured)
}

// feed folds a non-boundary event (usage, traffic) into the cumulative counters.
func feed(o *Observer, ev executor.Event) {
	if b := o.ObserveEvent(ev); b != nil {
		panic("a usage/traffic event produced an evaluator boundary")
	}
}

func fact(id, kind string) model.Fact { return model.Fact{ID: id, Kind: kind} }

// The eval_rounds spec is prose. Only the number that names rounds is a hard
// ceiling; several stated numbers resolve to the largest stated ceiling, and a
// spec without a number means "no ceiling" instead of a guessed default.
func TestParseRoundLimit(t *testing.T) {
	for _, tc := range []struct {
		spec string
		want int
	}{
		{"", 0},
		{"   ", 0},
		{"3", 3},
		{"最多 3 轮", 3},
		{"还有明确没试的路才继续；最多 3 轮", 3},
		{"  最多 3 轮  ", 3},
		{"4/8/10 轮", 10},
		{"最多 4/8/10 轮", 10},
		{"十轮以内", 10},
		{"三十轮", 30},
		{"第二轮再看，最多 5 轮", 5},
		{"不限轮数", 0},
		{"0 轮", 0},
		{"轮数自己定", 0},
		{"最多 1001 轮", 0}, // not a pacing spec; treated as "no number", not a cap of 1001
	} {
		if got := ParseRoundLimit(tc.spec); got != tc.want {
			t.Errorf("ParseRoundLimit(%q) = %d, want %d", tc.spec, got, tc.want)
		}
	}
}

// Two consecutive judged rounds with no new acceptance evidence stop the loop.
// A single dry round is normal and must not stop it.
func TestNoProgressStopsAfterKJudgedRounds(t *testing.T) {
	o := New(Policy{DryRounds: 2}, time.Time{})
	empty := NewEvidence()
	if d := judge(t, o, startEvent(1, 20), empty, false); d.Stop {
		t.Fatalf("the first round stopped before it was judged: %+v", d)
	}
	if d := judge(t, o, endEvent(1, 20, false, "仍有明确未试支路"), empty, false); d.Stop || d.DryRounds != 1 {
		t.Fatalf("one dry round = %+v, want no stop with dry=1", d)
	}
	if d := judge(t, o, startEvent(2, 20), empty, false); d.Stop {
		t.Fatalf("round 2 stopped at its start: %+v", d)
	}
	d := judge(t, o, endEvent(2, 20, false, "仍有明确未试支路"), empty, false)
	if !d.Stop || d.Cause != CauseNoProgress {
		t.Fatalf("second consecutive dry round = %+v, want a no-progress stop", d)
	}
	if d.Rounds != 2 || d.DryRounds != 2 {
		t.Fatalf("stop counters = rounds %d dry %d, want 2/2", d.Rounds, d.DryRounds)
	}
	for _, want := range []string{"连续 2 轮没有新增验收证据", "停止续轮", "由读它的人判断"} {
		if !strings.Contains(d.Reason, want) {
			t.Fatalf("stop reason %q lacks %q", d.Reason, want)
		}
	}
	// A stopped observer keeps returning the same decision; the caller cancels
	// one run, not one run per later event.
	again := o.Judge(&Boundary{State: StateStart, Total: 3}, empty, false)
	if !again.Stop || again.Cause != CauseNoProgress {
		t.Fatalf("a stopped observer changed its decision: %+v", again)
	}
}

// New acceptance evidence resets the dry counter, so a run that keeps producing
// findings is never cut by the progress rule.
func TestAcceptanceEvidenceResetsDryCounter(t *testing.T) {
	o := New(Policy{DryRounds: 2}, time.Time{})
	empty := NewEvidence()
	withFact := NewEvidence()
	withFact.AddFact(fact("f_1", "vuln"))

	judge(t, o, startEvent(1, 0), empty, false)
	if d := judge(t, o, endEvent(1, 0, false, ""), empty, false); d.DryRounds != 1 {
		t.Fatalf("dry = %d, want 1", d.DryRounds)
	}
	judge(t, o, startEvent(2, 0), empty, false)
	d := judge(t, o, endEvent(2, 0, false, ""), withFact, false)
	if d.Stop || d.DryRounds != 0 || d.Gain.Capabilities != 1 {
		t.Fatalf("new capability = %+v, want dry reset with one capability gain", d)
	}
	judge(t, o, startEvent(3, 0), empty, false)
	if d := judge(t, o, endEvent(3, 0, false, ""), withFact, false); d.Stop || d.DryRounds != 1 {
		t.Fatalf("redacted/repeated evidence = %+v, want dry 1 and no stop", d)
	}
	judge(t, o, startEvent(4, 0), empty, false)
	if d := judge(t, o, endEvent(4, 0, false, ""), withFact, false); !d.Stop || d.Cause != CauseNoProgress {
		t.Fatalf("two dry rounds after the gain = %+v, want a no-progress stop", d)
	}
}

// A post-round note is a clue or a blocking note, not acceptance evidence: the
// b-02 loop wrote one every round and the evaluator kept calling that progress.
func TestNotesAreCluesNotAcceptanceEvidence(t *testing.T) {
	o := New(Policy{DryRounds: 2}, time.Time{})
	notes := NewEvidence()
	notes.AddFact(fact("f_note", "note"))
	judge(t, o, startEvent(1, 0), notes, false)
	judge(t, o, endEvent(1, 0, false, ""), notes, false)
	// A withdrawn conclusion is not evidence either, even when it has a
	// conclusion kind.
	withdrawn := fact("f_gone", "vuln")
	now := time.Now()
	withdrawn.RetractedAt = &now
	notes.AddFact(withdrawn)
	d := judge(t, o, endEvent(2, 0, false, ""), notes, false)
	if !d.Stop || d.Cause != CauseNoProgress {
		t.Fatalf("notes and withdrawn rows counted as progress: %+v", d)
	}
}

// A scoped negative observation is information gain. The ybgfw run only produced
// "this route, under this condition, is empty/denied" results; the old rule
// counted only new facts, so a run that mapped negative space looked dry and the
// evaluator loop cut it (and the 503 routes were re-probed across intents).
// The key is selector×condition×result, so re-probing the same pair is still dry.
func TestScopedNegativeNoteWithOriginalIsProgress(t *testing.T) {
	o := New(Policy{DryRounds: 2}, time.Time{})
	empty := NewEvidence()
	denied := fact("f_denied", "note")
	denied.AppliesTo = &model.FactScope{Kind: model.ScopeEndpoint, Value: "/ybgfw/queryUserByStatusPage"}
	denied.Tags = []string{"result:denied"}
	denied.PendingEvidence = []string{"raw/empty-list.json"} // named original, not yet settled

	judge(t, o, startEvent(1, 0), empty, false)
	d := judge(t, o, endEvent(1, 0, false, ""), denialEvidence(denied), false)
	if d.Stop || d.DryRounds != 0 || d.Gain.Coverage != 1 {
		t.Fatalf("scoped denial = %+v, want one coverage gain and no dry round", d)
	}
	// The same selector/condition/result re-read is not a second piece of
	// progress: repeating a probe must not keep the loop alive.
	judge(t, o, startEvent(2, 0), empty, false)
	if d := judge(t, o, endEvent(2, 0, false, ""), denialEvidence(denied), false); d.Gain.Coverage != 0 || d.DryRounds != 1 {
		t.Fatalf("repeated denial = %+v, want no gain and dry 1", d)
	}

	// A clue without a scope, a result or an original is still not progress.
	bare := fact("f_bare", "note")
	judge(t, o, startEvent(3, 0), empty, false)
	if d := judge(t, o, endEvent(3, 0, false, ""), denialEvidence(bare), false); !d.Stop || d.Cause != CauseNoProgress {
		t.Fatalf("bare clue = %+v, want the no-progress stop", d)
	}
}

func denialEvidence(f model.Fact) Evidence {
	e := NewEvidence()
	e.AddFact(f)
	return e
}

// A new target access counts even before a ledger fact names it: the run's own
// HTTP observations are acceptance evidence of a new target. Re-probing the same
// service is not.
func TestTargetAccessFromFlowEventsIsProgress(t *testing.T) {
	o := New(Policy{DryRounds: 2}, time.Time{})
	empty := NewEvidence()
	feed(o, flowEvent("https://10.0.0.5:8443/login"))
	judge(t, o, startEvent(1, 0), empty, false)
	d := judge(t, o, endEvent(1, 0, false, ""), empty, false)
	if d.Stop || d.Gain.Access != 1 || d.DryRounds != 0 {
		t.Fatalf("first target access = %+v, want one access gain and no dry round", d)
	}
	feed(o, flowEvent("https://10.0.0.5:8443/admin"))
	judge(t, o, startEvent(2, 0), empty, false)
	d = judge(t, o, endEvent(2, 0, false, ""), empty, false)
	if d.Stop || d.Gain.Access != 0 || d.DryRounds != 1 {
		t.Fatalf("same service re-probed = %+v, want no access gain and dry 1", d)
	}
	feed(o, flowEvent("http://10.0.0.6/"))
	judge(t, o, startEvent(3, 0), empty, false)
	d = judge(t, o, endEvent(3, 0, false, ""), empty, false)
	if d.Stop || d.Gain.Access != 1 || d.DryRounds != 0 {
		t.Fatalf("new host = %+v, want an access gain that resets dry", d)
	}
}

// eval_error is terminal: the round cannot be judged, so the loop must settle.
// In b-02 this event left the run in "evaluating" with no terminal.
func TestEvaluatorErrorStopsImmediately(t *testing.T) {
	o := New(Policy{DryRounds: 2}, time.Time{})
	judge(t, o, startEvent(1, 20), NewEvidence(), false)
	d := judge(t, o, errorEvent(1, 20, "unmarshal verdict: unexpected end of JSON input"), NewEvidence(), false)
	if !d.Stop || d.Cause != CauseEvaluatorError {
		t.Fatalf("eval_error = %+v, want a terminal stop", d)
	}
	for _, want := range []string{"评估失败", "unmarshal verdict", "停止续轮", "由读它的人判断"} {
		if !strings.Contains(d.Reason, want) {
			t.Fatalf("eval_error reason %q lacks %q", d.Reason, want)
		}
	}
}

// A passing verdict ends the turn on its own; the stop line must not cancel a
// run the evaluator just accepted.
func TestPassingVerdictIsNotStopped(t *testing.T) {
	o := New(Policy{DryRounds: 2, MaxRounds: 1}, time.Time{})
	judge(t, o, startEvent(1, 20), NewEvidence(), false)
	d := judge(t, o, endEvent(1, 20, true, "验收满足"), NewEvidence(), false)
	if d.Stop {
		t.Fatalf("a passing round was stopped: %+v", d)
	}
}

// The eval_rounds number is a hard ceiling, and it is cumulative: a harness that
// reports "第1/20轮" or restarts its own numbering at 1 on every round cannot
// reset the control plane's count.
func TestRoundCeilingIsCumulativeAndNotResetPerRound(t *testing.T) {
	o := New(Policy{MaxRounds: 3}, time.Time{})
	// New evidence every round keeps the progress rule quiet; only the ceiling
	// may stop this loop.
	evidence := NewEvidence()
	for round := 1; round <= 2; round++ {
		evidence.AddFact(fact("f_round_"+string(rune('0'+round)), "vuln"))
		judge(t, o, startEvent(1, 20), evidence, false) // harness numbering restarts at 1
		if d := judge(t, o, endEvent(1, 20, false, ""), evidence, false); d.Stop {
			t.Fatalf("round %d stopped before the ceiling: %+v", round, d)
		}
	}
	evidence.AddFact(fact("f_round_3", "vuln"))
	judge(t, o, startEvent(1, 20), evidence, false)
	d := judge(t, o, endEvent(1, 20, false, ""), evidence, false)
	if !d.Stop || d.Cause != CauseBudget {
		t.Fatalf("third judged round = %+v, want a cumulative budget stop", d)
	}
	if d.Rounds != 3 || d.RoundCap != 3 {
		t.Fatalf("budget counters = rounds %d cap %d, want 3/3", d.Rounds, d.RoundCap)
	}
	if !strings.Contains(d.Reason, "上限 3 轮") {
		t.Fatalf("budget reason %q lacks the ceiling", d.Reason)
	}
}

// A harness that starts one more round than the ceiling must be stopped before
// that round works, even when it never emits eval_end.
func TestStartBeyondCeilingStopsBeforeTheRound(t *testing.T) {
	o := New(Policy{MaxRounds: 1}, time.Time{})
	empty := NewEvidence()
	judge(t, o, startEvent(1, 20), empty, false)
	d := judge(t, o, startEvent(2, 20), empty, false)
	if !d.Stop || d.Cause != CauseBudget {
		t.Fatalf("a round beyond the ceiling = %+v, want a budget stop", d)
	}
}

// The harness reports its own max_rounds. It is a second ceiling, cumulative in
// the same way, so a run without an eval_rounds number is still bounded.
func TestHarnessMaxRoundsIsACumulativeCeiling(t *testing.T) {
	o := New(Policy{}, time.Time{})
	empty := NewEvidence()
	judge(t, o, startEvent(1, 2), empty, false)
	if d := judge(t, o, endEvent(1, 2, false, ""), empty, false); d.Stop {
		t.Fatalf("round 1 of 2 stopped: %+v", d)
	}
	judge(t, o, startEvent(2, 2), empty, false)
	d := judge(t, o, endEvent(2, 2, false, ""), empty, false)
	if !d.Stop || d.Cause != CauseBudget || d.RoundCap != 2 {
		t.Fatalf("round 2 of 2 = %+v, want the harness ceiling to stop it", d)
	}
}

// A legacy run declares through .saker/facts.jsonl, which the ledger only
// registers at settlement. Its progress is unmeasurable while it runs, so such
// a boundary must not count as dry — otherwise the stop line would cancel
// productive old-prompt runs.
func TestUnmeasuredRoundIsNotDry(t *testing.T) {
	o := New(Policy{DryRounds: 2}, time.Time{})
	empty := NewEvidence()
	for round := 1; round <= 3; round++ {
		judge(t, o, startEvent(round, 0), empty, false)
		d := judge(t, o, endEvent(round, 0, false, ""), empty, true)
		if d.Stop {
			t.Fatalf("unmeasured round %d counted as dry: %+v", round, d)
		}
		if d.UnmeasuredRounds != round {
			t.Fatalf("unmeasured rounds = %d, want %d", d.UnmeasuredRounds, round)
		}
	}
	judge(t, o, startEvent(4, 0), empty, false)
	if d := judge(t, o, endEvent(4, 0, false, ""), empty, false); d.Stop || d.DryRounds != 1 {
		t.Fatalf("first measured dry round = %+v, want dry 1", d)
	}
	judge(t, o, startEvent(5, 0), empty, false)
	d := judge(t, o, endEvent(5, 0, false, ""), empty, false)
	if !d.Stop || d.Cause != CauseNoProgress || d.UnmeasuredRounds != 3 {
		t.Fatalf("second measured dry round = %+v, want a stop that keeps the unmeasured count", d)
	}
}

// The wall-clock budget is measured from run start and never reset by a new
// round.
func TestCumulativeWallClockBudget(t *testing.T) {
	started := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	o := New(Policy{DryRounds: 2, MaxElapsed: 10 * time.Minute}, started)
	empty := NewEvidence()
	at := func(d time.Duration) executor.Event {
		ev := startEvent(1, 0)
		ev.At = started.Add(d)
		return ev
	}
	end := func(d time.Duration) executor.Event {
		ev := endEvent(1, 0, false, "")
		ev.At = started.Add(d)
		return ev
	}
	judge(t, o, at(time.Minute), empty, false)
	if d := judge(t, o, end(5*time.Minute), empty, false); d.Stop {
		t.Fatalf("stopped before the wall-clock budget: %+v", d)
	}
	judge(t, o, at(9*time.Minute), empty, false)
	d := judge(t, o, end(11*time.Minute), empty, false)
	if !d.Stop || d.Cause != CauseBudget {
		t.Fatalf("elapsed past the budget = %+v, want a budget stop", d)
	}
	if !strings.Contains(d.Reason, "墙钟预算") {
		t.Fatalf("wall-clock reason %q lacks the budget", d.Reason)
	}
}

// The token budget is cumulative across rounds: the harness's per-round usage
// reporting cannot reset it.
func TestCumulativeTokenBudget(t *testing.T) {
	o := New(Policy{DryRounds: 2, MaxTokens: 100}, time.Time{})
	empty := NewEvidence()
	feed(o, executor.Event{Kind: executor.KindUsage, Tokens: 60})
	judge(t, o, startEvent(1, 0), empty, false)
	if d := judge(t, o, endEvent(1, 0, false, ""), empty, false); d.Stop {
		t.Fatalf("60 tokens stopped a 100-token budget: %+v", d)
	}
	feed(o, executor.Event{Kind: executor.KindUsage, Tokens: 50})
	judge(t, o, startEvent(2, 0), empty, false)
	d := judge(t, o, endEvent(2, 0, false, ""), empty, false)
	if !d.Stop || d.Cause != CauseBudget || d.Tokens != 110 {
		t.Fatalf("110 cumulative tokens = %+v, want a budget stop at 110", d)
	}
	if !strings.Contains(d.Reason, "token 预算") {
		t.Fatalf("token reason %q lacks the budget", d.Reason)
	}
}
