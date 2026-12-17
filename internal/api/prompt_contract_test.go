package api

// Prompt/role contract tests (audit F12, items 1–6). They pin the contract
// text, not an implementation detail: authorization has one rule across roles,
// verified_only never suggests a bypass, the worker brief has no operator-owned
// project goals, the declaration schema has one source, notes are history rather
// than orders, and a continuation never promises a written index that may have
// failed.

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

// readSkillAsset reads one shipped skill body. The skills are file content under
// internal/skills/assets; the test runs in the api package directory.
func readSkillAsset(t *testing.T, name string) string {
	t.Helper()
	path := filepath.Join("..", "skills", "assets", name, "SKILL.md")
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read skill %s: %v", name, err)
	}
	return string(b)
}

// The commander skill separates mounted facts from reading references:
// moving a fact into context_fact_ids does not change that this step builds
// on it, and a withdrawn or rejected mounted fact is fixed via redeclaration
// or dropped explicitly; a lead can spawn an independent verification
// direction instead.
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
		// A lead is judgement input, not a second class of premise: whether to
		// register an independent verification intent is the model's call.
		"线索可以作为判断是否登记验证意图的参考",
		// The mounted-fact rule is written once, in the round brief. The skill
		// keeps only the premise-vs-lead judgement and points at the brief;
		// repeating the rule here is how the two copies drifted apart.
		"以本轮提示词里关于挂载事实的那段为准",
	} {
		if !strings.Contains(skill, want) {
			t.Errorf("verified_only guidance missing the premise/lead distinction %q:\n%s", want, skill)
		}
	}
}

// F12.4: the mandatory handoff contract is the one place that defines the
// declaration schema; the collaborate skill defers to it instead of repeating a
// competing example.
// Executor handoffs have one route: the commander. The participant surface
// rejects messages to the operator (403), and the skill itself says so; a
// parallel "commander or operator" branch would send the executor into that
// wall and split coordination between two inboxes.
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
		`"observed_at"`,
		`"execution_context_ref"`,
		"声明字段（唯一来源",
		"`entity_ref`：被观察的**实体身份**",
		"事实不写 `from_fact_ids`",
		"`vuln` 必须交代等级",
		"等级判不出",
		// The brief must agree with the 422 the ledger actually returns: every
		// declaration needs an identity (declaration_id or source_ref). The old
		// "leave it empty when there is no stable identity" wording sent real runs
		// into a reject-and-retry loop against the validator.
		"`declaration_id` 或 `source_ref` 至少",
		// The claim's tested scope and the evidence condition vector are the
		// two structural fields a route-level observation was missing; the
		// schema must name them or writers cannot record them.
		`"applies_to":{"kind":"endpoint|prefix|host"`,
		`"auth":"anonymous|token|role"`,
		`"claim_form":"observation|generalization|hypothesis"`,
		// Attribution contract: coverage and receipts tie one result to the
		// original that supports it. A fact citing several originals cannot
		// say which original backs which condition, so the condition-level
		// result stays unknown and cross-condition conclusions are split into
		// one fact per condition.
		"覆盖与回执按『一条结果观察引用支持它的原件』归属",
		"一条事实只引用一份原件时，该原件的条件就是这条结果的条件",
		"一条事实引用多份原件时无法判断哪份原件支持哪个条件，条件级结果记为未知（不计已测），原件保留可查",
		"跨条件的结论按条件拆成多条事实",
	} {
		if !strings.Contains(handoff, want) {
			t.Errorf("mandatory handoff schema missing %q:\n%s", want, handoff)
		}
	}
	// The brief must not keep telling the writer to omit the identity the
	// validator requires: that sentence is the reject-and-retry loop itself.
	if strings.Contains(handoff, "没有稳定身份就留空") {
		t.Errorf("handoff still says to leave the declaration identity empty:\n%s", handoff)
	}
	// The fact schema must not offer a field the ledger drops: a citation the
	// writer believes was recorded is worse than none.
	if strings.Contains(handoff, `"from_fact_ids":["f_x"]`) {
		t.Error("fact declaration schema still offers from_fact_ids")
	}

	collaborate := readSkillAsset(t, "collaborate")
	for _, want := range []string{"本轮任务书的「事实写入」", "不重复定义"} {
		if !strings.Contains(collaborate, want) {
			t.Errorf("collaborate skill does not defer to the handoff contract (%q):\n%s", want, collaborate)
		}
	}
	// A second, competing declaration example in the skill would recreate the
	// multiple-sources problem this item exists to remove.
	if strings.Contains(collaborate, `"declaration_id":"…"`) {
		t.Error("collaborate skill carries a second declaration JSON example")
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

// A run with eval is judged after the executor stops: the evaluator may grant
// another round and reopen a target the executor just closed, while both sides
// read "本轮结束" as settled — the real run had the commander dispatching the
// successor against a target the evaluator then reopened. The handoff contract
// must carry the warning exactly when the run has an evaluator; an unevaluated
// run really does end at the stop.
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

	// The builder wiring must pass the intent's own eval through: a brief built
	// for an eval intent carries the line, one built without eval does not.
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

// Continuation builders run before snapshot publication and cannot use old files.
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
	// A fresh wake leaves the brief to the dispatcher: building a second one
	// here produced a continuation header, two briefs, and a stale "input file
	// unavailable" line on a run whose inputs were about to be written.
	if got := s.wakePrompt(in, false); got != "" {
		t.Errorf("fresh wake still carries its own brief: %q", got)
	}
}

// The playbook declaration is optional experience, not part of the fact-writing
// section: when it sat inside that section one real run recorded 63 playbooks
// from 66 evaluated runs, most of them one-run recipes. The section keeps the
// declaration shape but stands alone, and the schema's kind enum still lists
// `playbook` so the same declare command stays the one to use.
func TestPlaybookDeclarationIsOptionalAndOutsideTheHandoff(t *testing.T) {
	var b strings.Builder
	writeHandoff(&b, "")
	handoff := b.String()
	if strings.Contains(handoff, "## 打法") || strings.Contains(handoff, "`playbook` 是可复用打法") {
		t.Fatalf("fact-writing section still carries the playbook declaration:\n%s", handoff)
	}
	var pb strings.Builder
	writePlaybookSection(&pb)
	for _, want := range []string{"## 打法（可选）", "是否记录由你判断", "`kind` 填 `playbook`", "不要引用 note"} {
		if !strings.Contains(pb.String(), want) {
			t.Fatalf("optional playbook section missing %q:\n%s", want, pb.String())
		}
	}
	if !strings.Contains(handoff, `"kind":"vuln|host|service|cred|loot|artifact|note|playbook"`) {
		t.Fatal("handoff schema dropped playbook from the kind enum")
	}
}

// promptCaptureExec records each prompt without writing a ledger declaration.
// Run executes on the dispatch goroutine, so the slice is mutex-guarded: tests
// poll it while the run is still finishing, and an unguarded read is a data race
// under -race.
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

// F12.6 (second half): a handoff brief must say the snapshot is a capped index,
// never "all known context".
func TestHandoffBriefDoesNotClaimCompleteContext(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	// A settled run can still have a background settlement write holding the
	// SQLite connection when the test returns. Close the ledger first so Linux
	// t.TempDir cleanup does not race it ("directory not empty", leftover
	// ledger.json-journal); Windows timing hides the same race.
	t.Cleanup(func() { _ = st.Close() })
	ex := &promptCaptureExec{}
	s := New(st, ex, dir, filepath.Join(dir, "cases"))
	s.SkillsDir = filepath.Join(dir, "skills")

	in, err := st.CreateIntent(model.Intent{Title: "接手", Description: "d"})
	if err != nil {
		t.Fatal(err)
	}
	// The handoff contract refuses a replacement whose source run has no archived
	// dispatch: this fixture therefore carries one, instead of naming a run that
	// never existed.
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
		// Fact history (older assertion versions) answers 404 to a harness
		// session; an explicit version selector now reads the historical row,
		// but it is not a current premise and review records stay operator-only.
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

// D152 revised: the harness-context-limit slim brief keeps every hard
// constraint and replaces the optional summaries with id/API pointers instead of
// clipping them silently.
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

	// Hard material survives the degradation, whole.
	for _, want := range []string{
		"## 约束",
		"10.0.0.0/24",
		"## 本轮指派",
		"验收标准标记",
		runInputFile,
		"## 纪律",
		"先分清是这条打法不行还是这个意图不可达",
		"## 证据（原始材料）",
		"## 事实写入",
		"声明字段（唯一来源",
	} {
		if !strings.Contains(slim, want) {
			t.Errorf("degraded brief dropped hard material %q:\n%s", want, slim)
		}
	}
	// Optional summaries are gone and named as omissions with read paths.
	for _, banned := range []string{"很长的摘要", "历史打法", "全局目标标记", "笔记标记"} {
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

// F10: bounded optional lists say where the full list is, so a cut is an
// omission with a stable pointer, not a silent disappearance.
func TestTruncatedBriefListsPointAtTheirSource(t *testing.T) {
	db := store.DB{Intents: []model.Intent{{ID: "in_x", Title: "当前"}}}
	for i := 0; i < maxBriefItems+5; i++ {
		db.Intents = append(db.Intents, model.Intent{
			ID: "in_p" + string(rune('a'+i)), Title: "停放意图", Status: model.StatusParked, ParkReason: "原因",
		})
	}
	p := BuildPrompt(db, db.Intents[0], "", "", "", 0, false)
	if !strings.Contains(p, "清单已截断") || !strings.Contains(p, "GET $SAKER_BATTLE/intents") {
		t.Fatalf("truncated list has no stable pointer:\n%s", p)
	}
	if strings.Contains(p, "…（清单已截断）\n") {
		t.Fatal("truncated list still ends without a pointer")
	}
}

// The dispatcher, not the template, judges which sentence of a dispatch is a hard
// condition and which is only a suggested route: the executor brief carries the
// user's own text verbatim. See prompt_no_adjudication_test.go for the body-exact
// fixture that pins this and catches any reworded adjudication.

// The battlefield read commands belong to the collaborate skill. The dispatch
// prompt names the entry points only, so a solo run does not carry a tool manual
// (AGENTS.md: the executor prompt carries intent, authorization, acceptance and
// the handoff contract — not tool usage. The read tools' protocol lives in the
// harness tool descriptions; the prompt only names the entry points and the
// CLI/API fallback, while the skill keeps judgment rules and trailer reading.)
func TestBattlefieldReadDetailsLiveInTheSkill(t *testing.T) {
	p := BuildPrompt(testDB(), testDB().Intents[0], "", "", "", 0, false)
	for _, want := range []string{"战场态势（只读）", "命令细节见 `collaborate` skill", "saker_board", "saker_facts"} {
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
	for _, want := range []string{"saker_board", "saker_facts", "truncated", "dropped", "has_more", "next_cursor", "不要再用 python 解析"} {
		if !strings.Contains(skill, want) {
			t.Errorf("collaborate skill lost the moved read detail %q", want)
		}
	}
	if strings.Contains(skill, `"$SAKER_BIN" board`) {
		t.Error("collaborate skill still carries the read command manual instead of the native tools")
	}
}

// The reading contract is stated once in the round prompt's input-file
// section: truncation and an empty page are scoped statements about the page,
// never about the ledger. These are the exact sentences the contract is
// written in — asserted verbatim so a reword cannot silently drop one half of
// the rule ("本页未列出" vs "该快照无匹配" must stay distinguishable, and
// queries must not merge).
func TestPromptStatesTheReadingContractVerbatim(t *testing.T) {
	p := BuildPrompt(testDB(), testDB().Intents[0], "", "", "", 0, false)

	for _, want := range []string{
		"截断或未列出不表示不存在",
		"只能说「本页未列出」",
		"同一 `snapshot_version` 下该查询 `has_more=false` 且 `total=0`",
		"不同查询、筛选或快照不能合并成一个否定结论",
	} {
		if !strings.Contains(p, want) {
			t.Errorf("prompt is missing the reading-contract sentence %q:\n%s", want, p)
		}
	}
}

// An intent whose selection has no mounted/referenced/pinned fact has nothing
// for the run-input manifest or context pages to enumerate. Before this fix the
// prompt still told every run to read `.saker/run-input.json` first, and 97/140
// P5 runs did exactly that before any native read tool. With material (a mounted
// premise, a reference, or a pin) the pointer and its check stay required.
// Falsification: restore the unconditional "读取 `.saker/run-input.json` ..."
// line and the no-material case fails.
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
				"本轮输入与 focus/graph 文件里的 `/api` 查询路径（含 `*_query` 和行的 `query`）都是项目面逻辑路径",
			} {
				if !strings.Contains(p, want) {
					t.Errorf("material prompt missing the required run-input pointer %q:\n%s", want, p)
				}
			}
		})
	}

	// No material: the file is named only so it can be skipped; nothing asks the
	// run to read it first, and the native read tools are the first stop.
	p := BuildPrompt(db, noMaterial, "", "", "", 0, true)
	for _, want := range []string{
		"本轮意图没有挂载、参考或固定事实",
		"`" + runInputFile + "` 与 context 文件可跳过",
		"优先用原生只读工具",
		untrustedInputSection(),
		"GET $SAKER_BATTLE/focus?intent=<id>",
		"GET $SAKER_BATTLE/facts/<id>",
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

	// The context-limit slim brief follows the same rule: no pointer requirement
	// when the round has no material.
	slim := buildPromptWithoutOptionalSummaries(db, noMaterial, "", "", "", 0, true, true, "")
	if !strings.Contains(slim, "可跳过") || strings.Contains(slim, "读取 `"+runInputFile+"`") {
		t.Errorf("slim no-material prompt still requires run-input:\n%s", slim)
	}

	// Without a published snapshot there is no file to skip, material or not.
	missing := BuildPrompt(db, noMaterial, "", "", "", 0, false)
	if !strings.Contains(missing, "本轮输入文件不可用") {
		t.Errorf("prompt without a snapshot lost the unavailable notice:\n%s", missing)
	}
	if strings.Contains(missing, "可跳过") || strings.Contains(missing, runInputFile) {
		t.Errorf("prompt without a snapshot points at or offers to skip a file that was never written:\n%s", missing)
	}
}

// The read tools differ on what a cut page means. focus/facts/changes/playbooks
// paginate with limit/cursor; board/wake/readiness have neither, and their tool
// descriptions say what to read instead. The old blanket "分页标记不是全集，
// 截断时换小页重试" told a run to retry board/readiness with a smaller page
// they do not accept, and made a truncated page read like a missing cursor.
// Falsification: restore that sentence and the banned-phrase checks fail.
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
			for _, want := range []string{
				"saker_focus / saker_facts / saker_changes / saker_playbooks 带 limit/cursor，按工具说明续读，truncated 时按说明缩小页重试",
				"saker_board / saker_wake / saker_readiness 没有 limit/cursor，被截断时按各自工具说明改用次级读取或 HTTP/API 读完整内容",
				"截断或未列出不表示没有后页或不存在",
			} {
				if !strings.Contains(p, want) {
					t.Errorf("truncation guidance missing %q:\n%s", want, p)
				}
			}
			for _, banned := range []string{"分页标记不是全集", "截断时换小页重试"} {
				if strings.Contains(p, banned) {
					t.Errorf("overbroad truncation guidance survived (%q):\n%s", banned, p)
				}
			}
		})
	}
}

// Executor task books must name the actual project-face and participant-face
// bases. A bare /api path is a control-plane root path, not the /p/<id>/api or
// /agent/<id>/api mount the executor environment exposes, so a literal copy
// would 404 before reaching the ledger.
func TestTaskBookQualifiesProjectReadsAndParticipantWrites(t *testing.T) {
	db := testDB()
	p := BuildPrompt(db, db.Intents[0], "", "", "", 0, false)
	for _, want := range []string{
		"事实按 ID 用 `saker_facts` 读（HTTP 兜底 `GET $SAKER_BATTLE/facts/<id>`）",
		"GET $SAKER_BATTLE/focus?intent=<id>",
		"POST $SAKER_AGENT/facts/<id>/withdraw",
		"去掉 `/api` 接 `$SAKER_BATTLE`",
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
