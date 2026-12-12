package api

import (
	"fmt"
	"strings"

	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/contract"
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
		case model.StatusDone, model.StatusParked:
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
	// Collaboration stays an affordance for a solo run — there is no workflow
	// to perform — but two situations are not optional (operator, 2026-12-11).
	// Intents can be related — one machine, one account, one result being the
	// next one's premise; without a split they re-probe the same ground and can
	// move the same account, and the split is agreed between the executors on
	// scene, not routed through the commander.
	// And a message that is read and left unanswered leaves its sender waiting
	// or guessing; the reply is the reader's own judgement, not compliance. It
	// waits for the step in hand: an answer sent at once cuts into an operation
	// in flight (operator, 2026-12-11).
	b.WriteString("- 协作按现场来：独跑、用不到同伴时按本轮指派直接做，不必使用该 skill；与其他意图相关联时（同在一台机器、共用账号或会话、一条的结果是另一条的前提），分工与合作是必须的——动手前看清它们负责哪一块、告诉对方你负责哪一块，发现与卡点互通（谁在哪台机器上见 `$SAKER_BATTLE/board` 的 `coordination`）；其余时候鼓励多沟通。\n")
	// The shared premise is not a lock: a fact several directions mount is the
	// point of the graph, and the concurrency cap (not a per-fact or per-host
	// rule) is what decides when they run.
	b.WriteString("- " + contract.SharedPremiseParallel + "\n")
	b.WriteString("- 消息尽快回：读到同伴或指挥官发给你的消息，做完手头当下这一步就回，不为回话打断正在进行的操作，也不压到收工——对方可能正等这句话决定下一步；哪怕只是「收到，现在在做 X」或什么时候给结果。回什么由你判断，带上事实 ID。\n")
	if len(peers) > 0 {
		b.WriteString("- 同伴：\n")
		for _, line := range peers {
			b.WriteString("  - " + line + "\n")
		}
	}
	b.WriteString("- 可用动作：给同伴或指挥官发消息、共享已登记的事实、把下一步登记为待派发意图并自己派发、申请接班。\n")
	// The two declarations are what a peer reads to avoid stepping on this
	// direction: they belong next to the registration action.
	b.WriteString("- 登记一步时写 `side_effects`（会改什么）和 `invariants`（依赖什么不变），各一两行：同伴的任务书靠这两项避让你的写入。\n")
	b.WriteString("- 现场交接：可直接使用意图/插话提供的账号登录；扫码、验证码或人工确认时，可随人工请求关联自己的可见浏览器 session，宿主自动跟随本轮；人工完成后继续。多站点按 URL 选择页面，同站点多账号使用独立浏览器上下文。原生结果可按需查询。\n")
	b.WriteString("- 契约与身份：harness skill `collaborate`（正文已复制到本轮 case 的 `.saker/skills/collaborate/SKILL.md`；需要协作、登录材料、浏览器现场或原生结果时先读它），")
	b.WriteString("本轮身份在 `.saker/identity.json`。\n")
	return b.String()
}

// peerFacts is what a peer has actually registered, newest first. Withdrawn
// rows are skipped rather than counted: a retracted assertion is not something
// to ask about, and one filled slot by a retracted title would hide the row the
// peer still stands behind.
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

// peerFactsSuffix renders those titles as a peer-line tail. Titles only: the
// body stays behind its intent id and version. A title is a recorded
// observation, not an established conclusion, so the reader judges it against
// the evidence by reading the fact.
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
