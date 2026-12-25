package api

import (
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/project"
)

func expansionReviewServer(t *testing.T, addGoal bool, maxRuns int) (*Server, *project.Project, *wakeObserver) {
	t.Helper()
	s, p := newBindingServer(t)
	s.MaxRuns = maxRuns
	if addGoal {
		if _, err := p.Store.AddGoal(model.Goal{Statement: "开放目标"}); err != nil {
			t.Fatal(err)
		}
	}
	attention := p.Store.CommanderAttention()
	if err := p.Store.CompleteCommanderAttention(attention); err != nil {
		t.Fatal(err)
	}
	obs := startWakeObserver(t, s)
	return s, p, obs
}

func TestSettlingLastIntentWithOpenGoalAndFreeSlotsWakesExpansionReview(t *testing.T) {
	s, p, obs := expansionReviewServer(t, true, 1)
	s.afterIntentSettled(model.RunDone)
	prompt := obs.round(t, "expansion_review", "expansion_review")
	for _, want := range []string{"开放目标", "空闲并发槽", "不自动派发", "不要求填满空槽"} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("expansion review prompt lacks %q:\n%s", want, prompt)
		}
	}
	if intents := p.Store.ListIntents(); len(intents) != 0 {
		t.Fatalf("expansion review auto-created work: %+v", intents)
	}
	if runs := p.Store.Runs(); len(runs) != 0 {
		t.Fatalf("expansion review auto-started a run: %+v", runs)
	}
	if s.maybeWakeForExpansionReview() {
		t.Fatal("back-to-back settle triggered another expansion review inside the cooldown")
	}
	select {
	case got := <-obs.rounds:
		t.Fatalf("cooldown let an extra round through: %q", got.wake)
	case <-time.After(200 * time.Millisecond):
	}
}

func TestExpansionReviewRequiresOpenGoalExplicitCapacityAndNoExistingWork(t *testing.T) {
	cases := []struct {
		name  string
		setup func(t *testing.T, s *Server, p *project.Project)
	}{
		{
			name: "no open goal",
			setup: func(t *testing.T, s *Server, p *project.Project) {
				s.MaxRuns = 1
			},
		},
		{
			name: "unlimited project capacity has no explicit free slot",
			setup: func(t *testing.T, s *Server, p *project.Project) {
				s.MaxRuns = 0
				if _, err := p.Store.AddGoal(model.Goal{Statement: "开放目标"}); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "instance capacity is full",
			setup: func(t *testing.T, s *Server, p *project.Project) {
				s.MaxRuns = 2
				s.MaxWorkers = 1
				s.GlobalRunning = func() int { return 1 }
				if _, err := p.Store.AddGoal(model.Goal{Statement: "开放目标"}); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "unsettled existing work",
			setup: func(t *testing.T, s *Server, p *project.Project) {
				s.MaxRuns = 2
				if _, err := p.Store.AddGoal(model.Goal{Statement: "开放目标"}); err != nil {
					t.Fatal(err)
				}
				if _, err := p.Store.CreateIntent(model.Intent{Title: "待派发工作"}); err != nil {
					t.Fatal(err)
				}
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, p := newBindingServer(t)
			s.MaxRuns = 0
			tc.setup(t, s, p)
			attention := p.Store.CommanderAttention()
			if err := p.Store.CompleteCommanderAttention(attention); err != nil {
				t.Fatal(err)
			}
			obs := startWakeObserver(t, s)
			if s.maybeWakeForExpansionReview() {
				t.Fatalf("expansion review fired when %s", tc.name)
			}
			select {
			case got := <-obs.rounds:
				t.Fatalf("%s produced a round: %q", tc.name, got.wake)
			case <-time.After(150 * time.Millisecond):
			}
		})
	}
}

func TestExpansionReviewCooldownResetsOnlyForEligibleServers(t *testing.T) {
	first, p1, obs1 := expansionReviewServer(t, true, 1)
	second, p2, obs2 := expansionReviewServer(t, true, 1)
	if !first.maybeWakeForExpansionReview() {
		t.Fatal("first eligible server did not request expansion review")
	}
	if !second.maybeWakeForExpansionReview() {
		t.Fatal("another server inherited the first server's cooldown")
	}
	obs1.round(t, "expansion_review", "expansion_review")
	obs2.round(t, "expansion_review", "expansion_review")
	if first.maybeWakeForExpansionReview() {
		t.Fatal("first server ignored its cooldown")
	}
	if len(p1.Store.Goals()) != 1 || len(p2.Store.Goals()) != 1 {
		t.Fatal("expansion review mutated goals")
	}
}
