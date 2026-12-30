package report

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/kksty/saker/internal/board"
	"github.com/kksty/saker/internal/evidence"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/retrieval"
	"github.com/kksty/saker/internal/store"
)

type HistoryOptions struct {
	CaseRoot string
	Dir      string
	Store    *store.Store
	DB       *store.DB
	Scope    string
}

type HistoryReport struct {
	ReportID    string           `json:"report_id"`
	Status      string           `json:"status"`
	GeneratedAt time.Time        `json:"generated_at"`
	Meta        Meta             `json:"meta"`
	Integrity   HistoryIntegrity `json:"integrity"`
	History     HistoryAccess    `json:"history"`
	Current     CurrentState     `json:"current"`
	Changes     HistoryChanges   `json:"changes"`
	Summary     HistorySummary   `json:"summary"`
}

type CurrentState struct {
	Available   bool     `json:"available"`
	Deliverable bool     `json:"deliverable"`
	Latest      bool     `json:"latest"`
	Consistent  bool     `json:"consistent"`
	State       string   `json:"state"`
	Status      string   `json:"status"`
	Reasons     []string `json:"reasons"`
	Reason      string   `json:"reason,omitempty"`
	Detail      string   `json:"detail,omitempty"`
	Affected    []string `json:"affected"`
}

type HistoryAccess struct {
	Available bool     `json:"available"`
	Readable  bool     `json:"readable"`
	Reason    string   `json:"reason,omitempty"`
	Detail    string   `json:"detail,omitempty"`
	Files     []string `json:"files"`
}

type DeliveryIntegrity struct {
	OK       bool   `json:"ok"`
	Expected string `json:"expected,omitempty"`
	Actual   string `json:"actual,omitempty"`
	Detail   string `json:"detail,omitempty"`
}

type SnapshotIntegrity struct {
	Present    bool   `json:"present"`
	Readable   bool   `json:"readable"`
	Error      string `json:"error,omitempty"`
	Facts      int    `json:"facts"`
	BasisFacts int    `json:"basis_facts"`
}

type ChecksIntegrity struct {
	Present     bool     `json:"present"`
	OK          bool     `json:"ok"`
	Total       int      `json:"total"`
	FailedRules []string `json:"failed_rules"`
	Error       string   `json:"error,omitempty"`
}

type EvidenceIntegrity struct {
	Path           string   `json:"path"`
	ExpectedDigest string   `json:"expected_digest,omitempty"`
	ActualDigest   string   `json:"actual_digest,omitempty"`
	State          string   `json:"state"`
	FactIDs        []string `json:"fact_ids,omitempty"`
	Detail         string   `json:"detail,omitempty"`
}

type HistoryIntegrity struct {
	OK       bool                `json:"ok"`
	Status   string              `json:"status"`
	Detail   string              `json:"detail,omitempty"`
	Issues   []string            `json:"issues"`
	Delivery DeliveryIntegrity   `json:"delivery"`
	Snapshot SnapshotIntegrity   `json:"snapshot"`
	Checks   ChecksIntegrity     `json:"checks"`
	Evidence []EvidenceIntegrity `json:"evidence"`
	Missing  []string            `json:"missing"`
}

type ScopeChange struct {
	Changed                bool   `json:"changed"`
	AffectsCurrent         bool   `json:"affects_current"`
	OldDigest              string `json:"old_digest,omitempty"`
	NewDigest              string `json:"new_digest,omitempty"`
	OldText                string `json:"old_text,omitempty"`
	NewText                string `json:"new_text,omitempty"`
	OldTaskRevision        uint64 `json:"old_task_revision,omitempty"`
	NewTaskRevision        uint64 `json:"new_task_revision,omitempty"`
	OldConstraintsRevision uint64 `json:"old_constraints_revision,omitempty"`
	NewConstraintsRevision uint64 `json:"new_constraints_revision,omitempty"`
	OldTaskDigest          string `json:"old_task_digest,omitempty"`
	NewTaskDigest          string `json:"new_task_digest,omitempty"`
	OldConstraintsDigest   string `json:"old_constraints_digest,omitempty"`
	NewConstraintsDigest   string `json:"new_constraints_digest,omitempty"`
	Detail                 string `json:"detail,omitempty"`
}

type GoalChange struct {
	Goal           string      `json:"goal"`
	Change         string      `json:"change"`
	Old            *model.Goal `json:"old,omitempty"`
	New            *model.Goal `json:"new,omitempty"`
	AffectsCurrent bool        `json:"affects_current"`
	Detail         string      `json:"detail,omitempty"`
}

type CitedFactState struct {
	ClaimVersion    uint64            `json:"claim_version"`
	Title           string            `json:"title,omitempty"`
	Summary         string            `json:"summary,omitempty"`
	Kind            string            `json:"kind,omitempty"`
	State           string            `json:"state,omitempty"`
	EvidenceDigests map[string]string `json:"evidence_digests,omitempty"`
	Reason          string            `json:"reason,omitempty"`
}

type CitedFactChange struct {
	Fact           string         `json:"fact"`
	Title          string         `json:"title,omitempty"`
	Kind           string         `json:"kind,omitempty"`
	Change         string         `json:"change"`
	Old            CitedFactState `json:"old"`
	New            CitedFactState `json:"new"`
	AffectsCurrent bool           `json:"affects_current"`
	Detail         string         `json:"detail"`
}

type ReviewChange struct {
	Fact           string        `json:"fact"`
	Title          string        `json:"title,omitempty"`
	ClaimVersion   uint64        `json:"claim_version"`
	Change         string        `json:"change"`
	Old            *ReviewRecord `json:"old"`
	New            *ReviewRecord `json:"new"`
	AffectsCurrent bool          `json:"affects_current"`
	Detail         string        `json:"detail"`
}

type PremiseChange struct {
	Fact                string         `json:"fact"`
	Title               string         `json:"title,omitempty"`
	Relation            string         `json:"relation"`
	PremiseFact         string         `json:"premise_fact"`
	PremiseTitle        string         `json:"premise_title,omitempty"`
	PremiseClaimVersion uint64         `json:"premise_claim_version"`
	Change              string         `json:"change"`
	Old                 CitedFactState `json:"old"`
	New                 CitedFactState `json:"new"`
	Path                []string       `json:"path"`
	Via                 []string       `json:"via"`
	AffectsCurrent      bool           `json:"affects_current"`
	Detail              string         `json:"detail"`
}

type NewFinding struct {
	Fact           string `json:"fact"`
	Title          string `json:"title,omitempty"`
	Kind           string `json:"kind,omitempty"`
	ClaimVersion   uint64 `json:"claim_version"`
	Status         string `json:"status"`
	AffectsCurrent bool   `json:"affects_current"`
	Detail         string `json:"detail"`
}

type NewMaterial struct {
	Fact           string `json:"fact"`
	Title          string `json:"title,omitempty"`
	Kind           string `json:"kind,omitempty"`
	ClaimVersion   uint64 `json:"claim_version"`
	Role           string `json:"role"`
	Status         string `json:"status"`
	AffectsCurrent bool   `json:"affects_current"`
	Detail         string `json:"detail"`
}

type NewIntent struct {
	Intent         string    `json:"intent"`
	Title          string    `json:"title,omitempty"`
	Status         string    `json:"status,omitempty"`
	CreatedAt      time.Time `json:"created_at,omitempty"`
	AffectsCurrent bool      `json:"affects_current"`
	Detail         string    `json:"detail"`
}

type UnknownChange struct {
	Code   string `json:"code"`
	Detail string `json:"detail"`
	Fact   string `json:"fact,omitempty"`
	Title  string `json:"title,omitempty"`
}

type HistoryChanges struct {
	Scope         ScopeChange       `json:"scope"`
	Goals         []GoalChange      `json:"goals"`
	CitedFacts    []CitedFactChange `json:"cited_facts"`
	ReviewUpdates []ReviewChange    `json:"review_updates"`
	Premises      []PremiseChange   `json:"premises"`
	NewFindings   []NewFinding      `json:"new_findings"`
	NewMaterials  []NewMaterial     `json:"new_materials"`
	NewIntents    []NewIntent       `json:"new_intents"`
	Unknown       []UnknownChange   `json:"unknown"`
}

type HistorySummary struct {
	IntegrityOK        bool `json:"integrity_ok"`
	CurrentDeliverable bool `json:"current_deliverable"`
	CurrentLatest      bool `json:"current_latest"`
	BasisChanged       bool `json:"basis_changed"`
	NewFindings        int  `json:"new_findings"`
	NewMaterials       int  `json:"new_materials"`
	Unknown            int  `json:"unknown"`
	HistoryReadable    bool `json:"history_readable"`
}

func emptyChanges() HistoryChanges {
	return HistoryChanges{
		Goals: []GoalChange{}, CitedFacts: []CitedFactChange{}, ReviewUpdates: []ReviewChange{},
		Premises: []PremiseChange{}, NewFindings: []NewFinding{}, NewMaterials: []NewMaterial{},
		NewIntents: []NewIntent{}, Unknown: []UnknownChange{},
	}
}

func AssessHistory(opts HistoryOptions) (HistoryReport, error) {
	raw, err := readMetaRaw(opts.Dir)
	if err != nil {
		return HistoryReport{}, err
	}
	if raw.ID == "" {
		raw.ID = filepath.Base(opts.Dir)
	}
	rep := HistoryReport{
		ReportID: raw.ID, GeneratedAt: raw.CreatedAt, Meta: raw,
		Changes: emptyChanges(), Integrity: assessIntegrity(opts.CaseRoot, opts.Dir, raw),
	}
	rep.Integrity = ensureIntegrityArrays(rep.Integrity)

	db := opts.DB
	if db == nil && opts.Store != nil {
		snap := opts.Store.Snapshot()
		db = &snap
	}
	snap, snapErr := readSnapshot(opts.Dir)
	changes := emptyChanges()
	unknown := []UnknownChange{}
	blocking := []string{}
	affected := []string{}
	addUnknown := func(code, detail, fact, title string) {
		unknown = append(unknown, UnknownChange{Code: code, Detail: detail, Fact: fact, Title: title})
	}

	if findings, ferr := readFindings(opts.Dir); ferr == nil {
		seen := map[string]bool{}
		for _, row := range findings {
			for _, c := range row.Citations() {
				if c.FactClaimVersion == 0 && !seen[c.Fact] {
					seen[c.Fact] = true
					addUnknown("version_unknown", "历史发现没有记录引用断言的版本，无法核对当前断言是否仍与报告一致", c.Fact, "")
				}
			}
		}
	}

	snapshotReadable := snapErr == nil
	hasLedger := opts.DB != nil || opts.Store != nil
	if snapshotReadable && hasLedger {
		if snap.Counts == nil {
		}
		oldState := ScopeStateOf(store.DB{}, snap.Scope)
		if snap.ScopeMeta != nil {
			oldState = *snap.ScopeMeta
		}
		if oldState.ScopeDigest == "" {
			oldState.ScopeDigest = ScopeDigest(snap.Scope)
		}
		newState := ScopeStateOf(*dbOrEmpty(db), opts.Scope)
		scope := compareScope(snap.Scope, oldState, opts.Scope, newState, raw.ScopeDigest)
		changes.Scope = scope
		if scope.Changed {
			blocking = append(blocking, "scope_changed")
		}
		changes.Goals = compareGoals(snap.Goals, dbOrEmpty(db).Goals)
		if len(changes.Goals) > 0 {
			blocking = append(blocking, "goals_changed")
		}

		byID := map[string]model.Fact{}
		for _, f := range dbOrEmpty(db).Facts {
			byID[f.ID] = f
		}
		reviews := dbOrEmpty(db).Reviews
		cited := citedRows(snap)
		for _, row := range cited {
			if row.ClaimVersion == 0 {
				addUnknown("version_unknown", "快照没有记录该断言的版本，无法核对当前断言是否仍与报告一致", row.ID, row.Title)
				continue
			}
			old := citedStateOfRow(row)
			cur, ok := byID[row.ID]
			change, newState, detail := "", CitedFactState{}, ""
			switch {
			case !ok:
				change = "missing"
				newState = CitedFactState{State: "missing"}
				detail = fmt.Sprintf("%s 已不在账本中；原报告引用的 v%d 依据无法再核对", row.ID, row.ClaimVersion)
			case cur.Withdrawn():
				change = "withdrawn"
				newState = citedStateOfFact(cur, *db)
				detail = fmt.Sprintf("%s 已撤回（原引用 v%d，当前 v%d）", row.ID, row.ClaimVersion, cur.ClaimVersion)
				if reason := strings.TrimSpace(cur.RetractionReason); reason != "" {
					detail += "：" + reason
				}
			default:
				sameVersion := cur.ClaimVersion == row.ClaimVersion
				assertionChanged := false
				if sameVersion {
					switch {
					case row.ClaimHash != "" && cur.ClaimHash != "":
						assertionChanged = !strings.EqualFold(row.ClaimHash, cur.ClaimHash)
					case row.ClaimHash == "":
						assertionChanged = cur.Title != row.Title || cur.Summary != row.Summary
					}
				}
				curDigests := currentEvidenceDigests(cur, *db)
				frozenDigestKnown := len(row.Evidence) == 0 || len(row.EvidenceDigests) > 0
				digestChanged := sameVersion && frozenDigestKnown && !digestMapsEqual(row.EvidenceDigests, curDigests)
				origChange, origDetail := originalState(opts.CaseRoot, cur, *db)
				switch {
				case !sameVersion || assertionChanged:
					change = "corrected"
					newState = citedStateOfFact(cur, *db)
					detail = fmt.Sprintf("断言已更正：引用 v%d -> 当前 v%d", row.ClaimVersion, cur.ClaimVersion)
				case origChange != "":
					change = origChange
					newState = citedStateOfFact(cur, *db)
					detail = "引用事实的原件校验异常：" + origDetail
				case digestChanged:
					change = "evidence_changed"
					newState = citedStateOfFact(cur, *db)
					detail = "引用事实的证据摘要或证据引用已变化"
				}
			}
			if change == "" {
				if len(row.Evidence) > 0 && len(row.EvidenceDigests) == 0 {
					addUnknown("evidence_unverifiable", "引用的证据副本没有冻结摘要，无法确认与当前原件一致", row.ID, row.Title)
				}
				continue
			}
			changes.CitedFacts = append(changes.CitedFacts, CitedFactChange{
				Fact: row.ID, Title: row.Title, Kind: row.Kind, Change: change,
				Old: old, New: newState, AffectsCurrent: true, Detail: detail,
			})
			affected = append(affected, row.ID)
			if change == "corrected" || change == "withdrawn" || change == "missing" || change == "evidence_changed" {
				blocking = append(blocking, "cited_fact_changed")
			}
			if strings.HasPrefix(change, "original_") {
				blocking = append(blocking, "original_changed")
			}
		}

		for _, row := range cited {
			if row.ClaimVersion == 0 {
				continue
			}
			latest, found := latestJudgmentAt(row.ID, row.ClaimVersion, row.ClaimHash, reviews)
			var newRec *ReviewRecord
			if found {
				newRec = viewOf(latest)
			}
			old := row.Review
			change := ""
			switch {
			case old == nil && newRec == nil:
				continue
			case old == nil:
				change = "added"
			case newRec == nil:
				change = "cleared"
			case reviewDiff(old, newRec) != "":
				change = "updated"
			default:
				continue
			}
			detail := "冻结断言 v" + fmt.Sprintf("%d", row.ClaimVersion) + " 的核验附注有变化；旧报告原文与旧核验记录不变"
			if change == "added" {
				detail = "冻结断言 v" + fmt.Sprintf("%d", row.ClaimVersion) + " 后来新增了核验意见；旧报告原文与旧核验记录不变"
			}
			changes.ReviewUpdates = append(changes.ReviewUpdates, ReviewChange{
				Fact: row.ID, Title: row.Title, ClaimVersion: row.ClaimVersion,
				Change: change, Old: old, New: newRec, AffectsCurrent: false, Detail: detail,
			})
		}

		premises, premiseUnknown := assessPremises(opts, *db, snap, cited, cited)
		changes.Premises = premises
		unknown = append(unknown, premiseUnknown...)
		directPremiseChanged := false
		for _, p := range premises {
			if p.Relation != "direct" {
				continue
			}
			directPremiseChanged = true
			affected = append(affected, p.Fact, p.PremiseFact)
		}
		if directPremiseChanged {
			blocking = append(blocking, "premises_changed")
		}

		sel := selectLedger(*db)
		findingEligible := map[string]bool{}
		for _, f := range sel.Findings {
			findingEligible[f.ID] = true
		}
		basisEligible := map[string]bool{}
		for _, f := range sel.Basis {
			basisEligible[f.ID] = true
		}
		rowByID := allSnapshotRows(snap)
		for _, f := range dbOrEmpty(db).Facts {
			if f.Withdrawn() {
				continue
			}
			_, existed := rowByID[f.ID]
			if model.ReportFindingKind(f.Kind) {
				if existed {
					row := rowByID[f.ID]
					if findingEligible[f.ID] && !citedRowIsFinding(row) {
						detail := "该断言在本版快照中只记为线索，后来具备可核对原件，但本版报告未收录为发现"
						if row.ClaimVersion != f.ClaimVersion {
							detail = fmt.Sprintf("该断言在本版快照中只记为线索（v%d），后来已更正为 v%d 并具备可核对原件，但本版报告未收录为发现", row.ClaimVersion, f.ClaimVersion)
						}
						changes.NewFindings = append(changes.NewFindings, NewFinding{
							Fact: f.ID, Title: f.Title, Kind: f.Kind, ClaimVersion: f.ClaimVersion,
							Status: "not_included", AffectsCurrent: true,
							Detail: detail,
						})
						affected = append(affected, f.ID)
					}
					continue
				}
				if findingEligible[f.ID] {
					changes.NewFindings = append(changes.NewFindings, NewFinding{
						Fact: f.ID, Title: f.Title, Kind: f.Kind, ClaimVersion: f.ClaimVersion,
						Status: "not_included", AffectsCurrent: true,
						Detail: "报告生成后新增的发现未收录于本版报告；本版不可作为最新交付，需重新判断",
					})
					affected = append(affected, f.ID)
				} else {
					changes.NewMaterials = append(changes.NewMaterials, NewMaterial{
						Fact: f.ID, Title: f.Title, Kind: f.Kind, ClaimVersion: f.ClaimVersion,
						Role: "clue", Status: "not_included", AffectsCurrent: false,
						Detail: "报告生成后新增的发现线索未收录；尚不构成可收录发现",
					})
				}
				continue
			}
			if existed {
				row := rowByID[f.ID]
				if row.ClaimVersion == f.ClaimVersion && row.Role == "clue" && basisEligible[f.ID] {
					changes.NewMaterials = append(changes.NewMaterials, NewMaterial{
						Fact: f.ID, Title: f.Title, Kind: f.Kind, ClaimVersion: f.ClaimVersion,
						Role: "basis", Status: "not_included", AffectsCurrent: false,
						Detail: "该记录在本版快照中只记为线索，后来具备可核对原件，但本版报告未收录为评估依据",
					})
				}
				continue
			}
			role := "clue"
			detail := "报告生成后新增的线索/记录未收录于本版报告"
			if basisEligible[f.ID] {
				role = "basis"
				detail = "报告生成后新增的评估依据（范围材料）未收录于本版报告"
			}
			changes.NewMaterials = append(changes.NewMaterials, NewMaterial{
				Fact: f.ID, Title: f.Title, Kind: f.Kind, ClaimVersion: f.ClaimVersion,
				Role: role, Status: "not_included", AffectsCurrent: false, Detail: detail,
			})
		}
		if len(changes.NewFindings) > 0 {
			blocking = append(blocking, "new_findings")
		}
		for _, in := range dbOrEmpty(db).Intents {
			if !in.CreatedAt.IsZero() && in.CreatedAt.After(raw.CreatedAt) {
				changes.NewIntents = append(changes.NewIntents, NewIntent{
					Intent: in.ID, Title: in.Title, Status: in.Status, CreatedAt: in.CreatedAt,
					AffectsCurrent: false, Detail: "报告生成后新增的意图/工作记录；无关意图本身不使报告失效",
				})
			}
		}
		sort.SliceStable(changes.NewIntents, func(i, j int) bool {
			if !changes.NewIntents[i].CreatedAt.Equal(changes.NewIntents[j].CreatedAt) {
				return changes.NewIntents[i].CreatedAt.Before(changes.NewIntents[j].CreatedAt)
			}
			return changes.NewIntents[i].Intent < changes.NewIntents[j].Intent
		})
	} else if !snapshotReadable && hasLedger {
		oldScope := raw.ScopeDigest
		if snap.ScopeMeta != nil && snap.ScopeMeta.ScopeDigest != "" {
			oldScope = snap.ScopeMeta.ScopeDigest
		}
		newState := ScopeStateOf(*dbOrEmpty(db), opts.Scope)
		scopeChanged := oldScope != "" && oldScope != newState.ScopeDigest
		changes.Scope = ScopeChange{
			Changed: scopeChanged, AffectsCurrent: scopeChanged,
			OldDigest: oldScope, NewDigest: newState.ScopeDigest,
			Detail: "任务文档或内置约束已变化",
		}
		if scopeChanged {
			blocking = append(blocking, "scope_changed")
		} else if oldScope == "" && newState.ScopeDigest != "" {
			scopeChanged = true
			changes.Scope.Changed = true
			changes.Scope.AffectsCurrent = true
			changes.Scope.Detail = "旧报告没有范围摘要，无法确认与当前范围一致"
			blocking = append(blocking, "scope_changed")
			addUnknown("scope_unverifiable", "旧报告没有冻结范围摘要，无法核对当前范围是否一致", "", "")
		}
		code := "snapshot_missing"
		detail := "缺少 snapshot.json"
		if !strings.Contains(snapErr.Error(), "缺少") {
			code = "snapshot_unreadable"
			detail = "snapshot.json 不可读：" + snapErr.Error()
		}
		addUnknown(code, detail+"；无法按冻结材料核对引用变化与后来新增的发现，不能声称与当前账本一致", "", "")
		currentDigest := board.ContentDigest(board.BuildFromDB(*dbOrEmpty(db), 20))
		if !scopeChanged && raw.SourceDigest != "" && raw.SourceDigest != currentDigest {
			blocking = append(blocking, "source_digest_changed")
			addUnknown("source_digest_changed", "缺少快照，且账本整体摘要与生成时不同；无法判断变化是否相关，按不可确认当前一致处理", "", "")
		}
	}

	changes.Unknown = unknown
	if changes.Unknown == nil {
		changes.Unknown = []UnknownChange{}
	}
	rep.Changes = changes

	current := CurrentState{
		Available: false, Deliverable: false, Latest: false, Consistent: false,
		State: raw.Status, Status: raw.Status,
		Reasons: []string{}, Affected: []string{},
	}
	switch raw.Status {
	case StatusDraft:
		current.State, current.Status = StatusDraft, StatusDraft
		current.Reason = "draft"
		current.Detail = "报告还在生成中（draft），历史正文尚不可查阅"
	case StatusIncomplete:
		current.State, current.Status = StatusIncomplete, StatusIncomplete
		current.Reason = "incomplete"
		current.Detail = "报告校验未通过，未形成可交付版本；历史正文不对外提供"
		if rep.Integrity.Status == "modified" || rep.Integrity.Status == "missing" || rep.Integrity.Status == "unverifiable" {
			current.Reason = "delivery_integrity"
			current.Detail = "报告交付文件或证据副本完整性异常，不能作为完整报告提供"
		}
	default:
		damaged := integrityDamage(rep.Integrity)
		if !rep.Integrity.Delivery.OK || damaged {
			current.State, current.Status = StatusIncomplete, StatusIncomplete
			current.Reason = "delivery_integrity"
			current.Detail = "报告交付文件或证据副本完整性异常：与生成时交付摘要不一致或证据副本缺失/被改动"
			rep.Meta.Status = StatusIncomplete
			if !hasFailedRule(rep.Meta.Checks, "delivery_integrity") {
				rep.Meta.Checks = append(rep.Meta.Checks, Check{Rule: "delivery_integrity", OK: false, Detail: current.Detail})
			}
		} else if len(blocking) > 0 {
			current.State, current.Status = StatusStale, StatusStale
			current.Reasons = uniqueStrings(blocking)
			current.Reason = current.Reasons[0]
			current.Detail = blockingDetail(current.Reason, changes)
		} else {
			current.State, current.Status = StatusReady, StatusReady
		}
	}
	current.Deliverable = current.State == StatusReady
	current.Available = current.Deliverable
	current.Consistent = current.State == StatusReady && snapshotReadable && hasLedger && !hasBlockingUnknown(unknown)
	current.Latest = current.Deliverable && current.Consistent
	current.Affected = uniqueSorted(affected)
	if current.Reasons == nil {
		current.Reasons = []string{}
	}
	if current.Affected == nil {
		current.Affected = []string{}
	}

	history := HistoryAccess{Available: true, Readable: false, Files: []string{}}
	if raw.Status == StatusDraft {
		history.Reason, history.Detail = "draft", "报告还在生成中，没有可查阅的历史正文"
	} else if raw.Status == StatusIncomplete {
		history.Reason, history.Detail = "incomplete", "报告校验未通过，不是完整交付版本；仅显示完整性诊断"
	} else if !rep.Integrity.Delivery.OK {
		history.Reason, history.Detail = "delivery_integrity", "无法核对交付文件完整性（缺少交付摘要或复核失败），不提供历史正文"
	} else if integrityDamage(rep.Integrity) {
		history.Reason, history.Detail = "delivery_integrity", "交付文件或证据副本被改动/缺失，显示完整性诊断并拒绝提供损坏内容"
	} else {
		history.Readable = true
		history.Files = historyFiles(opts.Dir, snap, snapshotReadable)
	}
	rep.History = history

	rep.Current = current
	rep.Status = current.State
	rep.Meta.Status = current.State
	rep.Summary = HistorySummary{
		IntegrityOK: rep.Integrity.OK, CurrentDeliverable: current.Deliverable,
		CurrentLatest: current.Latest, BasisChanged: len(blocking) > 0,
		NewFindings: len(changes.NewFindings), NewMaterials: len(changes.NewMaterials),
		Unknown: len(unknown), HistoryReadable: history.Readable,
	}
	rep.Integrity = ensureIntegrityArrays(rep.Integrity)
	return rep, nil
}

func dbOrEmpty(db *store.DB) *store.DB {
	if db != nil {
		return db
	}
	return &store.DB{}
}

func ensureIntegrityArrays(in HistoryIntegrity) HistoryIntegrity {
	if in.Issues == nil {
		in.Issues = []string{}
	}
	if in.Missing == nil {
		in.Missing = []string{}
	}
	if in.Evidence == nil {
		in.Evidence = []EvidenceIntegrity{}
	}
	if in.Checks.FailedRules == nil {
		in.Checks.FailedRules = []string{}
	}
	return in
}

func assessIntegrity(caseRoot, dir string, raw Meta) HistoryIntegrity {
	out := HistoryIntegrity{
		Issues: []string{}, Missing: []string{}, Evidence: []EvidenceIntegrity{},
	}
	expected := raw.DeliveryDigest
	actual, derr := DeliveryDigest(dir)
	out.Delivery = DeliveryIntegrity{Expected: expected, Actual: actual}
	switch {
	case expected == "":
		out.Delivery.Detail = "report.json 没有交付文件摘要，无法核对交付文件是否完整"
		out.Issues = append(out.Issues, out.Delivery.Detail)
	case derr != nil:
		out.Delivery.Detail = "无法复核交付文件：" + derr.Error()
		out.Issues = append(out.Issues, out.Delivery.Detail)
	case actual != expected:
		out.Delivery.Detail = "交付文件或证据副本与生成时摘要不一致（被改动）"
		out.Issues = append(out.Issues, out.Delivery.Detail)
	default:
		out.Delivery.OK = true
	}

	snap, snapErr := readSnapshot(dir)
	if snapErr != nil {
		out.Snapshot.Error = snapErr.Error()
		if strings.Contains(snapErr.Error(), "缺少") {
			out.Missing = append(out.Missing, Snapshot)
		}
		out.Issues = append(out.Issues, snapErr.Error())
	} else {
		out.Snapshot.Present, out.Snapshot.Readable = true, true
		out.Snapshot.Facts, out.Snapshot.BasisFacts = len(snap.Facts), len(snap.BasisFacts)
	}

	if b, err := os.ReadFile(filepath.Join(dir, ChecksFile)); err != nil {
		out.Checks.Error = "无法读取 " + ChecksFile
		out.Issues = append(out.Issues, out.Checks.Error)
	} else {
		out.Checks.Present = true
		var checks []Check
		if err := json.Unmarshal(b, &checks); err != nil {
			out.Checks.Error = ChecksFile + " 不是合法 JSON：" + err.Error()
			out.Issues = append(out.Issues, out.Checks.Error)
		} else {
			out.Checks.Total = len(checks)
			for _, c := range checks {
				if !c.OK {
					out.Checks.FailedRules = append(out.Checks.FailedRules, c.Rule)
				}
			}
			out.Checks.OK = len(out.Checks.FailedRules) == 0
			if !out.Checks.OK {
				out.Issues = append(out.Issues, "交付校验未通过："+strings.Join(out.Checks.FailedRules, "、"))
			}
		}
	}

	for _, name := range []string{IndexFile, Findings, Snapshot, ChecksFile} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			if !containsString(out.Missing, name) {
				out.Missing = append(out.Missing, name)
			}
		}
	}

	if snapErr == nil {
		type evAccum struct {
			expected string
			facts    []string
			seen     bool
		}
		order := []string{}
		byPath := map[string]*evAccum{}
		addRow := func(row factView) {
			for _, rel := range row.Evidence {
				acc, ok := byPath[rel]
				if !ok {
					acc = &evAccum{expected: row.EvidenceDigests[rel]}
					byPath[rel] = acc
					order = append(order, rel)
				} else if acc.expected == "" {
					acc.expected = row.EvidenceDigests[rel]
				}
				if !containsString(acc.facts, row.ID) {
					acc.facts = append(acc.facts, row.ID)
				}
			}
		}
		for _, row := range snap.Facts {
			role := row.Role
			if role == "" {
				role = "finding"
			}
			if role == "finding" {
				addRow(row)
			}
		}
		for _, row := range snap.BasisFacts {
			addRow(row)
		}
		sort.Strings(order)
		for _, rel := range order {
			acc := byPath[rel]
			ev := EvidenceIntegrity{Path: rel, ExpectedDigest: acc.expected, FactIDs: acc.facts, State: "ok"}
			abs, ok := safeJoin(dir, rel)
			if !ok {
				ev.State, ev.Detail = "missing", "路径越界"
				out.Issues = append(out.Issues, "证据副本路径越界："+rel)
				out.Evidence = append(out.Evidence, ev)
				continue
			}
			got, err := fileDigest(abs)
			if err != nil {
				ev.State, ev.Detail = "missing", "证据副本不存在或无法读取"
				out.Issues = append(out.Issues, "证据副本缺失："+rel)
				out.Evidence = append(out.Evidence, ev)
				continue
			}
			ev.ActualDigest = got
			switch {
			case acc.expected == "":
				ev.State, ev.Detail = "unverified", "快照没有冻结摘要，无法确认副本完整"
				out.Issues = append(out.Issues, "证据副本缺少冻结摘要，无法确认："+rel)
			case !strings.EqualFold(got, acc.expected):
				ev.State, ev.Detail = "modified", "交付副本与冻结摘要不一致"
				out.Issues = append(out.Issues, "证据副本被改动："+rel)
			}
			out.Evidence = append(out.Evidence, ev)
		}
	}

	switch {
	case raw.Status == StatusDraft:
		out.Status = "draft"
	case evidenceState(out.Evidence, "missing"):
		out.Status = "missing"
	case containsAnyString(out.Missing, IndexFile, Findings):
		out.Status = "missing"
	case out.Delivery.Expected != "" && !out.Delivery.OK:
		out.Status = "modified"
	case evidenceState(out.Evidence, "modified"):
		out.Status = "modified"
	case containsString(out.Missing, Snapshot):
		out.Status = "missing"
	case out.Delivery.Expected == "":
		out.Status = "unverifiable"
	case raw.Status == StatusIncomplete && !out.Checks.OK:
		out.Status = "failed_checks"
	case !out.Snapshot.Readable || !out.Checks.Present || out.Checks.Error != "" || out.Delivery.Expected == "":
		out.Status = "unverifiable"
	case evidenceState(out.Evidence, "unverified"):
		out.Status = "unverifiable"
	case raw.Status == StatusReady:
		out.Status = "ok"
	default:
		out.Status = "unverifiable"
	}
	out.OK = out.Status == "ok"
	if out.Detail == "" {
		out.Detail = strings.Join(out.Issues, "；")
	}
	return out
}

func evidenceState(rows []EvidenceIntegrity, state string) bool {
	for _, row := range rows {
		if row.State == state {
			return true
		}
	}
	return false
}

func integrityDamage(in HistoryIntegrity) bool {
	if in.Delivery.Expected != "" && !in.Delivery.OK {
		return true
	}
	if evidenceState(in.Evidence, "modified") || evidenceState(in.Evidence, "missing") {
		return true
	}
	return false
}

func historyFiles(dir string, snap snapshot, readable bool) []string {
	files := []string{}
	for _, name := range []string{IndexFile, Findings, Snapshot, ChecksFile} {
		if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
			files = append(files, name)
		}
	}
	if readable {
		for _, row := range snap.Facts {
			role := row.Role
			if role == "" {
				role = "finding"
			}
			if role == "finding" {
				for _, rel := range row.Evidence {
					if !containsString(files, rel) {
						files = append(files, rel)
					}
				}
			}
		}
		for _, row := range snap.BasisFacts {
			for _, rel := range row.Evidence {
				if !containsString(files, rel) {
					files = append(files, rel)
				}
			}
		}
	}
	return files
}

func hasFailedRule(checks []Check, rule string) bool {
	for _, c := range checks {
		if c.Rule == rule && !c.OK {
			return true
		}
	}
	return false
}

func citedRows(snap snapshot) []factView {
	out := make([]factView, 0, len(snap.Facts)+len(snap.BasisFacts))
	for _, row := range snap.Facts {
		role := row.Role
		if role == "" {
			role = "finding"
		}
		if role == "finding" {
			out = append(out, row)
		}
	}
	out = append(out, snap.BasisFacts...)
	sort.SliceStable(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func allSnapshotRows(snap snapshot) map[string]factView {
	out := map[string]factView{}
	for _, row := range snap.Facts {
		out[row.ID] = row
	}
	for _, row := range snap.BasisFacts {
		out[row.ID] = row
	}
	for _, row := range snap.Clues {
		out[row.ID] = row
	}
	return out
}

func citedRowIsFinding(row factView) bool {
	role := row.Role
	return role == "" || role == "finding"
}

func citedStateOfRow(row factView) CitedFactState {
	return CitedFactState{
		ClaimVersion: row.ClaimVersion, Title: row.Title, Summary: row.Summary, Kind: row.Kind,
		State: "active", EvidenceDigests: copyDigestMap(row.EvidenceDigests),
	}
}

func citedStateOfFact(f model.Fact, db store.DB) CitedFactState {
	state := "active"
	if f.Withdrawn() {
		state = "withdrawn"
	}
	return CitedFactState{
		ClaimVersion: f.ClaimVersion, Title: f.Title, Summary: f.Summary, Kind: f.Kind,
		State: state, EvidenceDigests: currentEvidenceDigests(f, db), Reason: f.RetractionReason,
	}
}

func currentEvidenceDigests(f model.Fact, db store.DB) map[string]string {
	byID := make(map[string]model.Evidence, len(db.Evidence))
	for _, e := range db.Evidence {
		byID[e.ID] = e
	}
	out := map[string]string{}
	for _, eid := range f.EvidenceIDs {
		e, ok := byID[eid]
		if !ok {
			continue
		}
		out[EvidenceDir+"/"+eid+"-"+evidenceCopyName(e)] = e.Digest
	}
	return out
}

func copyDigestMap(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func digestMapsEqual(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		other, ok := b[k]
		if !ok || !strings.EqualFold(v, other) {
			return false
		}
	}
	return true
}

func originalState(caseRoot string, f model.Fact, db store.DB) (string, string) {
	byID := make(map[string]model.Evidence, len(db.Evidence))
	for _, e := range db.Evidence {
		byID[e.ID] = e
	}
	for _, eid := range f.EvidenceIDs {
		e, ok := byID[eid]
		if !ok {
			return "original_unverifiable", "引用的证据行不在账本里：" + eid
		}
		err := evidence.Verify(caseRoot, e)
		switch {
		case err == nil:
		case errors.Is(err, evidence.ErrDigestMismatch), errors.Is(err, evidence.ErrCorrupt):
			return "original_changed", e.URI + "：" + err.Error()
		case errors.Is(err, evidence.ErrMissing), errors.Is(err, evidence.ErrOutside):
			return "original_missing", e.URI + "：" + err.Error()
		case errors.Is(err, evidence.ErrNoDigest):
			return "original_unverifiable", e.URI + "：没有登记摘要"
		default:
			return "original_unverifiable", e.URI + "：" + err.Error()
		}
	}
	return "", ""
}

func latestJudgmentAt(factID string, claimVersion uint64, claimHash string, reviews []model.Review) (model.Review, bool) {
	var latest model.Review
	found := false
	for _, r := range reviews {
		if r.FactID != factID || r.ClaimVersion != claimVersion || !r.IsJudgment() {
			continue
		}
		if claimHash != "" && r.ClaimHash != "" && !strings.EqualFold(r.ClaimHash, claimHash) {
			continue
		}
		if !found || !r.CreatedAt.Before(latest.CreatedAt) {
			latest, found = r, true
		}
	}
	return latest, found
}

func compareScope(oldText string, oldState ScopeState, newText string, newState ScopeState, metaOldDigest string) ScopeChange {
	out := ScopeChange{
		OldDigest: oldState.ScopeDigest, NewDigest: newState.ScopeDigest,
		OldTaskRevision: oldState.TaskRevision, NewTaskRevision: newState.TaskRevision,
		OldConstraintsRevision: oldState.ConstraintsRevision, NewConstraintsRevision: newState.ConstraintsRevision,
		OldTaskDigest: oldState.TaskDigest, NewTaskDigest: newState.TaskDigest,
		OldConstraintsDigest: oldState.ConstraintsDigest, NewConstraintsDigest: newState.ConstraintsDigest,
	}
	if out.OldDigest == "" {
		out.OldDigest = metaOldDigest
	}
	if out.NewDigest == "" {
		out.NewDigest = ScopeDigest(newText)
	}
	out.Changed = oldText != newText || (out.OldDigest != "" && out.OldDigest != out.NewDigest)
	if out.Changed {
		out.AffectsCurrent = true
		out.OldText, out.NewText = oldText, newText
		switch {
		case oldState.TaskDigest != "" && newState.TaskDigest != "" && oldState.TaskDigest != newState.TaskDigest:
			out.Detail = "任务文档已修订"
		case oldState.ConstraintsDigest != "" && newState.ConstraintsDigest != "" && oldState.ConstraintsDigest != newState.ConstraintsDigest:
			out.Detail = "内置约束已修订"
		default:
			out.Detail = "任务文档或内置约束（报告范围）与生成时不同"
		}
	}
	return out
}

func goalJSON(g model.Goal) string {
	b, _ := json.Marshal(g)
	return string(b)
}

func compareGoals(oldGoals, newGoals []model.Goal) []GoalChange {
	out := []GoalChange{}
	oldByID := map[string]model.Goal{}
	for _, g := range oldGoals {
		oldByID[g.ID] = g
	}
	newByID := map[string]model.Goal{}
	for _, g := range newGoals {
		newByID[g.ID] = g
	}
	ids := map[string]bool{}
	for id := range oldByID {
		ids[id] = true
	}
	for id := range newByID {
		ids[id] = true
	}
	ordered := make([]string, 0, len(ids))
	for id := range ids {
		ordered = append(ordered, id)
	}
	sort.Strings(ordered)
	for _, id := range ordered {
		old, hadOld := oldByID[id]
		cur, hasNew := newByID[id]
		switch {
		case hadOld && !hasNew:
			o := old
			out = append(out, GoalChange{Goal: id, Change: "removed", Old: &o, AffectsCurrent: true, Detail: "报告冻结的目标/验收记录已不在当前账本"})
		case !hadOld && hasNew:
			n := cur
			out = append(out, GoalChange{Goal: id, Change: "added", New: &n, AffectsCurrent: true, Detail: "报告生成后新增了目标/验收记录，本版未纳入"})
		case hadOld && hasNew && goalJSON(old) != goalJSON(cur):
			o, n := old, cur
			out = append(out, GoalChange{Goal: id, Change: "updated", Old: &o, New: &n, AffectsCurrent: true, Detail: "目标说明、验收清单或覆盖回执已变化；本版冻结的回执原样保留"})
		}
	}
	return out
}

func blockingDetail(code string, c HistoryChanges) string {
	switch code {
	case "scope_changed":
		if c.Scope.Detail != "" {
			return c.Scope.Detail + "；当前交付不再对应当前范围，需重新生成或重新判断"
		}
		return "任务文档或内置约束已变化；当前交付不再对应当前范围"
	case "goals_changed":
		return "目标/验收记录或覆盖回执已变化；本版报告未纳入当前验收状态，需重新判断"
	case "cited_fact_changed":
		return "报告引用的断言已更正、撤回或证据变化；旧报告保留，当前交付需重新核对"
	case "original_changed":
		return "报告引用的原件校验异常（被改动、缺失或无法核对）；当前交付不能作为最新版本"
	case "premises_changed":
		return "报告引用事实的直接显式前提发生变化；间接关联另列供判断，需重新核对直接依据后交付"
	case "new_findings":
		return "报告生成后新增了相关发现/更新后的发现未收录于本版报告；本版需重新判断，不能作为最新交付"
	case "source_digest_changed":
		return "旧报告缺少快照且账本摘要已变化，无法确认与当前一致；按旧版规则需重新生成"
	}
	return "报告写完之后相关材料已变化，当前交付需重新判断"
}

func hasBlockingUnknown(unknown []UnknownChange) bool {
	for _, u := range unknown {
		switch u.Code {
		case "snapshot_missing", "snapshot_unreadable", "version_unknown", "evidence_unverifiable", "scope_unverifiable":
			return true
		}
	}
	return false
}

func uniqueStrings(in []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(in))
	for _, v := range in {
		if v == "" || seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	return out
}

func uniqueSorted(in []string) []string {
	out := uniqueStrings(in)
	sort.Strings(out)
	return out
}

func containsString(list []string, v string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}
	return false
}

func containsAnyString(list []string, values ...string) bool {
	for _, v := range values {
		if containsString(list, v) {
			return true
		}
	}
	return false
}

type premiseNode struct {
	FactID  string
	Version uint64
}

func premiseKey(id string, version uint64) string { return fmt.Sprintf("%s@%d", id, version) }

func splitPremiseKey(key string) (string, uint64) {
	at := strings.LastIndex(key, "@")
	if at < 0 {
		return key, 0
	}
	var v uint64
	fmt.Sscanf(key[at+1:], "%d", &v)
	return key[:at], v
}

type premiseGraph struct {
	opts     HistoryOptions
	db       store.DB
	byID     map[string]model.Fact
	snapRows map[string]factView
	edges    map[string][]model.Premise
	recorded map[string]bool
}

func newPremiseGraph(opts HistoryOptions, db store.DB, snap snapshot) *premiseGraph {
	g := &premiseGraph{
		opts: opts, db: db, byID: map[string]model.Fact{}, snapRows: allSnapshotRows(snap),
		edges: map[string][]model.Premise{}, recorded: map[string]bool{},
	}
	for _, f := range db.Facts {
		g.byID[f.ID] = f
	}
	return g
}

func (g *premiseGraph) premisesOf(node premiseNode) ([]model.Premise, bool) {
	key := premiseKey(node.FactID, node.Version)
	if rec, ok := g.recorded[key]; ok {
		return g.edges[key], rec
	}
	recorded := false
	var premises []model.Premise
	if row, ok := g.snapRows[node.FactID]; ok && row.ClaimVersion == node.Version {
		if row.PremisesRecorded || len(row.Premises) > 0 {
			premises, recorded = row.Premises, true
		}
	}
	if !recorded {
		if f, ok := g.byID[node.FactID]; ok && f.ClaimVersion == node.Version {
			if f.PremisesRecorded || len(f.Premises) > 0 {
				premises, recorded = f.Premises, true
			}
		}
	}
	if !recorded && g.opts.Store != nil && node.Version > 0 {
		v := node.Version
		if read, err := retrieval.ReadFactVersion(g.opts.Store, retrieval.FactVersionQuery{ID: node.FactID, ClaimVersion: &v}); err == nil && read.ClaimVersion == node.Version {
			if read.Fact.PremisesRecorded || len(read.Fact.Premises) > 0 {
				premises, recorded = read.Fact.Premises, true
			}
		}
	}
	g.recorded[key] = recorded
	g.edges[key] = premises
	return premises, recorded
}

type premiseTargetChange struct {
	FactID  string
	Version uint64
	Change  string
	Old     CitedFactState
	New     CitedFactState
	Detail  string
}

func assessPremises(opts HistoryOptions, db store.DB, snap snapshot, cited []factView, _ []factView) ([]PremiseChange, []UnknownChange) {
	out := []PremiseChange{}
	unknown := []UnknownChange{}
	g := newPremiseGraph(opts, db, snap)
	if len(cited) == 0 {
		return out, unknown
	}

	edges := map[string][]string{}
	targets := map[string]premiseTargetChange{}
	start := make([]string, 0, len(cited))
	unrecorded := map[string]bool{}
	for _, row := range cited {
		if row.ClaimVersion == 0 {
			continue
		}
		if row.PremisesRecorded || len(row.Premises) > 0 {
		} else {
			if _, rec := g.premisesOf(premiseNode{row.ID, row.ClaimVersion}); !rec {
				if !unrecorded[row.ID] {
					unrecorded[row.ID] = true
					unknown = append(unknown, UnknownChange{
						Code: "premises_unrecorded", Fact: row.ID, Title: row.Title,
						Detail: "未记录推导依据（premises）；无法判断该断言是否依赖后来更正或撤回的事实",
					})
				}
				continue
			}
		}
		start = append(start, premiseKey(row.ID, row.ClaimVersion))
	}
	type qitem struct {
		key   string
		depth int
	}
	visited := map[string]bool{}
	queued := map[string]bool{}
	queue := make([]qitem, 0, len(start))
	for _, key := range start {
		queued[key] = true
		queue = append(queue, qitem{key, 0})
	}
	targetChange := func(p model.Premise) (premiseTargetChange, bool) {
		key := premiseKey(p.FactID, p.ClaimVersion)
		if tc, ok := targets[key]; ok {
			return tc, tc.Change != ""
		}
		tc := evaluatePremiseTarget(g, p)
		targets[key] = tc
		return tc, tc.Change != ""
	}
	for len(queue) > 0 {
		item := queue[0]
		queue = queue[1:]
		if visited[item.key] || item.depth >= 8 {
			continue
		}
		visited[item.key] = true
		id, version := splitPremiseKey(item.key)
		node := premiseNode{id, version}
		premises, rec := g.premisesOf(node)
		if !rec {
			continue
		}
		for _, p := range premises {
			if p.FactID == "" || p.ClaimVersion == 0 {
				continue
			}
			next := premiseKey(p.FactID, p.ClaimVersion)
			if !containsString(edges[item.key], next) {
				edges[item.key] = append(edges[item.key], next)
			}
			targetChange(p)
			if !queued[next] {
				queued[next] = true
				queue = append(queue, qitem{next, item.depth + 1})
			}
		}
	}

	for _, row := range cited {
		if row.ClaimVersion == 0 {
			continue
		}
		rowKey := premiseKey(row.ID, row.ClaimVersion)
		if _, rec := g.premisesOf(premiseNode{row.ID, row.ClaimVersion}); !rec {
			continue
		}
		prev := map[string]string{rowKey: ""}
		order := []string{rowKey}
		for i := 0; i < len(order); i++ {
			cur := order[i]
			for _, next := range edges[cur] {
				if _, seen := prev[next]; seen {
					continue
				}
				prev[next] = cur
				order = append(order, next)
			}
		}
		changedKeys := make([]string, 0, len(targets))
		for key, tc := range targets {
			if tc.Change != "" && key != rowKey {
				changedKeys = append(changedKeys, key)
			}
		}
		sort.Strings(changedKeys)
		for _, key := range changedKeys {
			if _, reachable := prev[key]; !reachable {
				continue
			}
			path := reconstructPath(prev, rowKey, key)
			if len(path) < 2 {
				continue
			}
			tc := targets[key]
			via := []string{}
			for _, nodeKey := range path[1 : len(path)-1] {
				id, _ := splitPremiseKey(nodeKey)
				via = append(via, id)
			}
			relation := "direct"
			if len(path) > 2 {
				relation = "indirect"
			}
			title := tc.New.Title
			if title == "" {
				title = tc.Old.Title
			}
			detail := tc.Detail
			if relation == "indirect" {
				detail = "经中间事实 " + strings.Join(via, " -> ") + " 间接关联到已变化的前提；" + detail
			}
			out = append(out, PremiseChange{
				Fact: row.ID, Title: row.Title, Relation: relation,
				PremiseFact: tc.FactID, PremiseTitle: title, PremiseClaimVersion: tc.Version,
				Change: tc.Change, Old: tc.Old, New: tc.New,
				Path: path, Via: via, AffectsCurrent: relation == "direct", Detail: detail,
			})
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Fact != out[j].Fact {
			return out[i].Fact < out[j].Fact
		}
		if out[i].Relation != out[j].Relation {
			return out[i].Relation < out[j].Relation
		}
		if out[i].PremiseFact != out[j].PremiseFact {
			return out[i].PremiseFact < out[j].PremiseFact
		}
		return out[i].PremiseClaimVersion < out[j].PremiseClaimVersion
	})
	seen := map[string]bool{}
	dedup := out[:0]
	for _, p := range out {
		key := p.Fact + "|" + p.PremiseFact + "|" + fmt.Sprintf("%d", p.PremiseClaimVersion)
		if seen[key] {
			continue
		}
		seen[key] = true
		dedup = append(dedup, p)
	}
	return dedup, unknown
}

func reconstructPath(prev map[string]string, start, end string) []string {
	reversed := []string{end}
	cur := end
	for cur != start {
		p, ok := prev[cur]
		if !ok || p == "" {
			return nil
		}
		reversed = append(reversed, p)
		cur = p
	}
	out := make([]string, len(reversed))
	for i := range reversed {
		out[i] = reversed[len(reversed)-1-i]
	}
	return out
}

func evaluatePremiseTarget(g *premiseGraph, p model.Premise) premiseTargetChange {
	old := CitedFactState{ClaimVersion: p.ClaimVersion, State: "active"}
	if row, ok := g.snapRows[p.FactID]; ok && row.ClaimVersion == p.ClaimVersion {
		old = citedStateOfRow(row)
	} else if f, ok := g.byID[p.FactID]; ok && f.ClaimVersion == p.ClaimVersion {
		old.Title, old.Summary, old.Kind = f.Title, f.Summary, f.Kind
	}
	cur, ok := g.byID[p.FactID]
	if !ok {
		return premiseTargetChange{
			FactID: p.FactID, Version: p.ClaimVersion, Change: "missing", Old: old,
			New:    CitedFactState{State: "missing"},
			Detail: fmt.Sprintf("显式前提 %s@v%d 已不在账本中", p.FactID, p.ClaimVersion),
		}
	}
	newState := citedStateOfFact(cur, g.db)
	if cur.Withdrawn() {
		detail := fmt.Sprintf("显式前提 %s@v%d 已撤回（当前 v%d）", p.FactID, p.ClaimVersion, cur.ClaimVersion)
		if r := strings.TrimSpace(cur.RetractionReason); r != "" {
			detail += "：" + r
		}
		return premiseTargetChange{FactID: p.FactID, Version: p.ClaimVersion, Change: "withdrawn", Old: old, New: newState, Detail: detail}
	}
	if cur.ClaimVersion != p.ClaimVersion {
		return premiseTargetChange{
			FactID: p.FactID, Version: p.ClaimVersion, Change: "corrected", Old: old, New: newState,
			Detail: fmt.Sprintf("显式前提 %s 已更正：引用 v%d -> 当前 v%d", p.FactID, p.ClaimVersion, cur.ClaimVersion),
		}
	}
	digestChanged := false
	if row, ok := g.snapRows[p.FactID]; ok && row.ClaimVersion == p.ClaimVersion {
		frozenCopies := row.Role == "" || row.Role == "finding" || row.Role == "basis"
		if frozenCopies {
			digestChanged = !digestMapsEqual(row.EvidenceDigests, newState.EvidenceDigests)
		}
	}
	origChange, origDetail := originalState(g.opts.CaseRoot, cur, g.db)
	switch {
	case origChange != "":
		return premiseTargetChange{
			FactID: p.FactID, Version: p.ClaimVersion, Change: origChange, Old: old, New: newState,
			Detail: "显式前提 " + p.FactID + " 的原件校验异常：" + origDetail,
		}
	case digestChanged:
		return premiseTargetChange{
			FactID: p.FactID, Version: p.ClaimVersion, Change: "evidence_changed", Old: old, New: newState,
			Detail: "显式前提 " + p.FactID + " 的证据摘要或证据引用已变化",
		}
	}
	return premiseTargetChange{FactID: p.FactID, Version: p.ClaimVersion, Old: old, New: newState}
}
