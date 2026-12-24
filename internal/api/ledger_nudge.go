package api

import (
	"context"
	"fmt"
	"log"
	"time"

	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/executor"
	"github.com/kksty/saker/internal/model"
)

const ledgerNudgeText = "平台提示（不改变本轮指派，不需要回复）：本 run 已有已确认的工具观察，但账本里长时间没有本 run 的新事实。" +
	"先把已确认观察落账——包括试过没走通的死路（note + entity_ref + tags）。未落账的观察不能作为共享记忆，别的意图看不到。"

var ledgerNudgeWait = 3 * time.Second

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
		if r.LedgerNudgeAt != nil && !r.LedgerNudgeAt.Before(clock) {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), ledgerNudgeWait)
		_, err := s.sendOutgoing(ctx, outgoingMessage{
			To:      collab.ParticipantID(r.IntentID),
			From:    model.NoticeSenderID,
			Kind:    "notice",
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
