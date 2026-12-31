package retrieval

import (
	"strings"
	"testing"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

func addPremiseFact(t *testing.T, s *store.Store, f model.Fact, premises ...model.Premise) model.Fact {
	t.Helper()
	f.PremisesRecorded = true
	f.Premises = premises
	added, err := s.AddFact(f)
	if err != nil {
		t.Fatal(err)
	}
	return added
}

func findSharedMention(t *testing.T, direct CompareDirect, recordType, recordID string) CompareMention {
	t.Helper()
	for _, m := range direct.Shared {
		if m.RecordType == recordType && m.RecordID == recordID {
			return m
		}
	}
	t.Fatalf("shared %s/%s not found: %+v", recordType, recordID, direct.Shared)
	return CompareMention{}
}

func TestCompareExplicitPremisesShowDirectVersionChangeAndIndirectPath(t *testing.T) {
	s := openCompareStore(t)
	inA, err := s.CreateIntent(model.Intent{Title: "前置观察"})
	if err != nil {
		t.Fatal(err)
	}
	a, err := s.AddFact(model.Fact{IntentID: inA.ID, Kind: "vuln", Title: "A 观察", Summary: "A 旧版"})
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.AddFact(model.Fact{IntentID: inA.ID, Kind: "note", Title: "B 观察", Summary: "B 前置"})
	if err != nil {
		t.Fatal(err)
	}
	c, err := s.AddFact(model.Fact{IntentID: inA.ID, Kind: "note", Title: "C 观察", Summary: "C 前置"})
	if err != nil {
		t.Fatal(err)
	}
	inRun, err := s.CreateIntent(model.Intent{Title: "同一运行产出", FromFactIDs: []string{a.ID, b.ID, c.ID}})
	if err != nil {
		t.Fatal(err)
	}
	d := addPremiseFact(t, s, model.Fact{IntentID: inRun.ID, Kind: "vuln", Title: "D 结论", Summary: "由 A 与 B 推导"},
		model.Premise{FactID: a.ID, ClaimVersion: 1}, model.Premise{FactID: b.ID, ClaimVersion: 1})
	e := addPremiseFact(t, s, model.Fact{IntentID: inRun.ID, Kind: "vuln", Title: "E 结论", Summary: "只依赖 C"},
		model.Premise{FactID: c.ID, ClaimVersion: 1})
	f := addPremiseFact(t, s, model.Fact{IntentID: inRun.ID, Kind: "vuln", Title: "F 结论", Summary: "依赖 D"},
		model.Premise{FactID: d.ID, ClaimVersion: 1})
	legacy, err := s.AddFact(model.Fact{IntentID: inRun.ID, Kind: "vuln", Title: "G 结论", Summary: "正文提到 " + a.ID + "，但没有记录前提"})
	if err != nil {
		t.Fatal(err)
	}
	z := addPremiseFact(t, s, model.Fact{IntentID: inRun.ID, Kind: "vuln", Title: "Z 结论", Summary: "作者明确声明没有前提"})
	if _, err := s.UpdateFact(a.ID, func(x *model.Fact) { x.Summary = "A 已更正为 v2" }); err != nil {
		t.Fatal(err)
	}
	a2, _ := s.FactByID(a.ID)
	if a2.ClaimVersion != 2 || d.ClaimVersion != 1 || f.ClaimVersion != 1 {
		t.Fatalf("fixture versions A=%d D=%d F=%d", a2.ClaimVersion, d.ClaimVersion, f.ClaimVersion)
	}

	ad, err := Compare(s, CompareQuery{LeftID: a.ID, RightID: d.ID})
	if err != nil {
		t.Fatal(err)
	}
	if ad.Left.ClaimVersion != 2 || ad.Right.ClaimVersion != 1 {
		t.Fatalf("A/D versions = %d/%d, want 2/1", ad.Left.ClaimVersion, ad.Right.ClaimVersion)
	}
	if ad.Basis != CompareBasisDirect {
		t.Fatalf("A vs D basis = %q, want direct; shared=%+v", ad.Basis, ad.Direct.Shared)
	}
	if ad.Indirect == nil || len(ad.Indirect.PremisePaths) != 0 {
		t.Fatalf("A@v2 vs D: D declares A@v1 as its premise, so no premise path may start at the selected A@v2: %+v", ad.Indirect)
	}
	adV1, err := Compare(s, CompareQuery{LeftID: a.ID, RightID: d.ID, LeftClaim: 1})
	if err != nil {
		t.Fatal(err)
	}
	if adV1.Indirect == nil || len(adV1.Indirect.PremisePaths) != 1 {
		t.Fatalf("A@v1 vs D premise paths = %+v", adV1.Indirect)
	}
	if got := strings.Join(adV1.Indirect.PremisePaths[0].Nodes, " > "); got != strings.Join([]string{"fact:" + a.ID, "fact:" + d.ID}, " > ") {
		t.Fatalf("A@v1 vs D premise path = %s", got)
	}
	if versions := adV1.Indirect.PremisePaths[0].NodeClaimVersions; len(versions) != 2 || versions[0] != 1 || versions[1] != 1 {
		t.Fatalf("A@v1 vs D premise path versions = %v, want [1 1]", versions)
	}
	premiseMention := findSharedMention(t, ad.Direct, "fact_premise", d.ID)
	if strings.Join(premiseMention.Fields, ",") != "premises" {
		t.Fatalf("fact_premise fields = %v, want premises", premiseMention.Fields)
	}
	if premiseMention.ClaimVersions[a.ID] != 1 {
		t.Fatalf("fact_premise claim_versions = %+v, want %s@v1", premiseMention.ClaimVersions, a.ID)
	}
	if len(premiseMention.Targets) != 2 || len(premiseMention.Label) == 0 {
		t.Fatalf("fact_premise targets/label = %+v", premiseMention)
	}
	if len(ad.Right.Premises) != 2 {
		t.Fatalf("D premises side = %+v", ad.Right.Premises)
	}
	var aPremise *ComparePremise
	for i := range ad.Right.Premises {
		if ad.Right.Premises[i].FactID == a.ID {
			aPremise = &ad.Right.Premises[i]
		}
	}
	if aPremise == nil || aPremise.ClaimVersion != 1 || aPremise.CurrentClaimVersion != 2 ||
		aPremise.State != PremiseStateChanged || !strings.Contains(aPremise.Note, "v1") || !strings.Contains(aPremise.Note, "v2") {
		t.Fatalf("D's A premise = %+v", aPremise)
	}
	if ad.Left.PremisesRecorded || len(ad.Left.Premises) != 0 || !strings.Contains(ad.Left.PremisesNote, "未记录") {
		t.Fatalf("legacy A side premises = %+v recorded=%v note=%q", ad.Left.Premises, ad.Left.PremisesRecorded, ad.Left.PremisesNote)
	}
	gaps := strings.Join(ad.Gaps, "\n")
	for _, want := range []string{"未记录推导依据", "直接前提 " + a.ID, "v1", "v2"} {
		if !strings.Contains(gaps, want) {
			t.Fatalf("A vs D gaps missing %q: %v", want, ad.Gaps)
		}
	}

	af, err := Compare(s, CompareQuery{LeftID: a.ID, RightID: f.ID, LeftClaim: 1})
	if err != nil {
		t.Fatal(err)
	}
	if af.Direct.SharedCount != 0 || len(af.Direct.Shared) != 0 {
		t.Fatalf("indirect A→D→F was reported as direct: %+v", af.Direct.Shared)
	}
	if af.Indirect == nil || len(af.Indirect.PremisePaths) != 1 {
		t.Fatalf("A vs F indirect paths = %+v", af.Indirect)
	}
	path := af.Indirect.PremisePaths[0]
	wantNodes := []string{"fact:" + a.ID, "fact:" + d.ID, "fact:" + f.ID}
	if strings.Join(path.Nodes, " > ") != strings.Join(wantNodes, " > ") || path.Hops != 2 {
		t.Fatalf("A→D→F path = %v hops=%d, want %v", path.Nodes, path.Hops, wantNodes)
	}
	for i, edge := range path.Edges {
		if edge.Kind != "premise" {
			t.Fatalf("path edge %d = %+v, want premise", i, edge)
		}
	}
	if !strings.Contains(path.Note, "间接关联") || !strings.Contains(path.Note, "不能当作直接引用") {
		t.Fatalf("path note = %q", path.Note)
	}
	fa, err := Compare(s, CompareQuery{LeftID: f.ID, RightID: a.ID, RightClaim: 1})
	if err != nil {
		t.Fatal(err)
	}
	if fa.Direct.SharedCount != 0 || fa.Indirect == nil || len(fa.Indirect.PremisePaths) != 1 ||
		strings.Join(fa.Indirect.PremisePaths[0].Nodes, " > ") != strings.Join(wantNodes, " > ") {
		t.Fatalf("F vs A premise path should stay 前提→派生 and indirect: %+v", fa.Indirect)
	}
	if len(af.Right.Premises) != 1 || af.Right.Premises[0].FactID != d.ID || af.Right.Premises[0].State != PremiseStateCurrent {
		t.Fatalf("F direct premises = %+v, want only D@v1", af.Right.Premises)
	}
	foundDirectPremise := false
	for _, m := range append(append([]CompareMention{}, af.Direct.LeftOnly...), af.Direct.RightOnly...) {
		if m.RecordType == "fact_premise" && m.RecordID == f.ID {
			foundDirectPremise = true
			if m.ClaimVersions[d.ID] != 1 {
				t.Fatalf("F fact_premise mention claim_versions = %+v, want %s@v1", m.ClaimVersions, d.ID)
			}
		}
	}
	if !foundDirectPremise {
		t.Fatalf("F's own direct premise record missing from direct mentions: %+v", af.Direct)
	}
	for _, p := range af.Right.Premises {
		if p.FactID == a.ID {
			t.Fatalf("A was written into F's direct premises: %+v", af.Right.Premises)
		}
	}

	ae, err := Compare(s, CompareQuery{LeftID: a.ID, RightID: e.ID})
	if err != nil {
		t.Fatal(err)
	}
	if ae.Direct.SharedCount != 0 || ae.Indirect == nil || len(ae.Indirect.PremisePaths) != 0 {
		t.Fatalf("E only depends on C but has a premise path to A: basis=%q shared=%+v indirect=%+v", ae.Basis, ae.Direct.Shared, ae.Indirect)
	}
	for _, m := range append(append([]CompareMention{}, ae.Direct.Shared...), ae.Direct.LeftOnly...) {
		if m.RecordID == e.ID {
			t.Fatalf("E listed as knowing A: %+v", m)
		}
	}
	if len(ae.Right.Premises) != 1 || ae.Right.Premises[0].FactID != c.ID || ae.Right.Premises[0].ClaimVersion != 1 {
		t.Fatalf("E direct premises = %+v, want only C@v1", ae.Right.Premises)
	}
	impact := PremiseImpactOf(s.Snapshot(), a.ID)
	if len(impact.Direct) != 1 || impact.Direct[0].FactID != d.ID {
		t.Fatalf("A direct premise dependents = %+v, want only D", impact.Direct)
	}
	if len(impact.Indirect) != 1 || impact.Indirect[0].FactID != f.ID || len(impact.Indirect[0].Path) != 2 {
		t.Fatalf("A indirect premise dependents = %+v, want F via D", impact.Indirect)
	}
	if len(impact.Direct[0].Path) != 1 || impact.Direct[0].Path[0].State != PremiseStateChanged ||
		impact.Direct[0].Path[0].ReferencedClaimVersion != 1 || impact.Direct[0].Path[0].CurrentClaimVersion != 2 {
		t.Fatalf("A→D hop = %+v", impact.Direct[0].Path)
	}
	for _, dep := range append(append([]PremiseDependent{}, impact.Direct...), impact.Indirect...) {
		if dep.FactID == e.ID || dep.FactID == legacy.ID || dep.FactID == z.ID {
			t.Fatalf("unrelated/unrecorded fact listed as premise-affected: %+v", dep)
		}
	}

	ce, err := Compare(s, CompareQuery{LeftID: c.ID, RightID: e.ID})
	if err != nil {
		t.Fatal(err)
	}
	if ce.Basis != CompareBasisDirect {
		t.Fatalf("C vs E basis = %q, want direct", ce.Basis)
	}
	ceMention := findSharedMention(t, ce.Direct, "fact_premise", e.ID)
	if ceMention.ClaimVersions[c.ID] != 1 {
		t.Fatalf("C→E claim versions = %+v", ceMention.ClaimVersions)
	}

	ag, err := Compare(s, CompareQuery{LeftID: a.ID, RightID: legacy.ID})
	if err != nil {
		t.Fatal(err)
	}
	if ag.Direct.SharedCount != 0 || ag.Indirect == nil || len(ag.Indirect.PremisePaths) != 0 {
		t.Fatalf("unrecorded fact was linked by time/body as premise: basis=%q direct=%+v indirect=%+v", ag.Basis, ag.Direct.Shared, ag.Indirect)
	}
	if ag.Right.PremisesRecorded || len(ag.Right.Premises) != 0 {
		t.Fatalf("unrecorded premises were filled: %+v", ag.Right.Premises)
	}
	if !strings.Contains(strings.Join(ag.Gaps, "\n"), "未记录推导依据") {
		t.Fatalf("unrecorded premises gap missing: %v", ag.Gaps)
	}
	mentioned := false
	for _, h := range ag.Hints {
		if h.Kind == "body_id_mention" {
			mentioned = true
			if h.Verified {
				t.Fatalf("body mention was treated as verified dependency: %+v", h)
			}
		}
	}
	if !mentioned {
		t.Fatalf("body mention hint missing for fixture: %+v", ag.Hints)
	}

	az, err := Compare(s, CompareQuery{LeftID: a.ID, RightID: z.ID})
	if err != nil {
		t.Fatal(err)
	}
	if !az.Right.PremisesRecorded || len(az.Right.Premises) != 0 || !strings.Contains(az.Right.PremisesNote, "显式声明没有前提") {
		t.Fatalf("explicit empty premises side = %+v note=%q", az.Right.Premises, az.Right.PremisesNote)
	}
	if strings.Contains(strings.Join(compareSideGaps("右侧", az.Right), "\n"), "未记录推导依据") {
		t.Fatalf("explicit empty premises treated as unrecorded: %v", compareSideGaps("右侧", az.Right))
	}
}

func TestGraphRelationsAndSQLiteNeighborhoodIncludeFactPremiseEdges(t *testing.T) {
	s := openCompareStore(t)
	a, err := s.AddFact(model.Fact{IntentID: "in_1", Kind: "vuln", Title: "A", Summary: "A"})
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.AddFact(model.Fact{IntentID: "in_1", Kind: "note", Title: "B", Summary: "B"})
	if err != nil {
		t.Fatal(err)
	}
	c, err := s.AddFact(model.Fact{IntentID: "in_1", Kind: "note", Title: "C", Summary: "C"})
	if err != nil {
		t.Fatal(err)
	}
	d := addPremiseFact(t, s, model.Fact{IntentID: "in_1", Kind: "vuln", Title: "D", Summary: "D"},
		model.Premise{FactID: a.ID, ClaimVersion: 1}, model.Premise{FactID: b.ID, ClaimVersion: 1})
	e := addPremiseFact(t, s, model.Fact{IntentID: "in_1", Kind: "vuln", Title: "E", Summary: "E"},
		model.Premise{FactID: c.ID, ClaimVersion: 1})
	f := addPremiseFact(t, s, model.Fact{IntentID: "in_1", Kind: "vuln", Title: "F", Summary: "F"},
		model.Premise{FactID: d.ID, ClaimVersion: 1})
	in, err := s.CreateIntent(model.Intent{Title: "引用 A 的意图", FromFactIDs: []string{a.ID}})
	if err != nil {
		t.Fatal(err)
	}

	keys := func(edges []Edge) map[string]bool {
		out := make(map[string]bool, len(edges))
		for _, edge := range edges {
			out[edge.Source+"|"+edge.Target+"|"+edge.Kind] = true
		}
		return out
	}
	edges := keys(GraphRelations(s.Snapshot()))
	for _, want := range []string{
		"fact:" + a.ID + "|fact:" + d.ID + "|premise",
		"fact:" + b.ID + "|fact:" + d.ID + "|premise",
		"fact:" + c.ID + "|fact:" + e.ID + "|premise",
		"fact:" + d.ID + "|fact:" + f.ID + "|premise",
		"fact:" + a.ID + "|intent:" + in.ID + "|premise",
	} {
		if !edges[want] {
			t.Fatalf("GraphRelations missing %s: %+v", want, edges)
		}
	}
	for _, banned := range []string{
		"fact:" + a.ID + "|fact:" + f.ID + "|premise",
		"fact:" + a.ID + "|fact:" + e.ID + "|premise",
	} {
		if edges[banned] {
			t.Fatalf("GraphRelations invented transitive direct edge %s", banned)
		}
	}

	page, err := Graph(s, GraphQuery{Roots: []string{f.ID}, Direction: "ancestors", Depth: 2})
	if err != nil {
		t.Fatal(err)
	}
	loaded := map[string]bool{}
	for _, fact := range page.Facts {
		loaded[fact.ID] = true
	}
	for _, id := range []string{f.ID, d.ID, a.ID, b.ID} {
		if !loaded[id] {
			t.Fatalf("graph ancestors missing %s: %+v", id, loaded)
		}
	}
	for _, id := range []string{c.ID, e.ID} {
		if loaded[id] {
			t.Fatalf("graph ancestors included unrelated %s: %+v", id, loaded)
		}
	}
	pageEdges := keys(page.Edges)
	for _, want := range []string{
		"fact:" + a.ID + "|fact:" + d.ID + "|premise",
		"fact:" + b.ID + "|fact:" + d.ID + "|premise",
		"fact:" + d.ID + "|fact:" + f.ID + "|premise",
	} {
		if !pageEdges[want] {
			t.Fatalf("graph page edges missing %s: %+v", want, page.Edges)
		}
	}

	if _, err := s.UpdateFact(d.ID, func(x *model.Fact) {
		x.Premises = []model.Premise{{FactID: a.ID, ClaimVersion: 1}}
	}); err != nil {
		t.Fatal(err)
	}
	page2, err := Graph(s, GraphQuery{Roots: []string{f.ID}, Direction: "ancestors", Depth: 2})
	if err != nil {
		t.Fatal(err)
	}
	loaded2 := map[string]bool{}
	for _, fact := range page2.Facts {
		loaded2[fact.ID] = true
	}
	if loaded2[b.ID] || !loaded2[a.ID] || !loaded2[d.ID] || !loaded2[f.ID] {
		t.Fatalf("incremental reindex did not drop removed premise edge: %+v", loaded2)
	}
	edges2 := keys(page2.Edges)
	if edges2["fact:"+b.ID+"|fact:"+d.ID+"|premise"] || !edges2["fact:"+a.ID+"|fact:"+d.ID+"|premise"] {
		t.Fatalf("incremental graph edges = %+v", page2.Edges)
	}
	if err := s.RebuildIndexes(); err != nil {
		t.Fatal(err)
	}
	page3, err := Graph(s, GraphQuery{Roots: []string{f.ID}, Direction: "ancestors", Depth: 2})
	if err != nil {
		t.Fatal(err)
	}
	if !keys(page3.Edges)["fact:"+a.ID+"|fact:"+d.ID+"|premise"] {
		t.Fatalf("rebuilt graph lost premise edge: %+v", page3.Edges)
	}
}

func TestCompareHistoricalClaimsUseTheSelectedVersionsPremises(t *testing.T) {
	s := openCompareStore(t)
	in, err := s.CreateIntent(model.Intent{Title: "历史前提对照"})
	if err != nil {
		t.Fatal(err)
	}
	a, err := s.AddFact(model.Fact{IntentID: in.ID, Kind: "note", Title: "A 前提", Summary: "A"})
	if err != nil {
		t.Fatal(err)
	}
	d, err := s.AddFact(model.Fact{IntentID: in.ID, Kind: "vuln", Title: "D 派生", Summary: "D v1 无前提"})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := s.UpdateFact(d.ID, func(x *model.Fact) {
		x.Summary = "D v2 新增前提"
		x.Premises = []model.Premise{{FactID: a.ID, ClaimVersion: 1}}
		x.PremisesRecorded = true
	}); err != nil {
		t.Fatal(err)
	}
	currentD, _ := s.FactByID(d.ID)
	if currentD.ClaimVersion != 2 {
		t.Fatalf("D current = v%d, want v2", currentD.ClaimVersion)
	}
	historical, err := Compare(s, CompareQuery{LeftID: a.ID, RightID: d.ID, RightClaim: 1})
	if err != nil {
		t.Fatal(err)
	}
	if historical.Right.PremisesRecorded || len(historical.Right.Premises) != 0 {
		t.Fatalf("D@v1 premises = %+v recorded=%v, want unrecorded", historical.Right.Premises, historical.Right.PremisesRecorded)
	}
	if historical.Direct.SharedCount != 0 || len(historical.Direct.Shared) != 0 || historical.Basis == CompareBasisDirect {
		t.Fatalf("A vs D@v1 used the current version's added premise: basis=%q shared=%+v", historical.Basis, historical.Direct.Shared)
	}
	if historical.Indirect == nil || len(historical.Indirect.PremisePaths) != 0 {
		t.Fatalf("A vs D@v1 inherited current D's premise path: %+v", historical.Indirect)
	}
	current, err := Compare(s, CompareQuery{LeftID: a.ID, RightID: d.ID})
	if err != nil {
		t.Fatal(err)
	}
	if current.Direct.SharedCount != 1 || current.Basis != CompareBasisDirect {
		t.Fatalf("A vs current D = basis=%q shared=%+v, want direct fact_premise", current.Basis, current.Direct.Shared)
	}
	addedMention := findSharedMention(t, current.Direct, "fact_premise", d.ID)
	if addedMention.ClaimVersions[a.ID] != 1 {
		t.Fatalf("current D fact_premise claim_versions = %+v, want A@v1", addedMention.ClaimVersions)
	}

	if _, err := s.UpdateFact(d.ID, func(x *model.Fact) {
		x.Summary = "D v3 删除前提"
		x.Premises = []model.Premise{}
		x.PremisesRecorded = true
	}); err != nil {
		t.Fatal(err)
	}
	currentD, _ = s.FactByID(d.ID)
	if currentD.ClaimVersion != 3 {
		t.Fatalf("D current = v%d, want v3", currentD.ClaimVersion)
	}
	historicalV2, err := Compare(s, CompareQuery{LeftID: a.ID, RightID: d.ID, RightClaim: 2})
	if err != nil {
		t.Fatal(err)
	}
	if historicalV2.Direct.SharedCount != 1 || historicalV2.Basis != CompareBasisDirect {
		t.Fatalf("A vs D@v2 = basis=%q shared=%+v, want direct fact_premise", historicalV2.Basis, historicalV2.Direct.Shared)
	}
	keptMention := findSharedMention(t, historicalV2.Direct, "fact_premise", d.ID)
	if keptMention.ClaimVersions[a.ID] != 1 {
		t.Fatalf("D@v2 fact_premise claim_versions = %+v, want A@v1", keptMention.ClaimVersions)
	}
	if len(historicalV2.Right.Premises) != 1 || historicalV2.Right.Premises[0].FactID != a.ID || historicalV2.Right.Premises[0].State != PremiseStateCurrent {
		t.Fatalf("D@v2 premises side = %+v, want A@v1 current", historicalV2.Right.Premises)
	}
	currentAfterRemoval, err := Compare(s, CompareQuery{LeftID: a.ID, RightID: d.ID})
	if err != nil {
		t.Fatal(err)
	}
	if currentAfterRemoval.Direct.SharedCount != 0 || len(currentAfterRemoval.Direct.Shared) != 0 || currentAfterRemoval.Basis == CompareBasisDirect {
		t.Fatalf("A vs current D@v3 resurrected removed premise: basis=%q shared=%+v", currentAfterRemoval.Basis, currentAfterRemoval.Direct.Shared)
	}
	if currentAfterRemoval.Indirect == nil || len(currentAfterRemoval.Indirect.PremisePaths) != 0 {
		t.Fatalf("A vs current D@v3 inherited the deleted premise: %+v", currentAfterRemoval.Indirect)
	}

	sameV1, err := Compare(s, CompareQuery{LeftID: d.ID, RightID: d.ID, LeftClaim: 1, RightClaim: 1})
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range sameV1.Direct.Shared {
		if m.RecordType == "fact_premise" {
			t.Fatalf("D@v1 vs D@v1 used current premises: %+v", m)
		}
	}
}
