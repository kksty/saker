package api

import (
	"fmt"
	"strings"

	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/model"
)

const collabBriefMaxPeers = 6

const collabBriefPeerFacts = 2

func (s *Server) collaborationSection(self model.Intent, staged runSkills) string {
	var peers []string
	eligible := 0
	for _, in := range s.Store.ListIntents() {
		if in.ID == self.ID {
			continue
		}
		switch in.Status {
		case model.StatusDone, model.StatusParked:
			continue
		}
		eligible++
		if len(peers) >= collabBriefMaxPeers {
			continue
		}
		line := fmt.Sprintf("%s（%s，%s）", clipRunes(in.Title, 40), collab.ParticipantID(in.ID), in.Status)
		peers = append(peers, line+peerFactsSuffix(s.peerFacts(in.ID)))
	}
	var b strings.Builder
	b.WriteString("\n\n## 自主协作（不必经过指挥官）\n")
	b.WriteString("- 协作按现场来：独跑、用不到同伴时按本轮指派直接做，不必使用该 skill；与其他意图相关联时（同在一台机器、共用账号或会话、一条的结果是另一条的前提），分工与合作是必须的——动手前看清它们负责哪一块、告诉对方你负责哪一块，发现与卡点互通（谁在哪台机器上见 `$SAKER_BATTLE/board` 的 `coordination`）；其余时候鼓励多沟通。\n")
	b.WriteString("- 回不回、什么时候回由你判断：对方明确在等回答、或需要澄清与协商时再回；不做对每条消息的统一回执，也不按消息量或回复数考核。不同意的直接说不同意和依据；回复引用原消息 `message_id`，涉及判断时带事实 ID。\n")
	if len(peers) > 0 {
		b.WriteString("- 同伴：\n")
		for _, line := range peers {
			b.WriteString("  - " + line + "\n")
		}
		if extra := eligible - len(peers); extra > 0 {
			b.WriteString(fmt.Sprintf("- 同伴清单最多列 %d 位、每人最多 %d 条事实标题，还有 %d 位未列出；未列出不代表没有人参与，完整名单见 `$SAKER_BATTLE/board` 与 `$SAKER_BATTLE/intents`。\n",
				collabBriefMaxPeers, collabBriefPeerFacts, extra))
		} else {
			b.WriteString(fmt.Sprintf("- 同伴清单最多列 %d 位、每人最多 %d 条事实标题；未列出不代表没有人参与，完整名单见 `$SAKER_BATTLE/board` 与 `$SAKER_BATTLE/intents`。\n",
				collabBriefMaxPeers, collabBriefPeerFacts))
		}
	}
	b.WriteString("- 可用动作：给同伴或指挥官发消息、共享已登记的事实、把下一步登记为待派发意图并自己派发、申请接班。\n")
	b.WriteString("- 现场交接：可直接使用意图/插话提供的账号登录；扫码、验证码或人工确认时，可随人工请求关联自己的可见浏览器 session，宿主自动跟随本轮；人工完成后继续。多站点按 URL 选择页面，同站点多账号使用独立浏览器上下文。原生结果可按需查询。\n")
	b.WriteString("- 契约与身份：")
	switch {
	case len(staged.discoverable) > 0 && staged.discoverableSelected:
		b.WriteString("harness skill `collaborate` 的正文在本轮工作区可读（`" + staged.discoverable[0] + "`），它同时是本轮显式选定的技能，按本轮选定的阅读要求处理；")
	case len(staged.discoverable) > 0:
		b.WriteString("harness skill `collaborate` 的正文在本轮工作区可读（`" + staged.discoverable[0] + "`）；需要协作、登录材料、浏览器现场、原生结果，或核对事实写入与证据条件时按需读取，不要求执行前通读；")
	case staged.discoverableGap != "":
		b.WriteString("本轮工作区里没有可读的 `collaborate` 正文（" + staged.discoverableGap + "）；需要协作接口细节时按本轮已有材料判断，不要按旧副本假定内容；")
	}
	b.WriteString("本轮身份在 `.saker/identity.json`。\n")
	return b.String()
}

func (s *Server) peerFacts(intentID string) []model.Fact {
	usable := make([]model.Fact, 0, collabBriefPeerFacts)
	for _, f := range s.Store.ListFacts(intentID, 0) {
		if f.Withdrawn() {
			continue
		}
		usable = append(usable, f)
		if len(usable) == collabBriefPeerFacts {
			break
		}
	}
	return usable
}

func peerFactsSuffix(facts []model.Fact) string {
	if len(facts) == 0 {
		return "：还没有登记事实"
	}
	parts := make([]string, 0, len(facts))
	for _, f := range facts {
		parts = append(parts, "「"+clipRunes(f.Title, 40)+"」")
	}
	return "：最近事实" + strings.Join(parts, "、")
}
