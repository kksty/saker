package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/types/known/anypb"

	pb "github.com/kksty/saker/internal/aop/pb"
	"github.com/kksty/saker/internal/aop/types"
	"github.com/kksty/saker/internal/executor"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

type observationPage struct {
	after  string
	events []observationDelivery
}

type observationDelivery struct {
	cursor string
	event  json.RawMessage
}

type observationHub struct {
	mu       sync.Mutex
	pages    []observationPage
	requests []string
}

func (h *observationHub) handler(t *testing.T) http.Handler {
	t.Helper()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/ListEvents") {
			http.NotFound(w, r)
			return
		}
		raw, _ := io.ReadAll(r.Body)
		var body struct {
			AfterCursor string `json:"afterCursor"`
		}
		_ = json.Unmarshal(raw, &body)
		h.mu.Lock()
		h.requests = append(h.requests, body.AfterCursor)
		var page []observationDelivery
		for _, candidate := range h.pages {
			if candidate.after == body.AfterCursor {
				page = candidate.events
				break
			}
		}
		h.mu.Unlock()
		out := map[string]any{"events": []any{}}
		if len(page) > 0 {
			events := make([]map[string]any, 0, len(page))
			for _, item := range page {
				var payload any
				_ = json.Unmarshal(item.event, &payload)
				events = append(events, map[string]any{"cursor": item.cursor, "event": payload})
			}
			out["events"] = events
			out["nextCursor"] = page[len(page)-1].cursor
		}
		writeJSON(w, http.StatusOK, out)
	})
}

func (h *observationHub) asked() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string{}, h.requests...)
}

type observationFixture struct {
	server *Server
	run    model.Run
	hub    *observationHub
	dir    string
}

func newObservationFixture(t *testing.T, obs *model.RunObservation, tokens int, usage model.Usage) *observationFixture {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	hub := &observationHub{}
	host := httptest.NewServer(hub.handler(t))
	t.Cleanup(host.Close)
	ex := &sessionExec{endpoint: host.URL}
	s := New(st, ex, dir, filepath.Join(dir, "cases"))
	in, err := st.CreateIntent(model.Intent{Title: "迟到子会话"})
	if err != nil {
		t.Fatal(err)
	}
	run, err := st.AddRun(model.Run{
		IntentID: in.ID, Node: "local", Status: model.RunDone,
		SessionID: "sess-parent", Tokens: tokens, Usage: usage, StartedAt: time.Now(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpdateIntent(in.ID, func(i *model.Intent) {
		i.Status = model.StatusDone
		i.RunID = run.ID
	}); err != nil {
		t.Fatal(err)
	}
	logDir := filepath.Join(dir, "runs")
	if err := os.MkdirAll(logDir, 0o755); err != nil {
		t.Fatal(err)
	}
	logPath := filepath.Join(logDir, run.ID+".jsonl")
	if err := os.WriteFile(logPath, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	child := obs.ChildUsage
	now := time.Now()
	run, err = st.UpdateRun(run.ID, func(r *model.Run) {
		r.LogPath = logPath
		r.Status = model.RunDone
		r.EndedAt = &now
		r.Observation = obs
		r.ChildUsage = &child
	})
	if err != nil {
		t.Fatal(err)
	}
	fixture := &observationFixture{server: s, run: run, hub: hub, dir: dir}
	t.Cleanup(func() { fixture.stopConsumer(t) })
	return fixture
}

func (f *observationFixture) stopConsumer(t *testing.T) {
	t.Helper()
	f.server.obsMu.Lock()
	cancel, ok := f.server.observations[f.run.ID]
	f.server.obsMu.Unlock()
	if !ok {
		return
	}
	cancel()
	waitFor(t, 5*time.Second, func() bool {
		f.server.obsMu.Lock()
		defer f.server.obsMu.Unlock()
		_, still := f.server.observations[f.run.ID]
		return !still
	})
}

func (f *observationFixture) waitObservation(t *testing.T) model.Run {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		run, ok := f.server.Store.GetRun(f.run.ID)
		if ok && run.Observation != nil && (run.Observation.Complete || run.Observation.Stopped != "") {
			return run
		}
		time.Sleep(5 * time.Millisecond)
	}
	run, _ := f.server.Store.GetRun(f.run.ID)
	t.Fatalf("observation did not finish: %+v", run.Observation)
	return model.Run{}
}

func (f *observationFixture) journal(t *testing.T) []executor.Event {
	t.Helper()
	data, err := os.ReadFile(f.run.LogPath)
	if err != nil {
		t.Fatal(err)
	}
	var out []executor.Event
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var ev executor.Event
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			t.Fatalf("journal line is not an event: %q: %v", line, err)
		}
		out = append(out, ev)
	}
	return out
}

func observationJSON(t *testing.T, ev *pb.Event) json.RawMessage {
	t.Helper()
	raw, err := protojson.MarshalOptions{UseProtoNames: true}.Marshal(ev)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func childUsageEvent(t *testing.T, id, session, turn string, tokens int) *pb.Event {
	t.Helper()
	return &pb.Event{
		Id: id, SessionId: session, TurnId: turn,
		Payload: &pb.Event_Usage{Usage: &pb.TokenUsage{TotalTokens: uint64(tokens)}},
	}
}

func childTurnEnd(t *testing.T, id, session, turn string, tokens int) *pb.Event {
	t.Helper()
	return &pb.Event{
		Id: id, SessionId: session, TurnId: turn,
		Payload: &pb.Event_TurnEnded{TurnEnded: &pb.TurnEnded{
			StopReason: "completed", Usage: &pb.TokenUsage{TotalTokens: uint64(tokens)},
		}},
	}
}

func childSessionEnd(t *testing.T, id, session string) *pb.Event {
	t.Helper()
	return &pb.Event{
		Id: id, SessionId: session,
		Payload: &pb.Event_SessionEnded{SessionEnded: &pb.SessionEnded{Reason: "completed"}},
	}
}

func childTurnStart(t *testing.T, id, session, turn string) *pb.Event {
	t.Helper()
	return &pb.Event{
		Id: id, SessionId: session, TurnId: turn,
		Payload: &pb.Event_TurnStarted{TurnStarted: &pb.TurnStarted{}},
	}
}

func openChildObservation() *model.RunObservation {
	return &model.RunObservation{
		Cursor:    "c0",
		ToolCalls: []string{"call-child"},
		Children: map[string]model.ObservedChild{
			"child-1": {
				SessionID: "child-1", ParentToolCallID: "call-child",
				RunMode: "background", ContextMode: "fresh",
				Usage: model.ChildUsage{Tokens: 5, UsageKnown: true},
				Turns: []model.ObservedTurn{{ID: "child-turn", Usage: model.ChildUsage{Tokens: 5, UsageKnown: true}}},
			},
		},
		ChildUsage:        model.ChildUsage{Tokens: 5, UsageKnown: true},
		SettledChildUsage: model.ChildUsage{Tokens: 5, UsageKnown: true},
		SettledTokens:     5720,
		SettledUsage:      model.Usage{TotalTokens: 5720, Requests: 1, Known: true},
		StartedAt:         time.Now(),
	}
}

func TestStartObservationRegistersBeforeReturning(t *testing.T) {
	old := runtime.GOMAXPROCS(1)
	defer runtime.GOMAXPROCS(old)

	f := newObservationFixture(t, openChildObservation(), 5720, model.Usage{TotalTokens: 5720, Requests: 1, Known: true})
	f.server.startObservation(f.run.ID, executor.Result{})

	f.server.obsMu.Lock()
	_, registered := f.server.observations[f.run.ID]
	f.server.obsMu.Unlock()
	if !registered {
		t.Fatalf("startObservation returned without registering the consumer; a cancellation sweep in that window would miss it")
	}
	teardownRuns(t, f.server)
}

func TestObservationBackfillsLateChildTerminal(t *testing.T) {
	obs := openChildObservation()
	f := newObservationFixture(t, obs, 5720, model.Usage{TotalTokens: 5720, Requests: 1, Known: true})
	usage := childUsageEvent(t, "ev-usage", "child-1", "child-turn", 6)
	end := childSessionEnd(t, "ev-end", "child-1")
	f.hub.pages = []observationPage{{
		after: "c0",
		events: []observationDelivery{
			{cursor: "c1", event: observationJSON(t, usage)},
			{cursor: "c2", event: observationJSON(t, end)},
		},
	}}
	f.server.launchObservation(f.run.ID)

	run := f.waitObservation(t)
	if run.Tokens != 5726 {
		t.Fatalf("run tokens = %d, want settled 5720 + late child 6", run.Tokens)
	}
	if run.Usage.TotalTokens != 5726 || !run.Usage.Known {
		t.Fatalf("run usage = %+v, want total updated with parent coverage kept", run.Usage)
	}
	if run.ChildUsage == nil || run.ChildUsage.Tokens != 11 {
		t.Fatalf("child usage = %+v, want seeded 5 + late 6", run.ChildUsage)
	}
	if !run.Observation.Complete || run.Observation.Cursor != "c2" {
		t.Fatalf("observation = %+v, want complete at c2", run.Observation)
	}
	if run.SessionActivity != executor.SessionActivityEnded {
		t.Fatalf("run activity = %q, want ended after the child session end", run.SessionActivity)
	}
	if run.Events != 2 {
		t.Fatalf("run events = %d, want the two backfilled child events", run.Events)
	}
	child := run.Observation.Children["child-1"]
	if !child.Closed || child.Usage.Tokens != 11 {
		t.Fatalf("child = %+v", child)
	}
	var late []executor.Event
	for _, ev := range f.journal(t) {
		if ev.ObservationCursor != "" {
			late = append(late, ev)
		}
	}
	if len(late) != 2 || late[0].ObservationCursor != "c1" || late[1].ObservationCursor != "c2" {
		t.Fatalf("late journal lines = %+v", late)
	}
	if late[0].ParentToolCallID != "call-child" || late[0].ParentSessionID != "sess-parent" {
		t.Fatalf("late line lost its parent link: %+v", late[0])
	}
}

func TestObservationReplayDoesNotDoubleCount(t *testing.T) {
	obs := openChildObservation()
	obs.Cursor = ""
	obs.Applied = []string{"child-1/ev-usage"}
	obs.Children["child-1"] = model.ObservedChild{
		SessionID: "child-1", ParentToolCallID: "call-child", Closed: true,
		Usage: model.ChildUsage{Tokens: 11, UsageKnown: true},
		Turns: []model.ObservedTurn{{ID: "child-turn", Ended: true, Usage: model.ChildUsage{Tokens: 11, UsageKnown: true}}},
	}
	obs.ChildUsage = model.ChildUsage{Tokens: 11, UsageKnown: true}
	f := newObservationFixture(t, obs, 5726, model.Usage{TotalTokens: 5726, Requests: 1, Known: true})
	usage := childUsageEvent(t, "ev-usage", "child-1", "child-turn", 6)
	end := childSessionEnd(t, "ev-end", "child-1")
	f.hub.pages = []observationPage{{
		after: "",
		events: []observationDelivery{
			{cursor: "c1", event: observationJSON(t, usage)},
			{cursor: "c2", event: observationJSON(t, end)},
		},
	}}
	f.server.launchObservation(f.run.ID)

	run := f.waitObservation(t)
	if run.Tokens != 5726 || run.ChildUsage == nil || run.ChildUsage.Tokens != 11 {
		t.Fatalf("replayed usage was counted twice: tokens=%d child=%+v", run.Tokens, run.ChildUsage)
	}
	count := 0
	for _, ev := range f.journal(t) {
		if ev.ID == "ev-usage" {
			count++
		}
	}
	if count != 0 {
		t.Fatalf("replayed event was journaled again: %d lines", count)
	}
}

func TestObservationRebuildsUncommittedJournalLine(t *testing.T) {
	obs := openChildObservation()
	f := newObservationFixture(t, obs, 5720, model.Usage{TotalTokens: 5720, Requests: 1, Known: true})
	late := executor.Event{
		Kind: executor.KindUsage, ID: "ev-usage", SessionID: "child-1", TurnID: "child-turn",
		ParentSessionID: "sess-parent", ParentToolCallID: "call-child",
		Tokens: 6, ObservationCursor: "c1", V: executor.JournalSchemaVersion, At: time.Now(),
	}
	line, err := json.Marshal(late)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f.run.LogPath, append(line, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	f.hub.pages = []observationPage{{
		after:  "c1",
		events: []observationDelivery{{cursor: "c2", event: observationJSON(t, childSessionEnd(t, "ev-end", "child-1"))}},
	}}
	f.server.launchObservation(f.run.ID)

	run := f.waitObservation(t)
	if run.Tokens != 5726 || run.ChildUsage == nil || run.ChildUsage.Tokens != 11 {
		t.Fatalf("journal line was not rebuilt: tokens=%d child=%+v", run.Tokens, run.ChildUsage)
	}
	count := 0
	for _, ev := range f.journal(t) {
		if ev.ID == "ev-usage" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("journal has %d copies of the late usage, want 1", count)
	}
}

func TestObservationKeepsReusedTurnAsNewGeneration(t *testing.T) {
	obs := openChildObservation()
	obs.Children["child-1"] = model.ObservedChild{
		SessionID: "child-1", ParentToolCallID: "call-child", Ended: true,
		Usage: model.ChildUsage{Tokens: 5, UsageKnown: true},
		Turns: []model.ObservedTurn{{ID: "child-turn", Ended: true, Usage: model.ChildUsage{Tokens: 5, UsageKnown: true}}},
	}
	f := newObservationFixture(t, obs, 5720, model.Usage{TotalTokens: 5720, Requests: 1, Known: true})
	f.hub.pages = []observationPage{{
		after: "c0",
		events: []observationDelivery{
			{cursor: "c1", event: observationJSON(t, childTurnStart(t, "ev-start2", "child-1", "child-turn"))},
			{cursor: "c2", event: observationJSON(t, childUsageEvent(t, "ev-usage2", "child-1", "child-turn", 7))},
			{cursor: "c3", event: observationJSON(t, childTurnEnd(t, "ev-end2", "child-1", "child-turn", 7))},
			{cursor: "c4", event: observationJSON(t, childSessionEnd(t, "ev-close", "child-1"))},
		},
	}}
	f.server.launchObservation(f.run.ID)

	run := f.waitObservation(t)
	if run.ChildUsage == nil || run.ChildUsage.Tokens != 12 {
		t.Fatalf("child usage = %+v, want 5 + 7 across two generations", run.ChildUsage)
	}
	child := run.Observation.Children["child-1"]
	if len(child.Turns) != 2 || child.Turns[0].Generation != 0 || child.Turns[1].Generation != 1 {
		t.Fatalf("turns = %+v, want generation 0 and 1", child.Turns)
	}
	var gens []int
	for _, ev := range f.journal(t) {
		if ev.ID == "ev-usage2" {
			gens = append(gens, ev.TurnGeneration)
		}
	}
	if len(gens) != 1 || gens[0] != 1 {
		t.Fatalf("journal generation = %v, want [1]", gens)
	}
}

type settledChildExec struct{ endpoint string }

func (e *settledChildExec) Name() string { return "settled-child" }

func (e *settledChildExec) Run(_ context.Context, _ executor.Request, emit func(executor.Event)) (executor.Result, error) {
	emit(executor.Event{Kind: executor.KindSession, SessionID: "sess-parent", Text: "model"})
	return executor.Result{
		ExitCode: 0, StopReason: "completed", Tokens: 100, UsageRequests: 1, UsageKnown: true,
		ChildUsage: executor.ChildUsage{Tokens: 11, UsageKnown: true},
		Children: []executor.ChildSession{{
			SessionID: "child-1", ParentToolCallID: "call-child", RunMode: "foreground", ContextMode: "fresh",
			Ended: true, Closed: true, Usage: executor.ChildUsage{Tokens: 11, UsageKnown: true},
		}},
		ObservationCursor: "c9",
		ParentToolCalls:   []string{"call-child"},
	}, nil
}

func (e *settledChildExec) TerminalEndpoint(string) (string, string, string, bool) {
	return e.endpoint, "tok", "local", true
}

func TestDispatchHandsSettledRunToTheProjection(t *testing.T) {
	s, p := newBindingServer(t)
	hub := &observationHub{}
	host := httptest.NewServer(hub.handler(t))
	t.Cleanup(host.Close)
	s.Exec = &settledChildExec{endpoint: host.URL}
	in, err := p.Store.CreateIntent(model.Intent{Title: "子会话投影"})
	if err != nil {
		t.Fatal(err)
	}
	runID, err := s.StartRun(in.ID)
	if err != nil {
		t.Fatal(err)
	}
	waitRun(t, p, runID)
	var run model.Run
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		run, _ = p.Store.GetRun(runID)
		if run.Observation != nil && run.Observation.Complete {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if run.Observation == nil {
		t.Fatal("dispatch did not persist an observation")
	}
	if !run.Observation.Complete || run.Observation.Cursor != "c9" {
		t.Fatalf("observation = %+v (hub asked %v)", run.Observation, hub.asked())
	}
	if run.ChildUsage == nil || run.ChildUsage.Tokens != 11 {
		t.Fatalf("run child usage = %+v", run.ChildUsage)
	}
	if run.Tokens != 100 || !run.Usage.Known || run.Usage.TotalTokens != 100 {
		t.Fatalf("run usage changed by the projection: %+v tokens=%d", run.Usage, run.Tokens)
	}
	if len(run.Observation.ToolCalls) != 1 || run.Observation.ToolCalls[0] != "call-child" {
		t.Fatalf("settle-time tool calls lost: %+v", run.Observation.ToolCalls)
	}
	child := run.Observation.Children["child-1"]
	if child.ParentToolCallID != "call-child" || !child.Closed {
		t.Fatalf("child baseline = %+v", child)
	}
	if run.SessionActivity != executor.SessionActivityEnded {
		t.Fatalf("run activity = %q, want ended", run.SessionActivity)
	}
}

func TestObservationRecordsGapWhenHostIsUnavailable(t *testing.T) {
	oldIdle, oldPoll := observationIdleWindow, observationPollInterval
	observationIdleWindow, observationPollInterval = 40*time.Millisecond, 5*time.Millisecond
	t.Cleanup(func() {
		observationIdleWindow, observationPollInterval = oldIdle, oldPoll
	})
	obs := openChildObservation()
	f := newObservationFixture(t, obs, 5720, model.Usage{TotalTokens: 5720, Requests: 1, Known: true})
	f.server.Exec = &sessionExec{endpoint: "http://127.0.0.1:1"}
	f.server.launchObservation(f.run.ID)

	run := f.waitObservation(t)
	if run.Observation.Complete {
		t.Fatalf("unreadable host was reported complete: %+v", run.Observation)
	}
	if run.Observation.Stopped == "" {
		t.Fatalf("no gap recorded: %+v", run.Observation)
	}
	if run.Tokens != 5720 || run.Observation.Children["child-1"].Closed {
		t.Fatalf("gap invented data: tokens=%d child=%+v", run.Tokens, run.Observation.Children["child-1"])
	}
	if len(run.Warnings) == 0 || !strings.Contains(run.Warnings[0], "未补齐") {
		t.Fatalf("gap is not visible on the run: %+v", run.Warnings)
	}
}

func TestObservationAcceptsLateChildStartOnlyForKnownToolCall(t *testing.T) {
	obs := &model.RunObservation{
		Cursor: "c0", ToolCalls: []string{"call-child"},
		Children:      map[string]model.ObservedChild{},
		SettledTokens: 5715, SettledUsage: model.Usage{TotalTokens: 5715, Requests: 1, Known: true},
		StartedAt: time.Now(),
	}
	f := newObservationFixture(t, obs, 5715, model.Usage{TotalTokens: 5715, Requests: 1, Known: true})
	start := &pb.Event{Id: "ev-start", SessionId: "child-2", Payload: &pb.Event_SessionStarted{
		SessionStarted: &pb.SessionStarted{ParentSessionId: "sess-parent", ParentToolCallId: "call-child"},
	}}
	f.hub.pages = []observationPage{{
		after: "c0",
		events: []observationDelivery{
			{cursor: "c1", event: observationJSON(t, start)},
			{cursor: "c2", event: observationJSON(t, childUsageEvent(t, "ev-u", "child-2", "ct", 4))},
			{cursor: "c3", event: observationJSON(t, childSessionEnd(t, "ev-e", "child-2"))},
		},
	}}
	f.server.launchObservation(f.run.ID)

	run := f.waitObservation(t)
	if run.Tokens != 5719 {
		t.Fatalf("run tokens = %d, want 5715 + late child 4", run.Tokens)
	}
	child := run.Observation.Children["child-2"]
	if child.SessionID == "" || child.ParentToolCallID != "call-child" || !child.Closed {
		t.Fatalf("late child = %+v", child)
	}

	obs2 := &model.RunObservation{
		Cursor: "c0", ToolCalls: []string{"call-child"},
		Children:      map[string]model.ObservedChild{},
		SettledTokens: 5715, SettledUsage: model.Usage{TotalTokens: 5715, Requests: 1, Known: true},
		StartedAt: time.Now(),
	}
	f2 := newObservationFixture(t, obs2, 5715, model.Usage{TotalTokens: 5715, Requests: 1, Known: true})
	alien := &pb.Event{Id: "ev-start2", SessionId: "child-9", Payload: &pb.Event_SessionStarted{
		SessionStarted: &pb.SessionStarted{ParentSessionId: "sess-parent", ParentToolCallId: "call-other"},
	}}
	f2.hub.pages = []observationPage{{
		after: "c0",
		events: []observationDelivery{
			{cursor: "c1", event: observationJSON(t, alien)},
			{cursor: "c2", event: observationJSON(t, childUsageEvent(t, "ev-u9", "child-9", "ct", 99))},
		},
	}}
	f2.server.launchObservation(f2.run.ID)
	run2 := f2.waitObservation(t)
	if run2.Tokens != 5715 || len(run2.Observation.Children) != 0 {
		t.Fatalf("unowned child entered the run: tokens=%d children=%+v", run2.Tokens, run2.Observation.Children)
	}
	if run2.Observation.Cursor != "c2" {
		t.Fatalf("cursor = %q, want c2", run2.Observation.Cursor)
	}
}

func TestResumeObservationsContinuesAnIncompleteProjection(t *testing.T) {
	obs := openChildObservation()
	obs.Stopped = "上个进程退出前宿主不可用"
	f := newObservationFixture(t, obs, 5720, model.Usage{TotalTokens: 5720, Requests: 1, Known: true})
	f.hub.pages = []observationPage{{
		after: "c0",
		events: []observationDelivery{
			{cursor: "c1", event: observationJSON(t, childUsageEvent(t, "ev-usage", "child-1", "child-turn", 6))},
			{cursor: "c2", event: observationJSON(t, childSessionEnd(t, "ev-end", "child-1"))},
		},
	}}
	f.server.resumeObservations()

	run := f.waitObservation(t)
	if !run.Observation.Complete || run.Observation.Stopped != "" || run.Tokens != 5726 {
		t.Fatalf("resumed projection = %+v tokens=%d", run.Observation, run.Tokens)
	}
}

func TestObservationAppendsAfterATornJournalLine(t *testing.T) {
	f := newObservationFixture(t, openChildObservation(), 5720, model.Usage{TotalTokens: 5720, Requests: 1, Known: true})
	if err := os.WriteFile(f.run.LogPath, []byte(`{"kind":"usage","session_id":"child-1"`), 0o600); err != nil {
		t.Fatal(err)
	}
	f.hub.pages = []observationPage{{
		after:  "c0",
		events: []observationDelivery{{cursor: "c1", event: observationJSON(t, childSessionEnd(t, "ev-end", "child-1"))}},
	}}
	f.server.launchObservation(f.run.ID)
	run := f.waitObservation(t)
	if !run.Observation.Complete {
		t.Fatalf("observation = %+v", run.Observation)
	}
	data, err := os.ReadFile(f.run.LogPath)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) < 2 {
		t.Fatalf("journal lines = %q", string(data))
	}
	var last executor.Event
	if err := json.Unmarshal([]byte(lines[len(lines)-1]), &last); err != nil {
		t.Fatalf("backfilled line is glued to the torn fragment: %q: %v", lines[len(lines)-1], err)
	}
	if last.ID != "ev-end" || last.ObservationCursor != "c1" {
		t.Fatalf("last line = %+v", last)
	}
}

func TestObservationHasOneConsumerPerRun(t *testing.T) {
	s := &Server{}
	if _, done, ok := s.beginObservation("r1"); !ok {
		t.Fatal("first consumer was refused")
	} else {
		defer done()
	}
	if _, _, ok := s.beginObservation("r1"); ok {
		t.Fatal("second consumer for the same run was accepted")
	}
	if _, done, ok := s.beginObservation("r2"); !ok {
		t.Fatal("a different run was refused")
	} else {
		done()
	}
}

func TestObservationRebuildsUncommittedChildStart(t *testing.T) {
	obs := &model.RunObservation{Cursor: "c0", ToolCalls: []string{"call-child"}}
	f := newObservationFixture(t, obs, 0, model.Usage{})
	journal, err := f.server.openObservationJournal(f.run.ID)
	if err != nil {
		t.Fatal(err)
	}
	start := executor.Event{Kind: executor.KindSession, ID: "start", SessionID: "child-new",
		ParentSessionID: "sess-parent", ParentToolCallID: "call-child",
		RunMode: "background", ContextMode: "fork", ObservationCursor: "c1"}
	usage := start
	usage.Kind, usage.ID, usage.Tokens, usage.ObservationCursor = executor.KindUsage, "usage", 12, "c2"
	for _, ev := range []executor.Event{start, usage} {
		if err := journal.append(ev); err != nil {
			t.Fatal(err)
		}
	}
	if err := journal.close(); err != nil {
		t.Fatal(err)
	}
	state, err := f.server.rebuildObservation(f.run.ID, f.run)
	if err != nil {
		t.Fatal(err)
	}
	if child := state.Children["child-new"]; child.ContextMode != "fork" || child.Usage.Tokens != 12 || state.Cursor != "c2" {
		t.Fatalf("missing child in replay: %+v", state)
	}
}

func TestObservationPublishesLiveChildUsage(t *testing.T) {
	s, _ := newScriptedServer(t, &scriptedExec{})
	r, err := s.Store.AddRun(model.Run{})
	if err != nil {
		t.Fatal(err)
	}
	observe, clear := s.liveChildObserver(r.ID)
	defer clear()
	ev := executor.Event{Kind: executor.KindSession, SessionID: "child",
		ParentSessionID: "parent", RunMode: "foreground", ContextMode: "fresh"}
	observe(ev)
	ev.Kind, ev.TurnID = executor.KindTurnStart, "turn"
	observe(ev)
	ev.Kind, ev.Tokens = executor.KindUsage, 17
	observe(ev)
	before := s.Store.Runs()[0].LiveObservation
	ev.Kind, ev.Tokens = executor.KindTurnEnd, 12
	observe(ev)
	after := s.Store.Runs()[0].LiveObservation
	if before.Children["child"].Ended || before.ChildUsage.Tokens != 17 ||
		!after.Children["child"].Ended || after.ChildUsage.Tokens != 12 {
		t.Fatalf("live observation: before=%+v after=%+v", before, after)
	}
}

func (f *observationFixture) resetObservation(t *testing.T) {
	t.Helper()
	run, err := f.server.Store.UpdateRun(f.run.ID, func(r *model.Run) {
		r.Observation = nil
		r.ChildUsage = nil
	})
	if err != nil {
		t.Fatal(err)
	}
	f.run = run
}

func parentToolCallEvent(t *testing.T, id, session, turn, call string) *pb.Event {
	t.Helper()
	return &pb.Event{
		Id: id, SessionId: session, TurnId: turn,
		Payload: &pb.Event_ToolCall{ToolCall: &pb.ToolCall{Id: call, Name: "subagent"}},
	}
}

func childStartEvent(t *testing.T, id, session, parent, call, runMode, contextMode string) *pb.Event {
	t.Helper()
	ev := &pb.Event{
		Id: id, SessionId: session,
		Payload: &pb.Event_SessionStarted{SessionStarted: &pb.SessionStarted{
			Model: "group/smart-split", ParentSessionId: parent, ParentToolCallId: call,
		}},
	}
	if runMode != "" || contextMode != "" {
		ext, err := anypb.New(&types.DelegationDetail{ContextMode: contextMode, RunMode: runMode})
		if err != nil {
			t.Fatal(err)
		}
		ev.Extensions = []*anypb.Any{ext}
	}
	return ev
}

func TestObservationReplaysChildStartFromTurnCursor(t *testing.T) {
	obs := &model.RunObservation{Cursor: "settle", Children: map[string]model.ObservedChild{}, ToolCalls: []string{}}
	f := newObservationFixture(t, obs, 0, model.Usage{})
	f.resetObservation(t)
	f.hub.pages = []observationPage{{
		after: "c0",
		events: []observationDelivery{
			{cursor: "c1", event: observationJSON(t, parentToolCallEvent(t, "ev-parent", "sess-root", "turn-1", "call-parent"))},
			{cursor: "c2", event: observationJSON(t, childStartEvent(t, "ev-start", "child-1", "sess-parent", "call-parent", "foreground", "fresh"))},
			{cursor: "c3", event: observationJSON(t, childUsageEvent(t, "ev-usage", "child-1", "child-turn", 12))},
			{cursor: "c4", event: observationJSON(t, childSessionEnd(t, "ev-end", "child-1"))},
		},
	}}
	f.server.startObservation(f.run.ID, executor.Result{
		ObservationStartCursor: "c0", ObservationStartKnown: true, ObservationCursor: "c9",
	})
	run := f.waitObservation(t)
	if run.Tokens != 12 || run.Observation == nil || len(run.Observation.Children) != 1 {
		t.Fatalf("replayed projection tokens=%d observation=%+v", run.Tokens, run.Observation)
	}
	child := run.Observation.Children["child-1"]
	if child.ParentToolCallID != "call-parent" || child.RunMode != "foreground" ||
		child.ContextMode != "fresh" || child.Usage.Tokens != 12 {
		t.Fatalf("child = %+v", child)
	}
	if run.Observation.Cursor != "c4" || !run.Observation.Complete {
		t.Fatalf("projection = %+v", run.Observation)
	}
	if run.SessionActivity != executor.SessionActivityEnded || run.NativeSubagentCalls < 1 {
		t.Fatalf("run activity=%q native calls=%d", run.SessionActivity, run.NativeSubagentCalls)
	}
	var start *executor.Event
	for _, ev := range f.journal(t) {
		if ev.Kind == executor.KindSession && ev.SessionID == "child-1" {
			start = &ev
		}
	}
	if start == nil || start.ParentSessionID != "sess-parent" || start.ParentToolCallID != "call-parent" {
		t.Fatalf("child start not journaled with its parent link: %+v", f.journal(t))
	}
}

func TestObservationReplaysForkChildStart(t *testing.T) {
	obs := &model.RunObservation{Cursor: "settle", Children: map[string]model.ObservedChild{}, ToolCalls: []string{}}
	f := newObservationFixture(t, obs, 0, model.Usage{})
	f.resetObservation(t)
	f.hub.pages = []observationPage{{
		after: "c0",
		events: []observationDelivery{
			{cursor: "c1", event: observationJSON(t, parentToolCallEvent(t, "ev-parent", "sess-root", "turn-1", "call-parent"))},
			{cursor: "c2", event: observationJSON(t, childStartEvent(t, "ev-start", "child-1", "sess-parent", "call-parent", "background", "fork"))},
			{cursor: "c3", event: observationJSON(t, childUsageEvent(t, "ev-usage", "child-1", "child-turn", 7))},
			{cursor: "c4", event: observationJSON(t, childSessionEnd(t, "ev-end", "child-1"))},
		},
	}}
	f.server.startObservation(f.run.ID, executor.Result{
		ObservationStartCursor: "c0", ObservationStartKnown: true, ObservationCursor: "c9",
	})
	run := f.waitObservation(t)
	child, ok := run.Observation.Children["child-1"]
	if !ok || child.ContextMode != "fork" || child.RunMode != "background" || child.Usage.Tokens != 7 {
		t.Fatalf("fork child = %+v", run.Observation)
	}
}

func TestObservationKeepsAsyncChildOpenAfterParentSettlement(t *testing.T) {
	obs := &model.RunObservation{Cursor: "settle", Children: map[string]model.ObservedChild{}, ToolCalls: []string{}}
	f := newObservationFixture(t, obs, 0, model.Usage{})
	f.resetObservation(t)
	f.hub.pages = []observationPage{{
		after: "c0",
		events: []observationDelivery{
			{cursor: "c1", event: observationJSON(t, parentToolCallEvent(t, "ev-parent", "sess-root", "turn-1", "call-parent"))},
			{cursor: "c2", event: observationJSON(t, childStartEvent(t, "ev-start", "child-1", "sess-parent", "call-parent", "background", "fresh"))},
		},
	}}
	f.server.startObservation(f.run.ID, executor.Result{
		ObservationStartCursor: "c0", ObservationStartKnown: true, ObservationCursor: "c9",
	})
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		run, _ := f.server.Store.GetRun(f.run.ID)
		if run.Observation != nil && len(run.Observation.Children) == 1 {
			if run.SessionActivity != executor.SessionActivityActive || run.Observation.Complete {
				t.Fatalf("async child at parent settlement = %+v activity=%q", run.Observation, run.SessionActivity)
			}
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("async child was not projected")
}

func TestObservationFromResultUsesTurnStartForMissedChildren(t *testing.T) {
	run := model.Run{Tokens: 100}
	res := executor.Result{ObservationStartCursor: "c0", ObservationStartKnown: true, ObservationCursor: "c9"}
	if obs := observationFromResult(run, res); obs.Cursor != "c0" {
		t.Fatalf("cursor = %q, want the turn start", obs.Cursor)
	}
	res.Children = []executor.ChildSession{{SessionID: "child-1"}}
	if obs := observationFromResult(run, res); obs.Cursor != "c9" {
		t.Fatalf("cursor = %q, want the settle cursor when the live stream saw the child", obs.Cursor)
	}
}
