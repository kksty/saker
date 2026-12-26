package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/kb"
)

func kbTestRecords(t *testing.T, out, kind string) []map[string]string {
	t.Helper()
	var rows []map[string]string
	for _, line := range strings.Split(strings.TrimSuffix(out, "\n"), "\n") {
		if !strings.HasPrefix(line, "type="+kind+"\t") && line != "type="+kind {
			continue
		}
		row := map[string]string{}
		for _, field := range strings.Split(line, "\t") {
			key, value, ok := strings.Cut(field, "=")
			if ok {
				row[key] = value
			}
		}
		rows = append(rows, row)
	}
	return rows
}

func kbTestOneRecord(t *testing.T, out, kind string) map[string]string {
	t.Helper()
	rows := kbTestRecords(t, out, kind)
	if len(rows) != 1 {
		t.Fatalf("output has %d type=%s rows, want 1:\n%s", len(rows), kind, out)
	}
	return rows[0]
}

func kbTestTrailer(t *testing.T, out string) map[string]string {
	t.Helper()
	lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	if len(lines) < 4 {
		t.Fatalf("output lacks a trailer:\n%s", out)
	}
	got := map[string]string{}
	for _, line := range lines[len(lines)-4:] {
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			t.Fatalf("trailer line is not key=value: %q", line)
		}
		got[key] = value
	}
	for _, key := range []string{"truncated", "dropped", "has_more", "next_cursor"} {
		if _, ok := got[key]; !ok {
			t.Fatalf("trailer lacks %q: %v\n%s", key, got, out)
		}
	}
	return got
}

func kbTestSingleRecord(t *testing.T, record, kind string) map[string]string {
	t.Helper()
	rows := kbTestRecords(t, record, kind)
	if len(rows) != 1 {
		t.Fatalf("record has %d type=%s rows, want 1: %q", len(rows), kind, record)
	}
	return rows[0]
}

func kbTestClipped(value string, max int) string {
	runes := []rune(value)
	if len(runes) <= max {
		return value
	}
	if max <= 1 {
		return string(runes[:max])
	}
	return string(runes[:max-1]) + "…"
}

func kbTestTacticID(index int) string {
	return fmt.Sprintf("tactic-%03d", index)
}

func kbTestQuery(t *testing.T, raw string) url.Values {
	t.Helper()
	q, err := url.ParseQuery(raw)
	if err != nil {
		t.Fatalf("parse query %q: %v", raw, err)
	}
	return q
}

func TestCLIKBSearchPrintsPageMetaBriefsAndProvenance(t *testing.T) {
	updated := time.Date(2026, 12, 20, 8, 30, 0, 0, time.UTC)
	briefs := []kb.Brief{
		{
			ID:            "tactic-1",
			Title:         "SQL注入\n验证",
			Description:   "管理后台暴露时\t先看?\x1b[31m红色\x1b[0m",
			Aliases:       []string{"SQL injection", "SQLi"},
			Tags:          []string{"cve", "web"},
			Applicability: "只读回显",
			Source:        "复盘",
			SourceRefs:    []string{"https://example.test/ref"},
			License:       "CC-BY-4.0",
			UpdatedAt:     &updated,
			HasDetail:     true,
			NCommands:     2,
		},
		{ID: "tactic-2", Title: "第二条", Description: "另一条", Tags: []string{"cve"}, HasDetail: true},
	}
	body, err := json.Marshal(kb.HitList{
		Entries:   briefs,
		Revisions: map[string]string{"tactic-1": "r1", "tactic-2": "r2"},
		Total:     7,
		Offset:    1,
		Limit:     2,
		HasMore:   true,
	})
	if err != nil {
		t.Fatal(err)
	}
	ts, srv := newCLITestServer(t, map[string]string{cliTestPath("/kb"): string(body)})
	out, errOut, code := runCLITest(t, srv, "kb", "--q", "sql injection", "--tag", "cve", "--tag", "web", "--limit", "2", "--offset", "1")
	if code != 0 {
		t.Fatalf("kb exit = %d, stderr=%q\n%s", code, errOut, out)
	}
	if errOut != "" {
		t.Fatalf("stderr = %q", errOut)
	}
	if strings.Contains(out, "tok-123") || strings.Contains(errOut, "tok-123") {
		t.Fatalf("token leaked:\n%s\n%s", out, errOut)
	}
	requests := ts.snapshot()
	if len(requests) != 1 {
		t.Fatalf("requests = %d: %#v", len(requests), requests)
	}
	if requests[0].path != cliTestPath("/kb") {
		t.Fatalf("path = %q, want %q", requests[0].path, cliTestPath("/kb"))
	}
	if requests[0].auth != "Bearer tok-123" {
		t.Fatalf("auth header = %q", requests[0].auth)
	}
	q := kbTestQuery(t, requests[0].query)
	if q.Get("q") != "sql injection" || q.Get("limit") != "2" || q.Get("offset") != "1" {
		t.Fatalf("query = %q", requests[0].query)
	}
	if got := q["tags"]; len(got) != 2 || got[0] != "cve" || got[1] != "web" {
		t.Fatalf("tags = %v (query=%q)", got, requests[0].query)
	}
	if _, ok := q["tag"]; ok {
		t.Fatalf("CLI sent singular tag parameter: %q", requests[0].query)
	}

	page := kbTestOneRecord(t, out, "kb_page")
	for key, want := range map[string]string{
		"scope": "kb", "mode": "search", "q": "sql injection", "tags": "cve,web",
		"total": "7", "offset": "1", "limit": "2", "returned": "2",
		"has_more": "true", "next_offset": "3",
	} {
		if page[key] != want {
			t.Errorf("kb_page %s = %q, want %q\n%s", key, page[key], want, out)
		}
	}
	hits := kbTestRecords(t, out, "kb")
	if len(hits) != 2 {
		t.Fatalf("kb rows = %d, want 2:\n%s", len(hits), out)
	}
	hit := hits[0]
	for key, want := range map[string]string{
		"id": "tactic-1", "title": "SQL注入 验证",
		"description": "管理后台暴露时 先看?红色", "description_truncated": "false",
		"aliases": "SQL injection,SQLi", "aliases_truncated": "false",
		"tags": "cve,web", "tags_truncated": "false",
		"applicability": "只读回显", "source": "复盘",
		"source_refs": "https://example.test/ref", "source_refs_truncated": "false",
		"license": "CC-BY-4.0", "updated_at": "2026-12-20T08:30:00Z",
		"has_detail": "true", "n_commands": "2",
	} {
		if hit[key] != want {
			t.Errorf("kb row %s = %q, want %q\n%s", key, hit[key], want, out)
		}
	}
	second := hits[1]
	if second["id"] != "tactic-2" || second["title"] != "第二条" || second["license"] != "" || second["updated_at"] != "" {
		t.Fatalf("second row = %v", second)
	}
	if strings.Contains(out, "type=kb_detail") || strings.Contains(out, "type=kb_command") || strings.Contains(out, "\tdetail=") {
		t.Fatalf("search output exposed tactic body or commands:\n%s", out)
	}
	trailer := kbTestTrailer(t, out)
	if trailer["truncated"] != "false" || trailer["dropped"] != "0" || trailer["has_more"] != "true" || trailer["next_cursor"] != "" {
		t.Fatalf("trailer = %v\n%s", trailer, out)
	}
}

func TestCLIKBDefaultListUsesLimitFiveAndRepeatedTags(t *testing.T) {
	pageBody, err := json.Marshal(kb.HitList{Entries: []kb.Brief{}, Revisions: map[string]string{}, Total: 0, Offset: 0, Limit: 5, HasMore: false})
	if err != nil {
		t.Fatal(err)
	}
	ts, srv := newCLITestServer(t, map[string]string{cliTestPath("/kb"): string(pageBody)})
	out, errOut, code := runCLITest(t, srv, "kb")
	if code != 0 {
		t.Fatalf("kb exit = %d, stderr=%q\n%s", code, errOut, out)
	}
	requests := ts.snapshot()
	if len(requests) != 1 {
		t.Fatalf("requests = %d", len(requests))
	}
	q := kbTestQuery(t, requests[0].query)
	if q.Get("limit") != "5" || q.Get("q") != "" || len(q["tags"]) != 0 || q.Has("offset") {
		t.Fatalf("default list query = %q", requests[0].query)
	}
	head := kbTestOneRecord(t, out, "kb_page")
	if head["mode"] != "list" || head["q"] != "" || head["tags"] != "" || head["total"] != "0" || head["offset"] != "0" || head["limit"] != "5" || head["returned"] != "0" || head["has_more"] != "false" || head["next_offset"] != "" {
		t.Fatalf("empty list page = %v\n%s", head, out)
	}
	if len(kbTestRecords(t, out, "kb")) != 0 {
		t.Fatalf("empty list emitted hit rows:\n%s", out)
	}

	offsetBody, err := json.Marshal(kb.HitList{Entries: []kb.Brief{}, Revisions: map[string]string{}, Total: 9, Offset: 5, Limit: 5, HasMore: false})
	if err != nil {
		t.Fatal(err)
	}
	ts2, srv2 := newCLITestServer(t, map[string]string{cliTestPath("/kb"): string(offsetBody)})
	out, errOut, code = runCLITest(t, srv2, "kb", "--tag", "cve,web", "--tag", "sql", "--offset", "5")
	if code != 0 {
		t.Fatalf("tag list exit = %d, stderr=%q\n%s", code, errOut, out)
	}
	q = kbTestQuery(t, ts2.snapshot()[0].query)
	if q.Get("limit") != "5" || q.Get("offset") != "5" || q.Get("q") != "" {
		t.Fatalf("tag list query = %q", ts2.snapshot()[0].query)
	}
	if got := q["tags"]; len(got) != 3 || got[0] != "cve" || got[1] != "web" || got[2] != "sql" {
		t.Fatalf("tags = %v (query=%q)", got, ts2.snapshot()[0].query)
	}
	head = kbTestOneRecord(t, out, "kb_page")
	if head["mode"] != "list" || head["tags"] != "cve,web,sql" || head["total"] != "9" || head["offset"] != "5" || head["has_more"] != "false" {
		t.Fatalf("tag list page = %v\n%s", head, out)
	}
}

func TestCLIKBSearchTruncationReportsShownRowCountAndSafeNextOffset(t *testing.T) {
	long := strings.Repeat("长", 500)
	entries := make([]kb.Brief, 0, 12)
	for i := 0; i < 12; i++ {
		entries = append(entries, kb.Brief{
			ID:            "long-" + strconv.Itoa(i),
			Title:         long,
			Description:   long,
			Aliases:       []string{long},
			Tags:          []string{long},
			Applicability: long,
			Source:        long,
			SourceRefs:    []string{long},
			License:       long,
			HasDetail:     true,
			NCommands:     1,
		})
	}
	body, err := json.Marshal(kb.HitList{
		Entries:   entries,
		Revisions: map[string]string{"long-0": "r0"},
		Total:     12,
		Offset:    0,
		Limit:     20,
		HasMore:   false,
	})
	if err != nil {
		t.Fatal(err)
	}
	_, srv := newCLITestServer(t, map[string]string{cliTestPath("/kb"): string(body)})
	out, errOut, code := runCLITest(t, srv, "kb", "--q", "长", "--limit", "20")
	if code != 0 {
		t.Fatalf("kb exit = %d, stderr=%q", code, errOut)
	}
	if len(out) > cliMaxBytes {
		t.Fatalf("output %d bytes exceeds CLI bound %d", len(out), cliMaxBytes)
	}
	trailer := kbTestTrailer(t, out)
	if trailer["truncated"] != "true" || trailer["dropped"] == "0" || trailer["has_more"] != "true" {
		t.Fatalf("truncated trailer = %v\n%s", trailer, out)
	}
	rows := kbTestRecords(t, out, "kb")
	page := kbTestOneRecord(t, out, "kb_page")
	if page["returned"] != strconv.Itoa(len(rows)) || len(rows) == 0 || len(rows) >= 12 {
		t.Fatalf("kb_page returned=%q but emitted %d of 12 rows\n%s", page["returned"], len(rows), out)
	}
	if page["has_more"] != "true" || page["next_offset"] != strconv.Itoa(len(rows)) || page["total"] != "12" || page["offset"] != "0" || page["limit"] != "20" {
		t.Fatalf("truncated page meta skipped dropped rows: %v\n%s", page, out)
	}
	if rows[0]["description_truncated"] != "true" {
		t.Fatalf("long description not marked truncated: %v", rows[0])
	}
}

func TestCLIKBIDPrintsFullTacticBodyMetadataAndCommands(t *testing.T) {
	created := time.Date(2026, 12, 1, 1, 2, 3, 0, time.UTC)
	updated := time.Date(2026, 12, 20, 8, 30, 0, 0, time.UTC)
	fullBody := "第一段\n第二段\t" + strings.Repeat("打法正文。", 100) + "结尾标记\x1b[31m红\x1b[0m"
	entry := kb.Entry{
		ID:            "tactic-1",
		Title:         "标题\t含制表",
		Description:   "触发\n情境",
		Detail:        fullBody,
		Commands:      []string{"echo a\tb", "curl --data=x https://example.test"},
		Tags:          []string{"web"},
		Aliases:       []string{"alias one", "别名"},
		Applicability: "已授权目标",
		Source:        "复盘",
		SourceRefs:    []string{"https://example.test/ref"},
		License:       "CC-BY-4.0",
		CreatedAt:     created,
		UpdatedAt:     &updated,
	}
	body, err := json.Marshal(kb.Opened{Entry: entry, Revision: "rev-1"})
	if err != nil {
		t.Fatal(err)
	}
	ts, srv := newCLITestServer(t, map[string]string{cliTestPath("/kb"): string(body)})
	out, errOut, code := runCLITest(t, srv, "kb", "--id", "tactic-1")
	if code != 0 {
		t.Fatalf("kb --id exit = %d, stderr=%q\n%s", code, errOut, out)
	}
	if errOut != "" {
		t.Fatalf("stderr = %q", errOut)
	}
	requests := ts.snapshot()
	if len(requests) != 1 || requests[0].path != cliTestPath("/kb") {
		t.Fatalf("requests = %#v", requests)
	}
	q := kbTestQuery(t, requests[0].query)
	if len(q) != 1 || q.Get("id") != "tactic-1" {
		t.Fatalf("id query = %q, want only id", requests[0].query)
	}
	head := kbTestOneRecord(t, out, "kb")
	for key, want := range map[string]string{
		"id": "tactic-1", "title": "标题 含制表", "description": "触发 情境",
		"aliases": "alias one,别名", "tags": "web", "applicability": "已授权目标",
		"source": "复盘", "source_refs": "https://example.test/ref", "license": "CC-BY-4.0",
		"updated_at": "2026-12-20T08:30:00Z", "created_at": "2026-12-01T01:02:03Z",
		"revision": "rev-1", "has_detail": "true", "n_commands": "2",
	} {
		if head[key] != want {
			t.Errorf("kb head %s = %q, want %q\n%s", key, head[key], want, out)
		}
	}
	cleaned := cliClean(fullBody)
	detail := kbTestOneRecord(t, out, "kb_detail")
	if detail["id"] != "tactic-1" || detail["bytes"] != strconv.Itoa(len(cleaned)) || detail["returned"] != strconv.Itoa(len(cleaned)) || detail["has_more"] != "false" {
		t.Fatalf("kb_detail meta = %v (cleaned bytes %d)\n%s", detail, len(cleaned), out)
	}
	if detail["detail"] != cleaned {
		t.Fatalf("kb_detail body was clipped or altered:\ngot  %q\nwant %q", detail["detail"], cleaned)
	}
	if !strings.Contains(detail["detail"], "结尾标记") || strings.Contains(detail["detail"], "\x1b") {
		t.Fatalf("full tactic text missing or unescaped: %q", detail["detail"])
	}
	if strings.Contains(out, "\x1b") || strings.Contains(out, "\n第二段") {
		t.Fatalf("control characters leaked into records:\n%s", out)
	}
	commands := kbTestRecords(t, out, "kb_command")
	if len(commands) != 2 {
		t.Fatalf("kb_command rows = %d, want 2:\n%s", len(commands), out)
	}
	if commands[0]["id"] != "tactic-1" || commands[0]["index"] != "0" || commands[0]["command"] != "echo a b" {
		t.Fatalf("first command = %v", commands[0])
	}
	if commands[1]["index"] != "1" || commands[1]["command"] != "curl --data=x https://example.test" {
		t.Fatalf("second command = %v", commands[1])
	}
	if strings.Contains(out, "tok-123") {
		t.Fatalf("token leaked in id mode:\n%s", out)
	}
	trailer := kbTestTrailer(t, out)
	if trailer["truncated"] != "false" || trailer["dropped"] != "0" || trailer["has_more"] != "false" || trailer["next_cursor"] != "" {
		t.Fatalf("id trailer = %v\n%s", trailer, out)
	}
}

func TestCLIKBIDOverBudgetIsWindowedWithExplicitNotice(t *testing.T) {
	entry := kb.Entry{
		ID:          "big-tactic",
		Title:       "超大正文",
		Description: "用于预算测试",
		Detail:      strings.Repeat("长正文", 5000),
		Source:      "s",
	}
	body, err := json.Marshal(kb.Opened{Entry: entry, Revision: "rev-big"})
	if err != nil {
		t.Fatal(err)
	}
	_, srv := newCLITestServer(t, map[string]string{cliTestPath("/kb"): string(body)})
	out, errOut, code := runCLITest(t, srv, "kb", "--id", "big-tactic")
	if code != 0 {
		t.Fatalf("kb --id exit = %d, stderr=%q\n%s", code, errOut, out)
	}
	if len(out) > cliMaxBytes {
		t.Fatalf("output %d bytes exceeds CLI bound %d", len(out), cliMaxBytes)
	}
	detail := kbTestOneRecord(t, out, "kb_detail")
	wantBytes := len(cliClean(entry.Detail))
	if detail["bytes"] != strconv.Itoa(wantBytes) {
		t.Fatalf("kb_detail bytes = %q, want %d", detail["bytes"], wantBytes)
	}
	returned, err := strconv.Atoi(detail["returned"])
	if err != nil || returned <= 0 || returned >= wantBytes {
		t.Fatalf("kb_detail returned = %q of %d, want a positive bounded window", detail["returned"], wantBytes)
	}
	if detail["has_more"] != "true" {
		t.Fatalf("kb_detail has_more = %q, want true", detail["has_more"])
	}
	if len(detail["detail"]) != returned {
		t.Fatalf("kb_detail window length %d != returned %d", len(detail["detail"]), returned)
	}
	notices := kbTestRecords(t, out, "notice")
	if len(notices) != 1 {
		t.Fatalf("notice rows = %d, want 1:\n%s", len(notices), out)
	}
	notice := notices[0]
	if notice["id"] != "big-tactic" || !strings.Contains(notice["notice"], "HTTP GET") || !strings.Contains(notice["notice"], "$API/kb?id=") {
		t.Fatalf("notice does not point to the full HTTP read: %v", notice)
	}
	if strings.Contains(notice["notice"], "当成空正文") == false {
		t.Fatalf("notice does not warn about absent body: %v", notice)
	}
	trailer := kbTestTrailer(t, out)
	if trailer["truncated"] != "false" || trailer["dropped"] != "0" || trailer["has_more"] != "true" {
		t.Fatalf("over-budget trailer = %v\n%s", trailer, out)
	}
}

func TestCLIKBIDConflictsAndMalformedArgsRejectBeforeHTTP(t *testing.T) {
	_, srv := newCLITestServer(t, map[string]string{cliTestPath("/kb"): `{}`})
	for _, args := range [][]string{
		{"kb", "--id", "tactic-1", "--q", "sql"},
		{"kb", "--id", "tactic-1", "--tag", "cve"},
		{"kb", "--id", "tactic-1", "--limit", "1"},
		{"kb", "--id", "tactic-1", "--offset", "1"},
		{"kb", "--id", ""},
		{"kb", "--limit", "-1"},
		{"kb", "--limit", "21"},
		{"kb", "--offset", "-1"},
		{"kb", "--limit", "abc"},
		{"kb", "--offset", "abc"},
		{"kb", "--limit", "1", "extra"},
		{"kb", "--unknown", "x"},
	} {
		out, errOut, code := runCLITest(t, srv, args...)
		if code != 2 {
			t.Errorf("%v: exit = %d, want 2 (stderr=%q stdout=%q)", args, code, errOut, out)
			continue
		}
		if !strings.HasPrefix(errOut, "error=invalid_args") {
			t.Errorf("%v: stderr = %q, want invalid_args", args, errOut)
		}
		if out != "" {
			t.Errorf("%v: stdout = %q, want empty", args, out)
		}
		if strings.Contains(errOut, "tok-123") {
			t.Errorf("%v: token leaked in stderr %q", args, errOut)
		}
	}
}

func TestCLIKBIDAcceptsUnsetZeroListValuesAndRejectsLimitAboveMax(t *testing.T) {
	_, srv := newCLITestServer(t, map[string]string{cliTestPath("/kb"): `{}`})
	out, errOut, code := runCLITest(t, srv, "kb", "--id", "tactic-1", "--q", "", "--tag", "", "--limit", "0", "--offset", "0")
	if code != 0 {
		t.Fatalf("kb --id with zero/empty list values exit = %d, stderr=%q stdout=%q", code, errOut, out)
	}
	if errOut != "" {
		t.Fatalf("stderr = %q", errOut)
	}
}

func TestCLIKBMissingIDAndServerErrorsKeepStatusWithoutToken(t *testing.T) {
	ts, srv := newCLITestServer(t, map[string]string{cliTestPath("/kb"): `{"error":"知识条目不存在"}`})
	ts.setStatus(cliTestPath("/kb"), http.StatusNotFound)
	out, errOut, code := runCLITest(t, srv, "kb", "--id", "missing")
	if code != 1 {
		t.Fatalf("missing id exit = %d, want 1; stdout=%q stderr=%q", code, out, errOut)
	}
	if out != "" {
		t.Fatalf("missing id stdout = %q, want empty", out)
	}
	if !strings.HasPrefix(errOut, "error=404") || !strings.Contains(errOut, "知识条目不存在") {
		t.Fatalf("missing id stderr = %q", errOut)
	}
	if strings.Contains(errOut, "tok-123") {
		t.Fatalf("token leaked in error: %q", errOut)
	}

	ts2, srv2 := newCLITestServer(t, map[string]string{cliTestPath("/kb"): `{"error":"boom"}`})
	ts2.setStatus(cliTestPath("/kb"), http.StatusInternalServerError)
	out, errOut, code = runCLITest(t, srv2, "kb", "--q", "sql")
	if code != 1 || out != "" || !strings.HasPrefix(errOut, "error=500") || strings.Contains(errOut, "tok-123") {
		t.Fatalf("search server error: exit=%d stdout=%q stderr=%q", code, out, errOut)
	}
}

func TestCLIKBIsRegisteredAndUsageNamesIt(t *testing.T) {
	if !cliVerbNames["kb"] {
		t.Fatal("kb is not registered in cliVerbNames")
	}
	var errOut strings.Builder
	if code := runCLIWithEnv([]string{"not-a-verb"}, &strings.Builder{}, &errOut, func(string) string { return "" }); code != 2 {
		t.Fatalf("unknown verb exit = %d, want 2", code)
	}
	if !strings.Contains(errOut.String(), "/kb") {
		t.Fatalf("usage error list does not mention kb: %q", errOut.String())
	}
}

func TestCLIKBSearchHeaderGrowthNeverSkipsRowsAtOffsets9_10_99(t *testing.T) {
	const total = 119
	const pageLimit = 20
	description := strings.Repeat("情", 326)
	source := "s" + strings.Repeat("o", 234)
	for _, offset := range []int{9, 10, 99} {
		t.Run("offset="+strconv.Itoa(offset), func(t *testing.T) {
			entries := make([]kb.Brief, 0, pageLimit)
			for i := 0; i < pageLimit; i++ {
				entries = append(entries, kb.Brief{
					ID:          kbTestTacticID(offset + i),
					Title:       "标题",
					Description: description,
					Source:      source,
					HasDetail:   true,
				})
			}
			body, err := json.Marshal(kb.HitList{
				Entries:   entries,
				Revisions: map[string]string{},
				Total:     total,
				Offset:    offset,
				Limit:     pageLimit,
				HasMore:   offset+pageLimit < total,
			})
			if err != nil {
				t.Fatal(err)
			}
			_, srv := newCLITestServer(t, map[string]string{cliTestPath("/kb"): string(body)})
			out, errOut, code := runCLITest(t, srv, "kb", "--q", "tag", "--limit", strconv.Itoa(pageLimit), "--offset", strconv.Itoa(offset))
			if code != 0 {
				t.Fatalf("kb exit = %d, stderr=%q", code, errOut)
			}
			rows := kbTestRecords(t, out, "kb")
			head := kbTestOneRecord(t, out, "kb_page")
			trailer := kbTestTrailer(t, out)
			emitted := len(rows)
			if emitted == 0 || emitted >= pageLimit {
				t.Fatalf("emitted %d of %d rows, want a non-empty truncated page:\n%s", emitted, pageLimit, out)
			}
			if head["returned"] != strconv.Itoa(emitted) {
				t.Fatalf("kb_page returned=%q but only %d rows were emitted; header growth dropped rows without lowering returned:\n%s", head["returned"], emitted, out)
			}
			if head["total"] != strconv.Itoa(total) || head["offset"] != strconv.Itoa(offset) || head["limit"] != strconv.Itoa(pageLimit) || head["has_more"] != "true" {
				t.Fatalf("kb_page meta = %v\n%s", head, out)
			}
			if head["next_offset"] != strconv.Itoa(offset+emitted) {
				t.Fatalf("next_offset=%q, want offset+emitted=%d; following it would skip or repeat rows:\n%s", head["next_offset"], offset+emitted, out)
			}
			for i, row := range rows {
				if row["id"] != kbTestTacticID(offset+i) {
					t.Fatalf("row %d id=%q, want %q (rows must be contiguous from offset):\n%s", i, row["id"], kbTestTacticID(offset+i), out)
				}
			}
			if trailer["truncated"] != "true" || trailer["dropped"] != strconv.Itoa(pageLimit-emitted) || trailer["has_more"] != "true" {
				t.Fatalf("truncated trailer = %v, want dropped=%d\n%s", trailer, pageLimit-emitted, out)
			}
			if len(out) > cliMaxBytes {
				t.Fatalf("output %d bytes exceeds CLI bound %d", len(out), cliMaxBytes)
			}
		})
	}
}

func TestCLIKBIDCommandOmissionIsNeverSilent(t *testing.T) {
	entry := kb.Entry{
		ID:          "cmd-heavy",
		Title:       "命令条目",
		Description: strings.Repeat("描", 48),
		Detail:      "短正文",
		Source:      "s",
	}
	for i := 0; i < 20; i++ {
		entry.Commands = append(entry.Commands, strings.Repeat("命", 400))
	}
	body, err := json.Marshal(kb.Opened{Entry: entry, Revision: "rev-cmd"})
	if err != nil {
		t.Fatal(err)
	}
	_, srv := newCLITestServer(t, map[string]string{cliTestPath("/kb"): string(body)})
	out, errOut, code := runCLITest(t, srv, "kb", "--id", "cmd-heavy")
	if code != 0 {
		t.Fatalf("kb --id exit = %d, stderr=%q", code, errOut)
	}
	commands := kbTestRecords(t, out, "kb_command")
	if len(commands) == 0 || len(commands) >= len(entry.Commands) {
		t.Fatalf("emitted %d of %d commands, want a partial set:\n%s", len(commands), len(entry.Commands), out)
	}
	notices := kbTestRecords(t, out, "notice")
	if len(notices) != 1 {
		t.Fatalf("notice rows = %d, want 1 explicit commands omission notice:\n%s", len(notices), out)
	}
	notice := notices[0]
	for _, want := range []string{
		"commands 未完整展示",
		"共 20 条",
		fmt.Sprintf("本页展示 %d 条", len(commands)),
		"HTTP GET",
		"$API/kb?id=",
	} {
		if !strings.Contains(notice["notice"], want) {
			t.Fatalf("notice lacks %q: %v\n%s", want, notice, out)
		}
	}
	if notice["id"] != "cmd-heavy" {
		t.Fatalf("notice id = %q", notice["id"])
	}
	if details := kbTestRecords(t, out, "kb_detail"); len(details) != 1 {
		t.Fatalf("kb_detail rows = %d, want the short body when commands are omitted:\n%s", len(details), out)
	}
	trailer := kbTestTrailer(t, out)
	if trailer["truncated"] != "false" || trailer["dropped"] != "0" || trailer["has_more"] != "true" {
		t.Fatalf("command-truncated trailer = %v, want no display drop and has_more=true\n%s", trailer, out)
	}
	if len(out) > cliMaxBytes {
		t.Fatalf("output %d bytes exceeds CLI bound %d", len(out), cliMaxBytes)
	}
}

func TestCLIKBIDMetadataOverBudgetIsNotAnEmptySuccess(t *testing.T) {
	entry := kb.Entry{ID: "meta-big", Title: "标题", Description: "触发", Detail: "短正文", Source: "s"}
	meta, _ := kbMetaRecord(kbEntryMeta(entry, "rev"))
	for _, budget := range []int{len(meta) - 1, len(meta), 32} {
		rows, incomplete := planKBEntry(kb.Opened{Entry: entry, Revision: "rev"}, budget)
		if !incomplete {
			t.Fatalf("budget %d: metadata overflow was reported as complete", budget)
		}
		if len(rows) != 1 || !strings.HasPrefix(rows[0], "type=notice\t") {
			t.Fatalf("budget %d: rows = %v, want one notice instead of empty success", budget, rows)
		}
		row := kbTestSingleRecord(t, rows[0], "notice")
		if row["id"] != "meta-big" || !strings.Contains(row["notice"], "HTTP GET") || !strings.Contains(row["notice"], "$API/kb?id=") || !strings.Contains(row["notice"], "不是空条目") {
			t.Fatalf("budget %d: overflow notice does not escape to HTTP: %v", budget, row)
		}
	}
}

func TestCLIKBLongMetadataBoundaryFlagsAt81_400_401(t *testing.T) {
	for _, field := range []string{"applicability", "source", "source_refs"} {
		for _, n := range []int{81, 400, 401} {
			t.Run(field+"/"+strconv.Itoa(n), func(t *testing.T) {
				value := strings.Repeat("界", n)
				entry := kb.Entry{ID: "boundary-" + field, Title: "标题", Description: "触发", Detail: "正文", Source: "source"}
				switch field {
				case "applicability":
					entry.Applicability = value
				case "source":
					entry.Source = value
				case "source_refs":
					entry.SourceRefs = []string{value}
				}
				record, clipped := kbMetaRecord(kbEntryMeta(entry, "rev"))
				row := kbTestSingleRecord(t, record, "kb")
				if got, want := row[field], kbTestClipped(value, cliTextRunes); got != want {
					t.Fatalf("%s = %d runes, want %d runes (clipped only at the %d-rune long-field cap), got %q",
						field, len([]rune(got)), len([]rune(want)), cliTextRunes, got)
				}
				wantTruncated := n > cliTextRunes
				if row[field+"_truncated"] != cliBool(wantTruncated) {
					t.Fatalf("%s_truncated = %q, want %v", field, row[field+"_truncated"], wantTruncated)
				}
				if got := slices.Contains(clipped, field); got != wantTruncated {
					t.Fatalf("clipped fields %v: contains %s = %v, want %v", clipped, field, got, wantTruncated)
				}
			})
		}
	}
}

func TestCLIKBShortMetadataBoundaryFlags(t *testing.T) {
	for _, n := range []int{80, 81, 400, 401} {
		entry := kb.Entry{ID: "title-boundary", Title: strings.Repeat("题", n), Description: "触发", Detail: "正文", Source: "s"}
		record, clipped := kbMetaRecord(kbEntryMeta(entry, "rev"))
		row := kbTestSingleRecord(t, record, "kb")
		if row["title"] != kbTestClipped(entry.Title, cliFieldRunes) || row["title_truncated"] != cliBool(n > cliFieldRunes) {
			t.Fatalf("title len %d: value=%d runes truncated=%q", n, len([]rune(row["title"])), row["title_truncated"])
		}
		if slices.Contains(clipped, "title") != (n > cliFieldRunes) {
			t.Fatalf("title len %d: clipped=%v", n, clipped)
		}
	}
	for _, n := range []int{80, 81} {
		entry := kb.Entry{ID: "license-boundary", Title: "标题", Description: "触发", Detail: "正文", Source: "s", License: strings.Repeat("许", n)}
		record, clipped := kbMetaRecord(kbEntryMeta(entry, "rev"))
		row := kbTestSingleRecord(t, record, "kb")
		if row["license"] != kbTestClipped(entry.License, cliFieldRunes) || row["license_truncated"] != cliBool(n > cliFieldRunes) || slices.Contains(clipped, "license") != (n > cliFieldRunes) {
			t.Fatalf("license len %d: value=%d runes truncated=%q clipped=%v", n, len([]rune(row["license"])), row["license_truncated"], clipped)
		}
	}

	validID := "k" + strings.Repeat("b", 119)
	record, clipped := kbMetaRecord(kbEntryMeta(kb.Entry{ID: validID, Title: "标题", Description: "触发", Detail: "正文", Source: "s"}, "rev"))
	row := kbTestSingleRecord(t, record, "kb")
	if row["id"] != validID || row["id_truncated"] != "false" || slices.Contains(clipped, "id") {
		t.Fatalf("120-char valid id was clipped: id=%q (len %d) truncated=%q clipped=%v", row["id"], len(row["id"]), row["id_truncated"], clipped)
	}
	for _, tc := range []struct {
		n         int
		truncated bool
	}{{400, false}, {401, true}} {
		id := "k" + strings.Repeat("b", tc.n-1)
		record, clipped := kbMetaRecord(kbEntryMeta(kb.Entry{ID: id, Title: "标题", Description: "触发", Detail: "正文", Source: "s"}, "rev"))
		row := kbTestSingleRecord(t, record, "kb")
		if row["id"] != kbTestClipped(id, cliTextRunes) || row["id_truncated"] != cliBool(tc.truncated) || slices.Contains(clipped, "id") != tc.truncated {
			t.Fatalf("id len %d: value=%d runes truncated=%q clipped=%v", tc.n, len([]rune(row["id"])), row["id_truncated"], clipped)
		}
	}
}

func TestCLIKBPageEchoAndCommandClipFlags(t *testing.T) {
	for _, tc := range []struct {
		n         int
		truncated bool
	}{{80, false}, {81, false}, {400, false}, {401, true}} {
		q := strings.Repeat("搜", tc.n)
		record := kbPageRecord(&kb.HitList{Limit: 5}, q, nil)
		row := kbTestSingleRecord(t, record, "kb_page")
		if row["q"] != kbTestClipped(q, cliTextRunes) || row["q_truncated"] != cliBool(tc.truncated) {
			t.Fatalf("q len %d: value=%d runes truncated=%q", tc.n, len([]rune(row["q"])), row["q_truncated"])
		}
	}
	for _, tc := range []struct {
		n         int
		truncated bool
	}{{80, false}, {81, true}} {
		tags := []string{strings.Repeat("标", tc.n)}
		record := kbPageRecord(&kb.HitList{Limit: 5}, "", tags)
		row := kbTestSingleRecord(t, record, "kb_page")
		if row["tags"] != kbTestClipped(tags[0], cliFieldRunes) || row["tags_truncated"] != cliBool(tc.truncated) {
			t.Fatalf("tags len %d: value=%d runes truncated=%q", tc.n, len([]rune(row["tags"])), row["tags_truncated"])
		}
	}
	for _, tc := range []struct {
		n         int
		truncated bool
	}{{400, false}, {401, true}} {
		command := strings.Repeat("命", tc.n)
		record := kbCommandRecord("cmd-id", 0, command)
		row := kbTestSingleRecord(t, record, "kb_command")
		if row["command"] != kbTestClipped(command, cliTextRunes) || row["command_truncated"] != cliBool(tc.truncated) || row["id"] != "cmd-id" {
			t.Fatalf("command len %d: value=%d runes truncated=%q id=%q", tc.n, len([]rune(row["command"])), row["command_truncated"], row["id"])
		}
	}
}

func TestCLIKBProvenanceAtBuiltinLengthsAndLongIDRoundTrip(t *testing.T) {
	id := "tactic-" + strings.Repeat("k", 113)
	applicability := strings.Repeat("适", 124)
	source := strings.Repeat("源", 128)
	refs := []string{strings.Repeat("r", 200), strings.Repeat("s", 195)}
	refsText := strings.Join(refs, ",")
	brief := kb.Brief{
		ID:            id,
		Title:         "标题",
		Description:   "触发情境",
		Aliases:       []string{"别名"},
		Tags:          []string{"web"},
		Applicability: applicability,
		Source:        source,
		SourceRefs:    refs,
		License:       "CC-BY-4.0",
		HasDetail:     true,
	}
	pageBody, err := json.Marshal(kb.HitList{Entries: []kb.Brief{brief}, Revisions: map[string]string{id: "rev"}, Total: 1, Limit: 5})
	if err != nil {
		t.Fatal(err)
	}
	_, srv := newCLITestServer(t, map[string]string{cliTestPath("/kb"): string(pageBody)})
	out, errOut, code := runCLITest(t, srv, "kb", "--q", "trigger")
	if code != 0 {
		t.Fatalf("search exit = %d, stderr=%q", code, errOut)
	}
	row := kbTestOneRecord(t, out, "kb")
	for key, want := range map[string]string{
		"id": id, "id_truncated": "false",
		"applicability": applicability, "applicability_truncated": "false",
		"source": source, "source_truncated": "false",
		"source_refs": refsText, "source_refs_truncated": "false",
	} {
		if row[key] != want {
			t.Errorf("search row %s = %q, want %q", key, row[key], want)
		}
	}

	entry := kb.Entry{
		ID:            id,
		Title:         "标题",
		Description:   "触发情境",
		Detail:        "正文",
		Aliases:       []string{"别名"},
		Tags:          []string{"web"},
		Applicability: applicability,
		Source:        source,
		SourceRefs:    refs,
		License:       "CC-BY-4.0",
	}
	openedBody, err := json.Marshal(kb.Opened{Entry: entry, Revision: "rev"})
	if err != nil {
		t.Fatal(err)
	}
	ts2, srv2 := newCLITestServer(t, map[string]string{cliTestPath("/kb"): string(openedBody)})
	out, errOut, code = runCLITest(t, srv2, "kb", "--id", id)
	if code != 0 {
		t.Fatalf("id exit = %d, stderr=%q", code, errOut)
	}
	if got := kbTestQuery(t, ts2.snapshot()[0].query).Get("id"); got != id {
		t.Fatalf("--id request sent id len %d, want the full 120-char id", len(got))
	}
	head := kbTestOneRecord(t, out, "kb")
	for key, want := range map[string]string{
		"id": id, "id_truncated": "false",
		"applicability": applicability, "applicability_truncated": "false",
		"source": source, "source_truncated": "false",
		"source_refs": refsText, "source_refs_truncated": "false",
		"revision": "rev",
	} {
		if head[key] != want {
			t.Errorf("id head %s = %q, want %q", key, head[key], want)
		}
	}
	detail := kbTestOneRecord(t, out, "kb_detail")
	if detail["id"] != id {
		t.Fatalf("kb_detail id = %q (len %d), want full 120-char id", detail["id"], len(detail["id"]))
	}
	if notices := kbTestRecords(t, out, "notice"); len(notices) != 0 {
		t.Fatalf("full provenance at builtin lengths emitted notices: %v", notices)
	}
}

func TestCLIKBIDMetadataClippingEmitsHTTPEscapeNotice(t *testing.T) {
	for _, field := range []string{"applicability", "source", "source_refs"} {
		t.Run(field, func(t *testing.T) {
			value := strings.Repeat("界", 401)
			entry := kb.Entry{ID: "meta-clip", Title: "标题", Description: "触发", Detail: "短正文", Source: "s"}
			switch field {
			case "applicability":
				entry.Applicability = value
			case "source":
				entry.Source = value
			case "source_refs":
				entry.SourceRefs = []string{value}
			}
			body, err := json.Marshal(kb.Opened{Entry: entry, Revision: "rev"})
			if err != nil {
				t.Fatal(err)
			}
			_, srv := newCLITestServer(t, map[string]string{cliTestPath("/kb"): string(body)})
			out, errOut, code := runCLITest(t, srv, "kb", "--id", "meta-clip")
			if code != 0 {
				t.Fatalf("kb --id exit = %d, stderr=%q", code, errOut)
			}
			row := kbTestOneRecord(t, out, "kb")
			if row[field] != kbTestClipped(value, cliTextRunes) || row[field+"_truncated"] != "true" {
				t.Fatalf("clipped %s = %d runes, truncated=%q", field, len([]rune(row[field])), row[field+"_truncated"])
			}
			notices := kbTestRecords(t, out, "notice")
			if len(notices) != 1 {
				t.Fatalf("notice rows = %d, want 1 metadata-clipping notice:\n%s", len(notices), out)
			}
			notice := notices[0]
			for _, want := range []string{"元数据字段", field, "HTTP GET", "$API/kb?id="} {
				if !strings.Contains(notice["notice"], want) {
					t.Fatalf("metadata notice lacks %q: %v\n%s", want, notice, out)
				}
			}
			if len(kbTestRecords(t, out, "kb_detail")) != 1 {
				t.Fatalf("short body was dropped when metadata clipped:\n%s", out)
			}
			trailer := kbTestTrailer(t, out)
			if trailer["truncated"] != "false" || trailer["dropped"] != "0" || trailer["has_more"] != "true" {
				t.Fatalf("metadata-clipped trailer = %v, want has_more=true without display drops\n%s", trailer, out)
			}
			if len(out) > cliMaxBytes {
				t.Fatalf("output %d bytes exceeds CLI bound %d", len(out), cliMaxBytes)
			}
		})
	}
}
