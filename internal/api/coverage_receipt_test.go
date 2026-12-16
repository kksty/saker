package api

// A goal stamp must say what it rests on. The receipt is a material census, not
// a coverage percentage: the acceptance scope is prose, so the honest total is
// "unknown" until someone enumerates it. This test pins the three buckets the
// reader needs — verified originals, partial material, operator exclusions —
// and the persistence rule (the receipt travels with the stamp, and reopening
// clears it because the decision no longer stands).

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

func receiptFixture(t *testing.T) (*Server, *store.Store, model.Goal, model.Fact, model.Evidence, model.Fact, model.Fact, model.Fact) {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	g, err := st.AddGoal(model.Goal{Statement: "覆盖全部已授权业务模块"})
	if err != nil {
		t.Fatal(err)
	}
	e, err := st.AddEvidence(model.Evidence{
		ID: "e_full", IntentID: "in_1", Name: "admin-200.html", URI: "in_1/raw/admin-200.html",
		Digest: strings.Repeat("a", 64),
	})
	if err != nil {
		t.Fatal(err)
	}
	full, err := st.AddFact(model.Fact{
		ID: "f_full", IntentID: "in_1", Kind: "vuln", Title: "普通用户读取 /admin",
		EvidenceIDs: []string{e.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	refOnly, err := st.AddFact(model.Fact{
		IntentID: "in_1", Kind: "vuln", Title: "线上页面只留了 URL",
		Refs: []model.Ref{{Scheme: model.RefURL, Locator: "https://target/x"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	pending, err := st.AddFact(model.Fact{
		IntentID: "in_1", Kind: "vuln", Title: "声明了原件但未结算",
		PendingEvidence: []string{"raw/pending.txt"},
	})
	if err != nil {
		t.Fatal(err)
	}
	note, err := st.AddFact(model.Fact{
		IntentID: "in_1", Kind: "note", Title: "空列表",
		EvidenceIDs: []string{e.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.AppendOperatorScope(dir, store.OperatorScopeEntry{
		V: store.OperatorScopeVersion, Kind: store.OperatorScopeKindStop,
		Actor: "operator", Summary: "测试窗口内排除这台资产",
		EntityRefs: []string{"host:10.0.0.9"},
	}); err != nil {
		t.Fatal(err)
	}
	return &Server{Store: st, DataDir: dir}, st, g, full, e, refOnly, pending, note
}

func TestCoverageReceiptListsMaterialWithoutInventingARatio(t *testing.T) {
	s, _, goal, full, _, refOnly, pending, note := receiptFixture(t)
	r := s.coverageReceipt(goal.ID, []string{full.ID})
	if r == nil {
		t.Fatal("no receipt")
	}
	if r.TotalKnown || r.Total != 0 {
		t.Fatalf("prose scope must stay total-unknown: %+v", r)
	}
	if r.Covered != 0 || r.Untested != 0 || len(r.BlindSpots) != 0 {
		t.Fatalf("no declared coverage scope must not invent surface counters: %+v", r)
	}
	if len(r.Full) != 1 || r.Full[0].Fact != full.ID {
		t.Fatalf("full bucket = %+v, want the cited fact", r.Full)
	}
	partial := map[string]string{}
	for _, it := range r.Partial {
		partial[it.Fact] = it.Reason
	}
	if !strings.Contains(partial[refOnly.ID], "只有引用") {
		t.Fatalf("ref-only fact = %q", partial[refOnly.ID])
	}
	if !strings.Contains(partial[pending.ID], "未确认登记") {
		t.Fatalf("pending fact = %q", partial[pending.ID])
	}
	if !strings.Contains(partial[note.ID], "线索") {
		t.Fatalf("note with evidence = %q", partial[note.ID])
	}
	if len(r.Excluded) != 1 || r.Excluded[0].Entities[0] != "host:10.0.0.9" {
		t.Fatalf("excluded = %+v, want the operator stop", r.Excluded)
	}
	if r.GoalRevision == 0 {
		t.Fatalf("receipt must name the goal revision it was computed against: %+v", r)
	}
}

// A goal naming a fact does not make that fact "full material": an
// unconfirmed declaration path set, a fact with no original, and a clue with a
// verified original all stay partial. Naming a row in `from` must not turn an
// unverifiable or incomplete source into a passing receipt.
func TestCoverageReceiptDoesNotCallUnconfirmedEvidenceFull(t *testing.T) {
	s, st, goal, full, e, _, _, _ := receiptFixture(t)
	partialPending, err := st.AddFact(model.Fact{
		IntentID: "in_1", Kind: "vuln", Title: "声明了三份只保全一份",
		EvidenceIDs: []string{e.ID}, PendingEvidence: []string{"raw/a.txt", "raw/b.txt"},
	})
	if err != nil {
		t.Fatal(err)
	}
	unbacked, err := st.AddFact(model.Fact{
		IntentID: "in_1", Kind: "vuln", Title: "被盖章引用但没有原件",
	})
	if err != nil {
		t.Fatal(err)
	}
	clue, err := st.AddFact(model.Fact{
		IntentID: "in_1", Kind: "note", Title: "只有线索，带原件",
		EvidenceIDs: []string{e.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	r := s.coverageReceipt(goal.ID, []string{full.ID, partialPending.ID, unbacked.ID, clue.ID})
	if len(r.Full) != 1 || r.Full[0].Fact != full.ID {
		t.Fatalf("full bucket = %+v, want only the complete cited fact", r.Full)
	}
	partial := map[string]string{}
	for _, it := range r.Partial {
		partial[it.Fact] = it.Reason
	}
	if !strings.Contains(partial[partialPending.ID], "未完整保全") {
		t.Fatalf("partial evidence fact = %q", partial[partialPending.ID])
	}
	if !strings.Contains(partial[unbacked.ID], "没有可核对的原件") {
		t.Fatalf("unbacked fact = %q", partial[unbacked.ID])
	}
	if !strings.Contains(partial[clue.ID], "线索") {
		t.Fatalf("clue fact = %q", partial[clue.ID])
	}
}

func TestCoverageReceiptTravelsWithTheStampAndClearsOnReopen(t *testing.T) {
	s, st, goal, full, evidence, _, _, _ := receiptFixture(t)
	receipt := s.coverageReceipt(goal.ID, []string{full.ID})
	stamped, err := st.PinGoalByRun(goal.ID, evidence.ID, "证据足以证明", []string{full.ID}, "", receipt)
	if err != nil {
		t.Fatal(err)
	}
	if stamped.Coverage == nil || len(stamped.Coverage.Full) != 1 {
		t.Fatalf("stamp lost its receipt: %+v", stamped.Coverage)
	}
	if _, err := st.ReopenGoal(goal.ID); err != nil {
		t.Fatal(err)
	}
	for _, g := range st.Goals() {
		if g.ID != goal.ID {
			continue
		}
		if g.Coverage != nil {
			t.Fatalf("reopened goal kept a receipt for a decision that no longer stands: %+v", g.Coverage)
		}
		return
	}
	t.Fatal("goal missing")
}

// A goal that declared only its coverage scope (no manifest) answers with the
// discovered surface inside the range, not a ratio: observed_cells names how
// many cells were found (3 here), covered/untested/total stay discovered-
// surface counts, and total_known stays false — a declared range is not an
// enumerable acceptance list. Blind spots keep their ∀ stop-line role. A
// second observation of the tested endpoint is the same cell, not a fourth
// slot; cells on another host, under another prefix, or with another auth
// condition are outside the declared range and never enter the count.
func TestCoverageReceiptCountsDeclaredSurfaceWithoutDuplicates(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{Store: st, DataDir: dir}
	goal, err := st.AddGoal(model.Goal{Statement: "覆盖 /web 的匿名面"})
	if err != nil {
		t.Fatal(err)
	}
	anon, err := st.AddEvidence(model.Evidence{
		URI: "in_1/anon.html", Conditions: &model.EvidenceConditions{Auth: model.AuthAnonymous},
		Digest: strings.Repeat("a", 64),
	})
	if err != nil {
		t.Fatal(err)
	}
	token, err := st.AddEvidence(model.Evidence{
		URI: "in_1/token.html", Conditions: &model.EvidenceConditions{Auth: model.AuthToken},
		Digest: strings.Repeat("b", 64),
	})
	if err != nil {
		t.Fatal(err)
	}
	addFact := func(f model.Fact) model.Fact {
		t.Helper()
		f.IntentID = "in_1"
		out, err := st.AddFact(f)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	// One tested endpoint inside the scope, cited by the stamp.
	tested := addFact(model.Fact{
		Kind: "vuln", Title: "/web/a 拒绝匿名访问", EntityRef: "host:10.0.0.5",
		AppliesTo:   &model.FactScope{Kind: model.ScopeEndpoint, Value: "/web/a"},
		ClaimForm:   model.ClaimFormObservation,
		Tags:        []string{model.ResultDenied},
		EvidenceIDs: []string{anon.ID},
	})
	// The same cell observed again: coverage.Build merges it, so the receipt
	// must not count four cells.
	addFact(model.Fact{
		Kind: "vuln", Title: "/web/a 再次确认", EntityRef: "host:10.0.0.5",
		AppliesTo:   &model.FactScope{Kind: model.ScopeEndpoint, Value: "/web/a"},
		ClaimForm:   model.ClaimFormObservation,
		Tags:        []string{model.ResultDenied},
		EvidenceIDs: []string{anon.ID},
	})
	for _, path := range []string{"/web/b", "/web/c"} {
		addFact(model.Fact{
			Kind: "note", Title: path + " 只发现未测", EntityRef: "host:10.0.0.5",
			AppliesTo:   &model.FactScope{Kind: model.ScopeEndpoint, Value: path},
			EvidenceIDs: []string{anon.ID},
		})
	}
	// Outside the declared range: another host, another prefix, another auth.
	addFact(model.Fact{
		Kind: "note", Title: "/web/x 在别的主机", EntityRef: "host:10.0.0.6",
		AppliesTo:   &model.FactScope{Kind: model.ScopeEndpoint, Value: "/web/x"},
		EvidenceIDs: []string{anon.ID},
	})
	addFact(model.Fact{
		Kind: "note", Title: "/admin/x 不在前缀内", EntityRef: "host:10.0.0.5",
		AppliesTo:   &model.FactScope{Kind: model.ScopeEndpoint, Value: "/admin/x"},
		EvidenceIDs: []string{anon.ID},
	})
	addFact(model.Fact{
		Kind: "note", Title: "/web/y 是 token 面", EntityRef: "host:10.0.0.5",
		AppliesTo:   &model.FactScope{Kind: model.ScopeEndpoint, Value: "/web/y"},
		EvidenceIDs: []string{token.ID},
	})

	// The host may be spelled with the ledger's entity prefix or as the bare
	// host; the filter compares the recorded identity, not the spelling.
	if _, err := st.SetGoalCoverageScope(goal.ID, &model.GoalCoverage{
		Hosts:        []string{"host:10.0.0.5"},
		PathPrefixes: []string{"/web"},
		Conditions:   []string{"anonymous"},
	}); err != nil {
		t.Fatal(err)
	}

	r := s.coverageReceipt(goal.ID, []string{tested.ID})
	if r.TotalKnown || r.ObservedCells != 3 || r.Covered != 1 || r.Untested != 2 || r.Total != 3 {
		t.Fatalf("declared-scope counters = known:%v observed_cells:%d covered:%d untested:%d total:%d, want false/3/1/2/3",
			r.TotalKnown, r.ObservedCells, r.Covered, r.Untested, r.Total)
	}
	if len(r.BlindSpots) != 2 {
		t.Fatalf("blind spots = %+v, want the two untested cells", r.BlindSpots)
	}
	if !strings.Contains(r.Note, "已观察 3 项") || !strings.Contains(r.Note, "验收总量未知") || !strings.Contains(r.Note, "不是验收比例") {
		t.Fatalf("receipt note does not state the discovered-surface-only wording: %q", r.Note)
	}
	// The material census is still written beside the surface counters.
	if len(r.Full) != 1 || r.Full[0].Fact != tested.ID {
		t.Fatalf("full material bucket = %+v, want the cited fact", r.Full)
	}
	keys := map[string]bool{}
	titles := ""
	for _, bs := range r.BlindSpots {
		if bs.Key == "" || bs.Reason != "未测" || !strings.Contains(bs.Title, "/web/") {
			t.Fatalf("blind spot = %+v, want a keyed untested cell row", bs)
		}
		if keys[bs.Key] {
			t.Fatalf("duplicate blind-spot key %q", bs.Key)
		}
		keys[bs.Key] = true
		titles += bs.Title + "\n"
	}
	for _, want := range []string{"/web/b", "/web/c"} {
		if !strings.Contains(titles, want) {
			t.Fatalf("blind spots missing %s:\n%s", want, titles)
		}
	}
}

// A declared range with no derivable cell is not "0/0 covered". If the ledger
// has not discovered an endpoint in that range yet, the receipt must say the
// total is unknown; otherwise an empty projection would pass as complete and
// the stop line would have nothing to judge.
func TestCoverageReceiptDeclaredRangeWithoutSurfaceIsUnknown(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	g, err := st.AddGoal(model.Goal{Statement: "覆盖一个还没有 surface 的范围"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.SetGoalCoverageScope(g.ID, &model.GoalCoverage{
		Hosts: []string{"host:10.9.9.9"}, PathPrefixes: []string{"/"},
	}); err != nil {
		t.Fatal(err)
	}
	r := (&Server{Store: st, DataDir: dir}).coverageReceipt(g.ID, nil)
	if r.TotalKnown || r.Covered != 0 || r.Untested != 0 || len(r.BlindSpots) != 0 {
		t.Fatalf("empty declared range = %+v, want total-unknown and no cells", r)
	}
	if !strings.Contains(r.Note, "总量未知") || !strings.Contains(r.Note, "已观察 0 项") {
		t.Fatalf("empty range note = %q", r.Note)
	}
}

// manifestReceiptFixture builds a goal carrying the A/B/C acceptance manifest
// plus one evidenced, attributable result on member A. Members are sorted
// keys on 10.0.0.5: /a (接口 A), /b, /c.
func manifestReceiptFixture(t *testing.T, members int) (*Server, *store.Store, model.Goal, model.Fact, model.Evidence) {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{Store: st, DataDir: dir}
	goal, err := st.AddGoal(model.Goal{Statement: "覆盖 A、B、C 三个接口"})
	if err != nil {
		t.Fatal(err)
	}
	keys := []string{"/a", "/b", "/c"}[:members]
	membersList := make([]model.CoverageMember, 0, len(keys))
	for _, k := range keys {
		membersList = append(membersList, model.CoverageMember{Key: "10.0.0.5|endpoint|" + k})
	}
	if _, err := st.SaveGoalDocumentWithManifest(st.GoalRevision(goal.ID), goal.ID, "覆盖 A、B、C 三个接口", "", "", "", "operator", &model.CoverageManifest{
		Mode: model.CoverageModeAll, Source: "goal-document@v1", Members: membersList,
	}, true); err != nil {
		t.Fatal(err)
	}
	e, err := st.AddEvidence(model.Evidence{
		URI: "in_1/a.html", Name: "a.html",
		Conditions: &model.EvidenceConditions{Auth: model.AuthAnonymous},
		Digest:     strings.Repeat("a", 64),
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
	return s, st, goal, factA, e
}

// manifestMember returns the receipt row for one member key.
func manifestMember(r *model.CoverageReceipt, key string) *model.ReceiptItem {
	if r.Manifest == nil {
		return nil
	}
	for i := range r.Manifest.Items {
		if r.Manifest.Items[i].Key == key {
			return &r.Manifest.Items[i]
		}
	}
	return nil
}

// The enumerating manifest answers the 1/3 question: member A has an
// attributable result bound to its own original, B and C stay listed as
// missing with their slots kept, and the top-level counters read 1 of 3.
func TestCoverageReceiptManifestAllCountsOneOfThree(t *testing.T) {
	s, _, goal, factA, e := manifestReceiptFixture(t, 3)
	r := s.coverageReceipt(goal.ID, []string{factA.ID})
	if r.Manifest == nil {
		t.Fatalf("no manifest receipt: %+v", r)
	}
	m := r.Manifest
	if m.Mode != model.CoverageModeAll || m.Source != "goal-document@v1" || m.Revision != 1 {
		t.Fatalf("manifest header = %+v", m)
	}
	if m.Total != 3 || m.Observed != 1 || m.Missing != 2 || m.Unattributed != 0 || m.Excluded != 0 {
		t.Fatalf("manifest counters = %+v, want 1 observed / 2 missing of 3", m)
	}
	if m.Satisfied {
		t.Fatalf("mode=all must not output satisfied: %+v", m)
	}
	if len(m.Items) != 3 {
		t.Fatalf("items = %+v, want one row per member", m.Items)
	}
	a := manifestMember(r, "10.0.0.5|endpoint|/a")
	if a == nil || a.Status != model.ReceiptObserved || a.Reason != "有结果" ||
		a.Fact != factA.ID || a.FactClaimVersion != factA.ClaimVersion ||
		!reflect.DeepEqual(a.EvidenceIDs, []string{e.ID}) {
		t.Fatalf("member A row = %+v, want the attributable observation", a)
	}
	for _, key := range []string{"10.0.0.5|endpoint|/b", "10.0.0.5|endpoint|/c"} {
		it := manifestMember(r, key)
		if it == nil || it.Status != model.ReceiptMissing || it.Reason != "缺证据" ||
			it.Fact != "" || len(it.EvidenceIDs) != 0 {
			t.Fatalf("member %s row = %+v, want a missing slot", key, it)
		}
	}
	if !r.TotalKnown || r.Total != 3 || r.Covered != 1 || r.Untested != 2 {
		t.Fatalf("top-level counters = known:%v total:%d covered:%d untested:%d, want true/3/1/2",
			r.TotalKnown, r.Total, r.Covered, r.Untested)
	}
	if !strings.Contains(r.Note, "清单验收") || !strings.Contains(r.Note, "有结果 1 / 共 3 项") {
		t.Fatalf("manifest note = %q", r.Note)
	}
	// The material census is still written beside the manifest.
	if len(r.Full) != 1 || r.Full[0].Fact != factA.ID || r.Full[0].Reason != "原件已登记且带可校验摘要（本次未重算字节）" {
		t.Fatalf("full bucket = %+v, want the verified-original wording", r.Full)
	}
}

// An excluded member keeps its place with its reason but is not counted as
// missing: A observed, B missing, C excluded.
func TestCoverageReceiptManifestExcludedMember(t *testing.T) {
	s, st, goal, factA, _ := manifestReceiptFixture(t, 3)
	saved := s.goalByID(goal.ID)
	if saved.CoverageManifest == nil {
		t.Fatal("fixture goal lost its manifest")
	}
	next := *saved.CoverageManifest
	next.Excluded = []model.CoverageExclusion{{Key: "10.0.0.5|endpoint|/c", Reason: "操作员豁免"}}
	if _, err := st.SaveGoalDocumentWithManifest(st.GoalRevision(goal.ID), goal.ID, "覆盖 A、B、C 三个接口", "", "", "", "operator", &next, true); err != nil {
		t.Fatal(err)
	}
	r := s.coverageReceipt(goal.ID, []string{factA.ID})
	m := r.Manifest
	if m == nil || m.Total != 3 || m.Observed != 1 || m.Missing != 1 || m.Excluded != 1 {
		t.Fatalf("manifest counters = %+v, want 1/1/0/1 of 3", m)
	}
	if len(m.Items) != 2 || len(m.Exclusions) != 1 {
		t.Fatalf("items/exclusions = %+v / %+v", m.Items, m.Exclusions)
	}
	if manifestMember(r, "10.0.0.5|endpoint|/c") != nil {
		t.Fatal("excluded member leaked into the item list")
	}
	x := m.Exclusions[0]
	if x.Key != "10.0.0.5|endpoint|/c" || x.Status != model.ReceiptExcluded || x.Reason != "操作员豁免" {
		t.Fatalf("exclusion row = %+v", x)
	}
	if r.Untested != 1 {
		t.Fatalf("top-level untested = %d, want missing only (excluded is not untested)", r.Untested)
	}
}

// An existence goal (mode=any) answers "did we find anything with a result"
// without pretending to know the total: satisfied with one observed cell, no
// 1/N anywhere. A goal without a manifest never grows a manifest section.
func TestCoverageReceiptManifestAnySatisfiedWithoutTotal(t *testing.T) {
	s, st, goal, factA, _ := manifestReceiptFixture(t, 3)
	if _, err := st.SaveGoalDocumentWithManifest(st.GoalRevision(goal.ID), goal.ID, "覆盖 A、B、C 三个接口", "", "", "", "operator", &model.CoverageManifest{
		Mode: model.CoverageModeAny, Source: "operator:goal#coverage",
	}, true); err != nil {
		t.Fatal(err)
	}
	r := s.coverageReceipt(goal.ID, []string{factA.ID})
	m := r.Manifest
	if m == nil {
		t.Fatalf("no manifest receipt: %+v", r)
	}
	if m.Mode != model.CoverageModeAny || m.Source != "operator:goal#coverage" {
		t.Fatalf("manifest header = %+v", m)
	}
	if m.Total != 0 || m.Observed != 1 || !m.Satisfied {
		t.Fatalf("any counters = %+v, want observed 1, satisfied, total undefined", m)
	}
	if len(m.Items) != 1 || m.Items[0].Status != model.ReceiptObserved ||
		m.Items[0].Fact != factA.ID || m.Items[0].Reason != "有结果" || len(m.Items[0].EvidenceIDs) == 0 {
		t.Fatalf("any items = %+v, want the observed cell row", m.Items)
	}
	if r.TotalKnown || r.Total != 0 {
		t.Fatalf("existence must not define a total: known:%v total:%d", r.TotalKnown, r.Total)
	}
	if !strings.Contains(r.Note, "存在性目标") {
		t.Fatalf("any note = %q", r.Note)
	}

	// A goal without a manifest is not silently read as an existence goal.
	plain, err := st.AddGoal(model.Goal{Statement: "旧目标没有清单"})
	if err != nil {
		t.Fatal(err)
	}
	r2 := s.coverageReceipt(plain.ID, nil)
	if r2.Manifest != nil || r2.TotalKnown {
		t.Fatalf("goal without a manifest = %+v, want the plain material census", r2)
	}
}

// A member whose only fact cites two originals cannot say which original
// supports the condition-level result: the member is unattributed, not
// observed, and B/C stay missing beside it.
func TestCoverageReceiptManifestUnattributedMember(t *testing.T) {
	s, st, goal, factA, e := manifestReceiptFixture(t, 3)
	e2, err := st.AddEvidence(model.Evidence{
		URI: "in_1/a2.html", Name: "a2.html",
		Conditions: &model.EvidenceConditions{Auth: model.AuthAnonymous},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpdateFact(factA.ID, func(f *model.Fact) { f.EvidenceIDs = []string{e.ID, e2.ID} }); err != nil {
		t.Fatal(err)
	}
	r := s.coverageReceipt(goal.ID, []string{factA.ID})
	m := r.Manifest
	if m == nil || m.Total != 3 || m.Observed != 0 || m.Missing != 2 || m.Unattributed != 1 {
		t.Fatalf("manifest counters = %+v, want 0 observed / 2 missing / 1 unattributed", m)
	}
	a := manifestMember(r, "10.0.0.5|endpoint|/a")
	if a == nil || a.Status != model.ReceiptUnattributed || a.Reason != "缺可归属证据" ||
		a.Fact != factA.ID || len(a.EvidenceIDs) != 2 {
		t.Fatalf("member A row = %+v, want unattributed with both originals", a)
	}
	for _, key := range []string{"10.0.0.5|endpoint|/b", "10.0.0.5|endpoint|/c"} {
		if it := manifestMember(r, key); it == nil || it.Status != model.ReceiptMissing {
			t.Fatalf("member %s row = %+v, want missing", key, it)
		}
	}
	if !r.TotalKnown || r.Total != 3 || r.Covered != 0 || r.Untested != 3 {
		t.Fatalf("top-level counters = known:%v total:%d covered:%d untested:%d, want true/3/0/3",
			r.TotalKnown, r.Total, r.Covered, r.Untested)
	}
}

// A goal with both a declared scope and a mode=all manifest gets both
// sections: the manifest answers its members (1 of 3) and overrides the
// top-level counters, while the scope section's observed_cells and blind
// spots survive — the universal stop line reads those blind spots, so a
// declared range with an untested cell must still hold the auto-pause.
func TestCoverageReceiptScopeAndManifestBothWritten(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{Store: st, DataDir: dir}
	goal, err := st.AddGoal(model.Goal{Statement: "覆盖 /web，清单 A、B、C"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.SaveGoalDocumentWithManifest(st.GoalRevision(goal.ID), goal.ID, "覆盖 /web，清单 A、B、C", "", "", "", "operator", &model.CoverageManifest{
		Mode:   model.CoverageModeAll,
		Source: "goal-document@v1",
		Members: []model.CoverageMember{
			{Key: "10.0.0.5|endpoint|/web/a"},
			{Key: "10.0.0.5|endpoint|/web/b"},
			{Key: "10.0.0.5|endpoint|/web/c"},
		},
	}, true); err != nil {
		t.Fatal(err)
	}
	anon, err := st.AddEvidence(model.Evidence{
		URI: "in_1/anon.html", Conditions: &model.EvidenceConditions{Auth: model.AuthAnonymous},
	})
	if err != nil {
		t.Fatal(err)
	}
	tested, err := st.AddFact(model.Fact{
		ID: "f_a", IntentID: "in_1", Kind: "vuln", Title: "/web/a 有结果",
		EntityRef: "host:10.0.0.5", AppliesTo: &model.FactScope{Kind: model.ScopeEndpoint, Value: "/web/a"},
		ClaimForm: model.ClaimFormObservation,
		Tags:      []string{model.ResultDenied}, EvidenceIDs: []string{anon.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	// One discovered-but-untested cell inside the declared range.
	if _, err := st.AddFact(model.Fact{
		ID: "f_b", IntentID: "in_1", Kind: "note", Title: "/web/b 只发现",
		EntityRef: "host:10.0.0.5", AppliesTo: &model.FactScope{Kind: model.ScopeEndpoint, Value: "/web/b"},
		EvidenceIDs: []string{anon.ID},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SetGoalCoverageScope(goal.ID, &model.GoalCoverage{Hosts: []string{"host:10.0.0.5"}}); err != nil {
		t.Fatal(err)
	}

	r := s.coverageReceipt(goal.ID, []string{tested.ID})
	if r.Manifest == nil || r.Manifest.Total != 3 || r.Manifest.Observed != 1 || r.Manifest.Missing != 2 {
		t.Fatalf("manifest = %+v, want 1 observed / 2 missing of 3", r.Manifest)
	}
	if r.ObservedCells != 2 {
		t.Fatalf("observed_cells = %d, want the two discovered cells inside the scope", r.ObservedCells)
	}
	if len(r.BlindSpots) != 1 || r.BlindSpots[0].Key == "" || !strings.Contains(r.BlindSpots[0].Key, "/web/b") {
		t.Fatalf("blind spots = %+v, want exactly the untested /web/b cell with its key", r.BlindSpots)
	}
	if !r.TotalKnown || r.Total != 3 || r.Covered != 1 || r.Untested != 2 {
		t.Fatalf("top-level counters = known:%v total:%d covered:%d untested:%d, want true/3/1/2",
			r.TotalKnown, r.Total, r.Covered, r.Untested)
	}
	if !strings.Contains(r.Note, "清单验收") {
		t.Fatalf("note = %q, want the manifest wording", r.Note)
	}
}

// A citation without a registered original is not evidence: a fact with refs
// never becomes full material, whether the refs are its only support (URL-only,
// missing file) or sit beside registered evidence (mixed). "Full" stays
// reserved for facts whose declared citations are all verifiable registered
// originals with no retained pending set. The partial reasons say which gap it
// is: refs only vs. refs besides other material.
func TestCoverageReceiptRefsKeepFactsPartial(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{Store: st, DataDir: dir}
	goal, err := st.AddGoal(model.Goal{Statement: "引用不是已登记原件"})
	if err != nil {
		t.Fatal(err)
	}
	e, err := st.AddEvidence(model.Evidence{
		ID: "e_ok", IntentID: "in_1", URI: "in_1/raw/ok.txt", Digest: strings.Repeat("a", 64),
	})
	if err != nil {
		t.Fatal(err)
	}
	add := func(f model.Fact) model.Fact {
		t.Helper()
		f.IntentID = "in_1"
		out, err := st.AddFact(f)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	full := add(model.Fact{Kind: "vuln", Title: "全部是可核对原件", EvidenceIDs: []string{e.ID}})
	mixed := add(model.Fact{
		Kind: "vuln", Title: "一条已登记加一条缺失引用",
		EvidenceIDs: []string{e.ID},
		Refs:        []model.Ref{{Scheme: model.RefFile, Locator: "raw/missing.txt"}},
	})
	urlOnly := add(model.Fact{
		Kind: "vuln", Title: "只有外部链接",
		Refs: []model.Ref{{Scheme: model.RefURL, Locator: "https://target.example/admin"}},
	})
	pendingAndRefs := add(model.Fact{
		Kind: "vuln", Title: "未完整保全且另有缺失引用",
		EvidenceIDs:     []string{e.ID},
		PendingEvidence: []string{"raw/pending.txt"},
		Refs:            []model.Ref{{Scheme: model.RefFile, Locator: "raw/missing2.txt"}},
	})

	r := s.coverageReceipt(goal.ID, []string{full.ID, mixed.ID, urlOnly.ID, pendingAndRefs.ID})
	if len(r.Full) != 1 || r.Full[0].Fact != full.ID {
		t.Fatalf("full bucket = %+v, want only the fully verifiable fact", r.Full)
	}
	partial := map[string]string{}
	for _, it := range r.Partial {
		partial[it.Fact] = it.Reason
	}
	if got := partial[mixed.ID]; got != refsAlsoPartialReason {
		t.Fatalf("mixed evidence+refs reason = %q, want %q", got, refsAlsoPartialReason)
	}
	if !strings.Contains(partial[mixed.ID], "未计入已登记证据") {
		t.Fatalf("mixed reason does not say refs are not evidence: %q", partial[mixed.ID])
	}
	if got := partial[urlOnly.ID]; got != "只有引用，没有可核对的原件" {
		t.Fatalf("url-only reason = %q, want the refs-only wording", got)
	}
	if got := partial[pendingAndRefs.ID]; !strings.Contains(got, "未完整保全") ||
		!strings.Contains(got, "另有引用没有可核对的原件") {
		t.Fatalf("pending+refs reason = %q, want both gaps named", got)
	}
	for _, f := range []model.Fact{full, mixed, urlOnly, pendingAndRefs} {
		// The gap accounts for refs only: a refs-only fact has no evidence
		// readout, and registering evidence never removes the refs gap.
		if _, ok := partial[f.ID]; ok && len(f.Refs) == 0 {
			t.Fatalf("fact without refs landed in Partial: %q", partial[f.ID])
		}
	}
}

// The refs gap is a separate axis from the retained declared-path set: a
// missing-file ref alone does not create a pending declaration, and an
// unconfirmed declared set without refs keeps its old reason.
func TestPartialReasonDistinguishesRefsFromPendingSet(t *testing.T) {
	byEvidence := map[string]model.Evidence{
		"e_ok": {ID: "e_ok", Digest: strings.Repeat("b", 64)},
	}
	if got := partialReason(model.Fact{ID: "f_1", Kind: "vuln", Refs: []model.Ref{{Scheme: model.RefFile, Locator: "raw/missing.txt"}}}, byEvidence); got != refsOnlyPartialReason {
		t.Fatalf("missing-file-only reason = %q", got)
	}
	if got := partialReason(model.Fact{ID: "f_2", Kind: "vuln", EvidenceIDs: []string{"e_ok"}, PendingEvidence: []string{"raw/a.txt"}}, byEvidence); got != "声明原件未完整保全（具体未登记项未记录）" {
		t.Fatalf("pending-only reason = %q", got)
	}
	if got := partialReason(model.Fact{ID: "f_3", Kind: "vuln", EvidenceIDs: []string{"e_ok"}, Refs: []model.Ref{{Scheme: model.RefURL, Locator: "https://target/x"}}}, byEvidence); got != refsAlsoPartialReason {
		t.Fatalf("evidence+url-ref reason = %q", got)
	}
	// No refs, no pending, verifiable evidence, reviewable kind: full.
	if got := partialReason(model.Fact{ID: "f_4", Kind: "vuln", EvidenceIDs: []string{"e_ok"}}, byEvidence); got != "" {
		t.Fatalf("verifiable fact with no refs = %q, want full", got)
	}
}
