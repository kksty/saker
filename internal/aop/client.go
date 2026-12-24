package aop

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/anypb"

	pb "github.com/kksty/saker/internal/aop/pb"
	types "github.com/kksty/saker/internal/aop/types"
	"github.com/kksty/saker/internal/connectretry"
	"github.com/kksty/saker/internal/ws"
)

type Client struct {
	BaseURL string
	Token   string
}

func New(baseURL, token string) *Client {
	return &Client{BaseURL: strings.TrimRight(baseURL, "/"), Token: token}
}

type Conn struct {
	sock          *ws.Conn
	events        chan *pb.Event
	replies       chan *pb.Envelope
	errs          chan error
	dropped       atomic.Int64
	cursor        atomic.Pointer[string]
	readErr       atomic.Pointer[error]
	watchID       atomic.Pointer[string]
	done          chan struct{}
	closeOnce     sync.Once
	keepaliveDone chan struct{}
}

var (
	keepalivePing     = 30 * time.Second
	keepaliveReadIdle = 90 * time.Second
)

var dialWS = ws.Dial

var connectRetryDelays = connectretry.Delays

var connectRetryWindow = connectretry.Window

func (c *Client) Dial(ctx context.Context) (*Conn, error) {
	url := applicationWSURL(c.BaseURL)
	header := http.Header{}
	if c.Token != "" {
		header.Set("Authorization", "Bearer "+c.Token)
	}
	sock, err := dialWS(ctx, url, header)
	if err == nil {
		return c.newConn(sock), nil
	}
	if ctx.Err() != nil {
		return nil, fmt.Errorf("aop: 连接 %s 失败，未重试（%v）：%w", url, ctx.Err(), err)
	}
	if !isConnectTimeout(err) {
		return nil, fmt.Errorf("aop: 连接 %s 失败，未重试（不是连接超时）：%w", url, err)
	}
	deadline := time.Now().Add(connectRetryWindow)
	causes := []string{err.Error()}
	for i, delay := range connectRetryDelays {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			break
		}
		wait := delay
		if wait > remaining {
			wait = remaining
		}
		log.Printf("aop: 连接 %s 第 %d 次失败（%v），%s 后重试（第 %d/%d 次）",
			url, len(causes), err, wait.Round(time.Millisecond), i+1, len(connectRetryDelays))
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, fmt.Errorf("aop: 连接 %s 已尝试 %d 次后调用方取消（%v）：%s；最后 %w",
				url, len(causes), ctx.Err(), strings.Join(causes, "；"), err)
		case <-timer.C:
		}
		sock, err = dialWS(ctx, url, header)
		if err == nil {
			log.Printf("aop: 连接 %s 在第 %d 次尝试后恢复（前 %d 次均为连接超时）", url, i+2, i+1)
			return c.newConn(sock), nil
		}
		causes = append(causes, err.Error())
		if !isConnectTimeout(err) {
			return nil, fmt.Errorf("aop: 连接 %s 失败（共 %d 次尝试，第 %d 次不是超时，立即停止）：%s；最后 %w",
				url, len(causes), len(causes), strings.Join(causes, "；"), err)
		}
	}
	return nil, fmt.Errorf("aop: 连接 %s 失败（共 %d 次尝试，退避 %s 已用完）：%s；最后 %w",
		url, len(causes), retryScheduleLabel(), strings.Join(causes, "；"), err)
}

func (c *Client) newConn(sock *ws.Conn) *Conn {
	conn := &Conn{
		sock:          sock,
		events:        make(chan *pb.Event, 512),
		replies:       make(chan *pb.Envelope, 16),
		errs:          make(chan error, 1),
		done:          make(chan struct{}),
		keepaliveDone: make(chan struct{}),
	}
	if keepaliveReadIdle > 0 {
		sock.SetReadIdle(keepaliveReadIdle)
	}
	go conn.keepalive(keepalivePing)
	go conn.read()
	return conn
}

func (c *Conn) keepalive(ping time.Duration) {
	defer close(c.keepaliveDone)
	if ping <= 0 {
		<-c.done
		return
	}
	ticker := time.NewTicker(ping)
	defer ticker.Stop()
	for {
		select {
		case <-c.done:
			return
		case <-ticker.C:
			if err := c.sock.Ping(); err != nil {
				return
			}
		}
	}
}

func (c *Conn) stop() {
	c.closeOnce.Do(func() { close(c.done) })
}

func retryScheduleLabel() string {
	parts := make([]string, 0, len(connectRetryDelays))
	for _, d := range connectRetryDelays {
		parts = append(parts, d.String())
	}
	return strings.Join(parts, "/") + "，整段上限 " + connectRetryWindow.String()
}

func applicationWSURL(base string) string {
	u := base
	switch {
	case strings.HasPrefix(u, "https://"):
		u = "wss://" + strings.TrimPrefix(u, "https://")
	case strings.HasPrefix(u, "http://"):
		u = "ws://" + strings.TrimPrefix(u, "http://")
	}
	return strings.TrimRight(u, "/") + "/api/aop/application/ws"
}

func (c *Conn) read() {
	defer c.stop()
	for {
		raw, err := c.sock.ReadMessage()
		if err != nil {
			cause := err
			c.readErr.Store(&cause)
			select {
			case c.errs <- err:
			default:
			}
			close(c.events)
			close(c.replies)
			return
		}
		var env pb.Envelope
		if err := proto.Unmarshal(raw, &env); err != nil {
			continue
		}
		if env.Payload == nil {
			continue
		}
		if dc := env.GetDeliveryCursor(); dc != "" {
			c.cursor.Store(&dc)
		}
		var msg pb.ProtocolMessage
		if env.Payload.UnmarshalTo(&msg) == nil {
			if ev := msg.GetEvent(); ev != nil {
				select {
				case c.events <- ev:
				default:
					c.dropped.Add(1)
				}
				continue
			}
		}
		select {
		case c.replies <- &env:
		default:
		}
	}
}

func (c *Conn) Events() <-chan *pb.Event { return c.events }

func (c *Conn) Dropped() int { return int(c.dropped.Load()) }

func (c *Conn) ReadError() error {
	if p := c.readErr.Load(); p != nil {
		return *p
	}
	return nil
}

func DisconnectReason(err error) string {
	var closed *ws.CloseError
	switch {
	case err == nil:
		return "aop: 回合结束前连接断开（读端没有留下原因）"
	case errors.As(err, &closed):
		return fmt.Sprintf("aop: 回合结束前连接断开（宿主主动关闭，code=%d，%s）", closed.Code, closed.Text)
	case errors.Is(err, io.EOF):
		return "aop: 回合结束前连接断开（对端关闭了 TCP，但没有给出关闭原因；传输层本身没有报错）"
	default:
		return fmt.Sprintf("aop: 回合结束前连接断开（传输错误：%v）", err)
	}
}

const (
	FailureTransport   = "transport"
	FailureIntentional = "intentional"
	FailureUnknown     = "unknown"
)

func DisconnectClass(err error) string {
	var closed *ws.CloseError
	switch {
	case err == nil:
		return FailureUnknown
	case errors.As(err, &closed):
		switch closed.Code {
		case 1000, 1008:
			return FailureIntentional
		case 1001:
			text := strings.ToLower(closed.Text)
			for _, needle := range []string{"shutdown", "shutting down", "restart", "restarting", "going away", "升级", "重启", "关闭"} {
				if strings.Contains(text, needle) {
					return FailureTransport
				}
			}
			return FailureIntentional
		}
		return FailureTransport
	case errors.Is(err, io.EOF):
		return FailureUnknown
	default:
		return FailureTransport
	}
}

func (c *Conn) Cursor() string {
	if p := c.cursor.Load(); p != nil {
		return *p
	}
	return ""
}

func (c *Conn) send(id string, msg proto.Message) error {
	payload, err := anypb.New(msg)
	if err != nil {
		return err
	}
	raw, err := proto.Marshal(&pb.Envelope{Id: id, Payload: payload})
	if err != nil {
		return err
	}
	return c.sock.WriteBinary(raw)
}

func (c *Conn) callWithID(ctx context.Context, id string, msg proto.Message) (*pb.Envelope, error) {
	if err := c.send(id, msg); err != nil {
		return nil, err
	}
	return c.awaitReply(ctx, id)
}

func (c *Conn) awaitReply(ctx context.Context, id string) (*pb.Envelope, error) {
	for {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case err := <-c.errs:
			return nil, err
		case env, ok := <-c.replies:
			if !ok {
				select {
				case err := <-c.errs:
					return nil, err
				default:
				}
				return nil, errors.New("aop: 连接已断开")
			}
			if env.GetReplyTo() != id {
				continue
			}
			return env, nil
		}
	}
}

func (c *Conn) callRequest(ctx context.Context, msg proto.Message) (*pb.Envelope, error) {
	return c.callWithID(ctx, newID(), msg)
}

func decodeReply(env *pb.Envelope, out proto.Message) error {
	if env == nil || env.GetPayload() == nil {
		return errors.New("aop: 回复为空")
	}
	var core pb.ProtocolMessage
	if env.Payload.UnmarshalTo(&core) == nil {
		if pe := core.GetProtocolError(); pe != nil {
			return fmt.Errorf("aop: %s：%s", pe.GetCode(), pe.GetMessage())
		}
	}
	if err := env.Payload.UnmarshalTo(out); err != nil {
		return errors.New("aop: 回复无法解析")
	}
	return nil
}

func (c *Conn) call(ctx context.Context, msg *pb.ProtocolMessage) (*pb.Envelope, *pb.ProtocolMessage, error) {
	env, err := c.callRequest(ctx, msg)
	if err != nil {
		return nil, nil, err
	}
	var out pb.ProtocolMessage
	if err := decodeReply(env, &out); err != nil {
		return env, &out, err
	}
	return env, &out, nil
}

func (c *Conn) OpenSession(ctx context.Context, nodeID, title, workDir string) (*pb.Session, error) {
	req := &pb.OpenSessionRequest{NodeId: nodeID, Title: title}
	if extension := WorkDirExtension(workDir); extension != nil {
		req.Extensions = []*anypb.Any{extension}
	}
	_, reply, err := c.call(ctx, &pb.ProtocolMessage{Message: &pb.ProtocolMessage_OpenSessionRequest{
		OpenSessionRequest: req,
	}})
	if err != nil {
		return nil, err
	}
	resp := reply.GetOpenSessionResponse()
	if resp == nil {
		return nil, fmt.Errorf("aop: 意外的回复 %T", reply.Message)
	}
	if rej := resp.GetRejected(); rej != nil {
		return nil, fmt.Errorf("aop: 会话被拒：%s %s", rej.GetCode(), rej.GetMessage())
	}
	return resp.GetAccepted(), nil
}

type TurnOptions struct {
	Continue   bool
	MaxTurns   uint32
	Eval       string
	Goal       string
	EvalRounds string
	ToolEnv    map[string]string
	WorkDir    string
}

const agentRunOptionsTypeURL = "type.googleapis.com/cyber.agent.AgentRunOptions"

func agentRunOptions(criteria string) (*anypb.Any, error) {
	criteria = strings.TrimSpace(criteria)
	payload, err := anypb.New(&types.AgentRunOptions{EvalCriteria: criteria})
	if err != nil {
		return nil, fmt.Errorf("aop: 评估标准无法编码：%w", err)
	}
	return payload, nil
}

func (c *Conn) RunTurn(ctx context.Context, sessionID, turnID, prompt string) (*pb.TurnReceipt, error) {
	return c.RunTurnOpts(ctx, sessionID, turnID, prompt, TurnOptions{})
}

func (c *Conn) RunTurnOpts(ctx context.Context, sessionID, turnID, prompt string, opts TurnOptions) (*pb.TurnReceipt, error) {
	msg := &pb.Message{
		Id:      newID(),
		Role:    "user",
		Content: []*pb.Content{{Value: &pb.Content_Text{Text: &pb.TextContent{Text: prompt}}}},
	}
	req := &pb.RunTurnRequest{
		SessionId:       sessionID,
		TurnId:          turnID,
		Input:           msg,
		ContinueSession: opts.Continue,
		MaxTurns:        opts.MaxTurns,
	}
	if strings.TrimSpace(opts.Eval) != "" {
		extension, err := agentRunOptions(opts.Eval)
		if err != nil {
			return nil, err
		}
		req.Extensions = append(req.Extensions, extension)
	}
	if extension := RunGoalExtension(opts.Goal, opts.EvalRounds); extension != nil {
		req.Extensions = append(req.Extensions, extension)
	}
	if extension := ToolEnvExtension(opts.ToolEnv); extension != nil {
		req.Extensions = append(req.Extensions, extension)
	}
	if extension := WorkDirExtension(opts.WorkDir); extension != nil {
		req.Extensions = append(req.Extensions, extension)
	}
	request := &pb.ProtocolMessage{Message: &pb.ProtocolMessage_RunTurnRequest{
		RunTurnRequest: req,
	}}
	id := newID()
	env, err := c.callWithID(ctx, id, request)
	if retryableTurnError(ctx, err) {
		env, err = c.callWithID(ctx, id, request)
	}
	if err != nil {
		return nil, err
	}
	var reply pb.ProtocolMessage
	if err := decodeReply(env, &reply); err != nil {
		return nil, err
	}
	resp := reply.GetRunTurnResponse()
	if resp == nil {
		return nil, fmt.Errorf("aop: 意外的回复 %T", reply.Message)
	}
	if rej := resp.GetRejected(); rej != nil {
		return nil, fmt.Errorf("aop: 回合被拒：%s %s", rej.GetCode(), rej.GetMessage())
	}
	return resp.GetAccepted(), nil
}

func retryableTurnError(ctx context.Context, err error) bool {
	if err == nil || ctx.Err() != nil || !isTransportTimeout(err) {
		return false
	}
	var idle *ws.ReadIdleTimeoutError
	return !errors.As(err, &idle)
}

func isTransportTimeout(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, os.ErrDeadlineExceeded) {
		return true
	}
	var netErr net.Error
	return errors.As(err, &netErr) && netErr.Timeout()
}

const wsaeTimedout = syscall.Errno(10060)

func isConnectTimeout(err error) bool {
	if isTransportTimeout(err) {
		return true
	}
	var errno syscall.Errno
	if errors.As(err, &errno) {
		return errno == wsaeTimedout || errors.Is(errno, syscall.ETIMEDOUT)
	}
	return false
}

func (c *Conn) CancelTurn(ctx context.Context, sessionID, turnID, reason string) error {
	_, reply, err := c.call(ctx, &pb.ProtocolMessage{Message: &pb.ProtocolMessage_CancelTurnRequest{
		CancelTurnRequest: &pb.CancelTurnRequest{SessionId: sessionID, TurnId: turnID, Reason: reason},
	}})
	if err != nil {
		return err
	}
	if resp := reply.GetCancelTurnResponse(); resp != nil {
		if rej := resp.GetRejected(); rej != nil {
			return fmt.Errorf("aop: 取消失败：%s %s", rej.GetCode(), rej.GetMessage())
		}
	}
	return nil
}

func (c *Conn) CloseSession(ctx context.Context, sessionID, reason string) error {
	_, reply, err := c.call(ctx, &pb.ProtocolMessage{Message: &pb.ProtocolMessage_CloseSessionRequest{
		CloseSessionRequest: &pb.CloseSessionRequest{SessionId: sessionID, Reason: reason},
	}})
	if err != nil {
		return err
	}
	if resp := reply.GetCloseSessionResponse(); resp != nil {
		if rej := resp.GetRejected(); rej != nil {
			return fmt.Errorf("aop: 关闭会话失败：%s %s", rej.GetCode(), rej.GetMessage())
		}
	}
	return nil
}

func (c *Conn) Watch(ctx context.Context, sessionID, afterCursor string) error {
	id := newID()
	if err := c.send(id, &pb.ProtocolMessage{Message: &pb.ProtocolMessage_WatchEventsRequest{
		WatchEventsRequest: &pb.WatchEventsRequest{SessionId: sessionID, AfterCursor: afterCursor},
	}}); err != nil {
		return err
	}
	c.watchID.Store(&id)
	return nil
}

func (c *Conn) WatchID() string {
	if p := c.watchID.Load(); p != nil {
		return *p
	}
	return ""
}

func (c *Conn) CancelOperation(targetID, reason string) error {
	if strings.TrimSpace(targetID) == "" {
		return errors.New("aop: CancelOperation 缺少 target_id")
	}
	return c.send(newID(), &pb.ProtocolMessage{Message: &pb.ProtocolMessage_CancelOperation{
		CancelOperation: &pb.CancelOperation{TargetId: targetID, Reason: reason},
	}})
}

func (c *Conn) CancelWatch(reason string) error {
	for {
		p := c.watchID.Load()
		if p == nil {
			return nil
		}
		if c.watchID.CompareAndSwap(p, nil) {
			return c.CancelOperation(*p, reason)
		}
	}
}

func (c *Conn) Close() error {
	c.stop()
	_ = c.CancelWatch("saker: 连接关闭")
	return c.sock.Close()
}

func newID() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b[:])
}
