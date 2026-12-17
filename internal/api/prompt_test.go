package api

import (
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/board"
	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/contract"
	"github.com/kksty/saker/internal/decider"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

func testDB() store.DB {
	return store.DB{
		Intents: []model.Intent{
			{
				ID:          "in_new",
				Title:       "验证 /admin 越权",
				Description: "普通用户能否读到全部订单",
				Doc:         "用 uid=2 的 cookie 请求 GET /admin",
				FromFactIDs: []string{"f_1"},
			},
			// A last-round failure: a pending row with the failure recorded.
			{ID: "in_old", Title: "扫端口", Status: model.StatusPending, StoppedReason: "运行失败：测试"},
			{ID: "in_park", Title: "测 SSRF", Status: model.StatusParked, ParkReason: "需要内网出口"},
			{ID: "in_run", Title: "测登录限速", Status: model.StatusRunning},
		},
		Facts: []model.Fact{{
			ID:                 "f_1",
			Kind:               "host",
			Title:              "10.0.0.5 开放 8080",
			Summary:            "tomcat 9.0.31",
			Doc:                "curl -s http://10.0.0.5:8080/ → Server: Apache-Coyote/1.1",
			DeclaredConfidence: "observed",
			Origin:             model.OriginDeclared,
		}},
		Goals: []model.Goal{{Statement: "拿到管理员权限", QuantifiedTarget: "至少一条可复现的 vault 事实"}},
	}
}

// A conclusion must carry the conditions it was observed under. "403" alone is
// not a fact about the endpoint: it is a fact about one identity under one
// request. The row says what was recorded, and says "无记录" when no condition
// was recorded — never "anonymous" and never "other identities were tested".
func TestFactRenderingKeepsObservationConditions(t *testing.T) {
	db := testDB()
	db.Evidence = []model.Evidence{
		{
			ID: "e_anon", RunID: "r_1", IntentID: "in_new", Name: "anon-403.txt",
			URI: "in_new/raw/anon-403.txt",
			Conditions: &model.EvidenceConditions{
				Auth: model.AuthAnonymous, Principal: "none",
				Request: &model.EvidenceRequest{Method: "GET", Path: "/admin"},
			},
		},
		{ID: "e_legacy", RunID: "r_1", IntentID: "in_new", Name: "legacy.txt", URI: "in_new/raw/legacy.txt"},
	}
	db.Facts = []model.Fact{
		{
			ID: "f_anon", Kind: "note", Title: "匿名访问 /admin 被拒",
			Summary: "GET /admin 返回 403", DeclaredConfidence: "observed",
			EvidenceIDs: []string{"e_anon"},
		},
		{
			ID: "f_legacy", Kind: "note", Title: "旧证据没有条件",
			Summary: "有原件但未记录身份", DeclaredConfidence: "observed",
			EvidenceIDs: []string{"e_legacy"},
		},
	}
	db.Intents[0].FromFactIDs = []string{"f_anon", "f_legacy"}

	p := BuildPrompt(db, db.Intents[0], "", "", "", 0, false)
	for _, want := range []string{
		"身份/现场：auth=anonymous",
		"principal=none",
		"request=GET /admin",
		"（未记录其他条件）",
	} {
		if !strings.Contains(p, want) {
			t.Fatalf("premise does not carry the recorded condition %q:\n%s", want, p)
		}
	}
	// The legacy row must not be upgraded to anonymous, and the renderer must
	// not claim the other identities were tested.
	for _, unwanted := range []string{"auth=anonymous principal=none request=GET /admin；身份/现场：无记录"} {
		if strings.Contains(p, unwanted) {
			t.Fatalf("unexpected condition rendering %q", unwanted)
		}
	}
	if strings.Count(p, "身份/现场：无记录") != 1 {
		t.Fatalf("unrecorded conditions must render exactly once for the legacy row:\n%s", p)
	}
	if strings.Contains(p, "其他身份已测试") || strings.Contains(p, "其他身份未被拒绝") {
		t.Fatalf("renderer asserted an untested identity:\n%s", p)
	}
}

// A dispatch names its premises by fact id. When the ledger cannot resolve one,
// the brief must say the premise is unproven — not that it may be ignored, which
// is the same as defaulting an unknown to "does not matter".
func TestMissingSourceFactIsNotSilentlyIgnorable(t *testing.T) {
	db := testDB()
	db.Intents[0].FromFactIDs = []string{"f_missing"}
	p := BuildPrompt(db, db.Intents[0], "", "", "", 0, false)
	for _, want := range []string{"挂载的事实无法核对", "按未成立处理", "在交接里写明缺失"} {
		if !strings.Contains(p, want) {
			t.Fatalf("missing premise is not stated plainly (%q):\n%s", want, p)
		}
	}
	if strings.Contains(p, "可忽略") {
		t.Fatalf("missing premise still reads as ignorable:\n%s", p)
	}
}

// The opening leaves judgment with the executor for every source, including old rows.
const expectedExecutorOpening = "你是执行者。下面的意图是发起者给出的下一步：它说明这一步要做什么、怎样算完成，不规定你怎么做。照做、改造、换路或上报由你按现场判断，平台不校验你是否照做；派发者附带的路线与步骤只是参考，不是完成条件。判断与理由写进交接。"

func TestBuildPromptSections(t *testing.T) {
	db := testDB()
	p := BuildPrompt(db, db.Intents[0], "10.0.0.0/24", "", "", 0, true)

	for _, want := range []string{
		// The brief opens with the task source, not with an anonymous role line.
		// The testDB fixture has no CreatedBy (legacy row), so the source is
		// omitted and only the plain executor opening remains.
		expectedExecutorOpening,
		"意图标题、说明和验收标准用简体中文撰写，通过接口保存时同样适用",
		"命令和引用原文按原样保留",
		"## 本轮指派",
		"验证 /admin 越权",
		"普通用户能否读到全部订单",
		"用 uid=2 的 cookie 请求 GET /admin",
		"## 派生自这些事实",
		"（摘要层；正文与证据按 fact id 取）",
		"10.0.0.5 开放 8080",
		"tomcat 9.0.31",
		"## 简报",
		"已停放（不是待办；如需重开，交给指挥官）",
		"测 SSRF",
		"需要内网出口",
		"上一轮运行失败（历史记录，不是结论；是否重走由本轮判断）",
		"扫端口",
		"没有记录原因",
		"在跑的其他意图",
		"测登录限速",
		"10.0.0.0/24",
		// The boundary is a dynamic snapshot: assets come and go during a test
		// and the operator updates it through messages, never through a parser.
		// The snapshot is the only cross-intent view a run has (D58).
		"## 本轮输入文件（只读）",
		runInputFile,
		"不要把整份文件读进上下文",
		"## 事实写入",
		`"$SAKER_BIN" declare`,
		"发现的事实写入账本",
		// The evidence example must be a path the model can copy: the old
		// placeholder ("本目录真实文件") said nothing about where to put it, and
		// the false rule "`.saker/` 里的不算" contradicted the ledger (any real
		// file under the case counts, as long as the declared path matches).
		`"evidence":["api-users.json"]`,
		"证据放 case 根目录",
		"路径必须和文件实际位置一致",
		// Titles are what the graph and board show; host/service stay machine
		// keys, everything else is Chinese prose with the raw text in doc.
		"`title` 是索引",
		"简体中文短句",
	} {
		if !strings.Contains(p, want) {
			t.Errorf("prompt missing %q\n---\n%s", want, p)
		}
	}

	// The worker brief must not carry the operator-defined project goals (audit
	// F12.3): the operator owns them and the worker's target is its own intent +
	// Eval.
	for _, unwanted := range []string{"拿到管理员权限", "vault fact", "## 目标"} {
		if strings.Contains(p, unwanted) {
			t.Errorf("worker brief leaked a global goal (%q):\n%s", unwanted, p)
		}
	}
	// The project endpoint goal is the operator's; the brief states that fact and
	// keeps the worker's own target boundary (its own intent + Eval).
	if !strings.Contains(p, "项目终点目标由操作员定义") || !strings.Contains(p, "本轮的目标就是本意图及其「验收标准」") {
		t.Errorf("brief does not state the worker's own target boundary:\n%s", p)
	}

	// The brief must not prescribe a penetration method or name a specific
	// harness tool: the harness supplies tool guidance, the operator owns the
	// method constraints.
	for _, unwanted := range []string{"换入口、换工具", "neutron 模板"} {
		if strings.Contains(p, unwanted) {
			t.Errorf("prompt still prescribes method or names a harness tool (%q):\n%s", unwanted, p)
		}
	}

	// The long contract moved into the skill (D23): the prompt keeps only the
	// minimum that must survive a missing skill.
	for _, unwanted := range []string{
		"交接契约（必读）",
		"不要用 `.saker/` 里的文件当证据",
		"`.saker/`、`.cyber/` 里的不算",
		// The fact doc (commands, raw response) must not ride the brief: it is
		// read by fact id (docs/17 §3.1).
		"Apache-Coyote/1.1",
	} {
		if strings.Contains(p, unwanted) {
			t.Errorf("prompt still carries the long form: %q", unwanted)
		}
	}

	// A failed run is history, not a verdict: it must not be listed as parked.
	if strings.Contains(p, "已停放（不是待办；如需重开，交给指挥官）：\n- 扫端口") {
		t.Error("failed intent listed as parked")
	}
	if strings.Contains(p, "上次执行失败") {
		t.Error("prompt invented a failure reason")
	}

	// The intent itself must never be excluded from the brief by budget.
	if strings.Contains(p, "已停放（不是待办；如需重开，交给指挥官）：\n- 验证 /admin 越权") {
		t.Error("intent listed as its own exclusion")
	}
	if strings.Contains(p, "- 测登录限速\n- 测登录限速") {
		t.Error("running list duplicated")
	}

	// Without a snapshot there is no pointer: the brief must not promise a file
	// that was never written.
	noGraph := BuildPrompt(db, db.Intents[0], "", "", "", 0, false)
	if strings.Contains(noGraph, runInputFile) {
		t.Error("prompt points at a snapshot that was not written")
	}
}

func TestHandoffAllowsProgressiveDeclarations(t *testing.T) {
	var b strings.Builder
	writeHandoff(&b, "")
	for _, want := range []string{"发现的事实写入账本", "共享事实实时可见", "声明体："} {
		if !strings.Contains(b.String(), want) {
			t.Fatalf("missing progressive contract: %s", want)
		}
	}
}

// The fact-writing section says how a discovered fact is written into the
// ledger: it carries no mandatory/optional framing, and the retired
// "no declaration = no handoff" sentence stays gone (operator, 2026-12-03).
// Other brief sections keep their own "（可选）" labels (subtasks, playbooks), so
// that check is scoped to the fact-writing section itself.
func TestHandoffSectionDescribesWritesWithoutRequirementFraming(t *testing.T) {
	db := testDB()
	p := BuildPrompt(db, db.Intents[0], "", "", "", 0, false)
	for _, want := range []string{"## 事实写入", "发现的事实写入账本"} {
		if !strings.Contains(p, want) {
			t.Errorf("brief missing the fact-writing description %q:\n%s", want, p)
		}
	}
	for _, banned := range []string{"（必做）", "没有声明 = 这一轮没有交接", "不是每轮的产出要求", "什么都不写", "跑完没结论也要写一条"} {
		if strings.Contains(p, banned) {
			t.Errorf("brief states whether declarations are required (%q):\n%s", banned, p)
		}
	}

	var b strings.Builder
	writeHandoff(&b, "")
	section := b.String()
	for _, banned := range []string{"（必做）", "（可选）"} {
		if strings.Contains(section, banned) {
			t.Errorf("fact-writing section labels itself %q:\n%s", banned, section)
		}
	}
	for _, want := range []string{"**身份**", "**断言类型**", "**结论可复核**", "**证据**", "**更正、撤回与死后打捞**", "`POST $SAKER_AGENT/facts/<id>/withdraw`", "**收口**"} {
		if !strings.Contains(section, want) {
			t.Errorf("fact-writing section lost declaration rule %q", want)
		}
	}
}

// The handoff contract is a task book, not a manual: every extra rule costs
// evidence budget and repeats what the skill or the harness tool description
// already says. It is compressed to six statements (identity, claim type,
// reproducibility, evidence, correction/withdrawal/salvage, closure) plus the
// conditional evaluator note. This pins the shape so a later edit cannot grow it
// back into a numbered manual without a deliberate review; the failing case is a
// seventh top-level rule, which is what the pre-narrowing section had.
func TestHandoffContractStaysCompact(t *testing.T) {
	var plain strings.Builder
	writeHandoff(&plain, "")
	rules := 0
	for _, line := range strings.Split(plain.String(), "\n") {
		if strings.HasPrefix(line, "- ") {
			rules++
		}
	}
	if rules != 6 {
		t.Fatalf("handoff has %d top-level rules, want 6:\n%s", rules, plain.String())
	}
	for _, want := range []string{"**身份**", "**断言类型**", "**结论可复核**", "**证据**", "**更正、撤回与死后打捞**", "`POST $SAKER_AGENT/facts/<id>/withdraw`", "**收口**"} {
		if !strings.Contains(plain.String(), want) {
			t.Fatalf("handoff lost rule %q:\n%s", want, plain.String())
		}
	}

	// The evaluator note is conditional: only an evaluated run can be reopened
	// after the stop, so a plain run must not be told it will be evaluated.
	if strings.Contains(plain.String(), "你停手后本轮还要过验收评估") {
		t.Fatal("plain run was told it will be evaluated")
	}
	var evaluated strings.Builder
	writeHandoff(&evaluated, "必须拿到 admin 200")
	if !strings.Contains(evaluated.String(), "你停手后本轮还要过验收评估") {
		t.Fatal("evaluated run lost the post-stop evaluation note")
	}
}

// The graph and the handoff declare evidence on one base: the run's own case
// directory. The old prompt taught the "../" shape for `.saker/graph.json` and then
// required every declared facts path to open "在 case 根下", so models copied
// the graph form into facts.jsonl and the ledger dropped whole fact lines.
// Reused cross-case evidence is legal; the boundary is the project cases
// directory, not the single case directory.
func TestBuildPromptEvidenceBaseIsUnified(t *testing.T) {
	db := testDB()
	p := BuildPrompt(db, db.Intents[0], "10.0.0.0/24", "", "", 0, true)

	for _, want := range []string{
		"`evidence` 路径以**本轮 case 目录**为基准",
		"本 run 写 `raw/x`",
		"复用别的 case 写 `../in_x/…`",
		// The graph spells a ledger URI with a parent hop ("../.evidence/objects/x",
		// "../in_x/file") and that form is registrable as it stands; the evidence
		// rows an API read returns are relative to the cases root and need the
		// hop added. Neither carries an "in_xxx/" prefix to strip.
		"图里的证据路径带 `../`，照原样登记即可",
		"接口里证据行的 `uri` 相对 cases 根，登记时在前面加 `../`",
		"声明路径必须和文件实际位置一致",
		"解析结果必须落在项目 cases 目录内的某个 case",
		"`../../x` 会让整条声明被拒绝",
	} {
		if !strings.Contains(p, want) {
			t.Errorf("prompt missing the unified evidence rule %q\n---\n%s", want, p)
		}
	}
	// The rule is defined once, in the write contract; input pointers must not
	// repeat the same path examples beside it.
	if n := strings.Count(p, "`evidence` 路径以**本轮 case 目录**为基准"); n != 1 {
		t.Errorf("unified evidence rule appears %d times in the brief, want once:\n%s", n, p)
	}

	for _, unwanted := range []string{
		// The old rule rejected the very "../in_x/…" form graph.json shows.
		"每个路径都能在 case 根下打开",
		"形如 `../in_x/file`",
	} {
		if strings.Contains(p, unwanted) {
			t.Errorf("prompt still carries the old contradicting rule %q\n---\n%s", unwanted, p)
		}
	}
}

// Evidence quality: the prompt must say what makes a file useful as proof, not
// only where to put it. The report copies declared evidence verbatim, so a
// script or a model-written note declared as evidence reaches the client as
// "proof" while proving nothing (D94).
func TestBuildPromptDefinesUsefulEvidence(t *testing.T) {
	db := testDB()
	p := BuildPrompt(db, db.Intents[0], "10.0.0.0/24", "", "", 0, false)

	for _, want := range []string{
		"## 证据（原始材料）",
		"目标、请求/命令、响应/输出原文",
		"脚本、说明、中间产物不算证据",
		"它们跑出来的原始输出才算",
		"每条结论附可复核的原始证据",
		"只登记为线索（confidence=inferred）",
		"核验只是可选的独立记录",
		"结论是否成立以证据为准",
	} {
		if !strings.Contains(p, want) {
			t.Fatalf("prompt missing evidence standard %q:\n%s", want, p)
		}
	}

	// The standard belongs to the deliverable, stated before the declaration
	// mechanics: read after the fact-writing header, it is just an afterthought.
	if strings.Index(p, "## 证据") > strings.Index(p, "## 事实写入") {
		t.Fatalf("evidence contract placed after fact writing:\n%s", p)
	}
}

func TestEvidenceContractRemainsWithoutProjectConstraints(t *testing.T) {
	db := testDB()
	p := BuildPrompt(db, db.Intents[0], "", "", "", 0, false)
	if !strings.Contains(p, "每条结论附可复核的原始证据") || !strings.Contains(p, "核验只是可选的独立记录") {
		t.Fatal("disabling project constraints removed the executor evidence contract")
	}
}

// A retry note is decider commentary for humans, not an intent constraint. It
// lives in Intent.Notes, which BuildPrompt never reads; the failure line uses
// structured state, never the harness exit log, so evaluator internals
// ("verdict") cannot leak through history either.
func TestBuildPromptSeparatesRetryNotesAndHarnessLog(t *testing.T) {
	db := testDB()
	db.Intents[0].Doc = "原约束：只读枚举。"
	db.Intents[0].Notes = []model.IntentNote{{
		At: time.Now(), Kind: model.IntentNoteRetry,
		Text: "上次评测器调用错误导致 eval_error，并调用 verdict 落库。",
	}}
	db.Intents[0].RunID = "r_prev"
	db.Intents[0].Attempts = 2
	db.Runs = []model.Run{{
		ID: "r_prev", IntentID: db.Intents[0].ID, Status: model.RunFailed,
		StopReason: "completed", LastState: "eval_error",
		ExitReason: "evaluate attempt 1 failed: model did not call verdict tool",
	}}

	p := BuildPrompt(db, db.Intents[0], "10.0.0.0/24", "", "", 0, false)

	for _, unwanted := range []string{"verdict", "评测器", "重派说明"} {
		if strings.Contains(strings.ToLower(p), strings.ToLower(unwanted)) {
			t.Fatalf("prompt still carries decider/evaluator text %q:\n%s", unwanted, p)
		}
	}
	if !strings.Contains(p, "原约束：只读枚举") {
		t.Fatalf("prompt lost the real constraint:\n%s", p)
	}
	if !strings.Contains(p, "上次结束：eval_error") {
		t.Fatalf("prompt did not use the structured run state:\n%s", p)
	}
}

// A stray `n in a Go string literal looks like a newline and is not one; it
// reaches the executor as literal backtick-n. Cheap to check, silent when
// broken. Backticked words (`note`, `neutron`) are fine — only a `n that is
// not followed by a letter is a broken escape.
// Tool use belongs to the harness, not to our dispatch prompt. The executor
// already gets the harness's own tool descriptions and shell; writing shell or
// file-tool instructions here contradicted them (the old cmd.exe line made the
// model wrap commands in another shell). Keep only the task and handoff
// contract.
func TestBuildPromptLeavesToolUseToTheHarness(t *testing.T) {
	db := testDB()
	p := BuildPrompt(db, db.Intents[0], "10.0.0.0/24", "/data/pocs", "/data/kb", 0, false)
	low := strings.ToLower(p)

	for _, unwanted := range []string{
		"bash",
		"cmd.exe",
		"powershell",
		"shell",
		"grep",
		"glob",
		"read/",
		"/dev/null",
		"curl -o",
		"neutron -u",
		"neutron -i",
		// The POC library pointer must stay vendor-neutral: the executor finds
		// templates from the case path, not from a named harness tool.
		"neutron 模板",
	} {
		if strings.Contains(low, unwanted) {
			t.Errorf("prompt still teaches tool use: %q", unwanted)
		}
	}

	// The 4.1 subtask section is the one exception that names a harness tool on
	// purpose: the native `subagent` modes (sync/fork/async) are a capability the
	// executor would otherwise not know it has, and the section only says what
	// the tool buys plus the "material must be refined into a fact/lead/evidence"
	// rule — it does not teach how to call any tool, and the mode mechanics stay
	// in the harness tool description. Since 2026-12-11 it encourages the modes
	// instead of only offering them, and names the tool without a conditional:
	// Saker excludes only `benchmark` and the operator does not exclude
	// `subagent`, so every round's tool surface carries it.
	if !strings.Contains(p, "本轮工具面有 harness 原生 `subagent`，鼓励用") {
		t.Errorf("prompt lost the native subagent capability line")
	}

	// The task contract must survive the cleanup. Playbook recording moved out
	// of the mandatory handoff into its own optional section; its two anchors
	// moved with it.
	for _, want := range []string{
		"## 纪律",
		"## 事实写入",
		"证据放 case 根目录",
		`"$SAKER_BIN" declare`,
		"写入账本",
		"## 打法（可选）",
		"是否记录由你判断",
	} {
		if !strings.Contains(p, want) {
			t.Errorf("prompt lost task contract %q", want)
		}
	}
}

// toolCommandLine matches a harness tool name followed by a flag — the shape of
// an actual invocation, not a bare tool or directory name. The harness's own
// tool descriptions are already in the model's context, so a command line
// restated in the prompt is a second truth: update one side and the model reads
// the stale copy.
var toolCommandLinePattern = regexp.MustCompile(`(?i)\b(neutron|gogo|katana|proton|spray|zombie|terminal|curl|nuclei)\s+-{1,2}[a-zA-Z]`)

// TestPromptCarriesNoToolCommandLines pins the boundary between what the control
// plane owns and what the harness owns: a prompt assigns which library or file
// belongs to this round, which endpoint and request header reach the battlefield,
// and what counts as done; how a harness tool is invoked — curl included —
// belongs to that tool's description. It covers the dispatch brief and the
// commander round prompt.
func TestPromptCarriesNoToolCommandLines(t *testing.T) {
	db := testDB()
	in := db.Intents[0]
	variants := []struct {
		name   string
		prompt string
	}{
		{"full dispatch", BuildPromptWithFocus(db, in, "10.0.0.0/24", "/data/pocs", "/data/kb",
			time.Minute, true, true, "上一轮接班笔记：先核 /admin 的读权限。")},
		{"no optional summaries", buildPromptWithoutOptionalSummaries(db, in, "10.0.0.0/24", "/data/pocs", "/data/kb",
			time.Minute, true, true, "")},
		{"bare dispatch", BuildPrompt(db, in, "", "/data/pocs", "", 0, false)},
		{"commander turn input", (&Server{APIBase: "http://127.0.0.1:8080"}).CommanderHeader() + "\n\n" +
			decider.CommanderRoundPrompt(board.View{}, "## 笔记正文\n固定夹具。\n",
				"10.0.0.0/24", decider.ContextStatus{}, decider.RoundContext{})},
	}
	for _, v := range variants {
		loc := toolCommandLinePattern.FindStringIndex(v.prompt)
		if loc == nil {
			continue
		}
		lineNo, line := promptLineAt(v.prompt, loc[0])
		t.Fatalf("%s: prompt restates a harness tool command line %q at line %d (byte %d); the tool description already covers it:\n%s",
			v.name, v.prompt[loc[0]:loc[1]], lineNo, loc[0], line)
	}
}

// promptLineAt returns the 1-based line number of byte offset at and that line's
// text, so a gate failure points at the exact segment to remove.
func promptLineAt(p string, at int) (int, string) {
	start := strings.LastIndex(p[:at], "\n") + 1
	end := strings.Index(p[at:], "\n")
	if end < 0 {
		end = len(p)
	} else {
		end += at
	}
	return strings.Count(p[:at], "\n") + 1, p[start:end]
}

// The POC section assigns this round's library and nothing more. How to point
// the scanner at it is the harness tool description's contract; restating the
// flag and its default here duplicated that contract and could drift from it.
func TestPOCSectionAssignsLibraryWithoutToolUsage(t *testing.T) {
	db := testDB()
	p := BuildPrompt(db, db.Intents[0], "", "/data/pocs", "", 0, false)
	for _, want := range []string{"本轮 POC 库目录：/data/pocs", "本轮的模板集就是它"} {
		if !strings.Contains(p, want) {
			t.Fatalf("prompt lost POC assignment %q:\n%s", want, p)
		}
	}
	start := strings.Index(p, "## POC 库")
	if start < 0 {
		t.Fatalf("prompt lost the POC section:\n%s", p)
	}
	section := p[start:]
	if end := strings.Index(section, "\n## "); end >= 0 {
		section = section[:end]
	}
	for _, unwanted := range []string{"neutron", "-t", "-j", "用法"} {
		if strings.Contains(section, unwanted) {
			t.Fatalf("POC section restates tool usage %q:\n%s", unwanted, section)
		}
	}
}

func TestBuildPromptHasNoStrayBacktickN(t *testing.T) {
	db := testDB()
	p := BuildPrompt(db, db.Intents[0], "10.0.0.0/24", "/data/pocs", "/data/kb", time.Minute, true)
	for i := 0; ; {
		j := strings.Index(p[i:], "`n")
		if j < 0 {
			break
		}
		at := i + j
		next := byte(0)
		if at+2 < len(p) {
			next = p[at+2]
		}
		if next == 0 || !((next >= 'a' && next <= 'z') || (next >= 'A' && next <= 'Z')) {
			t.Fatalf("prompt contains a literal `n instead of a newline at %d:\n%s", at, p)
		}
		i = at + 2
	}
}

func TestCommanderDocsCarryConstraintAndStart(t *testing.T) {
	s := New(nil, nil, t.TempDir(), t.TempDir())
	s.Scope = "10.0.0.0/24"
	s.Description = "不要动平台的数据"
	if got := s.Constraints(); got != "不要动平台的数据" {
		t.Fatalf("constraints = %q, want the document verbatim", got)
	}
	got := s.CommanderDocs()
	for _, want := range []string{"## 约束\n不要动平台的数据", "## 起点\n10.0.0.0/24"} {
		if !strings.Contains(got, want) {
			t.Fatalf("commander docs missing %q: %s", want, got)
		}
	}
	if strings.Contains(got, "授权") {
		t.Fatalf("commander docs must not talk about authorization: %s", got)
	}
}

func TestBuildPromptCarriesEvalAndPlaybooks(t *testing.T) {
	db := store.DB{
		Intents: []model.Intent{{
			ID: "in_x", Title: "复用", Description: "d",
			Eval:        "至少找到一条可复现的凭据复用路径",
			FromFactIDs: []string{"f_note"},
		}},
		Facts: []model.Fact{
			{ID: "f_note", Kind: "note", Title: "普通事实", Summary: "不是打法"},
			// A confirmed playbook needs sources that carry bytes and match the
			// claim version the confirmation bound; otherwise the brief labels it
			// a candidate.
			{ID: "f_src", Kind: "vuln", Title: "有证据来源", ClaimVersion: 1, EvidenceIDs: []string{"ev_1"}},
		},
		Playbooks: []model.Playbook{
			{ID: "pb_old", Title: "旧打法", When: "旧", Status: model.PlaybookConfirmed, Origin: model.PlaybookFromExecutor, FromFactIDs: []string{"f_src"}, FromFactClaims: map[string]uint64{"f_src": 1}},
			{ID: "pb_1", Title: "ThinkPHP RCE", When: "5.0.x 可用", Doc: "curl /index.php?s=...",
				Status: model.PlaybookConfirmed, Origin: model.PlaybookFromExecutor, Outcome: model.PlaybookSuccess, FromFactIDs: []string{"f_src"}, FromFactClaims: map[string]uint64{"f_src": 1}},
		},
	}
	p := BuildPrompt(db, db.Intents[0], "", "", "/data/kb", 0, false)
	for _, want := range []string{"## 验收标准", "可复现的凭据复用", "## 可复用打法", "[确认] ThinkPHP RCE（pb_1）：5.0.x 可用", "GET $SAKER_BATTLE/playbooks/<id>", ".saker/kb/entries", "已复制到本轮 case", "### f_note · note"} {
		if !strings.Contains(p, want) {
			t.Fatalf("prompt missing %q:\n%s", want, p)
		}
	}
	// Playbook recall is an index, not a manual: the body is read by id, so a
	// long recipe and the internal recall diagnostics do not ride every brief.
	for _, unwanted := range []string{"curl /index.php", "前提匹配=", "关系核对="} {
		if strings.Contains(p, unwanted) {
			t.Fatalf("prompt embedded playbook detail %q instead of indexing it:\n%s", unwanted, p)
		}
	}
	// A playbook is knowledge, not a fact: it must not leak into the fact
	// sections, and the prompt must say it needs checking.
	if !strings.Contains(p, "用之前先按现场核对") {
		t.Fatalf("playbook section lost its untrusted-data warning:\n%s", p)
	}
	// No posture section: division of labor comes from the direction itself,
	// not from a role the commander labels the executor with (D65).
	if strings.Contains(p, "## 角色") {
		t.Fatalf("executor prompt still carries a role section:\n%s", p)
	}
}

func TestPlaybookRecallKeepsRelevantAndOmitsUnrelatedEntries(t *testing.T) {
	now := time.Now()
	db := store.DB{
		Intents: []model.Intent{{
			ID: "in_x", Title: "打 ThinkPHP", Description: "thinkphp 5.0 的站",
		}},
		Playbooks: []model.Playbook{
			{ID: "pb_recent", Title: "Redis 未授权", When: "6379", Status: model.PlaybookConfirmed, UpdatedAt: now},
			{ID: "pb_tag", Title: "ThinkPHP RCE", When: "5.0.x 可用",
				Tags: []string{"product:thinkphp", "technique:rce"}, Status: model.PlaybookConfirmed, UpdatedAt: now.Add(-time.Hour)},
		},
	}
	p := BuildPrompt(db, db.Intents[0], "", "", "", 0, false)
	relevant := strings.Index(p, "ThinkPHP RCE")
	recent := strings.Index(p, "Redis 未授权")
	if relevant < 0 || recent >= 0 {
		t.Fatalf("relevant playbook not first (relevant=%d recent=%d):\n%s", relevant, recent, p)
	}
}

// Only three confirmed entries fit in the brief, and the slots go to entries
// whose sources actually back them: a writer's declaration with a source that
// carries no evidence is a candidate line, never a fourth "[确认]" and never a
// displaced qualified entry.
func TestUnevidencedDeclarationDoesNotTakeAConfirmedSlot(t *testing.T) {
	qualified := func(id, title string) model.Playbook {
		return model.Playbook{ID: id, Title: title, When: "thinkphp 5.0", Status: model.PlaybookConfirmed,
			FromFactIDs: []string{"f_good"}, FromFactClaims: map[string]uint64{"f_good": 1}}
	}
	db := store.DB{
		Intents: []model.Intent{{ID: "in_x", Title: "打 ThinkPHP", Description: "thinkphp 5.0"}},
		Facts: []model.Fact{
			{ID: "f_good", Kind: "vuln", Title: "有证据来源", ClaimVersion: 1, EvidenceIDs: []string{"ev_1"}},
			{ID: "f_bad", Kind: "vuln", Title: "无证据来源", ClaimVersion: 1},
		},
		Playbooks: []model.Playbook{
			qualified("pb_a", "ThinkPHP 打法 A"),
			qualified("pb_b", "ThinkPHP 打法 B"),
			qualified("pb_c", "ThinkPHP 打法 C"),
			{ID: "pb_bad", Title: "ThinkPHP 无证据打法", When: "thinkphp 5.0",
				Status: model.PlaybookConfirmed, FromFactIDs: []string{"f_bad"}},
		},
	}
	p := BuildPrompt(db, db.Intents[0], "", "", "", 0, false)
	for _, want := range []string{"[确认] ThinkPHP 打法 A", "[确认] ThinkPHP 打法 B", "[确认] ThinkPHP 打法 C"} {
		if !strings.Contains(p, want) {
			t.Fatalf("qualified entry missing %q:\n%s", want, p)
		}
	}
	if got := strings.Count(p, "[确认]"); got != 3 {
		t.Fatalf("confirmed lines = %d, want the 3 qualified entries:\n%s", got, p)
	}
	if !strings.Contains(p, "[候选·来源待补] ThinkPHP 无证据打法") {
		t.Fatalf("unqualified declaration is not a candidate line:\n%s", p)
	}
	if strings.Contains(p, "[确认] ThinkPHP 无证据打法") {
		t.Fatalf("an unevidenced source was labelled confirmed:\n%s", p)
	}
}

func TestNegativePlaybooksRemainHistoryWithoutAutomaticReuse(t *testing.T) {
	db := store.DB{Intents: []model.Intent{{ID: "in_x", Title: "current task"}}, Playbooks: []model.Playbook{
		{ID: "pb_negative", Title: "historical-negative-marker", Outcome: model.PlaybookDeadEnd, Status: model.PlaybookConfirmed},
		{ID: "pb_positive", Title: "reusable-success-marker", When: "current task", Outcome: model.PlaybookSuccess, Status: model.PlaybookConfirmed},
	}}
	p := BuildPrompt(db, db.Intents[0], "", "", "", 0, false)
	if strings.Contains(p, "historical-negative-marker") || !strings.Contains(p, "reusable-success-marker") {
		t.Fatalf("recall=%s", p)
	}
	if len(db.Playbooks) != 2 {
		t.Fatal("history was changed")
	}
}

// A commander's candidate is a lead, not knowledge: it appears only when it
// matches the direction, it is labelled, and it never displaces the confirmed
// entry it may be about.
func TestPlaybookCandidatesAreLabelledAndRankedBelowConfirmed(t *testing.T) {
	db := store.DB{
		Intents: []model.Intent{{ID: "in_x", Title: "打 ThinkPHP", Description: "thinkphp 5.0"}},
		Facts: []model.Fact{
			{ID: "f_src", Kind: "vuln", Title: "有证据来源", EvidenceIDs: []string{"ev_1"}},
		},
		Playbooks: []model.Playbook{
			{ID: "pb_confirmed", Title: "ThinkPHP RCE", When: "5.0.x 可用", Status: model.PlaybookConfirmed, FromFactIDs: []string{"f_src"}},
			{ID: "pb_candidate", Title: "ThinkPHP 反序列化", When: "thinkphp 版本上探到 5.1 再试",
				Tags:   []string{"product:thinkphp"},
				Status: model.PlaybookCandidate, Origin: model.PlaybookFromCommander},
			{ID: "pb_unrelated", Title: "Redis 未授权", When: "6379", Status: model.PlaybookCandidate, Origin: model.PlaybookFromCommander},
			{ID: "pb_dead", Title: "旧入口", When: "thinkphp 已修", Status: model.PlaybookRetired},
		},
	}
	p := BuildPrompt(db, db.Intents[0], "", "", "", 0, false)
	if !strings.Contains(p, "[候选·来源待补] ThinkPHP 反序列化") {
		t.Fatalf("candidate missing or unlabelled:\n%s", p)
	}
	if strings.Contains(p, "Redis 未授权") {
		t.Fatalf("an unrelated candidate took a slot:\n%s", p)
	}
	if strings.Contains(p, "旧入口") {
		t.Fatalf("retired playbook still recalled:\n%s", p)
	}
	if strings.Index(p, "ThinkPHP RCE") > strings.Index(p, "ThinkPHP 反序列化") {
		t.Fatalf("confirmed entry must come first:\n%s", p)
	}
}

func TestBuildPromptCarriesOwnLastFailure(t *testing.T) {
	db := store.DB{
		Intents: []model.Intent{{
			ID: "in_x", Title: "重试", Description: "再试一次",
			RunID: "r_old", Attempts: 2,
		}},
		Runs: []model.Run{{
			ID: "r_old", IntentID: "in_x", Status: model.RunFailed,
			StopReason: "provider_auth", DeclaredFacts: 1,
		}},
	}
	p := BuildPrompt(db, db.Intents[0], "", "", "", 0, false)
	for _, want := range []string{"## 本意图历史", "第 2 次派发", "provider_auth", "交接事实 1 条"} {
		if !strings.Contains(p, want) {
			t.Fatalf("prompt missing %q:\n%s", want, p)
		}
	}
	// The history section is a record, not advice: the old line prescribed
	// switching entry/tool/evidence on retry, which is the model's own call.
	if !strings.Contains(p, "以上只是历史记录，不代表本轮必须怎么做") {
		t.Fatalf("history section does not mark itself as non-prescriptive:\n%s", p)
	}
	if strings.Contains(p, "换入口、换工具") {
		t.Fatalf("history section prescribes the next attempt:\n%s", p)
	}
}

// The worker must not receive the operator-defined project goals (audit F12.3):
// the operator owns them and the worker's target is its own intent + Eval.
// This is a role boundary, not a size optimisation — a long prompt used to emit
// only the first goal, and the old test pinned "every goal survives"; now no
// goal survives, on purpose.
func TestBuildPromptDoesNotInjectGlobalGoals(t *testing.T) {
	var long strings.Builder
	for i := 0; i < 800; i++ {
		long.WriteString("细节")
	}
	db := store.DB{
		Intents: []model.Intent{{
			ID: "in_x", Title: "多目标", Description: "x",
			Doc:  long.String(),
			Eval: "本意图自己的验收标准",
		}},
		Goals: []model.Goal{
			{ID: "g_1", Statement: "目标一"},
			{ID: "g_2", Statement: "目标二"},
			{ID: "g_3", Statement: "目标三"},
		},
	}
	p := BuildPrompt(db, db.Intents[0], "", "", "", 0, false)
	for _, banned := range []string{"目标一", "目标二", "目标三"} {
		if strings.Contains(p, banned) {
			t.Fatalf("worker brief carried global goal %q:\n%s", banned, p)
		}
	}
	// The worker's own target and acceptance criterion must still be there.
	for _, want := range []string{"本意图自己的验收标准", "项目终点目标由操作员定义", "多个意图之间的取舍由指挥官掌握", "本轮的目标就是本意图及其「验收标准」"} {
		if !strings.Contains(p, want) {
			t.Fatalf("prompt missing %q:\n%s", want, p)
		}
	}
}

func TestBuildPromptTruncatesSourceFacts(t *testing.T) {
	big := strings.Repeat("细节", 400) // over the per-fact summary budget
	var facts []model.Fact
	var ids []string
	for i := 0; i < 40; i++ {
		id := "f_" + string(rune('a'+i%26)) + string(rune('a'+i/26))
		ids = append(ids, id)
		facts = append(facts, model.Fact{ID: id, Kind: "host", Title: "事实 " + id, Summary: big})
	}
	db := store.DB{
		Intents: []model.Intent{{ID: "in_x", Title: "大清单", FromFactIDs: ids}},
		Facts:   facts,
	}
	p := BuildPrompt(db, db.Intents[0], "", "", "", 0, false)
	if !strings.Contains(p, "（已截断，其余事实未列出；需要时按 fact id 取）") {
		t.Fatalf("expected truncation marker, got:\n%s", p)
	}
	// The bound is the facts budget plus the fixed sections (identity, subtasks,
	// discipline, evidence, handoff, playbook pointers). The slack covers those,
	// not extra facts: the 40 big summaries would be ~16000 runes on their own.
	// The fixed sections grew with the time-basis contract: each fact row now
	// states its observation/entry times (and says "unknown" when absent), and
	// the handoff contract carries the optional observed_at rule. Those lines are
	// bounded per row and the fact section is still clipped at factsBudget. Each
	// clipped summary row also carries one explicit truncation-marker line, so
	// the fixed slack covers up to a handful of those lines. The task book also
	// carries explicit $SAKER_BATTLE read paths and the *_query base rule for
	// input/focus/graph manifests; keep those in the fixed-section allowance.
	if n := len([]rune(p)); n > factsBudget+7400 {
		t.Fatalf("prompt not bounded: %d runes", n)
	}
}

// The dispatch brief carries the summary layer: id/kind/title, a clipped summary
// and the evidence state. Commands and raw output (the doc) stay in the ledger
// and are read by id (docs/17 §3.1). There is no review-state column: a fact row
// has no verdict, and the only state marker is withdrawal.
func TestBuildPromptFactRowsAreTheSummaryLayer(t *testing.T) {
	summary := strings.Repeat("可复现的注入点。", 100) // 800 runes
	db := store.DB{
		Intents: []model.Intent{{ID: "in_x", Title: "看一条事实", FromFactIDs: []string{"f_1"}}},
		Facts: []model.Fact{{
			ID: "f_1", Kind: "vuln", Title: "SQL 注入",
			Summary:     summary,
			Doc:         "curl -s 'http://t/?id=1' --data ...\n原始响应正文",
			EvidenceIDs: []string{"e_1"},
		}},
	}
	p := BuildPrompt(db, db.Intents[0], "", "", "", 0, false)

	for _, want := range []string{
		"### f_1 · vuln · SQL 注入",
		"可复现的注入点。",
		"证据：已登记 1 条",
		"（摘要层；正文与证据按 fact id 取）",
		"…",
	} {
		if !strings.Contains(p, want) {
			t.Fatalf("prompt missing %q:\n%s", want, p)
		}
	}
	for _, bad := range []string{"curl -s", "原始响应正文", summary} {
		if strings.Contains(p, bad) {
			t.Fatalf("prompt carries the doc body or the full summary (%q):\n%s", bad, p)
		}
	}
}

// A clipped summary must say so. The renderer used to append the same "…" a
// writer may end their own summary with, so a model could not tell an author's
// ellipsis from a platform cut. The marker is derived from the rune count:
// 400 runes (including an author-written trailing ellipsis) stay untouched,
// 401 runes are cut and carry the marker, and a 401-rune summary whose last
// rune is the author's ellipsis still triggers the marker even though the
// clipped text looks identical to what the author wrote.
func TestFactSummaryTruncationIsMarked(t *testing.T) {
	const marker = "（摘要已截断：原文超过 400 字，后文未显示；完整摘要、正文与证据按 fact id 取）"
	if got := factSummaryTruncationNote(); got != marker {
		t.Fatalf("truncation note = %q, want %q", got, marker)
	}
	cases := []struct {
		name        string
		summary     string
		wantMarker  bool
		wantSummary string
	}{
		{
			name:        "exactly at limit",
			summary:     strings.Repeat("甲", factSummaryRunes),
			wantSummary: strings.Repeat("甲", factSummaryRunes),
		},
		{
			name:        "author ellipsis within limit",
			summary:     strings.Repeat("乙", factSummaryRunes-1) + "…",
			wantSummary: strings.Repeat("乙", factSummaryRunes-1) + "…",
		},
		{
			name:        "one over limit",
			summary:     strings.Repeat("丙", factSummaryRunes) + "尾",
			wantMarker:  true,
			wantSummary: strings.Repeat("丙", factSummaryRunes) + "…",
		},
		{
			name:        "author ellipsis cut at limit",
			summary:     strings.Repeat("丁", factSummaryRunes) + "…",
			wantMarker:  true,
			wantSummary: strings.Repeat("丁", factSummaryRunes) + "…",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := renderFact(model.Fact{ID: "f_1", Kind: "note", Title: "摘要边界", Summary: tc.summary})
			if !strings.Contains(got, tc.wantSummary) {
				t.Fatalf("rendered summary lost the expected text:\n%s", got)
			}
			hasMarker := strings.Contains(got, marker)
			if hasMarker != tc.wantMarker {
				t.Fatalf("truncation marker present = %v, want %v:\n%s", hasMarker, tc.wantMarker, got)
			}
			// The marker is its own line, right after the summary.
			if tc.wantMarker && !strings.Contains(got, tc.wantSummary+"\n"+marker+"\n") {
				t.Fatalf("truncation marker is not the line after the summary:\n%s", got)
			}
			if !tc.wantMarker && strings.Contains(got, "摘要已截断") {
				t.Fatalf("untruncated summary claimed truncation:\n%s", got)
			}
		})
	}

	// Integration: the dispatch brief carries the same marker.
	long := strings.Repeat("戊", factSummaryRunes+1)
	db := store.DB{
		Intents: []model.Intent{{ID: "in_x", Title: "任务书", FromFactIDs: []string{"f_1"}}},
		Facts:   []model.Fact{{ID: "f_1", Kind: "host", Title: "主机", Summary: long}},
	}
	p := BuildPrompt(db, db.Intents[0], "", "", "", 0, false)
	if !strings.Contains(p, marker) {
		t.Fatalf("dispatch brief did not mark a clipped summary:\n%s", p)
	}
	if strings.Contains(p, long) {
		t.Fatalf("dispatch brief pasted the untruncated summary:\n%s", p)
	}
}

// Knowledge that does not speak to this direction must not open an empty
// section: a header with nothing under it costs tokens and teaches nothing.
func TestNoPlaybookSectionWhenNothingMatches(t *testing.T) {
	db := store.DB{
		Intents: []model.Intent{{ID: "in_x", Title: "打 SSH", Description: "22 端口"}},
		Playbooks: []model.Playbook{
			{ID: "pb_1", Title: "Redis 未授权", When: "6379", Status: model.PlaybookCandidate},
			{ID: "pb_2", Title: "老打法", When: "x", Status: model.PlaybookRetired},
		},
	}
	p := BuildPrompt(db, db.Intents[0], "", "", "", 0, false)
	if strings.Contains(p, "## 可复用打法") {
		t.Fatalf("empty playbook section must not be emitted:\n%s", p)
	}
}

// A fresh dispatch of a recycled direction must carry the note the previous
// run left behind: the new session has no conversation memory at all.
func TestBuildPromptRecordsRecoveredWorkerNoteWithoutBody(t *testing.T) {
	db := testDB()
	note := "已确认：/admin 对普通用户返回 200\n下一步：导出订单并留原始响应"
	p := BuildPromptWithWorkerNote(db, db.Intents[0], "", "", "", 0, false, note)

	for _, want := range []string{
		"## 你的笔记（worker-note.md，由之前运行留下）",
		"是历史判断，不是事实或证据",
		// The recycling contract is always there for a worker, note or not.
		"## 上下文与回收",
		"`.saker/worker-note.md`",
		// The shared battlefield is readable with the round's own token.
		"战场态势（只读）",
	} {
		if !strings.Contains(p, want) {
			t.Fatalf("prompt missing %q:\n%s", want, p)
		}
	}
	if strings.Contains(p, note) {
		t.Fatal("worker note prose entered the dispatch prompt")
	}
	if !strings.Contains(p, "harness 会在上下文接近上限时自动压缩") {
		t.Fatalf("recycling section must say compaction is automatic:\n%s", p)
	}
}

// The worker note contract is soft and about role, like the commander's: no
// line/byte quota, facts cited by id instead of copied, and the length stays the
// worker's judgement. A hard cap would turn the note into a form to fill and
// would silently cut the tail where the next step lives (D106).
func TestWorkerPromptCarriesTheSoftNoteContract(t *testing.T) {
	db := testDB()
	p := BuildPrompt(db, db.Intents[0], "", "", "", 0, false)
	for _, want := range []string{"供后续接手核对", "事实和证据按 ID 引用"} {
		if !strings.Contains(p, want) {
			t.Fatalf("worker prompt missing %q:\n%s", want, p)
		}
	}
	for _, banned := range []string{"8KB", "笔记预算"} {
		if strings.Contains(p, banned) {
			t.Fatalf("worker prompt states a hard note quota (%q):\n%s", banned, p)
		}
	}
}

// A first dispatch has no note to recover: the section is absent, not empty.
func TestBuildPromptWithoutWorkerNoteHasNoNoteSection(t *testing.T) {
	db := testDB()
	p := BuildPrompt(db, db.Intents[0], "", "", "", 0, false)
	if strings.Contains(p, "## 你的笔记") {
		t.Fatalf("first dispatch carried a recovered-note section:\n%s", p)
	}
	if !strings.Contains(p, "## 上下文与回收") {
		t.Fatalf("first dispatch must still state the context/recycling contract:\n%s", p)
	}
}

// The graph snapshot is a bounded index, not a document to paste into the turn.
// A prompt that says "read it first" makes every short-lived run pay for the
// whole file even when only one fact matters; the cost grows with the campaign.
func TestGraphPointerSpendsContextOnDemand(t *testing.T) {
	db := testDB()
	p := BuildPrompt(db, db.Intents[0], "", "", "", 0, true)
	if !strings.Contains(p, "不要把整份文件读进上下文") {
		t.Fatalf("graph pointer does not warn against reading the whole snapshot:\n%s", p)
	}
	if !strings.Contains(p, "事实按 ID 用 `saker_facts` 读（HTTP 兜底 `GET $SAKER_BATTLE/facts/<id>`）") {
		t.Fatalf("graph pointer does not say how to read details:\n%s", p)
	}
	if strings.Contains(p, "先看它：") {
		t.Fatalf("old whole-file instruction is still present:\n%s", p)
	}
}

// TestTaskSourceLine pins the opening "task source" line. The first line says
// where the direction came from — commander dispatch, a peer executor's parallel
// publication, or the operator — and falls back to the plain executor opening
// when CreatedBy is empty/unclassifiable (old rows). It is attribution, not
// permission: the authorization boundary and the persistent instructions still
// follow, and no role may be claimed in the first person.
func TestTaskSourceLine(t *testing.T) {
	const (
		commanderExtra    = "该意图由指挥官基于全局前沿判定下发，是事实/意图图长链路上的一段，不是整个项目目标：本轮按本意图及其验收收口，把结果落成事实，它会成为下一段的挂载前提；值得独立开展的下一步可以登记为待派发意图并直接派发（受项目并发上限，粒度由你选），也可以交给指挥官判断。"
		authorizationNote = "授权来源"
	)
	const sourceTitle = "发现 /admin 的独立线索"

	cases := []struct {
		name      string
		createdBy string
		// sourceTag is the expected bracketed source tag; empty means the
		// legacy fallback opening with no tag at all.
		sourceTag string
		extra     string
		// titled is true when the source direction's title must appear inside
		// the tag; untitled is true when the tag must omit the 「title」 part.
		titled   bool
		untitled bool
	}{
		{name: "commander", createdBy: collab.CommanderID, sourceTag: "【任务来源：指挥官全局派发】", extra: commanderExtra},
		{name: "operator", createdBy: collab.OperatorID, sourceTag: "【任务来源：操作员】"},
		{name: "executor", createdBy: collab.ParticipantID("in_peer"), sourceTag: "【任务来源：同项目执行者 pt_in_peer】"},
		// Old rows carry no CreatedBy, and a non-collab string is not an
		// initiator the ledger can resolve: the prompt names no source.
		{name: "legacy empty", createdBy: ""},
		{name: "legacy unknown participant", createdBy: "pt"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			db := testDB()
			db.Intents = append(db.Intents,
				model.Intent{ID: "in_src", Title: sourceTitle},
				model.Intent{ID: "in_blank", Title: " \n\t "},
			)
			in := model.Intent{ID: "in_target", Title: "验证订单越权", CreatedBy: tc.createdBy}
			p := BuildPrompt(db, in, "10.0.0.0/24", "", "", time.Minute, false)

			lines := strings.SplitN(p, "\n", 3)
			if len(lines) < 2 || lines[0] == "" {
				t.Fatalf("prompt has no opening line:\n%s", p)
			}
			// The operator-priority paragraph comes first; the task-source line and
			// the current time follow it.
			if strings.TrimSpace(lines[0]) != strings.TrimSpace(contract.OperatorPriority) {
				t.Fatalf("first paragraph = %q, want the operator priority sentence", lines[0])
			}
			first := lines[1]
			// Everything after the source line is one block: 约束 and the
			// assignment come before the current-time line.
			if rest := lines[2]; strings.Index(rest, "当前时间：") < 0 ||
				strings.Index(rest, "## 约束") > strings.Index(rest, "当前时间：") {
				t.Fatalf("constraint/time order changed after the source line:\n%s", p)
			}
			if !strings.Contains(first, expectedExecutorOpening) {
				t.Fatalf("opening line lost the executor task statement: %q", first)
			}
			if tc.sourceTag == "" {
				if first != expectedExecutorOpening {
					t.Fatalf("legacy opening = %q, want exactly %q", first, expectedExecutorOpening)
				}
				if strings.Contains(first, "【任务来源") {
					t.Fatalf("legacy row invented a task source: %q", first)
				}
			} else {
				if !strings.HasPrefix(first, tc.sourceTag) {
					t.Fatalf("opening = %q, want source tag prefix %q", first, tc.sourceTag)
				}
				if n := strings.Count(first, "【任务来源："); n != 1 {
					t.Fatalf("opening carries %d task source tags, want 1: %q", n, first)
				}
			}
			if tc.extra != "" && !strings.Contains(first, tc.extra) {
				t.Fatalf("opening line missing the source-specific sentence %q: %q", tc.extra, first)
			}
			if tc.titled && !strings.Contains(first, "「"+sourceTitle+"」") {
				t.Fatalf("opening line missing the source direction title: %q", first)
			}
			if tc.untitled && (strings.Contains(first, "「") || strings.Contains(first, "」")) {
				t.Fatalf("opening line must omit the unknown title, not leave empty quotes: %q", first)
			}
			if strings.Contains(p, authorizationNote) {
				t.Fatalf("prompt still explains that the task source is not permission:\n%s", p)
			}
			// No first-person role claims anywhere in the prompt.
			for _, banned := range []string{"我是执行者", "我是指挥官", "我是操作员"} {
				if strings.Contains(p, banned) {
					t.Fatalf("prompt claims a role in the first person: %q", banned)
				}
			}
			// Order: opening → 约束 → 本轮指派 → current time → hard timeout.
			at := func(marker string) int { return strings.Index(p, marker) }
			opening, constraints, assignment := at(expectedExecutorOpening), at("## 约束"), at("## 本轮指派")
			now, hardTimeout := at("当前时间："), at("## 硬超时")
			if opening < 0 || constraints < 0 || assignment < 0 || now < 0 || hardTimeout < 0 {
				t.Fatalf("prompt section missing:\n%s", p)
			}
			if !(opening < constraints && constraints < assignment && assignment < now && now < hardTimeout) {
				t.Fatalf("section order: opening=%d constraints=%d assignment=%d time=%d timeout=%d",
					opening, constraints, assignment, now, hardTimeout)
			}
		})
	}
}

// The commander writes from the ledger and phrases what it believes about the
// target as a possibility; this sentence is the other half of that contract. A
// 「可能是 X」that the executor treats as established skips the on-scene check,
// so the commander-sourced opening says whose reading of the scene wins. It
// rides the commander-sourced line only: for any other source there is no
// remote commander whose inference it would describe.
func TestCommanderSourcedOpeningLeavesTheSceneToTheExecutor(t *testing.T) {
	db := testDB()
	in := model.Intent{ID: "in_target", Title: "验证订单越权", CreatedBy: collab.CommanderID}
	first := strings.SplitN(BuildPrompt(db, in, "", "", "", time.Minute, false), "\n", 2)[1]
	for _, want := range []string{"指挥官不在现场", "先到现场确认再依赖", "与现场不符就按现场走；要不要回话由你判断"} {
		if !strings.Contains(first, want) {
			t.Fatalf("commander-sourced opening missing %q: %q", want, first)
		}
	}
	for _, createdBy := range []string{collab.OperatorID, ""} {
		in.CreatedBy = createdBy
		first := strings.SplitN(BuildPrompt(db, in, "", "", "", time.Minute, false), "\n", 2)[1]
		if strings.Contains(first, "指挥官不在现场") {
			t.Fatalf("opening for source %q describes a commander inference: %q", createdBy, first)
		}
	}
}

// Two headings used to understate what their section asks for. The subtask
// heading read「（可选）」and the body only offered the tool, so the three
// native modes went unused; and the running-intent list said only「避免重复」,
// which says what not to do on a shared machine and not what comes first —
// splitting the work with the intents already on it. Both now say so (operator,
// 2026-12-11); the mode mechanics stay in the harness tool description.
func TestBriefHeadingsAskForDelegationAndSplit(t *testing.T) {
	db := testDB()
	p := BuildPrompt(db, db.Intents[0], "", "", "", 0, true)
	for _, want := range []string{
		"## 子任务\n",
		"`sync`/`async`/`fork` 三种形态都鼓励用",
		"各自的上下文与返回方式见工具描述",
		"需要当轮拿到的结果就用 `sync` 等它返回",
		"在跑的其他意图（相关联的先分工，避免重复）：",
	} {
		if !strings.Contains(p, want) {
			t.Fatalf("brief missing %q:\n%s", want, p)
		}
	}
	for _, gone := range []string{"## 子任务（可选）", "在跑的其他意图（避免重复）", "同机的先分工"} {
		if strings.Contains(p, gone) {
			t.Fatalf("brief still carries the retired heading %q:\n%s", gone, p)
		}
	}
}

// TestTaskSourceTitleFoldedAndClipped pins the source-title treatment: old
// titles may carry newlines, and a title is only a label, so it is folded to one
// line and clipped at 40 runes. An empty title omits the「title」part instead of
// producing empty quotes.
// TestFactMarkers pins the one-line label in front of a fact row. A fact has no
// verification state, so there are only three shapes: a live record (no label),
// a note (reference material, not a conclusion) and a withdrawn record. The old
// blanket "待复核假设" label and the verified/unverified/rejected wording are gone.
func TestFactMarkers(t *testing.T) {
	withdrawnAt := time.Now()
	cases := []struct {
		name   string
		fact   model.Fact
		marker string
	}{
		{"live", model.Fact{ID: "f_ok", Kind: "host", Title: "活跃事实"}, ""},
		{"note", model.Fact{ID: "f_note", Kind: "note", Title: "线索"},
			"【线索：note 只用于验证或反证】\n"},
		{"withdrawn", model.Fact{ID: "f_wd", Kind: "note", Title: "已撤回", RetractedAt: &withdrawnAt},
			"【已撤回：不构成结论；当前断言不可用；旧版本可按显式 record_version/claim_version 读取核对（不构成本轮当前前提）；核验记录仍仅操作员可读】\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := renderFact(tc.fact)
			if tc.marker == "" {
				if strings.HasPrefix(got, "【") {
					t.Fatalf("fact carries an unexpected state label: %q", got)
				}
				return
			}
			if !strings.HasPrefix(got, tc.marker) {
				t.Fatalf("state label = %q, want prefix %q", got, tc.marker)
			}
		})
	}

	// Integration: source-facts rows use the same renderer, and no retired
	// review-state word survives in the prompt.
	db := testDB()
	db.Intents[0].FromFactIDs = []string{"f_note", "f_live", "f_wd"}
	db.Facts = []model.Fact{
		{ID: "f_note", Kind: "note", Title: "线索"},
		{ID: "f_live", Kind: "host", Title: "活跃事实"},
		{ID: "f_wd", Kind: "vuln", Title: "已撤回", RetractedAt: &withdrawnAt},
	}
	p := BuildPrompt(db, db.Intents[0], "", "", "", 0, false)
	for _, want := range []string{
		"【线索：note 只用于验证或反证】",
		"【已撤回：不构成结论；当前断言不可用；旧版本可按显式 record_version/claim_version 读取核对（不构成本轮当前前提）；核验记录仍仅操作员可读】",
		"### f_note · note",
		"### f_live · host",
		"### f_wd · vuln",
	} {
		if !strings.Contains(p, want) {
			t.Fatalf("prompt missing fact marker %q:\n%s", want, p)
		}
	}
	for _, retired := range []string{"【待复核假设：仅供核对", "【已否定：不构成结论】", "【状态未知：按未核验对待】", "· verified", "· unverified", "· rejected"} {
		if strings.Contains(p, retired) {
			t.Fatalf("prompt resurrected the retired review-state wording %q:\n%s", retired, p)
		}
	}
	if strings.Contains(p, "仅可按 id 查阅历史") {
		t.Fatalf("prompt promises a fact history read a harness session cannot do:\n%s", p)
	}
}

func TestContextFactsAreReadingChoicesNotPremises(t *testing.T) {
	db := testDB()
	db.Intents[0].ContextFactIDs = []string{"f_ctx", "f_note"}
	db.Facts = append(db.Facts,
		model.Fact{ID: "f_ctx", Kind: "host", Title: "LIVE-TITLE", Summary: "LIVE-SUMMARY"},
		model.Fact{ID: "f_note", Kind: "note", Title: "一条线索"},
	)
	p := BuildPrompt(db, db.Intents[0], "", "", "", 0, false)

	for _, want := range []string{
		"## 参考事实",
		"这些是阅读选择，不是本意图挂载的事实；摘要层照录，正文与证据按 fact id 取，是否采信结合证据自行判断，记录状态见账本。",
		"【线索：note 只用于验证或反证】",
	} {
		if !strings.Contains(p, want) {
			t.Fatalf("context-facts section missing %q:\n%s", want, p)
		}
	}
	if strings.Contains(p, "## 参考事实与待复核假设") {
		t.Fatalf("context-facts section still uses the old heading:\n%s", p)
	}
	if strings.Contains(p, "正文照录") {
		t.Fatalf("context-facts section still claims the body is copied verbatim:\n%s", p)
	}
	if !strings.Contains(p, "### f_ctx · host · LIVE-TITLE") || !strings.Contains(p, "LIVE-SUMMARY") {
		t.Fatal("a live context fact must show its title and summary")
	}
	if strings.Contains(p, "unverified") || strings.Contains(p, "未核验") {
		t.Fatalf("context-facts section resurrected the retired review-state wording:\n%s", p)
	}
	premises, context := strings.Index(p, "## 派生自这些事实"), strings.Index(p, "## 参考事实")
	if premises < 0 || context < 0 || premises > context {
		t.Fatalf("premise/context order: premises=%d context=%d\n%s", premises, context, p)
	}
}

// A parked reason often puts the decision at the end ("不再重开"). The brief
// must not cut it at the old 80-rune limit while still bounding the section.
func TestParkedReasonSurvivesTheBriefClip(t *testing.T) {
	db := testDB()
	db.Intents[2].ParkReason = "测定完成：" + strings.Repeat("覆盖矩阵完整，", 6) + "run 末段因网关错误 failed，不再重开。"
	p := BuildPrompt(db, db.Intents[0], "", "", "", 0, false)
	if !strings.Contains(p, "不再重开。") {
		t.Fatalf("brief clipped the park decision:\n%s", p)
	}
}

// A live fact renders its title and summary with no caveat: the row has no
// review state, and the evidence line is the reader's material.
func TestRenderFactShowsLiveText(t *testing.T) {
	f := model.Fact{ID: "f_x", Kind: "host", Title: "TITLE-X", Summary: "SUMMARY-X"}
	shown := renderFact(f)
	for _, want := range []string{"TITLE-X", "SUMMARY-X", "证据：无（未声明证据或无已知原件）"} {
		if !strings.Contains(shown, want) {
			t.Fatalf("rendering missing %q: %q", want, shown)
		}
	}
	for _, unwanted := range []string{"unverified", "verified", "rejected", "复核已关闭", "待复核", "不能代替"} {
		if strings.Contains(shown, unwanted) {
			t.Fatalf("live rendering carries retired wording %q: %q", unwanted, shown)
		}
	}
	// Withdrawal is the only state that changes the rendering: the text is
	// withheld and the row says why it cannot be used.
	retractedAt := time.Now()
	withdrawn := f
	withdrawn.RetractedAt = &retractedAt
	if got := renderFact(withdrawn); strings.Contains(got, "TITLE-X") || strings.Contains(got, "SUMMARY-X") {
		t.Fatalf("withdrawn rendering exposed the text: %q", got)
	}
}

// PendingEvidence is the whole declared path set, never the unregistered
// subset. The task-book/handoff row must state registered count, declared
// original count, incomplete preservation and the unrecorded per-path gap;
// declared paths may only be listed under a "declared paths (may already be
// registered)" label. M=0 must not claim evidence is only registered at
// settlement — it may still be running or preservation may have failed.
func TestRenderFactEvidencePreservationStates(t *testing.T) {
	partial := model.Fact{
		ID: "f_partial", Kind: "vuln", Title: "部分保全",
		EvidenceIDs:     []string{"e_a", "e_b"},
		PendingEvidence: []string{"raw/a.txt", "raw/b.txt", "raw/c.txt"},
	}
	shown := renderFact(partial)
	for _, want := range []string{
		"证据：已登记 2 条；声明原件 3 份，未完整保全。具体未登记项账本未记录，无法确定。",
		"声明路径（其中可能已有登记项）：raw/a.txt、raw/b.txt、raw/c.txt",
	} {
		if !strings.Contains(shown, want) {
			t.Fatalf("partial rendering missing %q:\n%s", want, shown)
		}
	}
	for _, bad := range []string{"另有声明但未登记", "未登记 1", "未登记 2", "收口时才登记", "pending_evidence"} {
		if strings.Contains(shown, bad) {
			t.Fatalf("partial rendering carries misleading %q:\n%s", bad, shown)
		}
	}

	declaredOnly := model.Fact{
		ID: "f_declared", Kind: "vuln", Title: "只声明",
		PendingEvidence: []string{"raw/x.txt"},
	}
	shown = renderFact(declaredOnly)
	for _, want := range []string{
		"证据：已登记 0 条；声明原件 1 份，可能尚未收口，或收口时未能保全。具体未登记项账本未记录，无法确定。",
		"声明路径（其中可能已有登记项）：raw/x.txt",
	} {
		if !strings.Contains(shown, want) {
			t.Fatalf("declared-only rendering missing %q:\n%s", want, shown)
		}
	}
	if strings.Contains(shown, "收口时才登记") {
		t.Fatalf("declared-only rendering still claims settlement-only registration:\n%s", shown)
	}

	complete := model.Fact{ID: "f_ok", Kind: "vuln", Title: "完整", EvidenceIDs: []string{"e_1", "e_2"}}
	shown = renderFact(complete)
	if !strings.Contains(shown, "证据：已登记 2 条") || strings.Contains(shown, "声明路径") ||
		strings.Contains(shown, "未完整保全") {
		t.Fatalf("complete rendering wrong:\n%s", shown)
	}

	// Many declared paths: the path list is clipped, but the declared count
	// remains the full N and the label says the list is truncated.
	many := model.Fact{ID: "f_many", Kind: "vuln", Title: "多条声明", EvidenceIDs: []string{"e_1"}}
	for i := 0; i < 50; i++ {
		many.PendingEvidence = append(many.PendingEvidence, fmt.Sprintf("raw/%02d.txt", i))
	}
	shown = renderFact(many)
	for _, want := range []string{"声明原件 50 份，未完整保全", "声明路径（其中可能已有登记项；已截断）"} {
		if !strings.Contains(shown, want) {
			t.Fatalf("many-path rendering missing %q:\n%s", want, shown)
		}
	}

	// Withheld rows stop before the evidence section; a pending list must not
	// leak through the placeholder.
	hidden := model.Fact{
		ID: "f_hidden", Kind: "vuln", Title: "旧标题",
		PendingEvidence: []string{"raw/old.txt"},
		Withheld:        &model.FactWithheld{Reason: model.WithheldWithdrawn, Note: "本次读取未展示正文：该记录已撤回"},
	}
	shown = renderFact(hidden)
	for _, bad := range []string{"raw/old.txt", "声明路径", "已登记"} {
		if strings.Contains(shown, bad) {
			t.Fatalf("withheld rendering leaked %q:\n%s", bad, shown)
		}
	}
}

// Refs are citations that have no registered original (a file the run named
// that is gone, a URL, an artifact id). They are not evidence and not part of
// the retained declared-file path set. The task-book/handoff row must name
// them and say they are not counted as registered evidence; it must never call
// such a fact "未声明证据". A withheld or withdrawn row renders no refs, and a
// fact without refs keeps its previous bytes.
func TestRenderFactRefsAreCitationsWithoutOriginals(t *testing.T) {
	missing := model.Fact{ID: "f_missing", Kind: "vuln", Title: "缺失材料的结论",
		Refs: []model.Ref{{Scheme: model.RefFile, Locator: "raw/missing.txt"}}}
	shown := renderFact(missing)
	for _, want := range []string{
		"证据：已登记 0 条",
		"引用：另有 1 项引用无已登记原件（不计入已登记证据）：file:raw/missing.txt",
	} {
		if !strings.Contains(shown, want) {
			t.Fatalf("missing-file rendering missing %q:\n%s", want, shown)
		}
	}
	for _, bad := range []string{"未声明证据", "无已知原件", "声明路径"} {
		if strings.Contains(shown, bad) {
			t.Fatalf("missing-file rendering carries misleading %q:\n%s", bad, shown)
		}
	}

	mixed := model.Fact{ID: "f_mixed", Kind: "vuln", Title: "部分缺失的结论",
		EvidenceIDs: []string{"e_ok"},
		Refs:        []model.Ref{{Scheme: model.RefFile, Locator: "raw/missing.txt"}}}
	shown = renderFact(mixed)
	for _, want := range []string{
		"证据：已登记 1 条",
		"引用：另有 1 项引用无已登记原件（不计入已登记证据）：file:raw/missing.txt",
	} {
		if !strings.Contains(shown, want) {
			t.Fatalf("mixed rendering missing %q:\n%s", want, shown)
		}
	}
	if strings.Contains(shown, "未声明证据") || strings.Contains(shown, "未完整保全") {
		t.Fatalf("mixed evidence+refs rendering is misleading:\n%s", shown)
	}

	urlOnly := model.Fact{ID: "f_url", Kind: "vuln", Title: "只有外部链接的结论",
		Refs: []model.Ref{{Scheme: model.RefURL, Locator: "https://target.example/admin"}}}
	shown = renderFact(urlOnly)
	for _, want := range []string{
		"证据：已登记 0 条",
		"引用：另有 1 项引用无已登记原件（不计入已登记证据）：url:https://target.example/admin",
	} {
		if !strings.Contains(shown, want) {
			t.Fatalf("url-only rendering missing %q:\n%s", want, shown)
		}
	}
	if strings.Contains(shown, "未声明证据") {
		t.Fatalf("url-only rendering still says 未声明证据:\n%s", shown)
	}

	// A fact that is both partially preserved and missing a cited file: the
	// existing evidence/declared-path lines stay, and the refs line follows
	// them with the artifact scheme named.
	both := model.Fact{ID: "f_both", Kind: "vuln", Title: "部分保全且缺文件",
		EvidenceIDs:     []string{"e_ok"},
		PendingEvidence: []string{"raw/a.txt", "raw/b.txt"},
		Refs:            []model.Ref{{Scheme: model.RefArtifact, Locator: "ax_1"}}}
	shown = renderFact(both)
	evidenceAt := strings.Index(shown, "证据：已登记 1 条；声明原件 2 份，未完整保全。")
	declaredAt := strings.Index(shown, "声明路径（其中可能已有登记项）：raw/a.txt、raw/b.txt")
	refsAt := strings.Index(shown, "引用：另有 1 项引用无已登记原件（不计入已登记证据）：artifact:ax_1")
	if evidenceAt < 0 || declaredAt < 0 || refsAt < 0 || !(evidenceAt < declaredAt && declaredAt < refsAt) {
		t.Fatalf("pending+refs rendering/order wrong (evidence=%d declared=%d refs=%d):\n%s",
			evidenceAt, declaredAt, refsAt, shown)
	}

	// Many refs: the count is the full number, the printed list is clipped and
	// marked as truncated.
	many := model.Fact{ID: "f_many", Kind: "vuln", Title: "多条引用"}
	for i := 0; i < 60; i++ {
		many.Refs = append(many.Refs, model.Ref{Scheme: model.RefFile, Locator: fmt.Sprintf("raw/ref-%02d.txt", i)})
	}
	shown = renderFact(many)
	for _, want := range []string{
		"证据：已登记 0 条",
		"引用：另有 60 项引用无已登记原件（不计入已登记证据；列表已截断）：file:raw/ref-00.txt、",
	} {
		if !strings.Contains(shown, want) {
			t.Fatalf("many-refs rendering missing %q:\n%s", want, shown)
		}
	}

	// A stored ref whose locator text is empty is still a recorded citation:
	// the row must not fall back to "未声明证据".
	blank := model.Fact{ID: "f_blank", Kind: "vuln", Title: "引用位置缺失",
		Refs: []model.Ref{{Scheme: model.RefFile, Locator: "  "}}}
	shown = renderFact(blank)
	if strings.Contains(shown, "未声明证据") ||
		!strings.Contains(shown, "引用：另有 1 项引用无已登记原件（不计入已登记证据）：（引用位置未记录）") {
		t.Fatalf("blank-locator ref rendering wrong:\n%s", shown)
	}

	// No refs: the old bytes stay byte-for-byte (no refs line at all).
	plain := model.Fact{ID: "f_plain", Kind: "vuln", Title: "没有证据"}
	shown = renderFact(plain)
	if !strings.Contains(shown, "证据：无（未声明证据或无已知原件）") || strings.Contains(shown, "引用：") {
		t.Fatalf("no-ref rendering changed:\n%s", shown)
	}

	// Withheld rows stop before the evidence section: a stale refs list must
	// not leak through the placeholder.
	hidden := model.Fact{
		ID: "f_hidden", Kind: "vuln", Title: "旧标题",
		Refs:     []model.Ref{{Scheme: model.RefFile, Locator: "raw/old.txt"}},
		Withheld: &model.FactWithheld{Reason: model.WithheldAssertionChanged, Note: "本次读取未展示正文：该记录已有更新断言"},
	}
	shown = renderFact(hidden)
	for _, bad := range []string{"raw/old.txt", "引用：", "已登记"} {
		if strings.Contains(shown, bad) {
			t.Fatalf("withheld rendering leaked %q:\n%s", bad, shown)
		}
	}

	// A withdrawn row is not a current premise: its refs are not rendered.
	retractedAt := time.Now()
	withdrawn := model.Fact{
		ID: "f_withdrawn", Kind: "vuln", Title: "已撤回的结论",
		Refs:        []model.Ref{{Scheme: model.RefFile, Locator: "raw/old.txt"}},
		RetractedAt: &retractedAt,
	}
	shown = renderFact(withdrawn)
	for _, bad := range []string{"raw/old.txt", "引用：", "已登记"} {
		if strings.Contains(shown, bad) {
			t.Fatalf("withdrawn rendering leaked %q:\n%s", bad, shown)
		}
	}
}
