package skills

import (
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

func commanderBody(t *testing.T) string {
	t.Helper()
	return skillBundle(t, Commander)
}

func skillBundle(t *testing.T, name string) string {
	t.Helper()
	var paths []string
	if err := fs.WalkDir(assets, "assets/"+name, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(p, ".md") {
			paths = append(paths, p)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	sort.Strings(paths)
	var b strings.Builder
	for _, p := range paths {
		raw, err := assets.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		b.Write(raw)
		b.WriteByte('\n')
	}
	return b.String()
}

func TestEnsureWritesEmbeddedSkillsAndIsIdempotent(t *testing.T) {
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
	info1, _ := os.Stat(paths[0])
	second, err := Ensure(dir)
	if err != nil {
		t.Fatal(err)
	}
	info2, _ := os.Stat(second[0])
	if !info1.ModTime().Equal(info2.ModTime()) {
		t.Error("unchanged skill should not be rewritten")
	}
	for _, ref := range []string{"references/facts.md", "references/operations.md", "references/communication.md"} {
		if _, err := os.Stat(filepath.Join(dir, Collaborate, filepath.FromSlash(ref))); err != nil {
			t.Errorf("embedded collaborate reference %s was not installed: %v", ref, err)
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

func TestInstallCopiesCommanderReferenceAndStaysReadable(t *testing.T) {
	dir := filepath.Join(t.TempDir(), ".cyber", "skills")
	p, err := Install(Commander, dir)
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(dir, Commander, "SKILL.md"); p != want {
		t.Fatalf("installed = %s, want %s", p, want)
	}
	bundle := skillBundle(t, Commander)
	for _, needle := range []string{
		"任务文档", "渗透测试", "默认并行，不按机器切意图", "你不在现场", "from_fact_ids",
		"continue", "eval", "subagent", "state.md", "goals/g_x/complete",
		"harness 自带技能（如 `cyber`）不要写进这个字段",
	} {
		if !strings.Contains(bundle, needle) {
			t.Errorf("commander bundle missing %q", needle)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, Commander, "reference.md")); err != nil {
		t.Fatalf("commander reference was not installed: %v", err)
	}
}

func TestCommanderCoreStaysSmallAndReferencesAreOnDemand(t *testing.T) {
	raw, err := assets.ReadFile("assets/commander/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) > 8192 {
		t.Fatalf("commander SKILL.md is %d bytes; role contract must stay small", len(raw))
	}
	ref, err := assets.ReadFile("assets/commander/reference.md")
	if err != nil {
		t.Fatal(err)
	}
	if len(ref) > 16384 {
		t.Fatalf("commander reference is %d bytes, want a short lookup table", len(ref))
	}
	if !strings.Contains(string(raw), "reference.md") || !strings.Contains(string(raw), "按需") {
		t.Fatal("commander skill must point at the on-demand reference")
	}
	if !strings.Contains(skillBundle(t, Commander), "去掉 `/api` 接 `$SAKER_BATTLE`") {
		t.Fatal("commander reference must explain that project paths drop the /api prefix before $SAKER_BATTLE")
	}
}

func TestCommanderReferenceShowsHowToAddressAndLinkAnOperatorAnswer(t *testing.T) {
	ref, err := assets.ReadFile("assets/commander/reference.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"POST $SAKER_BATTLE/messages", `"to":"operator"`, `"in_reply_to":"`, "message_id"} {
		if !strings.Contains(string(ref), want) {
			t.Errorf("operator answer missing %q", want)
		}
	}
}

func TestCollaborateManualSplitKeepsDefaultReadSmall(t *testing.T) {
	raw, err := assets.ReadFile("assets/collaborate/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	if len(raw) > 16384 {
		t.Fatalf("collaborate SKILL.md is %d bytes; only the navigation and core collaboration rules should be resident", len(raw))
	}
	for _, ref := range []string{"references/facts.md", "references/operations.md", "references/communication.md"} {
		if !strings.Contains(text, ref) {
			t.Fatalf("collaborate skill does not list topic reference %s", ref)
		}
	}
	bundle := skillBundle(t, Collaborate)
	for _, needle := range []string{
		"任务文档", "内置约束", "渗透测试", "默认登记成各自的意图", "idempotency_key", "generation",
		"`.saker/identity.json`", "address", "session",
		"saker_board", "saker_wake", "saker_focus", "saker_facts", "saker_changes", "saker_readiness", "saker_playbooks", "saker_kb",
		"撤回", "has_more", "`next_cursor` 为空", "原样传给 `cursor`", "换小 `limit` 重试", "ids",
	} {
		if !strings.Contains(bundle, needle) {
			t.Errorf("collaborate bundle missing %q", needle)
		}
	}
}

func TestCollaborateInboxBudgetMatchesExecutorLimits(t *testing.T) {
	bundle := skillBundle(t, Collaborate)
	for _, want := range []string{
		"每轮普通消息最多 10 条、32 KiB，机械通知最多 8 条、16 KiB",
	} {
		if !strings.Contains(bundle, want) {
			t.Errorf("collaborate skill missing the executor inbox budget %q; keep it in sync with internal/api/mailbox.go", want)
		}
	}
	for _, banned := range []string{"128 KiB", "每轮最多 10 条"} {
		if strings.Contains(bundle, banned) {
			t.Errorf("collaborate skill still promises the retired inbox budget %q", banned)
		}
	}
}

func TestWorldKnowledgeIsOptionalGeneralTacticsInSkills(t *testing.T) {
	commander := commanderBody(t)
	collaborate := skillBundle(t, Collaborate)
	for name, body := range map[string]string{"commander": commander, "collaborate": collaborate} {
		for _, want := range []string{"世界知识", "通用打法", "saker_kb", "可选参考"} {
			if !strings.Contains(body, want) {
				t.Errorf("%s skill missing world-knowledge semantics %q", name, want)
			}
		}
		for _, banned := range []string{
			"世界事实", "跨项目事实", "离线知识库", ".saker/kb", "可跨项目成立的事实",
			"有工具等级就照抄", "等级判不出",
			"任务文档是范围与目标的唯一来源", "核验记录只供操作员按需查看", "快回路可用 harness 原生",
		} {
			if strings.Contains(body, banned) {
				t.Errorf("%s skill still carries retired world-knowledge or severity wording %q", name, banned)
			}
		}
	}
	for _, want := range []string{
		"是否查询", "由你判断", "触发情境", "applicability", "aliases", "license", "低频率", "不整库",
		"limit`/`offset", "has_more", "先看摘要", "不是本项目的事实、前提或证据",
	} {
		if !strings.Contains(collaborate, want) {
			t.Errorf("collaborate skill missing world-knowledge usage rule %q", want)
		}
	}
	for _, banned := range []string{
		"WHEN：", "决定下一步、比较替代路线", "需要替代路线时", "自然走法卡住", "不轮轮查",
	} {
		if strings.Contains(commander, banned) || strings.Contains(collaborate, banned) {
			t.Errorf("skills still prescribe when to consult knowledge with %q", banned)
		}
	}
}

func TestCollaborateReferencesKeepContractAndNoRetiredRouting(t *testing.T) {
	bundle := skillBundle(t, Collaborate)
	for _, want := range []string{
		"只接受实例里安装、可供执行者读取的技能名或绝对 `SKILL.md` 路径",
		"harness 会话自带的技能（如 `cyber`）", "不要写进这个字段",
		"声明字段", "claim_form", "applies_to", "withdraw", "dead_end",
	} {
		if !strings.Contains(bundle, want) {
			t.Errorf("collaboration material missing %q", want)
		}
	}
	for _, banned := range []string{"模型档位", "worker_profile", "strong_profile", "授权来源", "不是授权"} {
		if strings.Contains(bundle, banned) {
			t.Errorf("collaboration material still carries retired wording %q", banned)
		}
	}
}

func TestSkillWordingSeparatesNoteCoverageFromKindCredit(t *testing.T) {
	commander := commanderBody(t)
	collaborate := skillBundle(t, Collaborate)

	for _, want := range []string{
		"`host`/`service` 只记原值",
		"`title` 以 `host[:port]` 原值开头",
		"`applies_to` 用 host/service 或省略",
		"`host` 只用 host",
		"配 `endpoint`/`prefix` 等会被写入校验拒绝",
		"端点行为与否定/覆盖观察用 `note`",
		"普通 `note` 是线索",
		"带作用域、`result:*`、一条已登记原件且显式 `observation` 的否定/覆盖 `note` 计覆盖",
		"`note` 永不按 kind 计能力/访问",
		"其余 `note` 是线索",
	} {
		if !strings.Contains(collaborate, want) {
			t.Errorf("collaborate skill missing note/kind coverage contract %q", want)
		}
	}
	for _, want := range []string{
		"普通 `note`（无作用域、结果或证据）只作线索",
		"带作用域、`result:*`、一条支持该条件的已登记原件且显式 `observation` 的 `note` 否定/覆盖观察仍计覆盖",
		"`note` 不按 kind 计能力/访问",
	} {
		if !strings.Contains(commander, want) {
			t.Errorf("commander reference missing note/kind coverage contract %q", want)
		}
	}
	for name, body := range map[string]string{"commander": commander, "collaborate": collaborate} {
		for _, banned := range []string{
			"空形态、hypothesis、note、跨条件结论不计",
			"`note` 只作线索",
			"把死路按普通 `note`",
		} {
			if strings.Contains(body, banned) {
				t.Errorf("%s still carries the wholesale note exclusion %q", name, banned)
			}
		}
	}
}

func TestStageCopiesSkillDirectoryAndReferences(t *testing.T) {
	dir := t.TempDir()
	work := filepath.Join(t.TempDir(), "case")
	src := filepath.Join(dir, "demo", "SKILL.md")
	if err := os.MkdirAll(filepath.Dir(src), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(src, []byte("---\nname: demo\n---\n# demo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(filepath.Dir(src), "references"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(filepath.Dir(src), "references", "facts.md"), []byte("facts"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := Stage(work, []string{src})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0] != ".saker/skills/demo/SKILL.md" {
		t.Fatalf("staged = %v", got)
	}
	for p, want := range map[string]string{
		".saker/skills/demo/SKILL.md":            "# demo\n",
		".saker/skills/demo/references/facts.md": "facts",
	} {
		raw, err := os.ReadFile(filepath.Join(work, filepath.FromSlash(p)))
		if err != nil || !strings.Contains(string(raw), want) {
			t.Fatalf("staged %s = %q, %v; want %q", p, raw, err, want)
		}
	}
}

func TestStageSameNamedSourcesStayDistinct(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"one", "two"} {
		dir := filepath.Join(root, name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("# "+name+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got, err := Stage(filepath.Join(root, "case"), []string{
		filepath.Join(root, "one", "SKILL.md"), filepath.Join(root, "two", "SKILL.md"),
	})
	if err != nil || len(got) != 2 || got[0] == got[1] {
		t.Fatalf("staged = %v, %v; want two distinct destinations", got, err)
	}
}

func TestBodyCarriesReportOutlineWithoutFrontmatter(t *testing.T) {
	body, err := Body(Report)
	if err != nil || !strings.Contains(body, "#") || strings.Contains(body, "\nname: saker-report") {
		t.Fatalf("report body = %q, %v", body, err)
	}
}

func TestResolveExplicitFileAndRejectsEmpty(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "demo.md")
	if err := os.WriteFile(path, []byte("# demo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := Resolve([]string{path}, dir)
	if err != nil || len(got) != 1 || got[0] != path {
		t.Fatalf("explicit resolve = %v, %v", got, err)
	}
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Resolve([]string{path}, dir); err == nil {
		t.Fatal("empty explicit skill file was accepted")
	}
}

func TestReportSkillCarriesMergedFindingContract(t *testing.T) {
	body, err := Body(Report)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"findings.json", "覆盖与盲区", "blind_spots"} {
		if !strings.Contains(body, want) {
			t.Errorf("report skill missing %q", want)
		}
	}
}
