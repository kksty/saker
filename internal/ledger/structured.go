package ledger

// Structured declaration entry (docs/02 step 3).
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
)

// ErrInvalidDeclaration marks a declaration rejected by field rules, so the
// HTTP entry can answer 422 without matching error text. A store failure is not
// this error and stays a 500.
var ErrInvalidDeclaration = errors.New("结构化声明无效")

// StructuredPlaybookRefusal is the reason a playbook line is not accepted on the
// structured entry yet. Playbooks are project knowledge and still travel through
// the handoff file; mixing the two transports before the switch would give the
// same tactic two different settlement paths.
const StructuredPlaybookRefusal = "结构化声明暂只接受事实/线索；打法仍走 .saker/facts.jsonl"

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
		return warnings, fmt.Errorf("%w：%s", ErrInvalidDeclaration, StructuredPlaybookRefusal)
	}
	if df.Title == "" || !factKinds[df.Kind] {
		return warnings, fmt.Errorf("%w：kind/title 无效（kind=%q）", ErrInvalidDeclaration, df.Kind)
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
	if df.Confidence != "observed" && df.Confidence != "inferred" {
		df.Confidence = "observed"
	}
	df.Proof = strings.ToLower(strings.TrimSpace(df.Proof))
	if df.Proof != "static" {
		df.Proof = "dynamic"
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
	evidence, from, refs, evidenceWarnings, ok := resolveEvidenceRefs(casesRoot, workDir, df.Title, df.EvidenceRaw)
	warnings = append(warnings, evidenceWarnings...)
	if !ok {
		return warnings, fmt.Errorf("%w：证据列表无法解析，路径必须相对本轮 case 目录且落在项目 cases 目录内", ErrInvalidDeclaration)
	}
	df.Evidence, df.From, df.Refs = evidence, from, refs
	// The location is provenance for a ledger row, not a byte span. The
	// invocation on the fact carries the exact call identity.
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
	evidenceIDs := make([]string, 0, len(df.Evidence))
	for _, rel := range df.Evidence {
		id, addErr := g.addEvidenceFor(runID, intentID, caseRoot, workDir, rel, df.From[rel])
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
