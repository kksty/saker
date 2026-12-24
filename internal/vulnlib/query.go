package vulnlib

import (
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"github.com/kksty/saker/internal/model"
)

const (
	DefaultPageSize = 50
	MaxPageSize     = 500
	SortTime        = "time"
	SortSeverity    = "severity"
	SeverityNone    = "none"
)

var severityBuckets = []string{
	model.SeverityCritical,
	model.SeverityHigh,
	model.SeverityMedium,
	model.SeverityLow,
	SeverityNone,
}

type Filter struct {
	Project  string
	Q        string
	Label    string
	Severity string
	Sort     string
	Page     int
	PageSize int
}

type QueryError struct {
	Param  string
	Reason string
}

func (e *QueryError) Error() string {
	return fmt.Sprintf("查询参数 %s 无效：%s", e.Param, e.Reason)
}

func FilterFromQuery(v url.Values) (Filter, error) {
	f := Filter{
		Project:  v.Get("project"),
		Q:        v.Get("q"),
		Sort:     SortTime,
		Page:     1,
		PageSize: DefaultPageSize,
	}

	if raw := v.Get("label"); raw != "" {
		if !ValidLabel(raw) {
			return Filter{}, &QueryError{Param: "label", Reason: fmt.Sprintf("未知标签 %q", raw)}
		}
		f.Label = raw
	}

	if raw := v.Get("severity"); raw != "" {
		if strings.EqualFold(strings.TrimSpace(raw), SeverityNone) {
			f.Severity = SeverityNone
		} else {
			norm := model.NormalizeSeverity(raw)
			if norm == "" {
				return Filter{}, &QueryError{Param: "severity", Reason: fmt.Sprintf("未知等级 %q", raw)}
			}
			f.Severity = norm
		}
	}

	if raw := v.Get("sort"); raw != "" {
		switch raw {
		case SortTime, SortSeverity:
			f.Sort = raw
		default:
			return Filter{}, &QueryError{Param: "sort", Reason: fmt.Sprintf("仅支持 %s 或 %s", SortTime, SortSeverity)}
		}
	}

	if raw := v.Get("page"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 {
			return Filter{}, &QueryError{Param: "page", Reason: "须为不小于 1 的整数"}
		}
		f.Page = n
	}

	rawSize := v.Get("page_size")
	if rawSize == "" {
		rawSize = v.Get("limit")
	}
	if rawSize != "" {
		n, err := strconv.Atoi(rawSize)
		if err != nil || n < 1 || n > MaxPageSize {
			return Filter{}, &QueryError{Param: "page_size", Reason: fmt.Sprintf("须为 1 到 %d 的整数", MaxPageSize)}
		}
		f.PageSize = n
	}

	return f, nil
}

type ListPage struct {
	Vulns      []Entry        `json:"vulns"`
	Total      int            `json:"total"`
	Matched    int            `json:"matched"`
	ByLabel    map[string]int `json:"by_label"`
	BySeverity map[string]int `json:"by_severity"`
	Page       int            `json:"page"`
	PageSize   int            `json:"page_size"`
}

func (l *Library) Query(f Filter) ListPage {
	if f.Sort == "" {
		f.Sort = SortTime
	}
	if f.Page < 1 {
		f.Page = 1
	}
	if f.PageSize < 1 {
		f.PageSize = DefaultPageSize
	}
	if f.PageSize > MaxPageSize {
		f.PageSize = MaxPageSize
	}

	total, byLabel, bySeverity, matched := l.matchAll(f)

	pages := (len(matched) + f.PageSize - 1) / f.PageSize
	var pageVulns []Entry
	if f.Page > pages {
		pageVulns = []Entry{}
	} else {
		start := (f.Page - 1) * f.PageSize
		end := start + f.PageSize
		if end > len(matched) {
			end = len(matched)
		}
		pageVulns = make([]Entry, end-start)
		copy(pageVulns, matched[start:end])
	}

	return ListPage{
		Vulns:      pageVulns,
		Total:      total,
		Matched:    len(matched),
		ByLabel:    byLabel,
		BySeverity: bySeverity,
		Page:       f.Page,
		PageSize:   f.PageSize,
	}
}

func (l *Library) matchAll(f Filter) (total int, byLabel, bySeverity map[string]int, matched []Entry) {
	byLabel = make(map[string]int, len(Labels))
	for _, lbl := range Labels {
		byLabel[lbl] = 0
	}
	bySeverity = make(map[string]int, len(severityBuckets))
	for _, sev := range severityBuckets {
		bySeverity[sev] = 0
	}

	l.mu.Lock()
	total = len(l.order)
	matched = make([]Entry, 0, len(l.order))
	for _, key := range l.order {
		e := *l.byKey[key]
		if !keep(e, f.Project, f.Q) {
			continue
		}
		lbl := e.Label
		if lbl == "" {
			lbl = LabelPending
		}
		byLabel[lbl]++

		sev := model.NormalizeSeverity(e.Severity)
		if sev == "" {
			sev = SeverityNone
		}
		bySeverity[sev]++

		if f.Label != "" && lbl != f.Label {
			continue
		}
		if f.Severity != "" && sev != f.Severity {
			continue
		}
		matched = append(matched, e)
	}
	l.mu.Unlock()

	sortEntries(matched, f.Sort)
	return total, byLabel, bySeverity, matched
}

func sortEntries(entries []Entry, mode string) {
	sort.SliceStable(entries, func(i, j int) bool {
		a, b := entries[i], entries[j]
		if mode == SortSeverity {
			ra, rb := model.SeverityRank(a.Severity), model.SeverityRank(b.Severity)
			if ra != rb {
				return ra > rb
			}
		}
		if !a.CreatedAt.Equal(b.CreatedAt) {
			return a.CreatedAt.After(b.CreatedAt)
		}
		return a.ID > b.ID
	})
}
