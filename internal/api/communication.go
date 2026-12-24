package api

import (
	"context"
	"log"
	"time"

	"github.com/kksty/saker/internal/model"
)

const noticeDeliveryWait = 2 * time.Second

func (s *Server) kickRoute() {
	select {
	case s.routeKick <- struct{}{}:
	default:
	}
}

func (s *Server) routeAndDeliver() {
	notices, commit, err := s.Store.PlanFactNotices(64)
	if err != nil {
		log.Printf("关联通知规划失败：%v", err)
		return
	}
	if len(notices) > 0 {
		if s.PostMessage == nil {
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
