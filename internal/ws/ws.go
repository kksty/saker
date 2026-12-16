// Package ws is a small RFC 6455 websocket implementation: text messages only,
// no extensions, no compression, no subprotocols.
//
// It exists because both ends of the wire are ours and the standard library is
// enough (D29): the console's terminal/REPL bridge upgrades a browser socket,
// and the AOP client dials the harness application socket. The framing that
// matters — masking, fragmentation, ping/pong, close — is implemented here and
// pinned by the tests.
package ws

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha1"
	"crypto/tls"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const guid = "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"

// wsDialer is the TCP dialer behind Dial. Its 15s timeout is part of the
// product contract: a control-plane call must not hang on a dead host.
var wsDialer = &net.Dialer{Timeout: 15 * time.Second}

// wsNetDial is the connect used by a ws:// handshake. It is a variable only so
// a test that cannot avoid a real socket can install the narrow dial-level
// retry allowed by docs/01-architecture.md §9 (this host occasionally drops the
// SYN, so connect fails after ~1s against a healthy listener). Production never
// assigns it, and nothing reads it from configuration or the environment.
var wsNetDial = wsDialer.DialContext

// SetNetDialForTests installs fn as the ws:// connect and returns a restore
// function. Test seam only: it exists so tests can retry a failed connect, not
// so callers can pick a transport.
func SetNetDialForTests(fn func(context.Context, string, string) (net.Conn, error)) func() {
	prev := wsNetDial
	wsNetDial = fn
	return func() { wsNetDial = prev }
}

// MaxMessage is the largest message either side will assemble (36 MiB). A frame
// bigger than this closes the connection instead of growing the heap.
//
// The ceiling has to cover the largest AOP event, not just a control message:
// one aop.traffic.Flow event carries the captured request and response bodies
// (each bounded by traffic.body_max_bytes, 8 MiB by default) plus the session,
// turn, operation and URL envelope. At the old 8 MiB cap an 8 MiB heapdump body
// made an 8,389,810-byte event; the read rejected it as "帧长度不合法", and the
// run — plus every retry that replayed the same session backlog — died before it
// could make progress. The runtime-config writer (internal/settings) keeps
// body_max_bytes low enough that two bodies plus the envelope stay inside this.
const MaxMessage = 36 << 20

// Write and handshake bounds. A peer that stops reading (suspended browser tab,
// half-open TCP) would otherwise block Write while holding the write mutex,
// which also blocks Close: the connection and its owner leak. Deadlines turn
// both into an error the caller can act on.
//
// Variables, not constants, so tests can shorten them.
var (
	writeTimeout     = 30 * time.Second
	handshakeTimeout = 15 * time.Second
)

// opcodes
const (
	opContinuation = 0x0
	opText         = 0x1
	opBinary       = 0x2
	opClose        = 0x8
	opPing         = 0x9
	opPong         = 0xA
)

// Conn is one websocket connection. It is safe for one reader and one writer at
// a time; writes are serialised internally.
type Conn struct {
	conn   net.Conn
	br     *bufio.Reader
	client bool // client connections must mask their frames
	mu     sync.Mutex
	closed bool
	// readIdle is the read timeout installed by SetReadIdle; zero keeps the
	// historical behavior (a read blocks until the peer sends, resets or
	// closes). Only the single reader and SetReadIdle touch it.
	readIdle time.Duration
	// externalDeadline is the deadline a caller installed with
	// SetReadDeadline, in UnixNano (0 = none). It is atomic because a caller
	// may set it from another goroutine while the reader is blocked; when it is
	// earlier than the idle window, the caller's deadline wins.
	externalDeadline atomic.Int64
	// readDeadline is the deadline the reader installed for the current window,
	// and readDeadlineExternal records that a caller's earlier deadline
	// tightened it — that expiry belongs to the caller, not to the idle rule.
	// Only the reader writes these.
	readDeadline         time.Time
	readDeadlineExternal bool
}

// Upgrade turns an HTTP request into a websocket connection. The caller has
// already authenticated the request: Upgrade does not look at the token.
func Upgrade(w http.ResponseWriter, r *http.Request) (*Conn, error) {
	if !headerHasToken(r.Header, "Connection", "upgrade") || !headerHasToken(r.Header, "Upgrade", "websocket") {
		return nil, errors.New("不是 websocket 升级请求")
	}
	if strings.TrimSpace(r.Header.Get("Sec-WebSocket-Version")) != "13" {
		return nil, errors.New("只支持 websocket 版本 13")
	}
	key := strings.TrimSpace(r.Header.Get("Sec-WebSocket-Key"))
	if key == "" {
		return nil, errors.New("缺少 Sec-WebSocket-Key")
	}
	hj, ok := w.(http.Hijacker)
	if !ok {
		return nil, errors.New("这个 ResponseWriter 不支持 hijack")
	}
	netConn, bufrw, err := hj.Hijack()
	if err != nil {
		return nil, err
	}
	resp := "HTTP/1.1 101 Switching Protocols\r\n" +
		"Upgrade: websocket\r\n" +
		"Connection: Upgrade\r\n" +
		"Sec-WebSocket-Accept: " + acceptKey(key) + "\r\n\r\n"
	if _, err := netConn.Write([]byte(resp)); err != nil {
		_ = netConn.Close()
		return nil, err
	}
	return &Conn{conn: netConn, br: bufrw.Reader}, nil
}

// Dial opens a client connection to ws:// or wss://host/path.
func Dial(ctx context.Context, rawURL string, header http.Header) (*Conn, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, err
	}
	if u.Scheme != "ws" && u.Scheme != "wss" {
		return nil, fmt.Errorf("不支持的 scheme：%s", u.Scheme)
	}
	host := u.Host
	if !strings.Contains(host, ":") {
		if u.Scheme == "wss" {
			host += ":443"
		} else {
			host += ":80"
		}
	}

	var conn net.Conn
	if u.Scheme == "wss" {
		td := tls.Dialer{NetDialer: wsDialer, Config: &tls.Config{ServerName: u.Hostname()}}
		conn, err = td.DialContext(ctx, "tcp", host)
	} else {
		conn, err = wsNetDial(ctx, "tcp", host)
	}
	if err != nil {
		return nil, err
	}

	// Bound the handshake itself: DialContext only covers the TCP connect. A
	// host that accepts and then stalls would otherwise hang the caller (and a
	// console handler) until the OS TCP timeout.
	deadline := time.Now().Add(handshakeTimeout)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	_ = conn.SetDeadline(deadline)

	keyBytes := make([]byte, 16)
	if _, err := rand.Read(keyBytes); err != nil {
		_ = conn.Close()
		return nil, err
	}
	key := base64.StdEncoding.EncodeToString(keyBytes)

	path := u.RequestURI()
	req := &http.Request{
		Method:     http.MethodGet,
		URL:        &url.URL{Scheme: "http", Host: u.Host, Path: u.Path, RawQuery: u.RawQuery},
		Proto:      "HTTP/1.1",
		ProtoMajor: 1,
		ProtoMinor: 1,
		Host:       u.Host,
		Header:     http.Header{},
	}
	req.Header.Set("Upgrade", "websocket")
	req.Header.Set("Connection", "Upgrade")
	req.Header.Set("Sec-WebSocket-Key", key)
	req.Header.Set("Sec-WebSocket-Version", "13")
	for k, vs := range header {
		for _, v := range vs {
			req.Header.Add(k, v)
		}
	}
	_ = path
	if err := req.Write(conn); err != nil {
		_ = conn.Close()
		return nil, err
	}

	br := bufio.NewReaderSize(conn, 64<<10)
	resp, err := http.ReadResponse(br, req)
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	if resp.StatusCode != http.StatusSwitchingProtocols {
		_ = conn.Close()
		return nil, fmt.Errorf("握手失败：HTTP %d", resp.StatusCode)
	}
	if got := resp.Header.Get("Sec-WebSocket-Accept"); got != acceptKey(key) {
		_ = conn.Close()
		return nil, errors.New("握手失败：Accept 不匹配")
	}
	// Handshake is done; deadlines from here are per-write.
	_ = conn.SetDeadline(time.Time{})
	return &Conn{conn: conn, br: br, client: true}, nil
}

// ReadMessage returns the next complete text or binary message.
func (c *Conn) ReadMessage() ([]byte, error) {
	_, payload, err := c.ReadMessageType()
	return payload, err
}

// ReadMessageType is ReadMessage with the opcode: text frames are control
// (resize, close) and binary frames are terminal bytes.
func (c *Conn) ReadMessageType() (byte, []byte, error) {
	var buf []byte
	var messageOpcode byte
	for {
		fin, opcode, payload, err := c.readFrame()
		if err != nil {
			return 0, nil, err
		}
		switch opcode {
		case opPing:
			if err := c.writeFrame(opPong, payload); err != nil {
				return 0, nil, err
			}
			continue
		case opPong:
			continue
		case opClose:
			_ = c.writeFrame(opClose, payload)
			return 0, nil, parseClose(payload)
		case opText, opBinary:
			if buf != nil {
				return 0, nil, errors.New("上一条消息还没拼完就来了新消息")
			}
			messageOpcode = opcode
			buf = payload
		case opContinuation:
			if buf == nil {
				return 0, nil, errors.New("孤立的续帧")
			}
			buf = append(buf, payload...)
		default:
			return 0, nil, fmt.Errorf("不认识的 opcode %d", opcode)
		}
		if len(buf) > MaxMessage {
			return 0, nil, errors.New("消息超过上限")
		}
		if fin {
			return messageOpcode, buf, nil
		}
	}
}

// WriteMessage sends one text message.
func (c *Conn) WriteMessage(p []byte) error { return c.writeFrame(opText, p) }

// CloseError is the peer's close frame: the peer ended the stream on purpose
// and said why. Flattening it into io.EOF drops the one fact an operator needs —
// whether an intentional shutdown or a broken link ended the turn — so the code
// and text are kept here. It still unwraps to io.EOF: callers that only care
// that the stream ended keep working.
type CloseError struct {
	Code int
	Text string
}

func (e *CloseError) Error() string {
	if e.Text == "" {
		return fmt.Sprintf("对端关闭了连接（code=%d）", e.Code)
	}
	return fmt.Sprintf("对端关闭了连接（code=%d，%s）", e.Code, e.Text)
}

// Unwrap keeps end-of-stream detection working: errors.Is(err, io.EOF) holds for
// a close frame.
func (e *CloseError) Unwrap() error { return io.EOF }

// parseClose reads a close frame payload: a 2-byte code then UTF-8 text. An
// empty payload carries no code, which RFC 6455 names 1005.
func parseClose(payload []byte) *CloseError {
	if len(payload) < 2 {
		return &CloseError{Code: 1005}
	}
	return &CloseError{Code: int(binary.BigEndian.Uint16(payload[:2])), Text: string(payload[2:])}
}

// OpText is the text-frame opcode, exported for callers that read frames and
// need to tell control text from terminal bytes.
const OpText = opText

// WriteBinary sends one binary message. AOP frames are protobuf, so they need
// the binary opcode.
func (c *Conn) WriteBinary(p []byte) error { return c.writeFrame(opBinary, p) }

// Close closes the underlying connection.
func (c *Conn) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil
	}
	c.closed = true
	_ = c.conn.SetDeadline(time.Now())
	return c.conn.Close()
}

// SetReadDeadline bounds how long ReadMessage may block (zero clears it).
//
// When SetReadIdle is in effect, an earlier deadline set here still wins: the
// reader installs whichever expires first, and that expiry is returned as the
// caller's own deadline error, not as the idle timeout. A later deadline here
// cannot extend the idle window.
func (c *Conn) SetReadDeadline(t time.Time) error {
	if t.IsZero() {
		c.externalDeadline.Store(0)
	} else {
		c.externalDeadline.Store(t.UnixNano())
	}
	return c.conn.SetReadDeadline(t)
}

// Ping sends an empty ping control frame and returns when it is written (it
// does not wait for the pong). The write goes through the same masked write
// path and the same lock as messages, so a keepalive ping cannot interleave
// with a frame another goroutine is writing.
func (c *Conn) Ping() error { return c.writeFrame(opPing, nil) }

// SetReadIdle bounds how long a read may wait for the next complete frame.
//
// With d > 0 every frame the peer sends — text, binary, continuation and the
// ping/pong/close control frames, because a pong is exactly the proof a
// keepalive ping exists to get — renews the read deadline, and a read that
// expires returns a *ReadIdleTimeoutError. That error is also terminal: the
// connection is closed, so later reads and writes report the closed connection
// instead of blocking or pretending the link is still up.
//
// d == 0 restores the old behavior: this package installs no read deadline
// (a server connection from Upgrade starts that way; a Terminal bounds only its
// greeting with SetReadDeadline and then clears it).
//
// Call it before the reader starts: a Conn allows one reader at a time, and
// this sets that reader's idle window.
func (c *Conn) SetReadIdle(d time.Duration) {
	c.readIdle = d
	if d <= 0 {
		_ = c.conn.SetReadDeadline(time.Time{})
		return
	}
	c.readDeadline, c.readDeadlineExternal = c.nextReadDeadline(d)
	_ = c.conn.SetReadDeadline(c.readDeadline)
}

// nextReadDeadline is the deadline for one fresh idle window: now+d, tightened
// by a caller's SetReadDeadline when that is earlier. The bool reports that the
// caller's deadline is the one installed.
func (c *Conn) nextReadDeadline(idle time.Duration) (time.Time, bool) {
	d := time.Now().Add(idle)
	if ns := c.externalDeadline.Load(); ns != 0 {
		if ext := time.Unix(0, ns); ext.Before(d) {
			return ext, true
		}
	}
	return d, false
}

// ReadIdleTimeoutError is the read error after SetReadIdle elapsed with no
// frame at all.
//
// It exists because the three ways a stream can end are different facts: a peer
// close frame (*CloseError), a peer that vanished (io.EOF), and a link that
// stopped delivering frames while the socket stayed open (this). Only the last
// one means the transport itself silently died, so callers need to tell it
// apart — errors.As is enough. It is a net.Error timeout as well, so code that
// only asks "was this a deadline?" keeps working.
type ReadIdleTimeoutError struct {
	// Idle is the window that elapsed without a frame.
	Idle time.Duration
	// Err is the underlying read deadline error.
	Err error
}

func (e *ReadIdleTimeoutError) Error() string {
	return fmt.Sprintf("ws: 读空闲超时：%s 内没有收到任何帧（含 ping/pong）", e.Idle)
}

// Timeout reports true: this is a read deadline elapsing.
func (e *ReadIdleTimeoutError) Timeout() bool { return true }

// Temporary reports true for the same reason net timeouts do: a retry means a
// new connection, not a fixed protocol error.
func (e *ReadIdleTimeoutError) Temporary() bool { return true }

// Unwrap keeps the underlying deadline error reachable (os.ErrDeadlineExceeded,
// errno, …) for callers that classify transport failures that way.
func (e *ReadIdleTimeoutError) Unwrap() error { return e.Err }

func (c *Conn) readFrame() (fin bool, opcode byte, payload []byte, err error) {
	// Set the window before the header read, so a peer that sends nothing
	// cannot block the reader forever. A caller's earlier SetReadDeadline
	// tightens this window and keeps its own error identity.
	idle := c.readIdle
	if idle > 0 {
		c.readDeadline, c.readDeadlineExternal = c.nextReadDeadline(idle)
		_ = c.conn.SetReadDeadline(c.readDeadline)
	}
	// A complete frame renews the window; its remaining reads (length, mask,
	// payload) are bounded by the deadline set above. This deferred handler also
	// turns our own expired window into the identifiable error below — a
	// timeout that arrived before our deadline, or on a deadline a caller
	// installed, is returned untouched.
	defer func() {
		if idle <= 0 {
			return
		}
		now := time.Now()
		if err == nil {
			c.readDeadline, c.readDeadlineExternal = c.nextReadDeadline(idle)
			_ = c.conn.SetReadDeadline(c.readDeadline)
			return
		}
		var netErr net.Error
		if errors.As(err, &netErr) && netErr.Timeout() && !c.readDeadlineExternal && !now.Before(c.readDeadline) {
			// The link carried nothing for a whole window while the socket
			// stayed open. Closing here is what keeps a half-open peer from
			// leaving the connection (and its reader) blocked forever; the
			// error says which failure this was.
			_ = c.Close()
			err = &ReadIdleTimeoutError{Idle: idle, Err: err}
		}
	}()
	var head [2]byte
	if _, err = io.ReadFull(c.br, head[:]); err != nil {
		return
	}
	fin = head[0]&0x80 != 0
	opcode = head[0] & 0x0F
	masked := head[1]&0x80 != 0
	length := int64(head[1] & 0x7F)

	switch length {
	case 126:
		var ext [2]byte
		if _, err = io.ReadFull(c.br, ext[:]); err != nil {
			return
		}
		length = int64(binary.BigEndian.Uint16(ext[:]))
	case 127:
		var ext [8]byte
		if _, err = io.ReadFull(c.br, ext[:]); err != nil {
			return
		}
		length = int64(binary.BigEndian.Uint64(ext[:]))
	}
	if length < 0 || length > MaxMessage {
		return false, 0, nil, errors.New("帧长度不合法")
	}
	if masked == c.client {
		// A client must mask; a server must not. Both are protocol errors.
		return false, 0, nil, errors.New("掩码意图不对")
	}
	var mask [4]byte
	if masked {
		if _, err = io.ReadFull(c.br, mask[:]); err != nil {
			return
		}
	}
	payload = make([]byte, length)
	if _, err = io.ReadFull(c.br, payload); err != nil {
		return
	}
	if masked {
		for i := range payload {
			payload[i] ^= mask[i%4]
		}
	}
	return fin, opcode, payload, nil
}

func (c *Conn) writeFrame(opcode byte, payload []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return errors.New("连接已关闭")
	}
	// The write deadline is what makes Close() able to win the mutex: without
	// it a peer that stopped reading blocks this Write (and the lock) forever.
	_ = c.conn.SetWriteDeadline(time.Now().Add(writeTimeout))

	var head []byte
	head = append(head, 0x80|opcode)
	n := len(payload)
	maskBit := byte(0)
	if c.client {
		maskBit = 0x80
	}
	switch {
	case n < 126:
		head = append(head, maskBit|byte(n))
	case n <= 0xFFFF:
		head = append(head, maskBit|126, byte(n>>8), byte(n))
	default:
		head = append(head, maskBit|127)
		var ext [8]byte
		binary.BigEndian.PutUint64(ext[:], uint64(n))
		head = append(head, ext[:]...)
	}

	if !c.client {
		_, err := c.conn.Write(append(head, payload...))
		return err
	}
	var mask [4]byte
	if _, err := rand.Read(mask[:]); err != nil {
		return err
	}
	head = append(head, mask[:]...)
	masked := make([]byte, n)
	for i := 0; i < n; i++ {
		masked[i] = payload[i] ^ mask[i%4]
	}
	_, err := c.conn.Write(append(head, masked...))
	return err
}

func acceptKey(key string) string {
	h := sha1.New()
	_, _ = io.WriteString(h, key+guid)
	return base64.StdEncoding.EncodeToString(h.Sum(nil))
}

func headerHasToken(h http.Header, name, token string) bool {
	for _, v := range h.Values(name) {
		for _, part := range strings.Split(v, ",") {
			if strings.EqualFold(strings.TrimSpace(part), token) {
				return true
			}
		}
	}
	return false
}
