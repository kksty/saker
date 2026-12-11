package api

// Delivery side of the association router. The store decides WHICH recorded fact
// changes are relevant to which participant and hands back the notices plus a
// cursor commit (internal/store/routing.go); this file writes them into IOA and
// advances the checkpoint only after every notice was stored. It never wakes a
// model by itself and never starts a run: a notice for a direction between runs
// stays in IOA for the recipient's next prompt.

import (
	"context"
	"log"
	"time"

	"github.com/kksty/saker/internal/model"
)

const noticeDeliveryWait = 2 * time.Second

// kickRoute asks the Watch loop for one delivery pass. Non-blocking: a burst of
// releases leaves one pending signal, and with no Watch loop running the signal
// simply waits for one — a delivery pass never runs on the caller's goroutine,
// so none can outlive the Server or reach a closed store. The eventual pass
// delivers everything the checkpoint still owes, so a coalesced signal loses
// nothing.
func (s *Server) kickRoute() {
	select {
	case s.routeKick <- struct{}{}:
	default:
	}
}

// routeAndDeliver is one routing pass plus its IOA writes. It is called after a
// fact commit (so a run's own declarations do not wait for a ticker) and on watch
// startup/tick as restart recovery: the checkpoint, not the call site, makes it
// idempotent.
//
// The checkpoint advances only when every planned notice was written. A failed
// write leaves the change in the journal for the next pass; a replay reuses the
// notice's stable application id, which the projection folds.
func (s *Server) routeAndDeliver() {
	notices, commit, err := s.Store.PlanFactNotices(64)
	if err != nil {
		log.Printf("关联通知规划失败：%v", err)
		return
	}
	if len(notices) > 0 {
		if s.PostMessage == nil {
			// No transport in this instance: do not consume the journal. When a
			// hub is attached the next pass writes the same notices.
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), noticeDeliveryWait)
		delivered := true
		for _, notice := range notices {
			if _, err := s.sendOutgoing(ctx, outgoingMessage{
				To: notice.To, From: model.NoticeSenderID,
				Kind: model.NoticeKindFact, Text: notice.Text(),
				EventID: notice.EventID(),
			}); err != nil {
				log.Printf("关联通知写 IOA 失败（%s → %s）：%v", notice.FactID, notice.To, err)
				delivered = false
				break
			}
			if ctx.Err() != nil {
				delivered = false
				break
			}
		}
		cancel()
		if !delivered {
			return
		}
	}
	if err := commit(); err != nil {
		log.Printf("关联通知检查点写入失败：%v", err)
	}
	s.wakeCommanderIfNeeded("ledger")
}
