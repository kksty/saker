package store

import (
	"github.com/kksty/saker/internal/model"
)

func ReviewEligible(f model.Fact) bool {
	if f.Withdrawn() {
		return false
	}
	switch f.Kind {
	case "vuln", "cred":
		return true
	}
	return false
}
