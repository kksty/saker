package api

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/executor"
	"github.com/kksty/saker/internal/model"
)

type badArgsExec struct{}

func (badArgsExec) Name() string { return "bad-args-harness" }

func (badArgsExec) Run(_ context.Context, _ executor.Request, emit func(executor.Event)) (executor.Result, error) {
	const line = `{"tool_call":{"id":"call_bad1","name":"bash","arguments":{"data":"!!!not-base64!!!","media_type":"text/plain"}}}`
	emit(executor.ParseLine(line))
	emit(executor.ParseLine(line))
	return executor.Result{ExitCode: 0, StopReason: "completed"}, nil
}

func readJournalWarningReasons(t *testing.T, path string) []string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var reasons []string
	for _, ln := range strings.Split(strings.TrimRight(string(data), "\n"), "\n") {
		if strings.TrimSpace(ln) == "" {
			continue
		}
		var ev struct {
			Kind string `json:"kind"`
			Text string `json:"text"`
		}
		if err := json.Unmarshal([]byte(ln), &ev); err != nil {
			t.Fatalf("journal line is not JSON: %s", ln)
		}
		if ev.Kind == "warning" {
			reasons = append(reasons, ev.Text)
		}
	}
	return reasons
}

func TestBadBase64ToolArgumentsReachRunWarningsAndAPI(t *testing.T) {
	s, p := newBindingServer(t)
	if err := p.SetNodeBinding([]string{"local"}, "local"); err != nil {
		t.Fatal(err)
	}
	s.Exec = badArgsExec{}

	in, err := p.Store.CreateIntent(model.Intent{Title: "坏 base64 受控 e2e"})
	if err != nil {
		t.Fatal(err)
	}
	runID, err := s.StartRun(in.ID)
	if err != nil {
		t.Fatal(err)
	}
	waitRun(t, p, runID)

	run, ok := p.Store.GetRun(runID)
	if !ok {
		t.Fatal("run disappeared")
	}
	joined := strings.Join(run.Warnings, "\n")
	if !strings.Contains(joined, "base64") {
		t.Fatalf("run.Warnings does not name the base64 failure: %v", run.Warnings)
	}
	if n := strings.Count(joined, "base64"); n != 1 {
		t.Fatalf("base64 reason recorded %d times, want 1 (dedupe): %v", n, run.Warnings)
	}

	runs := call(t, s, http.MethodGet, "/api/runs", nil)
	if runs.Code != http.StatusOK || !strings.Contains(runs.Body.String(), `"warnings"`) || !strings.Contains(runs.Body.String(), "base64") {
		t.Fatalf("/api/runs = %d %s", runs.Code, runs.Body.String())
	}

	events := call(t, s, http.MethodGet, "/api/runs/"+runID+"/events", nil)
	if events.Code != http.StatusOK || !strings.Contains(events.Body.String(), `"kind":"warning"`) || !strings.Contains(events.Body.String(), "base64") {
		t.Fatalf("run events = %d %s", events.Code, events.Body.String())
	}

	reasons := readJournalWarningReasons(t, filepath.Join(s.DataDir, "runs", runID+".jsonl"))
	if len(reasons) != 1 {
		t.Fatalf("journal warning lines = %d, want 1 (repeated payload deduped): %v", len(reasons), reasons)
	}
	if got := strings.Count(joined, reasons[0]); got != 1 {
		t.Fatalf("journal warning reason appears %d times in run.Warnings, want exactly 1: %v", got, run.Warnings)
	}
	t.Logf("D-sample run=%s", runID)
	t.Logf("journal warning line reason=%q", reasons[0])
	t.Logf("run.Warnings=%q", run.Warnings)
	t.Logf("D predicate PASS: journal_warning_lines=%d, reason_in_run_warnings=%d", len(reasons), strings.Count(joined, reasons[0]))
}
