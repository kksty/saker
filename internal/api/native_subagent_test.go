package api

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/executor"
	"github.com/kksty/saker/internal/model"
)

type scriptedExec struct {
	events []executor.Event
}

func (e *scriptedExec) Name() string { return "scripted" }

func (e *scriptedExec) Run(_ context.Context, _ executor.Request, emit func(executor.Event)) (executor.Result, error) {
	for _, ev := range e.events {
		emit(ev)
	}
	return executor.Result{ExitCode: 0, StopReason: "completed"}, nil
}

func subagentEvent() executor.Event {
	return executor.Event{Kind: executor.KindToolCall, Tool: "subagent", Text: `{"prompt":"分析一下"}`}
}

func newScriptedServer(t *testing.T, ex *scriptedExec) (*Server, model.Intent) {
	t.Helper()
	s, p := newBindingServer(t)
	if err := p.SetNodeBinding([]string{"local"}, "local"); err != nil {
		t.Fatal(err)
	}
	s.LocalNode = "local"
	s.Exec = ex
	in, err := p.Store.CreateIntent(model.Intent{Title: "用测试事件驱动一轮"})
	if err != nil {
		t.Fatal(err)
	}
	return s, in
}

func TestNativeSubagentToolCallRecordsWarningOnce(t *testing.T) {
	ex := &scriptedExec{events: []executor.Event{
		{Kind: executor.KindToolCall, Tool: "read", Text: "README.md"},
		subagentEvent(), subagentEvent(), subagentEvent(),
		{Kind: executor.KindTurnEnd, StopReason: "completed", OK: executor.BoolPtr(true)},
	}}
	s, in := newScriptedServer(t, ex)
	runID, err := s.StartRun(in.ID)
	if err != nil {
		t.Fatal(err)
	}
	waitRun(t, s.Project, runID)

	run, ok := s.Store.GetRun(runID)
	if !ok {
		t.Fatal("run missing")
	}
	count := 0
	for _, w := range run.Infos {
		if w == nativeSubagentInfo {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("native subagent warning count = %d in %v", count, run.Infos)
	}
	for _, needle := range []string{"subagent", "账本", "取消", "usage", "父执行者"} {
		if !strings.Contains(nativeSubagentInfo, needle) {
			t.Fatalf("warning text lacks %q: %s", needle, nativeSubagentInfo)
		}
	}

	lines := readJournalFileLines(t, s.DataDir, runID)
	warnings := 0
	for _, obj := range lines {
		if obj["kind"] != "info" {
			continue
		}
		warnings++
		text, _ := obj["text"].(string)
		if text != nativeSubagentInfo {
			t.Fatalf("warning event text = %q", text)
		}
	}
	if warnings != 1 {
		t.Fatalf("warning events = %d, want 1: %v", warnings, lines)
	}

	rec := call(t, s, http.MethodGet, "/api/runs/"+runID+"/events", nil)
	if rec.Code != 200 || strings.Count(rec.Body.String(), `"kind":"info"`) != 1 {
		t.Fatalf("runEvents = %d %s", rec.Code, rec.Body.String())
	}
}

func TestNormalToolCallsDoNotWarn(t *testing.T) {
	ex := &scriptedExec{events: []executor.Event{
		{Kind: executor.KindToolCall, Tool: "bash",
			Text: `{"command":"ioa send worker-a \"subagent 是内置工具\""}`},
		{Kind: executor.KindMessage, Role: "assistant", Text: "我会调用 subagent 吗？"},
		{Kind: executor.KindToolCall, Tool: "tool_result", Text: `{"name":"subagent"}`},
		{Kind: executor.KindTurnEnd, StopReason: "completed", OK: executor.BoolPtr(true)},
	}}
	s, in := newScriptedServer(t, ex)
	runID, err := s.StartRun(in.ID)
	if err != nil {
		t.Fatal(err)
	}
	waitRun(t, s.Project, runID)

	run, _ := s.Store.GetRun(runID)
	if len(run.Infos) != 0 {
		t.Fatalf("non-subagent calls produced warnings: %v", run.Infos)
	}
	for _, obj := range readJournalFileLines(t, s.DataDir, runID) {
		if obj["kind"] == "info" {
			t.Fatalf("non-subagent calls produced a warning event: %v", obj)
		}
	}
}

func TestNativeSubagentWarningCoexistsWithEvidenceWarnings(t *testing.T) {
	s, _ := newBindingServer(t)
	const existing = "声明的证据文件不存在：missing-1.txt"
	run, err := s.Store.AddRun(model.Run{IntentID: "in_warn", Warnings: []string{existing}})
	if err != nil {
		t.Fatal(err)
	}
	openTestJournal(t, s, run.ID)
	defer s.closeJournal(run.ID)

	s.noteNativeSubagentUsage(run.ID, subagentEvent())
	s.noteNativeSubagentUsage(run.ID, subagentEvent())
	s.flushRunWarnings(run.ID)

	got, _ := s.Store.GetRun(run.ID)
	if len(got.Infos) != 1 || got.Infos[0] != nativeSubagentInfo || len(got.Warnings) != 1 || got.Warnings[0] != existing {
		t.Fatalf("warnings = %v", got.Infos)
	}
	lines := readJournalFileLines(t, s.DataDir, run.ID)
	warnings := 0
	for _, obj := range lines {
		if obj["kind"] == "info" {
			warnings++
		}
	}
	if warnings != 1 {
		t.Fatalf("warning events = %d, want 2: %v", warnings, lines)
	}
}

func TestCommanderNativeSubagentWarningIsJournaled(t *testing.T) {
	s, _, st := newCommanderServer(t)
	s.Exec = &scriptedExec{events: []executor.Event{
		subagentEvent(),
		{Kind: executor.KindTurnEnd, StopReason: "completed", OK: executor.BoolPtr(true)},
	}}
	if _, _, err := s.StartCommander(context.Background(), withBoardAnchor("## 本轮"), false); err != nil {
		t.Fatal(err)
	}
	runs := st.Runs()
	if len(runs) != 1 {
		t.Fatalf("runs = %+v", runs)
	}
	found := false
	for _, w := range runs[0].Infos {
		if w == nativeSubagentInfo {
			found = true
		}
	}
	if !found {
		t.Fatalf("commander run warnings = %v", runs[0].Infos)
	}
	lines := readJournalFileLines(t, s.DataDir, runs[0].ID)
	warnings := 0
	for _, obj := range lines {
		if obj["kind"] == "info" {
			warnings++
		}
	}
	if warnings != 1 {
		t.Fatalf("commander warning events = %d: %v", warnings, lines)
	}
}

func TestOldRunWithoutWarningsStaysClean(t *testing.T) {
	s, _ := newBindingServer(t)
	run, err := s.Store.AddRun(model.Run{IntentID: "in_old"})
	if err != nil {
		t.Fatal(err)
	}
	s.flushRunWarnings(run.ID)
	got, _ := s.Store.GetRun(run.ID)
	if got.Infos != nil {
		t.Fatalf("old run grew warnings: %v", got.Infos)
	}
	if j := s.journal(run.ID); j != nil {
		t.Fatal("flush should not open a journal")
	}
}

func TestNativeSubagentCallMarksObservationUnknown(t *testing.T) {
	ex := &scriptedExec{events: []executor.Event{
		subagentEvent(),
		{Kind: executor.KindTurnEnd, StopReason: "completed", OK: executor.BoolPtr(true)},
	}}
	s, in := newScriptedServer(t, ex)
	runID, err := s.StartRun(in.ID)
	if err != nil {
		t.Fatal(err)
	}
	waitRun(t, s.Project, runID)
	run, _ := s.Store.GetRun(runID)
	if run.SessionActivity != executor.SessionActivityUnknown {
		t.Fatalf("run activity = %q, want unknown", run.SessionActivity)
	}
	if run.NativeSubagentCalls != 1 || run.NativeSubagentActive != 0 {
		t.Fatalf("tool-call observation = calls %d active %d, want calls 1 and no inferred active count",
			run.NativeSubagentCalls, run.NativeSubagentActive)
	}
	var call map[string]any
	for _, obj := range readJournalFileLines(t, s.DataDir, runID) {
		if obj["kind"] == executor.KindToolCall && obj["tool"] == nativeSubagentTool {
			call = obj
		}
	}
	if call == nil || call["session_activity"] != executor.SessionActivityUnknown {
		t.Fatalf("journal tool_call state = %+v", call)
	}
}

func TestChildSessionEventsDriveRunActivity(t *testing.T) {
	ex := &scriptedExec{events: []executor.Event{
		{Kind: executor.KindSession, SessionID: "child-1", ParentSessionID: "parent-1",
			ParentToolCallID: "call-1", SessionActivity: executor.SessionActivityActive},
		{Kind: executor.KindSessionEnd, SessionID: "child-1", ParentSessionID: "parent-1",
			SessionActivity: executor.SessionActivityEnded},
		{Kind: executor.KindTurnEnd, StopReason: "completed", OK: executor.BoolPtr(true)},
	}}
	s, in := newScriptedServer(t, ex)
	runID, err := s.StartRun(in.ID)
	if err != nil {
		t.Fatal(err)
	}
	waitRun(t, s.Project, runID)
	run, _ := s.Store.GetRun(runID)
	if run.SessionActivity != executor.SessionActivityEnded {
		t.Fatalf("run activity = %q, want ended", run.SessionActivity)
	}
	var states []string
	for _, obj := range readJournalFileLines(t, s.DataDir, runID) {
		if state, _ := obj["session_activity"].(string); state != "" {
			states = append(states, state)
		}
	}
	if len(states) != 2 || states[0] != executor.SessionActivityActive || states[1] != executor.SessionActivityEnded {
		t.Fatalf("journal activity lines = %v", states)
	}
}
