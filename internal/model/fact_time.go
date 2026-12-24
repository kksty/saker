package model

import "time"

type TimeConflict struct {
	Fact              string    `json:"fact,omitempty"`
	ObservedAt        time.Time `json:"observed_at"`
	EnteredAt         time.Time `json:"entered_at"`
	DifferenceSeconds int64     `json:"difference_seconds"`
	ObservedSource    string    `json:"observed_source"`
	EnteredSource     string    `json:"entered_source"`
}

func FactEnteredAt(f Fact) (time.Time, bool) {
	if f.CreatedAt.IsZero() {
		return time.Time{}, false
	}
	return f.CreatedAt, true
}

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

func FactObservationOrder(f Fact) (time.Time, bool) {
	if f.ClaimVersion > 1 && (f.ClaimEnteredAt == nil || f.ClaimEnteredAt.IsZero()) {
		return time.Time{}, false
	}
	if f.ObservedAt == nil || FactTimeConflict(f) != nil {
		return time.Time{}, false
	}
	return *f.ObservedAt, true
}
