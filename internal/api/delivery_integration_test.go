package api

// Explicit-start consumption acceptance (docs/02, "两处启动提示词拼接").
//
// A message queued before a run is claimed once, carried by that run's prompt,
// and recorded against the same enrolled run (delivery path "prompt", one
// delivery round, DeliveredRunID). The real harness proves the model actually
// received the text; a failing executor proves an unconfirmed claim is requeued
// instead of being lost.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kksty/saker/internal/aopexec"
	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/executor"
	"github.com/kksty/saker/internal/host"
	"github.com/kksty/saker/internal/ioa"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/project"
	"github.com/kksty/saker/internal/skills"
)

type deliveryGateway struct {
	mu      sync.Mutex
	prompts []string
}

func (g *deliveryGateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	var req struct {
		Stream   bool              `json:"stream"`
		Messages []json.RawMessage `json:"messages"`
	}
	_ = json.Unmarshal(raw, &req)
	last := ""
	for _, message := range req.Messages {
		var m struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		}
		if json.Unmarshal(message, &m) != nil {
			continue
		}
		text := ""
		var s string
		if json.Unmarshal(m.Content, &s) == nil {
			text = s
		} else {
			var parts []struct {
				Text string `json:"text"`
			}
			if json.Unmarshal(m.Content, &parts) == nil {
				for _, part := range parts {
					text += part.Text
				}
			}
		}
		if m.Role == "user" && strings.TrimSpace(text) != "" {
			last = text
		}
	}
	if last != "" {
		g.mu.Lock()
		g.prompts = append(g.prompts, last)
		g.mu.Unlock()
	}
	handoffHarnessWriteText(w, req.Stream, "done")
}

func (g *deliveryGateway) snapshot() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]string(nil), g.prompts...)
}

func TestHarnessExplicitStartCarriesQueuedMessage(t *testing.T) {
	bin := os.Getenv("SAKER_HARNESS_BIN")
	if bin == "" {
		bin = os.Getenv("SAKER_AISCAN_BIN")
	}
	scan := os.Getenv("SAKER_SCAN_BIN")
	if bin == "" || scan == "" {
		t.Skip("set SAKER_HARNESS_BIN and SAKER_SCAN_BIN for explicit-start consumption")
	}

	s, p := newBindingServer(t)
	gateway := &deliveryGateway{}
	modelSrv := httptest.NewServer(gateway)
	defer modelSrv.Close()

	dir := filepath.Dir(s.DataDir)
	if _, err := skills.Install(skills.Commander, filepath.Join(dir, ".cyber", "skills")); err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(dir, "fixture.yaml")
	body := fmt.Sprintf("llm:\n  active_profile: fixture\n  providers:\n    - id: fixture\n      provider: openai\n      base_url: %s/v1\n      api_key: fixture-key\n      model: fixture-model\n", modelSrv.URL)
	if err := os.WriteFile(config, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Second)
	defer cancel()
	h, err := host.Start(ctx, host.Config{
		Bin: bin, NodeBin: scan, Dir: dir, Args: []string{"--config", config},
		DropEnvPrefixes: []string{"CYBER_", "SAKER_CONSOLE_TOKEN", "SAKER_AGENT_TOKEN"},
		ReadyTimeout:    45 * time.Second, RequireProvider: true, Logf: t.Logf,
	})
	if err != nil {
		t.Fatalf("start real harness: %v", err)
	}
	defer h.Stop()
	s.Exec = &aopexec.Executor{BaseURL: h.Endpoint(), Token: h.Token(), Agent: h.Agent()}
	s.LocalNode, s.LocalHostStatus = "local", h.Status

	in, err := p.Store.CreateIntent(model.Intent{Title: "显式启动投递"})
	if err != nil {
		t.Fatal(err)
	}
	const marker = "PRIOR-QUEUED-MESSAGE-7f3a"
	msg, _, err := p.Store.AddMessage(model.Message{
		FromParticipantID: "operator",
		ToParticipantID:   collab.ParticipantID(in.ID),
		Text:              marker,
	})
	if err != nil {
		t.Fatal(err)
	}
	// A reply with a fact reference rides the same prompt: the addressing and
	// citation metadata must survive the startup injection, not only the body.
	fact, err := p.Store.AddFact(model.Fact{IntentID: in.ID, Kind: "note", Title: "被引用的事实"})
	if err != nil {
		t.Fatal(err)
	}
	const replyMarker = "SECOND-QUEUED-REPLY"
	reply, _, err := p.Store.AddMessage(model.Message{
		FromParticipantID: "operator",
		ToParticipantID:   collab.ParticipantID(in.ID),
		Text:              replyMarker,
		InReplyTo:         msg.ID,
		FactRefs:          []string{fact.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	runID, err := s.StartRun(in.ID)
	if err != nil {
		t.Fatalf("start run: %v", err)
	}
	waitRun(t, p, runID)

	var seen string
	for _, prompt := range gateway.snapshot() {
		if strings.Contains(prompt, marker) {
			seen = prompt
		}
	}
	if seen == "" {
		t.Fatalf("fake model never received the queued message; prompts=%v", gateway.snapshot())
	}
	if !strings.Contains(seen, "message_id="+msg.ID) {
		t.Fatalf("prompt carried the text without the message identity")
	}
	if !strings.Contains(seen, replyMarker) || !strings.Contains(seen, "in_reply_to="+msg.ID) || !strings.Contains(seen, "facts="+fact.ID) {
		t.Fatalf("reply/fact metadata was lost from the startup prompt")
	}

	for _, want := range []model.Message{msg, reply} {
		delivered, ok := p.Store.MessageByID(want.ID)
		if !ok {
			t.Fatalf("message %s missing", want.ID)
		}
		if delivered.Status != model.MessageAccepted && delivered.Status != model.MessageConfirmed {
			t.Fatalf("message %s status = %s", want.ID, delivered.Status)
		}
		if delivered.DeliveryPath != "prompt" || delivered.DeliveredRunID != runID {
			t.Fatalf("consumption record %s = path %q run %q, want prompt/%s", want.ID, delivered.DeliveryPath, delivered.DeliveredRunID, runID)
		}
		var rounds int
		for _, d := range delivered.Deliveries {
			if d.RunID == runID {
				rounds++
			}
		}
		if rounds != 1 {
			t.Fatalf("delivery rounds for %s = %d, want 1: %+v", want.ID, rounds, delivered.Deliveries)
		}
	}
}

// failingExec dies before any model event: the prompt claimed the message but
// the run never consumed it, so the finish path must put it back on the queue.
type failingExec struct{}

func (failingExec) Name() string { return "failing" }
func (failingExec) Run(context.Context, executor.Request, func(executor.Event)) (executor.Result, error) {
	return executor.Result{ExitCode: -1}, errors.New("boom before any model call")
}
func (failingExec) CanResume(string, string) bool { return false }

func TestFailedRunRequeuesPromptClaimedMessage(t *testing.T) {
	s, p := newBindingServer(t)
	s.Exec = failingExec{}
	in, err := p.Store.CreateIntent(model.Intent{Title: "失败重投"})
	if err != nil {
		t.Fatal(err)
	}
	msg, _, err := p.Store.AddMessage(model.Message{
		FromParticipantID: "operator",
		ToParticipantID:   collab.ParticipantID(in.ID),
		Text:              "must survive the failed run",
	})
	if err != nil {
		t.Fatal(err)
	}
	runID, err := s.StartRun(in.ID)
	if err != nil {
		t.Fatal(err)
	}
	waitRun(t, p, runID)

	after, ok := p.Store.MessageByID(msg.ID)
	if !ok {
		t.Fatal("message missing")
	}
	if after.Status != model.MessageQueued {
		t.Fatalf("claimed message was not requeued after the failed run: %+v", after)
	}
	if after.Redeliveries == 0 {
		t.Fatalf("requeue was not recorded: %+v", after)
	}
	if after.DeliveredRunID == runID && after.DeliveryPath == "prompt" && after.Status != model.MessageQueued {
		t.Fatalf("failed run kept the claim: %+v", after)
	}
}

// A message sent to a live run must reach the model through the real IOA path,
// and the message row must record that transport (path=ioa) and the same run.
// The scripted model blocks in a tool call so the delivery lands mid-turn.
func TestHarnessLiveMessageDelivered(t *testing.T) {
	bin := os.Getenv("SAKER_HARNESS_BIN")
	if bin == "" {
		bin = os.Getenv("SAKER_AISCAN_BIN")
	}
	scan := os.Getenv("SAKER_SCAN_BIN")
	if bin == "" || scan == "" {
		t.Skip("set SAKER_HARNESS_BIN and SAKER_SCAN_BIN for live IOA delivery")
	}

	s, p := newBindingServer(t)
	toolSent := make(chan struct{})
	var once sync.Once
	var mu sync.Mutex
	var requests []string
	toolCallIssued := false
	modelSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var req struct {
			Stream   bool              `json:"stream"`
			Messages []json.RawMessage `json:"messages"`
		}
		_ = json.Unmarshal(raw, &req)
		text := ""
		for _, message := range req.Messages {
			var m struct {
				Role    string          `json:"role"`
				Content json.RawMessage `json:"content"`
			}
			if json.Unmarshal(message, &m) != nil {
				continue
			}
			var s string
			if json.Unmarshal(m.Content, &s) == nil {
				text += s
				continue
			}
			var parts []struct {
				Text string `json:"text"`
			}
			if json.Unmarshal(m.Content, &parts) == nil {
				for _, part := range parts {
					text += part.Text
				}
			}
		}
		mu.Lock()
		requests = append(requests, text)
		mu.Unlock()
		if !strings.Contains(text, "LIVE-IOA-RUN") {
			handoffHarnessWriteText(w, req.Stream, "ok")
			return
		}
		mu.Lock()
		issued := toolCallIssued
		toolCallIssued = true
		mu.Unlock()
		if !issued {
			once.Do(func() { close(toolSent) })
			handoffHarnessWriteToolCall(w, req.Stream, "call_live_sleep", "bash", `{"command":"sleep 3"}`)
			return
		}
		handoffHarnessWriteText(w, req.Stream, "done")
	}))
	defer modelSrv.Close()

	dir := filepath.Dir(s.DataDir)
	if _, err := skills.Install(skills.Commander, filepath.Join(dir, ".cyber", "skills")); err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(dir, "fixture.yaml")
	body := fmt.Sprintf("llm:\n  active_profile: fixture\n  providers:\n    - id: fixture\n      provider: openai\n      base_url: %s/v1\n      api_key: fixture-key\n      model: fixture-model\n", modelSrv.URL)
	if err := os.WriteFile(config, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Second)
	defer cancel()
	h, err := host.Start(ctx, host.Config{
		Bin: bin, NodeBin: scan, Dir: dir, Args: []string{"--config", config},
		DropEnvPrefixes: []string{"CYBER_", "SAKER_CONSOLE_TOKEN", "SAKER_AGENT_TOKEN"},
		ReadyTimeout:    45 * time.Second, RequireProvider: true, Logf: t.Logf,
	})
	if err != nil {
		t.Fatalf("start real harness: %v", err)
	}
	defer h.Stop()
	s.Exec = &aopexec.Executor{BaseURL: h.Endpoint(), Token: h.Token(), Agent: h.Agent()}
	s.LocalNode, s.LocalHostStatus = "local", h.Status
	client := ioa.New(h.Endpoint(), h.Token(), h.Agent())
	s.Say = func(ctx context.Context, _ model.Intent, sess aopexec.SessionInfo, text string, interrupt bool) (string, error) {
		return client.SendEvent(ctx, sess.Session, text, interrupt, "")
	}
	s.SayEvent = func(ctx context.Context, _ model.Intent, sess aopexec.SessionInfo, text string, interrupt bool, eventID string) (string, error) {
		return client.SendEvent(ctx, sess.Session, text, interrupt, eventID)
	}

	in, err := p.Store.CreateIntent(model.Intent{Title: "LIVE-IOA-RUN"})
	if err != nil {
		t.Fatal(err)
	}
	runID, err := s.StartRun(in.ID)
	if err != nil {
		t.Fatalf("start run: %v", err)
	}
	select {
	case <-toolSent:
	case <-time.After(20 * time.Second):
		t.Fatal("model never issued the blocking tool call")
	}
	time.Sleep(300 * time.Millisecond)
	const marker = "LIVE-IOA-MESSAGE-51c2"
	msg, _, err := p.Store.AddMessage(model.Message{
		FromParticipantID: "operator",
		ToParticipantID:   collab.ParticipantID(in.ID),
		Text:              marker,
	})
	if err != nil {
		t.Fatal(err)
	}
	target, _ := p.Store.GetIntent(in.ID)
	delivered := s.deliverMessage(ctx, target, msg)
	if delivered.Status == model.MessageQueued {
		t.Fatalf("live delivery stayed queued: %+v", delivered)
	}
	waitRunLong(t, p, runID, 30*time.Second)

	mu.Lock()
	saw := false
	for _, text := range requests {
		if strings.Contains(text, marker) && strings.Contains(text, "message_id="+msg.ID) {
			saw = true
		}
	}
	mu.Unlock()
	if !saw {
		t.Fatalf("model request never carried the live message")
	}
	row, ok := p.Store.MessageByID(msg.ID)
	if !ok || row.DeliveryPath != "ioa" || row.DeliveredRunID != runID {
		t.Fatalf("live delivery record = %+v", row)
	}
	logPath := filepath.Join(s.DataDir, "runs", runID+".jsonl")
	if raw, err := os.ReadFile(logPath); err == nil {
		if !strings.Contains(string(raw), `"kind":"collab_message"`) || !strings.Contains(string(raw), `"direction":"in"`) {
			t.Fatalf("live delivery was not journaled")
		}
	}
}

func waitRunLong(t *testing.T, p *project.Project, runID string, d time.Duration) {
	t.Helper()
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		if r, ok := p.Store.GetRun(runID); ok && r.Status != model.RunRunning {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("run did not settle")
}
