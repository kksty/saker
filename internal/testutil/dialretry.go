package testutil

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/kksty/saker/internal/connectretry"
)

var (
	retryMu  sync.Mutex
	retryLog []retryEvent
)

type retryEvent struct {
	addr string
	err  error
}

func newRetryDialContext(base func(context.Context, string, string) (net.Conn, error)) func(context.Context, string, string) (net.Conn, error) {
	return retryDialContext(base, connectretry.Delays, connectretry.Window)
}

func retryDialContext(base func(context.Context, string, string) (net.Conn, error), delays []time.Duration, window time.Duration) func(context.Context, string, string) (net.Conn, error) {
	dialer := &net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}
	dial := base
	if dial == nil {
		dial = dialer.DialContext
	}
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		conn, err := dial(ctx, network, addr)
		if err == nil {
			return conn, nil
		}
		if ctx.Err() != nil || !isDialTimeout(err) {
			return nil, err
		}
		deadline := time.Now().Add(window)
		attempts := 1
		for _, delay := range delays {
			remaining := time.Until(deadline)
			if remaining <= 0 {
				break
			}
			wait := delay
			if wait > remaining {
				wait = remaining
			}
			noteRetry(addr, err)
			timer := time.NewTimer(wait)
			select {
			case <-ctx.Done():
				timer.Stop()
				return nil, err
			case <-timer.C:
			}
			conn, err = dial(ctx, network, addr)
			attempts++
			if err == nil {
				return conn, nil
			}
			if ctx.Err() != nil || !isDialTimeout(err) {
				return nil, err
			}
		}
		return nil, fmt.Errorf("dial %s: %d connect attempts timed out (budget %s): %w",
			addr, attempts, budgetLabel(delays, window), err)
	}
}

func isDialTimeout(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, os.ErrDeadlineExceeded) {
		return true
	}
	var netErr net.Error
	return errors.As(err, &netErr) && netErr.Timeout()
}

func budgetLabel(delays []time.Duration, window time.Duration) string {
	out := ""
	for i, d := range delays {
		if i > 0 {
			out += "/"
		}
		out += d.String()
	}
	return out + ", window " + window.String()
}

func ReportDialRetries(t *testing.T) {
	t.Helper()
	start := len(retrySnapshot())
	t.Cleanup(func() {
		events := retrySnapshot()
		if start > len(events) {
			start = len(events)
		}
		for _, e := range events[start:] {
			t.Logf("dial retry: %s: %v", e.addr, e.err)
		}
		if n := len(events) - start; n > 0 {
			t.Logf("dial retries this test: %d (host loopback was not reliable; connection re-established before any request was sent)", n)
		}
	})
}

func noteRetry(what string, err error) {
	retryMu.Lock()
	retryLog = append(retryLog, retryEvent{addr: what, err: err})
	retryMu.Unlock()
	log.Printf("testutil: dial retry %s: %v", what, err)
}

func RetryCount() int {
	retryMu.Lock()
	defer retryMu.Unlock()
	return len(retryLog)
}

func Summary() {
	if n := RetryCount(); n > 0 {
		log.Printf("testutil: %d dial retries in this package (host loopback was not reliable; each retry happened before any request was sent)", n)
	}
}

func retrySnapshot() []retryEvent {
	retryMu.Lock()
	defer retryMu.Unlock()
	out := make([]retryEvent, len(retryLog))
	copy(out, retryLog)
	return out
}

func RetryDial(base func(context.Context, string, string) (net.Conn, error)) func(context.Context, string, string) (net.Conn, error) {
	return newRetryDialContext(base)
}
