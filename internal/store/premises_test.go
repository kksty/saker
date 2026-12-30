package store

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/kksty/saker/internal/model"
)

func TestClaimHashPremisesChangeVersionAndKeepLegacyFingerprint(t *testing.T) {
	legacy := model.Fact{Kind: "vuln", EntityRef: "host:10.0.0.5", Summary: "legacy summary", DeclaredConfidence: "observed", Proof: "dynamic"}
	if got := claimHash(legacy); got != "0ee0edcd12e2ad124e76e0f65b5785a23f2d76b457750987e09d2ec5d3ad3a60" {
		t.Fatalf("legacy claim hash changed: %s", got)
	}
	base := model.Fact{Kind: "vuln", Summary: "s", PremisesRecorded: true, Premises: []model.Premise{{FactID: "f_b", ClaimVersion: 2}, {FactID: "f_a", ClaimVersion: 1}, {FactID: "f_a", ClaimVersion: 1}}}
	same := base
	same.Premises = []model.Premise{{FactID: "f_a", ClaimVersion: 1}, {FactID: "f_b", ClaimVersion: 2}}
	if claimHash(base) != claimHash(same) {
		t.Fatal("normalized premises order/duplicates changed the claim fingerprint")
	}
	empty := model.Fact{Kind: "vuln", Summary: "s", PremisesRecorded: true}
	unrecorded := model.Fact{Kind: "vuln", Summary: "s"}
	if claimHash(empty) == claimHash(unrecorded) {
		t.Fatal("explicit empty premises hashed like omitted premises")
	}
	changedVersion := base
	changedVersion.Premises = []model.Premise{{FactID: "f_a", ClaimVersion: 2}, {FactID: "f_b", ClaimVersion: 2}}
	if claimHash(changedVersion) == claimHash(base) {
		t.Fatal("changing a premise version did not change the claim fingerprint")
	}
}

func TestUpdateFactPremisesVersionKeepsOldClaimAndReviewBinding(t *testing.T) {
	s := open(t)
	t.Cleanup(func() { _ = s.Close() })
	a, err := s.AddFact(model.Fact{IntentID: "in_1", Kind: "note", Title: "A", Summary: "前置观察"})
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.AddFact(model.Fact{IntentID: "in_1", Kind: "note", Title: "B", Summary: "另一前置观察"})
	if err != nil {
		t.Fatal(err)
	}
	d, err := s.AddFact(model.Fact{
		IntentID: "in_1", Kind: "vuln", Title: "D", Summary: "推导结论",
		PremisesRecorded: true, Premises: []model.Premise{{FactID: a.ID, ClaimVersion: 1}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if d.ClaimVersion != 1 || !d.PremisesRecorded || len(d.Premises) != 1 || d.Premises[0].FactID != a.ID {
		t.Fatalf("new fact premises = %+v", d)
	}
	pass, err := s.ReviewFact(model.Review{FactID: d.ID, Verdict: "pass", Notes: "v1 核对通过"})
	if err != nil {
		t.Fatal(err)
	}
	updated, err := s.UpdateFact(d.ID, func(f *model.Fact) {
		f.Premises = []model.Premise{{FactID: b.ID, ClaimVersion: 1}, {FactID: a.ID, ClaimVersion: 1}}
	})
	if err != nil {
		t.Fatal(err)
	}
	if updated.ClaimVersion != 2 || updated.ClaimHash == d.ClaimHash {
		t.Fatalf("premise edit = v%d hash changed=%v, want v2", updated.ClaimVersion, updated.ClaimHash != d.ClaimHash)
	}
	old, ok := s.FactAtClaim(d.ID, 1)
	if !ok || old.ClaimVersion != 1 || len(old.Premises) != 1 || old.Premises[0].FactID != a.ID || old.ClaimHash != d.ClaimHash {
		t.Fatalf("historical claim = %+v ok=%v", old, ok)
	}
	current, ok := s.FactAtClaim(d.ID, 2)
	if !ok || len(current.Premises) != 2 || current.ClaimHash != updated.ClaimHash {
		t.Fatalf("current claim = %+v ok=%v", current, ok)
	}
	if _, ok := s.FactAtClaim(d.ID, 0); ok {
		t.Fatal("claim version 0 must not resolve")
	}
	if _, ok := s.FactAtClaim(d.ID, 99); ok {
		t.Fatal("missing claim version must not fall back to latest")
	}
	if _, ok := s.FactAtClaim("f_missing", 1); ok {
		t.Fatal("missing fact must not resolve")
	}
	if _, err := s.ReviewFact(pass); !errors.Is(err, ErrReviewConflict) {
		t.Fatalf("old review on new claim = %v, want ErrReviewConflict", err)
	}
	if got, _ := s.FactByID(d.ID); got.ClaimVersion != 2 || len(s.Reviews(d.ID)) != 1 {
		t.Fatalf("stale review changed the row or was recorded: v%d reviews=%d", got.ClaimVersion, len(s.Reviews(d.ID)))
	}
	fresh, err := s.ReviewFact(model.Review{FactID: d.ID, Verdict: "pass", Notes: "v2 核对通过"})
	if err != nil {
		t.Fatal(err)
	}
	if fresh.ClaimVersion != 2 || fresh.ClaimHash != updated.ClaimHash {
		t.Fatalf("fresh review bound to wrong claim: %+v", fresh)
	}
}

func TestExplicitEmptyPremisesClearsAndUnrecordedStaysDerived(t *testing.T) {
	s := open(t)
	t.Cleanup(func() { _ = s.Close() })
	a, err := s.AddFact(model.Fact{IntentID: "in_1", Kind: "note", Title: "A"})
	if err != nil {
		t.Fatal(err)
	}
	d, err := s.AddFact(model.Fact{IntentID: "in_1", Kind: "note", Title: "D", PremisesRecorded: true, Premises: []model.Premise{{FactID: a.ID, ClaimVersion: 1}}})
	if err != nil {
		t.Fatal(err)
	}
	cleared, err := s.UpdateFact(d.ID, func(f *model.Fact) {
		f.Premises, f.PremisesRecorded = []model.Premise{}, true
	})
	if err != nil {
		t.Fatal(err)
	}
	if cleared.ClaimVersion != 2 || !cleared.PremisesRecorded || len(cleared.Premises) != 0 {
		t.Fatalf("explicit clear = %+v", cleared)
	}
	again, err := s.UpdateFact(d.ID, func(f *model.Fact) {})
	if err != nil {
		t.Fatal(err)
	}
	if again.ClaimVersion != 2 || again.ClaimHash != cleared.ClaimHash {
		t.Fatalf("no-op update = v%d, want unchanged v2", again.ClaimVersion)
	}
	legacy, err := s.AddFact(model.Fact{IntentID: "in_1", Kind: "note", Title: "旧断言", Summary: "旧说明"})
	if err != nil {
		t.Fatal(err)
	}
	if legacy.PremisesRecorded || legacy.Premises != nil {
		t.Fatalf("legacy fact got premises filled: %+v", legacy)
	}
	kept, err := s.UpdateFact(legacy.ID, func(f *model.Fact) { f.Summary = "改说明" })
	if err != nil {
		t.Fatal(err)
	}
	if kept.PremisesRecorded || kept.Premises != nil {
		t.Fatalf("update backfilled premises: %+v", kept)
	}
}

func TestSQLitePremiseRelationsIncrementalReopenAndRebuild(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ledger.sqlite")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	a, err := s.AddFact(model.Fact{IntentID: "in_1", Kind: "note", Title: "A"})
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.AddFact(model.Fact{IntentID: "in_1", Kind: "note", Title: "B"})
	if err != nil {
		t.Fatal(err)
	}
	d, err := s.AddFact(model.Fact{IntentID: "in_1", Kind: "note", Title: "D", PremisesRecorded: true, Premises: []model.Premise{{FactID: a.ID, ClaimVersion: 1}}})
	if err != nil {
		t.Fatal(err)
	}
	if got := relationEdges(t, s, "fact:"+d.ID); len(got) != 1 || got[0] != (Relation{"fact:" + a.ID, "fact:" + d.ID, "premise"}) {
		t.Fatalf("premise relations = %+v", got)
	}
	if _, err := s.UpdateFact(d.ID, func(f *model.Fact) {
		f.Premises = []model.Premise{{FactID: a.ID, ClaimVersion: 1}, {FactID: b.ID, ClaimVersion: 1}}
	}); err != nil {
		t.Fatal(err)
	}
	if got := relationEdges(t, s, "fact:"+d.ID); len(got) != 2 {
		t.Fatalf("incremental premise relations = %+v", got)
	}
	if _, err := s.UpdateFact(d.ID, func(f *model.Fact) {
		f.Premises, f.PremisesRecorded = []model.Premise{}, true
	}); err != nil {
		t.Fatal(err)
	}
	if got := relationEdges(t, s, "fact:"+d.ID); len(got) != 0 {
		t.Fatalf("cleared premise relations = %+v", got)
	}
	if _, err := s.UpdateFact(d.ID, func(f *model.Fact) {
		f.Premises = []model.Premise{{FactID: a.ID, ClaimVersion: 1}, {FactID: b.ID, ClaimVersion: 1}}
	}); err != nil {
		t.Fatal(err)
	}
	version := s.Watermark()
	db, used, err := s.ReadNeighborhood(version, []string{"fact:" + d.ID}, "ancestors", 2)
	if err != nil || !used {
		t.Fatalf("ReadNeighborhood used=%v err=%v", used, err)
	}
	loaded := map[string]bool{}
	for _, f := range db.Facts {
		loaded[f.ID] = true
	}
	if !loaded[a.ID] || !loaded[b.ID] || !loaded[d.ID] {
		t.Fatalf("neighborhood facts = %+v", loaded)
	}
	foundEdge := false
	for _, e := range db.ReadEdges {
		if e == (Relation{"fact:" + a.ID, "fact:" + d.ID, "premise"}) {
			foundEdge = true
		}
	}
	if !foundEdge {
		t.Fatalf("neighborhood edges missing fact premise: %+v", db.ReadEdges)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reopened.Close() })
	if got := relationEdges(t, reopened, "fact:"+d.ID); len(got) != 2 {
		t.Fatalf("reopened premise relations = %+v", got)
	}
	if _, err := reopened.sqlite.db.Exec("DELETE FROM relations WHERE relation='premise' AND source LIKE 'fact:%' AND target LIKE 'fact:%'"); err != nil {
		t.Fatal(err)
	}
	if got := relationEdges(t, reopened, "fact:"+d.ID); len(got) != 0 {
		t.Fatalf("delete fixture failed: %+v", got)
	}
	if err := reopened.RebuildIndexes(); err != nil {
		t.Fatal(err)
	}
	if got := relationEdges(t, reopened, "fact:"+d.ID); len(got) != 2 {
		t.Fatalf("rebuilt premise relations = %+v", got)
	}
}

func relationEdges(t *testing.T, s *Store, owner string) []Relation {
	t.Helper()
	rows, err := s.sqlite.db.Query("SELECT source,target,relation FROM relations WHERE owner=? AND relation='premise' ORDER BY source,target", owner)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []Relation
	for rows.Next() {
		var r Relation
		if err := rows.Scan(&r.Source, &r.Target, &r.Kind); err != nil {
			t.Fatal(err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}
