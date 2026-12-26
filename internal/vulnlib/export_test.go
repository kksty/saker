package vulnlib

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestExportFormatsAndFormulaNeutralization(t *testing.T) {
	l, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	e1, err := l.Upsert(Entry{
		ProjectID:     "acme",
		Project:       "Acme",
		SourceID:      "f_1",
		Title:         "=CMD|' /C calc'!A0",
		Summary:       " +1+1",
		Doc:           "详细复现步骤",
		Severity:      "high",
		SeverityBasis: "scanner: template #42",
		Evidence:      []string{"evidence/acme/a.txt", "evidence/acme/b.txt"},
	})
	if err != nil {
		t.Fatal(err)
	}
	e2, err := l.Upsert(Entry{
		ProjectID:     "acme",
		SourceID:      "f_2",
		Title:         "\t-2+3",
		Summary:       "@SUM(1,2)",
		Severity:      "low",
		SeverityBasis: "impact: read-only",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.Upsert(Entry{
		ProjectID: "beta",
		SourceID:  "f_3",
		Title:     "别家漏洞",
	}); err != nil {
		t.Fatal(err)
	}

	at := time.Date(2026, 12, 8, 15, 0, 0, 0, time.UTC)
	if _, err := l.SetLabels(LabelChange{IDs: []string{e1.ID}, Label: LabelConfirmed}, at); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 8, 15, 30, 0, 0, time.UTC)
	f := Filter{Project: "acme", Sort: SortSeverity, Page: 1, PageSize: 1}

	jb, jct, jext, err := l.Export(f, ExportJSON, now)
	if err != nil || jct != "application/json; charset=utf-8" || jext != "json" {
		t.Fatalf("Export JSON = (%q, %q, %v)", jct, jext, err)
	}
	var decoded []Entry
	if err := json.Unmarshal(jb, &decoded); err != nil {
		t.Fatalf("decode exported JSON: %v", err)
	}
	if len(decoded) != 2 || decoded[0].ID != e1.ID || decoded[0].Label != LabelConfirmed ||
		decoded[0].SeverityBasis != "scanner: template #42" || decoded[1].ID != e2.ID {
		t.Fatalf("decoded JSON = %+v", decoded)
	}

	cb, cct, cext, err := l.Export(f, ExportCSV, now)
	if err != nil || cct != "text/csv; charset=utf-8" || cext != "csv" {
		t.Fatalf("Export CSV = (%q, %q, %v)", cct, cext, err)
	}
	if !bytes.HasPrefix(cb, []byte("\xef\xbb\xbf")) {
		t.Fatal("CSV missing UTF-8 BOM")
	}
	if !bytes.Contains(cb, []byte("\r\n")) {
		t.Fatal("CSV missing CRLF line endings")
	}
	rows, err := csv.NewReader(bytes.NewReader(bytes.TrimPrefix(cb, []byte("\xef\xbb\xbf")))).ReadAll()
	if err != nil {
		t.Fatalf("parse CSV: %v", err)
	}
	if len(rows) != 3 {
		t.Fatalf("CSV rows = %d, want 3 (header + 2)", len(rows))
	}
	if strings.Join(rows[0], ",") != strings.Join(csvHeader, ",") {
		t.Fatalf("CSV header = %v, want %v", rows[0], csvHeader)
	}
	if rows[1][4] != "'=CMD|' /C calc'!A0" || rows[1][5] != "high" || rows[1][6] != "scanner: template #42" ||
		rows[1][13] != "' +1+1" || rows[1][7] != "已确认" {
		t.Fatalf("CSV row 1 = %q", rows[1])
	}
	if rows[2][4] != "'\t-2+3" || rows[2][5] != "low" || rows[2][6] != "impact: read-only" ||
		rows[2][13] != "'@SUM(1,2)" || rows[2][7] != "未处理" {
		t.Fatalf("CSV row 2 = %q", rows[2])
	}

	mb, mct, mext, err := l.Export(f, ExportMarkdown, now)
	if err != nil || mct != "text/markdown; charset=utf-8" || mext != "md" {
		t.Fatalf("Export MD = (%q, %q, %v)", mct, mext, err)
	}
	md := string(mb)
	for _, want := range []string{
		"# 漏洞列表",
		"### 按等级",
		"| 严重 | 0 |",
		"| 高危 | 1 |",
		"| 中危 | 0 |",
		"| 低危 | 1 |",
		"| 未标注 | 0 |",
		"### 按标签",
		"## 1. =CMD|' /C calc'!A0",
		"等级：高危",
		"等级依据：scanner: template #42",
		"等级依据：impact: read-only",
		"已确认（2026-12-08T15:00:00Z）",
		"详细复现步骤",
		"evidence/acme/a.txt",
	} {
		if !strings.Contains(md, want) {
			t.Errorf("Markdown missing %q", want)
		}
	}

	if _, _, _, err := l.Export(f, ExportFormat("xml"), now); !errors.Is(err, ErrBadFormat) {
		t.Fatalf("unknown format err = %v, want ErrBadFormat", err)
	}
}

func TestExportEmptyResult(t *testing.T) {
	l, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 8, 15, 30, 0, 0, time.UTC)

	jb, _, _, err := l.Export(Filter{}, ExportJSON, now)
	if err != nil || strings.TrimSpace(string(jb)) != "[]" {
		t.Fatalf("empty JSON = %q, err=%v", jb, err)
	}
	cb, _, _, err := l.Export(Filter{}, ExportCSV, now)
	if err != nil || !bytes.HasPrefix(cb, []byte("\xef\xbb\xbf")) {
		t.Fatalf("empty CSV err=%v", err)
	}
	mb, _, _, err := l.Export(Filter{}, ExportMarkdown, now)
	if err != nil || !strings.Contains(string(mb), "# 漏洞列表") {
		t.Fatalf("empty MD err=%v", err)
	}
}
