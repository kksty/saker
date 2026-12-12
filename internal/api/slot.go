package api

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/lifecycle"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

// Slot requests are the participant side of the concurrency cap. An executor
// that could not start a direction is told when a slot opens instead of polling:
// the request is stored on the intent row (so a restart keeps it), and the
// control plane writes one IOA notice per requester when the project and the
// instance both have room. It never starts the direction for the requester.

// slotExhausted reports whether either live cap is currently full.
func (s *Server) slotExhausted() bool {
	if limit := s.maxRunsLimit(); limit > 0 && s.runningIntentCount() >= limit {
		return true
	}
	if limit := s.maxWorkersLimit(); limit > 0 && s.GlobalRunning != nil && s.GlobalRunning() >= limit {
		return true
	}
	return false
}

// slotOpen reports the free slot count when a notification is worth sending.
// scope is "project" or "instance" and names which reading is printed. ok is
// false when no cap exists at all: there is room, but there is no free/limit
// pair to print, so the notice says the project is uncapped instead. ok is also
// false while a cap is full.
func (s *Server) slotOpen() (free, limit int, scope string, ok bool) {
	running := s.runningIntentCount()
	projectLimit := s.maxRunsLimit()
	workerLimit := s.maxWorkersLimit()
	global := 0
	if s.GlobalRunning != nil {
		global = s.GlobalRunning()
	}
	if projectLimit > 0 && running >= projectLimit {
		return 0, 0, "", false
	}
	if workerLimit > 0 && global >= workerLimit {
		return 0, 0, "", false
	}
	switch {
	case projectLimit > 0:
		return projectLimit - running, projectLimit, "project", true
	case workerLimit > 0:
		return workerLimit - global, workerLimit, "instance", true
	default:
		return 0, 0, "", false
	}
}

// slotRefusalGap is empty in production. The reproduction test for the window
// between a capacity refusal and its recorded request moves the holder through
// finish here, so the ordering that loses the request is deterministic.
var slotRefusalGap = func() {}

// recordSlotRequest stores a participant's blocked start. The commander is
// skipped: its queue demand is project_idle_open_work, not a personal notice.
//
// The refusal and this write are not atomic: the holder that made the start
// read "full" can finish in between, and its notify runs before this row
// exists, so it finds nothing to answer. Ask again once the row is here; a cap
// that is still full makes notifySlotWaiters a no-op.
func (s *Server) recordSlotRequest(r *http.Request, intentID string) {
	ident, ok := identityOf(r)
	if !ok || ident.ParticipantID == "" || ident.ParticipantID == collab.CommanderID {
		return
	}
	if err := s.Store.AddSlotWaiter(intentID, model.SlotWaiter{
		ParticipantID: ident.ParticipantID, RunID: ident.RunID, At: time.Now(),
	}); err != nil {
		log.Printf("意图 %s：记录并发空位请求失败：%v", intentID, err)
		return
	}
	s.notifySlotWaiters()
}

// NotifySlotWaiters is the exported half used by the hub after a runtime or
// project concurrency limit is raised.
func (s *Server) NotifySlotWaiters() { s.notifySlotWaiters() }

func (s *Server) notifySlotWaiters() {
	if s.PostMessage == nil {
		return
	}
	free, limit, scope, ok := s.slotOpen()
	// An operator who removes the last cap makes every recorded request
	// answerable, but there is no free/limit pair to print. Leaving the rows
	// there meant the refusal's promise ("有空位时会通知你") was never kept.
	uncapped := s.maxRunsLimit() == 0 && s.maxWorkersLimit() == 0
	if !ok && !uncapped {
		return
	}
	type group struct {
		participant string
		intents     []model.Intent
	}
	groups := map[string]*group{}
	notes := map[string]string{}
	type includedIntent struct {
		id      string
		waiters []model.SlotWaiter
	}
	var included []includedIntent
	for _, in := range s.Store.ListIntents() {
		if len(in.SlotWaiters) == 0 {
			continue
		}
		note, answerable := slotWaiterNote(in)
		if !answerable {
			// An operator stop or a registered wait is the direction's own
			// decision, not something a slot notice answers.
			if err := s.Store.ClearSlotWaiters(in.ID); err != nil {
				log.Printf("意图 %s：清理并发空位请求失败：%v", in.ID, err)
			}
			continue
		}
		notes[in.ID] = note
		for _, w := range in.SlotWaiters {
			if w.ParticipantID == "" || w.ParticipantID == collab.CommanderID {
				continue
			}
			g := groups[w.ParticipantID]
			if g == nil {
				g = &group{participant: w.ParticipantID}
				groups[w.ParticipantID] = g
			}
			duplicate := false
			for _, seen := range g.intents {
				if seen.ID == in.ID {
					duplicate = true
					break
				}
			}
			if !duplicate {
				g.intents = append(g.intents, in)
			}
		}
		included = append(included, includedIntent{id: in.ID, waiters: in.SlotWaiters})
	}
	if len(groups) == 0 {
		return
	}
	order := make([]string, 0, len(groups))
	for key := range groups {
		order = append(order, key)
	}
	sort.Strings(order)

	where := "项目"
	if scope == "instance" {
		where = "实例"
	}
	allSent := true
	for _, key := range order {
		g := groups[key]
		sort.Slice(g.intents, func(i, j int) bool { return g.intents[i].ID < g.intents[j].ID })
		names := make([]string, 0, len(g.intents))
		ids := make([]string, 0, len(g.intents))
		for _, in := range g.intents {
			names = append(names, fmt.Sprintf("%s《%s》（%s）", collab.ParticipantID(in.ID), in.Title, notes[in.ID]))
			ids = append(ids, in.ID)
		}
		var text, eventID string
		if uncapped {
			text = fmt.Sprintf("并发空位：项目现在不限并发（上限已取消）。你之前被挡的意图：%s。",
				strings.Join(names, "、"))
			// No free/limit numbers: they are the part that changed.
			eventID = "slot:" + g.participant + ":" + strings.Join(ids, ",") + ":uncapped:" +
				slotNoticeStamp(g.intents, g.participant)
		} else {
			text = fmt.Sprintf("并发空位：%s现在空闲 %d（上限 %d）。你之前被挡的意图：%s。",
				where, free, limit, strings.Join(names, "、"))
			// The event id names this refusal round, not just this shape of notice.
			// Without the newest refusal time, a second blockage with the same
			// participant, intents and counts reused the first id: with the same
			// title it was folded as a replay and the request was cleared without
			// ever being delivered; with a changed title it was a 409 conflict and
			// the request stayed, never notified. A retry of the same batch keeps
			// the id, so one failed write still sends one notice.
			eventID = "slot:" + g.participant + ":" + strings.Join(ids, ",") +
				fmt.Sprintf(":%d:%d", free, limit) + ":" + slotNoticeStamp(g.intents, g.participant)
		}
		_, err := s.sendOutgoing(context.Background(), outgoingMessage{
			To: g.participant, From: model.NoticeSenderID, Kind: model.NoticeKindSlot, Text: text,
			EventID: eventID,
		})
		if err != nil && errors.Is(err, store.ErrIdempotencyConflict) {
			// The projection already holds this exact event id with another body:
			// the round's notice is in IOA, only its text moved (a retitled intent,
			// or a status that changed after the write). That is delivered.
			continue
		}
		if err != nil {
			allSent = false
			log.Printf("并发空位通知 %s 写入 IOA 失败：%v", g.participant, err)
		}
	}
	if !allSent {
		// Keep the rows: a later slot event retries, and the stable event id
		// makes the already-delivered notices fold instead of duplicating.
		return
	}
	for _, inc := range included {
		if err := s.Store.ClearSlotWaitersSeen(inc.id, inc.waiters); err != nil {
			log.Printf("意图 %s：清理并发空位请求失败：%v", inc.id, err)
		}
	}
}

// slotWaiterNote says which state the notice reports for one direction, and
// whether its recorded request is answerable at all. Claiming, parking and
// settling clear the direction's own requests, so a request that survives on a
// parked or finished row can only come from a refused retry or continue — the
// requester is told the state and that it can start the next turn itself. A
// registered wait and an operator stop are decisions, not requests, and are
// cleared without a notice.
func slotWaiterNote(in model.Intent) (string, bool) {
	if in.Wait != nil || in.StoppedBy == model.StopActorOperator {
		return "", false
	}
	switch in.Status {
	case model.StatusPending:
		if in.StoppedBy != "" {
			return "", false
		}
		return "仍是待派发", true
	case model.StatusParked:
		return "仍是停放，现在可以自己 retry 或 continue", true
	case model.StatusDone:
		// retryIntentRunAs accepts only pending / parked; a done direction can
		// only be continued.
		return "已结束，现在可以自己 continue", true
	default:
		return "", false
	}
}

// slotNoticeStamp is the newest refusal this notice answers, as one stable
// string. Only the recipient's own requests count: another participant being
// refused again on the same direction is not a new ask for this one, and a
// retry of this batch must reuse its id. RFC3339Nano keeps the value identical
// across a reload and across the JSON the ledger stores.
func slotNoticeStamp(intents []model.Intent, participant string) string {
	var latest time.Time
	for _, in := range intents {
		for _, w := range in.SlotWaiters {
			if w.ParticipantID == participant && w.At.After(latest) {
				latest = w.At
			}
		}
	}
	if latest.IsZero() {
		return "0"
	}
	return latest.UTC().Format(time.RFC3339Nano)
}

// isCapacityError names the refusal kind without matching Chinese text.
func isCapacityError(err error) bool {
	var ce *lifecycle.CapacityError
	return errors.As(err, &ce)
}
