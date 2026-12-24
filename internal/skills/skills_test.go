package skills

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func commanderBody(t *testing.T) string {
	t.Helper()
	body, err := Body(Commander)
	if err != nil {
		t.Fatal(err)
	}
	ref, err := assets.ReadFile("assets/commander/reference.md")
	if err != nil {
		t.Fatal(err)
	}
	return body + "\n" + string(ref)
}

func withCommanderReference(t *testing.T, body []byte, skillPath string) []byte {
	t.Helper()
	if filepath.Base(filepath.Dir(skillPath)) != Commander {
		return body
	}
	ref, err := os.ReadFile(filepath.Join(filepath.Dir(skillPath), "reference.md"))
	if err != nil {
		t.Fatalf("read commander reference: %v", err)
	}
	return append(append(body, '\n'), ref...)
}

func TestEnsureWritesEmbeddedSkills(t *testing.T) {
	dir := t.TempDir()
	paths, err := Ensure(dir)
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(dir, Report, "SKILL.md")
	found := false
	for _, p := range paths {
		if p == want {
			found = true
		}
	}
	if !found {
		t.Fatalf("paths = %v, want %s", paths, want)
	}
	body, err := os.ReadFile(want)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"name: saker-report", "findings.json", "覆盖与盲区", "blind_spots", "总量未知"} {
		if !strings.Contains(string(body), want) {
			t.Errorf("skill body missing %q", want)
		}
	}
}

func TestEnsureIsIdempotent(t *testing.T) {
	dir := t.TempDir()
	first, err := Ensure(dir)
	if err != nil {
		t.Fatal(err)
	}
	info1, _ := os.Stat(first[0])
	second, err := Ensure(dir)
	if err != nil {
		t.Fatal(err)
	}
	info2, _ := os.Stat(second[0])
	if !info1.ModTime().Equal(info2.ModTime()) {
		t.Error("unchanged skill should not be rewritten")
	}
}

func TestSkillDocsSeparateHarnessCatalogFromIntentSkills(t *testing.T) {
	commander := commanderBody(t)
	for _, want := range []string{
		"不是 harness 的技能列表",
		"`cyber` 这类 harness 自带技能",
		"不要写进意图 `skills`",
	} {
		if !strings.Contains(commander, want) {
			t.Errorf("commander skill missing the intent-skills boundary %q", want)
		}
	}
	collaborate, err := Body(Collaborate)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"只接受实例里安装、可供执行者读取的技能名或绝对 `SKILL.md` 路径",
		"harness 会话自带的技能（如 `cyber`）",
		"不要写进这个字段",
	} {
		if !strings.Contains(collaborate, want) {
			t.Errorf("collaborate skill missing the intent-skills boundary %q", want)
		}
	}
}

func TestResolveByNameAndPath(t *testing.T) {
	dir := t.TempDir()
	paths, err := Ensure(dir)
	if err != nil || len(paths) == 0 {
		t.Fatalf("ensure: %v", err)
	}
	collaborate := filepath.Join(dir, Collaborate, "SKILL.md")
	got, err := Resolve([]string{Collaborate, "", collaborate}, dir)
	if err != nil || len(got) != 1 {
		t.Fatalf("resolved = %v, %v; want 1 (duplicates dropped)", got, err)
	}
	if !strings.HasSuffix(got[0], filepath.Join(Collaborate, "SKILL.md")) {
		t.Fatalf("resolved = %q", got[0])
	}
}

func TestRoleOnlySkillsAreNotSelectable(t *testing.T) {
	dir := t.TempDir()
	if _, err := Ensure(dir); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{Commander, Report} {
		if _, err := Resolve([]string{name}, dir); err == nil || !strings.Contains(err.Error(), "角色专用") {
			t.Errorf("selecting role-only skill %q = %v, want the role-material error", name, err)
		}
		p := filepath.Join(dir, name, "SKILL.md")
		if _, err := Resolve([]string{p}, dir); err == nil || !strings.Contains(err.Error(), "角色专用") {
			t.Errorf("selecting role-only skill by path %q = %v, want the role-material error", p, err)
		}
	}
	if got := Installed(dir); len(got) != 1 || got[0] != Collaborate {
		t.Fatalf("Installed = %v, want only %s", got, Collaborate)
	}
	body, err := Body(Report)
	if err != nil || !strings.Contains(body, "## 一、产物") {
		t.Fatalf("report body = %q, %v", body, err)
	}
}

func TestInstallPutsSkillWhereHarnessLooks(t *testing.T) {
	dir := filepath.Join(t.TempDir(), ".cyber", "skills")
	p, err := Install(Commander, dir)
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(dir, Commander, "SKILL.md")
	if p != want {
		t.Fatalf("installed = %s, want %s", p, want)
	}
	body, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	body = withCommanderReference(t, body, p)
	if ref, refErr := os.ReadFile(filepath.Join(filepath.Dir(p), "reference.md")); refErr == nil {
		body = append(append(body, '\n'), ref...)
	}
	for _, needle := range []string{"name: commander", "$SAKER_API", "$SAKER_API/api/kb", "has_detail", "api/kb?id=", "$SAKER_AUTH", "$SAKER_BATTLE", "以 `/api` 开头的路径属项目面：去掉 `/api` 接 `$SAKER_BATTLE`；参与者面接 `$SAKER_AGENT`", "给出适用条件、缺失前提与命中信号，具体来源按 id 读", "HTTP 经验候选的 `match_method=recorded_graph`", "`PUT /api/state`", ".saker/auth", "整份重写", "不是轮次日志", "只留对下一轮有价值", "可以自己整份重写或删改", "操作员定义", "说清目标口径怎么被证据满足", "目标是否达成由你", "没有待办、在途意图或显式等待事项", "结束本轮", "可复核的原始证据", "不当作结论或目标完成证明", "不依赖项目是否启用约束文档", "项目里已有事实时", "不会挂起等操作员", "一个意图对应一个可独立验收的结果", "待派发意图可以多于并发数", "槽空出来不会自动派发", "可改 title / description / eval / eval_rounds"} {
		if !strings.Contains(string(body), needle) {
			t.Errorf("skill body missing %q", needle)
		}
	}
	for _, needle := range []string{
		"对已确认、已退役的条目不改写",
		"改一条打法的正文",
		"`PATCH /api/playbooks/pb_x`",
		"归档 / 恢复一条打法",
		"退役一条打法",
		"`playbook_changed`",
	} {
		if !strings.Contains(string(body), needle) {
			t.Errorf("commander skill missing playbook curation guidance %q", needle)
		}
	}
	for _, needle := range []string{
		"继续推进一个打过的目标时，先按账本现状重看",
		"历史结论只描述当时的条件，判断、路线和笔记是线索，以带原件的观察为准",
		"复查哪些、复用哪些仍由你判断",
	} {
		if !strings.Contains(string(body), needle) {
			t.Errorf("commander skill missing the re-examination rule %q", needle)
		}
	}
	if strings.Contains(string(body), "优先复用已记录的事实") {
		t.Error("commander skill still makes reuse the default over re-examination")
	}
	for _, needle := range []string{
		"continue 的任务书按**原意图正文**重建，目标和 `eval` 不变",
		"评估器仍按原意图的验收判分",
		"新建一条带自己 `eval` 的意图",
		"continue 不改变意图的目标与 `eval`",
	} {
		if !strings.Contains(string(body), needle) {
			t.Errorf("commander skill missing continue-scope semantics %q", needle)
		}
	}
	intentHandoff := []string{
		"意图是交给执行者的下一步。意图标题写这一步的动作",
		"`eval`（验收标准）是可选字段：写了，本轮会启用评估器",
		"不写 `eval` 时请在 `description` 里写清怎样算完成（或本轮以什么信号收手）",
		"`eval_rounds` 是给评估器的节奏提示，控制面不从中猜硬上限",
		"实际轮次以评估器回报和累计预算为准",
		"把结果落成一条带可复核原件的事实",
		"验收进展只计本轮新增、带已登记原件的验收证据",
		"否定/覆盖观察还要有作用域、`result:*` 并只引用一份支持该条件的原件",
		"`note`、`hypothesis`、未声明形态、未确认保全的声明路径和重复结果不计",
		"控制面连续 2 轮评估未通过且没有新增计入项时停手",
		"已有运行记录的意图不能原地改写验收",
		"同一漏洞的多个 flag 属于同一段，登记一条意图就够，不要按 flag 拆成多条",
	}
	for _, needle := range intentHandoff {
		if !strings.Contains(string(body), needle) {
			t.Errorf("commander skill missing intent handoff guidance %q", needle)
		}
	}
	if strings.Contains(string(body), "新目标访问才算验收进展") {
		t.Error("commander skill still counts only new facts/capabilities/access as acceptance progress")
	}
	for _, want := range []string{
		"## 起点、终点与前沿",
		"事实/意图图支持长链路",
		"意图粒度由你选",
		"同现场、同类别的工作",
		"长上下文在这里是资源",
		"把整条未知路径串成一条意图",
		"平台没有固定粒度",
		"下一段能挂上它",
		"终点不是默认的一段",
		"`eval` 也要按这一段写",
		"等于让执行者在一轮里走完整条未知路径",
		"执行者也可以自己派发待派发意图",
		"board 上看到 running 就是已经起跑",
	} {
		if !strings.Contains(string(body), want) {
			t.Errorf("commander skill missing search-segment guidance %q", want)
		}
	}
	for _, want := range []string{
		"机器不是意图的单位",
		"意图按可独立验收的结果登记，不按机器登记",
		"就可以有几条意图同时打它",
		"拆不拆仍只看结果能否独立验收",
		"槽不按机器分配",
		"不是账本里意图的数量，也不是目标机器数",
		"看的是哪条最值得起，不是哪台机器还空着",
		"意图之间相关联时——同打一台机器、共用账号或会话、一条的结果是另一条的前提——分工与合作是必须的",
		"与它相关联的意图（意图 id）",
		"你不当传话的中转，也不指定谁领导谁",
		"交流是鼓励的",
		"你不在现场",
		"写成可能性并带上依据的事实 id",
		"不写成定论",
		"向你提问、等你判断的消息本轮就回",
		"用 say：不打断它手头的操作",
		"读账本时鼓励用原生 `subagent`",
		"不用子会话代替执行者",
	} {
		if !strings.Contains(string(body), want) {
			t.Errorf("commander skill missing same-machine / on-scene guidance %q", want)
		}
	}
	if strings.Contains(string(body), "你的职责是把渗透做完") {
		t.Error("commander skill assigns execution to the commander")
	}
	for _, gone := range []string{"不要强制每个意图都先拆分", "一个执行者能完成就直接完成", "一个结果不必再拆", "一个意图只展开一步"} {
		if strings.Contains(string(body), gone) {
			t.Errorf("commander skill still steers intent granularity with %q", gone)
		}
	}
	for _, want := range []string{
		"目标完成引用的每条事实都要有自己的原始证据且原件校验通过；已撤回的事实和 note 不能作为验收依据",
		"continue 在原会话上续话，保留原工作目录、已读上下文与现场材料；任务书按当前状态重建后随本轮输入重发，会话里的旧原文只是历史。新建意图是新会话，执行者只拿到新任务书和挂载的事实，不继承旧会话的上下文。",
	} {
		if !strings.Contains(string(body), want) {
			t.Errorf("commander skill missing goal evidence guidance %q", want)
		}
	}
	for _, banned := range []string{"只引用支撑目标的那几条已验证事实", "未复核结论只能作为 candidate"} {
		if strings.Contains(string(body), banned) {
			t.Errorf("commander skill unconditionally requires review: %q", banned)
		}
	}
	for _, want := range []string{
		"确实无可推进时，写明具体卡点和正在等待的事项即可",
		"原件是否完整看 readiness 的校验结果",
		"`from_fact_ids` 挂载这一步建立在其上的事实",
		"首次不带正文",
		"`precondition_match=unknown`",
		"从会话目录读就是 `../cases/<uri>`",
	} {
		if !strings.Contains(string(body), want) {
			t.Errorf("commander skill missing %q", want)
		}
	}
	for _, banned := range []string{"`GET /api/evidence`", "/api/facts/f_x/history"} {
		if strings.Contains(string(body), banned) {
			t.Errorf("commander skill documents an operator-only read %q", banned)
		}
	}
	for _, banned := range []string{"85%", "80%", "150 行", "上下文占用", "标准模式"} {
		if strings.Contains(string(body), banned) {
			t.Errorf("commander skill must not hardcode context limits: found %q", banned)
		}
	}
	if strings.Contains(string(body), "SAKER_AGENT_TOKEN") {
		t.Error("commander skill still reads the removed host-environment token")
	}
	for _, required := range []string{"operator_message_id", "操作员明确要求改变终点", "POST /api/goals/<id>/update", "/met 仍由操作员"} {
		if !strings.Contains(string(body), required) {
			t.Errorf("commander goal contract missing %q", required)
		}
	}
	for _, banned := range []string{"你维护全局目标", "evaluator"} {
		if strings.Contains(string(body), banned) {
			t.Errorf("commander skill carries unsupported authority: %q", banned)
		}
	}
	for _, banned := range []string{"报告正文", "生成报告", "写报告", "报告模板"} {
		if strings.Contains(string(body), banned) {
			t.Errorf("commander skill assigns report content %q: the commander's job ends at the ledger (D102)", banned)
		}
	}
}

func TestCommanderSkillTracksCurrentHostAndEvidenceTiming(t *testing.T) {
	dir := t.TempDir()
	p, err := Install(Commander, dir)
	if err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	body = withCommanderReference(t, body, p)
	for _, banned := range []string{
		"宿主跑在 Windows 上",
		"运行中补的证据在意图收口时登记进账本",
		"只有旧的 `.saker/facts.jsonl` 入口仍可能在意图收口时登记",
	} {
		if strings.Contains(string(body), banned) {
			t.Errorf("commander skill still states the stale rule %q", banned)
		}
	}
	for _, want := range []string{
		"按系统提示的 `## Environment` 与 bash 工具描述判断",
		"结构化声明提交时平台当场尝试保全证据",
		"可能尚未收口，或收口时未能保全",
		"账本没有记录逐条结果",
	} {
		if !strings.Contains(string(body), want) {
			t.Errorf("commander skill missing the current rule %q", want)
		}
	}
}

func TestStageCopiesSkillIntoTheCaseAndReturnsRelativePaths(t *testing.T) {
	work := t.TempDir()
	src := filepath.Join(t.TempDir(), "demo")
	if err := os.MkdirAll(src, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "SKILL.md"), []byte("# demo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "notes.txt"), []byte("asset\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	got, err := Stage(work, []string{filepath.Join(src, "SKILL.md")})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0] != ".saker/skills/demo/SKILL.md" {
		t.Fatalf("stage = %v, want one relative SKILL.md", got)
	}
	if body, err := os.ReadFile(filepath.Join(work, filepath.FromSlash(got[0]))); err != nil || string(body) != "# demo\n" {
		t.Fatalf("staged skill = %q, %v", body, err)
	}
	if _, err := os.Stat(filepath.Join(work, ".saker", "skills", "demo", "notes.txt")); err != nil {
		t.Fatalf("adjacent asset was not copied: %v", err)
	}
}

func TestStageCopiesOneFilePerSourceAndKeepsSameNamedSources(t *testing.T) {
	work := t.TempDir()
	writeSkillDir := func(root, name, body, asset string) string {
		t.Helper()
		dir := filepath.Join(root, name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte(asset), 0o644); err != nil {
			t.Fatal(err)
		}
		return filepath.Join(dir, "SKILL.md")
	}
	a := writeSkillDir(t.TempDir(), "demo", "# first\n", "asset-a\n")
	b := writeSkillDir(t.TempDir(), "demo", "# second\n", "asset-b\n")

	got, err := Stage(work, []string{a, b, a})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0] != ".saker/skills/demo/SKILL.md" || got[1] != ".saker/skills/demo-2/SKILL.md" {
		t.Fatalf("stage = %v, want one copy per source with the name collision suffixed", got)
	}
	for _, tc := range []struct{ rel, body string }{
		{".saker/skills/demo/SKILL.md", "# first\n"},
		{".saker/skills/demo-2/SKILL.md", "# second\n"},
	} {
		if body, err := os.ReadFile(filepath.Join(work, filepath.FromSlash(tc.rel))); err != nil || string(body) != tc.body {
			t.Fatalf("staged %s = %q, %v", tc.rel, body, err)
		}
	}
	for _, tc := range []struct{ dir, asset string }{
		{".saker/skills/demo", "asset-a\n"},
		{".saker/skills/demo-2", "asset-b\n"},
	} {
		if body, err := os.ReadFile(filepath.Join(work, filepath.FromSlash(tc.dir), "notes.txt")); err != nil || string(body) != tc.asset {
			t.Fatalf("asset in %s = %q, %v", tc.dir, body, err)
		}
	}
}

func TestRoleOnlySkillsStayHiddenFromExecutors(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{Commander, Report} {
		p, err := Install(name, dir)
		if err != nil {
			t.Fatal(err)
		}
		body, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		body = withCommanderReference(t, body, p)
		if !strings.Contains(string(body), "internal: true") {
			t.Errorf("%s skill is visible to executors", name)
		}
	}

	p, err := Install(Collaborate, dir)
	if err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(body), "internal: true") {
		t.Error("collaborate skill is hidden from the executors that need it")
	}
}

func TestBodyCarriesReportOutlineWithoutFrontmatter(t *testing.T) {
	body, err := Body(Report)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(body, "internal: true") || strings.Contains(body, "description:") {
		t.Errorf("report body still carries frontmatter:\n%s", body)
	}
	if !strings.Contains(body, "## 一、产物") {
		t.Errorf("report body lost its outline:\n%s", body)
	}
}

func TestResolveExplicitFile(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "custom.md")
	if err := os.WriteFile(p, []byte("---\nname: custom\ndescription: x\n---\nbody"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := Resolve([]string{p}, dir)
	if err != nil || len(got) != 1 {
		t.Fatalf("resolved = %v, %v", got, err)
	}
}

func TestExplicitSkillSelectionCannotSilentlyLoseMissingOrEmptyFiles(t *testing.T) {
	dir := t.TempDir()
	if _, err := Ensure(dir); err != nil {
		t.Fatal(err)
	}
	empty := filepath.Join(dir, "empty.md")
	if err := os.WriteFile(empty, nil, 0600); err != nil {
		t.Fatal(err)
	}
	for _, selected := range []string{"missing", empty, dir} {
		if got, err := Resolve([]string{Collaborate, selected}, dir); err == nil || got != nil {
			t.Fatalf("incomplete selection %q was accepted: %v, %v", selected, got, err)
		}
	}
}

func TestCommanderSkillTracksStopAndParkContract(t *testing.T) {
	dir := t.TempDir()
	p, err := Install(Commander, dir)
	if err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	body = withCommanderReference(t, body, p)
	for _, want := range []string{
		"`stopped_by_operator`",
		"带停止字段的 pending",
		"理由必写",
	} {
		if !strings.Contains(string(body), want) {
			t.Errorf("commander skill missing %q", want)
		}
	}
	for _, banned := range []string{
		"held_by_operator",
		"/cancel",
		"done/failed/parked",
		"failed/pending",
	} {
		if strings.Contains(string(body), banned) {
			t.Errorf("commander skill still carries the removed cancel/hold contract: %q", banned)
		}
	}
}

func TestCommanderSkillExplainsPulseSessionActivity(t *testing.T) {
	dir := t.TempDir()
	p, err := Install(Commander, dir)
	if err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	body = withCommanderReference(t, body, p)
	for _, want := range []string{
		"`session_activity=active`",
		"子会话还有回合在跑",
		"`unknown` 是派生了但没观察到子会话",
		"空表示没派生过",
	} {
		if !strings.Contains(string(body), want) {
			t.Errorf("commander skill does not explain the pulse's session state, missing %q", want)
		}
	}
}

func TestSkillsPromiseOnlyAPointerToWorkerNote(t *testing.T) {
	collab := readInstalledSkill(t, Collaborate)
	for _, want := range []string{
		"任务书给出路径与读取提示，正文不自动注入",
		"给出这份笔记的路径与读取提示，正文不自动注入",
		"需要时读本轮 case 目录下的 `.saker/worker-note.md`",
		"笔记不是事实、不能当证据，也不是第二份账本",
		"笔记供后续接手轮次核对",
	} {
		if !strings.Contains(collab, want) {
			t.Errorf("collaborate skill missing the worker-note pointer contract %q", want)
		}
	}
	for _, banned := range []string{
		"这份笔记会进入下一次该意图的任务书",
		"带上上一轮的上下文峰值、压缩状态与你的笔记",
		"那一轮私有的",
	} {
		if strings.Contains(collab, banned) {
			t.Errorf("collaborate skill still promises the worker-note prose rides the prompt: %q", banned)
		}
	}

	commander := readInstalledSkill(t, Commander)
	for _, want := range []string{
		"任务书给出笔记路径与读取提示（正文不自动注入）",
	} {
		if !strings.Contains(commander, want) {
			t.Errorf("commander skill missing the worker-note pointer contract %q", want)
		}
	}
	if strings.Contains(commander, "另附上一轮的上下文与笔记") {
		t.Error("commander skill still says a continue copies the previous worker note into the prompt")
	}
}

func readInstalledSkill(t *testing.T, name string) string {
	t.Helper()
	dir := t.TempDir()
	p, err := Install(name, dir)
	if err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if name == Commander {
		ref, err := os.ReadFile(filepath.Join(filepath.Dir(p), "reference.md"))
		if err != nil {
			t.Fatalf("read commander reference: %v", err)
		}
		body = append(append(body, '\n'), ref...)
	}
	return string(body)
}

func TestShippedSkills(t *testing.T) {
	got := Names()
	want := []string{Collaborate, Commander, Report}
	if len(got) != len(want) {
		t.Fatalf("names = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("names = %v, want %v", got, want)
		}
	}
}

func TestCommanderCoreStaysSmallAndShipsItsOnDemandReference(t *testing.T) {
	core, err := Body(Commander)
	if err != nil {
		t.Fatal(err)
	}
	if len(core) > 8<<10 {
		t.Fatalf("commander core skill = %d bytes, want at most 8 KiB so API detail does not stay in every turn", len(core))
	}
	dir := t.TempDir()
	p, err := Install(Commander, dir)
	if err != nil {
		t.Fatal(err)
	}
	ref, err := os.ReadFile(filepath.Join(filepath.Dir(p), "reference.md"))
	if err != nil {
		t.Fatalf("commander reference was not installed beside its skill: %v", err)
	}
	if len(ref) <= len(core) {
		t.Fatalf("commander reference = %d bytes, want the detailed on-demand manual larger than the %d-byte core", len(ref), len(core))
	}
}

func TestCommanderBundleDoesNotPromiseResolvedOperatorRequestsWakeOrMessageIt(t *testing.T) {
	body := commanderBody(t)
	for _, banned := range []string{
		"操作员处理后，决议会以消息回到你的下一轮",
		"处理结果消息，唤醒下一轮",
	} {
		if strings.Contains(body, banned) {
			t.Fatalf("commander material still promises a delivered resolution: %q", banned)
		}
	}
	if !strings.Contains(body, "不会自动给你发消息或起轮") {
		t.Fatal("commander material does not state that resolving a request does not wake or message it")
	}
}

func TestReportSkillCarriesMergedFindingContract(t *testing.T) {
	dir := t.TempDir()
	p, err := Install(Report, dir)
	if err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"index.md", "findings.json", "受影响对象", "全部来源事实各引用一次",
		"fact_claim_version", "`merged`", "证据文件", "核验记录", "尚无核验记录",
	} {
		if !strings.Contains(string(body), want) {
			t.Errorf("report skill missing %q", want)
		}
	}
	for _, banned := range []string{"confirmed", "candidate", "severity", "六节", "已复核", "待复核"} {
		if strings.Contains(string(body), banned) {
			t.Errorf("report skill still carries the removed report contract: %q", banned)
		}
	}
}

func TestCollaborateSkillCarriesIdentityAndBoundary(t *testing.T) {
	dir := t.TempDir()
	p, err := Install(Collaborate, dir)
	if err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	for _, needle := range []string{"name: collaborate", ".saker/identity.json", "idempotency_key", "不是事实", "generation", "worker-note.md", "第二份账本", "篇幅由你判断", "战场态势（只读）", "$BATTLE", "has_detail", "$API/kb?id="} {
		if !strings.Contains(string(body), needle) {
			t.Errorf("collaborate skill missing %q", needle)
		}
	}
	if !strings.Contains(string(body), "本轮任务书的「事实写入」") {
		t.Error("collaborate skill does not defer to the task book's fact-writing section")
	}
	for _, banned := range []string{"交接（必做）", "交接（可选）", "事实仍然按交接契约及时声明", "必须声明"} {
		if strings.Contains(string(body), banned) {
			t.Errorf("collaborate skill still states the retired declaration requirement %q", banned)
		}
	}
	for _, banned := range []string{
		`"$SAKER_BIN" inbox`, "ioa/events", "$BATTLE/evidence", "/history` 读取历史版本", "或给操作员发记录型提醒",
	} {
		if strings.Contains(string(body), banned) {
			t.Errorf("collaborate skill documents an interface that is not there %q", banned)
		}
	}
	for _, want := range []string{"`fact_refs`", "其 `pages` 列出各页", "`wake`、`readiness` 不分页", "saker_board"} {
		if !strings.Contains(string(body), want) {
			t.Errorf("collaborate skill missing %q", want)
		}
	}
	for _, want := range []string{
		"## 整理打法（战场知识）",
		"`PATCH $API/playbooks/<id>`",
		"`POST $API/playbooks/<id>/archive`",
		"`POST $API/playbooks/<id>/retire`",
		"标题是下一次声明时的匹配键",
		"重新声明同名打法即恢复",
		"删除条目不在你的范围内",
		"你之前轮次的判断也一样是线索：先按账本现状重建当前判断，再决定下一步",
	} {
		if !strings.Contains(string(body), want) {
			t.Errorf("collaborate skill missing playbook curation guidance %q", want)
		}
	}
	for _, want := range []string{
		"下一步是长链路的一环",
		"粒度由你选",
		"平台没有固定粒度",
		"让每个分支在自己的上下文里展开",
		"不要拆成只做一次请求的碎片",
		"也不要把整条未知路径串成一条",
		"路径还没发现",
		"你可以直接派发待派发意图",
		"完整枚举用项目面 HTTP API",
		"`POST $API/intents/<id>/run`",
	} {
		if !strings.Contains(string(body), want) {
			t.Errorf("collaborate skill missing split-judgement guidance %q", want)
		}
	}
	for _, want := range []string{
		"一台机器上可以同时有多条意图",
		"与别的意图相关联时——同在一台机器、共用账号或会话、一条的结果是另一条的前提——分工与合作是必须的",
		"不需要等指挥官批准",
		"发给你的消息不需要逐条回复",
		"回不回、什么时候回、回什么由你判断",
		"不同意的直接说不同意和依据",
		"不要为了凑回复而回一条空确认或估一个完成时间",
		"默认不打断对方",
		"运行中到达的消息不在这个块里",
		"鼓励多沟通",
	} {
		if !strings.Contains(string(body), want) {
			t.Errorf("collaborate skill missing same-machine / reply guidance %q", want)
		}
	}
	for _, gone := range []string{"看到发给你的消息可以回一条", "不停放、不派发", "读到就先回", "尽快回", "什么时候给结果", "收到，现在在做"} {
		if strings.Contains(string(body), gone) {
			t.Errorf("collaborate skill still carries the retired wording %q", gone)
		}
	}
	if strings.Contains(string(body), "evaluator") {
		t.Error("collaborate skill must not expose the harness evaluator")
	}
	if !strings.Contains(string(body), "本轮目标就是本意图及其验收标准") {
		t.Error("collaborate skill must say the round's target is this intent and its acceptance criterion")
	}
	if strings.Contains(string(body), "执行者可读取") && strings.Contains(string(body), "终点") {
		t.Error("collaborate skill must not tell the executor the start/end documents are readable")
	}
	for _, banned := range []string{"80%", "85%", "上下文会满"} {
		if strings.Contains(string(body), banned) {
			t.Errorf("collaborate skill must not hardcode context limits: found %q", banned)
		}
	}
}

func TestSkillsDropDuplicatedRequirementsAndHostToolManuals(t *testing.T) {
	collaborate, err := Body(Collaborate)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"可选字段（`doc`、`eval`、`context_fact_ids`、`pinned_fact_ids`、`interest_entity_refs`、`skills`、`node`、`max_turns`、`parent_intent_id`）只在有值时写",
		"没想好就保留未决",
		"不需要逐条回复",
	} {
		if !strings.Contains(collaborate, want) {
			t.Errorf("collaborate skill missing the trimmed contract %q", want)
		}
	}
	for _, gone := range []string{
		`"doc": "适用约束（可选）"`, `"max_turns": 0`, "写清下一步并收口",
		"交接说明只写意图状态与下一步", "curl.exe", "--max-filesize", "什么时候给结果",
	} {
		if strings.Contains(collaborate, gone) {
			t.Errorf("collaborate skill still carries the retired text %q", gone)
		}
	}

	commander := commanderBody(t)
	for _, want := range []string{
		"平台与工具用法按系统提示的 `## Environment` 与 bash 工具描述判断",
		"没有已知下一步时保留未决",
	} {
		if !strings.Contains(commander, want) {
			t.Errorf("commander skill missing the trimmed contract %q", want)
		}
	}
	for _, gone := range []string{
		"不自行设比项目设置更低的上限",
		"（`sync` / `async` / `fork` 三种形态，上下文与返回方式见工具描述）",
		"中文请求体先写成 UTF-8 文件",
		"--max-filesize",
	} {
		if strings.Contains(commander, gone) {
			t.Errorf("commander skill still carries the retired text %q", gone)
		}
	}

	report, err := Body(Report)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"有当前断言的有效核验记录时随该来源附上",
		"没有核验记录时写「尚无核验记录」",
		"按缺口陈述（未记录 / 最近一次尝试未交卷 / 只有旧断言记录）",
		"`attempt` 不是判定",
		"无记录、条件未知与未观察到是不同情况",
		"来源带 `review` 时将其原样复制",
	} {
		if !strings.Contains(report, want) {
			t.Errorf("report skill lost the conditional review wording %q", want)
		}
	}
	if strings.Contains(report, "每条来源都带核验记录") {
		t.Error("report skill presents the optional review record as always present")
	}
}

func TestSkillsStateNativeIOASendDeliveryTiming(t *testing.T) {
	for _, skill := range []string{Commander, Collaborate} {
		body := ""
		if skill == Commander {
			body = commanderBody(t)
		} else {
			var err error
			body, err = Body(skill)
			if err != nil {
				t.Fatalf("body %s: %v", skill, err)
			}
		}
		if strings.Contains(body, "`ioa send` 已关闭") {
			t.Errorf("%s skill still says native ioa send is closed", skill)
		}
		for _, want := range []string{"ioa send", "--ref-messages", "未读消息（IOA）"} {
			if !strings.Contains(body, want) {
				t.Errorf("%s skill missing native IOA send fact %q", skill, want)
			}
		}
	}
}

func TestCollaborateSkillNamesTheDeliverableAddresses(t *testing.T) {
	body, err := Body(Collaborate)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"目标地址只用 `/participants` 给出的两种",
		"`address`",
		"`session`",
		"`run_id`、`intent_id` 和消息里带的节点 id 都不是地址",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("collaborate skill missing the address rule %q", want)
		}
	}
	for _, banned := range []string{"run/session 地址", "`run_id` 是定位入口"} {
		if strings.Contains(body, banned) {
			t.Errorf("collaborate skill still presents run_id as an address: %q", banned)
		}
	}
}

func TestReadSkillsCarryReadContractV2(t *testing.T) {
	commander := commanderBody(t)
	for _, want := range []string{
		"`has_more=false` 时忽略 `next_cursor`",
		"换小 `limit` 重试",
		"原样传给 `cursor`",
		"截断不表示没有后页",
		"省略 `layer` 或 `layer=focus` 是 hot+warm 焦点索引",
		"冷层用 `layer=cold`",
		"输出的 `layer=focus` 可回传",
		"`withheld=true` 不是空",
		"列表首行 `type=page` 给 `total` 与快照 `epoch`/`seq`",
		"默认给 `fact_meta`、正文与证据 ID",
		"`type=evidence` 行（`uri`/`digest` 等原件信息）",
		"`blocked=true` 的条目走 HTTP/原件",
		"后续用 `evidence_offset=<offset+1>` 续读",
		"多 `ids` 任一失败整批失败并报 id，部分结果逐个读",
		"`withheld=true` 不是空事实",
		"--claim-version",
		"`type=fact_version`",
		"`current_claim_version`/`current_record_version`",
		"旧版本只供核对当时依据，不构成本轮当前前提",
		"旧版核验记录仍仅操作员可读",
		"`GET /api/runs/r_x`",
		"`ids` 详情头另给 `record_version`",
		"值取 `saker_facts ids` 或 `saker_focus` 的 `record_version`",
		"`fact_not_found` 或 `record_version_changed`",
		"行里的 `version` 是该事件写行后的记录版本（事件版本）",
		"给 `fields`/`tx`/`reason`",
		"不打印值或标题",
		"值/标题用 `saker_facts` 查",
		"还给出 `capacity`、`coordination`、`run_attention` 与 `progress`",
		"`done` 最多 10 行",
		"`open`/`stopped`/`waiting`/`running`/`frontier`/`findings`/`notes` 每类最多 20 行",
		"`type=limits`（`list`/`shown`/`total`/`cut=true`，非显示截断）",
		"完整枚举用 HTTP API",
		"首行给 `intent`、`target_entity_refs`、`premises`",
		"`notice` 说明它不分页",
		"`GET /api/intents/{id}/readiness`",
		"native 的 `integrity=not_checked` 是未校验",
		"`?verify_bytes=1`",
	} {
		if !strings.Contains(commander, want) {
			t.Errorf("commander skill missing read-contract v2 rule %q", want)
		}
	}
	for _, banned := range []string{
		"board 只有计数和 top-N",
		"按任务给出 hot/warm/cold 计数与页目录",
		"saker_help",
	} {
		if strings.Contains(commander, banned) {
			t.Errorf("commander skill still carries the retired read wording %q", banned)
		}
	}

	collaborate, err := Body(Collaborate)
	if err != nil {
		t.Fatalf("collaborate body: %v", err)
	}
	for _, want := range []string{
		"`has_more=false` 时忽略 `next_cursor`",
		"换小 `limit` 重试",
		"原样传给 `cursor`",
		"截断不表示没有后页",
		"省略 `layer` 或 `layer=focus` 是 hot+warm 焦点索引",
		"`&layer=cold` 续读冷层",
		"输出的 `layer=focus` 可回传",
		"`withheld=true` 不是空事实",
		"声明路径是原始件清单、其中可能已有登记项，不是未登记项清单",
		"`evidence_note` 说明具体未登记项账本未记录、无法确定",
		"旧断言或旧记录版本按显式版本读取",
		"`type=fact_version`",
		"`current_claim_version`/`current_record_version`",
		"历史版本只供核对当时依据，不构成本轮当前前提",
		"旧版核验记录仍仅操作员可读",
		"`GET $API/runs/<run_id>`",
		"`saker_facts` 列表首行是 `type=page`，给 `total` 与快照 `epoch`/`seq`",
		"其 `ids` 模式默认给 `fact_meta`、正文与证据 ID",
		"`type=evidence` 行（`uri`/`digest` 等原件信息）",
		"`blocked=true` 的条目走 HTTP/原件",
		"后续用 `evidence_offset=<offset+1>` 续读",
		"多 `ids` 任一失败整批失败并报 id，部分结果逐个读",
		"`saker_changes` 的变更行给 `fields`/`tx`/`reason`",
		"不打印字段值或标题",
		"按 id 用 `saker_facts` 查",
		"`saker_board` 的列表是服务端有界摘要：`done` 最多 10 行",
		"`type=limits`（`list`/`shown`/`total`/`cut=true`，非显示截断）",
		"还给出 `capacity`、`coordination`、`run_attention` 与 `progress`",
		"没有时 `run-input.json` 与 context 文件可跳过",
		"优先用原生只读工具",
		"首行给 `intent`、`target_entity_refs`、`premises`",
		"`notice` 说明它不分页",
		"原生读不哈希原件：有证据的前提默认 `integrity=not_checked`",
		"经 HTTP 请求同地址加 `?verify_bytes=1`",
	} {
		if !strings.Contains(collaborate, want) {
			t.Errorf("collaborate skill missing read-contract v2 rule %q", want)
		}
	}
	for _, banned := range []string{
		"列表只有标题/摘要/证据引用；正文和证据行在单条接口里",
		"按任务返回 hot/warm/cold 计数与页目录",
		"saker_help",
	} {
		if strings.Contains(collaborate, banned) {
			t.Errorf("collaborate skill still carries the retired read wording %q", banned)
		}
	}
}
