package decider

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/model"
)

func stallAlerted(d *Decision) bool {
	for _, note := range d.Notes {
		if strings.Contains(note, "没有新增验收证据") {
			return true
		}
	}
	return false
}

func TestStallEscalatesOnceAndResetsOnProgress(t *testing.T) {
	st := newStore(t)
	r := NewRunner(st, nil, "")
	r.ModelName = "fixture"
	r.Commander = func(context.Context, string, bool) (RoundResult, error) { return RoundResult{}, nil }
	round := func() *Decision {
		d := r.Run(context.Background(), "manual", true)
		if d == nil || d.Error != "" {
			t.Fatalf("round did not run: %+v", d)
		}
		return d
	}

	for i := 1; i < stallEscalationRounds; i++ {
		if stallAlerted(round()) {
			t.Fatalf("escalated at round %d, before the threshold %d", i, stallEscalationRounds)
		}
	}
	d := round()
	if !stallAlerted(d) {
		t.Fatalf("round %d did not escalate: %+v", stallEscalationRounds, d.Notes)
	}
	if got := r.Status().Stalled; got != stallEscalationRounds {
		t.Fatalf("visible stall count = %d, want %d", got, stallEscalationRounds)
	}
	if d = round(); stallAlerted(d) {
		t.Fatalf("the alert repeated on the next round: %+v", d.Notes)
	}
	if got := r.Status().Stalled; got != stallEscalationRounds+1 {
		t.Fatalf("count after the alert round = %d, want %d", got, stallEscalationRounds+1)
	}

	in, err := st.CreateIntent(model.Intent{Title: "已完成的验收方向"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpdateIntent(in.ID, func(i *model.Intent) { i.Status = model.StatusDone }); err != nil {
		t.Fatal(err)
	}
	d = round()
	if stallAlerted(d) {
		t.Fatalf("a progress round escalated: %+v", d.Notes)
	}
	if got := r.Status().Stalled; got != 0 {
		t.Fatalf("count after progress = %d, want 0", got)
	}

	for i := 1; i < stallEscalationRounds; i++ {
		if stallAlerted(round()) {
			t.Fatalf("new episode escalated at round %d, before the threshold", i)
		}
	}
	if !stallAlerted(round()) {
		t.Fatal("the new episode did not escalate after a full dry run")
	}

	open := 0
	for _, in := range st.ListIntents() {
		if in.Status != model.StatusDone {
			open++
		}
	}
	if open != 0 {
		t.Fatalf("stall observation created an open direction: %d", open)
	}
	if r.Paused() {
		t.Fatal("stall observation paused the decider")
	}
	restarted := NewRunner(st, nil, "")
	if got := restarted.Status().Stalled; got != stallEscalationRounds {
		t.Fatalf("count after runner restart = %d, want %d", got, stallEscalationRounds)
	}
}

func TestDirectionOnlyStallAlertsWithDirectionCount(t *testing.T) {
	st := newStore(t)
	r := NewRunner(st, nil, "")
	r.ModelName = "fixture"
	r.Commander = func(context.Context, string, bool) (RoundResult, error) { return RoundResult{}, nil }

	for i := 1; i <= stallEscalationRounds; i++ {
		if _, err := st.CreateIntent(model.Intent{Title: fmt.Sprintf("拆出来的意图 %d", i)}); err != nil {
			t.Fatal(err)
		}
		d := r.Run(context.Background(), "manual", true)
		if d == nil || d.Error != "" {
			t.Fatalf("round %d did not run: %+v", i, d)
		}
		if i < stallEscalationRounds && stallAlerted(d) {
			t.Fatalf("round %d escalated early: %+v", i, d.Notes)
		}
		if i == stallEscalationRounds {
			note := ""
			for _, n := range d.Notes {
				if strings.Contains(n, "没有新增验收证据") {
					note = n
				}
			}
			if !strings.Contains(note, "期间新开 6 条") {
				t.Fatalf("direction-only alert does not name the directions: %q", note)
			}
		}
	}
	if _, err := st.CreateIntent(model.Intent{Title: "再拆一条"}); err != nil {
		t.Fatal(err)
	}
	if d := r.Run(context.Background(), "manual", true); stallAlerted(d) {
		t.Fatalf("the alert repeated while the same episode continued: %+v", d.Notes)
	}
}

func TestKnowledgeMidwayDoesNotResetStall(t *testing.T) {
	st := newStore(t)
	r := NewRunner(st, nil, "")
	r.ModelName = "fixture"
	r.Commander = func(context.Context, string, bool) (RoundResult, error) { return RoundResult{}, nil }

	for i := 1; i <= stallEscalationRounds; i++ {
		if _, err := st.CreateIntent(model.Intent{Title: fmt.Sprintf("第 %d 轮拆的意图", i)}); err != nil {
			t.Fatal(err)
		}
		if i == 3 {
			if _, err := st.AddFact(model.Fact{Kind: "note", Title: "卡点 note", Tags: []string{model.TagAttempt}}); err != nil {
				t.Fatal(err)
			}
		}
		d := r.Run(context.Background(), "manual", true)
		if d == nil || d.Error != "" {
			t.Fatalf("round %d did not run: %+v", i, d)
		}
		if i < stallEscalationRounds && stallAlerted(d) {
			t.Fatalf("round %d alerted before the threshold: %+v", i, d.Notes)
		}
		if i == stallEscalationRounds && !stallAlerted(d) {
			t.Fatalf("round %d did not alert: knowledge was counted as acceptance: %+v", i, d.Notes)
		}
	}
	if got := r.Status().Stalled; got != stallEscalationRounds {
		t.Fatalf("count after the mid-window note = %d, want %d", got, stallEscalationRounds)
	}
}
