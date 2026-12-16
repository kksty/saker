// Package report builds the customer-facing artifact.
//
// The report is a directory, not a rendered string. A report run writes index.md
// (prose) and findings.json (machine-readable rows); Go validates evidence
// integrity and refuses to call the result ready when it fails. Nothing here
// formats prose — that is the whole point of the split:排版交给模型，规则留给代码.
package report

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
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

// Layout inside <caseRoot>/reports/<id>/.
const (
	Dir         = "reports"
	MetaFile    = "report.json"
	Snapshot    = "snapshot.json"
	IndexFile   = "index.md"
	Findings    = "findings.json"
	ChecksFile  = "checks.json"
	EvidenceDir = "evidence"
)

// Report states. incomplete is not an error: it means "not deliverable yet".
const (
	StatusDraft      = "draft"
	StatusReady      = "ready"
	StatusIncomplete = "incomplete"
	StatusStale      = "stale"
)

// Finding is one report entry. Its primary citation uses the original fields
// so reports written before grouping still decode.
type Finding struct {
	Fact string `json:"fact"`
	// FactClaimVersion is the claim version the row was written against. It
	// makes a report citation a (fact id, assertion version) pair: a later
	// correction does not silently turn an old report into coverage of the new
	// claim. Rows written before this field are version-unknown, never assumed
	// current.
	FactClaimVersion uint64   `json:"fact_claim_version,omitempty"`
	Title            string   `json:"title"`
	Description      string   `json:"description"`
	Reproduction     string   `json:"reproduction"`
	Evidence         []string `json:"evidence"`
	// Review is the review record for the current assertion, copied from the
	// snapshot. Older reports carry a different row shape (a report-side verdict
	// and grade); those keys are ignored on read, and the new fields render with
	// fallbacks.
	Review *ReviewRecord `json:"review,omitempty"`
	// Merged lists additional assertions summarized by this finding.
	Merged []FindingCitation `json:"merged,omitempty"`
}

type FindingCitation struct {
	Fact             string        `json:"fact"`
	FactClaimVersion uint64        `json:"fact_claim_version,omitempty"`
	Evidence         []string      `json:"evidence"`
	Review           *ReviewRecord `json:"review,omitempty"`
}

// Citations includes the primary assertion used by existing reports.
func (f Finding) Citations() []FindingCitation {
	return append([]FindingCitation{{
		Fact: f.Fact, FactClaimVersion: f.FactClaimVersion, Evidence: f.Evidence, Review: f.Review,
	}}, f.Merged...)
}

// ReviewRecord is one review of the assertion a finding row describes. It is a
// record about a claim, not a state of the fact or of the report: "who looked,
// when, at which assertion version, with what verdict and notes". The report
// copies it; it never re-judges the conclusion.
//
// The snapshot only copies judgment records: a review attempt that produced no
// verdict (model.ReviewKindAttempt) is summarized in factView.ReviewGap, never
// turned into a verdict here. Diagnostic is the platform's own text about the
// review (e.g. an integrity stop); it is copied as-is and kept out of Notes so
// a reader cannot quote a system diagnosis as the reviewer's reason.
type ReviewRecord struct {
	Verdict      string    `json:"verdict"` // pass|needs_evidence|reject
	Notes        string    `json:"notes,omitempty"`
	Diagnostic   string    `json:"diagnostic,omitempty"`
	ClaimVersion uint64    `json:"claim_version"`
	At           time.Time `json:"at"`
	// By names the actor: "verifier" for a verifier run, otherwise the operator.
	By          string `json:"by,omitempty"`
	VerifierRun string `json:"verifier_run,omitempty"`
}

// Check is one invariant, verified or not.
type Check struct {
	Rule   string `json:"rule"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail,omitempty"`
}

// Meta is report.json: the index a reader (or the UI) can trust without
// parsing prose.
type Meta struct {
	ID           string     `json:"id"`
	Status       string     `json:"status"`
	CreatedAt    time.Time  `json:"created_at"`
	FinishedAt   *time.Time `json:"finished_at,omitempty"`
	SourceDigest string     `json:"source_digest"`
	ScopeDigest  string     `json:"scope_digest,omitempty"`
	Findings     int        `json:"findings"`
	RunID        string     `json:"run_id,omitempty"`
	Checks       []Check    `json:"checks,omitempty"`
}

// Generator owns one report run at a time.
type Generator struct {
	ScopeFor func() string
	Admit    func(context.Context) (func(), error)
	Store    *store.Store
	Exec     executor.Executor
	CaseRoot string
	Scope    string
	Timeout  time.Duration
	// Node is where the report is written; empty means the executor's default.
	Node string
	// NodeFor overrides Node at generation time. The report is a documentation
	// pass, so it follows the project's default node, which may change between
	// generations.
	NodeFor func() string
	// Track hands the live run to the control plane, which cancels it when the
	// project is paused or deleted. The returned func is called after the
	// executor settles and reports the structured cancel cause ("" when nobody
	// canceled it). Without this the run kept writing into a project that was
	// stopping, and its row said failed when the control plane stopped it.
	Track func(runID string, cancel context.CancelFunc) func() string
	// Log opens the run's event journal and returns its appender and closer. It
	// is optional: a generator without it still writes the report, it just keeps
	// no `runs/<id>.jsonl`. The control plane supplies it so the writing pass is
	// auditable from the console like any other run.
	Log func(runID string) (func(executor.Event), func())

	mu      sync.Mutex
	running bool
}

func (g *Generator) Busy() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.running
}

// ScopeDigest binds the report to the project documents supplied to its writer.
func ScopeDigest(scope string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(scope)))
}

func (g *Generator) scope() string {
	if g.ScopeFor != nil {
		return g.ScopeFor()
	}
	return g.Scope
}

// Dir returns the absolute directory of one report.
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

// Start reserves the generator and persists a run before returning its receipt.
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

	// Resolve the writing node first: a report whose node has vanished must fail
	// before this run leaves a run row or a directory behind.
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

	// The run row comes before the freeze because PreparePurposeInput validates
	// the run under the store lock and records the frozen instruction versions on
	// it. It is not a report yet: report.json — the file List() advertises — is
	// written only after the freeze succeeds.
	return g.Store.AddRun(model.Run{Node: nodeID, Purpose: "report"})
}

func (g *Generator) generate(ctx context.Context, run model.Run) (Meta, error) {
	fail := func(reason string) {
		now := time.Now()
		_, _ = g.Store.UpdateRun(run.ID, func(r *model.Run) {
			r.Status, r.ExitReason, r.EndedAt = model.RunFailed, reason, &now
		})
	}

	// ONE freeze for the whole report. Facts, evidence rows/bytes, goals, the
	// effective persistent instructions, the source digest and the validation
	// ledger all come from this single locked clone. Before this, Generate took
	// Snapshot() here and froze the instructions later, so a fact or instruction
	// written in between produced a report whose snapshot, source digest and
	// checks disagreed about the input the writer actually read.
	scope := g.scope()
	db, _, err := g.Store.PreparePurposeInput(run.ID)
	if err != nil {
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
	// A failed generation must not leave a directory behind: once report.json
	// exists, List() advertises a draft that never finishes and there is no API
	// to delete it. Only a completed (ready or incomplete) report is kept.
	finished := false
	defer func() {
		if !finished {
			_ = os.RemoveAll(dir)
		}
	}()

	facts := reportable(db.Facts)
	copied, err := g.copyEvidence(dir, db, facts)
	if err != nil {
		// Nothing was produced: do not leave an empty report directory behind
		// for List() to advertise. The run row is settled failed so the
		// generator does not keep looking like it is still writing.
		fail(err.Error())
		return Meta{}, err
	}
	if err := writeSnapshot(dir, db, copied, scope, nil); err != nil {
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
	}
	if err := writeMeta(dir, meta); err != nil {
		fail(err.Error())
		return Meta{}, err
	}

	// Journal the writing pass: the run row already counted its events, but with
	// no `runs/<id>.jsonl` the console showed "no log for run" and the execution
	// review was empty on the most expensive step of delivery.
	emit, closeLog := func(executor.Event) {}, func() {}
	if g.Log != nil {
		emit, closeLog = g.Log(run.ID)
	}
	defer closeLog()
	// The harness reports the model it resolved in session_started. A purpose run
	// requests no saved profile (Request.Profile is empty, so the host's default
	// answers), and the generator cannot know which saved entry that was. Record
	// only what is observed; an invented Profile/ResolvedProfile/Provider would
	// be a binding claim the generator cannot make.
	modelName := ""
	observe := func(ev executor.Event) {
		if modelName == "" {
			modelName = executor.SessionModel(ev)
		}
		emit(ev)
	}

	// The project may stop this run while it is writing (pause/delete). The
	// registry gives the control plane the cancel func; settle reports the
	// structured cause back so the row settles as canceled, not failed.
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
				Prompt:  body + "\n\n" + BuildPrompt(len(facts), scope),
				WorkDir: dir,
				Node:    run.Node,
				Purpose: "report",
			}, observe)
		}
	}

	now := time.Now()
	if cause := settle(); cause != "" {
		// A canceled generation produced nothing: the deferred cleanup removes
		// the half-written report directory and no validation runs on a
		// deliverable that was never written.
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
			// The writing pass costs tokens like any other run; leaving them out
			// hides the most expensive step of delivery. Unknown usage stays
			// unknown (Known=false), never a fabricated zero.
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
	if err := writeMeta(dir, meta); err != nil {
		recordRun(model.RunFailed, err.Error())
		return meta, err
	}
	finished = true
	recordRun(model.RunDone, "")
	return meta, nil
}

// reportable selects the facts that can appear as findings: conclusions, not
// observations. host/service/note/loot stay in the ledger. Withdrawal is the only
// state a fact records, and a withdrawn fact is kept for audit but never reported.
func reportable(facts []model.Fact) []model.Fact {
	out := make([]model.Fact, 0, len(facts))
	for _, f := range facts {
		switch f.Kind {
		case "vuln", "cred":
			if !f.Withdrawn() {
				out = append(out, f)
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// copyEvidence puts every referenced artifact inside the report so it can be
// handed over as one folder. Returns fact id -> report-relative evidence paths.
//
// A missing original is a hard failure, not a thinner report. The whole promise
// of the deliverable is "every conclusion opens its proof"; quietly copying what
// is left would produce a report that looks complete and is not. The operator's
// way out is to restore the file or to withdraw the fact.
//
// A digest conflict is its own failure, reported separately: the original is
// present but its bytes are not the admitted proof (the preserved copy was
// altered). Copying them would turn tampering into a deliverable, so the report
// refuses and names the evidence id/file.
func (g *Generator) copyEvidence(dir string, db store.DB, facts []model.Fact) (map[string][]string, error) {
	byID := make(map[string]model.Evidence, len(db.Evidence))
	for _, e := range db.Evidence {
		byID[e.ID] = e
	}
	out := make(map[string][]string, len(facts))
	var missing, conflicts []string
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
	if len(missing) > 0 {
		return nil, missingEvidenceError(missing)
	}
	return out, nil
}

// evidenceCopyName picks the human-facing filename inside the report. URI is the
// immutable object's address now (<sha256>), so it must not become the file name
// shown to a client; the admitted source name is the useful one. All candidates
// are reduced to a base name because the report serves this directory over HTTP.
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

// snapshot is the input the report run reads. It is written by the control
// plane, never by the model: the model may describe the ledger, not extend it.
type snapshot struct {
	Scope string `json:"scope,omitempty"`
	// Instructions is the effective persistent constraint set this run obeyed
	// (the same rows whose versions the run row froze and whose text the prompt
	// carried). A report is only answerable if a later reader can tell what it
	// was told it may not do; the prose prompt is not a durable record.
	Instructions []instructionView `json:"instructions,omitempty"`
	Facts        []factView        `json:"facts"`
	Goals        []model.Goal      `json:"goals"`
}

// instructionView is one persistent instruction as the report run received it:
// identity, frozen version, scope and text. The version is what an auditor
// compares against the run row; the text is what the writer actually read.
type instructionView struct {
	ID       string `json:"id"`
	Version  uint64 `json:"version"`
	IntentID string `json:"intent_id,omitempty"`
	Text     string `json:"text"`
}

type factView struct {
	ID   string `json:"id"`
	Kind string `json:"kind"`
	// ClaimVersion is the assertion the report writer saw. The finding row must
	// copy it so the citation stays bound to the content it described.
	ClaimVersion uint64 `json:"claim_version"`
	// ClaimForm is the declared reach of the assertion (observation,
	// generalization, hypothesis). The snapshot states what was declared; a
	// legacy row without the field stays empty.
	ClaimForm string `json:"claim_form,omitempty"`
	Title     string `json:"title"`
	Summary   string `json:"summary"`
	Doc       string `json:"doc,omitempty"`
	EntityRef string `json:"entity_ref,omitempty"`
	// AppliesTo/ObservedAt are the claim's tested scope and when it was seen.
	// A report that drops them turns "this identity, this request, this time"
	// into an unattributed statement about the asset.
	AppliesTo  *model.FactScope `json:"applies_to,omitempty"`
	ObservedAt *time.Time       `json:"observed_at,omitempty"`
	// EffectiveAt is the document-declared effective time, kept separate from
	// when the writer observed it and when the ledger recorded it.
	EffectiveAt *time.Time `json:"effective_at,omitempty"`
	Evidence    []string   `json:"evidence"`
	// EvidenceDigests records the SHA-256 of every frozen original behind the
	// copied evidence path. The validator re-hashes the report's copy against
	// it, so "same path, same length, altered bytes" is caught at delivery
	// instead of after handover. Reports written before this field say the copy
	// cannot be confirmed (the digest is missing), not that it matched.
	EvidenceDigests map[string]string `json:"evidence_digests,omitempty"`
	// EvidenceConditions maps each copied evidence path to the recorded
	// condition vector (auth/principal/request). It is the same vector the
	// evidence row carries; the writer states what was recorded and says
	// "无记录" when the vector is absent.
	EvidenceConditions map[string]*model.EvidenceConditions `json:"evidence_conditions,omitempty"`
	// Review is the newest judgment record bound to the current assertion. The
	// report attaches it as-is; it is not a ledger state. A review attempt that
	// delivered no verdict is never placed here.
	Review *ReviewRecord `json:"review,omitempty"`
	// ReviewGap explains why there is no Review: the last review attempt on this
	// assertion produced no usable verdict, or no judgment was ever recorded for
	// it. Set only together with an absent Review, so a writer cannot read
	// "absence" as "passed" or silently turn an attempt into a conclusion.
	ReviewGap string `json:"review_gap,omitempty"`
	// Refs are citations the ledger could not turn into bytes — a url, an
	// artifact id, or a file the run named that is gone. They cannot be
	// evidence, but the writer must not silently drop them: "we saw it at this
	// URL, we can no longer replay it" is information the client is entitled to.
	Refs []model.Ref `json:"refs,omitempty"`
}

func reviewsByFact(reviews []model.Review) map[string][]model.Review {
	out := make(map[string][]model.Review)
	for _, r := range reviews {
		out[r.FactID] = append(out[r.FactID], r)
	}
	return out
}

// viewOf narrows a ledger review into the record a report carries. The actor is
// derived from the record itself: a verifier run is named as such, anything else
// is the operator. Only judgment records reach here (LatestReviewForClaim skips
// ReviewKindAttempt); the platform's Diagnostic is copied separately so it never
// reads as the reviewer's notes.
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

func writeSnapshot(dir string, db store.DB, evidence map[string][]string, scope string, instructions []model.Instruction) error {
	reviews := reviewsByFact(db.Reviews)
	s := snapshot{Scope: scope, Goals: db.Goals}
	for _, in := range instructions {
		s.Instructions = append(s.Instructions, instructionView{
			ID: in.ID, Version: in.Version, IntentID: in.IntentID, Text: in.Text,
		})
	}
	byEvidence := make(map[string]model.Evidence, len(db.Evidence))
	for _, e := range db.Evidence {
		byEvidence[e.ID] = e
	}
	for _, f := range reportable(db.Facts) {
		v := factView{
			ID: f.ID, ClaimVersion: f.ClaimVersion, ClaimForm: f.ClaimForm, Kind: f.Kind, Title: f.Title, Summary: f.Summary,
			Doc: f.Doc, EntityRef: f.EntityRef, AppliesTo: f.AppliesTo, ObservedAt: f.ObservedAt,
			EffectiveAt: f.EffectiveAt,
			Evidence:    evidence[f.ID], Refs: f.Refs,
		}
		// Only the copies the generator actually wrote are describable here; a
		// missing original already failed generation, so an expected path that is
		// absent means it was never copied (legacy callers pass an empty map).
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
			// The digest is what lets a later validator tell "the copy is the
			// frozen original" from "same path, same length, different bytes".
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
			// There is review history, but none of it is a judgment: state the
			// gap instead of letting the writer read "no review" as no problem.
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
		s.Facts = append(s.Facts, v)
	}
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, Snapshot), b, 0o644)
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

// SafePath resolves a report-relative path and refuses anything outside dir.
// The report directory is served over HTTP, so containment is not optional.
func SafePath(dir, rel string) (string, bool) {
	return safeJoin(dir, rel)
}

// Evidence issue kinds. The API shows them as machine codes; the generator's
// own error strings use the same classification so the preflight shown before
// generation and the refusal during generation cannot disagree.
const (
	EvidenceMissing        = "missing"         // the file (or its ledger row) is not there
	EvidenceDigestMismatch = "digest_mismatch" // the bytes are not the admitted proof
	EvidenceUnreadable     = "unreadable"      // the file exists but cannot be read
	EvidenceNoLedgerRow    = "no_ledger_row"   // an evidence id with no ledger row
)

// EvidenceIssue is one reason a report could not carry a cited proof. FactIDs
// names every conclusion that rests on the broken evidence, so the operator can
// fix or withdraw the right facts without reading the report writer's log.
type EvidenceIssue struct {
	Evidence string   `json:"evidence,omitempty"`
	URI      string   `json:"uri,omitempty"`
	FactIDs  []string `json:"fact_ids,omitempty"`
	Kind     string   `json:"kind"`
	Detail   string   `json:"detail,omitempty"`
}

// EvidenceIssues lists the evidence originals a report would cite but cannot
// trust: files that are gone, files whose bytes no longer match the digest the
// ledger recorded, and ids with no ledger row. The two operator problems are
// kept apart — restore the file vs. the preserved proof was altered — because
// the way out is different.
//
// One evidence id is one issue even when several conclusions cite it: the facts
// are attached to that issue instead of repeating the same broken path.
func EvidenceIssues(caseRoot string, db store.DB) (missing, conflicts []EvidenceIssue) {
	byID := make(map[string]model.Evidence, len(db.Evidence))
	for _, e := range db.Evidence {
		byID[e.ID] = e
	}
	missingAt := map[string]int{}
	conflictAt := map[string]int{}
	for _, f := range reportable(db.Facts) {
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
			err := evidence.Verify(caseRoot, e)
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

// evidenceProblemText is the human sentence both the preflight and the copy path
// use for one structured issue.
func evidenceProblemText(i EvidenceIssue) string {
	facts := strings.Join(i.FactIDs, "、")
	switch i.Kind {
	case EvidenceNoLedgerRow:
		return i.Evidence + "（图谱里没有这一行；事实 " + facts + "）"
	case EvidenceDigestMismatch:
		return i.Evidence + "（" + i.URI + "；事实 " + facts + "）"
	case EvidenceUnreadable:
		return i.URI + "（事实 " + facts + "；无法读取：" + i.Detail + "）"
	default:
		if i.URI == "" {
			return i.Evidence + "（事实 " + facts + "）"
		}
		return i.URI + "（事实 " + facts + "）"
	}
}

// Preflight answers whether a report could be generated at all, without
// spending a model run. The API uses it to fail fast with a useful message.
func (g *Generator) Preflight() error {
	if g.Busy() {
		return fmt.Errorf("已有报告在生成中")
	}
	return g.preflight()
}

func (g *Generator) preflight() error {
	db := g.Store.Snapshot()
	facts := reportable(db.Facts)
	if len(facts) == 0 {
		return fmt.Errorf("还没有可写进报告的结论（vuln / cred）")
	}
	// Checked here, synchronously, so the operator sees it as a 409 instead of
	// a line in the server log while the request returns 202.
	missing, conflicts := EvidenceIssues(g.CaseRoot, db)
	if len(conflicts) > 0 {
		return digestConflictError(issueTexts(conflicts))
	}
	if len(missing) > 0 {
		return missingEvidenceError(issueTexts(missing))
	}
	return nil
}

func issueTexts(issues []EvidenceIssue) []string {
	out := make([]string, 0, len(issues))
	for _, i := range issues {
		out = append(out, evidenceProblemText(i))
	}
	return out
}

// missingEvidenceError is the one sentence both the preflight and the copy path
// say, so the operator gets the same two ways out wherever they hit it.
func missingEvidenceError(missing []string) error {
	return fmt.Errorf("证据原件不在，报告不能出：%s；补回文件，或撤回对应事实后再出报告",
		strings.Join(missing, "；"))
}

// digestConflictError refuses a report whose cited bytes no longer hash to the
// ledger's digest. It names the evidence id and address, and it does not offer
// "restore the working file" as the way out: the preserved proof itself is what
// changed, so the operator must restore the original bytes (or withdraw the fact).
func digestConflictError(conflicts []string) error {
	return fmt.Errorf("%w，报告不能出：%s；保全副本已被改动，需从备份恢复该原件（不要用工作路径的新内容顶替），或撤回对应事实后再出报告",
		evidence.ErrDigestMismatch, strings.Join(conflicts, "；"))
}

// ReadMeta loads one report's index from disk. The directory is the record;
// there is no reports table to drift away from it.
func ReadMeta(dir string) (Meta, error) {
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

// List returns every report under the case root, newest first.
func List(caseRoot string) []Meta {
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
		if m, err := ReadMeta(filepath.Join(root, e.Name())); err == nil {
			out = append(out, m)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	return out
}
