package api

import (
	"strings"
	"testing"
)

func TestHandoffVulnRecipeLivesOnceInFactsReference(t *testing.T) {
	var b strings.Builder
	writeHandoff(&b, "")
	p := b.String()
	for _, want := range []string{
		"- **结论可复核**：`vuln` 只写已确认可利用或已复现的问题；`doc` 是供复核者阅读的验证配方，`proof` 是机器可读的 dynamic/static 标记",
		"`collaborate` skill 的 `references/facts.md`「结论与等级」",
		"summary 建议不超过 400 字，概括结论、适用条件与影响；原始响应和敏感原值放 evidence 原件（doc 只写复核配方，不复制原始输出）",
	} {
		if !strings.Contains(p, want) {
			t.Errorf("handoff prompt missing the single reviewability rule %q:\n%s", want, p)
		}
	}
	if n := strings.Count(p, "`doc` 是供复核者阅读的验证配方"); n != 1 {
		t.Errorf("expected exactly one concise doc rule in the handoff, got %d:\n%s", n, p)
	}
	for _, banned := range []string{
		"关键原始输出/源码片段/请求响应片段", "最小复现或验证步骤", "`vuln` 的 `doc`",
		"必须交代等级", "等级判不出", "有工具等级就照抄",
		"英文原文与响应放 summary/doc", "界面显示未评估",
	} {
		if strings.Contains(p, banned) {
			t.Errorf("handoff duplicates the canonical recipe or old severity rule %q:\n%s", banned, p)
		}
	}

	skill := readSkillAsset(t, "collaborate")
	at := strings.Index(skill, "### 结论与等级")
	if at < 0 {
		t.Fatal("collaborate facts reference lost the canonical 「结论与等级」 section")
	}
	section := skill[at:]
	if next := strings.Index(section[len("### 结论与等级"):], "\n### "); next >= 0 {
		section = section[:len("### 结论与等级")+next]
	}
	for _, want := range []string{
		"`doc` 是给复核者阅读的验证配方",
		"前置条件",
		"最小操作或源码/数据流依据",
		"能在当前目标区分成立与否的预期观察或证伪判据",
		"证据引用",
		"原始输出与源码摘录留在原证据文件里，不复制进 `doc`",
		"`proof` 是机器可读标记（dynamic|static）",
		"可选在隔离环境本地重放，不要求动态利用",
		"`severity` 可选，取 critical/high/medium/low：只有可靠依据才定级",
		"扫描器或模板给出的等级只是证据，不是权威",
		"界面显示「未标注」",
		"`severity_basis` 可选字符串（≤500 字）",
	} {
		if !strings.Contains(section, want) {
			t.Errorf("canonical 「结论与等级」 section missing %q:\n%s", want, section)
		}
	}
	for _, want := range []string{
		"summary 建议不超过 400 字，概括结论、适用条件与影响；原始响应和敏感原值放 evidence 原件",
		"doc 只写复核配方，不复制原始输出",
		"`fact_meta` 含 `severity` 与可选 `severity_basis`",
		"severity_basis_truncated=true",
		"`$SAKER_BATTLE/kb`",
	} {
		if !strings.Contains(skill, want) {
			t.Errorf("collaborate facts reference missing read-contract wording %q", want)
		}
	}
	for _, banned := range []string{
		"界面显示「未评估」", "英文原文与响应原文放 summary/doc",
		"不在 `$BATTLE` 下",
	} {
		if strings.Contains(skill, banned) {
			t.Errorf("collaborate facts reference still carries retired wording %q", banned)
		}
	}
}
