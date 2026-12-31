package retrieval

import (
	"strings"
	"testing"

	"github.com/kksty/saker/internal/model"
)

func TestComparePremisePathFollowsEveryDeclaredVersionAcrossCorrections(t *testing.T) {
	s := openCompareStore(t)
	in, err := s.CreateIntent(model.Intent{Title: "版本前提"})
	if err != nil {
		t.Fatal(err)
	}
	a := addPremiseFact(t, s, model.Fact{IntentID: in.ID, Kind: "note", Title: "A"})
	b := addPremiseFact(t, s, model.Fact{IntentID: in.ID, Kind: "note", Title: "B v1"},
		model.Premise{FactID: a.ID, ClaimVersion: 1})
	c := addPremiseFact(t, s, model.Fact{IntentID: in.ID, Kind: "note", Title: "C v1"},
		model.Premise{FactID: b.ID, ClaimVersion: 1})
	z, err := s.AddFact(model.Fact{IntentID: in.ID, Kind: "note", Title: "Z"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateFact(b.ID, func(f *model.Fact) {
		f.Summary = "B corrected to depend on Z"
		f.Premises = []model.Premise{{FactID: z.ID, ClaimVersion: 1}}
		f.PremisesRecorded = true
	}); err != nil {
		t.Fatal(err)
	}
	currentB, _ := s.FactByID(b.ID)
	if currentB.ClaimVersion != 2 {
		t.Fatalf("B current = v%d, want v2", currentB.ClaimVersion)
	}

	ac, err := Compare(s, CompareQuery{LeftID: a.ID, RightID: c.ID})
	if err != nil {
		t.Fatal(err)
	}
	if ac.Indirect == nil || len(ac.Indirect.PremisePaths) != 1 {
		t.Fatalf("A to C premise path disappeared after B was corrected: %+v", ac.Indirect)
	}
	path := ac.Indirect.PremisePaths[0]
	wantNodes := []string{"fact:" + a.ID, "fact:" + b.ID, "fact:" + c.ID}
	if strings.Join(path.Nodes, " > ") != strings.Join(wantNodes, " > ") {
		t.Fatalf("path nodes = %v, want %v", path.Nodes, wantNodes)
	}
	if got := path.NodeClaimVersions; len(got) != 3 || got[0] != 1 || got[1] != 1 || got[2] != 1 {
		t.Fatalf("path node versions = %v, want [1 1 1] (B@v1, not current B@v2)", got)
	}
	if got := path.NodeStates; len(got) != 3 || got[1] != PremiseStateChanged {
		t.Fatalf("path node states = %v, want the intermediate B@v1 marked changed versus current", got)
	}

	zc, err := Compare(s, CompareQuery{LeftID: z.ID, RightID: c.ID})
	if err != nil {
		t.Fatal(err)
	}
	if zc.Indirect == nil || len(zc.Indirect.PremisePaths) != 0 {
		t.Fatalf("Z must not reach C through current B@v2's premise: %+v", zc.Indirect)
	}
	for _, p := range zc.Indirect.Paths {
		for _, node := range p.Nodes {
			if node == "fact:"+b.ID {
				t.Fatalf("generic current path joined Z and C through B, which C never used: %+v", p)
			}
		}
	}
}

func TestCompareMissingSelectedVersionKeepsUnknownWithoutBorrowingCurrentPremises(t *testing.T) {
	s := openCompareStore(t)
	in, err := s.CreateIntent(model.Intent{Title: "缺失历史版本"})
	if err != nil {
		t.Fatal(err)
	}
	a := addPremiseFact(t, s, model.Fact{IntentID: in.ID, Kind: "note", Title: "A"})
	b := addPremiseFact(t, s, model.Fact{IntentID: in.ID, Kind: "note", Title: "B"},
		model.Premise{FactID: a.ID, ClaimVersion: 1})
	c := addPremiseFact(t, s, model.Fact{IntentID: in.ID, Kind: "note", Title: "C"},
		model.Premise{FactID: b.ID, ClaimVersion: 1})

	out, err := Compare(s, CompareQuery{LeftID: a.ID, RightID: c.ID, LeftClaim: 99})
	if err != nil {
		t.Fatal(err)
	}
	if out.Left.ClaimVersionKnown || out.Left.Assertion != nil {
		t.Fatalf("unknown assertion v99 was filled with current content: %+v", out.Left)
	}
	if out.Direct.SharedCount != 0 {
		t.Fatalf("unknown assertion named as a direct side: %+v", out.Direct.Shared)
	}
	if out.Indirect == nil || len(out.Indirect.PremisePaths) != 0 {
		t.Fatalf("unknown assertion inherited current premise path: %+v", out.Indirect)
	}
	for _, p := range out.Indirect.Paths {
		for _, edge := range p.Edges {
			if edge.Kind == "premise" && strings.HasPrefix(edge.Source, "fact:") && strings.HasPrefix(edge.Target, "fact:") {
				t.Fatalf("unknown assertion inherited a fact premise edge: %+v", p)
			}
		}
	}
	if out.Basis == CompareBasisIndirect {
		t.Fatalf("unknown assertion still got indirect basis: %q", out.BasisNote)
	}
	if !strings.Contains(strings.Join(out.Gaps, "\n"), "内容未知") && !strings.Contains(strings.Join(out.Left.Unknown, "\n"), "没有断言 v99") {
		t.Fatalf("missing assertion version is not surfaced as unknown: gaps=%v unknown=%v", out.Gaps, out.Left.Unknown)
	}

	// D explicitly records a premise on A@99. The edge is known, the missing
	// version stays unknown, and the path carries a visible gap instead of
	// falling back to A's current version.
	d := addPremiseFact(t, s, model.Fact{IntentID: in.ID, Kind: "note", Title: "D"},
		model.Premise{FactID: a.ID, ClaimVersion: 99})
	missingPath, err := Compare(s, CompareQuery{LeftID: a.ID, RightID: d.ID, LeftClaim: 99})
	if err != nil {
		t.Fatal(err)
	}
	if missingPath.Indirect == nil || len(missingPath.Indirect.PremisePaths) != 1 {
		t.Fatalf("declared missing-version premise path = %+v", missingPath.Indirect)
	}
	path := missingPath.Indirect.PremisePaths[0]
	if got := path.NodeClaimVersions; len(got) != 2 || got[0] != 99 || got[1] != 1 {
		t.Fatalf("missing-version path versions = %v, want [99 1]", got)
	}
	if got := path.NodeStates; len(got) != 2 || got[0] != PremiseStateMissingVersion || got[1] != PremiseStateCurrent {
		t.Fatalf("missing-version path states = %v", got)
	}
	if len(path.Gaps) == 0 || !strings.Contains(strings.Join(path.Gaps, "\n"), "断言 v99") {
		t.Fatalf("missing-version path did not mark the gap: %+v", path)
	}
	if !strings.Contains(strings.Join(missingPath.Gaps, "\n"), "显式推导路径") {
		t.Fatalf("top-level gaps did not carry the path gap: %v", missingPath.Gaps)
	}
}

func TestCompareHistoricalPremiseVersionKeepsWithdrawalFromItsLatestRevision(t *testing.T) {
	s := openCompareStore(t)
	in, err := s.CreateIntent(model.Intent{Title: "历史版本撤回"})
	if err != nil {
		t.Fatal(err)
	}
	a := addPremiseFact(t, s, model.Fact{IntentID: in.ID, Kind: "note", Title: "A"})
	if _, err := s.WithdrawFact(a.ID, "operator", "", "fixture 撤回 v1"); err != nil {
		t.Fatal(err)
	}
	corrected, err := s.UpdateFact(a.ID, func(f *model.Fact) { f.Summary = "A 的 v2 更正" })
	if err != nil {
		t.Fatal(err)
	}
	if corrected.ClaimVersion != 2 || corrected.Withdrawn() {
		t.Fatalf("A after correction = v%d withdrawn=%v, want active v2", corrected.ClaimVersion, corrected.Withdrawn())
	}
	d := addPremiseFact(t, s, model.Fact{IntentID: in.ID, Kind: "note", Title: "D"},
		model.Premise{FactID: a.ID, ClaimVersion: 1})

	out, err := Compare(s, CompareQuery{LeftID: a.ID, RightID: d.ID, LeftClaim: 1})
	if err != nil {
		t.Fatal(err)
	}
	if out.Indirect == nil || len(out.Indirect.PremisePaths) != 1 {
		t.Fatalf("A@v1 to D premise path = %+v", out.Indirect)
	}
	path := out.Indirect.PremisePaths[0]
	if got := path.NodeStates; len(got) != 2 || got[0] != PremiseStateWithdrawn || got[1] != PremiseStateCurrent {
		t.Fatalf("withdrawn historical path states = %v, want [withdrawn current]", got)
	}
	if len(path.Gaps) == 0 || !strings.Contains(strings.Join(path.Gaps, "\n"), "已撤回") {
		t.Fatalf("withdrawn historical path did not surface the gap: %+v", path)
	}
	if !strings.Contains(strings.Join(out.Gaps, "\n"), "已撤回") {
		t.Fatalf("top-level gaps did not carry the withdrawn path gap: %v", out.Gaps)
	}

	// D's direct premise side must describe the referenced v1, not the
	// corrected current v2, as the withdrawn assertion.
	side, err := Compare(s, CompareQuery{LeftID: a.ID, RightID: d.ID})
	if err != nil {
		t.Fatal(err)
	}
	if len(side.Right.Premises) != 1 {
		t.Fatalf("D direct premises = %+v", side.Right.Premises)
	}
	p := side.Right.Premises[0]
	if p.ClaimVersion != 1 || p.CurrentClaimVersion != 2 || p.State != PremiseStateWithdrawn {
		t.Fatalf("D's referenced premise = %+v, want withdrawn v1 (current v2)", p)
	}
}
