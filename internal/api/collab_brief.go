package api

import (
	"fmt"
	"strings"

	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/model"
)

const collabBriefMaxPeers = 6

// collabBriefPeerFacts caps the recent fact titles carried per peer. The line
// exists so "should I ask A" costs one read instead of a peek at A's run
// events; more than a couple of titles turns the brief into a second fact list.
const collabBriefPeerFacts = 2

func (s *Server) collaborationSection(self model.Intent) string {
	var peers []string
	for _, in := range s.Store.ListIntents() {
		if in.ID == self.ID {
			continue
		}
		switch in.Status {
		case model.StatusDone, model.StatusFailed, model.StatusReviewFailed, model.StatusParked:
			continue // no live holder: a message would be queued forever
		}
		line := fmt.Sprintf("%s（%s，%s）", clipRunes(in.Title, 40), collab.ParticipantID(in.ID), in.Status)
		peers = append(peers, line+peerFactsSuffix(s.peerFacts(in.ID)))
		if len(peers) >= collabBriefMaxPeers {
			break
		}
	}
	var b strings.Builder
	b.WriteString("\n\n## 自主协作（不必经过指挥官）\n")
	if len(peers) > 0 {
		b.WriteString("- 同伴：\n")
		for _, line := range peers {
			b.WriteString("  - " + line + "\n")
		}
	}
	b.WriteString("- 可用动作：给同伴或指挥官发消息、共享已登记的事实、申请接班。\n")
	b.WriteString("- 现场交接：可直接使用意图/插话提供的账号登录；扫码、验证码或人工确认时，可随人工请求关联自己的可见浏览器 session，宿主自动跟随本轮；人工完成后继续。多站点按 URL 选择页面，同站点多账号使用独立浏览器上下文。原生结果可按需查询。\n")
	b.WriteString("- 契约与身份：harness skill `collaborate`（`cyber://skills/collaborate/SKILL.md`），")
	b.WriteString("本轮身份在 `.saker/identity.json`。\n")
	if s.SwarmEnabled() {
		b.WriteString(swarmExecutorSection)
	}
	return b.String()
}

// swarmExecutorSection is the B-mode half of the collaboration brief. It is
// only appended when the project flag is on, and it states the contract that is
// not visible from the ordinary collaboration section: registration is a trace,
// not an execution permission, and every source must name a record that exists.
const swarmExecutorSection = `
## 痕迹协作（B 模式）
本项目开启了痕迹协作：意图是计划与痕迹，不是执行许可；工具动作仍按项目文档与审批边界执行。
- 你可以自主登记下一步意图（不是必须）。登记要带来源、验收标准、适用约束和认领者：
  curl -sS -X POST "$SAKER_AGENT/swarm/intents" -H "$SAKER_AUTH" -H 'Content-Type: application/json' -d '{"title":"…","description":"…","eval":"怎样算完成","constraints":"这一步沿用哪些项目约束","sources":[{"kind":"fact","id":"f_x"}],"context_fact_ids":["f_x"],"subscribe_intent_ids":["in_x"],"claim":true}'
- 来源 kind 只能是：fact（已有事实或线索）、evidence（已有原件）、document（scope / goal / constraints）。ID 必须真实存在；编造的来源会被拒绝。未核验来源只作线索，不因为被引用就变成结论。
- 登记与认领可以合并（claim=true）；也可以对已有意图 「POST $SAKER_AGENT/swarm/intents/in_x/claim」 认领，「POST …/release」 释放。登记/认领都不是执行授权：认领会由项目调度在项目运行时落实成 run（操作员的显式派发入口也仍然可用），工具动作仍按项目文档与审批边界执行。
- 订阅：「POST $SAKER_AGENT/swarm/intents/<你自己当前的意图>/subscribe」，正文 {"intent_ids":[],"fact_ids":[],"entity_refs":[]}。账本变化只以 ID 与记录版本通知，不送正文。
- 共享信箱（会话内可读，不需要指挥官）：「GET $SAKER_AGENT/swarm/feed?limit=15」按入账时间从新到旧回看事实与共享线索，包含没有匹配到收件人的记录；翻页用响应里的 next_cursor。「GET $SAKER_AGENT/swarm/queue?queue=claimable」看待认领意图，「queue=claimed」看已认领、等待派发的意图。读取只做账本投影，不产生消息、不创建 run。
- 按意图查看来源、相关意图、认领、产出与证据：「GET $SAKER_AGENT/swarm/intents/in_x」；列表：「GET $SAKER_AGENT/swarm/intents」。
- 是否登记、认领或订阅由你判断；把当前意图做完并落成事实同样是合格结果。
`

// peerFacts is what a peer has actually registered, newest first. Withdrawn and
// rejected rows are skipped rather than counted: a retracted assertion is not
// something to ask about, and one filled slot by a retracted title would hide
// the row the peer still stands behind.
func (s *Server) peerFacts(intentID string) []model.Fact {
	usable := make([]model.Fact, 0, collabBriefPeerFacts)
	for _, f := range s.Store.ListFacts(intentID, 0) {
		if f.Status == "withdrawn" || f.Status == "rejected" {
			continue
		}
		usable = append(usable, f)
		if len(usable) == collabBriefPeerFacts {
			break
		}
	}
	return usable
}

// peerFactsSuffix renders those titles as a peer-line tail. Titles only: the
// body stays behind its intent id and version, and an unverified row keeps its
// label so a title is never read as an established conclusion.
func peerFactsSuffix(facts []model.Fact) string {
	if len(facts) == 0 {
		return "：还没有登记事实"
	}
	parts := make([]string, 0, len(facts))
	for _, f := range facts {
		title := "「" + clipRunes(f.Title, 40) + "」"
		if f.Status != "verified" {
			title += "（未核验）"
		}
		parts = append(parts, title)
	}
	return "：最近事实" + strings.Join(parts, "、")
}

// swarmHandoffSection is the cross-intent bridge the current harness allows. A
// session's workspace is fixed for its lifetime (a continued turn that asks for
// another case is rejected by the host), so an executor that claims a different
// direction cannot carry the same conversation into it. What does carry is the
// ledger: the previous direction's identity and the records it produced. This
// section names them by ID, says the new session has no conversation, and leaves
// relevance to the receiving model. It is a read projection; it does not copy
// bodies, promote review status, or create a handoff record.
func (s *Server) swarmHandoffSection(in model.Intent, dispatchedFor string) string {
	if !s.SwarmEnabled() {
		return ""
	}
	prevID, ok := collab.IntentIDFromParticipant(dispatchedFor)
	if !ok || prevID == "" || prevID == in.ID {
		return ""
	}
	prev, ok := s.Store.GetIntent(prevID)
	if !ok {
		return ""
	}
	var b strings.Builder
	b.WriteString("\n## 承接自上一执行者（跨意图）\n")
	b.WriteString("本会话是新会话，不继承上一会话的对话。以下是上一执行者在账本里的记录，按 ID 读取当前正文与状态；相关性和是否采用由你判断。\n")
	fmt.Fprintf(&b, "- 上一意图：%s（%s，状态 %s）\n", singleLine(prev.Title), prev.ID, prev.Status)
	if eval := strings.TrimSpace(prev.Eval); eval != "" {
		fmt.Fprintf(&b, "- 它的验收标准：%s\n", clipRunes(singleLine(eval), 240))
	}
	facts := s.Store.ListFacts(prev.ID, 0)
	if len(facts) > 0 {
		b.WriteString("- 它的产出（ID · 类型 · 状态；未核验仍按未核验读取）：\n")
		for i, f := range facts {
			if i >= 8 {
				b.WriteString("  - …（其余按意图详情读取）\n")
				break
			}
			fmt.Fprintf(&b, "  - %s · %s · %s", f.ID, f.Kind, f.Status)
			if title := strings.TrimSpace(f.Title); title != "" && f.Status != "withdrawn" && f.Status != "rejected" {
				fmt.Fprintf(&b, " · %s", clipRunes(singleLine(title), 80))
			}
			b.WriteString("\n")
		}
	} else {
		b.WriteString("- 它还没有登记产出；需要时读它的意图详情与运行记录。\n")
	}
	if len(prev.Sources) > 0 {
		b.WriteString("- 它的来源：")
		parts := make([]string, 0, len(prev.Sources))
		for _, source := range prev.Sources {
			switch source.Kind {
			case model.IntentSourceFact, model.IntentSourceEvidence:
				if source.ID != "" {
					parts = append(parts, source.Kind+":"+source.ID)
				}
			case model.IntentSourceDocument:
				if source.Document != "" {
					parts = append(parts, "document:"+source.Document)
				}
			}
		}
		b.WriteString(clipRunes(strings.Join(parts, "、"), 400) + "\n")
	}
	return b.String()
}
