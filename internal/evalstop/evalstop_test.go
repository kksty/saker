package evalstop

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

func judge(t *testing.T, o *Observer, ev executor.Event, evidence Evidence, unmeasured bool) Decision {
	t.Helper()
	b := o.ObserveEvent(ev)
	if b == nil {
		t.Fatalf("event %+v did not produce an evaluator boundary", ev)
	}
	return o.Judge(b, evidence, unmeasured)
}

func feed(o *Observer, ev executor.Event) {
	if b := o.ObserveEvent(ev); b != nil {
		panic("a usage/traffic event produced an evaluator boundary")
	}
}

func fact(id, kind string) model.Fact {
	return model.Fact{ID: id, Kind: kind, ClaimForm: model.ClaimFormObservation, EvidenceIDs: []string{"e_" + id}}
}

func TestObservationWithoutRegisteredEvidenceIsNotAcceptanceProgress(t *testing.T) {
	o := New(Policy{DryRounds: 2}, time.Time{})
	empty := NewEvidence()
	bare := fact("f_bare", "vuln")
	bare.EvidenceIDs = nil
	noEvidence := NewEvidence()
	noEvidence.AddFact(bare)

	judge(t, o, startEvent(1, 0), empty, false)
	d := judge(t, o, endEvent(1, 0, false, ""), noEvidence, false)
	if d.Gain.Capabilities != 0 || d.DryRounds != 1 {
		t.Fatalf("an observation without a registered original counted as progress: %+v", d)
	}
	judge(t, o, startEvent(2, 0), empty, false)
	if d := judge(t, o, endEvent(2, 0, false, ""), noEvidence, false); !d.Stop || d.Cause != CauseNoProgress {
		t.Fatalf("two evidence-free rounds did not stop: %+v", d)
	}
}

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
	for _, want := range []string{"连续 2 轮没有新增验收证据", "交回指挥官"} {
		if !strings.Contains(d.Reason, want) {
			t.Fatalf("stop reason %q lacks %q", d.Reason, want)
		}
	}
	again := o.Judge(&Boundary{State: StateStart, Total: 3}, empty, false)
	if !again.Stop || again.Cause != CauseNoProgress {
		t.Fatalf("a stopped observer changed its decision: %+v", again)
	}
}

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

func TestNotesAreCluesNotAcceptanceEvidence(t *testing.T) {
	o := New(Policy{DryRounds: 2}, time.Time{})
	notes := NewEvidence()
	notes.AddFact(fact("f_note", "note"))
	judge(t, o, startEvent(1, 0), notes, false)
	judge(t, o, endEvent(1, 0, false, ""), notes, false)
	withdrawn := fact("f_gone", "vuln")
	now := time.Now()
	withdrawn.RetractedAt = &now
	notes.AddFact(withdrawn)
	d := judge(t, o, endEvent(2, 0, false, ""), notes, false)
	if !d.Stop || d.Cause != CauseNoProgress {
		t.Fatalf("notes and withdrawn rows counted as progress: %+v", d)
	}
}

func TestScopedNegativeObservationWithRegisteredOriginalIsProgress(t *testing.T) {
	o := New(Policy{DryRounds: 2}, time.Time{})
	empty := NewEvidence()
	denied := fact("f_denied", "note")
	denied.AppliesTo = &model.FactScope{Kind: model.ScopeEndpoint, Value: "/ybgfw/queryUserByStatusPage"}
	denied.Tags = []string{"result:denied"}
	denied.EvidenceIDs = []string{"e_empty_list"}

	judge(t, o, startEvent(1, 0), empty, false)
	d := judge(t, o, endEvent(1, 0, false, ""), denialEvidence(denied), false)
	if d.Stop || d.DryRounds != 0 || d.Gain.Coverage != 1 {
		t.Fatalf("scoped denial = %+v, want one coverage gain and no dry round", d)
	}
	judge(t, o, startEvent(2, 0), empty, false)
	if d := judge(t, o, endEvent(2, 0, false, ""), denialEvidence(denied), false); d.Gain.Coverage != 0 || d.DryRounds != 1 {
		t.Fatalf("repeated denial = %+v, want no gain and dry 1", d)
	}

	bare := fact("f_bare", "note")
	judge(t, o, startEvent(3, 0), empty, false)
	if d := judge(t, o, endEvent(3, 0, false, ""), denialEvidence(bare), false); !d.Stop || d.Cause != CauseNoProgress {
		t.Fatalf("bare clue = %+v, want the no-progress stop", d)
	}
}

func TestHypothesisAndUndeclaredFactsAreNotProgress(t *testing.T) {
	o := New(Policy{DryRounds: 2}, time.Time{})
	scope := &model.FactScope{Kind: model.ScopeEndpoint, Value: "/admin"}
	hypothesis := model.Fact{
		ID: "f_hyp", Kind: "vuln", ClaimForm: model.ClaimFormHypothesis,
		AppliesTo: scope, Tags: []string{model.ResultDenied}, EvidenceIDs: []string{"e_hyp"},
	}
	undeclared := model.Fact{
		ID: "f_undeclared", Kind: "host", Title: "10.0.0.5", EvidenceIDs: []string{"e_undeclared"},
	}
	evidence := NewEvidence()
	evidence.AddFact(hypothesis, "auth=anonymous")
	evidence.AddFact(undeclared)

	judge(t, o, startEvent(1, 0), NewEvidence(), false)
	d := judge(t, o, endEvent(1, 0, false, ""), evidence, false)
	if d.Gain.Total() != 0 || d.DryRounds != 1 {
		t.Fatalf("hypothesis/undeclared round = gain %+v dry %d, want no gain and dry 1", d.Gain, d.DryRounds)
	}
	judge(t, o, startEvent(2, 0), NewEvidence(), false)
	d = judge(t, o, endEvent(2, 0, false, ""), evidence, false)
	if !d.Stop || d.Cause != CauseNoProgress {
		t.Fatalf("two hypothesis-only rounds = %+v, want a no-progress stop", d)
	}
}

func TestPendingEvidenceIsNotARegisteredOriginal(t *testing.T) {
	o := New(Policy{DryRounds: 2}, time.Time{})
	pending := fact("f_pending", "note")
	pending.AppliesTo = &model.FactScope{Kind: model.ScopeEndpoint, Value: "/ybgfw/empty"}
	pending.Tags = []string{"result:denied"}
	pending.PendingEvidence = []string{"raw/empty-list.json"}
	pending.EvidenceIDs = nil
	evidence := NewEvidence()
	evidence.AddFact(pending)

	judge(t, o, startEvent(1, 0), NewEvidence(), false)
	d := judge(t, o, endEvent(1, 0, false, ""), evidence, false)
	if d.Gain.Total() != 0 || d.DryRounds != 1 {
		t.Fatalf("pending-original round = gain %+v dry %d, want no gain and dry 1", d.Gain, d.DryRounds)
	}
	judge(t, o, startEvent(2, 0), NewEvidence(), false)
	d = judge(t, o, endEvent(2, 0, false, ""), evidence, false)
	if !d.Stop || d.Cause != CauseNoProgress {
		t.Fatalf("two pending-original rounds = %+v, want a no-progress stop", d)
	}
}

func TestGeneralizationCountsOnlyWhenEnumerated(t *testing.T) {
	o := New(Policy{DryRounds: 2}, time.Time{})
	scope := &model.FactScope{Kind: model.ScopeEndpoint, Value: "/api/orders"}
	gen := model.Fact{
		ID: "f_gen", Kind: "vuln", ClaimForm: model.ClaimFormGeneralization,
		AppliesTo: scope, Tags: []string{model.ResultDenied}, EvidenceIDs: []string{"e_gen"},
	}
	oneCondition := NewEvidence()
	oneCondition.AddFact(gen, "auth=anonymous")
	judge(t, o, startEvent(1, 0), NewEvidence(), false)
	d := judge(t, o, endEvent(1, 0, false, ""), oneCondition, false)
	if d.Gain.Total() != 0 || d.DryRounds != 1 {
		t.Fatalf("one-condition generalization = gain %+v dry %d, want no gain and dry 1", d.Gain, d.DryRounds)
	}

	other := fact("f_obs", "note")
	other.AppliesTo = scope
	other.Tags = []string{model.ResultDenied}
	other.EvidenceIDs = []string{"e_obs"}
	twoConditions := NewEvidence()
	twoConditions.AddFact(gen, "auth=anonymous")
	twoConditions.AddFact(other, "auth=token")
	judge(t, o, startEvent(2, 0), NewEvidence(), false)
	d = judge(t, o, endEvent(2, 0, false, ""), twoConditions, false)
	if d.Stop || d.Gain.Coverage != 2 || d.Gain.Capabilities != 1 || d.DryRounds != 0 {
		t.Fatalf("enumerated generalization = %+v, want 2 coverage gains + 1 capability and no dry", d)
	}

	judge(t, o, startEvent(3, 0), NewEvidence(), false)
	d = judge(t, o, endEvent(3, 0, false, ""), twoConditions, false)
	if d.Gain.Total() != 0 || d.DryRounds != 1 {
		t.Fatalf("repeated enumeration = gain %+v dry %d, want no gain and dry 1", d.Gain, d.DryRounds)
	}
	judge(t, o, startEvent(4, 0), NewEvidence(), false)
	d = judge(t, o, endEvent(4, 0, false, ""), twoConditions, false)
	if !d.Stop || d.Cause != CauseNoProgress {
		t.Fatalf("second dry round after enumeration = %+v, want a no-progress stop", d)
	}
}

func TestUnjudgedEvalEndIsNotAFailedRound(t *testing.T) {
	o := New(Policy{DryRounds: 2, MaxRounds: 1}, time.Time{})
	unjudged := func(round int) executor.Event {
		return executor.Event{Kind: executor.KindStatus, State: StateEnd, EvalRound: round}
	}
	empty := NewEvidence()
	judge(t, o, startEvent(1, 0), empty, false)
	d := judge(t, o, unjudged(1), empty, false)
	if d.Stop {
		t.Fatalf("unjudged eval_end stopped at the ceiling: %+v", d)
	}
	if !d.Unjudged || d.UnjudgedRounds != 1 || d.DryRounds != 0 {
		t.Fatalf("unjudged boundary = %+v, want unjudged=1 and no dry round", d)
	}
	d = judge(t, o, startEvent(2, 0), empty, false)
	if !d.Stop || d.Cause != CauseBudget || d.RoundCap != 1 {
		t.Fatalf("start past cap after unjudged end = %+v, want a budget stop", d)
	}

	o = New(Policy{DryRounds: 2}, time.Time{})
	for round := 1; round <= 3; round++ {
		judge(t, o, startEvent(round, 0), empty, false)
		d = judge(t, o, unjudged(round), empty, false)
		if d.Stop || d.DryRounds != 0 || d.UnjudgedRounds != round {
			t.Fatalf("unjudged round %d = %+v, want no stop, dry 0, unjudged %d", round, d, round)
		}
	}
	judge(t, o, startEvent(4, 0), empty, false)
	d = judge(t, o, endEvent(4, 0, false, ""), empty, false)
	if d.Stop || d.DryRounds != 1 || d.UnjudgedRounds != 3 {
		t.Fatalf("first judged dry round = %+v, want dry 1 and the unjudged total kept", d)
	}
	judge(t, o, startEvent(5, 0), empty, false)
	d = judge(t, o, endEvent(5, 0, false, ""), empty, false)
	if !d.Stop || d.Cause != CauseNoProgress || d.DryRounds != 2 || d.UnjudgedRounds != 3 {
		t.Fatalf("second judged dry round = %+v, want a no-progress stop", d)
	}
}

func denialEvidence(f model.Fact) Evidence {
	e := NewEvidence()
	e.AddFact(f)
	return e
}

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

func TestEvaluatorErrorStopsImmediately(t *testing.T) {
	o := New(Policy{DryRounds: 2}, time.Time{})
	judge(t, o, startEvent(1, 20), NewEvidence(), false)
	d := judge(t, o, errorEvent(1, 20, "unmarshal verdict: unexpected end of JSON input"), NewEvidence(), false)
	if !d.Stop || d.Cause != CauseEvaluatorError {
		t.Fatalf("eval_error = %+v, want a terminal stop", d)
	}
	for _, want := range []string{"评估失败", "unmarshal verdict", "交回指挥官"} {
		if !strings.Contains(d.Reason, want) {
			t.Fatalf("eval_error reason %q lacks %q", d.Reason, want)
		}
	}
}

func TestPassingVerdictIsNotStopped(t *testing.T) {
	o := New(Policy{DryRounds: 2, MaxRounds: 1}, time.Time{})
	judge(t, o, startEvent(1, 20), NewEvidence(), false)
	d := judge(t, o, endEvent(1, 20, true, "验收满足"), NewEvidence(), false)
	if d.Stop {
		t.Fatalf("a passing round was stopped: %+v", d)
	}
}

func TestRoundCeilingIsCumulativeAndNotResetPerRound(t *testing.T) {
	o := New(Policy{MaxRounds: 3}, time.Time{})
	evidence := NewEvidence()
	for round := 1; round <= 2; round++ {
		evidence.AddFact(fact("f_round_"+string(rune('0'+round)), "vuln"))
		judge(t, o, startEvent(1, 20), evidence, false)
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

func TestStartBeyondCeilingStopsBeforeTheRound(t *testing.T) {
	o := New(Policy{MaxRounds: 1}, time.Time{})
	empty := NewEvidence()
	judge(t, o, startEvent(1, 20), empty, false)
	d := judge(t, o, startEvent(2, 20), empty, false)
	if !d.Stop || d.Cause != CauseBudget {
		t.Fatalf("a round beyond the ceiling = %+v, want a budget stop", d)
	}
}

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

func TestAccessKindIsCapabilityAndServiceScopeIsAHostSelector(t *testing.T) {
	access := fact("f_access", "access")
	evidence := NewEvidence()
	evidence.AddFact(access)
	evidence.seal()
	if len(evidence.capabilities) != 1 || len(evidence.facts) != 0 {
		t.Fatalf("access kind was not counted as a capability: %+v", evidence)
	}

	service := fact("f_service", "service")
	service.EntityRef = "host:10.0.0.5"
	service.AppliesTo = &model.FactScope{Kind: model.ScopeService, Value: "22"}
	service.Tags = []string{model.ResultDenied}
	scope, ok := coverageScope(service)
	if !ok || scope.host != "10.0.0.5" || scope.kind != model.ScopeService || scope.value != "22" {
		t.Fatalf("service scope = %+v ok=%v, want a host-scoped service selector", scope, ok)
	}
	if scope.label() != "service:22" || scope.enumKey() != "10.0.0.5\x00service:22" {
		t.Fatalf("service scope label/key = %q/%q", scope.label(), scope.enumKey())
	}
	noHost := fact("f_no_host", "service")
	noHost.AppliesTo = &model.FactScope{Kind: model.ScopeService, Value: "22"}
	if _, ok := coverageScope(noHost); ok {
		t.Fatal("service scope without a host entity_ref was accepted as coverage")
	}

	dedicated := NewEvidence()
	dedicated.AddFact(service)
	dedicated.seal()
	if len(dedicated.coverage) != 1 || len(dedicated.access) != 1 {
		t.Fatalf("service coverage/access = %d/%d, want 1/1", len(dedicated.coverage), len(dedicated.access))
	}
	empty := NewEvidence()
	empty.seal()
	gain := empty.gain(&dedicated)
	if gain.Coverage != 1 || gain.Access != 1 || gain.Capabilities != 0 || gain.Facts != 0 {
		t.Fatalf("service gain = %+v, want one coverage and one access", gain)
	}
}
