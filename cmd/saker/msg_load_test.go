package main

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/api"
	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/ioa"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/project"
)

func TestMessagePathLoad(t *testing.T) {
	if os.Getenv("SAKER_LOAD_MSG") == "" {
		t.Skip("set SAKER_LOAD_MSG=1 to run the message-path load sample")
	}
	root := t.TempDir()
	mgr, err := project.Open(filepath.Join(root, "projects"))
	if err != nil {
		t.Fatal(err)
	}
	p, err := mgr.Create("load", "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Store.Close() })
	srv := api.New(p.Store, nil, root, p.CaseDir)
	target, err := p.Store.CreateIntent(model.Intent{Title: "收件意图"})
	if err != nil {
		t.Fatal(err)
	}
	writeSessionMarker(t, p.CaseDir, target.ID, "sess-target")
	h := &hub{}
	k := &kit{proj: p, srv: srv}
	day := time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC)
	at := func(min int) string {
		return day.Add(9*time.Hour + time.Duration(min)*time.Minute).Format(time.RFC3339Nano)
	}

	for _, n := range []int{500, 2000, 5000} {
		records := make([]ioa.Record, 0, n)
		for i := 0; i < n; i++ {
			records = append(records, messageRecord(int64(i+1), "m-base-"+strconv.Itoa(i), at(i),
				"sess-target", collab.ParticipantID(target.ID), "合成消息正文 "+strconv.Itoa(i)))
		}
		start := time.Now()
		conv := h.projectIOAConversation(k, records)
		elapsed := time.Since(start)
		t.Logf("base projection n=%d messages=%d elapsed=%s", n, len(conv.Messages), elapsed)
	}

	mkRun := func(index int, start, end time.Time) string {
		t.Helper()
		run, err := p.Store.AddRun(model.Run{IntentID: target.ID, Node: "local", SessionID: "sess-target"})
		if err != nil {
			t.Fatal(err)
		}
		finished := end
		if _, err := p.Store.UpdateRun(run.ID, func(r *model.Run) {
			r.SessionID = "sess-target"
			r.StartedAt = start
			r.EndedAt = &finished
		}); err != nil {
			t.Fatal(err)
		}
		filler := strings.Repeat("filler-for-load-sample ", 1400)
		writeRunJournal(t, root, run.ID, []map[string]any{{"kind": "input", "text": filler}})
		return run.ID
	}
	for i := 0; i < 20; i++ {
		mkRun(i, day.Add(10*time.Hour+time.Duration(i)*time.Minute), day.Add(10*time.Hour+time.Duration(i+5)*time.Minute))
	}
	records := make([]ioa.Record, 0, 500)
	for i := 0; i < 500; i++ {
		records = append(records, messageRecord(int64(i+1), "m-check-"+strconv.Itoa(i), at(i),
			"sess-target", collab.ParticipantID(target.ID), "合成消息正文 "+strconv.Itoa(i)))
	}
	conv := h.projectIOAConversation(k, records)
	if len(conv.Messages) != 500 {
		t.Fatalf("visible messages = %d, want the 500 cap", len(conv.Messages))
	}
	for i := 0; i < 2; i++ {
		start := time.Now()
		out := annotateMessageInputs(k, conv.Messages, conv.Messages)
		elapsed := time.Since(start)
		status := ""
		if out[0].InputCheck != nil {
			status = out[0].InputCheck.Status
		}
		t.Logf("input-check n=500 runs=20 journal=32KiB elapsed=%s first_status=%s", elapsed, status)
	}
}
