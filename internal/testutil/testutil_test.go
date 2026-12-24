package testutil

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

func TestMain(m *testing.M) {
	Install()
	os.Exit(m.Run())
}

func TestRegisteredHostIsServedInProcess(t *testing.T) {
	srv := NewServerFunc(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/x" {
			t.Errorf("path = %q", r.URL.Path)
		}
		w.Header().Set("X-Test", "1")
		_, _ = io.WriteString(w, "ok")
	})
	defer srv.Close()
	res, err := http.Get(srv.URL + "/x")
	if err != nil {
		t.Fatalf("in-process request failed: %v", err)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(res.Body)
	if res.StatusCode != 200 || string(body) != "ok" || res.Header.Get("X-Test") != "1" {
		t.Fatalf("got %d %q %q", res.StatusCode, body, res.Header.Get("X-Test"))
	}
}

func TestUnregisteredHostStillUsesTheRealTransport(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skipf("no loopback listener available: %v", err)
	}
	addr := l.Addr().String()
	l.Close()
	if _, err = http.Get("http://" + addr + "/"); err == nil {
		t.Fatal("request to a closed port succeeded")
	}
}

func TestDialRetryDoesNotRetryARefusal(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skipf("no loopback listener available: %v", err)
	}
	addr := l.Addr().String()
	l.Close()
	before := len(retrySnapshot())
	ReportDialRetries(t)

	client := &http.Client{Transport: http.DefaultTransport.(inProcessTransport).base}
	if _, err = client.Get("http://" + addr + "/"); err == nil {
		t.Fatal("request to a closed port succeeded")
	}
	if events := retrySnapshot()[before:]; len(events) != 0 {
		t.Fatalf("a refused dial was retried %d times: %v", len(events), events)
	}
}

func TestDialRetryWaitsOutATimeout(t *testing.T) {
	left, right := net.Pipe()
	defer right.Close()
	var attempts int
	dial := retryDialContext(func(context.Context, string, string) (net.Conn, error) {
		attempts++
		if attempts < 3 {
			return nil, &net.OpError{Op: "dial", Net: "tcp", Err: dialTimeoutErr{}}
		}
		return left, nil
	}, []time.Duration{time.Millisecond, time.Millisecond}, time.Second)

	before := len(retrySnapshot())
	conn, err := dial(context.Background(), "tcp", "127.0.0.1:1")
	if err != nil {
		t.Fatalf("two connect timeouts were not recovered: %v", err)
	}
	defer conn.Close()
	if attempts != 3 {
		t.Fatalf("dial attempts = %d, want 3 (one first connect + two retries)", attempts)
	}
	if events := retrySnapshot()[before:]; len(events) != 2 {
		t.Fatalf("recorded %d retries, want 2", len(events))
	}
}

func TestDialRetryStopsAtTheWindow(t *testing.T) {
	var attempts int
	dial := retryDialContext(func(context.Context, string, string) (net.Conn, error) {
		attempts++
		return nil, &net.OpError{Op: "dial", Net: "tcp", Err: dialTimeoutErr{}}
	}, []time.Duration{time.Second}, 20*time.Millisecond)

	start := time.Now()
	_, err := dial(context.Background(), "tcp", "127.0.0.1:1")
	elapsed := time.Since(start)
	if err == nil {
		t.Fatal("a port that never answered was reported as connected")
	}
	if attempts != 2 {
		t.Fatalf("dial attempts = %d, want 2 (the 1s wait was clipped to the 20ms window)", attempts)
	}
	if elapsed > time.Second {
		t.Fatalf("dial spent %s, want the window as the ceiling", elapsed)
	}
	if !strings.Contains(err.Error(), "timed out (budget") {
		t.Fatalf("error does not state the budget: %v", err)
	}
}

func TestRetryConnectWalksTheSharedSchedule(t *testing.T) {
	prev := FixtureWindow
	FixtureWindow = 2 * time.Second
	t.Cleanup(func() { FixtureWindow = prev })

	var runs int
	got, err := RetryConnect(t, "fixture", func() (string, error) {
		runs++
		if runs < 4 {
			return "", &net.OpError{Op: "dial", Net: "tcp", Err: dialTimeoutErr{}}
		}
		return "ok", nil
	})
	if err != nil || got != "ok" {
		t.Fatalf("retry = %q, %v after %d runs, want success on the fourth", got, err, runs)
	}
	if runs != 4 {
		t.Fatalf("runs = %d, want 4 (three retries inside the window)", runs)
	}
}

func TestRetryConnectStopsAtTheFixtureWindow(t *testing.T) {
	prev := FixtureWindow
	FixtureWindow = 500 * time.Millisecond
	t.Cleanup(func() { FixtureWindow = prev })

	var runs int
	start := time.Now()
	if _, err := RetryConnect(t, "fixture", func() (string, error) {
		runs++
		return "", &net.OpError{Op: "dial", Net: "tcp", Err: dialTimeoutErr{}}
	}); err == nil {
		t.Fatal("a fixture that never connected reported success")
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("gave up after %s, want the fixture window as the ceiling", elapsed)
	}
	if runs < 2 {
		t.Fatalf("runs = %d, want at least one retry inside the window", runs)
	}
}

type dialTimeoutErr struct{}

func (dialTimeoutErr) Error() string   { return "i/o timeout" }
func (dialTimeoutErr) Timeout() bool   { return true }
func (dialTimeoutErr) Temporary() bool { return true }

func TestSummaryReportsOnlyWhenARetryHappened(t *testing.T) {
	retryMu.Lock()
	saved := retryLog
	retryLog = nil
	retryMu.Unlock()
	t.Cleanup(func() {
		retryMu.Lock()
		retryLog = saved
		retryMu.Unlock()
		log.SetOutput(os.Stderr)
	})

	var buf bytes.Buffer
	log.SetOutput(&buf)
	Summary()
	if buf.Len() != 0 {
		t.Fatalf("summary printed %q with no retries", buf.String())
	}

	noteRetry("fixture", errors.New("timed out"))
	buf.Reset()
	Summary()
	if out := buf.String(); !strings.Contains(out, "1 dial retries in this package") {
		t.Fatalf("summary = %q, want one count line", out)
	}
}

func TestRetryConnectRetriesOnlyDialFailures(t *testing.T) {
	dialErr := &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("timed out")}
	var dials int
	before := RetryCount()
	got, err := RetryConnect(t, "fixture", func() (string, error) {
		dials++
		if dials == 1 {
			return "", dialErr
		}
		return "connected", nil
	})
	if err != nil || got != "connected" || dials != 2 {
		t.Fatalf("connect retry = %q, %v after %d dials, want success on the second", got, err, dials)
	}
	if n := RetryCount() - before; n != 1 {
		t.Fatalf("connect retry counted %d times, want 1", n)
	}

	other := errors.New("handshake rejected")
	dials = 0
	before = RetryCount()
	if _, err = RetryConnect(t, "fixture", func() (string, error) {
		dials++
		return "", other
	}); err == nil || dials != 1 {
		t.Fatalf("a non-dial failure was retried: err=%v dials=%d", err, dials)
	}
	if n := RetryCount() - before; n != 0 {
		t.Fatalf("a non-dial failure was counted as a retry %d times", n)
	}
}

type unreachableError struct{ msg string }

func (e *unreachableError) Error() string { return e.msg }

func TestRetryConnectWhenUsesTheCallersTest(t *testing.T) {
	recognise := func(err error) bool {
		var u *unreachableError
		return errors.As(err, &u)
	}

	var runs int
	before := RetryCount()
	got, err := RetryConnectWhen(t, "bridge", func() (string, error) {
		runs++
		if runs == 1 {
			return "", &unreachableError{msg: "greeting carried a connect failure"}
		}
		return "hello", nil
	}, recognise)
	if err != nil || got != "hello" || runs != 2 {
		t.Fatalf("value-shaped retry = %q, %v after %d runs, want success on the second", got, err, runs)
	}
	if n := RetryCount() - before; n != 1 {
		t.Fatalf("value-shaped retry counted %d times, want 1", n)
	}

	runs = 0
	before = RetryCount()
	if _, err = RetryConnectWhen(t, "bridge", func() (string, error) {
		runs++
		return "", errors.New("handshake rejected")
	}, recognise); err == nil || runs != 1 {
		t.Fatalf("an unrecognised failure was retried: err=%v runs=%d", err, runs)
	}
	if n := RetryCount() - before; n != 0 {
		t.Fatalf("an unrecognised failure was counted as a retry %d times", n)
	}
}
