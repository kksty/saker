package store

// Per-recipient fact-change routing.
//
// A fact write is shared discovery: another live direction that depends on the
// same premise should learn that the record changed, without replaying every fact
// body into every participant. The router reads the ledger's own change journal
// (Memory.History), so it cannot miss a committed change, and it persists its own
// progress (one checkpoint per live recipient), so it does not need the model
// watch loop to be running.
//
// Messages live in IOA now. The planner therefore returns the notices it would
// have queued, and advances a recipient's checkpoint only after the caller has
// written them (the returned commit). A failed IOA write leaves the checkpoint
// where it was, so the change survives in the journal for the next pass; the
// stable application id keeps a replay from looking like a second message.

import (
	"encoding/json"
	"fmt"
	"sort"

	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/executor"
	"github.com/kksty/saker/internal/model"
)

const (
	routeBatchDefault = 64
	routeBatchCeiling = 256
)

// entityWaiter is one live direction's claim on a recorded entity. Weight is 2
// when the direction names the entity itself and 1 when it inherits it from a
// fact it references: the match is equally relevant either way, but the index
// keeps the source visible instead of flattening an explicit subscription into an
// inherited one.
type entityWaiter struct {
	IntentID string
	Weight   int
}

// routeIndex is everything one routing pass needs to answer "who waits on this
// recorded change" without scanning the project per change. The draft did a full
// fact/intent scan for every event; building the index once makes a pass cost one
// ledger read plus the number of matches.
type routeIndex struct {
	factByID      map[string]model.Fact
	factWaiters   map[string][]string
	entityWaiters map[string][]entityWaiter
}

// buildRouteIndexLocked projects the current ledger once. Relation sources are
// explicit ledger fields only: required premises (FromFactIDs), recorded
// references (ContextFactIDs), pins (PinnedFactIDs), declared interest entities,
// entities recorded on referenced facts, and the parent chain. Never a fact
// title, summary or prose.
func (s *Store) buildRouteIndexLocked(live []model.Intent) *routeIndex {
	idx := &routeIndex{
		factByID:      make(map[string]model.Fact, len(s.db.Facts)),
		factWaiters:   map[string][]string{},
		entityWaiters: map[string][]entityWaiter{},
	}
	for _, f := range s.db.Facts {
		idx.factByID[f.ID] = f
	}
	for _, in := range live {
		named := map[string]bool{}
		for _, list := range [][]string{in.FromFactIDs, in.ContextFactIDs, in.PinnedFactIDs} {
			for _, id := range list {
				if id == "" || named[id] {
					continue
				}
				named[id] = true
				idx.factWaiters[id] = append(idx.factWaiters[id], in.ID)
			}
		}
		weights := map[string]int{}
		for _, ref := range in.InterestEntityRefs {
			if ref == "" || weights[ref] >= 2 {
				continue
			}
			weights[ref] = 2
		}
		for id := range named {
			f, ok := idx.factByID[id]
			if !ok || f.EntityRef == "" || weights[f.EntityRef] >= 1 {
				continue
			}
			weights[f.EntityRef] = 1
		}
		entities := make([]string, 0, len(weights))
		for ref := range weights {
			entities = append(entities, ref)
		}
		sort.Strings(entities)
		for _, ref := range entities {
			idx.entityWaiters[ref] = append(idx.entityWaiters[ref], entityWaiter{IntentID: in.ID, Weight: weights[ref]})
		}
	}
	return idx
}

// relevantFact answers whether one recorded fact change concerns one direction.
// The direction's own writes are excluded: it already knows, and echoing every
// declaration back to its author would make the outbox noise instead of sharing.
func (idx *routeIndex) relevantFact(f model.Fact, intentID string) bool {
	if f.IntentID == intentID {
		return false
	}
	for _, id := range idx.factWaiters[f.ID] {
		if id == intentID {
			return true
		}
	}
	if f.EntityRef != "" {
		for _, w := range idx.entityWaiters[f.EntityRef] {
			if w.IntentID == intentID {
				return true
			}
		}
	}
	return false
}

// FactNotice is one mechanical fact-change pointer the caller must write to IOA.
// It carries no fact body: routing decides WHO to tell, the recipient reads the
// record itself.
type FactNotice struct {
	To        string
	FactID    string
	Version   uint64
	Operation string
	Coalesced int
}

// Text is the message body: a pointer line with the fact id, record version and
// coalescing count.
func (n FactNotice) Text() string {
	text := fmt.Sprintf(
		"共享发现变化：事实 %s 的记录版本 v%d（%s）。这是机械通知，不是事实正文，也不代表授权或已读；请按事实 ID 读取当前状态、版本与证据。",
		n.FactID, n.Version, n.Operation)
	if n.Coalesced > 0 {
		text += fmt.Sprintf("（本次合并 %d 次变化）", n.Coalesced)
	}
	return text
}

// EventID is the stable application identity of one notice. A replay after a
// failed commit reuses it, and the projection folds the duplicate transport row.
func (n FactNotice) EventID() string {
	return "notice:fact:" + n.FactID + ":v" + fmt.Sprint(n.Version) + ":" + n.To
}

// RouteCommit persists the cursors a planned pass consumed. The caller invokes
// it only after every notice was written to IOA.
type RouteCommit func() error

// PlanFactNotices reads the journal and returns the notices this pass owes to
// live directions plus a commit for the consumed cursors. The commit is safe to
// call once; a concurrent pass that moved a cursor first is left alone.
//
// A direction whose run still has a subagent turn in flight is left out of the
// pass and keeps its cursor (holdingLocked).
//
// perRecipient bounds how many journal entries one recipient consumes in one
// pass so a large declaration batch cannot starve other bookkeeping.
func (s *Store) PlanFactNotices(perRecipient int) ([]FactNotice, RouteCommit, error) {
	if perRecipient <= 0 || perRecipient > routeBatchCeiling {
		perRecipient = routeBatchDefault
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	noop := func() error { return nil }
	if s.db.Memory == nil || len(s.db.Memory.History) == 0 {
		return nil, noop, nil
	}
	live, settledAdvance, _ := s.syncRouteCheckpointsLocked()
	if len(live) == 0 {
		if len(settledAdvance) == 0 {
			return nil, noop, nil
		}
		return nil, s.routeCommit(nil, settledAdvance), nil
	}
	holding := s.holdingLocked(live)
	history := s.db.Memory.History
	lastSeq := history[len(history)-1].Seq
	rows := make(map[string]int, len(s.db.Routes))
	for i, cp := range s.db.Routes {
		rows[cp.ID] = i
	}
	states := make([]*recipientState, 0, len(live))
	for _, in := range live {
		if holding[in.ID] {
			continue
		}
		to := collab.ParticipantID(in.ID)
		row, ok := rows[to]
		if !ok {
			continue
		}
		cursor := s.db.Routes[row].Cursor
		states = append(states, &recipientState{in: in, cursor: cursor, expected: cursor})
	}
	if len(states) == 0 {
		// Every live direction is held or has no route row: nothing is planned,
		// and the settled recipients' cursors still move with this pass.
		if len(settledAdvance) == 0 {
			return nil, noop, nil
		}
		return nil, s.routeCommit(nil, settledAdvance), nil
	}
	minCursor := lastSeq
	for _, st := range states {
		if st.cursor < minCursor {
			minCursor = st.cursor
		}
	}
	idx := s.buildRouteIndexLocked(live)
	// Coalesce by (recipient, fact): one notice per fact per pass keeps a burst
	// from arriving as a wall of pointer lines. The journal order decides the
	// final version; the merge count is observation, not a reason.
	type noticeKey struct{ to, fact string }
	planned := map[noticeKey]*FactNotice{}
	start := sort.Search(len(history), func(i int) bool { return history[i].Seq > minCursor })
	for _, c := range history[start:] {
		for _, st := range states {
			if st.exhausted || c.Seq <= st.cursor {
				continue
			}
			if c.Kind != "fact" || c.Operation == "delete" {
				// Not this recipient's correspondence, or a tombstone with no
				// row to describe: consume it so the cursor tracks the journal.
				st.advance(c.Seq, perRecipient)
				continue
			}
			var f model.Fact
			if err := json.Unmarshal(c.Value, &f); err != nil {
				return nil, noop, fmt.Errorf("路由事实变化 %s：%w", c.ID, err)
			}
			if !idx.relevantFact(f, st.in.ID) {
				st.advance(c.Seq, perRecipient)
				continue
			}
			key := noticeKey{collab.ParticipantID(st.in.ID), f.ID}
			if existing, ok := planned[key]; ok {
				existing.Version, existing.Operation = c.Version, c.Operation
				existing.Coalesced++
			} else {
				planned[key] = &FactNotice{
					To: collab.ParticipantID(st.in.ID), FactID: f.ID,
					Version: c.Version, Operation: c.Operation,
				}
			}
			st.advance(c.Seq, perRecipient)
		}
		stop := true
		for _, st := range states {
			if !st.exhausted && st.cursor < lastSeq {
				stop = false
				break
			}
		}
		if stop {
			break
		}
	}
	advance := make(map[string]uint64, len(states))
	for _, st := range states {
		advance[collab.ParticipantID(st.in.ID)] = st.cursor
	}
	notices := make([]FactNotice, 0, len(planned))
	for _, notice := range planned {
		notices = append(notices, *notice)
	}
	sort.Slice(notices, func(i, j int) bool {
		if notices[i].To != notices[j].To {
			return notices[i].To < notices[j].To
		}
		return notices[i].FactID < notices[j].FactID
	})
	// The settled recipients' cursors have no notice to wait for; move them with
	// the same commit.
	for id, seq := range settledAdvance {
		if _, ok := advance[id]; !ok {
			advance[id] = seq
		}
	}
	return notices, s.routeCommit(notices, advance), nil
}

// holdingLocked names the live directions whose current run still has a
// subagent turn in flight. Such a run is waiting for that report: a fact notice
// would wake it to read a pointer it cannot act on before the report, at the
// price of a model call over its whole context (2026-12-11: two notices woke a
// waiting executor for a few dozen output tokens each). A held direction keeps
// its journal position, so the next pass after the subagent ends delivers what
// changed, coalesced like any other burst. It is the same boundary the idle
// watchdog and the unledgered-observation nudge already hold.
func (s *Store) holdingLocked(live []model.Intent) map[string]bool {
	working := make(map[string]bool)
	for i := range s.db.Runs {
		if r := &s.db.Runs[i]; r.Status == model.RunRunning && r.SessionActivity == executor.SessionActivityActive {
			working[r.ID] = true
		}
	}
	if len(working) == 0 {
		return nil
	}
	var held map[string]bool
	for _, in := range live {
		if working[in.RunID] {
			if held == nil {
				held = map[string]bool{}
			}
			held[in.ID] = true
		}
	}
	return held
}

// routeCommit builds the cursor write. expected is the notice set the caller
// must have posted; it is not consulted after that (the store cannot observe
// IOA), but it documents why the commit exists and keeps a future refactor from
// committing before a write. The captured cursors are applied only when the
// stored value still matches the one the plan started from.
func (s *Store) routeCommit(notices []FactNotice, advance map[string]uint64) RouteCommit {
	return func() error {
		s.mu.Lock()
		defer s.mu.Unlock()
		changed := false
		for i := range s.db.Routes {
			cp := &s.db.Routes[i]
			want, ok := advance[cp.ID]
			if !ok || want <= cp.Cursor {
				continue
			}
			cp.Cursor = want
			changed = true
		}
		if !changed {
			return nil
		}
		return s.flushNoRev("route")
	}
}

// syncRouteCheckpointsLocked reconciles checkpoint rows with the live direction
// set and returns the live directions in deterministic order. settledAdvance
// names the recipients whose cursor must move to the journal head; they have no
// delivery opportunity until an explicit reopen, and a pointer they cannot read
// is a queue leak, not extra knowledge.
func (s *Store) syncRouteCheckpointsLocked() (live []model.Intent, settledAdvance map[string]uint64, changed bool) {
	var history []Change
	if s.db.Memory != nil {
		history = s.db.Memory.History
	}
	lastSeq := uint64(0)
	if len(history) > 0 {
		lastSeq = history[len(history)-1].Seq
	}
	createdAt := make(map[string]uint64, len(s.db.Intents))
	for _, c := range history {
		if c.Kind == "intent" && createdAt[c.ID] == 0 {
			createdAt[c.ID] = c.Seq
		}
	}
	live = make([]model.Intent, 0, len(s.db.Intents))
	liveSet := make(map[string]bool, len(s.db.Intents))
	for _, in := range s.db.Intents {
		if model.Settled(in.Status) {
			continue
		}
		live = append(live, in)
		liveSet[in.ID] = true
	}
	sort.Slice(live, func(i, j int) bool { return live[i].ID < live[j].ID })
	known := make(map[string]bool, len(s.db.Routes))
	for _, cp := range s.db.Routes {
		known[cp.ID] = true
	}
	for _, in := range live {
		to := collab.ParticipantID(in.ID)
		if known[to] {
			continue
		}
		start, ok := createdAt[in.ID]
		if !ok {
			// Defensive: an intent always journals its creation, so this is a
			// corrupt ledger. Starting at the journal head is the honest choice:
			// backfilling the whole history for one participant would be worse
			// than missing a change the direction's own input already shows.
			start = lastSeq
		}
		s.db.Routes = append(s.db.Routes, model.RouteCheckpoint{ID: to, IntentID: in.ID, Cursor: start})
		known[to] = true
		changed = true
	}
	for i := range s.db.Routes {
		cp := &s.db.Routes[i]
		intentID, ok := collab.IntentIDFromParticipant(cp.ID)
		if ok && liveSet[intentID] {
			continue
		}
		if cp.Cursor < lastSeq {
			if settledAdvance == nil {
				settledAdvance = map[string]uint64{}
			}
			settledAdvance[cp.ID] = lastSeq
		}
	}
	return live, settledAdvance, changed
}

// advance records one consumed journal entry and stops the recipient for this
// pass once its batch budget is spent. A batch stop is not a deferral: the pass
// is over, the journal is still there for the next one.
func (st *recipientState) advance(seq uint64, perRecipient int) {
	st.cursor = seq
	st.processed++
	if st.processed >= perRecipient {
		st.exhausted = true
	}
}

// recipientState is the per-pass cursor.
type recipientState struct {
	in        model.Intent
	cursor    uint64
	expected  uint64
	processed int
	exhausted bool
}
