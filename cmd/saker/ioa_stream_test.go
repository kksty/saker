package main

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/api"
	"github.com/kksty/saker/internal/ioa"
	"github.com/kksty/saker/internal/project"
)

// Empty history must connect immediately. A durable message then arrives over
// the same connection and reconnecting recovers it without another delivery.
func TestProjectIOAStream(t *testing.T) {
	root := t.TempDir()
	mgr, err := project.Open(filepath.Join(root, "projects"))
	if err != nil {
		t.Fatal(err)
	}
	p, err := mgr.Create("stream fixture", "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Store.Close() })
	dir := filepath.Join(root, "ioa")
	observer, err := ioa.NewObserver(ioa.New("http://127.0.0.1:1", "", "local"), dir)
	if err != nil {
		t.Fatal(err)
	}
	k := &kit{proj: p, srv: api.New(p.Store, nil, root, p.CaseDir)}
	hubContext, stopHub := context.WithCancel(context.Background())
	defer stopHub()
	h := &hub{ctx: hubContext, cfg: hubConfig{IOA: observer}, kits: map[string]*kit{p.ID: k}}
	server := httptest.NewServer(http.HandlerFunc(h.serveProject))
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	connect := func() (*http.Response, *bufio.Scanner) {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+"/p/"+p.ID+"/api/ioa/stream", nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := server.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "text/event-stream" {
			resp.Body.Close()
			t.Fatalf("stream response: %s, headers %v", resp.Status, resp.Header)
		}
		return resp, bufio.NewScanner(resp.Body)
	}
	read := func(scanner *bufio.Scanner) []projectedMessage {
		t.Helper()
		var snapshot ioaConversation
		for scanner.Scan() {
			if data, ok := strings.CutPrefix(scanner.Text(), "data: "); ok {
				if err := json.Unmarshal([]byte(data), &snapshot); err != nil {
					t.Fatal(err)
				}
				return snapshot.Messages
			}
		}
		t.Fatalf("missing snapshot: %v", scanner.Err())
		return nil
	}
	res, scanner := connect()
	defer res.Body.Close()
	if initial := read(scanner); len(initial) != 0 {
		t.Fatalf("expected empty snapshot, got %+v", initial)
	}
	appendRecord := func(id, projectID string) ioa.Record {
		t.Helper()
		record := ioa.Record{
			IOAMessageID: id,
			Envelope: &ioa.Envelope{
				Version: 1, Event: ioa.EventMessage,
				Target: ioa.Address{SessionID: commanderSentinel(projectID)},
			},
			Content: map[string]any{"text": "第一行\n第二行"},
		}
		f, err := os.OpenFile(filepath.Join(dir, "events.jsonl"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
		if err != nil {
			t.Fatal(err)
		}
		err = json.NewEncoder(f).Encode(record)
		if closeErr := f.Close(); err != nil || closeErr != nil {
			t.Fatalf("record append: %v / %v", err, closeErr)
		}
		return record
	}
	appendRecord("foreign", "other-project")
	record := appendRecord("local", p.ID)
	if err := h.onNativeIOA(record); err != nil {
		t.Fatal(err)
	}
	check := func(messages []projectedMessage) {
		t.Helper()
		if len(messages) != 1 || messages[0].IOAMessageID != "local" || messages[0].Text != "第一行\n第二行" {
			t.Fatalf("unexpected conversation: %+v", messages)
		}
	}
	check(read(scanner))
	res.Body.Close()
	reconnected, next := connect()
	defer reconnected.Body.Close()
	check(read(next))
	stopHub()
	// An open browser stream must end during graceful console shutdown.
	for next.Scan() {
	}
	if err := next.Err(); err != nil {
		t.Fatalf("stream did not close cleanly at shutdown: %v", err)
	}
}

// The observer wakes the stream once per ingested page. In a burst those
// wakeups used to serialize the whole projection per page (100 messages: 22
// frames × ~360 KiB in the isolated stress sample). The quiet window folds them
// into one frame; a later wakeup after the quiet window is not swallowed.
func TestIOAStreamCoalescesABurstIntoOneWakeup(t *testing.T) {
	signal := &ioaChangeSignal{}
	done := make(chan bool, 1)
	window := 80 * time.Millisecond
	go func() { done <- waitForChangeQuiet(context.Background(), signal, nil, window) }()
	time.Sleep(10 * time.Millisecond) // let the waiter arm its watch
	start := time.Now()
	for i := 0; i < 5; i++ {
		signal.notify()
		time.Sleep(10 * time.Millisecond)
	}
	select {
	case ok := <-done:
		if !ok {
			t.Fatal("waitForChangeQuiet stopped without a stop signal")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("waitForChangeQuiet did not return after the burst ended")
	}
	elapsed := time.Since(start)
	if elapsed < window {
		t.Fatalf("returned after %s, before the quiet window %s", elapsed, window)
	}
	// A wakeup after the window must be delivered to the next watcher.
	next := signal.watch()
	signal.notify()
	select {
	case <-next:
	case <-time.After(time.Second):
		t.Fatal("a wakeup after the quiet window was swallowed")
	}
}

func TestIOAStreamCoalesceStopsOnCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan bool, 1)
	go func() { done <- waitForChangeQuiet(ctx, &ioaChangeSignal{}, nil, time.Minute) }()
	cancel()
	select {
	case ok := <-done:
		if ok {
			t.Fatal("cancelled wait returned true")
		}
	case <-time.After(time.Second):
		t.Fatal("cancelled wait did not return")
	}
}
