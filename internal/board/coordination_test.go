package board

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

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

	occ := entityRow(t, c, entity)
	if occ.Running != 3 || len(occ.RunningIntents) != 3 || len(occ.Actions) != 1 || occ.Actions[0].ID != "ax_1" {
		t.Fatalf("entity occupancy = %+v", occ)
	}
	if occ.Facts != 1 || occ.LastFactAt == nil || !occ.LastFactAt.Equal(base.Add(-time.Hour)) {
		t.Fatalf("entity facts = %+v", occ)
	}

	observedAfterAction := base.Add(47 * time.Minute)
	db.Facts = append(db.Facts, model.Fact{ID: "f_new", IntentID: "in_b", Kind: "host", Title: "10.0.185.16",
		Summary: "internal network moved to 172.19", EntityRef: entity,
		ObservedAt: &observedAfterAction, CreatedAt: base.Add(48 * time.Minute)})
	if got := BuildFromDB(db, 20).Coordination; got != nil && got.UnreconciledTotal != 0 {
		t.Fatalf("a post-action fact on the entity did not reconcile: %+v", got.Unreconciled)
	}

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

func TestEntityOccupancyUsesRecordedRefsAndReportsUnknown(t *testing.T) {
	db := store.DB{
		Intents: []model.Intent{
			{ID: "in_1", Title: "10.0.0.5 提权", Status: model.StatusRunning, InterestEntityRefs: []string{"host:10.0.0.5"}},
			{ID: "in_2", Title: "another route", Status: model.StatusRunning, InterestEntityRefs: []string{" host:10.0.0.5 ", "host:10.0.0.5"}},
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

func TestEntityOccupancyUsesMountedFactWhenInterestRefsAreEmpty(t *testing.T) {
	const entity = "host:10.0.0.5"
	db := store.DB{
		Facts: []model.Fact{{ID: "f_host", Kind: "host", Title: entity, EntityRef: entity}},
		Intents: []model.Intent{{
			ID: "in_mounted", Title: "验证服务路径", Status: model.StatusRunning,
			FromFactIDs: []string{"f_host"},
		}},
	}
	c := BuildFromDB(db, 20).Coordination
	if c == nil {
		t.Fatal("no coordination projection")
	}
	if c.RunningWithoutEntityCount != 0 {
		t.Fatalf("mounted target was reported as unknown: %+v", c)
	}
	row := entityRow(t, c, entity)
	if row.Running != 1 || len(row.RunningIntents) != 1 || row.RunningIntents[0] != "in_mounted" {
		t.Fatalf("coordination missed the mounted fact entity: %+v", row)
	}
}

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
	if c.Entities[0].EntityRef != "host:10.0.0.z" || c.Entities[0].Running != 1 {
		t.Fatalf("first row = %+v, want the occupied entity", c.Entities[0])
	}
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

func TestObservationOrderSeparatesEnteredFromEvidencedTime(t *testing.T) {
	base := time.Date(2026, 12, 13, 10, 0, 0, 0, time.FixedZone("CST", 8*3600))
	const entity = "host:10.0.0.7"
	conflictingObserved := base.Add(8 * time.Hour)
	realObserved := base.Add(time.Hour)
	db := store.DB{
		Intents: []model.Intent{
			{ID: "in_a", Title: "route A", Status: model.StatusRunning, InterestEntityRefs: []string{entity}},
		},
		Facts: []model.Fact{
			{ID: "f_conflict", Kind: "host", EntityRef: entity, ClaimVersion: 1,
				ObservedAt: &conflictingObserved, CreatedAt: base.Add(2 * time.Minute)},
			{ID: "f_real", Kind: "host", EntityRef: entity, ClaimVersion: 1,
				ObservedAt: &realObserved, CreatedAt: base.Add(61 * time.Minute)},
		},
		Actions: []model.ExternalAction{
			{ID: "ax_1", IntentID: "in_a", Name: "restart service", State: model.ActionCompleted,
				EntityRef: entity, Version: 2,
				CreatedAt: base.Add(80 * time.Minute), UpdatedAt: base.Add(90 * time.Minute)},
		},
	}

	v := BuildFromDB(db, 20)
	c := v.Coordination
	if c == nil {
		t.Fatal("coordination missing")
	}
	occ := entityRow(t, c, entity)
	if occ.LastFactAt == nil || !occ.LastFactAt.Equal(base.Add(61*time.Minute)) {
		t.Fatalf("入账顺序 LastFactAt = %v, want 11:01", occ.LastFactAt)
	}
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
