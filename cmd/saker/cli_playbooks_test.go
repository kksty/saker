package main

import (
	"encoding/json"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/retrieval"
	"github.com/kksty/saker/internal/store"
)

func playbookTestPage(playbooks ...model.Playbook) retrieval.PlaybookPage {
	return retrieval.PlaybookPage{
		Playbooks: playbooks,
		PageInfo: retrieval.PageInfo{
			Total:      len(playbooks),
			Version:    store.ReadVersion{Epoch: "ep", Seq: 7},
			HasMore:    false,
			NextCursor: "",
		},
	}
}

func playbookTestRecord(t *testing.T, line string) map[string]string {
	t.Helper()
	if !strings.HasPrefix(line, "type=") {
		t.Fatalf("not a CLI record: %q", line)
	}
	out := map[string]string{}
	for _, field := range strings.Split(line, "\t") {
		key, value, ok := strings.Cut(field, "=")
		if ok {
			out[key] = value
		}
	}
	return out
}

func playbookTestTrailer(t *testing.T, out string) map[string]string {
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
	return got
}

func playbookTestFirstRecord(t *testing.T, out, kind string) string {
	t.Helper()
	for _, line := range strings.Split(strings.TrimSuffix(out, "\n"), "\n") {
		if strings.HasPrefix(line, "type="+kind+"\t") || line == "type="+kind {
			return line
		}
	}
	t.Fatalf("output has no type=%s row:\n%s", kind, out)
	return ""
}

func TestCLIPlaybooksTableReadsTheKnowledgeTable(t *testing.T) {
	rows := []model.Playbook{
		{ID: "pb_redis", Title: "Redis 未授权", When: "目标有 6379 且版本较旧时", Status: model.PlaybookCandidate,
			Origin: model.PlaybookFromExecutor, IntentID: "in_1", ContentVersion: 2,
			Tags: []string{"redis", "auth"}, SourceChanged: true, ContentChanged: false,
			Archived: false, UpdatedAt: time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)},
		{ID: "pb_old", Title: "旧读法", When: "已归档", Status: model.PlaybookRetired,
			Origin: model.PlaybookFromCommander, Archived: true, UpdatedAt: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)},
	}
	page := playbookTestPage(rows...)
	page.HasMore = true
	page.NextCursor = "cur-next"
	body, err := json.Marshal(page)
	if err != nil {
		t.Fatal(err)
	}
	ts, srv := newCLITestServer(t, map[string]string{cliTestPath("/playbooks"): string(body)})
	_ = ts

	out, errOut, code := runCLITest(t, srv, "playbooks",
		"--q", "redis", "--tag", "auth", "--status", "candidate", "--archived", "include",
		"--limit", "2", "--cursor", "cur-prev")
	if code != 0 {
		t.Fatalf("playbooks exit = %d, stderr=%q\n%s", code, errOut, out)
	}
	req := ts.snapshot()
	if len(req) != 1 {
		t.Fatalf("requests = %d, want 1: %#v", len(req), req)
	}
	if req[0].path != cliTestPath("/playbooks") {
		t.Fatalf("path = %q, want knowledge table", req[0].path)
	}
	q, err := url.ParseQuery(req[0].query)
	if err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]string{
		"q": "redis", "tag": "auth", "status": "candidate", "archived": "include",
		"limit": "2", "cursor": "cur-prev", "projection": "index",
	} {
		if got := q.Get(key); got != want {
			t.Errorf("query %s = %q, want %q (raw=%q)", key, got, want, req[0].query)
		}
	}
	head := playbookTestRecord(t, playbookTestFirstRecord(t, out, "page"))
	for key, want := range map[string]string{
		"scope": "playbooks", "mode": "table", "q": "redis", "tag": "auth",
		"status": "candidate", "archived": "include", "total": "2", "epoch": "ep", "seq": "7",
	} {
		if head[key] != want {
			t.Errorf("page %s = %q, want %q\n%s", key, head[key], want, out)
		}
	}
	if !strings.Contains(out, "type=playbook\tid=pb_redis\tstatus=candidate") {
		t.Fatalf("first knowledge row is missing the derived status/identity:\n%s", out)
	}
	if !strings.Contains(out, "\tsource_changed=true\tcontent_changed=false\t") {
		t.Fatalf("table row lost its source/content state flags:\n%s", out)
	}
	if !strings.Contains(out, "\twhen_truncated=false\twhen=目标有 6379 且版本较旧时") {
		t.Fatalf("table row lost the applicability text:\n%s", out)
	}
	trailer := playbookTestTrailer(t, out)
	if trailer["has_more"] != "true" || trailer["next_cursor"] != "cur-next" || trailer["truncated"] != "false" {
		t.Fatalf("table trailer = %v\n%s", trailer, out)
	}
}

func TestCLIPlaybooksTableDefaultsToUnarchivedAndPrintsEmptyPage(t *testing.T) {
	page := playbookTestPage()
	body, err := json.Marshal(page)
	if err != nil {
		t.Fatal(err)
	}
	ts, srv := newCLITestServer(t, map[string]string{cliTestPath("/playbooks"): string(body)})
	out, errOut, code := runCLITest(t, srv, "playbooks")
	if code != 0 {
		t.Fatalf("playbooks exit = %d, stderr=%q", code, errOut)
	}
	req := ts.snapshot()
	if len(req) != 1 {
		t.Fatalf("requests = %d, want 1", len(req))
	}
	q, err := url.ParseQuery(req[0].query)
	if err != nil {
		t.Fatal(err)
	}
	if got := q.Get("archived"); got != "exclude" {
		t.Fatalf("default archived = %q, want exclude (query=%q)", got, req[0].query)
	}
	if got := q.Get("limit"); got != "10" {
		t.Fatalf("default limit = %q, want 10", got)
	}
	if got := q.Get("projection"); got != "index" {
		t.Fatalf("table projection = %q, want index (query=%q)", got, req[0].query)
	}
	head := playbookTestRecord(t, playbookTestFirstRecord(t, out, "page"))
	if head["archived"] != "exclude" || head["total"] != "0" {
		t.Fatalf("empty page header = %v\n%s", head, out)
	}
	if strings.Contains(out, "\ntype=playbook\t") {
		t.Fatalf("empty knowledge table emitted a row:\n%s", out)
	}
}

func TestCLIPlaybooksRecallUsesIntentRanking(t *testing.T) {
	page := retrieval.ExperiencePage{
		Candidates: []retrieval.Experience{
			{
				Playbook: model.Playbook{ID: "pb_redis", Title: "Redis 未授权", When: "优先看 6379", Status: model.PlaybookCandidate, Outcome: model.PlaybookSuccess, ContentChanged: true},
				Score:    5, Match: "missing", MissingTags: []string{"auth"}, SupportingFacts: []string{"f_1", "f_2"},
				Method: "recorded_graph",
				Structure: retrieval.PatternResult{State: "matched", Bindings: map[string]string{
					"source": "fact:f_1",
					"step":   "intent:in_1",
				}},
				TacticReference: true,
			},
			{
				Playbook: model.Playbook{ID: "pb_other", Title: "其他打法", When: "另一个现场", Status: model.PlaybookConfirmed, Outcome: model.PlaybookSuccess},
				Score:    0, Match: "unspecified",
			},
		},
		PageInfo: retrieval.PageInfo{Total: 2, Version: store.ReadVersion{Epoch: "ep", Seq: 9}},
	}
	body, err := json.Marshal(page)
	if err != nil {
		t.Fatal(err)
	}
	ts, srv := newCLITestServer(t, map[string]string{cliTestPath("/experience"): string(body)})
	out, errOut, code := runCLITest(t, srv, "playbooks", "--intent", "in_1", "--q", "redis", "--limit", "2", "--cursor", "cur-recall")
	if code != 0 {
		t.Fatalf("recall exit = %d, stderr=%q\n%s", code, errOut, out)
	}
	req := ts.snapshot()
	if len(req) != 1 || req[0].path != cliTestPath("/experience") {
		t.Fatalf("recall requests = %#v", req)
	}
	q, err := url.ParseQuery(req[0].query)
	if err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]string{"intent": "in_1", "q": "redis", "limit": "2", "cursor": "cur-recall", "projection": "index"} {
		if got := q.Get(key); got != want {
			t.Errorf("query %s = %q, want %q", key, got, want)
		}
	}
	head := playbookTestRecord(t, playbookTestFirstRecord(t, out, "page"))
	if head["mode"] != "recall" || head["intent"] != "in_1" || head["total"] != "2" {
		t.Fatalf("recall page header = %v\n%s", head, out)
	}
	if !strings.Contains(out, "type=playbook\tid=pb_redis\tstatus=candidate\ttitle=Redis 未授权\tscore=5\tmatch=missing") {
		t.Fatalf("candidate row lost score/match:\n%s", out)
	}
	if !strings.Contains(out, "\tmatch_method=recorded_graph\tstructure_state=matched\tbindings=source=fact:f_1,step=intent:in_1\tbindings_truncated=false") {
		t.Fatalf("candidate row lost structure/bindings:\n%s", out)
	}
	if !strings.Contains(out, "\tmissing_tags=auth\tmissing_tags_truncated=false\tsupporting_facts=f_1,f_2") {
		t.Fatalf("candidate row lost match signals:\n%s", out)
	}
	if !strings.Contains(out, "\tsource_changed=false\tcontent_changed=true\ttactic_reference=true") {
		t.Fatalf("candidate row lost state flags or tactic reference:\n%s", out)
	}
}

func TestCLIPlaybooksDetailWindowsLongDocAndPrintsSource(t *testing.T) {
	longDoc := "START" + strings.Repeat("abcdefghij", 3000) + "END"
	p := model.Playbook{
		ID: "pb_1", Title: "大正文打法", When: "适用时", Doc: longDoc,
		Status: model.PlaybookCandidate, Outcome: model.PlaybookSuccess,
		Origin: model.PlaybookFromExecutor, IntentID: "in_src", ContentVersion: 4,
		Tags: []string{"成品", "auth"}, RequiredTags: []string{"auth"},
		FromFactIDs: []string{"f_a", "f_b"}, FromFactClaims: map[string]uint64{"f_a": 2},
		SourceRunID: "r_src", SourceChanged: true, ContentChanged: true,
		SourceChange: "来源事实 f_a 已更新", ContentChange: "当前内容已改写",
		UpdatedAt: time.Date(2026, 12, 17, 11, 0, 0, 0, time.UTC),
	}
	body, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	ts, srv := newCLITestServer(t, map[string]string{cliTestPath("/playbooks/pb_1"): string(body)})
	_ = ts

	var full strings.Builder
	offset := 0
	pages := 0
	for {
		args := []string{"playbooks", "--id", "pb_1"}
		if offset > 0 {
			args = append(args, "--doc-offset", strconv.Itoa(offset))
		}
		out, errOut, code := runCLITest(t, srv, args...)
		if code != 0 {
			t.Fatalf("detail exit = %d, stderr=%q\n%s", code, errOut, out)
		}
		if pages == 0 {
			head := playbookTestRecord(t, playbookTestFirstRecord(t, out, "playbook"))
			if head["id"] != "pb_1" || head["title"] != "大正文打法" || head["status"] != "candidate" || head["content_version"] != "4" {
				t.Fatalf("playbook head = %v\n%s", head, out)
			}
			source := playbookTestRecord(t, playbookTestFirstRecord(t, out, "playbook_source"))
			if source["playbook"] != "pb_1" || source["from_facts"] != "f_a@2,f_b" || source["from_facts_count"] != "2" || source["source_run_id"] != "r_src" {
				t.Fatalf("source row = %v\n%s", source, out)
			}
			if source["source_changed"] != "true" || source["content_changed"] != "true" || source["source_change"] != "来源事实 f_a 已更新" {
				t.Fatalf("source state row = %v\n%s", source, out)
			}
		}
		doc := playbookTestRecord(t, playbookTestFirstRecord(t, out, "playbook_doc"))
		full.WriteString(doc["doc"])
		if doc["has_more"] != "true" {
			break
		}
		offset, err = strconv.Atoi(doc["next_offset"])
		if err != nil || offset <= 0 {
			t.Fatalf("invalid continuation offset %q\n%s", doc["next_offset"], out)
		}
		if !strings.Contains(out, "doc_offset="+doc["next_offset"]) {
			t.Fatalf("continuation notice does not name the next offset:\n%s", out)
		}
		trailer := playbookTestTrailer(t, out)
		if trailer["truncated"] != "false" || trailer["has_more"] != "false" || trailer["next_cursor"] != "" {
			t.Fatalf("detail trailer while continuing = %v", trailer)
		}
		pages++
		if pages > 20 {
			t.Fatalf("detail did not finish in 20 pages")
		}
	}
	if got := full.String(); got != cliClean(longDoc) {
		t.Fatalf("reassembled doc differs: got %d bytes, want %d bytes", len(got), len(cliClean(longDoc)))
	}
	finalOut, _, _ := runCLITest(t, srv, "playbooks", "--id", "pb_1", "--doc-offset", strconv.Itoa(offset))
	trailer := playbookTestTrailer(t, finalOut)
	if trailer["truncated"] != "false" || trailer["has_more"] != "false" || trailer["next_cursor"] != "" {
		t.Fatalf("final detail trailer = %v", trailer)
	}
}

func TestCLIPlaybooksDocWindowHonorsOffsetsAndEmptyDoc(t *testing.T) {
	p := model.Playbook{ID: "pb_win", Title: "窗口", Doc: "0123456789", Status: model.PlaybookCandidate}
	body, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	ts, srv := newCLITestServer(t, map[string]string{cliTestPath("/playbooks/pb_win"): string(body)})
	out, errOut, code := runCLITest(t, srv, "playbooks", "--id", "pb_win", "--doc-offset", "2", "--doc-limit", "3")
	if code != 0 {
		t.Fatalf("window exit = %d, stderr=%q", code, errOut)
	}
	req := ts.snapshot()
	if len(req) != 1 || req[0].query != "projection=read" {
		t.Fatalf("detail request = %#v, want projection=read", req)
	}
	doc := playbookTestRecord(t, playbookTestFirstRecord(t, out, "playbook_doc"))
	if doc["bytes"] != "10" || doc["offset"] != "2" || doc["returned"] != "3" || doc["doc"] != "234" || doc["has_more"] != "true" || doc["next_offset"] != "5" {
		t.Fatalf("explicit doc window = %v\n%s", doc, out)
	}
	if !strings.Contains(out, "doc_offset=5") {
		t.Fatalf("explicit window continuation notice lacks next offset:\n%s", out)
	}

	empty := model.Playbook{ID: "pb_empty", Title: "空正文", Status: model.PlaybookCandidate}
	body, err = json.Marshal(empty)
	if err != nil {
		t.Fatal(err)
	}
	_, srv2 := newCLITestServer(t, map[string]string{cliTestPath("/playbooks/pb_empty"): string(body)})
	out, errOut, code = runCLITest(t, srv2, "playbooks", "--id", "pb_empty")
	if code != 0 {
		t.Fatalf("empty detail exit = %d, stderr=%q", code, errOut)
	}
	doc = playbookTestRecord(t, playbookTestFirstRecord(t, out, "playbook_doc"))
	if doc["bytes"] != "0" || doc["returned"] != "0" || doc["has_more"] != "false" || doc["next_offset"] != "" || doc["doc"] != "" {
		t.Fatalf("empty doc window = %v\n%s", doc, out)
	}
}

func TestCLIPlaybooksArgumentErrorsAndMissingID(t *testing.T) {
	ts, srv := newCLITestServer(t, map[string]string{cliTestPath("/playbooks/pb_1"): `{}`})
	cases := [][]string{
		{"playbooks", "--id", "pb_1", "--q", "redis"},
		{"playbooks", "--id", "pb_1", "--limit", "1"},
		{"playbooks", "--doc-offset", "1"},
		{"playbooks", "--doc-limit", "1"},
		{"playbooks", "--intent", "in_1", "--tag", "auth"},
		{"playbooks", "--status", "unknown"},
		{"playbooks", "--archived", "maybe"},
		{"playbooks", "--limit", "-1"},
		{"playbooks", "--id", "pb_1", "--doc-limit", "-1"},
	}
	for _, args := range cases {
		out, errOut, code := runCLITest(t, srv, args...)
		if code != 2 {
			t.Errorf("args %v exit = %d, want 2\nstdout=%q\nstderr=%q", args, code, out, errOut)
		}
		if !strings.Contains(errOut, "error=invalid_args") {
			t.Errorf("args %v stderr = %q, want invalid_args", args, errOut)
		}
	}
	if n := len(ts.snapshot()); n != 0 {
		t.Fatalf("invalid arguments made %d API requests", n)
	}

	missingRoutes := map[string]string{}
	_, srvMissing := newCLITestServer(t, missingRoutes)
	out, errOut, code := runCLITest(t, srvMissing, "playbooks", "--id", "pb_missing")
	if code != 1 {
		t.Fatalf("missing id exit = %d, want 1; stdout=%q stderr=%q", code, out, errOut)
	}
	if !strings.Contains(errOut, "读取打法 pb_missing 失败") || !strings.Contains(errOut, "404") {
		t.Fatalf("missing id error = %q", errOut)
	}
}
