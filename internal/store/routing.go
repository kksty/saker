package store

// Durable per-recipient fact-change outbox (docs/32 stage 1B).
//
// A fact write is shared discovery: another direction that depends on the same
// premise should learn that the record changed, without replaying every fact body
// into every participant. The router reads the ledger's own change journal
// (Memory.History), so it cannot miss a committed change, and it persists its own
// progress, so it does not need the model watch loop to be running.
//
// One checkpoint row per live recipient keeps the cursor. The cursor advances
// only after the change was queued/coalesced or proven unrelated; a full queue
// leaves it alone (Deferred) so the change is retried instead of dropped. The
// notice body is a pointer (fact id, record version, change operation), never the
// fact text: routing decides WHO to tell, the recipient reads the record itself.

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/model"
)

// ErrMessageBackpressure means the recipient's queue is at its declared bound.
// It is a retryable, explicit refusal: the sender keeps its bytes and the caller
// reports the queue, instead of the ledger silently growing or the message
// disappearing.
var ErrMessageBackpressure = errors.New("收件队列容量已满，请稍后用同一幂等键重试")

const (
	// MaxQueuedMessages and MaxQueuedBytes bound one recipient's queue. They are
	// admission limits, not retention policy: durable rows are never swept.
	MaxQueuedMessages = 512
	MaxQueuedBytes    = 2 << 20

	routeBatchDefault = 64
	routeBatchCeiling = 256

	// noticeKeySep separates the recipient from the fact id in coalescing keys.
	// Neither id contains NUL, so the concatenation cannot collide.
	noticeKeySep = "\x00"
)

// QueueStats is one recipient's observable backlog: what is waiting, how much of
// the byte budget it uses, whether the router had to defer a change, and where its
// checkpoint stands. Cursor is a journal sequence, not a read receipt.
type QueueStats struct {
	Recipient string     `json:"recipient"`
	Pending   int        `json:"pending"`
	Bytes     int        `json:"bytes"`
	Oldest    *time.Time `json:"oldest,omitempty"`
	Deferred  bool       `json:"deferred"`
	Cursor    uint64     `json:"cursor"`
}

// queueStatsForLocked counts queue pressure for the requested recipients in one
// message scan. The router and the API both need several recipients at once, and
// a scan per recipient would make reporting cost grow with the roster.
func (s *Store) queueStatsForLocked(recipients map[string]bool) map[string]QueueStats {
	return s.queueStatsWithUnknownLocked(recipients, true)
}

// deliverableQueueStatsLocked is the admission count: only rows that can still
// be delivered on their own. An unknown row is a dead letter until its sender
// retries with the same key (AddMessage requeues it then); counting it against
// the 512-row budget let dead letters 429 a recipient whose queue held nothing
// deliverable. The console view keeps showing all three states.
func (s *Store) deliverableQueueStatsLocked(to string) QueueStats {
	return s.queueStatsWithUnknownLocked(map[string]bool{to: true}, false)[to]
}

func (s *Store) queueStatsWithUnknownLocked(recipients map[string]bool, includeUnknown bool) map[string]QueueStats {
	out := make(map[string]QueueStats, len(recipients))
	for to := range recipients {
		out[to] = QueueStats{Recipient: to}
	}
	for _, m := range s.db.Messages {
		q, ok := out[m.ToParticipantID]
		if !ok {
			continue
		}
		// queued and sending always occupy the budget; unknown only for display.
		switch {
		case m.Status == model.MessageQueued || m.Status == model.MessageSending:
		case includeUnknown && m.Status == model.MessageUnknown:
		default:
			continue
		}
		q.Pending++
		q.Bytes += len(m.Text)
		if q.Oldest == nil || m.CreatedAt.Before(*q.Oldest) {
			at := m.CreatedAt
			q.Oldest = &at
		}
		out[m.ToParticipantID] = q
	}
	for _, cp := range s.db.Routes {
		q, ok := out[cp.ID]
		if !ok {
			continue
		}
		q.Deferred, q.Cursor = cp.Deferred, cp.Cursor
		out[cp.ID] = q
	}
	return out
}

// queueStatsLocked is the single-recipient shape used by admission.
func (s *Store) queueStatsLocked(to string) QueueStats {
	return s.queueStatsForLocked(map[string]bool{to: true})[to]
}

// QueueStatus reports every queue that is worth showing: a live direction's
// checkpoint (even when empty) and any recipient that still holds a
// queued/in-flight row. A settled direction with nothing queued is omitted: it
// cannot be sent to or deliver, so a zero row would only be roster noise. A
// settled direction that still holds a queued notice is shown, because the store
// reconciles that row on the next routing pass rather than hiding it.
func (s *Store) QueueStatus(recipient string) []QueueStats {
	s.mu.RLock()
	defer s.mu.RUnlock()
	live := make(map[string]bool, len(s.db.Intents))
	for _, in := range s.db.Intents {
		if !model.Settled(in.Status) {
			live[collab.ParticipantID(in.ID)] = true
		}
	}
	wanted := map[string]bool{}
	for _, cp := range s.db.Routes {
		if live[cp.ID] {
			wanted[cp.ID] = true
		}
	}
	for _, m := range s.db.Messages {
		switch m.Status {
		case model.MessageQueued, model.MessageSending, model.MessageUnknown:
			wanted[m.ToParticipantID] = true
		}
	}
	out := []QueueStats{}
	for to := range wanted {
		if recipient != "" && to != recipient {
			continue
		}
		out = append(out, s.queueStatsLocked(to))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Recipient < out[j].Recipient })
	return out
}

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
	// intentSubscribers maps a changed intent id to the live directions that
	// explicitly subscribed to it, with the journal sequence at which each
	// subscription was added. It is the swarm mode's explicit edge; the implicit
	// edges (shared premise/reference/entity) are answered by
	// factWaiters/entityWaiters in intentRecipients.
	intentSubscribers map[string][]intentSubscriber
	queued            map[string]int
	queuedIntents     map[string]int
}

// intentFactRefs lists the recorded fact references that make a direction a
// watcher of a fact. Sources are included for autonomously registered
// directions: the registrant named them as the basis, so a later change to one
// is relevant even when the direction did not also copy it into context refs.
func intentFactRefs(in model.Intent) []string {
	out := make([]string, 0, len(in.FromFactIDs)+len(in.ContextFactIDs)+len(in.PinnedFactIDs)+len(in.Sources))
	out = append(out, in.FromFactIDs...)
	out = append(out, in.ContextFactIDs...)
	out = append(out, in.PinnedFactIDs...)
	for _, source := range in.Sources {
		if source.Kind == model.IntentSourceFact {
			out = append(out, source.ID)
		}
	}
	return out
}

// buildRouteIndexLocked projects the current ledger once. Relation sources are
// explicit ledger fields only: required premises (FromFactIDs), recorded
// references (ContextFactIDs), pins (PinnedFactIDs), declared interest entities,
// entities recorded on referenced facts, explicit subscriptions to other
// directions, and the parent chain. Never a fact title, summary or prose.
func (s *Store) buildRouteIndexLocked(live []model.Intent) *routeIndex {
	idx := &routeIndex{
		factByID:          make(map[string]model.Fact, len(s.db.Facts)),
		factWaiters:       map[string][]string{},
		entityWaiters:     map[string][]entityWaiter{},
		intentSubscribers: map[string][]intentSubscriber{},
		queued:            map[string]int{},
		queuedIntents:     map[string]int{},
	}
	for _, f := range s.db.Facts {
		idx.factByID[f.ID] = f
	}
	for _, in := range live {
		named := map[string]bool{}
		for _, id := range intentFactRefs(in) {
			if id == "" || named[id] {
				continue
			}
			named[id] = true
			idx.factWaiters[id] = append(idx.factWaiters[id], in.ID)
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
		seenSub := map[string]bool{}
		for _, target := range in.SubscribedIntentIDs {
			if target == "" || target == in.ID || seenSub[target] {
				continue
			}
			seenSub[target] = true
			idx.intentSubscribers[target] = append(idx.intentSubscribers[target], intentSubscriber{
				IntentID: in.ID,
				Since:    in.SubscriptionCursors[target],
			})
		}
	}
	for i, m := range s.db.Messages {
		if m.Status != model.MessageQueued {
			continue
		}
		if m.NoticeFactID != "" {
			idx.queued[m.ToParticipantID+noticeKeySep+m.NoticeFactID] = i
		}
		if m.Kind == model.NoticeKindIntent && m.NoticeIntentID != "" {
			idx.queuedIntents[m.ToParticipantID+noticeKeySep+m.NoticeIntentID] = i
		}
	}
	return idx
}

// intentSubscriber is one explicit edge plus the point it starts at. A
// subscription added later must not replay the target's whole history.
type intentSubscriber struct {
	IntentID string
	Since    uint64
}

// intentRecipients answers which live directions should learn that one
// direction changed. Explicit subscriptions are one edge; the rest are the
// ledger's own relations: a direction that cites a premise/reference/entity the
// changed direction also names is working on the same material. The registrant's
// own direction and the changed direction are excluded: echoing a step back to
// the actor that just took it is noise, and the changed row is already its own
// current state. seq is the change being routed; an explicit subscription only
// covers changes after its own cursor.
func (idx *routeIndex) intentRecipients(changed model.Intent, seq uint64) map[string]bool {
	out := map[string]bool{}
	mark := func(id string) {
		if id != "" && id != changed.ID {
			out[id] = true
		}
	}
	for _, id := range intentFactRefs(changed) {
		for _, waiter := range idx.factWaiters[id] {
			mark(waiter)
		}
		if f, ok := idx.factByID[id]; ok && f.EntityRef != "" {
			for _, waiter := range idx.entityWaiters[f.EntityRef] {
				mark(waiter.IntentID)
			}
		}
	}
	for _, ref := range changed.InterestEntityRefs {
		for _, waiter := range idx.entityWaiters[ref] {
			mark(waiter.IntentID)
		}
	}
	for _, subscriber := range idx.intentSubscribers[changed.ID] {
		if seq > subscriber.Since {
			mark(subscriber.IntentID)
		}
	}
	if own := intentOfParticipant(changed.CreatedBy); own != "" {
		delete(out, own)
	}
	if own := intentOfParticipant(changed.ClaimedBy); own != "" {
		delete(out, own)
	}
	return out
}

// intentOfParticipant maps "pt_in_x" to "in_x". It is used only to keep a
// direction from receiving a notice about a step it just registered itself.
func intentOfParticipant(participant string) string {
	id, _ := collab.IntentIDFromParticipant(participant)
	return id
}

// intentChangeLabel names the four ledger operations the swarm outbox delivers.
// It reads the change's own field list plus the row after the change; a
// dispatch transition (claimed -> running) is deliberately not one of them: the
// claim notice was already delivered when the executor reserved the direction.
func intentChangeLabel(changed model.Intent, operation string, fields []string) (string, bool) {
	if operation == "create" {
		if changed.ClaimedBy != "" {
			return "登记并认领", true
		}
		return "登记", true
	}
	if operation != "update" {
		return "", false
	}
	claimedField, statusField := false, false
	for _, field := range fields {
		switch field {
		case "claimed_by":
			claimedField = true
		case "status":
			statusField = true
		}
	}
	switch {
	case claimedField && changed.Status == model.StatusClaimed && changed.ClaimedBy != "":
		return "认领", true
	case claimedField && changed.Status == model.StatusPending && changed.ClaimedBy == "":
		return "释放", true
	case statusField && settledStatus(changed.Status):
		return "收口", true
	}
	return "", false
}

func settledStatus(status string) bool {
	switch status {
	case model.StatusDone, model.StatusFailed, model.StatusReviewFailed, model.StatusParked:
		return true
	}
	return false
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

func factNoticeText(factID string, version uint64, operation string) string {
	return fmt.Sprintf(
		"共享发现变化：事实 %s 的记录版本 v%d（%s）。这是机械通知，不是事实正文，也不代表授权或已读；请按事实 ID 读取当前状态、版本与证据。",
		factID, version, operation)
}

func intentNoticeText(intentID string, version uint64, operation string) string {
	return fmt.Sprintf(
		"账本关系变化：意图 %s 的记录版本 v%d（%s）。这是机械通知，不是意图正文，也不代表授权或已读；请按意图 ID 读取当前来源、认领、产出与复核状态。",
		intentID, version, operation)
}

// plannedNoticeRef locates one planned notice: either an existing message row
// being patched in place, or a row the pass will append.
type plannedNoticeRef struct {
	existing int
	newIndex int
}

// routeNoticePlan keeps the pass's message mutations off the live ledger until
// the whole pass succeeded. A corrupt journal entry therefore cannot leave a
// half-applied queue or an advanced cursor behind.
type routeNoticePlan struct {
	db       *DB
	existing map[int]model.Message
	byFact   map[string]plannedNoticeRef
	byIntent map[string]plannedNoticeRef
	newRows  []model.Message
}

func (p *routeNoticePlan) row(ref plannedNoticeRef) model.Message {
	if ref.existing >= 0 {
		if m, ok := p.existing[ref.existing]; ok {
			return m
		}
		return p.db.Messages[ref.existing]
	}
	return p.newRows[ref.newIndex]
}

func (p *routeNoticePlan) setRow(ref plannedNoticeRef, m model.Message) {
	if ref.existing >= 0 {
		p.existing[ref.existing] = m
		return
	}
	p.newRows[ref.newIndex] = m
}

// planNoticeLocked folds one relevant change into the plan. false means the
// recipient's queue is at capacity and the caller must leave the checkpoint
// where it is; the change then survives in the journal for the next pass.
func planNoticeLocked(s *Store, st *routeRecipient, idx *routeIndex, plan *routeNoticePlan, f model.Fact, version uint64, operation string) bool {
	to := collab.ParticipantID(st.in.ID)
	key := to + noticeKeySep + f.ID
	text := factNoticeText(f.ID, version, operation)
	if ref, ok := plan.byFact[key]; ok {
		// The same fact changed again within one pass: one queued row is the
		// point of coalescing, so keep the newest pointer and count the merge.
		m := plan.row(ref)
		m.Text, m.NoticeVersion, m.ToGeneration = text, version, st.in.Attempts
		m.UpdatedAt = time.Now()
		m.Coalesced++
		plan.setRow(ref, m)
		return true
	}
	if at, ok := idx.queued[to+noticeKeySep+f.ID]; ok {
		// A queued notice for the same record: update it in place. Delivered rows
		// (sending/accepted/confirmed/unknown) are not touched, because rewriting
		// them would falsify what the recipient may already have read.
		m := plan.row(plannedNoticeRef{existing: at, newIndex: -1})
		m.Text, m.NoticeVersion, m.ToGeneration = text, version, st.in.Attempts
		m.UpdatedAt = time.Now()
		m.Coalesced++
		plan.existing[at] = m
		plan.byFact[key] = plannedNoticeRef{existing: at, newIndex: -1}
		return true
	}
	if st.stats.Pending >= MaxQueuedMessages || st.stats.Bytes+len(text) > MaxQueuedBytes {
		return false
	}
	now := time.Now()
	m := model.Message{
		ID:                s.uniqueIDLocked("m"),
		FromParticipantID: model.NoticeSenderID,
		ToParticipantID:   to,
		ToGeneration:      st.in.Attempts,
		Kind:              model.NoticeKindFact,
		Text:              text,
		Durable:           true,
		NoticeFactID:      f.ID,
		NoticeVersion:     version,
		FactRefs:          []string{f.ID},
		Status:            model.MessageQueued,
		CreatedAt:         now,
		UpdatedAt:         now,
	}
	plan.newRows = append(plan.newRows, m)
	plan.byFact[key] = plannedNoticeRef{existing: -1, newIndex: len(plan.newRows) - 1}
	// Track the admission budget incrementally so a pass that queues many notices
	// for one recipient stops exactly at the declared bound.
	st.stats.Pending++
	st.stats.Bytes += len(text)
	return true
}

// planIntentNoticeLocked is planNoticeLocked for one changed direction. The
// coalescing key is the recipient plus the changed intent id, so repeated claim/
// release/close operations on one direction collapse into one queued pointer
// whose version is the latest.
func planIntentNoticeLocked(s *Store, st *routeRecipient, idx *routeIndex, plan *routeNoticePlan, changed model.Intent, version uint64, operation string) bool {
	to := collab.ParticipantID(st.in.ID)
	key := to + noticeKeySep + changed.ID
	text := intentNoticeText(changed.ID, version, operation)
	if ref, ok := plan.byIntent[key]; ok {
		m := plan.row(ref)
		m.Text, m.NoticeVersion, m.ToGeneration = text, version, st.in.Attempts
		m.UpdatedAt = time.Now()
		m.Coalesced++
		plan.setRow(ref, m)
		return true
	}
	if at, ok := idx.queuedIntents[to+noticeKeySep+changed.ID]; ok {
		// A queued notice for the same direction: update its pointer in place.
		// Delivered rows are never rewritten, because the recipient may already
		// have read the version the row named.
		m := plan.row(plannedNoticeRef{existing: at, newIndex: -1})
		m.Text, m.NoticeVersion, m.ToGeneration = text, version, st.in.Attempts
		m.UpdatedAt = time.Now()
		m.Coalesced++
		plan.existing[at] = m
		plan.byIntent[key] = plannedNoticeRef{existing: at, newIndex: -1}
		return true
	}
	if st.stats.Pending >= MaxQueuedMessages || st.stats.Bytes+len(text) > MaxQueuedBytes {
		return false
	}
	now := time.Now()
	m := model.Message{
		ID:                s.uniqueIDLocked("m"),
		FromParticipantID: model.NoticeSenderID,
		ToParticipantID:   to,
		ToGeneration:      st.in.Attempts,
		Kind:              model.NoticeKindIntent,
		Text:              text,
		Durable:           true,
		NoticeIntentID:    changed.ID,
		NoticeVersion:     version,
		Status:            model.MessageQueued,
		CreatedAt:         now,
		UpdatedAt:         now,
	}
	plan.newRows = append(plan.newRows, m)
	plan.byIntent[key] = plannedNoticeRef{existing: -1, newIndex: len(plan.newRows) - 1}
	st.stats.Pending++
	st.stats.Bytes += len(text)
	return true
}

// applyRouteNoticesLocked writes the planned message mutations. Existing rows are
// patched first, then new rows are appended, so the existing indexes stay valid.
// It reports whether anything changed.
func (s *Store) applyRouteNoticesLocked(plan *routeNoticePlan) bool {
	changed := false
	for i, m := range plan.existing {
		s.db.Messages[i] = m
		changed = true
	}
	for i := range plan.newRows {
		m := plan.newRows[i]
		m.Seq = s.nextMessageSeqLocked()
		if m.EventID == "" {
			m.EventID = m.ID
		}
		s.db.Messages = append(s.db.Messages, m)
		changed = true
	}
	return changed
}

// routeRecipient is one live direction's cursor through the pass.
type routeRecipient struct {
	in        model.Intent
	row       int
	cursor    uint64
	processed int
	deferred  bool
	exhausted bool
	stats     QueueStats
}

// syncRouteCheckpointsLocked reconciles checkpoint rows with the live direction
// set and returns the live directions in deterministic order. purge names the
// recipients whose unsendable queued notices this pass must delete (handled by
// the caller together with the flush).
//
// A direction starts subscribing at the journal sequence of its own creation:
// facts recorded before it existed were visible when it was planned, and replaying
// them would be a flood, not a notification. While a direction is settled it has
// no participant to notify; its checkpoint is advanced to the journal head, so an
// explicit later reopen starts from the normal input path (board, graph, brief)
// instead of replaying the idle period.
func (s *Store) syncRouteCheckpointsLocked() (live []model.Intent, purge map[string]bool, changed bool) {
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
			// than missing a change that the direction's own input already shows.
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
		if cp.Cursor < lastSeq || cp.Deferred {
			cp.Cursor, cp.Deferred = lastSeq, false
			changed = true
			// A settled direction has no delivery opportunity: nobody reads its
			// prompt again until an explicit reopen. The notice is only a pointer
			// to a record; on reopen the current facts arrive through the normal
			// input path (brief/graph/board), so keeping an unsendable pointer
			// would be a queue leak, not extra knowledge. Only this pass's
			// undelivered mechanical notices are reconciled here — ordinary
			// messages and sent/unknown rows are separate state and stay.
			if purge == nil {
				purge = map[string]bool{}
			}
			purge[cp.ID] = true
		}
	}
	return live, purge, changed
}

// purgeRouteNoticesLocked deletes queued mechanical notices addressed to the
// given recipients. It scans only for rows this store wrote itself (notice id
// set, still queued); participant messages and in-flight/unknown notices are not
// touched. It reports whether any row was removed.
func (s *Store) purgeRouteNoticesLocked(recipients map[string]bool) bool {
	if len(recipients) == 0 {
		return false
	}
	kept := make([]model.Message, 0, len(s.db.Messages))
	purged := false
	for _, m := range s.db.Messages {
		if recipients[m.ToParticipantID] && m.Status == model.MessageQueued &&
			(m.NoticeFactID != "" || (m.Kind == model.NoticeKindIntent && m.NoticeIntentID != "")) {
			purged = true
			continue
		}
		kept = append(kept, m)
	}
	if !purged {
		return false
	}
	s.db.Messages = kept
	return true
}

// flushRouteState commits the pass's route and/or message changes. Notices and
// checkpoints are joined into one transaction whenever both changed.
func (s *Store) flushRouteState(routeChanged, messageChanged bool) error {
	switch {
	case routeChanged && messageChanged:
		return s.flushNoRev("route", "message")
	case routeChanged:
		return s.flushNoRev("route")
	case messageChanged:
		return s.flushNoRev("message")
	}
	return nil
}

// RouteFactChanges is the durable outbox for recorded fact changes. It keeps
// the A-mode behaviour: intent changes are consumed (they advance the cursor)
// but never produce a notice.
//
// The caller must hold no store lock: fact paths commit first and then call this
// (the store write methods call it after unlocking), and the watch loop calls it
// as restart recovery. It is idempotent — the checkpoint, not the caller, decides
// what is new — so calling it too often is harmless and calling it too late can
// only delay a notice, never lose one.
//
// perRecipient bounds how many journal entries one recipient consumes in a single
// pass so a large declaration batch cannot starve other bookkeeping; the rest are
// picked up by the next pass. Notices and checkpoint rows commit together, in one
// transaction, so a restart can never see a notice without its cursor or a cursor
// without its notice.
func (s *Store) RouteFactChanges(perRecipient int) error {
	return s.routeChanges(false, perRecipient)
}

// RouteSwarmChanges is the B-mode outbox: the same pass, plus recorded intent
// registration, claim, release and close. It is a separate entry point instead of
// a flag on RouteFactChanges because the A path must stay byte-for-byte the same
// when the project has not opted into swarm mode.
func (s *Store) RouteSwarmChanges(perRecipient int) error {
	return s.routeChanges(true, perRecipient)
}

func (s *Store) routeChanges(swarm bool, perRecipient int) error {
	if perRecipient <= 0 || perRecipient > routeBatchCeiling {
		perRecipient = routeBatchDefault
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db.Memory == nil || len(s.db.Memory.History) == 0 {
		return nil
	}
	// A mid-pass error must not leave the live checkpoint slices half-updated.
	routesBefore := append([]model.RouteCheckpoint(nil), s.db.Routes...)
	live, purge, changed := s.syncRouteCheckpointsLocked()
	if len(live) == 0 {
		// No live recipient: only settled checkpoints may need advancing and
		// their unsendable notices reconciling. There is no journal scan to do.
		return s.flushRouteState(changed, s.purgeRouteNoticesLocked(purge))
	}
	history := s.db.Memory.History
	lastSeq := history[len(history)-1].Seq
	rows := make(map[string]int, len(s.db.Routes))
	for i, cp := range s.db.Routes {
		rows[cp.ID] = i
	}
	wanted := make(map[string]bool, len(live))
	for _, in := range live {
		wanted[collab.ParticipantID(in.ID)] = true
	}
	stats := s.queueStatsForLocked(wanted)
	states := make([]*routeRecipient, 0, len(live))
	minCursor := lastSeq
	pending := false
	for _, in := range live {
		to := collab.ParticipantID(in.ID)
		row, ok := rows[to]
		if !ok {
			continue
		}
		st := &routeRecipient{in: in, row: row, cursor: s.db.Routes[row].Cursor, stats: stats[to]}
		if st.cursor < lastSeq {
			pending = true
		}
		if st.cursor < minCursor {
			minCursor = st.cursor
		}
		states = append(states, st)
	}
	if !pending {
		return s.flushRouteState(changed, s.purgeRouteNoticesLocked(purge))
	}
	idx := s.buildRouteIndexLocked(live)
	plan := &routeNoticePlan{
		db:       &s.db,
		existing: map[int]model.Message{},
		byFact:   map[string]plannedNoticeRef{},
		byIntent: map[string]plannedNoticeRef{},
	}
	start := sort.Search(len(history), func(i int) bool { return history[i].Seq > minCursor })
	for _, c := range history[start:] {
		// Parse one change once, outside the per-recipient loop: the payload is
		// the same for every recipient, and the old inner unmarshal made a large
		// roster pay for the same JSON once per direction.
		var fact *model.Fact
		var changedIntent *model.Intent
		intentLabel := ""
		intentRecipients := map[string]bool(nil)
		switch {
		case c.Kind == "fact":
			if c.Operation != "delete" {
				var f model.Fact
				if err := json.Unmarshal(c.Value, &f); err != nil {
					s.db.Routes = routesBefore
					return fmt.Errorf("路由事实变化 %s：%w", c.ID, err)
				}
				fact = &f
			}
		case swarm && c.Kind == "intent":
			if c.Operation != "delete" {
				var in model.Intent
				if err := json.Unmarshal(c.Value, &in); err != nil {
					s.db.Routes = routesBefore
					return fmt.Errorf("路由意图变化 %s：%w", c.ID, err)
				}
				if label, ok := intentChangeLabel(in, c.Operation, c.Fields); ok {
					changedIntent = &in
					intentLabel = label
					intentRecipients = idx.intentRecipients(in, c.Seq)
				}
			}
		}
		for _, st := range states {
			if st.exhausted || st.deferred || c.Seq <= st.cursor {
				continue
			}
			switch {
			case c.Kind == "fact":
				if fact == nil {
					// A tombstone change carries no row to describe. No fact-delete
					// path exists today; consume it rather than stall the cursor.
					st.advance(c.Seq, perRecipient)
					continue
				}
				if !idx.relevantFact(*fact, st.in.ID) {
					st.advance(c.Seq, perRecipient)
					continue
				}
				if !planNoticeLocked(s, st, idx, plan, *fact, c.Version, c.Operation) {
					// Capacity: the change stays in the journal, checkpoint does not
					// move, and the observation is recorded as Deferred for the UI.
					st.deferred = true
					continue
				}
				st.advance(c.Seq, perRecipient)
			case swarm && c.Kind == "intent":
				if changedIntent == nil || !intentRecipients[st.in.ID] {
					st.advance(c.Seq, perRecipient)
					continue
				}
				if !planIntentNoticeLocked(s, st, idx, plan, *changedIntent, c.Version, intentLabel) {
					st.deferred = true
					continue
				}
				st.advance(c.Seq, perRecipient)
			default:
				// Not this recipient's correspondence: consume it so the cursor
				// tracks the journal instead of stalling before unrelated rows.
				st.advance(c.Seq, perRecipient)
			}
		}
		// Every recipient is either done with the journal, done with its batch
		// for this pass, or capacity-blocked: no later entry can be consumed.
		stop := true
		for _, st := range states {
			if !st.exhausted && !st.deferred && st.cursor < lastSeq {
				stop = false
				break
			}
		}
		if stop {
			break
		}
	}
	for _, st := range states {
		cp := &s.db.Routes[st.row]
		if cp.Cursor == st.cursor && cp.Deferred == st.deferred {
			continue
		}
		cp.Cursor, cp.Deferred = st.cursor, st.deferred
		changed = true
	}
	notices := s.applyRouteNoticesLocked(plan)
	// The dead-recipient purge runs after the plan is applied: the plan addresses
	// existing rows by slice index, so deleting rows first would invalidate it.
	purged := s.purgeRouteNoticesLocked(purge)
	return s.flushRouteState(changed, notices || purged)
}

// advance records one consumed journal entry and stops the recipient for this
// pass once its batch budget is spent. A batch stop is not a deferral: there is
// room in the queue, only the pass is over.
func (st *routeRecipient) advance(seq uint64, perRecipient int) {
	st.cursor = seq
	st.processed++
	if st.processed >= perRecipient {
		st.exhausted = true
	}
}

// PendingFactNotices is the durable queue the delivery path drains into live
// sessions. It returns copies ordered by message sequence; a row whose recipient
// is between runs stays queued and rides the next prompt.
func (s *Store) PendingFactNotices() []model.Message {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := []model.Message{}
	for _, m := range s.db.Messages {
		if m.NoticeFactID == "" || m.Status != model.MessageQueued {
			continue
		}
		out = append(out, m)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Seq < out[j].Seq })
	return out
}
