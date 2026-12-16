// Package coverage projects the ledger's recorded facts and evidence into the
// host x selector x condition cells that were observed. It is a read-time
// projection: it writes nothing, mutates no ledger row, and reads only the
// structured fields already recorded (scope, entity ref, result tag, evidence
// conditions). Prose is never parsed.
//
// A condition-level result is attributable only when one fact cites exactly
// one evidence row: that row's condition is the result's condition, and the
// cell carries an Observation naming the original that supports it. A fact
// citing several originals cannot say which original supports which condition,
// so its result stays fact-level: the originals are listed under Unattributed
// and every condition it touched keeps an untested cell. A cell is Tested only
// when it holds such an Observation whose claim form counts as a test (only an
// explicitly declared observation counts; an undeclared/empty form and a
// hypothesis never do; a generalization counts only when the same selector
// enumerates at least two distinct conditions). Conditions that were seen but
// never got an attributable result stay as Tested=false cells, so "the
// anonymous path was tested, the token path was only discovered" stays visible
// instead of collapsing into one tested route. Board/frontier, stamp receipts
// and the universal stop line can consume this as "what has a result" and
// "what was discovered but not tested".
package coverage

import (
	"sort"
	"strings"
	"time"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

// Observation is one result that can point at the original(s) supporting it.
type Observation struct {
	Result       string   `json:"result"`
	Fact         string   `json:"fact"`
	ClaimVersion uint64   `json:"claim_version"`
	EvidenceIDs  []string `json:"evidence_ids,omitempty"`
	// ObservedAt is the writer-declared observation time (nil = unknown). It is
	// kept per observation because several observations share one cell and the
	// cell-level display copy is only one of them.
	ObservedAt *time.Time `json:"observed_at,omitempty"`
	// TimeConflict keeps both original values when the declared observation time
	// is later than the ledger entry that recorded it; such a time is not used
	// to order observations.
	TimeConflict *model.TimeConflict `json:"time_conflict,omitempty"`
}

// UnattributedEvidence is material that exists but cannot be tied to one
// condition-level result (legacy multi-original facts, ambiguous mappings).
type UnattributedEvidence struct {
	Host         string   `json:"host"`
	SelectorKind string   `json:"selector_kind"`
	Selector     string   `json:"selector"`
	Fact         string   `json:"fact"`
	ClaimVersion uint64   `json:"claim_version"`
	EvidenceIDs  []string `json:"evidence_ids,omitempty"`
	Conditions   []string `json:"conditions,omitempty"`
}

// Cell is one host x selector x condition slot accumulated from facts.
type Cell struct {
	// Key is stable across rebuilds and human-copyable for waivers:
	// host|selectorKind|selector|condition.
	Key            string `json:"key"`
	Host           string `json:"host"`
	SelectorKind   string `json:"selector_kind"`
	Selector       string `json:"selector"`
	Condition      string `json:"condition,omitempty"`
	ConditionKnown bool   `json:"condition_known"`
	Result         string `json:"result,omitempty"`
	Tested         bool   `json:"tested"`
	// Fact is a read-next pointer, not a support relation. On a cell with
	// observations it names the display observation's fact; on a cell without
	// observations it names the newest fact that contributed this cell, so a
	// reader can find the discovery record. Support lives in Observations only.
	Fact        string   `json:"fact,omitempty"`
	EvidenceIDs []string `json:"evidence_ids,omitempty"`
	// LastSeen is the display row's recorded time: its declared observation time
	// when that time is usable, otherwise its ledger entry time. It is a display
	// copy, not an observation-order claim; read LastObservedAt for that.
	LastSeen time.Time `json:"last_seen"`
	// LastEnteredAt is the newest ledger write time (created_at) among the facts
	// that contributed this cell: the platform's entry order for those rows. For
	// a corrected fact it is the first creation time; the corrected version's
	// entry time is in the fact's history page.
	LastEnteredAt *time.Time `json:"last_entered_at,omitempty"`
	// LastObservedAt is the newest declared observation time that the entry
	// record does not contradict. Nil means no evidenced observation order; the
	// entry time is never substituted here.
	LastObservedAt *time.Time `json:"last_observed_at,omitempty"`
	// ObservationUnknown counts the facts that contributed this cell without a
	// usable observation time (no observed_at, or one contradicted by the entry
	// record); they cannot prove observation order.
	ObservationUnknown int `json:"observation_unknown,omitempty"`
	// TimeConflicts are the bounded contradictory time pairs found on this
	// cell, with both original values, their sources and the difference.
	TimeConflicts []model.TimeConflict `json:"time_conflicts,omitempty"`
	// TimeConflictCount is the whole number of such pairs on this cell.
	TimeConflictCount int `json:"time_conflict_count,omitempty"`
	// Observations are the attributable results on this cell, each pointing at
	// the one original that supports it. Result/Fact/EvidenceIDs above are
	// only the newest display copy of one observation; they are never a union
	// across observations.
	Observations []Observation `json:"observations,omitempty"`
	// ClaimVersion is the display observation's assertion version; 0 on an
	// untested cell.
	ClaimVersion uint64 `json:"claim_version,omitempty"`
}

// Coverage is the whole derived cell set plus the summary board wants to carry.
type Coverage struct {
	Cells      []Cell         `json:"cells"`
	Tested     int            `json:"tested"`
	Untested   int            `json:"untested"`
	BlindSpots []Cell         `json:"blind_spots"`
	Hosts      []HostCoverage `json:"hosts"`
	// Unattributed lists material that exists but cannot be tied to one
	// condition-level result: a fact citing several originals (the current
	// declaration model has one fact-level Result, so which original supports
	// which condition is unrecoverable). The originals stay queryable here.
	Unattributed []UnattributedEvidence `json:"unattributed,omitempty"`
}

// HostCoverage is the per-host summary. Selectors counts distinct selector
// values (a host cell's selector is the host itself).
type HostCoverage struct {
	Host      string `json:"host"`
	Tested    int    `json:"tested"`
	Untested  int    `json:"untested"`
	Selectors int    `json:"selectors"`
}

// cellObs is one attributable observation as accumulated on a condition cell,
// with the fact's claim form and its two time bases carried for the Tested rule
// and the display pick.
type cellObs struct {
	obs  Observation
	form string
	// at is the display time basis: the declared observation time when usable,
	// otherwise the ledger entry time. It never claims observation order when
	// observedKnown is false.
	at            time.Time
	observedAt    time.Time
	observedKnown bool
}

// cellAcc accumulates one condition cell's observations plus the newest fact
// that contributed to it (the untested cell's read-next pointer), and keeps the
// two orders apart: ledger entry (always known) and evidenced observation.
type cellAcc struct {
	observations  []cellObs
	fact          model.Fact
	at            time.Time
	hasFact       bool
	lastEntered   time.Time
	lastObserved  time.Time
	observedGap   int
	conflicts     []model.TimeConflict
	conflictCount int
}

// coverageTimeConflicts bounds the contradictory time pairs shown per cell;
// TimeConflictCount keeps the whole number so a cut list cannot read as "no
// other conflicts".
const coverageTimeConflicts = 3

// Build derives cells from db.Facts and db.Evidence. Withdrawn facts are audit
// material and contribute nothing. Facts with nil applies_to never produce an
// endpoint/prefix cell; when their entity_ref is host:<h> they can still
// produce the separate host cell (selectorKind=host, selector=<h>).
func Build(db store.DB) Coverage {
	conditionsByEvidence := make(map[string]*model.EvidenceConditions, len(db.Evidence))
	for i := range db.Evidence {
		e := &db.Evidence[i]
		conditionsByEvidence[e.ID] = e.Conditions
	}

	// Group facts by host x selector first: an observed condition becomes an
	// untested cell only for the selector it was actually observed on.
	type selectorKey struct {
		host     string
		kind     string
		selector string
	}
	groups := make(map[selectorKey][]model.Fact)
	var unattributed []UnattributedEvidence
	for _, f := range db.Facts {
		if f.Withdrawn() {
			continue
		}
		host := hostOf(f.EntityRef)
		kind, selector, ok := selectorOf(f, host)
		if !ok {
			continue
		}
		k := selectorKey{host: host, kind: kind, selector: selector}
		groups[k] = append(groups[k], f)
		// Unattributed evidence is collected per fact, not per cell: one fact
		// citing several originals is one ambiguity, whichever conditions the
		// originals carry. The result stays fact-level because no reading of
		// the recorded fields can recover which original supports it.
		if ids := citeIDs(f.EvidenceIDs); len(ids) >= 2 && f.Result() != "" {
			unattributed = append(unattributed, UnattributedEvidence{
				Host:         k.host,
				SelectorKind: k.kind,
				Selector:     k.selector,
				Fact:         f.ID,
				ClaimVersion: f.ClaimVersion,
				EvidenceIDs:  ids,
				Conditions:   conditionLabels(f.EvidenceIDs, conditionsByEvidence),
			})
		}
	}

	var cells []Cell
	for k, facts := range groups {
		// One cell per distinct condition label. A fact with no recorded
		// condition contributes the single unknown-condition cell ("").
		byCondition := make(map[string]*cellAcc)
		accFor := func(cond string) *cellAcc {
			a := byCondition[cond]
			if a == nil {
				a = &cellAcc{}
				byCondition[cond] = a
			}
			return a
		}
		for _, f := range facts {
			// Two time bases, never merged: the ledger's own entry time is the
			// only order the platform observed; the declared observation time
			// orders observations only when it is present and the entry record
			// does not contradict it.
			entered, _ := model.FactEnteredAt(f)
			observed, observedKnown := model.FactObservationOrder(f)
			conflict := model.FactTimeConflict(f)
			at := entered
			if observedKnown {
				at = observed
			}
			ids := citeIDs(f.EvidenceIDs)
			result := f.Result()
			form := f.ClaimForm
			// Attributable: exactly one cited original whose row exists in the
			// ledger, a fact-level result, and an explicitly declared form that
			// can carry a condition-level observation. An empty form (legacy or
			// omitted) is not declared and cannot supply one; a hypothesis never
			// does. The result's condition is that original's condition
			// (unrecorded conditions read as the unknown condition "").
			attributable := false
			if len(ids) == 1 {
				_, attributable = conditionsByEvidence[ids[0]]
			}
			if attributable && result != "" && (form == model.ClaimFormObservation || form == model.ClaimFormGeneralization) {
				a := accFor(conditionsByEvidence[ids[0]].Label())
				obs := Observation{
					Result:       result,
					Fact:         f.ID,
					ClaimVersion: f.ClaimVersion,
					EvidenceIDs:  []string{ids[0]},
				}
				// The declared value stays visible even when the entry record
				// contradicts it: the conflict field carries both values, and
				// dropping the claim would hide what the writer actually said.
				if f.ObservedAt != nil {
					obs.ObservedAt = ptrTime(*f.ObservedAt)
				}
				if conflict != nil {
					c := *conflict
					obs.TimeConflict = &c
				}
				a.observations = append(a.observations, cellObs{
					obs:           obs,
					form:          form,
					at:            at,
					observedAt:    observed,
					observedKnown: observedKnown,
				})
				touchContrib(a, f, at)
				continue
			}
			// No condition-level result: no result tag, a cited original the
			// ledger has no row for, a form that was not declared as observation
			// or generalization (undeclared/hypothesis), or several originals.
			// Every touched condition keeps an untested cell.
			for _, label := range conditionLabels(f.EvidenceIDs, conditionsByEvidence) {
				touchContrib(accFor(label), f, at)
			}
		}
		// The generalization rule is judged after every condition group of
		// this selector exists: it counts the distinct non-empty conditions
		// that carry at least one attributable observation.
		enumerated := 0
		for cond, a := range byCondition {
			if len(a.observations) > 0 && strings.TrimSpace(cond) != "" {
				enumerated++
			}
		}
		for cond, a := range byCondition {
			cells = append(cells, buildCell(k.host, k.kind, k.selector, cond, a, enumerated >= 2))
		}
	}
	sortCells(cells)

	// Unattributed is a stable list: host, then selector kind, selector and
	// fact, so every rebuild produces the same rows.
	sort.SliceStable(unattributed, func(i, j int) bool {
		a, b := unattributed[i], unattributed[j]
		if a.Host != b.Host {
			return a.Host < b.Host
		}
		if a.SelectorKind != b.SelectorKind {
			return a.SelectorKind < b.SelectorKind
		}
		if a.Selector != b.Selector {
			return a.Selector < b.Selector
		}
		return a.Fact < b.Fact
	})

	cov := Coverage{Cells: cells, Unattributed: unattributed}
	for _, c := range cells {
		if c.Tested {
			cov.Tested++
			continue
		}
		cov.Untested++
		cov.BlindSpots = append(cov.BlindSpots, c)
	}
	// Cells are already sorted by Host/Selector/Condition, so the appended
	// blind spots keep the required stable order.
	sortCells(cov.BlindSpots)

	type hostAgg struct {
		tested    int
		untested  int
		selectors map[string]bool
	}
	byHost := make(map[string]*hostAgg)
	for _, c := range cells {
		h := byHost[c.Host]
		if h == nil {
			h = &hostAgg{selectors: make(map[string]bool)}
			byHost[c.Host] = h
		}
		if c.Tested {
			h.tested++
		} else {
			h.untested++
		}
		h.selectors[c.Selector] = true
	}
	hosts := make([]string, 0, len(byHost))
	for h := range byHost {
		hosts = append(hosts, h)
	}
	sort.Strings(hosts)
	for _, h := range hosts {
		agg := byHost[h]
		cov.Hosts = append(cov.Hosts, HostCoverage{
			Host:      h,
			Tested:    agg.tested,
			Untested:  agg.untested,
			Selectors: len(agg.selectors),
		})
	}
	return cov
}

// touchContrib records f as a cell contributor and folds its two time bases in.
// The newest contributor supplies an untested cell's Fact pointer, so a reader
// can find the discovery record; that pointer is an entry-order choice, not an
// observation-order claim.
func touchContrib(a *cellAcc, f model.Fact, at time.Time) {
	if !a.hasFact || preferContrib(f, at, a.fact, a.at) {
		a.fact, a.at, a.hasFact = f, at, true
	}
	if entered, ok := model.FactEnteredAt(f); ok && entered.After(a.lastEntered) {
		a.lastEntered = entered
	}
	if observed, ok := model.FactObservationOrder(f); ok {
		if observed.After(a.lastObserved) {
			a.lastObserved = observed
		}
	} else {
		a.observedGap++
	}
	if conflict := model.FactTimeConflict(f); conflict != nil {
		a.conflictCount++
		if len(a.conflicts) < coverageTimeConflicts {
			a.conflicts = append(a.conflicts, *conflict)
		}
	}
}

// fillCellTimes copies the accumulated entry/observation bases into the cell.
func fillCellTimes(c *Cell, a *cellAcc) {
	if !a.lastEntered.IsZero() {
		at := a.lastEntered
		c.LastEnteredAt = &at
	}
	if !a.lastObserved.IsZero() {
		at := a.lastObserved
		c.LastObservedAt = &at
	}
	c.ObservationUnknown = a.observedGap
	c.TimeConflicts = append([]model.TimeConflict(nil), a.conflicts...)
	c.TimeConflictCount = a.conflictCount
}

// buildCell folds one condition's accumulated observations into the cell. The
// display fields copy one observation: a satisfying claim form wins, then a
// usable declared observation time, then the ledger entry order as a display
// fallback (never as an observation-order claim); Observations keeps every
// result with its own original. Without observations the cell stays untested
// and Fact degrades to the newest contributing-fact pointer.
func buildCell(host, kind, selector, cond string, a *cellAcc, enumerated bool) Cell {
	c := Cell{
		Key:            cellKey(host, kind, selector, cond),
		Host:           host,
		SelectorKind:   kind,
		Selector:       selector,
		Condition:      cond,
		ConditionKnown: cond != "",
	}
	if len(a.observations) == 0 {
		c.Fact = a.fact.ID
		c.LastSeen = a.at
		fillCellTimes(&c, a)
		return c
	}
	obs := a.observations
	sort.SliceStable(obs, func(i, j int) bool {
		if obs[i].obs.Fact != obs[j].obs.Fact {
			return obs[i].obs.Fact < obs[j].obs.Fact
		}
		return obs[i].obs.ClaimVersion < obs[j].obs.ClaimVersion
	})
	best := obs[0]
	for _, o := range obs[1:] {
		if preferObs(o, best, enumerated) {
			best = o
		}
	}
	c.Tested = observationCounts(best.form, enumerated)
	c.Result = best.obs.Result
	c.Fact = best.obs.Fact
	c.ClaimVersion = best.obs.ClaimVersion
	c.EvidenceIDs = best.obs.EvidenceIDs
	c.LastSeen = best.at
	fillCellTimes(&c, a)
	for _, o := range obs {
		c.Observations = append(c.Observations, o.obs)
	}
	return c
}

// observationCounts reports whether one observation satisfies the assertion
// form rule for Tested. Only an explicitly declared observation counts
// unconditionally; a generalization counts only when its selector enumerates at
// least two distinct conditions with observations. An undeclared form (empty)
// never reaches this check because no observation is created for it, and a
// hypothesis never generates an observation at all.
func observationCounts(form string, enumerated bool) bool {
	switch form {
	case model.ClaimFormObservation:
		return true
	case model.ClaimFormGeneralization:
		return enumerated
	default:
		return false
	}
}

// preferObs reports whether o should supply the cell's display fields.
//
// A satisfying claim form wins over an unsatisfying one even when it is older.
// Then a dated observation (one the entry record does not contradict) wins over
// an undated one, and the later dated observation wins. If neither side has a
// usable observation time, the display falls back to the ledger entry order —
// and it is only a display choice: LastObservedAt stays nil and
// ObservationUnknown says the observation order is unknown.
func preferObs(o, best cellObs, enumerated bool) bool {
	sat, bestSat := observationCounts(o.form, enumerated), observationCounts(best.form, enumerated)
	if sat != bestSat {
		return sat
	}
	if o.observedKnown != best.observedKnown {
		return o.observedKnown
	}
	if o.observedKnown && !o.observedAt.Equal(best.observedAt) {
		return o.observedAt.After(best.observedAt)
	}
	if !o.observedKnown && !o.at.Equal(best.at) {
		return o.at.After(best.at)
	}
	return o.obs.Fact < best.obs.Fact
}

// preferContrib reports whether f should supply an untested cell's Fact
// pointer: the display time basis first (a dated row reads better), then the
// smaller fact id for determinism.
func preferContrib(f model.Fact, at time.Time, best model.Fact, bestAt time.Time) bool {
	if !at.Equal(bestAt) {
		return at.After(bestAt)
	}
	return f.ID < best.ID
}

// citeIDs deduplicates a fact's evidence citations, dropping empty ids, and
// returns them sorted so output is deterministic.
func citeIDs(evidenceIDs []string) []string {
	seen := make(map[string]bool, len(evidenceIDs))
	ids := make([]string, 0, len(evidenceIDs))
	for _, id := range evidenceIDs {
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

func cellKey(host, kind, selector, cond string) string {
	// Readable and copyable: a waiver is typed/pasted by a human from the
	// coverage panel, so the key cannot contain NUL or other invisible bytes.
	// '|' is not used by host identities, scope paths or condition labels.
	return host + "|" + kind + "|" + selector + "|" + cond
}

// hostOf takes the host identity recorded in entity_ref. Anything without the
// "host:" prefix leaves the host unknown (""), never inferred from prose or
// from another entity kind.
func hostOf(ref string) string {
	ref = strings.TrimSpace(ref)
	if !strings.HasPrefix(ref, "host:") {
		return ""
	}
	return strings.TrimSpace(strings.TrimPrefix(ref, "host:"))
}

// selectorOf maps a fact to the selector it tested. Nil applies_to is not an
// endpoint: a host-level legacy fact may only become a host cell. A host cell
// needs a recorded host identity; it never substitutes the scope value for the
// host, because Host is defined from entity_ref only.
func selectorOf(f model.Fact, host string) (kind, selector string, ok bool) {
	if f.AppliesTo == nil {
		if host == "" {
			return "", "", false
		}
		return model.ScopeHost, host, true
	}
	scopeKind := strings.ToLower(strings.TrimSpace(f.AppliesTo.Kind))
	switch scopeKind {
	case model.ScopeEndpoint, model.ScopePrefix:
		value := f.AppliesTo.Value
		if strings.TrimSpace(value) == "" {
			return "", "", false
		}
		return scopeKind, value, true
	case model.ScopeHost:
		if host == "" {
			return "", "", false
		}
		return model.ScopeHost, host, true
	default:
		return "", "", false
	}
}

// conditionLabels returns the distinct condition labels of the evidence a fact
// cites. Missing evidence rows and empty labels record no condition, so a fact
// with none contributes exactly one unknown-condition slot (""). A fact with
// several different labels contributes one cell per label.
func conditionLabels(evidenceIDs []string, byID map[string]*model.EvidenceConditions) []string {
	seen := make(map[string]bool, len(evidenceIDs))
	labels := make([]string, 0, len(evidenceIDs))
	for _, id := range evidenceIDs {
		cond := byID[id]
		label := cond.Label()
		if label == "" || seen[label] {
			continue
		}
		seen[label] = true
		labels = append(labels, label)
	}
	if len(labels) == 0 {
		return []string{""}
	}
	return labels
}

// ptrTime returns a copy of at for output fields, so a reader never shares the
// pointer with the ledger row.
func ptrTime(at time.Time) *time.Time { return &at }

// sortCells orders cells by host, selector, condition, then kind and key so
// every rebuild produces the same list.
func sortCells(cells []Cell) {
	sort.SliceStable(cells, func(i, j int) bool {
		a, b := cells[i], cells[j]
		if a.Host != b.Host {
			return a.Host < b.Host
		}
		if a.Selector != b.Selector {
			return a.Selector < b.Selector
		}
		if a.Condition != b.Condition {
			return a.Condition < b.Condition
		}
		if a.SelectorKind != b.SelectorKind {
			return a.SelectorKind < b.SelectorKind
		}
		return a.Key < b.Key
	})
}
