package main

// Tests for the single-fact paging contract of `saker facts --ids`.
//
// Before this contract, the detail body was clipped to 400 runes with no way
// to read the rest, and an over-budget ids read told the model to split the
// ids (useless for one record). These tests read a >16 KiB fact to the last
// byte, page evidence ids independently, and verify a single atomic evidence id
// that cannot fit yields a blocked notice instead of a split-ids suggestion.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/retrieval"
)

func cliDetailFixture(t *testing.T, f model.Fact) string {
	t.Helper()
	b, err := json.Marshal(map[string]any{
		"fact":    f,
		"version": map[string]any{"epoch": "ep", "seq": 1},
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
			if strings.Contains(out, "type=notice") {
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
	if !strings.Contains(out, "单条证据 ID 本身超过本页预算") || !strings.Contains(out, "拆 ids 无效") {
		t.Fatalf("blocked notice is missing the single-record guidance:\n%s", out)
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
	if !strings.Contains(out, "单条证据 ID 本身超过本页预算") || !strings.Contains(out, "拆 ids 无效") {
		t.Fatalf("single-field overflow notice is wrong:\n%s", out)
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
	if strings.Contains(out, "type=fact_doc") || strings.Contains(out, "type=fact_evidence") {
		t.Fatalf("withheld detail rendered content rows:\n%s", out)
	}
	for _, leaked := range []string{"OLD-TITLE", "OLD-SUMMARY", "OLD-DOC", "e_old"} {
		if strings.Contains(out, leaked) {
			t.Fatalf("withheld detail leaked %q:\n%s", leaked, out)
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
