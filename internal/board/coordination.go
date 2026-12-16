package board

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

// Coordination is the read-only cross-direction view of the ledger: which
// entities several directions are working on at once, and which completed
// external actions changed an entity without a fact recording what changed.
//
// It exists because the ledger has no waitable coordination point between
// directions: two runs can act on the same host in the same minute and neither
// sees the other until one of them happens to write a fact. This projection does
// not create a lease or a gate. It makes the overlap visible on the same board
// the commander reads, and it reuses only recorded identities — an intent's
// interest_entity_refs, a fact's entity_ref, an action's entity_ref. Titles and
// prose are never parsed into an entity; a direction that recorded no ref is
// reported as unknown instead of being guessed onto some asset.
type Coordination struct {
	// Note states the derivation and the non-blocking contract once, next to the
	// rows, so a reader cannot mistake the list for a lease or a verdict.
	Note string `json:"note,omitempty"`
	// Entities is the bounded occupancy list, ordered by running directions
	// first. EntityTotal is the ledger-wide number of entities the projection
	// found; the list is a top-N of it.
	Entities    []EntityOccupancy `json:"entities,omitempty"`
	EntityTotal int               `json:"entity_total"`
	// Unreconciled are completed external actions on which nobody recorded what
	// changed: either the entity was recorded and no live fact on it was observed
	// at or after the completion, or no entity was recorded at all. It is a hint
	// to write a state fact, never a refusal, and it clears by itself once such a
	// fact is in the ledger.
	Unreconciled      []ActionReconcile `json:"unreconciled_actions,omitempty"`
	UnreconciledTotal int               `json:"unreconciled_total"`
	// RunningWithoutEntity are running directions whose interest_entity_refs is
	// empty. The board cannot place them on an entity and does not infer one
	// from their text, so they are listed as unknown; the count is ledger-wide.
	RunningWithoutEntity      []string `json:"running_without_entity,omitempty"`
	RunningWithoutEntityCount int      `json:"running_without_entity_count"`
}

// The two reasons a completed action has no recorded state fact. They are
// projection codes, not action states: the action row itself is untouched.
const (
	// ActionNoStateFact: the action recorded an entity and no live fact on that
	// entity was observed at or after the action completed.
	ActionNoStateFact = "no_fact"
	// ActionEntityUnknown: the action recorded no entity_ref, so no fact can be
	// matched to it. The board shows the association as unknown; it never
	// derives the entity from the action's name or reference.
	ActionEntityUnknown = "no_entity"
)

// coordinationNote is one sentence about derivation and one about the contract.
// It rides the board JSON (and so the commander round prompt) once, not per row.
const coordinationNote = "coordination 按账本记录的实体身份聚合（意图 interest_entity_refs、事实 entity_ref、动作 entity_ref），不从标题或正文推断实体；" +
	"last_fact_at 是平台记录的入账顺序（created_at），last_observed_at 是声明者填写且未被入账时间否定的观察时间（observed_at）；没有 observed_at 的材料只算入账、不能证明观察先后，observed_unknown 与 time_conflicts 列出这些材料；" +
	"unreconciled_actions 只是提示：动作已完成但同一实体之后没有有依据的观察，落一条带观察时间的状态事实即消失，不拦动作、不挡派发；" +
	"running_without_entity 列出没有记录实体的 running 意图，它们无法归到任何实体上。"

// The board is a bounded view; coordination follows the same rule.
const (
	coordinationEntities = 12
	coordinationRunning  = 8
	coordinationActions  = 5
	coordinationGaps     = 8
	coordinationUnknown  = 12
	// coordinationTimeConflicts bounds the contradictory time pairs shown per
	// row; TimeConflictCount keeps the ledger-wide number so a cut list cannot
	// read as "no other conflicts".
	coordinationTimeConflicts = 3
)

// EntityOccupancy is one recorded entity and who is on it. Running counts
// running directions whose interest_entity_refs names this entity; it is not a
// lease, and it does not stop the dispatcher from starting another one.
type EntityOccupancy struct {
	EntityRef string `json:"entity_ref"`
	// Running is the ledger-wide count; RunningIntents is its bounded id list.
	Running        int      `json:"running"`
	RunningIntents []string `json:"running_intents,omitempty"`
	// Actions are the external actions recorded on this entity, any state,
	// newest first. They are the other half of "who is acting on the same
	// entity": a done direction's action still tells a running one what changed.
	Actions []EntityAction `json:"actions,omitempty"`
	// Facts is how many live facts carry this entity_ref.
	Facts int `json:"facts,omitempty"`
	// LastFactAt is the newest ledger write time (created_at) of a live fact on
	// this entity: the platform's own entry order for those rows. It says nothing
	// about when the scene was observed, and for a corrected fact it is the row's
	// first creation time — the corrected assertion version's entry time is only
	// in the fact's history page.
	LastFactAt *time.Time `json:"last_fact_at,omitempty"`
	// LastObservedAt is the newest declared observation time that the ledger's
	// own entry record does not contradict. Nil means no evidenced observation
	// order at all; it is not the entry time.
	LastObservedAt *time.Time `json:"last_observed_at,omitempty"`
	// ObservedUnknown counts live facts whose observation order is unknown:
	// no observed_at, or an observed_at contradicted by the entry time.
	ObservedUnknown int `json:"observed_unknown,omitempty"`
	// TimeConflicts are the bounded pairs of contradictory times (declared
	// observation later than the recorded entry); both original values, their
	// sources and the difference are kept for the reader.
	TimeConflicts []model.TimeConflict `json:"time_conflicts,omitempty"`
	// TimeConflictCount is the ledger-wide number of such pairs on this entity.
	TimeConflictCount int `json:"time_conflict_count,omitempty"`
}

// EntityAction is one external action as seen from the entity it recorded.
type EntityAction struct {
	ID       string `json:"id"`
	IntentID string `json:"intent_id"`
	Name     string `json:"name"`
	State    string `json:"state"`
	// At is when the action was last resolved (completed/unknown), or when it
	// was registered while still started.
	At time.Time `json:"at"`
}

// ActionReconcile is one completed action with no recorded state fact.
type ActionReconcile struct {
	ActionID string `json:"action_id"`
	IntentID string `json:"intent_id"`
	Name     string `json:"name"`
	// EntityRef is what the action recorded; empty means unknown.
	EntityRef   string    `json:"entity_ref,omitempty"`
	CompletedAt time.Time `json:"completed_at"`
	// Status is ActionNoStateFact or ActionEntityUnknown.
	Status string `json:"status"`
	// LastEnteredAt / LastObservedAt are the entity's newest ledger entry and
	// newest evidenced observation at the time the gap was computed. They say
	// why the gap stayed: a later entry alone does not prove a later
	// observation, and an observation before Status=completed does not describe
	// the state the action left.
	LastEnteredAt  *time.Time `json:"last_entered_at,omitempty"`
	LastObservedAt *time.Time `json:"last_observed_at,omitempty"`
	// UnobservedFacts counts the entity's live facts without a usable
	// observation time; they cannot close this gap.
	UnobservedFacts int `json:"unobserved_facts,omitempty"`
	// TimeConflicts keeps the entity's contradictory time pairs so the reader
	// sees which values were not used for the comparison.
	TimeConflicts     []model.TimeConflict `json:"time_conflicts,omitempty"`
	TimeConflictCount int                  `json:"time_conflict_count,omitempty"`
	// Hint says what to record; it is a suggestion, not a state of the action.
	Hint string `json:"hint,omitempty"`
}

// coordinationOf builds the projection from one frozen ledger clone. limit is
// the board's list bound and only decides how many entity rows are shown.
func coordinationOf(db store.DB, limit int) *Coordination {
	if limit <= 0 {
		limit = 20
	}
	type entityStat struct {
		running       []string
		actions       []EntityAction
		facts         int
		lastEntered   time.Time
		lastObserved  time.Time
		observedGap   int
		conflicts     []model.TimeConflict
		conflictCount int
	}
	stats := map[string]*entityStat{}
	stat := func(ref string) *entityStat {
		e := stats[ref]
		if e == nil {
			e = &entityStat{}
			stats[ref] = e
		}
		return e
	}

	// Facts contribute the entity's existence, its live fact count, the
	// platform's entry order (created_at) and — only when the writer recorded a
	// usable observation time — the observation order. A withdrawn row is audit
	// material and is not state.
	for _, f := range db.Facts {
		ref := strings.TrimSpace(f.EntityRef)
		if ref == "" || f.Unusable() {
			continue
		}
		e := stat(ref)
		e.facts++
		if at, ok := model.FactEnteredAt(f); ok && at.After(e.lastEntered) {
			e.lastEntered = at
		}
		if at, ok := model.FactObservationOrder(f); ok {
			if at.After(e.lastObserved) {
				e.lastObserved = at
			}
		} else {
			// No observed_at, or an observation time the entry record
			// contradicts: unknown order, not "entered then observed".
			e.observedGap++
		}
		if c := model.FactTimeConflict(f); c != nil {
			e.conflictCount++
			if len(e.conflicts) < coordinationTimeConflicts {
				e.conflicts = append(e.conflicts, *c)
			}
		}
	}

	// Running directions: the recorded intent -> entity edge. A running
	// direction without refs goes to the unknown list; its title is not parsed.
	var withoutEntity []string
	for _, in := range db.Intents {
		if in.Status != model.StatusRunning {
			continue
		}
		seen := map[string]bool{}
		refs := make([]string, 0, len(in.InterestEntityRefs))
		for _, raw := range in.InterestEntityRefs {
			ref := strings.TrimSpace(raw)
			if ref == "" || seen[ref] {
				continue
			}
			seen[ref] = true
			refs = append(refs, ref)
		}
		if len(refs) == 0 {
			withoutEntity = append(withoutEntity, in.ID)
			continue
		}
		for _, ref := range refs {
			e := stat(ref)
			e.running = append(e.running, in.ID)
		}
	}

	// Actions contribute occupancy too: an action on an entity is evidence that
	// some direction is (or was) acting there, even if its direction is over.
	for _, a := range db.Actions {
		ref := strings.TrimSpace(a.EntityRef)
		if ref == "" {
			continue
		}
		e := stat(ref)
		e.actions = append(e.actions, EntityAction{ID: a.ID, IntentID: a.IntentID, Name: a.Name, State: a.State, At: a.UpdatedAt})
	}

	out := &Coordination{
		Note:                      coordinationNote,
		RunningWithoutEntityCount: len(withoutEntity),
	}
	out.EntityTotal = len(stats)
	refs := make([]string, 0, len(stats))
	for ref := range stats {
		refs = append(refs, ref)
	}
	sort.Slice(refs, func(i, j int) bool {
		a, b := stats[refs[i]], stats[refs[j]]
		if len(a.running) != len(b.running) {
			return len(a.running) > len(b.running)
		}
		if len(a.actions) != len(b.actions) {
			return len(a.actions) > len(b.actions)
		}
		if !a.lastEntered.Equal(b.lastEntered) {
			return a.lastEntered.After(b.lastEntered)
		}
		return refs[i] < refs[j]
	})
	shown := limit
	if shown > coordinationEntities {
		shown = coordinationEntities
	}
	for _, ref := range refs {
		if len(out.Entities) >= shown {
			break
		}
		e := stats[ref]
		row := EntityOccupancy{
			EntityRef: ref,
			Running:   len(e.running),
			Facts:     e.facts,
		}
		if n := len(e.running); n > 0 {
			if n > coordinationRunning {
				n = coordinationRunning
			}
			row.RunningIntents = append([]string(nil), e.running[:n]...)
		}
		if len(e.actions) > 0 {
			sort.SliceStable(e.actions, func(i, j int) bool { return e.actions[i].At.After(e.actions[j].At) })
			n := len(e.actions)
			if n > coordinationActions {
				n = coordinationActions
			}
			row.Actions = append([]EntityAction(nil), e.actions[:n]...)
		}
		if !e.lastEntered.IsZero() {
			at := e.lastEntered
			row.LastFactAt = &at
		}
		if !e.lastObserved.IsZero() {
			at := e.lastObserved
			row.LastObservedAt = &at
		}
		row.ObservedUnknown = e.observedGap
		row.TimeConflicts = append([]model.TimeConflict(nil), e.conflicts...)
		row.TimeConflictCount = e.conflictCount
		out.Entities = append(out.Entities, row)
	}

	// Reconciliation: every completed action, newest first. A gap is not "the
	// action failed"; it is "nobody recorded the state the action left behind".
	// Only an evidence-backed observation at or after the completion closes it:
	// the writer's observed_at, when the entry record does not contradict it. A
	// late ledger entry with no observation time proves nothing about the scene,
	// so it is not a state fact for this test.
	completed := make([]model.ExternalAction, 0, len(db.Actions))
	for _, a := range db.Actions {
		if a.State == model.ActionCompleted {
			completed = append(completed, a)
		}
	}
	sort.SliceStable(completed, func(i, j int) bool { return completed[i].UpdatedAt.After(completed[j].UpdatedAt) })
	for _, a := range completed {
		ref := strings.TrimSpace(a.EntityRef)
		at := a.UpdatedAt
		var row ActionReconcile
		var latest, entered time.Time
		var observedGap, conflictCount int
		var conflicts []model.TimeConflict
		if e, ok := stats[ref]; ok {
			latest = e.lastObserved
			entered = e.lastEntered
			observedGap = e.observedGap
			conflictCount = e.conflictCount
			conflicts = e.conflicts
		}
		switch {
		case ref == "":
			row = ActionReconcile{
				ActionID: a.ID, IntentID: a.IntentID, Name: a.Name, CompletedAt: at, Status: ActionEntityUnknown,
				Hint: fmt.Sprintf("completed action 没有关联状态事实：动作 %q 于 %s 完成，登记时没有 entity_ref，无法判断它落在哪个实体上。"+
					"若该动作改变了现场，落一条状态事实，并在后续动作登记时补 entity_ref。", a.Name, at.Format(time.RFC3339)),
			}
		case !latest.After(at):
			after := ""
			if !latest.IsZero() {
				after = fmt.Sprintf("该实体最近有依据的观察是 %s，早于完成时刻。", latest.Format(time.RFC3339))
			}
			unknown := ""
			if noTime := observedGap - conflictCount; noTime > 0 {
				unknown = fmt.Sprintf("另有 %d 条事实没有 observed_at（只有入账时间），不能证明是在变更之后观察的。", noTime)
			}
			conflict := ""
			if conflictCount > 0 {
				conflict = fmt.Sprintf("另有 %d 条观察时间晚于入账时间，原值并列在 time_conflicts 里，未参与比较。", conflictCount)
			}
			row = ActionReconcile{
				ActionID: a.ID, IntentID: a.IntentID, Name: a.Name, EntityRef: ref, CompletedAt: at, Status: ActionNoStateFact,
				UnobservedFacts: observedGap, TimeConflicts: append([]model.TimeConflict(nil), conflicts...),
				TimeConflictCount: conflictCount,
				Hint: fmt.Sprintf("completed action 没有关联状态事实：动作 %q 于 %s 完成，实体 %s 在此之后没有有依据的观察。%s%s%s"+
					"若现场已重置或变更，落一条带观察时间的「%s 于 %s 重置/变更，旧假设作废」的事实。",
					a.Name, at.Format(time.RFC3339), ref, after, unknown, conflict, ref, at.Format(time.RFC3339)),
			}
		default:
			continue
		}
		if !entered.IsZero() {
			value := entered
			row.LastEnteredAt = &value
		}
		if !latest.IsZero() {
			value := latest
			row.LastObservedAt = &value
		}
		out.UnreconciledTotal++
		if len(out.Unreconciled) < coordinationGaps {
			out.Unreconciled = append(out.Unreconciled, row)
		}
	}

	if n := len(withoutEntity); n > 0 {
		if n > coordinationUnknown {
			n = coordinationUnknown
		}
		out.RunningWithoutEntity = append([]string(nil), withoutEntity[:n]...)
	}

	if out.EntityTotal == 0 && out.UnreconciledTotal == 0 && out.RunningWithoutEntityCount == 0 {
		return nil
	}
	return out
}
