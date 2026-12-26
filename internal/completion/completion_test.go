package completion

import (
	"testing"

	"github.com/kksty/saker/internal/model"
)

func TestWorkFinishedMatchesAttentionAcrossGoalsAndIntents(t *testing.T) {
	met := model.Goal{ID: "g1", Statement: "done", Met: true}
	cases := []struct {
		name      string
		goals     []model.Goal
		intents   []model.Intent
		finished  bool
		attention bool
	}{
		{
			name: "no goals", finished: false, attention: false,
		},
		{
			name: "closed goal only", goals: []model.Goal{{ID: "g1", Statement: "withdrawn", Closed: true}},
			finished: false, attention: false,
		},
		{
			name: "unmet goal", goals: []model.Goal{{ID: "g1", Statement: "open"}},
			finished: false, attention: true,
		},
		{
			name: "met goal", goals: []model.Goal{met},
			finished: true, attention: false,
		},
		{
			name: "stale receipt", goals: []model.Goal{{ID: "g1", Statement: "done", Met: true, ReceiptStale: true}},
			finished: false, attention: true,
		},
		{
			name: "unwaived blind spot",
			goals: []model.Goal{{
				ID: "g1", Statement: "done", Met: true,
				CoverageScope: &model.GoalCoverage{PathPrefixes: []string{"/web"}},
				Coverage:      &model.CoverageReceipt{BlindSpots: []model.ReceiptItem{{Key: "cell:a"}}},
			}},
			finished: false, attention: true,
		},
		{
			name: "waived blind spot",
			goals: []model.Goal{{
				ID: "g1", Statement: "done", Met: true,
				CoverageScope: &model.GoalCoverage{PathPrefixes: []string{"/web"}, Waivers: []string{"cell:a"}},
				Coverage:      &model.CoverageReceipt{BlindSpots: []model.ReceiptItem{{Key: "cell:a"}}},
			}},
			finished: true, attention: false,
		},
		{
			name:  "normal pending intent",
			goals: []model.Goal{met}, intents: []model.Intent{{ID: "in_1", Status: model.StatusPending}},
			finished: false, attention: true,
		},
		{
			name:     "stopped pending intent",
			goals:    []model.Goal{met},
			intents:  []model.Intent{{ID: "in_1", Status: model.StatusPending, StoppedBy: model.StopActorWatchdog, StoppedReason: "guard"}},
			finished: true, attention: false,
		},
		{
			name:     "failed pending intent without stopper",
			goals:    []model.Goal{met},
			intents:  []model.Intent{{ID: "in_1", Status: model.StatusPending, StoppedReason: "run failed"}},
			finished: false, attention: true,
		},
		{
			name:  "running intent",
			goals: []model.Goal{met}, intents: []model.Intent{{ID: "in_1", Status: model.StatusRunning}},
			finished: false, attention: true,
		},
		{
			name:  "waiting intent",
			goals: []model.Goal{met}, intents: []model.Intent{{ID: "in_1", Status: model.StatusWaiting}},
			finished: false, attention: true,
		},
		{
			name:  "parked intent",
			goals: []model.Goal{met}, intents: []model.Intent{{ID: "in_1", Status: model.StatusParked}},
			finished: true, attention: false,
		},
		{
			name:  "done intent",
			goals: []model.Goal{met}, intents: []model.Intent{{ID: "in_1", Status: model.StatusDone}},
			finished: true, attention: false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := WorkFinished(tc.goals, tc.intents); got != tc.finished {
				t.Fatalf("WorkFinished = %v, want %v", got, tc.finished)
			}
			if got := NeedsAttention(tc.goals, tc.intents); got != tc.attention {
				t.Fatalf("NeedsAttention = %v, want %v", got, tc.attention)
			}
		})
	}
}
