package coverage_test

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/coverage"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

func endpoint(value string) *model.FactScope {
	return &model.FactScope{Kind: model.ScopeEndpoint, Value: value}
}

// 入账顺序与观察顺序分开：created_at 只说明材料何时进入账本，observed_at 才是
// 声明者给出的观察时间。10:02 声明「观察于 18:00」的样本不能因为 18:00 更晚就
// 被选成最新观察；11:00 观察、11:01 入账的另一条才是有依据的观察。矛盾时两个
// 原值与差值、出处并列保留。
//
// 旧实现 seenAt 在缺失 observed_at 时取 created_at，同一个字段既当观察时间又当
// 入账时间，18:00 的未来观察会直接顶掉真实观察。
func TestCellSeparatesEnteredFromObservedOrder(t *testing.T) {
	base := time.Date(2026, 12, 13, 10, 0, 0, 0, time.FixedZone("CST", 8*3600))
	conflicting := base.Add(8 * time.Hour) // 18:00
	observed := base.Add(time.Hour)        // 11:00
	db := store.DB{
		Evidence: []model.Evidence{
			{ID: "e-a", Conditions: conditions(model.AuthAnonymous, "")},
			{ID: "e-b", Conditions: conditions(model.AuthAnonymous, "")},
		},
		Facts: []model.Fact{
			{
				ID: "f-conflict", EntityRef: "host:10.0.0.7", AppliesTo: endpoint("/same"),
				ClaimForm: model.ClaimFormObservation, ClaimVersion: 1, Tags: []string{model.ResultDenied}, EvidenceIDs: []string{"e-a"},
				ObservedAt: &conflicting, CreatedAt: base.Add(2 * time.Minute), // 10:02 声明观察于 18:00
			},
			{
				ID: "f-real", EntityRef: "host:10.0.0.7", AppliesTo: endpoint("/same"),
				ClaimForm: model.ClaimFormObservation, ClaimVersion: 1, Tags: []string{"result:blocked"}, EvidenceIDs: []string{"e-b"},
				ObservedAt: &observed, CreatedAt: base.Add(61 * time.Minute), // 11:00 观察、11:01 入账
			},
		},
	}
	cov := coverage.Build(db)
	if len(cov.Cells) != 1 {
		t.Fatalf("cells = %+v, want one", cov.Cells)
	}
	c := cov.Cells[0]
	// 18:00 的矛盾值不能成为「最新观察」。
	if c.LastObservedAt == nil || !c.LastObservedAt.Equal(observed) {
		t.Fatalf("有依据的最晚观察 = %v, want 11:00", c.LastObservedAt)
	}
	if c.LastEnteredAt == nil || !c.LastEnteredAt.Equal(base.Add(61*time.Minute)) {
		t.Fatalf("入账顺序 = %v, want 11:01", c.LastEnteredAt)
	}
	if c.ObservationUnknown != 1 || c.TimeConflictCount != 1 || len(c.TimeConflicts) != 1 {
		t.Fatalf("无依据观察/矛盾计数 = %d/%d/%+v, want 1/1", c.ObservationUnknown, c.TimeConflictCount, c.TimeConflicts)
	}
	conflict := c.TimeConflicts[0]
	if !conflict.ObservedAt.Equal(conflicting) || !conflict.EnteredAt.Equal(base.Add(2*time.Minute)) ||
		conflict.DifferenceSeconds != int64((7*time.Hour+58*time.Minute)/time.Second) {
		t.Fatalf("矛盾时间没有并列原值/出处/差值: %+v", conflict)
	}
	// 显示行选有依据的观察，不选 18:00 的矛盾行。
	if c.Fact != "f-real" || c.Result != "blocked" {
		t.Fatalf("display = %s/%s, want the evidenced observation f-real/blocked", c.Fact, c.Result)
	}
	if len(c.Observations) != 2 {
		t.Fatalf("Observations = %+v, want both rows listed", c.Observations)
	}
	for _, o := range c.Observations {
		switch o.Fact {
		case "f-conflict":
			if o.ObservedAt == nil || !o.ObservedAt.Equal(conflicting) || o.TimeConflict == nil {
				t.Fatalf("矛盾观察没有保留原值与出处: %+v", o)
			}
		case "f-real":
			if o.ObservedAt == nil || !o.ObservedAt.Equal(observed) || o.TimeConflict != nil {
				t.Fatalf("有依据观察 = %+v", o)
			}
		}
	}
}

// 无观察时间的材料只算入账：晚入账不能被读成晚观察，单元格的观察先后保持
// 未知，未测/盲区状态也不因入账更晚而变化。
func TestUndatedObservationKeepsObservationOrderUnknown(t *testing.T) {
	base := time.Date(2026, 12, 13, 11, 0, 0, 0, time.FixedZone("CST", 8*3600))
	db := store.DB{
		Evidence: []model.Evidence{
			{ID: "e-anon", Conditions: conditions(model.AuthAnonymous, "")},
		},
		Facts: []model.Fact{
			{ID: "f-undated", EntityRef: "host:10.0.0.8", AppliesTo: endpoint("/u"),
				ClaimVersion: 1, EvidenceIDs: []string{"e-anon"}, CreatedAt: base.Add(5 * time.Minute)},
		},
	}
	cov := coverage.Build(db)
	c := cellWithCondition(t, cov, "auth=anonymous")
	if c.LastObservedAt != nil {
		t.Fatalf("无观察时间被读成观察时间: %v", c.LastObservedAt)
	}
	if c.LastEnteredAt == nil || !c.LastEnteredAt.Equal(base.Add(5*time.Minute)) {
		t.Fatalf("入账顺序 = %v, want 11:05", c.LastEnteredAt)
	}
	if c.ObservationUnknown != 1 {
		t.Fatalf("无观察时间计数 = %d, want 1", c.ObservationUnknown)
	}
	if c.Tested {
		t.Fatalf("无结果的材料被算成已测: %+v", c)
	}
}

// 有结果但只引用单份原件的材料，若没有观察时间，仍然是「不知道何时观察」；
// 它的入账时间只用于入账顺序，不用于观察顺序或变更后的观察判断。
func TestTestedCellWithoutObservationTimeDoesNotInventObservationOrder(t *testing.T) {
	base := time.Date(2026, 12, 13, 12, 0, 0, 0, time.FixedZone("CST", 8*3600))
	db := store.DB{
		Evidence: []model.Evidence{
			{ID: "e-anon", Conditions: conditions(model.AuthAnonymous, "")},
		},
		Facts: []model.Fact{
			{ID: "f-tested-undated", EntityRef: "host:10.0.0.9", AppliesTo: endpoint("/t"),
				ClaimForm: model.ClaimFormObservation, ClaimVersion: 1, Tags: []string{model.ResultDenied}, EvidenceIDs: []string{"e-anon"},
				CreatedAt: base.Add(time.Minute)},
		},
	}
	cov := coverage.Build(db)
	c := cellWithCondition(t, cov, "auth=anonymous")
	if !c.Tested || c.Fact != "f-tested-undated" {
		t.Fatalf("cell = %+v, want the tested undated row as display", c)
	}
	if c.LastObservedAt != nil {
		t.Fatalf("无观察时间的已测格给出了观察顺序: %v", c.LastObservedAt)
	}
	if c.ObservationUnknown != 1 {
		t.Fatalf("无观察时间计数 = %d, want 1", c.ObservationUnknown)
	}
	// LastSeen 是显示行的记录时间（这里是入账时间），它不声称观察先后。
	if !c.LastSeen.Equal(base.Add(time.Minute)) {
		t.Fatalf("LastSeen = %v, want the display row's recorded entry time", c.LastSeen)
	}
}

func ptrTime(t time.Time) *time.Time { return &t }

func conditions(auth, principal string) *model.EvidenceConditions {
	return &model.EvidenceConditions{Auth: auth, Principal: principal}
}

// cellWithCondition returns the single cell for cond, failing when absent.
func cellWithCondition(t *testing.T, cov coverage.Coverage, cond string) coverage.Cell {
	t.Helper()
	for _, c := range cov.Cells {
		if c.Condition == cond {
			return c
		}
	}
	t.Fatalf("no cell with condition %q in %+v", cond, cov.Cells)
	return coverage.Cell{}
}

// TestBuildThreeRoutesOneTested reproduces the basic "3 routes, 1 tested"
// surface: one endpoint has a result plus evidence, two only have a recorded
// scope and no result. If an untested fact silently disappeared, Untested
// would be 0 and the two blind spots would be invisible to the board.
func TestBuildThreeRoutesOneTested(t *testing.T) {
	seen := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	db := store.DB{
		Evidence: []model.Evidence{
			{ID: "e-anon", Conditions: conditions(model.AuthAnonymous, "")},
		},
		Facts: []model.Fact{
			{
				ID:          "f-tested",
				EntityRef:   "host:10.0.0.5",
				AppliesTo:   endpoint("/web/a"),
				ClaimForm:   model.ClaimFormObservation,
				Tags:        []string{model.ResultDenied},
				EvidenceIDs: []string{"e-anon"},
				ObservedAt:  ptrTime(seen),
				// 观察发生在入账之前；反过来（观察晚于入账）是矛盾时间，
				// 见 TestCellSeparatesEnteredFromObservedOrder。
				CreatedAt: seen.Add(time.Minute),
			},
			{
				ID:        "f-scope-b",
				EntityRef: "host:10.0.0.5",
				AppliesTo: endpoint("/web/b"),
				CreatedAt: seen.Add(-2 * time.Hour),
			},
			{
				ID:        "f-scope-c",
				EntityRef: "host:10.0.0.5",
				AppliesTo: endpoint("/web/c"),
				CreatedAt: seen.Add(-3 * time.Hour),
			},
		},
	}

	cov := coverage.Build(db)

	if cov.Tested != 1 || cov.Untested != 2 {
		t.Fatalf("Tested/Untested = %d/%d, want 1/2", cov.Tested, cov.Untested)
	}
	if len(cov.Cells) != 3 {
		t.Fatalf("len(Cells) = %d, want 3", len(cov.Cells))
	}
	if len(cov.BlindSpots) != 2 {
		t.Fatalf("len(BlindSpots) = %d, want 2", len(cov.BlindSpots))
	}
	if cov.BlindSpots[0].Selector != "/web/b" || cov.BlindSpots[1].Selector != "/web/c" {
		t.Fatalf("BlindSpots order = %q, %q, want /web/b, /web/c",
			cov.BlindSpots[0].Selector, cov.BlindSpots[1].Selector)
	}

	tested := cellWithCondition(t, cov, "auth=anonymous")
	if !tested.Tested || tested.Result != "denied" || tested.Fact != "f-tested" {
		t.Fatalf("anonymous cell = %+v, want tested denied from f-tested", tested)
	}
	if !tested.LastSeen.Equal(seen) {
		t.Fatalf("LastSeen = %v, want observed_at %v", tested.LastSeen, seen)
	}
	// 两个顺序分开：入账是 10:01，有依据的观察是 10:00。
	if tested.LastObservedAt == nil || !tested.LastObservedAt.Equal(seen) {
		t.Fatalf("LastObservedAt = %v, want %v", tested.LastObservedAt, seen)
	}
	if tested.LastEnteredAt == nil || !tested.LastEnteredAt.Equal(seen.Add(time.Minute)) {
		t.Fatalf("LastEnteredAt = %v, want %v", tested.LastEnteredAt, seen.Add(time.Minute))
	}
	if tested.ObservationUnknown != 0 || tested.TimeConflictCount != 0 {
		t.Fatalf("观察时间齐全却报未知/矛盾: %+v", tested)
	}
	if got := tested.Key; got != "10.0.0.5|endpoint|/web/a|auth=anonymous" {
		t.Fatalf("Key = %q, want stable host/kind/selector/condition key", got)
	}

	for _, c := range cov.BlindSpots {
		if c.Tested {
			t.Fatalf("blind spot %+v is Tested", c)
		}
		if c.Result != "" {
			t.Fatalf("unexpected result on blind spot %+v", c)
		}
		if c.ConditionKnown {
			t.Fatalf("blind spot %+v invented a known condition", c)
		}
	}

	if len(cov.Hosts) != 1 {
		t.Fatalf("len(Hosts) = %d, want 1", len(cov.Hosts))
	}
	if got := cov.Hosts[0]; got.Host != "10.0.0.5" || got.Tested != 1 || got.Untested != 2 || got.Selectors != 3 {
		t.Fatalf("host summary = %+v, want 10.0.0.5 1/2/3", got)
	}
}

// TestUntestedConditionIsBlindSpot covers the "anonymous tested, token only
// observed" gap: the token condition appears in the evidence of a fact that has
// no result. The token cell must be Untested and in BlindSpots; treating the
// whole selector as tested would hide the credential gap.
func TestUntestedConditionIsBlindSpot(t *testing.T) {
	seen := time.Date(2026, 12, 7, 11, 0, 0, 0, time.UTC)
	db := store.DB{
		Evidence: []model.Evidence{
			{ID: "e-anon", Conditions: conditions(model.AuthAnonymous, "")},
			{ID: "e-token", Conditions: conditions(model.AuthToken, "alice")},
		},
		Facts: []model.Fact{
			{
				ID:          "f-anon",
				EntityRef:   "host:api.example.test",
				AppliesTo:   endpoint("/api/users"),
				ClaimForm:   model.ClaimFormObservation,
				Tags:        []string{model.ResultDenied},
				EvidenceIDs: []string{"e-anon"},
				CreatedAt:   seen,
			},
			{
				ID:          "f-token-observed",
				EntityRef:   "host:api.example.test",
				AppliesTo:   endpoint("/api/users"),
				EvidenceIDs: []string{"e-token"},
				CreatedAt:   seen.Add(time.Minute),
			},
		},
	}

	cov := coverage.Build(db)

	if len(cov.Cells) != 2 || cov.Tested != 1 || cov.Untested != 1 {
		t.Fatalf("cells/tested/untested = %d/%d/%d, want 2/1/1",
			len(cov.Cells), cov.Tested, cov.Untested)
	}
	anon := cellWithCondition(t, cov, "auth=anonymous")
	if !anon.Tested {
		t.Fatalf("anonymous cell not tested: %+v", anon)
	}
	token := cellWithCondition(t, cov, "auth=token principal=alice")
	if token.Tested {
		t.Fatalf("token cell tested without a token result: %+v", token)
	}
	if token.Fact != "f-token-observed" || token.ConditionKnown != true {
		t.Fatalf("token cell = %+v, want observed untested condition from f-token-observed", token)
	}
	if len(cov.BlindSpots) != 1 || cov.BlindSpots[0].Condition != token.Condition {
		t.Fatalf("BlindSpots = %+v, want only the token condition", cov.BlindSpots)
	}
}

// TestLegacyFactWithoutAppliesToIsNotEndpoint is the boundary for facts written
// before applies_to existed: no endpoint/prefix cell may be invented, and the
// recorded host identity must not be reinterpreted as a path selector. A host
// cell is allowed; that is the only selector kind such a fact may produce.
func TestLegacyFactWithoutAppliesToIsNotEndpoint(t *testing.T) {
	db := store.DB{
		Facts: []model.Fact{
			{
				ID:        "f-legacy",
				Kind:      "host",
				EntityRef: "host:10.0.0.9",
				Title:     "host discovered",
				CreatedAt: time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC),
			},
		},
	}

	cov := coverage.Build(db)

	if len(cov.Cells) != 1 {
		t.Fatalf("len(Cells) = %d, want one host cell: %+v", len(cov.Cells), cov.Cells)
	}
	c := cov.Cells[0]
	if c.SelectorKind != model.ScopeHost || c.Selector != "10.0.0.9" || c.Host != "10.0.0.9" {
		t.Fatalf("legacy cell = %+v, want host selector 10.0.0.9", c)
	}
	for _, got := range cov.Cells {
		if got.SelectorKind == model.ScopeEndpoint || got.SelectorKind == model.ScopePrefix {
			t.Fatalf("legacy fact produced a %s cell: %+v", got.SelectorKind, got)
		}
	}
	if c.Tested || cov.Tested != 0 || cov.Untested != 1 {
		t.Fatalf("legacy host cell counted as tested: %+v", cov)
	}
}

// TestWithdrawnFactExcluded makes sure withdrawal is audit material, not
// coverage: the withdrawn route would otherwise keep a tested cell alive after
// its author retracted the claim.
func TestWithdrawnFactExcluded(t *testing.T) {
	seen := time.Date(2026, 12, 7, 13, 0, 0, 0, time.UTC)
	retracted := seen.Add(time.Hour)
	db := store.DB{
		Evidence: []model.Evidence{
			{ID: "e-gone", Conditions: conditions(model.AuthAnonymous, "")},
			{ID: "e-live", Conditions: conditions(model.AuthAnonymous, "")},
		},
		Facts: []model.Fact{
			{
				ID:          "f-withdrawn",
				EntityRef:   "host:10.0.0.1",
				AppliesTo:   endpoint("/gone"),
				Tags:        []string{model.ResultDenied},
				EvidenceIDs: []string{"e-gone"},
				RetractedAt: &retracted,
				CreatedAt:   seen,
			},
			{
				ID:          "f-live",
				EntityRef:   "host:10.0.0.1",
				AppliesTo:   endpoint("/live"),
				ClaimForm:   model.ClaimFormObservation,
				Tags:        []string{model.ResultDenied},
				EvidenceIDs: []string{"e-live"},
				CreatedAt:   seen.Add(time.Minute),
			},
		},
	}

	cov := coverage.Build(db)

	if len(cov.Cells) != 1 || cov.Cells[0].Selector != "/live" {
		t.Fatalf("Cells = %+v, want only /live", cov.Cells)
	}
	if cov.Tested != 1 || cov.Untested != 0 {
		t.Fatalf("Tested/Untested = %d/%d, want 1/0", cov.Tested, cov.Untested)
	}
	for _, c := range cov.Cells {
		if c.Fact == "f-withdrawn" {
			t.Fatalf("withdrawn fact supports cell %+v", c)
		}
	}
}

// TestSameCellFactsMergeOnce pins the one-cell-per-surface aggregation: two
// facts on the same host x selector x condition stay one cell, and each fact
// keeps its own Observation naming the single original that supports its
// result. The display fields copy the newest observation; Cell.EvidenceIDs is
// that observation's one original, never a union across facts. The old union
// behaviour silently attributed both originals to one result.
func TestSameCellFactsMergeOnce(t *testing.T) {
	t1 := time.Date(2026, 12, 7, 14, 0, 0, 0, time.UTC)
	t2 := t1.Add(time.Hour)
	db := store.DB{
		Evidence: []model.Evidence{
			{ID: "e-1", Conditions: conditions(model.AuthAnonymous, "")},
			{ID: "e-2", Conditions: conditions(model.AuthAnonymous, "")},
		},
		Facts: []model.Fact{
			{
				ID:           "f-1",
				EntityRef:    "host:10.0.0.2",
				AppliesTo:    endpoint("/same"),
				ClaimForm:    model.ClaimFormObservation,
				ClaimVersion: 1,
				Tags:         []string{model.ResultDenied},
				EvidenceIDs:  []string{"e-1"},
				ObservedAt:   ptrTime(t1),
			},
			{
				ID:             "f-2",
				EntityRef:      "host:10.0.0.2",
				AppliesTo:      endpoint("/same"),
				ClaimForm:      model.ClaimFormObservation,
				ClaimEnteredAt: ptrTime(t2), // The corrected observation is dated by its own journal entry.
				ClaimVersion:   2,
				Tags:           []string{"result:blocked"},
				EvidenceIDs:    []string{"e-2"},
				ObservedAt:     ptrTime(t2),
			},
		},
	}

	cov := coverage.Build(db)

	if len(cov.Cells) != 1 || cov.Tested != 1 || cov.Untested != 0 {
		t.Fatalf("cells/tested/untested = %d/%d/%d, want 1/1/0: %+v",
			len(cov.Cells), cov.Tested, cov.Untested, cov.Cells)
	}
	c := cov.Cells[0]
	if c.Fact != "f-2" || c.Result != "blocked" || c.ClaimVersion != 2 || !c.LastSeen.Equal(t2) {
		t.Fatalf("merged cell = %+v, want the newest observation f-2 / blocked / v2", c)
	}
	if want := []string{"e-2"}; !reflect.DeepEqual(c.EvidenceIDs, want) {
		t.Fatalf("EvidenceIDs = %v, want the display observation's own original %v", c.EvidenceIDs, want)
	}
	// Observations sort by (fact, claim version), so f-1 comes first even
	// though f-2 supplies the display row.
	want := []coverage.Observation{
		{Result: "denied", Fact: "f-1", ClaimVersion: 1, EvidenceIDs: []string{"e-1"}, ObservedAt: ptrTime(t1)},
		{Result: "blocked", Fact: "f-2", ClaimVersion: 2, EvidenceIDs: []string{"e-2"}, ObservedAt: ptrTime(t2)},
	}
	if !reflect.DeepEqual(c.Observations, want) {
		t.Fatalf("Observations = %+v, want %+v", c.Observations, want)
	}
	if len(cov.Unattributed) != 0 {
		t.Fatalf("single-original facts must not be unattributed: %+v", cov.Unattributed)
	}
}

// TestTestedFactWinsOverNewerUntestedFact pins the display precedence: an older
// observation that actually has a result and evidence must not be replaced by a
// newer observation of the same cell that has no result (which would turn a
// tested cell into a blind spot). Cell.EvidenceIDs is that observation's own
// original — the old union with the newer fact's evidence attributed an
// original to a result it never supported.
func TestTestedFactWinsOverNewerUntestedFact(t *testing.T) {
	older := time.Date(2026, 12, 7, 15, 0, 0, 0, time.UTC)
	newer := older.Add(time.Hour)
	db := store.DB{
		Evidence: []model.Evidence{
			{ID: "e-old", Conditions: conditions(model.AuthAnonymous, "")},
			{ID: "e-new", Conditions: conditions(model.AuthAnonymous, "")},
		},
		Facts: []model.Fact{
			{
				ID:          "f-tested",
				EntityRef:   "host:10.0.0.3",
				AppliesTo:   endpoint("/keep"),
				ClaimForm:   model.ClaimFormObservation,
				Tags:        []string{model.ResultDenied},
				EvidenceIDs: []string{"e-old"},
				ObservedAt:  ptrTime(older),
			},
			{
				ID:          "f-newer",
				EntityRef:   "host:10.0.0.3",
				AppliesTo:   endpoint("/keep"),
				EvidenceIDs: []string{"e-new"},
				ObservedAt:  ptrTime(newer),
			},
		},
	}

	cov := coverage.Build(db)

	if len(cov.Cells) != 1 {
		t.Fatalf("len(Cells) = %d, want 1", len(cov.Cells))
	}
	c := cov.Cells[0]
	if !c.Tested || c.Fact != "f-tested" || c.Result != "denied" || !c.LastSeen.Equal(older) {
		t.Fatalf("cell = %+v, want tested older fact f-tested", c)
	}
	if len(c.Observations) != 1 {
		t.Fatalf("Observations = %+v, want only the tested fact's observation", c.Observations)
	}
	if want := []string{"e-old"}; !reflect.DeepEqual(c.EvidenceIDs, want) {
		t.Fatalf("EvidenceIDs = %v, want the tested observation's own original %v", c.EvidenceIDs, want)
	}
}

// TestBlindSpotsSortedAcrossHosts pins the stable order board/frontier relies
// on: host, then selector, then condition, including the unknown condition.
func TestBlindSpotsSortedAcrossHosts(t *testing.T) {
	db := store.DB{
		Evidence: []model.Evidence{
			{ID: "e-token", Conditions: conditions(model.AuthToken, "")},
		},
		Facts: []model.Fact{
			{ID: "f-b2", EntityRef: "host:b", AppliesTo: endpoint("/z"), CreatedAt: time.Unix(3, 0)},
			{ID: "f-b1", EntityRef: "host:b", AppliesTo: endpoint("/a"), CreatedAt: time.Unix(2, 0)},
			{
				ID:          "f-a1-token",
				EntityRef:   "host:a",
				AppliesTo:   endpoint("/m"),
				EvidenceIDs: []string{"e-token"},
				CreatedAt:   time.Unix(1, 0),
			},
			{ID: "f-a1-unknown", EntityRef: "host:a", AppliesTo: endpoint("/m"), CreatedAt: time.Unix(1, 0)},
		},
	}

	cov := coverage.Build(db)

	type wantCell struct{ host, selector, condition string }
	want := []wantCell{
		{"a", "/m", ""},
		{"a", "/m", "auth=token"},
		{"b", "/a", ""},
		{"b", "/z", ""},
	}
	if len(cov.BlindSpots) != len(want) {
		t.Fatalf("len(BlindSpots) = %d, want %d: %+v", len(cov.BlindSpots), len(want), cov.BlindSpots)
	}
	for i, w := range want {
		got := cov.BlindSpots[i]
		if got.Host != w.host || got.Selector != w.selector || got.Condition != w.condition {
			t.Fatalf("BlindSpots[%d] = %s/%s/%q, want %s/%s/%q",
				i, got.Host, got.Selector, got.Condition, w.host, w.selector, w.condition)
		}
	}
	if cov.BlindSpots[0].ConditionKnown {
		t.Fatalf("unknown condition cell marked known: %+v", cov.BlindSpots[0])
	}
}

// TestSameFactMultipleConditionsEachCell pins that distinct evidence conditions
// on one fact are separate cells. The current fact-level Result cannot say
// which original supports which condition, so neither cell may carry the
// result: both stay untested and the originals stay queryable as unattributed.
func TestSameFactMultipleConditionsEachCell(t *testing.T) {
	seen := time.Date(2026, 12, 7, 16, 0, 0, 0, time.UTC)
	db := store.DB{
		Evidence: []model.Evidence{
			{ID: "e-anon", Conditions: conditions(model.AuthAnonymous, "")},
			{ID: "e-role", Conditions: conditions(model.AuthRole, "admin")},
		},
		Facts: []model.Fact{
			{
				ID:           "f-both",
				EntityRef:    "host:10.0.0.4",
				AppliesTo:    endpoint("/multi"),
				ClaimVersion: 4,
				Tags:         []string{model.ResultDenied},
				EvidenceIDs:  []string{"e-anon", "e-role"},
				CreatedAt:    seen,
			},
		},
	}

	cov := coverage.Build(db)

	if len(cov.Cells) != 2 || cov.Tested != 0 || cov.Untested != 2 {
		t.Fatalf("cells/tested/untested = %d/%d/%d, want 2/0/2: %+v",
			len(cov.Cells), cov.Tested, cov.Untested, cov.Cells)
	}
	for _, cond := range []string{"auth=anonymous", "auth=role principal=admin"} {
		c := cellWithCondition(t, cov, cond)
		if c.Tested || c.Result != "" || len(c.Observations) != 0 || len(c.EvidenceIDs) != 0 {
			t.Fatalf("condition %q cell = %+v, want untested with no copied result", cond, c)
		}
		if c.Fact != "f-both" {
			t.Fatalf("condition %q Fact = %q, want the contributing-fact pointer f-both", cond, c.Fact)
		}
	}
	if len(cov.Unattributed) != 1 {
		t.Fatalf("Unattributed = %+v, want one entry for f-both", cov.Unattributed)
	}
	u := cov.Unattributed[0]
	if u.Fact != "f-both" || u.ClaimVersion != 4 || u.Host != "10.0.0.4" ||
		u.SelectorKind != model.ScopeEndpoint || u.Selector != "/multi" {
		t.Fatalf("unattributed entry = %+v, want f-both v4 on 10.0.0.4 /multi", u)
	}
	if want := []string{"e-anon", "e-role"}; !reflect.DeepEqual(u.EvidenceIDs, want) {
		t.Fatalf("unattributed EvidenceIDs = %v, want both originals %v", u.EvidenceIDs, want)
	}
	if want := []string{"auth=anonymous", "auth=role principal=admin"}; !reflect.DeepEqual(u.Conditions, want) {
		t.Fatalf("unattributed Conditions = %v, want %v", u.Conditions, want)
	}
}

// TestResultWithoutEvidenceIsUntested pins rule 4: a fact-level result tag
// alone is not a tested cell and must not appear as a cell result. Without a
// cited original in the ledger there is no attributable observation, so the
// cell stays a blind spot instead of inflating Tested.
func TestResultWithoutEvidenceIsUntested(t *testing.T) {
	db := store.DB{
		Facts: []model.Fact{
			{
				ID:        "f-result-only",
				EntityRef: "host:10.0.0.6",
				AppliesTo: endpoint("/no-proof"),
				Tags:      []string{model.ResultDenied},
				CreatedAt: time.Date(2026, 12, 7, 17, 0, 0, 0, time.UTC),
			},
		},
	}

	cov := coverage.Build(db)

	if len(cov.Cells) != 1 || cov.Tested != 0 || cov.Untested != 1 || len(cov.BlindSpots) != 1 {
		t.Fatalf("cells/tested/untested/blind = %d/%d/%d/%d, want 1/0/1/1",
			len(cov.Cells), cov.Tested, cov.Untested, len(cov.BlindSpots))
	}
	c := cov.Cells[0]
	if c.Tested || c.Result != "" || c.ConditionKnown {
		t.Fatalf("cell = %+v, want untested without the unbacked fact-level result", c)
	}
	if c.Fact != "f-result-only" {
		t.Fatalf("Fact = %q, want the contributing-fact pointer f-result-only", c.Fact)
	}
}

// A generalization is only a test when the same selector enumerates at least
// two distinct conditions each carrying an attributable observation. A
// single-condition generalization stays a blind spot (rendered 泛化（未枚举）)
// with its observation kept; a fact citing two originals cannot attribute its
// result to either condition and lands in Unattributed. A hypothesis never
// counts.
func TestGeneralizationCountsOnlyWhenEnumerated(t *testing.T) {
	seen := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	db := store.DB{
		Evidence: []model.Evidence{
			{ID: "e-anon", Conditions: conditions(model.AuthAnonymous, "")},
			{ID: "e-token", Conditions: conditions(model.AuthToken, "user:1")},
		},
		Facts: []model.Fact{
			{
				ID: "f-one", EntityRef: "host:10.0.0.5", AppliesTo: endpoint("/one"),
				ClaimForm: model.ClaimFormGeneralization, Tags: []string{model.ResultDenied},
				EvidenceIDs: []string{"e-anon"}, CreatedAt: seen,
			},
			// The old "enumerated" case cited both originals on one fact: a
			// fact-level result cannot say which original supports which
			// condition, so it is now unattributed and stays untested.
			{
				ID: "f-two", EntityRef: "host:10.0.0.5", AppliesTo: endpoint("/two"),
				ClaimForm: model.ClaimFormGeneralization, Tags: []string{model.ResultDenied},
				EvidenceIDs: []string{"e-anon", "e-token"}, CreatedAt: seen,
			},
			// Enumerated: two facts on the same selector, each citing one
			// original on a different condition.
			{
				ID: "f-enum-a", EntityRef: "host:10.0.0.5", AppliesTo: endpoint("/enum"),
				ClaimForm: model.ClaimFormGeneralization, Tags: []string{model.ResultDenied},
				EvidenceIDs: []string{"e-anon"}, CreatedAt: seen,
			},
			{
				ID: "f-enum-b", EntityRef: "host:10.0.0.5", AppliesTo: endpoint("/enum"),
				ClaimForm: model.ClaimFormGeneralization, Tags: []string{model.ResultDenied},
				EvidenceIDs: []string{"e-token"}, CreatedAt: seen,
			},
			{
				ID: "f-hyp", EntityRef: "host:10.0.0.5", AppliesTo: endpoint("/hyp"),
				ClaimForm: model.ClaimFormHypothesis, Tags: []string{model.ResultDenied},
				EvidenceIDs: []string{"e-anon"}, CreatedAt: seen,
			},
		},
	}
	cov := coverage.Build(db)
	bySelector := map[string]coverage.Cell{}
	for _, c := range cov.Cells {
		bySelector[c.Selector+"|"+c.Condition] = c
	}
	if c := bySelector["/one|auth=anonymous"]; c.Tested {
		t.Fatalf("one-condition generalization counted as tested: %+v", c)
	} else if len(c.Observations) != 1 {
		t.Fatalf("unenumerated generalization lost its observation: %+v", c.Observations)
	}
	for _, cond := range []string{"auth=anonymous", "auth=token principal=user:1"} {
		if c := bySelector["/two|"+cond]; c.Tested {
			t.Fatalf("multi-original generalization counted %q as tested: %+v", cond, c)
		}
	}
	for _, cond := range []string{"auth=anonymous", "auth=token principal=user:1"} {
		if c := bySelector["/enum|"+cond]; !c.Tested {
			t.Fatalf("enumerated generalization lost its %q cell: %+v", cond, c)
		}
	}
	if c := bySelector["/hyp|auth=anonymous"]; c.Tested {
		t.Fatalf("hypothesis counted as tested: %+v", c)
	}
	if cov.Tested != 2 || cov.Untested != 4 {
		t.Fatalf("Tested/Untested = %d/%d, want 2/4", cov.Tested, cov.Untested)
	}
	found := false
	for _, u := range cov.Unattributed {
		if u.Fact == "f-two" {
			found = true
			if want := []string{"e-anon", "e-token"}; !reflect.DeepEqual(u.EvidenceIDs, want) {
				t.Fatalf("f-two unattributed originals = %v, want %v", u.EvidenceIDs, want)
			}
		}
	}
	if !found {
		t.Fatalf("f-two missing from Unattributed: %+v", cov.Unattributed)
	}
}

// TestSameConditionTwoOriginalsTwoResults is the key counter-example: two
// independent facts on the same condition, each citing its own original, may
// carry different results. Both observations survive pointing at their own
// original; neither the results nor the originals may merge into one.
func TestSameConditionTwoOriginalsTwoResults(t *testing.T) {
	seen := time.Date(2026, 12, 7, 18, 0, 0, 0, time.UTC)
	db := store.DB{
		Evidence: []model.Evidence{
			{ID: "e-a", Conditions: conditions(model.AuthAnonymous, "")},
			{ID: "e-b", Conditions: conditions(model.AuthAnonymous, "")},
		},
		Facts: []model.Fact{
			{
				ID:           "f-a",
				EntityRef:    "host:10.0.0.7",
				AppliesTo:    endpoint("/dup"),
				ClaimForm:    model.ClaimFormObservation,
				ClaimVersion: 1,
				Tags:         []string{model.ResultDenied},
				EvidenceIDs:  []string{"e-a"},
				CreatedAt:    seen,
			},
			{
				ID:           "f-b",
				EntityRef:    "host:10.0.0.7",
				AppliesTo:    endpoint("/dup"),
				ClaimForm:    model.ClaimFormObservation,
				ClaimVersion: 1,
				Tags:         []string{"result:blocked"},
				EvidenceIDs:  []string{"e-b"},
				CreatedAt:    seen.Add(time.Minute),
			},
		},
	}

	cov := coverage.Build(db)

	if len(cov.Cells) != 1 || cov.Tested != 1 || cov.Untested != 0 {
		t.Fatalf("cells/tested/untested = %d/%d/%d, want 1/1/0: %+v",
			len(cov.Cells), cov.Tested, cov.Untested, cov.Cells)
	}
	c := cov.Cells[0]
	want := []coverage.Observation{
		{Result: "denied", Fact: "f-a", ClaimVersion: 1, EvidenceIDs: []string{"e-a"}},
		{Result: "blocked", Fact: "f-b", ClaimVersion: 1, EvidenceIDs: []string{"e-b"}},
	}
	if !reflect.DeepEqual(c.Observations, want) {
		t.Fatalf("Observations = %+v, want %+v", c.Observations, want)
	}
	if c.Result != "blocked" || c.Fact != "f-b" {
		t.Fatalf("display = %s/%s, want the newest observation f-b / blocked", c.Fact, c.Result)
	}
	if len(cov.Unattributed) != 0 {
		t.Fatalf("each fact cites one original, Unattributed must stay empty: %+v", cov.Unattributed)
	}
}

// TestOneFactTwoOriginalsIsUnattributed: one fact with a result citing two
// originals on the same condition cannot say which original supports the
// result, so no observation is generated, both originals stay queryable under
// Unattributed with the claim version, and the condition cell stays untested.
func TestOneFactTwoOriginalsIsUnattributed(t *testing.T) {
	seen := time.Date(2026, 12, 7, 19, 0, 0, 0, time.UTC)
	db := store.DB{
		Evidence: []model.Evidence{
			{ID: "e-a", Conditions: conditions(model.AuthAnonymous, "")},
			{ID: "e-b", Conditions: conditions(model.AuthAnonymous, "")},
		},
		Facts: []model.Fact{
			{
				ID:           "f-two-orig",
				EntityRef:    "host:10.0.0.8",
				AppliesTo:    endpoint("/same-cond"),
				ClaimVersion: 3,
				Tags:         []string{model.ResultDenied},
				EvidenceIDs:  []string{"e-a", "e-b"},
				CreatedAt:    seen,
			},
		},
	}

	cov := coverage.Build(db)

	if len(cov.Cells) != 1 || cov.Tested != 0 || cov.Untested != 1 {
		t.Fatalf("cells/tested/untested = %d/%d/%d, want 1/0/1: %+v",
			len(cov.Cells), cov.Tested, cov.Untested, cov.Cells)
	}
	c := cov.Cells[0]
	if c.Tested || c.Result != "" || len(c.Observations) != 0 {
		t.Fatalf("cell = %+v, want untested without an observation", c)
	}
	if len(cov.Unattributed) != 1 {
		t.Fatalf("Unattributed = %+v, want one entry for f-two-orig", cov.Unattributed)
	}
	u := cov.Unattributed[0]
	if u.Fact != "f-two-orig" || u.ClaimVersion != 3 {
		t.Fatalf("unattributed entry = %+v, want f-two-orig v3", u)
	}
	if want := []string{"e-a", "e-b"}; !reflect.DeepEqual(u.EvidenceIDs, want) {
		t.Fatalf("unattributed EvidenceIDs = %v, want both originals %v", u.EvidenceIDs, want)
	}
	if want := []string{"auth=anonymous"}; !reflect.DeepEqual(u.Conditions, want) {
		t.Fatalf("unattributed Conditions = %v, want %v", u.Conditions, want)
	}
}

// TestLegacyMultiOriginalFactKeepsUnknownResult covers rows written before
// claim_form existed: a legacy fact with a result tag and several originals is
// still unattributable, so the condition-level result stays unknown, the
// originals stay queryable and nothing counts as tested.
func TestLegacyMultiOriginalFactKeepsUnknownResult(t *testing.T) {
	seen := time.Date(2026, 12, 7, 20, 0, 0, 0, time.UTC)
	db := store.DB{
		Evidence: []model.Evidence{
			{ID: "e-a", Conditions: conditions(model.AuthAnonymous, "")},
			{ID: "e-b", Conditions: conditions(model.AuthAnonymous, "")},
		},
		Facts: []model.Fact{
			{
				ID:           "f-legacy",
				EntityRef:    "host:10.0.0.9",
				AppliesTo:    endpoint("/legacy"),
				ClaimVersion: 2,
				Tags:         []string{model.ResultDenied},
				EvidenceIDs:  []string{"e-b", "e-a"},
				CreatedAt:    seen,
			},
		},
	}

	cov := coverage.Build(db)

	if cov.Tested != 0 || cov.Untested != 1 || len(cov.Cells) != 1 {
		t.Fatalf("cells/tested/untested = %d/%d/%d, want 1/0/1: %+v",
			len(cov.Cells), cov.Tested, cov.Untested, cov.Cells)
	}
	c := cov.Cells[0]
	if c.Tested || c.Result != "" || len(c.Observations) != 0 {
		t.Fatalf("legacy cell = %+v, want an unknown condition-level result", c)
	}
	if len(cov.Unattributed) != 1 || cov.Unattributed[0].Fact != "f-legacy" || cov.Unattributed[0].ClaimVersion != 2 {
		t.Fatalf("Unattributed = %+v, want f-legacy v2", cov.Unattributed)
	}
	// Sorted originals: the fact cited them out of order on purpose.
	if want := []string{"e-a", "e-b"}; !reflect.DeepEqual(cov.Unattributed[0].EvidenceIDs, want) {
		t.Fatalf("unattributed EvidenceIDs = %v, want sorted %v", cov.Unattributed[0].EvidenceIDs, want)
	}
}

// TestGeneralizationNeedsTwoAttributableConditions pins the selector-level
// enumeration rule: two generalization facts on the same selector, each citing
// one original on a different condition, make both cells tested; with only one
// attributable condition the cell stays untested while keeping its observation.
func TestGeneralizationNeedsTwoAttributableConditions(t *testing.T) {
	seen := time.Date(2026, 12, 7, 21, 0, 0, 0, time.UTC)
	evidence := []model.Evidence{
		{ID: "e-anon", Conditions: conditions(model.AuthAnonymous, "")},
		{ID: "e-token", Conditions: conditions(model.AuthToken, "user:1")},
	}
	gen := func(id, path, ev string) model.Fact {
		return model.Fact{
			ID: id, EntityRef: "host:10.0.1.1", AppliesTo: endpoint(path),
			ClaimForm: model.ClaimFormGeneralization, Tags: []string{model.ResultDenied},
			EvidenceIDs: []string{ev}, CreatedAt: seen,
		}
	}

	// Two distinct conditions on the selector: both generalizations count.
	cov := coverage.Build(store.DB{
		Evidence: evidence,
		Facts: []model.Fact{
			gen("f-gen-anon", "/gate", "e-anon"),
			gen("f-gen-token", "/gate", "e-token"),
		},
	})
	if cov.Tested != 2 || cov.Untested != 0 {
		t.Fatalf("enumerated selector = %d/%d, want 2/0: %+v", cov.Tested, cov.Untested, cov.Cells)
	}

	// One condition only: the generalization stays untested but keeps its
	// observation, so the existing 泛化（未枚举） display still has material.
	cov = coverage.Build(store.DB{
		Evidence: evidence,
		Facts:    []model.Fact{gen("f-gen-anon", "/gate", "e-anon")},
	})
	if cov.Tested != 0 || cov.Untested != 1 {
		t.Fatalf("single-condition selector = %d/%d, want 0/1: %+v", cov.Tested, cov.Untested, cov.Cells)
	}
	c := cov.Cells[0]
	if len(c.Observations) != 1 || c.Observations[0].Fact != "f-gen-anon" {
		t.Fatalf("cell = %+v, want the generalization observation kept", c)
	}
}

// TestCoverageJSONKeepsOldKeysAndAddsNewOnes pins wire compatibility: the new
// observation fields ride along on the existing cell/coverage shapes so an old
// consumer reading the old keys keeps working, and an empty ledger gains
// neither observations nor an unattributed list.
func TestCoverageJSONKeepsOldKeysAndAddsNewOnes(t *testing.T) {
	seen := time.Date(2026, 12, 7, 22, 0, 0, 0, time.UTC)
	db := store.DB{
		Evidence: []model.Evidence{
			{ID: "e-ok", Conditions: conditions(model.AuthAnonymous, "")},
			{ID: "e-x", Conditions: conditions(model.AuthAnonymous, "")},
			{ID: "e-y", Conditions: conditions(model.AuthAnonymous, "")},
		},
		Facts: []model.Fact{
			{
				ID:           "f-ok",
				EntityRef:    "host:10.0.2.1",
				AppliesTo:    endpoint("/tested"),
				ClaimForm:    model.ClaimFormObservation,
				ClaimVersion: 5,
				Tags:         []string{model.ResultDenied},
				EvidenceIDs:  []string{"e-ok"},
				CreatedAt:    seen,
			},
			{
				ID:           "f-multi",
				EntityRef:    "host:10.0.2.1",
				AppliesTo:    endpoint("/multi"),
				ClaimVersion: 6,
				Tags:         []string{model.ResultDenied},
				EvidenceIDs:  []string{"e-y", "e-x"},
				CreatedAt:    seen,
			},
		},
	}
	cov := coverage.Build(db)
	if cov.Tested != 1 || len(cov.Unattributed) != 1 {
		t.Fatalf("fixture = tested %d unattributed %d, want 1/1: %+v", cov.Tested, len(cov.Unattributed), cov)
	}
	b, err := json.Marshal(cov)
	if err != nil {
		t.Fatal(err)
	}
	js := string(b)
	oldKeys := []string{
		`"key"`, `"host"`, `"selector_kind"`, `"selector"`, `"condition"`,
		`"condition_known"`, `"result"`, `"tested"`, `"fact"`, `"evidence_ids"`, `"last_seen"`,
	}
	for _, key := range oldKeys {
		if !strings.Contains(js, key) {
			t.Fatalf("marshalled coverage lost old key %s: %s", key, js)
		}
	}
	newKeys := []string{`"observations"`, `"claim_version"`, `"unattributed"`}
	for _, key := range newKeys {
		if !strings.Contains(js, key) {
			t.Fatalf("marshalled coverage is missing new key %s: %s", key, js)
		}
	}

	empty, err := json.Marshal(coverage.Build(store.DB{}))
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"observations", "unattributed"} {
		if strings.Contains(string(empty), key) {
			t.Fatalf("empty ledger JSON gained %q: %s", key, empty)
		}
	}
}

// TestMissingEvidenceRowIsUntested pins rule 4: a result citing exactly one
// original whose row the ledger does not have cannot be attributed. The
// condition is unknown, the cell stays untested, and the fact-level result
// must not leak onto it. A citation without a row is not unattributed
// material either: there is no original left to keep queryable.
func TestMissingEvidenceRowIsUntested(t *testing.T) {
	db := store.DB{
		Facts: []model.Fact{
			{
				ID:           "f-gone",
				EntityRef:    "host:10.0.3.1",
				AppliesTo:    endpoint("/ghost"),
				ClaimVersion: 1,
				Tags:         []string{model.ResultDenied},
				EvidenceIDs:  []string{"e-missing"},
				CreatedAt:    time.Date(2026, 12, 7, 23, 0, 0, 0, time.UTC),
			},
		},
	}

	cov := coverage.Build(db)

	if len(cov.Cells) != 1 || cov.Tested != 0 || cov.Untested != 1 {
		t.Fatalf("cells/tested/untested = %d/%d/%d, want 1/0/1: %+v",
			len(cov.Cells), cov.Tested, cov.Untested, cov.Cells)
	}
	c := cov.Cells[0]
	if c.Tested || c.Result != "" || len(c.Observations) != 0 || c.ConditionKnown {
		t.Fatalf("cell = %+v, want an untested unknown-condition cell without an observation", c)
	}
	if len(cov.Unattributed) != 0 {
		t.Fatalf("Unattributed = %+v, want none", cov.Unattributed)
	}
}

// TestSingleOriginalHypothesisIsNotAnObservation: a hypothesis never becomes
// an observation even with one in-ledger original and a result — the cell
// stays untested without a copied result, and the row is not unattributed
// material either.
func TestSingleOriginalHypothesisIsNotAnObservation(t *testing.T) {
	db := store.DB{
		Evidence: []model.Evidence{
			{ID: "e-anon", Conditions: conditions(model.AuthAnonymous, "")},
		},
		Facts: []model.Fact{
			{
				ID:           "f-hyp",
				EntityRef:    "host:10.0.3.2",
				AppliesTo:    endpoint("/guess"),
				ClaimForm:    model.ClaimFormHypothesis,
				ClaimVersion: 2,
				Tags:         []string{model.ResultDenied},
				EvidenceIDs:  []string{"e-anon"},
				CreatedAt:    time.Date(2026, 12, 8, 8, 0, 0, 0, time.UTC),
			},
		},
	}

	cov := coverage.Build(db)

	if len(cov.Cells) != 1 || cov.Tested != 0 || cov.Untested != 1 {
		t.Fatalf("cells/tested/untested = %d/%d/%d, want 1/0/1: %+v",
			len(cov.Cells), cov.Tested, cov.Untested, cov.Cells)
	}
	c := cov.Cells[0]
	if c.Tested || c.Result != "" || len(c.Observations) != 0 {
		t.Fatalf("cell = %+v, want untested without an observation", c)
	}
	if len(cov.Unattributed) != 0 {
		t.Fatalf("Unattributed = %+v, want none", cov.Unattributed)
	}
}

// An undeclared/empty claim form is not an observation either: legacy rows and
// lines that omitted the field must not be counted as tested or carry a
// condition-level result. Only an explicit observation is attributable; the
// same fixture with ClaimForm=observation is the positive control.
func TestUndeclaredClaimFormIsNotObservation(t *testing.T) {
	evidence := []model.Evidence{
		{ID: "e-anon", Conditions: conditions(model.AuthAnonymous, "")},
	}
	fact := func(form string) model.Fact {
		return model.Fact{
			ID:           "f-form",
			EntityRef:    "host:10.0.3.5",
			AppliesTo:    endpoint("/undeclared"),
			ClaimForm:    form,
			ClaimVersion: 1,
			Tags:         []string{model.ResultDenied},
			EvidenceIDs:  []string{"e-anon"},
			CreatedAt:    time.Date(2026, 12, 8, 8, 10, 0, 0, time.UTC),
		}
	}

	empty := coverage.Build(store.DB{Evidence: evidence, Facts: []model.Fact{fact("")}})
	if len(empty.Cells) != 1 || empty.Tested != 0 || empty.Untested != 1 {
		t.Fatalf("undeclared form cells/tested/untested = %d/%d/%d, want 1/0/1: %+v",
			len(empty.Cells), empty.Tested, empty.Untested, empty.Cells)
	}
	c := empty.Cells[0]
	if c.Tested || c.Result != "" || len(c.Observations) != 0 {
		t.Fatalf("undeclared form became an observation: %+v", c)
	}
	if len(empty.Unattributed) != 0 {
		t.Fatalf("single-original undeclared form listed as unattributed: %+v", empty.Unattributed)
	}

	explicit := coverage.Build(store.DB{Evidence: evidence, Facts: []model.Fact{fact(model.ClaimFormObservation)}})
	if explicit.Tested != 1 || explicit.Untested != 0 || len(explicit.Cells) != 1 || len(explicit.Cells[0].Observations) != 1 {
		t.Fatalf("explicit observation control = tested %d untested %d cells %+v", explicit.Tested, explicit.Untested, explicit.Cells)
	}
}

// TestEvidenceWithoutConditionsAttributesToUnknownCondition: an in-ledger
// original whose conditions were never recorded is still attributable, its
// observation lands on the unknown-condition cell. A repeated citation id
// deduplicates to the same single original and stays attributable.
func TestEvidenceWithoutConditionsAttributesToUnknownCondition(t *testing.T) {
	seen := time.Date(2026, 12, 8, 8, 30, 0, 0, time.UTC)
	db := store.DB{
		Evidence: []model.Evidence{
			// The row exists but records no condition vector.
			{ID: "e-x"},
		},
		Facts: []model.Fact{
			{
				ID:           "f-cond",
				EntityRef:    "host:10.0.3.3",
				AppliesTo:    endpoint("/raw"),
				ClaimForm:    model.ClaimFormObservation,
				ClaimVersion: 1,
				Tags:         []string{model.ResultDenied},
				EvidenceIDs:  []string{"e-x"},
				CreatedAt:    seen,
			},
			{
				ID:           "f-dup",
				EntityRef:    "host:10.0.3.3",
				AppliesTo:    endpoint("/raw"),
				ClaimForm:    model.ClaimFormObservation,
				ClaimVersion: 1,
				Tags:         []string{"result:blocked"},
				EvidenceIDs:  []string{"e-x", "e-x"},
				CreatedAt:    seen.Add(time.Minute),
			},
		},
	}

	cov := coverage.Build(db)

	if len(cov.Cells) != 1 || cov.Tested != 1 || cov.Untested != 0 {
		t.Fatalf("cells/tested/untested = %d/%d/%d, want 1/1/0: %+v",
			len(cov.Cells), cov.Tested, cov.Untested, cov.Cells)
	}
	c := cov.Cells[0]
	if !c.Tested || c.Condition != "" || c.ConditionKnown {
		t.Fatalf("cell = %+v, want a tested unknown-condition cell", c)
	}
	if len(c.Observations) != 2 {
		t.Fatalf("Observations = %+v, want one per fact", c.Observations)
	}
	want := []coverage.Observation{
		{Result: "denied", Fact: "f-cond", ClaimVersion: 1, EvidenceIDs: []string{"e-x"}},
		{Result: "blocked", Fact: "f-dup", ClaimVersion: 1, EvidenceIDs: []string{"e-x"}},
	}
	if !reflect.DeepEqual(c.Observations, want) {
		t.Fatalf("Observations = %+v, want %+v", c.Observations, want)
	}
	if len(cov.Unattributed) != 0 {
		t.Fatalf("Unattributed = %+v, want none", cov.Unattributed)
	}
}

// TestObservationBeatsNewerUnenumeratedGeneralization pins the display pick:
// a satisfying observation wins over a newer generalization that does not
// enumerate two conditions, so the cell keeps tested with the older row's
// fields while both observations stay listed with their own originals.
func TestObservationBeatsNewerUnenumeratedGeneralization(t *testing.T) {
	t1 := time.Date(2026, 12, 8, 9, 0, 0, 0, time.UTC)
	t2 := t1.Add(time.Hour)
	db := store.DB{
		Evidence: []model.Evidence{
			{ID: "e-obs", Conditions: conditions(model.AuthAnonymous, "")},
			{ID: "e-gen", Conditions: conditions(model.AuthAnonymous, "")},
		},
		Facts: []model.Fact{
			{
				ID:           "f-obs",
				EntityRef:    "host:10.0.3.4",
				AppliesTo:    endpoint("/mix"),
				ClaimForm:    model.ClaimFormObservation,
				ClaimVersion: 1,
				Tags:         []string{model.ResultDenied},
				EvidenceIDs:  []string{"e-obs"},
				ObservedAt:   ptrTime(t1),
			},
			{
				ID:           "f-gen",
				EntityRef:    "host:10.0.3.4",
				AppliesTo:    endpoint("/mix"),
				ClaimForm:    model.ClaimFormGeneralization,
				ClaimVersion: 2,
				Tags:         []string{"result:blocked"},
				EvidenceIDs:  []string{"e-gen"},
				ObservedAt:   ptrTime(t2),
			},
		},
	}

	cov := coverage.Build(db)

	if len(cov.Cells) != 1 || cov.Tested != 1 || cov.Untested != 0 {
		t.Fatalf("cells/tested/untested = %d/%d/%d, want 1/1/0: %+v",
			len(cov.Cells), cov.Tested, cov.Untested, cov.Cells)
	}
	c := cov.Cells[0]
	if c.Fact != "f-obs" || c.Result != "denied" || c.ClaimVersion != 1 || !reflect.DeepEqual(c.EvidenceIDs, []string{"e-obs"}) {
		t.Fatalf("display = %+v, want the satisfying older observation f-obs", c)
	}
	if !c.LastSeen.Equal(t1) {
		t.Fatalf("LastSeen = %v, want the display observation's time %v", c.LastSeen, t1)
	}
	// Observations sort by (fact, claim version): f-gen comes before f-obs
	// even though f-obs supplies the display row.
	want := []coverage.Observation{
		{Result: "blocked", Fact: "f-gen", ClaimVersion: 2, EvidenceIDs: []string{"e-gen"}, ObservedAt: ptrTime(t2)},
		{Result: "denied", Fact: "f-obs", ClaimVersion: 1, EvidenceIDs: []string{"e-obs"}, ObservedAt: ptrTime(t1)},
	}
	if !reflect.DeepEqual(c.Observations, want) {
		t.Fatalf("Observations = %+v, want %+v", c.Observations, want)
	}
}

// TestUnattributedSortedStably pins the unattributed list order: host, then
// selector kind, selector and fact, whatever order the facts arrived in.
func TestUnattributedSortedStably(t *testing.T) {
	seen := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	multi := func(id, host, path string) model.Fact {
		return model.Fact{
			ID:           id,
			EntityRef:    "host:" + host,
			AppliesTo:    endpoint(path),
			ClaimVersion: 1,
			Tags:         []string{model.ResultDenied},
			EvidenceIDs:  []string{"e-2", "e-1"},
			CreatedAt:    seen,
		}
	}
	db := store.DB{
		Evidence: []model.Evidence{
			{ID: "e-1", Conditions: conditions(model.AuthAnonymous, "")},
			{ID: "e-2", Conditions: conditions(model.AuthAnonymous, "")},
		},
		// Deliberately out of the expected order.
		Facts: []model.Fact{
			multi("f-b", "10.0.3.6", "/z"),
			multi("f-c", "10.0.3.7", "/a"),
			multi("f-a", "10.0.3.5", "/same"),
		},
	}

	cov := coverage.Build(db)

	if len(cov.Unattributed) != 3 {
		t.Fatalf("Unattributed = %+v, want three entries", cov.Unattributed)
	}
	want := []struct{ host, kind, selector, fact string }{
		{"10.0.3.5", model.ScopeEndpoint, "/same", "f-a"},
		{"10.0.3.6", model.ScopeEndpoint, "/z", "f-b"},
		{"10.0.3.7", model.ScopeEndpoint, "/a", "f-c"},
	}
	for i, w := range want {
		u := cov.Unattributed[i]
		if u.Host != w.host || u.SelectorKind != w.kind || u.Selector != w.selector || u.Fact != w.fact {
			t.Fatalf("Unattributed[%d] = %s/%s/%s/%s, want %s/%s/%s/%s",
				i, u.Host, u.SelectorKind, u.Selector, u.Fact, w.host, w.kind, w.selector, w.fact)
		}
	}
}
