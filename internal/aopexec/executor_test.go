package aopexec

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/anypb"

	"github.com/kksty/saker/internal/aop"
	pb "github.com/kksty/saker/internal/aop/pb"
	types "github.com/kksty/saker/internal/aop/types"
	"github.com/kksty/saker/internal/executor"
	"github.com/kksty/saker/internal/ws"
)

type fakeHost struct {
	mu            sync.Mutex
	opened        int
	sessions      map[string]bool
	prompts       []string
	cont          []bool
	titles        []string
	cancels       int
	closes        int
	closedIDs     []string
	timeline      []*pb.Event
	timelineFail  bool
	workDirs      []string
	watchCursors  []string
	watchIDs      []string
	cancelOps     []*pb.CancelOperation
	runGoals      []runGoalFixture
	runCriteria   []string
	hold          bool
	rejectTurn    bool
	hostDir       string
	replay        bool
	child         *fakeChild
	idleChild     *fakeChild
	spawnOnCancel bool
	closeStuck    bool
	noParentUsage bool
	rootParent    string
	reasoning     []string
	finalReason   string
}

type fakeChild struct {
	sessionID    string
	turnID       string
	parentCall   string
	parent       string
	runMode      string
	contextMode  string
	tokens       int
	requests     int
	missing      int
	toolCall     string
	terminalOnly bool
	late         bool
}

func (c *fakeChild) session() string {
	if c == nil || c.sessionID == "" {
		return "child-1"
	}
	return c.sessionID
}
func (c *fakeChild) turn() string {
	if c == nil || c.turnID == "" {
		return "child-turn"
	}
	return c.turnID
}
func (c *fakeChild) call() string {
	if c == nil || c.parentCall == "" {
		return "call-child"
	}
	return c.parentCall
}
func (c *fakeChild) runModeValue() string {
	if c == nil || c.runMode == "" {
		return "background"
	}
	return c.runMode
}
func (c *fakeChild) contextModeValue() string {
	if c == nil || c.contextMode == "" {
		return "fresh"
	}
	return c.contextMode
}
func (c *fakeChild) usage() *pb.TokenUsage {
	u := &pb.TokenUsage{TotalTokens: uint64(c.tokens)}
	if c.requests > 0 || c.missing > 0 {
		u.Detail = map[string]uint64{"requests": uint64(c.requests), "usage_missing": uint64(c.missing)}
	}
	return u
}

func delegationExtension(t *testing.T, runMode, contextMode string) *anypb.Any {
	t.Helper()
	extension, err := anypb.New(&types.DelegationDetail{ContextMode: contextMode, RunMode: runMode})
	if err != nil {
		t.Fatal(err)
	}
	return extension
}

type runGoalFixture struct {
	Goal       string `json:"goal"`
	EvalRounds string `json:"eval_rounds"`
	Present    bool   `json:"-"`
}

func (h *fakeHost) handler(t *testing.T) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/cyber.rpc.agent.AgentService/ListAgents" {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"agents": []any{map[string]any{
				"hello": map[string]any{
					"nodeId":  "local",
					"runtime": map[string]any{"workingDir": h.hostDir, "os": "test"},
				},
			}}})
			return
		}
		if r.URL.Path == "/cyber.rpc.chat.SessionService/ListEvents" {
			if h.timelineFail {
				http.Error(w, `{"code":"unavailable","message":"timeline is not readable"}`, http.StatusInternalServerError)
				return
			}
			h.mu.Lock()
			timeline := append([]*pb.Event(nil), h.timeline...)
			h.mu.Unlock()
			response := &pb.ListEventsResponse{}
			for i, ev := range timeline {
				response.Events = append(response.Events, &pb.EventDelivery{Cursor: "timeline-" + strconv.Itoa(i+1), Event: ev})
			}
			encoded, err := protojson.Marshal(response)
			if err != nil {
				t.Errorf("encode timeline: %v", err)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(encoded)
			return
		}
		if r.Header.Get("Authorization") != "Bearer tok" {
			http.Error(w, "invalid token", http.StatusUnauthorized)
			return
		}
		conn, err := ws.Upgrade(w, r)
		if err != nil {
			return
		}
		defer conn.Close()
		var sendMu sync.Mutex
		send := func(replyTo string, msg *pb.ProtocolMessage) {
			payload, err := anypb.New(msg)
			if err != nil {
				t.Errorf("pack: %v", err)
				return
			}
			env := &pb.Envelope{Id: "r", ReplyTo: replyTo, Payload: payload}
			if msg.GetEvent() != nil {
				env.DeliveryCursor = "cursor-1"
			}
			raw, err := proto.Marshal(env)
			if err != nil {
				t.Errorf("marshal: %v", err)
				return
			}
			sendMu.Lock()
			defer sendMu.Unlock()
			_ = conn.WriteBinary(raw)
		}
		event := func(sub string, ev *pb.Event) {
			send(sub, &pb.ProtocolMessage{Message: &pb.ProtocolMessage_Event{Event: ev}})
		}
		watchID, sessionID := "", ""
		canceled := make(chan struct{})
		for {
			raw, err := conn.ReadMessage()
			if err != nil {
				return
			}
			var env pb.Envelope
			if proto.Unmarshal(raw, &env) != nil {
				continue
			}
			var msg pb.ProtocolMessage
			if env.Payload == nil || env.Payload.UnmarshalTo(&msg) != nil {
				continue
			}
			switch m := msg.Message.(type) {
			case *pb.ProtocolMessage_OpenSessionRequest:
				h.mu.Lock()
				h.opened++
				h.titles = append(h.titles, m.OpenSessionRequest.GetTitle())
				for _, extension := range m.OpenSessionRequest.GetExtensions() {
					if extension.GetTypeUrl() != aop.WorkDirExtensionURL {
						continue
					}
					var payload struct {
						WorkDir string `json:"work_dir"`
					}
					if json.Unmarshal(extension.GetValue(), &payload) == nil {
						h.workDirs = append(h.workDirs, payload.WorkDir)
					}
				}
				sessionID = "s" + time.Now().Format("150405.000000")
				h.sessions[sessionID] = true
				h.mu.Unlock()
				send(env.Id, &pb.ProtocolMessage{Message: &pb.ProtocolMessage_OpenSessionResponse{
					OpenSessionResponse: &pb.OpenSessionResponse{Outcome: &pb.OpenSessionResponse_Accepted{
						Accepted: &pb.Session{Id: sessionID, State: "open", NodeId: m.OpenSessionRequest.GetNodeId()},
					}},
				}})
			case *pb.ProtocolMessage_WatchEventsRequest:
				watchID = env.Id
				h.mu.Lock()
				h.watchCursors = append(h.watchCursors, m.WatchEventsRequest.GetAfterCursor())
				h.watchIDs = append(h.watchIDs, env.Id)
				h.mu.Unlock()
			case *pb.ProtocolMessage_CancelOperation:
				h.mu.Lock()
				h.cancelOps = append(h.cancelOps, m.CancelOperation)
				h.mu.Unlock()
			case *pb.ProtocolMessage_RunTurnRequest:
				req := m.RunTurnRequest
				goal := runGoalFixture{}
				criteria := ""
				for _, extension := range req.GetExtensions() {
					switch extension.GetTypeUrl() {
					case aop.RunGoalExtensionURL:
						if json.Unmarshal(extension.GetValue(), &goal) == nil {
							goal.Present = true
						}
					case "type.googleapis.com/cyber.agent.AgentRunOptions":
						raw := append([]byte(nil), extension.GetValue()...)
						for len(raw) > 0 {
							num, typ, n := protowire.ConsumeTag(raw)
							if n < 0 {
								break
							}
							raw = raw[n:]
							if num == 1 && typ == protowire.BytesType {
								text, m := protowire.ConsumeString(raw)
								if m < 0 {
									break
								}
								criteria, raw = text, raw[m:]
								continue
							}
							m := protowire.ConsumeFieldValue(num, typ, raw)
							if m < 0 {
								break
							}
							raw = raw[m:]
						}
					}
				}
				h.mu.Lock()
				h.prompts = append(h.prompts, contentText(req.GetInput().GetContent()))
				h.cont = append(h.cont, req.GetContinueSession())
				h.runGoals = append(h.runGoals, goal)
				h.runCriteria = append(h.runCriteria, criteria)
				known := h.sessions[req.GetSessionId()]
				h.mu.Unlock()
				if req.GetContinueSession() && !known {
					send(env.Id, &pb.ProtocolMessage{Message: &pb.ProtocolMessage_ProtocolError{
						ProtocolError: &pb.ProtocolError{Code: "NOT_FOUND", Message: "session not found"},
					}})
					continue
				}
				if h.rejectTurn {
					send(env.Id, &pb.ProtocolMessage{Message: &pb.ProtocolMessage_ProtocolError{
						ProtocolError: &pb.ProtocolError{Code: "UNAVAILABLE", Message: "node is not connected"},
					}})
					continue
				}
				send(env.Id, &pb.ProtocolMessage{Message: &pb.ProtocolMessage_RunTurnResponse{
					RunTurnResponse: &pb.RunTurnResponse{Outcome: &pb.RunTurnResponse_Accepted{
						Accepted: &pb.TurnReceipt{SessionId: req.GetSessionId(), TurnId: req.GetTurnId(), State: "running"},
					}},
				}})
				go func(sub, sid, tid string) {
					if h.replay {
						event(sub, &pb.Event{SessionId: sid, TurnId: "turn-old", Payload: &pb.Event_Usage{Usage: &pb.TokenUsage{TotalTokens: 20015}}})
						event(sub, &pb.Event{SessionId: sid, TurnId: "turn-old", Payload: &pb.Event_TurnEnded{TurnEnded: &pb.TurnEnded{
							StopReason: "canceled", Error: &pb.ProtocolError{Code: "canceled", Message: "context canceled"},
						}}})
					}
					if h.rootParent != "" {
						event(sub, &pb.Event{SessionId: sid, Payload: &pb.Event_SessionStarted{SessionStarted: &pb.SessionStarted{
							Model: "root-model", ParentSessionId: h.rootParent,
						}}})
					}
					event(sub, &pb.Event{SessionId: sid, TurnId: tid, Payload: &pb.Event_TurnStarted{TurnStarted: &pb.TurnStarted{}}})
					for _, chunk := range h.reasoning {
						event(sub, &pb.Event{SessionId: sid, TurnId: tid, Payload: &pb.Event_MessageDelta{
							MessageDelta: &pb.MessageDelta{MessageId: "msg-1", Value: &pb.MessageDelta_Reasoning{Reasoning: chunk}},
						}})
					}
					if h.rootParent != "" {
						event(sub, &pb.Event{SessionId: h.rootParent, TurnId: tid, Payload: &pb.Event_ToolCall{ToolCall: &pb.ToolCall{
							Id: "call-root", Name: "bash", Kind: "bash",
						}}})
						event(sub, &pb.Event{SessionId: h.rootParent, TurnId: tid, Payload: &pb.Event_ToolResult{ToolResult: &pb.ToolResult{
							CallId: "call-root", Name: "bash", IsError: false,
							Output: []*pb.Content{{Value: &pb.Content_Text{Text: &pb.TextContent{Text: "root-ok"}}}},
						}}})
						event(sub, &pb.Event{SessionId: h.rootParent, TurnId: "turn-stale", Payload: &pb.Event_ToolCall{ToolCall: &pb.ToolCall{
							Id: "call-stale", Name: "bash", Kind: "bash",
						}}})
					}
					spawnChild := func(sub, sid string) {
						child := h.child
						parent := child.parent
						if parent == "" {
							parent = sid
						}
						call := child.call()
						if child.toolCall != "" {
							call = child.toolCall
						}
						event(sub, &pb.Event{SessionId: sid, TurnId: tid, Payload: &pb.Event_ToolCall{ToolCall: &pb.ToolCall{
							Id: call, Name: "subagent", Kind: "subagent",
						}}})
						event(sub, &pb.Event{
							SessionId:  child.session(),
							Extensions: []*anypb.Any{delegationExtension(t, child.runModeValue(), child.contextModeValue())},
							Payload: &pb.Event_SessionStarted{SessionStarted: &pb.SessionStarted{
								Model: "child-model", ParentSessionId: parent, ParentToolCallId: child.call(),
							}},
						})
					}
					spawnIdle := func(sub, sid string) {
						idle := h.idleChild
						event(sub, &pb.Event{SessionId: sid, TurnId: tid, Payload: &pb.Event_ToolCall{ToolCall: &pb.ToolCall{
							Id: idle.call(), Name: "subagent", Kind: "subagent",
						}}})
						event(sub, &pb.Event{SessionId: idle.session(), Payload: &pb.Event_SessionStarted{SessionStarted: &pb.SessionStarted{
							Model: "child-model", ParentSessionId: sid, ParentToolCallId: idle.call(),
						}}})
						event(sub, &pb.Event{SessionId: idle.session(), TurnId: idle.turn(), Payload: &pb.Event_TurnStarted{TurnStarted: &pb.TurnStarted{}}})
						event(sub, &pb.Event{SessionId: idle.session(), TurnId: idle.turn(), Payload: &pb.Event_TurnEnded{TurnEnded: &pb.TurnEnded{StopReason: "completed"}}})
					}
					if h.idleChild != nil {
						spawnIdle(sub, sid)
					}
					if h.hold {
						if h.child != nil && !h.spawnOnCancel {
							spawnChild(sub, sid)
						}
						select {
						case <-canceled:
						case <-time.After(10 * time.Second):
						}
						if h.child != nil && h.spawnOnCancel {
							spawnChild(sub, sid)
						}
						event(sub, &pb.Event{SessionId: sid, TurnId: tid, Payload: &pb.Event_TurnEnded{TurnEnded: &pb.TurnEnded{StopReason: "canceled"}}})
						return
					}
					event(sub, &pb.Event{SessionId: sid, TurnId: tid, Payload: &pb.Event_MessageDelta{MessageDelta: &pb.MessageDelta{Value: &pb.MessageDelta_Text{Text: "KX-"}}}})
					event(sub, &pb.Event{SessionId: sid, TurnId: tid, Payload: &pb.Event_MessageDelta{MessageDelta: &pb.MessageDelta{Value: &pb.MessageDelta_Text{Text: "8842"}}}})
					content := []*pb.Content{{Value: &pb.Content_Text{Text: &pb.TextContent{Text: "found KX-8842"}}}}
					if h.finalReason != "" {
						content = append([]*pb.Content{{Value: &pb.Content_Reasoning{
							Reasoning: &pb.ReasoningContent{Text: h.finalReason},
						}}}, content...)
					}
					message := &pb.Message{Role: "assistant", Content: content}
					if h.finalReason != "" || len(h.reasoning) > 0 {
						message.Id = "msg-1"
					}
					event(sub, &pb.Event{SessionId: sid, TurnId: tid, Payload: &pb.Event_Message{Message: message}})
					event(sub, &pb.Event{SessionId: sid, TurnId: tid, Payload: &pb.Event_ToolCall{ToolCall: &pb.ToolCall{Name: "bash", Kind: "bash"}}})
					event(sub, &pb.Event{SessionId: sid, TurnId: tid, Payload: &pb.Event_ToolResult{ToolResult: &pb.ToolResult{
						Name: "bash", IsError: false,
						Output: []*pb.Content{{Value: &pb.Content_Text{Text: &pb.TextContent{Text: "ok"}}}},
					}}})
					if child := h.child; child != nil {
						spawnChild(sub, sid)
						if !child.terminalOnly {
							event(sub, &pb.Event{SessionId: child.session(), TurnId: child.turn(), Payload: &pb.Event_Usage{Usage: child.usage()}})
						}
						event(sub, &pb.Event{SessionId: child.session(), TurnId: child.turn(), Payload: &pb.Event_Message{Message: &pb.Message{
							Role: "assistant", Content: []*pb.Content{{Value: &pb.Content_Text{Text: &pb.TextContent{Text: "child result"}}}},
						}}})
						if !child.late {
							event(sub, &pb.Event{SessionId: child.session(), TurnId: child.turn(), Payload: &pb.Event_TurnEnded{TurnEnded: &pb.TurnEnded{
								StopReason: "completed", Usage: child.usage(),
							}}})
							event(sub, &pb.Event{SessionId: child.session(), Payload: &pb.Event_SessionEnded{SessionEnded: &pb.SessionEnded{Reason: "completed"}}})
						}
					}
					if !h.noParentUsage {
						event(sub, &pb.Event{SessionId: sid, TurnId: tid, Payload: &pb.Event_Usage{Usage: &pb.TokenUsage{TotalTokens: 12}}})
					}
					ended := &pb.TurnEnded{StopReason: "completed"}
					if !h.noParentUsage {
						ended.Usage = &pb.TokenUsage{TotalTokens: 5715}
					}
					event(sub, &pb.Event{SessionId: sid, TurnId: tid, Payload: &pb.Event_TurnEnded{TurnEnded: ended}})
					if child := h.child; child != nil && child.late {
						time.Sleep(30 * time.Millisecond)
						event(sub, &pb.Event{SessionId: child.session(), TurnId: child.turn(), Payload: &pb.Event_TurnEnded{TurnEnded: &pb.TurnEnded{
							StopReason: "completed", Usage: child.usage(),
						}}})
						event(sub, &pb.Event{SessionId: child.session(), Payload: &pb.Event_SessionEnded{SessionEnded: &pb.SessionEnded{Reason: "completed"}}})
					}
				}(watchID, req.GetSessionId(), req.GetTurnId())
			case *pb.ProtocolMessage_CancelTurnRequest:
				h.mu.Lock()
				h.cancels++
				h.mu.Unlock()
				send(env.Id, &pb.ProtocolMessage{Message: &pb.ProtocolMessage_CancelTurnResponse{
					CancelTurnResponse: &pb.CancelTurnResponse{Outcome: &pb.CancelTurnResponse_Accepted{
						Accepted: &pb.TurnReceipt{State: "canceled"},
					}},
				}})
				close(canceled)
			case *pb.ProtocolMessage_CloseSessionRequest:
				closedID := m.CloseSessionRequest.GetSessionId()
				h.mu.Lock()
				h.closes++
				h.closedIDs = append(h.closedIDs, closedID)
				isChild := h.child != nil && h.child.session() == closedID
				h.mu.Unlock()
				send(env.Id, &pb.ProtocolMessage{Message: &pb.ProtocolMessage_CloseSessionResponse{
					CloseSessionResponse: &pb.CloseSessionResponse{Outcome: &pb.CloseSessionResponse_Accepted{
						Accepted: &pb.Session{Id: closedID, State: "closed"},
					}},
				}})
				if isChild {
					if h.closeStuck {
						event(watchID, &pb.Event{SessionId: closedID, TurnId: h.child.turn(), Payload: &pb.Event_Message{Message: &pb.Message{
							Role: "assistant", Content: []*pb.Content{{Value: &pb.Content_Text{Text: &pb.TextContent{Text: "still working"}}}},
						}}})
					} else {
						event(watchID, &pb.Event{SessionId: closedID, TurnId: h.child.turn(), Payload: &pb.Event_TurnEnded{TurnEnded: &pb.TurnEnded{StopReason: "canceled"}}})
						event(watchID, &pb.Event{SessionId: closedID, Payload: &pb.Event_SessionEnded{SessionEnded: &pb.SessionEnded{Reason: "canceled"}}})
					}
				}
			}
		}
	}
}

func newFake(t *testing.T, h *fakeHost) (*Executor, func()) {
	t.Helper()
	srv := httptest.NewServer(h.handler(t))
	return &Executor{BaseURL: srv.URL, Token: "tok", Agent: "local", Timeout: 10 * time.Second}, srv.Close
}

func TestRunStreamsTurnEvents(t *testing.T) {
	work := t.TempDir()
	h := &fakeHost{sessions: map[string]bool{}, hostDir: filepath.Dir(work)}
	ex, done := newFake(t, h)
	defer done()

	var events []executor.Event
	res, err := ex.Run(context.Background(), executor.Request{
		IntentID: "i1", Prompt: "find the token", WorkDir: work,
	}, func(ev executor.Event) { events = append(events, ev) })
	if err != nil {
		t.Fatal(err)
	}
	if res.StopReason != "completed" || res.Tokens != 5715 || res.Text != "found KX-8842" {
		t.Fatalf("result = %+v", res)
	}
	if res.IsError {
		t.Fatalf("completed turn must not be an error: %+v", res)
	}
	var kinds []string
	for _, ev := range events {
		if ev.SessionID == "" {
			t.Fatal("accepted turn lost its native session identity")
		}
		kinds = append(kinds, ev.Kind)
	}
	want := []string{"prompt", "turn_started", "message", "tool_call", "tool_result", "usage", "turn_ended"}
	if strings.Join(kinds, ",") != strings.Join(want, ",") {
		t.Fatalf("kinds = %v, want %v", kinds, want)
	}
	if n := len(events); n != res.Events {
		t.Fatalf("emitted %d events, result says %d", n, res.Events)
	}
	if len(h.workDirs) != 1 || h.workDirs[0] != work {
		t.Fatalf("session work dirs = %v, want %v", h.workDirs, work)
	}
	if !strings.Contains(h.prompts[0], work) || !strings.HasPrefix(h.prompts[0], "find the token") {
		t.Fatalf("prompt does not name the case directory: %q", h.prompts[0])
	}
	if h.cont[0] {
		t.Fatal("a fresh run must not ask for continue_session")
	}
	if !CanResume(work) {
		t.Fatal("the marker was not written, so steer could not work")
	}
	if h.opened != 1 || h.titles[0] != "saker: i1" {
		t.Fatalf("opened=%d titles=%v", h.opened, h.titles)
	}
}

func TestRunStreamsReasoningOnceBeforeTheMessageItExplains(t *testing.T) {
	work := t.TempDir()
	reasoning := strings.Repeat("先核对工具返回的依据，再决定下一步。", 40)
	h := &fakeHost{
		sessions:    map[string]bool{},
		hostDir:     filepath.Dir(work),
		reasoning:   []string{reasoning[:len(reasoning)/2], reasoning[len(reasoning)/2:]},
		finalReason: reasoning,
	}
	ex, done := newFake(t, h)
	defer done()

	var events []executor.Event
	res, err := ex.Run(context.Background(), executor.Request{IntentID: "i1", Prompt: "find the token", WorkDir: work}, func(ev executor.Event) {
		events = append(events, ev)
	})
	if err != nil {
		t.Fatal(err)
	}
	var kinds []string
	got := ""
	for _, ev := range events {
		kinds = append(kinds, ev.Kind)
		if ev.Kind != executor.KindReasoning {
			continue
		}
		if got != "" {
			t.Fatalf("reasoning emitted more than once: %#v", events)
		}
		got = ev.Text
		if ev.Role != "assistant" || ev.TurnID == "" || ev.MessageID != "msg-1" {
			t.Fatalf("reasoning metadata = %#v", ev)
		}
	}
	if got != reasoning {
		t.Fatalf("reasoning text length = %d, want %d", len(got), len(reasoning))
	}
	const want = "prompt,turn_started,reasoning,message,tool_call,tool_result,usage,turn_ended"
	if strings.Join(kinds, ",") != want {
		t.Fatalf("kinds = %v, want %s", kinds, want)
	}
	if len(events) != res.Events {
		t.Fatalf("emitted %d events, result says %d", len(events), res.Events)
	}
}

func TestRunStreamsReasoningCarriedByTheFinalMessage(t *testing.T) {
	work := t.TempDir()
	const reasoning = "先核对证据，再下结论。"
	h := &fakeHost{sessions: map[string]bool{}, hostDir: filepath.Dir(work), finalReason: reasoning}
	ex, done := newFake(t, h)
	defer done()

	var kinds []string
	var got string
	if _, err := ex.Run(context.Background(), executor.Request{IntentID: "i1", Prompt: "x", WorkDir: work}, func(ev executor.Event) {
		kinds = append(kinds, ev.Kind)
		if ev.Kind == executor.KindReasoning {
			got = ev.Text
		}
	}); err != nil {
		t.Fatal(err)
	}
	if got != reasoning {
		t.Fatalf("reasoning = %q, want %q", got, reasoning)
	}
	if strings.Join(kinds, ",") != "prompt,turn_started,reasoning,message,tool_call,tool_result,usage,turn_ended" {
		t.Fatalf("kinds = %v", kinds)
	}
}

func TestRunKeepsWhitespaceOnlyReasoningDeltasWhenNoFinalMessageCarriesThem(t *testing.T) {
	work := t.TempDir()
	h := &fakeHost{
		sessions:    map[string]bool{},
		hostDir:     filepath.Dir(work),
		reasoning:   []string{" \n", "先核对", " ", "\n", "再下结论", "\n\n"},
		finalReason: "",
	}
	ex, done := newFake(t, h)
	defer done()

	var got string
	seen := 0
	if _, err := ex.Run(context.Background(), executor.Request{IntentID: "i1", Prompt: "x", WorkDir: work}, func(ev executor.Event) {
		if ev.Kind != executor.KindReasoning {
			return
		}
		seen++
		got = ev.Text
		if ev.MessageID != "msg-1" || ev.TurnID == "" {
			t.Fatalf("reasoning metadata = %#v", ev)
		}
	}); err != nil {
		t.Fatal(err)
	}
	if seen != 1 {
		t.Fatalf("reasoning events = %d, want 1", seen)
	}
	const want = "先核对 \n再下结论"
	if got != want {
		t.Fatalf("reasoning = %q, want %q (inner whitespace kept, edges trimmed)", got, want)
	}
}

func TestEvaluatedRunSendsGoalExtensionAndFullBrief(t *testing.T) {
	work := t.TempDir()
	h := &fakeHost{sessions: map[string]bool{}, hostDir: filepath.Dir(work)}
	ex, done := newFake(t, h)
	defer done()

	brief := "## 意图\nUNIQUE-EXECUTOR-BRIEF 枚举攻击面\n\n## 交接（必做）\n写 .saker/facts.jsonl"
	_, err := ex.Run(context.Background(), executor.Request{
		IntentID: "i1", Prompt: brief, WorkDir: work,
		Goal: "枚举攻击面", Eval: "产出一份候选清单", EvalRounds: "3",
	}, func(executor.Event) {})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := os.Stat(filepath.Join(work, ".saker", "brief.md")); !os.IsNotExist(err) {
		t.Fatalf("the removed brief-file workaround wrote .saker/brief.md: %v", err)
	}
	p := h.prompts[0]
	if !strings.Contains(p, "UNIQUE-EXECUTOR-BRIEF") || strings.Contains(p, "先读取 `.saker/brief.md`") {
		t.Fatalf("turn input is not the full executor brief: %q", p)
	}
	if len(h.runGoals) != 1 || !h.runGoals[0].Present {
		t.Fatalf("RunTurn carried no saker.RunGoal extension: %+v", h.runGoals)
	}
	if h.runGoals[0].Goal != "枚举攻击面" || h.runGoals[0].EvalRounds != "3" {
		t.Fatalf("RunGoal = %+v", h.runGoals[0])
	}
	if h.runCriteria[0] != "产出一份候选清单" {
		t.Fatalf("eval criterion = %q", h.runCriteria[0])
	}
}

func TestRunWithoutEvalCarriesNoRunGoalExtension(t *testing.T) {
	work := t.TempDir()
	h := &fakeHost{sessions: map[string]bool{}, hostDir: filepath.Dir(work)}
	ex, done := newFake(t, h)
	defer done()

	if _, err := ex.Run(context.Background(), executor.Request{
		IntentID: "i1", Prompt: "find the token", WorkDir: work,
	}, func(executor.Event) {}); err != nil {
		t.Fatal(err)
	}
	if len(h.runGoals) != 1 || h.runGoals[0].Present {
		t.Fatalf("unevaluated run sent RunGoal: %+v", h.runGoals)
	}
}

func TestTurnEndCancelsTheWatchSubscription(t *testing.T) {
	work := t.TempDir()
	h := &fakeHost{sessions: map[string]bool{}, hostDir: filepath.Dir(work)}
	ex, done := newFake(t, h)
	defer done()

	if _, err := ex.Run(context.Background(), executor.Request{
		IntentID: "i1", Prompt: "x", WorkDir: work,
	}, func(executor.Event) {}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		h.mu.Lock()
		watchID := ""
		if len(h.watchIDs) > 0 {
			watchID = h.watchIDs[0]
		}
		var ops []*pb.CancelOperation
		ops = append(ops, h.cancelOps...)
		h.mu.Unlock()
		if len(ops) == 1 && ops[0].GetTargetId() == watchID && watchID != "" {
			if ops[0].GetReason() == "" {
				t.Fatal("cancel operation carried no reason")
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("turn end sent no CancelOperation for the watch subscription: watch=%q ops=%v", watchID, ops)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestRunReferencesSkillFileAndKeepsItsBaseDirectory(t *testing.T) {
	work := t.TempDir()
	dir := filepath.Join(t.TempDir(), "saker-report")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	skill := filepath.Join(dir, "SKILL.md")
	if err := os.WriteFile(skill, []byte("# Report\nHANDOFF-RULE-42"), 0o644); err != nil {
		t.Fatal(err)
	}

	h := &fakeHost{sessions: map[string]bool{}, hostDir: filepath.Dir(work)}
	ex, done := newFake(t, h)
	defer done()

	if _, err := ex.Run(context.Background(), executor.Request{
		IntentID: "i1", Prompt: "write the report", WorkDir: work,
		Skills: []string{skill},
	}, func(executor.Event) {}); err != nil {
		t.Fatal(err)
	}
	if len(h.prompts) != 1 {
		t.Fatalf("prompts = %d", len(h.prompts))
	}
	if !strings.Contains(h.prompts[0], skill) || strings.Contains(h.prompts[0], "HANDOFF-RULE-42") {
		t.Fatalf("AOP prompt must reference the skill file without inlining its body: %q", h.prompts[0])
	}
}

func TestRelativeSkillReferenceResolvesInsideTheCase(t *testing.T) {
	work := t.TempDir()
	dir := filepath.Join(work, ".saker", "skills", "demo")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("# demo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := skillPrompt([]string{".saker/skills/demo/SKILL.md"}, work)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, ".saker/skills/demo/SKILL.md") || strings.Contains(got, work) {
		t.Fatalf("relative skill reference = %q", got)
	}
}

func TestSkillPromptRequiresReadingOnlyForExplicitSelection(t *testing.T) {
	work := t.TempDir()
	if got, err := skillPrompt(nil, work); err != nil || got != "" {
		t.Fatalf("empty selection = %q, %v; want no prompt section", got, err)
	}
	dir := filepath.Join(work, ".saker", "skills", "demo")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("# demo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ref := ".saker/skills/demo/SKILL.md"
	got, err := skillPrompt([]string{ref, ref}, work)
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(got, "执行前读取完整契约"); n != 1 {
		t.Fatalf("read requirement count = %d, want 1: %q", n, got)
	}
	if n := strings.Count(got, ref); n != 1 {
		t.Fatalf("file referenced %d times, want 1: %q", n, got)
	}
	if _, err := skillPrompt([]string{".saker/skills/absent/SKILL.md"}, work); err == nil || !strings.Contains(err.Error(), "absent") {
		t.Fatalf("missing explicit skill = %v, want an error naming it", err)
	}
}

func TestCommanderSkillInvocationReachesHostAtInputStart(t *testing.T) {
	work := t.TempDir()
	h := &fakeHost{sessions: map[string]bool{}, hostDir: filepath.Dir(work)}
	ex, done := newFake(t, h)
	defer done()
	_, err := ex.Run(context.Background(), executor.Request{
		Prompt: "/skill:commander ## 本轮\n读取项目状态", WorkDir: work, Purpose: "commander",
	}, func(executor.Event) {})
	if err != nil {
		t.Fatal(err)
	}
	name, args, found := strings.Cut(strings.TrimPrefix(h.prompts[0], "/skill:"), " ")
	if !strings.HasPrefix(h.prompts[0], "/skill:") || !found || name != "commander" || !strings.Contains(args, work) {
		t.Fatalf("native skill command cannot expand: %q", h.prompts[0])
	}
}

func TestRunFailsWhenSkillIsMissing(t *testing.T) {
	work := t.TempDir()
	h := &fakeHost{sessions: map[string]bool{}, hostDir: filepath.Dir(work)}
	ex, done := newFake(t, h)
	defer done()

	_, err := ex.Run(context.Background(), executor.Request{
		IntentID: "i1", Prompt: "x", WorkDir: work,
		Skills: []string{filepath.Join(t.TempDir(), "missing", "SKILL.md")},
	}, func(executor.Event) {})
	if err == nil || !strings.Contains(err.Error(), "技能") {
		t.Fatalf("want a missing-skill error, got %v", err)
	}
}

func TestRunRefusesACaseOutsideTheHost(t *testing.T) {
	work := t.TempDir()
	h := &fakeHost{sessions: map[string]bool{}, hostDir: t.TempDir()}
	ex, done := newFake(t, h)
	defer done()

	_, err := ex.Run(context.Background(), executor.Request{
		IntentID: "i1", Prompt: "x", WorkDir: work,
	}, func(executor.Event) {})
	if err == nil || !strings.Contains(err.Error(), "不包含") {
		t.Fatalf("want a containment error, got %v", err)
	}
	if h.opened != 1 {
		t.Fatalf("opened = %d", h.opened)
	}
}

func TestRunResumesTheMarkedSession(t *testing.T) {
	h := &fakeHost{sessions: map[string]bool{"s-old": true}}
	ex, done := newFake(t, h)
	defer done()
	work := t.TempDir()
	if err := writeMarker(work, marker{URL: ex.BaseURL, Agent: "local", Session: "s-old"}); err != nil {
		t.Fatal(err)
	}
	h.mu.Lock()
	h.sessions["s-old"] = true
	h.mu.Unlock()

	res, err := ex.Run(context.Background(), executor.Request{
		IntentID: "i1", Prompt: "keep going", WorkDir: work, Resume: true,
	}, func(ev executor.Event) {
		if ev.SessionID != "s-old" {
			t.Errorf("resume session = %q", ev.SessionID)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.StopReason != "completed" {
		t.Fatalf("result = %+v", res)
	}
	if h.opened != 0 {
		t.Fatalf("resume opened %d new sessions, want 0", h.opened)
	}
	if len(h.cont) != 1 || !h.cont[0] {
		t.Fatalf("continue flags = %v, want [true]", h.cont)
	}
	if !strings.Contains(h.prompts[0], "keep going") || !strings.Contains(h.prompts[0], work) {
		t.Fatalf("resumed prompt = %q", h.prompts[0])
	}
}

func TestResumeUsesTheDeliveryCursor(t *testing.T) {
	work := t.TempDir()
	h := &fakeHost{sessions: map[string]bool{}, hostDir: filepath.Dir(work)}
	ex, done := newFake(t, h)
	defer done()

	if _, err := ex.Run(context.Background(), executor.Request{
		IntentID: "i1", Prompt: "first", WorkDir: work,
	}, func(executor.Event) {}); err != nil {
		t.Fatal(err)
	}
	m, ok := readMarker(work)
	if !ok || m.Cursor == "" {
		t.Fatalf("marker has no cursor after the first turn: %+v", m)
	}
	if _, err := ex.Run(context.Background(), executor.Request{
		IntentID: "i1", Prompt: "second", WorkDir: work, Resume: true,
	}, func(executor.Event) {}); err != nil {
		t.Fatal(err)
	}
	if len(h.watchCursors) != 2 || h.watchCursors[0] != "" || h.watchCursors[1] != m.Cursor {
		t.Fatalf("watch cursors = %v, want [\"\" %q]", h.watchCursors, m.Cursor)
	}
}

func TestResumeIgnoresReplayedTurns(t *testing.T) {
	h := &fakeHost{sessions: map[string]bool{"s-old": true}, replay: true}
	ex, done := newFake(t, h)
	defer done()
	work := t.TempDir()
	if err := writeMarker(work, marker{URL: ex.BaseURL, Agent: "local", Session: "s-old"}); err != nil {
		t.Fatal(err)
	}

	var events []executor.Event
	res, err := ex.Run(context.Background(), executor.Request{
		IntentID: "i1", Prompt: "keep going", WorkDir: work, Resume: true,
	}, func(ev executor.Event) { events = append(events, ev) })
	if err != nil {
		t.Fatal(err)
	}
	if res.StopReason != "completed" || res.IsError {
		t.Fatalf("replayed turn_ended leaked into the result: %+v", res)
	}
	if res.Tokens != 5715 {
		t.Fatalf("tokens = %d, want the current turn's 5715 (the replay's 20015 leaked)", res.Tokens)
	}
	for _, ev := range events {
		if ev.Text == "canceled" || (ev.Kind == executor.KindTurnEnd && ev.StopReason == "canceled") {
			t.Fatalf("event from the replayed turn was emitted: %+v", ev)
		}
	}
}

func TestResumeWithoutMarkerIsRefused(t *testing.T) {
	h := &fakeHost{sessions: map[string]bool{}}
	ex, done := newFake(t, h)
	defer done()
	_, err := ex.Run(context.Background(), executor.Request{
		IntentID: "i1", Prompt: "keep going", WorkDir: t.TempDir(), Resume: true,
	}, func(executor.Event) {})
	if !errors.Is(err, ErrNoSession) {
		t.Fatalf("want ErrNoSession, got %v", err)
	}
	if h.opened != 0 {
		t.Fatal("a refused resume must not silently open a new session")
	}
}

func TestResumeRefusesASessionFromAnotherHost(t *testing.T) {
	h := &fakeHost{sessions: map[string]bool{}}
	ex, done := newFake(t, h)
	defer done()
	work := t.TempDir()
	if err := writeMarker(work, marker{URL: "http://elsewhere:1", Agent: "local", Session: "s1"}); err != nil {
		t.Fatal(err)
	}
	_, err := ex.Run(context.Background(), executor.Request{
		IntentID: "i1", Prompt: "keep going", WorkDir: work, Resume: true,
	}, func(executor.Event) {})
	if err == nil || !strings.Contains(err.Error(), "http://elsewhere:1") {
		t.Fatalf("want a mismatch error naming the other host, got %v", err)
	}
}

func TestResumeOfADeadSessionDropsTheMarker(t *testing.T) {
	h := &fakeHost{sessions: map[string]bool{}}
	ex, done := newFake(t, h)
	defer done()
	work := t.TempDir()
	if err := writeMarker(work, marker{URL: ex.BaseURL, Agent: "local", Session: "gone"}); err != nil {
		t.Fatal(err)
	}
	_, err := ex.Run(context.Background(), executor.Request{
		IntentID: "i1", Prompt: "keep going", WorkDir: work, Resume: true,
	}, func(executor.Event) {})
	if err == nil || !strings.Contains(err.Error(), "NOT_FOUND") {
		t.Fatalf("want the host's NOT_FOUND, got %v", err)
	}
	if CanResume(work) {
		t.Fatal("a dead session must not keep claiming to be resumable")
	}
}

func TestTurnRejectionSurfacesTheCode(t *testing.T) {
	h := &fakeHost{sessions: map[string]bool{}, rejectTurn: true}
	ex, done := newFake(t, h)
	defer done()
	_, err := ex.Run(context.Background(), executor.Request{
		IntentID: "i1", Prompt: "x", WorkDir: t.TempDir(),
	}, func(executor.Event) {})
	if err == nil || !strings.Contains(err.Error(), "UNAVAILABLE") {
		t.Fatalf("want the protocol code in the error, got %v", err)
	}
}

func TestCancelAsksTheHostToStop(t *testing.T) {
	h := &fakeHost{sessions: map[string]bool{}, hold: true}
	ex, done := newFake(t, h)
	defer done()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	res, err := ex.Run(ctx, executor.Request{
		IntentID: "i1", Prompt: "x", WorkDir: t.TempDir(),
	}, func(ev executor.Event) {
		if ev.Kind == executor.KindTurnStart {
			cancel()
		}
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("want context.Canceled, got %v (%+v)", err, res)
	}
	if res.StopReason != "canceled" {
		t.Fatalf("stop reason = %q, want canceled", res.StopReason)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.cancels != 1 {
		t.Fatalf("cancel requests = %d, want 1", h.cancels)
	}
}

func TestEventMapping(t *testing.T) {
	ev := event(&pb.Event{Payload: &pb.Event_TurnEnded{TurnEnded: &pb.TurnEnded{
		StopReason: "error",
		Error:      &pb.ProtocolError{Code: "provider_auth", Message: "bad key"},
		Usage:      &pb.TokenUsage{TotalTokens: 99},
	}}})
	if ev.Kind != executor.KindTurnEnd || ev.IsOK() {
		t.Fatalf("turn_ended with error mapped to %+v", ev)
	}
	if ev.Tokens != 99 || !strings.Contains(ev.Text, "provider_auth") {
		t.Fatalf("mapped event = %+v", ev)
	}

	withExt := &pb.Event{
		Extensions: []*anypb.Any{{TypeUrl: "type.googleapis.com/unknown.Thing", Value: []byte{1, 2}}},
		Payload:    &pb.Event_TurnStarted{TurnStarted: &pb.TurnStarted{}},
	}
	if raw := rawJSON(withExt); len(raw) == 0 || !strings.Contains(string(raw), "turn_started") {
		t.Fatalf("raw = %q", raw)
	}
}

func TestEventMappingCarriesToolCallIdentityAndDuration(t *testing.T) {
	call := event(&pb.Event{Payload: &pb.Event_ToolCall{ToolCall: &pb.ToolCall{Id: "call-1", Name: "bash", Kind: "bash"}}})
	if call.Kind != executor.KindToolCall || call.CallID != "call-1" {
		t.Fatalf("tool_call = %+v", call)
	}
	result := event(&pb.Event{Payload: &pb.Event_ToolResult{ToolResult: &pb.ToolResult{
		CallId: "call-1", Name: "bash", DurationMs: 250,
		Output: []*pb.Content{{Value: &pb.Content_Text{Text: &pb.TextContent{Text: "ok"}}}},
	}}})
	if result.Kind != executor.KindToolResult || !result.IsOK() || result.CallID != "call-1" || result.DurationMs != 250 {
		t.Fatalf("tool_result = %+v", result)
	}
	encoded, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(encoded), `"call_id":"call-1"`) || !strings.Contains(string(encoded), `"duration_ms":250`) {
		t.Fatalf("journal line lost the review fields: %s", encoded)
	}
	failed := event(&pb.Event{Payload: &pb.Event_ToolResult{ToolResult: &pb.ToolResult{
		CallId: "call-2", Name: "bash", IsError: true,
	}}})
	encoded, err = json.Marshal(failed)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), "duration_ms") {
		t.Fatalf("unreported duration was written as a measured zero: %s", encoded)
	}
	if failed.CallID != "call-2" || failed.IsOK() {
		t.Fatalf("failed result = %+v", failed)
	}
}

func TestEventMappingCarriesResolvedContextWindow(t *testing.T) {
	ev := event(&pb.Event{Payload: &pb.Event_Usage{Usage: &pb.TokenUsage{
		TotalTokens: 100,
		Detail:      map[string]uint64{"context_tokens": 12345, "context_window": 1000000},
	}}})
	if ev.ContextTokens != 12345 || ev.ContextWindow != 1000000 {
		t.Fatalf("usage = %+v", ev)
	}
	ended := event(&pb.Event{Payload: &pb.Event_TurnEnded{TurnEnded: &pb.TurnEnded{
		StopReason: "completed",
		Usage:      &pb.TokenUsage{TotalTokens: 100, Detail: map[string]uint64{"context_window": 1000000}},
	}}})
	if ended.ContextWindow != 1000000 {
		t.Fatalf("turn_ended = %+v", ended)
	}
}

func TestMarkerRoundTrip(t *testing.T) {
	work := t.TempDir()
	if CanResume(work) {
		t.Fatal("a fresh case must not claim a session")
	}
	if err := writeMarker(work, marker{URL: "http://h", Agent: "a", Session: "s", Turn: "t"}); err != nil {
		t.Fatal(err)
	}
	m, ok := readMarker(work)
	if !ok || m.URL != "http://h" || m.Session != "s" {
		t.Fatalf("marker = %+v ok=%v", m, ok)
	}
	if !CanResume(work) {
		t.Fatal("CanResume = false after writing the marker")
	}
}

func TestPurposeRunClosesItsSession(t *testing.T) {
	work := t.TempDir()
	h := &fakeHost{sessions: map[string]bool{}, hostDir: filepath.Dir(work)}
	ex, done := newFake(t, h)
	defer done()

	if _, err := ex.Run(context.Background(), executor.Request{
		Prompt: "write the report", WorkDir: work, Purpose: "report",
	}, func(executor.Event) {}); err != nil {
		t.Fatal(err)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closes != 1 {
		t.Fatalf("closes = %d, want the one-shot session closed", h.closes)
	}
}

func TestCommanderRunKeepsItsSessionForTheNextRound(t *testing.T) {
	work := t.TempDir()
	h := &fakeHost{sessions: map[string]bool{}, hostDir: filepath.Dir(work)}
	ex, done := newFake(t, h)
	defer done()

	if _, err := ex.Run(context.Background(), executor.Request{
		Prompt: "round one", WorkDir: work, Purpose: "commander",
	}, func(executor.Event) {}); err != nil {
		t.Fatal(err)
	}
	h.mu.Lock()
	closes := h.closes
	h.mu.Unlock()
	if closes != 0 {
		t.Fatalf("commander session closed after the round: %d", closes)
	}
	if !CanResume(work) {
		t.Fatal("commander round left no resume marker for the next round")
	}
}

func TestEventMappingCarriesUsageBreakdown(t *testing.T) {
	ev := event(&pb.Event{Payload: &pb.Event_TurnEnded{TurnEnded: &pb.TurnEnded{
		StopReason: "completed",
		Usage: &pb.TokenUsage{
			InputTokens: 100, OutputTokens: 20, TotalTokens: 120,
			Detail: map[string]uint64{"cache_read": 40, "cache_write": 5, "requests": 2},
		},
	}}})
	if ev.InputTokens != 100 || ev.OutputTokens != 20 || ev.CachedInputTokens != 40 ||
		ev.CacheWriteTokens != 5 || ev.UsageRequests != 2 || ev.UsageMissing != 0 {
		t.Fatalf("usage event = %+v", ev)
	}
	res := executor.Result{}
	absorb(&res, ev)
	if !res.UsageKnown || res.InputTokens != 100 || res.OutputTokens != 20 ||
		res.CachedInputTokens != 40 || res.UsageRequests != 2 {
		t.Fatalf("absorbed = %+v", res)
	}
	missing := event(&pb.Event{Payload: &pb.Event_TurnEnded{TurnEnded: &pb.TurnEnded{
		StopReason: "completed",
		Usage:      &pb.TokenUsage{Detail: map[string]uint64{"requests": 2, "usage_missing": 2}},
	}}})
	absorb(&res, missing)
	if res.UsageKnown {
		t.Fatalf("all-missing usage marked known: %+v", res)
	}
}

func TestTurnEndedTotalsWithoutRequestCountersStayKnown(t *testing.T) {
	res := executor.Result{}
	absorb(&res, event(&pb.Event{Payload: &pb.Event_Usage{Usage: &pb.TokenUsage{
		InputTokens: 100, OutputTokens: 20, TotalTokens: 120,
		Detail: map[string]uint64{"requests": 1, "cache_read": 40},
	}}}))
	absorb(&res, event(&pb.Event{Payload: &pb.Event_TurnEnded{TurnEnded: &pb.TurnEnded{
		StopReason: "completed",
		Usage: &pb.TokenUsage{
			InputTokens: 1600, OutputTokens: 300, TotalTokens: 1900,
			Detail: map[string]uint64{"cache_read": 1500, "cache_write": 0},
		},
	}}}))
	if !res.UsageKnown || res.Tokens != 1900 || res.InputTokens != 1600 || res.OutputTokens != 300 {
		t.Fatalf("absorbed = %+v", res)
	}
	if res.UsageRequests != 1 {
		t.Fatalf("requests = %d, want the per-call count", res.UsageRequests)
	}
}

func TestTurnEndedTotalsAloneAreKnown(t *testing.T) {
	res := executor.Result{}
	absorb(&res, event(&pb.Event{Payload: &pb.Event_TurnEnded{TurnEnded: &pb.TurnEnded{
		StopReason: "completed",
		Usage:      &pb.TokenUsage{InputTokens: 10, OutputTokens: 2, TotalTokens: 12},
	}}}))
	if !res.UsageKnown || res.Tokens != 12 {
		t.Fatalf("absorbed = %+v", res)
	}
}

func TestTurnEndedWithoutUsageStaysUnknown(t *testing.T) {
	res := executor.Result{}
	absorb(&res, event(&pb.Event{Payload: &pb.Event_TurnEnded{TurnEnded: &pb.TurnEnded{
		StopReason: "completed",
		Usage:      &pb.TokenUsage{Detail: map[string]uint64{"context_tokens": 100}},
	}}}))
	if res.UsageKnown {
		t.Fatalf("no usage marked known: %+v", res)
	}
}

func TestEventMappingPartialUsageIsKnownWithMissingCount(t *testing.T) {
	ev := event(&pb.Event{Payload: &pb.Event_TurnEnded{TurnEnded: &pb.TurnEnded{
		StopReason: "completed",
		Usage: &pb.TokenUsage{
			InputTokens: 10, OutputTokens: 2, TotalTokens: 12,
			Detail: map[string]uint64{"requests": 3, "usage_missing": 1},
		},
	}}})
	res := executor.Result{}
	absorb(&res, ev)
	if !res.UsageKnown || res.UsageMissing != 1 || res.UsageRequests != 3 {
		t.Fatalf("partial usage = %+v", res)
	}
}

func TestToolCallRawCarriesPlainArguments(t *testing.T) {
	ev := event(&pb.Event{Payload: &pb.Event_ToolCall{ToolCall: &pb.ToolCall{
		Id: "call-9", Name: "bash", Kind: "bash",
		Arguments: &pb.EncodedValue{Data: []byte(`{"command":"id"}`), MediaType: "application/json"},
	}}})
	if ev.Kind != executor.KindToolCall {
		t.Fatalf("kind = %q", ev.Kind)
	}
	var outer struct {
		ToolCall struct {
			Arguments string `json:"arguments"`
		} `json:"tool_call"`
	}
	if err := json.Unmarshal(ev.Raw, &outer); err != nil {
		t.Fatalf("raw is not valid JSON: %v\n%s", err, ev.Raw)
	}
	if outer.ToolCall.Arguments != `{"command":"id"}` {
		t.Fatalf("arguments = %q, want the original text", outer.ToolCall.Arguments)
	}
}
