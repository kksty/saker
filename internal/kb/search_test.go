package kb

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func searchFixture(t *testing.T, entries ...Entry) *Library {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, LocalDir), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if err := writeJSONAtomic(filepath.Join(dir, LocalDir, e.ID+".json"), e); err != nil {
			t.Fatal(err)
		}
	}
	lib, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	return lib
}

func entryIDs(entries []Entry) []string {
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		out = append(out, e.ID)
	}
	return out
}

func TestSearchFindsAliasOnlyHitThatWholeQueryScanMissed(t *testing.T) {
	lib := searchFixture(t,
		Entry{ID: "alias-only", Title: "管理口令核对", Description: "管理后台暴露默认口令时", Detail: "先核对来源与授权，再复现。", Source: "复盘", Aliases: []string{"weak admin credential"}},
		Entry{ID: "other", Title: "别的打法", Description: "无关", Detail: "无关", Source: "复盘"},
	)
	hits := lib.Search("weak admin credential", nil, 5)
	if got := strings.Join(entryIDs(hits), ","); got != "alias-only" {
		t.Fatalf("alias-only search = %q, want [alias-only]", got)
	}
}

func TestExactAliasOutranksShortTokenSubstringMatches(t *testing.T) {
	lib := searchFixture(t,
		Entry{ID: "substring-heavy", Title: "admin count 与高权限对象", Description: "admin admin", Detail: "admin mention", Source: "s"},
		Entry{ID: "exact-alias", Title: "管理面登录判据", Description: "默认凭据", Detail: "先核对登录结果", Source: "s", Aliases: []string{"admin/admin"}},
	)
	hits := lib.Search("admin/admin", nil, 5)
	if len(hits) < 1 || hits[0].ID != "exact-alias" {
		t.Fatalf("exact alias did not outrank substring matches: %v", entryIDs(hits))
	}
}

func TestSearchRequiresEveryTermAndMayMatchDifferentFields(t *testing.T) {
	lib := searchFixture(t,
		Entry{ID: "a-title", Title: "SQL injection 指南", Description: "无关", Detail: "无关", Source: "s"},
		Entry{ID: "b-alias", Title: "别名命中", Description: "无关", Detail: "无关", Source: "s", Aliases: []string{"SQL injection"}},
		Entry{ID: "c-tag", Title: "标签命中", Description: "无关", Detail: "无关", Source: "s", Tags: []string{"sql", "injection"}},
		Entry{ID: "d-mixed", Title: "混合命中", Description: "injection 场景", Detail: "无关", Source: "s", Aliases: []string{"sql"}},
		Entry{ID: "e-desc", Title: "描述命中", Description: "SQL injection 触发条件", Detail: "无关", Source: "s"},
		Entry{ID: "f-detail", Title: "正文命中", Description: "无关", Detail: "先看 sql，再看 injection。", Source: "s"},
		Entry{ID: "g-partial", Title: "只有一半", Description: "sql 单独出现，缺另一个词", Detail: "无关", Source: "s"},
	)
	hits := lib.Search("SQL-Injection", nil, 20)
	want := "b-alias,a-title,c-tag,d-mixed,e-desc,f-detail"
	if got := strings.Join(entryIDs(hits), ","); got != want {
		t.Fatalf("multi-term order = %q, want %q", got, want)
	}
	if len(lib.Search("sql 不存在的词", nil, 20)) != 0 {
		t.Fatal("an absent term did not exclude the entry")
	}
}

func TestSearchAllTermsAcrossFieldsAndTagsWithoutWholePhrase(t *testing.T) {
	lib := searchFixture(t,
		Entry{ID: "split-fields", Title: "输入点验证", Description: "发现 SQL 迹象时", Detail: "先确认数据库类型，再做注入验证。", Applicability: "只做只读回显", Source: "s"},
		Entry{ID: "wrong-only", Title: "只有 SQL", Description: "别的字段没有那个词", Detail: "无关", Source: "s"},
	)
	hits := lib.Search("SQL 注入", nil, 5)
	if len(hits) != 1 || hits[0].ID != "split-fields" {
		t.Fatalf("cross-field terms = %v", entryIDs(hits))
	}
}

func TestSearchCaseFoldsAndSplitsPunctuationForChineseAndLatin(t *testing.T) {
	lib := searchFixture(t,
		Entry{ID: "web-login", Title: "登录口弱口令", Description: "管理后台暴露时", Detail: "先核对授权。", Source: "s", Aliases: []string{"弱口令", "default password"}},
	)
	for _, q := range []string{"  DEFAULT-PASSWORD ", "弱口令", "登录口，弱口令", "登录口 default"} {
		hits := lib.Search(q, nil, 5)
		if len(hits) != 1 || hits[0].ID != "web-login" {
			t.Fatalf("q=%q hits=%v", q, entryIDs(hits))
		}
	}
	if hits := lib.Search("登录口 不存在的词", nil, 5); len(hits) != 0 {
		t.Fatalf("extra term did not exclude: %v", entryIDs(hits))
	}
	if hits := lib.Search("!!!", nil, 5); len(hits) != 1 {
		t.Fatalf("punctuation-only query should not hide entries: %v", entryIDs(hits))
	}
}

func TestSearchTagFilterIsExactFoldANDAndAcceptsCommaValues(t *testing.T) {
	lib := searchFixture(t,
		Entry{ID: "both", Title: "both", Detail: "x", Source: "s", Tags: []string{"CVE", "Web"}},
		Entry{ID: "cve-only", Title: "cve", Detail: "x", Source: "s", Tags: []string{"cve"}},
		Entry{ID: "web-only", Title: "web", Detail: "x", Source: "s", Tags: []string{"web"}},
	)
	for _, tags := range [][]string{{"cve", "web"}, {"cve,web"}, {"CVE, Web", "web"}} {
		hits := lib.Search("", tags, 20)
		if got := strings.Join(entryIDs(hits), ","); got != "both" {
			t.Fatalf("tags %v = %q, want [both]", tags, got)
		}
	}
	if hits := lib.Search("", []string{"cve", "we"}, 20); len(hits) != 0 {
		t.Fatalf("partial tag matched: %v", entryIDs(hits))
	}
	if hits := lib.Search("", []string{"cve", "web"}, 20); len(hits) != 1 {
		t.Fatalf("AND tag search = %v", entryIDs(hits))
	}
}

func TestSearchBriefsExposeWhyAndProvenanceWithoutBody(t *testing.T) {
	updated := time.Date(2026, 12, 20, 8, 30, 0, 0, time.UTC)
	lib := searchFixture(t,
		Entry{
			ID:            "brief-meta",
			Title:         "触发条件与来源样例",
			Description:   "当目标暴露管理口令时",
			Detail:        "先核对版本，再尝试默认口令。",
			Commands:      []string{"echo a", "echo b"},
			Tags:          []string{"web"},
			Aliases:       []string{"weak admin credential", "管理口令"},
			Applicability: "仅限已授权目标",
			Source:        "公开漏洞报告与演练复盘",
			SourceRefs:    []string{"https://example.test/advisory"},
			License:       "CC-BY-4.0",
			UpdatedAt:     &updated,
		},
	)
	page := lib.SearchBriefs("weak admin credential", nil, 5)
	if len(page.Entries) != 1 {
		t.Fatalf("hits = %d, want 1", len(page.Entries))
	}
	b := page.Entries[0]
	if b.ID != "brief-meta" || b.Title != "触发条件与来源样例" || b.Description != "当目标暴露管理口令时" {
		t.Fatalf("identification = %+v", b)
	}
	if strings.Join(b.Aliases, ",") != "weak admin credential,管理口令" || strings.Join(b.Tags, ",") != "web" {
		t.Fatalf("aliases/tags = %v / %v", b.Aliases, b.Tags)
	}
	if b.Applicability != "仅限已授权目标" || b.Source != "公开漏洞报告与演练复盘" || b.License != "CC-BY-4.0" {
		t.Fatalf("provenance/limits = %+v", b)
	}
	if len(b.SourceRefs) != 1 || b.SourceRefs[0] != "https://example.test/advisory" {
		t.Fatalf("source_refs = %v", b.SourceRefs)
	}
	if b.UpdatedAt == nil || !b.UpdatedAt.Equal(updated) {
		t.Fatalf("updated_at = %v", b.UpdatedAt)
	}
	if !b.HasDetail || b.NCommands != 2 {
		t.Fatalf("body announcement = has_detail %v n_commands %d", b.HasDetail, b.NCommands)
	}
	raw, err := json.Marshal(page)
	if err != nil {
		t.Fatal(err)
	}
	var decoded struct {
		Entries []map[string]any `json:"entries"`
	}
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	hit := decoded.Entries[0]
	for _, key := range []string{"id", "title", "description", "aliases", "tags", "applicability", "source", "source_refs", "license", "updated_at", "has_detail", "n_commands"} {
		if _, ok := hit[key]; !ok {
			t.Errorf("brief lost %q: %s", key, raw)
		}
	}
	for _, key := range []string{"detail", "commands"} {
		if _, ok := hit[key]; ok {
			t.Errorf("brief exposed %q: %s", key, raw)
		}
	}
}

func TestSearchBriefsOmitEmptyOptionalMetadata(t *testing.T) {
	lib := searchFixture(t, Entry{ID: "plain", Title: "plain", Description: "d", Detail: "x", Source: "s"})
	page := lib.SearchBriefs("plain", nil, 5)
	if len(page.Entries) != 1 {
		t.Fatalf("hits = %d", len(page.Entries))
	}
	raw, err := json.Marshal(page.Entries[0])
	if err != nil {
		t.Fatal(err)
	}
	var hit map[string]any
	if err := json.Unmarshal(raw, &hit); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"aliases", "license", "updated_at", "applicability", "source_refs"} {
		if _, ok := hit[key]; ok {
			t.Errorf("empty optional %q was serialized: %s", key, raw)
		}
	}
	if _, ok := hit["source"]; !ok || hit["has_detail"] != true {
		t.Fatalf("required brief fields missing: %s", raw)
	}
}

func TestSearchPagePaginatesWithTruthfulTotalAndHasMore(t *testing.T) {
	entries := make([]Entry, 0, 12)
	for i := 0; i < 12; i++ {
		entries = append(entries, Entry{
			ID:     "p-" + string(rune('a'+i)),
			Title:  "fixture tactic",
			Detail: "fixture body",
			Source: "s",
			Tags:   []string{"cve"},
		})
	}
	lib := searchFixture(t, entries...)

	first, total, err := lib.SearchPage("fixture", nil, 5, 0)
	if err != nil || len(first) != 5 || total != 12 {
		t.Fatalf("first page len=%d total=%d err=%v", len(first), total, err)
	}
	second, total, err := lib.SearchPage("fixture", nil, 5, 5)
	if err != nil || len(second) != 5 || total != 12 {
		t.Fatalf("second page len=%d total=%d err=%v", len(second), total, err)
	}
	third, total, err := lib.SearchPage("fixture", nil, 5, 10)
	if err != nil || len(third) != 2 || total != 12 {
		t.Fatalf("third page len=%d total=%d err=%v", len(third), total, err)
	}
	seen := map[string]bool{}
	for _, page := range [][]Entry{first, second, third} {
		for _, e := range page {
			if seen[e.ID] {
				t.Fatalf("entry %s repeated across pages", e.ID)
			}
			seen[e.ID] = true
		}
	}
	if len(seen) != 12 {
		t.Fatalf("paging yielded %d distinct entries, want all 12", len(seen))
	}
	for _, offset := range []int{12, 13, 1000} {
		beyond, total, err := lib.SearchPage("fixture", nil, 5, offset)
		if err != nil || len(beyond) != 0 || total != 12 {
			t.Fatalf("offset %d len=%d total=%d err=%v", offset, len(beyond), total, err)
		}
		if beyond == nil {
			t.Fatalf("offset %d returned a nil slice instead of an empty page", offset)
		}
	}
}

func TestSearchPageDefaultAndMaximumLimitStayBounded(t *testing.T) {
	entries := make([]Entry, 0, 25)
	for i := 0; i < 25; i++ {
		entries = append(entries, Entry{ID: "bulk-" + string(rune('a'+i)), Title: "bulk tactic", Detail: "body", Source: "s"})
	}
	lib := searchFixture(t, entries...)

	if got, total, err := lib.SearchPage("bulk", nil, 0, 0); err != nil || len(got) != DefaultSearchLimit || total != 25 {
		t.Fatalf("limit=0 len=%d total=%d err=%v", len(got), total, err)
	}
	if got, total, err := lib.SearchPage("bulk", nil, 50, 0); err != nil || len(got) != MaxSearchLimit || total != 25 {
		t.Fatalf("limit=50 len=%d total=%d err=%v", len(got), total, err)
	}
	if got := lib.Search("bulk", nil, 0); len(got) != DefaultSearchLimit {
		t.Fatalf("Search default limit = %d", len(got))
	}
	if _, _, err := lib.SearchPage("bulk", nil, -1, 0); !errors.Is(err, ErrInvalidPage) {
		t.Fatalf("negative limit err = %v", err)
	}
	if _, _, err := lib.SearchPage("bulk", nil, 5, -1); !errors.Is(err, ErrInvalidPage) {
		t.Fatalf("negative offset err = %v", err)
	}
}

func TestSearchBriefsPageCarriesTotalOffsetLimitAndHasMore(t *testing.T) {
	entries := make([]Entry, 0, 7)
	for i := 0; i < 7; i++ {
		entries = append(entries, Entry{ID: "page-" + string(rune('a'+i)), Title: "page tactic", Detail: "body", Source: "s", Tags: []string{"t"}})
	}
	lib := searchFixture(t, entries...)

	page, err := lib.SearchBriefsPage("page", []string{"t"}, 3, 3)
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 7 || page.Offset != 3 || page.Limit != 3 || !page.HasMore || len(page.Entries) != 3 {
		t.Fatalf("page meta = total %d offset %d limit %d has_more %v entries %d", page.Total, page.Offset, page.Limit, page.HasMore, len(page.Entries))
	}
	for _, b := range page.Entries {
		if page.Revisions[b.ID] == "" {
			t.Fatalf("page lost revision for %s", b.ID)
		}
	}
	last, err := lib.SearchBriefsPage("page", []string{"t"}, 3, 6)
	if err != nil {
		t.Fatal(err)
	}
	if last.Total != 7 || last.Offset != 6 || last.Limit != 3 || last.HasMore || len(last.Entries) != 1 {
		t.Fatalf("last page meta = %+v", last)
	}
	beyond, err := lib.SearchBriefsPage("page", []string{"t"}, 3, 70)
	if err != nil {
		t.Fatal(err)
	}
	if beyond.Total != 7 || beyond.Offset != 70 || beyond.HasMore || len(beyond.Entries) != 0 {
		t.Fatalf("beyond page meta = %+v", beyond)
	}
	if beyond.Entries == nil {
		t.Fatal("beyond page serialized entries as null instead of []")
	}
	legacy := lib.SearchBriefs("page", []string{"t"}, 3)
	if legacy.Total != 7 || legacy.Offset != 0 || legacy.Limit != 3 || !legacy.HasMore {
		t.Fatalf("SearchBriefs meta = %+v", legacy)
	}
}

func TestParsePageAcceptsDefaultsAndRejectsMalformedValues(t *testing.T) {
	if limit, offset, err := ParsePage("", ""); err != nil || limit != 0 || offset != 0 {
		t.Fatalf("defaults = %d/%d err=%v", limit, offset, err)
	}
	if limit, offset, err := ParsePage(" 5 ", " 2 "); err != nil || limit != 5 || offset != 2 {
		t.Fatalf("valid = %d/%d err=%v", limit, offset, err)
	}
	for _, tc := range [][2]string{{"abc", ""}, {"-1", ""}, {"", "abc"}, {"", "-1"}, {"3.5", ""}, {"", "1e3"}, {"999999999999999999999999", ""}} {
		if _, _, err := ParsePage(tc[0], tc[1]); !errors.Is(err, ErrInvalidPage) {
			t.Errorf("ParsePage(%q,%q) err = %v, want ErrInvalidPage", tc[0], tc[1], err)
		}
	}
}

func TestParseTagsSplitsRepeatsTrimsAndDedupesCaseFolded(t *testing.T) {
	got := ParseTags([]string{"CVE, web", "web", " sql ", "", "cve"})
	want := []string{"CVE", "web", "sql"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("ParseTags = %v, want %v", got, want)
	}
	if len(ParseTags([]string{"", " , "})) != 0 {
		t.Fatal("empty tag values survived parsing")
	}
}

func TestPublishRoundTripsAliasesAndLicenseAndClonesThem(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, LocalDir), 0o755); err != nil {
		t.Fatal(err)
	}
	l, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	entry := Entry{
		ID:            "world-aliased",
		Title:         "口令核对打法",
		Description:   "管理后台暴露默认口令时",
		Detail:        "先核对授权与来源。",
		Aliases:       []string{"weak credential", "默认口令"},
		Tags:          []string{"web"},
		Source:        "复盘",
		SourceRefs:    []string{"https://example.test/ref"},
		License:       "CC-BY-4.0",
		Applicability: "已授权目标",
	}
	c, err := l.SaveCandidate(Candidate{Entry: entry, Reason: "通用打法可复用"})
	if err != nil {
		t.Fatal(err)
	}
	candidates, err := l.Candidates()
	if err != nil || len(candidates) != 1 {
		t.Fatalf("candidates = %v err=%v", candidates, err)
	}
	candEntry := candidates[0].Entry
	if strings.Join(candEntry.Aliases, ",") != "weak credential,默认口令" || candEntry.License != "CC-BY-4.0" {
		t.Fatalf("candidate lost aliases/license: %+v", candEntry)
	}
	published, err := l.Publish(c.ID, c.Version)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(published.Aliases, ",") != "weak credential,默认口令" || published.License != "CC-BY-4.0" {
		t.Fatalf("published entry lost aliases/license: %+v", published)
	}
	raw, err := json.Marshal(published)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"aliases":["weak credential","默认口令"]`, `"license":"CC-BY-4.0"`, `"description":"管理后台暴露默认口令时"`, `"detail":"先核对授权与来源。"`} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("published JSON lacks %s: %s", want, raw)
		}
	}
	read := l.Entries()
	for i := range read {
		if read[i].ID == entry.ID {
			read[i].Aliases[0] = "mutated"
			read[i].SourceRefs[0] = "mutated"
		}
	}
	again, _ := findEntry(l.Entries(), entry.ID)
	if again.Aliases[0] != "weak credential" || again.SourceRefs[0] != "https://example.test/ref" {
		t.Fatalf("reader mutated shared aliases/source refs: %+v", again)
	}
	reopened, err := Open(filepath.Dir(l.Dir()))
	if err != nil {
		t.Fatal(err)
	}
	persisted, ok := findEntry(reopened.Entries(), entry.ID)
	if !ok || strings.Join(persisted.Aliases, ",") != "weak credential,默认口令" || persisted.License != "CC-BY-4.0" {
		t.Fatalf("aliases/license not durable: %+v ok=%v", persisted, ok)
	}
	hits := reopened.Search("weak credential", nil, 5)
	if len(hits) != 1 || hits[0].ID != entry.ID {
		t.Fatalf("published aliases not searchable after reopen: %v", entryIDs(hits))
	}
}
