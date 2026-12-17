package main

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/retrieval"
)

// Knowledge (playbook) read output. The list views are indexes: they show
// identity, applicability, status and the candidate match signals, but never
// paste unbounded bodies for every row. The detail view is the one place a
// body is read, and it windows the body independently of the trailer so a
// large tactic remains readable without dropping the rest silently.
//
// The source facts are a provenance graph, not a copy of those facts: the
// reader follows from_facts to the fact IDs and uses saker_facts for their
// current claims and evidence. A bare ID means the confirmation did not bind a
// claim version for it; @vN names the claim version the receipt bound.
const playbookNoticeMaxBytes = 1600

func playbookDocNoticeText(total, offset, returned, next int) string {
	return fmt.Sprintf("正文未读完（全文 %d 字节，本页 offset=%d 返回 %d 字节）；保持同一 id，用 doc_offset=%d 续读；未展示正文仍然存在，不要当成空正文；续读时核对 content_version，若变化，从 offset=0 重读，不拼接跨内容窗口。",
		total, offset, returned, next)
}

func playbookBudgetNoticeText(total, offset int) string {
	return fmt.Sprintf("正文未能在本页展示（全文 %d 字节，目标 offset=%d）：本页元数据占用了页面预算。不要当成空正文；改用 HTTP 读取该条或按 id 重新读取。", total, offset)
}

func playbookNoticeRecord(id, text string) string {
	return "type=notice\tplaybook=" + cliField(id) + "\tnotice=" + cliClipBytes(cliClean(text), playbookNoticeMaxBytes)
}

func playbookDocRecord(id string, total, offset int, window string, hasMore bool, next int) string {
	var b strings.Builder
	b.WriteString("type=playbook_doc\tplaybook=")
	b.WriteString(cliField(id))
	b.WriteString("\tbytes=")
	b.WriteString(strconv.Itoa(total))
	b.WriteString("\toffset=")
	b.WriteString(strconv.Itoa(offset))
	b.WriteString("\treturned=")
	b.WriteString(strconv.Itoa(len(window)))
	b.WriteString("\thas_more=")
	b.WriteString(strconv.FormatBool(hasMore))
	b.WriteString("\tnext_offset=")
	if hasMore && next > 0 {
		b.WriteString(strconv.Itoa(next))
	}
	b.WriteString("\tdoc=")
	b.WriteString(window)
	return b.String()
}

// cliStringList joins and clips a label list. The joined value is a label
// field (80-rune cap); returning whether the clip lost content lets every row
// mark the list rather than presenting the prefix as all of it.
func cliStringList(values []string) (string, bool) {
	joined := make([]string, 0, len(values))
	for _, value := range values {
		joined = append(joined, cliClean(value))
	}
	raw := strings.Join(joined, ",")
	return cliClipRunes(raw, cliFieldRunes), len([]rune(raw)) > cliFieldRunes
}

// playbookFactsText joins source facts with the claim versions the
// confirmation receipt bound. It is the detail view's one long provenance
// field, so a long provenance list is clipped at the prose budget and marked,
// not silently replaced by a short label.
func playbookFactsText(p model.Playbook) (string, bool) {
	parts := make([]string, 0, len(p.FromFactIDs))
	for _, id := range p.FromFactIDs {
		if version, ok := p.FromFactClaims[id]; ok {
			parts = append(parts, cliClean(id)+"@"+strconv.FormatUint(version, 10))
		} else {
			parts = append(parts, cliClean(id))
		}
	}
	raw := strings.Join(parts, ",")
	return cliClipRunes(raw, cliTextRunes), len([]rune(raw)) > cliTextRunes
}

func playbookWhenTruncated(p model.Playbook) bool {
	return len([]rune(cliClean(p.When))) > cliTextRunes
}

func playbookTableRow(p model.Playbook) string {
	tags, tagsTruncated := cliStringList(p.Tags)
	before := []string{
		"id", p.ID,
		"status", p.Status,
		"archived", cliBool(p.Archived),
		"title", p.Title,
		"when_truncated", cliBool(playbookWhenTruncated(p)),
	}
	after := []string{
		"outcome", p.Outcome,
		"origin", p.Origin,
		"intent_id", p.IntentID,
		"updated_at", cliTime(p.UpdatedAt),
		"content_version", cliUint(p.ContentVersion),
		"source_changed", cliBool(p.SourceChanged),
		"content_changed", cliBool(p.ContentChanged),
		"tags", tags,
		"tags_truncated", cliBool(tagsTruncated),
	}
	return cliRecordProse("playbook", "when", p.When, before, after)
}

func playbookRecallRow(c retrieval.Experience) string {
	p := c.Playbook
	missingTags, missingTruncated := cliStringList(c.MissingTags)
	supportingFacts, supportingTruncated := cliStringList(c.SupportingFacts)
	before := []string{
		"id", p.ID,
		"status", p.Status,
		"title", p.Title,
		"score", cliInt(c.Score),
		"match", c.Match,
		"when_truncated", cliBool(playbookWhenTruncated(p)),
	}
	after := []string{
		"outcome", p.Outcome,
		"missing_tags", missingTags,
		"missing_tags_truncated", cliBool(missingTruncated),
		"supporting_facts", supportingFacts,
		"supporting_facts_truncated", cliBool(supportingTruncated),
	}
	return cliRecordProse("playbook", "when", p.When, before, after)
}

func renderPlaybookTablePage(out *cliWriter, page *retrieval.PlaybookPage, q, tag, status, archived string) {
	out.line(cliRecord("page",
		"scope", "playbooks",
		"mode", "table",
		"q", q,
		"tag", tag,
		"status", status,
		"archived", archived,
		"total", cliInt(page.Total),
		"epoch", page.Version.Epoch,
		"seq", cliUint(page.Version.Seq)))
	for _, p := range page.Playbooks {
		out.line(playbookTableRow(p))
	}
}

func renderPlaybookRecallPage(out *cliWriter, page *retrieval.ExperiencePage, intent, q string) {
	out.line(cliRecord("page",
		"scope", "playbooks",
		"mode", "recall",
		"intent", intent,
		"q", q,
		"total", cliInt(page.Total),
		"epoch", page.Version.Epoch,
		"seq", cliUint(page.Version.Seq)))
	for _, c := range page.Candidates {
		out.line(playbookRecallRow(c))
	}
}

func playbookHeadRecord(p model.Playbook) string {
	tags, tagsTruncated := cliStringList(p.Tags)
	requiredTags, requiredTruncated := cliStringList(p.RequiredTags)
	before := []string{
		"id", p.ID,
		"status", p.Status,
		"archived", cliBool(p.Archived),
		"title", p.Title,
		"when_truncated", cliBool(playbookWhenTruncated(p)),
	}
	after := []string{
		"outcome", p.Outcome,
		"origin", p.Origin,
		"intent_id", p.IntentID,
		"updated_at", cliTime(p.UpdatedAt),
		"content_version", cliUint(p.ContentVersion),
		"tags", tags,
		"tags_truncated", cliBool(tagsTruncated),
		"required_tags", requiredTags,
		"required_tags_truncated", cliBool(requiredTruncated),
	}
	return cliRecordProse("playbook", "when", p.When, before, after)
}

func playbookSourceRecord(p model.Playbook) string {
	fromFacts, fromFactsTruncated := playbookFactsText(p)
	before := []string{
		"playbook", p.ID,
		"from_facts_count", cliInt(len(p.FromFactIDs)),
		"from_facts_truncated", cliBool(fromFactsTruncated),
		"source_changed", cliBool(p.SourceChanged),
		"content_changed", cliBool(p.ContentChanged),
	}
	after := []string{"source_run_id", p.SourceRunID}
	if p.SourceChange != "" {
		after = append(after,
			"source_change", p.SourceChange,
			"source_change_truncated", cliBool(len([]rune(cliClean(p.SourceChange))) > cliFieldRunes))
	}
	if p.ContentChange != "" {
		after = append(after,
			"content_change", p.ContentChange,
			"content_change_truncated", cliBool(len([]rune(cliClean(p.ContentChange))) > cliFieldRunes))
	}
	return cliRecordProse("playbook_source", "from_facts", fromFacts, before, after)
}

// planPlaybookDetail returns the rows for one detail read within maxBody bytes.
// The head and source records are bounded labels; the body is a byte window.
// Auto-sizing shrinks the body (and adds a continuation notice naming the next
// offset) rather than letting cliWriter drop the whole row, so an unshown body
// is never indistinguishable from an empty one.
func planPlaybookDetail(p model.Playbook, wantOffset, wantLimit, maxBody int) []string {
	head := playbookHeadRecord(p)
	source := playbookSourceRecord(p)
	rows := []string{head, source}
	budget := maxBody - len(head) - 1 - len(source) - 1
	if budget < 0 {
		budget = 0
	}
	doc := cliClean(p.Doc)
	if budget == 0 {
		if len(doc) > 0 {
			rows = append(rows, playbookNoticeRecord(p.ID, playbookBudgetNoticeText(len(doc), alignUTF8Offset(doc, wantOffset))))
		}
		return rows
	}
	docRow, notice := planPlaybookDoc(p.ID, doc, wantOffset, wantLimit, budget)
	if docRow != "" {
		rows = append(rows, docRow)
	}
	if notice != "" {
		rows = append(rows, notice)
	}
	return rows
}

func planPlaybookDoc(id, doc string, wantOffset, wantLimit, budget int) (docRow, notice string) {
	start := alignUTF8Offset(doc, wantOffset)
	if start >= len(doc) {
		row := playbookDocRecord(id, len(doc), start, "", false, 0)
		if len(row)+1 <= budget {
			return row, ""
		}
		return "", playbookNoticeRecord(id, playbookBudgetNoticeText(len(doc), start))
	}
	remaining := len(doc) - start
	limit := remaining
	if wantLimit > 0 && wantLimit < limit {
		limit = wantLimit
	}
	for attempt := 0; attempt < 16; attempt++ {
		offset, window, hasMore, next := fitFactDoc(doc, start, limit)
		row := playbookDocRecord(id, len(doc), offset, window, hasMore, next)
		var notice string
		if hasMore {
			notice = playbookNoticeRecord(id, playbookDocNoticeText(len(doc), offset, len(window), next))
		}
		total := len(row) + 1
		if notice != "" {
			total += len(notice) + 1
		}
		if total <= budget {
			return row, notice
		}
		excess := total - budget
		newLimit := len(window) - excess
		if newLimit < 1 {
			newLimit = 1
		}
		if newLimit >= limit && limit > 1 {
			newLimit = limit - 1
		}
		if newLimit == limit {
			break
		}
		limit = newLimit
	}
	return "", playbookNoticeRecord(id, playbookBudgetNoticeText(len(doc), start))
}
