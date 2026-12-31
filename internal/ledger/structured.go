package ledger

import (
	"errors"
	"fmt"
	"strings"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

var ErrInvalidDeclaration = errors.New("结构化声明无效")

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
	if df.Title == "" || !declarationKind(df.Kind) {
		return warnings, fmt.Errorf("%w：kind/title 无效（kind=%q）", ErrInvalidDeclaration, df.Kind)
	}
	warnings = append(warnings, declarationLengthWarnings(*df)...)
	if scope, reason := model.NormalizeScope(df.AppliesTo); reason != "" {
		return warnings, fmt.Errorf("%w：%s", ErrInvalidDeclaration, reason)
	} else {
		df.AppliesTo = scope
	}
	if form, reason := model.NormalizeClaimForm(df.ClaimForm); reason != "" {
		return warnings, fmt.Errorf("%w：%s", ErrInvalidDeclaration, reason)
	} else {
		df.ClaimForm = form
	}
	shapeWarnings, shapeErr := model.ValidateFactShape(df.Kind, df.AppliesTo, df.Title)
	warnings = append(warnings, shapeWarnings...)
	if shapeErr != nil {
		return warnings, fmt.Errorf("%w：%s", ErrInvalidDeclaration, shapeErr.Error())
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
			"事实「%s」的 from_fact_ids 已忽略：事实的推导依据用 premises 显式声明（fact_id + claim_version），意图的 from_fact_ids 语义不变",
			clipRunes(df.Title, 80)))
		df.FromFactIDs = nil
	}
	if len(df.Premises) > 0 {
		df.PremisesSet = true
	}
	if df.PremisesSet {
		normalized, reason := model.NormalizePremises(df.Premises)
		if reason != "" {
			return warnings, fmt.Errorf("%w：%s", ErrInvalidDeclaration, reason)
		}
		df.Premises = normalized
	}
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
	rawSeverityField := df.Severity
	rawSeverity := strings.TrimSpace(rawSeverityField)
	df.Severity = model.NormalizeSeverity(rawSeverity)
	if rawSeverity != "" && df.Severity == "" {
		df.severitySet = false
		warnings = append(warnings, fmt.Sprintf(
			"事实「%s」的 severity %q 不在 critical|high|medium|low 内，已忽略等级，事实本身保留",
			clipRunes(df.Title, 80), clipRunes(rawSeverity, 40)))
	} else if rawSeverity == "" && rawSeverityField != "" {
		df.severitySet = false
	}
	rawBasis := df.SeverityBasis
	value, ok := model.NormalizeSeverityBasis(rawBasis)
	df.SeverityBasis = value
	if !ok {
		df.severityBasisSet = false
		warnings = append(warnings, fmt.Sprintf(
			"事实「%s」的 severity_basis 超过 %d 字，已忽略该说明，事实与等级本身保留",
			clipRunes(df.Title, 80), model.MaxSeverityBasisRunes))
	} else if strings.TrimSpace(rawBasis) == "" && rawBasis != "" {
		df.severityBasisSet = false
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
	identity := df.DeclarationID
	if identity == "" {
		identity = df.SourceRef
	}
	df.Location = fmt.Sprintf("structured#call=%s#decl=%s", clipRunes(callIdentity(df), 80), clipRunes(identity, 120))
	return warnings, nil
}

func normalizeStructuredPlaybook(df *DeclaredFact) ([]string, error) {
	var warnings []string
	df.Summary = strings.TrimSpace(df.Summary)
	df.Doc = strings.TrimSpace(df.Doc)
	if df.PremisesSet || len(df.Premises) > 0 {
		warnings = append(warnings, fmt.Sprintf(
			"打法「%s」不记录 premises，已忽略；打法来源用 from_fact_ids", clipRunes(df.Title, 80)))
		df.Premises, df.PremisesSet = nil, false
	}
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

func callIdentity(df *DeclaredFact) string {
	if df.Invocation != nil {
		return df.Invocation.CallID
	}
	return ""
}

func (g *Ingestor) DeclareStructured(runID, intentID, caseRoot, workDir string, df DeclaredFact) (ApplyResult, []string, []string, error) {
	return g.declareStructured(runID, intentID, caseRoot, workDir, df, nil)
}

func (g *Ingestor) DeclareStructuredOwned(runID, intentID string, generation int, caseRoot, workDir string, df DeclaredFact) (ApplyResult, []string, []string, error) {
	return g.declareStructured(runID, intentID, caseRoot, workDir, df, &store.RunWriteGuard{
		IntentID: intentID, RunID: runID, Generation: generation,
	})
}

func (g *Ingestor) declareStructured(runID, intentID, caseRoot, workDir string, df DeclaredFact, guard *store.RunWriteGuard) (ApplyResult, []string, []string, error) {
	if g == nil || g.Store == nil {
		return ApplyResult{}, nil, nil, fmt.Errorf("账本未就绪")
	}
	if guard != nil && !g.Store.RunOwns(*guard) {
		return ApplyResult{}, nil, nil, store.ErrRunNotCurrent
	}
	warnings, err := NormalizeStructured(&df, caseRoot, workDir)
	if err != nil {
		return ApplyResult{}, warnings, nil, err
	}
	if df.Kind == "playbook" {
		res, playbookWarnings, err := g.declareStructuredPlaybook(runID, intentID, df, guard)
		return res, append(warnings, playbookWarnings...), nil, err
	}
	var evidenceIDs []string
	if evidenceDeclared(df.EvidenceRaw) {
		evidenceIDs = make([]string, 0, len(df.Evidence))
		for _, rel := range df.Evidence {
			id, addErr := g.addEvidenceFor(runID, intentID, caseRoot, workDir, rel, df.From[rel], df.Conditions[rel], guard)
			if addErr != nil {
				warnings = append(warnings, fmt.Sprintf(
					"事实「%s」的证据「%s」无法登记：%v", clipRunes(df.Title, 80), clipRunes(rel, 120), addErr))
				continue
			}
			evidenceIDs = append(evidenceIDs, id)
		}
	}
	var res ApplyResult
	if guard != nil {
		res, err = ApplyDeclarationOwned(g.Store, intentID, runID, guard.Generation, df, evidenceIDs)
	} else {
		res, err = ApplyDeclaration(g.Store, intentID, runID, df, evidenceIDs)
	}
	if err != nil {
		return res, warnings, evidenceIDs, err
	}
	warnings = append(warnings, res.Warnings...)
	g.recordWarnings(runID, warnings)
	return res, warnings, evidenceIDs, nil
}

func (g *Ingestor) declareStructuredPlaybook(runID, intentID string, df DeclaredFact, guard *store.RunWriteGuard) (ApplyResult, []string, error) {
	resolved, warnings, valid := resolvePlaybookSources(g.Store, intentID, df.Title, df.FromFactIDs)
	if !valid {
		return ApplyResult{}, warnings, fmt.Errorf("%w：打法的来源事实无法解析，未落库", ErrInvalidDeclaration)
	}
	var (
		pb      model.Playbook
		receipt store.PlaybookWrite
		err     error
	)
	if guard != nil {
		pb, receipt, err = g.Store.UpsertPlaybookReceiptIfRunCurrent(playbookFromDeclaration(runID, intentID, df, resolved), *guard)
	} else {
		pb, receipt, err = g.Store.UpsertPlaybookReceipt(playbookFromDeclaration(runID, intentID, df, resolved))
	}
	if err != nil {
		return ApplyResult{}, warnings, err
	}
	created := receipt.Created
	knownFacts := model.FactIndex(g.Store.Snapshot().Facts)
	if warning := playbookSourceWarning(pb, knownFacts); warning != "" {
		warnings = append(warnings, warning)
	}
	g.recordWarnings(runID, warnings)
	return ApplyResult{PlaybookID: pb.ID, Created: created, Changed: created}, warnings, nil
}
