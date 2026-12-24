package vulnlib

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	LabelPending       = "pending"
	LabelInProgress    = "in_progress"
	LabelConfirmed     = "confirmed"
	LabelResolved      = "resolved"
	LabelFixed         = "fixed"
	LabelFalsePositive = "false_positive"
	LabelIgnored       = "ignored"
	LabelDuplicate     = "duplicate"
	LabelRiskAccepted  = "risk_accepted"
)

var Labels = []string{
	LabelPending,
	LabelInProgress,
	LabelConfirmed,
	LabelResolved,
	LabelFixed,
	LabelFalsePositive,
	LabelIgnored,
	LabelDuplicate,
	LabelRiskAccepted,
}

var labelTexts = map[string]string{
	LabelPending:       "未处理",
	LabelInProgress:    "处理中",
	LabelConfirmed:     "已确认",
	LabelResolved:      "已处理",
	LabelFixed:         "已修复",
	LabelFalsePositive: "误报",
	LabelIgnored:       "忽略",
	LabelDuplicate:     "重复",
	LabelRiskAccepted:  "风险接受",
}

func ValidLabel(label string) bool {
	_, ok := labelTexts[label]
	return ok
}

func LabelText(label string) string {
	if text, ok := labelTexts[label]; ok {
		return text
	}
	return label
}

const MaxLabelBatch = 500

type LabelChange struct {
	IDs     []string
	Label   string
	Project string
}

type LabelState struct {
	ID        string    `json:"id"`
	SourceID  string    `json:"source_id"`
	ProjectID string    `json:"project_id"`
	Label     string    `json:"label"`
	LabeledAt time.Time `json:"labeled_at,omitzero"`
}

type LabelResult struct {
	Changed int          `json:"changed"`
	Labeled []LabelState `json:"labeled"`
}

var (
	ErrBadLabel = errors.New("无效的漏洞标签")
	ErrBadBatch = fmt.Errorf("批量打标条目数须在 1 到 %d 之间", MaxLabelBatch)
)

type UnknownRefsError struct{ Refs []string }

func (e *UnknownRefsError) Error() string {
	return fmt.Sprintf("未找到漏洞条目: %s", strings.Join(e.Refs, ", "))
}

func (l *Library) SetLabels(change LabelChange, at time.Time) (LabelResult, error) {
	if !ValidLabel(change.Label) {
		return LabelResult{}, fmt.Errorf("%w: %q", ErrBadLabel, change.Label)
	}
	refs := make([]string, 0, len(change.IDs))
	for _, raw := range change.IDs {
		if ref := strings.TrimSpace(raw); ref != "" {
			refs = append(refs, ref)
		}
	}
	if len(refs) == 0 || len(refs) > MaxLabelBatch {
		return LabelResult{}, fmt.Errorf("%w: %d", ErrBadBatch, len(refs))
	}

	project := strings.TrimSpace(change.Project)

	l.mu.Lock()
	defer l.mu.Unlock()

	seen := make(map[string]bool, len(refs))
	targets := make([]*Entry, 0, len(refs))
	var unknown []string
	for _, ref := range refs {
		var key string
		if project != "" {
			if cand := keyOf(project, ref); l.byKey[cand] != nil {
				key = cand
			}
		}
		if key == "" {
			if cand, ok := l.byID[ref]; ok && l.byKey[cand] != nil {
				key = cand
			}
		}
		if key == "" {
			unknown = append(unknown, ref)
			continue
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		targets = append(targets, l.byKey[key])
	}
	if len(unknown) > 0 {
		return LabelResult{}, &UnknownRefsError{Refs: unknown}
	}

	type snapshot struct {
		entry     *Entry
		label     string
		labeledAt time.Time
	}
	var changed []snapshot
	for _, e := range targets {
		if e.Label == change.Label {
			continue
		}
		changed = append(changed, snapshot{
			entry:     e,
			label:     e.Label,
			labeledAt: e.LabeledAt,
		})
		e.Label = change.Label
		e.LabeledAt = at
	}

	if len(changed) > 0 {
		if err := l.flush(); err != nil {
			for _, s := range changed {
				s.entry.Label = s.label
				s.entry.LabeledAt = s.labeledAt
			}
			return LabelResult{}, err
		}
	}

	labeled := make([]LabelState, 0, len(targets))
	for _, e := range targets {
		labeled = append(labeled, LabelState{
			ID:        e.ID,
			SourceID:  e.SourceID,
			ProjectID: e.ProjectID,
			Label:     e.Label,
			LabeledAt: e.LabeledAt,
		})
	}
	return LabelResult{Changed: len(changed), Labeled: labeled}, nil
}
