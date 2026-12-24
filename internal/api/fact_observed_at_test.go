package api

import (
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/model"
)

func TestFactRowsCarryObservationTime(t *testing.T) {
	at := time.Date(2026, 11, 30, 12, 58, 0, 0, time.FixedZone("CST", 8*3600))
	entered := time.Date(2026, 11, 30, 13, 2, 0, 0, time.FixedZone("CST", 8*3600))
	db := testDB()
	dated := db.Facts[0]
	dated.ObservedAt = &at
	dated.CreatedAt = entered
	db.Facts = []model.Fact{dated}
	in := db.Intents[0]
	in.FromFactIDs = []string{dated.ID}
	in.ContextFactIDs = []string{dated.ID}

	p := BuildPrompt(db, in, "", "", "", 0, false)
	if !strings.Contains(p, "观察于 2026-11-30 12:58+08:00（声明者填写）") {
		t.Fatalf("fact row missing the declared observation time with its zone:\n%s", p)
	}
	if !strings.Contains(p, "入账于 2026-11-30 13:02+08:00（平台记录）") {
		t.Fatalf("fact row missing the platform entry time:\n%s", p)
	}
	const header = "观察时间（声明者填写，带时区）与入账时间分列；观察时间未知不代入账时间"
	if n := strings.Count(p, header); n != 1 {
		t.Fatalf("time header sentence appeared %d times, want it once per brief:\n%s", n, p)
	}
	if !strings.Contains(p, "时间与实体归属的读法同「派生自这些事实」") {
		t.Fatalf("reference facts lost their pointer to the shared reading key:\n%s", p)
	}

	undated := dated
	undated.ObservedAt = nil
	db.Facts = []model.Fact{undated}
	in.FromFactIDs = []string{undated.ID}
	p = BuildPrompt(db, in, "", "", "", 0, false)
	if strings.Contains(p, "观察于") {
		t.Fatalf("undated fact rendered an observation time:\n%s", p)
	}
	if !strings.Contains(p, "观察时间未知（未填 observed_at；入账时刻不代填）") {
		t.Fatalf("undated fact did not mark the observation time unknown:\n%s", p)
	}
}

func TestFactRowShowsContradictoryTimesSideBySide(t *testing.T) {
	entered := time.Date(2026, 12, 13, 10, 2, 0, 0, time.FixedZone("CST", 8*3600))
	observed := time.Date(2026, 12, 13, 18, 0, 0, 0, time.FixedZone("CST", 8*3600))
	db := testDB()
	f := db.Facts[0]
	f.ClaimVersion = 1
	f.CreatedAt = entered
	f.ObservedAt = &observed
	db.Facts = []model.Fact{f}
	in := db.Intents[0]
	in.FromFactIDs = []string{f.ID}

	p := BuildPrompt(db, in, "", "", "", 0, false)
	for _, want := range []string{
		"观察于 2026-12-13 18:00+08:00（声明者填写）",
		"入账于 2026-12-13 10:02+08:00（平台记录）",
		"时间矛盾：观察时间 2026-12-13 18:00+08:00 晚于入账时间 2026-12-13 10:02+08:00（相差 7 小时 58 分）",
		"两个原值并列保留，不能据此判断观察先后",
	} {
		if !strings.Contains(p, want) {
			t.Fatalf("contradictory fact row missing %q:\n%s", want, p)
		}
	}
}

func TestReadinessPremiseCarriesObservedAt(t *testing.T) {
	s, p := newBindingServer(t)
	at := time.Date(2026, 11, 30, 12, 58, 0, 0, time.FixedZone("CST", 8*3600))
	f, err := p.Store.AddFact(model.Fact{Kind: "service", Title: "10.0.0.5:8080", ObservedAt: &at})
	if err != nil {
		t.Fatal(err)
	}
	in, err := p.Store.CreateIntent(model.Intent{Title: "下游", FromFactIDs: []string{f.ID}})
	if err != nil {
		t.Fatal(err)
	}
	ready := s.readiness(p.Store.Snapshot(), in, false)
	if len(ready.Premises) != 1 {
		t.Fatalf("premises = %d, want 1", len(ready.Premises))
	}
	if got := ready.Premises[0].ObservedAt; got != "2026-11-30 12:58+08:00" {
		t.Fatalf("readiness observed_at = %q, want the stored-zone rendering", got)
	}
}
