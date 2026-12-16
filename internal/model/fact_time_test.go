package model

import (
	"testing"
	"time"
)

func at(t *testing.T, v string) time.Time {
	t.Helper()
	ts, err := time.Parse(time.RFC3339, v)
	if err != nil {
		t.Fatal(err)
	}
	return ts
}

// 缺失 observed_at 时观察先后未知：不能拿入账时间（created_at）冒充观察时间，
// 否则 10:02 入账的材料会被读成 10:02 观察，晚入账的无时间材料也会被当成最新
// 观察。边界：created_at 只说明记录何时进入账本，不说明现场何时被看到。
func TestFactObservationOrderRequiresDeclaredObservationTime(t *testing.T) {
	entered := at(t, "2026-12-13T10:02:00+08:00")
	undated := Fact{ID: "f_undated", CreatedAt: entered}
	if _, ok := FactObservationOrder(undated); ok {
		t.Fatal("没有 observed_at 的事实被排出了观察先后：created_at 冒充了观察时间")
	}
	if c := FactTimeConflict(undated); c != nil {
		t.Fatalf("缺失观察时间不应算矛盾：%+v", c)
	}

	observed := at(t, "2026-12-13T09:59:00+08:00")
	dated := Fact{ID: "f_dated", CreatedAt: entered, ObservedAt: &observed}
	got, ok := FactObservationOrder(dated)
	if !ok || !got.Equal(observed) {
		t.Fatalf("有依据的观察时间 = %v/%v，want %v", got, ok, observed)
	}
}

// 10:02 声明观察于 18:00：观察时间晚于这条断言自己的入账时间，观察不可能发生
// 在入账之后，因此不能排为最新观察，也不能证明某次变更之后的观察顺序。两个原值
// 与差值、出处并列保留，供读者判断是时区/笔误还是别的材料。
func TestFactTimeConflictKeepsBothOriginalValues(t *testing.T) {
	entered := at(t, "2026-12-13T10:02:00+08:00")
	observed := at(t, "2026-12-13T18:00:00+08:00")
	f := Fact{ID: "f_conflict", CreatedAt: entered, ObservedAt: &observed, ClaimVersion: 1}

	c := FactTimeConflict(f)
	if c == nil {
		t.Fatal("观察时间晚于入账时间没有并列原值")
	}
	if !c.ObservedAt.Equal(observed) || !c.EnteredAt.Equal(entered) {
		t.Fatalf("原值没有保留：%+v", c)
	}
	if want := int64((7*time.Hour + 58*time.Minute) / time.Second); c.DifferenceSeconds != want {
		t.Fatalf("差值 = %d 秒，want %d 秒", c.DifferenceSeconds, want)
	}
	if c.ObservedSource == "" || c.EnteredSource == "" || c.Fact != "f_conflict" {
		t.Fatalf("出处缺失：%+v", c)
	}
	if _, ok := FactObservationOrder(f); ok {
		t.Fatal("矛盾时间被拿来排观察先后")
	}
}

// 观察时间早于或等于入账时间是正常记录，不构成矛盾；时区偏移不影响比较。
func TestFactTimeConflictAcceptsObservationAtOrBeforeEntry(t *testing.T) {
	entered := at(t, "2026-12-13T10:02:00+08:00")
	cases := []string{
		"2026-12-13T10:02:00+08:00",
		"2026-12-13T02:01:59Z",
		"2026-12-12T20:00:00-05:00",
	}
	for _, raw := range cases {
		observed := at(t, raw)
		f := Fact{ID: "f_ok", CreatedAt: entered, ObservedAt: &observed, ClaimVersion: 1}
		if c := FactTimeConflict(f); c != nil {
			t.Fatalf("observed_at=%s 与入账时间 %s 不应矛盾：%+v", raw, entered, c)
		}
	}
}

// 更正版本（ClaimVersion > 1）的入账时刻不在 Fact 行上：昨日建档、今日更正的
// 事实可以合法地观察于今日，不能用旧 created_at 判成矛盾。读取方据此标注
// 「该版入账时刻未知」，而不是把合法更正静默判错。
func TestFactTimeConflictSkipsCorrectedVersion(t *testing.T) {
	created := at(t, "2026-12-12T09:00:00+08:00")
	observed := at(t, "2026-12-13T09:00:00+08:00")
	f := Fact{ID: "f_corrected", CreatedAt: created, ObservedAt: &observed, ClaimVersion: 2}
	if c := FactTimeConflict(f); c != nil {
		t.Fatalf("更正版本被旧建档时间误判为矛盾：%+v", c)
	}
	if _, ok := FactObservationOrder(f); ok {
		t.Fatal("missing correction time cannot establish order")
	}
	f.ClaimEnteredAt = &observed
	if at2, ok := FactObservationOrder(f); !ok || !at2.Equal(observed) {
		t.Fatalf("更正版本的观察时间 = %v/%v", at2, ok)
	}
}
