package vulnlib

import (
	"errors"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestFilterFromQuery(t *testing.T) {
	f, err := FilterFromQuery(url.Values{"unknown": {"123"}})
	if err != nil {
		t.Fatalf("empty query: %v", err)
	}
	if f.Sort != SortTime || f.Page != 1 || f.PageSize != DefaultPageSize || f.Project != "" || f.Q != "" || f.Label != "" || f.Severity != "" {
		t.Fatalf("default filter = %+v", f)
	}

	f, err = FilterFromQuery(url.Values{
		"project":  {"acme"},
		"q":        {"sql"},
		"label":    {LabelConfirmed},
		"severity": {"HIGH"},
		"sort":     {SortSeverity},
		"page":     {"2"},
		"limit":    {"200"},
	})
	if err != nil {
		t.Fatalf("valid query: %v", err)
	}
	if f.Project != "acme" || f.Q != "sql" || f.Label != LabelConfirmed || f.Severity != "high" || f.Sort != SortSeverity || f.Page != 2 || f.PageSize != 200 {
		t.Fatalf("parsed filter = %+v", f)
	}

	f, err = FilterFromQuery(url.Values{"page_size": {"25"}, "limit": {"200"}, "severity": {"none"}})
	if err != nil {
		t.Fatalf("page_size + limit: %v", err)
	}
	if f.PageSize != 25 || f.Severity != SeverityNone {
		t.Fatalf("got PageSize=%d Severity=%q, want 25 and none", f.PageSize, f.Severity)
	}

	badCases := []struct {
		name      string
		values    url.Values
		wantParam string
	}{
		{"bad label", url.Values{"label": {"unverified"}}, "label"},
		{"bad severity", url.Values{"severity": {"severe"}}, "severity"},
		{"bad sort", url.Values{"sort": {"title"}}, "sort"},
		{"page zero", url.Values{"page": {"0"}}, "page"},
		{"page negative", url.Values{"page": {"-1"}}, "page"},
		{"page non-int", url.Values{"page": {"abc"}}, "page"},
		{"page_size zero", url.Values{"page_size": {"0"}}, "page_size"},
		{"page_size over max", url.Values{"page_size": {"501"}}, "page_size"},
		{"limit over max", url.Values{"limit": {"501"}}, "page_size"},
		{"page_size non-int", url.Values{"page_size": {"x"}}, "page_size"},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := FilterFromQuery(tc.values)
			var qe *QueryError
			if !errors.As(err, &qe) {
				t.Fatalf("err = %v, want *QueryError", err)
			}
			if qe.Param != tc.wantParam {
				t.Fatalf("QueryError.Param = %q, want %q", qe.Param, tc.wantParam)
			}
		})
	}
}

func TestQueryFilterSortPaginateAndCounts(t *testing.T) {
	root := t.TempDir()
	t1 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	t2 := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	raw := `{
  "version": 1,
  "vulns": [
    {"id": "gv_01", "project_id": "acme", "source_id": "f1", "title": "SQL 注入 A", "severity": "high", "label": "confirmed", "created_at": "` + t1.Format(time.RFC3339) + `", "updated_at": "` + t1.Format(time.RFC3339) + `"},
    {"id": "gv_02", "project_id": "acme", "source_id": "f2", "title": "SQL 注入 B", "severity": "critical", "label": "confirmed", "created_at": "` + t1.Format(time.RFC3339) + `", "updated_at": "` + t1.Format(time.RFC3339) + `"},
    {"id": "gv_03", "project_id": "acme", "source_id": "f3", "title": "未分级问题", "severity": "", "label": "pending", "created_at": "` + t2.Format(time.RFC3339) + `", "updated_at": "` + t2.Format(time.RFC3339) + `"},
    {"id": "gv_04", "project_id": "acme", "source_id": "f4", "title": "未来标签项", "severity": "low", "label": "future_tag", "created_at": "` + t2.Format(time.RFC3339) + `", "updated_at": "` + t2.Format(time.RFC3339) + `"},
    {"id": "gv_05", "project_id": "beta", "source_id": "f5", "title": "别家项目", "severity": "medium", "label": "fixed", "created_at": "` + t2.Format(time.RFC3339) + `", "updated_at": "` + t2.Format(time.RFC3339) + `"}
  ]
}
`
	if err := os.WriteFile(filepath.Join(root, FileName), []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	l, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}

	page := l.Query(Filter{Project: "acme", Sort: SortTime, Page: 1, PageSize: 2})
	if page.Total != 5 || page.Matched != 4 || len(page.Vulns) != 2 {
		t.Fatalf("page1 = Total:%d Matched:%d len:%d", page.Total, page.Matched, len(page.Vulns))
	}
	if page.Vulns[0].ID != "gv_04" || page.Vulns[1].ID != "gv_03" {
		t.Fatalf("SortTime page1 IDs = [%s, %s], want [gv_04, gv_03]", page.Vulns[0].ID, page.Vulns[1].ID)
	}

	page2 := l.Query(Filter{Project: "acme", Sort: SortTime, Page: 2, PageSize: 2})
	if len(page2.Vulns) != 2 || page2.Vulns[0].ID != "gv_02" || page2.Vulns[1].ID != "gv_01" {
		t.Fatalf("SortTime page2 = %+v", page2.Vulns)
	}

	pageOOB := l.Query(Filter{Project: "acme", Sort: SortTime, Page: 3, PageSize: 2})
	if pageOOB.Vulns == nil || len(pageOOB.Vulns) != 0 {
		t.Fatalf("out-of-range Vulns = %#v, want non-nil empty slice", pageOOB.Vulns)
	}
	if pageOOB.Matched != 4 || pageOOB.Total != 5 {
		t.Fatalf("out-of-range counts = Matched:%d Total:%d", pageOOB.Matched, pageOOB.Total)
	}

	sevPage := l.Query(Filter{Project: "acme", Sort: SortSeverity, Page: 1, PageSize: 10})
	gotIDs := []string{sevPage.Vulns[0].ID, sevPage.Vulns[1].ID, sevPage.Vulns[2].ID, sevPage.Vulns[3].ID}
	wantIDs := []string{"gv_02", "gv_01", "gv_04", "gv_03"}
	for i := range wantIDs {
		if gotIDs[i] != wantIDs[i] {
			t.Fatalf("SortSeverity IDs = %v, want %v", gotIDs, wantIDs)
		}
	}

	filtered := l.Query(Filter{Project: "acme", Label: LabelConfirmed, Severity: "high", Page: 1, PageSize: 10})
	if filtered.Total != 5 || filtered.Matched != 1 || len(filtered.Vulns) != 1 || filtered.Vulns[0].ID != "gv_01" {
		t.Fatalf("filtered = Total:%d Matched:%d Vulns:%+v", filtered.Total, filtered.Matched, filtered.Vulns)
	}
	for _, lbl := range Labels {
		if _, ok := filtered.ByLabel[lbl]; !ok {
			t.Errorf("ByLabel missing key %q", lbl)
		}
	}
	if filtered.ByLabel[LabelConfirmed] != 2 || filtered.ByLabel[LabelPending] != 1 || filtered.ByLabel["future_tag"] != 1 || filtered.ByLabel[LabelFixed] != 0 {
		t.Fatalf("ByLabel = %+v", filtered.ByLabel)
	}
	if filtered.BySeverity["critical"] != 1 || filtered.BySeverity["high"] != 1 || filtered.BySeverity["medium"] != 0 || filtered.BySeverity["low"] != 1 || filtered.BySeverity[SeverityNone] != 1 {
		t.Fatalf("BySeverity = %+v", filtered.BySeverity)
	}

	nonePage := l.Query(Filter{Project: "acme", Severity: SeverityNone, Page: 1, PageSize: 10})
	if nonePage.Matched != 1 || len(nonePage.Vulns) != 1 || nonePage.Vulns[0].ID != "gv_03" {
		t.Fatalf("severity=none = %+v", nonePage.Vulns)
	}

	qPage := l.Query(Filter{Project: "acme", Q: "sql 注入", Page: 1, PageSize: 10})
	if qPage.Matched != 2 || len(qPage.Vulns) != 2 || qPage.Total != 5 {
		t.Fatalf("Q filter = Matched:%d len:%d Total:%d", qPage.Matched, len(qPage.Vulns), qPage.Total)
	}
	if qPage.ByLabel[LabelConfirmed] != 2 || qPage.ByLabel[LabelPending] != 0 {
		t.Fatalf("Q filter ByLabel = %+v", qPage.ByLabel)
	}
}

func TestQueryHugePageDoesNotOverflow(t *testing.T) {
	l, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.Upsert(Entry{ProjectID: "acme", SourceID: "f_1", Title: "XSS"}); err != nil {
		t.Fatal(err)
	}

	for _, pageNum := range []int{math.MaxInt64, 1 << 60, 100000000} {
		func() {
			defer func() {
				if r := recover(); r != nil {
					t.Fatalf("Query(Page=%d) panicked: %v", pageNum, r)
				}
			}()
			got := l.Query(Filter{Page: pageNum, PageSize: MaxPageSize})
			if got.Vulns == nil || len(got.Vulns) != 0 {
				t.Fatalf("Page=%d Vulns = %#v, want non-nil empty slice", pageNum, got.Vulns)
			}
			if got.Matched != 1 || got.Total != 1 {
				t.Fatalf("Page=%d counts = Matched:%d Total:%d, want 1/1", pageNum, got.Matched, got.Total)
			}
		}()
	}
}
