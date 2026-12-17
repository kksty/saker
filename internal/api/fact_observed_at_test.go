package api

import (
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/model"
)

// A fact's technique is stable but the environment values it recorded
// (addresses, sessions, identifiers) move with restarts, and the version
// freeze only sees ledger edits — never the scene drifting under an old
// assertion. Before this change the brief gave no way to tell a 5-minute-old
// premise from a 5-day-old one, and a real commander refused to premise on
// fresh facts at all ("实例 IP 每轮会变"). The row front carries the declared
// observation time in the stored zone (and says who declared it), next to the
// ledger's own entry time, never as "N ago": the brief states the round's
// current (generation) time to compare against, and a relative rendering would
// tie tests to the clock. Whether the scene has moved and what to re-establish is
// the reader's judgement — no gate, downgrade or ordering comes with the time.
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
	// The two fact sections share one reading key. Repeating it under both
	// headings duplicated a long paragraph in every brief; the reference section
	// points back when the premise section already stated it.
	const header = "这些是观察当时的断言：行内分列「观察时间（声明者填写，带时区）」与「入账时间（平台记录）」"
	if n := strings.Count(p, header); n != 1 {
		t.Fatalf("time header sentence appeared %d times, want it once per brief:\n%s", n, p)
	}
	if !strings.Contains(p, "时间与实体归属的读法同「派生自这些事实」") {
		t.Fatalf("reference facts lost their pointer to the shared reading key:\n%s", p)
	}

	// A fact without a stated observation time says so: absence must not render
	// as a fabricated time, and the entry time must not fill in.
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

// 10:02 声明观察于 18:00 的矛盾样本：提示词把两个原值、出处与差值并列写出，
// 并明确它不能用来判断观察先后；不能用它排成最新观察。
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

// Readiness carries the same timestamp (with its zone) so the commander can judge
// a premise's age from the page it already reads, without opening each fact row.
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
