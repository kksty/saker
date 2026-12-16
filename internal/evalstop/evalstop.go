// Package evalstop is the control plane's stop line for the harness evaluator's
// continuation loop.
//
// The evaluator itself lives in the harness, not in this repository: after the
// executor stops, the harness judges the intent against its acceptance text and,
// on a failed verdict, may continue the same turn with another round. Its reason
// for continuing is "there are still untried branches", which is always true for
// an enumerating task. The 2026-12 tsbench b-02 run showed the cost: three
// executor runs, ~196M tokens, ~3h, and the run journal repeated
// `eval_start 第1/20轮` / `第2/20轮`, while the intent's eval_rounds said
// "最多 4/8/10 轮" and was never enforced as a ceiling. One evaluator call also
// failed with `eval_error` and the run stayed in "evaluating" with no terminal.
//
// This package does not replace the evaluator's judgement. It observes the
// structured status events (eval_start / eval_end / eval_error), counts the
// acceptance evidence the run has actually added, and tells the caller when the
// continuation must end:
//
//   - no progress: DryRounds consecutive judged rounds added no acceptance
//     evidence. Acceptance evidence is a new explicitly declared observation
//     (a non-note fact, capability or target access) under this run's intent,
//     or a coverage observation with a recorded scope, result and one
//     registered original. Hypothesis and undeclared forms never count, and
//     pending evidence is not a registered original; a note is progress only as
//     such a coverage observation, never by kind;
//   - budget: the cumulative number of eval rounds reached the intent's
//     eval_rounds number (a hard ceiling, cumulative across rounds) or the
//     cumulative wall-clock/token budget was used up. The counters are never
//     reset when the harness starts a new round;
//   - evaluator error: eval_error means the round cannot be judged, so the run
//     must settle instead of reading as "still evaluating" forever.
//
// What the acceptance text means for a given fact stays with the evaluator and
// the commander: Saker cannot parse prose acceptance, so its operational
// definition is "ledger evidence this run produced under this intent", plus the
// target access observed on its own event stream. The boundary is stated in the
// stop reason and in docs/01 §4.
package evalstop

import (
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/kksty/saker/internal/executor"
	"github.com/kksty/saker/internal/model"
)

// Evaluator status states. The names are the harness's own (docs/11-protocol.md);
// the AOP decoder folds cyber.agent.EvalDetail into executor.Event.
const (
	StateStart = "eval_start"
	StateEnd   = "eval_end"
	StateError = "eval_error"
)

// DefaultDryRounds is K when the caller states no other threshold: two
// consecutive judged rounds without new acceptance evidence end the loop. One
// dry round alone is not a stop line — a single unproductive round is normal.
const DefaultDryRounds = 2

// Stop causes. They are model cancel causes, so the run row and the journal use
// the same vocabulary as every other control-plane stop.
const (
	CauseNoProgress     = model.CancelCauseEvalNoProgress
	CauseBudget         = model.CancelCauseEvalBudget
	CauseEvaluatorError = model.CancelCauseEvalError
)

// Fact kinds from the ledger vocabulary (model.Fact.Kind). The classifier only
// needs to tell a clue from a concluded observation; the categories name what
// kind of acceptance evidence the fact is.
const (
	kindNote     = "note"
	kindHost     = "host"
	kindService  = "service"
	kindCred     = "cred"
	kindVuln     = "vuln"
	kindLoot     = "loot"
	kindArtifact = "artifact"
)

// maxRoundLimit guards the prose parser against unrelated numbers: a round
// ceiling above this is not a pacing spec, so it is treated as "no number".
const maxRoundLimit = 1000

// Policy is the caller's stop line configuration. Zero values are meaningful:
// DryRounds 0 means DefaultDryRounds, while MaxRounds/MaxElapsed/MaxTokens 0
// mean "no stated budget" and are not enforced.
//
// The dispatcher currently supplies the round ceiling (and the harness's
// reported max_rounds is read from the events). There is no configured
// eval-specific wall-clock or token ceiling in Saker: the run's own timeout is
// the cumulative wall-clock bound, and the stop line records the cumulative
// token total so a future ceiling cannot be reset per round. The two policy
// fields exist for that case and are exercised by this package's tests.
type Policy struct {
	// DryRounds is K: consecutive judged rounds without new acceptance
	// evidence before the loop is stopped.
	DryRounds int
	// MaxRounds is the hard, cumulative eval-round ceiling parsed from the
	// intent's eval_rounds number. The harness's own reported max_rounds is a
	// second ceiling; the lower of the two wins.
	MaxRounds int
	// MaxElapsed / MaxTokens are cumulative budgets for the eval loop. They are
	// measured from the run start (or the first round) and never per round.
	MaxElapsed time.Duration
	MaxTokens  int
}

func (p Policy) normalized() Policy {
	if p.DryRounds <= 0 {
		p.DryRounds = DefaultDryRounds
	}
	return p
}

// Evidence is the set of acceptance evidence observed up to one boundary. It is
// a set of stable keys, not a count: re-declaring the same fact, re-probing the
// same host or repeating the same enumeration is not a second piece of evidence.
// A fact contributes to exactly one category, chosen by its ledger kind.
type Evidence struct {
	facts        map[string]struct{}
	capabilities map[string]struct{}
	access       map[string]struct{}
	// coverage is the selector×condition×result set: a route (or prefix) was
	// probed under a recorded condition and produced a recorded outcome,
	// including a negative one. It is separate from the fact categories so a
	// negative observation counts as new information without pretending the
	// run obtained a capability. Repeating the same probe under the same
	// condition adds nothing.
	coverage map[string]struct{}
	// generalizations holds generalization facts until the whole boundary is
	// known: coverage counts a generalization only when its selector enumerates
	// at least two distinct conditions with attributable observations.
	generalizations []generalization
	// enumConds maps a selector group to the non-empty condition labels of
	// attributable observations already recorded for it. It is the evidence
	// behind the enumeration rule.
	enumConds map[string]map[string]struct{}
}

// generalization is one attributable generalization fact waiting for the
// enumeration check. key is its coverage progress identity; enumKey is the
// host+selector group whose distinct conditions decide whether it counts.
type generalization struct {
	id      string
	kind    string
	enumKey string
	key     string
}

// NewEvidence returns an empty evidence set.
func NewEvidence() Evidence {
	return Evidence{
		facts:        map[string]struct{}{},
		capabilities: map[string]struct{}{},
		access:       map[string]struct{}{},
		coverage:     map[string]struct{}{},
		enumConds:    map[string]map[string]struct{}{},
	}
}

// AddFact adds one ledger fact as acceptance evidence. conditions are the
// recorded condition labels of its registered evidence rows. A withdrawn row is
// not evidence.
//
// The claim form decides what a row can count as; a kind alone is not enough:
//
//   - an explicit observation is a fact of its kind (a note never counts by
//     kind) and, when it has a recorded scope, a result tag and exactly one
//     registered original, a coverage observation;
//   - a generalization counts only when it is itself an attributable result
//     (scope, result tag, exactly one registered original) and its selector
//     enumerates at least two distinct conditions with attributable
//     observations — the same rule coverage.Build applies;
//   - hypothesis and an undeclared (empty) form never count, by kind or as
//     coverage. Treating "the model only wrote a hypothesis" as progress would
//     let the continuation loop keep itself alive on assumptions.
//
// A note that records a scoped outcome with a registered original is
// information gain through the coverage key: "this route, under this
// condition, returned denied" is a result the next round can use. The b-02
// loop's unscoped note still counts as nothing: the key needs a scope, a
// result and a registered original. PendingEvidence is deliberately not an
// original here: a declared-but-unpreserved path is not evidence yet. The
// caller supplies only evidence ids that resolve to registered ledger rows.
// The note's body still stays out of decision prompts; only the recorded key
// is counted.
func (e *Evidence) AddFact(f model.Fact, conditions ...string) {
	if e == nil {
		return
	}
	kind := strings.ToLower(strings.TrimSpace(f.Kind))
	id := strings.TrimSpace(f.ID)
	if id == "" || f.Withdrawn() {
		return
	}
	if e.facts == nil {
		*e = NewEvidence()
	}
	scope, scoped := coverageScope(f)
	switch f.ClaimForm {
	case model.ClaimFormObservation:
		e.addKind(kind, id)
		if !scoped {
			return
		}
		result := f.Result()
		if result == "" || !singleRegisteredOriginal(f) {
			return
		}
		cond := conditionLabel(conditions)
		e.coverage[coverageKeyText(scope, result, cond)] = struct{}{}
		e.addEnumeration(scope, cond)
	case model.ClaimFormGeneralization:
		if !scoped {
			return
		}
		result := f.Result()
		if result == "" || !singleRegisteredOriginal(f) {
			return
		}
		cond := conditionLabel(conditions)
		e.generalizations = append(e.generalizations, generalization{
			id: id, kind: kind, enumKey: scope.enumKey(), key: coverageKeyText(scope, result, cond),
		})
		e.addEnumeration(scope, cond)
	default:
		// Hypothesis and undeclared forms are not observations: they count
		// neither by kind nor as coverage.
		return
	}
}

// addKind records one fact under its ledger-kind category. Notes never count by
// kind.
func (e *Evidence) addKind(kind, id string) {
	switch kind {
	case kindNote:
		return
	case kindCred, kindVuln, kindLoot, kindArtifact:
		e.capabilities[id] = struct{}{}
	case kindHost, kindService:
		e.access[id] = struct{}{}
	default:
		e.facts[id] = struct{}{}
	}
}

// observationScope is the host + scope identity coverage.Build uses for a
// condition-level observation. A fact without applies_to can still be a host
// observation when entity_ref records host:<h>; nothing is inferred from prose.
type observationScope struct {
	host  string
	kind  string
	value string
}

func (s observationScope) label() string { return s.kind + ":" + s.value }

// enumKey groups observations that coverage would enumerate together: same host
// and same scope selector.
func (s observationScope) enumKey() string { return s.host + "\x00" + s.label() }

// coverageScope mirrors coverage.selectorOf's recorded-field mapping: endpoint
// and prefix need a value, a host scope or a missing applies_to needs the host
// from entity_ref. Unrecognized shapes are not coverage.
func coverageScope(f model.Fact) (observationScope, bool) {
	host := ""
	if ref := strings.TrimSpace(f.EntityRef); strings.HasPrefix(ref, "host:") {
		host = strings.TrimSpace(strings.TrimPrefix(ref, "host:"))
	}
	if f.AppliesTo == nil {
		if host == "" {
			return observationScope{}, false
		}
		return observationScope{host: host, kind: model.ScopeHost, value: host}, true
	}
	kind := strings.ToLower(strings.TrimSpace(f.AppliesTo.Kind))
	value := strings.TrimSpace(f.AppliesTo.Value)
	switch kind {
	case model.ScopeEndpoint, model.ScopePrefix:
		if value == "" {
			return observationScope{}, false
		}
		return observationScope{host: host, kind: kind, value: value}, true
	case model.ScopeHost:
		if host == "" {
			return observationScope{}, false
		}
		return observationScope{host: host, kind: model.ScopeHost, value: host}, true
	default:
		return observationScope{}, false
	}
}

// singleRegisteredOriginal reports whether the fact cites exactly one original
// that the caller has confirmed as registered. coverage.Build attributes a
// condition-level result only when one fact cites one original; a fact citing
// several originals cannot say which supports which condition, and a pending
// declaration has no registered original yet.
func singleRegisteredOriginal(f model.Fact) bool {
	return len(f.EvidenceIDs) == 1 && strings.TrimSpace(f.EvidenceIDs[0]) != ""
}

// conditionLabel reads the recorded condition of one evidence row as one
// label. The caller normally passes one; if several labels arrive, they are
// joined into one condition so a single fact can never satisfy the two-
// condition enumeration rule by itself.
func conditionLabel(conditions []string) string {
	seen := make(map[string]bool, len(conditions))
	out := make([]string, 0, len(conditions))
	for _, c := range conditions {
		c = strings.TrimSpace(c)
		if c == "" || seen[c] {
			continue
		}
		seen[c] = true
		out = append(out, c)
	}
	slices.Sort(out)
	return strings.Join(out, "|")
}

// coverageKeyText is the progress identity of one coverage observation: the
// host+selector, the recorded condition and the outcome.
func coverageKeyText(scope observationScope, result, record string) string {
	return "coverage\x00" + scope.enumKey() + "\x00" + result + "\x00" + record
}

// addEnumeration records the condition of an attributable observation. Only a
// recorded condition counts: an unrecorded condition cannot prove two different
// conditions were enumerated.
func (e *Evidence) addEnumeration(scope observationScope, condition string) {
	if condition == "" {
		return
	}
	key := scope.enumKey()
	set := e.enumConds[key]
	if set == nil {
		set = make(map[string]struct{})
		e.enumConds[key] = set
	}
	set[condition] = struct{}{}
}

// seal resolves generalization candidates once every fact of the boundary has
// been added: a generalization counts only when its selector enumerates at
// least two distinct conditions. It is idempotent.
func (e *Evidence) seal() {
	for _, g := range e.generalizations {
		if len(e.enumConds[g.enumKey]) < 2 {
			continue
		}
		e.coverage[g.key] = struct{}{}
		e.addKind(g.kind, g.id)
	}
}

// AddAccess adds one reached target. key is the normalized host[:port] identity
// the caller observed (for this package, an HTTP flow's URL host).
func (e *Evidence) AddAccess(key string) {
	if e == nil {
		return
	}
	key = strings.ToLower(strings.TrimSpace(key))
	if key == "" {
		return
	}
	if e.access == nil {
		*e = NewEvidence()
	}
	e.access[key] = struct{}{}
}

// Count is the number of distinct pieces of evidence in the set. Generalization
// candidates are resolved first so a caller never reads an unsealed count.
func (e *Evidence) Count() int {
	e.seal()
	return len(e.facts) + len(e.capabilities) + len(e.access) + len(e.coverage)
}

// union returns the set union without mutating either side.
func (e Evidence) union(other Evidence) Evidence {
	out := NewEvidence()
	for key := range e.facts {
		out.facts[key] = struct{}{}
	}
	for key := range e.capabilities {
		out.capabilities[key] = struct{}{}
	}
	for key := range e.access {
		out.access[key] = struct{}{}
	}
	for key := range other.facts {
		out.facts[key] = struct{}{}
	}
	for key := range other.capabilities {
		out.capabilities[key] = struct{}{}
	}
	for key := range other.access {
		out.access[key] = struct{}{}
	}
	for key := range e.coverage {
		out.coverage[key] = struct{}{}
	}
	for key := range other.coverage {
		out.coverage[key] = struct{}{}
	}
	out.generalizations = append(out.generalizations, e.generalizations...)
	out.generalizations = append(out.generalizations, other.generalizations...)
	for key, conds := range e.enumConds {
		out.addEnumConds(key, conds)
	}
	for key, conds := range other.enumConds {
		out.addEnumConds(key, conds)
	}
	return out
}

// addEnumConds merges one selector's condition set into out.
func (e *Evidence) addEnumConds(key string, conds map[string]struct{}) {
	set := e.enumConds[key]
	if set == nil {
		set = make(map[string]struct{}, len(conds))
		e.enumConds[key] = set
	}
	for cond := range conds {
		set[cond] = struct{}{}
	}
}

// gain counts the keys in other that are not in e, without mutating either side.
func (e *Evidence) gain(other *Evidence) Gain {
	e.seal()
	other.seal()
	var g Gain
	for key := range other.facts {
		if _, seen := e.facts[key]; !seen {
			g.Facts++
		}
	}
	for key := range other.capabilities {
		if _, seen := e.capabilities[key]; !seen {
			g.Capabilities++
		}
	}
	for key := range other.access {
		if _, seen := e.access[key]; !seen {
			g.Access++
		}
	}
	for key := range other.coverage {
		if _, seen := e.coverage[key]; !seen {
			g.Coverage++
		}
	}
	return g
}

// Gain is how much acceptance evidence one boundary added, by category.
type Gain struct {
	Facts        int
	Capabilities int
	Access       int
	// Coverage is newly covered selector×condition×result space, including
	// negative outcomes. It is progress even when nothing was obtained.
	Coverage int
}

// Total reports whether the boundary added anything at all.
func (g Gain) Total() int { return g.Facts + g.Capabilities + g.Access + g.Coverage }

// Boundary is one evaluator status event reduced to the fields the stop line
// judges.
type Boundary struct {
	State string
	// Round/MaxRounds are the harness's own numbers on this event (0 when not
	// reported). Total is this observer's cumulative round count: it starts a
	// new round on every eval_start and never rewinds, even if the harness
	// numbers its rounds again from 1 after a reset.
	Round     int
	MaxRounds int
	Total     int
	// Pass is the verdict; nil on eval_start / eval_error (not judged), and
	// also on an old/plain eval_end that carried no EvalDetail. An eval_end
	// with EvalDetail is always judged: proto3 omits a false pass, which the
	// decoder reports as an explicit false pointer.
	Pass  *bool
	Error string
	At    time.Time
}

// Decision is the stop line's answer for one boundary.
type Decision struct {
	Stop      bool
	Cause     string
	Reason    string
	Rounds    int
	DryRounds int
	RoundCap  int
	Tokens    int
	Elapsed   time.Duration
	Gain      Gain
	// Unmeasured reports that this boundary's evidence could not be read
	// completely (a legacy run declared through .saker/facts.jsonl, which the
	// ledger only registers at settlement), so a dry round is not counted.
	Unmeasured bool
	// UnmeasuredRounds is the cumulative number of such boundaries.
	UnmeasuredRounds int
	// Unjudged reports that this eval_end carried no structured verdict (an
	// old/plain event without EvalDetail). It is not a failed round and never
	// counts as dry.
	Unjudged bool
	// UnjudgedRounds is the cumulative number of such boundaries.
	UnjudgedRounds int
}

// Observer folds one run's event stream into the cumulative eval budget and
// decides when the continuation loop must end. It is created per run; one
// observer never sees another run's events.
type Observer struct {
	policy  Policy
	started time.Time
	now     func() time.Time

	rounds     int
	dry        int
	tokens     int
	unmeasured int
	unjudged   int

	// access is target access observed on the event stream itself (HTTP flows).
	// It is merged with the caller's ledger evidence at each boundary.
	access Evidence
	// seen is every piece of evidence ever observed, so a withdrawn and later
	// re-declared fact does not count as new progress.
	seen   Evidence
	lastAt time.Time
	// stopped is the first terminal decision. A stopped loop never decides
	// again: the caller cancels one run, not one per event.
	stopped *Decision
}

// New builds an observer for one run. started is when the run began (zero means
// "use the first boundary's time"); it is the base of the cumulative wall-clock
// budget, never a per-round reset.
func New(policy Policy, started time.Time) *Observer {
	return &Observer{
		policy:  policy.normalized(),
		started: started,
		now:     time.Now,
		access:  NewEvidence(),
		seen:    NewEvidence(),
	}
}

// ObserveEvent folds one event into the cumulative counters and returns the
// boundary it carries (nil when the event is not an evaluator status). Usage
// tokens are summed across the whole run, and target access is collected from
// HTTP flow events, so both survive a new round.
func (o *Observer) ObserveEvent(ev executor.Event) *Boundary {
	switch ev.Kind {
	case executor.KindUsage:
		// Per-call usage is additive across rounds.
		o.tokens += ev.Tokens
	case executor.KindTurnEnd:
		// A turn final total replaces the per-call sum; an absent or smaller
		// total must not erase what was already observed.
		if ev.Tokens > o.tokens {
			o.tokens = ev.Tokens
		}
	}
	if key := accessKey(ev); key != "" {
		o.access.AddAccess(key)
	}
	if ev.Kind != executor.KindStatus {
		return nil
	}
	switch ev.State {
	case StateStart, StateEnd, StateError:
	default:
		return nil
	}
	at := ev.At
	if at.IsZero() {
		at = o.now()
	}
	o.lastAt = at
	if ev.State == StateStart {
		o.rounds++
	}
	if ev.EvalRound > o.rounds {
		// The harness counted rounds this observer did not see (a stream joined
		// mid-run); the reported number can only raise the cumulative count.
		o.rounds = ev.EvalRound
	}
	return &Boundary{
		State: ev.State, Round: ev.EvalRound, MaxRounds: ev.EvalMaxRounds,
		Total: o.rounds, Pass: ev.EvalPass, Error: ev.EvalError, At: at,
	}
}

// Judge decides what one boundary means for the continuation loop. evidence is
// the run's ledger acceptance evidence at this boundary; unmeasured says that
// evidence may exist outside the ledger (see Decision.Unmeasured).
func (o *Observer) Judge(b *Boundary, evidence Evidence, unmeasured bool) Decision {
	if b == nil {
		return Decision{}
	}
	if o.stopped != nil {
		return *o.stopped
	}
	elapsed := o.elapsed()
	capacity, capped := o.capacity(b.MaxRounds)

	d := Decision{
		Rounds: o.rounds, DryRounds: o.dry, RoundCap: capacity,
		Tokens: o.tokens, Elapsed: elapsed, UnmeasuredRounds: o.unmeasured,
		UnjudgedRounds: o.unjudged,
	}
	usage := o.usageText(elapsed)
	switch b.State {
	case StateError:
		d.Stop = true
		d.Cause = CauseEvaluatorError
		d.Reason = fmt.Sprintf("评估失败：%s（累计 %d 轮%s）；交回指挥官决定重试或停放",
			evaluatorErrorText(b.Error), o.rounds, usage)
	case StateStart:
		// A new round is about to run: stop before more work if the cumulative
		// budget is already past the ceiling. A passing verdict never reaches
		// here (the harness ends the turn), so this cannot cancel a judged-done
		// run.
		if over, cap, reason := o.budgetStop(capacity, capped, false, usage); over {
			d.Stop, d.Cause, d.Reason, d.RoundCap = true, CauseBudget, reason, cap
		}
	case StateEnd:
		if b.Pass == nil {
			// An eval_end without a structured verdict is not a failed round:
			// it is neither a pass nor a fail, so it does not count as dry and
			// does not spend the budget at the end. A later eval_start still
			// enforces the cumulative round ceiling before another round works.
			o.unjudged++
			d.Unjudged, d.UnjudgedRounds = true, o.unjudged
			break
		}
		if *b.Pass {
			// Judged done: the turn ends, so the stop line has nothing to stop.
			break
		}
		// A judged failure means the harness asked for another round. Whether
		// that is allowed is exactly what the budget and the progress rule
		// answer. A proto3-omitted false pass on an eval_end that carried
		// EvalDetail arrives here as an explicit false pointer.
		if over, cap, reason := o.budgetStop(capacity, capped, true, usage); over {
			d.Stop, d.Cause, d.Reason, d.RoundCap = true, CauseBudget, reason, cap
			break
		}
		if unmeasured {
			// The run may have declared through the legacy file channel, whose
			// rows only reach the ledger at settlement. Its progress is unknown
			// here, so this boundary must not count as a dry round.
			o.unmeasured++
			d.Unmeasured, d.UnmeasuredRounds = true, o.unmeasured
			break
		}
		// Progress is judged at the verdict boundary only: the evidence a round
		// produced is already visible when its eval_start arrives, so consuming
		// it there would make the round's own eval_end look empty.
		merged := o.access.union(evidence)
		gain := o.seen.gain(&merged)
		o.seen = o.seen.union(merged)
		d.Gain = gain
		if gain.Total() == 0 {
			o.dry++
		} else {
			o.dry = 0
		}
		d.DryRounds = o.dry
		if o.dry >= o.policy.DryRounds {
			d.Stop = true
			d.Cause = CauseNoProgress
			d.Reason = fmt.Sprintf("评估停手：连续 %d 轮没有新增验收证据（累计 %d 轮%s）；停止续轮，交回指挥官决定重试、停放或改写验收",
				o.dry, o.rounds, usage)
		}
	}
	if d.Stop {
		final := d
		o.stopped = &final
	}
	return d
}

// budgetStop answers whether the cumulative budget is used up. atEnd says the
// boundary is the judgement of a round: reaching the ceiling is enough, because
// the next thing the harness would do is start one more round. At a start the
// count must already exceed the ceiling.
func (o *Observer) budgetStop(capacity int, capped bool, atEnd bool, usage string) (bool, int, string) {
	if capped {
		over := o.rounds > capacity
		if atEnd {
			over = o.rounds >= capacity
		}
		if over {
			return true, capacity, fmt.Sprintf("评估停手：eval_rounds 的数字上限 %d 轮已用尽（累计 %d 轮%s）；停止续轮，交回指挥官决定重试、停放或改写验收",
				capacity, o.rounds, usage)
		}
	}
	if o.policy.MaxElapsed > 0 && o.elapsed() >= o.policy.MaxElapsed {
		return true, capacity, fmt.Sprintf("评估停手：累计墙钟预算 %s 已用尽（累计 %d 轮%s）；停止续轮，交回指挥官决定",
			durationText(o.policy.MaxElapsed), o.rounds, usage)
	}
	if o.policy.MaxTokens > 0 && o.tokens >= o.policy.MaxTokens {
		return true, capacity, fmt.Sprintf("评估停手：累计 token 预算 %d 已用尽（累计 %d 轮%s）；停止续轮，交回指挥官决定",
			o.policy.MaxTokens, o.rounds, usage)
	}
	return false, capacity, ""
}

// capacity resolves the effective round ceiling: the lower of the stated
// eval_rounds number and the harness's own reported max_rounds. Either alone
// applies when it is the only one known.
func (o *Observer) capacity(harnessMax int) (int, bool) {
	capacity := o.policy.MaxRounds
	if harnessMax > 0 && (capacity <= 0 || harnessMax < capacity) {
		capacity = harnessMax
	}
	if capacity <= 0 {
		return 0, false
	}
	return capacity, true
}

// elapsed is the cumulative wall clock from run start to the last boundary.
func (o *Observer) elapsed() time.Duration {
	if o.started.IsZero() || o.lastAt.IsZero() || !o.lastAt.After(o.started) {
		return 0
	}
	return o.lastAt.Sub(o.started)
}

// usageText renders the cumulative counters for a stop reason. 0 tokens is
// "not reported", never a measured zero (the harness may report usage only on
// turn_ended, which an eval loop can reach after many rounds).
func (o *Observer) usageText(elapsed time.Duration) string {
	if o.tokens > 0 {
		return fmt.Sprintf("，累计 token %s，墙钟 %s", compactCount(o.tokens), durationText(elapsed))
	}
	return fmt.Sprintf("，token 未上报，墙钟 %s", durationText(elapsed))
}

func evaluatorErrorText(err string) string {
	if text := strings.TrimSpace(err); text != "" {
		return text
	}
	return "评估器报错但没有给出原因"
}

// accessKey reads the reached target from an HTTP flow event. The key is the
// host plus the explicit port, so re-probing the same service is not new access
// while a genuinely new target is. "" means the event names no target.
func accessKey(ev executor.Event) string {
	if ev.NativeFlow == nil {
		return ""
	}
	raw := strings.TrimSpace(ev.NativeFlow.GetRequest().GetUrl())
	if raw == "" {
		return ""
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	host := strings.ToLower(strings.TrimSuffix(parsed.Hostname(), "."))
	if host == "" {
		return ""
	}
	if port := parsed.Port(); port != "" {
		return host + ":" + port
	}
	return host
}

func durationText(d time.Duration) string {
	if d <= 0 {
		return "0s"
	}
	if d < time.Minute {
		return d.Round(time.Second).String()
	}
	return d.Round(time.Second).String()
}

// compactCount renders a token total so a reason stays readable: 1234 -> 1.2k.
func compactCount(n int) string {
	if n < 1000 {
		return strconv.Itoa(n)
	}
	if n < 1_000_000 {
		return strconv.FormatFloat(float64(n)/1000, 'f', 1, 64) + "k"
	}
	return strconv.FormatFloat(float64(n)/1_000_000, 'f', 1, 64) + "M"
}

// ParseRoundLimit reads the hard round number out of an intent's eval_rounds
// pacing spec.
//
// The spec is prose (docs: "还有明确没试的路才继续；最多 3 轮"). Only the number
// that names rounds is a ceiling: a number immediately followed by 轮 wins; if
// several do (e.g. "4/8/10 轮") the largest stated ceiling applies, because a
// stop line must not cut below every number the commander wrote. A bare number
// ("3") is accepted. Without any number the function returns 0 — no stated
// ceiling, so the dry-round rule and the run timeout are the only stop lines.
func ParseRoundLimit(spec string) int {
	runes := []rune(strings.TrimSpace(spec))
	if len(runes) == 0 {
		return 0
	}
	all := scanNumbers(runes)
	attached := make([]numberToken, 0, len(all))
	for _, token := range all {
		next := token.end
		for next < len(runes) && runes[next] == ' ' {
			next++
		}
		if next < len(runes) && runes[next] == '轮' {
			attached = append(attached, token)
		}
	}
	numbers := all
	if len(attached) > 0 {
		numbers = attached
	}
	best := 0
	for _, token := range numbers {
		if token.value > best {
			best = token.value
		}
	}
	if best <= 0 || best > maxRoundLimit {
		return 0
	}
	return best
}

// numberToken is one number the scanner found and the rune index just past it.
type numberToken struct {
	value int
	end   int
}

// scanNumbers finds Arabic and simple Chinese numerals (一…九十九). The parser
// is deliberately narrow: it accepts what a pacing sentence plausibly writes,
// and skips anything it does not understand instead of inventing a value.
func scanNumbers(runes []rune) []numberToken {
	var out []numberToken
	for i := 0; i < len(runes); {
		if runes[i] >= '0' && runes[i] <= '9' {
			start := i
			for i < len(runes) && runes[i] >= '0' && runes[i] <= '9' {
				i++
			}
			if n, err := strconv.Atoi(string(runes[start:i])); err == nil {
				out = append(out, numberToken{value: n, end: i})
			}
			continue
		}
		if isChineseNumeral(runes[i]) {
			start := i
			for i < len(runes) && isChineseNumeral(runes[i]) {
				i++
			}
			if n, ok := parseChineseNumeral(runes[start:i]); ok {
				out = append(out, numberToken{value: n, end: i})
			}
			continue
		}
		i++
	}
	return out
}

func isChineseNumeral(r rune) bool {
	switch r {
	case '零', '一', '二', '两', '三', '四', '五', '六', '七', '八', '九', '十':
		return true
	}
	return false
}

// parseChineseNumeral parses 1..99. Anything else is "not a number I know",
// never a guessed value.
func parseChineseNumeral(runes []rune) (int, bool) {
	if len(runes) == 0 {
		return 0, false
	}
	digit := func(r rune) (int, bool) {
		switch r {
		case '零':
			return 0, true
		case '一':
			return 1, true
		case '二', '两':
			return 2, true
		case '三':
			return 3, true
		case '四':
			return 4, true
		case '五':
			return 5, true
		case '六':
			return 6, true
		case '七':
			return 7, true
		case '八':
			return 8, true
		case '九':
			return 9, true
		}
		return 0, false
	}
	if len(runes) == 1 {
		if runes[0] == '十' {
			return 10, true
		}
		return digit(runes[0])
	}
	if len(runes) == 2 && runes[1] == '十' {
		prefix, ok := digit(runes[0])
		if !ok {
			return 0, false
		}
		return prefix * 10, true
	}
	if len(runes) == 3 && runes[1] == '十' {
		prefix, ok := digit(runes[0])
		if !ok {
			return 0, false
		}
		suffix, ok := digit(runes[2])
		if !ok {
			return 0, false
		}
		return prefix*10 + suffix, true
	}
	return 0, false
}
