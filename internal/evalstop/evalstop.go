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

const (
	StateStart = "eval_start"
	StateEnd   = "eval_end"
	StateError = "eval_error"
)

const DefaultDryRounds = 2

const (
	CauseNoProgress     = model.CancelCauseEvalNoProgress
	CauseBudget         = model.CancelCauseEvalBudget
	CauseEvaluatorError = model.CancelCauseEvalError
)

const (
	kindNote     = "note"
	kindHost     = "host"
	kindService  = "service"
	kindCred     = "cred"
	kindVuln     = "vuln"
	kindLoot     = "loot"
	kindArtifact = "artifact"
	kindAccess   = "access"
)

type Policy struct {
	DryRounds int
	MaxRounds int
}

func (p Policy) normalized() Policy {
	if p.DryRounds <= 0 {
		p.DryRounds = DefaultDryRounds
	}
	return p
}

type Evidence struct {
	facts           map[string]struct{}
	capabilities    map[string]struct{}
	access          map[string]struct{}
	coverage        map[string]struct{}
	generalizations []generalization
	enumConds       map[string]map[string]struct{}
}

type generalization struct {
	id      string
	kind    string
	enumKey string
	key     string
}

func NewEvidence() Evidence {
	return Evidence{
		facts:        map[string]struct{}{},
		capabilities: map[string]struct{}{},
		access:       map[string]struct{}{},
		coverage:     map[string]struct{}{},
		enumConds:    map[string]map[string]struct{}{},
	}
}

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
		if len(f.EvidenceIDs) == 0 {
			return
		}
		if kind == kindHost || kind == kindService {
			if key, ok := rawAccessKey(f); ok {
				e.access[key] = struct{}{}
			}
		} else {
			e.addKind(kind, id)
		}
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
		return
	}
}

func (e *Evidence) addKind(kind, id string) {
	switch kind {
	case kindNote:
		return
	case kindCred, kindVuln, kindLoot, kindArtifact, kindAccess:
		e.capabilities[id] = struct{}{}
	default:
		e.facts[id] = struct{}{}
	}
}

func rawAccessKey(f model.Fact) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(f.Kind)) {
	case kindService:
		host, port, ok := f.RawService()
		if !ok {
			return "", false
		}
		n, err := strconv.Atoi(port)
		if err != nil {
			return "", false
		}
		return strings.ToLower(host) + ":" + strconv.Itoa(n), true
	case kindHost:
		host, ok := f.RawHost()
		if !ok {
			return "", false
		}
		return strings.ToLower(host), true
	}
	return "", false
}

type observationScope struct {
	host  string
	kind  string
	value string
}

func (s observationScope) label() string { return s.kind + ":" + s.value }

func (s observationScope) enumKey() string { return s.host + "\x00" + s.label() }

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
	case model.ScopeService:
		if host == "" || value == "" {
			return observationScope{}, false
		}
		return observationScope{host: host, kind: model.ScopeService, value: value}, true
	case model.ScopeHost:
		if host == "" {
			return observationScope{}, false
		}
		return observationScope{host: host, kind: model.ScopeHost, value: host}, true
	default:
		return observationScope{}, false
	}
}

func singleRegisteredOriginal(f model.Fact) bool {
	return len(f.EvidenceIDs) == 1 && strings.TrimSpace(f.EvidenceIDs[0]) != ""
}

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

func coverageKeyText(scope observationScope, result, record string) string {
	return "coverage\x00" + scope.enumKey() + "\x00" + result + "\x00" + record
}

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

func (e *Evidence) seal() {
	for _, g := range e.generalizations {
		if len(e.enumConds[g.enumKey]) < 2 {
			continue
		}
		e.coverage[g.key] = struct{}{}
		e.addKind(g.kind, g.id)
	}
}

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

func (e *Evidence) Count() int {
	e.seal()
	return len(e.facts) + len(e.capabilities) + len(e.access) + len(e.coverage)
}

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

type Gain struct {
	Facts        int
	Capabilities int
	Access       int
	Coverage     int
}

func (g Gain) Total() int { return g.Facts + g.Capabilities + g.Access + g.Coverage }

type Boundary struct {
	State     string
	Round     int
	MaxRounds int
	Total     int
	Pass      *bool
	Error     string
	At        time.Time
}

type Decision struct {
	Stop             bool
	Cause            string
	Reason           string
	Rounds           int
	DryRounds        int
	RoundCap         int
	Tokens           int
	Elapsed          time.Duration
	Gain             Gain
	Unmeasured       bool
	UnmeasuredRounds int
	Unjudged         bool
	UnjudgedRounds   int
}

type Observer struct {
	policy  Policy
	started time.Time
	now     func() time.Time

	rounds     int
	dry        int
	tokens     int
	unmeasured int
	unjudged   int

	access  Evidence
	seen    Evidence
	lastAt  time.Time
	stopped *Decision
}

func New(policy Policy, started time.Time) *Observer {
	return &Observer{
		policy:  policy.normalized(),
		started: started,
		now:     time.Now,
		access:  NewEvidence(),
		seen:    NewEvidence(),
	}
}

func (o *Observer) ObserveEvent(ev executor.Event) *Boundary {
	switch ev.Kind {
	case executor.KindUsage:
		o.tokens += ev.Tokens
	case executor.KindTurnEnd:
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
		o.rounds = ev.EvalRound
	}
	return &Boundary{
		State: ev.State, Round: ev.EvalRound, MaxRounds: ev.EvalMaxRounds,
		Total: o.rounds, Pass: ev.EvalPass, Error: ev.EvalError, At: at,
	}
}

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
		if over, cap, reason := o.budgetStop(capacity, capped, false, usage); over {
			d.Stop, d.Cause, d.Reason, d.RoundCap = true, CauseBudget, reason, cap
		}
	case StateEnd:
		if b.Pass == nil {
			o.unjudged++
			d.Unjudged, d.UnjudgedRounds = true, o.unjudged
			break
		}
		if *b.Pass {
			break
		}
		if over, cap, reason := o.budgetStop(capacity, capped, true, usage); over {
			d.Stop, d.Cause, d.Reason, d.RoundCap = true, CauseBudget, reason, cap
			break
		}
		if unmeasured {
			o.unmeasured++
			d.Unmeasured, d.UnmeasuredRounds = true, o.unmeasured
			break
		}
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
			d.Reason = fmt.Sprintf("评估停手：连续 %d 轮没有新增验收证据（累计 %d 轮%s）；停止续轮，交回指挥官决定重试、停放或另建意图",
				o.dry, o.rounds, usage)
		}
	}
	if d.Stop {
		final := d
		o.stopped = &final
	}
	return d
}

func (o *Observer) budgetStop(capacity int, capped bool, atEnd bool, usage string) (bool, int, string) {
	if capped {
		over := o.rounds > capacity
		if atEnd {
			over = o.rounds >= capacity
		}
		if over {
			return true, capacity, fmt.Sprintf("评估停手：累计轮次上限 %d 轮已用尽（累计 %d 轮%s）；停止续轮，交回指挥官决定重试、停放或另建意图",
				capacity, o.rounds, usage)
		}
	}
	return false, capacity, ""
}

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

func (o *Observer) elapsed() time.Duration {
	if o.started.IsZero() || o.lastAt.IsZero() || !o.lastAt.After(o.started) {
		return 0
	}
	return o.lastAt.Sub(o.started)
}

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

func compactCount(n int) string {
	if n < 1000 {
		return strconv.Itoa(n)
	}
	if n < 1_000_000 {
		return strconv.FormatFloat(float64(n)/1000, 'f', 1, 64) + "k"
	}
	return strconv.FormatFloat(float64(n)/1_000_000, 'f', 1, 64) + "M"
}
