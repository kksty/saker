package api

import (
	"fmt"
	"sort"
	"strings"

	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/model"
)

const collabBriefMaxPeers = 12

const collabBriefPeerFacts = 2

func (s *Server) collaborationSection(self model.Intent, staged runSkills) string {
	var peers []string
	candidates := make([]model.Intent, 0)
	for _, in := range s.Store.ListIntents() {
		if in.ID == self.ID {
			continue
		}
		switch in.Status {
		case model.StatusDone, model.StatusParked:
			continue
		}
		if in.Status == model.StatusPending && (in.StoppedBy != "" || in.StoppedReason != "") {
			continue
		}
		candidates = append(candidates, in)
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		rank := func(in model.Intent) int {
			switch in.Status {
			case model.StatusRunning:
				return 0
			case model.StatusWaiting:
				return 1
			default:
				return 2
			}
		}
		if rank(candidates[i]) != rank(candidates[j]) {
			return rank(candidates[i]) < rank(candidates[j])
		}
		return candidates[i].CreatedAt.After(candidates[j].CreatedAt)
	})
	eligible := len(candidates)
	for _, in := range candidates {
		if len(peers) >= collabBriefMaxPeers {
			break
		}
		line := fmt.Sprintf("%s（地址 %s，%s）", clipRunes(singleLine(in.Title), 40), collab.ParticipantID(in.ID), in.Status)
		peers = append(peers, line+peerFactsSuffix(s.peerFacts(in.ID)))
	}
	var b strings.Builder
	b.WriteString("\n\n## 自主协作（不必经过指挥官）\n")
	b.WriteString("- 指挥官：参与者 id 和地址都是 `commander`，与你的意图无关、当前没有在跑也长期有效；汇报进展、请示与回报结果直接发给它（to=`commander`）。执行者不能直接给操作员发消息；需要人决定时先发给指挥官，由它决定是否上报。\n")
	b.WriteString("- 协作按现场来：独跑、用不到同伴时按本轮指派直接做，不必为聊天而聊天；与其他意图相关联时（同在一台机器、共用账号或会话、一条的结果是另一条的前提），分工与合作是必须的——动手前看清它们负责哪一块、告诉对方你负责哪一块，发现与卡点互通（谁在哪台机器上见 `$SAKER_BATTLE/board` 的 `coordination`）。其余时候鼓励多沟通，发现新原语、凭据或入口时优先告诉能直接接力的同伴；不要为空确认打扰对方。\n")
	b.WriteString("- 回不回、什么时候回由你判断：对方明确在等回答、或需要澄清与协商时再回；不做对每条消息的统一回执，也不按消息量或回复数考核。不同意的直接说不同意和依据；回复引用原消息 `message_id`，涉及判断时带事实 ID。\n")
	b.WriteString("- 两种地址不同：`address`（`pt_in_x`）是参与者地址——即使对方正在运行，发到这里也只留在 IOA，等对方下一次运行才注入；`session` 只在对方当前 run 运行中出现在 `/participants`，发到这里才进入它当前会话的收件箱，在下一回合读入（不打断正在跑的工具）。要给对方当前运行读到就用它的 `session`；只有 `address` 时不要当作已经进入当前运行。\n")
	b.WriteString("- `commander` 是固定参与者地址，不是 session；`in_x`、`run_id`、`task_id`、`saker:intent:*` 都是内部标识，不是可投递地址。收消息看本轮提示词的「未读消息（IOA）」，不要用 `ioa read --all` 当收件箱：它跨项目保留历史，不是当前项目的消息视图。\n")
	b.WriteString("- 不读同伴还没写完的文件：只引用已登记事实的证据副本（详情里的 `uri`）或对方明确说已完成的路径；交付文件前先写临时文件再原子改名，再把路径发给同伴或登记为证据；写进事实前先写完文件。\n")
	if len(peers) > 0 {
		b.WriteString("- 同伴（启动时快照；之后的状态以同伴状态变化通知、`/participants` 与 board 的当前读数为准）：\n")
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
		b.WriteString("harness skill `collaborate` 的正文在本轮工作区可读（`" + staged.discoverable[0] + "`），同目录 `references/` 按事实、现场操作、通信分主题按需读取；它同时是本轮显式选定的技能，按本轮选定的阅读要求处理；")
	case len(staged.discoverable) > 0:
		b.WriteString("harness skill `collaborate` 的正文在本轮工作区可读（`" + staged.discoverable[0] + "`），同目录 `references/` 按事实、现场操作、通信分主题；需要哪类操作按需读取对应文件，不要求执行前通读；")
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
		parts = append(parts, "「"+clipRunes(singleLine(f.Title), 40)+"」")
	}
	return "：最近事实" + strings.Join(parts, "、")
}
