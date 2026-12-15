package ledger

// Structured declaration entry.
//
// facts.jsonl remains the default channel until the switch is accepted. This
// path exists so a tool call can declare the same observation through an
// authenticated request whose run/session/turn/call identity came from the
// harness, not from model prose. The field rules must match the file channel:
// one normalization, two transports, so the ledger cannot tell them apart.

import (
	"errors"
	"fmt"
	"strings"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

// ErrInvalidDeclaration marks a declaration rejected by field rules, so the
// HTTP entry can answer 422 without matching error text. A store failure is not
// this error and stays a 500.
var ErrInvalidDeclaration = errors.New("结构化声明无效")

// NormalizeStructured applies the file channel's field rules to one structured
// declaration and resolves its evidence paths against the run's case directory.
// It returns the warnings that do not reject the declaration (an ignored grade,
// an unusable citation) and an error for a line that cannot be a fact at all.
func NormalizeStructured(df *DeclaredFact, casesRoot, workDir string) ([]string, error) {
	if df == nil {
		return nil, fmt.Errorf("%w：声明为空", ErrInvalidDeclaration)
	}
	var warnings []string
	df.Kind = strings.ToLower(strings.TrimSpace(df.Kind))
	df.Title = strings.TrimSpace(df.Title)
	df.SourceRef = strings.TrimSpace(df.SourceRef)
	df.DeclarationID = strings.TrimSpace(df.DeclarationID)
	df.ExecutionContextRef = strings.TrimSpace(df.ExecutionContextRef)
	if df.Kind == "playbook" {
		return normalizeStructuredPlaybook(df)
	}
	if df.Title == "" || !factKinds[df.Kind] {
		return warnings, fmt.Errorf("%w：kind/title 无效（kind=%q）", ErrInvalidDeclaration, df.Kind)
	}
	if scope, reason := model.NormalizeScope(df.AppliesTo); reason != "" {
		return warnings, fmt.Errorf("%w：%s", ErrInvalidDeclaration, reason)
	} else {
		df.AppliesTo = scope
	}
	// The form is normalized by the same helper as the file channel. An unknown
	// value rejects the declaration instead of being read as observation.
	if form, reason := model.NormalizeClaimForm(df.ClaimForm); reason != "" {
		return warnings, fmt.Errorf("%w：%s", ErrInvalidDeclaration, reason)
	} else {
		df.ClaimForm = form
	}
	if df.DeclarationID == "" && df.SourceRef == "" {
		return warnings, fmt.Errorf("%w：需要 declaration_id 或 source_ref，同一工具调用里的不同声明必须各有身份", ErrInvalidDeclaration)
	}
	if len(df.DeclarationID) > maxDeclarationID || len(df.ExecutionContextRef) > maxExecutionContextRef {
		return warnings, fmt.Errorf("%w：declaration_id 或 execution_context_ref 过长（上限 %d/%d 字符）",
			ErrInvalidDeclaration, maxDeclarationID, maxExecutionContextRef)
	}
	if len(df.FromFactIDs) > 0 {
		warnings = append(warnings, fmt.Sprintf(
			"事实「%s」的 from_fact_ids 已忽略：事实不记录引用，派生关系只由意图的 from_fact_ids 表达",
			clipRunes(df.Title, 80)))
		df.FromFactIDs = nil
	}
	// Empty means "not declared". An unknown value is reported and left empty;
	// it is never rewritten into observed/dynamic.
	rawConfidence := df.Confidence
	df.Confidence = strings.ToLower(strings.TrimSpace(rawConfidence))
	switch df.Confidence {
	case "", "observed", "inferred":
	default:
		df.Confidence = ""
		warnings = append(warnings, fmt.Sprintf(
			"事实「%s」的 confidence %q 不在 observed|inferred 内，已忽略该值，事实本身保留",
			clipRunes(df.Title, 80), clipRunes(rawConfidence, 40)))
	}
	rawProof := df.Proof
	df.Proof = strings.ToLower(strings.TrimSpace(rawProof))
	switch df.Proof {
	case "", "static", "dynamic":
	default:
		df.Proof = ""
		warnings = append(warnings, fmt.Sprintf(
			"事实「%s」的 proof %q 不在 dynamic|static 内，已忽略该值，事实本身保留",
			clipRunes(df.Title, 80), clipRunes(rawProof, 40)))
	}
	if raw := strings.TrimSpace(df.Severity); raw != "" {
		df.Severity = model.NormalizeSeverity(raw)
		if df.Severity == "" {
			warnings = append(warnings, fmt.Sprintf(
				"事实「%s」的 severity %q 不在 critical|high|medium|low 内，已忽略等级，事实本身保留",
				clipRunes(df.Title, 80), clipRunes(raw, 40)))
		}
	}
	if df.ObservedAt != nil && df.ObservedAt.IsZero() {
		df.ObservedAt = nil
	}
	if df.EffectiveAt != nil && df.EffectiveAt.IsZero() {
		df.EffectiveAt = nil
	}
	evidence, from, conditions, refs, evidenceWarnings, ok := resolveEvidenceRefs(casesRoot, workDir, df.Title, df.EvidenceRaw)
	warnings = append(warnings, evidenceWarnings...)
	if !ok {
		return warnings, fmt.Errorf("%w：证据列表无法解析，路径必须相对本轮 case 目录且落在项目 cases 目录内", ErrInvalidDeclaration)
	}
	df.Evidence, df.From, df.Conditions, df.Refs = evidence, from, conditions, refs
	// The location is provenance for a ledger row, not a byte span. The
	// invocation on the fact carries the exact call identity.
	identity := df.DeclarationID
	if identity == "" {
		identity = df.SourceRef
	}
	df.Location = fmt.Sprintf("structured#call=%s#decl=%s", clipRunes(callIdentity(df), 80), clipRunes(identity, 120))
	return warnings, nil
}

// normalizeStructuredPlaybook applies the playbook rules the file settlement
// uses: a tactic's When is its summary (clipped), its Doc is the procedure, and
// evidence/from-fact citations follow their own rules. A playbook carries no
// evidence, so a declared one is ignored with a warning instead of being
// silently preserved as if it proved something.
func normalizeStructuredPlaybook(df *DeclaredFact) ([]string, error) {
	var warnings []string
	df.Summary = strings.TrimSpace(df.Summary)
	df.Doc = strings.TrimSpace(df.Doc)
	if df.Title == "" {
		return warnings, fmt.Errorf("%w：playbook 需要 title", ErrInvalidDeclaration)
	}
	if len(df.EvidenceRaw) > 0 || len(df.Evidence) > 0 {
		warnings = append(warnings, fmt.Sprintf(
			"打法「%s」不登记证据，evidence 已忽略；要证明用途请更正该打法引用的来源事实", clipRunes(df.Title, 80)))
	}
	df.EvidenceRaw, df.Evidence, df.From, df.Refs = nil, nil, nil, nil
	df.Outcome = strings.ToLower(strings.TrimSpace(df.Outcome))
	if df.Outcome != model.PlaybookDeadEnd {
		df.Outcome = model.PlaybookSuccess
	}
	if err := store.ValidatePattern(df.Pattern); err != nil {
		return warnings, fmt.Errorf("%w：%v", ErrInvalidDeclaration, err)
	}
	identity := df.DeclarationID
	if identity == "" {
		identity = df.SourceRef
	}
	df.Location = fmt.Sprintf("structured#call=%s#decl=%s", clipRunes(callIdentity(df), 80), clipRunes(identity, 120))
	return warnings, nil
}

// callIdentity is the invocation's call id when present; Location stays
// readable even if a caller normalized without one (the API rejects that case).
func callIdentity(df *DeclaredFact) string {
	if df.Invocation != nil {
		return df.Invocation.CallID
	}
	return ""
}

// DeclareStructured normalizes, preserves the declared evidence that still
// exists, and commits the declaration in one ledger write. Evidence failures are
// returned as warnings and leave the declared paths in PendingEvidence, exactly
// like the file channel; they do not silently delete the claim.
func (g *Ingestor) DeclareStructured(runID, intentID, caseRoot, workDir string, df DeclaredFact) (ApplyResult, []string, []string, error) {
	if g == nil || g.Store == nil {
		return ApplyResult{}, nil, nil, fmt.Errorf("账本未就绪")
	}
	warnings, err := NormalizeStructured(&df, caseRoot, workDir)
	if err != nil {
		return ApplyResult{}, warnings, nil, err
	}
	if df.Kind == "playbook" {
		res, playbookWarnings, err := g.declareStructuredPlaybook(runID, intentID, df)
		return res, append(warnings, playbookWarnings...), nil, err
	}
	evidenceIDs := make([]string, 0, len(df.Evidence))
	for _, rel := range df.Evidence {
		id, addErr := g.addEvidenceFor(runID, intentID, caseRoot, workDir, rel, df.From[rel], df.Conditions[rel])
		if addErr != nil {
			warnings = append(warnings, fmt.Sprintf(
				"事实「%s」的证据「%s」无法登记：%v", clipRunes(df.Title, 80), clipRunes(rel, 120), addErr))
			continue
		}
		evidenceIDs = append(evidenceIDs, id)
	}
	res, err := ApplyDeclaration(g.Store, intentID, runID, df, evidenceIDs)
	if err != nil {
		return res, warnings, evidenceIDs, err
	}
	g.recordWarnings(runID, warnings)
	return res, warnings, evidenceIDs, nil
}

// declareStructuredPlaybook commits one tactic through the same row builder the
// file settlement uses. An unresolved source fact is a 422 instead of a silent
// skip: the writer is still in the loop and can correct the citation now.
func (g *Ingestor) declareStructuredPlaybook(runID, intentID string, df DeclaredFact) (ApplyResult, []string, error) {
	resolved, warnings, valid := resolvePlaybookSources(g.Store, intentID, df.Title, df.FromFactIDs)
	if !valid {
		return ApplyResult{}, warnings, fmt.Errorf("%w：打法的来源事实无法解析，未落库", ErrInvalidDeclaration)
	}
	pb, written, err := g.Store.UpsertPlaybook(playbookFromDeclaration(runID, intentID, df, resolved))
	if err != nil {
		return ApplyResult{}, warnings, err
	}
	// UpsertPlaybook reports "written" for both a new row and an updated one.
	// The entry's response reports "created" instead, so an identical repeat
	// reads as changed:false; a create stamps CreatedAt and UpdatedAt together,
	// an update only moves UpdatedAt.
	created := written && pb.CreatedAt.Equal(pb.UpdatedAt)
	knownFacts := model.FactIndex(g.Store.Snapshot().Facts)
	if !pb.Confirmed(knownFacts) {
		detail := pb.SourceProblem(knownFacts)
		if detail != "" {
			detail = "（" + detail + "）"
		}
		warnings = append(warnings, fmt.Sprintf(
			"打法「%s」已落库，但来源缺失或无证据%s，召回/派发按候选显示；核实来源后自动恢复确认",
			clipRunes(pb.Title, 80), detail))
	}
	g.recordWarnings(runID, warnings)
	return ApplyResult{PlaybookID: pb.ID, Created: created, Changed: created}, warnings, nil
}
