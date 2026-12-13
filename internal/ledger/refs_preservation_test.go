package ledger

// A citation without bytes is preserved as a ref, and the declaration that keeps
// it says so ("已作为引用保留"). The recorded ref used to be reset by the next
// declaration of the same fact that merely cited other files: on 2026-12-12 the
// ch7 close-out fact f_h5infzm lost raw/mac-analysis-1-output.txt eight seconds
// after recording it, and f_irm4jle lost raw/x_o_keys_put.hdr the same way, while
// their runs still said the reference was kept. Omission now adds, never erases,
// exactly like SourceRef and the declared claim form.

import (
	"testing"

	"github.com/kksty/saker/internal/model"
)

func TestRedeclarationKeepsRecordedEvidenceRefs(t *testing.T) {
	st := openApplyLedger(t)
	run := applyRun(t, st, 0)

	first := applyLine("obs-ref", "第一次，原件已不在", 0)
	first.Refs = []model.Ref{{Scheme: model.RefFile, Locator: "raw/mac-analysis-1-output.txt"}}
	created, err := ApplyDeclaration(st, "in_1", run.ID, first, nil)
	if err != nil {
		t.Fatal(err)
	}

	// The later line cites another capture and carries no ref of its own: the
	// gone file is not mentioned again, which must not delete it.
	second := applyLine("obs-ref", "更正：换了文件重做，结论不变", 20)
	res, err := ApplyDeclaration(st, "in_1", run.ID, second, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.FactID != created.FactID || !res.Changed {
		t.Fatalf("redeclaration = %+v, want the same row changed", res)
	}
	f, ok := st.FactByID(created.FactID)
	if !ok {
		t.Fatal("fact not stored")
	}
	if len(f.Refs) != 1 || f.Refs[0].Scheme != model.RefFile || f.Refs[0].Locator != "raw/mac-analysis-1-output.txt" {
		t.Fatalf("recorded refs = %+v, want the kept gone-file citation", f.Refs)
	}
	if f.ClaimVersion != 2 {
		t.Fatalf("claim version = %d, want 2 after the correction", f.ClaimVersion)
	}

	// A live re-read of the same corrected line repeats the stored ref and must
	// read as unchanged (otherwise the watcher would bump the claim version).
	same := applyLine("obs-ref", "更正：换了文件重做，结论不变", 20)
	again, err := ApplyDeclaration(st, "in_1", run.ID, same, nil)
	if err != nil {
		t.Fatal(err)
	}
	if again.Changed {
		t.Fatalf("identical re-read reported a change: %+v", again)
	}
	if got, _ := st.FactByID(created.FactID); got.ClaimVersion != 2 {
		t.Fatalf("identical re-read bumped the claim version to %d", got.ClaimVersion)
	}
}

// The merge is additive and deduped: a new URL citation joins the kept file ref,
// and repeating a citation does not duplicate it.
func TestRedeclarationAddsNewRefsWithoutDuplicates(t *testing.T) {
	st := openApplyLedger(t)
	run := applyRun(t, st, 0)

	first := applyLine("obs-ref-2", "第一次", 0)
	first.Refs = []model.Ref{{Scheme: model.RefFile, Locator: "raw/gone.json"}}
	created, err := ApplyDeclaration(st, "in_1", run.ID, first, nil)
	if err != nil {
		t.Fatal(err)
	}
	second := applyLine("obs-ref-2", "第二次", 10)
	second.Refs = []model.Ref{
		{Scheme: model.RefURL, Locator: "http://target.example/api"},
		{Scheme: model.RefFile, Locator: "raw/gone.json"},
	}
	if _, err := ApplyDeclaration(st, "in_1", run.ID, second, nil); err != nil {
		t.Fatal(err)
	}
	f, _ := st.FactByID(created.FactID)
	if len(f.Refs) != 2 {
		t.Fatalf("refs = %+v, want the URL plus the one kept file ref", f.Refs)
	}
	seen := map[model.Ref]bool{}
	for _, ref := range f.Refs {
		if seen[ref] {
			t.Fatalf("duplicate ref %+v in %+v", ref, f.Refs)
		}
		seen[ref] = true
	}
}
