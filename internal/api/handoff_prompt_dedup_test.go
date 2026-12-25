package api

import (
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/model"
)

func handoffPromptForTest(t *testing.T, slim bool) string {
	t.Helper()
	s, p := newBindingServer(t)
	ex := &briefExec{}
	s.Exec = ex
	t.Cleanup(func() { s.CancelAll(); s.WaitIdle(3 * time.Second) })
	s.Scope = "AUDIT-TASK-DOC-UNIQUE"
	s.Description = "AUDIT-CONSTRAINT-UNIQUE"
	in, err := p.Store.CreateIntent(model.Intent{Title: "接手的意图", Description: "d"})
	if err != nil {
		t.Fatal(err)
	}
	src, err := p.Store.AddRun(model.Run{IntentID: in.ID, Node: "local", Status: model.RunDone})
	if err != nil {
		t.Fatal(err)
	}
	if src, err = p.Store.UpdateRun(src.ID, func(r *model.Run) {
		r.BriefPath = in.ID + "/.saker/briefs/" + r.ID + ".md"
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Store.UpdateIntent(in.ID, func(i *model.Intent) {
		i.Handoff = &model.Handoff{FromRun: src.ID, Note: "交接说明"}
	}); err != nil {
		t.Fatal(err)
	}
	if slim {
		s.armSlimRetry(in.ID)
	}
	if _, err := s.StartRun(in.ID); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Second, func() bool { return ex.count() > 0 })
	return ex.promptAt(0)
}

func TestHandoffPromptCarriesCurrentTaskDocsOnce(t *testing.T) {
	for _, tc := range []struct {
		name string
		slim bool
	}{
		{"normal", false},
		{"slim retry", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			prompt := handoffPromptForTest(t, tc.slim)
			for _, nonce := range []string{"AUDIT-TASK-DOC-UNIQUE", "AUDIT-CONSTRAINT-UNIQUE"} {
				if got := strings.Count(prompt, nonce); got != 1 {
					t.Fatalf("%s appears %d times in handoff prompt, want 1:\n%s", nonce, got, prompt)
				}
			}
			if !strings.Contains(prompt, "交接说明") {
				t.Fatalf("handoff note missing from prompt:\n%s", prompt)
			}
		})
	}
}
