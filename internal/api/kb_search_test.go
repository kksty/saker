package api

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/kb"
)

func worldKBLibrary(t *testing.T, entries ...kb.Entry) *kb.Library {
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
	return lib
}

func worldKBSearch(t *testing.T, s *Server, target string) (int, []byte, kb.HitList) {
	t.Helper()
	rec := call(t, s, http.MethodGet, target, nil)
	var page kb.HitList
	if rec.Code == http.StatusOK {
		if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
			t.Fatalf("%s: %v: %s", target, err, rec.Body.String())
		}
	}
	return rec.Code, rec.Body.Bytes(), page
}

func TestWorldKBSearchUsesAliasesMultiTermAndBriefProvenance(t *testing.T) {
	s, _ := newBindingServer(t)
	updated := time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)
	s.KB = worldKBLibrary(t,
		kb.Entry{
			ID:            "tactic-sqli",
			Title:         "输入点验证",
			Description:   "参数化缺失迹象出现时",
			Detail:        "先确认数据库类型，再验证。",
			Commands:      []string{"echo a"},
			Aliases:       []string{"SQL injection", "SQLi"},
			Tags:          []string{"web"},
			Applicability: "只读回显目标",
			Source:        "公开报告与复盘",
			SourceRefs:    []string{"https://example.test/ref"},
			License:       "CC-BY-4.0",
			UpdatedAt:     &updated,
		},
		kb.Entry{ID: "unrelated", Title: "无关打法", Description: "无关", Detail: "无关", Source: "s"},
	)

	for _, target := range []string{
		"/api/kb?q=SQL+injection&limit=5",
		"/api/kb?q=sqli",
		"/api/kb?q=sql+只读", // terms match different fields (alias and applicability)
	} {
		code, raw, page := worldKBSearch(t, s, target)
		if code != http.StatusOK {
			t.Fatalf("%s: status %d: %s", target, code, raw)
		}
		if page.Total != 1 || page.Offset != 0 || page.Limit != 5 || page.HasMore || len(page.Entries) != 1 {
			t.Fatalf("%s: page meta = total %d offset %d limit %d has_more %v entries %d", target, page.Total, page.Offset, page.Limit, page.HasMore, len(page.Entries))
		}
		b := page.Entries[0]
		if b.ID != "tactic-sqli" || b.Title != "输入点验证" || b.Description != "参数化缺失迹象出现时" {
			t.Fatalf("%s: identification = %+v", target, b)
		}
		if strings.Join(b.Aliases, ",") != "SQL injection,SQLi" || strings.Join(b.Tags, ",") != "web" {
			t.Fatalf("%s: aliases/tags = %v / %v", target, b.Aliases, b.Tags)
		}
		if b.Applicability != "只读回显目标" || b.Source != "公开报告与复盘" || b.License != "CC-BY-4.0" {
			t.Fatalf("%s: provenance/limits = %+v", target, b)
		}
		if len(b.SourceRefs) != 1 || b.SourceRefs[0] != "https://example.test/ref" {
			t.Fatalf("%s: source_refs = %v", target, b.SourceRefs)
		}
		if b.UpdatedAt == nil || !b.UpdatedAt.Equal(updated) {
			t.Fatalf("%s: updated_at = %v", target, b.UpdatedAt)
		}
		if !b.HasDetail || b.NCommands != 1 {
			t.Fatalf("%s: body announcement = %v/%d", target, b.HasDetail, b.NCommands)
		}
		if page.Revisions["tactic-sqli"] == "" {
			t.Fatalf("%s: lost revision", target)
		}
		if strings.Contains(string(raw), `"detail"`) || strings.Contains(string(raw), `"commands"`) {
			t.Fatalf("%s: brief shipped the body: %s", target, raw)
		}
	}

	code, raw, page := worldKBSearch(t, s, "/api/kb?q=SQL+missingterm")
	if code != http.StatusOK || page.Total != 0 || len(page.Entries) != 0 || page.HasMore {
		t.Fatalf("missing term: status %d page %+v raw %s", code, page, raw)
	}
	if !strings.Contains(string(raw), `"entries":[]`) {
		t.Fatalf("empty hit list is not an array: %s", raw)
	}
}

func TestWorldKBSearchPaginatesWithoutSilentOmission(t *testing.T) {
	s, _ := newBindingServer(t)
	entries := make([]kb.Entry, 0, 7)
	for i := 0; i < 7; i++ {
		entries = append(entries, kb.Entry{
			ID:     "p-" + string(rune('a'+i)),
			Title:  "fixture tactic",
			Detail: "body",
			Source: "s",
			Tags:   []string{"cve"},
		})
	}
	s.KB = worldKBLibrary(t, entries...)

	seen := map[string]bool{}
	for offset, want := range map[int]int{0: 3, 3: 3, 6: 1} {
		code, raw, page := worldKBSearch(t, s, "/api/kb?q=fixture&limit=3&offset="+strconv.Itoa(offset))
		if code != http.StatusOK {
			t.Fatalf("offset %d: status %d: %s", offset, code, raw)
		}
		if len(page.Entries) != want || page.Total != 7 || page.Offset != offset || page.Limit != 3 {
			t.Fatalf("offset %d: entries=%d total=%d offset=%d limit=%d", offset, len(page.Entries), page.Total, page.Offset, page.Limit)
		}
		if page.HasMore != (offset+want < 7) {
			t.Fatalf("offset %d: has_more=%v", offset, page.HasMore)
		}
		for _, b := range page.Entries {
			if seen[b.ID] {
				t.Fatalf("offset %d repeated %s", offset, b.ID)
			}
			seen[b.ID] = true
			if page.Revisions[b.ID] == "" {
				t.Fatalf("offset %d lost revision for %s", offset, b.ID)
			}
		}
	}
	if len(seen) != 7 {
		t.Fatalf("pagination exposed %d of 7 entries", len(seen))
	}

	code, raw, beyond := worldKBSearch(t, s, "/api/kb?q=fixture&limit=3&offset=30")
	if code != http.StatusOK || beyond.Total != 7 || beyond.Offset != 30 || beyond.Limit != 3 || beyond.HasMore || len(beyond.Entries) != 0 {
		t.Fatalf("beyond end: status %d page %+v raw %s", code, beyond, raw)
	}
	if !strings.Contains(string(raw), `"entries":[]`) {
		t.Fatalf("beyond end entries not []: %s", raw)
	}
	if len(beyond.Revisions) != 0 {
		t.Fatalf("beyond end shipped revisions: %v", beyond.Revisions)
	}

	code, raw, defaulted := worldKBSearch(t, s, "/api/kb?q=fixture")
	if code != http.StatusOK || len(defaulted.Entries) != 5 || defaulted.Total != 7 || defaulted.Limit != 5 || defaulted.Offset != 0 || !defaulted.HasMore {
		t.Fatalf("default page: status %d page %+v raw %s", code, defaulted, raw)
	}
	code, raw, capped := worldKBSearch(t, s, "/api/kb?q=fixture&limit=50")
	if code != http.StatusOK || len(capped.Entries) != 7 || capped.Limit != 20 || capped.Total != 7 || capped.HasMore {
		t.Fatalf("limit cap: status %d page %+v raw %s", code, capped, raw)
	}
	code, raw, zero := worldKBSearch(t, s, "/api/kb?q=fixture&limit=0&offset=0")
	if code != http.StatusOK || len(zero.Entries) != 5 || zero.Limit != 5 || zero.Total != 7 {
		t.Fatalf("limit=0: status %d page %+v raw %s", code, zero, raw)
	}
}

func TestWorldKBSearchRejectsMalformedPaginationWith400(t *testing.T) {
	s, _ := newBindingServer(t)
	s.KB = worldKBLibrary(t, kb.Entry{ID: "one", Title: "one", Description: "d", Detail: "x", Source: "s"})
	for _, tc := range []struct {
		target string
		want   string
	}{
		{"/api/kb?limit=abc", "limit 必须是非负整数"},
		{"/api/kb?limit=-1", "limit 必须是非负整数"},
		{"/api/kb?offset=abc", "offset 必须是非负整数"},
		{"/api/kb?offset=-1", "offset 必须是非负整数"},
		{"/api/kb?q=one&limit=1.5", "limit 必须是非负整数"},
	} {
		code, raw, _ := worldKBSearch(t, s, tc.target)
		if code != http.StatusBadRequest {
			t.Fatalf("%s: status %d, want 400: %s", tc.target, code, raw)
		}
		var body struct {
			Error string `json:"error"`
		}
		if err := json.Unmarshal(raw, &body); err != nil || !strings.Contains(body.Error, tc.want) {
			t.Fatalf("%s: error = %q, want contains %q (raw %s)", tc.target, body.Error, tc.want, raw)
		}
	}
	if code, _, page := worldKBSearch(t, s, "/api/kb?q=one&limit=&offset="); code != http.StatusOK || page.Total != 1 || page.Limit != 5 {
		t.Fatalf("empty params should use defaults: status %d page %+v", code, page)
	}
}

func TestWorldKBSearchTagsAcceptRepeatedCommaAndAlias(t *testing.T) {
	s, _ := newBindingServer(t)
	s.KB = worldKBLibrary(t,
		kb.Entry{ID: "both", Title: "both", Detail: "x", Source: "s", Tags: []string{"CVE", "Web"}},
		kb.Entry{ID: "cve-only", Title: "cve-only", Detail: "x", Source: "s", Tags: []string{"cve"}},
		kb.Entry{ID: "web-only", Title: "web-only", Detail: "x", Source: "s", Tags: []string{"web"}},
	)
	for _, target := range []string{
		"/api/kb?tags=cve,web",
		"/api/kb?tags=cve&tags=web",
		"/api/kb?tags=CVE,Web&tags=WEB",
		"/api/kb?tag=cve&tag=web",
		"/api/kb?tags=cve,web&tag=cve",
	} {
		code, raw, page := worldKBSearch(t, s, target)
		if code != http.StatusOK || page.Total != 1 || len(page.Entries) != 1 || page.Entries[0].ID != "both" {
			t.Fatalf("%s: status %d page %+v raw %s", target, code, page, raw)
		}
	}
	for _, target := range []string{"/api/kb?tags=cve,we", "/api/kb?tags=cve&tags=missing"} {
		code, raw, page := worldKBSearch(t, s, target)
		if code != http.StatusOK || page.Total != 0 || len(page.Entries) != 0 {
			t.Fatalf("%s: status %d page %+v raw %s", target, code, page, raw)
		}
	}
}

func TestWorldKBCandidateRoundTripsAliasesAndLicenseAndUsesTacticWording(t *testing.T) {
	s, _ := newBindingServer(t)
	s.KB = worldKBLibrary(t)
	payload := map[string]any{
		"entry": kb.Entry{
			ID:          "world-aliased",
			Title:       "口令核对打法",
			Description: "管理后台暴露默认口令时",
			Detail:      "先核对授权与来源。",
			Aliases:     []string{"weak credential", "默认口令"},
			Tags:        []string{"web"},
			Source:      "复盘",
			SourceRefs:  []string{"https://example.test/ref"},
			License:     "CC-BY-4.0",
		},
		"reason": "通用打法可沉淀",
	}
	rec := call(t, s, http.MethodPost, "/api/kb/candidates", payload)
	if rec.Code != http.StatusCreated {
		t.Fatalf("nominate status %d: %s", rec.Code, rec.Body.String())
	}
	var c kb.Candidate
	if err := json.Unmarshal(rec.Body.Bytes(), &c); err != nil {
		t.Fatal(err)
	}
	if strings.Join(c.Entry.Aliases, ",") != "weak credential,默认口令" || c.Entry.License != "CC-BY-4.0" {
		t.Fatalf("candidate lost aliases/license: %+v", c.Entry)
	}
	if _, err := s.KB.Publish(c.ID, c.Version); err != nil {
		t.Fatal(err)
	}
	code, raw, page := worldKBSearch(t, s, "/api/kb?q=weak+credential")
	if code != http.StatusOK || page.Total != 1 || page.Entries[0].ID != "world-aliased" {
		t.Fatalf("published alias not searchable: status %d page %+v raw %s", code, page, raw)
	}
	if page.Entries[0].License != "CC-BY-4.0" {
		t.Fatalf("search brief lost license: %+v", page.Entries[0])
	}
	opened := call(t, s, http.MethodGet, "/api/kb?id=world-aliased", nil)
	if opened.Code != http.StatusOK {
		t.Fatalf("open status %d: %s", opened.Code, opened.Body.String())
	}
	var one kb.Opened
	if err := json.Unmarshal(opened.Body.Bytes(), &one); err != nil {
		t.Fatal(err)
	}
	if one.Entry.Detail != "先核对授权与来源。" || strings.Join(one.Entry.Aliases, ",") != "weak credential,默认口令" || one.Entry.License != "CC-BY-4.0" || one.Revision == "" {
		t.Fatalf("opened entry lost fields: %+v revision %q", one.Entry, one.Revision)
	}

	missingDescription := map[string]any{"entry": kb.Entry{ID: "bad-entry", Title: "标题", Detail: "正文", Source: "s"}, "reason": "通用打法"}
	rec = call(t, s, http.MethodPost, "/api/kb/candidates", missingDescription)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("missing description status %d: %s", rec.Code, rec.Body.String())
	}
	if body := rec.Body.String(); !strings.Contains(body, "触发情境") || strings.Contains(body, "事实正文") {
		t.Fatalf("validation still uses fact framing: %s", body)
	}
	missingReason := map[string]any{"entry": kb.Entry{ID: "bad-reason", Title: "标题", Description: "触发", Detail: "正文", Source: "s"}}
	rec = call(t, s, http.MethodPost, "/api/kb/candidates", missingReason)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("missing reason status %d: %s", rec.Code, rec.Body.String())
	}
	if body := rec.Body.String(); !strings.Contains(body, "通用打法") || strings.Contains(body, "跨项目使用") {
		t.Fatalf("reason validation still uses cross-project framing: %s", body)
	}
}
