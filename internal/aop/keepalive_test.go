package aop

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/anypb"

	pb "github.com/kksty/saker/internal/aop/pb"
	"github.com/kksty/saker/internal/ws"
)

// setKeepaliveForTest shortens the keepalive parameters and returns a restore.
// Production never assigns them.
func setKeepaliveForTest(ping, idle time.Duration) func() {
	prevPing, prevIdle := keepalivePing, keepaliveReadIdle
	keepalivePing, keepaliveReadIdle = ping, idle
	return func() { keepalivePing, keepaliveReadIdle = prevPing, prevIdle }
}

// startSilentHub upgrades and then keeps the socket open while reading nothing:
// no frame, no pong, no close. That is a half-open link from the client's point
// of view — exactly what the keepalive exists to fail.
func startSilentHub(t *testing.T) *httptest.Server {
	t.Helper()
	unblock := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := ws.Upgrade(w, r)
		if err != nil {
			return
		}
		defer conn.Close()
		<-unblock
	}))
	t.Cleanup(func() {
		close(unblock)
		srv.Close()
	})
	return srv
}

// A silent stream must end with the identifiable idle timeout, not hang: this
// is the failure that used to leave a run "running" for its 30m idle timeout
// after the hub died. The run path reads DisconnectClass/DisconnectReason, so
// both must call it a transport failure.
func TestReadIdleTimeoutEndsASilentStream(t *testing.T) {
	defer setKeepaliveForTest(20*time.Millisecond, 100*time.Millisecond)()
	srv := startSilentHub(t)
	waitTestServerAnswers(t, srv.URL)
	conn := dialTestConn(t, New(srv.URL, ""))
	defer conn.Close()

	start := time.Now()
	select {
	case _, ok := <-conn.Events():
		if ok {
			t.Fatal("no event can arrive on a silent stream")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("a silent link left the read blocked: no idle timeout within 2s")
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("the silent link took %s to fail", elapsed)
	}

	err := conn.ReadError()
	var idle *ws.ReadIdleTimeoutError
	if !errors.As(err, &idle) {
		t.Fatalf("reader error = %v, want *ws.ReadIdleTimeoutError", err)
	}
	if got := DisconnectClass(err); got != FailureTransport {
		t.Fatalf("DisconnectClass = %q, want the transport class", got)
	}
	if reason := DisconnectReason(err); !strings.Contains(reason, "传输错误") {
		t.Fatalf("DisconnectReason lost the transport classification: %s", reason)
	}
}

// An answering peer stays alive across several idle windows: the client pings,
// the hub answers pong from its read loop, and every pong renews the read
// window. Without the ping (or if a pong did not count as activity) the 100ms
// idle window would kill this stream at the first window.
func TestKeepaliveKeepsAnActiveLinkAlivePastTheIdleWindow(t *testing.T) {
	defer setKeepaliveForTest(20*time.Millisecond, 100*time.Millisecond)()
	hub := startTestHub(t, func(*testHub, *ws.Conn, *pb.Envelope, *anypb.Any) {})
	conn, _ := dialTestHub(t, hub)

	time.Sleep(250 * time.Millisecond) // 2.5 idle windows, 12 pings
	if err := conn.ReadError(); err != nil {
		t.Fatalf("an answering peer was declared dead: %v", err)
	}
	select {
	case _, ok := <-conn.Events():
		if !ok {
			t.Fatal("the event stream was closed on an alive link")
		}
	default:
	}
}

// Incoming data is activity even when nothing ever answers a ping: a turn that
// streams events must never be mistaken for an idle link. The server here sends
// only binary frames and never reads (so it cannot pong).
func TestIncomingDataKeepsTheStreamAliveWithoutPongs(t *testing.T) {
	defer setKeepaliveForTest(10*time.Second, 250*time.Millisecond)()
	unblock := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := ws.Upgrade(w, r)
		if err != nil {
			return
		}
		defer conn.Close()
		for i := 0; i < 12; i++ {
			time.Sleep(50 * time.Millisecond)
			if err := conn.WriteBinary([]byte{0x00}); err != nil {
				return
			}
		}
		<-unblock
	}))
	t.Cleanup(func() {
		close(unblock)
		srv.Close()
	})
	waitTestServerAnswers(t, srv.URL)
	conn := dialTestConn(t, New(srv.URL, ""))
	defer conn.Close()

	// Frames arrive every 50ms for 600ms against a 250ms window; a wrong idle
	// accounting would have failed the read before this point.
	time.Sleep(500 * time.Millisecond)
	if err := conn.ReadError(); err != nil {
		t.Fatalf("incoming data frames were not counted as activity: %v", err)
	}
	select {
	case _, ok := <-conn.Events():
		if !ok {
			t.Fatal("the event stream was closed while data was still arriving")
		}
	default:
	}
}

// Close must stop the keepalive goroutine, and closing twice must still be
// harmless: callers defer Close and some paths close explicitly first.
func TestCloseStopsTheKeepaliveGoroutine(t *testing.T) {
	hub := startTestHub(t, func(*testHub, *ws.Conn, *pb.Envelope, *anypb.Any) {})
	conn, _ := dialTestHub(t, hub)

	if err := conn.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	select {
	case <-conn.keepaliveDone:
	case <-time.After(2 * time.Second):
		t.Fatal("Close left the keepalive goroutine running")
	}
	if err := conn.Close(); err != nil {
		t.Fatalf("second Close changed the contract: %v", err)
	}
}

// A run that never calls Close must not leak the pinger either: when the reader
// ends on its own (the hub vanished), the keepalive must stop with it.
func TestKeepaliveStopsWhenTheReaderEndsOnItsOwn(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := ws.Upgrade(w, r)
		if err != nil {
			return
		}
		// Vanish without a close frame, like a hub process that died.
		_ = conn.Close()
	}))
	t.Cleanup(srv.Close)
	waitTestServerAnswers(t, srv.URL)
	conn := dialTestConn(t, New(srv.URL, ""))
	defer conn.Close()

	select {
	case <-conn.Events():
	case <-time.After(2 * time.Second):
		t.Fatal("the reader never reported the vanished hub")
	}
	select {
	case <-conn.keepaliveDone:
	case <-time.After(2 * time.Second):
		t.Fatal("the keepalive goroutine outlived a stream the reader ended")
	}
}

// An idle timeout while a request is awaiting its reply must surface as the
// idle timeout. The turn-submission retry is for a lost reply on a live link,
// not for a link the ws layer already closed: retrying would replace the real
// cause with "连接已关闭".
func TestRunTurnSurfacesTheIdleTimeoutInsteadOfAWriteError(t *testing.T) {
	defer setKeepaliveForTest(10*time.Second, 100*time.Millisecond)()
	srv := startSilentHub(t)
	waitTestServerAnswers(t, srv.URL)
	ctx, cancel := context.WithTimeout(context.Background(), testBudget)
	defer cancel()
	conn := dialTestConn(t, New(srv.URL, ""))
	defer conn.Close()

	_, err := conn.RunTurnOpts(ctx, "s1", "t1", "brief", TurnOptions{})
	if err == nil {
		t.Fatal("a turn submission on a silent link succeeded")
	}
	var idle *ws.ReadIdleTimeoutError
	if !errors.As(err, &idle) {
		t.Fatalf("RunTurn error = %v, want the idle timeout", err)
	}
	if strings.Contains(err.Error(), "连接已关闭") {
		t.Fatalf("the retry replaced the real cause with a write error: %v", err)
	}
}
