package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"log"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

const noticeDeliveryWait = 2 * time.Second

func (s *Server) kickRoute() {
	select {
	case s.routeKick <- struct{}{}:
	default:
	}
}

func (s *Server) routeAndDeliver() {
	s.noticeRouteMu.Lock()
	defer s.noticeRouteMu.Unlock()
	notices, commit, err := s.Store.PlanFactNotices(64)
	if err != nil {
		log.Printf("关联通知规划失败：%v", err)
		return
	}
	var recipients []string
	if len(notices) > 0 {
		if s.PostMessage == nil {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), noticeDeliveryWait)
		delivered := true
		byRecipient := map[string][]store.FactNotice{}
		for _, notice := range notices {
			byRecipient[notice.To] = append(byRecipient[notice.To], notice)
		}
		recipients = make([]string, 0, len(byRecipient))
		for to := range byRecipient {
			recipients = append(recipients, to)
		}
		sort.Strings(recipients)
		for _, to := range recipients {
			group := s.Store.UnsentFactNotices(to, byRecipient[to])
			if len(group) == 0 {
				continue
			}
			if _, err := s.sendOutgoing(ctx, combinedFactNotice(to, group)); err != nil {
				log.Printf("关联通知写 IOA 失败（%s）：%v", to, err)
				delivered = false
				break
			}
			if err := s.Store.MarkFactNoticesSent(to, group); err != nil {
				log.Printf("关联通知已发出但发送标记写入失败（%s）：%v", to, err)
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
	} else if len(notices) > 0 {
		if err := s.Store.ClearFactNoticesSent(recipients); err != nil {
			log.Printf("关联通知检查点已写入但发送标记清理失败：%v", err)
		}
	}
	s.wakeCommanderIfNeeded("ledger")
}

func combinedFactNotice(to string, notices []store.FactNotice) outgoingMessage {
	var lines strings.Builder
	lines.WriteString("共享发现变化：以下 ")
	lines.WriteString(strconv.Itoa(len(notices)))
	lines.WriteString(" 条事实的记录发生变化（机械通知，不是事实正文，不代表授权或已读）。请按事实 ID 读取当前状态、版本与证据：")
	keys := make([]string, 0, len(notices))
	for _, n := range notices {
		lines.WriteString("\n- 事实 ")
		lines.WriteString(n.FactID)
		lines.WriteString(" 记录版本 v")
		lines.WriteString(strconv.FormatUint(n.Version, 10))
		lines.WriteString("（")
		lines.WriteString(n.Operation)
		lines.WriteString("）")
		if n.Coalesced > 0 {
			lines.WriteString("，本次合并 ")
			lines.WriteString(strconv.Itoa(n.Coalesced))
			lines.WriteString(" 次变化")
		}
		keys = append(keys, n.EventID())
	}
	sum := sha256.Sum256([]byte(strings.Join(keys, "\x00")))
	return outgoingMessage{
		To: to, From: model.NoticeSenderID, Kind: model.NoticeKindFact,
		Text: lines.String(), EventID: "notice:batch:" + to + ":" + hex.EncodeToString(sum[:12]),
	}
}
