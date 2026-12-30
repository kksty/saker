package model

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
)

func FactIndex(facts []Fact) map[string]Fact {
	index := make(map[string]Fact, len(facts))
	for _, f := range facts {
		index[f.ID] = f
	}
	return index
}

func CanonicalPlaybookText(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	lines := make([]string, 0, strings.Count(s, "\n")+1)
	for _, line := range strings.Split(s, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		lines = append(lines, strings.Join(fields, " "))
	}
	return strings.Join(lines, "\n")
}

func PlaybookContentDigest(when, doc, outcome string) string {
	h := sha256.New()
	for _, part := range []string{CanonicalPlaybookText(when), CanonicalPlaybookText(doc), strings.TrimSpace(outcome)} {
		h.Write([]byte(part))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}

func (p Playbook) ContentDigest() string {
	return PlaybookContentDigest(p.When, p.Doc, p.Outcome)
}

func (p Playbook) SourceProblem(facts map[string]Fact) string {
	for _, id := range p.FromFactIDs {
		f, ok := facts[id]
		if !ok {
			return fmt.Sprintf("来源事实 %s 不存在", id)
		}
		stamped, bound := p.FromFactClaims[id]
		if !bound {
			return fmt.Sprintf("来源事实 %s 的确认版本未知，需按当前断言重新确认", id)
		}
		if f.ClaimVersion != stamped {
			return fmt.Sprintf("来源事实 %s 已更新（确认时 v%d，当前 v%d），需按新版本重新确认", id, stamped, f.ClaimVersion)
		}
		if !PlaybookSourceKind(f.Kind) {
			return fmt.Sprintf("来源事实 %s 是线索（%s），不能确认打法", id, f.Kind)
		}
		if len(f.EvidenceIDs) == 0 {
			return fmt.Sprintf("来源事实 %s 没有原始证据", id)
		}
		if f.Unusable() {
			return fmt.Sprintf("来源事实 %s 已撤回或已否定", id)
		}
	}
	return ""
}

func PlaybookSourceKind(kind string) bool {
	switch kind {
	case "host", "service", "vuln", "cred", "loot", "artifact", "access":
		return true
	}
	return false
}

func (p Playbook) ContentProblem() string {
	if len(p.Confirmations) == 0 {
		return ""
	}
	last := p.Confirmations[len(p.Confirmations)-1]
	if last.ContentHash == "" {
		if p.ContentVersion == 0 {
			return ""
		}
		return fmt.Sprintf("最后一次确认回执没有绑定内容版本（历史回执），当前内容已改写为 v%d，原确认不覆盖当前内容，需按新内容重新确认", p.ContentVersion)
	}
	if last.ContentVersion != p.ContentVersion || last.ContentHash != p.ContentDigest() {
		return fmt.Sprintf("当前内容已不是最后一次确认的内容（确认 v%d，当前 v%d），原确认属于旧内容/旧条件/旧结果，需按新内容重新确认", last.ContentVersion, p.ContentVersion)
	}
	return ""
}

func (p Playbook) WithSourceState(facts map[string]Fact) Playbook {
	p.SourceChange = p.SourceProblem(facts)
	p.SourceChanged = p.SourceChange != "" && p.Status == PlaybookConfirmed
	p.ContentChange = p.ContentProblem()
	p.ContentChanged = p.ContentChange != ""
	return p
}

func (p Playbook) Confirmed(facts map[string]Fact) bool {
	return p.Status == PlaybookConfirmed && len(p.FromFactIDs) > 0 && p.SourceProblem(facts) == "" && p.ContentProblem() == ""
}
