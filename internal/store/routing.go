package store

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

type entityWaiter struct {
	IntentID string
	Weight   int
}

type routeIndex struct {
	factByID      map[string]model.Fact
	factWaiters   map[string][]string
	entityWaiters map[string][]entityWaiter
}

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

type FactNotice struct {
	To        string
	FactID    string
	Version   uint64
	Operation string
	Coalesced int
}

func (n FactNotice) Text() string {
	text := fmt.Sprintf(
		"共享发现变化：事实 %s 的记录版本 v%d（%s）。这是机械通知，不是事实正文，也不代表授权或已读；请按事实 ID 读取当前状态、版本与证据。",
		n.FactID, n.Version, n.Operation)
	if n.Coalesced > 0 {
		text += fmt.Sprintf("（本次合并 %d 次变化）", n.Coalesced)
	}
	return text
}

func (n FactNotice) EventID() string {
	return "notice:fact:" + n.FactID + ":v" + fmt.Sprint(n.Version) + ":" + n.To
}

type RouteCommit func() error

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
	type noticeKey struct{ to, fact string }
	planned := map[noticeKey]*FactNotice{}
	start := sort.Search(len(history), func(i int) bool { return history[i].Seq > minCursor })
	for _, c := range history[start:] {
		for _, st := range states {
			if st.exhausted || c.Seq <= st.cursor {
				continue
			}
			if c.Kind != "fact" || c.Operation == "delete" {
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
	for id, seq := range settledAdvance {
		if _, ok := advance[id]; !ok {
			advance[id] = seq
		}
	}
	return notices, s.routeCommit(notices, advance), nil
}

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

func (st *recipientState) advance(seq uint64, perRecipient int) {
	st.cursor = seq
	st.processed++
	if st.processed >= perRecipient {
		st.exhausted = true
	}
}

type recipientState struct {
	in        model.Intent
	cursor    uint64
	expected  uint64
	processed int
	exhausted bool
}
