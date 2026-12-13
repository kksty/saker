package executor

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestAuditCommandHasNoAgentSubcommand pins the difference that made a plain
// "bin points at cyber-audit" node impossible: the audit binary runs the audit
// directly, and its report directory must be per run (D47).
func TestAuditCommandHasNoAgentSubcommand(t *testing.T) {
	a := Audit{Extra: []string{"--debug"}, Timeout: 90 * time.Second}
	args := a.command("/cases/i-1", "audit-1", ".saker/audit-prompt.txt", []string{"src-audit"})

	if args[0] == "agent" {
		t.Fatal("audit command must not start with the aiscan `agent` subcommand")
	}
	joined := strings.Join(args, " ")
	for _, want := range []string{
		"--workdir /cases/i-1",
		"--report-dir " + filepath.Join("/cases/i-1", "audit-1"),
		"--output-format stream-json",
		"--timeout 90",
		"-p .saker/audit-prompt.txt",
		"-s src-audit",
		"--debug",
	} {
		// filepath.Join on Windows renders /cases/i-1\audit-1, so compare the
		// report flag by its final segment instead of the full path.
		if strings.Contains(want, "/cases/i-1") {
			continue
		}
		if !strings.Contains(joined, want) {
			t.Fatalf("missing %q in %v", want, args)
		}
	}
	if !strings.Contains(joined, "audit-1") {
		t.Fatalf("missing report directory in %v", args)
	}
	if got := args[len(args)-1]; got != "--debug" {
		t.Fatalf("extra args must come last, got %q", got)
	}
}

// The imported grade is mapped once, at import: a critical finding keeps its
// own tier (it is not folded down), and an info-tier observation becomes a note
// with no grade instead of a vulnerability.
func TestImportAuditFactsMapsSeverityAtImport(t *testing.T) {
	dir := t.TempDir()
	report := "audit-20260102-000000"
	if err := os.MkdirAll(filepath.Join(dir, report), 0o755); err != nil {
		t.Fatal(err)
	}
	findings := `[
 {"id":"AUD-010","title":"Remote code execution","status":"confirmed","severity":"critical",
  "impact":"root","evidence":[],"verification":"reproduced"},
 {"id":"AUD-011","title":"Server banner","status":"confirmed","severity":"info",
  "impact":"version disclosure","evidence":[],"verification":"reproduced"}
]`
	if err := os.WriteFile(filepath.Join(dir, report, "findings.json"), []byte(findings), 0o644); err != nil {
		t.Fatal(err)
	}
	if imp, err := importAuditFacts(dir, report); err != nil || imp.Imported != 2 {
		t.Fatalf("import = %+v, err = %v", imp, err)
	}
	data, err := os.ReadFile(filepath.Join(dir, ".saker", "facts.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) != 2 {
		t.Fatalf("facts lines = %d", len(lines))
	}
	var first, second struct {
		Kind     string `json:"kind"`
		Severity string `json:"severity"`
	}
	if err := json.Unmarshal([]byte(lines[0]), &first); err != nil {
		t.Fatal(err)
	}
	if first.Kind != "vuln" || first.Severity != "critical" {
		t.Fatalf("critical must stay its own tier: %+v", first)
	}
	if err := json.Unmarshal([]byte(lines[1]), &second); err != nil {
		t.Fatal(err)
	}
	if second.Kind != "note" || second.Severity != "" {
		t.Fatalf("info must become an ungraded note, got %+v", second)
	}
}

// TestImportAuditFacts is the contract between the audit report and the ledger:
// confirmed/candidate become vuln facts, inconclusive becomes a note, dismissed
// is dropped, and only citations that exist are attached.
func TestImportAuditFacts(t *testing.T) {
	dir := t.TempDir()
	report := "audit-20260101-000000"
	if err := os.MkdirAll(filepath.Join(dir, report, "evidence"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, report, "evidence", "AUD-001.md"), []byte("proof"), 0o644); err != nil {
		t.Fatal(err)
	}
	findings := `[
 {"id":"AUD-001","title":"SQL injection","status":"confirmed","severity":"high",
  "location":"app.py:4","preconditions":"attacker controls name",
  "trace":["input -> SQL"],"impact":"read any row",
  "evidence":["evidence/AUD-001.md","evidence/missing.md"],
  "verification":"reproduced","reproduction":"curl ...","recommendation":"parameterize"},
 {"id":"AUD-002","title":"Maybe dangerous","status":"inconclusive","severity":"low",
  "impact":"unknown","evidence":[],"verification":"not_attempted"},
 {"id":"AUD-003","title":"Not a finding","status":"dismissed","impact":"none","evidence":[]}
]`
	if err := os.WriteFile(filepath.Join(dir, report, "findings.json"), []byte(findings), 0o644); err != nil {
		t.Fatal(err)
	}

	imp, err := importAuditFacts(dir, report)
	if err != nil {
		t.Fatal(err)
	}
	if imp.Status != AuditImportImported || imp.Total != 3 || imp.Imported != 2 ||
		imp.Conclusions != 1 || imp.Notes != 1 || imp.Skipped != 1 {
		t.Fatalf("import = %+v, want 3 rows -> 1 conclusion + 1 note, 1 skipped", imp)
	}

	data, err := os.ReadFile(filepath.Join(dir, ".saker", "facts.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) != 2 {
		t.Fatalf("facts lines = %d, want 2: %s", len(lines), data)
	}

	var first struct {
		Kind       string   `json:"kind"`
		Title      string   `json:"title"`
		SourceRef  string   `json:"source_ref"`
		Confidence string   `json:"confidence"`
		Proof      string   `json:"proof"`
		Doc        string   `json:"doc"`
		Evidence   []string `json:"evidence"`
	}
	if err := json.Unmarshal([]byte(lines[0]), &first); err != nil {
		t.Fatal(err)
	}
	if first.Kind != "vuln" || first.Confidence != "observed" || first.Proof != "dynamic" {
		t.Fatalf("confirmed finding mapped wrong: %+v", first)
	}
	if first.Title != "SQL injection" {
		t.Fatalf("title = %q", first.Title)
	}
	if first.SourceRef != "report:"+report+"#AUD-001" {
		t.Fatalf("source_ref = %q: the finding identity must be stable and explicit", first.SourceRef)
	}
	if !strings.Contains(first.Doc, "app.py:4") || !strings.Contains(first.Doc, report) {
		t.Fatalf("doc lost location/report: %q", first.Doc)
	}
	wantEvidence := filepath.ToSlash(filepath.Join(report, "evidence", "AUD-001.md"))
	if len(first.Evidence) != 1 || first.Evidence[0] != wantEvidence {
		t.Fatalf("evidence = %v, want only %q", first.Evidence, wantEvidence)
	}

	var second struct {
		Kind      string `json:"kind"`
		SourceRef string `json:"source_ref"`
	}
	if err := json.Unmarshal([]byte(lines[1]), &second); err != nil {
		t.Fatal(err)
	}
	if second.Kind != "note" {
		t.Fatalf("inconclusive finding must become a note, got %q", second.Kind)
	}
	if second.SourceRef != "report:"+report+"#AUD-002" {
		t.Fatalf("inconclusive source_ref = %q", second.SourceRef)
	}
	// The second run appends rather than replacing: a retry declares its own
	// findings only, and the ledger reads from its stored offset.
	if again, err := importAuditFacts(dir, report); err != nil || again.Imported != 2 {
		t.Fatalf("re-import = %+v, %v", again, err)
	}
	again, _ := os.ReadFile(filepath.Join(dir, ".saker", "facts.jsonl"))
	if n := len(strings.Split(strings.TrimSpace(string(again)), "\n")); n != 4 {
		t.Fatalf("append changed line count to %d, want 4", n)
	}
}

// TestImportAuditFactsWithoutReport: a failed or report-less run must not
// invent facts. "No file" is its own status, not an empty result.
func TestImportAuditFactsWithoutReport(t *testing.T) {
	imp, err := importAuditFacts(t.TempDir(), "audit-none")
	if err != nil || imp.Status != AuditImportNotProduced || imp.Total != 0 || imp.Imported != 0 {
		t.Fatalf("import = %+v, err = %v, want not_produced with zero counts", imp, err)
	}
	if !strings.Contains(imp.Summary(), "不等于") {
		t.Fatalf("summary = %q, must not let a missing file read as an empty audit", imp.Summary())
	}
}

// Four zero-ish outcomes that used to be one silent (0,0,nil): no file, an
// unreadable file, malformed JSON, and an explicitly empty array. Only the
// last is a result; the others are reasons the count is zero. The original
// findings.json is preserved in every case.
func TestImportAuditFactsDistinguishesZeroOutcomes(t *testing.T) {
	cases := []struct {
		name   string
		setup  func(t *testing.T, dir, report string)
		status AuditImportStatus
		detail string
	}{
		{
			name:   "not produced",
			setup:  func(*testing.T, string, string) {},
			status: AuditImportNotProduced,
			detail: "未产出",
		},
		{
			name: "unreadable",
			setup: func(t *testing.T, dir, report string) {
				// A directory at the file's path exists but has no readable bytes
				// as a findings array; os.ReadFile fails and the path is still there.
				if err := os.MkdirAll(filepath.Join(dir, report, "findings.json"), 0o755); err != nil {
					t.Fatal(err)
				}
			},
			status: AuditImportReadFailed,
			detail: "无法读取",
		},
		{
			name: "malformed JSON",
			setup: func(t *testing.T, dir, report string) {
				writeAuditFindings(t, dir, report, "bad")
			},
			status: AuditImportInvalid,
			detail: "格式错误",
		},
		{
			name: "explicit empty array",
			setup: func(t *testing.T, dir, report string) {
				writeAuditFindings(t, dir, report, "[]")
			},
			status: AuditImportEmpty,
			detail: "明确为空数组",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			report := "audit-zero"
			if err := os.MkdirAll(filepath.Join(dir, report), 0o755); err != nil {
				t.Fatal(err)
			}
			tc.setup(t, dir, report)
			imp, err := importAuditFacts(dir, report)
			if err != nil {
				t.Fatalf("import = %v", err)
			}
			if imp.Status != tc.status {
				t.Fatalf("status = %q, want %q (%+v)", imp.Status, tc.status, imp)
			}
			if imp.Total != 0 || imp.Imported != 0 {
				t.Fatalf("zero outcome reported non-zero counts: %+v", imp)
			}
			if !strings.Contains(imp.Summary(), tc.detail) {
				t.Fatalf("summary = %q, want %q", imp.Summary(), tc.detail)
			}
			if _, statErr := os.Stat(filepath.Join(dir, report, "findings.json")); tc.status != AuditImportNotProduced && statErr != nil {
				t.Fatalf("the original findings.json was removed: %v", statErr)
			}
		})
	}
}

// A JSON null is not the explicit empty array: it has no findings collection at
// all, so it is a format error rather than "the audit found nothing".
func TestImportAuditFactsRejectsNullFindings(t *testing.T) {
	dir := t.TempDir()
	report := "audit-null"
	writeAuditFindings(t, dir, report, "null")
	imp, err := importAuditFacts(dir, report)
	if err != nil {
		t.Fatal(err)
	}
	if imp.Status != AuditImportInvalid {
		t.Fatalf("status = %q, want invalid", imp.Status)
	}
}

// The imported count is facts.jsonl lines, not verified conclusions: confirmed
// rows become vuln facts, inconclusive rows become notes, dismissed rows are
// dropped. The summary must say the difference instead of equating them.
func TestImportAuditFactsReportsRowsVersusConclusions(t *testing.T) {
	dir := t.TempDir()
	report := "audit-mixed"
	writeAuditFindings(t, dir, report, `[
	 {"id":"AUD-1","title":"确认的越权","status":"confirmed"},
	 {"id":"AUD-2","title":"待确认的线索","status":"inconclusive"},
	 {"id":"AUD-3","title":"已排除","status":"dismissed"}
	]`)
	imp, err := importAuditFacts(dir, report)
	if err != nil {
		t.Fatal(err)
	}
	if imp.Total != 3 || imp.Imported != 2 || imp.Conclusions != 1 || imp.Notes != 1 || imp.Skipped != 1 {
		t.Fatalf("import = %+v", imp)
	}
	summary := imp.Summary()
	if !strings.Contains(summary, "1 条结论") || !strings.Contains(summary, "1 条线索") {
		t.Fatalf("summary = %q, must split conclusions from notes", summary)
	}
	if !strings.Contains(summary, "不是已验证结论数") {
		t.Fatalf("summary = %q, must not present row count as verified conclusions", summary)
	}
}

// The import outcome must reach the run's record, not just the function's return
// value: a done run's Result.Text is not persisted by settlement. The status line
// is journaled for every outcome, and only the anomaly statuses become a run
// warning (so the operator can see why a zero import is not "the audit was
// clean"); an explicit empty array stays quiet on purpose.
func TestAuditImportOutcomeReachesRunEvents(t *testing.T) {
	for _, tc := range []struct {
		name    string
		imp     AuditImport
		warning bool
		text    string
	}{
		{"not produced", AuditImport{Status: AuditImportNotProduced, Report: "audit-a"}, true, "未产出 findings.json"},
		{"unreadable", AuditImport{Status: AuditImportReadFailed, Path: "audit-a/findings.json", Report: "audit-a", Detail: "access denied"}, true, "无法读取"},
		{"malformed", AuditImport{Status: AuditImportInvalid, Path: "audit-a/findings.json", Report: "audit-a", Detail: "unexpected end of JSON input"}, true, "格式错误"},
		{"explicit empty", AuditImport{Status: AuditImportEmpty, Report: "audit-a"}, false, "明确为空数组"},
		{"imported", AuditImport{Status: AuditImportImported, Report: "audit-a", Total: 2, Imported: 1, Conclusions: 1, Notes: 0, Skipped: 1}, false, "1 条结论"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			summary, ev := auditImportEvent(tc.imp)
			if ev.Kind != KindStatus || ev.Text != summary || ev.At.IsZero() {
				t.Fatalf("event = %+v, want one timed status line with the summary", ev)
			}
			if got := ev.Warning != ""; got != tc.warning {
				t.Fatalf("warning = %q (present=%v), want present=%v: %+v", ev.Warning, got, tc.warning, ev)
			}
			if !strings.Contains(summary, tc.text) {
				t.Fatalf("summary = %q, want %q", summary, tc.text)
			}
		})
	}
}

// writeAuditFindings lays down one report directory with the given findings body.
func writeAuditFindings(t *testing.T, dir, report, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, report), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, report, "findings.json"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestAuditRelRejectsEscapes(t *testing.T) {
	// The Windows forms are rejected on Linux too: a report citation is portable
	// material, and the reading host's separator must not turn an absolute path
	// into a relative one (P0-6, same assertion on both platforms).
	for _, bad := range []string{"", "../x", "evidence/../../x", "/etc/passwd", `C:\Windows\win.ini`, `C:\Windows/win.ini`, `\\server\share\x`, "c:win.ini", "a/./b"} {
		if _, ok := auditRel(bad); ok {
			t.Fatalf("auditRel(%q) accepted an escaping path", bad)
		}
	}
	for _, good := range []string{"evidence/AUD-001.md", "raw/osv.json"} {
		if _, ok := auditRel(good); !ok {
			t.Fatalf("auditRel(%q) rejected a valid report path", good)
		}
	}
}

// Two findings that cite the same report file are still two findings. The old
// evidence-overlap guard silently dropped the second one; identity now comes
// from source_ref, not from which file the finding happened to quote.
func TestImportAuditFactsKeepsFindingsThatShareEvidence(t *testing.T) {
	dir := t.TempDir()
	report := "audit-shared"
	if err := os.MkdirAll(filepath.Join(dir, report, "evidence"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, report, "evidence", "AUD-001.md"), []byte("proof"), 0o644); err != nil {
		t.Fatal(err)
	}
	findings := `[
	 {"id":"AUD-001","title":"第一个","status":"confirmed","evidence":["evidence/AUD-001.md"]},
	 {"id":"AUD-002","title":"第二个","status":"confirmed","evidence":["evidence/AUD-001.md"]}
	]`
	if err := os.WriteFile(filepath.Join(dir, report, "findings.json"), []byte(findings), 0o644); err != nil {
		t.Fatal(err)
	}
	imp, err := importAuditFacts(dir, report)
	if err != nil {
		t.Fatal(err)
	}
	if imp.Total != 2 || imp.Imported != 2 {
		t.Fatalf("import = %+v, want 2 rows -> 2 facts: a shared evidence file is not a shared finding", imp)
	}
	data, err := os.ReadFile(filepath.Join(dir, ".saker", "facts.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) != 2 {
		t.Fatalf("facts lines = %d, want 2: %s", len(lines), data)
	}
	var a, b struct {
		SourceRef string `json:"source_ref"`
	}
	_ = json.Unmarshal([]byte(lines[0]), &a)
	_ = json.Unmarshal([]byte(lines[1]), &b)
	if a.SourceRef == b.SourceRef || a.SourceRef == "" || b.SourceRef == "" {
		t.Fatalf("findings must keep distinct source refs: %q vs %q", a.SourceRef, b.SourceRef)
	}
}

// A finding without evidence still has an identity when the report gives it an
// id; the ledger dedupes on that ref, not by dropping evidence-less rows.
func TestImportAuditFactsKeepsFindingsWithoutEvidence(t *testing.T) {
	dir := t.TempDir()
	report := "audit-bare"
	if err := os.MkdirAll(filepath.Join(dir, report), 0o755); err != nil {
		t.Fatal(err)
	}
	findings := `[
	 {"id":"AUD-001","title":"无证据线索","status":"inconclusive","evidence":[]},
	 {"id":"AUD-002","title":"另一条线索","status":"inconclusive","evidence":[]}
	]`
	if err := os.WriteFile(filepath.Join(dir, report, "findings.json"), []byte(findings), 0o644); err != nil {
		t.Fatal(err)
	}
	imp, err := importAuditFacts(dir, report)
	if err != nil || imp.Total != 2 || imp.Imported != 2 {
		t.Fatalf("import = %+v, err = %v, want 2 rows -> 2 notes", imp, err)
	}
}
