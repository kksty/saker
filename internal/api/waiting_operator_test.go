package api

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/decider"
	"github.com/kksty/saker/internal/model"
)

func waitingNote(s *Server) *ProjectNote {
	notes := s.projectActions().Notes
	for i, note := range notes {
		if note.Code == reasonWaitingOperator {
			return &notes[i]
		}
	}
	return nil
}

func TestProjectContractNamesAProjectWaitingOnTheOperator(t *testing.T) {
	s, p := newBindingServer(t)
	st := p.Store
	s.Decider = decider.NewRunner(st, nil, "")

	if note := waitingNote(s); note != nil {
		t.Fatalf("a fresh project is reported as waiting: %+v", note)
	}
	if _, err := st.AddGoal(model.Goal{Statement: "open goal"}); err != nil {
		t.Fatal(err)
	}
	done, err := st.CreateIntent(model.Intent{Title: "finished work"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpdateIntent(done.ID, func(i *model.Intent) { i.Status = model.StatusDone }); err != nil {
		t.Fatal(err)
	}
	if note := waitingNote(s); note != nil {
		t.Fatalf("an idle project without a request is reported as waiting: %+v", note)
	}

	req, created, err := st.EnsureIdleOperatorRequest()
	if err != nil || !created {
		t.Fatalf("ensure idle request: created=%v err=%v", created, err)
	}
	note := waitingNote(s)
	if note == nil || !strings.Contains(note.Text, req.ID) || !strings.Contains(note.Text, "已等待") {
		t.Fatalf("waiting note = %+v, want it to name %s and its age", note, req.ID)
	}
	wait := s.Decider.Status().WaitingOperator
	if wait == nil || len(wait.Requests) != 1 || wait.Requests[0] != req.ID || !wait.Since.Equal(req.CreatedAt) {
		t.Fatalf("decider waiting state = %+v", wait)
	}

	if _, err := st.ResolveOperatorRequest(req.ID, "已授权"); err != nil {
		t.Fatal(err)
	}
	if note := waitingNote(s); note != nil {
		t.Fatalf("a resolved request still reports a wait: %+v", note)
	}

	if _, _, err := st.EnsureIdleOperatorRequest(); err != nil {
		t.Fatal(err)
	}
	if rec := call(t, s, http.MethodPost, "/api/project/pause", nil); rec.Code != http.StatusOK {
		t.Fatalf("pause = %d %s", rec.Code, rec.Body.String())
	}
	if note := waitingNote(s); note != nil {
		t.Fatalf("a paused project is reported as waiting on a request: %+v", note)
	}
}

func TestWaitedTextReadsInMinutesThenHours(t *testing.T) {
	for _, tc := range []struct {
		minutes int
		want    string
	}{
		{0, "0 分钟"}, {23, "23 分钟"}, {60, "1 小时 0 分"}, {67, "1 小时 7 分"}, {1500, "25 小时 0 分"},
	} {
		if got := waitedText(time.Duration(tc.minutes) * time.Minute); got != tc.want {
			t.Fatalf("%d minutes = %q, want %q", tc.minutes, got, tc.want)
		}
	}
}
