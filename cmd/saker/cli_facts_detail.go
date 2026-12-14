package main

// Single-fact detail paging for `saker facts --ids`.
//
// The old detail projection put the whole fact body into one `fact_doc` line
// and clipped it to 400 runes; a single large fact could never be read in full
// through the read-only tool. This file windows the two unbounded detail
// fields independently:
//
//   - fact_doc: a byte window over the cleaned body, with bytes/offset/returned/
//     has_more/next_offset on the record;
//   - fact_evidence: an item window over the evidence ids, with count/offset/
//     returned/has_more/next_offset on the record.
//
// A single id always gets windows sized to the page budget, so the output is
// complete (truncated=false) and continuation uses the field's next_offset.
// The four trailer lines stay server-pagination metadata: ids mode still has
// has_more=false/next_cursor empty because there is no server page there.
// Only when the caller passes several ids do we emit bounded previews; that is
// the one case where splitting ids or reading one id at a time is the remedy.

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/kksty/saker/internal/model"
)

const (
	// factDocPreviewRunes is the multi-id preview size. It matches the old
	// detail cap (cliTextRunes) but no longer appends an ellipsis, because
	// next_offset must point at the first byte not shown.
	factDocPreviewRunes = cliTextRunes
	// factEvidencePreviewIDs and factEvidencePreviewBytes bound the evidence
	// preview that rides along with a multi-id detail read.
	factEvidencePreviewIDs   = 20
	factEvidencePreviewBytes = 1024
	// factEvidenceReserveBytes keeps a first evidence window next to a large
	// doc page, so a default single-id read does not hide the evidence ids.
	factEvidenceReserveBytes = 1024
	// factNoticeMaxBytes bounds the continuation/blocked notice. The notice is
	// part of the page body, not a trailer.
	factNoticeMaxBytes = 1600
)

// factDetailOptions carries the validated --ids detail window flags. docMode /
// evidenceMode record that the caller explicitly selected a field: with any doc
// flag only the body window is returned, with any evidence flag only the
// evidence window is returned, and with neither both are auto-fitted.
type factDetailOptions struct {
	docOffset      int
	docLimit       int
	evidenceOffset int
	evidenceLimit  int
	docMode        bool
	evidenceMode   bool
}

// factDetailHeadRecord is unchanged from the pre-paging detail row: identity,
// withdrawal state, counts and title. It is small and always fits.
func factDetailHeadRecord(f model.Fact) string {
	return cliRecord("fact",
		"id", f.ID,
		"kind", f.Kind,
		"withdrawn", cliBool(f.Withdrawn()),
		"intent", f.IntentID,
		"origin", f.Origin,
		"declared_confidence", f.DeclaredConfidence,
		"evidence", cliInt(len(f.EvidenceIDs)),
		"claim_version", cliUint(f.ClaimVersion),
		"title", f.Title)
}

// factWithheldRecord is the session read's placeholder for content this
// session may not see (changed assertion, withdrawn row or missing row). It
// carries only identity and the withholding state; title, summary, body and
// evidence are deliberately absent so the model cannot read an empty-looking
// record as an empty fact.
func factWithheldRecord(f model.Fact) string {
	reason, note := "", ""
	if f.Withheld != nil {
		reason, note = f.Withheld.Reason, f.Withheld.Note
	}
	withdrawnAt := ""
	if f.RetractedAt != nil {
		withdrawnAt = cliTime(*f.RetractedAt)
	}
	return cliRecord("fact",
		"id", f.ID,
		"kind", f.Kind,
		"withdrawn", cliBool(f.Withdrawn()),
		"withdrawn_at", withdrawnAt,
		"intent", f.IntentID,
		"withheld", "true",
		"withheld_reason", reason,
		"withheld_note", note)
}

// factDetailBody cleans the two unbounded fields once. Offsets are defined on
// this cleaned text, which is exactly the text printed after `doc=` / `ids=`.
func factDetailBody(f model.Fact) (string, []string) {
	doc := cliClean(f.Doc)
	ids := make([]string, len(f.EvidenceIDs))
	for i, id := range f.EvidenceIDs {
		ids[i] = cliClean(id)
	}
	return doc, ids
}

// renderFactDetails replaces the old fixed-clip renderer. One id gets the full
// windowed projection; several ids get bounded previews so every requested id
// can still be represented in the page before the writer drops rows.
func renderFactDetails(out *cliWriter, facts []model.Fact, opts factDetailOptions) {
	if len(facts) == 1 {
		if facts[0].Withheld != nil {
			out.line(factWithheldRecord(facts[0]))
			out.line(factNoticeRecord(facts[0].ID, "该事实当前不可见（withheld）：正文与证据未展示，doc_offset/evidence_offset 不适用；它不是空事实、0 条或不存在，不要据空字段判断内容为空。"))
			return
		}
		rows, _ := planSingleFactDetail(facts[0], opts, out.maxBody)
		for _, row := range rows {
			out.line(row)
		}
		return
	}
	for _, f := range facts {
		renderFactDetailPreview(out, f)
	}
}

func renderFactDetailPreview(out *cliWriter, f model.Fact) {
	if f.Withheld != nil {
		out.line(factWithheldRecord(f))
		return
	}
	out.line(factDetailHeadRecord(f))
	doc, ev := factDetailBody(f)
	if doc != "" {
		runes := []rune(doc)
		end := len(runes)
		if end > factDocPreviewRunes {
			end = factDocPreviewRunes
		}
		prefix := string(runes[:end])
		hasMore := len(prefix) < len(doc)
		next := 0
		if hasMore {
			next = len(prefix)
		}
		out.line(factDocRecord(f.ID, len(doc), 0, prefix, hasMore, next))
	}
	if len(ev) > 0 {
		page, hasMore, blocked, next := fitFactEvidence(ev, 0, factEvidencePreviewIDs, factEvidencePreviewBytes, f.ID)
		out.line(factEvidenceRecord(f.ID, len(ev), 0, page, hasMore, blocked, next))
	}
}

// planSingleFactDetail builds the complete output for one fact. It returns
// rows that fit maxBody; ok=false means even the minimal representation did not
// fit (practically unreachable with the 16 KiB budget, kept for correctness).
// blocked reports that an atomic evidence id was larger than a page, so the
// notice tells the caller not to loop on the same offset.
func planSingleFactDetail(f model.Fact, opts factDetailOptions, maxBody int) (rows []string, blocked bool) {
	head := factDetailHeadRecord(f)
	doc, ev := factDetailBody(f)
	includeDoc := opts.docMode || !opts.evidenceMode
	includeEvidence := opts.evidenceMode || !opts.docMode
	if !opts.docMode && doc == "" {
		includeDoc = false
	}
	if !opts.evidenceMode && len(ev) == 0 {
		includeEvidence = false
	}
	docStart := alignUTF8Offset(doc, opts.docOffset)
	evStart := clampInt(opts.evidenceOffset, 0, len(ev))

	if len(head)+1 > maxBody {
		return []string{factNoticeRecord(f.ID, "单条事实的元数据本身超过本页预算；拆 ids 无效；可改用 HTTP 读取该事实或读原件。")}, true
	}

	docRemaining := len(doc) - docStart
	if opts.docLimit > 0 && opts.docLimit < docRemaining {
		docRemaining = opts.docLimit
	}
	// When the body itself needs paging, keep a bounded evidence window and
	// give the remaining page to the body. Otherwise try to fit everything and
	// only shrink the evidence window if the complete attempt overflows.
	docCanBeFull := includeDoc && docRemaining+len(head)+1+1200 <= maxBody
	var evBudgets []int
	switch {
	case includeEvidence && includeDoc:
		if docCanBeFull {
			evBudgets = []int{maxBody, 4096, 2048, 1024, 512, 256, 128, 64}
		} else {
			evBudgets = []int{factEvidenceReserveBytes, 4096, 2048, 512, 256, 128, 64}
		}
	case includeEvidence:
		evBudgets = []int{maxBody, 8192, 4096, 2048, 1024, 512, 256, 128, 64}
	default:
		evBudgets = []int{0}
	}
	for _, evBudget := range evBudgets {
		if evBudget > maxBody {
			evBudget = maxBody
		}
		if built, isBlocked, ok := buildSingleFactDetail(f, head, doc, ev, includeDoc, includeEvidence, docStart, evStart, opts.docLimit, opts.evidenceLimit, evBudget, maxBody); ok {
			return built, isBlocked
		}
	}
	fallback := factNoticeRecord(f.ID, "单条事实详情超过本页预算，无法在当前预算内返回字段窗口；拆 ids 无效；可改用 HTTP 读取该事实或读原件，或减少读取字段。")
	if len(head)+1+len(fallback)+1 <= maxBody {
		return []string{head, fallback}, true
	}
	if len(fallback)+1 <= maxBody {
		return []string{fallback}, true
	}
	return nil, true
}

// buildSingleFactDetail fits the evidence window, then sizes the doc window to
// the remaining page budget and shrinks it until all rows (including notice)
// fit. It never splits a UTF-8 rune and always advances at least one rune when
// more body remains.
func buildSingleFactDetail(
	f model.Fact,
	head, doc string,
	ev []string,
	includeDoc, includeEvidence bool,
	docStart, evStart, docWant, evWant, evBudget, maxBody int,
) (rows []string, blocked, ok bool) {
	var evRow string
	var evTotal, evOffset, evReturned int
	var evHasMore, evBlocked bool
	evTotal = len(ev)
	evOffset = clampInt(evStart, 0, evTotal)
	if includeEvidence {
		page, hasMore, isBlocked, next := fitFactEvidence(ev, evStart, evWant, evBudget, f.ID)
		evReturned = len(page)
		evHasMore = hasMore
		evBlocked = isBlocked
		evRow = factEvidenceRecord(f.ID, evTotal, evOffset, page, hasMore, isBlocked, next)
	}
	budgetForDoc := maxBody - len(head) - 1
	if includeEvidence {
		budgetForDoc -= len(evRow) + 1
	}
	if budgetForDoc < 0 {
		budgetForDoc = 0
	}
	if includeDoc && len(doc) > docStart && budgetForDoc == 0 {
		return nil, evBlocked, false
	}
	currentLimit := docWant
	if currentLimit <= 0 {
		currentLimit = budgetForDoc
	}
	for attempt := 0; attempt < 12; attempt++ {
		var docRow string
		var docOffset, docReturned int
		var docHasMore bool
		if includeDoc {
			offset, window, hasMore, next := fitFactDoc(doc, docStart, currentLimit)
			docOffset = offset
			docReturned = len(window)
			docHasMore = hasMore
			docRow = factDocRecord(f.ID, len(doc), offset, window, hasMore, next)
		}
		notice := factDetailNotice(f.ID, includeDoc, len(doc), docOffset, docReturned, docHasMore,
			includeEvidence, evTotal, evOffset, evReturned, evHasMore, evBlocked)
		rows = []string{head}
		total := len(head) + 1
		if includeDoc {
			rows = append(rows, docRow)
			total += len(docRow) + 1
		}
		if includeEvidence {
			rows = append(rows, evRow)
			total += len(evRow) + 1
		}
		if notice != "" {
			rows = append(rows, notice)
			total += len(notice) + 1
		}
		if total <= maxBody {
			return rows, evBlocked, true
		}
		if !includeDoc || !docHasMore || docReturned <= 0 {
			return nil, evBlocked, false
		}
		excess := total - maxBody
		newLimit := docReturned - excess
		if newLimit <= 0 {
			newLimit = 1
		}
		if newLimit >= docReturned {
			newLimit = docReturned - 1
		}
		if newLimit < 1 {
			return nil, evBlocked, false
		}
		currentLimit = newLimit
	}
	return nil, evBlocked, false
}

// factDetailNotice explains how to continue a partial window without implying
// that the unshown content is empty or absent. A blocked atomic evidence id is
// called out as a single-record budget failure; splitting ids cannot help.
func factDetailNotice(
	factID string,
	includeDoc bool, docTotal, docOffset, docReturned int, docHasMore bool,
	includeEvidence bool, evTotal, evOffset, evReturned int, evHasMore, evBlocked bool,
) string {
	var parts []string
	if includeDoc && docHasMore {
		parts = append(parts, fmt.Sprintf(
			"fact_doc 未读完（全文 %d 字节，本页 offset=%d 返回 %d 字节）；保持同一 id，用 doc_offset=%d 续读；未展示正文仍然存在，不要当成空事实或不存在；单个 id 不要拆 ids（无效）。",
			docTotal, docOffset, docReturned, docOffset+docReturned))
	}
	if includeEvidence {
		switch {
		case evBlocked:
			parts = append(parts, "单条证据 ID 本身超过本页预算；拆 ids 无效；可改用 HTTP 读取该事实或读原件，不要循环重试同一 offset。")
		case evHasMore:
			parts = append(parts, fmt.Sprintf(
				"fact_evidence 未列完（共 %d 个，本页 offset=%d 返回 %d 个）；保持同一 id，用 evidence_offset=%d 续读；未列出的证据 id 仍然存在。",
				evTotal, evOffset, evReturned, evOffset+evReturned))
		}
	}
	if (includeDoc && docHasMore) || (includeEvidence && evHasMore && !evBlocked) {
		parts = append(parts, "续读时核对 fact 行的 claim_version；若变化，从 offset=0 重读，不拼接跨版本窗口。")
	}
	if len(parts) == 0 {
		return ""
	}
	return factNoticeRecord(factID, strings.Join(parts, " "))
}

func factNoticeRecord(factID, text string) string {
	return "type=notice\tfact=" + cliField(factID) + "\tnotice=" + cliClipBytes(cliClean(text), factNoticeMaxBytes)
}

func factDocRecord(factID string, total, offset int, window string, hasMore bool, next int) string {
	var b strings.Builder
	b.WriteString("type=fact_doc\tfact=")
	b.WriteString(cliField(factID))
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

func factEvidenceRecord(factID string, total, offset int, ids []string, hasMore, blocked bool, next int) string {
	var b strings.Builder
	b.WriteString("type=fact_evidence\tfact=")
	b.WriteString(cliField(factID))
	b.WriteString("\tcount=")
	b.WriteString(strconv.Itoa(total))
	b.WriteString("\toffset=")
	b.WriteString(strconv.Itoa(offset))
	b.WriteString("\treturned=")
	b.WriteString(strconv.Itoa(len(ids)))
	b.WriteString("\thas_more=")
	b.WriteString(strconv.FormatBool(hasMore))
	if blocked {
		b.WriteString("\tblocked=true")
	}
	b.WriteString("\tnext_offset=")
	if hasMore && !blocked && next > 0 {
		b.WriteString(strconv.Itoa(next))
	}
	b.WriteString("\tids=")
	b.WriteString(strings.Join(ids, ","))
	return b.String()
}

// alignUTF8Offset clamps to the text and moves forward to a rune boundary so a
// caller-supplied byte offset can never split a multi-byte character.
func alignUTF8Offset(s string, off int) int {
	if off < 0 {
		return 0
	}
	if off > len(s) {
		return len(s)
	}
	for off < len(s) && !utf8.RuneStart(s[off]) {
		off++
	}
	return off
}

// fitFactDoc returns the byte window starting at the aligned offset. A zero
// limit means "the rest of the body"; the caller shrinks it to fit the page.
func fitFactDoc(doc string, wantOffset, wantLimit int) (offset int, window string, hasMore bool, next int) {
	offset = alignUTF8Offset(doc, wantOffset)
	if offset >= len(doc) {
		return offset, "", false, 0
	}
	end := len(doc)
	if wantLimit > 0 && offset+wantLimit < len(doc) {
		end = offset + wantLimit
		for end > offset && !utf8.RuneStart(doc[end]) {
			end--
		}
		if end == offset {
			_, size := utf8.DecodeRuneInString(doc[offset:])
			if size <= 0 {
				size = 1
			}
			end = offset + size
		}
		if end > len(doc) {
			end = len(doc)
		}
	}
	hasMore = end < len(doc)
	if hasMore {
		next = end
	}
	return offset, doc[offset:end], hasMore, next
}

// fitFactEvidence takes at most wantLimit evidence ids starting at wantOffset
// while keeping the record within maxRowBytes. An id is atomic: if the next id
// alone cannot fit, blocked=true and next stays empty so the caller does not
// loop on an offset that can never make progress.
func fitFactEvidence(ids []string, wantOffset, wantLimit, maxRowBytes int, factID string) (page []string, hasMore, blocked bool, next int) {
	total := len(ids)
	offset := clampInt(wantOffset, 0, total)
	if offset >= total {
		return nil, false, false, 0
	}
	maxReturned := total - offset
	if wantLimit > 0 && wantLimit < maxReturned {
		maxReturned = wantLimit
	}
	prefix := factEvidencePrefix(factID, total, offset, maxReturned) + len("\tblocked=true")
	avail := maxRowBytes - prefix
	if avail < 0 {
		avail = 0
	}
	used := 0
	count := 0
	for count < maxReturned {
		add := len(ids[offset+count])
		if count > 0 {
			add++
		}
		if used+add > avail {
			break
		}
		used += add
		count++
	}
	if count == 0 {
		return nil, true, true, 0
	}
	page = ids[offset : offset+count]
	hasMore = offset+count < total
	if hasMore {
		next = offset + count
	}
	return page, hasMore, false, next
}

// factEvidencePrefix is a conservative length of the record before `ids=`. It
// reserves the longest bool and number shapes so the final record always fits
// the budget used by fitFactEvidence.
func factEvidencePrefix(factID string, total, offset, maxReturned int) int {
	n := len("type=fact_evidence\tfact=") + len(cliField(factID)) +
		len("\tcount=") + len(strconv.Itoa(total)) +
		len("\toffset=") + len(strconv.Itoa(offset)) +
		len("\treturned=") + len(strconv.Itoa(maxReturned)) +
		len("\thas_more=false") +
		len("\tnext_offset=") + len(strconv.Itoa(total)) +
		len("\tids=")
	return n
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// cliClipBytes clips a cleaned single-line string to at most max bytes without
// splitting a UTF-8 rune.
func cliClipBytes(s string, max int) string {
	if max <= 0 {
		return ""
	}
	if len(s) <= max {
		return s
	}
	cut := max
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}
