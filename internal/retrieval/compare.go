package retrieval

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/kksty/saker/internal/evidence"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

var ErrCompareFactNotFound = errors.New("对照的事实不存在")

const (
	CompareBasisDirect   = "direct_shared_reference"
	CompareBasisSameFact = "same_fact_versions"
	CompareBasisIndirect = "indirect_only"
	CompareBasisNone     = "no_shared_reference"
)

const (
	compareDefaultMaxMentions = 100
	compareMaxHops            = 8
	compareMaxVisited         = 5000
)

type CompareQuery struct {
	LeftID      string
	RightID     string
	LeftClaim   uint64
	RightClaim  uint64
	CaseRoot    string
	MaxMentions int
}

type CompareResult struct {
	Left      CompareSide       `json:"left"`
	Right     CompareSide       `json:"right"`
	Basis     string            `json:"basis"`
	BasisNote string            `json:"basis_note"`
	Direct    CompareDirect     `json:"direct_references"`
	Indirect  *CompareIndirect  `json:"indirect,omitempty"`
	Gaps      []string          `json:"gaps"`
	Hints     []CompareHint     `json:"hints,omitempty"`
	ReadAt    time.Time         `json:"read_at"`
	Snapshot  store.ReadVersion `json:"snapshot_version"`
}

type CompareSide struct {
	FactID                string             `json:"fact_id"`
	Current               *model.Fact        `json:"current_fact,omitempty"`
	CurrentClaimVersion   uint64             `json:"current_claim_version"`
	RequestedClaimVersion uint64             `json:"requested_claim_version"`
	ClaimVersion          uint64             `json:"claim_version"`
	ClaimVersionKnown     bool               `json:"claim_version_known"`
	ClaimHash             string             `json:"claim_hash,omitempty"`
	Assertion             *model.Fact        `json:"assertion,omitempty"`
	AssertionSource       string             `json:"assertion_source,omitempty"`
	Withdrawn             bool               `json:"withdrawn"`
	Retraction            *CompareRetraction `json:"retraction,omitempty"`
	Times                 CompareTimes       `json:"times"`
	Evidence              []CompareEvidence  `json:"evidence"`
	MissingEvidenceIDs    []string           `json:"missing_evidence_ids,omitempty"`
	Refs                  []model.Ref        `json:"refs,omitempty"`
	Reviews               []model.Review     `json:"reviews"`
	ReviewAttempts        []model.Review     `json:"review_attempts"`
	ReviewsOtherVersion   int                `json:"reviews_other_versions,omitempty"`
	ReviewsUnknownVersion int                `json:"reviews_unknown_version,omitempty"`
	History               CompareHistory     `json:"history"`
	Links                 []CompareLink      `json:"links"`
	Premises              []ComparePremise   `json:"premises"`
	PremisesRecorded      bool               `json:"premises_recorded"`
	PremisesNote          string             `json:"premises_note,omitempty"`
	Unknown               []string           `json:"unknown,omitempty"`
}

type CompareTimes struct {
	ObservedAt     *time.Time `json:"observed_at,omitempty"`
	FirstCreatedAt *time.Time `json:"first_created_at,omitempty"`
	EnteredAt      *time.Time `json:"entered_at,omitempty"`
	DeclaredAt     *time.Time `json:"declared_at,omitempty"`
	EffectiveAt    *time.Time `json:"effective_at,omitempty"`
	Unknown        []string   `json:"unknown,omitempty"`
}

type CompareEvidence struct {
	ID              string                    `json:"id"`
	Found           bool                      `json:"found"`
	Name            string                    `json:"name,omitempty"`
	Mime            string                    `json:"mime,omitempty"`
	Size            int64                     `json:"size,omitempty"`
	URI             string                    `json:"uri,omitempty"`
	SourceURI       string                    `json:"source_uri,omitempty"`
	From            string                    `json:"from,omitempty"`
	Digest          string                    `json:"digest,omitempty"`
	DigestStatus    string                    `json:"digest_status"`
	DigestNote      string                    `json:"digest_note,omitempty"`
	Conditions      *model.EvidenceConditions `json:"conditions,omitempty"`
	Attribution     string                    `json:"attribution,omitempty"`
	AttributionNote string                    `json:"attribution_note,omitempty"`
}

type CompareRetraction struct {
	Reason       string     `json:"reason,omitempty"`
	By           string     `json:"by,omitempty"`
	RunID        string     `json:"run_id,omitempty"`
	At           *time.Time `json:"at,omitempty"`
	ClaimVersion uint64     `json:"claim_version,omitempty"`
	Note         string     `json:"note"`
}

type CompareHistory struct {
	Query    string   `json:"query"`
	Versions []uint64 `json:"versions"`
	Entries  int      `json:"entries"`
	Note     string   `json:"note,omitempty"`
}

type CompareLink struct {
	Kind         string `json:"kind"`
	ID           string `json:"id"`
	ClaimVersion uint64 `json:"claim_version,omitempty"`
	Label        string `json:"label,omitempty"`
}

type CompareDirect struct {
	Shared         []CompareMention `json:"shared"`
	LeftOnly       []CompareMention `json:"left_only"`
	RightOnly      []CompareMention `json:"right_only"`
	SharedCount    int              `json:"shared_count"`
	LeftOnlyCount  int              `json:"left_only_count"`
	RightOnlyCount int              `json:"right_only_count"`
	Truncated      bool             `json:"truncated"`
	Note           string           `json:"note"`
}

type CompareMention struct {
	RecordType     string            `json:"record_type"`
	RecordID       string            `json:"record_id"`
	Label          string            `json:"label,omitempty"`
	By             string            `json:"by,omitempty"`
	Text           string            `json:"text,omitempty"`
	Version        uint64            `json:"version,omitempty"`
	Fields         []string          `json:"fields"`
	At             *time.Time        `json:"at,omitempty"`
	ClaimVersions  map[string]uint64 `json:"claim_versions,omitempty"`
	RecordVersions map[string]uint64 `json:"record_versions,omitempty"`
	Targets        []string          `json:"targets"`
	IntentID       string            `json:"intent_id,omitempty"`
}

type CompareIndirect struct {
	Paths        []ComparePath `json:"paths"`
	PremisePaths []ComparePath `json:"premise_paths"`
	LeftImpact   *Impact       `json:"left_impact,omitempty"`
	RightImpact  *Impact       `json:"right_impact,omitempty"`
	Note         string        `json:"note"`
}

type ComparePath struct {
	Nodes             []string `json:"nodes"`
	Edges             []Edge   `json:"edges"`
	Hops              int      `json:"hops"`
	Note              string   `json:"note,omitempty"`
	NodeClaimVersions []uint64 `json:"node_claim_versions,omitempty"`
	NodeStates        []string `json:"node_states,omitempty"`
	Gaps              []string `json:"gaps,omitempty"`
}

type CompareHint struct {
	Kind     string `json:"kind"`
	From     string `json:"from"`
	Text     string `json:"text"`
	Verified bool   `json:"verified"`
	Note     string `json:"note"`
}

func Compare(s *store.Store, q CompareQuery) (CompareResult, error) {
	if s == nil {
		return CompareResult{}, fmt.Errorf("compare: nil store")
	}
	leftID, rightID := strings.TrimSpace(q.LeftID), strings.TrimSpace(q.RightID)
	if leftID == "" || rightID == "" {
		return CompareResult{}, fmt.Errorf("compare: both fact ids are required")
	}
	db, version := s.ReadView()
	if n, ok := s.Notebook(); ok {
		db.Notebooks = []model.Notebook{n}
	}
	facts := make(map[string]model.Fact, len(db.Facts))
	for _, f := range db.Facts {
		facts[f.ID] = f
	}
	left, ok := facts[leftID]
	if !ok {
		return CompareResult{}, fmt.Errorf("%w：%s", ErrCompareFactNotFound, leftID)
	}
	right, ok := facts[rightID]
	if !ok {
		return CompareResult{}, fmt.Errorf("%w：%s", ErrCompareFactNotFound, rightID)
	}
	reviews := map[string][]model.Review{}
	for _, r := range db.Reviews {
		reviews[r.FactID] = append(reviews[r.FactID], r)
	}
	evidenceRows := make(map[string]model.Evidence, len(db.Evidence))
	for _, e := range db.Evidence {
		evidenceRows[e.ID] = e
	}

	out := CompareResult{
		Left:     compareOneSide(s, left, q.LeftClaim, version, reviews[left.ID], evidenceRows, q.CaseRoot),
		Right:    compareOneSide(s, right, q.RightClaim, version, reviews[right.ID], evidenceRows, q.CaseRoot),
		ReadAt:   time.Now(),
		Snapshot: version,
	}
	attachSidePremises(s, &out.Left, facts)
	attachSidePremises(s, &out.Right, facts)
	max := q.MaxMentions
	if max <= 0 {
		max = compareDefaultMaxMentions
	}
	premiseSelections := comparePremiseSelections(left.ID, right.ID, &out.Left, &out.Right)
	out.Direct = scanCompareDirectSelected(db, left.ID, right.ID, max, premiseSelections)
	out.Hints = compareBodyHints(&out.Left, &out.Right)

	sameFact := left.ID == right.ID
	var indirect *CompareIndirect
	if !sameFact {
		premisePaths := premiseVersionPaths(s, db,
			premiseVersionNode{FactID: left.ID, ClaimVersion: out.Left.ClaimVersion},
			premiseVersionNode{FactID: right.ID, ClaimVersion: out.Right.ClaimVersion},
			version.Seq)
		indirect = compareGraphReachWithPremisePaths(db, left.ID, right.ID, premisePaths)
	}
	if sameFact {
		out.Basis = CompareBasisSameFact
		out.BasisNote = "两侧是同一事实 ID 的不同断言版本：记录直接引用的是这条事实，每条记录的 claim_versions 说明它引用的是哪一版；本对照不把旧版本的核验判断套到新版本上。"
		if out.Left.ClaimVersion == out.Right.ClaimVersion {
			out.BasisNote = "两侧选择了同一事实的同一断言版本。"
		}
	} else if len(out.Direct.Shared) > 0 {
		out.Basis = CompareBasisDirect
		out.BasisNote = "存在同时命名双方的记录：只有这些记录可以作为直接对照依据。每条的 claim_versions 说明它引用的是哪一版断言；fact_premise 记录是派生事实显式声明的前提（含引用版本）。"
	} else if indirect != nil && len(indirect.PremisePaths) > 0 {
		out.Basis = CompareBasisIndirect
		out.BasisNote = "没有记录同时命名双方；两侧按所选断言的版本沿显式前提链相连（每一跳按声明时记录的版本读取；版本缺失见路径 gaps）。这是间接关联，不代表双方互相抵触，也不构成直接对照依据；经一个或多个事实节点的前提链不能当作直接引用。"
	} else if indirect != nil && len(indirect.Paths) > 0 &&
		out.Left.ClaimVersionKnown && out.Right.ClaimVersionKnown &&
		out.Left.ClaimVersion == out.Left.CurrentClaimVersion &&
		out.Right.ClaimVersion == out.Right.CurrentClaimVersion {
		out.Basis = CompareBasisIndirect
		out.BasisNote = "没有记录同时命名双方的当前断言；两侧仅通过当前账本已记录的事实前提（premise）/挂载/产出/支持关系可达。这是当前账本里的间接关联，不代表双方互相抵触，也不构成直接对照依据；经一个或多个事实节点的前提链不能当作直接引用。"
	} else {
		out.Basis = CompareBasisNone
		currentPaths := 0
		if indirect != nil {
			currentPaths = len(indirect.Paths)
		}
		if !out.Left.ClaimVersionKnown || !out.Right.ClaimVersionKnown {
			out.BasisNote = fmt.Sprintf("没有记录同时命名双方；至少一侧所选断言版本的内容未知，不能把当前账本的关联当成该历史版本的关系。当前账本另有 %d 条图谱可达路径（仅按当前关系展示，不代表所选版本）；%d 跳内未找到按所选版本显式前提的可达路径。", currentPaths, compareMaxHops)
		} else if currentPaths > 0 {
			out.BasisNote = fmt.Sprintf("没有记录同时命名双方；所选历史断言版本未沿显式前提版本相连。当前账本另有 %d 条图谱可达路径（仅按当前关系展示，不代表所选版本）；%d 跳内未找到所选版本之间的显式前提路径。", currentPaths, compareMaxHops)
		} else {
			out.BasisNote = fmt.Sprintf("没有记录同时命名双方，%d 跳内未找到关联路径。", compareMaxHops)
		}
	}
	if !sameFact {
		out.Indirect = indirect
	}
	out.Gaps = compareGaps(out)
	if out.Gaps == nil {
		out.Gaps = []string{}
	}
	return out, nil
}

type compareJournalRow struct {
	Seq       uint64
	At        time.Time
	Operation string
	Fact      model.Fact
	Decoded   bool
}

func snapshotJournal(s *store.Store, factID string, snapshot store.ReadVersion) []compareJournalRow {
	rows := []compareJournalRow{}
	for _, c := range s.History("fact", factID) {
		if c.Seq > snapshot.Seq {
			continue
		}
		row := compareJournalRow{Seq: c.Seq, At: c.At, Operation: c.Operation}
		if len(c.Value) > 0 && jsonUnmarshalFact(c.Value, &row.Fact) == nil {
			row.Decoded = true
		}
		rows = append(rows, row)
	}
	return rows
}

func compareOneSide(s *store.Store, current model.Fact, requested uint64, snapshot store.ReadVersion, allReviews []model.Review, evidenceRows map[string]model.Evidence, caseRoot string) CompareSide {
	cur := current
	side := CompareSide{
		FactID:                current.ID,
		Current:               &cur,
		CurrentClaimVersion:   current.ClaimVersion,
		RequestedClaimVersion: requested,
		Evidence:              []CompareEvidence{},
		Reviews:               []model.Review{},
		ReviewAttempts:        []model.Review{},
		Premises:              []ComparePremise{},
		Links: []CompareLink{{
			Kind: "fact", ID: current.ID, ClaimVersion: current.ClaimVersion,
			Label: "事实断言",
		}},
	}
	if current.IntentID != "" {
		side.Links = append(side.Links, CompareLink{Kind: "intent", ID: current.IntentID, Label: "产出意图"})
	}
	journal := snapshotJournal(s, current.ID, snapshot)
	versions := []uint64{}
	seen := map[uint64]bool{}
	byVersion := map[uint64]compareJournalRow{}
	for _, row := range journal {
		if !row.Decoded || row.Fact.ClaimVersion == 0 {
			continue
		}
		v := row.Fact.ClaimVersion
		if !seen[v] {
			seen[v] = true
			versions = append(versions, v)
		}
		byVersion[v] = row
	}
	sort.Slice(versions, func(i, j int) bool { return versions[i] < versions[j] })

	resolved := requested
	if resolved == 0 {
		resolved = current.ClaimVersion
	}
	side.ClaimVersion = resolved
	side.Links[0].ClaimVersion = resolved
	side.History = CompareHistory{
		Query:    fmt.Sprintf("/api/facts/%s/history", current.ID),
		Versions: versions,
		Entries:  len(journal),
		Note:     "历史修订沿用既有分页读法；本对照不重算旧回执，缺时间或版本按未知标出。",
	}

	var assertion model.Fact
	switch {
	case resolved == current.ClaimVersion:
		assertion = cur
		side.Assertion = &assertion
		side.AssertionSource = "current_row"
		side.ClaimVersionKnown = true
	case byVersion[resolved].Decoded:
		assertion = byVersion[resolved].Fact
		side.Assertion = &assertion
		side.AssertionSource = "history_row"
		side.ClaimVersionKnown = true
	default:
		side.ClaimVersionKnown = false
		side.Unknown = append(side.Unknown, fmt.Sprintf(
			"本快照的历史中没有断言 v%d 的记录，不能显示该版本内容", resolved))
	}
	if side.Assertion != nil {
		side.ClaimHash = side.Assertion.ClaimHash
	}
	if side.ClaimVersionKnown && resolved != current.ClaimVersion {
		side.History.Note = fmt.Sprintf("正在对照旧断言 v%d；当前断言是 v%d。历史修订入口 %s。",
			resolved, current.ClaimVersion, side.History.Query)
	}

	var entryRow *compareJournalRow
	if row, ok := byVersion[resolved]; ok {
		r := row
		entryRow = &r
	}
	side.Times = compareTimes(s, current, resolved, entryRow, journal, side.Assertion)

	if side.Assertion != nil {
		ids := side.Assertion.EvidenceIDs
		unattributed := len(ids) > 1
		for _, id := range ids {
			e, found := evidenceRows[id]
			ev := CompareEvidence{ID: id, Found: found}
			if found {
				ev.Name, ev.Mime, ev.Size, ev.URI = e.Name, e.Mime, e.Size, e.URI
				ev.SourceURI, ev.From, ev.Digest, ev.Conditions = e.SourceURI, e.From, e.Digest, e.Conditions
				ev.DigestStatus, ev.DigestNote = compareDigestStatus(caseRoot, e)
			} else {
				ev.DigestStatus = "no_row"
				ev.DigestNote = "账本里没有这条原件记录：引用存在，原件行缺失"
				side.MissingEvidenceIDs = append(side.MissingEvidenceIDs, id)
			}
			if unattributed {
				ev.Attribution = "unattributed"
				ev.AttributionNote = "该断言引用多份原件，无法判断哪一份支持哪个条件（未归属）；原件并列保留，不合并、不挑选"
			}
			side.Evidence = append(side.Evidence, ev)
		}
		side.Refs = append([]model.Ref(nil), side.Assertion.Refs...)
		if side.Assertion.Withdrawn() {
			side.Withdrawn = true
			side.Retraction = compareRetraction(side.Assertion)
		}
	}
	if !side.Withdrawn && current.Withdrawn() && resolved != current.ClaimVersion {
		side.Unknown = append(side.Unknown, fmt.Sprintf(
			"当前断言 v%d 已撤回，但本侧对照的 v%d 未记录撤回；本侧内容按其自身版本阅读", current.ClaimVersion, resolved))
	}

	for _, r := range allReviews {
		if r.FactID != current.ID {
			continue
		}
		switch {
		case r.ClaimVersion == 0:
			side.ReviewsUnknownVersion++
			continue
		case r.ClaimVersion != resolved:
			if r.IsJudgment() {
				side.ReviewsOtherVersion++
			}
			continue
		}
		if r.IsJudgment() {
			side.Reviews = append(side.Reviews, r)
		} else {
			side.ReviewAttempts = append(side.ReviewAttempts, r)
		}
	}
	if side.Unknown == nil {
		side.Unknown = []string{}
	}
	return side
}

func compareRetraction(f *model.Fact) *CompareRetraction {
	note := "该断言版本已撤回：保留原文与原件，不能作为当前依据。"
	return &CompareRetraction{
		Reason:       f.RetractionReason,
		By:           f.RetractedBy,
		RunID:        f.RetractedRunID,
		At:           f.RetractedAt,
		ClaimVersion: f.RetractedClaimVersion,
		Note:         note,
	}
}

func compareTimes(s *store.Store, current model.Fact, version uint64, row *compareJournalRow, journal []compareJournalRow, assertion *model.Fact) CompareTimes {
	t := CompareTimes{}
	if assertion != nil && assertion.ObservedAt != nil {
		at := *assertion.ObservedAt
		t.ObservedAt = &at
	}
	if assertion != nil && assertion.EffectiveAt != nil {
		at := *assertion.EffectiveAt
		t.EffectiveAt = &at
	}
	if !current.CreatedAt.IsZero() {
		at := current.CreatedAt
		t.FirstCreatedAt = &at
	} else {
		for _, r := range journal {
			if r.Operation == "create" {
				at := r.At
				t.FirstCreatedAt = &at
				break
			}
		}
		if t.FirstCreatedAt == nil {
			t.Unknown = append(t.Unknown, firstCreatedGapCompare(journal))
		}
	}

	if row == nil {
		t.Unknown = append(t.Unknown, fmt.Sprintf("历史中没有断言 v%d 的记录，该版入账/声明时刻未知", version))
		return t
	}
	if row.Operation == "baseline" {
		t.Unknown = append(t.Unknown, fmt.Sprintf("断言 v%d 只有历史基线，入账时刻未知（基线是建立日志时写的）", version))
		t.Unknown = append(t.Unknown, "缺少声明调用引用，声明调用时刻未知")
		return t
	}
	foundVersion := false
	for _, r := range journal {
		if !r.Decoded || r.Fact.ClaimVersion != version {
			continue
		}
		foundVersion = true
		if r.Operation == "baseline" {
			t.Unknown = append(t.Unknown, fmt.Sprintf("断言 v%d 始于历史基线，入账时刻未知", version))
			break
		}
		at := r.At
		t.EnteredAt = &at
		break
	}
	if !foundVersion {
		t.Unknown = append(t.Unknown, fmt.Sprintf("历史中没有断言 v%d 的入账记录，入账时刻未知", version))
	}
	invocation := invocationOf(row.Fact)
	if invocation == nil {
		t.Unknown = append(t.Unknown, "缺少声明调用引用，声明调用时刻未知")
		return t
	}
	if at, ok := readDeclarationCallTime(s, invocation); ok {
		value := at
		t.DeclaredAt = &value
	} else {
		t.Unknown = append(t.Unknown, fmt.Sprintf(
			"运行日志中找不到声明调用（run=%s turn=%s call=%s），调用时刻未知",
			clipHistory(invocation.RunID), clipHistory(invocation.TurnID), clipHistory(invocation.CallID)))
	}
	return t
}

func firstCreatedGapCompare(journal []compareJournalRow) string {
	for _, r := range journal {
		if r.Operation == "baseline" {
			return "只有历史基线，首次创建时刻未知（基线是建立日志时写的，不是创建时刻）"
		}
	}
	return "历史中没有创建记录，首次创建时刻未知"
}

func invocationOf(f model.Fact) *model.DeclarationInvocation {
	if f.Invocation == nil {
		return nil
	}
	copied := *f.Invocation
	return &copied
}

func compareDigestStatus(caseRoot string, e model.Evidence) (string, string) {
	if strings.TrimSpace(e.Digest) == "" {
		return "no_digest", "该原件没有登记摘要，无法校验内容"
	}
	if strings.TrimSpace(caseRoot) == "" {
		return "not_checked", "读取端没有案件目录，未重新校验原件摘要"
	}
	err := evidence.Verify(caseRoot, e)
	switch {
	case err == nil:
		return "verified", ""
	case errors.Is(err, evidence.ErrMissing):
		return "missing", "原件文件已不存在，只剩账本行与登记摘要"
	case errors.Is(err, evidence.ErrDigestMismatch):
		return "mismatch", "原件内容与登记摘要不符，不能当作该原件的证明"
	case errors.Is(err, evidence.ErrCorrupt):
		return "corrupt", "原件保全副本已损坏，不能当作该原件的证明"
	case errors.Is(err, evidence.ErrOutside):
		return "outside", "原件路径越界，拒绝打开"
	case errors.Is(err, evidence.ErrNoDigest):
		return "no_digest", "该原件没有登记摘要，无法校验内容"
	default:
		return "error", err.Error()
	}
}

type rawRef struct {
	kind           string
	id             string
	label          string
	by             string
	text           string
	version        uint64
	intentID       string
	at             *time.Time
	field          string
	ids            []string
	claimVersions  map[string]uint64
	recordVersions map[string]uint64
}

func scanCompareDirect(db store.DB, leftID, rightID string, max int) CompareDirect {
	return scanCompareDirectSelected(db, leftID, rightID, max, nil)
}

func scanCompareDirectSelected(db store.DB, leftID, rightID string, max int, premiseSelections map[string]*model.Fact) CompareDirect {
	raw := scanReferences(db, leftID, rightID, premiseSelections)
	out := CompareDirect{
		Shared:    []CompareMention{},
		LeftOnly:  []CompareMention{},
		RightOnly: []CompareMention{},
	}
	type acc struct {
		mention CompareMention
		side    map[string]bool
	}
	order := []string{}
	records := map[string]*acc{}
	add := func(r rawRef) {
		targets := map[string]bool{}
		for _, id := range r.ids {
			switch id {
			case leftID:
				targets["left"] = true
			case rightID:
				targets["right"] = true
			}
		}
		if len(targets) == 0 {
			return
		}
		key := r.kind + "\x00" + r.id
		a, ok := records[key]
		if !ok {
			a = &acc{mention: CompareMention{
				RecordType: r.kind, RecordID: r.id, Label: r.label,
				By: r.by, Text: r.text, Version: r.version,
				Fields: []string{}, Targets: []string{}, IntentID: r.intentID,
				ClaimVersions: map[string]uint64{}, RecordVersions: map[string]uint64{},
			}, side: map[string]bool{}}
			records[key] = a
			order = append(order, key)
		}
		if a.mention.Label == "" {
			a.mention.Label = r.label
		}
		if a.mention.By == "" {
			a.mention.By = r.by
		}
		if a.mention.Text == "" {
			a.mention.Text = r.text
		}
		if a.mention.Version == 0 {
			a.mention.Version = r.version
		}
		if a.mention.At == nil && r.at != nil {
			at := *r.at
			a.mention.At = &at
		}
		if a.mention.IntentID == "" {
			a.mention.IntentID = r.intentID
		}
		found := false
		for _, f := range a.mention.Fields {
			if f == r.field {
				found = true
				break
			}
		}
		if !found {
			a.mention.Fields = append(a.mention.Fields, r.field)
		}
		for _, id := range r.ids {
			if id != leftID && id != rightID && r.kind != "fact_premise" {
				continue
			}
			if v := r.claimVersions[id]; v > 0 {
				a.mention.ClaimVersions[id] = v
			}
			if v, ok := r.recordVersions[id]; ok {
				a.mention.RecordVersions[id] = v
			}
		}
		for side := range targets {
			a.side[side] = true
		}
	}
	for _, r := range raw {
		add(r)
	}
	sameFact := leftID == rightID
	for _, key := range order {
		a := records[key]
		targets := []string{}
		switch {
		case sameFact:
			targets = []string{"left", "right"}
			a.mention.Targets = targets
			out.Shared = append(out.Shared, a.mention)
			out.SharedCount++
		case a.side["left"] && a.side["right"]:
			targets = []string{"left", "right"}
			a.mention.Targets = targets
			out.Shared = append(out.Shared, a.mention)
			out.SharedCount++
		case a.side["left"]:
			a.mention.Targets = []string{"left"}
			out.LeftOnly = append(out.LeftOnly, a.mention)
			out.LeftOnlyCount++
		default:
			a.mention.Targets = []string{"right"}
			out.RightOnly = append(out.RightOnly, a.mention)
			out.RightOnlyCount++
		}
	}
	sortMentions := func(rows []CompareMention) {
		sort.SliceStable(rows, func(i, j int) bool {
			if rows[i].RecordType != rows[j].RecordType {
				return rows[i].RecordType < rows[j].RecordType
			}
			return rows[i].RecordID < rows[j].RecordID
		})
	}
	sortMentions(out.Shared)
	sortMentions(out.LeftOnly)
	sortMentions(out.RightOnly)
	truncate := func(rows []CompareMention) []CompareMention {
		if len(rows) > max {
			out.Truncated = true
			return rows[:max]
		}
		return rows
	}
	out.Shared = truncate(out.Shared)
	out.LeftOnly = truncate(out.LeftOnly)
	out.RightOnly = truncate(out.RightOnly)
	if sameFact {
		out.Note = "两侧是同一事实 ID：命名该 ID 的记录都出现于两侧，具体引用哪一版看每条记录的 claim_versions。"
	} else if out.SharedCount > 0 {
		out.Note = "同时命名双方的记录按记录类型与字段列出；只有这些记录构成直接对照依据。"
	} else {
		out.Note = "没有记录同时命名双方。下面只列各自被哪些记录引用，不据此推断双方的关系。"
	}
	return out
}

func scanReferences(db store.DB, leftID, rightID string, premiseSelections map[string]*model.Fact) []rawRef {
	refs := []rawRef{}
	for _, in := range db.Intents {
		at := in.CreatedAt
		if len(in.FromFactIDs) > 0 {
			refs = append(refs, rawRef{kind: "intent", id: in.ID, label: in.Title, intentID: in.ID, at: &at, field: "from_fact_ids", ids: in.FromFactIDs, claimVersions: in.FromFactClaims})
		}
		if len(in.ContextFactIDs) > 0 {
			refs = append(refs, rawRef{kind: "intent", id: in.ID, label: in.Title, intentID: in.ID, at: &at, field: "context_fact_ids", ids: in.ContextFactIDs})
		}
		if len(in.PinnedFactIDs) > 0 {
			refs = append(refs, rawRef{kind: "intent", id: in.ID, label: in.Title, intentID: in.ID, at: &at, field: "pinned_fact_ids", ids: in.PinnedFactIDs})
		}
		for i, note := range in.Notes {
			ids := mergeCompareIDs(note.RefFact, note.RefFactIDs)
			if len(ids) == 0 {
				continue
			}
			at := note.At
			refs = append(refs, rawRef{kind: "intent_note", id: fmt.Sprintf("%s#note[%d]", in.ID, i), label: "意图笔记（" + note.Kind + "）", text: note.Text, intentID: in.ID, at: &at, field: fmt.Sprintf("notes[%d].ref_fact_ids", i), ids: ids})
		}
		for i, ij := range in.Interjections {
			ids := mergeCompareIDs(ij.RefFact, ij.RefFactIDs)
			if len(ids) == 0 {
				continue
			}
			id := ij.MessageID
			if id == "" {
				id = fmt.Sprintf("%s#interjection[%d]", in.ID, i)
			}
			at := ij.At
			refs = append(refs, rawRef{kind: "interjection", id: id, label: "运行中投递的消息", text: ij.Text, intentID: in.ID, at: &at, field: fmt.Sprintf("interjections[%d].ref_fact_ids", i), ids: ids})
		}
		if h := in.Handoff; h != nil && len(h.Facts) > 0 {
			id := h.ID
			if id == "" {
				id = in.ID + "#handoff"
			}
			at := h.CreatedAt
			refs = append(refs, rawRef{
				kind: "handoff", id: id, label: "执行者交接（v" + fmt.Sprint(h.Version) + "）", intentID: in.ID, at: &at,
				text:  h.Note,
				field: "facts",
				ids:   h.Facts, claimVersions: h.FactClaimVersions, recordVersions: h.FactVersions,
			})
		}
	}
	for _, n := range db.Notebooks {
		ids := mapKeysUint64(n.FactClaimVersions)
		for id := range n.FactVersions {
			found := false
			for _, existing := range ids {
				if existing == id {
					found = true
					break
				}
			}
			if !found {
				ids = append(ids, id)
			}
		}
		if len(ids) == 0 {
			continue
		}
		at := n.WrittenAt
		fields := []string{}
		if len(n.FactClaimVersions) > 0 {
			fields = append(fields, "fact_claim_versions")
		}
		if len(n.FactVersions) > 0 {
			fields = append(fields, "fact_versions")
		}
		refs = append(refs, rawRef{
			kind: "notebook", id: fmt.Sprintf("notebook:%s@v%d", n.ID, n.Version),
			label: fmt.Sprintf("指挥官笔记 v%d", n.Version), by: n.Writer, text: n.State, version: n.Version,
			at: &at, field: strings.Join(fields, "/"), ids: ids,
			claimVersions: n.FactClaimVersions, recordVersions: n.FactVersions,
		})
	}
	for _, g := range db.Goals {
		if len(g.From) == 0 {
			continue
		}
		at := g.CreatedAt
		if g.CompletedAt != nil {
			at = *g.CompletedAt
		}
		refs = append(refs, rawRef{kind: "goal", id: g.ID, label: "目标完成回执", at: &at, field: "from", ids: g.From, claimVersions: g.FromClaimVersions})
	}
	for _, p := range db.Playbooks {
		at := p.CreatedAt
		if len(p.FromFactIDs) > 0 {
			refs = append(refs, rawRef{kind: "playbook", id: p.ID, label: p.Title, at: &at, field: "from_fact_ids", ids: p.FromFactIDs, claimVersions: p.FromFactClaims})
		}
		for i, c := range p.Confirmations {
			if len(c.FromFactIDs) == 0 {
				continue
			}
			at := c.At
			refs = append(refs, rawRef{
				kind: "playbook_confirmation", id: fmt.Sprintf("%s#confirmation[%d]", p.ID, i),
				label: "打法确认回执", at: &at, field: "from_fact_ids",
				ids: c.FromFactIDs, claimVersions: c.FromFactClaims,
			})
		}
	}
	for _, f := range db.Facts {
		selected := f
		if premiseSelections != nil {
			if assertion, ok := premiseSelections[f.ID]; ok {
				if assertion == nil {
					continue
				}
				selected = *assertion
			}
		}
		if len(selected.Premises) == 0 {
			continue
		}
		ids := make([]string, 0, len(selected.Premises)+1)
		versions := make(map[string]uint64, len(selected.Premises))
		for _, p := range selected.Premises {
			if _, seen := versions[p.FactID]; !seen {
				ids = append(ids, p.FactID)
			}
			versions[p.FactID] = p.ClaimVersion
		}
		ids = append(ids, selected.ID)
		at := selected.CreatedAt
		if selected.ClaimEnteredAt != nil {
			at = *selected.ClaimEnteredAt
		}
		label := "事实的推导前提"
		if strings.TrimSpace(selected.Title) != "" {
			label = "推导前提：" + selected.Title
		}
		refs = append(refs, rawRef{
			kind: "fact_premise", id: selected.ID, label: label, intentID: selected.IntentID,
			at: &at, field: "premises", ids: ids, claimVersions: versions,
		})
	}
	for _, r := range db.Runs {
		at := r.StartedAt
		if len(r.PremiseVersions) > 0 {
			refs = append(refs, rawRef{kind: "run", id: r.ID, label: "运行冻结输入（记录版本）", intentID: r.IntentID, at: &at, field: "premise_versions", ids: mapKeysUint64(r.PremiseVersions), recordVersions: r.PremiseVersions, claimVersions: r.PremiseClaimVersions})
		}
		if len(r.PremiseClaimVersions) > 0 {
			refs = append(refs, rawRef{kind: "run", id: r.ID, label: "运行冻结输入（断言版本）", intentID: r.IntentID, at: &at, field: "premise_claim_versions", ids: mapKeysUint64(r.PremiseClaimVersions), claimVersions: r.PremiseClaimVersions})
		}
		if len(r.ContextFactVersions) > 0 {
			refs = append(refs, rawRef{kind: "run", id: r.ID, label: "运行选择引用（记录版本）", intentID: r.IntentID, at: &at, field: "context_fact_versions", ids: mapKeysUint64(r.ContextFactVersions), recordVersions: r.ContextFactVersions})
		}
	}
	for _, r := range db.Reviews {
		if !r.IsJudgment() {
			continue
		}
		if r.FactID != leftID && r.FactID != rightID {
			continue
		}
		at := r.CreatedAt
		refs = append(refs, rawRef{kind: "review", id: r.ID, label: "核验记录（" + r.Verdict + "）", at: &at, field: "fact_id/claim_version", ids: []string{r.FactID}, claimVersions: map[string]uint64{r.FactID: r.ClaimVersion}})
	}
	return refs
}

func mergeCompareIDs(single string, list []string) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, id := range append([]string{single}, list...) {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}

func mapKeysUint64(m map[string]uint64) []string {
	out := make([]string, 0, len(m))
	for id := range m {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

func compareGraphReach(db store.DB, leftID, rightID string) *CompareIndirect {
	return compareGraphReachWithPremiseIndex(db, leftID, rightID, newPremiseImpactIndex(db))
}

// compareGraphReachWithPremisePaths keeps two evidence scopes apart: paths and
// influence use the current ledger, while premise paths are already computed on
// the selected assertion versions by premiseVersionPaths.
func compareGraphReachWithPremisePaths(db store.DB, leftID, rightID string, premisePaths []ComparePath) *CompareIndirect {
	if premisePaths == nil {
		premisePaths = []ComparePath{}
	}
	out := &CompareIndirect{
		Paths: []ComparePath{}, PremisePaths: premisePaths,
		Note: "paths、left_impact、right_impact 按当前账本关系计算，不等同于某个历史断言版本的引用；这些路径可能经过意图挂载或产出，不等于已知推导依赖。" +
			"premise_paths 从两侧所选断言的 (fact_id, claim_version) 出发，逐跳读取该版本声明时记录的前提版本；版本缺失保留为未知并列入路径 gaps，不用当前版本补齐。未记录 premises 的版本保持未知，不能把间接路径当成直接引用。",
	}
	impacts := Impacts(db, []string{leftID, rightID})
	if len(impacts) == 2 {
		left, right := impacts[0], impacts[1]
		out.LeftImpact = &left
		out.RightImpact = &right
	}
	if leftID == rightID {
		return out
	}
	path := currentGraphPathWithoutFactPremises(db, leftID, rightID)
	if path == nil {
		return out
	}
	out.Paths = append(out.Paths, ComparePath{
		Nodes: path.Nodes, Edges: path.Edges, Hops: path.Hops,
		Note: "按当前账本关系计算的图谱可达路径（不按所选历史断言版本，不含 fact→fact premise 边；事实间的推导关系只看 premise_paths）。路径每一跳都是账本里的记录关系（reference/pin/produces/supports）。经一个或多个事实节点到达的是间接关联，不能当作直接引用；中间节点只是当前关联，不构成双方分歧的依据。",
	})
	return out
}

func compareGraphReachWithPremiseIndex(db store.DB, leftID, rightID string, premises *premiseImpactIndex) *CompareIndirect {
	out := &CompareIndirect{Paths: []ComparePath{}, PremisePaths: []ComparePath{}, Note: "间接关联只用账本已记录的前提/挂载/产出/支持关系；paths 是通用图谱可达路径，可能经过意图挂载或产出，不等于已知推导依赖。premise_paths 只沿事实显式声明的 fact→fact premise 边：直接前提或经中间事实的间接前提，未记录 premises 的事实不列入、保持未知，也不能把间接路径当成直接引用。影响范围按当前账本关系计算，不等同于某个历史断言版本的引用。"}
	impacts := Impacts(db, []string{leftID, rightID})
	if len(impacts) == 2 {
		left, right := impacts[0], impacts[1]
		out.LeftImpact = &left
		out.RightImpact = &right
	}
	if leftID == rightID {
		return out
	}
	out.PremisePaths = premiseComparePaths(db, leftID, rightID, premises)
	path := shortestGraphPath(db, "fact:"+leftID, "fact:"+rightID)
	if path == nil {
		return out
	}
	out.Paths = append(out.Paths, ComparePath{
		Nodes: path.Nodes, Edges: path.Edges, Hops: path.Hops,
		Note: "路径每一跳都是账本里的记录关系（premise/reference/pin/produces/supports）；其中 fact→fact 的 premise 是事实声明的直接前提，经一个或多个事实节点到达的是间接关联，不能当作直接引用；中间节点只是历史关联，不构成双方分歧的依据。",
	})
	return out
}

func premiseComparePaths(db store.DB, leftID, rightID string, premises *premiseImpactIndex) []ComparePath {
	out := []ComparePath{}
	if leftID == rightID {
		return out
	}
	if premises == nil {
		premises = newPremiseImpactIndex(db)
	}
	appendPath := func(dep PremiseDependent) {
		if len(dep.Path) == 0 {
			return
		}
		nodes := make([]string, 0, len(dep.Path)+1)
		edges := make([]Edge, 0, len(dep.Path))
		nodes = append(nodes, "fact:"+dep.Path[0].FromFactID)
		for _, h := range dep.Path {
			edges = append(edges, Edge{Source: "fact:" + h.FromFactID, Target: "fact:" + h.ToFactID, Kind: "premise"})
			nodes = append(nodes, "fact:"+h.ToFactID)
		}
		note := "只沿事实显式声明的 premise 边（方向为 前提事实→派生事实）：路径每一跳引用的是当时记录的断言版本；未声明前提的事实不列入、保持未知。"
		if len(dep.Path) > 1 {
			note += "本路径经过中间事实，是间接关联（经中间事实的前提链），不能当作直接引用。"
		}
		out = append(out, ComparePath{Nodes: nodes, Edges: edges, Hops: len(dep.Path), Note: note})
	}
	leftImpact := premises.impactOf(leftID)
	for _, dep := range leftImpact.Direct {
		if dep.FactID == rightID {
			appendPath(dep)
		}
	}
	for _, dep := range leftImpact.Indirect {
		if dep.FactID == rightID && len(out) == 0 {
			appendPath(dep)
		}
	}
	if len(out) == 0 {
		rightImpact := premises.impactOf(rightID)
		for _, dep := range rightImpact.Direct {
			if dep.FactID == leftID {
				appendPath(dep)
			}
		}
		for _, dep := range rightImpact.Indirect {
			if dep.FactID == leftID && len(out) == 0 {
				appendPath(dep)
			}
		}
	}
	return out
}

func shortestGraphPath(db store.DB, from, to string) *ComparePath {
	return shortestGraphPathEdges(GraphRelations(db), from, to)
}

// currentGraphPathWithoutFactPremises omits fact→fact premise edges: those are
// versioned derivations and are shown only through premiseVersionPaths. Keeping
// them here would let a current fact's premise connect to a historical premise
// version it never declared.
func currentGraphPathWithoutFactPremises(db store.DB, leftID, rightID string) *ComparePath {
	edges := GraphRelations(db)
	filtered := make([]Edge, 0, len(edges))
	for _, edge := range edges {
		if edge.Kind == "premise" && strings.HasPrefix(edge.Source, "fact:") && strings.HasPrefix(edge.Target, "fact:") {
			continue
		}
		filtered = append(filtered, edge)
	}
	return shortestGraphPathEdges(filtered, "fact:"+leftID, "fact:"+rightID)
}

func shortestGraphPathEdges(edges []Edge, from, to string) *ComparePath {
	adj := map[string][]Edge{}
	for _, edge := range edges {
		adj[edge.Source] = append(adj[edge.Source], edge)
		adj[edge.Target] = append(adj[edge.Target], edge)
	}
	neighbors := func(id string) []Edge {
		list := adj[id]
		out := make([]Edge, len(list))
		copy(out, list)
		sort.Slice(out, func(i, j int) bool {
			oi, oj := out[i].Source+out[i].Target+out[i].Kind, out[j].Source+out[j].Target+out[j].Kind
			return oi < oj
		})
		return out
	}
	type visit struct {
		node string
		prev string
		edge Edge
	}
	prev := map[string]visit{from: {node: from}}
	queue := []string{from}
	visited := 0
	for head := 0; head < len(queue); head++ {
		cur := queue[head]
		visited++
		if visited > compareMaxVisited {
			break
		}
		if cur == to {
			break
		}
		for _, edge := range neighbors(cur) {
			next := edge.Source
			if next == cur {
				next = edge.Target
			}
			if _, ok := prev[next]; ok {
				continue
			}
			prev[next] = visit{node: next, prev: cur, edge: edge}
			queue = append(queue, next)
		}
	}
	if _, ok := prev[to]; !ok {
		return nil
	}
	nodes := []string{}
	pathEdges := []Edge{}
	hops := 0
	for cur := to; cur != from; {
		v := prev[cur]
		if v.prev == "" {
			return nil
		}
		nodes = append(nodes, cur)
		pathEdges = append(pathEdges, v.edge)
		cur = v.prev
		hops++
		if hops > compareMaxHops {
			return nil
		}
	}
	nodes = append(nodes, from)
	for i, j := 0, len(nodes)-1; i < j; i, j = i+1, j-1 {
		nodes[i], nodes[j] = nodes[j], nodes[i]
	}
	for i, j := 0, len(pathEdges)-1; i < j; i, j = i+1, j-1 {
		pathEdges[i], pathEdges[j] = pathEdges[j], pathEdges[i]
	}
	return &ComparePath{Nodes: nodes, Edges: pathEdges, Hops: hops}
}

func compareGaps(out CompareResult) []string {
	gaps := []string{}
	if out.Left.FactID != out.Right.FactID && len(out.Direct.Shared) == 0 {
		gaps = append(gaps, "未找到同时引用双方的记录：没有一条记录的字段同时命名了这两条事实的 ID。")
	}
	if out.Left.FactID != out.Right.FactID && len(out.Direct.Shared) > 0 {
		unversioned := 0
		for _, m := range out.Direct.Shared {
			if len(m.ClaimVersions) == 0 {
				unversioned++
			}
		}
		if unversioned > 0 {
			gaps = append(gaps, fmt.Sprintf("已展示部分中有 %d 条直接引用记录没有记录断言版本，无法判断它引用的是哪一版；按各版的 claim_versions 另行核对。", unversioned))
		}
	}
	gaps = append(gaps, compareSideGaps("左侧", out.Left)...)
	gaps = append(gaps, compareSideGaps("右侧", out.Right)...)
	if out.Left.FactID == out.Right.FactID && out.Left.ClaimVersion != out.Right.ClaimVersion {
		gaps = append(gaps, "两侧是同一事实 ID 的两个断言版本：直接引用只说明记录读的是这条事实，旧版本的核验判断不能套到新版本；按 claim_versions 与两侧 reviews 分别核对。")
	}
	if out.Indirect != nil && len(out.Indirect.Paths) == 0 && len(out.Indirect.PremisePaths) == 0 && out.Left.FactID != out.Right.FactID {
		gaps = append(gaps, fmt.Sprintf("本快照中 %d 跳内未找到关联路径，无法排除更长的路径。", compareMaxHops))
	}
	if out.Indirect != nil {
		for i, path := range out.Indirect.PremisePaths {
			for _, gap := range path.Gaps {
				gaps = append(gaps, fmt.Sprintf("显式推导路径 %d（%q）：%s", i+1, strings.Join(path.Nodes, " → "), gap))
			}
		}
	}
	if out.Basis == CompareBasisNone {
		gaps = append(gaps, "不按标题相似、入账先后、同一来源运行或正文提及补造关系：这些都不构成直接引用。")
	}
	return gaps
}

func compareSideGaps(label string, side CompareSide) []string {
	gaps := []string{}
	prefix := fmt.Sprintf("%s %s（断言 v%d）", label, side.FactID, side.ClaimVersion)
	if !side.ClaimVersionKnown {
		gaps = append(gaps, prefix+"：该断言版本的内容未知，只列出当前记录与历史入口。")
	}
	if side.Withdrawn {
		reason := "未记录理由"
		if side.Retraction != nil && side.Retraction.Reason != "" {
			reason = side.Retraction.Reason
		}
		gaps = append(gaps, fmt.Sprintf("%s：该断言版本已撤回（理由：%s），保留原文与原件，不能作为当前依据。", prefix, reason))
	}
	if side.Assertion == nil {
		return gaps
	}
	if !side.PremisesRecorded {
		gaps = append(gaps, prefix+"：未记录推导依据（premises 未记录），无法判断它依赖哪些事实与版本；不按时间、摘要或运行关系补写。")
	}
	for _, p := range side.Premises {
		switch p.State {
		case PremiseStateChanged:
			gaps = append(gaps, fmt.Sprintf("%s：直接前提 %s 引用时为 v%d，当前已到 v%d；保留引用版本，改动是否影响该断言需按两版内容核对。",
				prefix, p.FactID, p.ClaimVersion, p.CurrentClaimVersion))
		case PremiseStateWithdrawn:
			gaps = append(gaps, fmt.Sprintf("%s：直接前提 %s（引用 v%d）当前已撤回，不能当作当前依据。",
				prefix, p.FactID, p.ClaimVersion))
		case PremiseStateMissingFact:
			gaps = append(gaps, fmt.Sprintf("%s：直接前提 %s（引用 v%d）在账本中找不到，无法核对该前提。",
				prefix, p.FactID, p.ClaimVersion))
		case PremiseStateMissingVersion:
			gaps = append(gaps, fmt.Sprintf("%s：直接前提 %s 的引用版本 v%d 在账本当前记录或历史中找不到（当前 v%d），无法读取该版本内容。",
				prefix, p.FactID, p.ClaimVersion, p.CurrentClaimVersion))
		}
	}
	if len(side.Evidence) == 0 && len(side.MissingEvidenceIDs) == 0 {
		gaps = append(gaps, prefix+"：该断言版本没有引用原件。")
	}
	if len(side.MissingEvidenceIDs) > 0 {
		gaps = append(gaps, fmt.Sprintf("%s：引用但账本没有对应原件行：%s（缺口，不能当作已核对的原件）。", prefix, strings.Join(side.MissingEvidenceIDs, "、")))
	}
	unattributed := 0
	for _, ev := range side.Evidence {
		switch ev.DigestStatus {
		case "mismatch":
			gaps = append(gaps, fmt.Sprintf("%s：原件 %s 内容与登记摘要不符，不能当作该原件的证明。", prefix, ev.ID))
		case "missing":
			gaps = append(gaps, fmt.Sprintf("%s：原件 %s 的文件已不存在，只剩账本行与摘要。", prefix, ev.ID))
		case "corrupt":
			gaps = append(gaps, fmt.Sprintf("%s：原件 %s 的保全副本已损坏。", prefix, ev.ID))
		case "no_digest":
			gaps = append(gaps, fmt.Sprintf("%s：原件 %s 没有登记摘要，无法校验内容。", prefix, ev.ID))
		case "not_checked":
			gaps = append(gaps, fmt.Sprintf("%s：原件 %s 未在本次读取中校验摘要（读取端没有案件目录）。", prefix, ev.ID))
		}
		if ev.Attribution == "unattributed" {
			unattributed++
		}
	}
	if unattributed > 0 {
		gaps = append(gaps, fmt.Sprintf("%s：引用了 %d 份原件，无法判断哪一份支持哪个条件（未归属）；原件并列保留，不合并、不挑选。", prefix, len(side.Evidence)))
	}
	if len(side.Reviews) == 0 && len(side.ReviewAttempts) > 0 {
		gaps = append(gaps, fmt.Sprintf("%s：只有 %d 条未交卷的复核尝试，不是判定。", prefix, len(side.ReviewAttempts)))
	}
	if len(side.Reviews) == 0 && len(side.ReviewAttempts) == 0 && side.ReviewsOtherVersion == 0 && side.ReviewsUnknownVersion == 0 {
		gaps = append(gaps, prefix+"：该断言版本没有核验判断记录。")
	}
	return gaps
}

func compareBodyHints(left, right *CompareSide) []CompareHint {
	hints := []CompareHint{}
	if left.FactID == right.FactID {
		return hints
	}
	check := func(side, other *CompareSide) {
		if side.Assertion == nil || other.FactID == "" {
			return
		}
		body := side.Assertion.Doc + "\n" + side.Assertion.Summary
		if !strings.Contains(body, other.FactID) {
			return
		}
		hints = append(hints, CompareHint{
			Kind:     "body_id_mention",
			From:     side.FactID,
			Text:     fmt.Sprintf("事实 %s 的正文出现对方 ID %s", side.FactID, other.FactID),
			Verified: false,
			Note:     "正文里出现 ID 只是线索提示，未核实是否构成引用；不计入直接引用，也不作为两版互相抵触或替代的依据。",
		})
	}
	check(left, right)
	check(right, left)
	return hints
}

func jsonUnmarshalFact(raw []byte, f *model.Fact) error { return json.Unmarshal(raw, f) }
