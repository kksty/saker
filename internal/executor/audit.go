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

type Audit struct {
	Bin     string
	Extra   []string
	Timeout time.Duration
	Env     []string
}

func (a Audit) Name() string { return "audit" }

const AuditReportPrefix = "audit-"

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

	path, err := writePromptFile(req.WorkDir, AuditPromptFile, req.Prompt)
	if err != nil {
		return Result{ExitCode: -1}, fmt.Errorf("写 audit 提示词失败：%w", err)
	}

	args := a.command(req.WorkDir, report, path, req.Skills)
	res, err := runProcess(ctx, a.Bin, args, req.WorkDir, a.Env, emit)
	if err != nil {
		return res, err
	}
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

func auditImportEvent(imp AuditImport) (string, Event) {
	summary := imp.Summary()
	ev := Event{Kind: KindStatus, At: time.Now(), Text: summary}
	switch imp.Status {
	case AuditImportNotProduced, AuditImportReadFailed, AuditImportInvalid:
		ev.Warning = summary
	}
	return summary, ev
}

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

type AuditImportStatus string

const (
	AuditImportNotProduced AuditImportStatus = "not_produced"
	AuditImportReadFailed  AuditImportStatus = "read_failed"
	AuditImportInvalid     AuditImportStatus = "invalid"
	AuditImportEmpty       AuditImportStatus = "empty"
	AuditImportImported    AuditImportStatus = "imported"
)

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

func importAuditFacts(workDir, report string) (AuditImport, error) {
	out := AuditImport{Report: report, Path: filepath.ToSlash(filepath.Join(report, "findings.json"))}
	data, readErr := os.ReadFile(filepath.Join(workDir, report, "findings.json"))
	if readErr != nil {
		if errors.Is(readErr, fs.ErrNotExist) {
			out.Status = AuditImportNotProduced
			return out, nil
		}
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
			skipped++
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

func hasDrivePrefix(p string) bool {
	if len(p) < 2 || p[1] != ':' {
		return false
	}
	return ('a' <= p[0] && p[0] <= 'z') || ('A' <= p[0] && p[0] <= 'Z')
}
