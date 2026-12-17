package store

import (
	"encoding/json"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/kksty/saker/internal/model"
)

// A document save is a new revision of one row, and the revision history is the
// ledger's own version journal: after a restart the current revision and every
// older one must still be readable. This is the whole audit story for the
// documents, so it is pinned here rather than in an API test.
func TestDocumentRevisionsSurviveReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ledger.sqlite")
	st, err := OpenSQLite(path)
	if err != nil {
		t.Fatal(err)
	}
	first, err := st.SaveDocument(0, DocumentScope, "10.0.0.0/24", "operator")
	if err != nil || first.Revision != 1 {
		t.Fatalf("first save = %+v, %v", first, err)
	}
	second, err := st.SaveDocument(1, DocumentScope, "10.0.0.0/24, 192.168.1.0/24", "operator")
	if err != nil || second.Revision != 2 {
		t.Fatalf("second save = %+v, %v", second, err)
	}
	if _, err := st.SaveDocument(1, DocumentScope, "stale", "operator"); err != ErrDocumentConflict {
		t.Fatalf("stale revision = %v, want ErrDocumentConflict", err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	reopened, err := OpenSQLite(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	cur, ok := reopened.Document(DocumentScope)
	if !ok || cur.Revision != 2 || cur.Text != "10.0.0.0/24, 192.168.1.0/24" {
		t.Fatalf("current document after reopen = %+v (ok=%v)", cur, ok)
	}
	old, ok := reopened.DocumentRevision(DocumentScope, 1)
	if !ok || old.Text != "10.0.0.0/24" {
		t.Fatalf("revision 1 after reopen = %+v (ok=%v)", old, ok)
	}
	if n := len(reopened.History("document", DocumentScope)); n != 2 {
		t.Fatalf("history rows after reopen = %d, want 2", n)
	}
}

// The goal document edits the goal itself in the same transaction as the
// revision bump, so the two cannot disagree.
func TestGoalDocumentEditsTheGoalAndBumpsRevision(t *testing.T) {
	st, err := OpenSQLite(filepath.Join(t.TempDir(), "ledger.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	g, err := st.AddGoal(model.Goal{Statement: "拿到管理员权限"})
	if err != nil {
		t.Fatal(err)
	}
	rev := st.GoalRevision(g.ID)
	doc, err := st.SaveGoalDocument(rev, g.ID, "拿到数据库读写权限", "", "", "", "operator")
	if err != nil || doc.Revision != rev+1 || doc.GoalID != g.ID {
		t.Fatalf("goal document = %+v, %v", doc, err)
	}
	if got := st.GoalRevision(g.ID); got != rev+1 {
		t.Fatalf("goal revision after edit = %d, want %d", got, rev+1)
	}
	for _, goal := range st.Goals() {
		if goal.ID == g.ID && goal.Statement != "拿到数据库读写权限" {
			t.Fatalf("goal statement = %q, want the document text", goal.Statement)
		}
	}
	// A stale revision is refused and changes nothing.
	if _, err := st.SaveGoalDocument(rev, g.ID, "别的目标", "", "", "", "operator"); err != ErrDocumentConflict {
		t.Fatalf("stale goal save = %v, want ErrDocumentConflict", err)
	}
}

// manifestList builds the A/B/C member list; the helper keeps the scenario
// lines readable.
func manifestABC() *model.CoverageManifest {
	return &model.CoverageManifest{
		Mode:   model.CoverageModeAll,
		Source: "goal-document@v1",
		Members: []model.CoverageMember{
			{Key: "10.0.0.5|endpoint|/c"},
			{Key: "10.0.0.5|endpoint|/a", Label: "接口 A"},
			{Key: "10.0.0.5|endpoint|/b"},
		},
	}
}

// stampFixture stamps the goal with one cited fact so a later edit has receipt
// fields to clear. byRun names the stamping round ("r_cmd") or is empty for
// the operator's manual pin; the edit path must treat both the same way.
func stampFixture(t *testing.T, st *Store, g model.Goal, byRun string) {
	t.Helper()
	e, err := st.AddEvidence(model.Evidence{ID: "e_stamp", URI: "in_1/proof.txt", Name: "proof.txt"})
	if err != nil {
		t.Fatal(err)
	}
	f, err := st.AddFact(model.Fact{ID: "f_stamp", Kind: "vuln", Title: "结论", EvidenceIDs: []string{e.ID}})
	if err != nil {
		t.Fatal(err)
	}
	// The stamp carries a real receipt object: the edit path must clear it
	// (ReopenGoal semantics), and a nil fixture would make that vacuous.
	if _, err := st.PinGoalByRun(g.ID, e.ID, "证据足以证明", []string{f.ID}, byRun, &model.CoverageReceipt{Note: "夹具回执"}); err != nil {
		t.Fatal(err)
	}
}

// goalByID returns the stored goal row.
func goalByID(t *testing.T, st *Store, id string) model.Goal {
	t.Helper()
	for _, g := range st.Goals() {
		if g.ID == id {
			return g
		}
	}
	t.Fatalf("goal %s missing", id)
	return model.Goal{}
}

// The manifest is saved with the goal document and versioned separately from
// the goal revision: content edits keep the manifest revision, manifest edits
// move both and clear the completion receipt, an identical manifest (same
// members in a different order) writes nothing, and clearing then re-setting
// restarts the manifest revision at 1.
func TestGoalManifestSaveClearAndRevision(t *testing.T) {
	st, err := OpenSQLite(filepath.Join(t.TempDir(), "ledger.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	g, err := st.AddGoal(model.Goal{Statement: "覆盖 A、B、C 三个接口"})
	if err != nil {
		t.Fatal(err)
	}

	// First manifest: revision 1.
	rev := st.GoalRevision(g.ID)
	doc, err := st.SaveGoalDocumentWithManifest(rev, g.ID, "覆盖 A、B、C 三个接口", "", "", "", "operator", manifestABC(), true)
	if err != nil || doc.Revision != rev+1 {
		t.Fatalf("manifest save = %+v, %v", doc, err)
	}
	saved := goalByID(t, st, g.ID)
	if saved.CoverageManifest == nil || saved.CoverageManifest.Revision != 1 {
		t.Fatalf("first manifest = %+v, want revision 1", saved.CoverageManifest)
	}
	if got := st.GoalRevision(g.ID); got != rev+1 {
		t.Fatalf("goal revision = %d, want %d", got, rev+1)
	}

	// Stamp, then edit only the statement: the manifest (and its revision)
	// carries over while the stamp is withdrawn exactly like ReopenGoal —
	// including the receipt object and the stamping run — and the stamped
	// history row keeps the receipt it was stamped with.
	stampFixture(t, st, g, "r_cmd")
	stampedRev := st.GoalRevision(g.ID)
	rev = st.GoalRevision(g.ID)
	doc, err = st.SaveGoalDocumentWithManifest(rev, g.ID, "覆盖 A、B、C 三个接口（改）", "", "", "", "operator", nil, false)
	if err != nil || doc.Revision != rev+1 {
		t.Fatalf("statement save = %+v, %v", doc, err)
	}
	saved = goalByID(t, st, g.ID)
	if saved.CoverageManifest == nil || saved.CoverageManifest.Revision != 1 {
		t.Fatalf("statement edit moved the manifest: %+v", saved.CoverageManifest)
	}
	if saved.Met || saved.EvidenceID != "" || saved.Note != "" || saved.From != nil || saved.CompletedAt != nil || saved.ReceiptStale {
		t.Fatalf("statement edit kept the old receipt: %+v", saved)
	}
	if saved.Coverage != nil || saved.MetByRun != "" {
		t.Fatalf("statement edit kept the withdrawn stamp: coverage %+v met_by_run %q", saved.Coverage, saved.MetByRun)
	}
	// The stamped revision in the history still carries its own receipt.
	for _, c := range st.History("goal", g.ID) {
		if c.Version != stampedRev {
			continue
		}
		var stamped model.Goal
		if err := json.Unmarshal(c.Value, &stamped); err != nil {
			t.Fatal(err)
		}
		if !stamped.Met || stamped.Coverage == nil || stamped.MetByRun != "r_cmd" {
			t.Fatalf("stamped history row lost its receipt: met %v coverage %+v by %q", stamped.Met, stamped.Coverage, stamped.MetByRun)
		}
		break
	}

	// Stamp again, then change only the manifest members: both revisions move
	// and the stamp is withdrawn again.
	stampFixture(t, st, g, "r_cmd")
	rev = st.GoalRevision(g.ID)
	next := manifestABC()
	next.Members = append(next.Members, model.CoverageMember{Key: "10.0.0.5|endpoint|/d"})
	doc, err = st.SaveGoalDocumentWithManifest(rev, g.ID, "覆盖 A、B、C 三个接口（改）", "", "", "", "operator", next, true)
	if err != nil || doc.Revision != rev+1 {
		t.Fatalf("manifest-only save = %+v, %v", doc, err)
	}
	saved = goalByID(t, st, g.ID)
	if saved.CoverageManifest == nil || saved.CoverageManifest.Revision != 2 {
		t.Fatalf("manifest revision = %+v, want 2", saved.CoverageManifest)
	}
	if got := st.GoalRevision(g.ID); got != rev+1 {
		t.Fatalf("goal revision after manifest edit = %d, want %d", got, rev+1)
	}
	if saved.Met || saved.From != nil || saved.CompletedAt != nil {
		t.Fatalf("manifest edit kept the old receipt: %+v", saved)
	}
	if saved.Coverage != nil || saved.MetByRun != "" {
		t.Fatalf("manifest edit kept the withdrawn stamp: coverage %+v met_by_run %q", saved.Coverage, saved.MetByRun)
	}

	// The same manifest in a different order is the same manifest: nothing is
	// written and the stamp — receipt object and stamping run — survives.
	stampFixture(t, st, g, "r_cmd")
	rev = st.GoalRevision(g.ID)
	shuffled := manifestABC()
	shuffled.Members = []model.CoverageMember{
		{Key: "10.0.0.5|endpoint|/d"},
		{Key: "10.0.0.5|endpoint|/c"},
		{Key: "10.0.0.5|endpoint|/a", Label: "接口 A"},
		{Key: "10.0.0.5|endpoint|/b"},
	}
	doc, err = st.SaveGoalDocumentWithManifest(rev, g.ID, "覆盖 A、B、C 三个接口（改）", "", "", "", "operator", shuffled, true)
	if err != nil {
		t.Fatal(err)
	}
	if doc.Revision != rev || st.GoalRevision(g.ID) != rev {
		t.Fatalf("identical manifest moved the revision: doc %d goal %d, want %d", doc.Revision, st.GoalRevision(g.ID), rev)
	}
	saved = goalByID(t, st, g.ID)
	if !saved.Met {
		t.Fatal("an unchanged manifest save withdrew the receipt")
	}
	if saved.Coverage == nil || saved.MetByRun != "r_cmd" {
		t.Fatalf("unchanged manifest save disturbed the stamp: coverage %+v by %q", saved.Coverage, saved.MetByRun)
	}
	if saved.CoverageManifest == nil || saved.CoverageManifest.Revision != 2 {
		t.Fatalf("manifest = %+v, want revision kept at 2", saved.CoverageManifest)
	}

	// An explicit clear removes the manifest; setting it again restarts at 1.
	rev = st.GoalRevision(g.ID)
	if _, err := st.SaveGoalDocumentWithManifest(rev, g.ID, "覆盖 A、B、C 三个接口（改）", "", "", "", "operator", nil, true); err != nil {
		t.Fatal(err)
	}
	if saved = goalByID(t, st, g.ID); saved.CoverageManifest != nil {
		t.Fatalf("explicit clear kept a manifest: %+v", saved.CoverageManifest)
	}
	rev = st.GoalRevision(g.ID)
	if _, err := st.SaveGoalDocumentWithManifest(rev, g.ID, "覆盖 A、B、C 三个接口（改）", "", "", "", "operator", manifestABC(), true); err != nil {
		t.Fatal(err)
	}
	if saved = goalByID(t, st, g.ID); saved.CoverageManifest == nil || saved.CoverageManifest.Revision != 1 {
		t.Fatalf("re-created manifest = %+v, want revision 1", saved.CoverageManifest)
	}

	// A failed normalization leaves the ledger unchanged.
	rev = st.GoalRevision(g.ID)
	before := goalByID(t, st, g.ID).CoverageManifest
	bad := manifestABC()
	bad.Members[0].Key = "10.0.0.5|endpoint|a"
	if _, err := st.SaveGoalDocumentWithManifest(rev, g.ID, "覆盖 A、B、C 三个接口（改）", "", "", "", "operator", bad, true); err == nil {
		t.Fatal("invalid manifest accepted")
	}
	if got := st.GoalRevision(g.ID); got != rev {
		t.Fatalf("failed manifest save moved the revision: %d, want %d", got, rev)
	}
	if got := goalByID(t, st, g.ID).CoverageManifest; !reflect.DeepEqual(got, before) {
		t.Fatalf("failed manifest save changed the manifest: %+v → %+v", before, got)
	}
}

// Snapshots must own every mutable field: mutating a returned goal's manifest
// or receipt rows must not touch the ledger's in-memory copy.
func TestDetachGoalIsolatesManifestAndReceiptRows(t *testing.T) {
	st, err := OpenSQLite(filepath.Join(t.TempDir(), "ledger.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	g, err := st.AddGoal(model.Goal{Statement: "覆盖清单"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.SaveGoalDocumentWithManifest(st.GoalRevision(g.ID), g.ID, "覆盖清单", "", "", "", "operator", manifestABC(), true); err != nil {
		t.Fatal(err)
	}
	e, err := st.AddEvidence(model.Evidence{ID: "e_iso", URI: "in_1/proof.txt", Name: "proof.txt"})
	if err != nil {
		t.Fatal(err)
	}
	f, err := st.AddFact(model.Fact{ID: "f_iso", Kind: "vuln", Title: "结论", EvidenceIDs: []string{e.ID}})
	if err != nil {
		t.Fatal(err)
	}
	receipt := &model.CoverageReceipt{
		TotalKnown: true, Total: 1, Covered: 1,
		Full: []model.ReceiptItem{{Key: "10.0.0.5|endpoint|/a", Fact: f.ID, Reason: "原件完整（摘要校验通过）", EvidenceIDs: []string{e.ID}}},
		Manifest: &model.ManifestReceipt{
			Mode: model.CoverageModeAll, Source: "goal-document@v1", Revision: 1,
			Total: 1, Observed: 1,
			Items:      []model.ReceiptItem{{Key: "10.0.0.5|endpoint|/a", Status: model.ReceiptObserved, Fact: f.ID, EvidenceIDs: []string{e.ID}}},
			Exclusions: []model.ReceiptItem{{Key: "10.0.0.5|endpoint|/b", Status: model.ReceiptExcluded, Reason: "豁免", EvidenceIDs: []string{e.ID}}},
		},
	}
	if _, err := st.PinGoalByRun(g.ID, e.ID, "证据足以证明", []string{f.ID}, "", receipt); err != nil {
		t.Fatal(err)
	}

	read := goalByID(t, st, g.ID)
	read.CoverageManifest.Members[0].Key = "mutated|endpoint|/x"
	read.CoverageManifest.Excluded = append(read.CoverageManifest.Excluded, model.CoverageExclusion{Key: "extra", Reason: "extra"})
	read.Coverage.Manifest.Items[0].EvidenceIDs[0] = "mutated"
	read.Coverage.Manifest.Exclusions[0].EvidenceIDs = nil
	read.Coverage.Manifest.Items[0].Fact = "mutated"
	read.Coverage.Full[0].EvidenceIDs[0] = "mutated"

	fresh := goalByID(t, st, g.ID)
	if fresh.CoverageManifest.Members[0].Key != "10.0.0.5|endpoint|/a" ||
		len(fresh.CoverageManifest.Excluded) != 0 {
		t.Fatalf("manifest leaked through detach: %+v", fresh.CoverageManifest)
	}
	if fresh.Coverage.Manifest.Items[0].EvidenceIDs[0] != e.ID ||
		fresh.Coverage.Manifest.Exclusions[0].EvidenceIDs[0] != e.ID ||
		fresh.Coverage.Manifest.Items[0].Fact != f.ID ||
		fresh.Coverage.Full[0].EvidenceIDs[0] != e.ID {
		t.Fatalf("receipt rows leaked through detach: %+v / %+v", fresh.Coverage.Manifest, fresh.Coverage.Full)
	}
}

// An already stamped goal must not become editable via the current document.
func TestCurrentGoalDocumentSkipsMet(t *testing.T) {
	st, err := OpenSQLite(filepath.Join(t.TempDir(), "ledger.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	first, err := st.AddGoal(model.Goal{Statement: "first"})
	if err != nil {
		t.Fatal(err)
	}
	stampFixture(t, st, first, "r_cmd")
	if _, _, ok := st.CurrentGoal(); ok {
		t.Fatal("stamped goal still selected")
	}
	if _, err := st.SaveCurrentGoalStatement(st.GoalRevision(first.ID), first.ID, "changed", "operator"); err != ErrDocumentConflict {
		t.Fatal(err)
	}
	next, err := st.AddGoal(model.Goal{Statement: "next"})
	if err != nil {
		t.Fatal(err)
	}
	if got, _, ok := st.CurrentGoal(); !ok || got.ID != next.ID {
		t.Fatal(got)
	}
}
