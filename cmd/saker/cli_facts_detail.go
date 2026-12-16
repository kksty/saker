package main

// Single-fact detail paging for `saker facts --ids`.
//
// The old detail projection put the whole fact body into one `fact_doc` line
// and clipped it to 400 runes; a single large fact could never be read in full
// through the read-only tool. This file windows the unbounded detail fields
// independently:
//
//   - fact_meta: the metadata a reader needs to judge the claim — summary (up
//     to 400 runes) with its truncation flag, claim form, scope, recorded
//     times, entity/source refs, severity and tags;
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
//
// An explicit evidence window (any --evidence-offset/--evidence-limit) also
// prints one `type=evidence` row per returned evidence id, so the reader can
// follow the claim to the original (name/size/uri/digest/conditions) instead of
// stopping at an opaque id list. Those rows ride on the same page budget: when
// they do not all fit, a notice says how many were shown and how to read the
// rest; they are never silently dropped. The default auto page (no evidence
// flag) keeps the cheaper ids-only window so paging the id list stays small.
//
// One atomic evidence id can still be larger than a whole page. That id is
// "blocked": the fact_evidence row keeps has_more=true and next_offset empty,
// and the notice says the item itself needs HTTP/original, never a loop on the
// same offset, and whether later ids remain at offset+1 or there are none.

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
	// factEvidenceRowsNoticeReserve is kept out of the body window when an
	// explicit evidence window also renders `type=evidence` rows. The page still
	// needs room for the continuation notice and, if the rows are cut, for the
	// partial-rows notice; without this reserve a large body could leave no
	// space to mark the cut and the rows would disappear without a trace.
	factEvidenceRowsNoticeReserve = 1200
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
	// versionRow is the explicit-version selection row (`type=fact_version`)
	// emitted only when the caller passed --claim-version/--record-version.
	// Empty keeps the default current read byte-for-byte unchanged.
	versionRow string
}

// factVersionInfo carries the selection metadata returned by
// GET /api/facts/{id} for an explicit version read.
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

// factVersionRecord renders the explicit version selection. It is separate from
// the `fact` head so a withheld current row still states which version selector
// was used and what the current versions are, without exposing a withheld body.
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

// factDetailHeadRecord is the identity/counts/provenance/title head shared by
// single-id detail and multi-id previews. It is small and always fits.
// claim_version is the assertion version; record_version is the current
// record/row revision from /api/facts/{id}'s top-level version (a different
// counter: title-only edits move record_version without moving claim_version).
// withdrawn/confidence_state/proof_state come from the wire-derived state when
// the read projection carried it, else from the stored fields; proof is the raw
// value (empty means unrecorded, never dynamic). evidence is the registered
// count. When preservation is incomplete, declared_evidence is the size of the
// full declared path set (not a pending count), evidence_incomplete=true, and
// evidence_note states that the unregistered items are not recorded; declared
// paths, refs and the body stay out of the head.
func factDetailHeadRecord(f cliFactState, recordVersion *uint64) string {
	evidence := f.EvidenceReadout()
	pairs := []string{
		"id", f.ID,
		"kind", f.Kind,
		"withdrawn", cliBool(f.Withdrawn()),
		"intent", f.IntentID,
		"origin", f.Origin,
		"declared_confidence", f.DeclaredConfidence,
		"confidence_state", f.ConfidenceState(),
		"proof", f.Proof,
		"proof_state", f.ProofState(),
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

// factWithheldRecord is the session read's placeholder for content this
// session may not see (changed assertion, withdrawn row or missing row). It
// carries only identity and the withholding state; title, summary, body,
// evidence and refs are deliberately absent so the model cannot read an
// empty-looking record as an empty fact. withdrawn prefers the wire-derived
// bit (a factView withheld row has no retracted_at to recompute from) and
// falls back to the stored retraction fields on old wire; withdrawn_at still
// comes only from a real retracted_at and is never synthesized from the bit.
func factWithheldRecord(f cliFactState) string {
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

// factMetaRecord renders `type=fact_meta`: the judgement-relevant metadata that
// is not part of the body or the evidence id list. Summary gets the long-field
// cap (400 runes) and an explicit summary_truncated flag, so a clipped summary
// is never mistaken for the whole claim; an empty observed_at/effective_at
// means the writer recorded none (never "now" and never copied from the other
// clock), applies_to is "kind:value" or empty when no scope was declared, and
// claim_form is the declared form or empty when no form was declared (never
// rewritten to observation at read time).
//
// When the fact carries refs (citations the ledger has no registered original
// for), refs_count and a compact refs=file:...,url:...,artifact:... list are
// appended, with refs_truncated=true when the joined list was clipped to
// cliRefsRunes. A fact without refs keeps the exact previous fields and order.
// Declared/pending paths are never printed here.
//
// cliRecordText always puts its long field last, but the contract prints
// summary right after fact, so this row applies the same cliClean/cliField/
// cliLongField treatment in the contract's field order.
func factMetaRecord(f cliFactState) string {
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
		"\tseverity=" + cliField(f.Severity) +
		"\ttags=" + cliField(strings.Join(tags, ","))
	if len(f.Refs) > 0 {
		refsText, refsTruncated := cliRefsText(f.Refs)
		row += "\trefs_count=" + cliInt(len(f.Refs)) + "\trefs=" + cliLongField(refsText)
		if refsTruncated {
			row += "\trefs_truncated=true"
		}
	}
	return row
}

// factEvidenceUnavailableRecord marks an evidence id that is listed in
// fact_evidence but has no session-visible row (a support-run product the
// session may not read, or a row absent from the response). It keeps the id so
// the reader can see it exists and ask through HTTP, instead of mistaking the
// missing row for "no evidence".
func factEvidenceUnavailableRecord(factID, evidenceID string) string {
	return "type=evidence\tfact=" + cliField(factID) +
		"\tid=" + cliField(evidenceID) +
		"\tunavailable=true"
}

// factEvidenceDetailRecord renders one session-visible evidence row. `uri` is
// the address the reader opens to reach the original, and `.evidence/objects/
// <sha256>` is already 82 runes; clipping it with the 80-rune label cap would
// silently break the hop to the original, so it uses the long-field cap (400
// runes) instead. Every other field is a short label and uses cliField.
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

// factEvidenceDetailRows renders one type=evidence row per id in the window,
// in window order. An id missing from evidenceByID becomes unavailable=true;
// it is never skipped, because the id is still listed in fact_evidence.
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

// factEvidenceRowsPartialNotice explains that only the first `shown` evidence
// rows of the current window are on this page. The remaining ids are still in
// fact_evidence; a smaller evidence_limit (or HTTP) reaches their rows. It
// deliberately avoids an `evidence_offset=` continuation token: the next id is
// not the remedy for cut rows, re-reading this window with a smaller limit is.
func factEvidenceRowsPartialNotice(factID string, shown, window int) string {
	var text string
	if shown <= 0 {
		text = fmt.Sprintf("本页预算不足以展示本窗口（共 %d 个证据 ID）的证据行；fact_evidence 的 ID 仍完整列出，不是没有证据；要逐条查看原件信息，请在相同 evidence_offset 上用更小的 evidence_limit 重读，或改用 HTTP 读取该事实。", window)
	} else {
		text = fmt.Sprintf("证据行只展示了前 %d 条（本窗口共 %d 个证据 ID）；其余证据 ID 仍列在 fact_evidence 中，但它们的原件元数据行未展示，不是证据不存在或被删；要逐条查看原件信息，请在相同 evidence_offset 上用更小的 evidence_limit 重读，或改用 HTTP 读取该事实。", shown, window)
	}
	return factNoticeRecord(factID, text)
}

// fitFactEvidenceDetailRows picks the longest prefix of rows that fits in
// `remaining` bytes together with the partial notice it needs when not all rows
// fit. ok=false means even the zero-row partial notice does not fit; the caller
// then shrinks the body or retries with a smaller evidence window so the cut is
// always marked. It never returns rows the writer would have to drop.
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

// factDetailBody cleans the two unbounded fields once. Offsets are defined on
// this cleaned text, which is exactly the text printed after `doc=` / `ids=`.
func factDetailBody(f cliFactState) (string, []string) {
	doc := cliClean(f.Doc)
	ids := make([]string, len(f.EvidenceIDs))
	for i, id := range f.EvidenceIDs {
		ids[i] = cliClean(id)
	}
	return doc, ids
}

// renderFactDetails replaces the old fixed-clip renderer. One id gets the full
// windowed projection (head + metadata + field windows); several ids get
// bounded previews so every requested id can still be represented in the page
// before the writer drops rows.
//
// evidenceByID maps an evidence id to the session-visible row returned by
// `/facts/{id}`; an id absent from the map means no session-visible row and is
// rendered as unavailable=true in an explicit evidence window. It is keyed by
// evidence id because that is what the evidence window lists; hidden support-run
// rows never appear in it.
func renderFactDetails(out *cliWriter, facts []cliFactState, recordVersions map[string]uint64, evidenceByID map[string]model.Evidence, opts factDetailOptions) {
	if len(facts) == 1 {
		if facts[0].Withheld != nil {
			if opts.versionRow != "" {
				out.line(opts.versionRow)
			}
			out.line(factWithheldRecord(facts[0]))
			out.line(factNoticeRecord(facts[0].ID, "该事实当前不可见（withheld）：正文与证据未展示，doc_offset/evidence_offset 不适用；它不是空事实、0 条或不存在，不要据空字段判断内容为空。"))
			return
		}
		// Plan against what is left of this writer's body budget, so the page
		// (including the evidence rows and their notices) is sized to fit
		// exactly and the writer never has to drop a row. In the CLI path
		// out.used is 0; reading it keeps the planner correct if detail rows
		// are ever appended after other output on the same writer.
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

func renderFactDetailPreview(out *cliWriter, f cliFactState, recordVersion *uint64) {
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

// factDetailBuild is the fixed input for one single-fact detail build attempt.
type factDetailBuild struct {
	fact              cliFactState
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

// planSingleFactDetail builds the complete output for one fact. It returns
// rows that fit maxBody; ok=false means even the minimal representation did not
// fit (practically unreachable with the 16 KiB budget, kept for correctness).
// blocked reports that an atomic evidence id was larger than a page, so the
// notice tells the caller not to loop on the same offset.
func planSingleFactDetail(f cliFactState, recordVersion *uint64, evidenceByID map[string]model.Evidence, opts factDetailOptions, maxBody int) (rows []string, blocked bool) {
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
	// When the body itself needs paging, keep a bounded evidence window and
	// give the remaining page to the body. Otherwise try to fit everything and
	// only shrink the evidence window if the complete attempt overflows.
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

// buildSingleFactDetail fits the evidence window, then sizes the doc window to
// the remaining page budget and shrinks it until all rows (including every
// notice and the optional type=evidence rows) fit. It never splits a UTF-8 rune
// and always advances at least one rune when more body remains.
//
// Rows are emitted in the contract order: fact, fact_meta, fact_doc,
// fact_evidence, type=evidence rows (explicit evidence window only), the
// partial-rows notice if some evidence rows were cut, then the continuation /
// blocked notice.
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
	// When the body and the evidence rows share the page, split the spare
	// budget between them: a large body must not starve the rows the explicit
	// evidence window asked for, and the rows must not hide the body. The extra
	// reserve keeps room for the notices that mark a cut.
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
			// Not even the zero-row partial notice fits; count the notice it
			// needs so the body can shrink (or the next, smaller evidence
			// window can be tried) instead of dropping the evidence rows
			// silently.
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

// factDetailNotice explains how to continue a partial window without implying
// that the unshown content is empty or absent. A blocked atomic evidence id is
// called out as a single-record budget failure; splitting ids cannot help, the
// blocked item itself needs HTTP/original, and the notice says whether later
// evidence ids remain or there are none, so the caller never loops on the same
// offset.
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
// loop on an offset that can never make progress; the notice then points at
// HTTP/original for that item and at offset+1 for any later ids.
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
