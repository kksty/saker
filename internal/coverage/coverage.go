package coverage

import (
	"sort"
	"strings"
	"time"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

type Observation struct {
	Result       string              `json:"result"`
	Fact         string              `json:"fact"`
	ClaimVersion uint64              `json:"claim_version"`
	EvidenceIDs  []string            `json:"evidence_ids,omitempty"`
	ObservedAt   *time.Time          `json:"observed_at,omitempty"`
	TimeConflict *model.TimeConflict `json:"time_conflict,omitempty"`
}

type UnattributedEvidence struct {
	Host         string   `json:"host"`
	SelectorKind string   `json:"selector_kind"`
	Selector     string   `json:"selector"`
	Fact         string   `json:"fact"`
	ClaimVersion uint64   `json:"claim_version"`
	EvidenceIDs  []string `json:"evidence_ids,omitempty"`
	Conditions   []string `json:"conditions,omitempty"`
}

type Cell struct {
	Key                string               `json:"key"`
	Host               string               `json:"host"`
	SelectorKind       string               `json:"selector_kind"`
	Selector           string               `json:"selector"`
	Condition          string               `json:"condition,omitempty"`
	ConditionKnown     bool                 `json:"condition_known"`
	Result             string               `json:"result,omitempty"`
	Tested             bool                 `json:"tested"`
	Fact               string               `json:"fact,omitempty"`
	EvidenceIDs        []string             `json:"evidence_ids,omitempty"`
	LastSeen           time.Time            `json:"last_seen"`
	LastEnteredAt      *time.Time           `json:"last_entered_at,omitempty"`
	LastObservedAt     *time.Time           `json:"last_observed_at,omitempty"`
	ObservationUnknown int                  `json:"observation_unknown,omitempty"`
	TimeConflicts      []model.TimeConflict `json:"time_conflicts,omitempty"`
	TimeConflictCount  int                  `json:"time_conflict_count,omitempty"`
	Observations       []Observation        `json:"observations,omitempty"`
	ClaimVersion       uint64               `json:"claim_version,omitempty"`
}

type Coverage struct {
	Cells        []Cell                 `json:"cells"`
	Tested       int                    `json:"tested"`
	Untested     int                    `json:"untested"`
	BlindSpots   []Cell                 `json:"blind_spots"`
	Hosts        []HostCoverage         `json:"hosts"`
	Unattributed []UnattributedEvidence `json:"unattributed,omitempty"`
}

type HostCoverage struct {
	Host      string `json:"host"`
	Tested    int    `json:"tested"`
	Untested  int    `json:"untested"`
	Selectors int    `json:"selectors"`
}

type cellObs struct {
	obs           Observation
	form          string
	at            time.Time
	observedAt    time.Time
	observedKnown bool
}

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

const coverageTimeConflicts = 3

func Build(db store.DB) Coverage {
	conditionsByEvidence := make(map[string]*model.EvidenceConditions, len(db.Evidence))
	for i := range db.Evidence {
		e := &db.Evidence[i]
		conditionsByEvidence[e.ID] = e.Conditions
	}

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
			for _, label := range conditionLabels(f.EvidenceIDs, conditionsByEvidence) {
				touchContrib(accFor(label), f, at)
			}
		}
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

func preferContrib(f model.Fact, at time.Time, best model.Fact, bestAt time.Time) bool {
	if !at.Equal(bestAt) {
		return at.After(bestAt)
	}
	return f.ID < best.ID
}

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
	return host + "|" + kind + "|" + selector + "|" + cond
}

func hostOf(ref string) string {
	ref = strings.TrimSpace(ref)
	if !strings.HasPrefix(ref, "host:") {
		return ""
	}
	return strings.TrimSpace(strings.TrimPrefix(ref, "host:"))
}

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
	case model.ScopeService:
		value := strings.TrimSpace(f.AppliesTo.Value)
		if host == "" || value == "" {
			return "", "", false
		}
		return model.ScopeService, value, true
	case model.ScopeHost:
		if host == "" {
			return "", "", false
		}
		return model.ScopeHost, host, true
	default:
		return "", "", false
	}
}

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

func ptrTime(at time.Time) *time.Time { return &at }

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
