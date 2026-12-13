package executor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/platform"
)

// Audit runs cyber-audit, the source/binary audit harness, for one intent
// (docs/06, D47).
//
// It is a local one-shot process (the only node form that is not a host, D64),
// and the contract is different in two ways that cannot be papered over by a
// config line:
//
//   - The command line has no `agent` subcommand: a one-shot audit is
//     `--workdir … --report-dir … -p … --output-format stream-json`.
//   - The product is a report directory (findings.json, coverage.json, index.md,
//     evidence/…), not a `.saker/facts.jsonl` handoff. The ledger only reads the
//     handoff, so this executor translates the report the same way a human
//     would: confirmed/candidate findings become vuln facts, inconclusive ones
//     become notes, dismissed ones are dropped, and every cited evidence file
//     that exists inside the report is attached by its case-relative path.
//
// A failed run imports nothing: cyber-audit marks an unfinished report
// incomplete, and half-written findings are not a conclusion.
type Audit struct {
	Bin     string
	Extra   []string
	Timeout time.Duration
	// Env is appended to the process environment ("K=V").
	Env []string
}

func (a Audit) Name() string { return "audit" }

// AuditReportPrefix names the per-run report directory inside the case. It must
// be new every run: cyber-audit refuses to reuse a report directory, and a retry
// must not overwrite the previous run's evidence.
const AuditReportPrefix = "audit-"

// AuditPromptFile keeps the task off argv for the same reason as PromptFile.
const AuditPromptFile = ".saker/audit-prompt.txt"

func (a Audit) Run(ctx context.Context, req Request, emit func(Event)) (Result, error) {
	if strings.TrimSpace(a.Bin) == "" {
		return Result{ExitCode: -1}, errors.New("未找到 cyber-audit：在 nodes.json 里给 audit 节点配 bin")
	}
	if strings.TrimSpace(req.WorkDir) == "" {
		return Result{ExitCode: -1}, errors.New("audit 节点需要一个 case 目录作为 --workdir")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if a.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, a.Timeout)
		defer cancel()
	}

	report, err := newAuditReportDir(req.WorkDir)
	if err != nil {
		return Result{ExitCode: -1}, err
	}

	// The prompt goes to a file so the task is not on argv (and does not hit the
	// Windows command-line limit). A failure here fails the run: silently moving
	// a whole brief back onto argv is how an unrelated "path too long" error
	// hides the real cause.
	path, err := writePromptFile(req.WorkDir, AuditPromptFile, req.Prompt)
	if err != nil {
		return Result{ExitCode: -1}, fmt.Errorf("写 audit 提示词失败：%w", err)
	}

	args := a.command(req.WorkDir, report, path, req.Skills)
	res, err := runProcess(ctx, a.Bin, args, req.WorkDir, a.Env, emit)
	if err != nil {
		return res, err
	}
	// Exit code and turn verdict are different things (executor.go): a harness
	// can exit 0 after a failed turn. A failed audit imports nothing — half a
	// report is not a conclusion.
	if res.ExitCode != 0 || res.IsError || res.StopReason == "error" {
		if strings.TrimSpace(res.Output) == "" {
			res.Output = "audit 回合失败（stop_reason=" + res.StopReason + "），报告未导入"
		}
		return res, nil
	}
	imp, err := importAuditFacts(req.WorkDir, report)
	if err != nil {
		return res, fmt.Errorf("audit 报告无法导入图谱：%w", err)
	}
	summary, ev := auditImportEvent(imp)
	res.Text = summary
	emit(ev)
	return res, nil
}

// auditImportEvent turns one import outcome into the run-visible record. The
// journal keeps the status line for every outcome; only the anomaly statuses
// (the audit exited 0 but its product was not usable) also carry Warning, which
// the control plane keeps on the run row. An explicit empty result stays a plain
// status line: "the audit found nothing" is a result, not a fault. A done run's
// Result.Text is not persisted by settlement, so this event is what makes a zero
// import explain itself afterwards.
func auditImportEvent(imp AuditImport) (string, Event) {
	summary := imp.Summary()
	ev := Event{Kind: KindStatus, At: time.Now(), Text: summary}
	switch imp.Status {
	case AuditImportNotProduced, AuditImportReadFailed, AuditImportInvalid:
		ev.Warning = summary
	}
	return summary, ev
}

// command is the one-shot audit command line. It has no `agent` subcommand:
// cyber-audit runs the audit directly, and its --output-format is the same
// stream-json the ledger already parses.
func (a Audit) command(workDir, report, prompt string, skills []string) []string {
	args := []string{
		"--workdir", workDir,
		"--report-dir", filepath.Join(workDir, report),
		"--output-format", "stream-json",
		"--timeout", strconv.Itoa(int(a.Timeout / time.Second)),
		"-p", prompt,
	}
	for _, sk := range skills {
		if sk = strings.TrimSpace(sk); sk != "" {
			args = append(args, "-s", sk)
		}
	}
	return append(args, a.Extra...)
}

// newAuditReportDir picks an unused report directory name. Only "does not
// exist" means the name is free: a permission or path-length error used to be
// treated the same way and sent the lookup into an unbounded loop.
func newAuditReportDir(workDir string) (string, error) {
	base := AuditReportPrefix + time.Now().Format("20060102-150405")
	name := base
	for i := 2; i <= 1000; i++ {
		_, err := os.Stat(filepath.Join(workDir, name))
		switch {
		case os.IsNotExist(err):
			return name, nil
		case err != nil:
			return "", fmt.Errorf("检查 audit 报告目录失败：%w", err)
		}
		name = base + "-" + strconv.Itoa(i)
	}
	return "", errors.New("audit 报告目录名连续 1000 个都已被占用：先清理旧的 audit-* 目录")
}

// auditFinding mirrors the findings.json contract of cyber-audit
// (cmd/audit/pkg/exts/audit/skills/report.md).
type auditFinding struct {
	ID             string   `json:"id"`
	Title          string   `json:"title"`
	Status         string   `json:"status"`
	Severity       string   `json:"severity"`
	Location       string   `json:"location"`
	Preconditions  string   `json:"preconditions"`
	Trace          []string `json:"trace"`
	Impact         string   `json:"impact"`
	Evidence       []string `json:"evidence"`
	Verification   string   `json:"verification"`
	Reproduction   string   `json:"reproduction"`
	Recommendation string   `json:"recommendation"`
}

// AuditImportStatus is what reading a finished audit's findings.json produced.
// The four zero-shaped outcomes are deliberately distinct: "the tool wrote no
// file", "the file exists but cannot be read", "the file is not a findings
// array" and "the tool explicitly reported zero findings" all import 0 facts,
// but only the last one is a result. Collapsing them into "0 imported, no
// error" is how a broken product starts looking like a clean audit.
type AuditImportStatus string

const (
	AuditImportNotProduced AuditImportStatus = "not_produced"
	AuditImportReadFailed  AuditImportStatus = "read_failed"
	AuditImportInvalid     AuditImportStatus = "invalid"
	AuditImportEmpty       AuditImportStatus = "empty"
	AuditImportImported    AuditImportStatus = "imported"
)

// AuditImport is one import attempt's structured outcome. Path names the
// findings.json the run produced; the file is read only and left untouched so
// the original evidence stays available next to the diagnosis.
//
// Total counts rows in findings.json. It is NOT a count of verified
// conclusions: a row can be a dismissed candidate, a note, or a titleless
// entry; the ledger's vuln/cred facts are the conclusions. Imported counts
// facts.jsonl lines, split into Conclusions and Notes so the caller never has
// to present "N rows imported" as "N verified findings".
type AuditImport struct {
	Status      AuditImportStatus
	Report      string
	Path        string
	Total       int
	Imported    int
	Conclusions int
	Notes       int
	Skipped     int
	Detail      string
}

// Summary is the one human sentence the audit run records. Every status names
// whether findings.json existed, whether it could be read, and that a zero is
// not implicitly an empty audit.
func (r AuditImport) Summary() string {
	switch r.Status {
	case AuditImportNotProduced:
		return "audit: 未产出 findings.json，未导入任何事实（报告 " + r.Report + "）；缺少文件不等于本次审计结论为空"
	case AuditImportReadFailed:
		return "audit: findings.json 存在但无法读取，未导入任何事实（" + r.Path + "）：" + r.Detail
	case AuditImportInvalid:
		return "audit: findings.json 格式错误，未导入任何事实（" + r.Path + "）：" + r.Detail
	case AuditImportEmpty:
		return "audit: findings.json 明确为空数组（0 行），未导入任何事实（报告 " + r.Report + "）"
	case AuditImportImported:
		s := fmt.Sprintf("audit: %d 条 finding 行 → %d 条事实（%d 条结论 / %d 条线索；%d 行未导入）；报告 %s。导入行数不是已验证结论数",
			r.Total, r.Imported, r.Conclusions, r.Notes, r.Skipped, r.Report)
		if r.Detail != "" {
			s += "；" + r.Detail
		}
		return s
	}
	return "audit: 导入状态未知（报告 " + r.Report + "）"
}

// importAuditFacts turns findings.json into the handoff the ledger already
// reads. It appends, so a retried run declares only its own findings. Each line
// carries its source ref ("report:<report>#<finding>"), which is the finding's
// identity: two findings that cite the same file are two findings, and the
// ledger dedupes on the ref instead of guessing from evidence overlap (D74).
//
// The input is read-only: a missing, unreadable or malformed findings.json is
// reported as its own status and never "repaired" by this function. A hard
// error is returned only when the audit's own facts.jsonl cannot be written —
// the four read outcomes above are results the caller records, not failures
// that hide the audit's product.
func importAuditFacts(workDir, report string) (AuditImport, error) {
	out := AuditImport{Report: report, Path: filepath.ToSlash(filepath.Join(report, "findings.json"))}
	data, readErr := os.ReadFile(filepath.Join(workDir, report, "findings.json"))
	if readErr != nil {
		if errors.Is(readErr, fs.ErrNotExist) {
			out.Status = AuditImportNotProduced
			return out, nil
		}
		// The path exists but its bytes cannot be read (permissions, a
		// directory in its place, I/O error): a different fact from "absent".
		out.Status = AuditImportReadFailed
		out.Detail = readErr.Error()
		return out, nil
	}
	var findings []auditFinding
	if err := json.Unmarshal(data, &findings); err != nil {
		out.Status = AuditImportInvalid
		out.Detail = err.Error()
		return out, nil
	}
	if findings == nil {
		// JSON null decodes into a nil slice with no error. That is not the
		// explicit empty array the audit contract defines.
		out.Status = AuditImportInvalid
		out.Detail = "顶层不是 JSON 数组"
		return out, nil
	}
	out.Total = len(findings)
	if len(findings) == 0 {
		out.Status = AuditImportEmpty
		return out, nil
	}

	lines := make([]string, 0, len(findings))
	conclusions, notes, skipped := 0, 0, 0
	for _, f := range findings {
		status := strings.ToLower(strings.TrimSpace(f.Status))
		if status == "dismissed" {
			skipped++ // an excluded candidate is not a conclusion
			continue
		}
		title := strings.TrimSpace(f.Title)
		if title == "" {
			skipped++
			continue
		}
		kind := "vuln"
		if status == "inconclusive" {
			kind = "note"
		}
		// The template vocabulary has an "info" tier, which is not a vuln
		// conclusion: the observation stays as a note (the ledger and the
		// report's limitations still see it) but carries no grade. A critical
		// finding keeps its own tier; it is not folded down to high.
		severity := model.NormalizeSeverity(f.Severity)
		if strings.EqualFold(strings.TrimSpace(f.Severity), "info") {
			kind = "note"
		}
		if kind != "vuln" {
			severity = ""
		}
		confidence := "inferred"
		if status == "confirmed" {
			confidence = "observed"
		}
		proof := "static"
		if strings.EqualFold(strings.TrimSpace(f.Verification), "reproduced") {
			proof = "dynamic"
		}
		evidence := auditEvidence(workDir, report, f.Evidence)
		sourceRef := ""
		if id := strings.TrimSpace(f.ID); id != "" {
			sourceRef = "report:" + report + "#" + id
		}
		fields := map[string]any{
			"kind":       kind,
			"title":      title,
			"summary":    truncate(f.Impact, 300),
			"doc":        auditDoc(f, report),
			"confidence": confidence,
			"proof":      proof,
			"source_ref": sourceRef,
			"evidence":   evidence,
		}
		if severity != "" {
			fields["severity"] = severity
		}
		line, marshalErr := json.Marshal(fields)
		if marshalErr != nil {
			skipped++
			continue
		}
		if kind == "vuln" {
			conclusions++
		} else {
			notes++
		}
		lines = append(lines, string(line))
	}
	out.Skipped = skipped
	if len(lines) == 0 {
		out.Status = AuditImportImported
		out.Detail = "所有行都未形成可入账事实（dismissed、空标题或序列化失败）"
		return out, nil
	}

	dir := filepath.Join(workDir, ".saker")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return out, err
	}
	fh, err := os.OpenFile(filepath.Join(dir, "facts.jsonl"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return out, err
	}
	defer fh.Close()
	for _, line := range lines {
		if _, err := fh.WriteString(line + "\n"); err != nil {
			return out, err
		}
	}
	out.Status = AuditImportImported
	out.Imported = len(lines)
	out.Conclusions, out.Notes = conclusions, notes
	if skipped > 0 {
		out.Detail = fmt.Sprintf("%d 行按状态/空标题未导入（如 dismissed）", skipped)
	}
	return out, nil
}

// auditDoc is what the console and the report prompt show for one finding: the
// audit's own fields, flattened, plus a pointer back to the report.
func auditDoc(f auditFinding, report string) string {
	var b strings.Builder
	head := []string{}
	if s := strings.TrimSpace(f.Severity); s != "" {
		head = append(head, "严重度 "+s)
	}
	if loc := strings.TrimSpace(f.Location); loc != "" {
		head = append(head, "位置 `"+loc+"`")
	}
	if v := strings.TrimSpace(f.Verification); v != "" {
		head = append(head, "验证 "+v)
	}
	if len(head) > 0 {
		b.WriteString(strings.Join(head, " · ") + "\n\n")
	}
	add := func(label, value string) {
		if v := strings.TrimSpace(value); v != "" {
			b.WriteString(label + "：" + v + "\n\n")
		}
	}
	add("前置条件", f.Preconditions)
	if len(f.Trace) > 0 {
		var trace []string
		for _, t := range f.Trace {
			if t = strings.TrimSpace(t); t != "" {
				trace = append(trace, t)
			}
		}
		if len(trace) > 0 {
			b.WriteString("路径：" + strings.Join(trace, " → ") + "\n\n")
		}
	}
	add("影响", f.Impact)
	add("复现", f.Reproduction)
	add("建议", f.Recommendation)
	fmt.Fprintf(&b, "报告：`%s/index.md`", report)
	if id := strings.TrimSpace(f.ID); id != "" {
		fmt.Fprintf(&b, "（%s）", id)
	}
	return strings.TrimSpace(b.String())
}

// auditEvidence keeps only the citations that are real files inside the report,
// rewritten relative to the case root so the ledger can open them.
func auditEvidence(workDir, report string, cited []string) []string {
	out := make([]string, 0, len(cited))
	for _, p := range cited {
		rel, ok := auditRel(p)
		if !ok {
			continue
		}
		full := filepath.Join(workDir, report, filepath.FromSlash(rel))
		if st, err := os.Stat(full); err != nil || st.IsDir() {
			continue
		}
		out = append(out, filepath.ToSlash(filepath.Join(report, filepath.FromSlash(rel))))
	}
	return out
}

// auditRel accepts a report-relative citation and refuses everything that could
// leave the report: absolute paths, drive letters and ".." segments.
//
// A report is portable material, so the absolute-path check has to recognize
// Windows forms on Linux as well: `C:\Windows\win.ini` and `\\server\share\x`
// are not ordinary relative names just because the reading host uses '/'. The
// test is split from the POSIX check so both conclusions are verified on both
// platforms (P0-6).
func auditRel(p string) (string, bool) {
	rel := filepath.ToSlash(strings.TrimSpace(p))
	if rel == "" || strings.HasPrefix(rel, "/") || filepath.IsAbs(rel) ||
		platform.IsAbsolute(platform.Windows, rel) || hasDrivePrefix(rel) {
		return "", false
	}
	for _, seg := range strings.Split(rel, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return "", false
		}
	}
	return rel, true
}

// hasDrivePrefix reports "C:" / "c:" qualified paths (absolute or drive-relative
// such as "C:win.ini"), which stay outside the report on every platform.
func hasDrivePrefix(p string) bool {
	if len(p) < 2 || p[1] != ':' {
		return false
	}
	return ('a' <= p[0] && p[0] <= 'z') || ('A' <= p[0] && p[0] <= 'Z')
}
