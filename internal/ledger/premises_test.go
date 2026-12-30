package ledger

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

func premiseDecl(id, title string, premises []model.Premise) DeclaredFact {
	df := applyLine(id, title, 0)
	df.Title = title
	df.Premises = premises
	df.PremisesSet = true
	return df
}

func mustApply(t *testing.T, st *store.Store, runID string, df DeclaredFact) ApplyResult {
	t.Helper()
	res, err := ApplyDeclaration(st, "in_1", runID, df, nil)
	if err != nil {
		t.Fatalf("apply %s: %v", df.DeclarationID, err)
	}
	return res
}

func TestPremisesOmittedEmptyClearedAndReorderedAreIdempotent(t *testing.T) {
	st := openApplyLedger(t)
	run := applyRun(t, st, 0)
	a := mustApply(t, st, run.ID, applyLine("a", "前置 A", 0))
	b := mustApply(t, st, run.ID, applyLine("b", "前置 B", 0))

	df := premiseDecl("d", "推导 D", []model.Premise{{FactID: b.FactID, ClaimVersion: 1}, {FactID: a.FactID, ClaimVersion: 1}, {FactID: a.FactID, ClaimVersion: 1}})
	res := mustApply(t, st, run.ID, df)
	d, _ := st.FactByID(res.FactID)
	want, _ := model.NormalizePremises([]model.Premise{{FactID: b.FactID, ClaimVersion: 1}, {FactID: a.FactID, ClaimVersion: 1}})
	if !d.PremisesRecorded || len(d.Premises) != 2 || !model.SamePremises(d.Premises, want) {
		t.Fatalf("normalized premises = %+v recorded=%v", d.Premises, d.PremisesRecorded)
	}
	if d.ClaimVersion != 1 {
		t.Fatalf("new fact claim version = v%d, want v1", d.ClaimVersion)
	}
	v1 := d

	reordered := premiseDecl("d", "推导 D", []model.Premise{{FactID: a.FactID, ClaimVersion: 1}, {FactID: b.FactID, ClaimVersion: 1}})
	again, err := ApplyDeclaration(st, "in_1", run.ID, reordered, nil)
	if err != nil || again.Changed || again.FactID != d.ID {
		t.Fatalf("reordered same premises = %+v err=%v, want idempotent", again, err)
	}
	if got, _ := st.FactByID(d.ID); got.ClaimVersion != 1 || got.ClaimHash != v1.ClaimHash {
		t.Fatalf("reordered same premises created a new claim: v%d", got.ClaimVersion)
	}

	omitted := applyLine("d", "推导 D", 0)
	omitted.Title = "推导 D"
	kept, err := ApplyDeclaration(st, "in_1", run.ID, omitted, nil)
	if err != nil || kept.Changed {
		t.Fatalf("omitted premises = %+v err=%v, want preserve", kept, err)
	}
	if got, _ := st.FactByID(d.ID); !got.PremisesRecorded || len(got.Premises) != 2 || got.ClaimVersion != 1 {
		t.Fatalf("omitted premises did not preserve prior list: %+v", got)
	}

	clearedDF := premiseDecl("d", "推导 D", []model.Premise{})
	cleared, err := ApplyDeclaration(st, "in_1", run.ID, clearedDF, nil)
	if err != nil || !cleared.Changed {
		t.Fatalf("explicit empty premises = %+v err=%v, want new claim", cleared, err)
	}
	clearedFact, _ := st.FactByID(d.ID)
	if clearedFact.ClaimVersion != 2 || !clearedFact.PremisesRecorded || len(clearedFact.Premises) != 0 {
		t.Fatalf("explicit empty = %+v", clearedFact)
	}
	if clearedFact.ClaimHash == v1.ClaimHash {
		t.Fatal("explicit empty premises reused the previous claim hash")
	}
	if againEmpty, err := ApplyDeclaration(st, "in_1", run.ID, clearedDF, nil); err != nil || againEmpty.Changed {
		t.Fatalf("same explicit empty = %+v err=%v, want idempotent", againEmpty, err)
	}
	if againOmitted, err := ApplyDeclaration(st, "in_1", run.ID, omitted, nil); err != nil || againOmitted.Changed {
		t.Fatalf("omitted after explicit empty = %+v err=%v", againOmitted, err)
	}
	if got, _ := st.FactByID(d.ID); !got.PremisesRecorded || len(got.Premises) != 0 || got.ClaimVersion != 2 {
		t.Fatalf("omitted after explicit empty did not keep the recorded empty list: %+v", got)
	}
	restored, err := ApplyDeclaration(st, "in_1", run.ID, premiseDecl("d", "推导 D", []model.Premise{{FactID: a.FactID, ClaimVersion: 1}}), nil)
	if err != nil || !restored.Changed {
		t.Fatalf("adding premises back = %+v err=%v", restored, err)
	}
	if got, _ := st.FactByID(d.ID); got.ClaimVersion != 3 || len(got.Premises) != 1 || got.Premises[0].FactID != a.FactID {
		t.Fatalf("restored premises = %+v", got)
	}
}

func TestPremisesValidationRejectsWithoutRebinding(t *testing.T) {
	st := openApplyLedger(t)
	run := applyRun(t, st, 0)
	a := mustApply(t, st, run.ID, applyLine("a", "前置 A", 0))
	b := mustApply(t, st, run.ID, applyLine("b", "前置 B", 0))
	if _, err := ApplyDeclaration(st, "in_1", run.ID, applyLine("a", "前置 A 已更正", 0), nil); err != nil {
		t.Fatal(err)
	}
	if got, _ := st.FactByID(a.FactID); got.ClaimVersion != 2 {
		t.Fatalf("fixture A = v%d, want v2", got.ClaimVersion)
	}
	before := len(st.ListFacts("in_1", 0))
	premiseErr := func(name string, df DeclaredFact, wants ...string) {
		t.Helper()
		_, err := ApplyDeclaration(st, "in_1", run.ID, df, nil)
		if err == nil {
			t.Fatalf("%s: expected rejection", name)
		}
		if !errors.Is(err, ErrInvalidDeclaration) {
			t.Fatalf("%s: error = %v, want ErrInvalidDeclaration", name, err)
		}
		for _, want := range wants {
			if !strings.Contains(err.Error(), want) {
				t.Fatalf("%s: error %q missing %q", name, err, want)
			}
		}
		if got := len(st.ListFacts("in_1", 0)); got != before {
			t.Fatalf("%s: rejected declaration still stored a fact (%d -> %d)", name, before, got)
		}
	}

	premiseErr("missing fact", premiseDecl("d-missing", "D", []model.Premise{{FactID: "f_absent", ClaimVersion: 1}}), "f_absent", "不存在", "v1")
	premiseErr("zero version", premiseDecl("d-zero", "D", []model.Premise{{FactID: a.FactID, ClaimVersion: 0}}), a.FactID, "claim_version", ">= 1")
	premiseErr("missing version", premiseDecl("d-version", "D", []model.Premise{{FactID: a.FactID, ClaimVersion: 9}}), a.FactID, "v9", "不存在", "v2", "v1")
	premiseErr("missing version on current-only fact", premiseDecl("d-current", "D", []model.Premise{{FactID: b.FactID, ClaimVersion: 2}}), b.FactID, "v2", "v1")
	premiseErr("same fact multiple versions", premiseDecl("d-multi", "D", []model.Premise{{FactID: a.FactID, ClaimVersion: 1}, {FactID: a.FactID, ClaimVersion: 2}}), a.FactID, "v1", "v2", "同一事实")

	w, err := ApplyDeclaration(st, "in_1", run.ID, applyLine("w", "已撤回观察", 0), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.WithdrawFact(w.FactID, "operator", run.ID, "记录有误"); err != nil {
		t.Fatal(err)
	}
	before = len(st.ListFacts("in_1", 0))
	premiseErr("withdrawn fact", premiseDecl("d-withdrawn", "D", []model.Premise{{FactID: w.FactID, ClaimVersion: 1}}), w.FactID, "已撤回", "v1")

	historical, err := ApplyDeclaration(st, "in_1", run.ID, premiseDecl("e", "引用历史版本", []model.Premise{{FactID: a.FactID, ClaimVersion: 1}}), nil)
	if err != nil {
		t.Fatalf("historical premise rejected: %v", err)
	}
	if len(historical.Warnings) != 1 || !strings.Contains(historical.Warnings[0], a.FactID) ||
		!strings.Contains(historical.Warnings[0], "v1") || !strings.Contains(historical.Warnings[0], "v2") {
		t.Fatalf("historical premises warning = %v", historical.Warnings)
	}
	e, _ := st.FactByID(historical.FactID)
	if len(e.Premises) != 1 || e.Premises[0].FactID != a.FactID || e.Premises[0].ClaimVersion != 1 {
		t.Fatalf("historical premise was rebound: %+v", e.Premises)
	}
	oldE, ok := st.FactAtClaim(e.ID, 1)
	if !ok || len(oldE.Premises) != 1 || oldE.Premises[0].ClaimVersion != 1 {
		t.Fatalf("claimed premise version not replayed: %+v ok=%v", oldE, ok)
	}

	before = len(st.ListFacts("in_1", 0))
	_, err = ApplyDeclaration(st, "in_1", run.ID, premiseDecl("e", "引用历史版本", []model.Premise{{FactID: e.ID, ClaimVersion: 1}}), nil)
	if err == nil || !errors.Is(err, ErrInvalidDeclaration) || !strings.Contains(err.Error(), e.ID) || !strings.Contains(err.Error(), "自身") {
		t.Fatalf("self reference error = %v", err)
	}
	if got, _ := st.FactByID(e.ID); got.ClaimVersion != 1 || len(got.Premises) != 1 || got.Premises[0].FactID != a.FactID {
		t.Fatalf("rejected self reference changed the fact: %+v", got)
	}
	if got := len(st.ListFacts("in_1", 0)); got != before {
		t.Fatalf("self-reference rejection stored a fact: %d -> %d", before, got)
	}
}

func TestLegacyFactOmittedPremisesRemainUnrecordedUntilExplicitlyCleared(t *testing.T) {
	st := openApplyLedger(t)
	run := applyRun(t, st, 0)
	legacy := applyLine("legacy", "旧断言", 0)
	first := mustApply(t, st, run.ID, legacy)
	old, _ := st.FactByID(first.FactID)
	if old.PremisesRecorded || old.Premises != nil || old.ClaimVersion != 1 {
		t.Fatalf("legacy fact = %+v", old)
	}
	again, err := ApplyDeclaration(st, "in_1", run.ID, legacy, nil)
	if err != nil || again.Changed {
		t.Fatalf("legacy re-declare = %+v err=%v, want unchanged", again, err)
	}
	kept, _ := st.FactByID(first.FactID)
	if kept.PremisesRecorded || kept.Premises != nil || kept.ClaimVersion != 1 || kept.ClaimHash != old.ClaimHash {
		t.Fatalf("legacy fact was backfilled on re-declare: %+v", kept)
	}
	clearedDF := premiseDecl("legacy", "旧断言", []model.Premise{})
	cleared, err := ApplyDeclaration(st, "in_1", run.ID, clearedDF, nil)
	if err != nil || !cleared.Changed {
		t.Fatalf("explicit empty on legacy = %+v err=%v", cleared, err)
	}
	current, _ := st.FactByID(first.FactID)
	if current.ClaimVersion != 2 || !current.PremisesRecorded || len(current.Premises) != 0 || current.ClaimHash == old.ClaimHash {
		t.Fatalf("explicit empty legacy fact = %+v", current)
	}
	history, ok := st.FactAtClaim(first.FactID, 1)
	if !ok || history.PremisesRecorded || history.Premises != nil || history.ClaimHash != old.ClaimHash {
		t.Fatalf("old assertion was rewritten: %+v ok=%v", history, ok)
	}
}

func TestPremisesInSameBatchAreRejectedAndFixedByNewBatch(t *testing.T) {
	st := openApplyLedger(t)
	run := applyRun(t, st, 0)
	x := premiseDecl("decl-x", "同批 X", nil)
	x.PremisesSet = false
	y := premiseDecl("decl-y", "同批 Y", []model.Premise{{FactID: "decl-x", ClaimVersion: 1}})
	batch := NewPremiseBatch([]DeclaredFact{x, y})
	xr, err := ApplyDeclarationBatch(st, "in_1", run.ID, x, nil, batch)
	if err != nil {
		t.Fatal(err)
	}
	batch.NoteCreated(xr.FactID)
	if _, err := ApplyDeclarationBatch(st, "in_1", run.ID, y, nil, batch); err == nil ||
		!strings.Contains(err.Error(), "本批") || !strings.Contains(err.Error(), "decl-x") {
		t.Fatalf("same-batch declaration identity error = %v", err)
	}
	y2 := premiseDecl("decl-y", "同批 Y", []model.Premise{{FactID: xr.FactID, ClaimVersion: 1}})
	if _, err := ApplyDeclarationBatch(st, "in_1", run.ID, y2, nil, batch); err == nil ||
		!strings.Contains(err.Error(), "本批") || !strings.Contains(err.Error(), xr.FactID) {
		t.Fatalf("same-batch created fact error = %v", err)
	}
	if n := len(st.ListFacts("in_1", 0)); n != 1 {
		t.Fatalf("same-batch rejection stored facts: %d", n)
	}
	after, err := ApplyDeclarationBatch(st, "in_1", run.ID, y2, nil, nil)
	if err != nil {
		t.Fatalf("subsequent batch still rejected: %v", err)
	}
	if got, _ := st.FactByID(after.FactID); len(got.Premises) != 1 || got.Premises[0].FactID != xr.FactID {
		t.Fatalf("subsequent batch premise = %+v", got.Premises)
	}
}

func TestPremisesSameBatchCorrectionIsRejectedEvenOnRetry(t *testing.T) {
	st := openApplyLedger(t)
	run := applyRun(t, st, 0)
	a := mustApply(t, st, run.ID, applyLine("a", "前置 A", 0))
	caseRoot := t.TempDir()
	work := filepath.Join(caseRoot, "in_1")
	lineA := `{"kind":"note","declaration_id":"a","title":"前置 A","summary":"前置 A 已更正"}`
	lineF := `{"kind":"note","declaration_id":"f","title":"同批引用","summary":"引用同批更正的 A","premises":[{"fact_id":"` + a.FactID + `","claim_version":1}]}`
	writeFile(t, filepath.Join(work, HandoffDir, HandoffFile), lineA+"\n"+lineF+"\n")
	g := &Ingestor{Store: st, MaxEvidence: 10}

	first := g.Settle("r_batch", "in_1", caseRoot, work, time.Now().Add(-time.Minute))
	if first.Committed {
		t.Fatalf("same-batch premise reference unexpectedly committed: %+v", first)
	}
	if len(first.Pending) != 1 || first.Pending[0].DeclarationID != "f" {
		t.Fatalf("pending = %+v, want only f", first.Pending)
	}
	if !strings.Contains(strings.Join(first.Pending[0].Reasons, " "), "本批") {
		t.Fatalf("pending reasons do not explain same-batch reference: %v", first.Pending[0].Reasons)
	}
	for _, f := range st.ListFacts("in_1", 0) {
		if f.Title == "同批引用" {
			t.Fatalf("same-batch reference stored a fact: %+v", f)
		}
	}
	if got, _ := st.FactByID(a.FactID); got.ClaimVersion != 2 {
		t.Fatalf("same batch correction A = v%d, want v2", got.ClaimVersion)
	}

	second := g.Settle("r_batch", "in_1", caseRoot, work, time.Now().Add(-time.Minute))
	if second.Committed || len(second.Pending) != 1 || second.Pending[0].DeclarationID != "f" {
		t.Fatalf("retry allowed same-batch reference: %+v", second)
	}
	for _, f := range st.ListFacts("in_1", 0) {
		if f.Title == "同批引用" {
			t.Fatalf("retry stored a same-batch reference: %+v", f)
		}
	}

	if err := os.WriteFile(filepath.Join(work, HandoffDir, HandoffFile), []byte(lineA+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	fixed := g.Settle("r_batch", "in_1", caseRoot, work, time.Now().Add(-time.Minute))
	if !fixed.Committed {
		t.Fatalf("split batch did not commit: %+v", fixed)
	}
	next := mustApply(t, st, run.ID, premiseDecl("f", "下一批引用", []model.Premise{{FactID: a.FactID, ClaimVersion: 1}}))
	if len(next.Warnings) != 1 || !strings.Contains(next.Warnings[0], "v2") {
		t.Fatalf("next batch historical warning = %v", next.Warnings)
	}
}

func TestReadDeclaredCarriesOmittedPremisesAndClearsExplicitEmpty(t *testing.T) {
	casesRoot := t.TempDir()
	dir := filepath.Join(casesRoot, "in_1")
	writeFile(t, filepath.Join(dir, HandoffDir, HandoffFile),
		`{"kind":"note","declaration_id":"d","title":"D","premises":[{"fact_id":"f_a","claim_version":1}]}`+"\n"+
			`{"kind":"note","declaration_id":"d","title":"D","summary":"补说明"}`+"\n")
	d, err := ReadDeclared(casesRoot, dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Facts) != 1 || !d.Facts[0].PremisesSet || len(d.Facts[0].Premises) != 1 || d.Facts[0].Premises[0].FactID != "f_a" {
		t.Fatalf("omitted premises were not carried forward: %+v", d.Facts)
	}
	dir2 := filepath.Join(casesRoot, "in_2")
	writeFile(t, filepath.Join(dir2, HandoffDir, HandoffFile),
		`{"kind":"note","declaration_id":"d","title":"D","premises":[{"fact_id":"f_a","claim_version":1}]}`+"\n"+
			`{"kind":"note","declaration_id":"d","title":"D","premises":[]}`+"\n")
	cleared, err := ReadDeclared(casesRoot, dir2)
	if err != nil {
		t.Fatal(err)
	}
	if len(cleared.Facts) != 1 || !cleared.Facts[0].PremisesSet || len(cleared.Facts[0].Premises) != 0 {
		t.Fatalf("explicit empty premises were not kept: %+v", cleared.Facts)
	}
}

func TestStructuredPremisesNormalizeAndRejectInvalid(t *testing.T) {
	df := DeclaredFact{
		Kind: "note", Title: "结构化推导", DeclarationID: "sd-1",
		PremisesSet: true, Premises: []model.Premise{{FactID: " f_b ", ClaimVersion: 1}, {FactID: "f_a", ClaimVersion: 2}, {FactID: "f_b", ClaimVersion: 1}},
	}
	if _, err := NormalizeStructured(&df, t.TempDir(), t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if !df.PremisesSet || len(df.Premises) != 2 || df.Premises[0].FactID != "f_a" || df.Premises[1].FactID != "f_b" {
		t.Fatalf("structured premises = %+v set=%v", df.Premises, df.PremisesSet)
	}
	for _, tc := range []struct {
		name  string
		prem  []model.Premise
		wants []string
	}{
		{"missing version", []model.Premise{{FactID: "f_a", ClaimVersion: 0}}, []string{"f_a", "claim_version"}},
		{"same fact two versions", []model.Premise{{FactID: "f_a", ClaimVersion: 1}, {FactID: "f_a", ClaimVersion: 2}}, []string{"f_a", "v1", "v2", "同一事实"}},
		{"empty fact id", []model.Premise{{FactID: " ", ClaimVersion: 1}}, []string{"fact_id"}},
	} {
		bad := DeclaredFact{Kind: "note", Title: "坏前提", DeclarationID: "sd-bad", PremisesSet: true, Premises: tc.prem}
		_, err := NormalizeStructured(&bad, t.TempDir(), t.TempDir())
		if err == nil || !errors.Is(err, ErrInvalidDeclaration) {
			t.Fatalf("%s: error = %v", tc.name, err)
		}
		for _, want := range tc.wants {
			if !strings.Contains(err.Error(), want) {
				t.Fatalf("%s: error %q missing %q", tc.name, err, want)
			}
		}
	}
	omitted := DeclaredFact{Kind: "note", Title: "未写前提", DeclarationID: "sd-omit"}
	if _, err := NormalizeStructured(&omitted, t.TempDir(), t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if omitted.PremisesSet || omitted.Premises != nil {
		t.Fatalf("omitted structured premises became explicit: %+v", omitted.Premises)
	}
	explicit := DeclaredFact{Kind: "note", Title: "显式空前提", DeclarationID: "sd-empty", PremisesSet: true, Premises: []model.Premise{}}
	if _, err := NormalizeStructured(&explicit, t.TempDir(), t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if !explicit.PremisesSet || len(explicit.Premises) != 0 {
		t.Fatalf("explicit empty structured premises = %+v set=%v", explicit.Premises, explicit.PremisesSet)
	}
	withFrom := DeclaredFact{
		Kind: "note", Title: "旧字段", DeclarationID: "sd-from", FromFactIDs: []string{"f_a"},
		PremisesSet: true, Premises: []model.Premise{{FactID: "f_b", ClaimVersion: 1}},
	}
	warnings, err := NormalizeStructured(&withFrom, t.TempDir(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if len(withFrom.FromFactIDs) != 0 || !strings.Contains(strings.Join(warnings, " "), "from_fact_ids") {
		t.Fatalf("from_fact_ids on fact = %v warnings=%v", withFrom.FromFactIDs, warnings)
	}
	if len(withFrom.Premises) != 1 || withFrom.Premises[0].FactID != "f_b" {
		t.Fatalf("premises were conflated with from_fact_ids: %+v", withFrom.Premises)
	}
}

func TestUnchangedPremiseDeclarationIsIdempotentAfterPremiseWithdrawn(t *testing.T) {
	st := openApplyLedger(t)
	run := applyRun(t, st, 0)
	a := mustApply(t, st, run.ID, applyLine("a", "前置 A", 0))
	df := premiseDecl("d", "推导 D", []model.Premise{{FactID: a.FactID, ClaimVersion: 1}})
	d := mustApply(t, st, run.ID, df)
	if _, err := st.WithdrawFact(a.FactID, "operator", run.ID, "前置证据有误"); err != nil {
		t.Fatal(err)
	}

	again := premiseDecl("d", "推导 D", []model.Premise{{FactID: a.FactID, ClaimVersion: 1}})
	batch := NewPremiseBatch([]DeclaredFact{again})
	res, err := ApplyDeclarationBatch(st, "in_1", run.ID, again, nil, batch)
	if err != nil {
		t.Fatalf("unchanged declaration referencing withdrawn premise was rejected: %v", err)
	}
	if res.Changed || res.FactID != d.FactID {
		t.Fatalf("unchanged resubmission = %+v, want unchanged %s", res, d.FactID)
	}
	if len(res.Warnings) != 0 {
		t.Fatalf("unchanged resubmission warnings = %v, want none for current-version premise", res.Warnings)
	}
	kept, _ := st.FactByID(d.FactID)
	if kept.ClaimVersion != 1 || len(kept.Premises) != 1 || kept.Premises[0].FactID != a.FactID || kept.Premises[0].ClaimVersion != 1 {
		t.Fatalf("unchanged fact was rewritten: %+v", kept)
	}

	changed := premiseDecl("d", "推导 D 已更正", []model.Premise{{FactID: a.FactID, ClaimVersion: 1}})
	_, err = ApplyDeclarationBatch(st, "in_1", run.ID, changed, nil, NewPremiseBatch([]DeclaredFact{changed}))
	if err == nil || !errors.Is(err, ErrInvalidDeclaration) || !strings.Contains(err.Error(), "已撤回") {
		t.Fatalf("changed declaration with withdrawn premise error = %v, want ErrInvalidDeclaration naming withdrawn", err)
	}
	if kept, _ := st.FactByID(d.FactID); kept.ClaimVersion != 1 || kept.Title != "推导 D" {
		t.Fatalf("rejected changed declaration mutated the fact: %+v", kept)
	}
}

func TestUnchangedPremiseDeclarationStillWarnsAboutHistoricalVersion(t *testing.T) {
	st := openApplyLedger(t)
	run := applyRun(t, st, 0)
	a := mustApply(t, st, run.ID, applyLine("a", "前置 A", 0))
	df := premiseDecl("d", "推导 D", []model.Premise{{FactID: a.FactID, ClaimVersion: 1}})
	d := mustApply(t, st, run.ID, df)
	if _, err := ApplyDeclaration(st, "in_1", run.ID, applyLine("a", "前置 A 已更正", 0), nil); err != nil {
		t.Fatal(err)
	}

	again := premiseDecl("d", "推导 D", []model.Premise{{FactID: a.FactID, ClaimVersion: 1}})
	res, err := ApplyDeclarationBatch(st, "in_1", run.ID, again, nil, NewPremiseBatch([]DeclaredFact{again}))
	if err != nil {
		t.Fatalf("unchanged historical-premise declaration was rejected: %v", err)
	}
	if res.Changed || res.FactID != d.FactID {
		t.Fatalf("unchanged resubmission = %+v, want unchanged %s", res, d.FactID)
	}
	if len(res.Warnings) != 1 || !strings.Contains(res.Warnings[0], a.FactID) ||
		!strings.Contains(res.Warnings[0], "v1") || !strings.Contains(res.Warnings[0], "v2") {
		t.Fatalf("unchanged historical-premise warnings = %v, want the historical version warning", res.Warnings)
	}
	if kept, _ := st.FactByID(d.FactID); kept.ClaimVersion != 1 || kept.Premises[0].ClaimVersion != 1 {
		t.Fatalf("unchanged fact was rebound: %+v", kept)
	}
}
