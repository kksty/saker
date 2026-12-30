package report

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/kksty/saker/internal/board"
	"github.com/kksty/saker/internal/evidence"
	"github.com/kksty/saker/internal/executor"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/skills"
	"github.com/kksty/saker/internal/store"
)

const (
	Dir         = "reports"
	MetaFile    = "report.json"
	Snapshot    = "snapshot.json"
	IndexFile   = "index.md"
	Findings    = "findings.json"
	ChecksFile  = "checks.json"
	EvidenceDir = "evidence"
)

const (
	StatusDraft      = "draft"
	StatusReady      = "ready"
	StatusIncomplete = "incomplete"
	StatusStale      = "stale"
)

type Finding struct {
	Fact             string            `json:"fact"`
	FactClaimVersion uint64            `json:"fact_claim_version,omitempty"`
	Title            string            `json:"title"`
	Description      string            `json:"description"`
	Reproduction     string            `json:"reproduction"`
	Evidence         []string          `json:"evidence"`
	Review           *ReviewRecord     `json:"review,omitempty"`
	Merged           []FindingCitation `json:"merged,omitempty"`
}

type FindingCitation struct {
	Fact             string        `json:"fact"`
	FactClaimVersion uint64        `json:"fact_claim_version,omitempty"`
	Evidence         []string      `json:"evidence"`
	Review           *ReviewRecord `json:"review,omitempty"`
}

func (f Finding) Citations() []FindingCitation {
	return append([]FindingCitation{{
		Fact: f.Fact, FactClaimVersion: f.FactClaimVersion, Evidence: f.Evidence, Review: f.Review,
	}}, f.Merged...)
}

type ReviewRecord struct {
	Verdict      string    `json:"verdict"`
	Notes        string    `json:"notes,omitempty"`
	Diagnostic   string    `json:"diagnostic,omitempty"`
	ClaimVersion uint64    `json:"claim_version"`
	At           time.Time `json:"at"`
	By           string    `json:"by,omitempty"`
	VerifierRun  string    `json:"verifier_run,omitempty"`
}

type Check struct {
	Rule   string `json:"rule"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail,omitempty"`
}

type Meta struct {
	ID             string          `json:"id"`
	Status         string          `json:"status"`
	CreatedAt      time.Time       `json:"created_at"`
	FinishedAt     *time.Time      `json:"finished_at,omitempty"`
	SourceDigest   string          `json:"source_digest"`
	ScopeDigest    string          `json:"scope_digest,omitempty"`
	DeliveryDigest string          `json:"delivery_digest,omitempty"`
	Findings       int             `json:"findings"`
	RunID          string          `json:"run_id,omitempty"`
	Checks         []Check         `json:"checks,omitempty"`
	Counts         *MaterialCounts `json:"counts,omitempty"`
}

type Generator struct {
	ScopeFor func() string
	Admit    func(context.Context) (func(), error)
	Store    *store.Store
	Exec     executor.Executor
	CaseRoot string
	Scope    string
	Timeout  time.Duration
	Node     string
	NodeFor  func() string
	Track    func(runID string, cancel context.CancelFunc) func() string
	Log      func(runID string) (func(executor.Event), func())

	mu      sync.Mutex
	running bool
}

func (g *Generator) Busy() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.running
}

func ScopeDigest(scope string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(scope)))
}

func DeliveryDigest(dir string) (string, error) {
	h := sha256.New()
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if rel == MetaFile {
			return nil
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("报告交付目录含非普通文件：%s", rel)
		}
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		fmt.Fprintf(h, "%s\x00", rel)
		if _, err := io.Copy(h, f); err != nil {
			return err
		}
		h.Write([]byte{0})
		return nil
	})
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}

func (g *Generator) scope() string {
	if g.ScopeFor != nil {
		return g.ScopeFor()
	}
	return g.Scope
}

func (g *Generator) Dir(id string) string {
	return filepath.Join(g.CaseRoot, Dir, id)
}

func (g *Generator) reserve() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.running {
		return false
	}
	g.running = true
	return true
}

func (g *Generator) release() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.running = false
}

func (g *Generator) Start(ctx context.Context, onError func(error)) (string, error) {
	if !g.reserve() {
		return "", fmt.Errorf("已有报告在生成中")
	}
	if err := g.preflight(); err != nil {
		g.release()
		return "", err
	}
	run, err := g.prepareRun()
	if err != nil {
		g.release()
		return "", err
	}
	go func() {
		defer g.release()
		if _, err := g.generate(ctx, run); err != nil && onError != nil {
			onError(err)
		}
	}()
	return run.ID, nil
}

func (g *Generator) Generate(ctx context.Context) (Meta, error) {
	if !g.reserve() {
		return Meta{}, fmt.Errorf("已有报告在生成中")
	}
	defer g.release()
	run, err := g.prepareRun()
	if err != nil {
		return Meta{}, err
	}
	return g.generate(ctx, run)
}

func (g *Generator) prepareRun() (model.Run, error) {

	nodeID := strings.TrimSpace(g.Node)
	if g.NodeFor != nil {
		if n := strings.TrimSpace(g.NodeFor()); n != "" {
			nodeID = n
		}
	}
	if nodeID != "" && !executor.HasNode(g.Exec, nodeID) {
		return model.Run{}, fmt.Errorf("报告节点 %s 已不在 nodes.json 里", nodeID)
	}
	if nodeID == "" {
		nodeID = executor.ResolveNode(g.Exec, "")
	}

	return g.Store.AddRun(model.Run{Node: nodeID, Purpose: "report"})
}

func (g *Generator) generate(ctx context.Context, run model.Run) (Meta, error) {
	fail := func(reason string) {
		now := time.Now()
		_, _ = g.Store.UpdateRun(run.ID, func(r *model.Run) {
			r.Status, r.ExitReason, r.EndedAt = model.RunFailed, reason, &now
		})
	}

	scope := g.scope()
	db, _, err := g.Store.PreparePurposeInput(run.ID)
	if err != nil {
		fail(err.Error())
		return Meta{}, err
	}
	selection := Collect(g.CaseRoot, db)
	if err := selection.Err(); err != nil {
		fail(err.Error())
		return Meta{}, err
	}

	id := store.NewID("rp")
	dir := g.Dir(id)
	for _, sub := range []string{"", EvidenceDir} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o755); err != nil {
			fail(err.Error())
			return Meta{}, err
		}
	}
	finished := false
	defer func() {
		if !finished {
			_ = os.RemoveAll(dir)
		}
	}()

	facts := append(append([]model.Fact{}, selection.Findings...), selection.Basis...)
	copied, err := g.copyEvidence(dir, db, facts)
	if err != nil {
		fail(err.Error())
		return Meta{}, err
	}
	if err := writeSnapshotSelection(dir, db, copied, scope, ScopeStateOf(db, scope), &selection); err != nil {
		fail(err.Error())
		return Meta{}, err
	}

	meta := Meta{
		ID:           id,
		Status:       StatusDraft,
		CreatedAt:    time.Now(),
		SourceDigest: board.ContentDigest(board.BuildFromDB(db, 20)),
		ScopeDigest:  ScopeDigest(scope),
		RunID:        run.ID,
		Counts:       &selection.Counts,
	}
	if err := writeMeta(dir, meta); err != nil {
		fail(err.Error())
		return Meta{}, err
	}

	emit, closeLog := func(executor.Event) {}, func() {}
	if g.Log != nil {
		emit, closeLog = g.Log(run.ID)
	}
	defer closeLog()
	modelName := ""
	observe := func(ev executor.Event) {
		if modelName == "" {
			modelName = executor.SessionModel(ev)
		}
		emit(ev)
	}

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	settle := func() string { return "" }
	if g.Track != nil {
		settle = g.Track(run.ID, cancel)
	}
	if g.Timeout > 0 {
		var tcancel context.CancelFunc
		ctx, tcancel = context.WithTimeout(ctx, g.Timeout)
		defer tcancel()
	}

	started := time.Now()
	var res executor.Result
	var runErr error
	if g.Admit != nil {
		var release func()
		release, runErr = g.Admit(ctx)
		if runErr == nil {
			defer release()
		}
	}
	if runErr == nil {
		body, bodyErr := skills.Body(skills.Report)
		if bodyErr != nil {
			runErr = fmt.Errorf("读取报告体例：%w", bodyErr)
		} else {
			res, runErr = g.Exec.Run(ctx, executor.Request{
				Prompt:  body + "\n\n" + BuildPrompt(selection.Counts, scope),
				WorkDir: dir,
				Node:    run.Node,
				Purpose: "report",
			}, observe)
		}
	}

	now := time.Now()
	if cause := settle(); cause != "" {
		_, _ = g.Store.UpdateRun(run.ID, func(r *model.Run) {
			r.Status = model.RunCanceled
			r.CancelCause = cause
			r.StartedAt = started
			r.EndedAt = &now
			r.ExitReason = "项目停止：报告生成被取消"
			r.Events = res.Events
			r.Tokens = res.Tokens
			r.StopReason = res.StopReason
			r.Model, r.SessionModel = modelName, modelName
			r.Usage = executor.UsageOf(res)
		})
		return Meta{}, fmt.Errorf("报告生成已取消（%s）", cause)
	}

	status := model.RunDone
	reason := ""
	if runErr != nil || res.ExitCode != 0 || res.IsError || res.StopReason == "error" || ctx.Err() != nil {
		status = model.RunFailed
		reason = strings.TrimSpace(res.Output)
		if runErr != nil {
			reason = runErr.Error()
		}
	}
	recordRun := func(status, reason string) {
		_, _ = g.Store.UpdateRun(run.ID, func(r *model.Run) {
			r.Status = status
			r.StartedAt = started
			r.EndedAt = &now
			r.Events = res.Events
			r.ExitReason = reason
			r.Tokens = res.Tokens
			r.StopReason = res.StopReason
			r.Model, r.SessionModel = modelName, modelName
			r.Usage = executor.UsageOf(res)
		})
	}

	if status == model.RunFailed {
		recordRun(status, reason)
		return Meta{}, fmt.Errorf("报告生成未成功结束：%s", reason)
	}
	findings, findingsErr := readFindings(dir)
	checks := validateFindings(dir, db, findings, findingsErr)
	meta.Findings = len(findings)
	meta.Checks = checks
	meta.FinishedAt = &now
	meta.Status = StatusReady
	for _, c := range checks {
		if !c.OK {
			meta.Status = StatusIncomplete
			break
		}
	}
	if err := writeChecks(dir, checks); err != nil {
		recordRun(model.RunFailed, err.Error())
		return meta, err
	}
	delivery, err := DeliveryDigest(dir)
	if err != nil {
		recordRun(model.RunFailed, err.Error())
		return meta, err
	}
	meta.DeliveryDigest = delivery
	if err := writeMeta(dir, meta); err != nil {
		recordRun(model.RunFailed, err.Error())
		return meta, err
	}
	finished = true
	recordRun(model.RunDone, "")
	return meta, nil
}

func (g *Generator) copyEvidence(dir string, db store.DB, facts []model.Fact) (map[string][]string, error) {
	byID := make(map[string]model.Evidence, len(db.Evidence))
	for _, e := range db.Evidence {
		byID[e.ID] = e
	}
	out := make(map[string][]string, len(facts))
	var missing, noDigest, conflicts []string
	for _, f := range facts {
		for _, eid := range f.EvidenceIDs {
			e, ok := byID[eid]
			if !ok {
				missing = append(missing, eid+"（图谱里没有这一行）")
				continue
			}
			name := eid + "-" + evidenceCopyName(e)
			dst := filepath.Join(dir, EvidenceDir, name)
			if err := evidence.CopyTo(g.CaseRoot, e, dst); err != nil {
				switch {
				case errors.Is(err, evidence.ErrDigestMismatch):
					conflicts = append(conflicts, eid+"（"+e.URI+"）")
				case errors.Is(err, evidence.ErrNoDigest):
					noDigest = append(noDigest, e.URI+"（证据 "+eid+"；事实 "+f.ID+"；没有登记摘要）")
				case errors.Is(err, evidence.ErrMissing), errors.Is(err, evidence.ErrOutside):
					missing = append(missing, e.URI+"（事实 "+f.ID+"）")
				default:
					missing = append(missing, e.URI+"（复制失败："+err.Error()+"）")
				}
				continue
			}
			out[f.ID] = append(out[f.ID], EvidenceDir+"/"+name)
		}
	}
	if len(conflicts) > 0 {
		return nil, digestConflictError(conflicts)
	}
	if len(noDigest) > 0 {
		return nil, evidenceInputError(missing, noDigest)
	}
	if len(missing) > 0 {
		return nil, missingEvidenceError(missing)
	}
	return out, nil
}

func evidenceCopyName(e model.Evidence) string {
	for _, candidate := range []string{e.Name, e.SourceURI, e.URI} {
		candidate = strings.TrimSpace(candidate)
		if candidate == "" {
			continue
		}
		base := filepath.Base(filepath.FromSlash(candidate))
		if base != "" && base != "." && base != string(filepath.Separator) {
			return base
		}
	}
	return "evidence"
}

type ScopeState struct {
	ScopeDigest         string `json:"scope_digest,omitempty"`
	TaskRevision        uint64 `json:"task_revision,omitempty"`
	ConstraintsRevision uint64 `json:"constraints_revision,omitempty"`
	TaskDigest          string `json:"task_digest,omitempty"`
	ConstraintsDigest   string `json:"constraints_digest,omitempty"`
}

func ScopeStateOf(db store.DB, scope string) ScopeState {
	state := ScopeState{ScopeDigest: ScopeDigest(scope)}
	for _, d := range db.Documents {
		switch d.Kind {
		case store.DocumentTask:
			state.TaskRevision = d.Revision
			state.TaskDigest = ScopeDigest(d.Text)
		case store.DocumentConstraints:
			state.ConstraintsRevision = d.Revision
			state.ConstraintsDigest = ScopeDigest(d.Text)
		}
	}
	return state
}

type snapshot struct {
	Scope      string          `json:"scope,omitempty"`
	ScopeMeta  *ScopeState     `json:"scope_meta,omitempty"`
	Facts      []factView      `json:"facts"`
	BasisFacts []factView      `json:"basis_facts,omitempty"`
	Clues      []factView      `json:"clues,omitempty"`
	Goals      []model.Goal    `json:"goals"`
	Counts     *MaterialCounts `json:"counts,omitempty"`
	Gaps       []MaterialGap   `json:"gaps,omitempty"`
}

type factView struct {
	ID                 string                               `json:"id"`
	Kind               string                               `json:"kind"`
	ClaimVersion       uint64                               `json:"claim_version"`
	ClaimHash          string                               `json:"claim_hash,omitempty"`
	Role               string                               `json:"role,omitempty"`
	State              string                               `json:"state,omitempty"`
	Code               string                               `json:"code,omitempty"`
	Reason             string                               `json:"reason,omitempty"`
	Gaps               []string                             `json:"gaps,omitempty"`
	ClaimForm          string                               `json:"claim_form,omitempty"`
	Title              string                               `json:"title"`
	Summary            string                               `json:"summary"`
	Doc                string                               `json:"doc,omitempty"`
	EntityRef          string                               `json:"entity_ref,omitempty"`
	AppliesTo          *model.FactScope                     `json:"applies_to,omitempty"`
	ObservedAt         *time.Time                           `json:"observed_at,omitempty"`
	EffectiveAt        *time.Time                           `json:"effective_at,omitempty"`
	Evidence           []string                             `json:"evidence"`
	EvidenceDigests    map[string]string                    `json:"evidence_digests,omitempty"`
	EvidenceConditions map[string]*model.EvidenceConditions `json:"evidence_conditions,omitempty"`
	Review             *ReviewRecord                        `json:"review,omitempty"`
	ReviewGap          string                               `json:"review_gap,omitempty"`
	Premises           []model.Premise                      `json:"premises,omitempty"`
	PremisesRecorded   bool                                 `json:"premises_recorded,omitempty"`
	Refs               []model.Ref                          `json:"refs,omitempty"`
}

func reviewsByFact(reviews []model.Review) map[string][]model.Review {
	out := make(map[string][]model.Review)
	for _, r := range reviews {
		out[r.FactID] = append(out[r.FactID], r)
	}
	return out
}

func viewOf(r model.Review) *ReviewRecord {
	by := "operator"
	if r.VerifierRun != "" {
		by = "verifier"
	}
	return &ReviewRecord{
		Verdict: r.Verdict, Notes: r.Notes, Diagnostic: r.Diagnostic, ClaimVersion: r.ClaimVersion,
		At: r.CreatedAt, By: by, VerifierRun: r.VerifierRun,
	}
}

func writeSnapshot(dir string, db store.DB, evidence map[string][]string, scope string) error {
	sel := selectLedger(db)
	return writeSnapshotSelection(dir, db, evidence, scope, ScopeStateOf(db, scope), &sel)
}

func writeSnapshotSelection(dir string, db store.DB, evidence map[string][]string, scope string, scopeState ScopeState, sel *Selection) error {
	reviews := reviewsByFact(db.Reviews)
	s := snapshot{Scope: scope, Goals: db.Goals}
	if scopeState.ScopeDigest == "" {
		scopeState.ScopeDigest = ScopeDigest(scope)
	}
	if scope != "" || scopeState.TaskRevision > 0 || scopeState.ConstraintsRevision > 0 ||
		scopeState.TaskDigest != "" || scopeState.ConstraintsDigest != "" {
		s.ScopeMeta = &scopeState
	}
	byEvidence := make(map[string]model.Evidence, len(db.Evidence))
	for _, e := range db.Evidence {
		byEvidence[e.ID] = e
	}
	for _, fa := range sel.All {
		f := fa.Fact
		if f.Withdrawn() {
			continue
		}
		switch {
		case model.ReportFindingKind(f.Kind):
			role := "clue"
			if fa.Assessment.FindingEligible() {
				role = "finding"
			}
			s.Facts = append(s.Facts, viewOfFact(fa, evidence, byEvidence, reviews, role))
		case fa.Assessment.ScopeMaterialEligible():
			s.BasisFacts = append(s.BasisFacts, viewOfFact(fa, evidence, byEvidence, reviews, "basis"))
		default:
			s.Clues = append(s.Clues, viewOfFact(fa, evidence, byEvidence, reviews, "clue"))
		}
	}
	counts := sel.Counts
	s.Counts = &counts
	s.Gaps = sel.Gaps()
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, Snapshot), b, 0o644)
}

func viewOfFact(fa FactAssessment, evidence map[string][]string, byEvidence map[string]model.Evidence, reviews map[string][]model.Review, role string) factView {
	f := fa.Fact
	v := factView{
		ID: f.ID, ClaimVersion: f.ClaimVersion, ClaimHash: f.ClaimHash, ClaimForm: f.ClaimForm,
		Kind: f.Kind, Title: f.Title, Summary: f.Summary,
		Doc: f.Doc, EntityRef: f.EntityRef, AppliesTo: f.AppliesTo, ObservedAt: f.ObservedAt,
		EffectiveAt: f.EffectiveAt, Evidence: evidence[f.ID], Refs: f.Refs,
		Premises: f.Premises, PremisesRecorded: f.PremisesRecorded, Role: role,
	}
	if role == "clue" {
		v.State = string(fa.Assessment.Report.State)
		v.Code = fa.Assessment.Report.Code
		v.Reason = fa.Assessment.Report.Reason
		v.Gaps = fa.Assessment.Gaps
	}
	copied := make(map[string]bool, len(evidence[f.ID]))
	for _, p := range evidence[f.ID] {
		copied[p] = true
	}
	for _, eid := range f.EvidenceIDs {
		e, ok := byEvidence[eid]
		if !ok {
			continue
		}
		rel := EvidenceDir + "/" + eid + "-" + evidenceCopyName(e)
		if !copied[rel] {
			continue
		}
		if e.Conditions != nil {
			if v.EvidenceConditions == nil {
				v.EvidenceConditions = map[string]*model.EvidenceConditions{}
			}
			v.EvidenceConditions[rel] = e.Conditions
		}
		if e.Digest != "" {
			if v.EvidenceDigests == nil {
				v.EvidenceDigests = map[string]string{}
			}
			v.EvidenceDigests[rel] = e.Digest
		}
	}
	if r, ok := model.LatestReviewForClaim(f, reviews[f.ID]); ok {
		v.Review = viewOf(r)
	} else if attempt, ok := model.LatestAttemptForClaim(f, reviews[f.ID]); ok {
		why := strings.TrimSpace(attempt.Diagnostic)
		if why == "" {
			why = "未记录失败原因"
		}
		v.ReviewGap = "当前断言没有有效核验记录；最近一次复核尝试未交卷：" + why
	} else if len(reviews[f.ID]) > 0 {
		v.ReviewGap = "当前断言没有有效核验记录；已有记录针对更早的断言版本，不能当作当前断言的核验"
	} else {
		v.ReviewGap = "当前断言没有核验记录（未记录）"
	}
	return v
}

func writeMeta(dir string, m Meta) error {
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, MetaFile), b, 0o644)
}

func writeChecks(dir string, checks []Check) error {
	b, err := json.MarshalIndent(checks, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, ChecksFile), b, 0o644)
}

func SafePath(dir, rel string) (string, bool) {
	return safeJoin(dir, rel)
}

const (
	EvidenceMissing        = "missing"
	EvidenceDigestMismatch = "digest_mismatch"
	EvidenceUnreadable     = "unreadable"
	EvidenceNoLedgerRow    = "no_ledger_row"
	EvidenceNoDigest       = "no_digest"
)

type EvidenceIssue struct {
	Evidence string   `json:"evidence,omitempty"`
	URI      string   `json:"uri,omitempty"`
	FactIDs  []string `json:"fact_ids,omitempty"`
	Kind     string   `json:"kind"`
	Detail   string   `json:"detail,omitempty"`
}

func EvidenceIssues(caseRoot string, db store.DB) (missing, conflicts []EvidenceIssue) {
	var required []model.Fact
	for _, f := range db.Facts {
		if !f.Withdrawn() && model.ReviewableKind(f.Kind) {
			required = append(required, f)
		}
	}
	return evidenceIssuesFor(caseRoot, db, required)
}

func evidenceIssuesFor(caseRoot string, db store.DB, facts []model.Fact) (missing, conflicts []EvidenceIssue) {
	return evidenceIssuesForVerify(caseRoot, db, facts, nil)
}

func evidenceIssuesForVerify(caseRoot string, db store.DB, facts []model.Fact, verify func(model.Evidence) error) (missing, conflicts []EvidenceIssue) {
	facts = append([]model.Fact(nil), facts...)
	sort.SliceStable(facts, func(i, j int) bool { return facts[i].ID < facts[j].ID })
	byID := make(map[string]model.Evidence, len(db.Evidence))
	for _, e := range db.Evidence {
		byID[e.ID] = e
	}
	missingAt := map[string]int{}
	conflictAt := map[string]int{}
	for _, f := range facts {
		for _, eid := range f.EvidenceIDs {
			e, ok := byID[eid]
			if !ok {
				if at, seen := missingAt[eid]; seen {
					missing[at].FactIDs = appendUnique(missing[at].FactIDs, f.ID)
				} else {
					missingAt[eid] = len(missing)
					missing = append(missing, EvidenceIssue{
						Evidence: eid, FactIDs: []string{f.ID}, Kind: EvidenceNoLedgerRow,
						Detail: "图谱里没有这一行",
					})
				}
				continue
			}
			var err error
			if verify != nil {
				err = verify(e)
			} else {
				err = evidence.Verify(caseRoot, e)
			}
			switch {
			case err == nil:
			case errors.Is(err, evidence.ErrDigestMismatch):
				if at, seen := conflictAt[eid]; seen {
					conflicts[at].FactIDs = appendUnique(conflicts[at].FactIDs, f.ID)
				} else {
					conflictAt[eid] = len(conflicts)
					conflicts = append(conflicts, EvidenceIssue{
						Evidence: eid, URI: e.URI, FactIDs: []string{f.ID}, Kind: EvidenceDigestMismatch,
						Detail: "保全副本已被改动",
					})
				}
			case errors.Is(err, evidence.ErrNoDigest):
				if at, seen := missingAt[eid]; seen {
					missing[at].FactIDs = appendUnique(missing[at].FactIDs, f.ID)
				} else {
					missingAt[eid] = len(missing)
					missing = append(missing, EvidenceIssue{
						Evidence: eid, URI: e.URI, FactIDs: []string{f.ID}, Kind: EvidenceNoDigest,
						Detail: "没有登记摘要",
					})
				}
			case errors.Is(err, evidence.ErrMissing), errors.Is(err, evidence.ErrOutside):
				if at, seen := missingAt[eid]; seen {
					missing[at].FactIDs = appendUnique(missing[at].FactIDs, f.ID)
				} else {
					missingAt[eid] = len(missing)
					missing = append(missing, EvidenceIssue{
						Evidence: eid, URI: e.URI, FactIDs: []string{f.ID}, Kind: EvidenceMissing,
						Detail: "原件不在",
					})
				}
			default:
				if at, seen := missingAt[eid]; seen {
					missing[at].FactIDs = appendUnique(missing[at].FactIDs, f.ID)
				} else {
					missingAt[eid] = len(missing)
					missing = append(missing, EvidenceIssue{
						Evidence: eid, URI: e.URI, FactIDs: []string{f.ID}, Kind: EvidenceUnreadable,
						Detail: err.Error(),
					})
				}
			}
		}
	}
	return missing, conflicts
}

func appendUnique(values []string, add string) []string {
	for _, v := range values {
		if v == add {
			return values
		}
	}
	return append(values, add)
}

func evidenceProblemText(i EvidenceIssue) string {
	facts := strings.Join(i.FactIDs, "、")
	switch i.Kind {
	case EvidenceNoLedgerRow:
		return i.Evidence + "（图谱里没有这一行；事实 " + facts + "）"
	case EvidenceDigestMismatch:
		return i.Evidence + "（" + i.URI + "；事实 " + facts + "）"
	case EvidenceNoDigest:
		return i.URI + "（证据 " + i.Evidence + "；事实 " + facts + "；没有登记摘要）"
	case EvidenceUnreadable:
		return i.URI + "（事实 " + facts + "；无法读取：" + i.Detail + "）"
	default:
		if i.URI == "" {
			return i.Evidence + "（事实 " + facts + "）"
		}
		return i.URI + "（事实 " + facts + "）"
	}
}

func (g *Generator) Preflight() error {
	if g.Busy() {
		return fmt.Errorf("已有报告在生成中")
	}
	return g.preflight()
}

func (g *Generator) preflight() error {
	db := g.Store.Snapshot()
	return Collect(g.CaseRoot, db).Err()
}

func evidenceInputIssuesError(issues []EvidenceIssue) error {
	var missing, noDigest []EvidenceIssue
	for _, issue := range issues {
		if issue.Kind == EvidenceNoDigest {
			noDigest = append(noDigest, issue)
			continue
		}
		missing = append(missing, issue)
	}
	return evidenceInputError(issueTexts(missing), issueTexts(noDigest))
}

func evidenceInputError(missing, noDigest []string) error {
	switch {
	case len(noDigest) == 0:
		return missingEvidenceError(missing)
	case len(missing) == 0:
		return fmt.Errorf("证据没有登记摘要，报告不能出：%s；请为这些证据重新登记原件摘要，或撤回对应事实后再出报告",
			strings.Join(noDigest, "；"))
	default:
		return fmt.Errorf("证据不完整，报告不能出：缺原件：%s；没有登记摘要：%s；缺原件的补回文件，缺摘要的重新登记原件摘要，或撤回对应事实后再出报告",
			strings.Join(missing, "；"), strings.Join(noDigest, "；"))
	}
}

func issueTexts(issues []EvidenceIssue) []string {
	out := make([]string, 0, len(issues))
	for _, i := range issues {
		out = append(out, evidenceProblemText(i))
	}
	return out
}

func missingEvidenceError(missing []string) error {
	return fmt.Errorf("证据原件不在，报告不能出：%s；补回文件，或撤回对应事实后再出报告",
		strings.Join(missing, "；"))
}

func digestConflictError(conflicts []string) error {
	return fmt.Errorf("%w，报告不能出：%s；保全副本已被改动，需从备份恢复该原件（不要用工作路径的新内容顶替），或撤回对应事实后再出报告",
		evidence.ErrDigestMismatch, strings.Join(conflicts, "；"))
}

func ReadMeta(dir string) (Meta, error) {
	m, err := readMetaRaw(dir)
	if err != nil {
		return Meta{}, err
	}
	if m.Status == StatusReady && (m.DeliveryDigest == "" || m.ScopeDigest == "" || m.SourceDigest == "") {
		m.Status = StatusIncomplete
		m.Checks = append(m.Checks, Check{Rule: "delivery_integrity", OK: false, Detail: "缺少账本、范围或交付文件摘要，无法核对报告完整性"})
	} else if m.DeliveryDigest != "" {
		got, err := DeliveryDigest(dir)
		if err != nil || got != m.DeliveryDigest {
			m.Status = StatusIncomplete
			detail := "报告生成后交付文件被改动：index.md、findings.json、snapshot.json、checks.json 或证据副本与生成时不一致"
			if err != nil {
				detail = "无法复核报告交付文件：" + err.Error()
			}
			m.Checks = append(m.Checks, Check{Rule: "delivery_integrity", OK: false, Detail: detail})
		}
	}
	return m, nil
}

func readMetaRaw(dir string) (Meta, error) {
	b, err := os.ReadFile(filepath.Join(dir, MetaFile))
	if err != nil {
		return Meta{}, err
	}
	var m Meta
	if err := json.Unmarshal(b, &m); err != nil {
		return Meta{}, err
	}
	return m, nil
}

func List(caseRoot string) []Meta {
	return listMetas(caseRoot, ReadMeta)
}

func ListRaw(caseRoot string) []Meta {
	return listMetas(caseRoot, readMetaRaw)
}

func listMetas(caseRoot string, read func(string) (Meta, error)) []Meta {
	root := filepath.Join(caseRoot, Dir)
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	out := make([]Meta, 0, len(entries))
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		if m, err := read(filepath.Join(root, e.Name())); err == nil {
			out = append(out, m)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	return out
}
