package decider

import (
	"strings"
	"testing"

	"github.com/kksty/saker/internal/board"
)

func TestCommanderRoundPromptStatesTheRoleFirst(t *testing.T) {
	p := CommanderRoundPrompt(board.View{}, "笔记", "10.0.0.0/24", ContextStatus{}, RoundContext{})
	role := strings.Index(p, "你是Saker项目的指挥官")
	if role < 0 {
		t.Fatalf("round prompt does not name the role:\n%s", p)
	}
	if role > strings.Index(p, "## 本轮") {
		t.Fatalf("role must lead the prompt, before the situation section:\n%s", p)
	}
	h := CommanderRoundPrompt(board.View{}, "笔记", "", ContextStatus{Used: 110000, Window: 128000}, RoundContext{Resume: true})
	if !strings.Contains(h, "你是Saker项目的指挥官") {
		t.Fatalf("handoff round lost the role:\n%s", h)
	}
	for name, prompt := range map[string]string{
		"round":   p,
		"handoff": h,
	} {
		if !strings.Contains(prompt, "意图标题、说明和验收标准用简体中文撰写，通过接口保存时同样适用") {
			t.Errorf("%s prompt is missing the Simplified Chinese requirement for intent fields", name)
		}
		if !strings.Contains(prompt, "意图是交给执行者的下一步") {
			t.Fatalf("%s prompt lost the intent handoff definition:\n%s", name, prompt)
		}
	}
}

func TestCommanderQuestionRequiresADirectOperatorAnswerEvenAtHandoff(t *testing.T) {
	for _, ctx := range []ContextStatus{{}, {HandoffForced: true}} {
		prompt := CommanderRoundPrompt(board.View{}, "", "", ctx, RoundContext{})
		for _, want := range []string{"操作员明确提问", "直接回复操作员", "尚不确定", "转达", "message_id"} {
			if !strings.Contains(prompt, want) {
				t.Errorf("handoff=%t: operator reply contract missing %q", ctx.Handoff(), want)
			}
		}
	}
}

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

func TestCommanderRoundPromptFramesIntentAsSearchSegment(t *testing.T) {
	p := CommanderRoundPrompt(board.View{}, "笔记", "", ContextStatus{}, RoundContext{})
	for _, want := range []string{
		"项目围绕任务文档的目标组织测试步骤与证据",
		"事实/意图图支持多步工作",
		"每一步产出的事实可以成为下一步挂载的前提",
		"意图粒度由你选",
		"可以是一步，也可以是一批同现场工作",
		"整条未知路径串成一条意图",
		"`eval` 也按这一段能产出的结果写",
		"执行者也可以登记并派发待派发意图",
		"board 上 running 就是已起跑",
	} {
		if !strings.Contains(p, want) {
			t.Fatalf("commander round prompt missing search-segment guidance %q:\n%s", want, p)
		}
	}
	if strings.Contains(p, "一个意图只展开一步") {
		t.Fatal("commander round prompt hardcodes a step size; splitting depth is the model's judgement")
	}
}

func TestCommanderPromptPreservesOperatorAuthorityOverGoalChanges(t *testing.T) {
	p := CommanderRoundPrompt(board.View{}, "", "", ContextStatus{}, RoundContext{})
	if !strings.Contains(p, "目标由操作员定义并维护验收口径") ||
		!strings.Contains(p, "指挥官不创建或改写目标定义") ||
		!strings.Contains(p, "仅当操作员明确要求时，指挥官可引用其消息 `operator_message_id` 代办") {
		t.Fatal("commander prompt must preserve the operator-owned goal definition and the close provenance")
	}
	for _, retired := range []string{"项目的终点目标由操作员定义", "代办目标变更"} {
		if strings.Contains(p, retired) {
			t.Fatalf("commander prompt still carries the retired goal-definition wording %q", retired)
		}
	}
}

func TestCommanderRoundPromptBoardIsTheSummaryLayer(t *testing.T) {
	long := strings.Repeat("细节", 300)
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

func TestNonHandoffRoundDropsNoteOnlyDecision(t *testing.T) {
	p := CommanderRoundPrompt(board.View{}, "", "", ContextStatus{}, RoundContext{})
	if strings.Contains(p, "只更新笔记") {
		t.Fatalf("non-handoff round still offers note-only as a decision:\n%s", p)
	}
	for _, want := range []string{
		"没有需要做的决定时可不做动作，但须说明为何没有更接近任务目标的下一步",
		"笔记是写给交接后的新会话和压缩后的第一轮的。",
		"会话记忆还在时，账本和 board 已经承载事实与状态",
		"每次重写的全文会留在本会话之后每一轮的上下文里",
	} {
		if !strings.Contains(p, want) {
			t.Fatalf("non-handoff round missing the note's purpose (%q):\n%s", want, p)
		}
	}
	for _, retired := range []string{"没有值得做的决定", "优先最短可利用链", "更接近可利用结果"} {
		if strings.Contains(p, retired) {
			t.Fatalf("commander prompt resurrected the retired action doctrine %q:\n%s", retired, p)
		}
	}
	if strings.Contains(p, "才更新笔记") {
		t.Fatalf("note purpose paragraph is prescriptive:\n%s", p)
	}
	near := CommanderRoundPrompt(board.View{}, "", "", ContextStatus{Used: 90000, Window: 128000}, RoundContext{Resume: true})
	if strings.Contains(near, "随手写进笔记") {
		t.Fatalf("pre-handoff guidance still says to jot facts into the note:\n%s", near)
	}
	if !strings.Contains(near, "交接前只需保证笔记里有当前的判断") {
		t.Fatalf("pre-handoff guidance lost the judgement-only wording:\n%s", near)
	}
}

func TestCommanderIdentityUsesRecordedVocabulary(t *testing.T) {
	id := commanderIdentityBase
	if strings.Contains(id, "等复核结果再派下游") || strings.Contains(id, "不会进入你的决策上下文") {
		t.Fatalf("commander identity still tells the commander to wait: %q", id)
	}
	for _, want := range []string{
		"board 的 `recent_findings` 展示发现的标题与摘要，`recent_notes` 展示线索，各最多 20 条",
		"线索行只带标题、适用范围和结果标签，正文不进入决策上下文",
		"现状见 `GET $SAKER_BATTLE/intents/{id}/readiness`",
		"已撤回的事实不能挂载",
	} {
		if !strings.Contains(id, want) {
			t.Errorf("commander identity missing %q", want)
		}
	}
	if strings.Contains(id, "recent_facts") {
		t.Errorf("commander identity still names the board's retired list: %q", id)
	}
	for _, banned := range []string{"unverified", "verified", "rejected", "未核验", "已核验", "已否定"} {
		if strings.Contains(id, banned) {
			t.Errorf("commander identity still names the removed review state %q: %q", banned, id)
		}
	}
	if !strings.Contains(id, "目标由操作员定义并维护验收口径") ||
		!strings.Contains(id, "仅当操作员明确要求时，指挥官可引用其消息 `operator_message_id` 代办") {
		t.Error("commander identity omits the operator-owned goal contract and close provenance")
	}
}

func TestCommanderIdentityJudgesByWhatASessionReads(t *testing.T) {
	id := commanderIdentityBase
	for _, banned := range []string{"核验记录", "复核记录"} {
		if strings.Contains(id, banned) {
			t.Fatalf("commander identity judges by review records a session cannot read (%s): %q", banned, id)
		}
	}
	for _, want := range []string{"是否采信按正文与证据自行判断", "现状见 `GET $SAKER_BATTLE/intents/{id}/readiness`"} {
		if !strings.Contains(id, want) {
			t.Errorf("commander identity missing %q", want)
		}
	}
}

func TestCommanderRoundPinsContinueToTheSameIntent(t *testing.T) {
	p := CommanderRoundPrompt(board.View{}, "", "", ContextStatus{}, RoundContext{})
	for _, want := range []string{"continue 只续原意图", "新范围另立意图"} {
		if !strings.Contains(p, want) {
			t.Fatalf("commander prompt lost continue scope anchor %q:\n%s", want, p)
		}
	}
}
