package api

// 声明入口的时间语义：常规声明示例不再要求手填观察时间；提示的「当前时间」标明
// 是生成时刻；已有事实行分列观察时间（声明者填写，带时区）与入账时间（平台记录），
// 不把入账/生成时刻代填成 observed_at。

import (
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/model"
)

// 常规声明示例移除需要手填的时间占位，可选字段说明仍然存在；长回合省略
// observed_at 的声明因此不会被示例暗示必须填。
func TestDeclarationExampleLeavesObservedAtOptional(t *testing.T) {
	var b strings.Builder
	writeHandoff(&b, "")
	handoff := b.String()

	if strings.Contains(handoff, `"observed_at":"…"`) {
		t.Fatal("常规声明示例仍有需要手填的 observed_at 占位")
	}
	// The schema is still discoverable and still says how to write it.
	for _, want := range []string{
		`"observed_at":"2026-12-13T10:02:00+08:00"`,
		"观察时间（可选，不要估算）",
		"没有原件时间依据就省略",
		"不用提示生成、文件保存、工具结束或入账时刻代填",
		"也不要按当前时间估算",
		`"effective_at":"2026-12-13T10:02:00+08:00"`,
		"生效时间（可选，文档声明）",
		"读取时显示「未提供」",
		"不用其中一个补齐另一个",
	} {
		if !strings.Contains(handoff, want) {
			t.Fatalf("可选的观察时间说明缺失 %q", want)
		}
	}
}

// 生效时间由文档声明；缺失时事实行显示「未提供」，不拿观察或入账时间代填。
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

	// Absent effective time must say so, not reuse observed/entered.
	f.EffectiveAt = nil
	db.Facts = []model.Fact{f}
	p = BuildPrompt(db, in, "", "", "", 0, false)
	if !strings.Contains(p, "生效时间未提供（文档未声明；不以观察或入账时间代填）") {
		t.Fatalf("missing effective time was not left unprovided:\n%s", p)
	}
}

// 提示的「当前时间」必须标明是生成时刻，并且不能把它当成观察时间。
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

// 正文里出现的日期时间不自动提取为观察时间：只有 observed_at 字段才承载观察
// 时间。摘要层照录供核对原文，平台不从摘要或 doc 里解析时间。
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
	// 摘要照录，供读者核对原文；平台不从摘要里解析时间。
	if !strings.Contains(p, "2026-12-13 10:02 观察到 /admin 返回 200") {
		t.Fatalf("摘要被时间语义改写:\n%s", p)
	}
}

// 事实行的时间出处可见：有声明调用时显示调用身份；无观察时间时写未知，而不是
// 用入账时刻顶上。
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
