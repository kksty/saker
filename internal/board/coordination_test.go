package board

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

// A completed external action is invisible to every other direction: nothing
// waits on it and no fact has to follow it. Before this projection a run could
// restart a shared asset and the next direction kept acting on the old map with
// no board row saying so. The board now lists the completed action until a live
// fact on the recorded entity proves someone recorded the new state.
//
// Failure this reproduces: a completed action with no state fact produced no
// board row at all, and an action on an entity whose only fact predates it
// looked the same as a reconciled one. Boundary: a fact observed *before* the
// action does not clear the gap; a fact on another entity does not either; a
// fact written by a *different* direction does, because the join is the recorded
// entity, not the intent that acted.
func TestCompletedActionWithoutRecordedStateFactStaysVisible(t *testing.T) {
	base := time.Date(2026, 12, 3, 18, 40, 10, 0, time.UTC)
	const entity = "host:10.0.185.16"
	db := store.DB{
		Intents: []model.Intent{
			{ID: "in_a", Title: "route A", Status: model.StatusRunning, InterestEntityRefs: []string{entity}},
			{ID: "in_b", Title: "route B", Status: model.StatusRunning, InterestEntityRefs: []string{entity}},
			{ID: "in_c", Title: "route C", Status: model.StatusRunning, InterestEntityRefs: []string{entity}},
		},
		Facts: []model.Fact{
			// The old map: observed before the action, so it says nothing about
			// the state the action left behind.
			{ID: "f_old", Kind: "host", Title: "10.0.185.16", EntityRef: entity, CreatedAt: base.Add(-time.Hour)},
		},
		Actions: []model.ExternalAction{
			{ID: "ax_1", IntentID: "in_a", Name: "restart service", Reference: "svc-1", EntityRef: entity,
				State: model.ActionCompleted, Version: 2, CreatedAt: base.Add(-time.Minute), UpdatedAt: base},
		},
	}

	v := BuildFromDB(db, 20)
	c := v.Coordination
	if c == nil {
		t.Fatal("completed action on a shared entity was not projected")
	}
	if c.UnreconciledTotal != 1 || len(c.Unreconciled) != 1 {
		t.Fatalf("gaps = %+v, want the one completed action", c.Unreconciled)
	}
	gap := c.Unreconciled[0]
	if gap.ActionID != "ax_1" || gap.Status != ActionNoStateFact || gap.EntityRef != entity || gap.IntentID != "in_a" {
		t.Fatalf("gap row = %+v", gap)
	}
	if !strings.Contains(gap.Hint, entity) || !strings.Contains(gap.Hint, "重置/变更") {
		t.Fatalf("hint does not say what to record: %q", gap.Hint)
	}

	// Same screen: three running directions on the same entity, and the action
	// that changed it — the commander's "who is moving the same entity".
	occ := entityRow(t, c, entity)
	if occ.Running != 3 || len(occ.RunningIntents) != 3 || len(occ.Actions) != 1 || occ.Actions[0].ID != "ax_1" {
		t.Fatalf("entity occupancy = %+v", occ)
	}
	if occ.Facts != 1 || occ.LastFactAt == nil || !occ.LastFactAt.Equal(base.Add(-time.Hour)) {
		t.Fatalf("entity facts = %+v", occ)
	}

	// A fact the *acting* direction's peer recorded on the same entity after the
	// action closes the gap: coordination is per entity, not per intent. The
	// closing fact must carry an evidence-backed observation time at/after the
	// completion — a merely late ledger entry no longer counts (see the
	// observation-order tests below).
	observedAfterAction := base.Add(47 * time.Minute)
	db.Facts = append(db.Facts, model.Fact{ID: "f_new", IntentID: "in_b", Kind: "host", Title: "10.0.185.16",
		Summary: "internal network moved to 172.19", EntityRef: entity,
		ObservedAt: &observedAfterAction, CreatedAt: base.Add(48 * time.Minute)})
	if got := BuildFromDB(db, 20).Coordination; got != nil && got.UnreconciledTotal != 0 {
		t.Fatalf("a post-action fact on the entity did not reconcile: %+v", got.Unreconciled)
	}

	// A fact on another entity, and a withdrawn fact on this one, do not.
	other := store.DB{
		Intents: db.Intents,
		Facts: []model.Fact{
			{ID: "f_other", Kind: "host", Title: "10.0.185.17", EntityRef: "host:10.0.185.17", CreatedAt: base.Add(time.Minute)},
			{ID: "f_withdrawn", Kind: "host", EntityRef: entity, CreatedAt: base.Add(time.Minute), RetractedAt: &base, RetractionReason: "fixture"},
		},
		Actions: db.Actions,
	}
	if got := BuildFromDB(other, 20).Coordination; got == nil || got.UnreconciledTotal != 1 {
		t.Fatalf("unrelated/withdrawn facts cleared the gap: %+v", got)
	}

	// Unrecorded entity: the board cannot match facts to it, so it reports the
	// association as unknown instead of guessing one from the action's text.
	unknown := store.DB{
		Intents: db.Intents,
		Facts:   []model.Fact{{ID: "f_a", Kind: "host", EntityRef: entity, CreatedAt: base.Add(time.Minute)}},
		Actions: []model.ExternalAction{{ID: "ax_2", IntentID: "in_c", Name: "reset container", Reference: "10.0.185.16",
			State: model.ActionCompleted, Version: 2, CreatedAt: base, UpdatedAt: base.Add(time.Minute)}},
	}
	got := BuildFromDB(unknown, 20).Coordination
	if got == nil || len(got.Unreconciled) != 1 || got.Unreconciled[0].Status != ActionEntityUnknown {
		t.Fatalf("action without entity_ref = %+v, want an unknown association", got)
	}
	if strings.Contains(got.Unreconciled[0].Hint, entity) {
		t.Fatalf("hint guessed an entity from the reference text: %q", got.Unreconciled[0].Hint)
	}
}

// Occupancy counts only running directions that recorded the entity. A running
// direction that names no entity is reported as unknown rather than placed by
// matching its title text; a pending direction is not "currently on" anything.
//
// Failure this reproduces: the board had no cross-direction entity view, so
// three directions on one host were three unrelated rows. Boundary: matching
// titles for the address would guess; the projection reads recorded refs only.
func TestEntityOccupancyUsesRecordedRefsAndReportsUnknown(t *testing.T) {
	db := store.DB{
		Intents: []model.Intent{
			{ID: "in_1", Title: "10.0.0.5 提权", Status: model.StatusRunning, InterestEntityRefs: []string{"host:10.0.0.5"}},
			{ID: "in_2", Title: "another route", Status: model.StatusRunning, InterestEntityRefs: []string{" host:10.0.0.5 ", "host:10.0.0.5"}},
			// No interest refs: the title names the same address, which the
			// projection must ignore.
			{ID: "in_3", Title: "10.0.0.5 横向", Status: model.StatusRunning},
			{ID: "in_pending", Title: "queued route", Status: model.StatusPending, InterestEntityRefs: []string{"host:10.0.0.5"}},
		},
	}
	c := BuildFromDB(db, 20).Coordination
	if c == nil {
		t.Fatal("running intents on a recorded entity produced no coordination")
	}
	row := entityRow(t, c, "host:10.0.0.5")
	if row.Running != 2 || len(row.RunningIntents) != 2 {
		t.Fatalf("running count = %+v, want the two directions that recorded the ref", row)
	}
	for _, id := range row.RunningIntents {
		if id == "in_3" || id == "in_pending" {
			t.Fatalf("unrecorded/pending direction was placed on the entity: %+v", row.RunningIntents)
		}
	}
	if len(c.RunningWithoutEntity) != 1 || c.RunningWithoutEntity[0] != "in_3" {
		t.Fatalf("unknown running directions = %+v", c.RunningWithoutEntity)
	}
	if c.RunningWithoutEntityCount != 1 {
		t.Fatalf("unknown count = %d", c.RunningWithoutEntityCount)
	}
	if !strings.Contains(c.Note, "未知") && !strings.Contains(c.Note, "没有记录实体") {
		t.Fatalf("note does not state the unknown rule: %q", c.Note)
	}
}

// The board is bounded. The projection keeps the ledger-wide total and cuts the
// list, and it shows entities with running directions before fact-only ones, so
// a large asset map cannot push the occupancy signal out of the prompt.
func TestCoordinationIsBoundedAndKeepsItsTotal(t *testing.T) {
	db := store.DB{}
	base := time.Date(2026, 12, 3, 18, 0, 0, 0, time.UTC)
	for i := 0; i < 20; i++ {
		ref := "host:10.0.0." + string(rune('a'+i))
		db.Facts = append(db.Facts, model.Fact{ID: "f_" + ref, Kind: "host", EntityRef: ref, CreatedAt: base.Add(time.Duration(i) * time.Minute)})
	}
	db.Intents = []model.Intent{{ID: "in_live", Status: model.StatusRunning, InterestEntityRefs: []string{"host:10.0.0.z"}}}
	c := BuildFromDB(db, 20).Coordination
	if c == nil {
		t.Fatal("no coordination projection")
	}
	if c.EntityTotal != 21 {
		t.Fatalf("entity_total = %d, want the ledger-wide count", c.EntityTotal)
	}
	if len(c.Entities) != coordinationEntities {
		t.Fatalf("entity rows = %d, want the bound %d", len(c.Entities), coordinationEntities)
	}
	// The entity with a running direction sorts first even though the fact-only
	// entities carry data and it has none.
	if c.Entities[0].EntityRef != "host:10.0.0.z" || c.Entities[0].Running != 1 {
		t.Fatalf("first row = %+v, want the occupied entity", c.Entities[0])
	}
	// A prompt reader must be able to see that the list is a digest.
	p := ForPrompt(BuildFromDB(db, 20))
	if p.PromptDigest == nil {
		t.Fatal("prompt copy lost the bounded-list digest")
	}
	byList := map[string]PromptBound{}
	for _, b := range p.PromptDigest.Bounded {
		byList[b.List] = b
	}
	got, ok := byList["coordination.entities"]
	if !ok || got.Shown != coordinationEntities || got.Total != 21 || !got.Cut {
		t.Fatalf("coordination digest = %+v", got)
	}
}

// A ledger with no entity refs and no actions must not grow a coordination
// section: absence is shown as absence, not as a zero-filled object.
func TestCoordinationIsAbsentWithoutEntitiesOrActions(t *testing.T) {
	db := store.DB{Intents: []model.Intent{{ID: "in_1", Title: "no refs", Status: model.StatusPending}}}
	v := BuildFromDB(db, 20)
	if v.Coordination != nil {
		t.Fatalf("empty coordination = %+v", v.Coordination)
	}
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "coordination") {
		t.Fatalf("empty board carries a coordination key: %s", raw)
	}
}

func entityRow(t *testing.T, c *Coordination, ref string) EntityOccupancy {
	t.Helper()
	for _, row := range c.Entities {
		if row.EntityRef == ref {
			return row
		}
	}
	t.Fatalf("entity %s not on the board: %+v", ref, c.Entities)
	return EntityOccupancy{}
}

// 入账顺序与观察顺序必须分开：账本记录的 created_at 只说明这条材料何时进入账本，
// 不说明现场何时被看到。10:02 声明「观察于 18:00」的样本不能因为 18:00 更晚就排
// 成最新观察，也不能消除一次变更之后的观察缺口；恰好 11:00 观察、11:01 入账的
// 另一条才是有依据的观察。矛盾时把两个原值、出处和差值并列交给读者。
//
// 旧实现用 stateFactTime 在缺失 observed_at 时取 created_at，于是晚入账的无时间
// 材料会被读成「之后观察过」，18:00 的未来观察也会直接顶掉真实观察。
func TestObservationOrderSeparatesEnteredFromEvidencedTime(t *testing.T) {
	base := time.Date(2026, 12, 13, 10, 0, 0, 0, time.FixedZone("CST", 8*3600))
	const entity = "host:10.0.0.7"
	conflictingObserved := base.Add(8 * time.Hour) // 18:00
	realObserved := base.Add(time.Hour)            // 11:00
	db := store.DB{
		Intents: []model.Intent{
			{ID: "in_a", Title: "route A", Status: model.StatusRunning, InterestEntityRefs: []string{entity}},
		},
		Facts: []model.Fact{
			{ID: "f_conflict", Kind: "host", EntityRef: entity, ClaimVersion: 1,
				ObservedAt: &conflictingObserved, CreatedAt: base.Add(2 * time.Minute)}, // 10:02 声明观察于 18:00
			{ID: "f_real", Kind: "host", EntityRef: entity, ClaimVersion: 1,
				ObservedAt: &realObserved, CreatedAt: base.Add(61 * time.Minute)}, // 11:00 观察、11:01 入账
		},
		Actions: []model.ExternalAction{
			{ID: "ax_1", IntentID: "in_a", Name: "restart service", State: model.ActionCompleted,
				EntityRef: entity, Version: 2,
				CreatedAt: base.Add(80 * time.Minute), UpdatedAt: base.Add(90 * time.Minute)}, // 11:30 完成
		},
	}

	v := BuildFromDB(db, 20)
	c := v.Coordination
	if c == nil {
		t.Fatal("coordination missing")
	}
	occ := entityRow(t, c, entity)
	// 入账顺序：最新一条是 11:01 入账的 f_real。旧字段 LastFactAt 只表达入账。
	if occ.LastFactAt == nil || !occ.LastFactAt.Equal(base.Add(61*time.Minute)) {
		t.Fatalf("入账顺序 LastFactAt = %v, want 11:01", occ.LastFactAt)
	}
	// 有依据的观察顺序：只有 11:00，不能让 18:00 的矛盾值成为「最新观察」。
	if occ.LastObservedAt == nil || !occ.LastObservedAt.Equal(realObserved) {
		t.Fatalf("有依据的最晚观察 = %v, want 11:00（18:00 是矛盾值）", occ.LastObservedAt)
	}
	if occ.TimeConflictCount != 1 || len(occ.TimeConflicts) != 1 {
		t.Fatalf("矛盾时间 = %+v, want f_conflict 一条", occ.TimeConflicts)
	}
	conflict := occ.TimeConflicts[0]
	if conflict.Fact != "f_conflict" || !conflict.ObservedAt.Equal(conflictingObserved) ||
		!conflict.EnteredAt.Equal(base.Add(2*time.Minute)) ||
		conflict.DifferenceSeconds != int64((7*time.Hour+58*time.Minute)/time.Second) {
		t.Fatalf("矛盾时间没有并列原值/出处/差值: %+v", conflict)
	}
	// 11:30 的变更之后没有有依据的观察：11:00 在它之前，18:00 不能算数。
	if c.UnreconciledTotal != 1 || len(c.Unreconciled) != 1 {
		t.Fatalf("变更后的观察缺口 = %+v, want 仍保留", c.Unreconciled)
	}
	row := c.Unreconciled[0]
	if row.Status != ActionNoStateFact {
		t.Fatalf("gap status = %q", row.Status)
	}
	if row.LastObservedAt == nil || !row.LastObservedAt.Equal(realObserved) {
		t.Fatalf("gap 的已证观察 = %v, want 11:00", row.LastObservedAt)
	}
	if row.TimeConflictCount != 1 {
		t.Fatalf("gap 没说明 18:00 不参与判断: %+v", row)
	}
}

// 晚入账但没有任何观察时间的材料不能证明先后：11:00 完成变更，11:05 才入账的
// 无时间事实既不能关闭缺口，也不能被读成「变更之后的观察」。
func TestLateEnteredFactWithoutObservedAtCannotProveOrder(t *testing.T) {
	base := time.Date(2026, 12, 13, 11, 0, 0, 0, time.FixedZone("CST", 8*3600))
	const entity = "host:10.0.0.8"
	db := store.DB{
		Facts: []model.Fact{
			{ID: "f_late", Kind: "host", EntityRef: entity, CreatedAt: base.Add(5 * time.Minute), Summary: "topology changed"},
		},
		Actions: []model.ExternalAction{
			{ID: "ax_2", IntentID: "in_a", Name: "restart service", State: model.ActionCompleted,
				EntityRef: entity, Version: 2, CreatedAt: base, UpdatedAt: base},
		},
	}
	c := BuildFromDB(db, 20).Coordination
	if c == nil || c.UnreconciledTotal != 1 || len(c.Unreconciled) != 1 {
		t.Fatalf("无观察时间的晚入账材料消除了缺口: %+v", c)
	}
	gap := c.Unreconciled[0]
	if gap.LastObservedAt != nil {
		t.Fatalf("无观察时间被读成观察时间: %v", gap.LastObservedAt)
	}
	if gap.UnobservedFacts != 1 {
		t.Fatalf("未说明无观察时间的材料数: %+v", gap)
	}
	if gap.LastEnteredAt == nil || !gap.LastEnteredAt.Equal(base.Add(5*time.Minute)) {
		t.Fatalf("入账顺序 = %v, want 11:05", gap.LastEnteredAt)
	}
	occ := entityRow(t, c, entity)
	if occ.LastObservedAt != nil {
		t.Fatalf("无观察时间被读成观察时间: %v", occ.LastObservedAt)
	}
	if occ.ObservedUnknown != 1 {
		t.Fatalf("无观察时间的计数 = %d, want 1", occ.ObservedUnknown)
	}
}

// 有依据的观察时间在变更之后时，缺口应关闭：证据来自观察时间，不是入账时间。
func TestEvidencedObservationAfterCompletionClosesGap(t *testing.T) {
	base := time.Date(2026, 12, 13, 12, 0, 0, 0, time.FixedZone("CST", 8*3600))
	const entity = "host:10.0.0.9"
	observed := base.Add(2 * time.Minute)
	db := store.DB{
		Facts: []model.Fact{
			{ID: "f_state", Kind: "host", EntityRef: entity, ObservedAt: &observed, CreatedAt: base.Add(3 * time.Minute)},
		},
		Actions: []model.ExternalAction{
			{ID: "ax_3", IntentID: "in_a", Name: "restart service", State: model.ActionCompleted,
				EntityRef: entity, Version: 2, CreatedAt: base, UpdatedAt: base},
		},
	}
	c := BuildFromDB(db, 20).Coordination
	if c != nil && c.UnreconciledTotal != 0 {
		t.Fatalf("有依据的变更后观察没有关闭缺口: %+v", c.Unreconciled)
	}
}
