package api

// The acceptance manifest is saved with the goal definition: create may attach
// one, the goal editor replaces/clears/keeps it with the usual three-state
// field semantics, and every revision row keeps the manifest and receipt it
// was stamped with. A manifest change moves the goal revision (so the commander
// is woken) and bumps the manifest's own server-owned revision.

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

// manifestGoalRow mirrors the listGoals row shape in tests.
type manifestGoalRow struct {
	model.Goal
	Revision uint64 `json:"revision"`
}

func manifestABCBody() map[string]any {
	return map[string]any{
		"mode":   "all",
		"source": "goal-document@v1",
		"members": []map[string]any{
			{"key": "10.0.0.5|endpoint|/c"},
			{"key": "10.0.0.5|endpoint|/a", "label": "接口 A"},
			{"key": "10.0.0.5|endpoint|/b"},
		},
	}
}

// Create attaches the manifest at revision 1, the list returns it together
// with the goal revision, and the update endpoint handles the three states:
// omitted keeps the manifest, null clears it, an object replaces it. An
// invalid manifest is refused with 400 and changes nothing, and a missing
// revision is still a conflict.
func TestGoalManifestCreateListAndUpdateThreeStates(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	s := New(st, nil, t.TempDir(), t.TempDir())

	rec := call(t, s, http.MethodPost, "/api/goals", map[string]any{
		"statement":         "覆盖 A、B、C 三个接口",
		"coverage_manifest": manifestABCBody(),
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create with manifest = %d %s", rec.Code, rec.Body.String())
	}
	var created model.Goal
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if created.CoverageManifest == nil || created.CoverageManifest.Revision != 1 {
		t.Fatalf("created manifest = %+v, want revision 1", created.CoverageManifest)
	}
	if len(created.CoverageManifest.Members) != 3 || created.CoverageManifest.Members[0].Key != "10.0.0.5|endpoint|/a" {
		t.Fatalf("created members = %+v, want sorted keys", created.CoverageManifest.Members)
	}

	listGoals := func() manifestGoalRow {
		t.Helper()
		list := call(t, s, http.MethodGet, "/api/goals", nil)
		if list.Code != http.StatusOK {
			t.Fatalf("list goals = %d %s", list.Code, list.Body.String())
		}
		var out struct {
			Goals []manifestGoalRow `json:"goals"`
		}
		if err := json.Unmarshal(list.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		for _, row := range out.Goals {
			if row.ID == created.ID {
				return row
			}
		}
		t.Fatal("created goal missing from the list")
		return manifestGoalRow{}
	}
	row := listGoals()
	if row.Revision != st.GoalRevision(created.ID) {
		t.Fatalf("list revision = %d, want the goal revision %d", row.Revision, st.GoalRevision(created.ID))
	}
	if row.CoverageManifest == nil || row.CoverageManifest.Revision != 1 {
		t.Fatalf("listed manifest = %+v, want revision 1", row.CoverageManifest)
	}

	update := func(body map[string]any) {
		t.Helper()
		rec := call(t, s, http.MethodPost, "/api/goals/"+created.ID+"/update", body)
		if rec.Code != http.StatusOK {
			t.Fatalf("update = %d %s", rec.Code, rec.Body.String())
		}
	}
	current := func() uint64 { return st.GoalRevision(created.ID) }
	manifestOf := func() *model.CoverageManifest { return s.goalByID(created.ID).CoverageManifest }

	// Omitted: the manifest carries over untouched.
	update(map[string]any{"statement": "覆盖 A、B、C 三个接口", "revision": current()})
	if m := manifestOf(); m == nil || m.Revision != 1 || len(m.Members) != 3 {
		t.Fatalf("omitted manifest field changed the manifest: %+v", m)
	}

	// Explicit null: the manifest is removed.
	update(map[string]any{"statement": "覆盖 A、B、C 三个接口", "revision": current(), "coverage_manifest": nil})
	if m := manifestOf(); m != nil {
		t.Fatalf("null did not clear the manifest: %+v", m)
	}

	// Object: replaced, and the revision restarts at 1 after the clear.
	update(map[string]any{"statement": "覆盖 A、B、C 三个接口", "revision": current(), "coverage_manifest": manifestABCBody()})
	if m := manifestOf(); m == nil || m.Revision != 1 {
		t.Fatalf("re-created manifest = %+v, want revision 1", m)
	}
	// Replacing it again without a clear moves the revision to 2.
	next := manifestABCBody()
	next["members"] = []map[string]any{{"key": "10.0.0.5|endpoint|/a"}, {"key": "10.0.0.5|endpoint|/b"}}
	update(map[string]any{"statement": "覆盖 A、B、C 三个接口", "revision": current(), "coverage_manifest": next})
	if m := manifestOf(); m == nil || m.Revision != 2 || len(m.Members) != 2 {
		t.Fatalf("replaced manifest = %+v, want revision 2 with two members", m)
	}

	// Invalid manifest: 400, the ledger keeps the previous manifest and revision.
	before := manifestOf()
	rev := current()
	bad := map[string]any{"statement": "覆盖 A、B、C 三个接口", "revision": rev, "coverage_manifest": map[string]any{
		"mode": "scope", "source": "x", "members": []map[string]any{{"key": "10.0.0.5|endpoint|/a"}},
	}}
	if rec := call(t, s, http.MethodPost, "/api/goals/"+created.ID+"/update", bad); rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid manifest update = %d %s", rec.Code, rec.Body.String())
	}
	if got := current(); got != rev {
		t.Fatalf("invalid manifest moved the goal revision: %d, want %d", got, rev)
	}
	if m := manifestOf(); !reflect.DeepEqual(m, before) {
		t.Fatalf("invalid manifest changed the stored manifest: %+v → %+v", before, m)
	}

	// A missing revision is still a conflict, manifest or not.
	noRev := call(t, s, http.MethodPost, "/api/goals/"+created.ID+"/update", map[string]any{"statement": "另一个终点"})
	if noRev.Code != http.StatusConflict {
		t.Fatalf("update without revision = %d %s", noRev.Code, noRev.Body.String())
	}

	// Clearing the manifest is a real change while one exists; clearing again
	// on a manifest-less goal is a no-op write.
	rev = current()
	update(map[string]any{"statement": "覆盖 A、B、C 三个接口", "revision": rev, "coverage_manifest": nil})
	if got := current(); got != rev+1 {
		t.Fatalf("clearing the manifest did not move the revision: %d, want %d", got, rev+1)
	}
	if m := manifestOf(); m != nil {
		t.Fatalf("clear left a manifest: %+v", m)
	}
	rev = current()
	update(map[string]any{"statement": "覆盖 A、B、C 三个接口", "revision": rev, "coverage_manifest": nil})
	if got := current(); got != rev {
		t.Fatalf("clearing an absent manifest moved the revision: %d, want %d", got, rev)
	}
}

// An invalid manifest on create is a 400 and creates nothing.
func TestGoalManifestCreateRejectsInvalid(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	s := New(st, nil, t.TempDir(), t.TempDir())
	rec := call(t, s, http.MethodPost, "/api/goals", map[string]any{
		"statement": "覆盖清单",
		"coverage_manifest": map[string]any{
			"mode": "all", "source": "goal-document@v1",
			"members": []map[string]any{{"key": "10.0.0.5|endpoint|a"}},
		},
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid create manifest = %d %s", rec.Code, rec.Body.String())
	}
	if len(st.Goals()) != 0 {
		t.Fatalf("rejected create left a goal: %+v", st.Goals())
	}
	// Explicit null on create is the same as omitting the field.
	rec = call(t, s, http.MethodPost, "/api/goals", map[string]any{
		"statement": "覆盖清单", "coverage_manifest": nil,
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("null manifest create = %d %s", rec.Code, rec.Body.String())
	}
	var g model.Goal
	if err := json.Unmarshal(rec.Body.Bytes(), &g); err != nil {
		t.Fatal(err)
	}
	if g.CoverageManifest != nil {
		t.Fatalf("null manifest created a manifest: %+v", g.CoverageManifest)
	}
}

// Revisions come back in descending order, each with the manifest and receipt
// it had at that revision; an unknown goal id is a 404. The old receipt keeps
// the claim version it was stamped with after the cited fact moved on, and the
// reopened (stamp-cleared) revision shows no receipt at all. The response rows
// are the handler's own goalRevisionRow type, decoded in place.
func TestGoalRevisionsKeepTheirOwnManifestAndReceipt(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	s := New(st, nil, t.TempDir(), t.TempDir())

	rec := call(t, s, http.MethodPost, "/api/goals", map[string]any{
		"statement":         "覆盖 A、B、C 三个接口",
		"coverage_manifest": manifestABCBody(),
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create = %d %s", rec.Code, rec.Body.String())
	}
	var goal model.Goal
	if err := json.Unmarshal(rec.Body.Bytes(), &goal); err != nil {
		t.Fatal(err)
	}
	e, err := st.AddEvidence(model.Evidence{
		ID: "e_a", URI: "in_1/a.html", Name: "a.html",
		Conditions: &model.EvidenceConditions{Auth: model.AuthAnonymous},
	})
	if err != nil {
		t.Fatal(err)
	}
	factA, err := st.AddFact(model.Fact{
		ID: "f_a", IntentID: "in_1", Kind: "vuln", Title: "接口 A 有结果",
		EntityRef: "host:10.0.0.5", AppliesTo: &model.FactScope{Kind: model.ScopeEndpoint, Value: "/a"},
		ClaimForm: model.ClaimFormObservation,
		Tags:      []string{model.ResultDenied}, EvidenceIDs: []string{e.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	r1 := s.coverageReceipt(goal.ID, []string{factA.ID})
	// The commander run r_cmd makes this stamp; the revision row must name the
	// stamping run, not the definition author.
	if _, err := st.PinGoalByRun(goal.ID, e.ID, "A 有可归属结果", []string{factA.ID}, "r_cmd", r1); err != nil {
		t.Fatal(err)
	}
	stampedRev := st.GoalRevision(goal.ID)

	// Correct the fact: the assertion moves to version 2. The stamped receipt
	// must keep pointing at version 1.
	if _, err := st.UpdateFact(factA.ID, func(f *model.Fact) { f.Summary = "更正后的结论" }); err != nil {
		t.Fatal(err)
	}
	if factA.ClaimVersion != 1 {
		t.Fatalf("fixture fact claim version = %d, want 1", factA.ClaimVersion)
	}

	// The literal item-12 scenario: the goal definition is edited after the
	// stamp. Adding member /d moves the manifest to revision 2 — the first
	// stamped receipt must stay at revision 1 with its own member list.
	edited := *s.goalByID(goal.ID).CoverageManifest
	edited.Members = append(edited.Members, model.CoverageMember{Key: "10.0.0.5|endpoint|/d"})
	if _, err := st.SaveGoalDocumentWithManifest(st.GoalRevision(goal.ID), goal.ID, "覆盖 A、B、C 三个接口", "", "", "", "operator", &edited, true); err != nil {
		t.Fatal(err)
	}
	if m := s.goalByID(goal.ID).CoverageManifest; m == nil || m.Revision != 2 || len(m.Members) != 4 {
		t.Fatalf("edited manifest = %+v, want revision 2 with four members", m)
	}
	// The edit withdrew the stamp: the live row is unmet and carries no
	// receipt at all — the stale 3/3 answer must not sit next to 未达成.
	list := call(t, s, http.MethodGet, "/api/goals", nil)
	if list.Code != http.StatusOK {
		t.Fatalf("list goals = %d %s", list.Code, list.Body.String())
	}
	var rows struct {
		Goals []model.Goal `json:"goals"`
	}
	if err := json.Unmarshal(list.Body.Bytes(), &rows); err != nil {
		t.Fatal(err)
	}
	for _, row := range rows.Goals {
		if row.ID != goal.ID {
			continue
		}
		if row.Met || row.Coverage != nil {
			t.Fatalf("edited goal kept the withdrawn stamp: met %v coverage %+v", row.Met, row.Coverage)
		}
	}

	// Re-stamp on the corrected claim: a new receipt binding the new version
	// and the edited manifest. The manifest edit above already withdrew the
	// stamp (a definition edit withdraws the completion it invalidated), so
	// there is no stamp left to reopen — the re-stamp goes straight onto the
	// edited revision.
	if s.goalByID(goal.ID).Met {
		t.Fatal("a manifest edit must withdraw the stamp")
	}
	r2 := s.coverageReceipt(goal.ID, []string{factA.ID})
	if _, err := st.PinGoalByRun(goal.ID, e.ID, "更正后重新盖章", []string{factA.ID}, "", r2); err != nil {
		t.Fatal(err)
	}
	currentRev := st.GoalRevision(goal.ID)
	if currentRev <= stampedRev {
		t.Fatalf("revisions did not move: stamped %d current %d", stampedRev, currentRev)
	}

	if rec := call(t, s, http.MethodGet, "/api/goals/g_missing/revisions", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown goal revisions = %d %s", rec.Code, rec.Body.String())
	}

	rec = call(t, s, http.MethodGet, "/api/goals/"+goal.ID+"/revisions", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("revisions = %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Revisions []goalRevisionRow `json:"revisions"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	// Chain: create with manifest (1) → stamp by r_cmd (2) → manifest edit /d
	// by operator (3) → manual re-stamp (4). The fact correction does not move
	// the goal revision; the manifest edit withdraws the stamp instead of
	// leaving one to reopen.
	if len(out.Revisions) < 4 {
		t.Fatalf("revisions = %d rows, want the create/stamp/edit/restamp chain", len(out.Revisions))
	}
	for i := 1; i < len(out.Revisions); i++ {
		if out.Revisions[i-1].Revision <= out.Revisions[i].Revision {
			t.Fatalf("revisions not descending at %d: %d then %d", i, out.Revisions[i-1].Revision, out.Revisions[i].Revision)
		}
	}
	byRevision := map[uint64]goalRevisionRow{}
	for _, row := range out.Revisions {
		byRevision[row.Revision] = row
	}
	// The stamped revision keeps its own receipt: claim version 1 and the
	// manifest as it was then.
	old := byRevision[stampedRev]
	if old.CoverageReceipt == nil || old.CoverageReceipt.Manifest == nil {
		t.Fatalf("stamped revision lost its receipt: %+v", old.CoverageReceipt)
	}
	var oldA *model.ReceiptItem
	for i := range old.CoverageReceipt.Manifest.Items {
		if old.CoverageReceipt.Manifest.Items[i].Key == "10.0.0.5|endpoint|/a" {
			oldA = &old.CoverageReceipt.Manifest.Items[i]
		}
	}
	if oldA == nil || oldA.FactClaimVersion != 1 || oldA.Status != model.ReceiptObserved {
		t.Fatalf("old receipt member A = %+v, want observed at claim version 1", oldA)
	}
	if old.CoverageManifest == nil || old.CoverageManifest.Revision != 1 {
		t.Fatalf("stamped revision manifest = %+v, want revision 1", old.CoverageManifest)
	}
	// The old receipt is the one stamped against the old list: revision 1 with
	// three members, untouched by the later edit.
	if old.CoverageReceipt.Manifest.Revision != 1 || old.CoverageReceipt.Manifest.Total != 3 {
		t.Fatalf("old receipt manifest header = %d/%d, want revision 1 total 3",
			old.CoverageReceipt.Manifest.Revision, old.CoverageReceipt.Manifest.Total)
	}
	// The current revision carries the re-stamped receipt at the new claim
	// version, against the edited manifest: revision 2 with four members, the
	// new one missing.
	now := byRevision[currentRev]
	if now.CoverageReceipt == nil || now.CoverageReceipt.Manifest == nil {
		t.Fatalf("current revision lost its receipt: %+v", now.CoverageReceipt)
	}
	var nowA *model.ReceiptItem
	for i := range now.CoverageReceipt.Manifest.Items {
		if now.CoverageReceipt.Manifest.Items[i].Key == "10.0.0.5|endpoint|/a" {
			nowA = &now.CoverageReceipt.Manifest.Items[i]
		}
	}
	if nowA == nil || nowA.FactClaimVersion != 2 {
		t.Fatalf("current receipt member A = %+v, want claim version 2", nowA)
	}
	if now.CoverageReceipt.Manifest.Revision != 2 || now.CoverageReceipt.Manifest.Total != 4 {
		t.Fatalf("current receipt manifest header = %d/%d, want revision 2 total 4",
			now.CoverageReceipt.Manifest.Revision, now.CoverageReceipt.Manifest.Total)
	}
	nowD := now.CoverageReceipt.Manifest.Items
	if len(nowD) != 4 || nowD[3].Key != "10.0.0.5|endpoint|/d" || nowD[3].Status != model.ReceiptMissing {
		t.Fatalf("current receipt member D = %+v, want a missing slot", nowD[3])
	}
	// The manifest-edit revision carries no receipt at all: the edit withdrew
	// the stamp, and the stale answer must not sit on the new definition. The
	// stamped answer lives on the stamped revision (asserted above).
	edit := byRevision[currentRev-1]
	if edit.CoverageReceipt != nil {
		t.Fatalf("manifest-edit revision kept a receipt: %+v", edit.CoverageReceipt)
	}
	if edit.CoverageManifest == nil || edit.CoverageManifest.Revision != 2 {
		t.Fatalf("manifest-edit revision manifest = %+v, want revision 2", edit.CoverageManifest)
	}
	// updated_by tells the truth per row: the stamped row names the stamping
	// run, the edit row names the editor.
	if old.UpdatedBy != "r_cmd" {
		t.Fatalf("stamped revision updated_by = %q, want the stamping run r_cmd", old.UpdatedBy)
	}
	if edit.UpdatedBy != "operator" {
		t.Fatalf("manifest-edit revision updated_by = %q, want the editor operator", edit.UpdatedBy)
	}
	if now.UpdatedBy != "operator" {
		t.Fatalf("re-stamped revision updated_by = %q, want operator (manual pin)", now.UpdatedBy)
	}
	if !strings.Contains(out.Revisions[0].Statement, "覆盖 A、B、C 三个接口") {
		t.Fatalf("top revision statement = %q", out.Revisions[0].Statement)
	}
}
