package store

import (
	"github.com/kksty/saker/internal/model"
)

func ReviewEligible(f model.Fact) bool {
	if f.Withdrawn() {
		return false
	}
	return model.IndependentReviewKind(f.Kind)
}
