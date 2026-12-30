package ledger

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

type ApplyResult struct {
	FactID     string
	PlaybookID string
	Created    bool
	Changed    bool
	Warnings   []string
}

func ApplyDeclaration(st *store.Store, intentID, runID string, df DeclaredFact, evidenceIDs []string) (ApplyResult, error) {
	return applyDeclaration(st, intentID, runID, df, evidenceIDs, nil, nil)
}

func ApplyDeclarationOwned(st *store.Store, intentID, runID string, generation int, df DeclaredFact, evidenceIDs []string) (ApplyResult, error) {
	return applyDeclaration(st, intentID, runID, df, evidenceIDs, &store.RunWriteGuard{
		IntentID: intentID, RunID: runID, Generation: generation,
	}, nil)
}

func ApplyDeclarationBatch(st *store.Store, intentID, runID string, df DeclaredFact, evidenceIDs []string, batch *PremiseBatch) (ApplyResult, error) {
	return applyDeclaration(st, intentID, runID, df, evidenceIDs, nil, batch)
}

func applyDeclaration(st *store.Store, intentID, runID string, df DeclaredFact, evidenceIDs []string, guard *store.RunWriteGuard, batch *PremiseBatch) (ApplyResult, error) {
	if st == nil {
		return ApplyResult{}, fmt.Errorf("ledger: apply declaration without a store")
	}
	if guard != nil && !st.RunOwns(*guard) {
		return ApplyResult{}, store.ErrRunNotCurrent
	}
	if len(df.Premises) > 0 {
		df.PremisesSet = true
	}
	if df.PremisesSet {
		normalized, reason := model.NormalizePremises(df.Premises)
		if reason != "" {
			return ApplyResult{}, fmt.Errorf("%w：%s", ErrInvalidDeclaration, reason)
		}
		df.Premises = normalized
	}
	summary := strings.TrimSpace(df.Summary)
	declaredBy := strings.TrimSpace(df.DeclaredByRun)
	if declaredBy == "" {
		if run, ok := st.GetRun(runID); ok && run.DeclarationStart != nil && df.Offset >= *run.DeclarationStart {
			declaredBy = runID
		}
	}

	existing, found := st.FindDeclaration(intentID, df.SourceRef, df.DeclarationID)
	if found {
		next := declarationUpdate(existing, df, declaredBy, summary, evidenceIDs)
		if sameDeclarationFields(existing, next) {
			return ApplyResult{FactID: existing.ID, Warnings: unchangedPremiseWarnings(st, existing, df)}, nil
		}
	}
	var premiseWarnings []string
	if df.PremisesSet {
		var err error
		premiseWarnings, err = validatePremiseRefs(st, df, existing, found, batch)
		if err != nil {
			return ApplyResult{}, err
		}
	}
	if !found {
		fact := model.Fact{
			DeclarationID:       df.DeclarationID,
			ObservedAt:          cloneTime(df.ObservedAt),
			EffectiveAt:         cloneTime(df.EffectiveAt),
			ExecutionContextRef: df.ExecutionContextRef,
			EntityRef:           df.EntityRef,
			AppliesTo:           cloneScope(df.AppliesTo),
			IntentID:            intentID,
			SourceRunID:         declaredBy,
			DeclarationRef:      df.Location,
			Kind:                df.Kind,
			Title:               df.Title,
			Summary:             summary,
			Doc:                 df.Doc,
			DeclaredConfidence:  df.Confidence,
			ClaimForm:           df.ClaimForm,
			Severity:            df.Severity,
			SeverityBasis:       df.SeverityBasis,
			Proof:               df.Proof,
			Tags:                cloneList(df.Tags),
			SourceRef:           df.SourceRef,
			Origin:              model.OriginDeclared,
			EvidenceIDs:         cloneList(evidenceIDs),
			PendingEvidence:     pendingEvidence(evidenceIDs, df.Evidence, nil),
			Refs:                cloneList(df.Refs),
			Invocation:          cloneInvocation(df.Invocation),
			Premises:            cloneList(df.Premises),
			PremisesRecorded:    df.PremisesSet,
		}
		var f model.Fact
		var err error
		if guard != nil {
			f, err = st.AddFactIfRunCurrent(*guard, fact)
		} else {
			f, err = st.AddFact(fact)
		}
		if err != nil {
			return ApplyResult{}, err
		}
		st.NoteRunFact(declaredBy, f.CreatedAt)
		return ApplyResult{FactID: f.ID, Created: true, Changed: true, Warnings: premiseWarnings}, nil
	}

	next := declarationUpdate(existing, df, declaredBy, summary, evidenceIDs)
	if sameDeclarationFields(existing, next) {
		return ApplyResult{FactID: existing.ID, Warnings: premiseWarnings}, nil
	}
	update := func(f *model.Fact) {
		f.SourceRunID = next.SourceRunID
		f.DeclarationRef = next.DeclarationRef
		f.DeclarationID, f.ObservedAt, f.EffectiveAt, f.ExecutionContextRef = next.DeclarationID, next.ObservedAt, next.EffectiveAt, next.ExecutionContextRef
		f.Kind = next.Kind
		f.Title = next.Title
		f.EntityRef = next.EntityRef
		f.AppliesTo = next.AppliesTo
		f.Summary = next.Summary
		f.Doc = next.Doc
		f.DeclaredConfidence = next.DeclaredConfidence
		f.ConfidenceSource = next.ConfidenceSource
		f.ClaimForm = next.ClaimForm
		f.Severity = next.Severity
		f.SeverityBasis = next.SeverityBasis
		f.Proof = next.Proof
		f.ProofSource = next.ProofSource
		f.Tags = next.Tags
		f.SourceRef = next.SourceRef
		f.Origin = next.Origin
		if evidenceIDs != nil {
			f.EvidenceIDs = next.EvidenceIDs
		}
		f.PendingEvidence = next.PendingEvidence
		f.Refs = next.Refs
		f.Invocation = next.Invocation
		f.Premises = next.Premises
		f.PremisesRecorded = next.PremisesRecorded
	}
	var err error
	if guard != nil {
		_, err = st.UpdateFactIfRunCurrent(existing.ID, *guard, update)
	} else {
		_, err = st.UpdateFact(existing.ID, update)
	}
	if err != nil {
		return ApplyResult{}, err
	}
	st.NoteRunFact(declaredBy, time.Now())
	return ApplyResult{FactID: existing.ID, Changed: true, Warnings: premiseWarnings}, nil
}

func declarationUpdate(existing model.Fact, df DeclaredFact, declaredBy, summary string, evidenceIDs []string) model.Fact {
	next := existing
	next.Kind = df.Kind
	next.Title = df.Title
	if declaredBy != "" || existing.DeclarationRef != df.Location || existing.Doc != df.Doc || existing.Summary != summary {
		next.SourceRunID = declaredBy
	}
	next.DeclarationRef = df.Location
	next.DeclarationID = df.DeclarationID
	if df.ObservedAt != nil {
		next.ObservedAt = cloneTime(df.ObservedAt)
	}
	if df.EffectiveAt != nil {
		next.EffectiveAt = cloneTime(df.EffectiveAt)
	}
	next.ExecutionContextRef = df.ExecutionContextRef
	next.EntityRef = df.EntityRef
	next.AppliesTo = cloneScope(df.AppliesTo)
	next.Summary = summary
	next.Doc = df.Doc
	if df.Confidence != "" {
		next.DeclaredConfidence = df.Confidence
		next.ConfidenceSource = model.ValueSourceDeclared
	}
	if df.ClaimForm != "" {
		next.ClaimForm = df.ClaimForm
	}
	if df.severitySet || df.Severity != "" {
		next.Severity = df.Severity
	}
	if df.severityBasisSet || df.SeverityBasis != "" {
		next.SeverityBasis = df.SeverityBasis
	}
	if df.Proof != "" {
		next.Proof = df.Proof
		next.ProofSource = model.ValueSourceDeclared
	}
	if next.DeclaredConfidence == "" {
		next.ConfidenceSource = ""
	}
	if next.Proof == "" {
		next.ProofSource = ""
	}
	next.Tags = cloneList(df.Tags)
	next.SourceRef = existing.SourceRef
	if df.SourceRef != "" {
		next.SourceRef = df.SourceRef
	}
	next.Origin = model.OriginDeclared
	if evidenceIDs != nil {
		next.EvidenceIDs = cloneList(evidenceIDs)
	}
	next.PendingEvidence = pendingEvidence(evidenceIDs, df.Evidence, existing.PendingEvidence)
	next.Refs = mergeRefs(existing.Refs, df.Refs)
	if df.Invocation != nil {
		next.Invocation = cloneInvocation(df.Invocation)
	}
	if df.PremisesSet {
		next.Premises = cloneList(df.Premises)
		next.PremisesRecorded = true
	}
	return next
}

func pendingEvidence(evidenceIDs, declared, existing []string) []string {
	if evidenceIDs == nil {
		if len(declared) > 0 {
			return cloneList(declared)
		}
		return cloneList(existing)
	}
	if len(evidenceIDs) < len(declared) {
		return cloneList(declared)
	}
	return nil
}

func sameDeclarationFields(a, b model.Fact) bool {
	if a.SourceRunID != b.SourceRunID || a.DeclarationRef != b.DeclarationRef ||
		a.DeclarationID != b.DeclarationID || a.ExecutionContextRef != b.ExecutionContextRef ||
		a.Kind != b.Kind || a.Title != b.Title ||
		a.EntityRef != b.EntityRef || !sameScope(a.AppliesTo, b.AppliesTo) ||
		a.Summary != b.Summary || a.Doc != b.Doc ||
		a.DeclaredConfidence != b.DeclaredConfidence || a.ConfidenceSource != b.ConfidenceSource ||
		a.ClaimForm != b.ClaimForm ||
		a.Severity != b.Severity ||
		a.SeverityBasis != b.SeverityBasis ||
		a.Proof != b.Proof || a.ProofSource != b.ProofSource || a.SourceRef != b.SourceRef ||
		a.Origin != b.Origin {
		return false
	}
	if (a.ObservedAt == nil) != (b.ObservedAt == nil) {
		return false
	}
	if a.ObservedAt != nil && !a.ObservedAt.Equal(*b.ObservedAt) {
		return false
	}
	if (a.EffectiveAt == nil) != (b.EffectiveAt == nil) {
		return false
	}
	if a.EffectiveAt != nil && !a.EffectiveAt.Equal(*b.EffectiveAt) {
		return false
	}
	if a.PremisesRecorded != b.PremisesRecorded || !samePremises(a.Premises, b.Premises) {
		return false
	}
	return slices.Equal(a.Tags, b.Tags) && slices.Equal(a.EvidenceIDs, b.EvidenceIDs) &&
		slices.Equal(a.PendingEvidence, b.PendingEvidence) && slices.Equal(a.Refs, b.Refs) &&
		sameInvocation(a.Invocation, b.Invocation)
}

func samePremises(a, b []model.Premise) bool {
	return model.SamePremises(model.CanonicalPremises(a), model.CanonicalPremises(b))
}

func sameInvocation(a, b *model.DeclarationInvocation) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

func cloneScope(in *model.FactScope) *model.FactScope {
	if in == nil {
		return nil
	}
	value := *in
	return &value
}

func sameScope(a, b *model.FactScope) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

func cloneInvocation(in *model.DeclarationInvocation) *model.DeclarationInvocation {
	if in == nil {
		return nil
	}
	value := *in
	return &value
}

func cloneList[T any](in []T) []T {
	if len(in) == 0 {
		return nil
	}
	return slices.Clone(in)
}

func mergeRefs(existing, incoming []model.Ref) []model.Ref {
	if len(existing) == 0 {
		return cloneList(incoming)
	}
	out := make([]model.Ref, 0, len(existing)+len(incoming))
	seen := make(map[model.Ref]bool, len(existing)+len(incoming))
	for _, ref := range append(cloneList(incoming), existing...) {
		if seen[ref] {
			continue
		}
		seen[ref] = true
		out = append(out, ref)
	}
	return out
}

func cloneTime(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	v := *t
	return &v
}
