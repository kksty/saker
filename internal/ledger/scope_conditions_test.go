package ledger

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

func declaredFact(t *testing.T, st *store.Store, intentID, declarationID string) model.Fact {
	t.Helper()
	for _, f := range st.ListFacts(intentID, 0) {
		if f.DeclarationID == declarationID {
			return f
		}
	}
	t.Fatalf("declaration %s not found", declarationID)
	return model.Fact{}
}

func TestDeclaredScopeAndEvidenceConditionsAreRecorded(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	g := &Ingestor{Store: st, MaxEvidence: 20}
	caseRoot := t.TempDir()
	workDir := filepath.Join(caseRoot, "in_x")
	writeFile(t, filepath.Join(workDir, "raw", "anonymous-163396.txt"), "163396")
	writeFile(t, filepath.Join(workDir, HandoffDir, HandoffFile),
		`{"kind":"note","title":"/web/pw/base/x 无 token","summary":"无 token 返回 163396","declaration_id":"d_scope",`+
			`"entity_ref":"host:10.0.0.5","applies_to":{"kind":"endpoint","value":"/web/pw/base/x"},`+
			`"tags":["result:denied"],`+
			`"evidence":[{"file":"raw/anonymous-163396.txt","auth":"anonymous","principal":"none",`+
			`"request":{"method":"GET","path":"/web/pw/base/x","params":["id"]}}]}`+"\n")

	if n := g.OnFinish("run_1", "in_x", caseRoot, workDir, time.Now().Add(-time.Minute)); n != 1 {
		t.Fatalf("declared = %d, want 1", n)
	}
	f := declaredFact(t, st, "in_x", "d_scope")
	if f.AppliesTo == nil || f.AppliesTo.Kind != model.ScopeEndpoint || f.AppliesTo.Value != "/web/pw/base/x" {
		t.Fatalf("scope = %+v, want endpoint:/web/pw/base/x", f.AppliesTo)
	}
	if f.Result() != "denied" {
		t.Fatalf("result tag = %q, want denied", f.Result())
	}
	if len(f.EvidenceIDs) != 1 {
		t.Fatalf("evidence ids = %v, want one preserved row", f.EvidenceIDs)
	}
	ev, ok := st.EvidenceByID(f.EvidenceIDs[0])
	if !ok {
		t.Fatalf("evidence %s missing", f.EvidenceIDs[0])
	}
	if ev.Conditions == nil || ev.Conditions.Auth != model.AuthAnonymous || ev.Conditions.Principal != "none" {
		t.Fatalf("conditions = %+v, want auth=anonymous principal=none", ev.Conditions)
	}
	if ev.Conditions.Request == nil || ev.Conditions.Request.Method != "GET" ||
		ev.Conditions.Request.Path != "/web/pw/base/x" || len(ev.Conditions.Request.Params) != 1 {
		t.Fatalf("request fingerprint = %+v", ev.Conditions.Request)
	}
}

func TestSameURLDifferentAuthConditionsCoexist(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	g := &Ingestor{Store: st, MaxEvidence: 20}
	caseRoot := t.TempDir()
	workDir := filepath.Join(caseRoot, "in_x")
	writeFile(t, filepath.Join(workDir, "raw", "anon.txt"), "anonymous body")
	writeFile(t, filepath.Join(workDir, "raw", "token.txt"), "token body")
	writeFile(t, filepath.Join(workDir, HandoffDir, HandoffFile),
		`{"kind":"note","title":"匿名","declaration_id":"d_a","applies_to":{"kind":"endpoint","value":"/api/me"},`+
			`"tags":["result:denied"],"evidence":[{"file":"raw/anon.txt","url":"https://t/api/me","auth":"anonymous"}]}`+"\n"+
			`{"kind":"note","title":"带 token","declaration_id":"d_t","applies_to":{"kind":"endpoint","value":"/api/me"},`+
			`"tags":["result:ok"],"evidence":[{"file":"raw/token.txt","url":"https://t/api/me","auth":"token","principal":"user:1"}]}`+"\n")

	if n := g.OnFinish("run_1", "in_x", caseRoot, workDir, time.Now().Add(-time.Minute)); n != 2 {
		t.Fatalf("declared = %d, want 2", n)
	}
	conditions := map[string]string{}
	for _, ev := range st.Evidence() {
		if ev.Conditions != nil {
			conditions[ev.Conditions.Auth] = ev.Name
		}
	}
	if conditions[model.AuthAnonymous] != "anon.txt" || conditions[model.AuthToken] != "token.txt" {
		t.Fatalf("captures by auth = %v, want anonymous=anon.txt token=token.txt", conditions)
	}
}

func TestInvalidScopeRejectsTheDeclaration(t *testing.T) {
	caseRoot := t.TempDir()
	workDir := filepath.Join(caseRoot, "in_x")
	writeFile(t, filepath.Join(workDir, HandoffDir, HandoffFile),
		`{"kind":"note","title":"坏作用域","declaration_id":"d_bad","applies_to":{"kind":"route","value":"/api/x"}}`+"\n")

	decl, err := ReadDeclared(caseRoot, workDir)
	if err != nil {
		t.Fatal(err)
	}
	if decl.Bad != 1 || len(decl.Facts) != 0 {
		t.Fatalf("bad = %d facts = %d, want the line rejected", decl.Bad, len(decl.Facts))
	}
	if len(decl.Warnings) == 0 || !strings.Contains(decl.Warnings[0], "scope 无效") {
		t.Fatalf("warnings = %v, want a scope reason", decl.Warnings)
	}
}

func TestMissingConditionsAreNotAnonymous(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	g := &Ingestor{Store: st, MaxEvidence: 20}
	caseRoot := t.TempDir()
	workDir := filepath.Join(caseRoot, "in_x")
	writeFile(t, filepath.Join(workDir, "raw", "legacy.txt"), "body")
	writeFile(t, filepath.Join(workDir, HandoffDir, HandoffFile),
		`{"kind":"note","title":"旧证据","declaration_id":"d_legacy","evidence":["raw/legacy.txt"]}`+"\n")

	if n := g.OnFinish("run_1", "in_x", caseRoot, workDir, time.Now().Add(-time.Minute)); n != 1 {
		t.Fatalf("declared = %d, want 1", n)
	}
	f := declaredFact(t, st, "in_x", "d_legacy")
	if len(f.EvidenceIDs) != 1 {
		t.Fatalf("evidence ids = %v, want one preserved row", f.EvidenceIDs)
	}
	ev, _ := st.EvidenceByID(f.EvidenceIDs[0])
	if ev.Conditions != nil {
		t.Fatalf("conditions = %+v, want nil (not recorded)", ev.Conditions)
	}
}

func TestInvalidAuthKeepsIndependentRequestFieldsAndNeverEchoesUnknownValue(t *testing.T) {
	root := t.TempDir()
	work := filepath.Join(root, "in_x")
	writeFile(t, filepath.Join(work, "sample.txt"), "sample")
	writeFile(t, HandoffPath(work), `{"kind":"note","title":"样本","evidence":[{"file":"sample.txt","auth":"unknown-private-value","principal":"reviewer","request":{"path":"/sample","method":"get"}}]}`+"\n")
	d, err := ReadDeclared(root, work)
	if err != nil || len(d.Warnings) != 1 || strings.Contains(d.Warnings[0], "unknown-private-value") {
		t.Fatalf("warnings=%v err=%v", d.Warnings, err)
	}
	c := d.Facts[0].Conditions["sample.txt"]
	if c == nil || c.Auth != "" || c.Principal != "reviewer" || c.Request == nil || c.Request.Method != "GET" || c.Request.Path != "/sample" {
		t.Fatalf("conditions=%+v", c)
	}
}
