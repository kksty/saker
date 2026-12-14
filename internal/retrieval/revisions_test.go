package retrieval

import (
	"testing"
	"time"

	"github.com/kksty/saker/internal/model"
)

// The revision view must keep two things apart that a single current row
// cannot: the versions of one assertion, and the notes written against a
// particular version. Failure modes this guards: the notebook is absent from
// the comparison material; a note's referenced claim version is guessed from
// the current row; the effective date is borrowed from observed/entered times.
func TestRevisionsKeepVersionsNotesAndEffectiveDateSeparate(t *testing.T) {
	s := openCompareStore(t)
	eff1 := time.Date(2026, 12, 1, 17, 0, 0, 0, time.UTC)
	obs1 := time.Date(2026, 12, 2, 9, 30, 0, 0, time.UTC)
	fact, err := s.AddFact(model.Fact{
		IntentID: "in_1", Kind: "vuln", Title: "文档甲", Summary: "负责人：甲",
		EffectiveAt: &eff1, ObservedAt: &obs1, Origin: model.OriginDeclared,
	})
	if err != nil {
		t.Fatal(err)
	}
	// The notebook is written while v1 is current, so it binds claim v1; the
	// fact is corrected afterwards.
	history := s.History("fact", fact.ID)
	if len(history) == 0 {
		t.Fatal("expected a journal row for the created fact")
	}
	rowVersion := history[len(history)-1].Version
	note, err := s.SaveNotebook(0, "截至 v1：负责人甲，仍按第一版。", "operator", "", map[string]uint64{fact.ID: rowVersion})
	if err != nil {
		t.Fatal(err)
	}
	eff2 := time.Date(2026, 12, 3, 11, 0, 0, 0, time.UTC)
	obs2 := time.Date(2026, 12, 3, 11, 10, 0, 0, time.UTC)
	updated, err := s.UpdateFact(fact.ID, func(f *model.Fact) {
		f.Summary, f.EffectiveAt, f.ObservedAt = "负责人：乙", &eff2, &obs2
	})
	if err != nil {
		t.Fatal(err)
	}
	// An intent note names the fact without a claim version: it must remain
	// explicitly unknown rather than inherit v1 or v2.
	if _, err := s.CreateIntent(model.Intent{
		Title: "只记事实 ID 的旧笔记",
		Notes: []model.IntentNote{{Kind: model.IntentNoteRetry, Text: "没有记录断言版本", RefFactIDs: []string{fact.ID}}},
	}); err != nil {
		t.Fatal(err)
	}

	out, err := Revisions(s, fact.ID, "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if out.CurrentClaimVersion != updated.ClaimVersion {
		t.Fatalf("current = v%d, want v%d", out.CurrentClaimVersion, updated.ClaimVersion)
	}
	if len(out.Versions) != 2 {
		t.Fatalf("versions = %d, want 2: %+v", len(out.Versions), out.Versions)
	}
	if out.Versions[0].ClaimVersion != 1 || out.Versions[1].ClaimVersion != 2 {
		t.Fatalf("versions must be ordered oldest to newest: %d, %d", out.Versions[0].ClaimVersion, out.Versions[1].ClaimVersion)
	}
	if out.Versions[0].Assertion == nil || out.Versions[0].Assertion.Summary != "负责人：甲" {
		t.Fatalf("v1 content = %+v", out.Versions[0].Assertion)
	}
	if out.Versions[0].Times.EffectiveAt == nil || !out.Versions[0].Times.EffectiveAt.Equal(eff1) {
		t.Fatalf("v1 effective_at = %v, want %v", out.Versions[0].Times.EffectiveAt, eff1)
	}
	if out.Versions[1].Times.EffectiveAt == nil || !out.Versions[1].Times.EffectiveAt.Equal(eff2) {
		t.Fatalf("v2 effective_at = %v, want %v", out.Versions[1].Times.EffectiveAt, eff2)
	}
	if out.Versions[1].Times.ObservedAt == nil || !out.Versions[1].Times.ObservedAt.Equal(obs2) {
		t.Fatalf("v2 observed_at = %v, want %v", out.Versions[1].Times.ObservedAt, obs2)
	}

	var notebook, intentNote *CompareMention
	for i := range out.Direct.Shared {
		switch out.Direct.Shared[i].RecordType {
		case "notebook":
			notebook = &out.Direct.Shared[i]
		case "intent_note":
			intentNote = &out.Direct.Shared[i]
		}
	}
	if notebook == nil {
		t.Fatalf("commander notebook missing from direct references: %+v", out.Direct.Shared)
	}
	if notebook.By != "operator" || notebook.Version != note.Version || notebook.Text != note.State {
		t.Fatalf("notebook provenance = by:%q version:%d text:%q", notebook.By, notebook.Version, notebook.Text)
	}
	if notebook.At == nil || !notebook.At.Equal(note.WrittenAt) {
		t.Fatalf("notebook written_at = %v, want %v", notebook.At, note.WrittenAt)
	}
	if notebook.ClaimVersions[fact.ID] != 1 || notebook.RecordVersions[fact.ID] != rowVersion {
		t.Fatalf("notebook versions = claim %v record %v, want claim 1 / record %d", notebook.ClaimVersions, notebook.RecordVersions, rowVersion)
	}
	if len(notebook.Targets) != 2 {
		t.Fatalf("same-fact note targets = %v, want both sides", notebook.Targets)
	}
	if intentNote == nil {
		t.Fatalf("intent note missing from direct references: %+v", out.Direct.Shared)
	}
	if intentNote.Text != "没有记录断言版本" {
		t.Fatalf("intent note text = %q", intentNote.Text)
	}
	if _, ok := intentNote.ClaimVersions[fact.ID]; ok {
		t.Fatalf("unversioned note gained a claim version: %+v", intentNote.ClaimVersions)
	}
}

// Compare must expose the same notebook note and effective time; the compare
// and revision views share one material definition so they cannot disagree.
func TestCompareIncludesNotebookProvenanceAndEffectiveTime(t *testing.T) {
	s := openCompareStore(t)
	eff := time.Date(2026, 12, 1, 17, 0, 0, 0, time.UTC)
	fact, err := s.AddFact(model.Fact{IntentID: "in_1", Kind: "vuln", Title: "文档甲", Summary: "负责人：甲", EffectiveAt: &eff, Origin: model.OriginDeclared})
	if err != nil {
		t.Fatal(err)
	}
	history := s.History("fact", fact.ID)
	rowVersion := history[len(history)-1].Version
	if _, err := s.SaveNotebook(0, "笔记文字：当前仍是第一版", "operator", "", map[string]uint64{fact.ID: rowVersion}); err != nil {
		t.Fatal(err)
	}
	out, err := Compare(s, CompareQuery{LeftID: fact.ID, RightID: fact.ID, LeftClaim: 1, RightClaim: 1})
	if err != nil {
		t.Fatal(err)
	}
	if out.Left.Times.EffectiveAt == nil || !out.Left.Times.EffectiveAt.Equal(eff) {
		t.Fatalf("compare effective_at = %v, want %v", out.Left.Times.EffectiveAt, eff)
	}
	found := false
	for _, m := range out.Direct.Shared {
		if m.RecordType == "notebook" {
			found = true
			if m.Text != "笔记文字：当前仍是第一版" || m.By == "" || m.Version == 0 || m.At == nil {
				t.Fatalf("notebook mention lost provenance: %+v", m)
			}
		}
	}
	if !found {
		t.Fatalf("notebook missing from compare direct references: %+v", out.Direct.Shared)
	}
}
