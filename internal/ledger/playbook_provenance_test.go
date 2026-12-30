package ledger

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

func settlePlaybookLine(t *testing.T, st *store.Store, runID, intentID string, sourceIDs []string) model.Run {
	t.Helper()
	dir := t.TempDir()
	caseRoot := filepath.Join(dir, "cases")
	work := filepath.Join(caseRoot, intentID)
	if err := os.MkdirAll(filepath.Join(work, ".saker"), 0o700); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(map[string]any{
		"kind": "playbook", "title": "字典注入套件", "summary": "参数可控时先用字典探边界",
		"doc": "字典命中后换标记值确认", "from_fact_ids": sourceIDs,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, ".saker", "facts.jsonl"), append(raw, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	g := Ingestor{Store: st}
	g.OnFinish(runID, intentID, caseRoot, work, time.Now().Add(-time.Minute))
	run, ok := st.GetRun(runID)
	if !ok {
		t.Fatalf("run %s missing", runID)
	}
	return run
}

func TestDeclaredExperiencePreservesExplicitSourceFactsAndRun(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "ledger.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	f, err := st.AddFact(model.Fact{Title: "observed source", EntityRef: "target-A"})
	if err != nil {
		t.Fatal(err)
	}
	run, err := st.AddRun(model.Run{IntentID: "in_task"})
	if err != nil {
		t.Fatal(err)
	}
	settlePlaybookLine(t, st, run.ID, "in_task", []string{f.ID})

	db := st.Snapshot()
	books := db.Playbooks
	if len(books) != 1 || books[0].SourceRunID != run.ID || len(books[0].FromFactIDs) != 1 || books[0].FromFactVersions[f.ID] != 1 {
		t.Fatalf("provenance lost: %+v", books)
	}
	if books[0].Status != model.PlaybookCandidate || len(books[0].Confirmations) != 0 {
		t.Fatalf("unqualified declaration must remain a candidate: %+v", books[0])
	}
	if books[0].Confirmed(model.FactIndex(db.Facts)) {
		t.Fatal("an evidence-free source was accepted as confirmed")
	}
}

func TestPlaybookWithUnqualifiedSourceWarnsOnTheRun(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	src, err := st.AddFact(model.Fact{Title: "未核验观察", Kind: "vuln"})
	if err != nil {
		t.Fatal(err)
	}
	run, err := st.AddRun(model.Run{IntentID: "in_task"})
	if err != nil {
		t.Fatal(err)
	}
	settled := settlePlaybookLine(t, st, run.ID, "in_task", []string{src.ID})

	joined := strings.Join(settled.Warnings, "\n")
	for _, want := range []string{"字典注入套件", "候选", "需引用符合条件的来源事实重新确认"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("warning missing %q:\n%s", want, joined)
		}
	}
	books := st.Snapshot().Playbooks
	if len(books) != 1 || books[0].Status != model.PlaybookCandidate || len(books[0].Confirmations) != 0 {
		t.Fatalf("unqualified sources must not get a receipt: %+v", books)
	}
}

func TestPlaybookWithEvidencedSourceIsNotWarned(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ev, err := st.AddEvidence(model.Evidence{URI: "in_task/proof.txt", Name: "proof.txt"})
	if err != nil {
		t.Fatal(err)
	}
	src, err := st.AddFact(model.Fact{
		Title: "有证据的观察", Kind: "vuln", EvidenceIDs: []string{ev.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	run, err := st.AddRun(model.Run{IntentID: "in_task"})
	if err != nil {
		t.Fatal(err)
	}
	settled := settlePlaybookLine(t, st, run.ID, "in_task", []string{src.ID})
	if joined := strings.Join(settled.Warnings, "\n"); strings.Contains(joined, "候选") {
		t.Fatalf("a qualified source was warned about:\n%s", joined)
	}
}
