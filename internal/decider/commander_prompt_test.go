package decider

import (
	"strings"
	"testing"

	"github.com/kksty/saker/internal/board"
	"github.com/kksty/saker/internal/contract"
)

// The role has to be in every round prompt, not only in the first turn: a long
// session can be compacted or resumed without the skill turn still in context.
func TestCommanderRoundPromptStatesTheRoleFirst(t *testing.T) {
	p := CommanderRoundPrompt(board.View{}, "笔记", "10.0.0.0/24", ContextStatus{}, RoundContext{})
	role := strings.Index(p, "你是Saker项目的指挥官")
	if role < 0 {
		t.Fatalf("round prompt does not name the role:\n%s", p)
	}
	if role > strings.Index(p, "## 本轮") {
		t.Fatalf("role must lead the prompt, before the situation section:\n%s", p)
	}
	// A handoff round swaps the decision contract for the handoff one, but it is
	// still the commander reading it.
	h := CommanderRoundPrompt(board.View{}, "笔记", "", ContextStatus{Used: 110000, Window: 128000}, RoundContext{Resume: true})
	if !strings.Contains(h, "你是Saker项目的指挥官") {
		t.Fatalf("handoff round lost the role:\n%s", h)
	}
	// The intent definition must survive a compacted or resumed session in
	// either review mode, even when the earlier skill turn is gone.
	for name, prompt := range map[string]string{
		"round":   p,
		"handoff": h,
	} {
		// 图谱直接展示已保存的意图，续轮也要明确正文语言。
		if !strings.Contains(prompt, "意图标题、说明和验收标准用简体中文撰写，通过接口保存时同样适用") {
			t.Errorf("%s prompt is missing the Simplified Chinese requirement for intent fields", name)
		}
		if !strings.Contains(prompt, "意图归执行者") {
			t.Fatalf("%s prompt lost the intent ownership definition:\n%s", name, prompt)
		}
	}
}

// Asking for a result state in the title made pending intents read as already
// completed. Keep the next action in the title and the completion check in eval.
func TestCommanderDispatchFieldsDescribeNextActionAndAcceptance(t *testing.T) {
	p := CommanderRoundPrompt(board.View{}, "笔记", "", ContextStatus{}, RoundContext{})
	for _, want := range []string{
		"意图标题写这一步的动作",
		"`eval`（验收标准）可选",
		"填了启用评估器，空则不评估、执行者自判收手",
		"具体打法留给执行者",
		"只有操作员明确要求某种做法时，才把它写进细节与约束",
	} {
		if !strings.Contains(p, want) {
			t.Fatalf("commander prompt missing the dispatch-field guidance %q:\n%s", want, p)
		}
	}
}

// The role is global judgement, not command: intents belong to the executors,
// and the commander acts on them only where a global call is needed (queued work
// with nobody running, a gap to the operator). The round prompt is the one input
// that survives compaction and handoff, so it states that contract and no longer
// carries the dispatch playbook (path-search granularity, per-machine counting,
// "you decide merges/parks").
func TestCommanderRoundPromptStatesTheGlobalJudgementContract(t *testing.T) {
	p := CommanderRoundPrompt(board.View{}, "笔记", "", ContextStatus{}, RoundContext{})
	for _, want := range []string{
		"职责是全局判断，不是指挥",
		"终点是否达成",
		"现场是否还在起点与内置约束之内",
		"操作员的持续指令和消息是否被遵守",
		"没有需要判断或处理的变化时，本轮可以不做动作",
		"意图归执行者",
		"你保留和他们一样的意图操作权限",
		"没有执行者在跑而目标未达成时",
		"不替执行者改写或停放意图",
		"然后判断：这是否影响全局目标或边界",
		"持续指令出现或更新后，由你判断要不要出面",
	} {
		if !strings.Contains(p, want) {
			t.Fatalf("commander round prompt missing the global-judgement contract %q:\n%s", want, p)
		}
	}
	for _, gone := range []string{
		"把项目当作从起点到终点的路径搜索",
		"意图粒度由你选",
		"执行者也可以登记并派发待派发意图",
		"并入、改写或停放由你判断",
		"挂载的事实被更正后",
		"目标机器数不是意图数",
		"决定派意图、续话、停放",
		"一个意图只展开一步",
	} {
		if strings.Contains(p, gone) {
			t.Fatalf("commander round prompt still carries the dispatcher playbook %q:\n%s", gone, p)
		}
	}
}

// An operator may decide a goal change and ask the commander to record it.
// The role anchor used to rule this out even with the operator's explicit request.
func TestCommanderPromptPreservesOperatorAuthorityOverGoalChanges(t *testing.T) {
	p := CommanderRoundPrompt(board.View{}, "", "", ContextStatus{}, RoundContext{})
	if !strings.Contains(p, "项目的终点目标由操作员定义") ||
		!strings.Contains(p, "按操作员明确要求代办目标变更时，保留该条消息的出处") {
		t.Fatal("commander prompt must preserve the operator decision and its provenance")
	}
}

// The board in the prompt is the summary layer: long summaries are clipped and
// the full text is read by id — the title → summary → doc split of docs/17 §3.1.
// Ids, titles and counts must survive the projection.
func TestCommanderRoundPromptBoardIsTheSummaryLayer(t *testing.T) {
	long := strings.Repeat("细节", 300) // 600 runes, over the prompt budget
	b := board.View{
		Intents: board.Counts{Total: 1, Running: 1},
		Running: []board.Item{{
			ID: "in_x", Title: "在跑的意图", Status: "running", Summary: long,
		}},
		RecentFindings: []board.Item{{
			ID: "f_x", Title: "一条事实", Summary: long,
		}},
	}

	p := CommanderRoundPrompt(b, "笔记", "", ContextStatus{}, RoundContext{})

	if strings.Contains(p, long) {
		t.Fatal("the round prompt still carries the full summary")
	}
	for _, want := range []string{`"id":"in_x"`, `"title":"在跑的意图"`, `"id":"f_x"`, "…"} {
		if !strings.Contains(p, want) {
			t.Fatalf("prompt missing %q:\n%s", want, p)
		}
	}
	if b.Running[0].Summary != long {
		t.Fatal("round prompt mutated the board it was given")
	}
}

// "只更新笔记" used to be one of the round's named decisions, and a real round
// did exactly that — 82 note rewrites in 129 rounds, 20 of them with no other
// action. The note has two readers (the next session after a handoff, the first
// round after a compaction); the prompt must say that instead of offering note
// maintenance as a decision, and a decision-free round must be a normal
// outcome. The handoff round's rewrite-everything contract is unchanged.
func TestNonHandoffRoundDropsNoteOnlyDecision(t *testing.T) {
	p := CommanderRoundPrompt(board.View{}, "", "", ContextStatus{}, RoundContext{})
	if strings.Contains(p, "只更新笔记") {
		t.Fatalf("non-handoff round still offers note-only as a decision:\n%s", p)
	}
	for _, want := range []string{
		"没有需要判断或处理的变化时，本轮可以不做动作",
		"笔记是写给交接后的新会话和压缩后的第一轮的。",
		"会话记忆还在时，账本和 board 已经承载事实与状态",
		"每次重写的全文会留在本会话之后每一轮的上下文里",
	} {
		if !strings.Contains(p, want) {
			t.Fatalf("non-handoff round missing the note's purpose (%q):\n%s", want, p)
		}
	}
	// The purpose paragraph states facts and costs; it does not prescribe when
	// to write.
	if strings.Contains(p, "才更新笔记") {
		t.Fatalf("note purpose paragraph is prescriptive:\n%s", p)
	}
	// Near the handoff line the guidance is about the judgement, not about
	// jotting facts down as they arrive. Between the warn line (80%) and the
	// handoff line (85%) is the only window this branch renders in.
	near := CommanderRoundPrompt(board.View{}, "", "", ContextStatus{Used: 104860, Window: 128000}, RoundContext{Resume: true})
	if strings.Contains(near, "随手写进笔记") {
		t.Fatalf("pre-handoff guidance still says to jot facts into the note:\n%s", near)
	}
	if !strings.Contains(near, "交接前只需保证笔记里有当前的判断") {
		t.Fatalf("pre-handoff guidance lost the judgement-only wording:\n%s", near)
	}
}

// The prompt must speak the recorded vocabulary only: a fact has no verification
// state, so the identity paragraph must not offer unverified/verified/rejected as
// something the commander should track or wait on. Visibility stays honest: the
// board shows active fact titles and summaries, and readiness carries the current
// recorded state (withdrawn / missing) when the commander needs it.
func TestCommanderIdentityUsesRecordedVocabulary(t *testing.T) {
	id := commanderIdentityBase
	if strings.Contains(id, "等复核结果再派下游") || strings.Contains(id, "不会进入你的决策上下文") {
		t.Fatalf("commander identity still tells the commander to wait: %q", id)
	}
	for _, want := range []string{
		"board 的 `recent_findings` 展示发现的标题与摘要，`recent_notes` 展示笔记，各最多 20 条",
		"笔记行只带标题、适用范围和结果标签，正文不进入决策上下文",
		"现状见 `GET /api/intents/{id}/readiness`",
		"已撤回的事实不能挂载",
	} {
		if !strings.Contains(id, want) {
			t.Errorf("commander identity missing %q", want)
		}
	}
	// The board's session face split its fact list into recent_findings and
	// recent_notes. The identity kept naming the old recent_facts, a field no
	// payload carries, so the commander was sent after something it could not
	// read; the board the prompt rides is the session face (board.ForSession).
	if strings.Contains(id, "recent_facts") {
		t.Errorf("commander identity still names the board's retired recent_facts list: %q", id)
	}
	// The deleted status vocabulary must not leak back into the prompt: the
	// ledger has no such state to read.
	for _, banned := range []string{"unverified", "verified", "rejected", "未核验", "已核验", "已否定"} {
		if strings.Contains(id, banned) {
			t.Errorf("commander identity still names the removed review state %q: %q", banned, id)
		}
	}
	if !strings.Contains(id, "按操作员明确要求代办目标变更时，保留该条消息的出处") {
		t.Error("commander identity omits the operator's role in goal changes")
	}
}

// Mounting is not the price of admission. The identity used to present
// mounting as what links one intent to the next, to offer a no-premise intent
// only as the exception (「确实没有任何事实可引时…无前提，本轮首触探测」), and it no
// longer carried the sentence that one premise may hold several parallel
// intents. On a live project a commander read `from_fact_ids` as a condition:
// it parked an intent because no mountable premise was left and registered
// nothing more, until the operator said a new intent can start over and run in
// parallel. The ledger checks only that a mounted fact exists and is not
// withdrawn, so the mounting paragraph now says that mounting is no condition
// at all and carries the shared-premise sentence, read identically in the
// executor brief and the two skills
// (api.TestSharedPremiseSentenceIsTheSameInBriefRoundAndSkills).
//
// Boundary: the parallel sentence is pinned where it sits, after the reading
// references and before the withdrawal rule; the rest of the paragraph is held
// by the other identity tests.
func TestCommanderIdentityMakesMountingAnOptionNotACondition(t *testing.T) {
	id := commanderIdentityBase
	for _, want := range []string{
		"挂载的事实以摘要进入这条意图的任务书，并在图上把这条意图连到它们。description 写这一步要做什么；只写在 description 里的内容不进图谱，也不会带到之后的意图。",
		"只供阅读参考的放 `context_fact_ids`。" + contract.SharedPremiseParallel + "已撤回的事实不能挂载",
		"挂载不是登记或起跑的条件：这一步不建立在任何事实上时，不写 `from_fact_ids`，在 description 写明「无前提」和这一轮要做什么，并在 `interest_entity_refs` 写本轮目标实体（如 `host:10.0.0.5`）：无前提意图直接运行、挂到项目节点，不会挂起等操作员",
	} {
		if !strings.Contains(id, want) {
			t.Errorf("commander identity missing %q", want)
		}
	}
	for _, gone := range []string{"意图之间的衔接靠挂载体现", "确实没有任何事实可引时", "首触探测"} {
		if strings.Contains(id, gone) {
			t.Errorf("commander identity still frames mounting as a condition: %q", gone)
		}
	}
}

// A harness session reads a fact's evidence rows and none of its review
// records, and /api/reviews is hidden from every session. The identity used to
// tell the commander to judge a mounted fact by「核验记录」and to take them as the
// ledger's current word — an input it never receives, so after a compaction it
// went looking for a record it could not open. It now names only what the
// session can read. Boundary: readiness stays where the recorded state and the
// integrity result are read.
func TestCommanderIdentityJudgesByWhatASessionReads(t *testing.T) {
	id := commanderIdentityBase
	for _, banned := range []string{"核验记录", "复核记录"} {
		if strings.Contains(id, banned) {
			t.Fatalf("commander identity judges by review records a session cannot read (%s): %q", banned, id)
		}
	}
	for _, want := range []string{"是否采信按正文与证据自行判断", "现状见 `GET /api/intents/{id}/readiness`"} {
		if !strings.Contains(id, want) {
			t.Errorf("commander identity missing %q", want)
		}
	}
}

// continue rebuilds the task book from the intent body, so its goal and eval
// stay the original ones; a new scope needs a new intent. The identity is the
// one input that always arrives, including after compaction and handoff, so the
// anchor lives there as well as in the skill.
func TestCommanderRoundPinsContinueToTheSameIntent(t *testing.T) {
	p := CommanderRoundPrompt(board.View{}, "", "", ContextStatus{}, RoundContext{})
	for _, want := range []string{"只续原意图", "新范围另立意图"} {
		if !strings.Contains(p, want) {
			t.Fatalf("commander prompt lost continue scope anchor %q:\n%s", want, p)
		}
	}
}

// Global judgement has four parts, and the fourth is the interference /
// observation-pollution check between concurrent intents. Several intents may
// share one external instance, connection or channel; the identity must name
// the check even though the procedure lives in the commander skill.
func TestCommanderIdentityNamesConcurrentInterference(t *testing.T) {
	if strings.Contains(commanderIdentityBase, "有三件") {
		t.Fatal("the identity still says global judgement has three parts")
	}
	for _, want := range []string{"全局判断有四件", "并发意图之间有没有状态干扰或观察污染"} {
		if !strings.Contains(commanderIdentityBase, want) {
			t.Fatalf("commander identity lacks %q", want)
		}
	}
	// The registrant's two declarations ride the registration sentence, so the
	// commander can read them as the same plan text it dispatches with.
	for _, want := range []string{"`side_effects`（会改什么）", "`invariants`（依赖什么不变）"} {
		if !strings.Contains(commanderIdentityBase, want) {
			t.Fatalf("commander identity lacks the declaration %q", want)
		}
	}
}
