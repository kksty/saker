package ledger

import (
	"path/filepath"
	"testing"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

func openApplyLedger(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func applyRun(t *testing.T, st *store.Store, start int64) model.Run {
	t.Helper()
	r, err := st.AddRun(model.Run{IntentID: "in_1", Node: "local", DeclarationStart: &start})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func applyLine(id, summary string, offset int64) DeclaredFact {
	return DeclaredFact{
		DeclarationID: id,
		Offset:        offset,
		Location:      ".saker/facts.jsonl#bytes=0-10",
		Kind:          "vuln",
		Title:         "同一观察",
		Summary:       summary,
		Confidence:    "observed",
		Proof:         "dynamic",
	}
}

func TestApplyDeclarationCreatesByWriterIdentity(t *testing.T) {
	st := openApplyLedger(t)
	run := applyRun(t, st, 0)

	res, err := ApplyDeclaration(st, "in_1", run.ID, applyLine("obs-1", "第一次", 0), nil)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Created || !res.Changed || res.FactID == "" {
		t.Fatalf("result = %+v, want created+changed", res)
	}
	f, ok := st.FactByID(res.FactID)
	if !ok {
		t.Fatal("fact not stored")
	}
	if f.DeclarationID != "obs-1" || f.Summary != "第一次" || f.Origin != model.OriginDeclared || f.SourceRunID != run.ID {
		t.Fatalf("stored fact = %+v", f)
	}
	if f.ClaimVersion != 1 || f.Withdrawn() {
		t.Fatalf("new fact version/state = v%d withdrawn=%v", f.ClaimVersion, f.Withdrawn())
	}
	if f.DeclaredConfidence != "observed" {
		t.Fatalf("input confidence did not map to the declared base: %q", f.DeclaredConfidence)
	}
}

func TestApplyDeclarationMapsInputConfidenceToTheDeclaredBase(t *testing.T) {
	st := openApplyLedger(t)
	run := applyRun(t, st, 0)
	cases := []struct{ in, want string }{
		{"", ""},
		{"observed", "observed"},
		{"inferred", "inferred"},
	}
	for _, tc := range cases {
		line := applyLine("obs-"+tc.in, "base "+tc.in, 0)
		line.Confidence = tc.in
		res, err := ApplyDeclaration(st, "in_1", run.ID, line, nil)
		if err != nil {
			t.Fatal(err)
		}
		f, ok := st.FactByID(res.FactID)
		if !ok {
			t.Fatalf("%q: fact not stored", tc.in)
		}
		if f.DeclaredConfidence != tc.want {
			t.Fatalf("input %q stored base %q, want %q", tc.in, f.DeclaredConfidence, tc.want)
		}
	}

	moved := applyLine("obs-base", "same wording", 0)
	moved.Confidence = "observed"
	first, err := ApplyDeclaration(st, "in_1", run.ID, moved, nil)
	if err != nil {
		t.Fatal(err)
	}
	before, _ := st.FactByID(first.FactID)
	moved.Confidence = "inferred"
	second, err := ApplyDeclaration(st, "in_1", run.ID, moved, nil)
	if err != nil {
		t.Fatal(err)
	}
	after, _ := st.FactByID(second.FactID)
	if second.FactID != first.FactID || !second.Changed {
		t.Fatalf("base correction did not continue the row: %+v", second)
	}
	if after.DeclaredConfidence != "inferred" || after.ClaimVersion != before.ClaimVersion+1 {
		t.Fatalf("a changed base did not start a new assertion: base %q v%d → v%d", after.DeclaredConfidence, before.ClaimVersion, after.ClaimVersion)
	}
}

func TestApplyDeclarationIdenticalRereadIsANoOp(t *testing.T) {
	st := openApplyLedger(t)
	run := applyRun(t, st, 0)
	line := applyLine("obs-1", "第一次", 0)
	first, err := ApplyDeclaration(st, "in_1", run.ID, line, nil)
	if err != nil {
		t.Fatal(err)
	}
	again, err := ApplyDeclaration(st, "in_1", run.ID, line, []string{})
	if err != nil {
		t.Fatal(err)
	}
	if again.FactID != first.FactID || again.Created || again.Changed {
		t.Fatalf("duplicate read = %+v, want no-op on %s", again, first.FactID)
	}
	f, _ := st.FactByID(first.FactID)
	if f.ClaimVersion != 1 {
		t.Fatalf("duplicate read bumped the claim version to v%d", f.ClaimVersion)
	}
	if facts := st.ListFacts("in_1", 0); len(facts) != 1 {
		t.Fatalf("duplicate read added a row: %+v", facts)
	}
}

func TestApplyDeclarationCorrectsTheSameRow(t *testing.T) {
	st := openApplyLedger(t)
	run := applyRun(t, st, 0)
	first, err := ApplyDeclaration(st, "in_1", run.ID, applyLine("obs-1", "第一次", 0), nil)
	if err != nil {
		t.Fatal(err)
	}
	corrected := applyLine("obs-1", "更正后的结论", 0)
	corrected.Kind = "cred"
	corrected.Title = "改了显示名"
	res, err := ApplyDeclaration(st, "in_1", run.ID, corrected, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.FactID != first.FactID || res.Created || !res.Changed {
		t.Fatalf("correction = %+v, want update of %s", res, first.FactID)
	}
	f, _ := st.FactByID(first.FactID)
	if f.Summary != "更正后的结论" || f.ClaimVersion != 2 {
		t.Fatalf("corrected fact = %+v (version %d)", f, f.ClaimVersion)
	}
	if facts := st.ListFacts("in_1", 0); len(facts) != 1 {
		t.Fatalf("correction added a second row: %+v", facts)
	}
}

func TestApplyDeclarationLiveKeepsPreservedEvidence(t *testing.T) {
	st := openApplyLedger(t)
	run := applyRun(t, st, 0)
	settled, err := ApplyDeclaration(st, "in_1", run.ID, applyLine("obs-1", "第一次", 0), []string{"e_preserved"})
	if err != nil {
		t.Fatal(err)
	}
	live, err := ApplyDeclaration(st, "in_1", run.ID, applyLine("obs-1", "运行中更正", 0), nil)
	if err != nil {
		t.Fatal(err)
	}
	f, _ := st.FactByID(settled.FactID)
	if live.FactID != settled.FactID || !live.Changed {
		t.Fatalf("live correction = %+v", live)
	}
	if f.Summary != "运行中更正" || f.ClaimVersion != 2 {
		t.Fatalf("live correction content/version = %+v v%d", f, f.ClaimVersion)
	}
	if len(f.EvidenceIDs) != 1 || f.EvidenceIDs[0] != "e_preserved" {
		t.Fatalf("live correction cleared preserved evidence: %v", f.EvidenceIDs)
	}

	finished, err := ApplyDeclaration(st, "in_1", run.ID, applyLine("obs-1", "运行中更正", 0), []string{"e_preserved"})
	if err != nil {
		t.Fatal(err)
	}
	if finished.FactID != settled.FactID || finished.Created {
		t.Fatalf("finish created a second row: %+v", finished)
	}
	f, _ = st.FactByID(settled.FactID)
	if f.Summary != "运行中更正" || len(f.EvidenceIDs) != 1 || f.EvidenceIDs[0] != "e_preserved" {
		t.Fatalf("finish lost live content or evidence: %+v", f)
	}
}

func TestApplyDeclarationKeepsSourceRunWhenTheLineIsUnchanged(t *testing.T) {
	st := openApplyLedger(t)
	owner := applyRun(t, st, 0)
	line := applyLine("obs-1", "第一次", 0)
	if _, err := ApplyDeclaration(st, "in_1", owner.ID, line, nil); err != nil {
		t.Fatal(err)
	}
	later := applyRun(t, st, 100)
	res, err := ApplyDeclaration(st, "in_1", later.ID, line, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.Changed {
		t.Fatalf("re-read with an unchanged line reported a change: %+v", res)
	}
	f, _ := st.FactByID(res.FactID)
	if f.SourceRunID != owner.ID {
		t.Fatalf("source run = %q, want the original owner %q", f.SourceRunID, owner.ID)
	}
}

func TestApplyDeclarationKeepsSourceRefWhenLaterLineOmitsIt(t *testing.T) {
	st := openApplyLedger(t)
	run := applyRun(t, st, 0)
	first := applyLine("obs-ref", "第一次", 0)
	first.SourceRef = "report:r1#f1"
	created, err := ApplyDeclaration(st, "in_1", run.ID, first, nil)
	if err != nil {
		t.Fatal(err)
	}

	second := applyLine("obs-ref", "更正后的结论", 0)
	res, err := ApplyDeclaration(st, "in_1", run.ID, second, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.FactID != created.FactID || res.Created || !res.Changed {
		t.Fatalf("omitted source_ref = %+v, want in-place correction of %s", res, created.FactID)
	}
	f, _ := st.FactByID(created.FactID)
	if f.SourceRef != "report:r1#f1" {
		t.Fatalf("source_ref erased by omission: %q", f.SourceRef)
	}
	if f.Summary != "更正后的结论" || f.ClaimVersion != 2 {
		t.Fatalf("corrected fact = %+v v%d", f, f.ClaimVersion)
	}
	if facts := st.ListFacts("in_1", 0); len(facts) != 1 {
		t.Fatalf("omitted source_ref added a row: %+v", facts)
	}
}

func TestDeclarationSeveritySurvivesOmission(t *testing.T) {
	existing := model.Fact{
		Kind: "vuln", Title: "同一观察", Severity: model.SeverityHigh,
		DeclarationID: "d_1", Origin: model.OriginDeclared,
	}
	omitted := applyLine("d_1", existing.Summary, 0)
	next := declarationUpdate(existing, omitted, "", existing.Summary, nil)
	if next.Severity != model.SeverityHigh {
		t.Fatalf("omission cleared the grade: %q", next.Severity)
	}
	declared := omitted
	declared.Severity = model.SeverityCritical
	next = declarationUpdate(existing, declared, "", existing.Summary, nil)
	if next.Severity != model.SeverityCritical {
		t.Fatalf("declared grade not applied: %q", next.Severity)
	}
	if sameDeclarationFields(existing, next) {
		t.Fatal("a grade change must not look like a duplicate read")
	}
}

func TestApplyDeclarationLiveEvidenceIsPendingUntilSettlement(t *testing.T) {
	st := openApplyLedger(t)
	run := applyRun(t, st, 0)
	line := applyLine("obs-ev", "带证据的观察", 0)
	line.Evidence = []string{"raw/E1.txt"}

	res, err := ApplyDeclaration(st, "in_1", run.ID, line, nil)
	if err != nil {
		t.Fatal(err)
	}
	f, ok := st.FactByID(res.FactID)
	if !ok {
		t.Fatal("fact not stored")
	}
	if len(f.EvidenceIDs) != 0 {
		t.Fatalf("live declaration registered evidence %v; only settlement may", f.EvidenceIDs)
	}
	if len(f.PendingEvidence) != 1 || f.PendingEvidence[0] != "raw/E1.txt" {
		t.Fatalf("pending = %v, want the declared path", f.PendingEvidence)
	}
	if f.ClaimVersion != 1 {
		t.Fatalf("claim version = %d, want 1: declaring evidence is not a new assertion", f.ClaimVersion)
	}

	if _, err := ApplyDeclaration(st, "in_1", run.ID, line, []string{"e_1"}); err != nil {
		t.Fatal(err)
	}
	settled, ok := st.FactByID(res.FactID)
	if !ok {
		t.Fatal("fact vanished")
	}
	if len(settled.EvidenceIDs) != 1 || settled.EvidenceIDs[0] != "e_1" {
		t.Fatalf("settled evidence = %v, want [e_1]", settled.EvidenceIDs)
	}
	if len(settled.PendingEvidence) != 0 {
		t.Fatalf("pending = %v after settlement, want empty", settled.PendingEvidence)
	}
	if settled.ClaimVersion != 2 {
		t.Fatalf("claim version = %d after evidence attached, want 2", settled.ClaimVersion)
	}
}

func TestApplyDeclarationKeepsDroppedPendingEvidence(t *testing.T) {
	st := openApplyLedger(t)
	run := applyRun(t, st, 0)
	line := applyLine("obs-drop", "部分保全", 0)
	line.Evidence = []string{"raw/E1.txt", "raw/E2.txt"}

	res, err := ApplyDeclaration(st, "in_1", run.ID, line, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ApplyDeclaration(st, "in_1", run.ID, line, []string{"e_1"}); err != nil {
		t.Fatal(err)
	}
	f, ok := st.FactByID(res.FactID)
	if !ok {
		t.Fatal("fact not stored")
	}
	if len(f.EvidenceIDs) != 1 || f.EvidenceIDs[0] != "e_1" {
		t.Fatalf("evidence = %v, want the one preserved id", f.EvidenceIDs)
	}
	if len(f.PendingEvidence) != 2 {
		t.Fatalf("pending = %v, want the declared paths kept when a path was dropped", f.PendingEvidence)
	}

	if _, err := ApplyDeclaration(st, "in_1", run.ID, line, []string{"e_1", "e_2"}); err != nil {
		t.Fatal(err)
	}
	full, _ := st.FactByID(res.FactID)
	if len(full.PendingEvidence) != 0 {
		t.Fatalf("pending = %v after every path resolved, want empty", full.PendingEvidence)
	}
}

func TestApplyDeclarationSummaryCorrectionKeepsPendingEvidence(t *testing.T) {
	st := openApplyLedger(t)
	run := applyRun(t, st, 0)
	line := applyLine("obs-keep", "原标题", 0)
	line.Evidence = []string{"raw/E1.txt", "raw/E2.txt"}
	res, err := ApplyDeclaration(st, "in_1", run.ID, line, nil)
	if err != nil {
		t.Fatal(err)
	}
	again := applyLine("obs-keep", "更正后的摘要", 0)
	if _, err := ApplyDeclaration(st, "in_1", run.ID, again, nil); err != nil {
		t.Fatal(err)
	}
	f, ok := st.FactByID(res.FactID)
	if !ok {
		t.Fatal("fact not stored")
	}
	if len(f.PendingEvidence) != 2 {
		t.Fatalf("pending = %v after a summary-only correction, want the declared paths kept", f.PendingEvidence)
	}
}

func TestApplyDeclarationSeverityBasisPersistsUpdatesAndSurvivesOmission(t *testing.T) {
	st := openApplyLedger(t)
	run := applyRun(t, st, 0)
	line := applyLine("obs-basis", "第一次", 0)
	line.SeverityBasis = "scanner: nuclei template #42"
	created, err := ApplyDeclaration(st, "in_1", run.ID, line, nil)
	if err != nil {
		t.Fatal(err)
	}
	f, ok := st.FactByID(created.FactID)
	if !ok {
		t.Fatal("fact not stored")
	}
	if f.SeverityBasis != line.SeverityBasis || f.Severity != "" {
		t.Fatalf("basis created severity=%q basis=%q, want ungraded with the declared basis", f.Severity, f.SeverityBasis)
	}
	if f.ClaimVersion != 1 {
		t.Fatalf("new fact version = %d, want 1", f.ClaimVersion)
	}

	again, err := ApplyDeclaration(st, "in_1", run.ID, line, nil)
	if err != nil {
		t.Fatal(err)
	}
	if again.Changed || again.FactID != created.FactID {
		t.Fatalf("identical basis reread = %+v, want a no-op", again)
	}

	omitted := applyLine("obs-basis", "更正后的摘要", 0)
	corrected, err := ApplyDeclaration(st, "in_1", run.ID, omitted, nil)
	if err != nil {
		t.Fatal(err)
	}
	f, _ = st.FactByID(created.FactID)
	if !corrected.Changed || f.SeverityBasis != line.SeverityBasis {
		t.Fatalf("omission cleared the basis: %+v basis=%q", corrected, f.SeverityBasis)
	}
	if f.ClaimVersion != 2 {
		t.Fatalf("summary correction version = %d, want 2", f.ClaimVersion)
	}

	replaced := applyLine("obs-basis", "更正后的摘要", 0)
	replaced.SeverityBasis = "verified impact: /api/orders exposed other users' rows"
	updated, err := ApplyDeclaration(st, "in_1", run.ID, replaced, nil)
	if err != nil {
		t.Fatal(err)
	}
	f, _ = st.FactByID(created.FactID)
	if !updated.Changed || f.SeverityBasis != replaced.SeverityBasis {
		t.Fatalf("nonempty basis did not replace: %+v basis=%q", updated, f.SeverityBasis)
	}
	if f.Severity != "" || f.ClaimVersion != 2 {
		t.Fatalf("basis-only update changed severity/claim: severity=%q version=%d", f.Severity, f.ClaimVersion)
	}
	if facts := st.ListFacts("in_1", 0); len(facts) != 1 {
		t.Fatalf("basis updates added a row: %+v", facts)
	}
}
