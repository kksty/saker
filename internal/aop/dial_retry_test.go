package aop

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	pb "github.com/kksty/saker/internal/aop/pb"
	"github.com/kksty/saker/internal/connectretry"
	"github.com/kksty/saker/internal/ws"
	"google.golang.org/protobuf/types/known/anypb"
)

func TestDialRecoversAfterTransientConnectTimeouts(t *testing.T) {
	hub := startTestHub(t, func(*testHub, *ws.Conn, *pb.Envelope, *anypb.Any) {})
	defer hub.server.Close()
	defer setDialScheduleForTest([]time.Duration{time.Millisecond, time.Millisecond}, 2*time.Second)()

	var attempts int32
	defer setDialWSForTest(func(ctx context.Context, url string, header http.Header) (*ws.Conn, error) {
		if n := atomic.AddInt32(&attempts, 1); n <= 2 {
			return nil, connectTimeout(int(n))
		}
		return ws.Dial(ctx, url, header)
	})()

	c := New(hub.server.URL, "testkey")
	conn, err := c.Dial(context.Background())
	if err != nil {
		t.Fatalf("two connect timeouts were not recovered: %v", err)
	}
	defer conn.Close()
	if got := atomic.LoadInt32(&attempts); got != 3 {
		t.Fatalf("dial attempts = %d, want 3 (two retries after two timeouts)", got)
	}
}

func TestDialGivesUpAfterTheBoundedSchedule(t *testing.T) {
	defer setDialScheduleForTest(
		[]time.Duration{time.Millisecond, time.Millisecond, time.Millisecond, time.Millisecond},
		2*time.Second)()

	var attempts int32
	defer setDialWSForTest(func(context.Context, string, http.Header) (*ws.Conn, error) {
		return nil, connectTimeout(int(atomic.AddInt32(&attempts, 1)))
	})()

	c := New("http://127.0.0.1:18799", "")
	_, err := c.Dial(context.Background())
	if err == nil {
		t.Fatal("a port that never answered was reported as connected")
	}
	if got := atomic.LoadInt32(&attempts); got != 5 {
		t.Fatalf("dial attempts = %d, want 5 (first connect + 4 retries)", got)
	}
	for _, want := range []string{"共 5 次尝试", "退避 1ms/1ms/1ms/1ms", "第 1 次", "第 5 次"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error %q lost %q", err.Error(), want)
		}
	}
}

func TestDialStopsAtTheRetryWindow(t *testing.T) {
	defer setDialScheduleForTest([]time.Duration{time.Hour}, 50*time.Millisecond)()

	var attempts int32
	defer setDialWSForTest(func(context.Context, string, http.Header) (*ws.Conn, error) {
		return nil, connectTimeout(int(atomic.AddInt32(&attempts, 1)))
	})()

	start := time.Now()
	_, err := New("http://127.0.0.1:18799", "").Dial(context.Background())
	elapsed := time.Since(start)
	if err == nil {
		t.Fatal("a dead port was reported as connected")
	}
	if got := atomic.LoadInt32(&attempts); got != 2 {
		t.Fatalf("dial attempts = %d, want 2 (the 1h backoff was clipped to the 50ms window)", got)
	}
	if elapsed > 2*time.Second {
		t.Fatalf("Dial spent %s, want the window as the ceiling", elapsed)
	}
	if !strings.Contains(err.Error(), "整段上限 50ms") {
		t.Fatalf("error does not state the ceiling: %v", err)
	}
}

func TestDialDoesNotRetryARefusedConnect(t *testing.T) {
	var attempts int32
	defer setDialWSForTest(func(context.Context, string, http.Header) (*ws.Conn, error) {
		atomic.AddInt32(&attempts, 1)
		return nil, errors.New("dial tcp 127.0.0.1:18799: connectex: 由于目标计算机积极拒绝，无法连接")
	})()

	_, err := New("http://127.0.0.1:18799", "").Dial(context.Background())
	if err == nil {
		t.Fatal("a refused connect was reported as connected")
	}
	if got := atomic.LoadInt32(&attempts); got != 1 {
		t.Fatalf("dial attempts = %d, want 1 (a refusal is final)", got)
	}
	if !strings.Contains(err.Error(), "未重试（不是连接超时）") {
		t.Fatalf("error does not say why it did not retry: %v", err)
	}
}

func TestDialStopsWhenARefusalFollowsATimeout(t *testing.T) {
	defer setDialScheduleForTest([]time.Duration{time.Millisecond, time.Millisecond}, 2*time.Second)()

	var attempts int32
	defer setDialWSForTest(func(context.Context, string, http.Header) (*ws.Conn, error) {
		if n := atomic.AddInt32(&attempts, 1); n == 1 {
			return nil, connectTimeout(1)
		}
		return nil, errors.New("dial tcp 127.0.0.1:18799: connectex: 由于目标计算机积极拒绝，无法连接")
	})()

	_, err := New("http://127.0.0.1:18799", "").Dial(context.Background())
	if err == nil {
		t.Fatal("a refused connect was reported as connected")
	}
	if got := atomic.LoadInt32(&attempts); got != 2 {
		t.Fatalf("dial attempts = %d, want 2 (a refusal after a timeout stops the loop)", got)
	}
	if !strings.Contains(err.Error(), "第 2 次不是超时，立即停止") {
		t.Fatalf("error does not record the early stop: %v", err)
	}
}

func TestDialDoesNotRetryAfterTheCallerCancels(t *testing.T) {
	defer setDialScheduleForTest([]time.Duration{time.Millisecond, time.Millisecond}, time.Second)()

	var attempts int32
	defer setDialWSForTest(func(context.Context, string, http.Header) (*ws.Conn, error) {
		atomic.AddInt32(&attempts, 1)
		return nil, connectTimeout(1)
	})()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := New("http://127.0.0.1:18799", "").Dial(ctx)
	if err == nil {
		t.Fatal("a cancelled dial was reported as connected")
	}
	if got := atomic.LoadInt32(&attempts); got != 1 {
		t.Fatalf("dial attempts = %d, want 1 (a cancelled caller is not retried)", got)
	}
	if !strings.Contains(err.Error(), "未重试（context canceled）") {
		t.Fatalf("error does not record the cancellation: %v", err)
	}
}

func TestDialStopsWhenCancelledDuringTheBackoff(t *testing.T) {
	defer setDialScheduleForTest([]time.Duration{300 * time.Millisecond}, time.Minute)()

	var attempts int32
	defer setDialWSForTest(func(context.Context, string, http.Header) (*ws.Conn, error) {
		atomic.AddInt32(&attempts, 1)
		return nil, connectTimeout(1)
	})()

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(20 * time.Millisecond)
		cancel()
	}()
	start := time.Now()
	_, err := New("http://127.0.0.1:18799", "").Dial(ctx)
	elapsed := time.Since(start)
	if err == nil {
		t.Fatal("a cancelled dial was reported as connected")
	}
	if got := atomic.LoadInt32(&attempts); got != 1 {
		t.Fatalf("dial attempts = %d, want 1 (no attempt after cancellation)", got)
	}
	if elapsed > 2*time.Second {
		t.Fatalf("Dial spent %s after cancellation, want the backoff to be abandoned", elapsed)
	}
	if !strings.Contains(err.Error(), "调用方取消") {
		t.Fatalf("error does not record the cancellation: %v", err)
	}
}

func TestDialDoesNotRetryASuccessfulConnect(t *testing.T) {
	hub := startTestHub(t, func(*testHub, *ws.Conn, *pb.Envelope, *anypb.Any) {})
	defer hub.server.Close()

	var attempts int32
	defer setDialWSForTest(func(ctx context.Context, url string, header http.Header) (*ws.Conn, error) {
		atomic.AddInt32(&attempts, 1)
		return ws.Dial(ctx, url, header)
	})()

	c := New(hub.server.URL, "testkey")
	conn, err := c.Dial(context.Background())
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()
	if got := atomic.LoadInt32(&attempts); got != 1 {
		t.Fatalf("dial attempts = %d, want 1 (no retry on success)", got)
	}
}

func TestDialRetryBudgetIsTheAgreedOne(t *testing.T) {
	want := []time.Duration{300 * time.Millisecond, time.Second, 2 * time.Second, 4 * time.Second}
	if !slices.Equal(connectretry.Delays, want) {
		t.Fatalf("shared retry schedule = %v, want %v", connectretry.Delays, want)
	}
	if connectretry.Window != 8*time.Second {
		t.Fatalf("shared retry window = %s, want 8s", connectretry.Window)
	}
	if !slices.Equal(connectRetryDelays, want) {
		t.Fatalf("client schedule = %v, want the shared %v", connectRetryDelays, want)
	}
	if connectRetryWindow != 8*time.Second {
		t.Fatalf("client retry window = %s, want 8s", connectRetryWindow)
	}
}

func connectTimeout(attempt int) error {
	return fmt.Errorf("dial tcp 127.0.0.1:18799: connectex: 由于连接方在一段时间后没有正确答复或连接的主机没有反应: %w（第 %d 次）", os.ErrDeadlineExceeded, attempt)
}

func windowsSYNTimeout() error {
	return &net.OpError{Op: "dial", Net: "tcp", Err: &os.SyscallError{Syscall: "connectex", Err: syscall.Errno(10060)}}
}

func TestConnectTimeoutRecognisesTheWindowsSYNTimeout(t *testing.T) {
	syn := windowsSYNTimeout()
	if isTransportTimeout(syn) {
		t.Fatal("test setup: this error is supposed to look like a non-timeout to the net.Error test")
	}
	if !isConnectTimeout(syn) {
		t.Fatalf("a WSAETIMEDOUT connect is not recognised as a timeout: %v", syn)
	}
	refused := &net.OpError{Op: "dial", Net: "tcp", Err: &os.SyscallError{Syscall: "connectex", Err: syscall.Errno(10061)}}
	if isConnectTimeout(refused) {
		t.Fatalf("a refused connect was classified as a timeout: %v", refused)
	}
}

func TestDialRetriesAWindowsSYNTimeout(t *testing.T) {
	defer setDialScheduleForTest([]time.Duration{time.Millisecond, time.Millisecond}, time.Second)()

	var attempts int32
	defer setDialWSForTest(func(context.Context, string, http.Header) (*ws.Conn, error) {
		atomic.AddInt32(&attempts, 1)
		return nil, windowsSYNTimeout()
	})()

	_, err := New("http://127.0.0.1:18799", "").Dial(context.Background())
	if err == nil {
		t.Fatal("a port that never answered was reported as connected")
	}
	if got := atomic.LoadInt32(&attempts); got != 3 {
		t.Fatalf("dial attempts = %d, want 3 (first connect + two retries on a WSAETIMEDOUT)", got)
	}
	if !strings.Contains(err.Error(), "共 3 次尝试") {
		t.Fatalf("error does not record the attempts: %v", err)
	}
}

func setDialScheduleForTest(delays []time.Duration, window time.Duration) func() {
	prevDelays, prevWindow := connectRetryDelays, connectRetryWindow
	connectRetryDelays, connectRetryWindow = delays, window
	return func() { connectRetryDelays, connectRetryWindow = prevDelays, prevWindow }
}

func setDialWSForTest(fn func(context.Context, string, http.Header) (*ws.Conn, error)) func() {
	prev := dialWS
	dialWS = fn
	return func() { dialWS = prev }
}
