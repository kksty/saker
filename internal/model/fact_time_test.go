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
