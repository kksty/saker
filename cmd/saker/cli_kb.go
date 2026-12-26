package main

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/kksty/saker/internal/kb"
)

type cliRepeatedFlag []string

func (f *cliRepeatedFlag) String() string { return strings.Join(*f, ",") }

func (f *cliRepeatedFlag) Set(value string) error {
	*f = append(*f, value)
	return nil
}

const kbNoticeMaxBytes = 1200

type kbRowMeta struct {
	ID            string
	Title         string
	Description   string
	Aliases       []string
	Tags          []string
	Applicability string
	Source        string
	SourceRefs    []string
	License       string
	UpdatedAt     *time.Time
	CreatedAt     time.Time
	Revision      string
	HasDetail     bool
	NCommands     int
}

func kbBriefMeta(b kb.Brief) kbRowMeta {
	return kbRowMeta{
		ID:            b.ID,
		Title:         b.Title,
		Description:   b.Description,
		Aliases:       b.Aliases,
		Tags:          b.Tags,
		Applicability: b.Applicability,
		Source:        b.Source,
		SourceRefs:    b.SourceRefs,
		License:       b.License,
		UpdatedAt:     b.UpdatedAt,
		HasDetail:     b.HasDetail,
		NCommands:     b.NCommands,
	}
}

func kbEntryMeta(e kb.Entry, revision string) kbRowMeta {
	return kbRowMeta{
		ID:            e.ID,
		Title:         e.Title,
		Description:   e.Description,
		Aliases:       e.Aliases,
		Tags:          e.Tags,
		Applicability: e.Applicability,
		Source:        e.Source,
		SourceRefs:    e.SourceRefs,
		License:       e.License,
		UpdatedAt:     e.UpdatedAt,
		CreatedAt:     e.CreatedAt,
		Revision:      revision,
		HasDetail:     strings.TrimSpace(e.Detail) != "",
		NCommands:     len(e.Commands),
	}
}

type kbRecordBuilder struct {
	b       strings.Builder
	clipped []string
}

func newKBRecord(kind string) *kbRecordBuilder {
	r := &kbRecordBuilder{}
	r.b.WriteString("type=")
	r.b.WriteString(kind)
	return r
}

func (r *kbRecordBuilder) field(key, value string) {
	r.b.WriteString("\t")
	r.b.WriteString(key)
	r.b.WriteString("=")
	r.b.WriteString(value)
}

func (r *kbRecordBuilder) flag(key string, value bool) {
	r.field(key, cliBool(value))
}

func (r *kbRecordBuilder) short(key, value string) bool {
	text := cliClean(value)
	truncated := len([]rune(text)) > cliFieldRunes
	r.field(key, cliClipRunes(text, cliFieldRunes))
	if truncated {
		r.clipped = append(r.clipped, key)
	}
	return truncated
}

func (r *kbRecordBuilder) long(key, value string) bool {
	text := cliClean(value)
	truncated := len([]rune(text)) > cliTextRunes
	r.field(key, cliClipRunes(text, cliTextRunes))
	if truncated {
		r.clipped = append(r.clipped, key)
	}
	return truncated
}

func (r *kbRecordBuilder) mark(key string, truncated bool) {
	if truncated {
		r.clipped = append(r.clipped, key)
	}
}

func (r *kbRecordBuilder) String() string { return r.b.String() }

func kbRefsText(refs []string) (string, bool) {
	joined := make([]string, 0, len(refs))
	for _, ref := range refs {
		joined = append(joined, cliClean(ref))
	}
	raw := strings.Join(joined, ",")
	return cliClipRunes(raw, cliRefsRunes), len([]rune(raw)) > cliRefsRunes
}

func kbMetaRecord(meta kbRowMeta) (string, []string) {
	r := newKBRecord("kb")
	r.flag("id_truncated", r.long("id", meta.ID))
	r.flag("title_truncated", r.short("title", meta.Title))
	aliases, aliasesTruncated := cliStringList(meta.Aliases)
	r.field("aliases", aliases)
	r.flag("aliases_truncated", aliasesTruncated)
	r.mark("aliases", aliasesTruncated)
	tags, tagsTruncated := cliStringList(meta.Tags)
	r.field("tags", tags)
	r.flag("tags_truncated", tagsTruncated)
	r.mark("tags", tagsTruncated)
	r.flag("description_truncated", r.long("description", meta.Description))
	r.flag("applicability_truncated", r.long("applicability", meta.Applicability))
	r.flag("source_truncated", r.long("source", meta.Source))
	refs, refsTruncated := kbRefsText(meta.SourceRefs)
	r.field("source_refs", refs)
	r.flag("source_refs_truncated", refsTruncated)
	r.mark("source_refs", refsTruncated)
	r.flag("license_truncated", r.short("license", meta.License))
	updatedAt := ""
	if meta.UpdatedAt != nil {
		updatedAt = cliTime(*meta.UpdatedAt)
	}
	r.field("updated_at", cliField(updatedAt))
	if meta.Revision != "" {
		r.field("created_at", cliField(cliTime(meta.CreatedAt)))
		r.field("revision", cliField(meta.Revision))
	}
	r.flag("has_detail", meta.HasDetail)
	r.field("n_commands", cliInt(meta.NCommands))
	return r.String(), r.clipped
}

func kbPageRecord(page *kb.HitList, q string, tags []string) string {
	r := newKBRecord("kb_page")
	mode := "list"
	if strings.TrimSpace(q) != "" {
		mode = "search"
	}
	r.field("scope", "kb")
	r.field("mode", mode)
	r.flag("q_truncated", r.long("q", q))
	tagText, tagsTruncated := cliStringList(tags)
	r.field("tags", tagText)
	r.flag("tags_truncated", tagsTruncated)
	r.field("total", cliInt(page.Total))
	r.field("offset", cliInt(page.Offset))
	r.field("limit", cliInt(page.Limit))
	r.field("returned", cliInt(len(page.Entries)))
	r.flag("has_more", page.HasMore)
	nextOffset := ""
	if page.HasMore {
		nextOffset = cliInt(page.Offset + len(page.Entries))
	}
	r.field("next_offset", nextOffset)
	return r.String()
}

func renderKBPage(out *cliWriter, page *kb.HitList, q string, tags []string) bool {
	rows := make([]string, 0, len(page.Entries))
	for _, hit := range page.Entries {
		row, _ := kbMetaRecord(kbBriefMeta(hit))
		rows = append(rows, row)
	}
	budget := out.maxBody - out.used
	shown := len(rows)
	for {
		hasMore := page.HasMore
		if shown < len(rows) {
			hasMore = true
		}
		display := *page
		display.Entries = page.Entries[:shown]
		display.HasMore = hasMore
		head := kbPageRecord(&display, q, tags)
		used := len(head) + 1
		fit := 0
		if used <= budget {
			for fit < shown && used+len(rows[fit])+1 <= budget {
				used += len(rows[fit]) + 1
				fit++
			}
		}
		if fit == shown {
			out.line(head)
			for _, row := range rows[:shown] {
				out.line(row)
			}
			if len(rows) > shown {
				out.truncated = true
				out.dropped += len(rows) - shown
			}
			return hasMore
		}
		shown = fit
	}
}

func kbDetailRecord(id string, total int, window string, hasMore bool) string {
	r := newKBRecord("kb_detail")
	r.long("id", id)
	r.field("bytes", strconv.Itoa(total))
	r.field("offset", "0")
	r.field("returned", strconv.Itoa(len(window)))
	r.flag("has_more", hasMore)
	r.field("detail", window)
	return r.String()
}

func kbCommandRecord(id string, index int, command string) string {
	r := newKBRecord("kb_command")
	r.long("id", id)
	r.field("index", cliInt(index))
	r.flag("command_truncated", r.long("command", command))
	return r.String()
}

func kbNoticeRecord(id, text string) string {
	return "type=notice\tid=" + cliLongField(id) + "\tnotice=" + cliClipBytes(cliClean(text), kbNoticeMaxBytes)
}

func kbDetailNoticeText(total, returned int) string {
	return fmt.Sprintf("正文未在本页完整展示（全文 %d 字节，本页返回 %d 字节）；CLI 没有正文续读参数，请改用 HTTP GET $API/kb?id=<本条 id>（$API = $SAKER_AGENT 或 $SAKER_BATTLE）读取完整正文；未展示的正文仍然存在，不要当成空正文。", total, returned)
}

func kbCommandsNoticeText(total, shown int) string {
	return fmt.Sprintf("commands 未完整展示（共 %d 条，本页展示 %d 条）；显示预算不足，请改用 HTTP GET $API/kb?id=<本条 id> 读取完整条目。", total, shown)
}

func kbMetaClippedNoticeText(fields []string) string {
	return fmt.Sprintf("元数据字段 %s 超出单字段显示上限已裁剪；完整条目请改用 HTTP GET $API/kb?id=<本条 id> 读取（不要据裁剪值判断全部来源或适用条件）。", strings.Join(fields, ","))
}

func kbMetaOverflowNoticeText(bytes int) string {
	return fmt.Sprintf("本条元数据（%d 字节）超过本页显示预算，未展示标题、摘要与正文；不是空条目，请改用 HTTP GET $API/kb?id=<本条 id> 读取完整条目。", bytes)
}

func fitKBDetail(id, detail string, budget int) (detailRow, notice string, truncated bool) {
	full := kbDetailRecord(id, len(detail), detail, false)
	if len(full)+1 <= budget {
		return full, "", false
	}
	reserve := len(kbNoticeRecord(id, kbDetailNoticeText(len(detail), len(detail)))) + 1
	prefix := len(kbDetailRecord(id, len(detail), "", true)) + 2
	limit := budget - reserve - prefix
	if limit < 1 {
		notice = kbNoticeRecord(id, kbDetailNoticeText(len(detail), 0))
		if len(notice)+1 <= budget {
			return "", notice, true
		}
		return "", "", true
	}
	for attempt := 0; attempt < 16; attempt++ {
		_, window, hasMore, _ := fitFactDoc(detail, 0, limit)
		row := kbDetailRecord(id, len(detail), window, hasMore)
		text := kbNoticeRecord(id, kbDetailNoticeText(len(detail), len(window)))
		total := len(row) + 1 + len(text) + 1
		if total <= budget {
			return row, text, hasMore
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
	notice = kbNoticeRecord(id, kbDetailNoticeText(len(detail), 0))
	if len(notice)+1 <= budget {
		return "", notice, true
	}
	return "", "", true
}

func planKBEntry(opened kb.Opened, budget int) (rows []string, incomplete bool) {
	e := opened.Entry
	meta, clipped := kbMetaRecord(kbEntryMeta(e, opened.Revision))
	if len(meta)+1 > budget {
		return []string{kbNoticeRecord(e.ID, kbMetaOverflowNoticeText(len(meta)))}, true
	}
	rows = append(rows, meta)
	used := len(meta) + 1
	detail := cliClean(e.Detail)

	metaNotice := ""
	metaNoticeReserve := 0
	if len(clipped) > 0 {
		incomplete = true
		notice := kbNoticeRecord(e.ID, kbMetaClippedNoticeText(clipped))
		if len(notice)+1 <= budget-used {
			metaNotice = notice
			metaNoticeReserve = len(notice) + 1
		}
	}
	softBudget := budget - metaNoticeReserve

	detailReserve := 0
	if detail != "" {
		detailReserve = len(kbNoticeRecord(e.ID, kbDetailNoticeText(len(detail), len(detail)))) + 1
	}
	if detailReserve > softBudget-used {
		detailReserve = 0
	}
	contentBudget := softBudget - detailReserve

	if len(e.Commands) > 0 {
		commandRows := make([]string, 0, len(e.Commands))
		for i, cmd := range e.Commands {
			commandRows = append(commandRows, kbCommandRecord(e.ID, i, cmd))
		}
		allUsed := used
		for _, row := range commandRows {
			allUsed += len(row) + 1
		}
		if allUsed <= contentBudget {
			rows = append(rows, commandRows...)
			used = allUsed
		} else {
			incomplete = true
			worst := kbNoticeRecord(e.ID, kbCommandsNoticeText(len(commandRows), len(commandRows)))
			reserve := len(worst) + 1
			if used+reserve <= contentBudget {
				shown := 0
				for shown < len(commandRows) && used+len(commandRows[shown])+1+reserve <= contentBudget {
					rows = append(rows, commandRows[shown])
					used += len(commandRows[shown]) + 1
					shown++
				}
				notice := kbNoticeRecord(e.ID, kbCommandsNoticeText(len(commandRows), shown))
				rows = append(rows, notice)
				used += len(notice) + 1
			}
		}
	}

	if detail != "" {
		remaining := contentBudget - used
		if remaining <= 0 {
			incomplete = true
			short := kbNoticeRecord(e.ID, kbDetailNoticeText(len(detail), 0))
			rows = append(rows, short)
			used += len(short) + 1
		} else {
			row, notice, truncated := fitKBDetail(e.ID, detail, remaining+detailReserve)
			if row != "" {
				rows = append(rows, row)
				used += len(row) + 1
			}
			if notice != "" {
				rows = append(rows, notice)
				used += len(notice) + 1
			}
			if truncated {
				incomplete = true
			}
		}
	}

	if metaNotice != "" && used+len(metaNotice)+1 <= budget {
		rows = append(rows, metaNotice)
		used += len(metaNotice) + 1
	}
	return rows, incomplete
}
