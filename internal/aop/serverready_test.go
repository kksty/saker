package aop

import (
	"context"
	"net/http"
	"testing"
	"time"
)

func waitTestServerAnswers(t *testing.T, url string) {
	t.Helper()
	const (
		attemptTimeout = 250 * time.Millisecond
		readyAfter     = 20 * time.Second
	)
	deadline := time.Now().Add(readyAfter)
	for attempt := 1; ; attempt++ {
		ctx, cancel := context.WithTimeout(context.Background(), attemptTimeout)
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			cancel()
			t.Fatalf("readiness request: %v", err)
		}
		resp, err := http.DefaultClient.Do(req)
		cancel()
		if err == nil {
			_ = resp.Body.Close()
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("test server %s did not answer within %v (%d attempts): %v", url, readyAfter, attempt, err)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func dialTestConn(t *testing.T, c *Client) *Conn {
	t.Helper()
	deadline := time.Now().Add(testBudget)
	for attempt := 1; ; attempt++ {
		ctx, cancel := context.WithTimeout(context.Background(), wireAttemptBudget)
		conn, err := c.Dial(ctx)
		cancel()
		if err == nil {
			return conn
		}
		if !isTransportTimeout(err) || time.Now().After(deadline) {
			t.Fatalf("dial attempt %d failed: %v", attempt, err)
		}
		t.Logf("dial attempt %d timed out on the wire, retrying: %v", attempt, err)
	}
}

func openTerminalAttempt(t *testing.T, url, token, nodeID string, cols, rows int) (*Terminal, error) {
	t.Helper()
	deadline := time.Now().Add(testBudget)
	for attempt := 1; ; attempt++ {
		ctx, cancel := context.WithTimeout(context.Background(), wireAttemptBudget)
		term, err := OpenTerminal(ctx, url, token, nodeID, cols, rows)
		cancel()
		if err == nil {
			return term, nil
		}
		if !isTransportTimeout(err) || time.Now().After(deadline) {
			return nil, err
		}
		t.Logf("terminal open attempt %d timed out on the wire, retrying: %v", attempt, err)
	}
}

func openTerminalReady(t *testing.T, url, token, nodeID string, cols, rows int) *Terminal {
	t.Helper()
	term, err := openTerminalAttempt(t, url, token, nodeID, cols, rows)
	if err != nil {
		t.Fatalf("terminal open: %v", err)
	}
	return term
}

const testBudget = 60 * time.Second

const wireAttemptBudget = 10 * time.Second
