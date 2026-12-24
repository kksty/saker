package pocs

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const sample = `id: CVE-2021-44228

info:
  name: Log4Shell
  severity: critical
  tags: cve,log4j,rce

extra: catalog-test-marker
`

func write(t *testing.T, dir, name, body string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestParseFileReadsNucleiSchema(t *testing.T) {
	p := write(t, t.TempDir(), "log4j.yaml", sample)
	poc, err := parseFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if poc.ID != "CVE-2021-44228" || poc.Name != "Log4Shell" || poc.Severity != "critical" {
		t.Fatalf("parsed = %+v", poc)
	}
	if poc.Tags != "cve,log4j,rce" {
		t.Fatalf("tags = %q", poc.Tags)
	}
}

func TestListSkipsNonYAMLAndKeepsBrokenOnes(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "a.yaml", sample)
	write(t, dir, "b.yml", "id: simple\ninfo:\n  name: Simple\n  severity: low\n")
	write(t, dir, "readme.txt", "not a template")
	write(t, dir, "broken.yaml", "no: id\n")
	s := New(dir)
	list := s.List()
	if len(list) != 3 {
		t.Fatalf("list = %+v", list)
	}
	found := false
	for _, p := range list {
		if p.ID == "broken" {
			found = true
		}
	}
	if !found {
		t.Fatalf("broken template missing from list: %+v", list)
	}
}

func TestImportFileAndDirectory(t *testing.T) {
	src := t.TempDir()
	write(t, src, "x/log4j.yaml", sample)
	write(t, src, "x/simple.yml", "id: simple\ninfo:\n  name: Simple\n  severity: low\n")
	write(t, src, "x/noid.yaml", "info:\n  name: NoId\n")
	write(t, src, "x/notes.md", "# not a template")

	dst := filepath.Join(t.TempDir(), "pocs")
	s := New(dst)
	res, err := s.Import(src)
	if err != nil {
		t.Fatal(err)
	}
	if res.Imported != 2 || res.Skipped != 1 {
		t.Fatalf("result = %+v", res)
	}
	if _, err := os.Stat(dst); !errors.Is(err, os.ErrNotExist) || len(s.List()) != 0 {
		t.Fatalf("import created a template directory: %v, files = %+v", err, s.List())
	}
	list, err := New(dst).Catalog()
	if err != nil || len(list) != 2 || !list[0].MetadataOnly || !list[1].MetadataOnly {
		t.Fatalf("stored = %+v, err = %v", list, err)
	}
	contents, err := os.ReadFile(s.catalogPath())
	if err != nil || strings.Contains(string(contents), "catalog-test-marker") {
		t.Fatalf("catalog did not save metadata alone: %v", err)
	}
}

func TestImportOverwritesSameID(t *testing.T) {
	src := t.TempDir()
	f := write(t, src, "log4j.yaml", sample)
	dst := filepath.Join(t.TempDir(), "pocs")
	s := New(dst)
	write(t, dst, "original.yaml", sample)

	if _, err := s.Import(f); err != nil {
		t.Fatal(err)
	}
	updated := "id: CVE-2021-44228\ninfo:\n  name: Log4Shell v2\n  severity: high\n"
	if err := os.WriteFile(f, []byte(updated), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := s.Import(f)
	if err != nil || res.Imported != 1 || res.Updated != 1 {
		t.Fatalf("update result = %+v, err = %v", res, err)
	}
	list, err := s.Catalog()
	if err != nil || len(list) != 2 || list[0].MetadataOnly || list[0].Name != "Log4Shell" || list[1].Name != "Log4Shell v2" || list[1].Severity != "high" {
		t.Fatalf("update did not replace the catalog row: %+v, err = %v", list, err)
	}
	if raw, err := os.ReadFile(filepath.Join(dst, "original.yaml")); err != nil || string(raw) != sample {
		t.Fatalf("existing file was changed: %v", err)
	}
}

func TestImportRejectsBadID(t *testing.T) {
	src := t.TempDir()
	f := write(t, src, "bad.yaml", "id: ../escape\ninfo:\n  name: Bad\n")
	s := New(t.TempDir())
	res, err := s.Import(f)
	if err != nil {
		t.Fatal(err)
	}
	if res.Imported != 0 || res.Skipped != 1 {
		t.Fatalf("result = %+v", res)
	}
}

func TestImportMissingPath(t *testing.T) {
	s := New(t.TempDir())
	if _, err := s.Import(filepath.Join(t.TempDir(), "nope")); err == nil {
		t.Fatal("missing path must error")
	}
}

func TestListReflectsDirectoryChanges(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "a.yaml", sample)
	s := New(dir)

	if got := s.List(); len(got) != 1 || got[0].ID != "CVE-2021-44228" {
		t.Fatalf("initial list = %+v", got)
	}

	write(t, dir, "b.yaml", "id: simple\ninfo:\n  name: Simple Check\n  severity: low\n")
	got := s.List()
	if len(got) != 2 || got[0].ID != "CVE-2021-44228" || got[1].ID != "simple" {
		t.Fatalf("added template missing or unsorted: %+v", got)
	}

	write(t, dir, "a.yaml", "id: CVE-2021-44228\ninfo:\n  name: Log4Shell v2\n  severity: high\n")
	got = s.List()
	if got[0].Name != "Log4Shell v2" || got[0].Severity != "high" {
		t.Fatalf("edited template not re-read: %+v", got[0])
	}

	if err := os.Remove(filepath.Join(dir, "b.yaml")); err != nil {
		t.Fatal(err)
	}
	if got := s.List(); len(got) != 1 {
		t.Fatalf("deleted template still listed: %+v", got)
	}
}

func TestListReturnsIndependentCopies(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "a.yaml", sample)
	s := New(dir)

	first := s.List()
	first[0].Name = "mutated"
	first = append(first, Poc{ID: "injected"})

	second := s.List()
	if len(second) != 1 || second[0].Name != "Log4Shell" {
		t.Fatalf("cached result was mutated by caller: %+v", second)
	}
}

func TestPageFiltersAndPaginates(t *testing.T) {
	all := []Poc{
		{ID: "CVE-2021-44228", Name: "Log4Shell", Tags: "cve,log4j,rce", File: "CVE-2021-44228.yaml"},
		{ID: "simple", Name: "Simple Check", Tags: "misc", File: "simple.yaml"},
		{ID: "apache-detect", Name: "Apache Detection", Tags: "tech,apache", File: "apache-detect.yaml"},
	}

	for _, tc := range []struct {
		name        string
		q           string
		offset      int
		limit       int
		wantLen     int
		wantMatched int
	}{
		{"no filter no limit", "", 0, 0, 3, 3},
		{"case-insensitive match on tags", "LOG4J", 0, 0, 1, 1},
		{"match on name", "apache detection", 0, 0, 1, 1},
		{"match on file name", "yaml", 0, 0, 3, 3},
		{"first page", "", 0, 2, 2, 3},
		{"second page", "", 2, 2, 1, 3},
		{"offset past end", "", 10, 2, 0, 3},
		{"no match", "nothing-here", 0, 10, 0, 0},
		{"negative offset and limit", "", -5, -1, 3, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			page, matched, _ := Page(all, tc.q, "", tc.offset, tc.limit)
			if len(page) != tc.wantLen || matched != tc.wantMatched {
				t.Fatalf("len=%d matched=%d, want len=%d matched=%d (page=%+v)",
					len(page), matched, tc.wantLen, tc.wantMatched, page)
			}
		})
	}
}

func TestPageAppliesSeverityBeforePagination(t *testing.T) {
	all := []Poc{
		{ID: "first", Tags: "tls", Severity: "low"},
		{ID: "second", Tags: "tls", Severity: "High"},
		{ID: "third", Tags: "tls", Severity: "high"},
		{ID: "fourth", Tags: "http", Severity: "high"},
	}
	rows, matched, counts := Page(all, "tls", "high", 0, 1)
	if len(rows) != 1 || rows[0].ID != "second" || matched != 2 || counts["high"] != 2 || counts["low"] != 1 {
		t.Fatalf("rows = %+v, matched = %d, counts = %v", rows, matched, counts)
	}
}

func TestImportParsesYAMLAndReportsSkippedFiles(t *testing.T) {
	src := t.TempDir()
	write(t, src, "a/one.YML", "---\nid: 'tls-detect' # comment\ninfo: {name: 'TLS: version', severity: info, tags: [tls, discovery], author: [Alice, Bob]}\n")
	write(t, src, "b/two.yaml", "id: tls-detect\ninfo: {name: Duplicate}\n")
	write(t, src, "c/multi.yaml", "id: multi\ninfo: {name: First}\n---\nid: second\n")
	write(t, src, "d/malformed.yaml", "id: malformed\ninfo: [broken\n")
	write(t, src, "e/config.yaml", "id: config\nsettings: {}\n")
	s := New(filepath.Join(t.TempDir(), "pocs"))
	res, err := s.Import(src)
	if err != nil || res.Imported != 1 || res.Skipped != 4 || len(res.Errors) != 4 {
		t.Fatalf("imported = %+v, err = %v", res, err)
	}
	for i, filename := range []string{"two.yaml", "multi.yaml", "malformed.yaml", "config.yaml"} {
		if !strings.Contains(res.Errors[i], filename) {
			t.Fatalf("skipped %s without a source: %+v", filename, res.Errors)
		}
	}
	list, err := s.Catalog()
	if err != nil || len(list) != 1 || list[0].Name != "TLS: version" || list[0].Author != "Alice, Bob" || list[0].Tags != "tls,discovery" {
		t.Fatalf("catalog = %+v, err = %v", list, err)
	}
}
