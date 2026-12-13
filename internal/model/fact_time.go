package model

import "time"

// CreatedAt 记录首次入账。更正版本按该次断言入账时间核对观察时间。

// TimeConflict 是两个不能同时成立的时间原值：声明者填写的观察时间晚于账本
// 记录这条断言的入账时间。观察发生在声明之前、声明在入账之前，所以观察时间
// 晚于入账时间对同一版断言而言是矛盾的。平台不据此改写任何值，只把两端原值、
// 出处和差值交给读者判断。
type TimeConflict struct {
	// Fact 是产生这组矛盾的事实 ID；空表示调用方没带事实身份。
	Fact string `json:"fact,omitempty"`
	// ObservedAt 是声明者填写的观察时间（保留原时区偏移）。
	ObservedAt time.Time `json:"observed_at"`
	// EnteredAt 是账本记录的时间（该版本的入账时刻，保留原时区偏移）。
	EnteredAt time.Time `json:"entered_at"`
	// DifferenceSeconds 是 ObservedAt - EnteredAt 的秒数；正数表示观察时间更晚。
	DifferenceSeconds int64 `json:"difference_seconds"`
	// ObservedSource 说明观察时间来自哪里（哪条事实的哪个字段、由谁填写）。
	ObservedSource string `json:"observed_source"`
	// EnteredSource 说明入账时间来自哪里（平台记录的哪个字段）。
	EnteredSource string `json:"entered_source"`
}

// FactEnteredAt 返回事实第一次进入账本的时刻，零值时间表示没有记录。
func FactEnteredAt(f Fact) (time.Time, bool) {
	if f.CreatedAt.IsZero() {
		return time.Time{}, false
	}
	return f.CreatedAt, true
}

// FactTimeConflict 返回这条断言的观察时间与账本入账时间之间的矛盾，没有矛盾
// 或无法比较时返回 nil。
func FactTimeConflict(f Fact) *TimeConflict {
	entered, field := f.CreatedAt, "created_at"
	if f.ClaimVersion > 1 {
		if f.ClaimEnteredAt == nil {
			return nil
		}
		entered, field = *f.ClaimEnteredAt, "claim_entered_at"
	}
	if f.ObservedAt == nil || entered.IsZero() || !f.ObservedAt.After(entered) {
		return nil
	}
	return &TimeConflict{
		Fact:              f.ID,
		ObservedAt:        *f.ObservedAt,
		EnteredAt:         entered,
		DifferenceSeconds: int64(f.ObservedAt.Sub(entered) / time.Second),
		ObservedSource:    "事实 " + f.ID + " 的 observed_at（声明者填写）",
		EnteredSource:     "事实 " + f.ID + " 的 " + field + "（平台记录的入账时刻）",
	}
}

// FactObservationOrder 返回可以用来排列观察先后、或判断某次观察是否发生在
// 某个时刻之后的观察时间。
//
// 只有 ObservedAt 存在、且没有与账本记录矛盾时才返回 true。缺失 ObservedAt
// 一律返回 false：晚入账的材料不能因为 created_at 更晚就证明它观察得更晚。
func FactObservationOrder(f Fact) (time.Time, bool) {
	if f.ClaimVersion > 1 && (f.ClaimEnteredAt == nil || f.ClaimEnteredAt.IsZero()) {
		return time.Time{}, false
	}
	if f.ObservedAt == nil || FactTimeConflict(f) != nil {
		return time.Time{}, false
	}
	return *f.ObservedAt, true
}
