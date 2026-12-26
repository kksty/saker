package main

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/kksty/saker/internal/model"
)

const (
	factDocPreviewRunes           = cliTextRunes
	factEvidencePreviewIDs        = 20
	factEvidencePreviewBytes      = 1024
	factEvidenceReserveBytes      = 1024
	factNoticeMaxBytes            = 1600
	factEvidenceRowsNoticeReserve = 1200
)

type factDetailOptions struct {
	docOffset      int
	docLimit       int
	evidenceOffset int
	evidenceLimit  int
	docMode        bool
	evidenceMode   bool
	versionRow     string
}

type factVersionInfo struct {
	FactID                 string
	Historical             bool
	Selection              string
	ClaimVersion           uint64
	RecordVersion          uint64
	CurrentClaimVersion    uint64
	CurrentRecordVersion   uint64
	ClaimHash              string
	RequestedClaimVersion  *uint64
	RequestedRecordVersion *uint64
}

func factVersionRecord(v factVersionInfo) string {
	pairs := []string{
		"fact", cliField(v.FactID),
		"historical", cliBool(v.Historical),
		"selection", cliField(v.Selection),
		"claim_version", cliUint(v.ClaimVersion),
		"record_version", cliUint(v.RecordVersion),
		"current_claim_version", cliUint(v.CurrentClaimVersion),
		"current_record_version", cliUint(v.CurrentRecordVersion),
	}
	if v.ClaimHash != "" {
		pairs = append(pairs, "claim_hash", cliField(v.ClaimHash))
	}
	if v.RequestedClaimVersion != nil {
		pairs = append(pairs, "requested_claim_version", cliUint(*v.RequestedClaimVersion))
	}
	if v.RequestedRecordVersion != nil {
		pairs = append(pairs, "requested_record_version", cliUint(*v.RequestedRecordVersion))
	}
	return cliRecord("fact_version", pairs...)
}

func factDetailHeadRecord(f cliFact, recordVersion *uint64) string {
	evidence := f.EvidenceReadout
	pairs := []string{
		"id", f.ID,
		"kind", f.Kind,
		"withdrawn", f.withdrawnText(),
		"intent", f.IntentID,
		"origin", f.Origin,
		"declared_confidence", f.DeclaredConfidence,
		"confidence_state", f.ConfidenceState,
		"proof", f.Proof,
		"proof_state", f.ProofState,
		"evidence", cliInt(evidence.Evidence),
	}
	if evidence.EvidenceIncomplete {
		pairs = append(pairs,
			"declared_evidence", cliInt(evidence.DeclaredEvidence),
			"evidence_incomplete", "true")
		if evidence.EvidenceNote != "" {
			pairs = append(pairs, "evidence_note", evidence.EvidenceNote)
		}
	}
	pairs = append(pairs,
		"claim_version", cliUint(f.ClaimVersion))
	if recordVersion != nil {
		pairs = append(pairs, "record_version", cliUint(*recordVersion))
	}
	pairs = append(pairs, "title", f.Title)
	return cliRecord("fact", pairs...)
}

func factWithheldRecord(f cliFact) string {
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
		"withdrawn", f.withdrawnText(),
		"withdrawn_at", withdrawnAt,
		"intent", f.IntentID,
		"withheld", "true",
		"withheld_reason", reason,
		"withheld_note", note)
}

func factMetaRecord(f cliFact) string {
	summary := cliLongField(f.Summary)
	summaryTruncated := len([]rune(cliClean(f.Summary))) > cliTextRunes
	observedAt, effectiveAt := "", ""
	if f.ObservedAt != nil {
		observedAt = cliTime(*f.ObservedAt)
	}
	if f.EffectiveAt != nil {
		effectiveAt = cliTime(*f.EffectiveAt)
	}
	tags := make([]string, 0, len(f.Tags))
	for _, tag := range f.Tags {
		tags = append(tags, cliClean(tag))
	}
	row := "type=fact_meta" +
		"\tfact=" + cliField(f.ID) +
		"\tsummary=" + summary +
		"\tsummary_truncated=" + cliBool(summaryTruncated) +
		"\tclaim_form=" + cliField(f.ClaimForm) +
		"\tapplies_to=" + cliField(f.AppliesTo.Label()) +
		"\tentity_ref=" + cliField(f.EntityRef) +
		"\tobserved_at=" + cliField(observedAt) +
		"\teffective_at=" + cliField(effectiveAt) +
		"\tsource_ref=" + cliField(f.SourceRef) +
		"\tseverity=" + cliField(f.Severity)
	if f.SeverityBasis != "" {
		row += "\tseverity_basis=" + cliLongField(f.SeverityBasis)
		if len([]rune(cliClean(f.SeverityBasis))) > cliTextRunes {
			row += "\tseverity_basis_truncated=true"
		}
	}
	row += "\ttags=" + cliField(strings.Join(tags, ","))
	if len(f.Refs) > 0 {
		refsText, refsTruncated := cliRefsText(f.Refs)
		row += "\trefs_count=" + cliInt(len(f.Refs)) + "\trefs=" + cliLongField(refsText)
		if refsTruncated {
			row += "\trefs_truncated=true"
		}
	}
	return row
}

func factEvidenceUnavailableRecord(factID, evidenceID string) string {
	return "type=evidence\tfact=" + cliField(factID) +
		"\tid=" + cliField(evidenceID) +
		"\tunavailable=true"
}

func factEvidenceDetailRecord(factID, evidenceID string, e model.Evidence) string {
	conditions := ""
	if e.Conditions != nil {
		conditions = e.Conditions.Label()
	}
	return "type=evidence" +
		"\tfact=" + cliField(factID) +
		"\tid=" + cliField(evidenceID) +
		"\tname=" + cliField(e.Name) +
		"\tsize=" + strconv.FormatInt(e.Size, 10) +
		"\turi=" + cliLongField(e.URI) +
		"\tdigest=" + cliField(e.Digest) +
		"\tconditions=" + cliField(conditions)
}

func factEvidenceDetailRows(factID string, ids []string, evidenceByID map[string]model.Evidence) []string {
	rows := make([]string, 0, len(ids))
	for _, id := range ids {
		e, ok := evidenceByID[id]
		if !ok {
			rows = append(rows, factEvidenceUnavailableRecord(factID, id))
			continue
		}
		rows = append(rows, factEvidenceDetailRecord(factID, id, e))
	}
	return rows
}

func factEvidenceRowsPartialNotice(factID string, shown, window int) string {
	var text string
	if shown <= 0 {
		text = fmt.Sprintf("本页预算不足以展示本窗口（共 %d 个证据 ID）的证据行；fact_evidence 的 ID 仍完整列出，不是没有证据；要逐条查看原件信息，请在相同 evidence_offset 上用更小的 evidence_limit 重读，或改用 HTTP 读取该事实。", window)
	} else {
		text = fmt.Sprintf("证据行只展示了前 %d 条（本窗口共 %d 个证据 ID）；其余证据 ID 仍列在 fact_evidence 中，但它们的原件元数据行未展示，不是证据不存在或被删；要逐条查看原件信息，请在相同 evidence_offset 上用更小的 evidence_limit 重读，或改用 HTTP 读取该事实。", shown, window)
	}
	return factNoticeRecord(factID, text)
}

func fitFactEvidenceDetailRows(factID string, rows []string, remaining int) (shown []string, partialNotice string, ok bool) {
	if len(rows) == 0 {
		return nil, "", true
	}
	all := 0
	for _, row := range rows {
		all += len(row) + 1
	}
	if all <= remaining {
		return rows, "", true
	}
	for k := len(rows) - 1; k >= 0; k-- {
		notice := factEvidenceRowsPartialNotice(factID, k, len(rows))
		used := len(notice) + 1
		for _, row := range rows[:k] {
			used += len(row) + 1
		}
		if used <= remaining {
			return rows[:k], notice, true
		}
	}
	return nil, "", false
}

func factDetailBody(f cliFact) (string, []string) {
	doc := cliClean(f.Doc)
	ids := make([]string, len(f.EvidenceIDs))
	for i, id := range f.EvidenceIDs {
		ids[i] = cliClean(id)
	}
	return doc, ids
}

func renderFactDetails(out *cliWriter, facts []cliFact, recordVersions map[string]uint64, evidenceByID map[string]model.Evidence, opts factDetailOptions) {
	if len(facts) == 1 {
		if facts[0].Withheld != nil {
			if opts.versionRow != "" {
				out.line(opts.versionRow)
			}
			out.line(factWithheldRecord(facts[0]))
			out.line(factNoticeRecord(facts[0].ID, "该事实当前不可见（withheld）：正文与证据未展示，doc_offset/evidence_offset 不适用；它不是空事实、0 条或不存在，不要据空字段判断内容为空。"))
			return
		}
		rows, _ := planSingleFactDetail(facts[0], recordVersionFor(recordVersions, facts[0].ID), evidenceByID, opts, out.maxBody-out.used)
		for _, row := range rows {
			out.line(row)
		}
		return
	}
	for _, f := range facts {
		renderFactDetailPreview(out, f, recordVersionFor(recordVersions, f.ID))
	}
}

func recordVersionFor(versions map[string]uint64, id string) *uint64 {
	if v, ok := versions[id]; ok {
		return &v
	}
	return nil
}

func renderFactDetailPreview(out *cliWriter, f cliFact, recordVersion *uint64) {
	if f.Withheld != nil {
		out.line(factWithheldRecord(f))
		return
	}
	out.line(factDetailHeadRecord(f, recordVersion))
	out.line(factMetaRecord(f))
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

type factDetailBuild struct {
	fact              cliFact
	head, meta, doc   string
	ev                []string
	includeDoc        bool
	includeEvidence   bool
	evidenceRows      bool
	docStart, evStart int
	docWant, evWant   int
	evBudget, maxBody int
	evidenceByID      map[string]model.Evidence
}

func planSingleFactDetail(f cliFact, recordVersion *uint64, evidenceByID map[string]model.Evidence, opts factDetailOptions, maxBody int) (rows []string, blocked bool) {
	versionRow := opts.versionRow
	prepend := func(rows []string, blocked bool) ([]string, bool) {
		if versionRow == "" {
			return rows, blocked
		}
		out := make([]string, 0, len(rows)+1)
		out = append(out, versionRow)
		out = append(out, rows...)
		return out, blocked
	}
	if versionRow != "" {
		maxBody -= len(versionRow) + 1
		if maxBody < 0 {
			maxBody = 0
		}
	}
	head := factDetailHeadRecord(f, recordVersion)
	meta := factMetaRecord(f)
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

	if len(head)+1+len(meta)+1 > maxBody {
		return prepend([]string{factNoticeRecord(f.ID, "单条事实的元数据本身超过本页预算；拆 ids 无效；可改用 HTTP 读取该事实或读原件。")}, true)
	}

	docRemaining := len(doc) - docStart
	if opts.docLimit > 0 && opts.docLimit < docRemaining {
		docRemaining = opts.docLimit
	}
	docCanBeFull := includeDoc && docRemaining+len(head)+1+len(meta)+1+1200 <= maxBody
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
		in := factDetailBuild{
			fact: f, head: head, meta: meta, doc: doc, ev: ev,
			includeDoc: includeDoc, includeEvidence: includeEvidence,
			evidenceRows: opts.evidenceMode,
			docStart:     docStart, evStart: evStart,
			docWant: opts.docLimit, evWant: opts.evidenceLimit,
			evBudget: evBudget, maxBody: maxBody,
			evidenceByID: evidenceByID,
		}
		if built, isBlocked, ok := buildSingleFactDetail(in); ok {
			return prepend(built, isBlocked)
		}
	}
	fallback := factNoticeRecord(f.ID, "单条事实详情超过本页预算，无法在当前预算内返回字段窗口；拆 ids 无效；可改用 HTTP 读取该事实或读原件，或减少读取字段。")
	if len(head)+1+len(meta)+1+len(fallback)+1 <= maxBody {
		return prepend([]string{head, meta, fallback}, true)
	}
	if len(fallback)+1 <= maxBody {
		return prepend([]string{fallback}, true)
	}
	return prepend(nil, true)
}

func buildSingleFactDetail(in factDetailBuild) (rows []string, blocked, ok bool) {
	f := in.fact
	var evRow string
	var evTotal, evOffset, evReturned int
	var evHasMore, evBlocked bool
	var evDetailRows []string
	evTotal = len(in.ev)
	evOffset = clampInt(in.evStart, 0, evTotal)
	if in.includeEvidence {
		page, hasMore, isBlocked, next := fitFactEvidence(in.ev, in.evStart, in.evWant, in.evBudget, f.ID)
		evReturned = len(page)
		evHasMore = hasMore
		evBlocked = isBlocked
		evRow = factEvidenceRecord(f.ID, evTotal, evOffset, page, hasMore, isBlocked, next)
		if in.evidenceRows {
			evDetailRows = factEvidenceDetailRows(f.ID, page, in.evidenceByID)
		}
	}
	fixed := len(in.head) + 1 + len(in.meta) + 1
	if in.includeEvidence {
		fixed += len(evRow) + 1
	}
	evRowsWanted := 0
	for _, row := range evDetailRows {
		evRowsWanted += len(row) + 1
	}
	budgetForDoc := in.maxBody - fixed
	if in.includeDoc && evRowsWanted > 0 {
		spare := budgetForDoc
		reserve := evRowsWanted + factEvidenceRowsNoticeReserve
		if half := spare / 2; reserve > half {
			reserve = half
		}
		budgetForDoc -= reserve
	}
	if budgetForDoc < 0 {
		budgetForDoc = 0
	}
	if in.includeDoc && len(in.doc) > in.docStart && budgetForDoc == 0 {
		return nil, evBlocked, false
	}
	currentLimit := in.docWant
	if currentLimit <= 0 {
		currentLimit = budgetForDoc
	}
	for attempt := 0; attempt < 12; attempt++ {
		var docRow string
		var docOffset, docReturned int
		var docHasMore bool
		if in.includeDoc {
			offset, window, hasMore, next := fitFactDoc(in.doc, in.docStart, currentLimit)
			docOffset = offset
			docReturned = len(window)
			docHasMore = hasMore
			docRow = factDocRecord(f.ID, len(in.doc), offset, window, hasMore, next)
		}
		notice := factDetailNotice(f.ID, in.includeDoc, len(in.doc), docOffset, docReturned, docHasMore,
			in.includeEvidence, evTotal, evOffset, evReturned, evHasMore, evBlocked)
		baseTotal := len(in.head) + 1 + len(in.meta) + 1
		if in.includeDoc {
			baseTotal += len(docRow) + 1
		}
		if in.includeEvidence {
			baseTotal += len(evRow) + 1
		}
		if notice != "" {
			baseTotal += len(notice) + 1
		}

		remaining := in.maxBody - baseTotal
		shownRows, partialNotice, fits := fitFactEvidenceDetailRows(f.ID, evDetailRows, remaining)
		total := baseTotal
		if fits {
			for _, row := range shownRows {
				total += len(row) + 1
			}
			if partialNotice != "" {
				total += len(partialNotice) + 1
			}
		} else {
			total += len(factEvidenceRowsPartialNotice(f.ID, 0, len(evDetailRows))) + 1
		}
		if fits && total <= in.maxBody {
			out := make([]string, 0, 4+len(shownRows))
			out = append(out, in.head, in.meta)
			if in.includeDoc {
				out = append(out, docRow)
			}
			if in.includeEvidence {
				out = append(out, evRow)
			}
			out = append(out, shownRows...)
			if partialNotice != "" {
				out = append(out, partialNotice)
			}
			if notice != "" {
				out = append(out, notice)
			}
			return out, evBlocked, true
		}
		if !in.includeDoc || !docHasMore || docReturned <= 0 {
			return nil, evBlocked, false
		}
		excess := total - in.maxBody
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
			text := "单条证据 ID 本身超过本页预算，该条无法在本页展示（不是 0 条，也不是不存在）；拆 ids 无效；该条请改用 HTTP 读取该事实或读原件，不要循环重试同一 offset。"
			if later := evTotal - (evOffset + 1); later > 0 {
				text += fmt.Sprintf("其后还有 %d 个证据 ID，可用 evidence_offset=%d 继续读取后续证据。", later, evOffset+1)
			} else {
				text += "其后没有更多证据 ID，没有后续证据可续读。"
			}
			parts = append(parts, text)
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
