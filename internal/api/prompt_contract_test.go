package api

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kksty/saker/internal/executor"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

func readSkillAsset(t *testing.T, name string) string {
	t.Helper()
	path := filepath.Join("..", "skills", "assets", name, "SKILL.md")
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read skill %s: %v", name, err)
	}
	dir := filepath.Dir(path)
	if err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || p == path || !strings.HasSuffix(p, ".md") {
			return nil
		}
		ref, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		b = append(append(b, '\n'), ref...)
		return nil
	}); err != nil {
		t.Fatalf("read skill references %s: %v", name, err)
	}
	return string(b)
}

func TestVerifiedOnlyGuidanceSeparatesPremisesFromLeads(t *testing.T) {
	skill := readSkillAsset(t, "commander")

	for _, banned := range []string{
		"把它放进 `context_fact_ids` 当参考",
		"或等复核通过再派",
	} {
		if strings.Contains(skill, banned) {
			t.Errorf("verified_only guidance still suggests a bypass: %q", banned)
		}
	}
	for _, want := range []string{
		"挪进 `context_fact_ids` 只是把它变成阅读参考",
		"线索可以作为判断是否登记验证意图的参考",
		"以本轮提示词里关于挂载事实的那段为准",
	} {
		if !strings.Contains(skill, want) {
			t.Errorf("verified_only guidance missing the premise/lead distinction %q:\n%s", want, skill)
		}
	}
}

func TestExecutorHandoffRoutesThroughCommander(t *testing.T) {
	skill := readSkillAsset(t, "collaborate")
	for _, banned := range []string{
		"交给指挥官或操作员",
		"由指挥官或操作员判断",
		"由指挥官或操作员重开",
	} {
		if strings.Contains(skill, banned) {
			t.Errorf("executor skill still hands work to the operator (%q):\n%s", banned, skill)
		}
	}
	for _, want := range []string{
		"发给指挥官",
		"交给指挥官派发",
		"由指挥官判断",
	} {
		if !strings.Contains(skill, want) {
			t.Errorf("executor skill lost its commander handoff route (%q)", want)
		}
	}
}

func TestHandoffContractIsTheSingleDeclarationSchema(t *testing.T) {
	var b strings.Builder
	writeHandoff(&b, "")
	handoff := b.String()

	for _, want := range []string{
		`"declaration_id":"…"`,
		`"entity_ref":"host:10.0.0.5"`,
		`"source_ref":"…"`,
		`"tags":["technique:rce"]`,
		`"evidence":["api-users.json"]`,
		`"file":"api-users.json"`,
		`"request":{"method":"GET","path":"/api/x","params":["id"]}`,
		`{"url":"…"}`,
		"`observed_at`",
		`"execution_context_ref"`,
		"声明字段清单如下",
		"`entity_ref`：被观察的**实体身份**",
		"事实不写 `from_fact_ids`",
		`"severity_basis":"…"`,
		"`severity` 可选，取 critical/high/medium/low：只在有可靠依据时填写",
		"扫描器/模板给出的等级只是证据，不是权威",
		"没有可靠依据就留空（界面显示未标注）",
		"`severity_basis` 可选字符串（≤500 字）",
		"summary 建议不超过 400 字，概括结论、适用条件与影响；原始响应和敏感原值放 evidence 原件（doc 只写复核配方，不复制原始输出）",
		"「结论与等级」",
		"`declaration_id` 或 `source_ref` 至少",
		`"applies_to":{"kind":"endpoint|prefix|host|service|repo|file|commit"`,
		`"claim_form":"observation|generalization|hypothesis"`,
	} {
		if !strings.Contains(handoff, want) {
			t.Errorf("mandatory handoff schema missing %q:\n%s", want, handoff)
		}
	}
	if strings.Contains(handoff, "没有稳定身份就留空") {
		t.Errorf("handoff still says to leave the declaration identity empty:\n%s", handoff)
	}
	if strings.Contains(handoff, `"from_fact_ids":["f_x"]`) {
		t.Error("fact declaration schema still offers from_fact_ids")
	}
	for _, banned := range []string{"必须交代等级", "等级判不出", "有工具等级就照抄", "未评估", "summary/doc"} {
		if strings.Contains(handoff, banned) {
			t.Errorf("handoff still carries retired wording %q:\n%s", banned, handoff)
		}
	}

	collaborate := readSkillAsset(t, "collaborate")
	for _, want := range []string{"本轮任务书的「事实写入」", "不重复定义"} {
		if !strings.Contains(collaborate, want) {
			t.Errorf("collaborate skill does not defer to the handoff contract (%q):\n%s", want, collaborate)
		}
	}
	if strings.Contains(collaborate, `"declaration_id":"…"`) {
		t.Error("collaborate skill carries a second declaration JSON example")
	}
	for _, want := range []string{
		"`applies_to` 写实际测到的范围",
		"repo（仓库名）、file（仓库相对路径）、commit（提交哈希或引用）",
		"不计入主机覆盖率",
		"一条结果事实只引用一份支持该条件的原件",
		"引用多份时条件级结果未知（不计已测）",
		"跨条件结论拆成多条事实",
		"`auth`（anonymous/token/role）/`principal`/`request` 条件向量",
		`"file":"api-users.json"`,
		`"auth":"anonymous"`,
		`"principal":"…"`,
		`"request":{"method":"GET","path":"/api/x","params":["id"]}`,
		"不写即未声明，不作为见证计入覆盖",
	} {
		if !strings.Contains(collaborate, want) {
			t.Errorf("collaborate skill missing moved declaration detail %q", want)
		}
	}
}

func TestHandoffContractSeparatesKindCreditFromCoverageObservation(t *testing.T) {
	var b strings.Builder
	writeHandoff(&b, "拿到 /admin 的 200 响应原文")
	handoff := b.String()

	for _, want := range []string{
		"`host`/`service` 只记主机/服务原值",
		"`title` 以 `host[:port]` 开头",
		"`applies_to` 用 `host`/`service` 或省略（省略按 host 计覆盖；`service` 省略会告警建议写 `service`），`host` 只用 `host`",
		"401/403/404、WAF 拦截、参数校验拒绝等端点行为与否定/覆盖观察用 `note`",
		"`host`/`service` 配 `endpoint`/`prefix` 等会被写入校验拒绝，需改用 `note`",
		"能力/访问按 kind 计（`cred`/`vuln`/`loot`/`artifact`/`access` 与 `host`/`service` 原值）",
		"`note` 不按 kind 计",
		"覆盖观察独立于 kind",
		"带 `applies_to`（省略时按 `host:` 实体的 host 作用域）、`result:*`、一条支持该条件的已登记原件且显式 `observation` 的 `note` 否定/覆盖观察仍计覆盖",
		"`hypothesis`、未声明形态、无原件不计",
		"`generalization` 只在同一 selector 枚举出至少两个不同条件的可归属观察时计入",
	} {
		if !strings.Contains(handoff, want) {
			t.Errorf("handoff coverage/kind contract missing %q:\n%s", want, handoff)
		}
	}
	for _, banned := range []string{
		"`note`、`hypothesis`、未声明形态不计",
		"它们是线索，不计覆盖",
		"非 note 事实",
		"`note` 只作线索",
	} {
		if strings.Contains(handoff, banned) {
			t.Errorf("handoff still excludes note from coverage wholesale %q:\n%s", banned, handoff)
		}
	}
}

func TestHandoffContractPinsTheHostServiceScopeRules(t *testing.T) {
	var b strings.Builder
	writeHandoff(&b, "拿到 /admin 的 200 响应原文")
	handoff := b.String()

	for _, want := range []string{
		"`host`/`service` 只记主机/服务原值",
		"`service` 须以 `host:port` 开头",
		"`applies_to` 用 `host`/`service` 或省略（省略按 host 计覆盖；`service` 省略会告警建议写 `service`）",
		"`host` 只用 `host`",
		"`host`/`service` 配 `endpoint`/`prefix` 等会被写入校验拒绝，需改用 `note`",
	} {
		if !strings.Contains(handoff, want) {
			t.Errorf("handoff host/service raw-value contract missing %q:\n%s", want, handoff)
		}
	}
}

func TestWorkerNoteBodyIsExcludedFromPrompt(t *testing.T) {
	note := "独立的历史笔记内容"
	p := BuildPromptWithWorkerNote(testDB(), testDB().Intents[0], "", "", "", 0, false, note)

	for _, want := range []string{
		"是历史判断，不是事实或证据",
		"按当前任务书和账本事实 ID 核对状态",
	} {
		if !strings.Contains(p, want) {
			t.Errorf("worker-note contract missing %q:\n%s", want, p)
		}
	}
	for _, banned := range []string{"以它的下一步为准", "照它执行", "以 facts 与现场为准，冲突以实测为准"} {
		if strings.Contains(p, banned) {
			t.Errorf("worker-note contract still turns history into an order: %q", banned)
		}
	}
	if strings.Contains(p, note) {
		t.Errorf("worker note body entered the prompt:\n%s", p)
	}
}

func TestEvaluatedBriefSaysTheStopMessageIsNotTheEnd(t *testing.T) {
	var withEval, withoutEval strings.Builder
	writeHandoff(&withEval, "拿到 /admin 的 200 响应原文")
	writeHandoff(&withoutEval, "")

	const line = "你停手后本轮还要过验收评估"
	if !strings.Contains(withEval.String(), line) {
		t.Fatalf("evaluated brief missing the continuation warning:\n%s", withEval.String())
	}
	if strings.Contains(withoutEval.String(), line) {
		t.Fatalf("unevaluated brief still claims an evaluator round:\n%s", withoutEval.String())
	}

	evalled := testDB().Intents[0]
	evalled.Eval = "拿到 /admin 的 200 响应原文"
	full := BuildPrompt(testDB(), evalled, "", "", "", 0, false)
	if !strings.Contains(full, line) {
		t.Fatal("dispatch brief for an eval intent does not warn that settling waits for the evaluator")
	}
	plain := BuildPrompt(testDB(), testDB().Intents[0], "", "", "", 0, false)
	if strings.Contains(plain, line) {
		t.Fatal("dispatch brief without eval claims an evaluator round")
	}
}

func TestContinuationPromptsDoNotPromiseUnwrittenIndexes(t *testing.T) {
	s, _ := newBindingServer(t)
	in := model.Intent{ID: "in_x", Title: "继续", RunID: "r_prev"}
	prev := model.Run{ID: "r_prev", Status: model.RunFailed, StopReason: "completed"}

	prompts := map[string]string{
		"retry resume": s.retryResumePrompt(in, prev, ""),
		"continue":     s.continuePrompt(in, prev, "", ""),
	}
	for name, prompt := range prompts {
		for _, banned := range []string{"本轮已刷新", "已刷新", "本轮已写", ".saker/graph.json", runInputFile} {
			if strings.Contains(prompt, banned) {
				t.Errorf("%s prompt claims an index write that may not have happened (%q):\n%s", name, banned, prompt)
			}
		}
		if !strings.Contains(prompt, "账本") {
			t.Errorf("%s prompt lacks a ledger fallback:\n%s", name, prompt)
		}
	}
	if got := s.wakePrompt(in, false); got != "" {
		t.Errorf("fresh wake still carries its own brief: %q", got)
	}
}

func TestPlaybookDeclarationIsOptionalAndOutsideTheHandoff(t *testing.T) {
	var b strings.Builder
	writeHandoff(&b, "")
	handoff := b.String()
	if strings.Contains(handoff, "## 打法") || strings.Contains(handoff, "`playbook` 是可复用打法") {
		t.Fatalf("fact-writing section still carries the playbook declaration:\n%s", handoff)
	}
	collaborate := readSkillAsset(t, "collaborate")
	for _, want := range []string{"要记新打法用同一条声明命令", "`kind` 填 `playbook`", "只引用带证据的结论类事实", "不引用 note"} {
		if !strings.Contains(collaborate, want) {
			t.Fatalf("collaborate skill missing playbook declaration guidance %q:\n%s", want, collaborate)
		}
	}
	if !strings.Contains(handoff, `"kind":"host|service|cred|loot|artifact|source|vuln|access|note|playbook"`) {
		t.Fatal("handoff schema dropped playbook from the kind enum")
	}
}

type promptCaptureExec struct {
	mu      sync.Mutex
	prompts []string
}

func (e *promptCaptureExec) Name() string { return "capture" }

func (e *promptCaptureExec) Run(_ context.Context, req executor.Request, _ func(executor.Event)) (executor.Result, error) {
	e.mu.Lock()
	e.prompts = append(e.prompts, req.Prompt)
	e.mu.Unlock()
	return executor.Result{ExitCode: 0, StopReason: "completed"}, nil
}

func (e *promptCaptureExec) promptAt(i int) string {
	e.mu.Lock()
	defer e.mu.Unlock()
	if i >= len(e.prompts) {
		return ""
	}
	return e.prompts[i]
}

func (e *promptCaptureExec) count() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return len(e.prompts)
}

func TestHandoffBriefDoesNotClaimCompleteContext(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	ex := &promptCaptureExec{}
	s := New(st, ex, dir, filepath.Join(dir, "cases"))
	s.SkillsDir = filepath.Join(dir, "skills")

	in, err := st.CreateIntent(model.Intent{Title: "接手", Description: "d"})
	if err != nil {
		t.Fatal(err)
	}
	src, err := st.AddRun(model.Run{IntentID: in.ID, Node: "local", Status: model.RunDone})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpdateRun(src.ID, func(r *model.Run) { r.BriefPath = ".saker/briefs/" + src.ID + ".md" }); err != nil {
		t.Fatal(err)
	}
	in, err = st.UpdateIntent(in.ID, func(i *model.Intent) {
		i.Handoff = &model.Handoff{FromRun: src.ID, Note: "旧会话交接"}
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.StartRun(in.ID); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Second, func() bool {
		got, ok := st.GetIntent(in.ID)
		return ok && got.Status == model.StatusDone
	})
	if ex.count() == 0 {
		t.Fatal("handoff brief was never captured")
	}
	prompt := ex.promptAt(0)
	if !strings.Contains(prompt, handoffIndexNote) {
		t.Fatalf("handoff brief is missing the index caveat:\n%s", prompt)
	}
	for _, want := range []string{
		"不是全部已知信息",
		"不是完整账本",
		"当前事实与证据可按 ID 或分页从账本续读",
		"当前断言是唯一当前前提",
		"旧断言可按显式版本读取核对",
		"旧版本核验记录仍仅操作员可读",
	} {
		if !strings.Contains(prompt, want) {
			t.Errorf("handoff brief does not bound the snapshot %q:\n%s", want, prompt)
		}
	}
	for _, banned := range []string{"全部已知上下文", "以下是全部", "包含所有已知", "完整事实、证据、版本与历史", "按 ID 查阅历史"} {
		if strings.Contains(prompt, banned) {
			t.Errorf("handoff brief makes an untrue completeness/history claim: %q", banned)
		}
	}
}

func TestSlimBriefKeepsHardConstraints(t *testing.T) {
	db := testDB()
	db.Facts[0].Summary = strings.Repeat("很长的摘要", 500)
	db.Playbooks = []model.Playbook{{
		ID: "pb_1", Title: "历史打法", When: "when", Doc: strings.Repeat("doc ", 400),
		Status: model.PlaybookConfirmed,
	}}
	db.Goals = []model.Goal{{ID: "g_1", Statement: "全局目标标记"}}
	in := db.Intents[0]
	in.Eval = "验收标准标记"
	in.FromFactIDs = []string{"f_1"}
	full := BuildPromptWithFocus(db, in, "10.0.0.0/24", "", "", 0, true, true, "笔记标记")
	slim := buildPromptWithoutOptionalSummaries(db, in, "10.0.0.0/24", "", "", 0, true, true, "")

	for _, want := range []string{
		"## 约束",
		"10.0.0.0/24",
		"## 本轮指派",
		"验收标准标记",
		runInputFile,
		"## 纪律",
		"分清是输入、前置条件、环境还是目标不可达",
		"## 事实写入",
		"声明字段清单如下",
	} {
		if !strings.Contains(slim, want) {
			t.Errorf("degraded brief dropped hard material %q:\n%s", want, slim)
		}
	}
	for _, banned := range []string{"很长的摘要", "历史打法", "全局目标标记", "笔记标记", "打法索引"} {
		if strings.Contains(slim, banned) {
			t.Errorf("degraded brief still carries optional material %q", banned)
		}
	}
	for _, want := range []string{"本轮可选摘要有界省略", "premises_query", "未列出或截断不表示不存在"} {
		if !strings.Contains(slim, want) {
			t.Errorf("degraded brief does not point at the omitted material (%q):\n%s", want, slim)
		}
	}
	if runeLen(slim) >= runeLen(full) {
		t.Fatalf("degraded brief is not smaller: %d vs %d runes", runeLen(slim), runeLen(full))
	}
}

func TestExecutorBriefOmitsOtherParkedIntents(t *testing.T) {
	db := store.DB{Intents: []model.Intent{{ID: "in_x", Title: "当前"}}}
	for i := 0; i < 13; i++ {
		db.Intents = append(db.Intents, model.Intent{
			ID: "in_p" + string(rune('a'+i)), Title: "停放意图", Status: model.StatusParked, ParkReason: "原因",
		})
	}
	p := BuildPrompt(db, db.Intents[0], "", "", "", 0, false)
	if strings.Contains(p, "停放意图") {
		t.Fatalf("unrelated parked intents leaked into the executor brief:\n%s", p)
	}
	if !strings.Contains(p, "GET $SAKER_BATTLE/intents") {
		t.Fatalf("brief has no pointer for the full collaboration state:\n%s", p)
	}
}

func TestBattlefieldReadDetailsLiveInTheSkill(t *testing.T) {
	p := BuildPrompt(testDB(), testDB().Intents[0], "", "", "", 0, false)
	for _, want := range []string{"战场态势（只读）", "命令细节见 `collaborate` skill"} {
		if !strings.Contains(p, want) {
			t.Errorf("dispatch prompt lost the battlefield entry point %q:\n%s", want, p)
		}
	}
	for _, banned := range []string{"不得再用 python 解析", "--ids f_x", "--cursor C"} {
		if strings.Contains(p, banned) {
			t.Errorf("dispatch prompt still carries the command manual (%q):\n%s", banned, p)
		}
	}

	skill := readSkillAsset(t, "collaborate")
	for _, want := range []string{"saker_board", "saker_wake", "saker_focus", "saker_facts", "saker_changes", "saker_readiness", "saker_playbooks", "truncated", "dropped", "has_more", "next_cursor", "不要再用 python 解析"} {
		if !strings.Contains(skill, want) {
			t.Errorf("collaborate skill lost the moved read detail %q", want)
		}
	}
	if strings.Contains(skill, `"$SAKER_BIN" board`) {
		t.Error("collaborate skill still carries the read command manual instead of the native tools")
	}
}

func TestPromptStatesTheReadingContractVerbatim(t *testing.T) {
	p := BuildPrompt(testDB(), testDB().Intents[0], "", "", "", 0, false)

	for _, want := range []string{
		"未列出、截断或筛选后的结果不等于不存在",
		"只有读全同一快照的同一查询范围后才能说该范围没有匹配记录",
	} {
		if !strings.Contains(p, want) {
			t.Errorf("prompt is missing the reading-contract sentence %q:\n%s", want, p)
		}
	}
}

func TestPremisesQueryGuidanceDoesNotDoubleTheAPIPrefix(t *testing.T) {
	p := BuildPrompt(testDB(), testDB().Intents[0], "", "", "", 0, false)
	if !strings.Contains(p, "去掉开头的 `/api`，接在 `$SAKER_BATTLE` 后") {
		t.Fatalf("prompt does not explain the /api prefix before $SAKER_BATTLE:\n%s", p)
	}
	if strings.Contains(p, "premises_query` 枚举（它是项目面 HTTP 路径，接在 `$SAKER_BATTLE` 后）") {
		t.Fatalf("prompt still tells the model to append an /api path directly to $SAKER_BATTLE:\n%s", p)
	}
}

func TestPromptInputPointerFollowsIntentMaterial(t *testing.T) {
	db := testDB()
	db.Intents[0].FromFactIDs = nil
	base := db.Intents[0]
	noMaterial := base
	material := []struct {
		name string
		in   model.Intent
	}{
		{"mounted", func() model.Intent {
			in := base
			in.FromFactIDs = []string{"f_1"}
			return in
		}()},
		{"referenced", func() model.Intent {
			in := base
			in.ContextFactIDs = []string{"f_1"}
			return in
		}()},
		{"pinned", func() model.Intent {
			in := base
			in.PinnedFactIDs = []string{"f_1"}
			return in
		}()},
	}
	for _, tc := range material {
		t.Run(tc.name, func(t *testing.T) {
			p := BuildPrompt(db, tc.in, "", "", "", 0, true)
			for _, want := range []string{
				"读取 `" + runInputFile + "`",
				"按本轮 run_id 和账本版本确认清单",
				"不要把整份文件读进上下文",
				"premises_query",
				"完整挂载事实用 `saker_focus` 输出里的 `premises_query` 枚举",
				"按工具说明区分展示截断与分页",
			} {
				if !strings.Contains(p, want) {
					t.Errorf("material prompt missing the required run-input pointer %q:\n%s", want, p)
				}
			}
			if strings.Contains(p, "焦点用 `saker_focus` 查（`GET") {
				t.Errorf("prompt still implies saker_focus returns premises_query:\n%s", p)
			}
		})
	}

	p := BuildPrompt(db, noMaterial, "", "", "", 0, true)
	for _, want := range []string{
		"本轮意图没有挂载、参考或固定事实",
		"`" + runInputFile + "` 与 context 文件可跳过",
		"优先用原生只读工具",
		untrustedInputSection(),
		"saker_focus",
		"saker_facts",
	} {
		if !strings.Contains(p, want) {
			t.Errorf("no-material prompt missing %q:\n%s", want, p)
		}
	}
	for _, banned := range []string{
		"读取 `" + runInputFile + "`",
		"按本轮 run_id 和账本版本核对",
		"按本轮 run_id 和账本版本确认清单",
	} {
		if strings.Contains(p, banned) {
			t.Errorf("no-material prompt still requires reading run-input (%q):\n%s", banned, p)
		}
	}
	if ptr, boundary := strings.Index(p, "## 本轮输入文件（只读）"), strings.Index(p, untrustedInputHeading); ptr < 0 || boundary < 0 || ptr > boundary {
		t.Fatalf("input pointer moved across the untrusted-input boundary: pointer=%d boundary=%d\n%s", ptr, boundary, p)
	}

	slim := buildPromptWithoutOptionalSummaries(db, noMaterial, "", "", "", 0, true, true, "")
	if !strings.Contains(slim, "可跳过") || strings.Contains(slim, "读取 `"+runInputFile+"`") {
		t.Errorf("slim no-material prompt still requires run-input:\n%s", slim)
	}

	missing := BuildPrompt(db, noMaterial, "", "", "", 0, false)
	if !strings.Contains(missing, "本轮输入文件不可用") {
		t.Errorf("prompt without a snapshot lost the unavailable notice:\n%s", missing)
	}
	if strings.Contains(missing, "可跳过") || strings.Contains(missing, runInputFile) {
		t.Errorf("prompt without a snapshot points at or offers to skip a file that was never written:\n%s", missing)
	}
}

func TestPromptTruncationGuidanceIsToolSpecific(t *testing.T) {
	db := testDB()
	noMaterial := db.Intents[0]
	noMaterial.FromFactIDs = nil
	cases := map[string]model.Intent{
		"material":    db.Intents[0],
		"no material": noMaterial,
	}
	for name, in := range cases {
		t.Run(name, func(t *testing.T) {
			p := BuildPrompt(db, in, "", "", "", 0, true)
			if !strings.Contains(p, "参数、分页与 trailer 语义见工具说明，命令细节见 `collaborate` skill") {
				t.Errorf("task book lost the tool/skill pointer:\n%s", p)
			}
			for _, banned := range []string{"分页标记不是全集", "截断时换小页重试"} {
				if strings.Contains(p, banned) {
					t.Errorf("overbroad truncation guidance survived (%q):\n%s", banned, p)
				}
			}
		})
	}
	collaborate := readSkillAsset(t, "collaborate")
	for _, want := range []string{
		"`saker_focus`、`saker_facts`、`saker_changes`、`saker_playbooks` 带 `limit`/`cursor`",
		"`board`、`wake`、`readiness` 不分页",
		"`next_cursor` 为空",
		"原样传给 `cursor`",
		"换小 `limit` 重试",
		"截断不表示没有后页",
	} {
		if !strings.Contains(collaborate, want) {
			t.Errorf("collaborate skill lost tool pagination guidance %q", want)
		}
	}
}

func readRepoText(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", filepath.FromSlash(name)))
	if err != nil {
		t.Fatalf("read %s: %v", name, err)
	}
	return string(b)
}

func TestCoverageDocsKeepNoteCoverageWithoutKindCredit(t *testing.T) {
	arch := readRepoText(t, "docs/01-architecture.md")
	mech := readRepoText(t, "docs/02-key-mechanisms.md")

	for name, body := range map[string]string{"docs/01-architecture.md": arch, "docs/02-key-mechanisms.md": mech} {
		for _, banned := range []string{
			"非 note 事实",
			"`note`、`hypothesis`、未声明形态不计",
			"普通 `note` 也不按 kind 计。",
		} {
			if strings.Contains(body, banned) {
				t.Errorf("%s still carries the contradictory note wording %q", name, banned)
			}
		}
	}

	for _, want := range []string{
		"能力/访问按 kind 计",
		"`note` 不按 kind 计",
		"覆盖观察不限 kind",
		"带 `applies_to`（省略时按 `host:` 实体的 host 作用域）、`result:*`、一条支持该条件的已登记原件且显式 `observation` 的否定/覆盖观察仍计覆盖",
		"`host`/`service` 只记主机/服务原值",
		"`applies_to` 用 host/service 或省略",
		"`host`/`service` 配 `endpoint`/`prefix` 等会被写入校验拒绝",
	} {
		if !strings.Contains(arch, want) {
			t.Errorf("docs/01-architecture.md missing %q", want)
		}
	}

	for _, want := range []string{
		"普通 `note` 也不按 kind 计，但覆盖观察不限 kind",
		"kind 不限（含 `note` 否定/覆盖观察）",
		"**不限 kind（含 `note`）**",
		"`note` 永不按 kind 计能力/访问",
		"`host`/`service` 只记主机/服务原值",
		"`service` 配 `endpoint`/`prefix` 等非法作用域",
		"`coverage`（known-host map）",
		"`note` 与非法/非原值的 service/host 不进入该 map",
	} {
		if !strings.Contains(mech, want) {
			t.Errorf("docs/02-key-mechanisms.md missing %q", want)
		}
	}
}

func TestTaskBookQualifiesProjectReadsAndParticipantWrites(t *testing.T) {
	db := testDB()
	p := BuildPrompt(db, db.Intents[0], "", "", "", 0, false)
	for _, want := range []string{
		"事实按 ID 用 `saker_facts` 读",
		"`saker_focus` 输出里的 `premises_query`",
		"POST $SAKER_AGENT/facts/<id>/withdraw",
	} {
		if !strings.Contains(p, want) {
			t.Errorf("task book missing base-qualified route %q:\n%s", want, p)
		}
	}
	for _, banned := range []string{
		"GET /api/facts/<id>",
		"GET /api/focus?intent=<id>",
		"POST /api/facts/<id>/withdraw",
	} {
		if strings.Contains(p, banned) {
			t.Errorf("task book still tells the executor to use a bare route %q:\n%s", banned, p)
		}
	}
}
