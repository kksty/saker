package main

// Tests for the single-fact paging contract of `saker facts --ids`.
//
// Before this contract, the detail body was clipped to 400 runes with no way
// to read the rest, and an over-budget ids read told the model to split the
// ids (useless for one record). These tests read a >16 KiB fact to the last
// byte, page evidence ids independently, and verify a single atomic evidence id
// that cannot fit yields a blocked notice instead of a split-ids suggestion.
//
// Read contract v2 adds three layers pinned below: the `fact_meta` metadata row
// (summary with its 400-rune clip flag, claim form, scope, recorded times,
// refs, severity, tags); `type=evidence` rows inside an explicit evidence
// window (a session-visible row prints its original's name/size/uri/digest/
// conditions, an id without a visible row prints unavailable=true, and cut rows
// are marked by a notice rather than dropped); and the blocked notice's
// next-offset guidance so a blocked id never makes the caller loop.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/retrieval"
)

func cliDetailFixture(t *testing.T, f model.Fact) string {
	t.Helper()
	return cliDetailFixtureWithEvidence(t, f, nil)
}

// cliDetailFixtureWithEvidence serves the shape `/facts/{id}` really returns:
// the fact, its current record version and the session-visible evidence rows.
// The top-level `version` is the record/row revision (a number), not a
// snapshot object; claim_version lives inside the fact row. An evidence id
// in fact.EvidenceIDs with no row here stands for a support-run product the
// session may not read (or a row the response omitted); the CLI must render it
// as unavailable=true instead of pretending the id has no row or skipping it.
func cliDetailFixtureWithEvidence(t *testing.T, f model.Fact, evidence []model.Evidence) string {
	t.Helper()
	b, err := json.Marshal(map[string]any{
		"fact":     f,
		"version":  uint64(7),
		"evidence": evidence,
	})
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func cliDetailFact(id, doc string, evidenceIDs []string) model.Fact {
	return model.Fact{
		ID: id, Kind: "note", IntentID: "in_1", Title: "大事实 " + id,
		Summary: "短摘要", Doc: doc, EvidenceIDs: evidenceIDs,
		DeclaredConfidence: "observed", Origin: "declared", ClaimVersion: 3,
	}
}

type cliDocWindow struct {
	bytes, offset, returned, next int
	hasMore                       bool
	doc                           string
}

func cliDocRow(t *testing.T, out string) cliDocWindow {
	t.Helper()
	line := cliFindLine(t, out, "type=fact_doc")
	parseInt := func(key string) int {
		raw := cliFieldValue(line, key)
		n, err := strconv.Atoi(raw)
		if err != nil {
			t.Fatalf("%s=%q in %q: %v", key, raw, line, err)
		}
		return n
	}
	next := 0
	if raw := cliFieldValue(line, "next_offset"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil {
			t.Fatalf("next_offset=%q in %q: %v", raw, line, err)
		}
		next = n
	}
	return cliDocWindow{
		bytes:    parseInt("bytes"),
		offset:   parseInt("offset"),
		returned: parseInt("returned"),
		next:     next,
		hasMore:  cliFieldValue(line, "has_more") == "true",
		doc:      cliFieldValue(line, "doc"),
	}
}

type cliEvidenceWindow struct {
	count, offset, returned, next int
	hasMore, blocked              bool
	ids                           []string
}

func cliEvidenceRow(t *testing.T, out string) cliEvidenceWindow {
	t.Helper()
	line := cliFindLine(t, out, "type=fact_evidence")
	parseInt := func(key string) int {
		raw := cliFieldValue(line, key)
		n, err := strconv.Atoi(raw)
		if err != nil {
			t.Fatalf("%s=%q in %q: %v", key, raw, line, err)
		}
		return n
	}
	next := 0
	if raw := cliFieldValue(line, "next_offset"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil {
			t.Fatalf("next_offset=%q in %q: %v", raw, line, err)
		}
		next = n
	}
	ids := []string{}
	if raw := cliFieldValue(line, "ids"); raw != "" {
		ids = strings.Split(raw, ",")
	}
	return cliEvidenceWindow{
		count:    parseInt("count"),
		offset:   parseInt("offset"),
		returned: parseInt("returned"),
		next:     next,
		hasMore:  cliFieldValue(line, "has_more") == "true",
		blocked:  cliFieldValue(line, "blocked") == "true",
		ids:      ids,
	}
}

// cliEvidenceLines collects the `type=evidence` rows of an explicit evidence
// window in output order. `type=fact_evidence` is a different row and is not
// matched by the tab-terminated prefix.
func cliEvidenceLines(out string) []string {
	var rows []string
	for _, line := range cliLines(out) {
		if strings.HasPrefix(line, "type=evidence\t") {
			rows = append(rows, line)
		}
	}
	return rows
}

func cliNoticeLines(out string) []string {
	var rows []string
	for _, line := range cliLines(out) {
		if strings.HasPrefix(line, "type=notice\t") {
			rows = append(rows, line)
		}
	}
	return rows
}

func cliLargeDetailDoc() string {
	var b strings.Builder
	b.WriteString("DOC-START\n")
	for i := 0; i < 1400; i++ {
		fmt.Fprintf(&b, "行%04d-ABCDEFGHIJKLMNOPQRSTUVWXYZ-\n", i)
		if i == 699 {
			b.WriteString("DOC-MIDDLE\n")
		}
	}
	b.WriteString("DOC-END\n")
	return b.String()
}

func TestCLIFactsDetailPagesLargeBodyToEnd(t *testing.T) {
	raw := cliLargeDetailDoc()
	want := cliClean(raw)
	if len(want) <= cliMaxBytes {
		t.Fatalf("fixture body = %d bytes, want larger than one page (%d)", len(want), cliMaxBytes)
	}
	f := cliDetailFact("f_big", raw, []string{"e_1", "e_2"})
	_, srv := newCLITestServer(t, map[string]string{cliTestPath("/facts/f_big"): cliDetailFixture(t, f)})

	out, errOut, code := runCLITest(t, srv, "facts", "--ids", "f_big")
	if code != 0 {
		t.Fatalf("exit = %d, stderr = %s", code, errOut)
	}
	cliAssertTrailer(t, out, false, "")
	cliAssertModelReadable(t, out)
	if len(out) > cliMaxBytes {
		t.Fatalf("first page = %d bytes, want <= %d", len(out), cliMaxBytes)
	}
	first := cliDocRow(t, out)
	if first.bytes != len(want) || first.offset != 0 || first.returned <= 0 || !first.hasMore || first.next != first.returned {
		t.Fatalf("first doc window = %+v, want total=%d offset=0 has_more=true next=returned", first, len(want))
	}
	if !strings.Contains(out, "type=notice") || !strings.Contains(out, "doc_offset=") {
		t.Fatalf("first page has no continuation notice:\n%s", out)
	}
	if strings.Contains(out, "拆成更小") {
		t.Fatalf("single-id detail must not suggest splitting ids:\n%s", out)
	}
	if !strings.Contains(out, "type=fact_evidence") {
		t.Fatalf("default single-id read should include the evidence window:\n%s", out)
	}
	if !strings.Contains(out, "type=fact\tid=f_big") || !strings.Contains(out, "title=大事实 f_big") {
		t.Fatalf("first page lost the fact metadata:\n%s", out)
	}
	if !strings.Contains(out, "type=fact_meta\tfact=f_big\t") {
		t.Fatalf("first page lost the fact_meta row:\n%s", out)
	}
	if rows := cliEvidenceLines(out); len(rows) != 0 {
		t.Fatalf("default auto page must keep evidence ids only, got %d type=evidence row(s):\n%s", len(rows), out)
	}

	got := first.doc
	offset := first.next
	pages := 1
	for {
		if pages > 20 {
			t.Fatal("doc paging did not terminate")
		}
		if offset <= 0 || offset > len(want) {
			t.Fatalf("page %d next offset = %d, want within (0,%d]", pages, offset, len(want))
		}
		out, errOut, code = runCLITest(t, srv, "facts", "--ids", "f_big", "--doc-offset", strconv.Itoa(offset))
		if code != 0 {
			t.Fatalf("page %d exit = %d, stderr = %s", pages+1, code, errOut)
		}
		cliAssertTrailer(t, out, false, "")
		cliAssertModelReadable(t, out)
		if len(out) > cliMaxBytes {
			t.Fatalf("page %d = %d bytes, want <= %d", pages+1, len(out), cliMaxBytes)
		}
		if strings.Contains(out, "type=fact_evidence") {
			t.Fatalf("doc continuation should be doc-only:\n%s", out)
		}
		window := cliDocRow(t, out)
		if window.offset != offset {
			t.Fatalf("page %d offset = %d, want %d", pages+1, window.offset, offset)
		}
		if window.returned <= 0 {
			t.Fatalf("page %d returned no bytes while has_more=%t next=%d", pages+1, window.hasMore, window.next)
		}
		got += window.doc
		pages++
		if !window.hasMore {
			if window.next != 0 {
				t.Fatalf("last page next_offset = %d, want empty", window.next)
			}
			if strings.Contains(out, "type=notice") {
				t.Fatalf("complete last page still carries a continuation notice:\n%s", out)
			}
			break
		}
		if window.next <= offset {
			t.Fatalf("page %d did not advance: offset=%d next=%d", pages, offset, window.next)
		}
		offset = window.next
	}
	if pages < 2 {
		t.Fatalf("read a %d-byte body in %d page(s), want paging", len(want), pages)
	}
	if got != want {
		t.Fatalf("reassembled body = %d bytes, want %d (match=%t)", len(got), len(want), got == want)
	}
	for _, marker := range []string{"DOC-START", "DOC-MIDDLE", "DOC-END"} {
		if !strings.Contains(got, marker) {
			t.Fatalf("reassembled body missing %q", marker)
		}
	}
}

func TestCLIFactsDetailPagesEvidenceIDs(t *testing.T) {
	evidence := make([]string, 2200)
	for i := range evidence {
		evidence[i] = fmt.Sprintf("evidence-%04d", i)
	}
	f := cliDetailFact("f_ev", "短正文", evidence)
	_, srv := newCLITestServer(t, map[string]string{cliTestPath("/facts/f_ev"): cliDetailFixture(t, f)})

	out, errOut, code := runCLITest(t, srv, "facts", "--ids", "f_ev")
	if code != 0 {
		t.Fatalf("exit = %d, stderr = %s", code, errOut)
	}
	cliAssertTrailer(t, out, false, "")
	cliAssertModelReadable(t, out)
	if len(out) > cliMaxBytes {
		t.Fatalf("first page = %d bytes, want <= %d", len(out), cliMaxBytes)
	}
	if rows := cliEvidenceLines(out); len(rows) != 0 {
		t.Fatalf("default auto page must keep evidence ids only, got %d type=evidence row(s):\n%s", len(rows), out)
	}
	doc := cliDocRow(t, out)
	if doc.hasMore || doc.doc != "短正文" {
		t.Fatalf("short doc should be complete: %+v", doc)
	}
	first := cliEvidenceRow(t, out)
	if first.count != len(evidence) || first.offset != 0 || first.returned <= 0 || !first.hasMore || first.next != first.returned {
		t.Fatalf("first evidence window = %+v", first)
	}
	if !strings.Contains(out, "evidence_offset=") {
		t.Fatalf("first evidence page has no continuation notice:\n%s", out)
	}

	got := append([]string(nil), first.ids...)
	offset := first.next
	pages := 1
	for {
		if pages > 20 {
			t.Fatal("evidence paging did not terminate")
		}
		out, errOut, code = runCLITest(t, srv, "facts", "--ids", "f_ev", "--evidence-offset", strconv.Itoa(offset))
		if code != 0 {
			t.Fatalf("page %d exit = %d, stderr = %s", pages+1, code, errOut)
		}
		cliAssertTrailer(t, out, false, "")
		cliAssertModelReadable(t, out)
		if len(out) > cliMaxBytes {
			t.Fatalf("page %d = %d bytes, want <= %d", pages+1, len(out), cliMaxBytes)
		}
		if strings.Contains(out, "type=fact_doc") {
			t.Fatalf("evidence continuation should be evidence-only:\n%s", out)
		}
		window := cliEvidenceRow(t, out)
		if window.offset != offset {
			t.Fatalf("page %d offset = %d, want %d", pages+1, window.offset, offset)
		}
		if window.returned <= 0 {
			t.Fatalf("page %d returned no ids while has_more=%t next=%d", pages+1, window.hasMore, window.next)
		}
		got = append(got, window.ids...)
		pages++
		if !window.hasMore {
			if window.next != 0 {
				t.Fatalf("last evidence page next_offset = %d, want empty", window.next)
			}
			// The last page can carry the explicit-window partial-rows notice
			// (only the first K type=evidence rows fit); it must not carry a
			// fact_evidence continuation notice or the cross-version warning.
			if strings.Contains(out, "用 evidence_offset=") || strings.Contains(out, "不拼接跨版本窗口") {
				t.Fatalf("complete last evidence page still carries a continuation notice:\n%s", out)
			}
			break
		}
		if window.next <= offset {
			t.Fatalf("evidence page %d did not advance: offset=%d next=%d", pages, offset, window.next)
		}
		offset = window.next
	}
	if pages < 2 {
		t.Fatalf("read %d evidence ids in %d page(s), want paging", len(evidence), pages)
	}
	if strings.Join(got, ",") != strings.Join(evidence, ",") {
		t.Fatalf("reassembled evidence = %d ids, want %d", len(got), len(evidence))
	}
}

func TestCLIFactsDetailPagesBothFields(t *testing.T) {
	raw := strings.Repeat("双字段正文-ABCDEFGHIJ-", 1400)
	evidence := make([]string, 1500)
	for i := range evidence {
		evidence[i] = fmt.Sprintf("evidence-%04d", i)
	}
	f := cliDetailFact("f_both", raw, evidence)
	_, srv := newCLITestServer(t, map[string]string{cliTestPath("/facts/f_both"): cliDetailFixture(t, f)})

	out, errOut, code := runCLITest(t, srv, "facts", "--ids", "f_both")
	if code != 0 {
		t.Fatalf("exit = %d, stderr = %s", code, errOut)
	}
	cliAssertTrailer(t, out, false, "")
	cliAssertModelReadable(t, out)
	if len(out) > cliMaxBytes {
		t.Fatalf("first page = %d bytes, want <= %d", len(out), cliMaxBytes)
	}
	if rows := cliEvidenceLines(out); len(rows) != 0 {
		t.Fatalf("default auto page must keep evidence ids only, got %d type=evidence row(s):\n%s", len(rows), out)
	}
	doc := cliDocRow(t, out)
	ev := cliEvidenceRow(t, out)
	if !doc.hasMore || !ev.hasMore {
		t.Fatalf("both fields should be partial: doc=%+v ev=%+v", doc, ev)
	}
	if !strings.Contains(out, "doc_offset=") || !strings.Contains(out, "evidence_offset=") {
		t.Fatalf("notice should cover both fields:\n%s", out)
	}

	// A doc continuation omits the evidence row, so a huge evidence window
	// cannot starve body paging (and the reverse).
	next := strconv.Itoa(doc.next)
	out, errOut, code = runCLITest(t, srv, "facts", "--ids", "f_both", "--doc-offset", next)
	if code != 0 {
		t.Fatalf("doc continuation exit = %d, stderr = %s", code, errOut)
	}
	if strings.Contains(out, "type=fact_evidence") {
		t.Fatalf("doc continuation should be doc-only:\n%s", out)
	}
	if !cliDocRow(t, out).hasMore && cliDocRow(t, out).returned == 0 {
		t.Fatalf("doc continuation returned nothing:\n%s", out)
	}
	out, errOut, code = runCLITest(t, srv, "facts", "--ids", "f_both", "--evidence-offset", strconv.Itoa(ev.next))
	if code != 0 {
		t.Fatalf("evidence continuation exit = %d, stderr = %s", code, errOut)
	}
	if strings.Contains(out, "type=fact_doc") {
		t.Fatalf("evidence continuation should be evidence-only:\n%s", out)
	}
	if cliEvidenceRow(t, out).offset != ev.next {
		t.Fatalf("evidence continuation offset = %d, want %d", cliEvidenceRow(t, out).offset, ev.next)
	}
	// The explicit evidence window renders one type=evidence row per id in its
	// window; the fixture has no visible rows, so they are unavailable=true
	// rather than omitted.
	if rows := cliEvidenceLines(out); len(rows) == 0 {
		t.Fatalf("explicit evidence window rendered no type=evidence rows:\n%s", out)
	} else if cliFieldValue(rows[0], "unavailable") != "true" {
		t.Fatalf("row without a session-visible evidence record should be unavailable=true: %s", rows[0])
	}
}

func TestCLIFactsDetailMultiIDReturnsBoundedPreviews(t *testing.T) {
	bigDoc := strings.Repeat("多id预览-ABCDEFGHIJ-", 1500)
	bigEvidence := make([]string, 60)
	for i := range bigEvidence {
		bigEvidence[i] = fmt.Sprintf("evidence-%04d", i)
	}
	big := cliDetailFact("f_big", bigDoc, bigEvidence)
	small := cliDetailFact("f_small", "小正文", []string{"e_1"})
	routes := map[string]string{
		cliTestPath("/facts/f_big"):   cliDetailFixture(t, big),
		cliTestPath("/facts/f_small"): cliDetailFixture(t, small),
	}
	_, srv := newCLITestServer(t, routes)

	out, errOut, code := runCLITest(t, srv, "facts", "--ids", "f_big,f_small")
	if code != 0 {
		t.Fatalf("exit = %d, stderr = %s", code, errOut)
	}
	cliAssertTrailer(t, out, false, "")
	cliAssertModelReadable(t, out)
	if len(out) > cliMaxBytes {
		t.Fatalf("multi-id output = %d bytes, want <= %d", len(out), cliMaxBytes)
	}
	if !strings.Contains(out, "type=fact\tid=f_big") || !strings.Contains(out, "type=fact\tid=f_small") {
		t.Fatalf("multi-id output lost a fact head:\n%s", out)
	}
	// Each requested fact carries its metadata row; a multi-id preview never
	// renders evidence rows (the evidence flags are single-id only).
	if strings.Count(out, "type=fact_meta\t") != 2 {
		t.Fatalf("multi-id output should carry one fact_meta row per fact:\n%s", out)
	}
	if !strings.Contains(out, "type=fact_meta\tfact=f_big") || !strings.Contains(out, "type=fact_meta\tfact=f_small") {
		t.Fatalf("multi-id output lost a fact_meta row:\n%s", out)
	}
	if strings.Index(out, "type=fact_meta\tfact=f_big") > strings.Index(out, "type=fact_doc\tfact=f_big") {
		t.Fatalf("fact_meta should come before the body window:\n%s", out)
	}
	if rows := cliEvidenceLines(out); len(rows) != 0 {
		t.Fatalf("multi-id preview rendered %d type=evidence row(s):\n%s", len(rows), out)
	}
	if strings.Contains(out, "type=notice") {
		t.Fatalf("multi-id previews should not pretend a single record is over budget:\n%s", out)
	}
	// The first doc row belongs to f_big and must be a bounded preview that
	// points at the true next byte; the second is complete.
	lines := cliLines(out)
	var docRows []string
	for _, line := range lines {
		if strings.HasPrefix(line, "type=fact_doc") {
			docRows = append(docRows, line)
		}
	}
	if len(docRows) != 2 {
		t.Fatalf("doc rows = %d, want 2:\n%s", len(docRows), out)
	}
	first := cliDocRow(t, docRows[0]+"\n")
	second := cliDocRow(t, docRows[1]+"\n")
	if !first.hasMore || first.next != first.returned || first.returned >= len(cliClean(bigDoc)) {
		t.Fatalf("f_big preview = %+v, want partial next=returned", first)
	}
	if second.hasMore {
		t.Fatalf("f_small preview = %+v, want complete", second)
	}
	ev := cliEvidenceRow(t, out)
	if !ev.hasMore || ev.next != ev.returned {
		t.Fatalf("f_big evidence preview = %+v, want partial next=returned", ev)
	}
	// Reading the preview alone is not the full record; a single-id request
	// still reports the true total and pages forward.
	single, errOut, code := runCLITest(t, srv, "facts", "--ids", "f_big")
	if code != 0 {
		t.Fatalf("single id exit = %d, stderr = %s", code, errOut)
	}
	if got := cliDocRow(t, single); got.bytes != len(cliClean(bigDoc)) || !got.hasMore {
		t.Fatalf("single-id doc = %+v", got)
	}
}

func TestCLIFactsDetailBlockedAtomicEvidenceID(t *testing.T) {
	hugeID := "evidence-" + strings.Repeat("x", 20000)
	f := cliDetailFact("f_blocked", "正文仍可读", []string{hugeID})
	_, srv := newCLITestServer(t, map[string]string{cliTestPath("/facts/f_blocked"): cliDetailFixture(t, f)})

	out, errOut, code := runCLITest(t, srv, "facts", "--ids", "f_blocked")
	if code != 0 {
		t.Fatalf("exit = %d, stderr = %s", code, errOut)
	}
	// The page itself is complete: no display cut, no server cursor. The
	// evidence row says it is blocked, and the notice says splitting ids cannot
	// help. It must not advertise a next offset that would loop.
	cliAssertTrailer(t, out, false, "")
	if len(out) > cliMaxBytes {
		t.Fatalf("output = %d bytes, want <= %d", len(out), cliMaxBytes)
	}
	ev := cliEvidenceRow(t, out)
	if !ev.blocked || ev.returned != 0 || !ev.hasMore || ev.next != 0 {
		t.Fatalf("blocked evidence row = %+v, want blocked=true returned=0 has_more=true next=0", ev)
	}
	// The blocked notice says the item itself cannot be shown here, sends the
	// reader to HTTP/original instead of looping, and (because this is the only
	// and last id) says explicitly that no later evidence id remains.
	for _, want := range []string{
		"单条证据 ID 本身超过本页预算", "该条无法在本页展示", "不是 0 条，也不是不存在",
		"拆 ids 无效", "改用 HTTP 读取该事实或读原件", "不要循环重试同一 offset",
		"其后没有更多证据 ID", "没有后续证据可续读",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("blocked notice missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "其后还有") {
		t.Fatalf("blocked notice invented later evidence for the last id:\n%s", out)
	}
	if rows := cliEvidenceLines(out); len(rows) != 0 {
		t.Fatalf("blocked evidence window rendered %d type=evidence row(s):\n%s", len(rows), out)
	}
	if strings.Contains(out, "拆成更小") || strings.Contains(out, "把 ids 拆") {
		t.Fatalf("single-record overflow still suggests splitting ids:\n%s", out)
	}
	// The body is still readable; a blocked evidence id does not hide other
	// fields or turn the fact into 0/absent.
	if doc := cliDocRow(t, out); doc.doc != "正文仍可读" || doc.hasMore {
		t.Fatalf("doc row = %+v, want complete body", doc)
	}
}

// A fact with no body at all and only one evidence field that cannot fit is
// the exact "single record + one field still over budget" boundary: there is
// nothing to reduce by splitting ids or dropping other fields.
func TestCLIFactsDetailBlockedSingleFieldOnly(t *testing.T) {
	hugeID := "evidence-" + strings.Repeat("y", 20000)
	f := cliDetailFact("f_only", "", []string{hugeID})
	_, srv := newCLITestServer(t, map[string]string{cliTestPath("/facts/f_only"): cliDetailFixture(t, f)})

	out, errOut, code := runCLITest(t, srv, "facts", "--ids", "f_only", "--evidence-offset", "0")
	if code != 0 {
		t.Fatalf("exit = %d, stderr = %s", code, errOut)
	}
	cliAssertTrailer(t, out, false, "")
	if len(out) > cliMaxBytes {
		t.Fatalf("output = %d bytes, want <= %d", len(out), cliMaxBytes)
	}
	if strings.Contains(out, "type=fact_doc") {
		t.Fatalf("evidence-only request should not include a doc row:\n%s", out)
	}
	ev := cliEvidenceRow(t, out)
	if !ev.blocked || ev.returned != 0 || !ev.hasMore || ev.next != 0 {
		t.Fatalf("blocked single-field row = %+v", ev)
	}
	for _, want := range []string{
		"单条证据 ID 本身超过本页预算", "该条无法在本页展示", "拆 ids 无效",
		"改用 HTTP 读取该事实或读原件", "不要循环重试同一 offset", "其后没有更多证据 ID",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("single-field overflow notice missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "拆成更小") || strings.Contains(out, "把 ids 拆") {
		t.Fatalf("single-field overflow still suggests splitting ids:\n%s", out)
	}
	if !strings.Contains(out, "type=fact\tid=f_only") {
		t.Fatalf("single-field overflow lost the fact identity:\n%s", out)
	}
}

func TestCLIFactsDetailUTF8OffsetsAndEnd(t *testing.T) {
	f := cliDetailFact("f_utf8", "甲乙丙丁戊己庚辛壬癸", nil)
	_, srv := newCLITestServer(t, map[string]string{cliTestPath("/facts/f_utf8"): cliDetailFixture(t, f)})

	// Offset 2 is in the middle of "甲" (3 bytes); the CLI aligns forward to
	// the next rune start and reports the effective offset. Limit 4 bytes would
	// split "丙"; it returns the complete rune "乙" instead.
	out, errOut, code := runCLITest(t, srv, "facts", "--ids", "f_utf8", "--doc-offset", "2", "--doc-limit", "4")
	if code != 0 {
		t.Fatalf("exit = %d, stderr = %s", code, errOut)
	}
	cliAssertTrailer(t, out, false, "")
	if !utf8.ValidString(out) {
		t.Fatalf("output is not valid UTF-8: %q", out)
	}
	doc := cliDocRow(t, out)
	if doc.offset != 3 || doc.doc != "乙" || doc.returned != len("乙") || doc.next != 6 || !doc.hasMore {
		t.Fatalf("runed window = %+v, want offset=3 doc=乙 next=6", doc)
	}
	if !strings.Contains(out, "doc_offset=6") {
		t.Fatalf("notice does not point at the rune boundary:\n%s", out)
	}

	out, errOut, code = runCLITest(t, srv, "facts", "--ids", "f_utf8", "--doc-offset", "0", "--doc-limit", "4")
	if code != 0 {
		t.Fatalf("short limit exit = %d, stderr = %s", code, errOut)
	}
	doc = cliDocRow(t, out)
	if doc.doc != "甲" || doc.returned != len("甲") || doc.next != 3 || !doc.hasMore {
		t.Fatalf("short-limit window = %+v, want one full rune", doc)
	}

	// An offset at/past the end is an honest empty window, not "fact missing"
	// or a 0-byte fact.
	out, errOut, code = runCLITest(t, srv, "facts", "--ids", "f_utf8", "--doc-offset", "999")
	if code != 0 {
		t.Fatalf("end offset exit = %d, stderr = %s", code, errOut)
	}
	cliAssertTrailer(t, out, false, "")
	doc = cliDocRow(t, out)
	if doc.offset != len(cliClean(f.Doc)) || doc.returned != 0 || doc.hasMore || doc.next != 0 || doc.bytes != len(cliClean(f.Doc)) {
		t.Fatalf("end window = %+v, want empty at end with total=%d", doc, len(cliClean(f.Doc)))
	}
	if strings.Contains(out, "type=notice") {
		t.Fatalf("end offset should not carry a continuation notice:\n%s", out)
	}
	if !strings.Contains(out, "type=fact\tid=f_utf8") {
		t.Fatalf("end offset lost the fact identity:\n%s", out)
	}
}

func TestCLIFactsDetailPagingFlagsNeedOneID(t *testing.T) {
	ts, srv := newCLITestServer(t, cliFullRoutes(t))
	for _, args := range [][]string{
		{"facts", "--ids", "f_1", "--doc-offset", "-1"},
		{"facts", "--ids", "f_1", "--doc-limit", "-1"},
		{"facts", "--ids", "f_1", "--evidence-offset", "-1"},
		{"facts", "--ids", "f_1", "--evidence-limit", "-1"},
		{"facts", "--doc-offset", "0"},
		{"facts", "--evidence-limit", "5"},
		{"facts", "--ids", "f_1,f_2", "--doc-offset", "0"},
		{"facts", "--ids", "f_1,f_2", "--evidence-limit", "5"},
	} {
		_, errOut, code := runCLITest(t, srv, args...)
		if code != 2 || !strings.Contains(errOut, "error=invalid_args") {
			t.Fatalf("%v: code=%d stderr=%q", args, code, errOut)
		}
	}
	if requests := ts.snapshot(); len(requests) != 0 {
		t.Fatalf("invalid paging flags still made %d request(s): %+v", len(requests), requests)
	}
}

func TestCLIFactsDetailLimitCapsWindow(t *testing.T) {
	f := cliDetailFact("f_cap", strings.Repeat("abcdefghij", 100), []string{"e_1", "e_2"})
	_, srv := newCLITestServer(t, map[string]string{cliTestPath("/facts/f_cap"): cliDetailFixture(t, f)})
	out, errOut, code := runCLITest(t, srv, "facts", "--ids", "f_cap", "--doc-offset", "10", "--doc-limit", "25")
	if code != 0 {
		t.Fatalf("exit = %d, stderr = %s", code, errOut)
	}
	doc := cliDocRow(t, out)
	if doc.offset != 10 || doc.returned != 25 || doc.next != 35 || !doc.hasMore || doc.doc != strings.Repeat("abcdefghij", 100)[10:35] {
		t.Fatalf("limited window = %+v", doc)
	}
	if strings.Contains(out, "type=fact_evidence") {
		t.Fatalf("doc window request should be doc-only:\n%s", out)
	}
}

func cliWithheldFact(id, reason, note string) model.Fact {
	return model.Fact{
		ID: id, Kind: "vuln", IntentID: "in_1",
		Title: "OLD-TITLE", Summary: "OLD-SUMMARY", Doc: "OLD-DOC",
		EvidenceIDs: []string{"e_old"},
		Withheld:    &model.FactWithheld{Reason: reason, Note: note},
	}
}

// A session read withholds changed/withdrawn/missing content. The CLI must
// carry that placeholder instead of printing an empty-looking fact, which the
// model could mistake for a real empty body or a missing record. The old
// content must not leak through either the list or the detail path.
func TestCLIFactsWithheldStaysVisibleAsPlaceholder(t *testing.T) {
	withheld := cliWithheldFact("f_hidden", model.WithheldAssertionChanged, "本次读取未展示正文：该记录已有更新断言")
	normal := cliDetailFact("f_ok", "正常正文", []string{"e_1"})
	page := retrieval.FactPage{
		Facts:    []model.Fact{withheld, normal},
		PageInfo: retrieval.PageInfo{Total: 2},
	}
	pageJSON, err := json.Marshal(page)
	if err != nil {
		t.Fatal(err)
	}
	_, srv := newCLITestServer(t, map[string]string{
		cliTestPath("/facts"):          string(pageJSON),
		cliTestPath("/facts/f_hidden"): cliDetailFixture(t, withheld),
		cliTestPath("/facts/f_ok"):     cliDetailFixture(t, normal),
	})

	out, errOut, code := runCLITest(t, srv, "facts", "--limit", "10")
	if code != 0 {
		t.Fatalf("list exit = %d, stderr = %s", code, errOut)
	}
	cliAssertTrailer(t, out, false, "")
	cliAssertModelReadable(t, out)
	hidden := cliFindLine(t, out, "type=fact\tid=f_hidden")
	for _, want := range []string{
		"withheld=true", "withheld_reason=assertion_changed", "withheld_note=本次读取未展示正文",
		"kind=vuln", "withdrawn=false", "intent=in_1",
	} {
		if !strings.Contains(hidden, want) {
			t.Fatalf("withheld list row missing %q: %s", want, hidden)
		}
	}
	for _, leaked := range []string{"OLD-TITLE", "OLD-SUMMARY", "OLD-DOC", "e_old"} {
		if strings.Contains(hidden, leaked) {
			t.Fatalf("withheld list row leaked %q: %s", leaked, hidden)
		}
	}
	if !strings.Contains(out, "type=fact\tid=f_ok") || !strings.Contains(out, "title=大事实 f_ok") {
		t.Fatalf("normal row disappeared next to a withheld row:\n%s", out)
	}

	// Detail: metadata + withheld state only, no doc/evidence rows and no
	// next_offset that would invite paging non-existent content.
	out, errOut, code = runCLITest(t, srv, "facts", "--ids", "f_hidden")
	if code != 0 {
		t.Fatalf("detail exit = %d, stderr = %s", code, errOut)
	}
	cliAssertTrailer(t, out, false, "")
	cliAssertModelReadable(t, out)
	// A withheld row keeps the existing placeholder shape: no fact_meta, no
	// body/evidence windows and no type=evidence rows, because the content
	// fields it would print were cleared by the session projection.
	if strings.Contains(out, "type=fact_meta") || strings.Contains(out, "type=fact_doc") || strings.Contains(out, "type=fact_evidence") || strings.Contains(out, "type=evidence\t") {
		t.Fatalf("withheld detail rendered content rows:\n%s", out)
	}
	for _, leaked := range []string{"OLD-TITLE", "OLD-SUMMARY", "OLD-DOC", "e_old"} {
		if strings.Contains(out, leaked) {
			t.Fatalf("withheld detail leaked %q:\n%s", leaked, out)
		}
	}
	for _, absent := range []string{"record_version", "claim_version"} {
		if strings.Contains(out, absent) {
			t.Fatalf("withheld detail leaked %s:\n%s", absent, out)
		}
	}
	if !strings.Contains(out, "type=notice") || !strings.Contains(out, "withheld") || !strings.Contains(out, "不是空事实") {
		t.Fatalf("withheld detail has no placeholder notice:\n%s", out)
	}
	// Field flags cannot turn withheld content into a page.
	out, errOut, code = runCLITest(t, srv, "facts", "--ids", "f_hidden", "--doc-offset", "0")
	if code != 0 {
		t.Fatalf("withheld paging exit = %d, stderr = %s", code, errOut)
	}
	if strings.Contains(out, "type=fact_doc") || strings.Contains(out, "next_offset=") {
		t.Fatalf("withheld detail offered a doc window:\n%s", out)
	}
	if strings.Contains(out, "type=fact_meta") || strings.Contains(out, "type=evidence\t") {
		t.Fatalf("withheld detail exposed metadata rows:\n%s", out)
	}

	// A withheld row mixed with normal rows in the multi-id preview path also
	// stays a placeholder rather than becoming empty metadata/content.
	out, errOut, code = runCLITest(t, srv, "facts", "--ids", "f_hidden,f_ok")
	if code != 0 {
		t.Fatalf("multi-id exit = %d, stderr = %s", code, errOut)
	}
	if !strings.Contains(out, "type=fact\tid=f_hidden\tkind=vuln") || strings.Contains(out, "type=fact_doc\tfact=f_hidden") {
		t.Fatalf("withheld preview row is wrong:\n%s", out)
	}
}

// The two counters must stay visibly separate on the ids head: claim_version is
// the assertion version, record_version is the current record/row revision from
// /api/facts/{id}'s top-level version. They are routinely different numbers
// (e.g. a title-only edit moves record_version without moving claim_version).
func TestCLIFactsDetailHeadSeparatesClaimAndRecordVersions(t *testing.T) {
	f := cliDetailFact("f_versions", "两个版本", []string{"e_1"})
	f.ClaimVersion = 3
	_, srv := newCLITestServer(t, map[string]string{
		cliTestPath("/facts/f_versions"): cliDetailFixture(t, f),
	})
	out, errOut, code := runCLITest(t, srv, "facts", "--ids", "f_versions")
	if code != 0 {
		t.Fatalf("exit = %d, stderr = %s", code, errOut)
	}
	head := cliFindLine(t, out, "type=fact\tid=f_versions")
	if got := cliFieldValue(head, "claim_version"); got != "3" {
		t.Fatalf("claim_version = %q, want 3: %q", got, head)
	}
	if got := cliFieldValue(head, "record_version"); got != "7" {
		t.Fatalf("record_version = %q, want 7: %q", got, head)
	}
	// A withheld row must not expose either version counter.
	withheld := cliWithheldFact("f_versions_hidden", model.WithheldWithdrawn, "本次读取未展示正文：该记录已撤回")
	_, srv = newCLITestServer(t, map[string]string{
		cliTestPath("/facts/f_versions_hidden"): cliDetailFixture(t, withheld),
	})
	out, errOut, code = runCLITest(t, srv, "facts", "--ids", "f_versions_hidden")
	if code != 0 {
		t.Fatalf("withheld exit = %d, stderr = %s", code, errOut)
	}
	for _, absent := range []string{"record_version", "claim_version"} {
		if strings.Contains(out, absent) {
			t.Fatalf("withheld head leaked %s:\n%s", absent, out)
		}
	}
}

// The detail head is the same record in single-id and multi-id reads. A fact
// whose declared set is not confirmed fully registered keeps evidence=2,
// declared_evidence=3 (the whole declared set, not a pending count) and
// evidence_incomplete=true; a settled fact omits those fields. Only counts and
// the uncertainty note are printed: the declared paths stay out of the head and
// fact_meta.
func TestCLIFactsDetailDeclaredEvidenceHead(t *testing.T) {
	pending := map[string]any{
		"id": "f_pending", "kind": "note", "intent_id": "in_1", "title": "大事实 f_pending",
		"summary": "短摘要", "doc": "仍在运行的正文", "origin": "declared", "claim_version": 3,
		"evidence": 2, "evidence_ids": []string{"e_1", "e_2"},
		"declared_evidence": 3,
		"declared_evidence_paths": []string{
			"raw/secret-proof.txt", "raw/second.txt", "raw/third.txt",
		},
		"evidence_incomplete": true,
		"evidence_note":       "已登记 2 份；声明原件 3 份，未完整保全；声明路径（其中可能已有登记项）；具体未登记项账本未记录，无法确定。",
	}
	plain := cliDetailFact("f_plain", "普通正文", []string{"e_1"})
	pendingDetail, err := json.Marshal(map[string]any{"fact": pending, "version": uint64(7), "evidence": []any{}})
	if err != nil {
		t.Fatal(err)
	}
	_, srv := newCLITestServer(t, map[string]string{
		cliTestPath("/facts/f_pending"): string(pendingDetail),
		cliTestPath("/facts/f_plain"):   cliDetailFixture(t, plain),
	})

	out, errOut, code := runCLITest(t, srv, "facts", "--ids", "f_pending")
	if code != 0 {
		t.Fatalf("single id exit = %d, stderr = %s", code, errOut)
	}
	cliAssertTrailer(t, out, false, "")
	cliAssertModelReadable(t, out)
	head := cliFindLine(t, out, "type=fact\tid=f_pending")
	if got := cliFieldValue(head, "evidence"); got != "2" {
		t.Fatalf("partial head evidence = %q, want 2", got)
	}
	if got := cliFieldValue(head, "declared_evidence"); got != "3" {
		t.Fatalf("partial head declared_evidence = %q, want 3: %q", got, head)
	}
	if cliFieldValue(head, "evidence_incomplete") != "true" ||
		!strings.Contains(cliFieldValue(head, "evidence_note"), "未完整保全") ||
		cliHasField(head, "pending_evidence") {
		t.Fatalf("partial head readout wrong: %q", head)
	}
	for _, leaked := range []string{"raw/secret-proof.txt", "raw/second.txt", "raw/third.txt"} {
		if strings.Contains(out, leaked) {
			t.Fatalf("detail output leaked declared evidence path %q:\n%s", leaked, out)
		}
	}

	// The multi-id preview reuses the head: the declared-evidence fields appear
	// only on the incomplete fact, never as zero-valued fields.
	out, errOut, code = runCLITest(t, srv, "facts", "--ids", "f_pending,f_plain")
	if code != 0 {
		t.Fatalf("multi id exit = %d, stderr = %s", code, errOut)
	}
	cliAssertTrailer(t, out, false, "")
	cliAssertModelReadable(t, out)
	pendingHead := cliFindLine(t, out, "type=fact\tid=f_pending")
	plainHead := cliFindLine(t, out, "type=fact\tid=f_plain")
	if cliFieldValue(pendingHead, "evidence") != "2" || cliFieldValue(pendingHead, "declared_evidence") != "3" ||
		cliFieldValue(pendingHead, "evidence_incomplete") != "true" {
		t.Fatalf("partial preview head = %q, want evidence=2 declared_evidence=3 incomplete", pendingHead)
	}
	if cliFieldValue(plainHead, "evidence") != "1" || cliHasField(plainHead, "pending_evidence") ||
		cliHasField(plainHead, "declared_evidence") || cliHasField(plainHead, "evidence_incomplete") {
		t.Fatalf("settled preview head = %q, want evidence=1 and no declared/incomplete fields", plainHead)
	}
	if strings.Contains(out, "raw/") {
		t.Fatalf("multi-id preview leaked a declared evidence path:\n%s", out)
	}
}

// A withheld row is a placeholder in both the list and detail paths. Even a
// wire row that still carries old body fields, evidence ids and a pending list
// must not surface any of them: adding pending_evidence to visible rows cannot
// make a withheld row leak. Failure guarded: the placeholder only carries
// identity, withdrawal state and the withheld reason/note.
func TestCLIFactsWithheldPendingDoesNotLeak(t *testing.T) {
	wire := map[string]any{
		"id": "f_hidden", "kind": "vuln", "intent_id": "in_1",
		"title": "OLD-TITLE", "summary": "OLD-SUMMARY", "doc": "OLD-DOC",
		"evidence_ids":     []string{"e_old"},
		"pending_evidence": []string{"raw/old.txt"},
		"retracted_at":     "2026-01-02T03:04:05Z",
		"withheld":         map[string]any{"reason": model.WithheldAssertionChanged, "note": "本次读取未展示正文：该记录已有更新断言"},
	}
	page, err := json.Marshal(map[string]any{"facts": []any{wire}, "total": 1})
	if err != nil {
		t.Fatal(err)
	}
	detail, err := json.Marshal(map[string]any{
		"fact":     wire,
		"version":  uint64(7),
		"evidence": []any{},
	})
	if err != nil {
		t.Fatal(err)
	}
	_, srv := newCLITestServer(t, map[string]string{
		cliTestPath("/facts"):          string(page),
		cliTestPath("/facts/f_hidden"): string(detail),
	})

	out, errOut, code := runCLITest(t, srv, "facts")
	if code != 0 {
		t.Fatalf("list exit = %d, stderr = %s", code, errOut)
	}
	cliAssertTrailer(t, out, false, "")
	row := cliFindLine(t, out, "type=fact\tid=f_hidden")
	if !strings.Contains(row, "withheld=true") {
		t.Fatalf("withheld list row lost its placeholder: %q", row)
	}
	for _, absent := range []string{"evidence", "pending_evidence", "declared_evidence", "evidence_incomplete", "evidence_note"} {
		if cliHasField(row, absent) {
			t.Fatalf("withheld list row leaked %s: %q", absent, row)
		}
	}
	for _, leaked := range []string{"OLD-TITLE", "OLD-SUMMARY", "OLD-DOC", "e_old", "raw/old.txt"} {
		if strings.Contains(out, leaked) {
			t.Fatalf("withheld list leaked %q:\n%s", leaked, out)
		}
	}

	out, errOut, code = runCLITest(t, srv, "facts", "--ids", "f_hidden")
	if code != 0 {
		t.Fatalf("detail exit = %d, stderr = %s", code, errOut)
	}
	cliAssertTrailer(t, out, false, "")
	for _, contentRow := range []string{"type=fact_meta", "type=fact_doc", "type=fact_evidence", "type=evidence\t"} {
		if strings.Contains(out, contentRow) {
			t.Fatalf("withheld detail rendered content row %q:\n%s", contentRow, out)
		}
	}
	for _, stale := range []string{"pending_evidence", "declared_evidence", "evidence_incomplete", "evidence_note"} {
		if strings.Contains(out, stale) {
			t.Fatalf("withheld detail printed %s:\n%s", stale, out)
		}
	}
	for _, leaked := range []string{"OLD-TITLE", "OLD-SUMMARY", "OLD-DOC", "e_old", "raw/old.txt"} {
		if strings.Contains(out, leaked) {
			t.Fatalf("withheld detail leaked %q:\n%s", leaked, out)
		}
	}
}

// A fact detail page is a fresh read of the current assertion, not a snapshot
// pinned across calls. If the fact changes between pages, the next page's fact
// row carries the new claim_version and the notice tells the model to restart
// from offset 0 instead of stitching windows from two versions.
func TestCLIFactsDetailSurfacesClaimVersionChange(t *testing.T) {
	oldDoc := strings.Repeat("A", 20000)
	newDoc := strings.Repeat("B", 20000)
	first := cliDetailFact("f_mut", oldDoc, nil)
	first.ClaimVersion = 1
	second := cliDetailFact("f_mut", newDoc, nil)
	second.ClaimVersion = 2
	second.Title = "大事实 f_mut 新版"
	body1 := cliDetailFixture(t, first)
	body2 := cliDetailFixture(t, second)

	var mu sync.Mutex
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		calls++
		n := calls
		mu.Unlock()
		if r.URL.Path != cliTestPath("/facts/f_mut") {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if n == 1 {
			fmt.Fprint(w, body1)
			return
		}
		fmt.Fprint(w, body2)
	}))
	t.Cleanup(srv.Close)
	env := cliTestEnv(srv.URL + cliTestPathPrefix)

	out, errOut, code := runCLITestEnv(t, srv, env, "facts", "--ids", "f_mut")
	if code != 0 {
		t.Fatalf("page 1 exit = %d, stderr = %s", code, errOut)
	}
	cliAssertTrailer(t, out, false, "")
	if !strings.Contains(cliFindLine(t, out, "type=fact\tid=f_mut"), "claim_version=1") {
		t.Fatalf("page 1 lost claim_version=1:\n%s", out)
	}
	page1 := cliDocRow(t, out)
	if !page1.hasMore || page1.next <= 0 {
		t.Fatalf("page 1 should need a continuation: %+v", page1)
	}
	if !strings.Contains(out, "claim_version") || !strings.Contains(out, "不拼接跨版本窗口") {
		t.Fatalf("notice does not tell the model to check claim_version:\n%s", out)
	}

	out, errOut, code = runCLITestEnv(t, srv, env, "facts", "--ids", "f_mut", "--doc-offset", strconv.Itoa(page1.next))
	if code != 0 {
		t.Fatalf("page 2 exit = %d, stderr = %s", code, errOut)
	}
	cliAssertTrailer(t, out, false, "")
	if !strings.Contains(cliFindLine(t, out, "type=fact\tid=f_mut"), "claim_version=2") {
		t.Fatalf("page 2 did not expose the new claim_version=2:\n%s", out)
	}
	page2 := cliDocRow(t, out)
	if page2.offset != page1.next || page2.returned <= 0 || strings.Trim(page2.doc, "B") != "" {
		t.Fatalf("page 2 window = %+v, want new-version B bytes at offset %d", page2, page1.next)
	}
}

// ---- fact_meta metadata row ----

// fact_meta carries the judgement-relevant metadata the head and body rows do
// not: summary with its clip flag, claim form, declared scope, recorded times,
// refs, severity and tags, in the contract field order and after the fact head
// but before the unbounded windows. Failure guarded: summary was previously
// absent from the detail projection, so the reader had to guess the claim from
// the title, and an unset scope/time could be filled with a guessed default.
func TestCLIFactsDetailFactMetaFields(t *testing.T) {
	observed := time.Date(2026, 2, 3, 4, 5, 6, 0, time.UTC)
	effective := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)
	f := model.Fact{
		ID: "f_meta", Kind: "vuln", IntentID: "in_1", Title: "元数据事实",
		Summary: "短摘要", Doc: "正文",
		ClaimForm:          model.ClaimFormGeneralization,
		AppliesTo:          &model.FactScope{Kind: model.ScopeEndpoint, Value: "/admin/orders"},
		EntityRef:          "host:10.0.0.5",
		ObservedAt:         &observed,
		EffectiveAt:        &effective,
		SourceRef:          "report:rpt_1#finding-2",
		Severity:           "high",
		Tags:               []string{"product:demo", "technique:rce"},
		DeclaredConfidence: "observed", Origin: "declared", ClaimVersion: 4,
		EvidenceIDs: []string{"e_1"},
	}
	_, srv := newCLITestServer(t, map[string]string{cliTestPath("/facts/f_meta"): cliDetailFixture(t, f)})

	out, errOut, code := runCLITest(t, srv, "facts", "--ids", "f_meta")
	if code != 0 {
		t.Fatalf("exit = %d, stderr = %s", code, errOut)
	}
	cliAssertTrailer(t, out, false, "")
	cliAssertModelReadable(t, out)
	meta := cliFindLine(t, out, "type=fact_meta")
	want := "type=fact_meta\tfact=f_meta\tsummary=短摘要\tsummary_truncated=false" +
		"\tclaim_form=generalization\tapplies_to=endpoint:/admin/orders\tentity_ref=host:10.0.0.5" +
		"\tobserved_at=2026-02-03T04:05:06Z\teffective_at=2026-03-04T05:06:07Z" +
		"\tsource_ref=report:rpt_1#finding-2\tseverity=high\ttags=product:demo,technique:rce"
	if meta != want {
		t.Fatalf("fact_meta =\n%s\nwant\n%s", meta, want)
	}
	// Order: the metadata row follows the fact head and precedes the windows.
	headAt := strings.Index(out, "type=fact\tid=f_meta")
	metaAt := strings.Index(out, "type=fact_meta\tfact=f_meta")
	docAt := strings.Index(out, "type=fact_doc\tfact=f_meta")
	evAt := strings.Index(out, "type=fact_evidence\tfact=f_meta")
	if !(headAt >= 0 && metaAt > headAt && docAt > metaAt && evAt > docAt) {
		t.Fatalf("row order is wrong (head=%d meta=%d doc=%d evidence=%d):\n%s", headAt, metaAt, docAt, evAt, out)
	}
	// The common explicit legacy path still fits: no evidence flag means ids
	// only, never type=evidence rows.
	if rows := cliEvidenceLines(out); len(rows) != 0 {
		t.Fatalf("default auto page rendered %d type=evidence row(s):\n%s", len(rows), out)
	}
}

// Missing declared values must stay empty on fact_meta: an empty scope, time,
// ref, severity or tag list means the writer did not provide one, not a
// guessed default drawn from another field or from the read clock. An unset
// claim_form is undeclared too and stays empty rather than reading as
// observation.
func TestCLIFactsDetailFactMetaMissingFieldsStayEmpty(t *testing.T) {
	f := model.Fact{ID: "f_min", Kind: "note", IntentID: "in_1", Title: "最小事实", Doc: "正文"}
	_, srv := newCLITestServer(t, map[string]string{cliTestPath("/facts/f_min"): cliDetailFixture(t, f)})

	out, errOut, code := runCLITest(t, srv, "facts", "--ids", "f_min")
	if code != 0 {
		t.Fatalf("exit = %d, stderr = %s", code, errOut)
	}
	cliAssertTrailer(t, out, false, "")
	want := "type=fact_meta\tfact=f_min\tsummary=\tsummary_truncated=false" +
		"\tclaim_form=\tapplies_to=\tentity_ref=\tobserved_at=\teffective_at=" +
		"\tsource_ref=\tseverity=\ttags="
	if meta := cliFindLine(t, out, "type=fact_meta"); meta != want {
		t.Fatalf("fact_meta =\n%s\nwant\n%s", meta, want)
	}
}

// summary is the long field on fact_meta: it is clipped at 400 runes
// (ellipsis included) and the clip is flagged, so a 401-rune summary can never
// look complete. Exactly 400 runes is not clipped and is not flagged; cleaning
// happens before the rune count, so an embedded newline/tab/ANSI sequence is
// not a reason to claim truncation. Failure guarded: the old renderer clipped
// summary to 80 runes without any flag.
func TestCLIFactsDetailFactMetaSummaryClip(t *testing.T) {
	exact := strings.Repeat("甲", cliTextRunes)
	exactLine := factMetaRecord(cliFactState{Fact: model.Fact{ID: "f_400", Summary: exact}})
	if got := cliFieldValue(exactLine, "summary"); got != exact {
		t.Fatalf("400-rune summary was altered: got %d runes, want %d", utf8.RuneCountInString(got), cliTextRunes)
	}
	if got := cliFieldValue(exactLine, "summary_truncated"); got != "false" {
		t.Fatalf("exactly-%d-rune summary summary_truncated=%q, want false", cliTextRunes, got)
	}

	// A summary that already ended with an ellipsis is not marked unless this
	// read clipped it.
	already := strings.Repeat("甲", cliTextRunes-1) + "…"
	alreadyLine := factMetaRecord(cliFactState{Fact: model.Fact{ID: "f_dots", Summary: already}})
	if got := cliFieldValue(alreadyLine, "summary"); got != already {
		t.Fatalf("already-ellipsised summary was altered: %q", got)
	}
	if got := cliFieldValue(alreadyLine, "summary_truncated"); got != "false" {
		t.Fatalf("already-ellipsised summary summary_truncated=%q, want false", got)
	}

	over := strings.Repeat("甲", cliTextRunes+1)
	overLine := factMetaRecord(cliFactState{Fact: model.Fact{ID: "f_401", Summary: over}})
	got := cliFieldValue(overLine, "summary")
	if n := utf8.RuneCountInString(got); n != cliTextRunes {
		t.Fatalf("over-long summary = %d runes, want %d", n, cliTextRunes)
	}
	if !strings.HasSuffix(got, "…") {
		t.Fatalf("clipped summary does not show the clip: %q", got)
	}
	if v := cliFieldValue(overLine, "summary_truncated"); v != "true" {
		t.Fatalf("over-long summary summary_truncated=%q, want true", v)
	}
	// CJK text is counted in runes, not bytes: 400 runes is 1200 bytes.
	if len(exactLine) <= 1200 {
		t.Fatalf("fixture summary too small to prove rune counting: line=%d bytes", len(exactLine))
	}

	cleaned := factMetaRecord(cliFactState{Fact: model.Fact{ID: "f_clean", Summary: "第一行\n第二行\t末\x1b[31m"}})
	if got := cliFieldValue(cleaned, "summary"); got != "第一行 第二行 末" {
		t.Fatalf("summary was not cleaned before counting: %q", got)
	}
	if v := cliFieldValue(cleaned, "summary_truncated"); v != "false" {
		t.Fatalf("cleaned short summary summary_truncated=%q, want false", v)
	}
}

// Refs on a fact detail are citations the ledger has no registered original for
// (a missing file, a URL, an artifact). The detail wire already carries them on
// the fact row, but fact_meta silently dropped them, so a reader could not see
// that a URL-only conclusion had any citation or that a second declared file
// was never preserved. When refs are present fact_meta appends refs_count and
// the same compact refs=file:...,url:...,artifact:... list after its existing
// fields; the fact head stays unchanged, long lists are clipped and marked
// refs_truncated=true, and a fact without refs keeps the exact previous
// fact_meta. Withheld rows never print refs, and declared/pending paths are
// never printed.
func TestCLIFactsDetailRefsMeta(t *testing.T) {
	// Real /api/facts/{id} shape (factJSON): the fact carries the stored
	// sources/derived state and its refs; the detail body may also hold doc and
	// evidence rows.
	withRefs := `{"fact":{"id":"f_ck2taq3","kind":"vuln","intent_id":"in_mw753h3","title":"部分缺失的结论","summary":"两份声明，其中一份不可读","declared_confidence":"observed","confidence_source":"declared","confidence_state":"declared","proof":"dynamic","proof_source":"declared","proof_state":"declared","origin":"declared","evidence":1,"evidence_ids":["e_3pu4x25"],"refs":[{"scheme":"file","locator":"raw/missing.txt"}],"withdrawn":false,"claim_version":1},"evidence":[{"id":"e_3pu4x25","name":"ok.txt","size":16,"uri":".evidence/objects/x","digest":"x"}],"version":1}`
	plain := `{"fact":{"id":"f_plain","kind":"vuln","intent_id":"in_1","title":"无引用事实","summary":"无引用摘要","declared_confidence":"observed","confidence_source":"declared","confidence_state":"declared","proof":"dynamic","proof_source":"declared","proof_state":"declared","origin":"declared","evidence":0,"withdrawn":false,"claim_version":1},"evidence":[],"version":1}`
	mixed := `{"fact":{"id":"f_mixed","kind":"vuln","intent_id":"in_1","title":"部分保全并缺文件","summary":"已登记一份，另缺一份","doc":"正文","declared_confidence":"observed","confidence_source":"declared","confidence_state":"declared","proof":"dynamic","proof_source":"declared","proof_state":"declared","origin":"declared","evidence":1,"evidence_ids":["e_1"],"declared_evidence":2,"declared_evidence_paths":["raw/secret-proof.txt","raw/ok.txt"],"evidence_incomplete":true,"evidence_note":"已登记 1 份；声明原件 2 份，未完整保全；声明路径（其中可能已有登记项）；具体未登记项账本未记录，无法确定。","refs":[{"scheme":"url","locator":"https://target.example/admin"}],"withdrawn":false,"claim_version":1},"evidence":[],"version":1}`
	withheld := `{"fact":{"id":"f_hidden","kind":"vuln","withdrawn":true,"refs":[{"scheme":"file","locator":"raw/withheld-secret.txt"}],"withheld":{"reason":"withdrawn","note":"本次读取未展示正文：该记录已撤回"}},"evidence":[],"version":1}`
	withdrawnOpen := `{"fact":{"id":"f_withdrawn_open","kind":"vuln","intent_id":"in_1","title":"已撤回未遮罩","summary":"旧结论仍可读版本","doc":"旧正文","declared_confidence":"observed","confidence_source":"declared","confidence_state":"declared","proof":"dynamic","proof_source":"declared","proof_state":"declared","origin":"declared","evidence":0,"refs":[{"scheme":"url","locator":"https://target.example/withdrawn-link"}],"withdrawn":true,"claim_version":1},"evidence":[],"version":1}`
	longRefs := make([]model.Ref, 0, 8)
	for i := 0; i < 8; i++ {
		longRefs = append(longRefs, model.Ref{
			Scheme:  model.RefURL,
			Locator: fmt.Sprintf("https://target.example/very/long/path/%d?token=abcdefghijklmnopqrstuvwxyz", i),
		})
	}
	longRefsJSON, err := json.Marshal(longRefs)
	if err != nil {
		t.Fatal(err)
	}
	longDetail := fmt.Sprintf(`{"fact":{"id":"f_long","kind":"vuln","intent_id":"in_1","title":"长引用","summary":"很多引用","doc":"正文","declared_confidence":"observed","confidence_source":"declared","confidence_state":"declared","proof":"dynamic","proof_source":"declared","proof_state":"declared","origin":"declared","evidence":0,"claim_version":1,"refs":%s},"evidence":[],"version":1}`, longRefsJSON)

	_, srv := newCLITestServer(t, map[string]string{
		cliTestPath("/facts/f_ck2taq3"):        withRefs,
		cliTestPath("/facts/f_plain"):          plain,
		cliTestPath("/facts/f_mixed"):          mixed,
		cliTestPath("/facts/f_hidden"):         withheld,
		cliTestPath("/facts/f_withdrawn_open"): withdrawnOpen,
		cliTestPath("/facts/f_long"):           longDetail,
	})

	// Single-id detail: refs fields follow the unchanged fact_meta fields; the
	// fact head gains no refs fields.
	out, errOut, code := runCLITest(t, srv, "facts", "--ids", "f_ck2taq3")
	if code != 0 {
		t.Fatalf("single-id exit = %d, stderr = %s", code, errOut)
	}
	cliAssertTrailer(t, out, false, "")
	cliAssertModelReadable(t, out)
	metaWant := "type=fact_meta\tfact=f_ck2taq3\tsummary=两份声明，其中一份不可读\tsummary_truncated=false" +
		"\tclaim_form=\tapplies_to=\tentity_ref=\tobserved_at=\teffective_at=" +
		"\tsource_ref=\tseverity=\ttags=\trefs_count=1\trefs=file:raw/missing.txt"
	if meta := cliFindLine(t, out, "type=fact_meta\tfact=f_ck2taq3"); meta != metaWant {
		t.Fatalf("fact_meta =\n%s\nwant\n%s", meta, metaWant)
	}
	if meta := cliFindLine(t, out, "type=fact_meta\tfact=f_ck2taq3"); cliHasField(meta, "refs_truncated") {
		t.Fatalf("fitting refs list was marked truncated: %q", meta)
	}
	head := cliFindLine(t, out, "type=fact\tid=f_ck2taq3")
	for _, absent := range []string{"refs_count", "refs", "refs_truncated"} {
		if cliHasField(head, absent) {
			t.Fatalf("detail head gained %s: %q", absent, head)
		}
	}

	// Long refs: clipped to the shared refs budget and marked; the rest of the
	// detail (doc/evidence) still fits and is not lost.
	out, errOut, code = runCLITest(t, srv, "facts", "--ids", "f_long")
	if code != 0 {
		t.Fatalf("long-refs exit = %d, stderr = %s", code, errOut)
	}
	cliAssertTrailer(t, out, false, "")
	longMeta := cliFindLine(t, out, "type=fact_meta\tfact=f_long")
	if got := cliFieldValue(longMeta, "refs_count"); got != "8" {
		t.Fatalf("long refs_count = %q, want 8: %q", got, longMeta)
	}
	if got := cliFieldValue(longMeta, "refs"); cliFieldValue(longMeta, "refs_truncated") != "true" ||
		utf8.RuneCountInString(got) != cliRefsRunes || !strings.HasSuffix(got, "…") {
		t.Fatalf("long refs = %d runes (truncated=%q), want %d runes ending in … and refs_truncated=true: %q",
			utf8.RuneCountInString(got), cliFieldValue(longMeta, "refs_truncated"), cliRefsRunes, longMeta)
	}
	if !strings.Contains(out, "type=fact_doc\tfact=f_long") {
		t.Fatalf("long refs displaced the doc row:\n%s", out)
	}

	// Multi-id preview reuses fact_meta: refs appear on the row that has them,
	// and the no-ref row keeps the exact previous fields.
	out, errOut, code = runCLITest(t, srv, "facts", "--ids", "f_ck2taq3,f_plain")
	if code != 0 {
		t.Fatalf("multi-id exit = %d, stderr = %s", code, errOut)
	}
	cliAssertTrailer(t, out, false, "")
	plainMetaWant := "type=fact_meta\tfact=f_plain\tsummary=无引用摘要\tsummary_truncated=false" +
		"\tclaim_form=\tapplies_to=\tentity_ref=\tobserved_at=\teffective_at=" +
		"\tsource_ref=\tseverity=\ttags="
	if meta := cliFindLine(t, out, "type=fact_meta\tfact=f_plain"); meta != plainMetaWant {
		t.Fatalf("no-ref fact_meta =\n%s\nwant\n%s", meta, plainMetaWant)
	}
	if meta := cliFindLine(t, out, "type=fact_meta\tfact=f_ck2taq3"); !strings.Contains(meta, "\trefs_count=1\trefs=file:raw/missing.txt") {
		t.Fatalf("preview fact_meta lost refs: %q", meta)
	}

	// Mixed declared-evidence + refs: both readouts appear and the declared
	// paths never leak.
	out, errOut, code = runCLITest(t, srv, "facts", "--ids", "f_mixed")
	if code != 0 {
		t.Fatalf("mixed exit = %d, stderr = %s", code, errOut)
	}
	mixedHead := cliFindLine(t, out, "type=fact\tid=f_mixed")
	if cliFieldValue(mixedHead, "declared_evidence") != "2" || cliFieldValue(mixedHead, "evidence_incomplete") != "true" {
		t.Fatalf("mixed head lost declared-evidence readout: %q", mixedHead)
	}
	mixedMeta := cliFindLine(t, out, "type=fact_meta\tfact=f_mixed")
	if !strings.Contains(mixedMeta, "\trefs_count=1\trefs=url:https://target.example/admin") {
		t.Fatalf("mixed fact_meta lost refs: %q", mixedMeta)
	}
	for _, leaked := range []string{"raw/secret-proof.txt", "raw/ok.txt"} {
		if strings.Contains(out, leaked) {
			t.Fatalf("mixed detail leaked declared path %q:\n%s", leaked, out)
		}
	}

	// A withdrawn row that is not withheld (an explicit historical/operator
	// read) keeps its stored refs on the detail path; only withheld rows omit
	// them.
	out, errOut, code = runCLITest(t, srv, "facts", "--ids", "f_withdrawn_open")
	if code != 0 {
		t.Fatalf("withdrawn-open exit = %d, stderr = %s", code, errOut)
	}
	openHead := cliFindLine(t, out, "type=fact\tid=f_withdrawn_open")
	if cliFieldValue(openHead, "withdrawn") != "true" {
		t.Fatalf("non-withheld withdrawn detail lost withdrawn=true: %q", openHead)
	}
	openMeta := cliFindLine(t, out, "type=fact_meta\tfact=f_withdrawn_open")
	if !strings.HasSuffix(openMeta, "\tsource_ref=\tseverity=\ttags=\trefs_count=1\trefs=url:https://target.example/withdrawn-link") {
		t.Fatalf("non-withheld withdrawn fact_meta lost its stored refs: %q", openMeta)
	}

	// A withheld row never prints refs, even if a wire row carries them.
	out, errOut, code = runCLITest(t, srv, "facts", "--ids", "f_hidden")
	if code != 0 {
		t.Fatalf("withheld exit = %d, stderr = %s", code, errOut)
	}
	for _, contentRow := range []string{"type=fact_meta", "refs_count", "refs=", "refs_truncated"} {
		if strings.Contains(out, contentRow) {
			t.Fatalf("withheld detail rendered %q:\n%s", contentRow, out)
		}
	}
	if strings.Contains(out, "raw/withheld-secret.txt") {
		t.Fatalf("withheld detail leaked a ref locator:\n%s", out)
	}
}

// ---- explicit evidence window rows ----

// An explicit evidence window (any --evidence-offset/--evidence-limit) renders
// one type=evidence row per id in the returned window, in order, so the reader
// can follow a claim to its original (name/size/uri/digest/conditions) instead
// of only receiving opaque ids. Failure guarded: the ids-only window left the
// model to guess what an id was or issue another read per id; a support-run row
// the session may not see arrives as unavailable=true rather than as a silent
// gap or a fabricated row.
func TestCLIFactsDetailExplicitEvidenceWindowRows(t *testing.T) {
	digest := strings.Repeat("a", 64)
	uri := ".evidence/objects/" + digest
	if utf8.RuneCountInString(uri) <= cliFieldRunes {
		t.Fatalf("fixture uri = %d runes, want longer than the %d-rune label cap so the openable address is pinned", utf8.RuneCountInString(uri), cliFieldRunes)
	}
	visible := model.Evidence{
		ID: "e_1", Name: "order.png", Size: 12345, URI: uri, Digest: digest,
		Conditions: &model.EvidenceConditions{
			Auth: model.AuthToken, Principal: "alice",
			Request: &model.EvidenceRequest{Method: "GET", Path: "/admin/orders", Params: []string{"page", "limit"}},
		},
	}
	minimal := model.Evidence{ID: "e_3"}
	f := cliDetailFact("f_ev", "正文", []string{"e_1", "e_2", "e_3"})
	_, srv := newCLITestServer(t, map[string]string{
		cliTestPath("/facts/f_ev"): cliDetailFixtureWithEvidence(t, f, []model.Evidence{visible, minimal}),
	})

	out, errOut, code := runCLITest(t, srv, "facts", "--ids", "f_ev", "--evidence-offset", "0", "--evidence-limit", "10")
	if code != 0 {
		t.Fatalf("exit = %d, stderr = %s", code, errOut)
	}
	cliAssertTrailer(t, out, false, "")
	cliAssertModelReadable(t, out)
	if len(out) > cliMaxBytes {
		t.Fatalf("evidence window = %d bytes, want <= %d", len(out), cliMaxBytes)
	}
	ev := cliEvidenceRow(t, out)
	if ev.count != 3 || ev.offset != 0 || ev.returned != 3 || ev.hasMore || ev.blocked || ev.next != 0 {
		t.Fatalf("evidence window = %+v, want count=3 offset=0 returned=3 complete", ev)
	}
	rows := cliEvidenceLines(out)
	if len(rows) != 3 {
		t.Fatalf("type=evidence rows = %d, want 3:\n%s", len(rows), out)
	}
	wantE1 := "type=evidence\tfact=f_ev\tid=e_1\tname=order.png\tsize=12345\turi=" + uri +
		"\tdigest=" + digest + "\tconditions=auth=token principal=alice request=GET /admin/orders params=page,limit"
	if rows[0] != wantE1 {
		t.Fatalf("visible evidence row =\n%s\nwant\n%s", rows[0], wantE1)
	}
	if rows[1] != "type=evidence\tfact=f_ev\tid=e_2\tunavailable=true" {
		t.Fatalf("id without a session-visible row = %q, want unavailable=true", rows[1])
	}
	if rows[2] != "type=evidence\tfact=f_ev\tid=e_3\tname=\tsize=0\turi=\tdigest=\tconditions=" {
		t.Fatalf("minimal evidence row = %q, want empty fields rather than omitted", rows[2])
	}
	// Evidence-only window: no doc row; all rows fit, so no notice at all.
	if strings.Contains(out, "type=fact_doc") {
		t.Fatalf("evidence-only window rendered a doc row:\n%s", out)
	}
	if notices := cliNoticeLines(out); len(notices) != 0 {
		t.Fatalf("complete evidence window should carry no notice:\n%s", out)
	}

	// The default auto page (no evidence flag) keeps ids only.
	auto, errOut, code := runCLITest(t, srv, "facts", "--ids", "f_ev")
	if code != 0 {
		t.Fatalf("auto page exit = %d, stderr = %s", code, errOut)
	}
	if rows := cliEvidenceLines(auto); len(rows) != 0 {
		t.Fatalf("default auto page rendered %d type=evidence row(s):\n%s", len(rows), auto)
	}
	if !strings.Contains(auto, "type=fact_evidence\tfact=f_ev\t") {
		t.Fatalf("default auto page lost the evidence id window:\n%s", auto)
	}

	// A limited window returns only the requested ids and their rows; the
	// continuation notice covers the remaining ids, and no row is cut.
	limited, errOut, code := runCLITest(t, srv, "facts", "--ids", "f_ev", "--evidence-offset", "0", "--evidence-limit", "2")
	if code != 0 {
		t.Fatalf("limited window exit = %d, stderr = %s", code, errOut)
	}
	evLimited := cliEvidenceRow(t, limited)
	if evLimited.count != 3 || evLimited.returned != 2 || !evLimited.hasMore || evLimited.next != 2 {
		t.Fatalf("limited evidence window = %+v, want returned=2 has_more next=2", evLimited)
	}
	if rows := cliEvidenceLines(limited); len(rows) != 2 || cliFieldValue(rows[0], "id") != "e_1" || cliFieldValue(rows[1], "id") != "e_2" {
		t.Fatalf("limited evidence rows = %v, want e_1,e_2", rows)
	}
	if strings.Contains(limited, "证据行只展示了前") {
		t.Fatalf("two rows for a two-id window were wrongly marked partial:\n%s", limited)
	}

	// A doc window and an explicit evidence window can share one page.
	both, errOut, code := runCLITest(t, srv, "facts", "--ids", "f_ev", "--doc-offset", "0", "--doc-limit", "3", "--evidence-offset", "0", "--evidence-limit", "10")
	if code != 0 {
		t.Fatalf("both-windows exit = %d, stderr = %s", code, errOut)
	}
	if !strings.Contains(both, "type=fact_doc\tfact=f_ev") {
		t.Fatalf("both-windows read lost the doc row:\n%s", both)
	}
	if rows := cliEvidenceLines(both); len(rows) != 3 {
		t.Fatalf("both-windows read rendered %d type=evidence row(s), want 3:\n%s", len(rows), both)
	}
}

// The evidence rows are a heavier layer than the id window: the window stays
// large so paging the ids forward is cheap, but only the prefix of rows that
// fits the page is emitted, and a notice says exactly how many were shown and
// how to read the rest (smaller evidence_limit or HTTP). Failure guarded: the
// page budget must never silently drop rows, and a cut must not look like the
// remaining evidence does not exist.
func TestCLIFactsDetailEvidenceRowsPartialNotice(t *testing.T) {
	const count = 300
	ids := make([]string, count)
	for i := range ids {
		ids[i] = fmt.Sprintf("evidence-%04d", i)
	}
	f := cliDetailFact("f_rows", "正文", ids)
	_, srv := newCLITestServer(t, map[string]string{cliTestPath("/facts/f_rows"): cliDetailFixture(t, f)})

	out, errOut, code := runCLITest(t, srv, "facts", "--ids", "f_rows", "--evidence-offset", "0")
	if code != 0 {
		t.Fatalf("exit = %d, stderr = %s", code, errOut)
	}
	// Nothing was silently dropped by the writer: the page was planned to fit.
	cliAssertTrailer(t, out, false, "")
	cliAssertModelReadable(t, out)
	if len(out) > cliMaxBytes {
		t.Fatalf("partial-rows page = %d bytes, want <= %d", len(out), cliMaxBytes)
	}
	ev := cliEvidenceRow(t, out)
	if ev.count != count || ev.offset != 0 || ev.returned != count || ev.hasMore || ev.blocked {
		t.Fatalf("id window = %+v, want all %d ids in the cheap row", ev, count)
	}
	rows := cliEvidenceLines(out)
	notices := cliNoticeLines(out)
	if len(notices) != 1 {
		t.Fatalf("partial-rows page notices = %d, want exactly the partial-rows notice:\n%s", len(notices), out)
	}
	notice := notices[0]
	m := regexp.MustCompile(`证据行只展示了前 (\d+) 条（本窗口共 (\d+) 个证据 ID）`).FindStringSubmatch(notice)
	if m == nil {
		t.Fatalf("partial-rows notice lacks the shown/window counts: %s", notice)
	}
	shown, _ := strconv.Atoi(m[1])
	window, _ := strconv.Atoi(m[2])
	if window != count || shown <= 0 || shown >= count {
		t.Fatalf("partial-rows notice says shown=%d window=%d, want 0<shown<%d", shown, window, count)
	}
	if len(rows) != shown {
		t.Fatalf("type=evidence rows = %d, notice claims %d:\n%s", len(rows), shown, out)
	}
	for i, row := range rows {
		if got := cliFieldValue(row, "id"); got != ids[i] {
			t.Fatalf("row %d = %q, want the first %d ids in order (%q)", i, got, shown, ids[i])
		}
	}
	for _, want := range []string{"更小的 evidence_limit", "HTTP", "不是证据不存在或被删"} {
		if !strings.Contains(notice, want) {
			t.Fatalf("partial-rows notice missing %q: %s", want, notice)
		}
	}
	// Moving the offset is not the remedy for cut rows; the notice must not
	// advertise evidence_offset as a way to recover them.
	if strings.Contains(notice, "evidence_offset=") {
		t.Fatalf("partial-rows notice points at evidence_offset instead of a smaller limit: %s", notice)
	}

	// A smaller evidence_limit makes the window small enough that every row fits.
	small, errOut, code := runCLITest(t, srv, "facts", "--ids", "f_rows", "--evidence-offset", "0", "--evidence-limit", "5")
	if code != 0 {
		t.Fatalf("small window exit = %d, stderr = %s", code, errOut)
	}
	if rows := cliEvidenceLines(small); len(rows) != 5 {
		t.Fatalf("small window rows = %d, want 5:\n%s", len(rows), small)
	}
	if strings.Contains(small, "证据行只展示了前") || strings.Contains(small, "本页预算不足以展示") {
		t.Fatalf("a 5-row window should fit without a partial-rows notice:\n%s", small)
	}
	if len(small) > cliMaxBytes {
		t.Fatalf("small window = %d bytes, want <= %d", len(small), cliMaxBytes)
	}
}

// A blocked evidence id is an atomic budget failure: the item itself cannot be
// shown, but later evidence ids remain reachable. The notice must send the
// reader to HTTP/original for the blocked item, must not invite a loop on the
// same offset, and must give the exact next offset and count of later ids.
func TestCLIFactsDetailBlockedEvidenceStillListsLaterIDs(t *testing.T) {
	hugeID := "evidence-" + strings.Repeat("x", 20000)
	f := cliDetailFact("f_more", "正文仍可读", []string{hugeID, "e_next"})
	digest := strings.Repeat("b", 64)
	visible := model.Evidence{
		ID: "e_next", Name: "ok.txt", Size: 7,
		URI: ".evidence/objects/" + digest, Digest: digest,
	}
	_, srv := newCLITestServer(t, map[string]string{
		cliTestPath("/facts/f_more"): cliDetailFixtureWithEvidence(t, f, []model.Evidence{visible}),
	})

	out, errOut, code := runCLITest(t, srv, "facts", "--ids", "f_more", "--evidence-offset", "0", "--evidence-limit", "2")
	if code != 0 {
		t.Fatalf("exit = %d, stderr = %s", code, errOut)
	}
	cliAssertTrailer(t, out, false, "")
	cliAssertModelReadable(t, out)
	if len(out) > cliMaxBytes {
		t.Fatalf("blocked page = %d bytes, want <= %d", len(out), cliMaxBytes)
	}
	ev := cliEvidenceRow(t, out)
	if !ev.blocked || ev.returned != 0 || !ev.hasMore || ev.next != 0 || ev.count != 2 || ev.offset != 0 {
		t.Fatalf("blocked window = %+v, want blocked=true returned=0 has_more=true next empty count=2 offset=0", ev)
	}
	if rows := cliEvidenceLines(out); len(rows) != 0 {
		t.Fatalf("blocked page rendered %d type=evidence row(s):\n%s", len(rows), out)
	}
	notice := cliFindLine(t, out, "type=notice")
	for _, want := range []string{
		"单条证据 ID 本身超过本页预算", "该条无法在本页展示",
		"拆 ids 无效", "改用 HTTP 读取该事实或读原件", "不要循环重试同一 offset",
		"其后还有 1 个证据 ID", "可用 evidence_offset=1 继续",
	} {
		if !strings.Contains(notice, want) {
			t.Fatalf("blocked notice missing %q: %s", want, notice)
		}
	}
	if strings.Contains(notice, "没有后续证据") || strings.Contains(notice, "其后没有更多") {
		t.Fatalf("blocked notice denied later evidence that exists: %s", notice)
	}

	// Following the stated offset reaches the later id and shows its row; the
	// blocked item is not re-requested and the notice does not repeat.
	next, errOut, code := runCLITest(t, srv, "facts", "--ids", "f_more", "--evidence-offset", "1", "--evidence-limit", "2")
	if code != 0 {
		t.Fatalf("follow-up exit = %d, stderr = %s", code, errOut)
	}
	cliAssertTrailer(t, next, false, "")
	ev2 := cliEvidenceRow(t, next)
	if ev2.blocked || ev2.offset != 1 || ev2.returned != 1 || ev2.hasMore || ev2.next != 0 || ev2.count != 2 {
		t.Fatalf("follow-up window = %+v, want offset=1 returned=1 complete", ev2)
	}
	rows := cliEvidenceLines(next)
	if len(rows) != 1 {
		t.Fatalf("follow-up type=evidence rows = %d, want 1:\n%s", len(rows), next)
	}
	if got := cliFieldValue(rows[0], "id"); got != "e_next" {
		t.Fatalf("follow-up row id = %q, want e_next", got)
	}
	if got := cliFieldValue(rows[0], "name"); got != "ok.txt" {
		t.Fatalf("follow-up row name = %q, want ok.txt", got)
	}
	if got := cliFieldValue(rows[0], "uri"); got != ".evidence/objects/"+digest {
		t.Fatalf("follow-up row uri = %q, want the full openable address", got)
	}
	if strings.Contains(next, "该条无法在本页展示") || strings.Contains(next, "其后还有") {
		t.Fatalf("follow-up page repeated the blocked notice:\n%s", next)
	}
}
