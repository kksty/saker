package ledger

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

const (
	ServiceReclassifyActionKeep       = "keep"
	ServiceReclassifyActionReclassify = "reclassify"
	ServiceReclassifyActionWithdrawn  = "withdrawn"

	ServiceReclassifyProposedNote = "note"
)

type Counts struct {
	Total             int `json:"total"`
	Keep              int `json:"keep"`
	Reclassify        int `json:"reclassify"`
	Review            int `json:"review"`
	Withdrawn         int `json:"withdrawn"`
	PlaybooksAffected int `json:"playbooks_affected"`
}

type ServiceReclassifyItem struct {
	FactID        string           `json:"fact_id"`
	IntentID      string           `json:"intent_id"`
	Title         string           `json:"title"`
	Summary       string           `json:"summary"`
	Scope         *model.FactScope `json:"scope"`
	Tags          []string         `json:"tags"`
	Result        string           `json:"result"`
	ClaimVersion  uint64           `json:"claim_version"`
	EvidenceCount int              `json:"evidence_count"`
	Action        string           `json:"action"`
	ProposedKind  string           `json:"proposed_kind"`
	Review        bool             `json:"review"`
	Reason        string           `json:"reason"`
	PlaybookRefs  []string         `json:"playbook_refs"`
	GoalRefs      []string         `json:"goal_refs"`
}

type ServiceReclassifyPlan struct {
	Items  []ServiceReclassifyItem `json:"items"`
	Counts Counts                  `json:"counts"`
}

const ServiceReclassifyAuditKind = "service_reclassify"

// ServiceReclassifyAudit is both the ledger-stored audit payload and the
// external JSON copy that can be re-exported from it.
type ServiceReclassifyAudit struct {
	ID                   string                  `json:"id"`
	At                   time.Time               `json:"at"`
	Plan                 ServiceReclassifyPlan   `json:"plan"`
	Decisions            map[string]string       `json:"decisions"`
	IncludeReview        bool                    `json:"include_review,omitempty"`
	Applied              []string                `json:"applied"`
	Skipped              []ServiceReclassifyItem `json:"skipped"`
	Backup               string                  `json:"backup,omitempty"`
	PlaybooksToReconfirm []string                `json:"playbooks_to_reconfirm"`
}

type ServiceReclassifyAuditOptions struct {
	Backup  string
	At      time.Time
	AuditID string
}

func PlanServiceReclassify(db store.DB) ServiceReclassifyPlan {
	playbookRefs := reclassifyPlaybookRefs(db.Playbooks)
	goalRefs := reclassifyGoalRefs(db.Goals)

	plan := ServiceReclassifyPlan{Items: make([]ServiceReclassifyItem, 0)}
	affectedPlaybooks := map[string]bool{}
	for _, f := range db.Facts {
		if !strings.EqualFold(strings.TrimSpace(f.Kind), "service") {
			continue
		}
		pbRefs := append([]string{}, playbookRefs[f.ID]...)
		if pbRefs == nil {
			pbRefs = []string{}
		}
		gRefs := append([]string{}, goalRefs[f.ID]...)
		if gRefs == nil {
			gRefs = []string{}
		}
		tags := append([]string{}, f.Tags...)
		if tags == nil {
			tags = []string{}
		}
		item := ServiceReclassifyItem{
			FactID:        f.ID,
			IntentID:      f.IntentID,
			Title:         f.Title,
			Summary:       f.Summary,
			Scope:         cloneScope(f.AppliesTo),
			Tags:          tags,
			Result:        f.Result(),
			ClaimVersion:  f.ClaimVersion,
			EvidenceCount: len(f.EvidenceIDs),
			PlaybookRefs:  pbRefs,
			GoalRefs:      gRefs,
		}
		_, titleErr := model.ValidateFactShape("service", nil, f.Title)
		switch {
		case f.Withdrawn():
			item.Action = ServiceReclassifyActionWithdrawn
		default:
			if _, shapeErr := model.ValidateFactShape("service", f.AppliesTo, f.Title); shapeErr == nil {
				item.Action = ServiceReclassifyActionKeep
			} else {
				item.Action = ServiceReclassifyActionReclassify
				item.ProposedKind = ServiceReclassifyProposedNote
				item.Reason = serviceReclassifyReason(f)
				item.Review = serviceReclassifyNeedsReview(f, titleErr != nil, pbRefs)
			}
		}
		plan.Counts.Total++
		switch item.Action {
		case ServiceReclassifyActionKeep:
			plan.Counts.Keep++
		case ServiceReclassifyActionReclassify:
			plan.Counts.Reclassify++
			for _, id := range item.PlaybookRefs {
				affectedPlaybooks[id] = true
			}
		case ServiceReclassifyActionWithdrawn:
			plan.Counts.Withdrawn++
		}
		if item.Review {
			plan.Counts.Review++
		}
		plan.Items = append(plan.Items, item)
	}
	plan.Counts.PlaybooksAffected = len(affectedPlaybooks)
	return plan
}

func serviceReclassifyReason(f model.Fact) string {
	_, shapeErr := model.ValidateFactShape("service", f.AppliesTo, f.Title)
	if shapeErr == nil {
		return ""
	}
	problems := make([]string, 0, 2)
	scopeInvalid := f.AppliesTo != nil && !reclassifyScopeAllowed(f.AppliesTo.Kind)
	if scopeInvalid {
		problems = append(problems, shapeErr.Error())
	}
	if _, titleErr := model.ValidateFactShape("service", nil, f.Title); titleErr != nil {
		problems = append(problems, titleErr.Error())
	}
	if len(problems) == 0 {
		problems = append(problems, shapeErr.Error())
	}
	return strings.Join(problems, "；")
}

func serviceReclassifyNeedsReview(f model.Fact, titleInvalid bool, playbookRefs []string) bool {
	if f.AppliesTo != nil {
		switch strings.ToLower(strings.TrimSpace(f.AppliesTo.Kind)) {
		case model.ScopeHost:
			return true
		case model.ScopeService:
			if titleInvalid {
				return true
			}
		}
	}
	for _, tag := range f.Tags {
		lower := strings.ToLower(strings.TrimSpace(tag))
		if strings.HasPrefix(lower, "exposure:") || strings.HasPrefix(lower, "bypass:") {
			return true
		}
	}
	switch strings.ToLower(strings.TrimSpace(f.Result())) {
	case "accepted", "allowed", "bypassed", "write-accepted", "200", "ok", "observed",
		"schema-disclosure", "exposed-masked", "reached-app", "valid-path":
		return true
	}
	return len(playbookRefs) > 0
}

func reclassifyScopeAllowed(kind string) bool {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case model.ScopeHost, model.ScopeService:
		return true
	}
	return false
}

func reclassifyPlaybookRefs(playbooks []model.Playbook) map[string][]string {
	sets := map[string]map[string]bool{}
	for _, p := range playbooks {
		if p.ID == "" {
			continue
		}
		for _, id := range p.FromFactIDs {
			id = strings.TrimSpace(id)
			if id == "" {
				continue
			}
			if sets[id] == nil {
				sets[id] = map[string]bool{}
			}
			sets[id][p.ID] = true
		}
	}
	return sortedRefSets(sets)
}

func reclassifyGoalRefs(goals []model.Goal) map[string][]string {
	sets := map[string]map[string]bool{}
	for _, g := range goals {
		if g.ID == "" {
			continue
		}
		for _, id := range g.From {
			id = strings.TrimSpace(id)
			if id == "" {
				continue
			}
			if sets[id] == nil {
				sets[id] = map[string]bool{}
			}
			sets[id][g.ID] = true
		}
	}
	return sortedRefSets(sets)
}

func sortedRefSets(sets map[string]map[string]bool) map[string][]string {
	out := make(map[string][]string, len(sets))
	for factID, ids := range sets {
		list := make([]string, 0, len(ids))
		for id := range ids {
			list = append(list, id)
		}
		sort.Strings(list)
		out[factID] = list
	}
	return out
}

type serviceReclassifyChange struct {
	item    ServiceReclassifyItem
	current model.Fact
	target  string
}

func PreflightServiceReclassify(st *store.Store, plan ServiceReclassifyPlan, includeReview bool, decisions map[string]string) error {
	_, _, err := resolveServiceReclassify(st, plan, includeReview, decisions)
	return err
}

func ApplyServiceReclassify(st *store.Store, plan ServiceReclassifyPlan, includeReview bool, decisions map[string]string) (applied []string, skipped []ServiceReclassifyItem, err error) {
	applied, skipped, _, err = ApplyServiceReclassifyAudited(st, plan, includeReview, decisions, ServiceReclassifyAuditOptions{})
	return
}

// ApplyServiceReclassifyAudited applies all planned fact changes and the audit
// record in one store transaction. A failed flush rolls back facts, history,
// indexes, relations and the audit together; applied is empty in that case.
func ApplyServiceReclassifyAudited(st *store.Store, plan ServiceReclassifyPlan, includeReview bool, decisions map[string]string, options ServiceReclassifyAuditOptions) (applied []string, skipped []ServiceReclassifyItem, audit ServiceReclassifyAudit, err error) {
	changes, skipped, err := resolveServiceReclassify(st, plan, includeReview, decisions)
	if err != nil {
		return nil, nil, audit, err
	}
	applied = make([]string, 0, len(changes))
	if skipped == nil {
		skipped = []ServiceReclassifyItem{}
	}
	at := options.At
	if at.IsZero() {
		at = time.Now().UTC()
	}
	id := strings.TrimSpace(options.AuditID)
	if id == "" {
		id = store.NewID("migration")
	}
	decisionsCopy := make(map[string]string, len(decisions))
	for key, value := range decisions {
		decisionsCopy[key] = value
	}
	for _, change := range changes {
		applied = append(applied, change.item.FactID)
	}
	audit = ServiceReclassifyAudit{
		ID: id, At: at, Plan: plan, Decisions: decisionsCopy, IncludeReview: includeReview,
		Applied: append([]string(nil), applied...), Skipped: skipped, Backup: options.Backup,
		PlaybooksToReconfirm: reclassifyPlaybooksToReconfirm(plan, applied),
	}
	if len(changes) == 0 {
		return applied, skipped, audit, nil
	}
	updates := make([]store.FactUpdate, 0, len(changes))
	for _, change := range changes {
		change := change
		updates = append(updates, store.FactUpdate{
			ID: change.item.FactID, ExpectedClaimVersion: change.current.ClaimVersion,
			Apply: func(f *model.Fact) { f.Kind = change.target },
		})
	}
	payload, marshalErr := json.Marshal(audit)
	if marshalErr != nil {
		return nil, skipped, ServiceReclassifyAudit{}, fmt.Errorf("编码迁移审计失败：%w", marshalErr)
	}
	updated, updateErr := st.UpdateFactsAtomically(updates, &store.MigrationAudit{
		ID: id, Kind: ServiceReclassifyAuditKind, At: at, Payload: payload,
	})
	if updateErr != nil {
		return nil, skipped, ServiceReclassifyAudit{}, fmt.Errorf("更新事实失败（整批回滚）：%w", updateErr)
	}
	for i, change := range changes {
		if updated[i].Kind != change.target {
			return nil, skipped, ServiceReclassifyAudit{}, fmt.Errorf("事实 %s 更新后 kind=%q，期望 %q", change.item.FactID, updated[i].Kind, change.target)
		}
		if updated[i].ClaimVersion <= change.current.ClaimVersion {
			return nil, skipped, ServiceReclassifyAudit{}, fmt.Errorf("事实 %s 的 claim_version 未递增（v%d→v%d）", change.item.FactID, change.current.ClaimVersion, updated[i].ClaimVersion)
		}
	}
	return applied, skipped, audit, nil
}

func reclassifyPlaybooksToReconfirm(plan ServiceReclassifyPlan, applied []string) []string {
	appliedSet := make(map[string]bool, len(applied))
	for _, id := range applied {
		appliedSet[id] = true
	}
	refs := map[string]bool{}
	for _, item := range plan.Items {
		if !appliedSet[item.FactID] {
			continue
		}
		for _, id := range item.PlaybookRefs {
			if id != "" {
				refs[id] = true
			}
		}
	}
	out := make([]string, 0, len(refs))
	for id := range refs {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

func resolveServiceReclassify(st *store.Store, plan ServiceReclassifyPlan, includeReview bool, decisions map[string]string) ([]serviceReclassifyChange, []ServiceReclassifyItem, error) {
	if st == nil {
		return nil, nil, fmt.Errorf("账本未打开，无法迁移")
	}
	items := make(map[string]ServiceReclassifyItem, len(plan.Items))
	for _, item := range plan.Items {
		if _, dup := items[item.FactID]; dup {
			return nil, nil, fmt.Errorf("迁移计划包含重复事实 %s，请重新规划", item.FactID)
		}
		items[item.FactID] = item
	}
	decisive := make(map[string]string, len(decisions))
	for id, target := range decisions {
		if _, ok := items[id]; !ok {
			return nil, nil, fmt.Errorf("decisions 引用了计划外事实 %s", id)
		}
		normalized := strings.ToLower(strings.TrimSpace(target))
		if !reclassifyTargetAllowed(normalized) {
			return nil, nil, fmt.Errorf("事实 %s 的目标 kind %q 不在 note/host/vuln/access/cred/keep 内", id, target)
		}
		decisive[id] = normalized
	}

	changes := make([]serviceReclassifyChange, 0)
	skipped := make([]ServiceReclassifyItem, 0)
	for _, item := range plan.Items {
		decision, hasDecision := decisive[item.FactID]
		target := ""
		switch item.Action {
		case ServiceReclassifyActionKeep:
			if !hasDecision || decision == ServiceReclassifyActionKeep {
				continue
			}
			target = decision
		case ServiceReclassifyActionReclassify:
			if hasDecision {
				if decision == ServiceReclassifyActionKeep {
					skipped = append(skipped, item)
					continue
				}
				target = decision
			} else {
				if item.Review && !includeReview {
					skipped = append(skipped, item)
					continue
				}
				target = item.ProposedKind
			}
		case ServiceReclassifyActionWithdrawn:
			if hasDecision && decision != ServiceReclassifyActionKeep {
				return nil, nil, fmt.Errorf("事实 %s 已撤回，不参与本次迁移", item.FactID)
			}
			continue
		default:
			return nil, nil, fmt.Errorf("迁移计划项 %s 的 action %q 无效，请重新规划", item.FactID, item.Action)
		}
		if target == "" || target == ServiceReclassifyActionKeep || !reclassifyTargetAllowed(target) {
			return nil, nil, fmt.Errorf("迁移计划项 %s 的目标 kind %q 无效", item.FactID, target)
		}

		current, ok := st.FactByID(item.FactID)
		if !ok {
			return nil, nil, fmt.Errorf("待改事实 %s 已不存在，请重新规划", item.FactID)
		}
		if !strings.EqualFold(strings.TrimSpace(current.Kind), "service") {
			return nil, nil, fmt.Errorf("事实 %s 的当前 kind 已是 %q，不是 service，请重新规划", item.FactID, current.Kind)
		}
		if current.ClaimVersion != item.ClaimVersion {
			return nil, nil, fmt.Errorf("事实 %s 的 claim_version 已从 v%d 变为 v%d，请重新规划", item.FactID, item.ClaimVersion, current.ClaimVersion)
		}
		if current.Withdrawn() {
			return nil, nil, fmt.Errorf("事实 %s 已撤回，不参与本次迁移", item.FactID)
		}
		if target == "host" {
			if _, err := model.ValidateFactShape("host", current.AppliesTo, current.Title); err != nil {
				return nil, nil, fmt.Errorf("事实 %s 不能改为 host：%v", item.FactID, err)
			}
		}
		changes = append(changes, serviceReclassifyChange{item: item, current: current, target: target})
	}
	return changes, skipped, nil
}

func reclassifyTargetAllowed(target string) bool {
	switch target {
	case "note", "host", "vuln", "access", "cred", ServiceReclassifyActionKeep:
		return true
	}
	return false
}
