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
	"github.com/kksty/saker/internal/model"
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

	delivered, ok := p.Store.MessageByID(msg.ID)
	if !ok {
		t.Fatal("message row missing")
	}
	if delivered.Status != model.MessageAccepted && delivered.Status != model.MessageConfirmed {
		t.Fatalf("message status = %s", delivered.Status)
	}
	if delivered.DeliveryPath != "prompt" || delivered.DeliveredRunID != runID {
		t.Fatalf("consumption record = path %q run %q, want prompt/%s", delivered.DeliveryPath, delivered.DeliveredRunID, runID)
	}
	var rounds int
	for _, d := range delivered.Deliveries {
		if d.RunID == runID {
			rounds++
		}
	}
	if rounds != 1 {
		t.Fatalf("delivery rounds for the run = %d, want 1: %+v", rounds, delivered.Deliveries)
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
