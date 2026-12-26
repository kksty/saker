package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/api"
	"github.com/kksty/saker/internal/kb"
)

func newKBHubFromEntries(t *testing.T, entries ...kb.Entry) *hub {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, kb.LocalDir), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		raw, err := json.Marshal(e)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, kb.LocalDir, e.ID+".json"), raw, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	lib, err := kb.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	return &hub{cfg: hubConfig{KB: lib, KBDir: dir}}
}

func serveKBPage(t *testing.T, h *hub, target string) (int, []byte, kb.HitList) {
	t.Helper()
	rec := httptest.NewRecorder()
	h.serveKB(rec, httptest.NewRequest(http.MethodGet, target, nil))
	var page kb.HitList
	if rec.Code == http.StatusOK {
		if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
			t.Fatalf("%s: %v: %s", target, err, rec.Body.String())
		}
	}
	return rec.Code, rec.Body.Bytes(), page
}

func TestServeKBSearchPageReportsTotalAndHasMoreWithoutSilentOmission(t *testing.T) {
	entries := make([]kb.Entry, 0, 7)
	for i := 0; i < 7; i++ {
		entries = append(entries, kb.Entry{
			ID:     "page-" + string(rune('a'+i)),
			Title:  "page tactic",
			Detail: "body",
			Source: "s",
			Tags:   []string{"cve"},
		})
	}
	h := newKBHubFromEntries(t, entries...)

	seen := map[string]bool{}
	for _, tc := range []struct {
		offset   int
		limit    int
		want     int
		hasMore  bool
		nextPage bool
	}{
		{offset: 0, limit: 3, want: 3, hasMore: true, nextPage: true},
		{offset: 3, limit: 3, want: 3, hasMore: true, nextPage: true},
		{offset: 6, limit: 3, want: 1, hasMore: false},
	} {
		target := "/api/kb?q=page+tactic&limit=" + strconv.Itoa(tc.limit) + "&offset=" + strconv.Itoa(tc.offset)
		code, raw, page := serveKBPage(t, h, target)
		if code != http.StatusOK {
			t.Fatalf("%s: status %d: %s", target, code, raw)
		}
		if len(page.Entries) != tc.want || page.Total != 7 || page.Offset != tc.offset || page.Limit != tc.limit || page.HasMore != tc.hasMore {
			t.Fatalf("%s: entries=%d total=%d offset=%d limit=%d has_more=%v", target, len(page.Entries), page.Total, page.Offset, page.Limit, page.HasMore)
		}
		for _, b := range page.Entries {
			if seen[b.ID] {
				t.Fatalf("%s repeated %s", target, b.ID)
			}
			seen[b.ID] = true
			if page.Revisions[b.ID] == "" {
				t.Fatalf("%s lost revision for %s", target, b.ID)
			}
		}
	}
	if len(seen) != 7 {
		t.Fatalf("pages exposed %d of 7 entries; results were silently omitted", len(seen))
	}

	code, raw, beyond := serveKBPage(t, h, "/api/kb?q=page+tactic&limit=3&offset=99")
	if code != http.StatusOK || beyond.Total != 7 || beyond.Offset != 99 || beyond.HasMore || len(beyond.Entries) != 0 {
		t.Fatalf("beyond end: status %d page %+v raw %s", code, beyond, raw)
	}
	if !strings.Contains(string(raw), `"entries":[]`) {
		t.Fatalf("beyond end entries not []: %s", raw)
	}
	if len(beyond.Revisions) != 0 {
		t.Fatalf("beyond end shipped revisions: %v", beyond.Revisions)
	}

	code, raw, defaulted := serveKBPage(t, h, "/api/kb?q=page+tactic")
	if code != http.StatusOK || len(defaulted.Entries) != 5 || defaulted.Total != 7 || defaulted.Limit != 5 || defaulted.Offset != 0 || !defaulted.HasMore {
		t.Fatalf("default page: status %d page %+v raw %s", code, defaulted, raw)
	}
	code, raw, capped := serveKBPage(t, h, "/api/kb?q=page+tactic&limit=50")
	if code != http.StatusOK || len(capped.Entries) != 7 || capped.Limit != 20 || capped.Total != 7 || capped.HasMore {
		t.Fatalf("limit cap: status %d page %+v raw %s", code, capped, raw)
	}
	code, raw, zero := serveKBPage(t, h, "/api/kb?q=page+tactic&limit=0&offset=0")
	if code != http.StatusOK || len(zero.Entries) != 5 || zero.Limit != 5 || zero.Total != 7 {
		t.Fatalf("limit=0: status %d page %+v raw %s", code, zero, raw)
	}
}

func TestServeKBSearchRejectsMalformedLimitOffsetWith400(t *testing.T) {
	h := newKBHubFromEntries(t, kb.Entry{ID: "one", Title: "one", Description: "d", Detail: "x", Source: "s"})
	for _, tc := range []struct {
		target string
		want   string
	}{
		{"/api/kb?limit=abc", "limit 必须是非负整数"},
		{"/api/kb?limit=-1", "limit 必须是非负整数"},
		{"/api/kb?offset=abc", "offset 必须是非负整数"},
		{"/api/kb?offset=-1", "offset 必须是非负整数"},
		{"/api/kb?q=one&offset=1.5", "offset 必须是非负整数"},
	} {
		rec := httptest.NewRecorder()
		h.serveKB(rec, httptest.NewRequest(http.MethodGet, tc.target, nil))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s: status %d, want 400: %s", tc.target, rec.Code, rec.Body.String())
		}
		var body struct {
			Error string `json:"error"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || !strings.Contains(body.Error, tc.want) {
			t.Fatalf("%s: error = %q, want contains %q (raw %s)", tc.target, body.Error, tc.want, rec.Body.String())
		}
	}
	rec := httptest.NewRecorder()
	h.serveKB(rec, httptest.NewRequest(http.MethodGet, "/api/kb?id=one&limit=bad&offset=bad", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"id":"one"`) {
		t.Fatalf("id lookup should win over pagination params: %d %s", rec.Code, rec.Body.String())
	}
}

func TestServeKBSearchTagsAcceptCommaRepeatedAndSingularAlias(t *testing.T) {
	h := newKBHubFromEntries(t,
		kb.Entry{ID: "both", Title: "both", Detail: "x", Source: "s", Tags: []string{"CVE", "Web"}},
		kb.Entry{ID: "cve-only", Title: "cve-only", Detail: "x", Source: "s", Tags: []string{"cve"}},
		kb.Entry{ID: "web-only", Title: "web-only", Detail: "x", Source: "s", Tags: []string{"web"}},
	)
	for _, target := range []string{
		"/api/kb?tags=cve,web",
		"/api/kb?tags=cve&tags=web",
		"/api/kb?tag=cve&tag=web",
		"/api/kb?tags=CVE,Web&tag=web",
		"/api/kb?q=both&tags=cve,web",
	} {
		code, raw, page := serveKBPage(t, h, target)
		if code != http.StatusOK || page.Total != 1 || len(page.Entries) != 1 || page.Entries[0].ID != "both" {
			t.Fatalf("%s: status %d page %+v raw %s", target, code, page, raw)
		}
	}
	for _, target := range []string{"/api/kb?tags=cve,we", "/api/kb?tags=cve&tags=missing"} {
		code, raw, page := serveKBPage(t, h, target)
		if code != http.StatusOK || page.Total != 0 || len(page.Entries) != 0 {
			t.Fatalf("%s: status %d page %+v raw %s", target, code, page, raw)
		}
	}
}

func TestServeKBSearchBriefCarriesAliasesAndProvenanceWithoutBody(t *testing.T) {
	updated := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	h := newKBHubFromEntries(t,
		kb.Entry{
			ID:            "tactic-brief",
			Title:         "触发情境样例",
			Description:   "管理后台暴露默认口令时",
			Detail:        "先核对来源，再复现。",
			Commands:      []string{"echo a"},
			Tags:          []string{"web"},
			Aliases:       []string{"weak admin credential"},
			Applicability: "已授权目标",
			Source:        "复盘",
			SourceRefs:    []string{"https://example.test/ref"},
			License:       "CC-BY-4.0",
			UpdatedAt:     &updated,
		},
		kb.Entry{ID: "unrelated", Title: "无关", Description: "无关", Detail: "无关", Source: "s"},
	)
	code, raw, page := serveKBPage(t, h, "/api/kb?q=weak+admin+credential")
	if code != http.StatusOK || page.Total != 1 || len(page.Entries) != 1 {
		t.Fatalf("status %d page %+v raw %s", code, page, raw)
	}
	b := page.Entries[0]
	if b.ID != "tactic-brief" || b.Title != "触发情境样例" || b.Description != "管理后台暴露默认口令时" {
		t.Fatalf("identification = %+v", b)
	}
	if strings.Join(b.Aliases, ",") != "weak admin credential" || strings.Join(b.Tags, ",") != "web" {
		t.Fatalf("aliases/tags = %v / %v", b.Aliases, b.Tags)
	}
	if b.Applicability != "已授权目标" || b.Source != "复盘" || b.License != "CC-BY-4.0" {
		t.Fatalf("provenance/limits = %+v", b)
	}
	if len(b.SourceRefs) != 1 || b.SourceRefs[0] != "https://example.test/ref" || b.UpdatedAt == nil || !b.UpdatedAt.Equal(updated) {
		t.Fatalf("source_refs/updated_at = %v / %v", b.SourceRefs, b.UpdatedAt)
	}
	if !b.HasDetail || b.NCommands != 1 {
		t.Fatalf("body announcement = %v/%d", b.HasDetail, b.NCommands)
	}
	if strings.Contains(string(raw), `"detail"`) || strings.Contains(string(raw), `"commands"`) {
		t.Fatalf("brief shipped body or commands: %s", raw)
	}
}

func participantKBHandler(t *testing.T, lib *kb.Library) http.Handler {
	t.Helper()
	s := &api.Server{KB: lib}
	mux := http.NewServeMux()
	s.Register(mux)
	return mux
}

func TestServeKBAndParticipantKBSearchReturnTheSamePage(t *testing.T) {
	h := newKBHubFromEntries(t,
		kb.Entry{ID: "tactic-b", Title: "SQL injection 指南", Description: "参数化缺失时", Detail: "注意注入验证。", Aliases: []string{"sqli"}, Source: "s", Tags: []string{"cve", "web"}, License: "MIT"},
		kb.Entry{ID: "tactic-a", Title: "SQL 验证", Description: "先确认 database", Detail: "再看 injection 回显。", Source: "s", Tags: []string{"cve"}},
		kb.Entry{ID: "tactic-c", Title: "弱口令", Description: "injection 无关", Detail: "SQL 无关", Source: "s", Tags: []string{"web"}},
	)
	participant := participantKBHandler(t, h.cfg.KB)
	do := func(handler http.Handler, target string) (int, []byte) {
		req := httptest.NewRequest(http.MethodGet, target, nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec.Code, rec.Body.Bytes()
	}
	for _, target := range []string{
		"/api/kb?q=sql+injection&limit=2&offset=0",
		"/api/kb?q=sql+injection&limit=2&offset=1",
		"/api/kb?tags=cve,web&limit=2&offset=0",
		"/api/kb?tag=cve&limit=2&offset=0",
		"/api/kb?q=sql&limit=2&offset=10",
		"/api/kb?q=sql&limit=50",
		"/api/kb?limit=2",
		"/api/kb?q=",
		"/api/kb?tags=",
		"/api/kb?id=tactic-a",
		"/api/kb?id=missing",
		"/api/kb?limit=abc",
		"/api/kb?offset=-1",
	} {
		instanceCode, instanceBody := do(http.HandlerFunc(h.serveKB), target)
		participantCode, participantBody := do(participant, target)
		if instanceCode != participantCode {
			t.Errorf("%s: instance status %d, participant status %d (instance=%s participant=%s)", target, instanceCode, participantCode, instanceBody, participantBody)
			continue
		}
		var instanceValue, participantValue any
		if err := json.Unmarshal(instanceBody, &instanceValue); err != nil {
			t.Errorf("%s: instance body is not JSON: %v: %s", target, err, instanceBody)
			continue
		}
		if err := json.Unmarshal(participantBody, &participantValue); err != nil {
			t.Errorf("%s: participant body is not JSON: %v: %s", target, err, participantBody)
			continue
		}
		if !reflect.DeepEqual(instanceValue, participantValue) {
			t.Errorf("%s: instance and participant JSON differ:\ninstance:    %s\nparticipant: %s", target, instanceBody, participantBody)
		}
	}
}
