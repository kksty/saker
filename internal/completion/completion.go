package completion

import "github.com/kksty/saker/internal/model"

func BlindSpotsUnwaived(goals []model.Goal) bool {
	for _, g := range goals {
		if g.Closed || !g.Met || g.CoverageScope == nil || g.Coverage == nil {
			continue
		}
		waived := make(map[string]bool, len(g.CoverageScope.Waivers))
		for _, k := range g.CoverageScope.Waivers {
			waived[k] = true
		}
		for _, bs := range g.Coverage.BlindSpots {
			if !waived[bs.Key] {
				return true
			}
		}
	}
	return false
}

func NeedsAttention(goals []model.Goal, intents []model.Intent) bool {
	unwaived := BlindSpotsUnwaived(goals)
	for _, g := range goals {
		if !g.Closed && (!g.Met || g.ReceiptStale || unwaived) {
			return true
		}
	}
	for _, in := range intents {
		switch in.Status {
		case model.StatusPending:
			if in.StoppedBy == "" {
				return true
			}
		case model.StatusRunning, model.StatusWaiting:
			return true
		}
	}
	return false
}

func WorkFinished(goals []model.Goal, intents []model.Intent) bool {
	if NeedsAttention(goals, intents) || BlindSpotsUnwaived(goals) {
		return false
	}
	for _, g := range goals {
		if !g.Closed {
			return true
		}
	}
	return false
}
