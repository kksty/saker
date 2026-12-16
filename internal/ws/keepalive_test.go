package ws

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

// A keepalive ping has to be a masked client frame with no payload, and the
// receiver has to answer it with a pong the read path then hides. ReadMessage
// on the server hides the ping (it answers it), so this test reads the raw
// frame: readFrame rejects a wrong mask bit, so a successful read already
// proves the client masked it.
func TestPingSendsEmptyMaskedFrame(t *testing.T) {
	type frame struct {
		opcode  byte
		payload []byte
		err     error
	}
	got := make(chan frame, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := Upgrade(w, r)
		if err != nil {
			got <- frame{err: err}
			return
		}
		defer c.Close()
		_, opcode, payload, err := c.readFrame()
		got <- frame{opcode: opcode, payload: payload, err: err}
		if err != nil {
			return
		}
		// Answer like an RFC 6455 peer, then send data: the client's read must
		// skip the pong and return the data, not the control frame.
		_ = c.writeFrame(opPong, payload)
		_ = c.WriteMessage([]byte("after-ping"))
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, err := dialTestServer(t, ctx, srv)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()

	if err := c.Ping(); err != nil {
		t.Fatalf("Ping: %v", err)
	}
	msg, err := c.ReadMessage()
	if err != nil {
		t.Fatalf("the pong was surfaced as a read error: %v", err)
	}
	if string(msg) != "after-ping" {
		t.Fatalf("read after ping = %q", msg)
	}

	select {
	case f := <-got:
		if f.err != nil {
			t.Fatalf("server could not read the ping (a mask-bit error means the client frame was not masked): %v", f.err)
		}
		if f.opcode != opPing {
			t.Fatalf("first frame opcode = %d, want ping", f.opcode)
		}
		if len(f.payload) != 0 {
			t.Fatalf("ping payload = %q, want empty", f.payload)
		}
	case <-ctx.Done():
		t.Fatal("the server never received the ping")
	}
}

// A ping shares the write lock with messages: interleaved bytes would corrupt
// every frame after the first one. Two goroutines write at the same time and
// the server parses every frame (readFrame fails on a broken frame or a missing
// mask), so a race would not go unnoticed.
func TestPingSerialisesWithMessageWrites(t *testing.T) {
	const pings, msgs = 20, 20
	counted := make(chan error, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := Upgrade(w, r)
		if err != nil {
			counted <- err
			return
		}
		defer c.Close()
		var gotPing, gotText int
		for gotPing < pings || gotText < msgs {
			_, opcode, _, err := c.readFrame()
			if err != nil {
				counted <- fmt.Errorf("frame read broke with %d pings and %d messages received: %w", gotPing, gotText, err)
				return
			}
			switch opcode {
			case opPing:
				gotPing++
			case opText:
				gotText++
			default:
				counted <- fmt.Errorf("unexpected opcode %d", opcode)
				return
			}
		}
		counted <- nil
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, err := dialTestServer(t, ctx, srv)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()

	var wg sync.WaitGroup
	errs := make(chan error, pings+msgs)
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; i < pings; i++ {
			if err := c.Ping(); err != nil {
				errs <- fmt.Errorf("ping %d: %w", i, err)
				return
			}
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < msgs; i++ {
			if err := c.WriteMessage([]byte("m")); err != nil {
				errs <- fmt.Errorf("message %d: %w", i, err)
				return
			}
		}
	}()
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	select {
	case err := <-counted:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("the server did not receive every frame; a ping/write race lost one")
	}
}

// A silent peer (the half-open case): no frame ever arrives. The read must fail
// with an identifiable idle error in the shortened window, and the connection
// must be closed — a later write has to report that, not block or succeed.
func TestReadIdleFailsASilentLink(t *testing.T) {
	unblock := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := Upgrade(w, r)
		if err != nil {
			return
		}
		defer c.Close()
		<-unblock // socket stays open, but the peer sends nothing at all
	}))
	defer srv.Close()
	defer close(unblock)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, err := dialTestServer(t, ctx, srv)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()

	const idle = 80 * time.Millisecond
	c.SetReadIdle(idle)

	start := time.Now()
	_, err = c.ReadMessage()
	elapsed := time.Since(start)
	if elapsed > 2*time.Second {
		t.Fatalf("the read blocked for %s on a silent link", elapsed)
	}
	if err == nil {
		t.Fatal("a silent link read succeeded")
	}
	var idleErr *ReadIdleTimeoutError
	if !errors.As(err, &idleErr) {
		t.Fatalf("read error = %v, want *ReadIdleTimeoutError", err)
	}
	if idleErr.Idle != idle {
		t.Fatalf("idle window = %s, want %s", idleErr.Idle, idle)
	}
	var netErr net.Error
	if !errors.As(err, &netErr) || !netErr.Timeout() {
		t.Fatalf("idle timeout is not a net.Error timeout: %v", err)
	}
	// It is not the peer ending the stream: that fact must stay distinguishable.
	if errors.Is(err, io.EOF) {
		t.Fatal("an idle timeout looks like end-of-stream")
	}
	// The connection is closed, so a later write reports the closed connection
	// instead of blocking on the write deadline.
	if werr := c.WriteMessage([]byte("x")); werr == nil {
		t.Fatal("write to a connection that idle-timed-out succeeded")
	}
	// And Close stays idempotent after the error already closed the socket.
	if cerr := c.Close(); cerr != nil {
		t.Fatalf("Close after an idle timeout: %v", cerr)
	}
	if _, rerr := c.ReadMessage(); rerr == nil {
		t.Fatal("read on the closed connection succeeded")
	}
}

// Control frames are activity: a pong every 40ms for 320ms must keep a 120ms
// read window open. Without that rule every load-balanced idle AOP link would
// be declared dead even though the hub is answering the pings.
func TestPongFramesRefreshReadIdle(t *testing.T) {
	const idle = 120 * time.Millisecond
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := Upgrade(w, r)
		if err != nil {
			return
		}
		defer c.Close()
		for i := 0; i < 8; i++ {
			time.Sleep(40 * time.Millisecond)
			if err := c.writeFrame(opPong, nil); err != nil {
				return
			}
		}
		_ = c.WriteMessage([]byte("after-keepalive"))
		_, _ = c.ReadMessage() // hold the socket open until the client closes
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, err := dialTestServer(t, ctx, srv)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.SetReadIdle(idle)

	msg, err := c.ReadMessage()
	if err != nil {
		t.Fatalf("a control-frame-refreshed read was declared idle: %v", err)
	}
	if string(msg) != "after-keepalive" {
		t.Fatalf("message = %q", msg)
	}
}

// Data frames are activity too: a stream that keeps delivering messages but
// never a pong must not be mistaken for an idle link.
func TestDataFramesRefreshReadIdle(t *testing.T) {
	const idle = 120 * time.Millisecond
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := Upgrade(w, r)
		if err != nil {
			return
		}
		defer c.Close()
		for i := 0; i < 8; i++ {
			time.Sleep(40 * time.Millisecond)
			if err := c.WriteMessage([]byte("tick")); err != nil {
				return
			}
		}
		_, _, _, _ = c.readFrame() // hold the socket open until the client closes
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, err := dialTestServer(t, ctx, srv)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.SetReadIdle(idle)

	for i := 0; i < 8; i++ {
		msg, err := c.ReadMessage()
		if err != nil {
			t.Fatalf("data frame %d was declared idle: %v", i, err)
		}
		if string(msg) != "tick" {
			t.Fatalf("frame %d = %q", i, msg)
		}
	}
}

// SetReadIdle(0) restores the old behavior: this package installs no deadline,
// and a deadline the caller set itself is returned untouched (not wrapped as an
// idle timeout) — the two failures are different facts.
func TestSetReadIdleZeroRestoresExternalDeadline(t *testing.T) {
	unblock := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := Upgrade(w, r)
		if err != nil {
			return
		}
		defer c.Close()
		<-unblock
	}))
	defer srv.Close()
	defer close(unblock)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, err := dialTestServer(t, ctx, srv)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()

	c.SetReadIdle(80 * time.Millisecond)
	c.SetReadIdle(0) // back to the old behavior
	if err := c.SetReadDeadline(time.Now().Add(40 * time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	_, err = c.ReadMessage()
	if err == nil {
		t.Fatal("the caller's read deadline was ignored")
	}
	var idleErr *ReadIdleTimeoutError
	if errors.As(err, &idleErr) {
		t.Fatalf("a caller-set deadline was reported as the idle timeout: %v", err)
	}
	var netErr net.Error
	if !errors.As(err, &netErr) || !netErr.Timeout() {
		t.Fatalf("caller deadline error = %v, want a timeout", err)
	}
}

// A caller deadline earlier than the idle window still wins, and its expiry
// keeps the caller's identity instead of being reported as an idle timeout.
// This is the contract the AOP turn-retry test relies on when it forces a
// transport timeout with SetReadDeadline on a keepalive-enabled connection.
func TestExternalDeadlineTightensTheIdleWindow(t *testing.T) {
	unblock := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := Upgrade(w, r)
		if err != nil {
			return
		}
		defer c.Close()
		<-unblock
	}))
	defer srv.Close()
	defer close(unblock)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, err := dialTestServer(t, ctx, srv)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()

	c.SetReadIdle(2 * time.Second) // far longer than the caller's deadline
	if err := c.SetReadDeadline(time.Now().Add(60 * time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	_, err = c.ReadMessage()
	if err == nil {
		t.Fatal("a mutely silent peer was not bounded by the caller's deadline")
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("the caller's deadline was overwritten by the idle window: read blocked %s", elapsed)
	}
	var idleErr *ReadIdleTimeoutError
	if errors.As(err, &idleErr) {
		t.Fatalf("the caller's deadline was reported as the idle timeout: %v", err)
	}
	var netErr net.Error
	if !errors.As(err, &netErr) || !netErr.Timeout() {
		t.Fatalf("caller deadline error = %v, want a timeout", err)
	}
}

// Both connection kinds start with no idle window: Upgrade (the console bridge)
// and Dial (every other caller) keep today's behavior until a caller opts in.
func TestConnectionsStartWithNoReadIdle(t *testing.T) {
	serverIdle := make(chan time.Duration, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := Upgrade(w, r)
		if err != nil {
			serverIdle <- -1
			return
		}
		defer c.Close()
		serverIdle <- c.readIdle
		for {
			if _, err := c.ReadMessage(); err != nil {
				return
			}
		}
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, err := dialTestServer(t, ctx, srv)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if c.readIdle != 0 {
		t.Fatalf("Dial started with read idle %s, want 0", c.readIdle)
	}
	if got := <-serverIdle; got != 0 {
		t.Fatalf("Upgrade started with read idle %s, want 0", got)
	}
}
