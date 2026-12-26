package ledger

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

func TestCorrectionUpdatesKindAndTitleWithClaimBinding(t *testing.T) {
	st := openApplyLedger(t)
	run := applyRun(t, st, 0)
	line := applyLine("obs-kind-title", "初稿", 0)
	line.Kind = "note"
	line.Title = "旧标题"
	first, err := ApplyDeclaration(st, "in_1", run.ID, line, nil)
	if err != nil {
		t.Fatal(err)
	}
	created, _ := st.FactByID(first.FactID)
	if _, err := st.ReviewFact(model.Review{
		FactID: first.FactID, Verdict: "pass", Notes: "初版依据", VerifierRun: "r_review",
	}); err != nil {
		t.Fatal(err)
	}
	_, recordBefore, _ := st.FactVersion(first.FactID)

	line.Title = "新标题"
	titled, err := ApplyDeclaration(st, "in_1", run.ID, line, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !titled.Changed || titled.Created || titled.FactID != first.FactID {
		t.Fatalf("title correction = %+v", titled)
	}
	afterTitle, _ := st.FactByID(first.FactID)
	_, recordAfterTitle, _ := st.FactVersion(first.FactID)
	if afterTitle.Title != "新标题" || afterTitle.Kind != "note" {
		t.Fatalf("title correction result = title %q kind %q", afterTitle.Title, afterTitle.Kind)
	}
	if afterTitle.ClaimVersion != created.ClaimVersion || afterTitle.ClaimHash != created.ClaimHash ||
		recordAfterTitle != recordBefore+1 {
		t.Fatalf("title-only correction moved the claim or not the record: v%d/%s record %d -> %d",
			afterTitle.ClaimVersion, afterTitle.ClaimHash[:8], recordBefore, recordAfterTitle)
	}
	if _, ok := model.CurrentProof(afterTitle, st.Reviews(first.FactID)); !ok {
		t.Fatal("title-only correction invalidated the current review")
	}

	line.Kind = "vuln"
	kinded, err := ApplyDeclaration(st, "in_1", run.ID, line, nil)
	if err != nil {
		t.Fatal(err)
	}
	afterKind, _ := st.FactByID(first.FactID)
	if !kinded.Changed || afterKind.Kind != "vuln" || afterKind.Title != "新标题" {
		t.Fatalf("kind correction = changed %v title %q kind %q", kinded.Changed, afterKind.Kind, afterKind.Title)
	}
	if afterKind.ClaimVersion != created.ClaimVersion+1 || afterKind.ClaimHash == created.ClaimHash {
		t.Fatalf("kind correction did not reopen the claim: v%d -> v%d, hash %s -> %s",
			created.ClaimVersion, afterKind.ClaimVersion, created.ClaimHash[:8], afterKind.ClaimHash[:8])
	}
	if _, ok := model.CurrentProof(afterKind, st.Reviews(first.FactID)); ok {
		t.Fatal("kind correction kept the old claim's review current")
	}
}

func TestSameBatchCorrectionCarriesOmittedEvidenceAndClaimFields(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	run, err := st.AddRun(model.Run{IntentID: "in_x", Node: "local"})
	if err != nil {
		t.Fatal(err)
	}
	caseRoot := t.TempDir()
	work := filepath.Join(caseRoot, "in_x")
	writeFile(t, filepath.Join(work, "proof.txt"), "raw proof")
	writeFile(t, filepath.Join(work, HandoffDir, HandoffFile), strings.Join([]string{
		`{"kind":"vuln","declaration_id":"obs-carry","title":"同一观察","summary":"初稿","claim_form":"observation","observed_at":"2026-11-01T09:00:00Z","effective_at":"2026-11-01T10:00:00Z","severity":"high","severity_basis":"scanner: template #42","confidence":"observed","proof":"dynamic","evidence":[{"file":"proof.txt","auth":"anonymous"},{"url":"https://example.test/missing"}]}`,
		`{"kind":"vuln","declaration_id":"obs-carry","title":"同一观察","summary":"更正后的摘要"}`,
	}, "\n")+"\n")
	g := &Ingestor{Store: st, MaxEvidence: 10}
	future := time.Now().Add(time.Hour)
	if n := g.OnFinish(run.ID, "in_x", caseRoot, work, future); n != 1 {
		t.Fatalf("settled declarations = %d, want 1", n)
	}
	f := factByTitle(t, st, "in_x", "同一观察")
	if f.Summary != "更正后的摘要" || f.ClaimVersion != 1 {
		t.Fatalf("corrected fact = summary %q claim v%d", f.Summary, f.ClaimVersion)
	}
	if len(f.EvidenceIDs) != 1 {
		t.Fatalf("same-batch correction lost evidence: %v", f.EvidenceIDs)
	}
	ev, ok := st.EvidenceByID(f.EvidenceIDs[0])
	if !ok || ev.Conditions == nil || ev.Conditions.Auth != model.AuthAnonymous {
		t.Fatalf("evidence conditions lost: %+v ok=%v", ev.Conditions, ok)
	}
	if f.ClaimForm != model.ClaimFormObservation || f.Severity != model.SeverityHigh ||
		f.SeverityBasis != "scanner: template #42" ||
		f.ConfidenceState() != model.ValueStateDeclared || f.ProofState() != model.ValueStateDeclared {
		t.Fatalf("same-batch correction lost omitted fields: form=%q severity=%q basis=%q conf=%q proof=%q",
			f.ClaimForm, f.Severity, f.SeverityBasis, f.ConfidenceState(), f.ProofState())
	}
	if f.ObservedAt == nil || f.ObservedAt.UTC().Format(time.RFC3339) != "2026-11-01T09:00:00Z" ||
		f.EffectiveAt == nil || f.EffectiveAt.UTC().Format(time.RFC3339) != "2026-11-01T10:00:00Z" {
		t.Fatalf("same-batch correction lost times: observed=%v effective=%v", f.ObservedAt, f.EffectiveAt)
	}
	if len(f.Refs) != 1 || f.Refs[0].Scheme != model.RefURL || f.Refs[0].Locator != "https://example.test/missing" {
		t.Fatalf("same-batch correction lost refs: %+v", f.Refs)
	}
}

func TestCarryOmittedDeclarationFieldsCarriesSourceRefAndEvidence(t *testing.T) {
	previous := DeclaredFact{
		SourceRef:   "report:r1#f1",
		EvidenceRaw: []byte(`["proof.txt"]`),
		Evidence:    []string{"proof.txt"},
		From:        map[string]string{"proof.txt": "report:r1#f1"},
		Conditions:  map[string]*model.EvidenceConditions{"proof.txt": {Auth: model.AuthAnonymous}},
		Refs:        []model.Ref{{Scheme: model.RefURL, Locator: "https://example.test/missing"}},
	}
	got := carryOmittedDeclarationFields(DeclaredFact{Summary: "更正"}, previous)
	if got.SourceRef != previous.SourceRef || string(got.EvidenceRaw) != string(previous.EvidenceRaw) ||
		len(got.Evidence) != 1 || got.Evidence[0] != "proof.txt" || got.From["proof.txt"] == "" ||
		got.Conditions["proof.txt"] == nil || got.Conditions["proof.txt"].Auth != model.AuthAnonymous ||
		len(got.Refs) != 1 || got.Refs[0].Scheme != model.RefURL {
		t.Fatalf("omitted declaration fields not carried: %+v", got)
	}
}

func TestFileCorrectionWithoutEvidenceKeepsExistingEvidence(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	caseRoot := t.TempDir()
	work := filepath.Join(caseRoot, "in_x")
	writeFile(t, filepath.Join(work, "proof.txt"), "raw proof")
	path := filepath.Join(work, HandoffDir, HandoffFile)
	writeFile(t, path, `{"kind":"vuln","declaration_id":"obs-keep","title":"保留证据","summary":"初稿","claim_form":"observation","evidence":["proof.txt"]}`+"\n")
	g := &Ingestor{Store: st, MaxEvidence: 10}
	future := time.Now().Add(time.Hour)
	run1, _ := st.AddRun(model.Run{IntentID: "in_x", Node: "local"})
	if n := g.OnFinish(run1.ID, "in_x", caseRoot, work, future); n != 1 {
		t.Fatalf("first settle = %d, want 1", n)
	}
	before := factByTitle(t, st, "in_x", "保留证据")
	if len(before.EvidenceIDs) != 1 {
		t.Fatalf("first settle evidence = %v", before.EvidenceIDs)
	}

	appendText(t, path, `{"kind":"vuln","declaration_id":"obs-keep","title":"保留证据","summary":"更正后的摘要"}`+"\n")
	run2, _ := st.AddRun(model.Run{IntentID: "in_x", Node: "local"})
	if n := g.OnFinish(run2.ID, "in_x", caseRoot, work, future); n != 1 {
		t.Fatalf("correction settle = %d, want 1", n)
	}
	after := factByTitle(t, st, "in_x", "保留证据")
	if after.Summary != "更正后的摘要" || after.ClaimVersion != 2 {
		t.Fatalf("correction result = summary %q claim v%d", after.Summary, after.ClaimVersion)
	}
	if len(after.EvidenceIDs) != 1 || after.EvidenceIDs[0] != before.EvidenceIDs[0] {
		t.Fatalf("omitted evidence cleared the fact evidence: %v -> %v", before.EvidenceIDs, after.EvidenceIDs)
	}
	if after.ClaimForm != model.ClaimFormObservation {
		t.Fatalf("omitted evidence changed claim_form: %q", after.ClaimForm)
	}
}

func TestFileCorrectionWithExplicitEmptyEvidenceClearsExistingEvidence(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	caseRoot := t.TempDir()
	work := filepath.Join(caseRoot, "in_x")
	writeFile(t, filepath.Join(work, "proof.txt"), "raw proof")
	path := filepath.Join(work, HandoffDir, HandoffFile)
	writeFile(t, path, `{"kind":"vuln","declaration_id":"obs-clear","title":"显式清空证据","summary":"初稿","evidence":["proof.txt"]}`+"\n")
	g := &Ingestor{Store: st, MaxEvidence: 10}
	future := time.Now().Add(time.Hour)
	run1, _ := st.AddRun(model.Run{IntentID: "in_x", Node: "local"})
	if n := g.OnFinish(run1.ID, "in_x", caseRoot, work, future); n != 1 {
		t.Fatalf("first settle = %d, want 1", n)
	}
	before := factByTitle(t, st, "in_x", "显式清空证据")
	if len(before.EvidenceIDs) != 1 {
		t.Fatalf("first settle evidence = %v", before.EvidenceIDs)
	}

	appendText(t, path, `{"kind":"vuln","declaration_id":"obs-clear","title":"显式清空证据","summary":"初稿","evidence":[]}`+"\n")
	run2, _ := st.AddRun(model.Run{IntentID: "in_x", Node: "local"})
	if n := g.OnFinish(run2.ID, "in_x", caseRoot, work, future); n != 1 {
		t.Fatalf("clear settle = %d, want 1", n)
	}
	after := factByTitle(t, st, "in_x", "显式清空证据")
	if len(after.EvidenceIDs) != 0 || after.ClaimVersion != 2 {
		t.Fatalf("explicit empty evidence did not clear: evidence=%v claim v%d", after.EvidenceIDs, after.ClaimVersion)
	}
}

func TestWhitespaceSeverityNormalizesToEmpty(t *testing.T) {
	df := DeclaredFact{Kind: "vuln", Title: "空白等级", Summary: "s", DeclarationID: "d-blank", Severity: "   "}
	warnings, err := NormalizeStructured(&df, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if df.Severity != "" {
		t.Fatalf("structured whitespace severity = %q, want empty", df.Severity)
	}
	if joined := strings.Join(warnings, " "); strings.Contains(joined, "severity") {
		t.Fatalf("whitespace severity warned: %v", warnings)
	}

	caseRoot := t.TempDir()
	dir := filepath.Join(caseRoot, "in_1")
	writeFile(t, filepath.Join(dir, HandoffDir, HandoffFile), `{"kind":"vuln","title":"文件空白等级","declaration_id":"d-file","summary":"s","severity":"   "}`+"\n")
	d, err := ReadDeclared(caseRoot, dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Facts) != 1 || d.Facts[0].Severity != "" {
		t.Fatalf("file whitespace severity = %+v", d.Facts)
	}
	if joined := strings.Join(d.Warnings, " "); strings.Contains(joined, "severity") {
		t.Fatalf("file whitespace severity warned: %v", d.Warnings)
	}
}
