package api

// The ledger-lag hint: a run can keep producing confirmed observations for
// hours while writing none of them into the ledger. b-02 is the reference
// failure: three parallel runs worked for 2.5 hours before the first fact
// arrived, then one batch of five was declared at 19:28 with the observation
// times backfilled. Nobody was blocked; the shared memory was simply empty, so
// peers could not see what had already been observed or ruled out.
//
// The hint is deliberately soft: one non-interrupting IOA notice per
// unledgered stretch, no cancel, no pause, no status change. It only says what
// the accounting rule is. Whether the executor writes now, delays, or has
// nothing worth writing remains its judgement.

import (
	"context"
	"fmt"
	"log"
	"time"

	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/executor"
	"github.com/kksty/saker/internal/model"
)

// ledgerNudgeText is the hint body. It restates the two facts a run needs: the
// observations are unshared until written, and dead ends count as observations.
const ledgerNudgeText = "平台提示（不改变本轮指派，不需要回复）：本 run 已有已确认的工具观察，但账本里长时间没有本 run 的新事实。" +
	"先把已确认观察落账——包括试过没走通的死路（note + entity_ref + tags）。未落账的观察不能作为共享记忆，别的意图看不到。"

// ledgerNudgeWait bounds one notice delivery. The watchdog tick must not block
// on a slow transport; a failed send is retried on the next tick because the
// run was not marked.
var ledgerNudgeWait = 3 * time.Second

// nudgeUnledgeredObservations asks live runs with confirmed observations but no
// recent fact to ledger them. The threshold is half the operator's idle
// timeout: the idle reaper is the hard stop at the full timeout, so the hint
// arrives while there is still time to act. A zero idle timeout disables both.
//
// The clock is the latest of: run start, first observation of the current
// stretch, and the run's newest fact (ledger write time). A fact written after
// a hint reopens the comparison, so one stretch gets one hint and a later dry
// stretch can earn another.
//
// A child session with an open turn holds the hint, the same way it holds the
// idle reaper (lifecycle.ReapIdle): the parent can be silent while the child is
// busy, and the unledgered observations are then the child's, which reach the
// ledger through the parent once the child reports. r_ubdgfto (2026-12-11) is
// the reference failure: the executor had given its final response and was held
// on a running subagent when the hint woke it with "no new fact for a long
// time"; the turn it cost restated the closeout and changed nothing. The hint
// is delayed, not dropped: the clock keeps running, so the first tick after no
// child turn is open asks. "unknown" is not evidence of activity and falls
// through to the normal rule, as it does for the reaper.
func (s *Server) nudgeUnledgeredObservations(now time.Time) {
	if s.Store == nil || s.PostMessage == nil {
		return
	}
	interval := s.IdleTimeout / 2
	if interval <= 0 {
		return
	}
	for _, r := range s.Store.Runs() {
		if r.Status != model.RunRunning || r.Purpose != "" || r.IntentID == "" || r.ObservedResults == 0 {
			continue
		}
		if r.SessionActivity == executor.SessionActivityActive {
			continue
		}
		clock := r.StartedAt
		if r.FirstObservationAt != nil && r.FirstObservationAt.After(clock) {
			clock = *r.FirstObservationAt
		}
		if r.LastFactAt != nil && r.LastFactAt.After(clock) {
			clock = *r.LastFactAt
		}
		if now.Sub(clock) < interval {
			continue
		}
		// One hint per unledgered stretch. A fact after the hint moves `clock`
		// past it and re-arms the comparison.
		if r.LedgerNudgeAt != nil && !r.LedgerNudgeAt.Before(clock) {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), ledgerNudgeWait)
		_, err := s.sendOutgoing(ctx, outgoingMessage{
			To:   collab.ParticipantID(r.IntentID),
			From: model.NoticeSenderID,
			Kind: "notice",
			// The event id names the stretch, so a retried watchdog tick folds
			// into the same IOA record instead of delivering a second hint.
			EventID: fmt.Sprintf("ledger-nudge:%s:%d", r.ID, clock.UnixNano()),
			Text:    ledgerNudgeText,
		})
		cancel()
		if err != nil {
			log.Printf("run %s：账本落账提示写入 IOA 失败：%v", r.ID, err)
			continue
		}
		s.Store.MarkLedgerNudge(r.ID, now)
	}
}
