package vulnlib

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/kksty/saker/internal/model"
)

type ExportFormat string

const (
	ExportMarkdown ExportFormat = "md"
	ExportCSV      ExportFormat = "csv"
	ExportJSON     ExportFormat = "json"
)

var ErrBadFormat = errors.New("不支持的导出格式")

var csvHeader = []string{
	"id",
	"project_id",
	"project",
	"source_id",
	"title",
	"severity",
	"severity_basis",
	"label",
	"labeled_at",
	"created_at",
	"updated_at",
	"withdrawn",
	"orphaned",
	"summary",
	"evidence",
}

func (l *Library) Export(f Filter, format ExportFormat, now time.Time) ([]byte, string, string, error) {
	if f.Sort == "" {
		f.Sort = SortTime
	}
	switch format {
	case ExportJSON:
		_, _, _, entries := l.matchAll(f)
		if entries == nil {
			entries = []Entry{}
		}
		b, err := json.MarshalIndent(entries, "", "  ")
		if err != nil {
			return nil, "", "", err
		}
		return append(b, '\n'), "application/json; charset=utf-8", "json", nil

	case ExportCSV:
		_, _, _, entries := l.matchAll(f)
		b, err := renderCSV(entries)
		if err != nil {
			return nil, "", "", err
		}
		return b, "text/csv; charset=utf-8", "csv", nil

	case ExportMarkdown:
		_, _, _, entries := l.matchAll(f)
		b := renderMarkdown(entries, f, now)
		return b, "text/markdown; charset=utf-8", "md", nil

	default:
		return nil, "", "", fmt.Errorf("%w: %q", ErrBadFormat, format)
	}
}

func renderCSV(entries []Entry) ([]byte, error) {
	var buf bytes.Buffer
	buf.WriteString("\xef\xbb\xbf")
	w := csv.NewWriter(&buf)
	w.UseCRLF = true

	if err := w.Write(csvHeader); err != nil {
		return nil, err
	}
	for _, e := range entries {
		row := []string{
			e.ID,
			e.ProjectID,
			e.Project,
			e.SourceID,
			e.Title,
			e.Severity,
			e.SeverityBasis,
			LabelText(e.Label),
			formatExportTime(e.LabeledAt),
			formatExportTime(e.CreatedAt),
			formatExportTime(e.UpdatedAt),
			strconv.FormatBool(e.Withdrawn),
			strconv.FormatBool(e.Orphaned),
			e.Summary,
			strings.Join(e.Evidence, "; "),
		}
		for i := range row {
			row[i] = neutralizeCSVCell(row[i])
		}
		if err := w.Write(row); err != nil {
			return nil, err
		}
	}
	w.Flush()
	if err := w.Error(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func neutralizeCSVCell(s string) string {
	trimmed := strings.TrimLeft(s, " ")
	if trimmed == "" {
		return s
	}
	switch trimmed[0] {
	case '=', '+', '-', '@', '\t', '\r':
		return "'" + s
	default:
		return s
	}
}

var severityTexts = map[string]string{
	model.SeverityCritical: "严重",
	model.SeverityHigh:     "高危",
	model.SeverityMedium:   "中危",
	model.SeverityLow:      "低危",
	SeverityNone:           "未标注",
	"":                     "未标注",
}

func severityText(sev string) string {
	if text, ok := severityTexts[sev]; ok {
		return text
	}
	if norm := model.NormalizeSeverity(sev); norm != "" {
		if text, ok := severityTexts[norm]; ok {
			return text
		}
	}
	return sev
}

func renderMarkdown(entries []Entry, f Filter, now time.Time) []byte {
	var b strings.Builder
	b.WriteString("# 漏洞列表\n\n")

	scope := "全库"
	if f.Project != "" {
		scope = "项目 " + f.Project
	}
	fmt.Fprintf(&b, "范围：%s | 生成时间：%s | 条数：%d\n\n", scope, formatExportTime(now), len(entries))

	sevCounts := make(map[string]int, len(severityBuckets))
	lblCounts := make(map[string]int, len(Labels))
	var extraLabels []string
	extraSeen := map[string]bool{}
	for _, e := range entries {
		sev := model.NormalizeSeverity(e.Severity)
		if sev == "" {
			sev = SeverityNone
		}
		sevCounts[sev]++

		lbl := e.Label
		if lbl == "" {
			lbl = LabelPending
		}
		lblCounts[lbl]++
		if !ValidLabel(lbl) && !extraSeen[lbl] {
			extraSeen[lbl] = true
			extraLabels = append(extraLabels, lbl)
		}
	}

	b.WriteString("### 按等级\n\n| 等级 | 条数 |\n| --- | ---: |\n")
	for _, sev := range severityBuckets {
		fmt.Fprintf(&b, "| %s | %d |\n", severityText(sev), sevCounts[sev])
	}
	b.WriteString("\n### 按标签\n\n| 标签 | 条数 |\n| --- | ---: |\n")
	for _, lbl := range Labels {
		fmt.Fprintf(&b, "| %s | %d |\n", LabelText(lbl), lblCounts[lbl])
	}
	for _, lbl := range extraLabels {
		fmt.Fprintf(&b, "| %s | %d |\n", LabelText(lbl), lblCounts[lbl])
	}

	for i, e := range entries {
		fmt.Fprintf(&b, "\n## %d. %s\n\n", i+1, e.Title)
		sev := severityText(e.Severity)
		lbl := LabelText(e.Label)
		if !e.LabeledAt.IsZero() {
			lbl = fmt.Sprintf("%s（%s）", lbl, formatExportTime(e.LabeledAt))
		}
		proj := e.ProjectID
		if e.Project != "" && e.Project != e.ProjectID {
			proj = fmt.Sprintf("%s（%s）", e.Project, e.ProjectID)
		}
		fmt.Fprintf(&b, "- 等级：%s | 标签：%s | 项目：%s | 来源：%s | ID：%s | 入库：%s\n",
			sev, lbl, proj, e.SourceID, e.ID, formatExportTime(e.CreatedAt))
		if e.SeverityBasis != "" {
			fmt.Fprintf(&b, "- 等级依据：%s\n", e.SeverityBasis)
		}

		if e.Summary != "" {
			fmt.Fprintf(&b, "\n%s\n", e.Summary)
		}
		if e.Doc != "" {
			fmt.Fprintf(&b, "\n%s\n", e.Doc)
		}
		if len(e.Evidence) > 0 {
			b.WriteString("\n证据文件：\n")
			for _, ev := range e.Evidence {
				fmt.Fprintf(&b, "- %s\n", ev)
			}
		}
	}
	return []byte(b.String())
}

func formatExportTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Format(time.RFC3339)
}
