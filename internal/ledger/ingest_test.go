package ledger

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

func TestProseDoesNotBecomeAFact(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	g := &Ingestor{Store: st, MaxEvidence: 200}
	caseRoot := t.TempDir()
	work := filepath.Join(caseRoot, "in_1")
	if n := g.OnFinish("r1", "in_1", caseRoot, work, time.Now()); n != 0 {
		t.Fatalf("declared = %d, want 0", n)
	}
	if n := len(st.Snapshot().Facts); n != 0 {
		t.Fatalf("a run without a handoff left %d facts", n)
	}
}

func TestDeclaredSummaryIsStoredInFull(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	g := &Ingestor{Store: st, MaxEvidence: 5}
	caseRoot := t.TempDir()
	workDir := filepath.Join(caseRoot, "in_x")
	long := strings.Repeat("子域枚举与 host:port 指纹。", 120)
	writeFile(t, filepath.Join(workDir, HandoffDir, HandoffFile),
		`{"kind":"note","title":"长摘要","summary":"`+long+`"}`+"\n")

	if n := g.OnFinish("run_1", "in_x", caseRoot, workDir, time.Now().Add(-time.Minute)); n != 1 {
		t.Fatalf("declared = %d, want 1", n)
	}

	facts := st.ListFacts("in_x", 0)
	if len(facts) != 1 {
		t.Fatalf("facts = %d, want 1", len(facts))
	}
	if got := facts[0].Summary; got != long {
		t.Fatalf("summary was clipped: stored %d runes, declared %d", len([]rune(got)), len([]rune(long)))
	}
}

func TestDeclaredEvidencePrecedesOptionalCollection(t *testing.T) {
	caseRoot := t.TempDir()
	work := filepath.Join(caseRoot, "in_x")
	for i := 0; i < 10; i++ {
		writeFile(t, filepath.Join(work, fmt.Sprintf("scratch-%02d.txt", i)), "noise")
	}
	writeFile(t, filepath.Join(work, "z-proof.txt"), "the real proof")
	writeFile(t, filepath.Join(work, HandoffDir, HandoffFile),
		`{"kind":"artifact","title":"固件 fw.bin","evidence":["z-proof.txt"]}`)

	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	g := &Ingestor{Store: st, MaxEvidence: 3}
	if n := g.OnFinish("r1", "in_x", caseRoot, work, time.Now().Add(-time.Minute)); n != 1 {
		t.Fatalf("declared facts = %d, want 1", n)
	}

	db := st.Snapshot()
	if len(db.Evidence) != 2 {
		t.Fatalf("evidence cap ignored: %d rows", len(db.Evidence))
	}
	found := false
	for _, f := range db.Facts {
		if f.Kind != "artifact" {
			continue
		}
		if len(f.EvidenceIDs) != 1 {
			t.Fatalf("artifact has %d evidence ids, want 1", len(f.EvidenceIDs))
		}
		e, ok := st.EvidenceByID(f.EvidenceIDs[0])
		if !ok {
			t.Fatal("evidence id does not resolve")
		}
		if e.SourceURI != "in_x/z-proof.txt" {
			t.Fatalf("source_uri = %q, want in_x/z-proof.txt", e.SourceURI)
		}
		if e.Digest == "" || e.URI != ".evidence/objects/"+e.Digest {
			t.Fatalf("evidence not preserved: uri=%q digest=%q", e.URI, e.Digest)
		}
		found = true
	}
	if !found {
		t.Fatalf("artifact fact missing: %+v", db.Facts)
	}
}

func TestDefaultIngestLeavesUnreferencedFilesAloneAndNoDerivedNotes(t *testing.T) {
	st := newStore(t)
	root := t.TempDir()
	work := filepath.Join(root, "in_x")
	path := filepath.Join(work, "scratch.txt")
	writeFile(t, path, "retained")
	g := &Ingestor{Store: st}
	g.OnFinish("r1", "in_x", root, work, time.Time{})
	if len(st.Evidence()) != 0 || len(st.Snapshot().Facts) != 0 {
		t.Fatal("undeclared file promoted")
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "retained" {
		t.Fatalf("original %q %v", data, err)
	}
}

func TestOptionalHarvestExcludesCacheEmptyAndRepeatedContentAcrossRuns(t *testing.T) {
	st := newStore(t)
	root := t.TempDir()
	work := filepath.Join(root, "in_x")
	for name, data := range map[string]string{"one.txt": "one", "copy.txt": "one", "empty": "", "__pycache__/cached": "ignored", "two.txt": "two"} {
		writeFile(t, filepath.Join(work, name), data)
	}
	g := &Ingestor{Store: st, MaxEvidence: 10}
	for _, id := range []string{"r1", "r2"} {
		g.OnFinish(id, "in_x", root, work, time.Time{})
	}
	if len(st.Evidence()) != 2 || len(st.Snapshot().Facts) != 0 {
		t.Fatalf("unexpected records: %+v", st.Evidence())
	}
}

func TestDeclaredEvidenceCarriesItsSource(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	g := &Ingestor{Store: st, MaxEvidence: 5}
	caseRoot := t.TempDir()
	workDir := filepath.Join(caseRoot, "in_x")
	writeFile(t, filepath.Join(workDir, "admin-200.html"), "<html>ok</html>")
	writeFile(t, filepath.Join(workDir, HandoffDir, HandoffFile),
		`{"kind":"vuln","title":"带出处","evidence":[{"file":"admin-200.html","url":"https://target/admin"}]}`+"\n")

	g.OnFinish("run_1", "in_x", caseRoot, workDir, time.Now().Add(-time.Minute))

	db := st.Snapshot()
	var ids []string
	for _, f := range db.Facts {
		if f.Kind == "vuln" {
			ids = f.EvidenceIDs
		}
	}
	if len(ids) != 1 {
		t.Fatalf("vuln evidence ids = %v (facts %+v)", ids, db.Facts)
	}
	e, ok := st.EvidenceByID(ids[0])
	if !ok {
		t.Fatal("evidence id does not resolve")
	}
	if e.From != "url:https://target/admin" {
		t.Fatalf("from = %q", e.From)
	}
}

func TestDeclaredFactWithoutBytesKeepsItsRefs(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	g := &Ingestor{Store: st, MaxEvidence: 5}
	caseRoot := t.TempDir()
	workDir := filepath.Join(caseRoot, "in_x")
	writeFile(t, filepath.Join(workDir, HandoffDir, HandoffFile),
		`{"kind":"vuln","title":"只存在于线上","evidence":[{"url":"https://target/admin"}]}`+"\n")

	if n := g.OnFinish("run_1", "in_x", caseRoot, workDir, time.Now().Add(-time.Minute)); n != 1 {
		t.Fatalf("declared facts = %d, want 1 (the fact must not be dropped)", n)
	}

	db := st.Snapshot()
	if len(db.Evidence) != 0 {
		t.Fatalf("a url is not evidence: %+v", db.Evidence)
	}
	var got []model.Ref
	for _, f := range db.Facts {
		if f.Kind == "vuln" {
			got = f.Refs
			if len(f.EvidenceIDs) != 0 {
				t.Fatalf("vuln has evidence ids %v", f.EvidenceIDs)
			}
		}
	}
	want := model.Ref{Scheme: model.RefURL, Locator: "https://target/admin"}
	if len(got) != 1 || got[0] != want {
		t.Fatalf("refs = %+v, want [%+v]", got, want)
	}
}

func TestDeclaredPlaybookBecomesKnowledgeNotAFact(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	g := &Ingestor{Store: st, MaxEvidence: 5}
	caseRoot := t.TempDir()
	workDir := filepath.Join(caseRoot, "in_x")
	writeFile(t, filepath.Join(workDir, HandoffDir, HandoffFile),
		`{"kind":"playbook","title":"ThinkPHP RCE","summary":"5.0.x 且日志可写时可用","doc":"curl -s 'http://T/index.php?s=...'","tags":["product:thinkphp"],"outcome":"dead_end"}`+"\n")

	if n := g.OnFinish("run_1", "in_x", caseRoot, workDir, time.Now().Add(-time.Minute)); n != 1 {
		t.Fatalf("declared = %d, want 1 (a playbook still honours the handoff)", n)
	}
	db := st.Snapshot()
	for _, f := range db.Facts {
		if f.Kind == "playbook" {
			t.Fatalf("playbook leaked into facts: %+v", f)
		}
	}
	if len(db.Playbooks) != 1 {
		t.Fatalf("playbooks = %+v", db.Playbooks)
	}
	p := db.Playbooks[0]
	if p.Title != "ThinkPHP RCE" || p.Doc == "" || p.When == "" {
		t.Fatalf("playbook content lost: %+v", p)
	}
	if p.Status != model.PlaybookCandidate || len(p.Confirmations) != 0 || p.Origin != model.PlaybookFromExecutor {
		t.Fatalf("an unsourced declaration cannot have a confirmation: %+v", p)
	}
	if p.Outcome != model.PlaybookDeadEnd || p.IntentID != "in_x" || len(p.Tags) != 1 {
		t.Fatalf("playbook provenance = %+v", p)
	}
}

func TestDeclaredIdentitySeparatesObservationsAndAdoptsSourceRef(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	g := &Ingestor{Store: st, MaxEvidence: 5}
	caseRoot := t.TempDir()
	workDir := filepath.Join(caseRoot, "in_x")
	writeFile(t, filepath.Join(workDir, HandoffDir, HandoffFile),
		`{"kind":"vuln","title":"同名结论","declaration_id":"obs-1"}`+"\n"+
			`{"kind":"vuln","title":"同名结论","declaration_id":"obs-2"}`+"\n"+
			`{"kind":"vuln","title":"同名结论","source_ref":"report:audit-1#AUD-001"}`+"\n")

	if n := g.OnFinish("run_1", "in_x", caseRoot, workDir, time.Now().Add(-time.Minute)); n != 3 {
		t.Fatalf("declared = %d, want 3 distinct declarations", n)
	}
	before := st.Snapshot()
	if len(before.Facts) != 3 {
		t.Fatalf("three declarations collapsed into %d facts: %+v", len(before.Facts), before.Facts)
	}
	obs1, ok := st.FindDeclaration("in_x", "", "obs-1")
	if !ok {
		t.Fatalf("declaration identity lost: %+v", before.Facts)
	}

	writeFile(t, filepath.Join(workDir, HandoffDir, HandoffFile),
		`{"kind":"vuln","title":"同名结论","declaration_id":"obs-1","source_ref":"report:audit-1#AUD-009"}`+"\n")
	if n := g.OnFinish("run_2", "in_x", caseRoot, workDir, time.Now().Add(-time.Minute)); n != 1 {
		t.Fatalf("declared = %d, want 1 line", n)
	}
	after := st.Snapshot()
	if len(after.Facts) != 3 {
		t.Fatalf("adopting a source ref added a fact: %+v", after.Facts)
	}
	if got, ok := st.FindDeclaration("in_x", "report:audit-1#AUD-009", ""); !ok || got.ID != obs1.ID {
		t.Fatalf("the obs-1 row did not adopt the source ref: %+v %v (want %s)", got, ok, obs1.ID)
	}
}

func TestDeclaredSiblingCaseEvidenceIsRegistered(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	caseRoot := t.TempDir()
	workDir := filepath.Join(caseRoot, "in_b")
	writeFile(t, filepath.Join(caseRoot, "in_a", "raw", "proof.txt"), "the proof")
	writeFile(t, filepath.Join(workDir, HandoffDir, HandoffFile),
		`{"kind":"vuln","title":"上一轮的证据","summary":"s","evidence":["../in_a/raw/proof.txt"]}`+"\n")

	run, err := st.AddRun(model.Run{IntentID: "in_b", Node: "local"})
	if err != nil {
		t.Fatal(err)
	}
	g := &Ingestor{Store: st, MaxEvidence: 5}
	if n := g.OnFinish(run.ID, "in_b", caseRoot, workDir, time.Now().Add(-time.Minute)); n != 1 {
		t.Fatalf("declared = %d, want the fact kept", n)
	}

	settled, ok := st.GetRun(run.ID)
	if !ok {
		t.Fatal("run missing")
	}
	if len(settled.Warnings) != 0 {
		t.Fatalf("a legal sibling-case path produced warnings: %v", settled.Warnings)
	}

	db := st.Snapshot()
	if len(db.Evidence) != 1 || db.Evidence[0].SourceURI != "in_a/raw/proof.txt" {
		t.Fatalf("evidence = %+v, want one row with SourceURI in_a/raw/proof.txt", db.Evidence)
	}
	var fact model.Fact
	for _, f := range db.Facts {
		if f.Title == "上一轮的证据" {
			fact = f
		}
	}
	if fact.Title == "" {
		t.Fatalf("the fact was dropped: %+v", db.Facts)
	}
	if len(fact.EvidenceIDs) == 0 {
		t.Fatalf("fact has no evidence ids: %+v", fact)
	}
}

func TestUnparseableHandoffLineBecomesARunWarning(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	caseRoot := t.TempDir()
	workDir := filepath.Join(caseRoot, "in_x")
	writeFile(t, filepath.Join(workDir, HandoffDir, HandoffFile),
		`{this is not json`+"\n"+
			`{"kind":"note","title":"同一批里的合法声明"}`+"\n"+
			`{"kind":"playbook","title":"坏来源的打法","from_fact_ids":["f_missing"]}`+"\n")
	run, err := st.AddRun(model.Run{IntentID: "in_x", Node: "local"})
	if err != nil {
		t.Fatal(err)
	}
	g := &Ingestor{Store: st, MaxEvidence: 5}
	if n := g.OnFinish(run.ID, "in_x", caseRoot, workDir, time.Now().Add(-time.Minute)); n == 0 {
		t.Fatal("the legal note in the same batch was not admitted")
	}
	if facts := st.ListFacts("in_x", 0); len(facts) != 1 {
		t.Fatalf("facts = %d, want the one legal note", len(facts))
	}
	settled, ok := st.GetRun(run.ID)
	if !ok {
		t.Fatal("run missing")
	}
	joined := strings.Join(settled.Warnings, " | ")
	if !strings.Contains(joined, "第 1 行无法解析") {
		t.Fatalf("warnings = %q, want the broken JSON line named", joined)
	}
	for _, want := range []string{"无法解析或越界已跳过", "下一轮不会重读", "重新声明"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("warnings = %q, want it to contain %q", joined, want)
		}
	}
	if !strings.Contains(joined, "跳过打法") {
		t.Fatalf("warnings = %q, want the playbook skip from the same channel", joined)
	}
}

func TestOptionalHarvestCapNeverConsumesExplicitEvidenceBudgetOrWritesNotes(t *testing.T) {
	settle := func(t *testing.T, max int, files []string, handoff string) (model.IngestOutcome, model.Run, *store.Store) {
		t.Helper()
		root := t.TempDir()
		cases := filepath.Join(root, "cases")
		work := filepath.Join(cases, "in_x")
		for i, name := range files {
			writeFile(t, filepath.Join(work, name), fmt.Sprintf("body %d", i))
		}
		if handoff != "" {
			writeFile(t, filepath.Join(work, HandoffDir, HandoffFile), handoff+"\n")
		}
		st, err := store.Open(filepath.Join(root, "ledger.sqlite"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = st.Close() })
		in, err := st.CreateIntent(model.Intent{Title: "harvest cap"})
		if err != nil {
			t.Fatal(err)
		}
		run, err := st.AddRun(model.Run{IntentID: in.ID, Node: "local"})
		if err != nil {
			t.Fatal(err)
		}
		g := &Ingestor{Store: st, MaxEvidence: max}
		out := g.Settle(run.ID, in.ID, cases, work, time.Now().Add(-time.Minute))
		settled, ok := st.GetRun(run.ID)
		if !ok {
			t.Fatal("run disappeared after settle")
		}
		return out, settled, st
	}
	files := []string{"a.txt", "b.txt", "z.txt"}
	handoff := `{"kind":"artifact","title":"显式原件","evidence":["z.txt"]}`
	for _, tc := range []struct {
		limit, want int
		warning     bool
	}{{0, 1, false}, {1, 2, true}, {2, 3, false}} {
		out, run, st := settle(t, tc.limit, files, handoff)
		if !out.Committed || out.PersistedEvidence != tc.want || len(st.Evidence()) != tc.want || len(st.Snapshot().Facts) != 1 {
			t.Fatalf("limit=%d out=%+v", tc.limit, out)
		}
		if strings.Contains(strings.Join(run.Warnings, " "), "另有 1 个") != tc.warning {
			t.Fatalf("limit=%d warnings=%v", tc.limit, run.Warnings)
		}
		if st.Evidence()[0].Name != "z.txt" {
			t.Fatal("explicit evidence must precede optional harvest")
		}
	}
}

func TestDeclarationLengthWarningsRespectRuneBoundariesWithoutClipping(t *testing.T) {
	root := t.TempDir()
	for _, delta := range []int{0, 1} {
		title, summary := strings.Repeat("项", model.FactTitleRunes+delta), strings.Repeat("文", model.FactSummaryRunes+delta)
		df := DeclaredFact{Kind: "note", DeclarationID: "d", Title: title, Summary: summary}
		warnings, err := NormalizeStructured(&df, root, root)
		if err != nil || len(warnings) != delta*2 || df.Title != title || df.Summary != summary {
			t.Fatalf("structured: %v %v", warnings, err)
		}
		writeFile(t, HandoffPath(root), fmt.Sprintf("{\"kind\":\"note\",\"title\":%q,\"summary\":%q}\n", title, summary))
		d, err := ReadDeclared(root, root)
		if err != nil || len(d.Warnings) != delta*2 {
			t.Fatalf("file: %v %v", d.Warnings, err)
		}
	}
}
