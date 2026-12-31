package ledger

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

const (
	HostTitleRepairActionKeep      = "keep"
	HostTitleRepairActionRepair    = "repair"
	HostTitleRepairActionReview    = "review"
	HostTitleRepairActionWithdrawn = "withdrawn"

	HostTitleRepairAuditKind = "host_title_repair"
)

type HostTitleRepairCounts struct {
	Total     int `json:"total"`
	Keep      int `json:"keep"`
	Repair    int `json:"repair"`
	Review    int `json:"review"`
	Withdrawn int `json:"withdrawn"`
}

type HostTitleRepairItem struct {
	FactID        string           `json:"fact_id"`
	IntentID      string           `json:"intent_id,omitempty"`
	Title         string           `json:"title"`
	Summary       string           `json:"summary,omitempty"`
	EntityRef     string           `json:"entity_ref,omitempty"`
	Scope         *model.FactScope `json:"scope,omitempty"`
	ClaimVersion  uint64           `json:"claim_version"`
	Action        string           `json:"action"`
	Review        bool             `json:"review,omitempty"`
	ProposedTitle string           `json:"proposed_title,omitempty"`
	Reason        string           `json:"reason,omitempty"`
	Candidates    []string         `json:"candidates,omitempty"`
	Basis         []string         `json:"basis,omitempty"`
}

type HostTitleRepairPlan struct {
	Items  []HostTitleRepairItem `json:"items"`
	Counts HostTitleRepairCounts `json:"counts"`
}

type HostTitleRepairApplied struct {
	FactID        string `json:"fact_id"`
	OriginalTitle string `json:"original_title"`
	RepairedTitle string `json:"repaired_title"`
	ClaimVersion  uint64 `json:"claim_version"`
}

type HostTitleRepairAudit struct {
	ID        string                   `json:"id"`
	At        time.Time                `json:"at"`
	Plan      HostTitleRepairPlan      `json:"plan"`
	Decisions map[string]string        `json:"decisions"`
	Applied   []HostTitleRepairApplied `json:"applied"`
	Skipped   []HostTitleRepairItem    `json:"skipped"`
	Backup    string                   `json:"backup,omitempty"`
}

type HostTitleRepairAuditOptions struct {
	Backup  string
	At      time.Time
	AuditID string
}

var hostTitleCandidatePattern = regexp.MustCompile(`(?i)(?:[0-9]{1,3}\.){3}[0-9]{1,3}(?::[0-9]+)?|\[[0-9a-f:]+\](?::[0-9]+)?`)
var hostTitleDomainPattern = regexp.MustCompile(`(?i)\b[a-z0-9](?:[a-z0-9_-]{0,61}[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9_-]{0,61}[a-z0-9])?)+\b(?::[0-9]+)?`)
var hostTitleIPv6RunPattern = regexp.MustCompile(`(?i)[0-9a-f:.]+`)

// leadingHostTitleCandidate finds a host[:port] that starts the title and is
// followed by a description or the end. It is deliberately conservative: URL
// titles, userinfo and invalid ports are not treated as an unambiguous fix.
func leadingHostTitleCandidate(title string) (candidate, rest string, ok bool) {
	trimmed := strings.TrimSpace(title)
	if trimmed == "" || strings.Contains(trimmed, "://") {
		return "", "", false
	}
	for cut := len(trimmed); cut > 0; cut-- {
		if !utf8.ValidString(trimmed[:cut]) {
			continue
		}
		prefix := trimmed[:cut]
		if strings.IndexFunc(prefix, unicode.IsSpace) >= 0 {
			continue
		}
		if !hostTitleValues(prefix) {
			continue
		}
		if cut < len(trimmed) {
			r, _ := utf8.DecodeRuneInString(trimmed[cut:])
			if !hostTitleBoundary(r) {
				continue
			}
		}
		rest = strings.TrimSpace(trimmed[cut:])
		if strings.HasPrefix(rest, ":") {
			// An invalid port directly after the address is not a safe format
			// repair; without a structured source this stays for review.
			return "", "", false
		}
		return prefix, rest, true
	}
	return "", "", false
}

func hostTitleBoundary(r rune) bool {
	if unicode.IsSpace(r) || r > unicode.MaxASCII {
		return true
	}
	switch r {
	case '(', '[', '{', ',', ';', ':', '|', '/', '\\', '=', '+', '~', '^', '*', '?', '\'', '"', '<', '>':
		return true
	}
	return false
}

func hostTitleValues(title string) bool {
	host, ok := (model.Fact{Kind: "host", Title: title}).RawHost()
	return ok && strings.TrimSpace(host) != ""
}

func hostTitleHost(title string) (string, bool) {
	host, ok := (model.Fact{Kind: "host", Title: title}).RawHost()
	if !ok {
		return "", false
	}
	return strings.ToLower(host), true
}

type hostTitleSourceCandidate struct {
	Value  string
	Host   string
	Source string
}

func structuredHostTitleCandidates(f model.Fact) []hostTitleSourceCandidate {
	out := []hostTitleSourceCandidate{}
	if ref := strings.TrimSpace(f.EntityRef); strings.HasPrefix(strings.ToLower(ref), "host:") {
		value := strings.TrimSpace(ref[len("host:"):])
		if value != "" {
			if host, ok := hostTitleHost(value); ok {
				out = append(out, hostTitleSourceCandidate{Value: value, Host: host, Source: "entity_ref"})
			} else {
				out = append(out, hostTitleSourceCandidate{Value: value, Source: "entity_ref"})
			}
		}
	}
	if f.AppliesTo != nil && strings.EqualFold(strings.TrimSpace(f.AppliesTo.Kind), model.ScopeHost) {
		if value := strings.TrimSpace(f.AppliesTo.Value); value != "" {
			if host, ok := hostTitleHost(value); ok {
				out = append(out, hostTitleSourceCandidate{Value: value, Host: host, Source: "applies_to"})
			} else {
				out = append(out, hostTitleSourceCandidate{Value: value, Source: "applies_to"})
			}
		}
	}
	return out
}

func titleHostCandidates(title string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, pattern := range []*regexp.Regexp{hostTitleCandidatePattern, hostTitleDomainPattern} {
		for _, match := range pattern.FindAllString(title, -1) {
			host, ok := hostTitleHost(match)
			if !ok || seen[host] {
				continue
			}
			seen[host] = true
			out = append(out, host)
		}
	}
	for _, run := range hostTitleIPv6RunPattern.FindAllString(title, -1) {
		if strings.Count(run, ":") < 2 {
			continue
		}
		host, ok := hostTitleHost(run)
		if !ok || seen[host] {
			continue
		}
		seen[host] = true
		out = append(out, host)
	}
	sort.Strings(out)
	return out
}

func PlanHostTitleRepairs(db store.DB) HostTitleRepairPlan {
	plan := HostTitleRepairPlan{Items: make([]HostTitleRepairItem, 0)}
	for _, f := range db.Facts {
		if !strings.EqualFold(strings.TrimSpace(f.Kind), "host") {
			continue
		}
		item := HostTitleRepairItem{
			FactID: f.ID, IntentID: f.IntentID, Title: f.Title, Summary: f.Summary,
			EntityRef: f.EntityRef, Scope: cloneScope(f.AppliesTo), ClaimVersion: f.ClaimVersion,
		}
		if f.Withdrawn() {
			item.Action = HostTitleRepairActionWithdrawn
			item.Reason = "已撤回的 host 事实不参与标题修复"
		} else if _, err := model.ValidateFactShape("host", f.AppliesTo, f.Title); err == nil {
			item.Action = HostTitleRepairActionKeep
		} else if f.AppliesTo != nil && !strings.EqualFold(strings.TrimSpace(f.AppliesTo.Kind), model.ScopeHost) {
			item.Action = HostTitleRepairActionReview
			item.Reason = "applies_to 不是 host 作用域；仅修标题不会让事实重新进入覆盖，需人工确认原值与作用域"
		} else {
			item = classifyHostTitleRepair(item, f)
		}
		item.Review = item.Action == HostTitleRepairActionReview
		plan.Counts.Total++
		switch item.Action {
		case HostTitleRepairActionKeep:
			plan.Counts.Keep++
		case HostTitleRepairActionRepair:
			plan.Counts.Repair++
		case HostTitleRepairActionReview:
			plan.Counts.Review++
		case HostTitleRepairActionWithdrawn:
			plan.Counts.Withdrawn++
		}
		plan.Items = append(plan.Items, item)
	}
	return plan
}

func classifyHostTitleRepair(item HostTitleRepairItem, f model.Fact) HostTitleRepairItem {
	structured := structuredHostTitleCandidates(f)
	if len(structured) > 0 {
		for _, c := range structured {
			item.Candidates = appendUniqueSorted(item.Candidates, c.Value)
			item.Basis = appendUniqueSorted(item.Basis, c.Source)
			if c.Host == "" {
				item.Action = HostTitleRepairActionReview
				item.Reason = c.Source + " 不能解析为合法 host 原值：" + c.Value
				return item
			}
		}
	}
	titleCandidates := titleHostCandidates(f.Title)
	for _, host := range titleCandidates {
		item.Candidates = appendUniqueSorted(item.Candidates, host)
	}
	if len(titleCandidates) > 1 {
		item.Action = HostTitleRepairActionReview
		item.Reason = "标题中出现多个 host 候选，无法无歧义确认原值"
		return item
	}
	if strings.Contains(f.Title, "*") {
		item.Action = HostTitleRepairActionReview
		item.Reason = "标题含通配符；改写为单一 host 会改变对象范围，需人工确认"
		return item
	}
	if strings.Contains(f.Title, "://") {
		item.Action = HostTitleRepairActionReview
		item.Reason = "标题含 URL；按主机原值修复会丢失路径/协议语义，需人工确认"
		return item
	}

	// Structured sources must agree with each other.
	structuredHost := ""
	for _, c := range structured {
		if c.Host == "" {
			continue
		}
		if structuredHost == "" {
			structuredHost = c.Host
		} else if structuredHost != c.Host {
			item.Action = HostTitleRepairActionReview
			item.Reason = "entity_ref 与 applies_to 指向不同的 host，需人工确认对象"
			return item
		}
	}

	leading, rest, hasLeading := leadingHostTitleCandidate(f.Title)
	leadingHost := ""
	if hasLeading {
		leadingHost, _ = hostTitleHost(leading)
		item.Basis = appendUniqueSorted(item.Basis, "title-leading-host")
		item.Candidates = appendUniqueSorted(item.Candidates, leading)
		if len(titleCandidates) == 0 {
			item.Candidates = appendUniqueSorted(item.Candidates, leadingHost)
		}
	}
	if hasLeading && rest != "" {
		first, _ := utf8.DecodeRuneInString(rest)
		if strings.ContainsRune("/?\\", first) {
			item.Action = HostTitleRepairActionReview
			item.Reason = "标题开头的 host 后紧跟路径、查询或网段分隔符；改成空白分隔会改变对象范围（例如把路径或 CIDR 当成整台主机），需人工确认"
			return item
		}
	}
	if hasLeading {
		for _, candidate := range titleCandidates {
			if candidate != leadingHost {
				item.Action = HostTitleRepairActionReview
				item.Reason = "标题开头可解析为 " + leadingHost + "，但标题中还有另一个 host 候选 " + candidate + "；无法确认要保留哪一个对象"
				return item
			}
		}
	}
	if structuredHost != "" && leadingHost != "" && structuredHost != leadingHost {
		item.Action = HostTitleRepairActionReview
		item.Reason = "标题开头的 host 与结构化字段不一致（" + leadingHost + " ≠ " + structuredHost + "），需人工确认对象"
		return item
	}
	if len(structured) > 0 && structuredHost == "" {
		item.Action = HostTitleRepairActionReview
		item.Reason = "结构化字段不能确认合法 host 原值"
		return item
	}
	if hasLeading && structuredHost != "" {
		item.Action = HostTitleRepairActionRepair
		item.ProposedTitle = leading
		if rest != "" {
			item.ProposedTitle += " " + rest
		}
		item.Reason = "标题开头的 host 与结构化字段一致，仅把原值与描述之间的分隔改为空白"
		return item
	}
	if hasLeading && len(structured) == 0 {
		item.Action = HostTitleRepairActionRepair
		item.ProposedTitle = leading
		if rest != "" {
			item.ProposedTitle += " " + rest
		}
		item.Reason = "标题以合法 host 原值开头，仅把原值与描述之间的分隔改为空白"
		return item
	}
	if structuredHost != "" && !hasLeading && len(titleCandidates) == 0 {
		item.Action = HostTitleRepairActionRepair
		item.ProposedTitle = structuredHost
		item.Reason = "标题没有可解析的 host 原值，结构化字段唯一确认 host；用结构化原值修复标题"
		return item
	}
	item.Action = HostTitleRepairActionReview
	if len(item.Candidates) == 0 {
		item.Reason = "缺少可确认 host 原值的依据（标题开头、entity_ref、applies_to 都没有合法值）"
	} else {
		item.Reason = "候选不足以无歧义确认原值，需人工复核"
	}
	return item
}

func appendUniqueSorted(list []string, value string) []string {
	if strings.TrimSpace(value) == "" {
		return list
	}
	for _, existing := range list {
		if existing == value {
			return list
		}
	}
	list = append(list, value)
	sort.Strings(list)
	return list
}

// ApplyHostTitleRepairs changes only titles that were unambiguously classified
// as repair (or explicitly chosen through decisions). The audit record commits
// with the title changes in the same transaction.
func ApplyHostTitleRepairs(st *store.Store, plan HostTitleRepairPlan, decisions map[string]string, options HostTitleRepairAuditOptions) (applied []HostTitleRepairApplied, skipped []HostTitleRepairItem, audit HostTitleRepairAudit, err error) {
	return applyHostTitleRepairs(st, plan, decisions, options)
}

func applyHostTitleRepairs(st *store.Store, plan HostTitleRepairPlan, decisions map[string]string, options HostTitleRepairAuditOptions) (applied []HostTitleRepairApplied, skipped []HostTitleRepairItem, audit HostTitleRepairAudit, err error) {
	if st == nil {
		return nil, nil, audit, fmt.Errorf("账本未打开，无法修复 host 标题")
	}
	items := make(map[string]HostTitleRepairItem, len(plan.Items))
	for _, item := range plan.Items {
		if _, dup := items[item.FactID]; dup {
			return nil, nil, audit, fmt.Errorf("host 标题修复计划包含重复事实 %s，请重新规划", item.FactID)
		}
		items[item.FactID] = item
	}
	decisive := make(map[string]string, len(decisions))
	for id, target := range decisions {
		if _, ok := items[id]; !ok {
			return nil, nil, audit, fmt.Errorf("host 标题修复 decisions 引用了计划外事实 %s", id)
		}
		decisive[id] = strings.TrimSpace(target)
	}
	type hostChange struct {
		item    HostTitleRepairItem
		current model.Fact
		target  string
	}
	changes := make([]hostChange, 0)
	skipped = []HostTitleRepairItem{}
	for _, item := range plan.Items {
		decision, hasDecision := decisive[item.FactID]
		target := item.ProposedTitle
		switch item.Action {
		case HostTitleRepairActionKeep:
			if !hasDecision || decision == "" || decision == item.Title {
				continue
			}
			target = decision
		case HostTitleRepairActionRepair:
			if hasDecision {
				if decision == "" || decision == item.Title {
					skipped = append(skipped, item)
					continue
				}
				target = decision
			}
		case HostTitleRepairActionReview:
			if !hasDecision || decision == "" || decision == item.Title {
				skipped = append(skipped, item)
				continue
			}
			target = decision
		case HostTitleRepairActionWithdrawn:
			continue
		default:
			return nil, nil, audit, fmt.Errorf("host 标题修复计划项 %s 的 action %q 无效，请重新规划", item.FactID, item.Action)
		}
		current, ok := st.FactByID(item.FactID)
		if !ok {
			return nil, nil, audit, fmt.Errorf("待修复事实 %s 已不存在，请重新规划", item.FactID)
		}
		if !strings.EqualFold(strings.TrimSpace(current.Kind), "host") {
			return nil, nil, audit, fmt.Errorf("事实 %s 的当前 kind 已是 %q，不是 host，请重新规划", item.FactID, current.Kind)
		}
		if current.ClaimVersion != item.ClaimVersion {
			return nil, nil, audit, fmt.Errorf("事实 %s 的 claim_version 已从 v%d 变为 v%d，请重新规划", item.FactID, item.ClaimVersion, current.ClaimVersion)
		}
		if current.Withdrawn() {
			return nil, nil, audit, fmt.Errorf("事实 %s 已撤回，不参与本次修复", item.FactID)
		}
		if current.Title == target {
			skipped = append(skipped, item)
			continue
		}
		if current.Title != item.Title {
			return nil, nil, audit, fmt.Errorf("事实 %s 的标题已从 %q 变为 %q，与计划不符，请重新规划", item.FactID, item.Title, current.Title)
		}
		if _, shapeErr := model.ValidateFactShape("host", current.AppliesTo, target); shapeErr != nil {
			return nil, nil, audit, fmt.Errorf("事实 %s 的目标标题不能作为 host 原值：%v", item.FactID, shapeErr)
		}
		changes = append(changes, hostChange{item: item, current: current, target: target})
	}
	applied = make([]HostTitleRepairApplied, 0, len(changes))
	at := options.At
	if at.IsZero() {
		at = time.Now().UTC()
	}
	id := strings.TrimSpace(options.AuditID)
	if id == "" {
		id = store.NewID("migration")
	}
	decisionsCopy := make(map[string]string, len(decisive))
	for key, value := range decisive {
		decisionsCopy[key] = value
	}
	for _, change := range changes {
		applied = append(applied, HostTitleRepairApplied{
			FactID: change.item.FactID, OriginalTitle: change.current.Title, RepairedTitle: change.target,
			ClaimVersion: change.current.ClaimVersion,
		})
	}
	audit = HostTitleRepairAudit{
		ID: id, At: at, Plan: plan, Decisions: decisionsCopy,
		Applied: append([]HostTitleRepairApplied(nil), applied...), Skipped: skipped, Backup: options.Backup,
	}
	if len(changes) == 0 {
		return applied, skipped, audit, nil
	}
	updates := make([]store.FactUpdate, 0, len(changes))
	for _, change := range changes {
		change := change
		updates = append(updates, store.FactUpdate{
			ID: change.item.FactID, ExpectedClaimVersion: change.current.ClaimVersion,
			Validate: func(f model.Fact) error {
				if f.Title != change.item.Title {
					return fmt.Errorf("事实 %s 的标题已从 %q 变为 %q，与计划不符，请重新规划", change.item.FactID, change.item.Title, f.Title)
				}
				return nil
			},
			Apply: func(f *model.Fact) { f.Title = change.target },
		})
	}
	payload, marshalErr := json.Marshal(audit)
	if marshalErr != nil {
		return nil, skipped, HostTitleRepairAudit{}, fmt.Errorf("编码 host 标题修复审计失败：%w", marshalErr)
	}
	updated, updateErr := st.UpdateFactsAtomically(updates, &store.MigrationAudit{
		ID: id, Kind: HostTitleRepairAuditKind, At: at, Payload: payload,
	})
	if updateErr != nil {
		return nil, skipped, HostTitleRepairAudit{}, fmt.Errorf("修复 host 标题失败（整批回滚）：%w", updateErr)
	}
	for i, change := range changes {
		if updated[i].Title != change.target {
			return nil, skipped, HostTitleRepairAudit{}, fmt.Errorf("事实 %s 更新后 title=%q，期望 %q", change.item.FactID, updated[i].Title, change.target)
		}
	}
	return applied, skipped, audit, nil
}
