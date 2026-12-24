package api

import (
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/model"
)

func TestDeclarationExampleLeavesObservedAtOptional(t *testing.T) {
	var b strings.Builder
	writeHandoff(&b, "")
	handoff := b.String()

	schema := ""
	for _, line := range strings.Split(handoff, "\n") {
		if strings.HasPrefix(line, "声明体：") {
			schema = line
		}
	}
	if schema == "" {
		t.Fatal("handoff lost the declaration schema line")
	}
	for _, optional := range []string{`"observed_at"`, `"effective_at"`} {
		if strings.Contains(schema, optional) {
			t.Fatalf("main declaration schema includes optional time field %s", optional)
		}
	}
	for _, want := range []string{
		"`observed_at`/`effective_at` 只在原件或文档有明确时间依据时写",
		"RFC3339，带时区，如 `2026-12-13T10:02:00+08:00`",
		"不得用当前时间、入账时间、文件保存或工具结束时刻代填，也不得互填",
	} {
		if !strings.Contains(handoff, want) {
			t.Fatalf("可选的观察时间说明缺失 %q", want)
		}
	}
}

func TestFactRowSeparatesDeclaredEffectiveTime(t *testing.T) {
	db := testDB()
	f := db.Facts[0]
	effective := time.Date(2026, 12, 3, 17, 30, 0, 0, time.FixedZone("CST", 8*3600))
	f.EffectiveAt = &effective
	observed := time.Date(2026, 12, 4, 9, 0, 0, 0, time.FixedZone("CST", 8*3600))
	f.ObservedAt = &observed
	f.CreatedAt = time.Date(2026, 12, 4, 10, 0, 0, 0, time.FixedZone("CST", 8*3600))
	db.Facts = []model.Fact{f}
	in := db.Intents[0]
	in.FromFactIDs = []string{f.ID}
	p := BuildPrompt(db, in, "", "", "", 0, false)
	for _, want := range []string{
		"生效于 2026-12-03 17:30+08:00（文档声明）",
		"观察于 2026-12-04 09:00+08:00（声明者填写）",
		"入账于 ",
	} {
		if !strings.Contains(p, want) {
			t.Fatalf("fact row missing %q:\n%s", want, p)
		}
	}
	if strings.Contains(p, "生效时间未提供") {
		t.Fatalf("a declared effective time still showed 未提供:\n%s", p)
	}

	f.EffectiveAt = nil
	db.Facts = []model.Fact{f}
	p = BuildPrompt(db, in, "", "", "", 0, false)
	if !strings.Contains(p, "生效时间未提供（文档未声明；不以观察或入账时间代填）") {
		t.Fatalf("missing effective time was not left unprovided:\n%s", p)
	}
}

func TestPromptCurrentTimeIsAGenerationTime(t *testing.T) {
	db := testDB()
	p := BuildPrompt(db, db.Intents[0], "", "", "", 0, false)
	if !strings.Contains(p, "当前时间：") {
		t.Fatalf("prompt missing the current time line:\n%s", p)
	}
	if !strings.Contains(p, "（本提示生成时刻；不是观察时间，也不要拿它代填 observed_at）") {
		t.Fatalf("current time line does not say it is the generation time:\n%s", p)
	}
}

func TestFactRowDoesNotExtractObservationTimeFromProse(t *testing.T) {
	db := testDB()
	f := db.Facts[0]
	f.ObservedAt = nil
	f.Summary = "2026-12-13 10:02 观察到 /admin 返回 200"
	f.Doc = "observed at 2026-12-13T10:02:00+08:00 during this run"
	db.Facts = []model.Fact{f}
	in := db.Intents[0]
	in.FromFactIDs = []string{f.ID}

	p := BuildPrompt(db, in, "", "", "", 0, false)
	if strings.Contains(p, "观察于") {
		t.Fatalf("正文中的日期被自动提取为观察时间:\n%s", p)
	}
	if !strings.Contains(p, "观察时间未知（未填 observed_at；入账时刻不代填）") {
		t.Fatalf("没有 observed_at 却没有标未知:\n%s", p)
	}
	if !strings.Contains(p, "2026-12-13 10:02 观察到 /admin 返回 200") {
		t.Fatalf("摘要被时间语义改写:\n%s", p)
	}
}

func TestFactRowSeparatesObservationEntryAndProvenance(t *testing.T) {
	db := testDB()
	f := db.Facts[0]
	f.Invocation = &model.DeclarationInvocation{RunID: "r_1", SessionID: "s_1", TurnID: "t_1", CallID: "c_1"}
	db.Facts = []model.Fact{f}
	in := db.Intents[0]
	in.FromFactIDs = []string{f.ID}

	p := BuildPrompt(db, in, "", "", "", 0, false)
	for _, want := range []string{
		"观察时间未知（未填 observed_at；入账时刻不代填）",
		"出处：声明调用 run=r_1 session=s_1 turn=t_1 call=c_1",
	} {
		if !strings.Contains(p, want) {
			t.Fatalf("fact row missing %q:\n%s", want, p)
		}
	}
}
