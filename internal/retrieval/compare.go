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

// Compare is the read-only "呈现分歧" surface (docs/03 §7 batch 6): it puts two
// recorded assertions side by side and answers, from records only, whether any
// record explicitly names both sides.
//
// It never writes the ledger, never adds a fact state and never invents an
// entity or a relationship. Three answers are kept apart on purpose:
//
//   - direct: a record's own field names both facts (or both assertion versions
//     of the same fact). Only that is a direct comparison basis;
//   - indirect: the two sides are reachable only through the recorded graph
//     (mount / produce / support), and the path is shown with its edges;
//   - gap: nothing names both. The materials each side has are listed and the
//     missing record is named — similar titles, later entry times, a shared
//     source run or a body that merely mentions an id never fill the gap.
//
// A missing time or version is reported as unknown with the reason; the reader
// must not substitute another value.
var ErrCompareFactNotFound = errors.New("对照的事实不存在")

const (
	// CompareBasisDirect means a record explicitly names both sides.
	CompareBasisDirect = "direct_shared_reference"
	// CompareBasisSameFact means both sides are assertion versions of one fact.
	CompareBasisSameFact = "same_fact_versions"
	// CompareBasisIndirect means only recorded graph relations connect them.
	CompareBasisIndirect = "indirect_only"
	// CompareBasisNone means no shared reference and no recorded path exists.
	CompareBasisNone = "no_shared_reference"
)

const (
	compareDefaultMaxMentions = 100
	compareMaxHops            = 8
	compareMaxVisited         = 5000
)

type CompareQuery struct {
	LeftID     string
	RightID    string
	LeftClaim  uint64 // 0 means the current assertion version
	RightClaim uint64 // 0 means the current assertion version
	// CaseRoot lets the read re-hash preserved originals. Empty keeps the
	// digest status "not_checked" instead of guessing from the ledger row.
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
	Unknown               []string           `json:"unknown,omitempty"`
}

type CompareTimes struct {
	ObservedAt     *time.Time `json:"observed_at,omitempty"`
	FirstCreatedAt *time.Time `json:"first_created_at,omitempty"`
	EnteredAt      *time.Time `json:"entered_at,omitempty"`
	DeclaredAt     *time.Time `json:"declared_at,omitempty"`
	// EffectiveAt is the effective time the document declared for this
	// assertion version. It is separate from the observation and ledger entry
	// clocks; absent means the document did not provide one.
	EffectiveAt *time.Time `json:"effective_at,omitempty"`
	// Unknown names which time is unknown and why, in a stable order.
	Unknown []string `json:"unknown,omitempty"`
}

type CompareEvidence struct {
	ID        string `json:"id"`
	Found     bool   `json:"found"`
	Name      string `json:"name,omitempty"`
	Mime      string `json:"mime,omitempty"`
	Size      int64  `json:"size,omitempty"`
	URI       string `json:"uri,omitempty"`
	SourceURI string `json:"source_uri,omitempty"`
	From      string `json:"from,omitempty"`
	Digest    string `json:"digest,omitempty"`
	// DigestStatus is verified|mismatch|missing|corrupt|outside|no_digest|
	// not_checked. It describes this read, not a verdict on the assertion.
	DigestStatus string                    `json:"digest_status"`
	DigestNote   string                    `json:"digest_note,omitempty"`
	Conditions   *model.EvidenceConditions `json:"conditions,omitempty"`
	// Attribution is "unattributed" when the assertion cites more than one
	// original: which original supports which part is not recorded (docs/03
	// §4.1 batch-4 contract). The rows are listed, never merged or picked.
	Attribution     string `json:"attribution,omitempty"`
	AttributionNote string `json:"attribution_note,omitempty"`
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
	// Query is the existing paged history read. The compare view does not
	// recompute old receipts; the reader follows this entry to page them.
	Query    string   `json:"query"`
	Versions []uint64 `json:"versions"`
	Entries  int      `json:"entries"`
	Note     string   `json:"note,omitempty"`
}

type CompareLink struct {
	Kind         string `json:"kind"` // fact|intent
	ID           string `json:"id"`
	ClaimVersion uint64 `json:"claim_version,omitempty"`
	Label        string `json:"label,omitempty"`
}

type CompareDirect struct {
	// Shared records name both sides: the only direct comparison basis.
	Shared []CompareMention `json:"shared"`
	// LeftOnly/RightOnly are each side's own citations, not a comparison basis.
	LeftOnly       []CompareMention `json:"left_only"`
	RightOnly      []CompareMention `json:"right_only"`
	SharedCount    int              `json:"shared_count"`
	LeftOnlyCount  int              `json:"left_only_count"`
	RightOnlyCount int              `json:"right_only_count"`
	Truncated      bool             `json:"truncated"`
	Note           string           `json:"note"`
}

type CompareMention struct {
	// RecordType is intent|intent_note|interjection|handoff|goal|run|playbook|
	// playbook_confirmation|review.
	RecordType string `json:"record_type"`
	RecordID   string `json:"record_id"`
	Label      string `json:"label,omitempty"`
	// By is the recorded writer of a note when one exists (the commander
	// notebook has an explicit writer). Empty means the record did not record
	// its author; the reader must not infer one.
	By string `json:"by,omitempty"`
	// Text is the note or message body for note-like records (notebook,
	// intent note, interjection, handoff note). It is the material the reader
	// checks against the version they still rely on.
	Text string `json:"text,omitempty"`
	// Version is the note's own revision when the record keeps one (the
	// commander notebook); zero is omitted.
	Version uint64     `json:"version,omitempty"`
	Fields  []string   `json:"fields"`
	At      *time.Time `json:"at,omitempty"`
	// ClaimVersions maps a named fact id to the assertion version that record
	// bound. A fact id absent from the map was cited without an assertion
	// version, so "which version did this record read" stays unknown.
	ClaimVersions map[string]uint64 `json:"claim_versions,omitempty"`
	// RecordVersions maps a named fact id to the ledger row version a run or
	// context selection froze. It is a record revision, never an assertion
	// version; both are shown rather than conflated.
	RecordVersions map[string]uint64 `json:"record_versions,omitempty"`
	// Targets is left|right|both. "both" means this one record names both sides.
	Targets  []string `json:"targets"`
	IntentID string   `json:"intent_id,omitempty"`
}

type CompareIndirect struct {
	Paths       []ComparePath `json:"paths"`
	LeftImpact  *Impact       `json:"left_impact,omitempty"`
	RightImpact *Impact       `json:"right_impact,omitempty"`
	Note        string        `json:"note"`
}

type ComparePath struct {
	Nodes []string `json:"nodes"`
	Edges []Edge   `json:"edges"`
	Hops  int      `json:"hops"`
	Note  string   `json:"note,omitempty"`
}

type CompareHint struct {
	Kind string `json:"kind"` // body_id_mention
	From string `json:"from"`
	// Text names where the id appeared. Verified is always false: a substring in
	// prose is a clue to check, never a recorded citation.
	Text     string `json:"text"`
	Verified bool   `json:"verified"`
	Note     string `json:"note"`
}

// Compare builds the side-by-side read from one frozen ledger snapshot plus the
// row journal. The snapshot version is returned so a caller can tell what the
// graph relations and evidence rows describe.
func Compare(s *store.Store, q CompareQuery) (CompareResult, error) {
	if s == nil {
		return CompareResult{}, fmt.Errorf("compare: nil store")
	}
	leftID, rightID := strings.TrimSpace(q.LeftID), strings.TrimSpace(q.RightID)
	if leftID == "" || rightID == "" {
		return CompareResult{}, fmt.Errorf("compare: both fact ids are required")
	}
	db, version := s.ReadView()
	// The commander notebook is current state, not part of the fact snapshot;
	// attach its current revision so direct references can show it with the
	// versions it names.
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
	max := q.MaxMentions
	if max <= 0 {
		max = compareDefaultMaxMentions
	}
	out.Direct = scanCompareDirect(db, left.ID, right.ID, max)
	out.Hints = compareBodyHints(&out.Left, &out.Right)

	sameFact := left.ID == right.ID
	if sameFact {
		out.Basis = CompareBasisSameFact
		out.BasisNote = "两侧是同一事实 ID 的不同断言版本：记录直接引用的是这条事实，每条记录的 claim_versions 说明它引用的是哪一版；本对照不把旧版本的核验判断套到新版本上。"
		if out.Left.ClaimVersion == out.Right.ClaimVersion {
			out.BasisNote = "两侧选择了同一事实的同一断言版本。"
		}
	} else if len(out.Direct.Shared) > 0 {
		out.Basis = CompareBasisDirect
		out.BasisNote = "存在同时命名双方的记录：只有这些记录可以作为直接对照依据。每条的 claim_versions 说明它引用的是哪一版断言。"
	} else {
		indirect := compareGraphReach(db, left.ID, right.ID)
		if indirect != nil && len(indirect.Paths) > 0 {
			out.Basis = CompareBasisIndirect
			out.BasisNote = "没有记录同时命名双方；两侧仅通过账本已记录的挂载/产出/支持关系可达。这是间接关联，不代表双方互相抵触，也不构成直接对照依据。"
		} else {
			out.Basis = CompareBasisNone
			out.BasisNote = fmt.Sprintf("没有记录同时命名双方，%d 跳内未找到关联路径。", compareMaxHops)
		}
	}
	if !sameFact {
		out.Indirect = compareGraphReach(db, left.ID, right.ID)
	}
	out.Gaps = compareGaps(out)
	if out.Gaps == nil {
		out.Gaps = []string{}
	}
	return out, nil
}

// ---- one side ----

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
		// The last journal row for a version carries its display text; the claim
		// fields are identical across those rows, so this is the version the
		// reader compares, not the newest live row.
		byVersion[v] = row
	}
	sort.Slice(versions, func(i, j int) bool { return versions[i] < versions[j] })

	resolved := requested
	if resolved == 0 {
		resolved = current.ClaimVersion
	}
	side.ClaimVersion = resolved
	// The fact deep link names the assertion version this side shows, so the
	// console can return to exactly this version instead of the live row.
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

	// Times come from the chosen assertion version, never from the live row when
	// an older version was asked for.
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
	// A live withdrawal after the compared version did not retract that older
	// assertion; say so instead of borrowing the current row's retraction.
	if !side.Withdrawn && current.Withdrawn() && resolved != current.ClaimVersion {
		side.Unknown = append(side.Unknown, fmt.Sprintf(
			"当前断言 v%d 已撤回，但本侧对照的 v%d 未记录撤回；本侧内容按其自身版本阅读", current.ClaimVersion, resolved))
	}

	// Reviews bind to the assertion version they judged. A judgment on another
	// version is counted, never applied to this one.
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
	// First creation: the live row's created_at is the record's own first entry;
	// fall back to the journal's create row, never to a baseline write time.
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
	// Entry time belongs to the assertion version: a title-only edit keeps the
	// version and therefore the original entry time (docs/03 batch-4 contract).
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

// ---- direct references ----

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
	raw := scanReferences(db, leftID, rightID)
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
			if id != leftID && id != rightID {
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
	// For the same fact ID both sides are named by one id; classify by version
	// only when the record bound a version, otherwise it is still a record that
	// names the fact and belongs to "shared".
	sameFact := leftID == rightID
	for _, key := range order {
		a := records[key]
		targets := []string{}
		switch {
		case sameFact:
			// One id names both sides structurally. Keep it shared; the version
			// map tells which assertion it read.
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

func scanReferences(db store.DB, leftID, rightID string) []rawRef {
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
	// The commander's notebook (state.md) is the project's standing written
	// judgment. Its current revision records who wrote it, when, and which fact
	// record/assertion versions it read. Listing it with the versions it names
	// lets a reader check whether the note still applies instead of treating
	// the latest prose as fact. A note that names a fact without a recorded
	// assertion version keeps that absence (claim_versions has no entry).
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

// ---- indirect relations ----

func compareGraphReach(db store.DB, leftID, rightID string) *CompareIndirect {
	out := &CompareIndirect{Paths: []ComparePath{}, Note: "间接关联只用账本已记录的挂载/产出/支持关系；它说明两条事实在图上的可达路径，不代表双方互相抵触或互相替代。影响范围按当前账本关系计算，不等同于某个历史断言版本的引用。"}
	impacts := Impacts(db, []string{leftID, rightID})
	if len(impacts) == 2 {
		left, right := impacts[0], impacts[1]
		out.LeftImpact = &left
		out.RightImpact = &right
	}
	if leftID == rightID {
		return out
	}
	path := shortestGraphPath(db, "fact:"+leftID, "fact:"+rightID)
	if path == nil {
		return out
	}
	out.Paths = append(out.Paths, ComparePath{
		Nodes: path.Nodes, Edges: path.Edges, Hops: path.Hops,
		Note: "路径每一跳都是账本里的记录关系（premise/reference/pin/produces/supports）；中间节点只是历史关联，不构成双方分歧的依据。",
	})
	return out
}

func shortestGraphPath(db store.DB, from, to string) *ComparePath {
	edges := GraphRelations(db)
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

// ---- gaps and hints ----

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
	if out.Indirect != nil && len(out.Indirect.Paths) == 0 && out.Left.FactID != out.Right.FactID {
		gaps = append(gaps, fmt.Sprintf("本快照中 %d 跳内未找到关联路径，无法排除更长的路径。", compareMaxHops))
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
