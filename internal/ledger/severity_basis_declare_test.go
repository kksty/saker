package ledger

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

func TestDeclaredFactPresenceTracksExplicitSeverityAndBasis(t *testing.T) {
	var omitted, cleared DeclaredFact
	if err := json.Unmarshal([]byte(`{"title":"省略"}`), &omitted); err != nil {
		t.Fatal(err)
	}
	if omitted.severitySet || omitted.severityBasisSet {
		t.Fatal("omitted labels were marked present")
	}
	if err := json.Unmarshal([]byte(`{"title":"清除","severity":null,"severity_basis":""}`), &cleared); err != nil {
		t.Fatal(err)
	}
	if !cleared.severitySet || !cleared.severityBasisSet {
		t.Fatal("explicit null/empty labels were not marked present")
	}
}

func TestApplyDeclarationExplicitlyClearsSeverityAndBasis(t *testing.T) {
	st := openApplyLedger(t)
	run := applyRun(t, st, 0)
	first := applyLine("obs-clear", "第一次", 0)
	first.Severity = model.SeverityHigh
	first.SeverityBasis = "scanner: template #42"
	res, err := ApplyDeclaration(st, "in_1", run.ID, first, nil)
	if err != nil {
		t.Fatal(err)
	}

	cleared := applyLine("obs-clear", "更正：不评级", 0)
	cleared.severitySet = true
	cleared.severityBasisSet = true
	if _, err := ApplyDeclaration(st, "in_1", run.ID, cleared, nil); err != nil {
		t.Fatal(err)
	}
	fact, _ := st.FactByID(res.FactID)
	if fact.Severity != "" || fact.SeverityBasis != "" {
		t.Fatalf("explicit clear kept labels: severity=%q basis=%q", fact.Severity, fact.SeverityBasis)
	}

	omitted := applyLine("obs-clear", "只更正摘要", 0)
	if _, err := ApplyDeclaration(st, "in_1", run.ID, omitted, nil); err != nil {
		t.Fatal(err)
	}
	fact, _ = st.FactByID(res.FactID)
	if fact.Severity != "" || fact.SeverityBasis != "" {
		t.Fatalf("omission after clear revived labels: severity=%q basis=%q", fact.Severity, fact.SeverityBasis)
	}
}

func TestSameBatchExplicitClearSurvivesLaterOmission(t *testing.T) {
	casesRoot := t.TempDir()
	dir := filepath.Join(casesRoot, "in_1")
	writeFile(t, filepath.Join(dir, HandoffDir, HandoffFile), strings.Join([]string{
		`{"kind":"vuln","declaration_id":"clear-1","title":"同ID","summary":"初版","severity":"high","severity_basis":"scanner: template #42"}`,
		`{"kind":"vuln","declaration_id":"clear-1","title":"同ID","summary":"更正","severity":null,"severity_basis":""}`,
		`{"kind":"vuln","declaration_id":"clear-1","title":"同ID","summary":"再更正摘要"}`,
	}, "\n")+"\n")
	d, err := ReadDeclared(casesRoot, dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Facts) != 1 {
		t.Fatalf("facts = %+v", d.Facts)
	}
	f := d.Facts[0]
	if f.Summary != "再更正摘要" || f.Severity != "" || f.SeverityBasis != "" || !f.severitySet || !f.severityBasisSet {
		t.Fatalf("explicit clear was lost before settlement: %+v", f)
	}
}

func TestReadDeclaredSeverityBasisTrimsCapsAndNeverInventsAGrade(t *testing.T) {
	casesRoot := t.TempDir()
	dir := filepath.Join(casesRoot, "in_1")
	over := strings.Repeat("等", model.MaxSeverityBasisRunes+1)
	writeFile(t, filepath.Join(dir, HandoffDir, HandoffFile), strings.Join([]string{
		`{"kind":"vuln","title":"A","severity_basis":"  scanner: template #42  "}`,
		`{"kind":"vuln","title":"B","severity":"severe","severity_basis":"scanner: template #7"}`,
		`{"kind":"vuln","title":"C","severity":"high","severity_basis":"` + over + `"}`,
		`{"kind":"vuln","title":"D"}`,
		`{"kind":"vuln","title":"E","severity_basis":"   "}`,
	}, "\n")+"\n")
	d, err := ReadDeclared(casesRoot, dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Facts) != 5 {
		t.Fatalf("kept facts = %d, want 5 (a bad basis must not drop the fact)", len(d.Facts))
	}
	byTitle := map[string]struct{ severity, basis string }{}
	for _, df := range d.Facts {
		byTitle[df.Title] = struct{ severity, basis string }{df.Severity, df.SeverityBasis}
	}
	if got := byTitle["A"]; got.severity != "" || got.basis != "scanner: template #42" {
		t.Fatalf("trimmed basis = %+v", got)
	}
	if got := byTitle["B"]; got.severity != "" || got.basis != "scanner: template #7" {
		t.Fatalf("unknown grade must be dropped without dropping the basis: %+v", got)
	}
	if got := byTitle["C"]; got.severity != model.SeverityHigh || got.basis != "" {
		t.Fatalf("over-limit basis must be ignored while the grade stays: %+v", got)
	}
	if got := byTitle["D"]; got.severity != "" || got.basis != "" {
		t.Fatalf("omitted basis = %+v", got)
	}
	if got := byTitle["E"]; got.severity != "" || got.basis != "" {
		t.Fatalf("whitespace-only basis = %+v", got)
	}
	warnings := strings.Join(d.Warnings, " ")
	if !strings.Contains(warnings, "severity_basis") || !strings.Contains(warnings, "500") {
		t.Fatalf("over-limit basis was dropped silently: %v", d.Warnings)
	}
	if strings.Count(warnings, "已忽略该说明") != 1 {
		t.Fatalf("only the over-limit basis should warn, got %v", d.Warnings)
	}
}

func TestIngestedSeverityBasisSurvivesOmissionAndUpdates(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	g := &Ingestor{Store: st, MaxEvidence: 5}
	caseRoot := t.TempDir()
	work := filepath.Join(caseRoot, "in_x")
	path := filepath.Join(work, HandoffDir, HandoffFile)
	writeFile(t, path, `{"kind":"vuln","declaration_id":"basis-1","title":"带依据的观察","summary":"第一次","severity_basis":"scanner: template #42"}`+"\n")
	if n := g.OnFinish("run_1", "in_x", caseRoot, work, time.Now().Add(-time.Minute)); n != 1 {
		t.Fatalf("first settle declared = %d, want 1", n)
	}
	facts := st.ListFacts("in_x", 0)
	if len(facts) != 1 || facts[0].SeverityBasis != "scanner: template #42" || facts[0].Severity != "" {
		t.Fatalf("first settle fact = %+v", facts)
	}
	if facts[0].ClaimVersion != 1 {
		t.Fatalf("first settle version = %d, want 1", facts[0].ClaimVersion)
	}

	writeFile(t, path, `{"kind":"vuln","declaration_id":"basis-1","title":"带依据的观察","summary":"第一次","severity_basis":"scanner: template #42"}`+"\n"+
		`{"kind":"vuln","declaration_id":"basis-1","title":"带依据的观察","summary":"更正后的摘要"}`+"\n")
	if n := g.OnFinish("run_2", "in_x", caseRoot, work, time.Now().Add(-time.Minute)); n != 1 {
		t.Fatalf("correction settle declared = %d, want 1", n)
	}
	facts = st.ListFacts("in_x", 0)
	if len(facts) != 1 {
		t.Fatalf("correction added a row: %+v", facts)
	}
	if facts[0].SeverityBasis != "scanner: template #42" || facts[0].Summary != "更正后的摘要" || facts[0].ClaimVersion != 2 {
		t.Fatalf("omission cleared the basis or version: %+v", facts[0])
	}

	writeFile(t, path, `{"kind":"vuln","declaration_id":"basis-1","title":"带依据的观察","summary":"第一次","severity_basis":"scanner: template #42"}`+"\n"+
		`{"kind":"vuln","declaration_id":"basis-1","title":"带依据的观察","summary":"更正后的摘要"}`+"\n"+
		`{"kind":"vuln","declaration_id":"basis-1","title":"带依据的观察","summary":"更正后的摘要","severity_basis":"verified impact: /api/orders returned other users' rows"}`+"\n")
	if n := g.OnFinish("run_3", "in_x", caseRoot, work, time.Now().Add(-time.Minute)); n != 1 {
		t.Fatalf("basis update settle declared = %d, want 1", n)
	}
	facts = st.ListFacts("in_x", 0)
	if len(facts) != 1 {
		t.Fatalf("basis update added a row: %+v", facts)
	}
	if facts[0].SeverityBasis != "verified impact: /api/orders returned other users' rows" ||
		facts[0].Severity != "" || facts[0].ClaimVersion != 2 {
		t.Fatalf("nonempty basis update = %+v", facts[0])
	}
}
